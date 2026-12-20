package tun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"

	"routelatch/internal/contract"
)

func TestXrayConfigDNSOutboundsAndPoolRule(t *testing.T) {
	const relayTarget = "127.0.0.1:53535"
	for _, dnsMode := range contract.DNSModes() {
		raw, err := buildXrayConfig("127.0.0.1:1080", contract.UDPModeOnBlock, dnsMode, relayTarget)
		if err != nil {
			t.Fatalf("dns %q: %v", dnsMode, err)
		}
		var doc struct {
			Log       xrayLog        `json:"log"`
			Outbounds []xrayOutbound `json:"outbounds"`
			Routing   xrayRouting    `json:"routing"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Log.LogLevel != "none" || doc.Log.Access != "none" || doc.Log.Error != "none" {
			t.Fatalf("dns %q: log=%+v", dnsMode, doc.Log)
		}
		if len(doc.Outbounds) != 5 {
			t.Fatalf("dns %q: outbounds=%d", dnsMode, len(doc.Outbounds))
		}
		byTag := map[string]xrayOutbound{}
		for _, ob := range doc.Outbounds {
			byTag[ob.Tag] = ob
		}
		direct := byTag[dnsDirectTag]
		if direct.Protocol != "freedom" || direct.Settings != nil {
			t.Fatalf("dns %q: direct outbound=%+v", dnsMode, direct)
		}
		relay := byTag[dnsRelayTag]
		if relay.Protocol != "freedom" || relay.Settings == nil || relay.Settings.Redirect != relayTarget {
			t.Fatalf("dns %q: relay outbound=%+v", dnsMode, relay)
		}
		wantDNS := dnsDirectTag
		if dnsMode == contract.DNSModePool {
			wantDNS = dnsRelayTag
		}
		if len(doc.Routing.Rules) != 4 ||
			doc.Routing.Rules[0].Port != "53" || doc.Routing.Rules[0].OutboundTag != wantDNS {
			t.Fatalf("dns %q: DNS rule=%+v", dnsMode, doc.Routing.Rules[0])
		}
		text := strings.ToLower(string(raw))
		for _, canary := range []string{"canary", "example.invalid", "https://", "resolver"} {
			if strings.Contains(text, canary) {
				t.Fatalf("dns %q: xray config contains %q", dnsMode, canary)
			}
		}
		parsed, err := serial.LoadJSONConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("dns %q: pinned parser rejected the document: %v", dnsMode, err)
		}
		inst, err := core.New(parsed)
		if err != nil {
			t.Fatalf("dns %q: pinned core rejected the document: %v", dnsMode, err)
		}
		if err := inst.Close(); err != nil {
			t.Fatalf("dns %q: close unstarted core: %v", dnsMode, err)
		}
	}
	for _, badTarget := range []string{"", "192.0.2.1:53", "localhost:53", "127.0.0.1:0", "127.0.0.1:53x"} {
		if _, err := buildXrayConfig("127.0.0.1:1080", contract.UDPModeOnBlock, contract.DNSModeDirect, badTarget); err == nil {
			t.Fatalf("relay target %q was accepted", badTarget)
		}
	}
}

func TestXrayRoutingMatrixPreservesDNSThroughDeadRoutes(t *testing.T) {
	for _, udpMode := range contract.UDPModes() {
		for _, dnsMode := range contract.DNSModes() {
			for _, dead := range []bool{false, true} {
				doc, err := buildXrayRoutingFor(udpMode, dnsMode, dead)
				if err != nil {
					t.Fatalf("udp=%q dns=%q dead=%v: %v", udpMode, dnsMode, dead, err)
				}
				wantDNS := dnsDirectTag
				if dnsMode == contract.DNSModePool {
					wantDNS = dnsRelayTag
				}
				wantUDP := socksTag
				switch {
				case dead:
					if udpMode == contract.UDPModeOnFallback {
						wantUDP = udpDirectTag
					} else {
						wantUDP = blockTag
					}
				case contract.TunUDPRouteForMode(udpMode) == contract.TunUDPRouteDirect:
					wantUDP = udpDirectTag
				}
				if len(doc.Rules) != 4 {
					t.Fatalf("rules=%d, want 4", len(doc.Rules))
				}
				if doc.Rules[0].Network != "tcp,udp" || doc.Rules[0].Port != "53" || doc.Rules[0].OutboundTag != wantDNS {
					t.Fatalf("udp=%q dns=%q dead=%v DNS rule=%+v want %s", udpMode, dnsMode, dead, doc.Rules[0], wantDNS)
				}
				if doc.Rules[1].Network != "tcp" || doc.Rules[1].OutboundTag != socksTag {
					t.Fatalf("TCP rule=%+v", doc.Rules[1])
				}
				if doc.Rules[2].Network != "udp" || doc.Rules[2].OutboundTag != wantUDP {
					t.Fatalf("udp=%q dns=%q dead=%v UDP rule=%+v want %s", udpMode, dnsMode, dead, doc.Rules[2], wantUDP)
				}
				if doc.Rules[3].Network != "tcp,udp" || doc.Rules[3].OutboundTag != blockTag {
					t.Fatalf("final rule=%+v", doc.Rules[3])
				}
			}
		}
	}
	if _, err := buildXrayRoutingFor(contract.UDPModeOnBlock, contract.DNSMode("bogus"), false); err == nil {
		t.Fatal("invalid DNS mode produced rules")
	}
}

type fakeDNSRelay struct {
	mu      sync.Mutex
	target  string
	mode    contract.DNSMode
	fwd     string
	healthy bool
	updates int
	closed  bool
}

func (r *fakeDNSRelay) Target() string { return r.target }

func (r *fakeDNSRelay) Update(mode contract.DNSMode, forwarderTarget string, healthy bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates++
	r.mode = mode
	r.fwd = forwarderTarget
	r.healthy = mode == contract.DNSModePool && forwarderTarget != "" && healthy
}

func (r *fakeDNSRelay) Healthy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.healthy
}

func (r *fakeDNSRelay) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.healthy = false
	return nil
}

func (r *fakeDNSRelay) state() (contract.DNSMode, string, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mode, r.fwd, r.healthy, r.closed
}

func (r *fakeDNSRelay) setHealthy(healthy bool) {
	r.mu.Lock()
	r.healthy = healthy
	r.mu.Unlock()
}

type fakeRelaySource struct {
	mu      sync.Mutex
	targets []string
	err     error
	relays  []*fakeDNSRelay
	calls   int
}

func (s *fakeRelaySource) New() (DNSRelay, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	target := "127.0.0.1:41000"
	if len(s.targets) > 0 {
		idx := len(s.relays)
		if idx >= len(s.targets) {
			idx = len(s.targets) - 1
		}
		target = s.targets[idx]
	}
	r := &fakeDNSRelay{target: target}
	s.relays = append(s.relays, r)
	return r, nil
}

func (s *fakeRelaySource) factory() DNSRelayFactory { return s.New }

func newDNSService(t *testing.T, leasePath string, relays *fakeRelaySource, logger *log.Logger) (*Service, *fakeFactory, *fakeNetwork) {
	t.Helper()
	netw := &fakeNetwork{}
	factory := &fakeFactory{}
	factory.onStart = func() { netw.present = true }
	opts := Options{
		Config:       ServiceConfig{AllowedUID: os.Getuid(), SocksAddress: "127.0.0.1:1080"},
		CoreFactory:  factory,
		Network:      netw,
		LeasePath:    leasePath,
		Now:          func() time.Time { return testNow },
		BootID:       func() string { return "boot-test" },
		RelayFactory: relays.factory(),
	}
	if logger != nil {
		opts.Logger = logger
	}
	svc, err := NewService(opts)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc, factory, netw
}

func TestServiceEnablePoolCarriesDNSAndLease(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	relays := &fakeRelaySource{targets: []string{"127.0.0.1:41001"}}
	svc, factory, _ := newDNSService(t, leasePath, relays, nil)
	const forwarder = "127.0.0.1:51001"
	if err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder,
	}); err != nil {
		t.Fatalf("enable pool: %v", err)
	}
	if len(factory.cores) != 1 || len(factory.dnsModes) != 1 ||
		factory.dnsModes[0] != contract.DNSModePool || factory.relayTargets[0] != "127.0.0.1:41001" {
		t.Fatalf("factory dns=%v relay=%v cores=%d", factory.dnsModes, factory.relayTargets, len(factory.cores))
	}
	if len(relays.relays) != 1 {
		t.Fatalf("relays=%d", len(relays.relays))
	}
	mode, fwd, healthy, _ := relays.relays[0].state()
	if mode != contract.DNSModePool || fwd != forwarder || !healthy {
		t.Fatalf("relay state mode=%q fwd=%q healthy=%v", mode, fwd, healthy)
	}
	rec := readLeaseFile(t, leasePath)
	if rec.Desired != "on-pool" || rec.DNSMode != string(contract.DNSModePool) ||
		rec.DNSRelayTarget != "127.0.0.1:41001" || rec.DNSForwarderTarget != forwarder ||
		rec.DNSCapability != contract.TunHelperCapabilityDNSV1 {
		t.Fatalf("pool lease=%+v", rec)
	}
	st, err := svc.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.DNS != contract.TunDNSPool || st.DNSCapability != contract.TunHelperCapabilityDNSV1 {
		t.Fatalf("status dns=%q capability=%q", st.DNS, st.DNSCapability)
	}
	if err := svc.Disable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, closed := relays.relays[0].state(); !closed {
		t.Fatal("disable did not close the relay")
	}
	if rec := readLeaseFile(t, leasePath); rec.Desired != "off" || rec.DNSMode != string(contract.DNSModeDirect) {
		t.Fatalf("lease after disable=%+v", rec)
	}
	st, _ = svc.Status(context.Background())
	if st.DNS != contract.TunDNSDirect {
		t.Fatalf("status after disable dns=%q", st.DNS)
	}

	// Phase-one direct enable keeps desired=on and still binds/records the
	// relay target for the core lifetime.
	leaseDirect := filepath.Join(t.TempDir(), "lease.json")
	relaysDirect := &fakeRelaySource{targets: []string{"127.0.0.1:41002"}}
	direct, directFactory, _ := newDNSService(t, leaseDirect, relaysDirect, nil)
	if err := direct.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if directFactory.dnsModes[0] != contract.DNSModeDirect || directFactory.relayTargets[0] != "127.0.0.1:41002" {
		t.Fatalf("direct factory dns=%v relay=%v", directFactory.dnsModes, directFactory.relayTargets)
	}
	rec = readLeaseFile(t, leaseDirect)
	if rec.Desired != "on" || rec.DNSMode != string(contract.DNSModeDirect) || rec.DNSRelayTarget != "127.0.0.1:41002" || rec.DNSForwarderTarget != "" {
		t.Fatalf("phase-one lease=%+v", rec)
	}
	st, _ = direct.Status(context.Background())
	if st.DNS != contract.TunDNSDirect {
		t.Fatalf("direct status dns=%q", st.DNS)
	}
}

func TestServiceRelayBindFailureAbortsEnableAndAdopt(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	relays := &fakeRelaySource{err: errors.New("bind denied")}
	svc, factory, netw := newDNSService(t, leasePath, relays, nil)
	err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51001",
	})
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Internal {
		t.Fatalf("bind failure error=%v", err)
	}
	if len(factory.cores) != 0 || netw.present {
		t.Fatalf("bind failure started core/TUN: cores=%d present=%v", len(factory.cores), netw.present)
	}
	if _, statErr := os.Stat(leasePath); statErr == nil {
		t.Fatal("bind failure wrote a lease")
	}
	st, _ := svc.Status(context.Background())
	if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("status after bind failure=%+v", st)
	}

	// Adopt with a fresh bind failure must not bring coverage up or fall back
	// to direct DNS.
	goodLease := filepath.Join(t.TempDir(), "lease.json")
	goodRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41010"}}
	first, _, _ := newDNSService(t, goodLease, goodRelays, nil)
	if err := first.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51002",
	}); err != nil {
		t.Fatal(err)
	}
	failRelays := &fakeRelaySource{err: errors.New("bind denied")}
	second, factory2, netw2 := newDNSService(t, goodLease, failRelays, nil)
	second.adopt(context.Background())
	if len(factory2.cores) != 0 || netw2.present {
		t.Fatalf("adopt bind failure started core/TUN: cores=%d present=%v", len(factory2.cores), netw2.present)
	}
	st, _ = second.Status(context.Background())
	if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("status after adopt bind failure=%+v", st)
	}
	if rec := readLeaseFile(t, goodLease); rec.Desired != "on-pool" {
		t.Fatalf("adopt bind failure changed the lease: %+v", rec)
	}
}

func TestServiceAdoptRebindsRelayAndStartsPoolFailClosed(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	const forwarder1 = "127.0.0.1:51011"
	firstRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41011"}}
	first, _, _ := newDNSService(t, leasePath, firstRelays, nil)
	if err := first.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder1,
	}); err != nil {
		t.Fatal(err)
	}

	secondRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41012"}}
	second, factory2, _ := newDNSService(t, leasePath, secondRelays, nil)
	second.adopt(context.Background())
	if len(factory2.cores) != 1 || factory2.dnsModes[0] != contract.DNSModePool ||
		factory2.relayTargets[0] != "127.0.0.1:41012" {
		t.Fatalf("adopt factory dns=%v relay=%v cores=%d", factory2.dnsModes, factory2.relayTargets, len(factory2.cores))
	}
	rec := readLeaseFile(t, leasePath)
	if rec.Desired != "on-pool" || rec.DNSRelayTarget != "127.0.0.1:41012" ||
		rec.DNSForwarderTarget != forwarder1 {
		t.Fatalf("adopted lease=%+v", rec)
	}
	if len(secondRelays.relays) != 1 {
		t.Fatalf("second relays=%d", len(secondRelays.relays))
	}
	mode, fwd, healthy, _ := secondRelays.relays[0].state()
	if mode != contract.DNSModePool || fwd != forwarder1 || healthy {
		t.Fatalf("adopted relay mode=%q fwd=%q healthy=%v, want pool/stale/unproven", mode, fwd, healthy)
	}
	st, _ := second.Status(context.Background())
	if st.State != contract.TunOn || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("adopted status=%+v, want on/unavailable until engine proof", st)
	}

	// Reconfiguring the same target is positive proof: it must not be a no-op
	// that leaves the relay unhealthy.
	if _, err := second.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder1,
	}); err != nil {
		t.Fatalf("reconfigure adopted pool: %v", err)
	}
	st, _ = second.Status(context.Background())
	if st.DNS != contract.TunDNSPool {
		t.Fatalf("status after engine reconfigure dns=%q", st.DNS)
	}
	const forwarder2 = "127.0.0.1:51012"
	if _, err := second.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder2,
	}); err != nil {
		t.Fatalf("update forwarder target: %v", err)
	}
	rec = readLeaseFile(t, leasePath)
	if rec.DNSRelayTarget != "127.0.0.1:41012" || rec.DNSForwarderTarget != forwarder2 || rec.Desired != "on-pool" {
		t.Fatalf("lease after forwarder update=%+v", rec)
	}
	mode, fwd, healthy, _ = secondRelays.relays[0].state()
	if mode != contract.DNSModePool || fwd != forwarder2 || !healthy {
		t.Fatalf("relay after forwarder update mode=%q fwd=%q healthy=%v", mode, fwd, healthy)
	}

	// A phase-one lease still adopts on the direct rule with a fresh relay.
	phaseLease := filepath.Join(t.TempDir(), "lease.json")
	phaseRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41013"}}
	phase, _, _ := newDNSService(t, phaseLease, phaseRelays, nil)
	if err := phase.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	phase2Relays := &fakeRelaySource{targets: []string{"127.0.0.1:41014"}}
	phase2, phaseFactory, _ := newDNSService(t, phaseLease, phase2Relays, nil)
	phase2.adopt(context.Background())
	if len(phaseFactory.cores) != 1 || phaseFactory.dnsModes[0] != contract.DNSModeDirect ||
		phaseFactory.relayTargets[0] != "127.0.0.1:41014" {
		t.Fatalf("phase adopt factory=%v/%v", phaseFactory.dnsModes, phaseFactory.relayTargets)
	}
	rec = readLeaseFile(t, phaseLease)
	if rec.Desired != "on" || rec.DNSRelayTarget != "127.0.0.1:41014" {
		t.Fatalf("phase adopt lease=%+v", rec)
	}
	st, _ = phase2.Status(context.Background())
	if st.DNS != contract.TunDNSDirect {
		t.Fatalf("phase adopt status dns=%q", st.DNS)
	}
}

func TestServiceConfigureSwapRollbackAndOmittedFailClosed(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	relays := &fakeRelaySource{targets: []string{"127.0.0.1:41021"}}
	svc, factory, _ := newDNSService(t, leasePath, relays, nil)
	if err := svc.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	core := factory.cores[0]

	view, err := svc.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51021",
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.State != contract.TunUDPStateApplied || len(core.dnsReplaces) != 1 || core.dnsReplaces[0] != contract.DNSModePool {
		t.Fatalf("view=%+v dnsReplaces=%v", view, core.dnsReplaces)
	}
	rec := readLeaseFile(t, leasePath)
	if rec.Desired != "on-pool" || rec.DNSMode != string(contract.DNSModePool) {
		t.Fatalf("lease after pool swap=%+v", rec)
	}
	st, _ := svc.Status(context.Background())
	if st.DNS != contract.TunDNSPool {
		t.Fatalf("status after pool swap dns=%q", st.DNS)
	}

	// Omitted DNS fields while pool is required fail closed, not direct.
	_, err = svc.ConfigureWithDNS(context.Background(), contract.UDPModeOff, nil)
	var te *contract.TunError
	if !errors.As(err, &te) || te.Kind != contract.Unsupported || te.Reason != contract.TunReasonHelperUnavailable {
		t.Fatalf("omitted pool configure error=%v", err)
	}
	if len(core.dnsReplaces) != 1 {
		t.Fatalf("omitted pool configure changed the route: %v", core.dnsReplaces)
	}
	rec = readLeaseFile(t, leasePath)
	if rec.Desired != "on-pool" {
		t.Fatalf("omitted pool configure changed lease: %+v", rec)
	}

	// Explicit direct turns the pool path off.
	if _, err := svc.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModeDirect,
	}); err != nil {
		t.Fatalf("explicit direct configure: %v", err)
	}
	if len(core.dnsReplaces) != 2 || core.dnsReplaces[1] != contract.DNSModeDirect {
		t.Fatalf("dnsReplaces after direct=%v", core.dnsReplaces)
	}
	rec = readLeaseFile(t, leasePath)
	if rec.Desired != "on" || rec.DNSMode != string(contract.DNSModeDirect) || rec.DNSForwarderTarget != "" {
		t.Fatalf("lease after direct=%+v", rec)
	}
	st, _ = svc.Status(context.Background())
	if st.DNS != contract.TunDNSDirect {
		t.Fatalf("status after direct dns=%q", st.DNS)
	}
	if _, err := svc.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, nil); err != nil {
		t.Fatalf("omitted configure after direct: %v", err)
	}

	// Flush failure rolls back the combined route/DNS swap and relay state.
	rbLease := filepath.Join(t.TempDir(), "lease.json")
	rbRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41022"}}
	rb, rbFactory, _ := newDNSService(t, rbLease, rbRelays, nil)
	if err := rb.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	rbCore := rbFactory.cores[0]
	rbCore.flushErr = errors.New("flush failed")
	if _, err := rb.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51022",
	}); err == nil {
		t.Fatal("configure succeeded despite flush failure")
	}
	if len(rbCore.dnsReplaces) != 2 || rbCore.dnsReplaces[0] != contract.DNSModePool ||
		rbCore.dnsReplaces[1] != contract.DNSModeDirect {
		t.Fatalf("rollback dnsReplaces=%v", rbCore.dnsReplaces)
	}
	st, _ = rb.Status(context.Background())
	if st.DNS != contract.TunDNSDirect || st.UDPView == nil || st.UDPView.State != contract.TunUDPStateApplied {
		t.Fatalf("status after rollback=%+v", st)
	}
	rec = readLeaseFile(t, rbLease)
	if rec.Desired != "on" || rec.DNSMode != string(contract.DNSModeDirect) || rec.DNSForwarderTarget != "" {
		t.Fatalf("lease after rollback=%+v", rec)
	}
	if mode, _, healthy, _ := rbRelays.relays[0].state(); mode != contract.DNSModeDirect || healthy {
		t.Fatalf("relay after rollback mode=%q healthy=%v", mode, healthy)
	}

	// Failed rollback leaves mismatch and an unavailable DNS claim, never direct.
	rbCore.flushErr = errors.New("flush failed")
	rbCore.failReplaceFrom = len(rbCore.replaces) + 2
	if _, err := rb.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51023",
	}); err == nil {
		t.Fatal("configure succeeded despite failed rollback")
	}
	st, _ = rb.Status(context.Background())
	if st.UDPView == nil || st.UDPView.State != contract.TunUDPStateMismatch || st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("status after failed rollback=%+v", st)
	}

	// Engine-down dead route preserves the DNS mode.
	deadLease := filepath.Join(t.TempDir(), "lease.json")
	deadRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41023"}}
	dead, deadFactory, _ := newDNSService(t, deadLease, deadRelays, nil)
	if err := dead.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	dead.mu.Lock()
	dead.udpDead = true
	dead.mu.Unlock()
	if _, err := dead.ConfigureWithDNS(context.Background(), contract.UDPModeOnFallback, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51024",
	}); err != nil {
		t.Fatal(err)
	}
	deadCore := deadFactory.cores[0]
	if len(deadCore.deadReplaces) != 1 || deadCore.deadReplaces[0] != contract.UDPModeOnFallback ||
		len(deadCore.deadDNSReplaces) != 1 || deadCore.deadDNSReplaces[0] != contract.DNSModePool {
		t.Fatalf("dead route calls=%v dns=%v", deadCore.deadReplaces, deadCore.deadDNSReplaces)
	}
	st, _ = dead.Status(context.Background())
	if st.DNS != contract.TunDNSPool || st.UDPView == nil || st.UDPView.Route != contract.TunUDPRouteDirect {
		t.Fatalf("dead pool status=%+v", st)
	}
}

func TestServiceShutdownClosesPoolRelayAndKeepsLease(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	const forwarder = "127.0.0.1:51051"
	relays := &fakeRelaySource{targets: []string{"127.0.0.1:41051"}}
	svc, factory, netw := newDNSService(t, leasePath, relays, nil)
	if err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if netw.present || factory.cores[0].stops != 1 {
		t.Fatalf("present=%v stops=%d", netw.present, factory.cores[0].stops)
	}
	if _, _, _, closed := relays.relays[0].state(); !closed {
		t.Fatal("shutdown did not close the relay")
	}
	rec := readLeaseFile(t, leasePath)
	if rec.Desired != "on-pool" || rec.DNSForwarderTarget != forwarder ||
		rec.DNSRelayTarget != "127.0.0.1:41051" {
		t.Fatalf("shutdown changed the restart lease: %+v", rec)
	}
}

func TestServiceFailedDisableKeepsPoolRelayAndFailClosedStatus(t *testing.T) {
	const forwarder = "127.0.0.1:51052"
	t.Run("remove-failure", func(t *testing.T) {
		leasePath := filepath.Join(t.TempDir(), "lease.json")
		relays := &fakeRelaySource{targets: []string{"127.0.0.1:41052"}}
		svc, _, netw := newDNSService(t, leasePath, relays, nil)
		if err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
			Mode: contract.DNSModePool, Target: forwarder,
		}); err != nil {
			t.Fatal(err)
		}
		relay := relays.relays[0]
		netw.removeErr = errors.New("busy")
		if err := svc.Disable(context.Background()); err == nil {
			t.Fatal("cleanup failure was reported as success")
		}
		if mode, fwd, _, closed := relay.state(); closed || mode != contract.DNSModePool || fwd != forwarder {
			t.Fatalf("failed disable changed relay mode=%q fwd=%q closed=%v", mode, fwd, closed)
		}
		st, _ := svc.Status(context.Background())
		if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
			t.Fatalf("status after failed disable=%+v, want error/unavailable", st)
		}
		if readLeaseFile(t, leasePath).Desired != "off" {
			t.Fatal("explicit off wish was not recorded")
		}
		// A successful retry confirms teardown and then closes the relay.
		netw.removeErr = nil
		if err := svc.Disable(context.Background()); err != nil {
			t.Fatalf("retry disable: %v", err)
		}
		if _, _, _, closed := relay.state(); !closed {
			t.Fatal("confirmed disable did not close the relay")
		}
		st, _ = svc.Status(context.Background())
		if st.State != contract.TunOff || st.DNS != contract.TunDNSDirect {
			t.Fatalf("status after confirmed disable=%+v", st)
		}
	})

	t.Run("core-stop-failure", func(t *testing.T) {
		leasePath := filepath.Join(t.TempDir(), "lease.json")
		relays := &fakeRelaySource{targets: []string{"127.0.0.1:41053"}}
		svc, factory, _ := newDNSService(t, leasePath, relays, nil)
		if err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
			Mode: contract.DNSModePool, Target: forwarder,
		}); err != nil {
			t.Fatal(err)
		}
		relay := relays.relays[0]
		core := factory.cores[0]
		core.mu.Lock()
		core.stopErr = errors.New("stop failed")
		core.mu.Unlock()
		if err := svc.Disable(context.Background()); err == nil {
			t.Fatal("core stop failure was reported as success")
		}
		if mode, fwd, _, closed := relay.state(); closed || mode != contract.DNSModePool || fwd != forwarder {
			t.Fatalf("failed stop changed relay mode=%q fwd=%q closed=%v", mode, fwd, closed)
		}
		st, _ := svc.Status(context.Background())
		if st.State != contract.TunStateError || st.DNS != contract.TunDNSUnavailable {
			t.Fatalf("status after failed stop=%+v, want error/unavailable", st)
		}
		core.mu.Lock()
		core.stopErr = nil
		core.mu.Unlock()
		if err := svc.Disable(context.Background()); err != nil {
			t.Fatalf("retry disable after stop recovery: %v", err)
		}
		if _, _, _, closed := relay.state(); !closed {
			t.Fatal("confirmed disable after stop recovery did not close the relay")
		}
		st, _ = svc.Status(context.Background())
		if st.State != contract.TunOff || st.DNS != contract.TunDNSDirect {
			t.Fatalf("status after retry disable=%+v", st)
		}
	})
}

func rawControlRequest(t *testing.T, path, body string) (controlResponse, string) {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(body + "\n")); err != nil {
		t.Fatal(err)
	}
	raw, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatalf("read response for %s: %v", body, err)
	}
	var resp controlResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode response %q: %v", raw, err)
	}
	return resp, string(raw)
}

func TestControlDNSFieldsValidationCapabilityAndOmittedCompatibility(t *testing.T) {
	svc, _, _ := newControlService(t, os.Getuid(), false)
	path, cancel, done := startServed(t, svc)
	defer func() { cancel(); <-done }()

	client := &Client{Path: path, Timeout: 5 * time.Second}
	st, err := client.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.DNSCapability != contract.TunHelperCapabilityDNSV1 || !st.DNSCapability.SupportsDNSThroughPool() {
		t.Fatalf("status capability=%q", st.DNSCapability)
	}
	resp, raw := rawControlRequest(t, path, `{"cmd":"status"}`)
	if !resp.OK || resp.DNSCapability != contract.TunHelperCapabilityDNSV1 ||
		!strings.Contains(raw, `"dns_capability":"dns-v1"`) {
		t.Fatalf("status response capability=%q raw=%s", resp.DNSCapability, raw)
	}

	bad := []string{
		`{"cmd":"enable","dns_mode":"bogus","dns_target":"127.0.0.1:5000"}`,
		`{"cmd":"enable","dns_mode":""}`,
		`{"cmd":"enable","dns_target":"127.0.0.1:5000"}`,
		`{"cmd":"enable","dns_mode":"pool"}`,
		`{"cmd":"enable","dns_mode":"pool","dns_target":"192.0.2.9:53"}`,
		`{"cmd":"enable","dns_mode":"pool","dns_target":"canary.example:53"}`,
		`{"cmd":"enable","dns_mode":"pool","dns_target":"127.0.0.1:0"}`,
		`{"cmd":"enable","dns_mode":"pool","dns_target":"127.0.0.1:5000","interface":"evil0"}`,
		`{"cmd":"configure","udp_mode":"off","dns_mode":"direct","dns_target":"127.0.0.1:0"}`,
		`{"cmd":"status","dns_mode":"pool","dns_target":"127.0.0.1:5000"}`,
		`{"cmd":"dns_hints","dns_mode":"direct"}`,
		`{"cmd":"disable","dns_mode":"direct"}`,
	}
	for _, body := range bad {
		resp, raw := rawControlRequest(t, path, body)
		if resp.OK || resp.Error != "bad_request" {
			t.Fatalf("%s -> %+v", body, resp)
		}
		for _, canary := range []string{"192.0.2.9", "canary.example", "evil0"} {
			if strings.Contains(raw, canary) {
				t.Fatalf("bad request response leaked %q: %s", canary, raw)
			}
		}
	}
	st, _ = svc.Status(context.Background())
	if st.State != contract.TunOff {
		t.Fatalf("invalid requests changed state: %+v", st)
	}

	resp, _ = rawControlRequest(t, path, `{"cmd":"enable","dns_mode":"pool","dns_target":"127.0.0.1:50500"}`)
	if !resp.OK || resp.Status.State != contract.TunOn || resp.Status.DNS != contract.TunDNSPool ||
		resp.DNSCapability != contract.TunHelperCapabilityDNSV1 {
		t.Fatalf("pool enable response=%+v", resp)
	}

	// Old engine omitting DNS fields while pool is required fails closed and
	// leaves the pool rule in place; explicit direct is the way to turn off.
	resp, _ = rawControlRequest(t, path, `{"cmd":"configure","udp_mode":"on-block"}`)
	if resp.OK {
		t.Fatalf("omitted configure while pool active succeeded: %+v", resp)
	}
	resp, _ = rawControlRequest(t, path, `{"cmd":"status"}`)
	if !resp.OK || resp.Status.DNS != contract.TunDNSPool {
		t.Fatalf("omitted configure changed DNS path: %+v", resp)
	}
	resp, _ = rawControlRequest(t, path, `{"cmd":"configure","udp_mode":"on-block","dns_mode":"direct"}`)
	if !resp.OK || resp.Status.DNS != contract.TunDNSDirect {
		t.Fatalf("explicit direct configure=%+v", resp)
	}
	resp, _ = rawControlRequest(t, path, `{"cmd":"configure","udp_mode":"on-block"}`)
	if !resp.OK || resp.Status.DNS != contract.TunDNSDirect {
		t.Fatalf("omitted configure after direct=%+v", resp)
	}
}

func startOldHelper(t *testing.T, handler func(req map[string]any) controlResponse) (string, *[]map[string]any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var reqs []map[string]any
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				var req map[string]any
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					return
				}
				mu.Lock()
				reqs = append(reqs, req)
				mu.Unlock()
				_ = json.NewEncoder(conn).Encode(handler(req))
			}(conn)
		}
	}()
	return path, &reqs
}

func TestClientOldHelperPhaseOneAndPoolSkew(t *testing.T) {
	path, reqs := startOldHelper(t, func(req map[string]any) controlResponse {
		if _, ok := req["dns_mode"]; ok {
			return controlResponse{OK: false, Error: "bad_request"}
		}
		if _, ok := req["dns_target"]; ok {
			return controlResponse{OK: false, Error: "bad_request"}
		}
		resp := controlResponse{OK: true}
		if req["cmd"] == "configure" {
			mode, _ := contract.ParseUDPMode(req["udp_mode"].(string))
			resp.UDP = &contract.TunUDPView{Mode: mode, Route: contract.TunUDPRouteProxied, State: contract.TunUDPStateApplied}
		}
		return resp
	})
	client := &Client{Path: path, Timeout: 3 * time.Second}
	if err := client.Enable(context.Background()); err != nil {
		t.Fatalf("phase-one enable: %v", err)
	}
	if view, err := client.ConfigureWithDNS(context.Background(), contract.UDPModeOff, nil); err != nil || view.Mode != contract.UDPModeOff {
		t.Fatalf("phase-one configure view=%+v err=%v", view, err)
	}
	for _, req := range *reqs {
		if _, ok := req["dns_mode"]; ok {
			t.Fatalf("off-phase request sent dns_mode: %v", req)
		}
		if _, ok := req["dns_target"]; ok {
			t.Fatalf("off-phase request sent dns_target: %v", req)
		}
	}
	settings := &contract.TunDNSSettings{Mode: contract.DNSModePool, Target: "127.0.0.1:53053"}
	var te *contract.TunError
	if err := client.EnableWithDNS(context.Background(), settings); !errors.As(err, &te) ||
		te.Kind != contract.Unsupported || te.Reason != contract.TunReasonHelperUnavailable {
		t.Fatalf("old helper pool enable err=%v", err)
	}
	if _, err := client.ConfigureWithDNS(context.Background(), contract.UDPModeOff, settings); !errors.As(err, &te) ||
		te.Kind != contract.Unsupported || te.Reason != contract.TunReasonHelperUnavailable {
		t.Fatalf("old helper pool configure err=%v", err)
	}
	last := (*reqs)[len(*reqs)-1]
	if last["dns_mode"] != "pool" || last["dns_target"] != "127.0.0.1:53053" {
		t.Fatalf("new helper request did not carry DNS fields: %v", last)
	}
}

type legacyLeaseRecord struct {
	Desired string `json:"desired"`
}

// legacyReadLease mirrors the pre-DNS helper implementation: unknown fields
// are ignored and only desired=on|off is accepted.
func legacyReadLease(raw []byte) bool {
	var rec legacyLeaseRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return false
	}
	return rec.Desired == "on" || rec.Desired == "off"
}

func TestLeaseDesiredTokenAndHelperCompatibility(t *testing.T) {
	poolLease := filepath.Join(t.TempDir(), "lease.json")
	poolRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41031"}}
	pool, _, _ := newDNSService(t, poolLease, poolRelays, nil)
	if err := pool.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "127.0.0.1:51031",
	}); err != nil {
		t.Fatal(err)
	}
	poolRaw, err := os.ReadFile(poolLease)
	if err != nil {
		t.Fatal(err)
	}
	var poolMap map[string]any
	if err := json.Unmarshal(poolRaw, &poolMap); err != nil {
		t.Fatal(err)
	}
	token, _ := poolMap["desired"].(string)
	if token == "on" || token == "off" || token == "" {
		t.Fatalf("pool lease desired token=%q, want outside on|off", token)
	}
	if legacyReadLease(poolRaw) {
		t.Fatal("legacy helper accepted a pool-required lease")
	}
	if _, ok := pool.readLease(); !ok {
		t.Fatal("new helper rejected its own pool lease")
	}

	phaseLease := filepath.Join(t.TempDir(), "lease.json")
	phaseRelays := &fakeRelaySource{targets: []string{"127.0.0.1:41032"}}
	phase, _, _ := newDNSService(t, phaseLease, phaseRelays, nil)
	if err := phase.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	phaseRaw, err := os.ReadFile(phaseLease)
	if err != nil {
		t.Fatal(err)
	}
	if !legacyReadLease(phaseRaw) {
		t.Fatal("phase-one lease is not legacy-compatible (desired must stay on)")
	}
	if rec, ok := phase.readLease(); !ok || rec.Desired != "on" {
		t.Fatalf("new helper read phase lease=%+v ok=%v", rec, ok)
	}

	// Capability/invalid-target/consistency checks reject malformed pool
	// leases instead of ever adopting them as direct DNS.
	base := caseLeaseRecord(poolRaw)
	cases := []struct {
		name string
		raw  []byte
		want bool
	}{
		{"valid-pool", poolRaw, true},
		{"pool-missing-capability", mutateLease(t, base, func(m map[string]any) { delete(m, "dns_capability") }), false},
		{"pool-wrong-capability", mutateLease(t, base, func(m map[string]any) { m["dns_capability"] = "other" }), false},
		{"pool-missing-forwarder", mutateLease(t, base, func(m map[string]any) { delete(m, "dns_forwarder_target") }), false},
		{"pool-missing-relay", mutateLease(t, base, func(m map[string]any) { delete(m, "dns_relay_target") }), false},
		{"pool-nonloopback-relay", mutateLease(t, base, func(m map[string]any) { m["dns_relay_target"] = "192.0.2.1:53" }), false},
		{"pool-nonloopback-forwarder", mutateLease(t, base, func(m map[string]any) { m["dns_forwarder_target"] = "example.invalid:53" }), false},
		{"pool-direct-mode", mutateLease(t, base, func(m map[string]any) { m["dns_mode"] = "direct" }), false},
		{"on-with-pool-mode", mutateLease(t, base, func(m map[string]any) { m["desired"] = "on" }), false},
		{"unknown-desired", mutateLease(t, base, func(m map[string]any) { m["desired"] = "on-other" }), false},
	}
	for _, tc := range cases {
		path := filepath.Join(t.TempDir(), tc.name+".json")
		if err := os.WriteFile(path, tc.raw, 0o600); err != nil {
			t.Fatal(err)
		}
		svc := &Service{leasePath: path}
		if _, ok := svc.readLease(); ok != tc.want {
			t.Fatalf("%s: readLease ok=%v want %v", tc.name, ok, tc.want)
		}
	}
}

func caseLeaseRecord(raw []byte) map[string]any {
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func mutateLease(t *testing.T, base map[string]any, mutate func(map[string]any)) []byte {
	t.Helper()
	m := make(map[string]any, len(base))
	for k, v := range base {
		m[k] = v
	}
	mutate(m)
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestStatusTunDNSValuesAndD21Scan(t *testing.T) {
	leasePath := filepath.Join(t.TempDir(), "lease.json")
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "routelatch-tun: ", 0)
	relays := &fakeRelaySource{targets: []string{"127.0.0.1:41041"}}
	svc, _, _ := newDNSService(t, leasePath, relays, logger)
	st, _ := svc.Status(context.Background())
	if st.DNS != contract.TunDNSDirect {
		t.Fatalf("initial DNS=%q", st.DNS)
	}
	const forwarder = "127.0.0.1:51041"
	if err := svc.EnableWithDNS(context.Background(), &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: forwarder,
	}); err != nil {
		t.Fatal(err)
	}
	st, _ = svc.Status(context.Background())
	if st.DNS != contract.TunDNSPool || st.DNSCapability != contract.TunHelperCapabilityDNSV1 {
		t.Fatalf("pool status dns=%q capability=%q", st.DNS, st.DNSCapability)
	}
	public, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	relays.relays[0].setHealthy(false)
	st, _ = svc.Status(context.Background())
	if st.DNS != contract.TunDNSUnavailable {
		t.Fatalf("unhealthy pool reported dns=%q, want unavailable", st.DNS)
	}
	relays.relays[0].setHealthy(true)

	// A control request with canary text is rejected without echoing it.
	if _, err := svc.ConfigureWithDNS(context.Background(), contract.DefaultUDPMode, &contract.TunDNSSettings{
		Mode: contract.DNSModePool, Target: "canary.example:53",
	}); err == nil {
		t.Fatal("non-loopback forwarder target was accepted")
	}

	leaseRaw, err := os.ReadFile(leasePath)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{"canary.example", "qname.canary", "https://", "resolver", "query.canary", "203.0.113.9"}
	for name, blob := range map[string]string{
		"public-status": string(public),
		"lease":         string(leaseRaw),
		"log":           logBuf.String(),
	} {
		for _, secret := range secrets {
			if strings.Contains(strings.ToLower(blob), secret) {
				t.Fatalf("%s leaked %q: %s", name, secret, blob)
			}
		}
	}
	if strings.Contains(string(public), "dns_capability") || strings.Contains(string(public), "127.0.0.1:41041") {
		t.Fatalf("public status exposed private helper data: %s", public)
	}
}
