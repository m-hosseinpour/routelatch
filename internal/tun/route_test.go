package tun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
	confserial "github.com/xtls/xray-core/infra/conf/serial"

	"routelatch/internal/contract"
)

func TestUDPRouteForModeIsSingleMapping(t *testing.T) {
	cases := []struct {
		mode  contract.UDPMode
		route contract.TunUDPRoute
	}{
		{contract.UDPModeOff, contract.TunUDPRouteDirect},
		{contract.UDPModeOnBlock, contract.TunUDPRouteProxied},
		{contract.UDPModeOnFallback, contract.TunUDPRouteProxied},
		{contract.UDPMode("bogus"), contract.TunUDPRouteBlocked},
		{contract.UDPMode(""), contract.TunUDPRouteBlocked},
	}
	for _, tc := range cases {
		if got := contract.TunUDPRouteForMode(tc.mode); got != tc.route {
			t.Fatalf("mode %q -> %q, want %q", tc.mode, got, tc.route)
		}
	}
}

func TestBuildXrayRoutingPerMode(t *testing.T) {
	cases := []struct {
		mode contract.UDPMode
		udp  string
	}{
		{contract.UDPModeOff, udpDirectTag},
		{contract.UDPModeOnBlock, socksTag},
		{contract.UDPModeOnFallback, socksTag},
	}
	for _, tc := range cases {
		doc, err := buildXrayRouting(tc.mode, contract.DNSModeDirect)
		if err != nil {
			t.Fatalf("mode %q: %v", tc.mode, err)
		}
		if len(doc.Rules) != 4 {
			t.Fatalf("mode %q: rules=%d", tc.mode, len(doc.Rules))
		}
		if doc.Rules[0].Port != "53" || doc.Rules[0].OutboundTag != dnsDirectTag ||
			doc.Rules[0].Network != "tcp,udp" {
			t.Fatalf("mode %q: DNS rule changed: %+v", tc.mode, doc.Rules[0])
		}
		if doc.Rules[1].Network != "tcp" || doc.Rules[1].OutboundTag != socksTag ||
			len(doc.Rules[1].InboundTag) != 1 || doc.Rules[1].InboundTag[0] != inboundTag {
			t.Fatalf("mode %q: TCP rule changed: %+v", tc.mode, doc.Rules[1])
		}
		if doc.Rules[2].Network != "udp" || doc.Rules[2].OutboundTag != tc.udp {
			t.Fatalf("mode %q: UDP rule=%+v, want %s", tc.mode, doc.Rules[2], tc.udp)
		}
		if doc.Rules[3].OutboundTag != blockTag {
			t.Fatalf("mode %q: final rule changed: %+v", tc.mode, doc.Rules[3])
		}
	}
	if _, err := buildXrayRouting(contract.UDPMode("direct"), contract.DNSModeDirect); err == nil {
		t.Fatal("invalid mode produced a routing table")
	}
	if _, err := buildXrayRouting(contract.UDPModeOff, contract.DNSMode("bogus")); err == nil {
		t.Fatal("invalid DNS mode produced a routing table")
	}
}

func TestBuildXrayConfigCarriesDirectOutbound(t *testing.T) {
	// The live router can replace rules but cannot add outbounds, so the
	// direct freedom handler exists from core start and the UDP rule only
	// references it for the modes that need it.
	for _, mode := range contract.UDPModes() {
		raw, err := buildXrayConfig("127.0.0.1:1080", mode, contract.DNSModeDirect, testRelayTarget)
		if err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		var doc struct {
			Outbounds []xrayOutbound `json:"outbounds"`
			Routing   xrayRouting    `json:"routing"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, ob := range doc.Outbounds {
			if ob.Tag == udpDirectTag {
				found = true
				if ob.Protocol != "freedom" {
					t.Fatalf("mode %q: direct outbound protocol=%q", mode, ob.Protocol)
				}
			}
		}
		if !found {
			t.Fatalf("mode %q: missing %s outbound", mode, udpDirectTag)
		}
	}
}

func TestUDPFlushBoundIsPinned(t *testing.T) {
	if UDPFlushBound != 500*time.Millisecond {
		t.Fatalf("UDPFlushBound=%v, want 500ms", UDPFlushBound)
	}
}

// routeService builds an enabled service whose core supports the route
// controller. The event slice intentionally excludes network calls so tests can
// assert swap-before-flush ordering.
func routeService(t *testing.T, bound time.Duration, hook func(contract.TunUDPState)) (*Service, *fakeCore, *[]string, *fakeNetwork, string) {
	t.Helper()
	dir := t.TempDir()
	var events []string
	netw := &fakeNetwork{}
	factory := &fakeFactory{calls: &events, onStart: func() { netw.present = true }}
	svc, err := NewService(Options{
		Config:        ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory:   factory,
		Network:       netw,
		LeasePath:     filepath.Join(dir, "lease.json"),
		Now:           func() time.Time { return testNow },
		BootID:        func() string { return "boot-test" },
		UDPFlushBound: bound,
		OnUDPState:    hook,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Enable(context.Background()); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if len(factory.cores) != 1 {
		t.Fatalf("cores=%d", len(factory.cores))
	}
	return svc, factory.cores[0], &events, netw, filepath.Join(dir, "lease.json")
}

func TestConfigureSwapsThenFlushesAndPersistsLease(t *testing.T) {
	svc, core, events, _, leasePath := routeService(t, 0, nil)
	core.flushN = 2
	view, err := svc.Configure(context.Background(), contract.UDPModeOff)
	if err != nil {
		t.Fatalf("configure: %v", err)
	}
	if view.Mode != contract.UDPModeOff || view.Route != contract.TunUDPRouteDirect ||
		view.State != contract.TunUDPStateApplied || view.FlushedFlows != 2 {
		t.Fatalf("view=%+v", view)
	}
	if view.Last.Route != contract.TunUDPRouteDirect || view.Last.Switches != 1 {
		t.Fatalf("last=%+v, want direct with one switch", view.Last)
	}
	last := (*events)[len(*events)-2:]
	if len(last) != 2 || last[0] != "route.off" || last[1] != "udp.flush" {
		t.Fatalf("events=%v, want swap before flush", *events)
	}
	rec := readLeaseFile(t, leasePath)
	if rec.UDPMode != string(contract.UDPModeOff) || rec.UDPRoute != string(contract.TunUDPRouteDirect) ||
		rec.UDPLast.Route != string(contract.TunUDPRouteDirect) || rec.UDPLast.Switches != 1 {
		t.Fatalf("lease=%+v", rec)
	}
}

func TestConfigureFlushFailureRollsBackRoute(t *testing.T) {
	svc, core, _, _, leasePath := routeService(t, 0, nil)
	core.flushErr = errors.New("flush failed")
	view, err := svc.Configure(context.Background(), contract.UDPModeOff)
	if err == nil {
		t.Fatal("configure succeeded although the flush failed")
	}
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Internal {
		t.Fatalf("error=%v, want internal", err)
	}
	if len(core.replaces) != 2 || core.replaces[0] != contract.UDPModeOff || core.replaces[1] != contract.UDPModeOnBlock {
		t.Fatalf("replace calls=%v, want off then rollback", core.replaces)
	}
	if view.Mode != contract.UDPModeOnBlock || view.Route != contract.TunUDPRouteProxied ||
		view.State != contract.TunUDPStateApplied || view.Last.Switches != 0 {
		t.Fatalf("view after rollback=%+v", view)
	}
	if rec := readLeaseFile(t, leasePath); rec.UDPMode != string(contract.UDPModeOnBlock) || rec.UDPLast.Switches != 0 {
		t.Fatalf("lease after rollback=%+v", rec)
	}
}

func TestConfigureFlushTimeoutUsesPinnedBound(t *testing.T) {
	svc, core, _, _, _ := routeService(t, 25*time.Millisecond, nil)
	core.flushDelay = 80 * time.Millisecond
	core.flushN = 1
	start := time.Now()
	view, err := svc.Configure(context.Background(), contract.UDPModeOff)
	if err == nil {
		t.Fatal("configure succeeded although the flush exceeded its bound")
	}
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Fatalf("configure took %v, want it bounded well below a second", elapsed)
	}
	if view.Mode != contract.UDPModeOnBlock || view.State != contract.TunUDPStateApplied {
		t.Fatalf("view after timeout rollback=%+v", view)
	}
	// The late flush still counts, but never changes the route decision.
	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		st, _ := svc.Status(context.Background())
		if st.UDPView != nil && st.UDPView.FlushedFlows == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the late flushed flow was not counted")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConfigureRollbackFailureLeavesMismatch(t *testing.T) {
	svc, core, _, _, leasePath := routeService(t, 0, nil)
	core.flushErr = errors.New("flush failed")
	core.failReplaceFrom = 2 // the swap succeeds; the rollback fails
	view, err := svc.Configure(context.Background(), contract.UDPModeOff)
	if err == nil {
		t.Fatal("configure succeeded although the rollback failed")
	}
	if view.Mode != contract.UDPModeOnBlock || view.Route != contract.TunUDPRouteDirect ||
		view.State != contract.TunUDPStateMismatch || view.Last.Switches != 1 {
		t.Fatalf("view after failed rollback=%+v", view)
	}
	if rec := readLeaseFile(t, leasePath); !rec.UDPMismatch {
		t.Fatalf("lease did not record mismatch: %+v", rec)
	}
}

func TestConcurrentStatusSeesApplyingAndKnownRoute(t *testing.T) {
	svc, core, _, _, _ := routeService(t, 0, nil)
	core.flushStarted = make(chan struct{})
	core.flushRelease = make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := svc.Configure(context.Background(), contract.UDPModeOff)
		done <- err
	}()
	select {
	case <-core.flushStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("the configure did not reach the flush")
	}
	st, err := svc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.UDPView == nil || st.UDPView.State != contract.TunUDPStateApplying ||
		st.UDPView.Route != contract.TunUDPRouteDirect {
		t.Fatalf("status during flush=%+v, want applying on the new route", st.UDPView)
	}
	close(core.flushRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	st, _ = svc.Status(context.Background())
	if st.UDPView == nil || st.UDPView.State != contract.TunUDPStateApplied {
		t.Fatalf("status after flush=%+v", st.UDPView)
	}
}

func TestConfigureReportsApplyingThenApplied(t *testing.T) {
	var mu sync.Mutex
	var states []contract.TunUDPState
	hook := func(state contract.TunUDPState) {
		mu.Lock()
		states = append(states, state)
		mu.Unlock()
	}
	svc, _, _, _, _ := routeService(t, 0, hook)
	if _, err := svc.Configure(context.Background(), contract.UDPModeOff); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(states) != 2 || states[0] != contract.TunUDPStateApplying || states[1] != contract.TunUDPStateApplied {
		t.Fatalf("states=%v, want applying then applied", states)
	}
}

func TestConfigureWhileOffIsStateLocked(t *testing.T) {
	dir := t.TempDir()
	netw := &fakeNetwork{}
	factory := &fakeFactory{}
	svc, err := NewService(Options{
		Config:      ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory: factory,
		Network:     netw,
		LeasePath:   filepath.Join(dir, "lease.json"),
		Now:         func() time.Time { return testNow },
		BootID:      func() string { return "boot-test" },
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Configure(context.Background(), contract.UDPModeOff)
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.StateLocked {
		t.Fatalf("error=%v, want state_locked", err)
	}
}

type plainCore struct{}

func (plainCore) Start(context.Context) error { return nil }
func (plainCore) Stop(context.Context) error  { return nil }

type plainFactory struct{}

func (plainFactory) New(string, contract.UDPMode, contract.DNSMode, string) (Core, error) {
	return plainCore{}, nil
}

func TestConfigureOnOldCoreIsUnsupported(t *testing.T) {
	dir := t.TempDir()
	netw := &fakeNetwork{}
	svc, err := NewService(Options{
		Config:      ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory: plainFactory{},
		Network:     netw,
		LeasePath:   filepath.Join(dir, "lease.json"),
		Now:         func() time.Time { return testNow },
		BootID:      func() string { return "boot-test" },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Configure(context.Background(), contract.UDPModeOff)
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Unsupported || te.Reason != contract.TunReasonHelperUnavailable {
		t.Fatalf("error=%v, want unsupported/helper_unavailable", err)
	}
}

func TestLeaseSwitchCountSurvivesServiceRestart(t *testing.T) {
	dir := t.TempDir()
	leasePath := filepath.Join(dir, "lease.json")
	newSvc := func() (*Service, *fakeFactory, *fakeNetwork) {
		netw := &fakeNetwork{}
		var calls []string
		factory := &fakeFactory{calls: &calls, onStart: func() { netw.present = true }}
		svc, err := NewService(Options{
			Config:      ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
			CoreFactory: factory,
			Network:     netw,
			LeasePath:   leasePath,
			Now:         func() time.Time { return testNow },
			BootID:      func() string { return "boot-test" },
		})
		if err != nil {
			t.Fatal(err)
		}
		return svc, factory, netw
	}
	first, _, _ := newSvc()
	if err := first.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Configure(context.Background(), contract.UDPModeOff); err != nil {
		t.Fatal(err)
	}

	second, factory, _ := newSvc()
	second.adopt(context.Background())
	if len(factory.cores) != 1 {
		t.Fatalf("restart did not adopt coverage: cores=%d", len(factory.cores))
	}
	st, err := second.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.UDPView == nil || st.UDPView.Mode != contract.UDPModeOff ||
		st.UDPView.Route != contract.TunUDPRouteDirect || st.UDPView.Last.Switches != 1 {
		t.Fatalf("view after restart=%+v", st.UDPView)
	}
	view, err := second.Configure(context.Background(), contract.UDPModeOnBlock)
	if err != nil {
		t.Fatal(err)
	}
	if view.Last.Switches != 2 || view.Route != contract.TunUDPRouteProxied {
		t.Fatalf("view after second switch=%+v", view)
	}
}

func TestReplaceUDPRouteAcceptsFixedRulesOnPinnedCore(t *testing.T) {
	raw, err := buildXrayConfig("127.0.0.1:1080", contract.UDPModeOnBlock, contract.DNSModeDirect, testRelayTarget)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := confserial.LoadJSONConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(parsed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = inst.Close() }()
	c := &xrayCore{inst: inst}
	for _, mode := range contract.UDPModes() {
		for _, dnsMode := range contract.DNSModes() {
			if err := c.ReplaceUDPRoute(mode, dnsMode); err != nil {
				t.Fatalf("mode %q dns %q: the pinned router rejected the fixed rules: %v", mode, dnsMode, err)
			}
			if err := c.ReplaceUDPDeadRoute(mode, dnsMode); err != nil {
				t.Fatalf("dead mode %q dns %q: the pinned router rejected the fixed rules: %v", mode, dnsMode, err)
			}
		}
	}
}
