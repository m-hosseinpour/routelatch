package trayui

import (
	"fmt"
	"net/netip"
	"strings"

	"routelatch/internal/contract"
)

// PageSize is the fixed local page size for pool, rules and proposals
// (docs/contracts.md §7.3 allows 20–25; the exact value is fixed and tested).
const PageSize = 20

// NodeKind is the limited node vocabulary the D-Bus binder needs.
type NodeKind int

const (
	NodeItem NodeKind = iota
	NodeSubmenu
)

// CheckKind lets a binder render radio/checkmark state when its host supports
// it; the checked state is also available for a textual fallback.
type CheckKind int

const (
	CheckNone CheckKind = iota
	CheckRadio
	CheckCheckbox
)

// Node is one menu item. Key is stable across rebuilds for the same logical
// item. Label is already sanitized and bounded. Action and Target are the only
// click inputs; labels are never parsed.
type Node struct {
	Key      string
	Label    string
	Kind     NodeKind
	Children []Node

	Action Action
	Target Target

	Enabled bool
	Visible bool
	Checked bool
	Check   CheckKind
}

func item(key, label string) Node {
	return Node{Key: key, Label: SanitizeLabel(label), Kind: NodeItem, Enabled: true, Visible: true}
}

func disabledItem(key, label string) Node {
	return Node{Key: key, Label: SanitizeLabel(label), Kind: NodeItem, Enabled: false, Visible: true}
}

func submenu(key, label string, children ...Node) Node {
	return Node{Key: key, Label: SanitizeLabel(label), Kind: NodeSubmenu, Children: children, Enabled: true, Visible: true}
}

func (c *Controller) actionItem(key, label string, action Action, target Target) Node {
	n := item(key, label)
	n.Action = action
	n.Target = target
	n.Enabled = c.allowedLocked(action, target) == nil
	return n
}

// buildMenuLocked builds the deterministic contract tree. The root order is
// fixed in every state; state-dependent items are disabled or invisible, never
// silently removed.
func (c *Controller) buildMenuLocked(engine EngineState) Node {
	if engine == EngineLoading {
		// Before the first snapshot the contents are unknown; §7.3 requires the
		// minimal Loading… menu with disabled actions. The desktop has not been
		// read yet, so no Quit variant is offered before the first snapshot.
		root := []Node{
			disabledItem("status", statusLabel(c.snap, engine)),
			submenu("quit", "Quit", disabledItem("quit.now", "Quit RouteLatch")),
		}
		return submenu("root", "RouteLatch", root...)
	}
	root := make([]Node, 0, 16)
	root = append(root, disabledItem("status", statusLabel(c.snap, engine)))
	if c.poolAlertVisibleLocked() {
		// Persistent attention until recovery: fixed text, no destination. A
		// pool with nothing probeable must not claim a retry is coming.
		root = append(root, disabledItem("pool.alert", poolAlertRowLabel(
			c.snap.Status.Pool.Alert.Reason, c.snap.Status.Pool.Alert.Retrying)))
	}
	if label := c.updateAvailableLabelLocked(); label != "" {
		root = append(root, disabledItem("update.available", label))
	}

	for i, j := range c.jobs {
		label := "Job: " + j.Name + " running"
		if j.Interrupted {
			label = "Job: " + j.Name + " interrupted"
		}
		key := "job"
		if i > 0 {
			key = "job." + j.action.String()
		}
		root = append(root, disabledItem(key, label))
	}

	root = append(root, c.modeMenuLocked(engine))
	root = append(root, c.coverageMenuLocked())
	root = append(root, c.udpMenuLocked())
	root = append(root, c.dnsMenuLocked())
	root = append(root, c.proposalsMenuLocked(engine))
	root = append(root, c.rulesMenuLocked(engine))
	root = append(root, c.bypassMenuLocked(engine))
	root = append(root, c.poolMenuLocked(engine))
	root = append(root, c.desktopMenuLocked(engine))
	root = append(root, c.envProxyMenuLocked())
	root = append(root, c.diagnosticsMenuLocked(engine))
	root = append(root, c.dataMenuLocked())
	root = append(root, c.updatesMenuLocked())
	root = append(root, c.privacyMenuLocked())
	root = append(root, c.settingsMenuLocked())
	root = append(root, c.advancedMenuLocked())

	if engine == EngineStopped && c.resumeBlockedLocked() {
		// resumeBlocked means restart is the only way back. The extra root item
		// uses the same action as Advanced -> Restart engine.
		root = append(root, c.actionItem("restart.resume", "Restart engine to resume", ActionRestartEngine, Target{}))
		if warning := c.desktopCutWarningLocked(); warning != "" {
			root = append(root, disabledItem("restart.resume.warning", warning))
		}
	}

	last := "Last action: none"
	if c.lastAction != "" {
		last = "Last action: " + c.lastAction
	}
	root = append(root, disabledItem("last_action", last))
	root = append(root, c.quitMenuLocked())
	return submenu("root", "RouteLatch", root...)
}

// poolAlertRowLabel and poolAlertStatusLabel are the fixed menu/tooltip text.
// Retrying selects between a recoverable pool and one with nothing probeable,
// and the reason separates a zero-usable pool from a usable pool with no
// proven exit. Neither variant carries a destination (D21, D70).
func poolAlertRowLabel(reason contract.PoolAlertReason, retrying bool) string {
	if reason == contract.PoolAlertNoHealthy {
		if retrying {
			return "No healthy exit — checking the pool every 60s"
		}
		return "No healthy exit — add or import an exit, or configure a probe target"
	}
	if retrying {
		return "No usable exit — checking the pool every 60s"
	}
	return "No usable exit — add or import an exit, or configure a probe target"
}

func poolAlertStatusLabel(mode string, reason contract.PoolAlertReason, retrying bool, usable int) string {
	if reason == contract.PoolAlertNoHealthy {
		label := fmt.Sprintf("%s · no healthy exit · %d usable", mode, usable)
		if retrying {
			return label + " · retrying"
		}
		return label + " · nothing to check"
	}
	if retrying {
		return mode + " · no usable exit · retrying"
	}
	return mode + " · no usable exit · nothing to check"
}

func statusLabel(s Snapshot, engine EngineState) string {
	switch engine {
	case EngineLoading:
		return "Loading…"
	case EngineUnavailable:
		return "Engine unavailable; retrying…"
	case EngineRestarting:
		return "Restarting engine…"
	case EngineStarting:
		return "Starting engine…"
	case EngineStopped:
		switch {
		case s.Status.ResumeRequiresRestart == nil:
			return "Stopped · listeners closed · restart recommended"
		case *s.Status.ResumeRequiresRestart:
			return "Stopped · listeners closed · restart engine"
		default:
			return "Stopped · choose a mode to resume"
		}
	case EngineReady:
		switch s.Status.Mode {
		case contract.ModeTargeted:
			if s.Status.Pool.Alert.Active {
				return poolAlertStatusLabel("Targeted", s.Status.Pool.Alert.Reason,
					s.Status.Pool.Alert.Retrying, s.Status.Pool.Usable)
			}
			return fmt.Sprintf("Targeted · %d usable · %d healthy · %d open",
				s.Status.Pool.Usable, s.Status.Pool.Healthy, s.Status.ConnectionsOpen)
		case contract.ModeProxyAll:
			if s.Status.Pool.Alert.Active {
				return poolAlertStatusLabel("All proxy", s.Status.Pool.Alert.Reason,
					s.Status.Pool.Alert.Retrying, s.Status.Pool.Usable)
			}
			return fmt.Sprintf("All proxy · %d usable · %d healthy · %d open",
				s.Status.Pool.Usable, s.Status.Pool.Healthy, s.Status.ConnectionsOpen)
		case contract.ModeDirectAll:
			return fmt.Sprintf("All direct · %d open", s.Status.ConnectionsOpen)
		default:
			return "Ready · " + string(s.Status.Mode)
		}
	default:
		return "Unknown state"
	}
}

func (c *Controller) modeMenuLocked(engine EngineState) Node {
	children := []Node{
		c.modeNode("mode.targeted", "Targeted", ActionModeTargeted, contract.ModeTargeted),
		c.modeNode("mode.all-proxy", "All proxy", ActionModeAllProxy, contract.ModeProxyAll),
		c.modeNode("mode.all-direct", "All direct", ActionModeAllDirect, contract.ModeDirectAll),
		c.stoppedModeNode(),
	}
	if c.pendingAllProxyConfirm && c.allProxyConfirmNeededLocked() {
		// D70 confirmation: the first All proxy click only arms this row. The
		// Confirm row sends the same OpMode request; Cancel leaves everything
		// unchanged. This is not a permanent block and never falls back direct.
		children = append(children,
			disabledItem("mode.all-proxy.confirm.reason",
				"No exit has proven connectivity; routing is unchanged"),
			c.actionItem("mode.all-proxy.confirm", "Confirm All proxy anyway", ActionModeAllProxyConfirm, Target{}),
			c.actionItem("mode.all-proxy.cancel", "Cancel switch", ActionModeAllProxyCancel, Target{}),
		)
	}
	if warning := c.desktopCutWarningLocked(); warning != "" {
		children = append(children, disabledItem("mode.desktop-warning", warning))
	}
	return submenu("mode", "Mode", children...)
}

// modeNode is one radio of the exclusive Mode axis (D51). Every option is
// always a radio, checked or not, so the host renders the whole choice set.
func (c *Controller) modeNode(key, label string, action Action, mode contract.Mode) Node {
	n := c.actionItem(key, label, action, Target{Mode: mode})
	n.Check = CheckRadio
	if c.snap.Engine == EngineReady && c.snap.Status.Mode == mode {
		n.Checked = true
	}
	return n
}

// stoppedModeNode is the fourth Mode option. Stopping the listeners is a mode
// choice, not a one-off command, so it is a radio checked exactly when the
// service reports stopped (D51).
func (c *Controller) stoppedModeNode() Node {
	n := c.actionItem("mode.stop", "Stop listening", ActionStopListening, Target{})
	n.Check = CheckRadio
	if c.snap.Status.Mode == contract.ModeStopped {
		n.Checked = true
	}
	return n
}

// coverageMenuLocked renders the TUN overlay: the view over status.tun, the
// coverage toggle, and the two privileged helper install/removal actions
// (docs/contracts.md §7.3, §10.3). It never reads config, owns no TUN state,
// and both helper actions go through the fixed Administrator boundary.
func (c *Controller) coverageMenuLocked() Node {
	t := c.snap.Status.Tun
	children := []Node{disabledItem("coverage.summary", tunSummaryLabel(t))}
	if t.Known {
		children = append(children, disabledItem("coverage.helper", tunHelperLabel(t.Helper)))
		if t.Interface != "" {
			children = append(children, disabledItem("coverage.interface", "Interface: "+t.Interface))
		}
		if t.LastError != "" {
			children = append(children, disabledItem("coverage.error", tunErrorLabel(t.LastError)))
		}
	}

	// Only known, destination-free warning identifiers reach this submenu. The
	// raw status strings remain under Diagnostics -> Warnings. A TUN action
	// response has no warning set, so the pre-refresh view says refreshing
	// rather than claiming that no warnings exist (§10.2).
	warnChildren := make([]Node, 0, len(t.Warnings)+1)
	warnTitle := "Warnings"
	switch {
	case !t.Known:
		warnChildren = append(warnChildren, disabledItem("coverage.warnings.unknown", "TUN status unknown"))
	case !t.WarningsKnown:
		warnTitle = "Warnings (refreshing)"
		warnChildren = append(warnChildren, disabledItem("coverage.warnings.refreshing", "TUN warnings refreshing…"))
	case len(t.Warnings) == 0:
		warnTitle = "Warnings (0)"
		warnChildren = append(warnChildren, disabledItem("coverage.warnings.empty", "No TUN warnings"))
	default:
		warnTitle = fmt.Sprintf("Warnings (%d)", len(t.Warnings))
		for i, w := range t.Warnings {
			warnChildren = append(warnChildren, disabledItem(fmt.Sprintf("coverage.warning.%d", i), tunWarningLabel(w)))
		}
	}
	children = append(children, submenu("coverage.warnings", warnTitle, warnChildren...))

	// One checkbox toggles the coverage layer (D51). It is checked when the
	// layer is actually on; unchecked means the click tries to enable it. A
	// blocked action still shows its own reason row instead of demoting the
	// checkbox to a plain item.
	on := t.Known && t.State == contract.TunOn
	action := ActionTunEnable
	if on {
		action = ActionTunDisable
	}
	toggle := c.actionItem("coverage.toggle", "TUN mode (system-wide)", action, Target{})
	toggle.Check = CheckCheckbox
	toggle.Checked = on
	children = append(children, toggle)
	if reason := c.tunActionBlockedReasonLocked(action); reason != "" {
		children = append(children, disabledItem("coverage.reason", "Unavailable: "+reason))
	}
	children = append(children,
		c.actionItem("coverage.helper.install", "Install/repair TUN helper…", ActionTunSetup, Target{}),
		c.actionItem("coverage.helper.remove", "Remove TUN helper…", ActionTunUninstall, Target{}),
	)
	if reason := c.tunHelperActionBlockedReasonLocked(ActionTunSetup); reason != "" {
		children = append(children, disabledItem("coverage.helper.reason", "Unavailable: "+reason))
	}
	return submenu("coverage", "TUN", children...)
}

func tunSummaryLabel(t TunView) string {
	if !t.Known {
		return "TUN: unknown · status not reported"
	}
	desired := "off"
	if t.Desired {
		desired = "on"
	}
	label := fmt.Sprintf("TUN: %s · desired %s", tunStateWord(t.State), desired)
	switch {
	case t.Desired && t.State != contract.TunOn && t.State != contract.TunStarting && t.State != contract.TunStopping:
		label += " · not active"
	case !t.Desired && t.State == contract.TunOn:
		label += " · active without request"
	}
	return SanitizeLabel(label)
}

func tunStateWord(s contract.TunState) string {
	switch s {
	case contract.TunOff, contract.TunStarting, contract.TunOn, contract.TunStopping,
		contract.TunStateError, contract.TunUnavailable:
		return string(s)
	default:
		return "unknown"
	}
}

func tunHelperLabel(h contract.TunHelper) string {
	switch h {
	case contract.TunHelperInstalled:
		return "Helper: installed"
	case contract.TunHelperMissing:
		return "Helper: missing"
	case contract.TunHelperIncompatible:
		return "Helper: incompatible"
	default:
		return "Helper: unknown"
	}
}

func tunErrorLabel(reason contract.TunReason) string {
	switch reason {
	case contract.TunReasonHelperUnavailable:
		return "Error: TUN helper unavailable"
	case contract.TunReasonPlatformUnsupported:
		return "Error: platform or kernel unsupported"
	case contract.TunReasonConflict:
		return "Error: TUN conflict"
	case contract.TunReasonServiceUnavailable:
		return "Error: TUN service unavailable"
	case contract.TunReasonSidecarLoopRisk:
		return "Error: sidecar cannot bind outside TUN"
	default:
		return "Error: TUN failure"
	}
}

func tunWarningLabel(w contract.TunWarning) string {
	switch w {
	case contract.TunWarningDNSDirect:
		return "DNS: plain DNS goes direct, not through the pool"
	case contract.TunWarningUDPBlocked:
		return "UDP/QUIC: non-DNS UDP is blocked"
	case contract.TunWarningHelperMissing:
		return "Helper: missing or not usable"
	case contract.TunWarningServiceUnavailable:
		return "Service: TUN is not running"
	case contract.TunWarningDomainUnavailable:
		return "Domain: unavailable for some traffic; IP/CIDR rules apply"
	case contract.TunWarningDesktopProxyOverlap:
		return "Desktop proxy: apps using it bypass TUN"
	case contract.TunWarningAllDirect:
		return "All direct: pool is unused; non-DNS UDP stays blocked"
	case contract.TunWarningConflict:
		return "Conflict: TUN could not be applied or verified"
	default:
		return "Warning: TUN warning"
	}
}

// udpMenuLocked renders the independent UDP pilot surface (D45): one status
// line plus the three single-click mode radios. The configured mode is the
// wish; the route word is the real status.tun path and is shown only while
// coverage is confirmed on, because that is when the route is known. It never
// carries a destination (D21, docs/contracts.md §11.2).
func (c *Controller) udpMenuLocked() Node {
	children := []Node{disabledItem("udp.status", udpStatusLabel(c.snap.Status))}
	for _, mode := range contract.UDPModes() {
		children = append(children, c.udpModeNode(mode))
	}
	if reason := c.udpModeBlockedReasonLocked(); reason != "" {
		children = append(children, disabledItem("udp.mode.reason", "Unavailable: "+reason))
	}
	return submenu("udp", "UDP", children...)
}

func udpStatusLabel(s Status) string {
	mode := udpModeWord(s.UDPMode)
	label := "UDP: " + mode
	if s.Tun.Known && s.Tun.State == contract.TunOn {
		switch s.Tun.UDP {
		case contract.TunUDPDirect, contract.TunUDPProxied, contract.TunUDPBlocked:
			label += " · route " + string(s.Tun.UDP)
		}
	}
	return SanitizeLabel(label)
}

func udpModeWord(mode contract.UDPMode) string {
	if mode.Valid() {
		return string(mode)
	}
	return "unknown"
}

func (c *Controller) udpModeNode(mode contract.UDPMode) Node {
	n := c.actionItem("udp.mode."+string(mode), udpModeLabel(mode), ActionUDPMode, Target{UDPMode: mode})
	// Every option of this exclusive axis is a radio even when the configured
	// mode is unknown and none is checked (D51).
	n.Check = CheckRadio
	if c.snap.Status.UDPMode.Valid() && c.snap.Status.UDPMode == mode {
		n.Checked = true
	}
	return n
}

func udpModeLabel(mode contract.UDPMode) string {
	switch mode {
	case contract.UDPModeOff:
		return "Off — no UDP proxy"
	case contract.UDPModeOnBlock:
		return "On — block pool limits (on-block)"
	case contract.UDPModeOnFallback:
		return "On — direct fallback (on-fallback)"
	default:
		return "UDP mode " + string(mode)
	}
}

// dnsMenuLocked renders the independent DNS-through-pool switch (D80,
// docs/contracts.md §12.5). It consumes only the authoritative status.dns view
// (mirroring status.tun.dns when an older payload omits it) and maps the one
// checkbox to dns.on/dns.off; it never carries the resolver URL, a query, a
// domain, a destination or an exit (D21). A blocked click shows a fixed reason
// row rather than demoting the checkbox.
func (c *Controller) dnsMenuLocked() Node {
	children := []Node{
		disabledItem("dns.status", dnsStatusLabel(c.snap.Status)),
		c.actionItem("dns.resolver.set", "Set DNS resolver…", ActionDNSResolver, Target{}),
		c.actionItem("dns.resolver.server_name", "Set resolver server name…", ActionDNSResolverServerName, Target{}),
	}
	desiredPool := c.snap.Status.DNS.Known && c.snap.Status.DNS.Desired == contract.DNSModePool
	action := ActionDNSEnable
	if desiredPool {
		action = ActionDNSDisable
	}
	toggle := c.actionItem("dns.toggle", "DNS through the pool (DoH)", action, Target{})
	toggle.Check = CheckCheckbox
	toggle.Checked = desiredPool
	children = append(children, toggle)
	if reason := c.dnsActionBlockedReasonLocked(action); reason != "" {
		children = append(children, disabledItem("dns.reason", "Unavailable: "+reason))
	}
	return submenu("dns", "DNS", children...)
}

// dnsStatusLabel is the documented thin DNS status line: one of
// "DNS: Direct", "DNS: Pool (DoH)" or "DNS: Pool unavailable". status.dns is
// authoritative; when an older payload omits it, status.tun.dns is mirrored.
// An unknown or absent path is reported as unavailable, never as Direct.
func dnsStatusLabel(s Status) string {
	actual, known := dnsKnownActual(s)
	if !known {
		return "DNS: Pool unavailable"
	}
	switch actual {
	case contract.DNSActualDirect:
		return "DNS: Direct"
	case contract.DNSActualPool:
		return "DNS: Pool (DoH)"
	default:
		return "DNS: Pool unavailable"
	}
}

func dnsKnownActual(s Status) (contract.DNSActual, bool) {
	if s.DNS.Known {
		return contract.NormalizeDNSActual(s.DNS.Actual), true
	}
	if s.Tun.Known {
		switch contract.NormalizeTunDNSMode(s.Tun.DNS) {
		case contract.TunDNSDirect:
			return contract.DNSActualDirect, true
		case contract.TunDNSPool:
			return contract.DNSActualPool, true
		default:
			return contract.DNSActualUnavailable, true
		}
	}
	return contract.DNSActualUnavailable, false
}

// dnsActionBlockedReasonLocked is the one rule behind the disabled checkbox
// and a rejected click. Disabling is always allowed while the service answers
// and the status is known (dns off always succeeds); enabling additionally
// requires a configured resolver and a DNS-capable installed TUN helper.
func (c *Controller) dnsActionBlockedReasonLocked(action Action) string {
	if c.jobBlocksLocked(action) {
		return "another job is running"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "DNS status is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	}
	d := c.snap.Status.DNS
	if !d.Known {
		return "DNS status is unavailable from this engine"
	}
	if action == ActionDNSDisable {
		// Disabling is the fail-closed recovery from an unsupported path, so
		// it stays available in every engine state once status is known.
		return ""
	}
	for _, w := range c.snap.Status.Warnings {
		if w == string(contract.DNSWarningPoolUnsupported) {
			return "DNS through the pool is unsupported by this TUN helper configuration"
		}
	}
	switch d.Resolver {
	case contract.DNSResolverConfigured:
	case contract.DNSResolverMissing:
		return "the DNS resolver is missing; use Set DNS resolver in the DNS menu"
	case contract.DNSResolverInvalid:
		return "the DNS resolver is invalid; use Set DNS resolver in the DNS menu"
	default:
		return "the DNS resolver state is unknown"
	}
	t := c.snap.Status.Tun
	if !t.Known {
		return "TUN helper status is unavailable"
	}
	switch t.Helper {
	case contract.TunHelperInstalled:
		return ""
	case contract.TunHelperMissing:
		return "TUN helper is missing; install it from the TUN menu"
	case contract.TunHelperIncompatible:
		return "TUN helper is incompatible; reinstall it from the TUN menu"
	default:
		return "the TUN helper state is unknown"
	}
}

func (c *Controller) proposalsMenuLocked(engine EngineState) Node {
	pending := make([]Proposal, 0)
	decided := make([]Proposal, 0)
	for _, p := range c.snap.Proposals {
		if p.Status == contract.ProposalPending {
			pending = append(pending, p)
		} else {
			decided = append(decided, p)
		}
	}
	rejected := c.snap.Rejected
	children := make([]Node, 0, 10)
	if !c.snap.ListsKnown {
		children = append(children, disabledItem("proposals.pending.loading", "Proposal list refreshing…"))
	} else if len(pending) == 0 {
		children = append(children, disabledItem("proposals.pending.empty", "No pending proposals"))
	} else {
		children = append(children, pagedNodes("proposals.pending", pending, c.proposalNode)...)
	}

	decidedChildren := make([]Node, 0, PageSize+2)
	if !c.snap.ListsKnown {
		decidedChildren = append(decidedChildren, disabledItem("proposals.decided.loading", "Proposal list refreshing…"))
	} else if len(decided) == 0 {
		decidedChildren = append(decidedChildren, disabledItem("proposals.decided.empty", "No decided or expired proposals"))
	} else {
		decidedChildren = append(decidedChildren, pagedNodes("proposals.decided", decided, func(p Proposal) Node {
			return disabledItem("proposals.decided."+stableKeyPart(string(p.ID)), proposalDecidedLabel(p))
		})...)
	}
	decidedLabel := fmt.Sprintf("Show decided (%d)", len(decided))
	if !c.snap.ListsKnown {
		decidedLabel = "Show decided"
	}
	children = append(children, submenu("proposals.decided", decidedLabel, decidedChildren...))

	rejectedChildren := make([]Node, 0, PageSize+2)
	if !c.snap.ListsKnown {
		rejectedChildren = append(rejectedChildren, disabledItem("proposals.rejected.loading", "Rejected forever list refreshing…"))
	} else if len(rejected) == 0 {
		rejectedChildren = append(rejectedChildren, disabledItem("proposals.rejected.empty", "No permanently rejected proposals"))
	} else {
		rejectedChildren = append(rejectedChildren, pagedNodes("proposals.rejected", rejected, c.rejectionNode)...)
	}
	rejectedLabel := fmt.Sprintf("Rejected forever (%d)", len(rejected))
	if !c.snap.ListsKnown {
		rejectedLabel = "Rejected forever"
	}
	children = append(children, submenu("proposals.rejected", rejectedLabel, rejectedChildren...))
	clear := c.actionItem("proposals.clear", "Clear decided/expired", ActionProposalsClear, Target{})
	clear.Enabled = clear.Enabled && c.snap.ListsKnown
	children = append(children, clear)
	clearAll := c.actionItem("proposals.clear_all", "Clear all proposals (including pending)", ActionProposalsClearAll, Target{})
	clearAll.Enabled = clearAll.Enabled && c.snap.ListsKnown
	children = append(children, clearAll)
	proposalsLabel := fmt.Sprintf("Proposals (%d)", len(pending))
	if !c.snap.ListsKnown {
		proposalsLabel = "Proposals"
	}
	return submenu("proposals", proposalsLabel, children...)
}

func (c *Controller) proposalNode(p Proposal) Node {
	key := "proposals.pending." + stableKeyPart(string(p.ID))
	target := Target{ProposalID: p.ID}
	accept := c.actionItem(key+".accept", "Accept", ActionProposalAccept, target)
	accept.Enabled = accept.Enabled && proposalAcceptAllowed(p.Kind, p.DestinationRedacted)
	children := []Node{accept}
	if p.SuffixOK && !p.DestinationRedacted {
		label := "Accept as domain suffix"
		if p.Suffix != "" {
			label += " (" + p.Suffix + ")"
		}
		children = append(children, c.actionItem(key+".accept-suffix", label, ActionProposalAcceptSuffix, target))
	}
	children = append(children, c.actionItem(key+".reject", "Reject", ActionProposalReject, target))
	children = append(children, c.actionItem(key+".reject-forever", "Reject forever", ActionProposalRejectPermanent, target))
	children = append(children, c.actionItem(key+".recheck", "Recheck", ActionProposalRecheck, target))
	return submenu(key, proposalLabel(p), children...)
}

func (c *Controller) rejectionNode(r Rejection) Node {
	key := "proposals.rejected." + stableKeyPart(string(r.ID))
	return submenu(key, proposalRejectionLabel(r), c.actionItem(key+".allow", "Allow again", ActionProposalUnreject, Target{ProposalID: r.ID}))
}

// proposalAcceptAllowed keeps a redacted destination un-acceptable for a route
// proposal while still allowing an unroute suggestion, whose acceptance only
// removes an approved rule (D65).
func proposalAcceptAllowed(kind contract.ProposalKind, redacted bool) bool {
	return !redacted || kind == contract.ProposalUnroute
}

func proposalLabel(p Proposal) string {
	kind := string(p.Kind)
	if kind == "" {
		kind = "route"
	}
	label := kind
	if p.Destination != "" {
		label += " · " + p.Destination
	}
	if p.Note != "" {
		label += " · " + p.Note
	}
	return SanitizeLabel(label)
}

func proposalDecidedLabel(p Proposal) string {
	kind := string(p.Kind)
	if kind == "" {
		kind = "route"
	}
	label := fmt.Sprintf("%s · %s", p.Status, kind)
	if p.Destination != "" {
		label += " · " + p.Destination
	}
	return SanitizeLabel(label)
}

func proposalRejectionLabel(r Rejection) string {
	kind := string(r.Kind)
	if kind == "" {
		kind = "route"
	}
	label := kind
	if r.Destination != "" {
		label += " · " + r.Destination
	}
	if r.Note != "" {
		label += " · " + r.Note
	}
	return SanitizeLabel(label)
}

func (c *Controller) rulesMenuLocked(engine EngineState) Node {
	children := make([]Node, 0, PageSize+5)
	if !c.snap.ListsKnown {
		children = append(children, disabledItem("rules.loading", "Rules list refreshing…"))
	} else if len(c.snap.Rules) == 0 {
		children = append(children, disabledItem("rules.empty", "No approved rules"))
	} else {
		children = append(children, pagedNodes("rules", c.snap.Rules, c.ruleNode)...)
	}
	children = append(children, c.addRuleMenu("rules.add", "Add rule", ActionRuleAdd))
	label := fmt.Sprintf("Approved rules (%d)", len(c.snap.Rules))
	if !c.snap.ListsKnown {
		label = "Approved rules"
	}
	return submenu("rules", label, children...)
}

// addRuleMenu is the shared fixed five-kind input submenu for approved rules
// and direct bypass. Each item carries the target kind and narrow flag; the
// dialog supplies only the operand at click time.
func (c *Controller) addRuleMenu(key, label string, action Action) Node {
	children := []Node{
		c.actionItem(key+".domain", "Exact hostname…", action, Target{RuleKind: contract.RuleDomain}),
		c.actionItem(key+".suffix", "Host and subdomains…", action, Target{RuleKind: contract.RuleDomainSuffix}),
		c.actionItem(key+".narrow", "Narrow suffix (typed host and subdomains)…", action, Target{RuleKind: contract.RuleDomainSuffix, NarrowSuffix: true}),
		c.actionItem(key+".ip", "IP address…", action, Target{RuleKind: contract.RuleIP}),
		c.actionItem(key+".cidr", "CIDR range…", action, Target{RuleKind: contract.RuleCIDR}),
	}
	return submenu(key, label, children...)
}

func (c *Controller) ruleNode(r Rule) Node {
	key := "rules." + stableKeyPart(string(r.ID))
	target := Target{RuleID: r.ID}
	details := submenu(key+".details", "Details",
		disabledItem(key+".details.id", "ID: "+shortID(string(r.ID))),
		disabledItem(key+".details.kind", "Kind: "+string(r.Kind)),
		disabledItem(key+".details.operand", "Operand: "+r.Operand),
		disabledItem(key+".details.note", "Note: "+firstNonEmpty(r.Note, "—")),
		disabledItem(key+".details.added", "Added: "+r.AddedAt.UTC().Format("2006-01-02 15:04")),
	)
	children := []Node{
		c.actionItem(key+".remove", "Remove", ActionRuleRemove, target),
	}
	children = append(children, c.ruleConvertNodes(key, r)...)
	children = append(children, details)
	return submenu(key, ruleLabel(r), children...)
}

// ruleConvertNodes renders the in-place kind conversions a rule supports
// (D51/D91): a domain rule can become a default (registrable) or narrow suffix
// rule, a suffix rule an exact domain. IP/CIDR rules keep a fixed kind and
// have no dead pseudo-option; the Details row still shows their kind.
func (c *Controller) ruleConvertNodes(key string, r Rule) []Node {
	switch r.Kind {
	case contract.RuleDomain:
		return []Node{
			c.actionItem(key+".convert-suffix", "Convert to domain suffix", ActionRuleSetKind,
				Target{RuleID: r.ID, RuleKind: contract.RuleDomainSuffix}),
			c.actionItem(key+".convert-suffix-narrow", "Convert to domain suffix (narrow)", ActionRuleSetKind,
				Target{RuleID: r.ID, RuleKind: contract.RuleDomainSuffix, NarrowSuffix: true}),
		}
	case contract.RuleDomainSuffix:
		return []Node{
			c.actionItem(key+".convert-exact", "Convert to exact domain", ActionRuleSetKind,
				Target{RuleID: r.ID, RuleKind: contract.RuleDomain}),
		}
	default:
		return nil
	}
}

func ruleLabel(r Rule) string {
	label := r.Operand
	if r.Kind != "" {
		label += " · " + string(r.Kind)
	}
	return SanitizeLabel(label)
}

func (c *Controller) bypassMenuLocked(engine EngineState) Node {
	children := make([]Node, 0, PageSize+4)
	if !c.snap.ListsKnown {
		children = append(children, disabledItem("bypass.loading", "Bypass list refreshing…"))
	} else if len(c.snap.Bypass) == 0 {
		children = append(children, disabledItem("bypass.empty", "No direct bypass entries"))
	} else {
		children = append(children, pagedNodes("bypass", c.snap.Bypass, c.bypassNode)...)
	}
	children = append(children, c.addRuleMenu("bypass.add", "Add bypass", ActionBypassAdd))
	label := fmt.Sprintf("Direct bypass (%d)", len(c.snap.Bypass))
	if !c.snap.ListsKnown {
		label = "Direct bypass"
	}
	return submenu("bypass", label, children...)
}

func (c *Controller) bypassNode(r Rule) Node {
	key := "bypass." + stableKeyPart(string(r.ID))
	target := Target{RuleID: r.ID}
	noProxy := "eligible (suffix/IP/IPv4 CIDR are copied when a managed env/desktop surface is applied)"
	switch {
	case r.Kind == contract.RuleDomain:
		noProxy = "routing only; exact domains are not copied to NO_PROXY"
	case r.Kind == contract.RuleCIDR && ipv6PrefixOperand(r.Operand):
		noProxy = "routing only; IPv6 CIDR prefixes are not copied to NO_PROXY"
	}
	details := submenu(key+".details", "Details",
		disabledItem(key+".details.id", "ID: "+shortID(string(r.ID))),
		disabledItem(key+".details.kind", "Kind: "+string(r.Kind)),
		disabledItem(key+".details.operand", "Operand: "+r.Operand),
		disabledItem(key+".details.no_proxy", "NO_PROXY: "+noProxy),
		disabledItem(key+".details.note", "Note: "+firstNonEmpty(r.Note, "—")),
		disabledItem(key+".details.added", "Added: "+r.AddedAt.UTC().Format("2006-01-02 15:04")),
	)
	return submenu(key, ruleLabel(r), c.actionItem(key+".remove", "Remove from bypass", ActionBypassRemove, target), details)
}

// ipv6PrefixOperand reports whether a CIDR bypass operand is an IPv6 prefix.
// NO_PROXY carries only IPv4 prefixes: httpx 0.27-0.29 aborts client
// construction for an IPv6 prefix entry, while the router still sends it direct.
func ipv6PrefixOperand(operand string) bool {
	prefix, err := netip.ParsePrefix(operand)
	return err == nil && prefix.Addr().Is6()
}

func (c *Controller) poolMenuLocked(engine EngineState) Node {
	counts := c.snap.Pool.Counts
	reachable := 0
	for _, row := range c.snap.Pool.Rows {
		if poolGroupOf(row) == SectionPoolReachable {
			reachable++
		}
	}
	untested := counts.Unknown - reachable
	if untested < 0 {
		untested = 0
	}
	summary := fmt.Sprintf("%d records · %d usable · %d healthy · %d reachable · %d cooling", counts.Total, counts.Usable, counts.Healthy, reachable, counts.Cooling)
	if !c.snap.ListsKnown {
		summary = "Pool list refreshing…"
	} else if counts.Total == 0 {
		summary = "No exits; use Add exit or Import source in the Pool menu"
	}
	children := []Node{disabledItem("pool.summary", summary)}

	// Auto/pin is one exclusive axis (D51). The pinned row exists only when an
	// exit is actually pinned; an unpinned pool shows Auto select alone instead
	// of a dead "Pinned: none" option.
	selected := c.snap.Status.SelectedExit
	auto := c.actionItem("pool.auto", "Auto select", ActionPoolSelectAuto, Target{})
	auto.Check = CheckRadio
	auto.Checked = selected == ""
	children = append(children, auto)
	if selected != "" {
		pinned := c.actionItem("pool.pinned", "Pinned: "+shortID(string(selected)), ActionPoolSelect, Target{ExitID: selected})
		pinned.Check = CheckRadio
		pinned.Checked = true
		children = append(children, pinned)
	}

	for _, group := range []struct {
		section Section
		label   string
		count   int
	}{
		{SectionPoolHealthy, "Healthy", counts.Healthy},
		{SectionPoolReachable, "Reachable · tcping checked", reachable},
		{SectionPoolUntested, "Untested", untested},
		{SectionPoolCooling, "Cooling", counts.Cooling},
		{SectionPoolUnusable, "Unsupported/Invalid", counts.Unsupported + counts.Invalid},
	} {
		children = append(children, c.poolGroupMenu(group.section, group.label, group.count))
	}

	children = append(children,
		c.actionItem("pool.realdelay", "Test real delay", ActionPoolRealDelay, Target{}),
		c.actionItem("pool.realdelay.target", "Test real delay with a target…", ActionPoolRealDelayTarget, Target{}),
		c.poolSourcesMenu(),
		c.poolAddMenu(),
		c.poolImportMenu(),
		c.actionItem("pool.refresh", "Refresh all sources", ActionPoolRefresh, Target{}),
		c.actionItem("pool.rerank", "Re-rank now", ActionPoolRerank, Target{}),
	)
	if c.snap.Status.SelectedExit != "" {
		children = append(children, c.actionItem("pool.tcping.selected", "Test tcping selected exit", ActionPoolTCPing, Target{ExitID: c.snap.Status.SelectedExit}))
	}
	children = append(children,
		c.actionItem("pool.tcping.all", "Test tcping", ActionPoolTCPingAll, Target{}),
	)
	// The root row carries the 2-second status healthy count so pool health is
	// visible without opening the submenu. Before a successful status read the
	// count is unknown, so the plain label is used instead of a fake zero; the
	// 15-second list snapshot is not this source.
	label := "Pool"
	if c.snap.Status.Known {
		label = fmt.Sprintf("Pool · %d healthy", c.snap.Status.Pool.Healthy)
	}
	return submenu("pool", label, children...)
}

func (c *Controller) poolAddMenu() Node {
	return submenu("pool.add", "Add exit",
		c.actionItem("pool.add.link", "From share link…", ActionPoolAdd, Target{InputKind: "link"}),
		c.actionItem("pool.add.file", "From file…", ActionPoolAdd, Target{InputKind: "file"}),
	)
}

func (c *Controller) poolImportMenu() Node {
	return submenu("pool.import", "Import source",
		c.actionItem("pool.import.link", "Share link…", ActionPoolImport, Target{InputKind: "link"}),
		c.actionItem("pool.import.file", "Local file…", ActionPoolImport, Target{InputKind: "file"}),
		c.actionItem("pool.import.subscription", "Subscription URL…", ActionPoolImport, Target{InputKind: "subscription"}),
		c.actionItem("pool.import.v2rayn", "v2rayN export…", ActionPoolImport, Target{InputKind: "v2rayn"}),
	)
}

func (c *Controller) poolSourcesMenu() Node {
	sources := c.snap.Pool.Sources
	title := fmt.Sprintf("Sources (%d)", len(sources))
	children := make([]Node, 0, PageSize+1)
	if !c.snap.ListsKnown {
		title = "Sources"
		children = append(children, disabledItem("pool.sources.loading", "Source list refreshing…"))
	} else if len(sources) == 0 {
		children = append(children, disabledItem("pool.sources.empty", "No import sources"))
	} else {
		children = append(children, pagedNodes("pool.sources", sources, c.poolSourceNode)...)
	}
	return submenu("pool.sources", title, children...)
}

func (c *Controller) poolSourceNode(s PoolSource) Node {
	key := "pool.source." + stableKeyPart(string(s.ID))
	refreshTarget := Target{SourceID: s.ID}
	children := []Node{
		c.actionItem(key+".refresh", "Refresh this source", ActionPoolRefresh, refreshTarget),
	}
	if s.Kind == contract.SourceFile || s.Kind == contract.SourceV2rayN {
		children = append(children, c.actionItem(key+".repoint", "Repoint to file…", ActionPoolRepoint, refreshTarget))
	}
	children = append(children,
		c.actionItem(key+".remove", "Remove source (keep shared exits)", ActionPoolRemoveSource, refreshTarget),
		c.actionItem(key+".remove-purge", "Remove source and delete its exits…", ActionPoolRemoveSource, Target{SourceID: s.ID, PurgeRecords: true}),
	)
	return submenu(key, poolSourceLabel(s), children...)
}

func poolSourceLabel(s PoolSource) string {
	label := "source " + shortID(string(s.ID))
	if s.Kind != "" {
		label += " · " + string(s.Kind)
	}
	label += fmt.Sprintf(" · %d records", s.Records)
	if s.OK {
		label += " · ok"
	} else if s.Error != "" {
		label += " · error: " + s.Error
	} else {
		label += " · error"
	}
	return SanitizeLabel(label)
}

func (c *Controller) poolGroupMenu(section Section, label string, count int) Node {
	key := "pool.group." + string(section)
	children := make([]Node, 0, PageSize+2)
	rows := c.poolGroupLocked(section)
	title := fmt.Sprintf("%s (%d)", label, count)
	if !c.snap.ListsKnown {
		title = label
		children = append(children, disabledItem(key+".loading", "Pool list refreshing…"))
		return submenu(key, title, children...)
	}
	if len(rows) == 0 {
		children = append(children, disabledItem(key+".empty", "No "+strings.ToLower(label)+" exits"))
	} else {
		children = append(children, pagedNodes(key, rows, c.poolRowNode)...)
	}
	return submenu(key, title, children...)
}

func (c *Controller) poolRowNode(row PoolRow) Node {
	key := "pool.row." + stableKeyPart(string(row.ID))
	target := Target{ExitID: row.ID}
	selectable := !row.InsecureTLS && (row.Status == contract.RecordHealthy || row.Status == contract.RecordUnknown)
	children := make([]Node, 0, 4)
	selectNode := c.actionItem(key+".select", "Select exit", ActionPoolSelect, target)
	selectNode.Enabled = selectNode.Enabled && selectable
	children = append(children, selectNode)
	testNode := c.actionItem(key+".test", "Test tcping this exit", ActionPoolTCPing, target)
	testNode.Enabled = testNode.Enabled && selectable
	children = append(children, testNode)
	children = append(children, c.actionItem(key+".remove", "Remove", ActionPoolRemove, target))
	return submenu(key, poolRowLabel(row), children...)
}

func poolRowLabel(row PoolRow) string {
	name := row.DisplayName
	if name == "" {
		name = "exit " + shortID(string(row.ID))
	}
	label := fmt.Sprintf("%s · %s · %s", name, row.Protocol, row.Status)
	if row.DelayMS > 0 {
		label += fmt.Sprintf(" · %d ms", row.DelayMS)
	} else {
		label += " · tcping —"
	}
	if row.Reason != "" {
		label += " · " + row.Reason
	}
	return SanitizeLabel(label)
}

func (c *Controller) desktopMenuLocked(engine EngineState) Node {
	d := c.snap.Desktop
	children := []Node{disabledItem("desktop.status", desktopStatusLabel(d))}
	// The desktop proxy is an independent on/off axis (D51): one checkbox is
	// checked while RouteLatch's setting is applied and clicking it sets or
	// restores the previous values. The explicit restore/clear commands stay.
	applied := d.Applied && !d.Cleared && len(d.Conflict) == 0
	action := ActionDesktopSet
	if applied {
		action = ActionDesktopRestore
	}
	toggle := c.actionItem("desktop.toggle", "Desktop proxy (system settings)", action, Target{})
	toggle.Check = CheckCheckbox
	toggle.Checked = applied
	children = append(children, toggle)
	children = append(children, c.actionItem("desktop.refresh", "Refresh status", ActionDesktopRefresh, Target{}))
	children = append(children, c.actionItem("desktop.restore", "Restore previous settings…", ActionDesktopRestore, Target{}))
	children = append(children, c.actionItem("desktop.clear", "Clear without restoring…", ActionDesktopClear, Target{}))
	if reason := c.desktopClearBlockedReasonLocked(); reason != "" && c.snap.Desktop.Known && !c.snap.Desktop.Err {
		children = append(children, disabledItem("desktop.clear.reason", "Clear unavailable: "+reason))
	}
	if d.Err {
		children = append(children, disabledItem("desktop.reason", "Desktop proxy status could not be read; restore/keep is an explicit choice at Quit"))
	} else if d.Known && !d.Supported {
		children = append(children, disabledItem("desktop.reason", "This desktop environment is not supported; only GNOME and KDE are changed"))
	} else if d.Notice != "" {
		// The service notice explains unverifiable ownership or a changed
		// setting; showing only "applied" would present a stale marker as fact.
		children = append(children, disabledItem("desktop.notice", d.Notice))
	}
	return submenu("desktop", "Desktop proxy", children...)
}

// envProxyMenuLocked renders the system-wide proxy environment surface (D49):
// the derived status, the three exclusive mode radios, a read action and the
// read-only managed-file view. The files carry no value and no secret, and the
// submenu never claims coverage for already-running processes.
func (c *Controller) envProxyMenuLocked() Node {
	e := c.snap.ProxyEnv
	children := []Node{
		disabledItem("envproxy.status", envProxyStatusLabel(e)),
		disabledItem("envproxy.system", envProxySystemLabel(e)),
	}
	if e.SystemNotice != "" {
		children = append(children, disabledItem("envproxy.system.notice", e.SystemNotice))
	}
	if e.Known && !e.Err {
		children = append(children,
			c.actionItem("envproxy.system.action", "Install/repair package-manager proxy helper…", ActionEnvSystemSetup, Target{}),
			c.actionItem("envproxy.system.remove", "Remove package-manager proxy helper…", ActionEnvSystemUninstall, Target{}),
		)
		if reason := c.envSystemActionBlockedReasonLocked(ActionEnvSystemSetup); reason != "" {
			children = append(children, disabledItem("envproxy.system.reason", "Unavailable: "+reason))
		}
	}
	for _, mode := range contract.ProxyEnvModes() {
		children = append(children, c.envProxyModeNode(mode))
	}
	socks := c.actionItem("envproxy.socks", "SOCKS ALL_PROXY (socks5h)", ActionEnvSocks, Target{SOCKS: !e.SOCKS})
	socks.Check = CheckCheckbox
	socks.Checked = e.SOCKS
	children = append(children, socks)
	children = append(children, c.actionItem("envproxy.refresh", "Refresh status", ActionEnvRefresh, Target{}))
	children = append(children, envProxyFilesMenu(e))
	if reason := c.envModeBlockedReasonLocked(); reason != "" {
		children = append(children, disabledItem("envproxy.mode.reason", "Unavailable: "+reason))
	}
	return submenu("envproxy", "Env proxy", children...)
}

func (c *Controller) envProxyModeNode(mode contract.ProxyEnvMode) Node {
	n := c.actionItem("envproxy.mode."+string(mode), envProxyModeLabel(mode), ActionEnvSet, Target{ProxyEnvMode: mode})
	n.Check = CheckRadio
	if e := c.snap.ProxyEnv; e.Known && e.Mode.Effective() == mode {
		n.Checked = true
	}
	return n
}

func envProxySystemLabel(e EnvProxyView) string {
	switch {
	case e.Err:
		return "System package managers: status read failed"
	case !e.Known:
		return "System package managers: loading…"
	case !e.SystemInstalled:
		return "System package managers: helper not installed"
	case e.SystemApplied:
		return "System package managers: applied"
	default:
		return "System package managers: not applied"
	}
}

func envProxyModeLabel(mode contract.ProxyEnvMode) string {
	switch mode {
	case contract.ProxyEnvAuto:
		return "Follow desktop proxy"
	case contract.ProxyEnvOn:
		return "Always on"
	case contract.ProxyEnvOff:
		return "Off"
	default:
		return "Env mode " + string(mode)
	}
}

func envProxyStatusLabel(e EnvProxyView) string {
	switch {
	case e.Err:
		return "Env proxy: status read failed"
	case !e.Known:
		return "Env proxy: loading…"
	}
	label := "Env proxy: " + string(e.Mode.Effective())
	if e.Applied {
		label += " · applied"
	} else {
		label += " · not applied"
	}
	return SanitizeLabel(label)
}

// envProxyFilesMenu is the read-only managed-file view. Each row names the path,
// the scope and whether the file is present, ours and drifted; the notice row
// repeats the service's fixed explanation.
func envProxyFilesMenu(e EnvProxyView) Node {
	title := fmt.Sprintf("Files (%d)", len(e.Files))
	children := make([]Node, 0, len(e.Files)+2)
	if !e.Known {
		children = append(children, disabledItem("envproxy.files.unknown", "Managed files unknown"))
	} else if len(e.Files) == 0 {
		children = append(children, disabledItem("envproxy.files.empty", "No managed files"))
	} else {
		for i, f := range e.Files {
			children = append(children, disabledItem(fmt.Sprintf("envproxy.file.%d", i), envProxyFileLabel(f)))
		}
	}
	if e.Notice != "" {
		children = append(children, disabledItem("envproxy.notice", e.Notice))
	}
	return submenu("envproxy.files", title, children...)
}

func envProxyFileLabel(f EnvProxyFile) string {
	state := "unmanaged"
	switch {
	case f.Drifted:
		state = "drift"
	case !f.Present:
		state = "missing"
	case f.Managed:
		state = "managed"
	}
	label := state + " · " + f.Scope + " · " + f.Path
	return SanitizeLabel(label)
}

func desktopStatusLabel(d DesktopView) string {
	switch {
	case d.Err:
		return "Desktop proxy: unknown (status read failed)"
	case !d.Known:
		return "Desktop proxy: loading…"
	case !d.Supported:
		return "Desktop proxy: unsupported" + environmentSuffix(d)
	case d.Cleared && len(d.Conflict) == 0:
		return "Desktop proxy: cleared (disabled)" + environmentSuffix(d)
	case d.Applied || d.Cleared:
		label := "Desktop proxy: applied" + environmentSuffix(d)
		if len(d.Conflict) > 0 {
			label += " · conflict: " + strings.Join(d.Conflict, ", ")
		}
		return SanitizeLabel(label)
	default:
		return "Desktop proxy: not applied" + environmentSuffix(d)
	}
}

func environmentSuffix(d DesktopView) string {
	if d.Environment == "" {
		return ""
	}
	return " (" + d.Environment + ")"
}

func (c *Controller) diagnosticsMenuLocked(engine EngineState) Node {
	children := make([]Node, 0, 8)
	children = append(children, c.actionItem("diagnostics.doctor", "Run doctor", ActionDoctor, Target{}))
	children = append(children, c.actionItem("diagnostics.diagnose", "Diagnose destination…", ActionDiagnose, Target{}))
	if reason := c.diagnoseActionBlockedReasonLocked(); reason != "" {
		children = append(children, disabledItem("diagnostics.diagnose.reason", "Diagnose unavailable: "+reason))
	}

	results := make([]Node, 0, len(c.snap.Doctor)+1)
	if len(c.snap.Doctor) == 0 {
		results = append(results, disabledItem("diagnostics.results.empty", "No doctor results yet"))
	} else {
		for i, ch := range c.snap.Doctor {
			label := fmt.Sprintf("[%s] %s: %s", ch.Status, ch.Name, ch.Detail)
			results = append(results, disabledItem(fmt.Sprintf("diagnostics.check.%d", i), label))
		}
	}
	children = append(children, submenu("diagnostics.results", "Doctor results", results...))

	warnings := c.snap.Status.Warnings
	warnChildren := make([]Node, 0, len(warnings)+1)
	if len(warnings) == 0 {
		warnChildren = append(warnChildren, disabledItem("diagnostics.warnings.empty", "No warnings"))
	} else {
		for i, w := range warnings {
			warnChildren = append(warnChildren, disabledItem(fmt.Sprintf("diagnostics.warning.%d", i), w))
		}
	}
	children = append(children, submenu("diagnostics.warnings", fmt.Sprintf("Warnings (%d)", len(warnings)), warnChildren...))
	children = append(children, c.actionItem("diagnostics.logpath", "Show log path", ActionShowLogPath, Target{}))
	children = append(children, c.environmentMenu())
	return submenu("diagnostics", "Diagnostics", children...)
}

func (c *Controller) environmentMenu() Node {
	env := c.snap.Env
	children := make([]Node, 0, 5)
	if !env.Available {
		reason := "Environment unavailable"
		if env.Reason != "" {
			reason += " (" + env.Reason + ")"
		}
		children = append(children, disabledItem("diagnostics.env.unavailable", reason))
		return submenu("diagnostics.env", "Environment", children...)
	}
	for _, kv := range []struct{ key, value string }{
		{"HTTP_PROXY", env.HTTPProxy},
		{"HTTPS_PROXY", env.HTTPSProxy},
		{"ALL_PROXY", env.ALLProxy},
		{"NO_PROXY", env.NoProxy},
	} {
		children = append(children, disabledItem("diagnostics.env."+kv.key, kv.key+"="+kv.value))
	}
	return submenu("diagnostics.env", "Environment", children...)
}

func (c *Controller) dataMenuLocked() Node {
	children := []Node{
		c.actionItem("data.backup", "Back up state now", ActionBackup, Target{}),
		c.actionItem("data.restore", "Restore backup…", ActionRestore, Target{}),
	}
	return submenu("data", "Data", children...)
}

func (c *Controller) settingsMenuLocked() Node {
	autostartLabel := "Start at login: unavailable"
	if c.snap.Autostart.Known && !c.snap.Autostart.Err {
		if c.snap.Autostart.Enabled {
			autostartLabel = "Start at login: On"
		} else {
			autostartLabel = "Start at login: Off"
		}
	}
	autostart := c.actionItem("settings.autostart", autostartLabel, ActionAutostartToggle, Target{})
	// An independent toggle is always a checkbox, including the unavailable
	// state: the reason row explains why it cannot be clicked (D51).
	autostart.Check = CheckCheckbox
	if c.snap.Autostart.Enabled {
		autostart.Checked = true
	}
	children := []Node{autostart}
	if reason := c.autostartDisabledLocked(); reason != "" {
		children = append(children, disabledItem("settings.autostart.reason", "Start at login unavailable: "+reason))
	}

	children = append(children,
		c.settingsToggle("settings.updates.check", "Check for updates", "updates.check", c.snap.Config.UpdatesCheck),
		c.settingsToggle("settings.updates.auto_install", "Install updates automatically", "updates.auto_install", c.snap.Config.UpdatesAutoInstall),
		c.settingsToggle("settings.privacy.tls_fragment", "TLS fragmentation (stealth)", "privacy.tls_fragment", c.snap.Config.TLSFragment),
		c.settingsToggle("settings.udp.failover", "UDP failover", "udp_failover", c.snap.Config.UDPFailover),
	)
	children = append(children, c.advancedSettingsMenu())
	if e := c.snap.Status.Engine; e.Known {
		children = append(children, disabledItem("settings.engine.info", engineInfoLabel(e)))
		if e.Reason != "" {
			children = append(children, disabledItem("settings.engine.info.reason", "Engine reason: "+e.Reason))
		}
	}
	if !c.snap.Config.Known {
		children = append(children, disabledItem("settings.config.unavailable", "Settings unavailable: configuration was not read"))
	}
	if c.restartPending {
		children = append(children,
			disabledItem("settings.restart.notice", "Applies at the next engine start"),
			c.actionItem("settings.restart.apply", "Restart engine to apply", ActionRestartEngine, Target{}),
		)
	}

	configLabel := "Configuration unavailable"
	if c.snap.Config.Known {
		configLabel = fmt.Sprintf("HTTP %s · SOCKS %s · log %s", c.snap.Config.HTTPListen, c.snap.Config.SOCKSListen, c.snap.Config.LogLevel)
	}
	pathsLabel := "Data paths unavailable"
	if c.snap.Paths.State != "" || c.snap.Paths.Config != "" {
		pathsLabel = "State " + c.snap.Paths.State + " · config " + c.snap.Paths.Config
	}
	children = append(children,
		disabledItem("settings.config", configLabel),
		disabledItem("settings.paths", pathsLabel),
	)
	return submenu("settings", "Settings", children...)
}

// engineInfoLabel is the tooltip-safe Settings row for the engine this process
// actually runs. It makes a failed external gate visible without inventing a
// confirmation: mode, availability, failure kind and version only.
func engineInfoLabel(e EngineView) string {
	label := "Engine: " + firstNonEmpty(e.Mode, "unknown")
	if e.Available {
		label += " · available"
	} else {
		label += " · unavailable"
		if e.Failure != "" {
			label += " (" + e.Failure + ")"
		}
	}
	if e.Version != "" {
		label += " · " + e.Version
	}
	return label
}

// settingsToggle is one independent Settings checkbox. The target carries the
// exact config pair, so a click never parses its label. The engine row and its
// gate reason are separate fixed read-only rows.
func (c *Controller) settingsToggle(key, label, configKey string, checked bool) Node {
	value := "on"
	if checked {
		value = "off"
	}
	n := c.actionItem(key, label, ActionConfigSet, Target{ConfigKey: configKey, ConfigValue: value})
	n.Check = CheckCheckbox
	n.Checked = checked
	return n
}

// advancedSettingsMenu renders the remaining non-secret configuration keys.
// Values whose only effect is the next engine start keep the Settings restart
// notice visible through configNeedsRestart.
func (c *Controller) advancedSettingsMenu() Node {
	http := c.actionItem("settings.advanced.http_listen", "HTTP listener (applies at next engine start)…", ActionConfigSetValue, Target{ConfigKey: "http_listen"})
	socks := c.actionItem("settings.advanced.socks_listen", "SOCKS listener (applies at next engine start)…", ActionConfigSetValue, Target{ConfigKey: "socks_listen"})
	logLevels := []Node{}
	for _, lvl := range []struct{ value, label string }{
		{"debug", "Debug"}, {"info", "Info"}, {"warning", "Warning"}, {"error", "Error"}, {"none", "None"},
	} {
		n := c.actionItem("settings.advanced.log_level."+lvl.value, lvl.label, ActionConfigSet,
			Target{ConfigKey: "log_level", ConfigValue: lvl.value})
		n.Check = CheckRadio
		n.Checked = strings.EqualFold(c.snap.Config.LogLevel, lvl.value)
		logLevels = append(logLevels, n)
	}
	diagEnabled := "true"
	if c.snap.Config.DiagnosticsEnabled {
		diagEnabled = "false"
	}
	diagCheck := c.actionItem("settings.advanced.diagnostics.enabled", "Diagnostics enabled", ActionConfigSet,
		Target{ConfigKey: "diagnostics.enabled", ConfigValue: diagEnabled})
	diagCheck.Check = CheckCheckbox
	diagCheck.Checked = c.snap.Config.DiagnosticsEnabled
	diagState := fmt.Sprintf("Queue limit %d · max concurrent %d · retention %d days",
		c.snap.Config.DiagnosticsQueueLimit, c.snap.Config.DiagnosticsMaxConcurrent, c.snap.Config.DiagnosticsRetentionDays)
	targets := "none"
	if n := len(c.snap.Config.ProbesTargets); n > 0 {
		targets = fmt.Sprintf("%d configured", n)
	}
	probeState := fmt.Sprintf("Targets: %s · timeout %d ms · cooldown %d–%d s",
		targets, c.snap.Config.ProbesTimeoutMS, c.snap.Config.ProbesCooldownBase, c.snap.Config.ProbesCooldownMax)
	diagnostics := []Node{}
	if c.snap.Config.Known {
		diagnostics = append(diagnostics, disabledItem("settings.advanced.diagnostics.state", diagState))
	}
	diagnostics = append(diagnostics, diagCheck,
		c.actionItem("settings.advanced.diagnostics.queue_limit", "Queue limit…", ActionConfigSetValue, Target{ConfigKey: "diagnostics.queue_limit"}),
		c.actionItem("settings.advanced.diagnostics.max_concurrent", "Max concurrent…", ActionConfigSetValue, Target{ConfigKey: "diagnostics.max_concurrent"}),
		c.actionItem("settings.advanced.diagnostics.retention_days", "Retention days…", ActionConfigSetValue, Target{ConfigKey: "diagnostics.retention_days"}),
	)
	probesChildren := []Node{}
	if c.snap.Config.Known {
		probesChildren = append(probesChildren, disabledItem("settings.advanced.probes.state", probeState))
	}
	probesChildren = append(probesChildren,
		c.actionItem("settings.advanced.probes.targets", "Probe targets…", ActionConfigSetValue, Target{ConfigKey: "probes.targets"}),
		c.actionItem("settings.advanced.probes.timeout_ms", "Probe timeout (ms)…", ActionConfigSetValue, Target{ConfigKey: "probes.timeout_ms"}),
		c.actionItem("settings.advanced.probes.cooldown_base", "Cooldown base (s)…", ActionConfigSetValue, Target{ConfigKey: "probes.cooldown_base"}),
		c.actionItem("settings.advanced.probes.cooldown_max", "Cooldown max (s)…", ActionConfigSetValue, Target{ConfigKey: "probes.cooldown_max"}),
	)
	return submenu("settings.advanced", "Advanced configuration",
		http,
		socks,
		submenu("settings.advanced.log_level", "Log level", logLevels...),
		submenu("settings.advanced.diagnostics", "Diagnostics", diagnostics...),
		submenu("settings.advanced.probes", "Probes", probesChildren...),
	)
}

// updateAvailableLabelLocked is the short root indication. It appears only
// when a completed check found one or more offered updates; an in-flight check
// or an error never claims an update exists.
func (c *Controller) updateAvailableLabelLocked() string {
	u := c.snap.Status.Update
	if !c.snap.Status.Known || !u.Known || u.Checking {
		return ""
	}
	var names []string
	for _, row := range u.Engines {
		if row.UpdateAvailable && row.Error == "" {
			names = append(names, row.Engine)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return SanitizeLabel("Update available · " + strings.Join(names, ", "))
}

func (c *Controller) updatesMenuLocked() Node {
	u := c.snap.Status.Update
	children := make([]Node, 0, len(u.Engines)+6)
	if !c.snap.Status.Known || !u.Known {
		children = append(children, disabledItem("updates.status", "Update status unavailable"))
	} else {
		for _, row := range u.Engines {
			children = append(children, disabledItem("updates.engine."+stableKeyPart(row.Engine), updateEngineLabel(row, u.Checking)))
		}
	}
	children = append(children, c.actionItem("updates.check", "Check for updates now", ActionUpdateCheck, Target{}))
	if c.snap.Status.Known && u.Known {
		for _, row := range u.Engines {
			if !row.UpdateAvailable || row.Error != "" || u.Checking {
				continue
			}
			label := "Install " + row.Engine + " update"
			if row.Engine != updateEngineXray && row.Engine != updateEngineSingBox {
				label = "Install engine update"
			}
			children = append(children, c.actionItem(
				"updates.install."+stableKeyPart(row.Engine), label, ActionUpdateInstall,
				Target{UpdateEngine: row.Engine}))
		}
	}
	children = append(children,
		c.actionItem("updates.install-fixed.xray", "Install/update xray", ActionUpdateInstall,
			Target{UpdateEngine: updateEngineXray, UpdateAny: true}),
		c.actionItem("updates.install-fixed.sing-box", "Install/update sing-box", ActionUpdateInstall,
			Target{UpdateEngine: updateEngineSingBox, UpdateAny: true}),
	)
	if c.restartPending {
		children = append(children, c.actionItem("updates.restart", "Restart engine to apply", ActionRestartEngine, Target{}))
	}
	return submenu("updates", "Updates", children...)
}

func updateEngineLabel(row UpdateEngine, checking bool) string {
	name := row.Engine
	if name == "" {
		name = "engine"
	}
	var label string
	switch {
	case row.Error != "":
		reason := redactUpdateReason(row.Error)
		if reason == "" {
			reason = "check failed"
		}
		return SanitizeLabel(name + " · error: " + reason)
	case checking:
		return SanitizeLabel(name + " · checking…")
	case !row.Installed && row.Current == "":
		return SanitizeLabel(name + " · optional, not installed")
	case row.UpdateAvailable && row.Latest != "" && row.Current != "":
		label = name + " · " + row.Current + " → " + row.Latest
	case row.Current != "" && row.Latest != "" && row.Current != row.Latest:
		// A row that is not flagged as an update must still not claim "up to
		// date" when the running version differs from the known latest.
		label = name + " · " + row.Current + " → " + row.Latest
	case row.Current != "" && row.Latest != "":
		label = name + " · up to date"
	case row.Current != "":
		label = name + " · " + row.Current
	case row.Latest != "":
		label = name + " · " + row.Latest + " available"
	default:
		label = name + " · status unknown"
	}
	if row.InstalledVersion != "" && row.InstalledVersion != row.Current {
		// The managed install is separate from the binary the engine runs, for
		// example while ROUTELATCH_XRAY_EXEC overrides it.
		label += " · installed " + row.InstalledVersion + " (not running)"
	}
	return SanitizeLabel(label)
}

func (c *Controller) privacyMenuLocked() Node {
	tunReason := c.macActionBlockedReasonLocked()
	children := []Node{
		c.actionItem("privacy.mac.status", "Show MAC status", ActionMACStatus, Target{}),
		c.actionItem("privacy.mac.stable", "Randomize MAC (stable per network)", ActionMACApply, Target{MACMode: macModeStable}),
		c.actionItem("privacy.mac.random", "Randomize MAC (random each connect)", ActionMACApply, Target{MACMode: macModeRandom}),
		c.actionItem("privacy.mac.revert", "Restore previous MAC", ActionMACRevert, Target{}),
		c.actionItem("privacy.mac.reset", "Forget MAC change record", ActionMACReset, Target{}),
	}
	if m := c.snap.MAC; m.Known {
		children = append(children, disabledItem("privacy.mac.preview", macPreviewLabel(m)))
	}
	if tunReason != "" {
		children = append(children, disabledItem("privacy.mac.reason", "MAC change unavailable: "+tunReason))
	}
	if tunReason == "TUN must be off" {
		children = append(children, c.actionItem("privacy.mac.tun-off", "Turn off TUN to change MAC", ActionTunDisable, Target{}))
	}
	return submenu("privacy", "Privacy", children...)
}

func macPreviewLabel(m MACView) string {
	label := "MAC: " + firstNonEmpty(m.Profile, "profile unknown")
	if m.Device != "" {
		label += " · " + m.Device
	}
	if m.LiveMAC != "" {
		label += " · live " + m.LiveMAC
	}
	if m.ProfileRandomizes {
		label += " · randomized"
	}
	if !m.CanModify {
		label += " · read-only permission"
	}
	return SanitizeLabel(label)
}

// advancedMenuLocked renders the process-level actions.
func (c *Controller) advancedMenuLocked() Node {
	children := []Node{
		c.actionItem("advanced.restart", "Restart engine", ActionRestartEngine, Target{}),
		c.actionItem("advanced.terminal", "Terminal menu…", ActionTerminalMenu, Target{}),
	}
	if warning := c.desktopCutWarningLocked(); warning != "" {
		children = append(children, disabledItem("advanced.restart.warning", warning))
	}
	return submenu("advanced", "Advanced", children...)
}

func (c *Controller) quitMenuLocked() Node {
	children := make([]Node, 0, 4)
	appliedOrUnknown := c.desktopAppliedOrUnknownLocked()
	quit := c.actionItem("quit.now", "Quit RouteLatch", ActionQuit, Target{})
	if appliedOrUnknown {
		quit.Visible = false
	}
	children = append(children, quit)
	if appliedOrUnknown {
		children = append(children,
			c.actionItem("quit.restore", "Restore desktop proxy and quit", ActionQuitRestoreDesktop, Target{}),
			c.actionItem("quit.keep", "Quit and keep desktop proxy (internet may stay broken)", ActionQuitKeepDesktop, Target{}),
		)
		if c.snap.Desktop.Err || !c.snap.Desktop.Known {
			children = append(children, disabledItem("quit.warning", "Desktop proxy status is unknown; keeping it may leave the connection broken"))
		} else if c.snap.Desktop.Applied {
			children = append(children, disabledItem("quit.warning", "Desktop proxy stays applied if you keep it"))
		}
	}
	return submenu("quit", "Quit", children...)
}

// pagedNodes renders the first page of rows and, when there are more, one
// submenu at the end whose children are the next page followed by another
// submenu, recursively. The host closes the menu on every click, so this keeps
// page navigation inside the open menu instead of Previous/Next actions that
// would reopen it.
func pagedNodes[T any](prefix string, rows []T, render func(T) Node) []Node {
	if len(rows) == 0 {
		return nil
	}
	pages := (len(rows) + PageSize - 1) / PageSize
	out := renderPage(rows, 1, render)
	if pages > 1 {
		out = append(out, morePages(prefix, rows, 2, pages, render))
	}
	return out
}

func renderPage[T any](rows []T, page int, render func(T) Node) []Node {
	start := (page - 1) * PageSize
	end := start + PageSize
	if start < 0 {
		start = 0
	}
	if start > len(rows) {
		start = len(rows)
	}
	if end > len(rows) {
		end = len(rows)
	}
	out := make([]Node, 0, end-start)
	for _, row := range rows[start:end] {
		out = append(out, render(row))
	}
	return out
}

func morePages[T any](prefix string, rows []T, page, pages int, render func(T) Node) Node {
	key := fmt.Sprintf("%s.page.%d", prefix, page)
	children := renderPage(rows, page, render)
	if page < pages {
		children = append(children, morePages(key, rows, page+1, pages, render))
	}
	return submenu(key, fmt.Sprintf("Page %d/%d", page, pages), children...)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
