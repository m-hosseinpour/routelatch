package tun

import (
	"context"
	"errors"
	"time"

	"routelatch/internal/contract"
)

// UDPFlushBound is the pinned upper bound for closing TUN source-keyed UDP
// flows after a route swap. Flows that cannot be closed inside it make the
// switch a failure, never an `applied` claim (docs/contracts.md §11.2,
// §11.9 row 9).
const UDPFlushBound = 500 * time.Millisecond

// UDPRouteController is the part of a started core the service needs for a
// live route switch. The pinned core implements it with the router's atomic
// replace-all and the overlay's source-keyed flow flush. The DNS mode is part
// of the same atomic rule replacement so port 53 can swap between direct and
// relay without a core restart or a half-built table. A core that does not
// implement it cannot honour the bounded switch, so configure is
// `unsupported` instead of a fake apply (R-38, §12.3).
type UDPRouteController interface {
	ReplaceUDPRoute(mode contract.UDPMode, dnsMode contract.DNSMode) error
	FlushUDPFlows() (int, error)
}

// UDPDeadRouteController is the optional engine-down switch. It installs the
// fixed dead route for the mode through the same atomic replace-all: direct
// for on-fallback, rl-block for on-block. It preserves the DNS mode so an
// engine-down switch never turns pool DNS into direct DNS. A core without it
// keeps the known route and reports it honestly instead of switching to direct
// silently.
type UDPDeadRouteController interface {
	ReplaceUDPDeadRoute(mode contract.UDPMode, dnsMode contract.DNSMode) error
}

var errFlushTimeout = errors.New("the TUN UDP flow flush exceeded its bound")

type flushResult struct {
	flushed int
	err     error
}

// flushUDPFlowsBounded runs one flush under the pinned bound. The core's flush
// itself does no network I/O; the goroutine exists only so a defective or
// blocked core cannot hang the configure op past its guarantee.
func flushUDPFlowsBounded(rc UDPRouteController, bound time.Duration) (flushResult, <-chan flushResult) {
	done := make(chan flushResult, 1)
	pending := make(chan flushResult, 1)
	go func() {
		n, err := rc.FlushUDPFlows()
		res := flushResult{flushed: n, err: err}
		done <- res
		pending <- res
	}()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case res := <-done:
		return res, nil
	case <-timer.C:
		return flushResult{err: errFlushTimeout}, pending
	}
}

// countLateFlush keeps the monotonic flushed_flows counter truthful when a
// timed-out flush finishes after configure already returned. It never touches
// the route: the configure outcome has already been decided.
func (s *Service) countLateFlush(pending <-chan flushResult) {
	if pending == nil {
		return
	}
	go func() {
		res := <-pending
		if res.err == nil && res.flushed > 0 {
			s.mu.Lock()
			s.flushedFlows += uint64(res.flushed)
			s.mu.Unlock()
		}
	}()
}

// Configure applies one live UDP mode to a running TUN core. It omits DNS
// fields (legacy phase one) and delegates to ConfigureWithDNS.
func (s *Service) Configure(ctx context.Context, mode contract.UDPMode) (contract.TunUDPView, error) {
	return s.ConfigureWithDNS(ctx, mode, nil)
}

// ConfigureWithDNS applies one live UDP mode and optional DNS mode/target to a
// running TUN core. The rule swap (including port-53 direct/relay) is first,
// then the source-keyed flow flush under UDPFlushBound, then the lease update.
// A flush failure rolls the route and DNS state back and fails the configure;
// a failed rollback stays mismatch instead of claiming success
// (docs/contracts.md §11.2, §12.3).
func (s *Service) ConfigureWithDNS(ctx context.Context, mode contract.UDPMode, dns *contract.TunDNSSettings) (contract.TunUDPView, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.configure(ctx, mode, dns)
}

// configure holds opMu (serializing it with enable/disable) but releases mu
// before the flush. A concurrent Status can therefore observe
// udp_state=applying with the route that was just installed, while the flush
// is bounded. No other lifecycle mutation can stop the core during that gap.
func (s *Service) configure(ctx context.Context, mode contract.UDPMode, dns *contract.TunDNSSettings) (contract.TunUDPView, error) {
	if mode == "" {
		// An older engine does not send a mode. Defaulting to the safe on-block
		// route means it can never claim or receive direct UDP (R-38).
		mode = contract.DefaultUDPMode
	}
	if !mode.Valid() {
		s.mu.Lock()
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.Internal}
	}
	if dns != nil && !dns.Valid() {
		s.mu.Lock()
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.Internal}
	}

	s.mu.Lock()
	if s.state != contract.TunOn || s.core == nil {
		// No running core means there is no route to swap. The engine keeps
		// the configured value for the next enable; it must not claim applied.
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.StateLocked, Reason: contract.TunReasonConflict}
	}
	rc, ok := s.core.(UDPRouteController)
	if !ok {
		// An older core/helper cannot express the bounded switch. Blocked is
		// honest; direct is never claimed (R-38).
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable}
	}
	nextDNSMode, nextDNSForwarder, nextDNSFresh, err := s.resolveDNSSettingsLocked(dns)
	if err != nil {
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, err
	}
	if s.relay == nil {
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.Internal}
	}
	// An open engine-down window is the only truthful route until the probe
	// recovers. Configure must install the dead route for the new mode rather
	// than put UDP back on the dead path. off is the exception: it has no dead
	// state and selects the direct route explicitly.
	dead := s.udpDead && mode != contract.UDPModeOff
	nextRoute := contract.TunUDPRouteForMode(mode)
	if dead {
		nextRoute = deadRouteForMode(mode)
	}
	dnsChanged := nextDNSMode != s.dnsMode || nextDNSForwarder != s.forwarderTarget
	// A configure from the engine is positive proof the forwarder target is
	// configured. Even an unchanged target must retry when the relay is still
	// marked unhealthy (for example after adoption or an engine restart).
	dnsNeedsRefresh := nextDNSMode == contract.DNSModePool && !s.relay.Healthy()
	if s.udpState == contract.TunUDPStateApplied && s.udpMode == mode && s.udpRoute == nextRoute && !dnsChanged && !dnsNeedsRefresh {
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, nil
	}

	var deadCore UDPDeadRouteController
	if dead {
		var ok bool
		deadCore, ok = s.core.(UDPDeadRouteController)
		if !ok {
			// A core that cannot express the dead route must not claim the
			// normal (live) path while the engine is down (R-38).
			view := s.udpViewLocked()
			s.mu.Unlock()
			return view, &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable}
		}
	}

	prevMode, prevRoute, prevState := s.udpMode, s.udpRoute, s.udpState
	prevLast := s.udpLast
	prevDead := s.udpDead
	prevRing := append([]contract.TunEngineDown(nil), s.engineDown...)
	prevDNSMode, prevDNSForwarder := s.dnsMode, s.forwarderTarget
	prevRelayHealthy := s.relay.Healthy()
	changed := mode != prevMode || nextRoute != prevRoute

	// Prepare the relay for the requested DNS mode before pointing the rule at
	// it. Pool queries must find a forwarding listener; direct makes it inert.
	s.relay.Update(nextDNSMode, nextDNSForwarder, nextDNSMode == contract.DNSModePool && nextDNSFresh)
	s.setUDPState(contract.TunUDPStateApplying)
	if dead {
		err = deadCore.ReplaceUDPDeadRoute(mode, nextDNSMode)
	} else {
		err = rc.ReplaceUDPRoute(mode, nextDNSMode)
	}
	if err != nil {
		// AddRule builds and publishes atomically, so a failed swap left the
		// old table in place. Restore the relay to the old configuration.
		s.relay.Update(prevDNSMode, prevDNSForwarder, prevRelayHealthy)
		s.setUDPState(prevState)
		view := s.udpViewLocked()
		s.mu.Unlock()
		return view, &contract.TunError{Kind: contract.Internal, Err: err}
	}
	// The rule table now uses the new route and DNS mode even while old flows
	// are closing.
	s.udpRoute = nextRoute
	s.dnsMode = nextDNSMode
	s.forwarderTarget = nextDNSForwarder
	s.mu.Unlock()

	res, pending := flushUDPFlowsBounded(rc, s.flushBound)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushedFlows += uint64(res.flushed)
	if res.err != nil {
		return s.failConfigureLocked(rc, prevMode, prevRoute, prevState, prevLast,
			prevDNSMode, prevDNSForwarder, prevRelayHealthy, nextRoute, changed, res, pending)
	}

	s.udpMode = mode
	s.udpRoute = nextRoute
	s.udpState = contract.TunUDPStateApplied
	s.dnsFresh = true
	if changed {
		s.udpLast.Route = nextRoute
		s.udpLast.Since = s.now()
		s.udpLast.Switches++
	}
	if dead {
		// The open window now describes the dead path of the new mode; the
		// episode itself (and its cumulative count) is unchanged.
		if n := len(s.engineDown); n > 0 && s.engineDown[n-1].Active() {
			s.engineDown[n-1].Route = nextRoute
		}
	}
	if mode == contract.UDPModeOff {
		// off never probes or uses the engine path, so an open engine-down
		// window ends here instead of staying active forever. The ring keeps
		// it as the recent window.
		s.udpDead = false
		s.closeEngineDownLocked(s.now())
		s.resetProbeCountsLocked()
	}
	if err := s.writeLease(s.leaseDesired()); err != nil {
		// Keep the lease, config value and live route together: undo the
		// swap rather than leaving a route the engine will not persist.
		if rollbackErr := s.replaceUDPRouteAs(rc, prevMode, prevDNSMode, prevDead); rollbackErr != nil {
			s.udpRoute = nextRoute
			s.udpState = contract.TunUDPStateMismatch
			if changed {
				s.udpLast.Route = nextRoute
				s.udpLast.Since = s.now()
				s.udpLast.Switches++
			}
			if nextDNSMode == contract.DNSModePool && s.relay != nil {
				s.relay.Update(nextDNSMode, nextDNSForwarder, false)
			}
			_ = s.writeLease(s.leaseDesired())
			s.notifyUDPState(contract.TunUDPStateMismatch)
			return s.udpViewLocked(), &contract.TunError{Kind: contract.Internal, Err: err}
		}
		s.udpMode, s.udpRoute, s.udpState = prevMode, prevRoute, prevState
		s.dnsMode, s.forwarderTarget = prevDNSMode, prevDNSForwarder
		if s.relay != nil {
			s.relay.Update(prevDNSMode, prevDNSForwarder, prevRelayHealthy)
		}
		s.udpLast = prevLast
		s.udpDead, s.engineDown = prevDead, prevRing
		s.notifyUDPState(prevState)
		return s.udpViewLocked(), &contract.TunError{Kind: contract.Internal, Err: err}
	}
	s.notifyUDPState(contract.TunUDPStateApplied)
	return s.udpViewLocked(), nil
}

// failConfigureLocked handles a flush error or timeout. The route and DNS
// state are rolled back; only a failed rollback leaves mismatch, and then the
// remaining flows are force-closed and counted (docs/contracts.md §11.2
// guarantee 3, §12.3).
func (s *Service) failConfigureLocked(rc UDPRouteController, prevMode contract.UDPMode, prevRoute contract.TunUDPRoute, prevState contract.TunUDPState, prevLast contract.TunUDPLast, prevDNSMode contract.DNSMode, prevDNSForwarder string, prevRelayHealthy bool, nextRoute contract.TunUDPRoute, changed bool, res flushResult, pending <-chan flushResult) (contract.TunUDPView, error) {
	nextDNSMode, nextDNSForwarder := s.dnsMode, s.forwarderTarget
	if rollbackErr := s.replaceUDPRouteAs(rc, prevMode, prevDNSMode, s.udpDead); rollbackErr != nil {
		s.udpRoute = nextRoute
		s.udpState = contract.TunUDPStateMismatch
		if changed {
			s.udpLast.Route = nextRoute
			s.udpLast.Since = s.now()
			s.udpLast.Switches++
		}
		if nextDNSMode == contract.DNSModePool && s.relay != nil {
			s.relay.Update(nextDNSMode, nextDNSForwarder, false)
		}
		if res.err == errFlushTimeout {
			s.countLateFlush(pending)
		} else if n, err := rc.FlushUDPFlows(); err == nil {
			s.flushedFlows += uint64(n)
		}
		_ = s.writeLease(s.leaseDesired())
		s.notifyUDPState(contract.TunUDPStateMismatch)
		return s.udpViewLocked(), &contract.TunError{Kind: contract.Internal, Err: res.err}
	}
	// The route is back on the last applied mode. A timed-out flush may still
	// finish in the background; count it then without changing the state.
	s.countLateFlush(pending)
	s.udpMode, s.udpRoute, s.udpState = prevMode, prevRoute, prevState
	s.dnsMode, s.forwarderTarget = prevDNSMode, prevDNSForwarder
	if s.relay != nil {
		s.relay.Update(prevDNSMode, prevDNSForwarder, prevRelayHealthy)
	}
	s.udpLast = prevLast
	s.notifyUDPState(prevState)
	return s.udpViewLocked(), &contract.TunError{Kind: contract.Internal, Err: res.err}
}

// replaceUDPRouteAs restores or installs the route that belongs to mode and
// dnsMode. While the engine-down window is open, the dead route is the only
// truthful one, so a rollback must not put traffic back on the dead path.
func (s *Service) replaceUDPRouteAs(rc UDPRouteController, mode contract.UDPMode, dnsMode contract.DNSMode, dead bool) error {
	if dead && mode != contract.UDPModeOff {
		if controller, ok := s.core.(UDPDeadRouteController); ok {
			return controller.ReplaceUDPDeadRoute(mode, dnsMode)
		}
	}
	return rc.ReplaceUDPRoute(mode, dnsMode)
}

func (s *Service) udpViewLocked() contract.TunUDPView {
	route := s.udpRoute
	if s.state != contract.TunOn {
		// No live route is applied while coverage is off or transitional.
		route = contract.TunUDPRouteUnknown
	}
	view := contract.TunUDPView{
		Mode:         s.udpMode,
		Route:        route,
		State:        s.udpState,
		Last:         s.udpLast,
		FlushedFlows: s.flushedFlows,
	}
	if n := len(s.engineDown); n > 0 {
		window := s.engineDown[n-1]
		view.EngineDown = &window
	}
	if counter, ok := s.core.(UDPFlowController); ok {
		if metrics, err := counter.UDPMetrics(); err == nil {
			view.BlockedEngineDown = metrics.BlockedEngineDown
			view.DroppedCaps = metrics.Dropped
		}
	}
	return view
}

func (s *Service) leaseDesiredToken(on bool) string {
	if !on {
		return "off"
	}
	if s.dnsMode == contract.DNSModePool {
		// Outside on|off so an old helper's readLease rejects a pool-required
		// lease instead of adopting it as phase-one direct DNS (§12.3.9).
		return "on-pool"
	}
	return "on"
}

func (s *Service) leaseDesired() string {
	return s.leaseDesiredToken(s.desired)
}

func (s *Service) setUDPState(state contract.TunUDPState) {
	if s.udpState == state {
		return
	}
	s.udpState = state
	s.notifyUDPState(state)
}

func (s *Service) notifyUDPState(state contract.TunUDPState) {
	if s.onUDPState != nil {
		s.onUDPState(state)
	}
}

// resetUDPLocked restores the safe defaults when a lease from another boot is
// discarded. The mode is on-block, never direct.
func (s *Service) resetUDPLocked() {
	s.udpMode = contract.DefaultUDPMode
	s.udpRoute = contract.TunUDPRouteProxied
	s.udpState = contract.TunUDPStateApplied
	s.udpLast = contract.TunUDPLast{Route: contract.TunUDPRouteProxied}
	s.udpDead = false
	s.engineDown = nil
}
