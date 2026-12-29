package control

import (
	"errors"
	"strconv"

	"routelatch/internal/contract"
)

// Management protocol version of every request (docs/contracts.md §4.6). It is
// deliberately separate from the state schema version.
const protocolVersion = 1

// Request is one management request line. It carries no secret in any field
// that is logged; the source URL lives in Input and is never printed.
type Request struct {
	SchemaVersion int    `json:"schema_version"`
	Op            string `json:"op"`
	Mode          string `json:"mode,omitempty"`
	Input         string `json:"input,omitempty"`
	Kind          string `json:"kind,omitempty"`
	RuleKind      string `json:"rule_kind,omitempty"`
	ID            string `json:"id,omitempty"`
	SourceID      string `json:"source_id,omitempty"`
	Key           string `json:"key,omitempty"`
	Value         string `json:"value,omitempty"`
	Note          string `json:"note,omitempty"`
	Path          string `json:"path,omitempty"`
	Ref           string `json:"ref,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	Offset        int    `json:"offset,omitempty"`
	// Cursor is the opaque resumable position for multi-page pool walks. It is
	// keyed by stable record order/identity, not by a slice index that shifts
	// when another client inserts or removes a record.
	Cursor     string `json:"cursor,omitempty"`
	All        bool   `json:"all,omitempty"`
	AllowEmpty bool   `json:"allow_empty,omitempty"`
	// PurgeRecords is the explicit destructive half of pool.remove-source:
	// without it a source that still owns records is left untouched.
	PurgeRecords bool   `json:"purge_records,omitempty"`
	Direct       bool   `json:"direct,omitempty"`
	Environment  string `json:"environment,omitempty"`
	// SOCKS carries the on/off value for env.socks (D66). The status payload
	// reports the persisted state as the additive boolean `socks`.
	SOCKS string `json:"socks,omitempty"`
	// Failover carries the on/off value for udp.failover (D69). It never
	// applies to an already open flow.
	Failover string `json:"failover,omitempty"`
	// MACMode carries the stable|random value for mac.apply. MAC changes are
	// kept off the generic Mode field so they cannot be confused with a
	// routing-mode switch.
	MACMode string `json:"mac_mode,omitempty"`
	// Force is the explicit acknowledgement for destructive operations. It is
	// required by mac.reset because the journal holds the only record of the
	// previous cloned MAC.
	Force bool `json:"force,omitempty"`
	// DNS carries the on/off value for dns.on and dns.off (D80). It is separate
	// from Mode and Failover so a DNS switch can never be read as a routing mode.
	DNS string `json:"dns,omitempty"`
	// NarrowSuffix keeps a domain_suffix operand as the normalized typed host
	// instead of deriving its registrable domain (eTLD+1) for rules.add,
	// bypass.add and rules.set-kind (D88).
	NarrowSuffix bool `json:"narrow_suffix,omitempty"`
	// Permanent turns proposals.reject into a persisted permanent rejection
	// (D92). Without it the rejection stays in memory like before.
	Permanent bool `json:"permanent,omitempty"`
}

// Operation names. They are stable inside the management protocol; the CLI and
// menu are thin wrappers over them.
const (
	OpStatus      = "status"
	OpMode        = "mode"
	OpRulesList   = "rules.list"
	OpRulesAdd    = "rules.add"
	OpRulesRemove = "rules.remove"
	// rules.set-kind switches one rule between exact host and domain suffix
	// (D51). The rule keeps its ID and metadata; the request reuses ID and
	// RuleKind. The handler validates and persists atomically.
	OpRulesSetKind = "rules.set-kind"
	// bypass.* is the direct-destination exception list (D64). It reuses the
	// rule kinds and request fields but lives in its own state list.
	OpBypassList        = "bypass.list"
	OpBypassAdd         = "bypass.add"
	OpBypassRemove      = "bypass.remove"
	OpPoolList          = "pool.list"
	OpPoolSources       = "pool.sources"
	OpPoolRepoint       = "pool.repoint"
	OpPoolRemoveSource  = "pool.remove-source"
	OpPoolAdd           = "pool.add"
	OpPoolRemove        = "pool.remove"
	OpPoolRefresh       = "pool.refresh"
	OpPoolTest          = "pool.test"
	OpPoolScan          = "pool.scan"
	OpPoolSelect        = "pool.select"
	OpPoolRerank        = "pool.rerank"
	OpImport            = "import"
	OpDiagnose          = "diagnose"
	OpProposalsList     = "proposals.list"
	OpProposalsAccept   = "proposals.accept"
	OpProposalsReject   = "proposals.reject"
	OpProposalsUnreject = "proposals.unreject"
	OpProposalsRecheck  = "proposals.recheck"
	OpProposalsClear    = "proposals.clear"
	OpProposalsClearAll = "proposals.clear_all"
	OpConfigGet         = "config.get"
	OpConfigSet         = "config.set"
	OpConfigPath        = "config.path"
	OpDoctor            = "doctor"
	OpEnv               = "env"
	OpDesktopStatus     = "desktop.status"
	OpDesktopSet        = "desktop.set"
	OpDesktopRestore    = "desktop.restore"
	OpDesktopClear      = "desktop.clear"
	OpBackup            = "backup"
	OpRestore           = "restore"
	// TUN coverage is an overlay, not a Mode. The operations exist before the
	// TUN service (R16-C/D); without a runtime they report honestly and never
	// claim the layer is active (docs/contracts.md §10.3).
	OpTunStatus  = "tun.status"
	OpTunEnable  = "tun.enable"
	OpTunDisable = "tun.disable"
	// The UDP pilot is an independent user surface (D45): a status view and a
	// live mode switch that reuses the config set udp_mode guarantees. The
	// value is validated before anything is applied or persisted
	// (docs/contracts.md §11.2).
	OpUDPStatus = "udp.status"
	OpUDPMode   = "udp.mode"
	// DNS-through-pool is an independent switch, not a Mode or udp_mode
	// (docs/contracts.md §12.1). dns.status is the {dns,warnings} view; dns.on
	// and dns.off are the only operations that change dns_via_pool.
	OpDNSStatus = "dns.status"
	OpDNSOn     = "dns.on"
	OpDNSOff    = "dns.off"
	// udp.failover opts in to one pre-send retry on another exit after an
	// explicit capability refusal (D69). The request field is failover=on|off;
	// it is live for new admission and closes no flow.
	OpUDPFailover = "udp.failover"
	// The system-wide proxy environment is an independent user surface (D49):
	// env.status reports the derived applied state and env.set persists the
	// three-state preference and reconciles the managed files. The bare `env`
	// operation above stays the launcher-only view.
	OpEnvStatus = "env.status"
	OpEnvSet    = "env.set"
	// env.socks toggles the D66 ALL_PROXY rendering without touching the
	// three-state mode. The request field is socks=on|off.
	OpEnvSocks = "env.socks"
	// The update surface is local status, an explicit release check, and a
	// verified install. Automatic checks run in the background; status and
	// doctor never perform network I/O.
	OpUpdateStatus  = "update.status"
	OpUpdateCheck   = "update.check"
	OpUpdateInstall = "update.install"
	// The MAC randomization surface is scoped to the active physical profile.
	// Apply and revert reconnect the link, so they refuse while TUN is on or
	// transitioning; status is always read-only. Reset discards the journal
	// without touching NetworkManager and therefore only needs explicit force.
	OpMACStatus = "mac.status"
	OpMACApply  = "mac.apply"
	OpMACRevert = "mac.revert"
	OpMACReset  = "mac.reset"
)

// CommandName maps an operation to the command string shown in envelopes.
func CommandName(op string) string {
	switch op {
	case OpRulesList:
		return "rules list"
	case OpRulesAdd:
		return "rules add"
	case OpRulesRemove:
		return "rules remove"
	case OpRulesSetKind:
		return "rules set-kind"
	case OpBypassList:
		return "bypass list"
	case OpBypassAdd:
		return "bypass add"
	case OpBypassRemove:
		return "bypass remove"
	case OpPoolList:
		return "pool list"
	case OpPoolSources:
		return "pool sources"
	case OpPoolRepoint:
		return "pool repoint"
	case OpPoolRemoveSource:
		return "pool remove-source"
	case OpPoolAdd:
		return "pool add"
	case OpPoolRemove:
		return "pool remove"
	case OpPoolRefresh:
		return "pool refresh"
	case OpPoolTest:
		return "pool tcping"
	case OpPoolScan:
		return "pool real-delay"
	case OpPoolSelect:
		return "pool select"
	case OpPoolRerank:
		return "pool rerank"
	case OpProposalsList:
		return "proposals list"
	case OpProposalsAccept:
		return "proposals accept"
	case OpProposalsReject:
		return "proposals reject"
	case OpProposalsUnreject:
		return "proposals un-reject"
	case OpProposalsRecheck:
		return "proposals recheck"
	case OpProposalsClear, OpProposalsClearAll:
		return "proposals clear"
	case OpConfigGet, OpConfigSet, OpConfigPath:
		return "config " + op[len("config."):]
	case OpDesktopStatus, OpDesktopSet, OpDesktopRestore, OpDesktopClear:
		return "desktop proxy " + op[len("desktop."):]
	case OpTunStatus:
		return "tun status"
	case OpTunEnable:
		return "tun on"
	case OpTunDisable:
		return "tun off"
	case OpUDPStatus:
		return "udp status"
	case OpUDPMode:
		return "udp mode"
	case OpDNSStatus:
		return "dns status"
	case OpDNSOn, OpDNSOff:
		return "dns " + op[len("dns."):]
	case OpUDPFailover:
		return "udp failover"
	case OpEnvStatus:
		return "env status"
	case OpEnvSet:
		return "env set"
	case OpEnvSocks:
		return "env socks"
	case OpUpdateStatus:
		return "update status"
	case OpUpdateCheck:
		return "update check"
	case OpUpdateInstall:
		return "update install"
	case OpMACStatus:
		return "mac status"
	case OpMACApply:
		return "mac apply"
	case OpMACRevert:
		return "mac revert"
	case OpMACReset:
		return "mac reset"
	default:
		return op
	}
}

// OpError is a command outcome that is not a routing failure. It carries an
// explicit process exit code for the contract's command-specific codes (for
// example `rules remove` with an unknown id is exit 5). The JSON error kind
// stays inside the frozen ErrorKind set; the exit override is an extra field in
// detail so the CLI does not invent a second error vocabulary.
type OpError struct {
	Kind    contract.ErrorKind
	Message string
	Exit    contract.ExitCode
	Detail  map[string]any
	Cause   error
}

func (e *OpError) Error() string { return e.Message }
func (e *OpError) Unwrap() error { return e.Cause }

// NotFound is the shared exit-5 outcome for absent ids. The contract now has a
// Not Found kind, so no command-specific exit override is needed.
func NotFound(what string) error {
	return &contract.Failure{
		Kind: contract.NotFound, Path: contract.PathLocal, Op: "control.lookup",
		Message: what + " not found",
	}
}

// EnvelopeFor builds the one documented response shape. It returns an error
// envelope for a typed Failure or an OpError; unknown errors are Internal.
func EnvelopeFor(command string, data any, err error) contract.Envelope {
	if err == nil {
		return contract.Envelope{SchemaVersion: protocolVersion, OK: true, Command: command, Data: data}
	}
	body := &contract.ErrorBody{Kind: contract.Internal, Path: contract.PathLocal, Message: "internal error"}
	var failure *contract.Failure
	var opErr *OpError
	switch {
	case errors.As(err, &failure):
		body.Kind = failure.Kind
		body.Path = failure.Path
		body.Message = SanitizeTerminal(failure.Error())
	case errors.As(err, &opErr):
		body.Kind = opErr.Kind
		body.Message = SanitizeTerminal(opErr.Message)
		if len(opErr.Detail) > 0 {
			body.Detail = copyDetail(opErr.Detail)
		}
		if opErr.Exit != 0 {
			if body.Detail == nil {
				body.Detail = map[string]any{}
			}
			body.Detail["exit_code"] = int(opErr.Exit)
		}
	default:
		body.Message = SanitizeTerminal(err.Error())
	}
	if body.Message == "" {
		body.Message = string(body.Kind)
	}
	return contract.Envelope{SchemaVersion: protocolVersion, OK: false, Command: command, Error: body}
}

func copyDetail(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ExitCodeForEnvelope maps a response to its process exit status. A successful
// envelope is 0; a command-specific exit override wins over the kind table.
func ExitCodeForEnvelope(env contract.Envelope) contract.ExitCode {
	if env.OK {
		return contract.ExitOK
	}
	if env.Error == nil {
		return contract.ExitError
	}
	if raw, ok := env.Error.Detail["exit_code"]; ok {
		switch n := raw.(type) {
		case float64:
			return contract.ExitCode(int(n))
		case int:
			return contract.ExitCode(n)
		case string:
			if v, err := strconv.Atoi(n); err == nil {
				return contract.ExitCode(v)
			}
		}
	}
	if code, ok := contract.ExitCodeFor[env.Error.Kind]; ok {
		return code
	}
	return contract.ExitError
}
