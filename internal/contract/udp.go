package contract

import "encoding/json"

// UDPMode is the independent UDP proxy preference (D44). It is not a fifth
// routing mode, not a TUN sub-state and not a DNS replacement; TCP, the registry
// and D13 keep their behavior in every value (docs/contracts.md §11.1–11.2).
type UDPMode string

const (
	// UDPModeOff disables the UDP proxy. TUN sends non-DNS UDP directly, the
	// SOCKS listener answers UDP ASSOCIATE with 0x07, and no pool path is used.
	UDPModeOff UDPMode = "off"
	// UDPModeOnBlock keeps the UDP proxy on and fails closed: every pool, exit,
	// capability or payload limitation drops the datagram. It is the default.
	UDPModeOnBlock UDPMode = "on-block"
	// UDPModeOnFallback keeps the UDP proxy on but sends a flow directly when
	// the pool, exit, capability or payload path cannot carry it, with a fixed
	// warning/reason; TCP stays fail-closed (D43/D44).
	UDPModeOnFallback UDPMode = "on-fallback"

	// DefaultUDPMode is the safe default. Invalid or missing config resolves
	// here, never to off/direct (docs/contracts.md §11.2).
	DefaultUDPMode = UDPModeOnBlock
)

// UDPModes returns the accepted values in documentation order. Tests and the
// config surface consume this one list.
func UDPModes() []UDPMode {
	return []UDPMode{UDPModeOff, UDPModeOnBlock, UDPModeOnFallback}
}

// Valid reports whether m is one of the three documented values.
func (m UDPMode) Valid() bool {
	switch m {
	case UDPModeOff, UDPModeOnBlock, UDPModeOnFallback:
		return true
	default:
		return false
	}
}

// ParseUDPMode resolves a config or CLI value. The second result is false for
// empty or unknown input; the returned mode is then DefaultUDPMode so a caller
// that ignores the signal still cannot fall into off/direct. Matching is exact:
// values are lowercase and hyphenated as documented.
func ParseUDPMode(raw string) (UDPMode, bool) {
	switch UDPMode(raw) {
	case UDPModeOff:
		return UDPModeOff, true
	case UDPModeOnBlock:
		return UDPModeOnBlock, true
	case UDPModeOnFallback:
		return UDPModeOnFallback, true
	default:
		return DefaultUDPMode, false
	}
}

// UnmarshalJSON decodes a persisted preference without letting a malformed
// value break the whole config file. Any non-string or unknown string resolves
// to DefaultUDPMode; the store separately reports udp_mode_invalid from the raw
// key scan (docs/contracts.md §11.2).
func (m *UDPMode) UnmarshalJSON(data []byte) error {
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		*m = DefaultUDPMode
		return nil
	}
	*m, _ = ParseUDPMode(raw)
	return nil
}

// PolicyDestination is the UDP identity the policy judges: a sniffed QUIC
// domain when one is provable, otherwise the header IP literal. It feeds
// Router.Decide, the connection registry and D13 sweeps. It is never persisted
// or logged (D21, docs/contracts.md §11.4).
type PolicyDestination struct {
	Destination
}

// DialTarget is the address a UDP datagram is actually sent to. For TUN it
// stays the IP from the SOCKS UDP header even when PolicyDestination is a
// sniffed domain, so the client-selected edge is preserved: no second
// resolution. For an explicit SOCKS client with a domain header both values are
// that domain (docs/contracts.md §11.4).
type DialTarget struct {
	Destination
}

// UDPAssociationID identifies one SOCKS5 UDP association for the lifetime of
// its TCP control connection. It is process-local and never persisted.
type UDPAssociationID uint64

// UDPFlowKey identifies one UDP flow: the association it arrived on and the
// normalized SOCKS UDP header destination, whose Port is the flow port. A
// sniffed domain never enters this key, so several IPs under one domain are
// separate flows; the pool path does not promise full-cone behavior, while the
// direct path keeps one association-wide mapping (docs/contracts.md §11.4). The
// key is held in memory only and must never reach a log, status payload or
// persisted file (D21, docs/contracts.md §11.4).
type UDPFlowKey struct {
	Association UDPAssociationID
	Header      Destination
}

// UDPCapability is the honest per-exit UDP capability display. It is derived
// from passive evidence only: a reply proves capable, an explicit refusal (or an
// unconditional static gap) proves incapable, and anything mixed, expired or
// absent stays unknown. It carries no port or destination (docs/contracts.md
// §11.2, D69).
type UDPCapability string

const (
	UDPCapabilityUnknown   UDPCapability = "unknown"
	UDPCapabilityCapable   UDPCapability = "capable"
	UDPCapabilityIncapable UDPCapability = "incapable"
)

// UDPCounter is a stable, destination-free UDP counter identifier. Counters are
// in-memory and monotonic from their owner's start; they are never persisted
// (docs/contracts.md §11.2).
type UDPCounter string

const (
	// The engine owns these. All except policy_fallbacks and the three failover
	// flow counters count datagrams; those count flows.
	UDPCounterBlockedPool           UDPCounter = "blocked_pool"
	UDPCounterBlockedCapability     UDPCounter = "blocked_capability"
	UDPCounterBlockedPayload        UDPCounter = "blocked_payload"
	UDPCounterBlockedDirectRejected UDPCounter = "blocked_direct_rejected"
	UDPCounterBlockedFrag           UDPCounter = "blocked_frag"
	UDPCounterPolicyFallbacks       UDPCounter = "policy_fallbacks"
	// The opt-in pre-send failover counts retries (flows): a retry actually
	// attempted, one that opened a flow, and one that did not.
	UDPCounterFailoverAttempts UDPCounter = "failover_attempts"
	UDPCounterFailoverSuccess  UDPCounter = "failover_success"
	UDPCounterFailoverRefused  UDPCounter = "failover_refused"

	// The TUN service owns these; R16-J-3 implements their behavior.
	UDPCounterBlockedEngineDown UDPCounter = "blocked_engine_down" // datagrams
	UDPCounterFlushedFlows      UDPCounter = "flushed_flows"       // flows
	// UDPCounterDroppedCaps counts datagrams discarded by the TUN-side caps
	// (per-flow queue depth or the source-flow limit), never a policy decision
	// (docs/contracts.md §11.8, §11.9 row 11).
	UDPCounterDroppedCaps UDPCounter = "dropped_caps" // datagrams
)

// EngineUDPCounters lists the engine-owned counters in status order. Each
// except policy_fallbacks and the three failover counters counts datagrams;
// those count flows.
func EngineUDPCounters() []UDPCounter {
	return []UDPCounter{
		UDPCounterBlockedPool,
		UDPCounterBlockedCapability,
		UDPCounterBlockedPayload,
		UDPCounterBlockedDirectRejected,
		UDPCounterBlockedFrag,
		UDPCounterPolicyFallbacks,
		UDPCounterFailoverAttempts,
		UDPCounterFailoverSuccess,
		UDPCounterFailoverRefused,
	}
}

// TunServiceUDPCounters lists the counters the TUN service owns. They are null
// in status while that owner is unavailable, never a fabricated zero.
func TunServiceUDPCounters() []UDPCounter {
	return []UDPCounter{
		UDPCounterBlockedEngineDown,
		UDPCounterFlushedFlows,
		UDPCounterDroppedCaps,
	}
}

// UDPWarnings returns every documented UDP warning identifier; all are fixed
// and carry no destination or domain (docs/contracts.md §11.2).
func UDPWarnings() []UDPWarning {
	return []UDPWarning{
		UDPWarningDirect,
		UDPWarningDirectUnexpected,
		UDPWarningDirectFallback,
		UDPWarningDirectEngineDown,
		UDPWarningBlocked,
		UDPWarningTunBlocked,
		UDPWarningTunModeMismatch,
		UDPWarningModeInvalid,
		UDPWarningModeMigrated,
		UDPWarningUnapprovedDirect,
		UDPWarningECHIPOnly,
		UDPWarningFailoverUsed,
	}
}

// UDPWarning is a stable warning identifier reported by status. It is not free
// text and must never be replaced with a destination-bearing message.
type UDPWarning string

const (
	// UDPWarningDirect: udp_mode=off while TUN/coverage is active.
	UDPWarningDirect UDPWarning = "udp_direct"
	// UDPWarningDirectUnexpected: the applied route is direct although
	// udp_mode is not off (stale lease, adoption, applying, rollback).
	UDPWarningDirectUnexpected UDPWarning = "udp_direct_unexpected"
	// UDPWarningDirectFallback: in on-fallback one flow went direct because a
	// pool/exit/pin/payload limitation blocked the proxied path.
	UDPWarningDirectFallback UDPWarning = "udp_direct_fallback"
	// UDPWarningDirectEngineDown: in on-fallback the whole UDP route went
	// direct because the engine was down (not a per-flow fallback).
	UDPWarningDirectEngineDown UDPWarning = "udp_direct_engine_down"
	// UDPWarningBlocked: in on-block a flow was blocked/dropped by a
	// pool/exit/pin/payload limitation.
	UDPWarningBlocked UDPWarning = "udp_blocked"
	// UDPWarningTunBlocked: the UDP route is blocked or incompatible — an
	// engine-down window in on-block, a helper/engine skew, or TUN off.
	UDPWarningTunBlocked UDPWarning = "tun_udp_blocked"
	// UDPWarningTunModeMismatch: the applied UDP route differs from the route
	// the configured udp_mode desires.
	UDPWarningTunModeMismatch UDPWarning = "tun_udp_mode_mismatch"
	// UDPWarningModeInvalid: config carried an unknown/empty udp_mode; the
	// effective mode became on-block.
	UDPWarningModeInvalid UDPWarning = "udp_mode_invalid"
	// UDPWarningModeMigrated: a pre-release udp_enabled key was seen and
	// ignored; the effective mode stayed on-block.
	UDPWarningModeMigrated UDPWarning = "udp_mode_migrated"
	// UDPWarningUnapprovedDirect: on-block/on-fallback with mode=targeted has
	// active UDP, so unapproved destinations go direct.
	UDPWarningUnapprovedDirect UDPWarning = "udp_unapproved_direct"
	// UDPWarningECHIPOnly: UDP is active, so ECH/incomplete-Initial flows are
	// IP/CIDR-only identities.
	UDPWarningECHIPOnly UDPWarning = "udp_ech_ip_only"
	// UDPWarningFailoverUsed: the opt-in pre-send failover retried one flow on
	// another exit after an explicit capability refusal. It is fixed and names
	// no destination.
	UDPWarningFailoverUsed UDPWarning = "udp_failover_used"
)
