package trayui

import (
	"encoding/json"
	"net"
	"strconv"
	"time"

	"routelatch/internal/autostart"
	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// EngineState is the single state the menu shows for the engine. Ready and
// Stopped are valid service states; Starting is a transition; Unavailable
// means the management socket did not answer; Restarting is the supervisor
// event overlay and is never inferred from a stale status (docs/contracts.md
// §7.3, §7.5).
type EngineState int

const (
	EngineLoading EngineState = iota
	EngineReady
	EngineStarting
	EngineStopped
	EngineUnavailable
	EngineRestarting
)

func (s EngineState) String() string {
	switch s {
	case EngineLoading:
		return "loading"
	case EngineReady:
		return "ready"
	case EngineStarting:
		return "starting"
	case EngineStopped:
		return "stopped"
	case EngineUnavailable:
		return "unavailable"
	case EngineRestarting:
		return "restarting"
	default:
		return "unknown"
	}
}

// Snapshot is the typed, display-ready copy of everything the menu renders.
// Dynamic text is already sanitized; no credentials or share links are kept.
// A Snapshot returned by Controller.Snapshot is a deep copy.
type Snapshot struct {
	Engine       EngineState
	EngineDetail string // a safe kind such as "timeout" or "unavailable"
	Status       Status
	Rules        []Rule
	Bypass       []Rule
	Pool         PoolView
	Proposals    []Proposal
	Rejected     []Rejection
	Desktop      DesktopView
	Autostart    AutostartView
	Env          EnvView
	ProxyEnv     EnvProxyView
	Config       ConfigView
	Paths        Paths
	Doctor       []Check
	// MAC is the last on-demand `mac.status` preview. It is empty until the
	// user asks, because reading it may need nmcli; the menu never polls it.
	MAC MACView
	// ListsKnown is false after a status/list failure or before the first list
	// read. The menu then says the lists are refreshing instead of presenting
	// an empty list as current (§7.3).
	ListsKnown bool

	// LoadedAt is diagnostic only; it is excluded from fingerprints so a poll
	// that returned identical data never rebuilds the menu.
	LoadedAt time.Time
}

// Status is the menu subset of `status`.
type Status struct {
	// Known is false before the first successful status read and while the
	// management socket is unavailable. Counters and additive objects are then
	// unknown, not zero.
	Known         bool
	Ready         bool
	ListenersOpen bool
	Mode          contract.Mode
	PolicyVersion contract.PolicyVersion
	SelectedExit  contract.ExitID
	// ResumeRequiresRestart is nil for an older payload without the field. Nil
	// means unknown and is treated conservatively by the stopped menu.
	ResumeRequiresRestart *bool
	Pool                  PoolStatus
	ConnectionsOpen       int
	DiagnosticsEnabled    bool
	// PendingProposals is the additive status.diagnostics.pending_proposals
	// count when Known is true. Unknown is an older payload without the key;
	// the tray then waits for the regular list poll instead of guessing.
	PendingProposals      int
	PendingProposalsKnown bool
	// UDPMode is the configured UDP proxy preference (the wish), not proof of
	// the applied route. Empty means the payload did not carry it.
	UDPMode contract.UDPMode
	// Tun is the additive status.tun object. Known=false means the engine did
	// not send it (an older payload) and must be treated as unknown, not off
	// (docs/contracts.md §10.2).
	Tun TunView
	// DNS is the authoritative status.dns object (D80, docs/contracts.md
	// §12.5). Known=false means an older payload omitted the key; the menu then
	// says unknown instead of claiming direct. It never carries the resolver URL.
	DNS DNSView
	// Engine is the additive status.engine object: the mode this process
	// actually runs (external) and the fixed reason when unavailable.
	Engine EngineView
	// Update is the additive status.update object. It is local-only except for
	// the last explicit/automatic check result. Known=false means the running
	// service did not report the object at all.
	Update   UpdateView
	Warnings []string
}

// EngineView is the display-ready copy of status.engine. Every string is
// bounded and sanitized because it still crosses the untrusted status
// boundary.
type EngineView struct {
	Known     bool
	Mode      string
	Available bool
	Healthy   bool
	Version   string
	Failure   string
	Reason    string
}

// UpdateEngine is one engine row of status.update.
type UpdateEngine struct {
	Engine               string
	Current              string
	Latest               string
	UpdateAvailable      bool
	Kind                 string
	Installed            bool
	InstalledVersion     string
	InstalledPath        string
	Error                string
	ConfirmationRequired bool
	Reason               string
}

// UpdateView is the menu subset of status.update. It never performs network
// I/O; Checking is the service's in-flight check state.
type UpdateView struct {
	Known       bool
	Enabled     bool
	AutoInstall bool
	Checking    bool
	CheckedAt   string
	Engines     []UpdateEngine
}

// TunView is the display-ready copy of status.tun. It never carries a
// destination, domain, URL or credential (D21); Interface and Detail are
// sanitized because status fields are still untrusted input at this boundary.
type TunView struct {
	Known     bool
	Desired   bool
	State     contract.TunState
	Interface string
	Since     time.Time
	DNS       contract.TunDNSMode
	UDP       contract.TunUDPMode
	IPv6      bool
	Helper    contract.TunHelper
	LastError contract.TunReason
	Detail    string
	// Warnings are the known TUN warning identifiers emitted by status. The
	// raw status warnings stay in Status.Warnings for Diagnostics; this copy is
	// the coverage-only view and drops unknown identifiers.
	Warnings []contract.TunWarning
	// WarningsKnown is true only when Warnings came from a status response. A
	// TUN action response carries no warning set, so the menu must say
	// "refreshing" until the next status read instead of claiming zero.
	WarningsKnown bool
}

// DNSView is the display-ready copy of status.dns. Desired/Actual/State/
// Resolver are fixed contract enums: an unknown actual is normalized to
// unavailable, never direct, and the resolver is a classification, never the
// user-supplied URL (D21, docs/contracts.md §12.5).
type DNSView struct {
	Known     bool
	Desired   contract.DNSMode
	Actual    contract.DNSActual
	State     contract.DNSState
	Resolver  contract.DNSResolverState
	Since     time.Time
	LastError contract.DNSReason
}

// PoolStatus is the menu view of status.pool. The counters come from the
// status read, not the paginated pool list; ActiveExit and Alert are additive
// status fields (active_exit, alert) that an older payload omits.
type PoolStatus struct {
	PoolCounts
	// ActiveExit is the exit the pool path uses now, or empty before the
	// first automatic choice. It is an opaque ID, never a server or URL.
	ActiveExit contract.ExitID
	Alert      PoolAlert
}

// PoolAlert is the pool-availability guardian state. Active is true in
// targeted or all-proxy while no exit is usable (D48) or none is healthy
// (D70); the service never sets it in all-direct or stopped. Since and
// NextRetryAt are parsed timestamps, so a malformed value becomes the zero time
// instead of free text.
type PoolAlert struct {
	Active      bool
	Reason      contract.PoolAlertReason
	Since       time.Time
	Retrying    bool
	NextRetryAt time.Time
}

// alertReasonFromStatus fills the reason for an older payload that has
// alert.active but no reason key. Such a service only alerted on zero usable.
func alertReasonFromStatus(active bool, reason contract.PoolAlertReason, usable int) contract.PoolAlertReason {
	if !active {
		return ""
	}
	switch reason {
	case contract.PoolAlertNoUsable, contract.PoolAlertNoHealthy:
		return reason
	}
	if usable == 0 {
		return contract.PoolAlertNoUsable
	}
	return contract.PoolAlertNoHealthy
}

// PoolCounts mirrors the documented status/list counters.
type PoolCounts struct {
	Total       int
	Usable      int
	Healthy     int
	Cooling     int
	Unknown     int
	Unsupported int
	Invalid     int
}

// Rule is one destination entry rendered by the menu; the same shape renders
// approved rules and direct-bypass entries. Operand is host, addr or prefix;
// Details keeps the added time and a sanitized note.
type Rule struct {
	ID      contract.RuleID
	Kind    contract.RuleKind
	Operand string
	Note    string
	Origin  contract.RuleOrigin
	AddedAt time.Time
}

// PoolView is the complete `pool list` view (all pages, because the tray pages
// locally) plus the service counters and the `pool sources` summary.
type PoolView struct {
	Rows      []PoolRow
	Sources   []PoolSource
	Counts    PoolCounts
	Truncated bool
}

// PoolSource is one configured import source. It deliberately carries no
// origin (a file path or subscription URL is secret-bearing) and no label; the
// menu identifies it by its opaque ID, kind and record count.
type PoolSource struct {
	ID      contract.SourceID
	Kind    contract.SourceKind
	OK      bool
	Records int
	Error   string
}

// PoolRow is one exit. Server, credentials and share links are deliberately
// not stored: the menu only needs the sanitized display name and status.
type PoolRow struct {
	ID          contract.ExitID
	Status      contract.RecordStatus
	Reason      string
	DisplayName string
	Protocol    contract.Protocol
	InsecureTLS bool
	// DelayMS is the exit's measured delay: the last successful endpoint
	// TCP/TLS round trip, or the egress EWMA when that is the only sample.
	// Zero means no measurement yet.
	DelayMS int64
	// Reachable marks endpoint evidence without egress proof. It is a display
	// view, never a health claim.
	Reachable bool
}

// Proposal is one pending or decided diagnostic proposal. Destination is a
// live in-memory view only; the separate Rejection list holds the explicit
// persisted permanent rejections (D92, D21 exception).
type Proposal struct {
	ID          contract.ProposalID
	Kind        contract.ProposalKind
	RuleID      contract.RuleID
	Destination string
	Status      contract.ProposalStatus
	ExpiresAt   time.Time
	Note        string
	// SuffixOK is true only for a route proposal whose destination is a
	// hostname, so "Accept as domain suffix" can be offered.
	SuffixOK bool
	// Suffix is the registrable domain the service would approve for that
	// action. It is a display hint; an empty value still offers the action.
	Suffix string
	// DestinationRedacted marks a proposal whose destination became a pool exit
	// endpoint. Its address is hidden, Accept is withheld for a route proposal,
	// and only Recheck and Reject remain available for it; an unroute suggestion
	// keeps Accept because accepting it only removes a rule (D65).
	DestinationRedacted bool
}

// Rejection is one persisted permanent proposal rejection (D92). Destination
// comes from the explicit user list in state (never logs/status) and keeps the
// pool-endpoint redaction; it is displayed only inside the Proposals menu.
type Rejection struct {
	ID                  contract.ProposalID
	Kind                contract.ProposalKind
	RuleID              contract.RuleID
	Destination         string
	RejectedAt          time.Time
	Note                string
	DestinationRedacted bool
}

// DesktopView is the desktop-proxy state. Known=false with Err=true means the
// last read failed; Quit then uses the explicit restore/keep choices instead
// of claiming the setting is absent.
type DesktopView struct {
	Known        bool
	Err          bool
	Supported    bool
	Applied      bool
	Cleared      bool
	PreviousSet  bool
	Environment  string
	Conflict     []string
	Notice       string
	Restored     []string
	UserModified []string
	Failed       []string
}

// AutostartView is the local XDG autostart state. Conflict carries the
// service-vs-autostart conflict reason from autostart.Manager.
type AutostartView struct {
	Known          bool
	Err            bool
	Enabled        bool
	Managed        bool
	TrayAvailable  bool
	PIDFDAvailable bool
	Conflict       string
	Path           string
}

// EnvView is the launcher environment. Available=false is normal in stopped
// mode, where the env operation has no listener to describe.
type EnvView struct {
	Available  bool
	Reason     string
	HTTPProxy  string
	HTTPSProxy string
	ALLProxy   string
	NoProxy    string
}

// EnvProxyView is the system-wide proxy environment surface (D49). Mode is the
// persisted wish, Applied is derived from the managed files, and Files carries
// only the app-owned paths and their ownership/drift state. No value and no
// secret is kept here.
type EnvProxyView struct {
	Known           bool
	Err             bool
	Mode            contract.ProxyEnvMode
	FollowDesktop   bool
	SOCKS           bool
	Applied         bool
	AppliedAt       string
	DesktopApplied  bool
	Files           []EnvProxyFile
	SystemInstalled bool
	SystemApplied   bool
	SystemNotice    string
	Notice          string
}

// EnvProxyFile is one managed proxy-environment path. Path and Scope are
// sanitized; the file contents are never part of the payload.
type EnvProxyFile struct {
	Path    string
	Scope   string
	Present bool
	Managed bool
	Drifted bool
}

// MACView is the display-ready, on-demand MAC preview. It keeps only the
// profile labels and addresses the user asked to see; nothing is persisted.
type MACView struct {
	Known             bool
	Profile           string
	Device            string
	ClonedMAC         string
	LiveMAC           string
	PermanentMAC      string
	ProfileRandomizes bool
	SystemRandomizes  bool
	CanModify         bool
}

// ConfigView is the three-field configuration summary the contract allows,
// plus the independent settings switches added by D73-D76 and the D91 advanced
// non-secret diagnostics/probe values. The DNS resolver URL and server name are
// never stored here (D21).
type ConfigView struct {
	Known       bool
	HTTPListen  string
	SOCKSListen string
	LogLevel    string

	UpdatesCheck       bool
	UpdatesAutoInstall bool
	TLSFragment        bool
	UDPFailover        bool

	DiagnosticsEnabled       bool
	DiagnosticsQueueLimit    int
	DiagnosticsMaxConcurrent int
	DiagnosticsRetentionDays int
	ProbesTargets            []string
	ProbesTimeoutMS          int
	ProbesCooldownBase       int
	ProbesCooldownMax        int
}

// Paths are the config/data locations shown in Settings and used for the log
// path notification. All values are sanitized before display.
type Paths struct {
	Config string
	State  string
	Socket string
	Log    string
}

// Check is one sanitized `doctor` result.
type Check struct {
	Name   string
	Status string
	Detail string
	Fix    string
}

// decodeData round-trips one success envelope payload into a typed value. A
// control.Client returns map[string]any while an in-process server may return
// a typed value; both decode identically through JSON.
func decodeData(env contract.Envelope, out any) error {
	if env.Data == nil {
		return &EnvelopeError{Kind: contract.Internal, Message: "management response has no data"}
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return &EnvelopeError{Kind: contract.Internal, Message: "management response cannot be decoded"}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &EnvelopeError{Kind: contract.Internal, Message: "management response does not match the documented payload"}
	}
	return nil
}

func statusFromData(d control.StatusData) Status {
	warnings := make([]string, 0, len(d.Warnings))
	for _, w := range d.Warnings {
		if clean := SanitizeHeader(w); clean != "" {
			warnings = append(warnings, clean)
		}
	}
	tun := TunView{}
	if d.Tun != nil {
		tun = tunFromStatus(*d.Tun)
		tun.Warnings = tunWarningsFromStatus(d.Warnings)
		tun.WarningsKnown = true
	}
	dns := DNSView{}
	if dnsKnown(d.DNS) {
		dns = dnsFromStatus(d.DNS)
	}
	engine := EngineView{}
	if mode := SanitizeLabel(d.Engine.Mode); mode != "" {
		engine = EngineView{
			Known:     true,
			Mode:      mode,
			Available: d.Engine.Available,
			Healthy:   d.Engine.Healthy,
			Version:   SanitizeLabel(d.Engine.Version),
			Failure:   SanitizeLabel(d.Engine.Failure),
			Reason:    SanitizeLabel(d.Engine.Reason),
		}
	}
	pendingProposals, pendingProposalsKnown := 0, false
	if d.Diagnostics.PendingProposals != nil {
		pendingProposals, pendingProposalsKnown = *d.Diagnostics.PendingProposals, true
	}
	return Status{
		Known:                 true,
		Ready:                 d.Ready,
		ListenersOpen:         d.ListenersOpen,
		Mode:                  d.Mode,
		PolicyVersion:         d.PolicyVersion,
		SelectedExit:          d.SelectedExit,
		ResumeRequiresRestart: d.ResumeRequiresRestart,
		Pool: PoolStatus{
			PoolCounts: PoolCounts{
				Total: d.Pool.Total, Usable: d.Pool.Usable, Healthy: d.Pool.Healthy, Cooling: d.Pool.Cooling,
			},
			ActiveExit: contract.ExitID(SanitizeLabel(string(d.Pool.ActiveExit))),
			Alert: PoolAlert{
				Active:      d.Pool.Alert.Active,
				Reason:      alertReasonFromStatus(d.Pool.Alert.Active, d.Pool.Alert.Reason, d.Pool.Usable),
				Since:       alertInstant(d.Pool.Alert.Since),
				Retrying:    d.Pool.Alert.Retrying,
				NextRetryAt: alertInstant(d.Pool.Alert.NextRetryAt),
			},
		},
		ConnectionsOpen:       d.Connections.Open,
		DiagnosticsEnabled:    d.Diagnostics.Enabled,
		PendingProposals:      pendingProposals,
		PendingProposalsKnown: pendingProposalsKnown,
		UDPMode:               d.UDPMode,
		Tun:                   tun,
		DNS:                   dns,
		Engine:                engine,
		Update:                updateFromData(d.Update),
		Warnings:              warnings,
	}
}

// updateFromData copies status.update. The engine list is the only reliable
// "object present" signal; older payloads omit the key entirely.
func updateFromData(d control.UpdateStatusData) UpdateView {
	out := UpdateView{
		Enabled:     d.Enabled,
		AutoInstall: d.AutoInstall,
		Checking:    d.Checking,
		CheckedAt:   SanitizeLabel(d.CheckedAt),
	}
	for _, e := range d.Engines {
		out.Engines = append(out.Engines, UpdateEngine{
			Engine:               SanitizeLabel(string(e.Engine)),
			Current:              SanitizeLabel(e.Current),
			Latest:               SanitizeLabel(e.Latest),
			UpdateAvailable:      e.UpdateAvailable,
			Kind:                 SanitizeLabel(e.Kind),
			Installed:            e.Installed,
			InstalledVersion:     SanitizeLabel(e.InstalledVersion),
			InstalledPath:        SanitizeHeader(e.InstalledPath),
			Error:                SanitizeLabel(e.Error),
			ConfirmationRequired: e.ConfirmationRequired,
			Reason:               SanitizeLabel(e.Reason),
		})
	}
	out.Known = len(out.Engines) > 0 || d.Enabled || d.AutoInstall || d.Checking || out.CheckedAt != ""
	return out
}

// alertInstant parses one documented RFC3339 instant. An absent or malformed
// value is the zero time: the menu never renders the raw string.
func alertInstant(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// tunFromStatus copies the wire object into the menu view. The runtime enums
// are kept verbatim: the controller does not invent a second TUN state model,
// and an unknown value still renders as an explicit unknown state.
func tunFromStatus(st contract.TunStatus) TunView {
	return TunView{
		Known:     true,
		Desired:   st.Desired,
		State:     st.State,
		Interface: tunInterfaceName(st.Interface),
		Since:     st.Since,
		DNS:       st.DNS,
		UDP:       st.UDP,
		IPv6:      st.IPv6,
		Helper:    st.Helper,
		LastError: st.LastError,
		Detail:    SanitizeLabel(st.Detail),
	}
}

// dnsKnown distinguishes a reported status.dns object from an older payload
// that omitted the key. New services always emit the full enum set; any
// present documented field proves the object exists.
func dnsKnown(st contract.DNSStatus) bool {
	return st.Desired.Valid() || st.Actual.Valid() || st.State.Valid() || st.Resolver.Valid() ||
		st.LastError.Valid()
}

// dnsFromStatus normalizes the wire object into the bounded menu view. The
// normalization maps an unknown actual to unavailable (never direct) and
// strips any non-fixed last_error text, so no URL or free-form text can enter
// a tray label (docs/contracts.md §12.5).
func dnsFromStatus(st contract.DNSStatus) DNSView {
	st = contract.NormalizeDNSStatus(st)
	return DNSView{
		Known:     true,
		Desired:   st.Desired,
		Actual:    st.Actual,
		State:     st.State,
		Resolver:  st.Resolver,
		Since:     st.Since,
		LastError: st.LastError,
	}
}

// tunInterfaceName keeps only a Linux interface-name-shaped value. The field is
// a local interface, never a destination, and this also stops a malformed
// runtime from smuggling arbitrary text (including a URL) into a label.
func tunInterfaceName(s string) string {
	if s == "" || len(s) > 15 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return ""
	}
	return s
}

// tunWarningsFromStatus keeps only the documented warning identifiers. A
// status string that is not one of them belongs to the general warnings list,
// not the coverage view; dropping unknown text also keeps arbitrary server
// text out of the coverage labels (D21).
func tunWarningsFromStatus(warnings []string) []contract.TunWarning {
	var out []contract.TunWarning
	for _, raw := range warnings {
		switch w := contract.TunWarning(raw); w {
		case contract.TunWarningDNSDirect, contract.TunWarningUDPBlocked,
			contract.TunWarningHelperMissing, contract.TunWarningServiceUnavailable,
			contract.TunWarningDomainUnavailable, contract.TunWarningDesktopProxyOverlap,
			contract.TunWarningAllDirect, contract.TunWarningConflict:
			out = append(out, w)
		}
	}
	return out
}

func rulesFromData(d control.RulesListData) []Rule {
	return ruleViewsFromData(d.Rules)
}

func bypassFromData(d control.BypassListData) []Rule {
	return ruleViewsFromData(d.Bypass)
}

func ruleViewsFromData(views []control.RuleView) []Rule {
	out := make([]Rule, 0, len(views))
	for _, r := range views {
		out = append(out, Rule{
			ID:      r.ID,
			Kind:    r.Kind,
			Operand: SanitizeHeader(ruleOperand(r)),
			Note:    SanitizeHeader(r.Note),
			Origin:  r.Origin,
			AddedAt: r.AddedAt,
		})
	}
	// The service already returns entries newest first, so the menu preserves
	// that order instead of reversing it a second time (docs/contracts.md
	// §7.3).
	return out
}

func ruleOperand(r control.RuleView) string {
	switch {
	case r.Host != "":
		return r.Host
	case r.Addr != "":
		return r.Addr
	case r.Prefix != "":
		return r.Prefix
	case r.ID != "":
		return string(r.ID)
	default:
		return "rule"
	}
}

func poolFromData(d control.PoolListData) PoolView {
	rows := make([]PoolRow, 0, len(d.Records))
	for _, r := range d.Records {
		delay := int64(0)
		reachable := false
		if r.Health != nil {
			delay = r.Health.TransportLatencyMS
			if delay == 0 && r.Status == contract.RecordHealthy {
				delay = r.Health.EWMALatencyMS
			}
			reachable = r.Status == contract.RecordUnknown &&
				!r.Health.TransportSuccessAt.IsZero()
		}
		rows = append(rows, PoolRow{
			ID:          contract.ExitID(r.ID),
			Status:      r.Status,
			Reason:      SanitizeLabel(r.Reason),
			DisplayName: SanitizeLabel(r.DisplayName),
			Protocol:    r.Protocol,
			InsecureTLS: r.InsecureTLS,
			DelayMS:     delay,
			Reachable:   reachable,
		})
	}
	return PoolView{
		Rows: rows,
		Counts: PoolCounts{
			Total: d.Counts.Total, Usable: d.Counts.Usable, Healthy: d.Counts.Healthy,
			Cooling: d.Counts.Cooling, Unknown: d.Counts.Unknown,
			Unsupported: d.Counts.Unsupported, Invalid: d.Counts.Invalid,
		},
		Truncated: d.Truncated,
	}
}

func poolSourcesFromData(d control.PoolSourcesData) []PoolSource {
	out := make([]PoolSource, 0, len(d.Sources))
	for _, s := range d.Sources {
		out = append(out, PoolSource{
			ID:      s.ID,
			Kind:    s.Kind,
			OK:      s.OK,
			Records: s.Records,
			Error:   redactSourceError(s.Error),
		})
	}
	return out
}

func proposalsFromData(d control.ProposalsData) []Proposal {
	out := make([]Proposal, 0, len(d.Proposals))
	for _, p := range d.Proposals {
		dest := proposalDisplayDestination(p.Destination, p.DestinationRedacted, p.DestinationHint, p.DestinationIPOnly)
		out = append(out, Proposal{
			ID:                  p.ID,
			Kind:                p.Kind,
			RuleID:              p.RuleID,
			Destination:         dest,
			Status:              p.Status,
			ExpiresAt:           p.ExpiresAt,
			Note:                SanitizeLabel(p.Note),
			SuffixOK:            !p.DestinationRedacted && p.Kind == contract.ProposalRoute && p.Destination.Kind == contract.DestDomain,
			Suffix:              SanitizeHeader(p.Suffix),
			DestinationRedacted: p.DestinationRedacted,
		})
	}
	return out
}

func rejectionsFromData(d control.ProposalsData) []Rejection {
	out := make([]Rejection, 0, len(d.RejectedPermanently))
	for _, r := range d.RejectedPermanently {
		out = append(out, Rejection{
			ID:                  r.ID,
			Kind:                r.Kind,
			RuleID:              r.RuleID,
			Destination:         proposalDisplayDestination(r.Destination, r.DestinationRedacted, r.DestinationHint, r.DestinationIPOnly),
			RejectedAt:          r.RejectedAt,
			Note:                SanitizeLabel(r.Note),
			DestinationRedacted: r.DestinationRedacted,
		})
	}
	return out
}

// proposalDisplayDestination builds the shared D78 label for the live proposal
// and persisted rejection views.
func proposalDisplayDestination(dst contract.Destination, redacted bool, hint string, ipOnly bool) string {
	dest := destinationText(dst)
	switch {
	case redacted:
		dest = control.PoolExitDestinationLabel
	case hint != "":
		dest = hint + " (" + dest + ")"
	case ipOnly:
		dest = dest + " (IP only)"
	}
	return SanitizeHeader(dest)
}

func destinationText(d contract.Destination) string {
	var host string
	switch d.Kind {
	case contract.DestDomain:
		host = d.Host
	case contract.DestIP:
		if d.Addr.IsValid() {
			host = d.Addr.String()
		}
	case contract.DestCIDR:
		if d.Prefix.IsValid() {
			host = d.Prefix.String()
		}
	}
	if host == "" {
		return ""
	}
	if d.Port != 0 {
		return net.JoinHostPort(host, strconv.Itoa(int(d.Port)))
	}
	return host
}

func desktopFromData(d control.DesktopData) DesktopView {
	return DesktopView{
		Known:        true,
		Supported:    d.Supported,
		Applied:      d.Applied,
		Cleared:      d.Cleared,
		PreviousSet:  d.PreviousSet,
		Environment:  SanitizeLabel(d.Environment),
		Conflict:     sanitizeList(d.Conflict),
		Notice:       SanitizeHeader(d.Notice),
		Restored:     sanitizeList(d.Restored),
		UserModified: sanitizeList(d.UserModified),
		Failed:       sanitizeList(d.Failed),
	}
}

func autostartFromData(s autostart.Status) AutostartView {
	return AutostartView{
		Known:          true,
		Enabled:        s.Enabled,
		Managed:        s.Managed,
		TrayAvailable:  s.TrayAvailable,
		PIDFDAvailable: s.PIDFDAvailable,
		Conflict:       SanitizeLabel(s.Conflict),
		Path:           SanitizeHeader(s.Path),
	}
}

func envFromData(d control.EnvData) EnvView {
	return EnvView{
		Available:  true,
		HTTPProxy:  SanitizeHeader(d.HTTPProxy),
		HTTPSProxy: SanitizeHeader(d.HTTPSProxy),
		ALLProxy:   SanitizeHeader(d.ALLProxy),
		NoProxy:    SanitizeHeader(d.NoProxy),
	}
}

// proxyEnvFromData copies the `env status` payload into the menu view. The mode
// is normalized through Effective so an older or malformed payload reads as
// auto (never as on), and the applied time is kept only as the documented
// RFC3339 instant.
func proxyEnvFromData(d control.EnvStateData) EnvProxyView {
	out := EnvProxyView{
		Known:           true,
		Mode:            d.Mode.Effective(),
		FollowDesktop:   d.FollowDesktop,
		SOCKS:           d.SOCKS,
		Applied:         d.Applied,
		DesktopApplied:  d.DesktopApplied,
		SystemInstalled: d.System.Installed,
		SystemApplied:   d.System.Applied,
		SystemNotice:    SanitizeHeader(d.System.Notice),
		Notice:          SanitizeHeader(d.Notice),
		Files:           make([]EnvProxyFile, 0, len(d.Files)+len(d.System.Files)),
	}
	if at := alertInstant(d.AppliedAt); !at.IsZero() {
		out.AppliedAt = at.Format(time.RFC3339)
	}
	appendFiles := func(files []control.EnvFileData) {
		for _, f := range files {
			out.Files = append(out.Files, EnvProxyFile{
				Path: SanitizeHeader(f.Path), Scope: SanitizeLabel(f.Scope),
				Present: f.Present, Managed: f.Managed, Drifted: f.Drifted,
			})
		}
	}
	appendFiles(d.Files)
	appendFiles(d.System.Files)
	return out
}

func configFromData(d control.ConfigData) ConfigView {
	v := d.Values
	return ConfigView{
		Known:                    true,
		HTTPListen:               SanitizeLabel(v.HTTPListen),
		SOCKSListen:              SanitizeLabel(v.SOCKSListen),
		LogLevel:                 SanitizeLabel(v.LogLevel),
		UpdatesCheck:             v.Updates.CheckEnabled(),
		UpdatesAutoInstall:       v.Updates.AutoInstall,
		TLSFragment:              v.TLSFragment,
		UDPFailover:              v.UDPFailover,
		DiagnosticsEnabled:       v.Diagnostics.Enabled,
		DiagnosticsQueueLimit:    v.Diagnostics.QueueLimit,
		DiagnosticsMaxConcurrent: v.Diagnostics.MaxConcurrent,
		DiagnosticsRetentionDays: v.Diagnostics.RetentionDays,
		ProbesTargets:            sanitizeTargets(v.Probes.Targets),
		ProbesTimeoutMS:          v.Probes.TimeoutMS,
		ProbesCooldownBase:       v.Probes.CooldownBase,
		ProbesCooldownMax:        v.Probes.CooldownMax,
	}
}

func sanitizeTargets(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, t := range in {
		if s := SanitizeLabel(t); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func pathsFromData(d control.ConfigPathData, logPath string) Paths {
	return Paths{
		Config: SanitizeHeader(d.Config),
		State:  SanitizeHeader(d.State),
		Socket: SanitizeHeader(d.Socket),
		Log:    SanitizeHeader(logPath),
	}
}

func checksFromData(d control.DoctorData) []Check {
	out := make([]Check, 0, len(d.Checks))
	for _, c := range d.Checks {
		out = append(out, Check{
			Name: SanitizeLabel(c.Name), Status: SanitizeLabel(c.Status),
			Detail: SanitizeLabel(c.Detail), Fix: SanitizeLabel(c.Fix),
		})
	}
	return out
}

func sanitizeList(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		out = append(out, SanitizeLabel(s))
	}
	return out
}
