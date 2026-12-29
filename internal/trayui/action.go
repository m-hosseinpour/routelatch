package trayui

import (
	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// Action is the closed menu action set. Labels never carry an action or id:
// the binder stores Node.Action and Node.Target and passes them back verbatim.
type Action int

// Fixed operands for the update and MAC actions. They are compared, never
// parsed from a label.
const (
	updateEngineXray    = "xray"
	updateEngineSingBox = "sing-box"
	macModeStable       = "stable"
	macModeRandom       = "random"
)

const (
	ActionNone Action = iota
	ActionModeTargeted
	ActionModeAllProxy
	// ActionModeAllProxyConfirm is the explicit second step D70 requires only
	// when the pool has no exit with proven connectivity. It sends the same
	// OpMode request as ActionModeAllProxy; it is not a new management op.
	ActionModeAllProxyConfirm
	ActionModeAllProxyCancel
	ActionModeAllDirect
	ActionStopListening
	ActionRestartEngine
	ActionTunEnable
	ActionTunDisable
	ActionUDPMode
	ActionDNSEnable
	ActionDNSDisable
	ActionProposalAccept
	ActionProposalAcceptSuffix
	ActionProposalReject
	ActionProposalRejectPermanent
	ActionProposalRecheck
	ActionProposalsClear
	ActionProposalsClearAll
	ActionProposalUnreject
	ActionRuleRemove
	ActionRuleAdd
	ActionRuleSetKind
	ActionBypassRemove
	ActionBypassAdd
	ActionPoolSelectAuto
	ActionPoolSelect
	ActionPoolRemove
	ActionPoolRefresh
	ActionPoolRerank
	ActionPoolTCPing
	ActionPoolTCPingAll
	ActionPoolRealDelay
	ActionPoolRealDelayTarget
	ActionPoolAdd
	ActionPoolImport
	ActionPoolRepoint
	ActionPoolRemoveSource
	ActionDiagnose
	ActionRestore
	ActionDNSResolver
	ActionDNSResolverServerName
	ActionEnvSocks
	ActionTunSetup
	ActionTunUninstall
	ActionEnvSystemSetup
	ActionEnvSystemUninstall
	ActionDesktopRefresh
	ActionDesktopSet
	ActionDesktopRestore
	ActionDesktopClear
	ActionEnvRefresh
	ActionEnvSet
	ActionBackup
	ActionDoctor
	ActionAutostartToggle
	ActionConfigSet
	ActionConfigSetValue
	ActionUpdateCheck
	ActionUpdateInstall
	ActionMACStatus
	ActionMACApply
	ActionMACRevert
	ActionMACReset
	ActionTerminalMenu
	ActionShowLogPath
	ActionQuit
	ActionQuitRestoreDesktop
	ActionQuitKeepDesktop
)

// allActions is every public action, including ActionNone. The action mapping
// test walks this list so a newly added constant cannot silently lose its
// request or job classification.
var allActions = []Action{
	ActionNone,
	ActionModeTargeted,
	ActionModeAllProxy,
	ActionModeAllProxyConfirm,
	ActionModeAllProxyCancel,
	ActionModeAllDirect,
	ActionStopListening,
	ActionRestartEngine,
	ActionTunEnable,
	ActionTunDisable,
	ActionUDPMode,
	ActionDNSEnable,
	ActionDNSDisable,
	ActionProposalAccept,
	ActionProposalAcceptSuffix,
	ActionProposalReject,
	ActionProposalRejectPermanent,
	ActionProposalRecheck,
	ActionProposalsClear,
	ActionProposalsClearAll,
	ActionProposalUnreject,
	ActionRuleRemove,
	ActionRuleAdd,
	ActionRuleSetKind,
	ActionBypassRemove,
	ActionBypassAdd,
	ActionPoolSelectAuto,
	ActionPoolSelect,
	ActionPoolRemove,
	ActionPoolRefresh,
	ActionPoolRerank,
	ActionPoolTCPing,
	ActionPoolTCPingAll,
	ActionPoolRealDelay,
	ActionPoolRealDelayTarget,
	ActionPoolAdd,
	ActionPoolImport,
	ActionPoolRepoint,
	ActionPoolRemoveSource,
	ActionDiagnose,
	ActionRestore,
	ActionDNSResolver,
	ActionDNSResolverServerName,
	ActionEnvSocks,
	ActionTunSetup,
	ActionTunUninstall,
	ActionEnvSystemSetup,
	ActionEnvSystemUninstall,
	ActionDesktopRefresh,
	ActionDesktopSet,
	ActionDesktopRestore,
	ActionDesktopClear,
	ActionEnvRefresh,
	ActionEnvSet,
	ActionBackup,
	ActionDoctor,
	ActionAutostartToggle,
	ActionConfigSet,
	ActionConfigSetValue,
	ActionUpdateCheck,
	ActionUpdateInstall,
	ActionMACStatus,
	ActionMACApply,
	ActionMACRevert,
	ActionMACReset,
	ActionTerminalMenu,
	ActionShowLogPath,
	ActionQuit,
	ActionQuitRestoreDesktop,
	ActionQuitKeepDesktop,
}

// String is the stable, log-safe action name. It is the only action detail a
// binder may log.
func (a Action) String() string {
	switch a {
	case ActionNone:
		return "none"
	case ActionModeTargeted:
		return "mode.targeted"
	case ActionModeAllProxy:
		return "mode.all-proxy"
	case ActionModeAllProxyConfirm:
		return "mode.all-proxy.confirm"
	case ActionModeAllProxyCancel:
		return "mode.all-proxy.cancel"
	case ActionModeAllDirect:
		return "mode.all-direct"
	case ActionStopListening:
		return "mode.stop"
	case ActionRestartEngine:
		return "restart"
	case ActionTunEnable:
		return "tun.enable"
	case ActionTunDisable:
		return "tun.disable"
	case ActionUDPMode:
		return "udp.mode"
	case ActionDNSEnable:
		return "dns.enable"
	case ActionDNSDisable:
		return "dns.disable"
	case ActionProposalAccept:
		return "proposal.accept"
	case ActionProposalAcceptSuffix:
		return "proposal.accept-suffix"
	case ActionProposalReject:
		return "proposal.reject"
	case ActionProposalRejectPermanent:
		return "proposal.reject-permanent"
	case ActionProposalRecheck:
		return "proposal.recheck"
	case ActionProposalsClear:
		return "proposals.clear"
	case ActionProposalsClearAll:
		return "proposals.clear-all"
	case ActionProposalUnreject:
		return "proposal.unreject"
	case ActionRuleRemove:
		return "rule.remove"
	case ActionRuleAdd:
		return "rule.add"
	case ActionRuleSetKind:
		return "rule.set-kind"
	case ActionBypassRemove:
		return "bypass.remove"
	case ActionBypassAdd:
		return "bypass.add"
	case ActionPoolSelectAuto:
		return "pool.select-auto"
	case ActionPoolSelect:
		return "pool.select"
	case ActionPoolRemove:
		return "pool.remove"
	case ActionPoolRefresh:
		return "pool.refresh"
	case ActionPoolRerank:
		return "pool.rerank"
	case ActionPoolTCPing:
		return "pool.tcping"
	case ActionPoolTCPingAll:
		return "pool.tcping-all"
	case ActionPoolRealDelay:
		return "pool.real-delay"
	case ActionPoolRealDelayTarget:
		return "pool.real-delay-target"
	case ActionPoolAdd:
		return "pool.add"
	case ActionPoolImport:
		return "pool.import"
	case ActionPoolRepoint:
		return "pool.repoint"
	case ActionPoolRemoveSource:
		return "pool.remove-source"
	case ActionDiagnose:
		return "diagnose"
	case ActionRestore:
		return "restore"
	case ActionDNSResolver:
		return "dns.resolver"
	case ActionDNSResolverServerName:
		return "dns.resolver-server-name"
	case ActionEnvSocks:
		return "env.socks"
	case ActionTunSetup:
		return "tun.setup"
	case ActionTunUninstall:
		return "tun.uninstall"
	case ActionEnvSystemSetup:
		return "env.system-setup"
	case ActionEnvSystemUninstall:
		return "env.system-uninstall"
	case ActionDesktopRefresh:
		return "desktop.refresh"
	case ActionDesktopSet:
		return "desktop.set"
	case ActionDesktopRestore:
		return "desktop.restore"
	case ActionDesktopClear:
		return "desktop.clear"
	case ActionEnvRefresh:
		return "env.refresh"
	case ActionEnvSet:
		return "env.set"
	case ActionBackup:
		return "backup"
	case ActionDoctor:
		return "doctor"
	case ActionAutostartToggle:
		return "autostart.toggle"
	case ActionConfigSet:
		return "config.set"
	case ActionConfigSetValue:
		return "config.set-value"
	case ActionUpdateCheck:
		return "update.check"
	case ActionUpdateInstall:
		return "update.install"
	case ActionMACStatus:
		return "mac.status"
	case ActionMACApply:
		return "mac.apply"
	case ActionMACRevert:
		return "mac.revert"
	case ActionMACReset:
		return "mac.reset"
	case ActionTerminalMenu:
		return "terminal"
	case ActionShowLogPath:
		return "log-path"
	case ActionQuit:
		return "quit"
	case ActionQuitRestoreDesktop:
		return "quit.restore-desktop"
	case ActionQuitKeepDesktop:
		return "quit.keep-desktop"
	default:
		return "unknown"
	}
}

// Target is the data attached to a node. It is never parsed from a label.
// Input is filled from a native dialog at click time and is never placed in a
// menu node, label or cached view.
type Target struct {
	Mode         contract.Mode
	UDPMode      contract.UDPMode
	ProxyEnvMode contract.ProxyEnvMode
	RuleKind     contract.RuleKind
	ProposalID   contract.ProposalID
	RuleID       contract.RuleID
	ExitID       contract.ExitID
	SourceID     contract.SourceID
	// ConfigKey/ConfigValue are the exact `config set` pair behind a Settings
	// row. UpdateEngine/MACMode carry the update/mac operation operand.
	ConfigKey    string
	ConfigValue  string
	UpdateEngine string
	UpdateAny    bool
	MACMode      string
	InputKind    string
	Input        string
	NarrowSuffix bool
	PurgeRecords bool
	SOCKS        bool
}

// Section identifies one pool group in the menu. It is not pagination state:
// every page is rendered as a nested submenu inside the same list.
type Section string

const (
	SectionPoolHealthy   Section = "pool.healthy"
	SectionPoolReachable Section = "pool.reachable"
	SectionPoolUntested  Section = "pool.untested"
	SectionPoolCooling   Section = "pool.cooling"
	SectionPoolUnusable  Section = "pool.unsupported"
)

type actionKind int

const (
	kindNone actionKind = iota
	kindRequest
	kindAdmin
	kindLocal
	kindTerminal
	kindLifecycle
	kindAutostart
	kindRestartJob
	kindQuitRestoreJob
)

func kindOf(a Action) actionKind {
	switch a {
	case ActionModeTargeted, ActionModeAllProxy, ActionModeAllProxyConfirm, ActionModeAllDirect, ActionStopListening,
		ActionProposalAccept, ActionProposalAcceptSuffix, ActionProposalReject, ActionProposalRejectPermanent, ActionProposalRecheck, ActionProposalsClear, ActionProposalsClearAll, ActionProposalUnreject,
		ActionRuleRemove, ActionRuleAdd, ActionRuleSetKind, ActionBypassRemove, ActionBypassAdd,
		ActionPoolSelectAuto, ActionPoolSelect, ActionPoolRemove, ActionPoolRefresh, ActionPoolRerank,
		ActionPoolTCPing, ActionPoolTCPingAll, ActionPoolRealDelay, ActionPoolRealDelayTarget,
		ActionPoolAdd, ActionPoolImport, ActionPoolRepoint, ActionPoolRemoveSource,
		ActionDiagnose, ActionRestore, ActionDNSResolver, ActionDNSResolverServerName, ActionEnvSocks,
		ActionDesktopRefresh, ActionDesktopSet, ActionDesktopRestore, ActionDesktopClear, ActionBackup, ActionDoctor,
		ActionTunEnable, ActionTunDisable, ActionUDPMode, ActionDNSEnable, ActionDNSDisable, ActionEnvRefresh, ActionEnvSet,
		ActionConfigSet, ActionConfigSetValue, ActionUpdateCheck, ActionUpdateInstall, ActionMACStatus, ActionMACApply, ActionMACRevert, ActionMACReset:
		return kindRequest
	case ActionTunSetup, ActionTunUninstall, ActionEnvSystemSetup, ActionEnvSystemUninstall:
		return kindAdmin
	case ActionRestartEngine:
		return kindRestartJob
	case ActionQuitRestoreDesktop:
		return kindQuitRestoreJob
	case ActionAutostartToggle:
		return kindAutostart
	case ActionTerminalMenu:
		return kindTerminal
	case ActionQuit, ActionQuitKeepDesktop:
		return kindLifecycle
	case ActionShowLogPath, ActionModeAllProxyCancel:
		return kindLocal
	default:
		return kindNone
	}
}

// requestFor is the explicit action -> management request table. Only the
// operations in docs/contracts.md §7.3 appear here; no new op is introduced.
func requestFor(a Action, t Target) (control.Request, bool) {
	switch a {
	case ActionModeTargeted:
		return control.Request{Op: control.OpMode, Mode: string(contract.ModeTargeted)}, true
	case ActionModeAllProxy, ActionModeAllProxyConfirm:
		return control.Request{Op: control.OpMode, Mode: string(contract.ModeProxyAll)}, true
	case ActionModeAllDirect:
		return control.Request{Op: control.OpMode, Mode: string(contract.ModeDirectAll)}, true
	case ActionStopListening:
		return control.Request{Op: control.OpMode, Mode: string(contract.ModeStopped)}, true
	case ActionTunEnable:
		return control.Request{Op: control.OpTunEnable}, true
	case ActionTunDisable:
		return control.Request{Op: control.OpTunDisable}, true
	case ActionUDPMode:
		return control.Request{Op: control.OpUDPMode, Mode: string(t.UDPMode)}, true
	case ActionDNSEnable:
		return control.Request{Op: control.OpDNSOn}, true
	case ActionDNSDisable:
		return control.Request{Op: control.OpDNSOff}, true
	case ActionProposalAccept:
		return control.Request{Op: control.OpProposalsAccept, ID: string(t.ProposalID)}, true
	case ActionProposalAcceptSuffix:
		return control.Request{Op: control.OpProposalsAccept, ID: string(t.ProposalID), RuleKind: string(contract.RuleDomainSuffix)}, true
	case ActionProposalReject:
		return control.Request{Op: control.OpProposalsReject, ID: string(t.ProposalID)}, true
	case ActionProposalRejectPermanent:
		return control.Request{Op: control.OpProposalsReject, ID: string(t.ProposalID), Permanent: true}, true
	case ActionProposalRecheck:
		return control.Request{Op: control.OpProposalsRecheck, ID: string(t.ProposalID)}, true
	case ActionProposalsClear:
		return control.Request{Op: control.OpProposalsClear}, true
	case ActionProposalsClearAll:
		return control.Request{Op: control.OpProposalsClearAll}, true
	case ActionProposalUnreject:
		return control.Request{Op: control.OpProposalsUnreject, ID: string(t.ProposalID)}, true
	case ActionRuleRemove:
		return control.Request{Op: control.OpRulesRemove, ID: string(t.RuleID)}, true
	case ActionRuleAdd:
		return control.Request{Op: control.OpRulesAdd, Input: t.Input, RuleKind: string(t.RuleKind), NarrowSuffix: t.NarrowSuffix}, true
	case ActionRuleSetKind:
		return control.Request{Op: control.OpRulesSetKind, ID: string(t.RuleID), RuleKind: string(t.RuleKind), NarrowSuffix: t.NarrowSuffix}, true
	case ActionBypassRemove:
		return control.Request{Op: control.OpBypassRemove, ID: string(t.RuleID)}, true
	case ActionBypassAdd:
		return control.Request{Op: control.OpBypassAdd, Input: t.Input, RuleKind: string(t.RuleKind), NarrowSuffix: t.NarrowSuffix}, true
	case ActionPoolSelectAuto:
		return control.Request{Op: control.OpPoolSelect, ID: "auto"}, true
	case ActionPoolSelect:
		return control.Request{Op: control.OpPoolSelect, ID: string(t.ExitID)}, true
	case ActionPoolRemove:
		return control.Request{Op: control.OpPoolRemove, ID: string(t.ExitID)}, true
	case ActionPoolRefresh:
		if t.SourceID != "" {
			return control.Request{Op: control.OpPoolRefresh, SourceID: string(t.SourceID)}, true
		}
		return control.Request{Op: control.OpPoolRefresh, All: true}, true
	case ActionPoolRerank:
		return control.Request{Op: control.OpPoolRerank}, true
	case ActionPoolTCPing:
		return control.Request{Op: control.OpPoolTest, ID: string(t.ExitID)}, true
	case ActionPoolTCPingAll:
		return control.Request{Op: control.OpPoolTest}, true
	case ActionPoolRealDelay:
		return control.Request{Op: control.OpPoolScan, Limit: contract.PoolScanBatch}, true
	case ActionPoolRealDelayTarget:
		return control.Request{Op: control.OpPoolTest, Input: t.Input}, true
	case ActionPoolAdd:
		return control.Request{Op: control.OpPoolAdd, Input: t.Input, Kind: t.InputKind}, true
	case ActionPoolImport:
		return control.Request{Op: control.OpImport, Input: t.Input, Kind: t.InputKind}, true
	case ActionPoolRepoint:
		return control.Request{Op: control.OpPoolRepoint, SourceID: string(t.SourceID), Input: t.Input}, true
	case ActionPoolRemoveSource:
		return control.Request{Op: control.OpPoolRemoveSource, SourceID: string(t.SourceID), PurgeRecords: t.PurgeRecords}, true
	case ActionDiagnose:
		return control.Request{Op: control.OpDiagnose, Input: t.Input}, true
	case ActionRestore:
		return control.Request{Op: control.OpRestore, Ref: t.Input}, true
	case ActionDNSResolver:
		return control.Request{Op: control.OpConfigSet, Key: "dns.resolver", Value: t.Input}, true
	case ActionDNSResolverServerName:
		return control.Request{Op: control.OpConfigSet, Key: "dns.resolver_server_name", Value: t.Input}, true
	case ActionEnvSocks:
		value := "off"
		if t.SOCKS {
			value = "on"
		}
		return control.Request{Op: control.OpEnvSocks, SOCKS: value}, true
	case ActionDesktopRefresh:
		return control.Request{Op: control.OpDesktopStatus}, true
	case ActionDesktopSet:
		return control.Request{Op: control.OpDesktopSet}, true
	case ActionDesktopRestore:
		return control.Request{Op: control.OpDesktopRestore}, true
	case ActionDesktopClear:
		return control.Request{Op: control.OpDesktopClear}, true
	case ActionEnvRefresh:
		return control.Request{Op: control.OpEnvStatus}, true
	case ActionEnvSet:
		return control.Request{Op: control.OpEnvSet, Mode: string(t.ProxyEnvMode)}, true
	case ActionBackup:
		return control.Request{Op: control.OpBackup}, true
	case ActionDoctor:
		return control.Request{Op: control.OpDoctor}, true
	case ActionConfigSet:
		return control.Request{Op: control.OpConfigSet, Key: t.ConfigKey, Value: t.ConfigValue}, true
	case ActionConfigSetValue:
		value := t.ConfigValue
		if value == "" {
			value = t.Input
		}
		return control.Request{Op: control.OpConfigSet, Key: t.ConfigKey, Value: value}, true
	case ActionUpdateCheck:
		return control.Request{Op: control.OpUpdateCheck}, true
	case ActionUpdateInstall:
		return control.Request{Op: control.OpUpdateInstall, ID: t.UpdateEngine}, true
	case ActionMACStatus:
		return control.Request{Op: control.OpMACStatus}, true
	case ActionMACApply:
		return control.Request{Op: control.OpMACApply, MACMode: t.MACMode}, true
	case ActionMACRevert:
		return control.Request{Op: control.OpMACRevert}, true
	case ActionMACReset:
		return control.Request{Op: control.OpMACReset, Force: true}, true
	default:
		return control.Request{}, false
	}
}

// jobDomain groups actions that mutate the same state. A running job keeps its
// own domain disabled so a probe does not race a pool edit, while unrelated
// menu items stay usable (docs/contracts.md §7.3).
type jobDomain int

const (
	domainNone jobDomain = iota
	domainEngine
	domainMode
	domainCoverage
	domainUDP
	domainProposals
	domainRules
	domainPool
	domainDesktop
	domainEnv
	domainData
	domainDiagnostics
	domainSettings
	domainUpdate
	domainMAC
	domainDNS
)

// actionDomain classifies one action by the state it mutates. Read-only and
// local actions have no domain and are never blocked by a running job.
func actionDomain(a Action) jobDomain {
	switch a {
	case ActionRestartEngine, ActionQuitRestoreDesktop:
		return domainEngine
	case ActionModeTargeted, ActionModeAllProxy, ActionModeAllProxyConfirm, ActionModeAllDirect, ActionStopListening:
		return domainMode
	case ActionTunEnable, ActionTunDisable, ActionTunSetup, ActionTunUninstall:
		return domainCoverage
	case ActionUDPMode:
		return domainUDP
	case ActionDNSEnable, ActionDNSDisable, ActionDNSResolver, ActionDNSResolverServerName:
		return domainDNS
	case ActionProposalAccept, ActionProposalAcceptSuffix, ActionProposalReject, ActionProposalRejectPermanent, ActionProposalRecheck,
		ActionProposalsClear, ActionProposalsClearAll, ActionProposalUnreject:
		return domainProposals
	case ActionRuleRemove, ActionRuleSetKind, ActionRuleAdd, ActionBypassRemove, ActionBypassAdd:
		return domainRules
	case ActionPoolSelectAuto, ActionPoolSelect, ActionPoolRemove, ActionPoolRefresh,
		ActionPoolRerank, ActionPoolTCPing, ActionPoolTCPingAll, ActionPoolRealDelay,
		ActionPoolRealDelayTarget, ActionPoolAdd, ActionPoolImport, ActionPoolRepoint, ActionPoolRemoveSource:
		return domainPool
	case ActionDesktopSet, ActionDesktopRestore, ActionDesktopClear:
		return domainDesktop
	case ActionEnvSet, ActionEnvSocks, ActionEnvSystemSetup, ActionEnvSystemUninstall:
		return domainEnv
	case ActionBackup, ActionRestore:
		return domainData
	case ActionDoctor, ActionDiagnose:
		return domainDiagnostics
	case ActionAutostartToggle, ActionConfigSet, ActionConfigSetValue:
		return domainSettings
	case ActionUpdateCheck, ActionUpdateInstall:
		return domainUpdate
	case ActionMACApply, ActionMACRevert, ActionMACReset:
		return domainMAC
	default:
		return domainNone
	}
}

// exclusiveJob reports whether a job owns the engine, the host-wide coverage or
// the link reactivation while it runs. Restart, quit-with-restore, a restore
// (which can replace routing, pool, desktop and environment state) and a TUN
// transition own a broad state slice; MAC apply/revert reactivate the link.
// Those operations must not let another mutation interleave. A plain
// pool/backup job owns only its own domain.
func exclusiveJob(a Action) bool {
	if a == ActionRestore {
		return true
	}
	d := actionDomain(a)
	return d == domainEngine || d == domainCoverage || d == domainMAC
}

// processJob reports whether a job owns the engine/process for its whole run.
// Such a job cannot start while any other job runs: a restart or a quit would
// invalidate the work in flight, and MAC apply/revert reactivates the link, so
// a probe, update or TUN transition must not interleave with it. A coverage
// transition is exclusive while it runs but may start beside unrelated
// non-exclusive jobs.
func processJob(a Action) bool {
	switch a {
	case ActionMACApply, ActionMACRevert, ActionRestore:
		return true
	}
	return actionDomain(a) == domainEngine
}

// probeJob reports whether a job depends on the live probe engine. Stopping
// listening closes that engine, so such a job ends as interrupted instead of
// reporting a completed check.
func probeJob(a Action) bool {
	switch a {
	case ActionPoolTCPing, ActionPoolTCPingAll, ActionPoolRealDelay, ActionPoolRealDelayTarget, ActionProposalRecheck, ActionDiagnose:
		return true
	default:
		return false
	}
}

// jobName returns the contract's job label. The empty string means the action
// runs synchronously. Restart and quit-with-restore are jobs for different
// reasons (event wait, two operations) but are process jobs: they need an empty
// job list and block every new mutation while they run.
func jobName(a Action) (string, bool) {
	switch a {
	case ActionRestartEngine:
		return "restart engine", true
	case ActionTunEnable:
		return "tun enable", true
	case ActionTunDisable:
		return "tun disable", true
	case ActionQuitRestoreDesktop:
		return "quit and restore desktop proxy", true
	case ActionPoolRefresh:
		return "pool refresh", true
	case ActionPoolTCPing, ActionPoolTCPingAll:
		return "pool tcping", true
	case ActionPoolRealDelay:
		return "pool real delay", true
	case ActionPoolRealDelayTarget:
		return "pool real delay target", true
	case ActionPoolAdd:
		return "pool add", true
	case ActionPoolImport:
		return "pool import", true
	case ActionPoolRepoint:
		return "pool repoint", true
	case ActionPoolRemoveSource:
		return "pool remove source", true
	case ActionRuleAdd:
		return "rule add", true
	case ActionBypassAdd:
		return "bypass add", true
	case ActionDiagnose:
		return "diagnose", true
	case ActionRestore:
		return "restore backup", true
	case ActionDNSResolver:
		return "set DNS resolver", true
	case ActionDNSResolverServerName:
		return "set DNS resolver server name", true
	case ActionEnvSocks:
		return "env socks", true
	case ActionTunSetup:
		return "install TUN helper", true
	case ActionTunUninstall:
		return "remove TUN helper", true
	case ActionEnvSystemSetup:
		return "install package-manager helper", true
	case ActionEnvSystemUninstall:
		return "remove package-manager helper", true
	case ActionProposalRecheck:
		return "proposal recheck", true
	case ActionDesktopSet:
		return "desktop set", true
	case ActionDesktopRestore:
		return "desktop restore", true
	case ActionDesktopClear:
		return "desktop clear", true
	case ActionEnvSet:
		return "env set", true
	case ActionBackup:
		return "backup", true
	case ActionDoctor:
		return "doctor", true
	case ActionAutostartToggle:
		return "autostart", true
	case ActionUpdateCheck:
		return "update check", true
	case ActionUpdateInstall:
		return "update install", true
	case ActionMACApply:
		return "mac apply", true
	case ActionMACRevert:
		return "mac revert", true
	case ActionMACReset:
		return "mac reset", true
	default:
		return "", false
	}
}

// proposalByIDLocked finds the live view of one proposal.
func (c *Controller) proposalByIDLocked(id contract.ProposalID) (Proposal, bool) {
	for _, p := range c.snap.Proposals {
		if p.ID == id {
			return p, true
		}
	}
	return Proposal{}, false
}

// desktopAppliedOrUnknownLocked reports whether a plain Quit could leave an
// applied desktop proxy behind.
func (c *Controller) desktopAppliedOrUnknownLocked() bool {
	d := c.snap.Desktop
	// Never-read is unknown, not "not applied": the initial menu must not offer
	// a plain Quit that could leave an applied desktop proxy behind. A cleared
	// proxy is disabled, but only while its recorded value still holds: a
	// conflict means the user changed the setting, so it can be live again and
	// is treated like an applied proxy.
	return d.Err || !d.Known || (d.Applied && (!d.Cleared || len(d.Conflict) > 0))
}

// desktopCutWarningLocked is the visible warning under Mode when stopping or
// restarting would cut an applied desktop proxy. It replaces the warning that
// the old confirmation label carried; unknown is warned about explicitly.
func (c *Controller) desktopCutWarningLocked() string {
	d := c.snap.Desktop
	switch {
	case d.Err || !d.Known:
		return "Desktop proxy state unknown; stopping or restarting may cut it"
	case d.Applied && (!d.Cleared || len(d.Conflict) > 0):
		return "Desktop proxy applied; stopping or restarting cuts it until listening resumes"
	default:
		return ""
	}
}

func (c *Controller) resumeBlockedLocked() bool {
	if c.snap.Engine != EngineStopped {
		return false
	}
	return c.snap.Status.ResumeRequiresRestart == nil || *c.snap.Status.ResumeRequiresRestart
}
