package tun

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// fakeProxy is a minimal SOCKS5 server for the probe handshake tests. It never
// opens a relay; only the replies matter.
func fakeProxy(t *testing.T, reply []byte, refuseGreeting bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		greeting := make([]byte, 3)
		if _, err := readFull(conn, greeting); err != nil {
			return
		}
		if refuseGreeting {
			_, _ = conn.Write([]byte{0x05, 0xff})
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00})
		request := make([]byte, 10)
		if _, err := readFull(conn, request); err != nil {
			return
		}
		_, _ = conn.Write(reply)
	}()
	return ln.Addr().String()
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// TestProbeSocksUDPHandshake pins the liveness handshake: success reads the
// BND reply even for a wildcard address, a refused ASSOCIATE fails, and an
// unreachable listener fails.
func TestProbeSocksUDPHandshake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	ok := fakeProxy(t, []byte{0x05, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x12, 0x34}, false)
	if err := probeSocksUDP(ctx, ok); err != nil {
		t.Fatalf("wildcard BND probe failed: %v", err)
	}
	ipv6 := fakeProxy(t, append([]byte{0x05, 0x00, 0x00, 0x04}, append(make([]byte, 16), 0x00, 0x35)...), false)
	if err := probeSocksUDP(ctx, ipv6); err != nil {
		t.Fatalf("IPv6 BND probe failed: %v", err)
	}
	refused := fakeProxy(t, []byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0}, false)
	if err := probeSocksUDP(ctx, refused); err == nil {
		t.Fatal("probe accepted a refused UDP ASSOCIATE")
	}
	badAuth := fakeProxy(t, nil, true)
	if err := probeSocksUDP(ctx, badAuth); err == nil {
		t.Fatal("probe accepted a refused authentication method")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	if err := probeSocksUDP(ctx, closed); err == nil {
		t.Fatal("probe accepted an unreachable listener")
	}
}

// probeService builds an enabled service whose core records the route swaps.
// mode is applied before the first core is built, like a lease adoption.
func probeService(t *testing.T, mode contract.UDPMode, opts Options) (*Service, *fakeCore) {
	t.Helper()
	dir := t.TempDir()
	netw := &fakeNetwork{}
	factory := &fakeFactory{onStart: func() { netw.present = true }}
	opts.Config = ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"}
	opts.CoreFactory = factory
	opts.Network = netw
	opts.LeasePath = filepath.Join(dir, "lease.json")
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.BootID == nil {
		opts.BootID = func() string { return "boot-test" }
	}
	svc, err := NewService(opts)
	if err != nil {
		t.Fatal(err)
	}
	svc.udpMode = mode
	if err := svc.Enable(context.Background()); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if len(factory.cores) != 1 {
		t.Fatalf("cores=%d", len(factory.cores))
	}
	return svc, factory.cores[0]
}

func startProbe(t *testing.T, svc *Service) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.probeLoop(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return cancel
}

func waitUntil(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func routeOf(svc *Service) contract.TunUDPRoute {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.udpRoute
}

func engineDownOf(svc *Service) []contract.TunEngineDown {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return append([]contract.TunEngineDown(nil), svc.engineDown...)
}

// TestProbeLoopSwitchesOnFallbackDirectAndBack covers the documented
// on-fallback transport fallback and recovery.
func TestProbeLoopSwitchesOnFallbackDirectAndBack(t *testing.T) {
	var healthy atomic.Bool
	probe := func(context.Context, string) error {
		if healthy.Load() {
			return nil
		}
		return errors.New("engine path down")
	}
	svc, core := probeService(t, contract.UDPModeOnFallback, Options{
		Probe: probe, ProbeInterval: 10 * time.Millisecond, ProbeTimeout: 20 * time.Millisecond,
		ProbeFailThreshold: 2, ProbeRecoverThreshold: 2,
	})
	startProbe(t, svc)

	waitUntil(t, 2*time.Second, "on-fallback direct route", func() bool {
		return routeOf(svc) == contract.TunUDPRouteDirect
	})
	s := svc.currentStatus()
	if s.UDPView == nil || s.UDPView.EngineDown == nil || !s.UDPView.EngineDown.Active() {
		t.Fatalf("status view lacks an active engine-down window: %+v", s.UDPView)
	}
	if s.UDPView.EngineDown.Route != contract.TunUDPRouteDirect || s.UDPView.EngineDown.Count != 1 {
		t.Fatalf("engine-down window = %+v", s.UDPView.EngineDown)
	}
	if s.UDPView.Last.Route != contract.TunUDPRouteDirect || s.UDPView.Last.Switches != 1 {
		t.Fatalf("udp_last = %+v", s.UDPView.Last)
	}
	if core.deadApplied() != 1 {
		t.Fatalf("dead route installs = %d, want 1", core.deadApplied())
	}

	healthy.Store(true)
	waitUntil(t, 2*time.Second, "recovery to proxied", func() bool {
		return routeOf(svc) == contract.TunUDPRouteProxied
	})
	s = svc.currentStatus()
	if s.UDPView.Last.Route != contract.TunUDPRouteProxied || s.UDPView.Last.Switches != 2 {
		t.Fatalf("udp_last after recovery = %+v", s.UDPView.Last)
	}
	if s.UDPView.EngineDown == nil || s.UDPView.EngineDown.Active() {
		t.Fatalf("recovered window should be closed: %+v", s.UDPView.EngineDown)
	}
}

// TestProbeOnBlockBlocksAndCounts pins the chosen on-block interpretation:
// the UDP rule moves to rl-block (not direct) and the blackhole drop total is
// reported as blocked_engine_down.
func TestProbeOnBlockBlocksAndCounts(t *testing.T) {
	svc, core := probeService(t, contract.UDPModeOnBlock, Options{
		Probe:              func(context.Context, string) error { return errors.New("down") },
		ProbeInterval:      10 * time.Millisecond,
		ProbeTimeout:       20 * time.Millisecond,
		ProbeFailThreshold: 2,
	})
	core.udpMetrics = UDPMetrics{BlockedEngineDown: 7, Dropped: 5}
	startProbe(t, svc)

	waitUntil(t, 2*time.Second, "on-block engine-down route", func() bool {
		return routeOf(svc) == contract.TunUDPRouteBlocked
	})
	s := svc.currentStatus()
	if s.UDPView == nil || s.UDPView.EngineDown == nil || s.UDPView.EngineDown.Route != contract.TunUDPRouteBlocked {
		t.Fatalf("engine-down window = %+v", s.UDPView)
	}
	if s.UDPView.BlockedEngineDown != 7 {
		t.Fatalf("blocked_engine_down = %d, want 7", s.UDPView.BlockedEngineDown)
	}
	if s.UDPView.DroppedCaps != 5 {
		t.Fatalf("dropped_caps = %d, want 5", s.UDPView.DroppedCaps)
	}
	if s.UDPView.Last.Route != contract.TunUDPRouteBlocked || s.UDPView.Last.Switches != 1 {
		t.Fatalf("udp_last = %+v", s.UDPView.Last)
	}
}

// TestProbeOffNeverProbes pins that off never probes and never switches.
func TestProbeOffNeverProbes(t *testing.T) {
	var calls atomic.Int64
	probe := func(context.Context, string) error {
		calls.Add(1)
		return errors.New("would switch if called")
	}
	svc, core := probeService(t, contract.UDPModeOff, Options{
		Probe: probe, ProbeInterval: 5 * time.Millisecond, ProbeTimeout: 10 * time.Millisecond,
	})
	startProbe(t, svc)
	time.Sleep(80 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatalf("off mode ran %d probes", calls.Load())
	}
	if routeOf(svc) != contract.TunUDPRouteDirect || core.deadApplied() != 0 {
		t.Fatalf("off route=%s dead=%d", routeOf(svc), core.deadApplied())
	}
}

// TestConfigureOffClosesEngineDownWindow pins that switching to off stops
// probing and closes the open window instead of leaving an eternal active
// engine-down episode.
func TestConfigureOffClosesEngineDownWindow(t *testing.T) {
	var calls atomic.Int64
	probe := func(context.Context, string) error {
		calls.Add(1)
		return errors.New("down")
	}
	svc, _ := probeService(t, contract.UDPModeOnFallback, Options{
		Probe: probe, ProbeInterval: 5 * time.Millisecond, ProbeTimeout: 10 * time.Millisecond,
		ProbeFailThreshold: 1,
	})
	startProbe(t, svc)
	waitUntil(t, 2*time.Second, "engine-down window", func() bool {
		ring := engineDownOf(svc)
		return len(ring) == 1 && ring[0].Active()
	})
	if _, err := svc.Configure(context.Background(), contract.UDPModeOff); err != nil {
		t.Fatal(err)
	}
	ring := engineDownOf(svc)
	if len(ring) != 1 || ring[0].Active() {
		t.Fatalf("off left an active engine-down window: %+v", ring)
	}
	if routeOf(svc) != contract.TunUDPRouteDirect {
		t.Fatalf("off route = %s, want direct", routeOf(svc))
	}
	before := calls.Load()
	time.Sleep(60 * time.Millisecond)
	if calls.Load() != before {
		t.Fatalf("off kept probing: %d -> %d calls", before, calls.Load())
	}
}

// TestConfigureWhileEngineDownInstallsDeadRoute pins the configure/death
// interaction: a configure that arrives while the engine-down window is open
// must keep the dead route for the (new) mode instead of putting UDP back on
// the dead path and claiming applied.
func TestConfigureWhileEngineDownInstallsDeadRoute(t *testing.T) {
	cases := []struct {
		name string
		next contract.UDPMode
		want contract.TunUDPRoute
	}{
		{"same mode", contract.UDPModeOnFallback, contract.TunUDPRouteDirect},
		{"switch to on-block", contract.UDPModeOnBlock, contract.TunUDPRouteBlocked},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, core := probeService(t, contract.UDPModeOnFallback, Options{
				Probe:              func(context.Context, string) error { return errors.New("down") },
				ProbeInterval:      5 * time.Millisecond,
				ProbeTimeout:       10 * time.Millisecond,
				ProbeFailThreshold: 1,
			})
			startProbe(t, svc)
			waitUntil(t, 2*time.Second, "engine-down route", func() bool {
				return routeOf(svc) == contract.TunUDPRouteDirect
			})
			before := svc.currentStatus().UDPView.Last.Switches

			view, err := svc.Configure(context.Background(), tc.next)
			if err != nil {
				t.Fatalf("configure while dead: %v", err)
			}
			if view.Route != tc.want || view.State != contract.TunUDPStateApplied ||
				view.Last.Route != tc.want {
				t.Fatalf("configure view = %+v, want the dead route %s", view, tc.want)
			}
			if view.EngineDown == nil || !view.EngineDown.Active() || view.EngineDown.Route != tc.want {
				t.Fatalf("engine_down = %+v, want the active %s window", view.EngineDown, tc.want)
			}
			if tc.next == contract.UDPModeOnFallback && view.Last.Switches != before {
				t.Fatalf("same-mode configure switched udp_last %d -> %d", before, view.Last.Switches)
			}
			if got := core.deadApplied(); got == 0 {
				t.Fatal("configure never installed a dead route")
			}
			// The probe is still failing: the dead route must stick rather than
			// being replaced by the next probe tick.
			time.Sleep(30 * time.Millisecond)
			if got := routeOf(svc); got != tc.want {
				t.Fatalf("route after configure while dead = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestProbeSwitchWithinTwoSeconds pins the documented detection target with
// the production defaults and a probe that blocks for part of its budget.
func TestProbeSwitchWithinTwoSeconds(t *testing.T) {
	probe := func(ctx context.Context, _ string) error {
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
		}
		return errors.New("down")
	}
	svc, _ := probeService(t, contract.UDPModeOnFallback, Options{Probe: probe})
	start := time.Now()
	startProbe(t, svc)
	waitUntil(t, 3*time.Second, "default-interval switch", func() bool {
		return routeOf(svc) == contract.TunUDPRouteDirect
	})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("engine-down switch took %v, target is <=2s", elapsed)
	}
}

// TestEngineDownRingLeaseRoundTrip covers the bounded lease ring: the recent
// window survives a service restart, stale entries are pruned and the ring
// keeps at most 64 episodes.
func TestEngineDownRingLeaseRoundTrip(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	svc, _ := probeService(t, contract.UDPModeOnFallback, Options{
		Probe:              func(context.Context, string) error { return errors.New("down") },
		ProbeInterval:      5 * time.Millisecond,
		ProbeTimeout:       10 * time.Millisecond,
		ProbeFailThreshold: 1,
		Now:                func() time.Time { return now },
	})
	startProbe(t, svc)
	waitUntil(t, 2*time.Second, "engine-down window", func() bool { return len(engineDownOf(svc)) == 1 })

	rec, ok := svc.readLease()
	if !ok || len(rec.UDPEngineDown) != 1 || rec.UDPEngineDown[0].Route != "direct" {
		t.Fatalf("lease engine_down = %+v", rec.UDPEngineDown)
	}
	raw, err := os.ReadFile(svc.leasePath)
	if err != nil {
		t.Fatal(err)
	}
	// The lease now records only validated loopback relay/forwarder targets
	// (contracts §12.3.9); no resolver URL, query or destination may appear.
	for _, banned := range []string{"canary", "example.", "https://", "203.0.113."} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("lease exposed %q: %s", banned, raw)
		}
	}
	if normalized, ok := contract.NormalizeLoopbackTarget(rec.DNSRelayTarget); !ok || normalized != rec.DNSRelayTarget {
		t.Fatalf("lease relay target=%q, want a loopback listener", rec.DNSRelayTarget)
	}

	// A restarted service in the same boot keeps the open window.
	svc2, err := NewService(Options{
		Config:      ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory: &fakeFactory{}, Network: &fakeNetwork{},
		LeasePath: svc.leasePath, Now: func() time.Time { return now },
		BootID: func() string { return "boot-test" },
	})
	if err != nil {
		t.Fatal(err)
	}
	svc2.mu.Lock()
	svc2.loadLeaseUDP(rec)
	svc2.mu.Unlock()
	if !svc2.udpDead || len(svc2.engineDown) != 1 || !svc2.engineDown[0].Active() {
		t.Fatalf("restart lost the engine-down window: dead=%v ring=%+v", svc2.udpDead, svc2.engineDown)
	}
	if svc2.udpLast.Route != contract.TunUDPRouteDirect || svc2.udpLast.Switches != 1 {
		t.Fatalf("restart lost udp_last: %+v", svc2.udpLast)
	}

	// The newest closed episode survives the TTL so the cumulative count
	// cannot restart at 1 after a quiet period; older history is still
	// discarded (docs/contracts.md §11.2).
	old := now.Add(-25 * time.Hour)
	kept := pruneEngineDown([]contract.TunEngineDown{
		{Since: old.Add(-time.Hour), Until: old.Add(-time.Hour + time.Second), Route: contract.TunUDPRouteDirect, Count: 4},
		{Since: old, Until: old.Add(time.Second), Route: contract.TunUDPRouteDirect, Count: 5},
	}, now, engineDownRingTTL)
	if len(kept) != 1 || kept[0].Count != 5 {
		t.Fatalf("pruned stale ring = %+v, want only the newest entry and its count", kept)
	}
	for i := 0; i < 100; i++ {
		at := now.Add(-time.Minute)
		svc2.engineDown = append(svc2.engineDown, contract.TunEngineDown{
			Since: at, Until: at.Add(time.Second), Route: contract.TunUDPRouteDirect, Count: uint64(i + 2),
		})
	}
	pruned := pruneEngineDown(svc2.engineDown, now, engineDownRingTTL)
	if len(pruned) != engineDownRingLimit {
		t.Fatalf("ring length = %d, want %d", len(pruned), engineDownRingLimit)
	}
	for _, entry := range pruned {
		if entry.Since.Before(now.Add(-engineDownRingTTL)) {
			t.Fatalf("expired entry survived: %+v", entry)
		}
	}
}

// TestProbeLeaseAndStatusCarryNoDestination is the D21 check for the probe
// surface: only the configured loopback target reaches the probe, and neither
// the lease nor the status view contains a destination canary.
func TestProbeLeaseAndStatusCarryNoDestination(t *testing.T) {
	var seen atomic.Value
	probe := func(_ context.Context, target string) error {
		seen.Store(target)
		return errors.New("down")
	}
	svc, _ := probeService(t, contract.UDPModeOnFallback, Options{
		Probe: probe, ProbeInterval: 5 * time.Millisecond, ProbeTimeout: 10 * time.Millisecond,
		ProbeFailThreshold: 1,
	})
	startProbe(t, svc)
	waitUntil(t, 2*time.Second, "engine-down window", func() bool { return len(engineDownOf(svc)) == 1 })

	if got, _ := seen.Load().(string); got != "127.0.0.1:1080" {
		t.Fatalf("probe target = %q, want the loopback SOCKS address", got)
	}
	canary := "rl-udp-probe-canary.invalid"
	lease, err := os.ReadFile(svc.leasePath)
	if err != nil {
		t.Fatal(err)
	}
	statusRaw, err := json.Marshal(svc.currentStatus())
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"lease": string(lease), "status": string(statusRaw)} {
		if strings.Contains(raw, canary) || strings.Contains(raw, "canary") {
			t.Fatalf("%s exposed a destination canary: %s", name, raw)
		}
	}
}
