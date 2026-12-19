package tun

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	"routelatch/internal/contract"
)

// The UDP path is live only when the engine's SOCKS listener accepts a TCP
// connection and completes a SOCKS5 UDP ASSOCIATE handshake through its BND
// reply. A TCP accept alone is not proof: an engine without the UDP relay
// answers 0x07 and the path would otherwise be reported as proxied while every
// datagram is lost (docs/contracts.md §11.4).
//
// The probe sends no datagram, so it creates no engine-side UDP flow and no
// ConnectionRegistry entry; it is therefore outside the flow caps and the D13
// sweep. The returned BND.ADDR is deliberately ignored: it is loopback, and a
// wildcard reply is valid without opening a relay socket from this side. The
// TCP control connection is closed before the probe returns, which closes the
// association the engine created. Nothing here logs or stores the target
// (D21).

const (
	probeIntervalDefault  = 500 * time.Millisecond
	probeTimeoutDefault   = 400 * time.Millisecond
	probeFailThreshold    = 2
	probeRecoverThreshold = 2
)

// LivenessProbe checks the engine's UDP path. target is the loopback SOCKS
// address from the root-owned service config, never a destination.
type LivenessProbe func(ctx context.Context, target string) error

// probeSocksUDP performs the production handshake. Both handshake replies are
// bounded by ctx, which the loop sets to probeTimeout.
func probeSocksUDP(ctx context.Context, target string) error {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		return err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	// Greeting: SOCKS5, no authentication.
	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return err
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return err
	}
	if greeting[0] != 0x05 || greeting[1] != 0x00 {
		return fmt.Errorf("socks5 probe: authentication method not accepted")
	}

	// UDP ASSOCIATE with an unspecified source: the engine pins the first
	// observed source port. The advertised address is not used by the probe.
	request := []byte{0x05, 0x03, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	if _, err := conn.Write(request); err != nil {
		return err
	}
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return err
	}
	if head[0] != 0x05 {
		return fmt.Errorf("socks5 probe: wrong reply version")
	}
	if head[1] != 0x00 {
		return fmt.Errorf("socks5 probe: udp associate refused")
	}
	var addrLen int
	switch head[3] {
	case 0x01:
		addrLen = net.IPv4len
	case 0x04:
		addrLen = net.IPv6len
	case 0x03:
		// A domain is not a valid BND address, so its length byte is the only
		// thing to consume.
		var n [1]byte
		if _, err := io.ReadFull(conn, n[:]); err != nil {
			return err
		}
		addrLen = int(n[0])
	default:
		return fmt.Errorf("socks5 probe: unknown reply address type")
	}
	// Drain the address and port to the BND reply (a wildcard address is
	// valid); the values are discarded.
	tail := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, tail); err != nil {
		return err
	}
	return nil
}

// probeEnabled reports whether a probe may run: coverage must be positively on
// and the UDP route proxied by policy. off never probes.
func (s *Service) probeEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == contract.TunOn && s.udpMode != contract.UDPModeOff
}

// probeLoop runs the liveness check until ctx is cancelled. It is started
// after adoption and only calls the probe while coverage is on and the mode is
// not off. A threshold of consecutive results prevents a single transient
// failure or success from flapping the route.
func (s *Service) probeLoop(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.probeOnce(ctx)
		timer.Reset(s.probeInterval)
	}
}

// probeOnce performs one liveness observation. Route switches take opMu so
// they serialize with configure/enable/disable and never race a core teardown.
func (s *Service) probeOnce(ctx context.Context) {
	if !s.probeEnabled() {
		s.resetProbeCounts()
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, s.probeTimeout)
	err := s.probe(probeCtx, s.cfg.SocksAddress)
	cancel()
	if ctx.Err() != nil {
		return
	}

	s.mu.Lock()
	if s.state != contract.TunOn || s.udpMode == contract.UDPModeOff {
		s.resetProbeCountsLocked()
		s.mu.Unlock()
		return
	}
	if err == nil {
		s.probeFails = 0
		s.probeSuccesses++
	} else {
		s.probeSuccesses = 0
		s.probeFails++
	}
	down := err != nil && s.probeFails >= s.probeFailThreshold
	up := err == nil && s.probeSuccesses >= s.probeRecoverThreshold
	dead := s.udpDead
	s.mu.Unlock()

	switch {
	case down && !dead:
		s.applyEngineDown(true)
	case up && dead:
		s.applyEngineDown(false)
	}
}

// closeEngineDownLocked closes the newest episode if it is still open. It is
// used on recovery and when coverage selects off, which no longer uses (or
// probes) the engine path. Callers hold mu.
func (s *Service) closeEngineDownLocked(now time.Time) {
	n := len(s.engineDown)
	if n == 0 || !s.engineDown[n-1].Active() {
		return
	}
	s.engineDown[n-1].Until = now
	s.engineDown = pruneEngineDown(s.engineDown, now, engineDownRingTTL)
}

func (s *Service) resetProbeCounts() {
	s.mu.Lock()
	s.resetProbeCountsLocked()
	s.mu.Unlock()
}

func (s *Service) resetProbeCountsLocked() {
	s.probeFails = 0
	s.probeSuccesses = 0
}

// deadRouteForMode is the fixed engine-down path. on-fallback keeps UDP moving
// directly; on-block drops it through rl-block. off has no dead state.
func deadRouteForMode(mode contract.UDPMode) contract.TunUDPRoute {
	switch mode {
	case contract.UDPModeOnFallback:
		return contract.TunUDPRouteDirect
	case contract.UDPModeOnBlock:
		return contract.TunUDPRouteBlocked
	case contract.UDPModeOff:
		return contract.TunUDPRouteDirect
	default:
		return contract.TunUDPRouteBlocked
	}
}

// applyEngineDown installs the engine-down route (or restores the proxied one)
// through the same atomic rule replacement configure uses, flushes the
// source-keyed flows under the pinned bound, records the window in the lease
// and updates udp_last. on-block swaps the rule to rl-block: that is not a
// switch to direct, and it is what makes the drop and its counter honest
// (docs/contracts.md §11.4, §11.9 row 20).
func (s *Service) applyEngineDown(down bool) {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	if s.state != contract.TunOn || s.core == nil || s.udpMode == contract.UDPModeOff {
		s.mu.Unlock()
		return
	}
	mode := s.udpMode
	dnsMode := s.dnsMode
	target := contract.TunUDPRouteForMode(mode)
	if down {
		target = deadRouteForMode(mode)
	}
	if s.udpDead == down && s.udpRoute == target {
		s.mu.Unlock()
		return
	}
	core := s.core
	if down {
		if _, ok := core.(UDPDeadRouteController); !ok {
			// An older core cannot express the dead route. Keep the known
			// route and the honest status instead of claiming a switch.
			s.mu.Unlock()
			s.log.Printf("udp engine-down route unavailable: the core has no dead-route control")
			return
		}
	} else if _, ok := core.(UDPRouteController); !ok {
		s.mu.Unlock()
		s.log.Printf("udp recovery route unavailable: the core has no route control")
		return
	}
	prevRoute := s.udpRoute
	s.mu.Unlock()

	var err error
	if down {
		err = core.(UDPDeadRouteController).ReplaceUDPDeadRoute(mode, dnsMode)
	} else {
		err = core.(UDPRouteController).ReplaceUDPRoute(mode, dnsMode)
	}
	if err != nil {
		s.log.Printf("udp engine-down route switch failed")
		return
	}

	if rc, ok := core.(UDPRouteController); ok {
		res, pending := flushUDPFlowsBounded(rc, s.flushBound)
		s.mu.Lock()
		s.flushedFlows += uint64(res.flushed)
		if res.err != nil {
			// The route is already installed. A failed bounded flush is a
			// limitation to report, not a reason to put traffic back on a
			// dead path.
			s.countLateFlush(pending)
			s.log.Printf("udp engine-down flow flush did not finish within its bound")
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != contract.TunOn || s.core != core {
		// A concurrent disable won; do not record a route that no longer
		// exists.
		return
	}
	now := s.now()
	s.udpDead = down
	s.udpRoute = target
	if target != prevRoute {
		s.udpLast.Route = target
		s.udpLast.Since = now
		s.udpLast.Switches++
	}
	if down {
		count := uint64(1)
		if n := len(s.engineDown); n > 0 {
			count = s.engineDown[n-1].Count + 1
		}
		s.engineDown = pruneEngineDown(append(s.engineDown, contract.TunEngineDown{
			Since: now, Route: target, Count: count,
		}), now, engineDownRingTTL)
	} else {
		s.closeEngineDownLocked(now)
	}
	s.resetProbeCountsLocked()
	if err := s.writeLease(s.leaseDesired()); err != nil {
		// The route change is already live. Keep the in-memory window; a
		// later write (or the next switch) retries, and status stays truthful.
		s.log.Printf("udp engine-down window could not be persisted")
	}
}
