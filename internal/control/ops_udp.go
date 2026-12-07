package control

import (
	"context"

	"routelatch/internal/contract"
)

// This file owns the UDP pilot's independent management surface (D45): a status
// view and a live mode switch. Both are thin wrappers over the existing control
// data, so there is no second source of truth for the configured wish, the
// applied TUN route or the owner-scoped counters (docs/contracts.md §11.2).

// UDPStatusData is the `udp status` payload. The five TUN UDP fields are
// pointers: without confirmed coverage they are absent (JSON null/omitted)
// instead of a fabricated route, while TunState explains why. UDPCounters keeps
// the existing owner rule: an unavailable owner is null, not a false zero.
type UDPStatusData struct {
	UDPMode     contract.UDPMode  `json:"udp_mode"`
	UDPFailover bool              `json:"udp_failover"`
	TunState    contract.TunState `json:"tun_state"`
	// The TUN UDP view, present only while coverage is confirmed on.
	UDPDesired      *contract.TunUDPRoute   `json:"udp_desired,omitempty"`
	UDPState        *contract.TunUDPState   `json:"udp_state,omitempty"`
	UDPAppliedRoute *contract.TunUDPRoute   `json:"udp_applied_route,omitempty"`
	UDPLast         *contract.TunUDPLast    `json:"udp_last,omitempty"`
	EngineDown      *contract.TunEngineDown `json:"engine_down,omitempty"`
	// UDPCounters merges the engine- and TUN-owned counters from status.
	UDPCounters map[contract.UDPCounter]*uint64 `json:"udp_counters"`
	// Warnings is the same fixed, destination-free UDP warning set status
	// reports; it names no destination, domain or secret.
	Warnings []string `json:"warnings"`
}

// udpStatusOp reports the configured wish and the applied TUN UDP view without a
// full status call. It reuses tunStatus/deriveTunUDP and udpCountersStatus so
// the values cannot drift from `status`.
func (s *Service) udpStatusOp(ctx context.Context) (UDPStatusData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap := s.Snapshot()
	st := s.tunStatus(ctx, snap)
	out := UDPStatusData{
		UDPMode:     effectiveUDPMode(snap.Config.UDPMode),
		UDPFailover: snap.Config.UDPFailover,
		TunState:    st.State,
		UDPCounters: s.udpCountersStatus(&st),
	}
	// Only confirmed coverage has a real route view. Off, unavailable, error
	// and transitional states leave the fields absent rather than reporting a
	// lease or a desired route as if it had been applied.
	if st.State == contract.TunOn {
		desired, state, route, last := st.UDPDesired, st.UDPState, st.UDPAppliedRoute, st.UDPLast
		out.UDPDesired = &desired
		out.UDPState = &state
		out.UDPAppliedRoute = &route
		out.UDPLast = &last
		out.EngineDown = st.EngineDown
	}
	out.Warnings = s.udpStatusWarnings(snap, &st, s.listenersOpen, s.stopped)
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out, nil
}

// UDPModeData is the `udp mode` payload. Closed carries the live switch's close
// report, so an idempotent set is visibly no-close instead of silent.
type UDPModeData struct {
	UDPMode contract.UDPMode `json:"udp_mode"`
	Closed  CloseData        `json:"closed"`
	Notice  string           `json:"notice,omitempty"`
}

// udpModeOp validates and applies one live udp_mode switch. It shares
// applyUDPModeSetting with `config set udp_mode`: TUN `tun.configure` first when
// coverage is active, then the relay, then the persist with the documented
// rollback (docs/contracts.md §11.2 guarantee 3). An unknown value is a usage
// error and nothing is applied or persisted.
func (s *Service) udpModeOp(ctx context.Context, raw string) (UDPModeData, error) {
	next, ok := contract.ParseUDPMode(raw)
	if !ok {
		return UDPModeData{}, usage("udp mode must be off, on-block or on-fallback")
	}
	applied, err := s.applyUDPModeSetting(ctx, next)
	if err != nil {
		return UDPModeData{}, err
	}
	return UDPModeData{
		UDPMode: applied.Values.UDPMode,
		Closed:  CloseData{Count: applied.Report.Closed, Pending: applied.Report.PendingCancel},
		Notice:  udpModeNotice,
	}, nil
}

// UDPFailoverData is the `udp failover` payload. A toggle changes only new flow
// admission: it closes no flow, touches no TUN route and does not move the
// policy version (D69).
type UDPFailoverData struct {
	UDPFailover bool   `json:"udp_failover"`
	Notice      string `json:"notice,omitempty"`
}

// udpFailoverOp validates and persists the opt-in pre-send failover. It reuses
// the config set path so there is one stored value and no second policy.
func (s *Service) udpFailoverOp(ctx context.Context, raw string) (UDPFailoverData, error) {
	enabled, ok := parseUDPFailover(raw)
	if !ok {
		return UDPFailoverData{}, usage("udp failover must be on or off")
	}
	canonical := "off"
	if enabled {
		canonical = "on"
	}
	data, err := s.configSet(ctx, "udp_failover", canonical)
	if err != nil {
		return UDPFailoverData{}, err
	}
	return UDPFailoverData{UDPFailover: data.Values.UDPFailover, Notice: data.Notice}, nil
}

// parseUDPFailover accepts the two canonical values only; the CLI expands a
// unique on/off prefix before the request reaches control.
func parseUDPFailover(raw string) (bool, bool) {
	switch raw {
	case "on":
		return true, true
	case "off":
		return false, true
	default:
		return false, false
	}
}
