package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/egress"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
	"routelatch/internal/store"
)

func newDNSServiceWith(t *testing.T, tun contract.TunRuntime, dial func(context.Context, string, string) (net.Conn, error), logOut io.Writer) (*Service, *store.Store, store.Paths, context.Context) {
	t.Helper()
	ctx := context.Background()
	st, paths := newServiceStore(t)
	if logOut == nil {
		logOut = io.Discard
	}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: logOut, Tun: tun, DNSDial: dial,
		Bypass:            egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil },
		TunTargetLive:     func(string) bool { return false },
		TunLinkPresent:    func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = svc.Close(context.Background())
		svc.stopDNSRuntimeLocked()
	})
	return svc, st, paths, ctx
}

func mustDNSOn(t *testing.T, svc *Service, ctx context.Context) DNSStatusData {
	t.Helper()
	data, err := svc.dnsOnOp(ctx)
	if err != nil {
		t.Fatalf("dns on: %v", err)
	}
	return data
}

func TestDNSOnOffStatusFixtureAndPolicyVersion(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 10}))
	tun := newDNSTun(contract.TunOn)
	var dials atomic.Int32
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		dials.Add(1)
		if target != controlTestResolverIP+":443" {
			t.Errorf("dial target = %q, want resolver IP:443", target)
		}
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	svc, st, _, ctx := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x-dns")}, true, false, "https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	// Reload snapshot after seeding.
	svc2, err := NewService(ctx, Options{Store: st, Paths: svc.paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc2.Close(context.Background()); svc2.stopDNSRuntimeLocked() })
	svc = svc2

	pvBefore := svc.Snapshot().State.PolicyVersion
	data := mustDNSOn(t, svc, ctx)
	if data.DNS.Desired != contract.DNSModePool || data.DNS.Actual != contract.DNSActualPool ||
		data.DNS.State != contract.DNSStateApplied || data.DNS.Resolver != contract.DNSResolverConfigured {
		t.Fatalf("dns status = %+v, want pool/applied/configured", data.DNS)
	}
	if data.DNS.Since.IsZero() {
		t.Fatal("status.dns.since is zero")
	}
	if len(data.Warnings) != 0 {
		t.Fatalf("all-proxy warnings = %v, want none", data.Warnings)
	}
	if svc.Snapshot().State.PolicyVersion != pvBefore {
		t.Fatal("dns on bumped PolicyVersion")
	}
	call, ok := tun.lastConfigure()
	if !ok || call.DNS == nil || call.DNS.Mode != contract.DNSModePool {
		t.Fatalf("tun configure call = %+v", call)
	}
	if _, ok := contract.NormalizeLoopbackTarget(call.DNS.Target); !ok {
		t.Fatalf("forwarder target %q is not loopback", call.DNS.Target)
	}
	resp := controlQueryUDP(t, call.DNS.Target, 0x1234, "example.test.")
	if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
		t.Fatalf("DNS response = %+v", resp)
	}
	reqs := fixture.requests()
	if len(reqs) != 1 || reqs[0].Path != "/dns-query" {
		t.Fatalf("fixture requests = %+v", reqs)
	}

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun == nil || status.Tun.DNS != contract.TunDNSPool {
		t.Fatalf("status.tun.dns = %+v, want pool mirror", status.Tun)
	}
	if status.DNS != data.DNS {
		t.Fatalf("status.dns = %+v, want %+v", status.DNS, data.DNS)
	}
	for _, w := range status.Warnings {
		if w == string(contract.TunWarningDNSDirect) {
			t.Fatalf("tun_dns_direct emitted while actual pool: %v", status.Warnings)
		}
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), `"dns":{"warnings"`) || strings.Contains(string(raw), `"warnings":["dns_`) && false {
		t.Fatalf("unexpected DNS status shape: %s", raw)
	}

	off, err := svc.dnsOffOp(ctx)
	if err != nil {
		t.Fatalf("dns off: %v", err)
	}
	if off.DNS.Desired != contract.DNSModeDirect || off.DNS.Actual != contract.DNSActualDirect || off.DNS.State != contract.DNSStateOff {
		t.Fatalf("dns off status = %+v", off.DNS)
	}
	if svc.Snapshot().State.PolicyVersion != pvBefore {
		t.Fatal("dns off bumped PolicyVersion")
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
		t.Fatal("forwarder still active after dns off")
	}
	call, ok = tun.lastConfigure()
	if !ok || call.DNS == nil || call.DNS.Mode != contract.DNSModeDirect {
		t.Fatalf("tun configure after off = %+v, want explicit direct", call)
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun.DNS != contract.TunDNSDirect {
		t.Fatalf("status.tun.dns after off = %q, want direct", status.Tun.DNS)
	}
	foundDirect := false
	for _, w := range status.Warnings {
		if w == string(contract.TunWarningDNSDirect) {
			foundDirect = true
		}
	}
	if !foundDirect {
		t.Fatalf("status warnings after off = %v, want tun_dns_direct", status.Warnings)
	}
}

func TestDNSOnValidationTUNOffAndExternal(t *testing.T) {
	ctx := context.Background()
	// Missing and invalid resolver are usage errors, not silent direct.
	tun := newDNSTun(contract.TunOn)
	svc, st, _, ctx := newDNSServiceWith(t, tun, controlDialTo("127.0.0.1:1"), nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false, "", contract.ModeProxyAll)
	svc2, err := NewService(ctx, Options{Store: st, Paths: svc.paths, LogOutput: io.Discard, Tun: tun,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc2.Close(ctx); svc2.stopDNSRuntimeLocked() })
	if _, err := svc2.dnsOnOp(ctx); err == nil {
		t.Fatal("dns on with missing resolver succeeded")
	} else if env := EnvelopeFor("dns on", nil, err); env.Error == nil || env.Error.Kind != contract.InvalidDestination || ExitCodeForEnvelope(env) != contract.ExitUsage {
		t.Fatalf("missing resolver error = %+v, want usage", err)
	}
	if _, err := svc2.setDNSResolver(ctx, "https://localhost/dns-query"); err == nil {
		t.Fatal("single-label resolver hostname accepted")
	}
	if _, err := svc2.setDNSResolver(ctx, "https://"+controlTestResolverIP+"/dns-query?x=1"); err == nil {
		t.Fatal("query resolver accepted")
	}

	// TUN off: wish persisted only, actual direct/off with warning, no listener.
	tunOff := newDNSTun(contract.TunOff)
	svcOff, stOff, _, ctx := newDNSServiceWith(t, tunOff, controlDialTo("127.0.0.1:1"), nil)
	seedDNSState(t, stOff, nil, false, false, "https://"+controlTestResolverIP+"/dns-query", contract.ModeTargeted)
	svcOff2, err := NewService(ctx, Options{Store: stOff, Paths: svcOff.paths, LogOutput: io.Discard, Tun: tunOff,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcOff2.Close(ctx); svcOff2.stopDNSRuntimeLocked() })
	data := mustDNSOn(t, svcOff2, ctx)
	if data.DNS.Desired != contract.DNSModePool || data.DNS.Actual != contract.DNSActualDirect || data.DNS.State != contract.DNSStateOff {
		t.Fatalf("TUN-off dns on status = %+v", data.DNS)
	}
	if !slicesContains(data.Warnings, string(contract.DNSWarningPoolRequiresTun)) {
		t.Fatalf("TUN-off warnings = %v, want dns_pool_requires_tun", data.Warnings)
	}
	if _, _, hasFwd, _ := svcOff2.dnsRuntimeSnapshot(); hasFwd {
		t.Fatal("listener started while TUN is off")
	}
	if !svcOff2.Snapshot().Config.DNSViaPool {
		t.Fatal("dns on did not persist the wish while TUN is off")
	}
	if tunOff.configureCount() != 0 {
		t.Fatalf("TUN off got configure calls: %d", tunOff.configureCount())
	}

	// engine.external refuses dns on with unsupported/dns_pool_unsupported.
	tunExt := newDNSTun(contract.TunOff)
	svcExt, stExt, _, ctx := newDNSServiceWith(t, tunExt, nil, nil)
	seedDNSState(t, stExt, nil, false, false, "https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	if _, err := stExt.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svcExt2, err := NewService(ctx, Options{Store: stExt, Paths: svcExt.paths, LogOutput: io.Discard, Tun: tunExt,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcExt2.Close(ctx); svcExt2.stopDNSRuntimeLocked() })
	_, err = svcExt2.dnsOnOp(ctx)
	if err == nil {
		t.Fatal("dns on succeeded with engine.external")
	}
	env := EnvelopeFor("dns on", nil, err)
	if env.Error == nil || env.Error.Kind != contract.Unsupported || env.Error.Detail["reason"] != string(contract.DNSWarningPoolUnsupported) {
		t.Fatalf("external refusal = %+v", env.Error)
	}
}

func TestDNSResolverChangeSwapAndConfigGet(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 44}))
	tun := newDNSTun(contract.TunOn)
	svc, st, paths, ctx := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x-dns")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc2, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc2.Close(ctx); svc2.stopDNSRuntimeLocked() })
	svc = svc2
	mustDNSOn(t, svc, ctx)
	first, _ := tun.lastConfigure()
	oldTarget := first.DNS.Target
	pv := svc.Snapshot().State.PolicyVersion

	var hookSawApplying bool
	var swapResp dnsmessage.Message
	var swapQueryErr error
	svc.dnsSwapHook = func() {
		applying, _, hasFwd, _ := svc.dnsRuntimeSnapshot()
		hookSawApplying = applying && hasFwd
		swapResp, swapQueryErr = controlQueryUDPMaybe(oldTarget, 0x2222, "during-swap.test.")
	}
	const newURL = "https://" + controlTestResolverIP + "/custom-path"
	data, err := svc.configSet(ctx, "dns.resolver", newURL)
	if err != nil {
		t.Fatalf("config set dns.resolver: %v", err)
	}
	if !hookSawApplying {
		t.Fatal("swap hook did not observe applying with old forwarder alive")
	}
	if swapQueryErr != nil {
		t.Fatalf("query during swap failed at transport: %v", swapQueryErr)
	}
	if swapResp.RCode != dnsmessage.RCodeServerFailure {
		t.Fatalf("query during swap RCODE=%v, want SERVFAIL", swapResp.RCode)
	}
	if data.Values.DNSResolver != newURL {
		t.Fatalf("stored resolver = %q, want canonical %q", data.Values.DNSResolver, newURL)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("resolver change bumped PolicyVersion")
	}
	second, _ := tun.lastConfigure()
	if second.DNS == nil || second.DNS.Mode != contract.DNSModePool || second.DNS.Target == oldTarget {
		t.Fatalf("swap configure = %+v, want new pool target (old=%q)", second.DNS, oldTarget)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); !hasFwd {
		t.Fatal("forwarder missing after resolver swap")
	}
	resp := controlQueryUDP(t, second.DNS.Target, 0x3333, "after-swap.test.")
	if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
		t.Fatalf("post-swap response = %+v", resp)
	}
	reqs := fixture.requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].Path != "/custom-path" {
		t.Fatalf("fixture paths = %+v, want /custom-path", reqs)
	}
	// config get exposes the explicit user resolver, status never does.
	cfg, err := svc.configGet()
	if err != nil || cfg.Values.DNSResolver != newURL {
		t.Fatalf("config get resolver = %+v err=%v", cfg, err)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawStatus, _ := json.Marshal(status)
	if strings.Contains(string(rawStatus), "custom-path") || strings.Contains(string(rawStatus), controlTestResolverIP) {
		t.Fatalf("status leaked resolver URL: %s", rawStatus)
	}
	// Generic config bypass is refused.
	if _, err := svc.configSet(ctx, "dns_via_pool", "true"); err == nil {
		t.Fatal("generic config set dns_via_pool succeeded")
	}
}

func controlQueryUDPMaybe(target string, id uint16, name string) (dnsmessage.Message, error) {
	conn, err := net.DialTimeout("udp", target, 2*time.Second)
	if err != nil {
		return dnsmessage.Message{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	wire, err := msg.Pack()
	if err != nil {
		return dnsmessage.Message{}, err
	}
	if _, err := conn.Write(wire); err != nil {
		return dnsmessage.Message{}, err
	}
	buf := make([]byte, 65535)
	n, err := conn.Read(buf)
	if err != nil {
		return dnsmessage.Message{}, err
	}
	var resp dnsmessage.Message
	if err := resp.Unpack(buf[:n]); err != nil {
		return dnsmessage.Message{}, err
	}
	return resp, nil
}

func TestDNSSwapCancelsInflightAndClosesOldUpstream(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 55}))
	tun := newDNSTun(contract.TunOn)
	dialEntered := make(chan struct{}, 1)
	var blockFirst atomic.Bool
	blockFirst.Store(true)
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		if blockFirst.CompareAndSwap(true, false) {
			dialEntered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	svc, st, paths, ctx := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc2, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc2.Close(ctx); svc2.stopDNSRuntimeLocked() })
	svc = svc2
	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	done := make(chan dnsmessage.Message, 1)
	go func() {
		done <- controlQueryUDP(t, call.DNS.Target, 0x4444, "blocked.test.")
	}()
	select {
	case <-dialEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not enter injected dial")
	}
	if _, err := svc.setDNSResolver(ctx, "https://"+controlTestResolverIP+"/new"); err != nil {
		t.Fatalf("resolver change: %v", err)
	}
	select {
	case resp := <-done:
		if resp.RCode != dnsmessage.RCodeServerFailure {
			t.Fatalf("canceled in-flight response RCODE=%v, want SERVFAIL", resp.RCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight query did not finish after resolver change")
	}
	newCall, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, newCall.DNS.Target, 0x5555, "after.test.")
	if resp.RCode != dnsmessage.RCodeSuccess {
		t.Fatalf("new resolver response = %+v", resp)
	}
}

func TestDNSPersistedMissingAndInvalidResolverStartFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name       string
		resolver   string
		serverName string
		state      contract.TunState
		warning    contract.DNSWarning
		enum       contract.DNSResolverState
	}{
		{"missing-adopt", "", "", contract.TunOn, contract.DNSWarningResolverMissing, contract.DNSResolverMissing},
		{"invalid-enable", "https://resolver.example/dns-query?q=1", "", contract.TunOff, contract.DNSWarningResolverInvalid, contract.DNSResolverInvalid},
		{"invalid-override", "https://" + controlTestResolverIP + "/dns-query", "bad_name_canary.example", contract.TunOn, contract.DNSWarningResolverInvalid, contract.DNSResolverInvalid},
		{"override-with-hostname-resolver", "https://resolver.example/dns-query", "dns-canary.example", contract.TunOn, contract.DNSWarningResolverInvalid, contract.DNSResolverInvalid},
		{"override-with-missing-resolver", "", "dns-canary.example", contract.TunOff, contract.DNSWarningResolverInvalid, contract.DNSResolverInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, paths := newServiceStore(t)
			httpAddr, socksAddr := freePair(t)
			if _, err := st.Mutate(ctx, func(state *contract.State) error {
				if state.Mode != contract.ModeProxyAll {
					state.Mode = contract.ModeProxyAll
					state.PolicyVersion++
				}
				state.Records = []contract.Record{dnsTestRecord("x-dns")}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
				cfg.HTTPListen, cfg.SOCKSListen = httpAddr, socksAddr
				cfg.TunEnabled = true
				cfg.DNSViaPool = true
				cfg.DNSResolver = tc.resolver
				cfg.DNSResolverServerName = tc.serverName
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			tun := newDNSTun(tc.state)
			tun.mu.Lock()
			tun.status.SocksAddress = socksAddr
			tun.status.DNSCapability = contract.TunHelperCapabilityDNSV1
			if tc.state == contract.TunOn {
				tun.status.DNS = contract.TunDNSPool
			}
			tun.mu.Unlock()
			var dials atomic.Int32
			dial := func(ctx context.Context, network, target string) (net.Conn, error) {
				dials.Add(1)
				return nil, errors.New("direct dial must not happen")
			}
			svc, err := NewService(ctx, Options{
				Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
				Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
				TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false },
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })
			if err := svc.StartNetwork(ctx); err != nil {
				t.Fatalf("StartNetwork: %v", err)
			}
			status, err := svc.status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if status.DNS.Desired != contract.DNSModePool || status.DNS.Actual != contract.DNSActualUnavailable ||
				status.DNS.State != contract.DNSStateError {
				t.Fatalf("persisted %s status = %+v", tc.warning, status.DNS)
			}
			if status.DNS.Resolver != tc.enum {
				t.Fatalf("resolver enum = %q, want %q", status.DNS.Resolver, tc.enum)
			}
			if status.DNS.LastError != contract.DNSReason(tc.warning) {
				t.Fatalf("last_error = %q, want %q", status.DNS.LastError, tc.warning)
			}
			if !slicesContains(status.Warnings, string(tc.warning)) {
				t.Fatalf("warnings = %v, want %s", status.Warnings, tc.warning)
			}
			for _, w := range status.Warnings {
				if w == string(contract.TunWarningDNSDirect) {
					t.Fatalf("tun_dns_direct emitted for unavailable pool: %v", status.Warnings)
				}
			}
			if status.Tun == nil || status.Tun.DNS != contract.TunDNSUnavailable {
				t.Fatalf("status.tun.dns = %+v, want unavailable mirror", status.Tun)
			}
			call, ok := tun.lastConfigure()
			if !ok || call.DNS == nil || call.DNS.Mode != contract.DNSModePool {
				t.Fatalf("TUN configure = %+v, want pool rule", call)
			}
			if _, ok := contract.NormalizeLoopbackTarget(call.DNS.Target); !ok {
				t.Fatalf("TUN pool target %q is not loopback", call.DNS.Target)
			}
			resp := controlQueryUDP(t, call.DNS.Target, 0x6666, "fail-closed.test.")
			if resp.RCode != dnsmessage.RCodeServerFailure {
				t.Fatalf("forwarder RCODE=%v, want SERVFAIL", resp.RCode)
			}
			if dials.Load() != 0 {
				t.Fatalf("dialed %d times; missing/invalid resolver must never dial", dials.Load())
			}
			raw, _ := json.Marshal(status)
			for _, leaked := range []string{tc.resolver, tc.serverName} {
				if leaked != "" && strings.Contains(string(raw), leaked) {
					t.Fatalf("status leaked invalid resolver text: %s", raw)
				}
			}
			doctor, err := svc.doctor(ctx)
			if err != nil {
				t.Fatal(err)
			}
			doctorRaw, _ := json.Marshal(doctor)
			for _, leaked := range []string{tc.resolver, tc.serverName} {
				if leaked != "" && strings.Contains(string(doctorRaw), leaked) {
					t.Fatalf("doctor leaked invalid resolver text: %s", doctorRaw)
				}
			}
			foundDoctor := false
			for _, check := range doctor.Checks {
				if check.Name == "dns" {
					foundDoctor = true
					if check.Status != "warn" || !strings.Contains(check.Detail, "dns_resolver") {
						t.Fatalf("doctor dns check = %+v, want resolver warning", check)
					}
				}
			}
			if !foundDoctor {
				t.Fatal("doctor has no dns check")
			}
		})
	}
}

func TestDNSProtocolOnOffSwitchShape(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 130}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	dial := controlDialTo(fixture.addr)
	_, st, paths, _ := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })
	if _, err := svc.Handle(ctx, Request{Op: OpDNSOn, DNS: "maybe"}); err == nil {
		t.Fatal("invalid dns switch accepted")
	}
	if _, err := svc.Handle(ctx, Request{Op: OpDNSOn, DNS: "on"}); err != nil {
		t.Fatalf("dns.on dns=on: %v", err)
	}
	data, err := svc.Handle(ctx, Request{Op: OpDNSStatus})
	if err != nil {
		t.Fatalf("dns status: %v", err)
	}
	status := data.(DNSStatusData)
	if status.DNS.Desired != contract.DNSModePool || status.DNS.State != contract.DNSStateApplied {
		t.Fatalf("dns status after on = %+v", status)
	}
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), `"warnings":null`) || !strings.Contains(string(raw), `"dns":`) {
		t.Fatalf("dns status shape = %s", raw)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpDNSOn, DNS: "off"}); err != nil {
		t.Fatalf("dns.on dns=off: %v", err)
	}
	data, err = svc.Handle(ctx, Request{Op: OpDNSStatus})
	if err != nil {
		t.Fatal(err)
	}
	if got := data.(DNSStatusData); got.DNS.Desired != contract.DNSModeDirect || got.DNS.State != contract.DNSStateOff {
		t.Fatalf("dns status after off = %+v", got)
	}
	env := EnvelopeFor(CommandName(OpDNSOn), nil, nil)
	if env.Command != "dns on" || CommandName(OpDNSOff) != "dns off" || CommandName(OpDNSStatus) != "dns status" {
		t.Fatalf("command names = %q %q %q", env.Command, CommandName(OpDNSOff), CommandName(OpDNSStatus))
	}
}

func TestDNSStatusMappingModesExternalAndNormalizer(t *testing.T) {
	ctx := context.Background()
	// desired=direct -> direct/off whatever TUN is on.
	tunDirect := newDNSTun(contract.TunOn)
	_, stDirect, pathsDirect, _ := newDNSServiceWith(t, tunDirect, nil, nil)
	seedDNSState(t, stDirect, nil, true, false, "https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svcDirect2, err := NewService(ctx, Options{Store: stDirect, Paths: pathsDirect, LogOutput: io.Discard, Tun: tunDirect,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svcDirect2.Close(ctx); svcDirect2.stopDNSRuntimeLocked() })
	st, err := svcDirect2.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.DNS.Desired != contract.DNSModeDirect || st.DNS.Actual != contract.DNSActualDirect || st.DNS.State != contract.DNSStateOff {
		t.Fatalf("desired=direct status = %+v", st.DNS)
	}
	if st.DNS.Resolver != contract.DNSResolverConfigured {
		t.Fatalf("resolver classification = %q", st.DNS.Resolver)
	}

	// desired=pool with TUN off -> direct/off + requires_tun.
	tunOff := newDNSTun(contract.TunOff)
	_, stOff, pathsOff, _ := newDNSServiceWith(t, tunOff, nil, nil)
	seedDNSState(t, stOff, nil, true, true, "https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svcOff2, _ := NewService(ctx, Options{Store: stOff, Paths: pathsOff, LogOutput: io.Discard, Tun: tunOff,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	t.Cleanup(func() { _ = svcOff2.Close(ctx); svcOff2.stopDNSRuntimeLocked() })
	dnsOff, err := svcOff2.dnsStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if dnsOff.DNS.Actual != contract.DNSActualDirect || dnsOff.DNS.State != contract.DNSStateOff ||
		!slicesContains(dnsOff.Warnings, string(contract.DNSWarningPoolRequiresTun)) {
		t.Fatalf("TUN-off status = %+v warnings=%v", dnsOff.DNS, dnsOff.Warnings)
	}

	// desired=pool with mode stopped -> direct/off + requires_tun.
	stStop, pathsStop := newServiceStore(t)
	if _, err := stStop.Mutate(ctx, func(state *contract.State) error {
		if state.Mode != contract.ModeStopped {
			state.Mode = contract.ModeStopped
			state.PolicyVersion++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stStop.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		cfg.DNSViaPool = true
		cfg.DNSResolver = "https://" + controlTestResolverIP + "/dns-query"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tunStopped := newDNSTun(contract.TunOff)
	svcStopped, _ := NewService(ctx, Options{Store: stStop, Paths: pathsStop, LogOutput: io.Discard, Tun: tunStopped,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	t.Cleanup(func() { _ = svcStopped.Close(ctx); svcStopped.stopDNSRuntimeLocked() })
	stopped, err := svcStopped.dnsStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.DNS.Actual != contract.DNSActualDirect || stopped.DNS.State != contract.DNSStateOff ||
		!slicesContains(stopped.Warnings, string(contract.DNSWarningPoolRequiresTun)) {
		t.Fatalf("stopped status = %+v warnings=%v", stopped.DNS, stopped.Warnings)
	}

	// engine.external persisted with desired=pool -> unavailable/error + unsupported.
	tunExt := newDNSTun(contract.TunOff)
	_, stExt, pathsExt, _ := newDNSServiceWith(t, tunExt, nil, nil)
	seedDNSState(t, stExt, nil, false, true, "https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	if _, err := stExt.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svcExt2, _ := NewService(ctx, Options{Store: stExt, Paths: pathsExt, LogOutput: io.Discard, Tun: tunExt,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	t.Cleanup(func() { _ = svcExt2.Close(ctx); svcExt2.stopDNSRuntimeLocked() })
	stExtStatus, err := svcExt2.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stExtStatus.DNS.Actual != contract.DNSActualUnavailable || stExtStatus.DNS.State != contract.DNSStateError ||
		stExtStatus.DNS.LastError != contract.DNSReason(contract.DNSWarningPoolUnsupported) {
		t.Fatalf("external status.dns = %+v", stExtStatus.DNS)
	}
	if !slicesContains(stExtStatus.Warnings, string(contract.DNSWarningPoolUnsupported)) ||
		stExtStatus.Tun.DNS != contract.TunDNSUnavailable {
		t.Fatalf("external status = tun %+v warnings %v", stExtStatus.Tun, stExtStatus.Warnings)
	}

	// targeted active path -> dns_pool_unapproved_visible; all-direct -> dns_pool_all_direct.
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 66}))
	for _, tc := range []struct {
		mode    contract.Mode
		warning contract.DNSWarning
		records []contract.Record
	}{
		{contract.ModeTargeted, contract.DNSWarningPoolUnapprovedVisible, []contract.Record{dnsTestRecord("x")}},
		{contract.ModeDirectAll, contract.DNSWarningPoolAllDirect, []contract.Record{dnsTestRecord("x")}},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			tun := newDNSTun(contract.TunOn)
			base, st, paths, _ := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), nil)
			seedDNSState(t, st, tc.records, true, false, "https://"+controlTestResolverIP+"/dns-query", tc.mode)
			svc, _ := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
				DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
				PhysicalInterface: func() (string, error) { return "eth0", nil },
				TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
			_ = base
			t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
			mustDNSOn(t, svc, ctx)
			status, err := svc.status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !slicesContains(status.Warnings, string(tc.warning)) {
				t.Fatalf("%s warnings = %v, want %s", tc.mode, status.Warnings, tc.warning)
			}
			if tc.mode == contract.ModeDirectAll && !slicesContains(status.Warnings, string(contract.DNSWarningPoolAllDirect)) {
				t.Fatalf("all-direct warning missing: %v", status.Warnings)
			}
			for _, w := range status.Warnings {
				if w == string(contract.TunWarningDNSDirect) {
					t.Fatalf("tun_dns_direct emitted for pool path: %v", status.Warnings)
				}
			}
		})
	}

	// all-direct without a usable exit fails closed.
	tunEmpty := newDNSTun(contract.TunOn)
	baseEmpty, stEmpty, pathsEmpty, _ := newDNSServiceWith(t, tunEmpty, controlDialTo(fixture.addr), nil)
	seedDNSState(t, stEmpty, nil, true, false, "https://"+controlTestResolverIP+"/dns-query", contract.ModeDirectAll)
	svcEmpty, _ := NewService(ctx, Options{Store: stEmpty, Paths: pathsEmpty, LogOutput: io.Discard, Tun: tunEmpty,
		DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	_ = baseEmpty
	t.Cleanup(func() { _ = svcEmpty.Close(ctx); svcEmpty.stopDNSRuntimeLocked() })
	mustDNSOn(t, svcEmpty, ctx)
	emptyStatus, err := svcEmpty.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if emptyStatus.DNS.Actual != contract.DNSActualUnavailable || emptyStatus.DNS.State != contract.DNSStateError ||
		!slicesContains(emptyStatus.Warnings, string(contract.DNSWarningPoolAllDirect)) ||
		!slicesContains(emptyStatus.Warnings, string(contract.DNSWarningPoolUnavailable)) {
		t.Fatalf("all-direct empty status = %+v warnings=%v", emptyStatus.DNS, emptyStatus.Warnings)
	}

	// Normalizer never hides unknown actual DNS as direct.
	norm := normalizeTunStatus(contract.TunStatus{State: contract.TunOn, DNS: contract.TunDNSMode("secret.example"), Helper: contract.TunHelperInstalled})
	if norm.DNS != contract.TunDNSUnavailable {
		t.Fatalf("normalized unknown DNS = %q, want unavailable", norm.DNS)
	}
}

func TestDNSCleanupCrashAndUnconfirmedDisable(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 77}))
	ctx := context.Background()

	newActive := func(t *testing.T) (*Service, *store.Store, store.Paths, *dnsTun, context.Context) {
		t.Helper()
		tun := newDNSTun(contract.TunOn)
		base, st, paths, _ := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), nil)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
			"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
		svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
			DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
			PhysicalInterface: func() (string, error) { return "eth0", nil },
			TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
		if err != nil {
			t.Fatal(err)
		}
		_ = base
		t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })
		mustDNSOn(t, svc, ctx)
		return svc, st, paths, tun, ctx
	}

	t.Run("tun off closes forwarder", func(t *testing.T) {
		svc, _, _, tun, ctx := newActive(t)
		if _, err := svc.tunDisable(ctx); err != nil {
			t.Fatal(err)
		}
		if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
			t.Fatal("forwarder survived confirmed TUN off")
		}
		status, err := svc.status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if status.DNS.Actual != contract.DNSActualDirect || status.DNS.State != contract.DNSStateOff ||
			!slicesContains(status.Warnings, string(contract.DNSWarningPoolRequiresTun)) {
			t.Fatalf("after TUN off status = %+v warnings=%v", status.DNS, status.Warnings)
		}
		_ = tun
	})

	t.Run("mode stopped closes forwarder", func(t *testing.T) {
		svc, _, _, _, ctx := newActive(t)
		if _, err := svc.setMode(ctx, string(contract.ModeStopped)); err != nil {
			t.Fatal(err)
		}
		if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
			t.Fatal("forwarder survived stopped mode")
		}
	})

	t.Run("quit closes forwarder", func(t *testing.T) {
		svc, _, _, _, _ := newActive(t)
		if err := svc.Close(ctx); err != nil {
			t.Fatal(err)
		}
		if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
			t.Fatal("forwarder survived Quit")
		}
	})

	t.Run("unconfirmed disable keeps forwarder alive", func(t *testing.T) {
		svc, _, _, tun, ctx := newActive(t)
		tun.mu.Lock()
		tun.disableKeepState = true
		tun.disableErr = &contract.TunError{Kind: contract.StateLocked, Reason: contract.TunReasonConflict}
		tun.mu.Unlock()
		if _, err := svc.tunDisable(ctx); err == nil {
			t.Fatal("unconfirmed disable reported success")
		}
		_, target, hasFwd, _ := svc.dnsRuntimeSnapshot()
		if !hasFwd || target == "" {
			t.Fatal("forwarder was closed although TUN disable was unconfirmed")
		}
		if !svc.tunCoverageUncertain {
			t.Fatal("coverage was not marked uncertain")
		}
	})

	t.Run("engine crash reports pool unavailable with pool rule kept", func(t *testing.T) {
		svc, _, _, tun, ctx := newActive(t)
		// Simulate the engine-side forwarder disappearing while TUN remains on.
		svc.stopDNSRuntimeLocked()
		status, err := svc.status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if status.DNS.Actual != contract.DNSActualUnavailable || status.DNS.State != contract.DNSStateError ||
			status.DNS.LastError != contract.DNSReason(contract.DNSWarningPoolUnavailable) {
			t.Fatalf("crash status.dns = %+v", status.DNS)
		}
		if !slicesContains(status.Warnings, string(contract.DNSWarningPoolUnavailable)) {
			t.Fatalf("crash warnings = %v", status.Warnings)
		}
		if status.Tun == nil || status.Tun.DNS != contract.TunDNSUnavailable {
			t.Fatalf("TUN DNS mirror after crash = %+v", status.Tun)
		}
		call, _ := tun.lastConfigure()
		if call.DNS == nil || call.DNS.Mode != contract.DNSModePool {
			t.Fatalf("last TUN configure = %+v, want pool rule kept", call)
		}
	})
}

func TestDNSUDPIndependenceInvalidationAndNonDNSConnections(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 88}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	dialEntered := make(chan struct{}, 1)
	var blockMode atomic.Bool
	blockMode.Store(true)
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		if blockMode.CompareAndSwap(true, false) {
			dialEntered <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	base, st, paths, _ := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeTargeted)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	_ = base
	t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })

	// Register a non-DNS connection to prove DNS-only changes never sweep it.
	h, err := svc.reg.Register(contract.ConnSpec{
		ID: "c-keep", Kind: contract.ConnSOCKS5Connect,
		Destination: contract.Destination{Kind: contract.DestIP, Addr: netipMust("192.0.2.90"), Port: 443},
		Decision:    contract.Decision{Mode: contract.ModeTargeted, Route: contract.RouteDirect, PolicyVersion: svc.policy.Load().PolicyVersion()},
	})
	if err != nil {
		t.Fatal(err)
	}
	mustDNSOn(t, svc, ctx)
	pv := svc.Snapshot().State.PolicyVersion
	targetBefore := svc.dnsTarget()

	if _, err := svc.configSet(ctx, "udp_mode", "on-fallback"); err != nil {
		t.Fatalf("config set udp_mode: %v", err)
	}
	call, _ := tun.lastConfigure()
	if call.DNS == nil || call.DNS.Mode != contract.DNSModePool || call.DNS.Target != targetBefore {
		t.Fatalf("udp_mode configure = %+v, want preserved DNS pool target %q", call.DNS, targetBefore)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("udp_mode change bumped PolicyVersion")
	}
	if target := svc.dnsTarget(); target != targetBefore {
		t.Fatalf("udp_mode change moved DNS forwarder target %q -> %q", targetBefore, target)
	}
	stStatus, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stStatus.DNS.State != contract.DNSStateApplied || stStatus.Tun.DNS != contract.TunDNSPool {
		t.Fatalf("DNS status after udp_mode change = %+v tun=%+v", stStatus.DNS, stStatus.Tun)
	}
	if _, err := svc.configSet(ctx, "dns.resolver", "https://"+controlTestResolverIP+"/next"); err != nil {
		t.Fatalf("config set dns.resolver: %v", err)
	}
	if _, err := svc.dnsOffOp(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.dnsOnOp(ctx); err != nil {
		t.Fatal(err)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatalf("DNS-only changes bumped PolicyVersion from %d to %d", pv, svc.Snapshot().State.PolicyVersion)
	}
	select {
	case <-h.Context().Done():
		t.Fatal("DNS-only change closed an unrelated non-DNS connection")
	default:
	}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}

	// Mode change cancels in-flight DNS upstream work without closing a kept
	// non-DNS connection.
	h2, err := svc.reg.Register(contract.ConnSpec{
		ID: "c-keep-2", Kind: contract.ConnSOCKS5Connect,
		Destination: contract.Destination{Kind: contract.DestIP, Addr: netipMust("192.0.2.91"), Port: 443},
		Decision:    contract.Decision{Mode: contract.ModeTargeted, Route: contract.RoutePool, PolicyVersion: svc.policy.Load().PolicyVersion()},
	})
	if err != nil {
		t.Fatal(err)
	}
	target := svc.dnsTarget()
	// The dial callback only blocks the next call; reset by issuing one query.
	done := make(chan dnsmessage.Message, 1)
	go func() { done <- controlQueryUDP(t, target, 0x7777, "inflight-mode.test.") }()
	select {
	case <-dialEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not enter dial")
	}
	if _, err := svc.setMode(ctx, string(contract.ModeProxyAll)); err != nil {
		t.Fatal(err)
	}
	select {
	case resp := <-done:
		if resp.RCode != dnsmessage.RCodeServerFailure {
			t.Fatalf("in-flight DNS after mode change RCODE=%v, want SERVFAIL", resp.RCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight DNS query was not canceled by mode change")
	}
	select {
	case <-h2.Context().Done():
		t.Fatal("mode change closed a kept non-DNS connection")
	default:
	}
	_ = h2.Close()
}

func TestDNSBackupRestoreAndD21Scan(t *testing.T) {
	var failUpstream atomic.Bool
	canarySuffix := strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	canaryPath := "rl-canary-doh-path-" + canarySuffix
	canaryQName := "rl-canary-query.invalid."
	canaryServerName := "rl-canary-server-name-" + canarySuffix + ".example"
	canaryTargetPath := "rl-canary-redirect-target-" + canarySuffix
	resolverWithCanary := "https://" + controlTestResolverIP + "/" + canaryPath
	answer := controlAnswerA([4]byte{192, 0, 2, 99})
	fixture := &controlDoHFixture{}
	doh := fixture.dohHandler(func(req dnsmessage.Message) (dnsmessage.Message, bool) {
		if failUpstream.Load() {
			return dnsmessage.Message{}, false
		}
		return answer(req)
	})
	fixture.startTLS(t, controlTestLeafCertFor(t, []string{controlTestResolverIP}, []string{canaryServerName}),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.EscapedPath() == "/"+canaryPath {
				w.Header().Set("Location", "/"+canaryTargetPath)
				w.WriteHeader(http.StatusFound)
				return
			}
			doh.ServeHTTP(w, r)
		}))
	ctx := context.Background()
	var logBuf bytes.Buffer
	tun := newDNSTun(contract.TunOn)
	base, st, paths, _ := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), &logBuf)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false, resolverWithCanary, contract.ModeTargeted)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSResolverServerName = canaryServerName
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: &logBuf, Tun: tun,
		DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	_ = base
	t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })

	// Wire offline diagnostics for the D21 scan.
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: fixedProber{now: svc.now}, Router: routerView{s: svc}, Store: svc.props,
		Config:         func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:    func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:           func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion:  func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		IsPoolEndpoint: svc.poolEndpoint, Clock: svc.now,
	})
	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, call.DNS.Target, 0x8888, canaryQName)
	if resp.RCode != dnsmessage.RCodeSuccess {
		t.Fatalf("query failed: %+v", resp)
	}
	// Exercise a failing upstream query too; the failure path (status,
	// warnings, doctor, logs) must remain canary-free.
	failUpstream.Store(true)
	failedResp := controlQueryUDP(t, call.DNS.Target, 0x8889, canaryQName)
	if failedResp.RCode != dnsmessage.RCodeServerFailure {
		t.Fatalf("failing query RCODE=%v, want SERVFAIL", failedResp.RCode)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dnsStatus, err := svc.dnsStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tunStatus, err := svc.tunStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	doctor, err := svc.doctor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	diagnose, err := svc.diagnose(ctx, Request{Op: OpDiagnose, Input: "192.0.2.9:443"})
	if err != nil {
		t.Fatalf("diagnose: %v", err)
	}
	backup, err := svc.backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[string][]byte{}
	for name, v := range map[string]any{
		"status": status, "dns_status": dnsStatus, "tun_status": tunStatus,
		"doctor": doctor, "diagnose": diagnose,
	} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		outputs[name] = raw
	}
	stateRaw, err := os.ReadFile(paths.State)
	if err != nil {
		t.Fatal(err)
	}
	outputs["state"] = stateRaw
	backupRaw, err := os.ReadFile(backup.Ref.Path)
	if err != nil {
		t.Fatal(err)
	}
	outputs["backup"] = backupRaw
	outputs["log"] = []byte(logBuf.String())
	if logRaw, err := os.ReadFile(paths.LogDir + "/routelatch.log"); err == nil {
		outputs["logfile"] = logRaw
	}
	for name, raw := range outputs {
		for _, canary := range []string{canaryPath, canaryQName, resolverWithCanary, canaryServerName, canaryTargetPath} {
			if strings.Contains(string(raw), canary) {
				t.Fatalf("%s leaked canary %q: %s", name, canary, raw)
			}
		}
	}
	// Backup carries only State; config including resolver/switch/server-name
	// is untouched by a restore.
	if strings.Contains(string(backupRaw), "dns_resolver") || strings.Contains(string(backupRaw), "dns_via_pool") ||
		strings.Contains(string(backupRaw), "dns_resolver_server_name") {
		t.Fatalf("backup contains config DNS fields: %s", backupRaw)
	}
	nextResolver := "https://" + controlTestResolverIP + "/other"
	if _, err := svc.configSet(ctx, "dns.resolver", nextResolver); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.restore(ctx, backup.Ref.Path); err != nil {
		t.Fatalf("restore: %v", err)
	}
	after := svc.Snapshot().Config
	if after.DNSResolver != nextResolver || after.DNSResolverServerName != canaryServerName || !after.DNSViaPool {
		t.Fatalf("restore modified live config DNS fields: resolver=%q server_name=%q wish=%v",
			after.DNSResolver, after.DNSResolverServerName, after.DNSViaPool)
	}
}

func TestDNSResolverChangeInvalidatesUpstreamAndOffKeepsDirect(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 120}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	dial := controlDialTo(fixture.addr)
	_, st, paths, _ := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/one", contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })
	mustDNSOn(t, svc, ctx)
	pv := svc.Snapshot().State.PolicyVersion
	if _, err := svc.setDNSResolver(ctx, "https://"+controlTestResolverIP+"/two"); err != nil {
		t.Fatal(err)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("resolver change bumped PolicyVersion")
	}
	resp := controlQueryUDP(t, svc.dnsTarget(), 0x9911, "two.test.")
	if resp.RCode != dnsmessage.RCodeSuccess {
		t.Fatalf("query after resolver change = %+v", resp)
	}
	reqs := fixture.requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].Path != "/two" {
		t.Fatalf("resolver path after change = %+v, want /two", reqs)
	}
	// dns off after a failed helper confirm keeps the forwarder alive instead
	// of breaking a possibly active pool path.
	tun.mu.Lock()
	tun.configureErr = &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable}
	tun.mu.Unlock()
	off, err := svc.dnsOffOp(ctx)
	if err != nil {
		t.Fatalf("dns off: %v", err)
	}
	if off.DNS.Desired != contract.DNSModeDirect {
		t.Fatalf("dns off did not persist direct wish: %+v", off.DNS)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); !hasFwd {
		t.Fatal("forwarder was closed although the helper did not confirm direct")
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.DNS.Desired != contract.DNSModeDirect || status.DNS.Actual != contract.DNSActualUnavailable ||
		status.DNS.State != contract.DNSStateError || status.DNS.LastError != contract.DNSReason(contract.DNSWarningPoolUnavailable) {
		t.Fatalf("status after unconfirmed dns off = %+v, want unavailable/error", status.DNS)
	}
	if !slicesContains(status.Warnings, string(contract.DNSWarningPoolUnavailable)) ||
		!slicesContains(status.Warnings, string(contract.DNSWarningPoolModeMismatch)) {
		t.Fatalf("warnings after unconfirmed dns off = %v", status.Warnings)
	}
	if status.Tun == nil || status.Tun.DNS != contract.TunDNSUnavailable {
		t.Fatalf("status.tun.dns after unconfirmed dns off = %+v, want unavailable", status.Tun)
	}
	for _, w := range status.Warnings {
		if w == string(contract.TunWarningDNSDirect) {
			t.Fatalf("tun_dns_direct emitted while dns off was unconfirmed: %v", status.Warnings)
		}
	}
}

func TestDNSOnRollsBackLivePathOnPersistFailure(t *testing.T) {
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	_, st, paths, _ := newDNSServiceWith(t, tun, nil, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false }, TunLinkPresent: func() bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()); svc.stopDNSRuntimeLocked() })
	// Closing the store-level context is simulated by a canceled context, which
	// makes the config mutation fail after the live TUN swap succeeded.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.dnsOnOp(canceled); err == nil {
		t.Fatal("dns on succeeded without persisting the wish")
	}
	if call, ok := tun.lastConfigure(); !ok || call.DNS == nil || call.DNS.Mode != contract.DNSModeDirect {
		t.Fatalf("failed dns on did not roll the live path back to direct: %+v", call)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
		t.Fatal("forwarder stayed alive after failed dns on rollback")
	}
	if svc.Snapshot().Config.DNSViaPool {
		t.Fatal("failed dns on persisted the wish")
	}
}

func TestDNSOnRejectsUnreachableAndLegacyHelperBeforeCommit(t *testing.T) {
	ctx := context.Background()
	newService := func(t *testing.T, tun *dnsTun) *Service {
		t.Helper()
		st, paths := newServiceStore(t)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
			"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
		svc, err := NewService(ctx, Options{
			Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
			Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
			TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
			TunLinkPresent: func() bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
		return svc
	}
	requireUnsupported := func(t *testing.T, svc *Service) {
		t.Helper()
		_, err := svc.dnsOnOp(ctx)
		if err == nil {
			t.Fatal("dns on succeeded without a DNS-capable helper")
		}
		env := EnvelopeFor("dns on", nil, err)
		if env.Error == nil || env.Error.Kind != contract.Unsupported ||
			env.Error.Detail["reason"] != string(contract.DNSWarningPoolUnsupported) {
			t.Fatalf("dns on error = %+v, want unsupported/dns_pool_unsupported", env.Error)
		}
		if svc.Snapshot().Config.DNSViaPool {
			t.Fatal("dns on committed the pool wish for an unusable helper")
		}
		if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
			t.Fatal("dns on started a forwarder for an unusable helper")
		}
	}
	t.Run("legacy-helper", func(t *testing.T) {
		tun := newDNSTun(contract.TunOff)
		tun.legacy = true
		tun.mu.Lock()
		tun.status.DNSCapability = ""
		tun.mu.Unlock()
		svc := newService(t, tun)
		requireUnsupported(t, svc)
		if tun.configureCount() != 0 {
			t.Fatalf("legacy helper got configure calls: %d", tun.configureCount())
		}
	})
	t.Run("status-error", func(t *testing.T) {
		tun := newDNSTun(contract.TunOff)
		tun.mu.Lock()
		tun.statusErr = errors.New("helper unreachable")
		tun.mu.Unlock()
		svc := newService(t, tun)
		requireUnsupported(t, svc)
		if tun.configureCount() != 0 {
			t.Fatalf("unreachable helper got configure calls: %d", tun.configureCount())
		}
	})
}

func TestDNSOffStatusErrorStaysFailClosed(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 121}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	base, st, paths, _ := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false },
		TunLinkPresent: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = base
	t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
	mustDNSOn(t, svc, ctx)
	tun.mu.Lock()
	tun.statusErr = errors.New("helper unreachable")
	tun.mu.Unlock()
	off, err := svc.dnsOffOp(ctx)
	if err != nil {
		t.Fatalf("dns off: %v", err)
	}
	if off.DNS.Desired != contract.DNSModeDirect || off.DNS.Actual != contract.DNSActualUnavailable ||
		off.DNS.State != contract.DNSStateError || off.DNS.LastError != contract.DNSReason(contract.DNSWarningPoolUnavailable) {
		t.Fatalf("dns off status = %+v, want direct wish with unavailable/error", off.DNS)
	}
	if slicesMissing(off.Warnings, string(contract.DNSWarningPoolUnavailable)) ||
		slicesMissing(off.Warnings, string(contract.DNSWarningPoolModeMismatch)) {
		t.Fatalf("dns off warnings = %v, want unavailable+mismatch", off.Warnings)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); !hasFwd {
		t.Fatal("forwarder was stopped although the direct swap was not confirmed")
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun == nil || status.Tun.DNS != contract.TunDNSUnavailable {
		t.Fatalf("status.tun.dns = %+v, want unavailable", status.Tun)
	}
	for _, w := range status.Warnings {
		if w == string(contract.TunWarningDNSDirect) {
			t.Fatalf("tun_dns_direct emitted while dns off unconfirmed: %v", status.Warnings)
		}
	}
}

func TestDNSResolverApplyFailsClosedWhenTunProbeUnavailable(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 122}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	base, st, paths, _ := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), nil)
	oldURL := "https://" + controlTestResolverIP + "/old"
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false, oldURL, contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		DNSDial: controlDialTo(fixture.addr), Bypass: egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil }, TunTargetLive: func(string) bool { return false },
		TunLinkPresent: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = base
	t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
	mustDNSOn(t, svc, ctx)
	newURL := "https://" + controlTestResolverIP + "/new"
	tun.mu.Lock()
	tun.statusErr = errors.New("helper unreachable")
	tun.mu.Unlock()
	if _, err := svc.setDNSResolver(ctx, newURL); err == nil {
		t.Fatal("resolver change succeeded while the TUN probe was unavailable")
	}
	if svc.Snapshot().Config.DNSResolver != oldURL {
		t.Fatalf("stored resolver = %q, want unchanged %q", svc.Snapshot().Config.DNSResolver, oldURL)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
		t.Fatal("forwarder stayed active on the old resolver after a failed resolver apply")
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.DNS.State == contract.DNSStateApplied || status.DNS.Actual == contract.DNSActualDirect {
		t.Fatalf("status while TUN probe is unavailable = %+v, must not claim applied/direct", status.DNS)
	}

	// TUN genuinely off: store the wish, but never keep a live forwarder on the
	// old resolver.
	tun.mu.Lock()
	tun.statusErr = nil
	tun.status.State = contract.TunOff
	tun.mu.Unlock()
	offURL := "https://" + controlTestResolverIP + "/off"
	if _, err := svc.setDNSResolver(ctx, offURL); err != nil {
		t.Fatalf("resolver change with TUN off: %v", err)
	}
	if svc.Snapshot().Config.DNSResolver != offURL {
		t.Fatalf("stored resolver = %q, want %q", svc.Snapshot().Config.DNSResolver, offURL)
	}
	if _, _, hasFwd, _ := svc.dnsRuntimeSnapshot(); hasFwd {
		t.Fatal("forwarder stayed active on the old resolver while TUN is off")
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.DNS.Desired != contract.DNSModePool || status.DNS.Actual != contract.DNSActualDirect ||
		status.DNS.State != contract.DNSStateOff {
		t.Fatalf("status with TUN off = %+v, want direct/off requires_tun", status.DNS)
	}
}

func TestDNSProductionFencedPoolDialDNSBypassesApprovedFilter(t *testing.T) {
	fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 123}))
	ctx := context.Background()
	tun := newDNSTun(contract.TunOn)
	base, st, paths, _ := newDNSServiceWith(t, tun, nil, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeTargeted)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
		TunLinkPresent: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = base
	t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })

	dec, err := svc.policy.Load().Decide(ctx, contract.Destination{
		Kind: contract.DestIP, Addr: netipMust(controlTestResolverIP), Port: 443,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Route == contract.RoutePool {
		t.Fatalf("resolver IP policy decision = %+v, want an unapproved/non-pool decision", dec)
	}
	var calls atomic.Int32
	inner := pool.NewDialer(
		func() (contract.Snapshot, bool) { return svc.Snapshot(), true },
		func(ctx context.Context, exit contract.ExitID, dst contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			calls.Add(1)
			conn, err := controlDialTo(fixture.addr)(ctx, "tcp", dst.Addr.String()+":443")
			if err != nil {
				return nil, contract.ProofUnknown, "", err
			}
			return conn, contract.ProofAccepted, "tag-" + string(exit), nil
		},
		svc.now,
	)
	svc.reranker = inner
	svc.pool = &fencedPool{svc: svc, inner: inner}
	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, call.DNS.Target, 0x9191, "exception.test.")
	if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
		t.Fatalf("DNS query through production poolDialDNS = %+v", resp)
	}
	if calls.Load() != 1 {
		t.Fatalf("DNS exception dials = %d, want 1", calls.Load())
	}
	if len(fixture.requests()) != 1 {
		t.Fatalf("DoH fixture requests = %d, want 1", len(fixture.requests()))
	}
}

func TestFencedPoolDialDNSCompletionBypassesApprovedFilter(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeTargeted)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(ctx) })
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var serverSide chan net.Conn
	inner := pool.NewDialer(
		func() (contract.Snapshot, bool) { return svc.Snapshot(), true },
		func(ctx context.Context, exit contract.ExitID, dst contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			entered <- struct{}{}
			<-release
			client, server := net.Pipe()
			serverSide <- server
			return client, contract.ProofAccepted, "tag", nil
		},
		svc.now,
	)
	fenced := &fencedPool{svc: svc, inner: inner}
	svc.pool = fenced
	req := contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestIP, Addr: netipMust(controlTestResolverIP), Port: 443},
		PolicyVersion: svc.Snapshot().State.PolicyVersion,
	}
	type outcome struct {
		res contract.PoolDialResult
		err error
	}
	run := func(t *testing.T, mutate func(*contract.State) error) outcome {
		t.Helper()
		serverSide = make(chan net.Conn, 1)
		release = make(chan struct{})
		done := make(chan outcome, 1)
		go func() {
			res, err := fenced.DialDNS(ctx, req)
			done <- outcome{res, err}
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("DNS dial did not start")
		}
		if _, _, err := svc.mutateAndCommit(ctx, func(s *contract.State) error {
			if err := mutate(s); err != nil {
				return err
			}
			s.PolicyVersion++
			return nil
		}); err != nil {
			t.Fatalf("mutate while DNS dial in flight: %v", err)
		}
		close(release)
		var got outcome
		select {
		case got = <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("DNS dial did not finish")
		}
		return got
	}
	// An unrelated rules/policy version change must not reject resolver egress
	// merely because the resolver IP is not an approved destination.
	got := run(t, func(s *contract.State) error {
		s.Rules = append(s.Rules, contract.Rule{
			ID: "r-extra", Kind: contract.RuleDomainSuffix, Host: "example.test", Origin: contract.RuleOriginUser,
		})
		return nil
	})
	if got.err != nil || got.res.Conn == nil {
		t.Fatalf("DNS dial after unrelated policy change = conn %v err %v", got.res.Conn != nil, got.err)
	}
	_ = got.res.Conn.Close()
	_ = (<-serverSide).Close()
	// Stopped mode is not a valid pool DNS path; the completed dial is fenced.
	req.PolicyVersion = svc.Snapshot().State.PolicyVersion
	stopped := run(t, func(s *contract.State) error {
		s.Mode = contract.ModeStopped
		return nil
	})
	if stopped.err == nil || stopped.res.Conn != nil {
		t.Fatalf("DNS dial after stopping = conn %v err %v, want canceled", stopped.res.Conn != nil, stopped.err)
	}
	var failure *contract.Failure
	if !errors.As(stopped.err, &failure) || failure.Kind != contract.Canceled {
		t.Fatalf("stopped DNS dial error = %v, want canceled", stopped.err)
	}
	_ = (<-serverSide).Close()
}

func TestDNSHealthAndAutoSelectionInvalidateUpstream(t *testing.T) {
	ctx := context.Background()
	// A genuine invalidation cancels the in-flight dial and yields SERVFAIL
	// promptly; a regression would sit until the forwarder's 3.5s query
	// timeout and still return SERVFAIL, so bound the wait well below it.
	const cancelBound = 2 * time.Second
	type dialGate struct {
		dial     func(context.Context, string, string) (net.Conn, error)
		entered  chan struct{}
		canceled chan struct{}
		release  chan struct{}
	}
	newGate := func(t *testing.T, fixtureAddr string) *dialGate {
		t.Helper()
		g := &dialGate{
			entered:  make(chan struct{}, 1),
			canceled: make(chan struct{}, 1),
			release:  make(chan struct{}),
		}
		var first atomic.Bool
		first.Store(true)
		g.dial = func(ctx context.Context, network, target string) (net.Conn, error) {
			if first.CompareAndSwap(true, false) {
				g.entered <- struct{}{}
				select {
				case <-ctx.Done():
					g.canceled <- struct{}{}
					return nil, ctx.Err()
				case <-g.release:
				}
			}
			return controlDialTo(fixtureAddr)(ctx, network, target)
		}
		return g
	}
	awaitCanceled := func(t *testing.T, g *dialGate, done <-chan dnsmessage.Message, started time.Time, label string) {
		t.Helper()
		var resp dnsmessage.Message
		select {
		case resp = <-done:
		case <-time.After(cancelBound):
			t.Fatalf("%s: in-flight DNS was not canceled within %v (query timeout is 3.5s)", label, cancelBound)
		}
		if elapsed := time.Since(started); elapsed >= cancelBound {
			t.Fatalf("%s: SERVFAIL took %v, not a prompt cancellation", label, elapsed)
		}
		if resp.RCode != dnsmessage.RCodeServerFailure {
			t.Fatalf("%s: in-flight DNS RCODE=%v, want SERVFAIL", label, resp.RCode)
		}
		select {
		case <-g.canceled:
		default:
			t.Fatalf("%s: in-flight DNS dial context was not canceled", label)
		}
	}
	startQuery := func(t *testing.T, g *dialGate, target string, id uint16, name string) <-chan dnsmessage.Message {
		t.Helper()
		done := make(chan dnsmessage.Message, 1)
		go func() { done <- controlQueryUDP(t, target, id, name) }()
		select {
		case <-g.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("query did not enter dial")
		}
		return done
	}
	newService := func(t *testing.T, ctx context.Context, tun *dnsTun, dial func(context.Context, string, string) (net.Conn, error), st *store.Store, paths store.Paths) *Service {
		t.Helper()
		svc, err := NewService(ctx, Options{
			Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, DNSDial: dial,
			Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
			TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
			TunLinkPresent: func() bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
		return svc
	}

	t.Run("health-write", func(t *testing.T) {
		fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 124}))
		tun := newDNSTun(contract.TunOn)
		g := newGate(t, fixture.addr)
		_, st, paths, _ := newDNSServiceWith(t, tun, g.dial, nil)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x-a")}, true, false,
			"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
		svc := newService(t, ctx, tun, g.dial, st, paths)
		mustDNSOn(t, svc, ctx)
		pv := svc.Snapshot().State.PolicyVersion
		done := startQuery(t, g, svc.dnsTarget(), 0x9201, "health-inflight.test.")
		started := time.Now()
		// An attributable transport failure cools the only exit: the
		// usable-exit set changes, so in-flight DNS must be canceled promptly.
		svc.applyMeasurements(ctx, []probes.Measurement{{Result: contract.ProbeResult{
			Kind: contract.ProbeEgress, Exit: "x-a", Outcome: contract.OutcomeTimeout,
			Failure: contract.Timeout, Attribution: contract.ProbeAttributionExit, Duration: time.Millisecond,
		}}})
		awaitCanceled(t, g, done, started, "health write")
		if svc.Snapshot().State.PolicyVersion != pv {
			t.Fatal("health write bumped PolicyVersion")
		}
	})

	t.Run("auto-selector-switch", func(t *testing.T) {
		fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 126}))
		tun := newDNSTun(contract.TunOn)
		g := newGate(t, fixture.addr)
		_, st, paths, _ := newDNSServiceWith(t, tun, g.dial, nil)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x-a"), dnsTestRecord("x-b")}, true, false,
			"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
		svc := newService(t, ctx, tun, g.dial, st, paths)
		inner := pool.NewDialer(
			func() (contract.Snapshot, bool) { return svc.Snapshot(), true },
			func(ctx context.Context, exit contract.ExitID, dst contract.Destination) (net.Conn, contract.ProofClass, string, error) {
				client, server := net.Pipe()
				_ = server.Close()
				return client, contract.ProofAccepted, "tag", nil
			},
			svc.now,
		)
		inner.SetSelectionChangedHook(svc.invalidateDNSUpstream)
		svc.reranker = inner
		svc.pool = &fencedPool{svc: svc, inner: inner}
		// Establish the automatic current exit x-a through an ordinary dial.
		firstReq := contract.PoolDialRequest{
			Destination:   contract.Destination{Kind: contract.DestIP, Addr: netipMust("192.0.2.50"), Port: 443},
			PolicyVersion: svc.Snapshot().State.PolicyVersion,
		}
		first, err := svc.pool.DialPool(ctx, firstReq)
		if err != nil {
			t.Fatalf("initial ordinary dial: %v", err)
		}
		_ = first.Conn.Close()
		if inner.Current() != "x-a" {
			t.Fatalf("initial automatic exit = %q, want x-a", inner.Current())
		}
		mustDNSOn(t, svc, ctx)
		pv := svc.Snapshot().State.PolicyVersion
		keep, err := svc.reg.Register(contract.ConnSpec{
			ID: "c-non-dns", Kind: contract.ConnSOCKS5Connect,
			Destination: contract.Destination{Kind: contract.DestIP, Addr: netipMust("192.0.2.60"), Port: 443},
			Decision:    contract.Decision{Mode: contract.ModeProxyAll, Route: contract.RouteDirect, PolicyVersion: pv},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer keep.Close()
		done := startQuery(t, g, svc.dnsTarget(), 0x9202, "selection-inflight.test.")
		// Excluding the current exit forces an automatic switch during an
		// ordinary dial; DNS upstream must be invalidated.
		secondReq := firstReq
		secondReq.Destination = contract.Destination{Kind: contract.DestIP, Addr: netipMust("192.0.2.51"), Port: 443}
		secondReq.Exclude = []contract.ExitID{"x-a"}
		started := time.Now()
		second, err := svc.pool.DialPool(ctx, secondReq)
		if err != nil {
			t.Fatalf("selection-switch dial: %v", err)
		}
		_ = second.Conn.Close()
		if inner.Current() != "x-b" {
			t.Fatalf("automatic exit after exclusion = %q, want x-b", inner.Current())
		}
		awaitCanceled(t, g, done, started, "automatic selector switch")
		if svc.Snapshot().State.PolicyVersion != pv {
			t.Fatal("automatic selector switch bumped PolicyVersion")
		}
		select {
		case <-keep.Context().Done():
			t.Fatal("automatic selector switch closed a non-DNS connection")
		default:
		}
	})

	t.Run("usage-sample-no-change", func(t *testing.T) {
		fixture := startControlDoHFixture(t, controlAnswerA([4]byte{192, 0, 2, 127}))
		tun := newDNSTun(contract.TunOn)
		g := newGate(t, fixture.addr)
		_, st, paths, _ := newDNSServiceWith(t, tun, g.dial, nil)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x-a")}, true, false,
			"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
		seededAt := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		if _, err := st.Mutate(ctx, func(state *contract.State) error {
			state.Health = []contract.ExitHealth{{
				Exit: "x-a", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 50,
				LastSuccessAt: seededAt, LastEgressSuccessAt: seededAt,
			}}
			state.Records[0].Status = contract.RecordHealthy
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		svc := newService(t, ctx, tun, g.dial, st, paths)
		mustDNSOn(t, svc, ctx)
		pv := svc.Snapshot().State.PolicyVersion
		done := startQuery(t, g, svc.dnsTarget(), 0x9203, "usage-nochange.test.")
		before := svc.Snapshot().State.Health[0]
		svc.recordUsage("x-a", 80*time.Millisecond)
		deadline := time.Now().Add(2 * time.Second)
		for {
			snap := svc.Snapshot()
			if len(snap.State.Health) > 0 && snap.State.Health[0].Samples > before.Samples {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("usage sample was not published")
			}
			time.Sleep(5 * time.Millisecond)
		}
		// The sample changed only EWMA/counters/timestamps; the selected exit
		// and usable-exit set are unchanged, so the in-flight query must stay
		// alive and still reach the DoH fixture.
		time.Sleep(50 * time.Millisecond)
		select {
		case <-g.canceled:
			t.Fatal("usage sample canceled an in-flight DNS query without a selection change")
		case resp := <-done:
			t.Fatalf("usage sample ended in-flight DNS early: RCODE=%v", resp.RCode)
		default:
		}
		close(g.release)
		var resp dnsmessage.Message
		select {
		case resp = <-done:
		case <-time.After(cancelBound):
			t.Fatal("in-flight DNS did not complete after an unchanged usage sample")
		}
		if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
			t.Fatalf("query after usage sample = %+v, want success", resp)
		}
		select {
		case <-g.canceled:
			t.Fatal("usage sample canceled the DNS dial context")
		default:
		}
		if got := len(fixture.requests()); got != 1 {
			t.Fatalf("DoH fixture requests after unchanged usage sample = %d, want 1", got)
		}
		if svc.Snapshot().State.PolicyVersion != pv {
			t.Fatal("usage sample bumped PolicyVersion")
		}
	})
}

func slicesMissing(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return false
		}
	}
	return true
}

func TestTunOperationsMirrorAuthoritativeDNSStatus(t *testing.T) {
	ctx := context.Background()
	seed := func(t *testing.T, tun *dnsTun) *Service {
		t.Helper()
		st, paths := newServiceStore(t)
		seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, true, "", contract.ModeProxyAll)
		svc, err := NewService(ctx, Options{
			Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
			Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
			TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
			TunLinkPresent: func() bool { return false },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
		return svc
	}
	newPoolStatusTun := func() *dnsTun {
		tun := newDNSTun(contract.TunOn)
		tun.mu.Lock()
		tun.status.DNS = contract.TunDNSPool
		tun.mu.Unlock()
		return tun
	}
	t.Run("enable-error-return", func(t *testing.T) {
		tun := newPoolStatusTun()
		svc := seed(t, tun)
		status, _ := svc.tunEnable(ctx)
		if status.DNS != contract.TunDNSUnavailable {
			t.Fatalf("tunEnable returned tun.dns=%q with missing resolver, want unavailable", status.DNS)
		}
		if status.DNS == contract.TunDNSPool {
			t.Fatal("tunEnable returned raw pool mirror for unavailable DNS")
		}
	})
	t.Run("disable-error-return", func(t *testing.T) {
		tun := newPoolStatusTun()
		tun.mu.Lock()
		tun.disableErr = &contract.TunError{Kind: contract.Internal, Reason: contract.TunReasonServiceUnavailable}
		tun.mu.Unlock()
		svc := seed(t, tun)
		status, err := svc.tunDisable(ctx)
		if err == nil {
			t.Fatal("tunDisable reported success despite a failed disable")
		}
		if status.DNS != contract.TunDNSUnavailable {
			t.Fatalf("tunDisable error return tun.dns=%q, want unavailable", status.DNS)
		}
	})
}
