package control

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
	"routelatch/internal/egress"
)

func TestDNSHostnameResolverDialDestinationAndTLSIdentity(t *testing.T) {
	fixture := startControlDoHFixtureWithCert(t,
		controlTestLeafCertFor(t, nil, []string{"resolver.example"}),
		controlAnswerA([4]byte{192, 0, 2, 201}))
	tun := newDNSTun(contract.TunOn)
	var mu sync.Mutex
	var targets []string
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		mu.Lock()
		targets = append(targets, target)
		mu.Unlock()
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	const resolver = "https://resolver.example:8443/dns%2F"
	_, st, paths, ctx := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false, resolver, contract.ModeProxyAll)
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
	pv := svc.Snapshot().State.PolicyVersion
	data := mustDNSOn(t, svc, ctx)
	if data.DNS.Desired != contract.DNSModePool || data.DNS.Actual != contract.DNSActualPool ||
		data.DNS.State != contract.DNSStateApplied || data.DNS.Resolver != contract.DNSResolverConfigured {
		t.Fatalf("hostname resolver status = %+v", data.DNS)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("hostname resolver DNS on bumped PolicyVersion")
	}
	call, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, call.DNS.Target, 0x3101, "hostname-resolver.test.")
	if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
		t.Fatalf("hostname resolver query = %+v", resp)
	}
	mu.Lock()
	gotTargets := append([]string(nil), targets...)
	mu.Unlock()
	if len(gotTargets) != 1 || gotTargets[0] != "resolver.example:8443" {
		t.Fatalf("DNS dial targets = %v, want resolver.example:8443", gotTargets)
	}
	reqs := fixture.requests()
	if len(reqs) != 1 || reqs[0].Path != "/dns%2F" || reqs[0].Host != "resolver.example:8443" {
		t.Fatalf("DoH fixture requests = %+v, want canonical path and hostname authority", reqs)
	}
	names := fixture.tlsServerNames()
	if len(names) == 0 || names[len(names)-1] != "resolver.example" {
		t.Fatalf("TLS SNI names = %v, want resolver.example", names)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	statusRaw, _ := json.Marshal(status)
	if strings.Contains(string(statusRaw), "resolver.example") || strings.Contains(string(statusRaw), "dns%2F") {
		t.Fatalf("status leaked resolver identity: %s", statusRaw)
	}
	cfg, err := svc.configGet()
	if err != nil || cfg.Values.DNSResolver != resolver {
		t.Fatalf("config get = %+v err=%v", cfg, err)
	}
}

type dnsDestinationPool struct {
	mu   sync.Mutex
	reqs []contract.PoolDialRequest
	conn net.Conn
}

func (p *dnsDestinationPool) DialPool(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return contract.PoolDialResult{}, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "test"}
}

func (p *dnsDestinationPool) DialDNS(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	conn := p.conn
	p.mu.Unlock()
	if conn == nil {
		return contract.PoolDialResult{}, &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.dial"}
	}
	p.mu.Lock()
	p.conn = nil
	p.mu.Unlock()
	return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
}

func (p *dnsDestinationPool) lastRequest() (contract.PoolDialRequest, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		return contract.PoolDialRequest{}, 0
	}
	return p.reqs[len(p.reqs)-1], len(p.reqs)
}

func TestDNSPoolDialDNSBuildsDomainAndIPDestinations(t *testing.T) {
	tun := newDNSTun(contract.TunOff)
	svc, _, _, ctx := newDNSServiceWith(t, tun, nil, nil)
	client, server := net.Pipe()
	_ = server.Close()
	fake := &dnsDestinationPool{conn: client}
	svc.pool = fake
	conn, err := svc.poolDialDNS(ctx, "resolver.example:8443")
	if err != nil {
		t.Fatalf("poolDialDNS hostname: %v", err)
	}
	_ = conn.Close()
	req, count := fake.lastRequest()
	if count != 1 || req.Destination.Kind != contract.DestDomain || req.Destination.Host != "resolver.example" ||
		req.Destination.Port != 8443 || req.PolicyVersion != svc.Snapshot().State.PolicyVersion {
		t.Fatalf("hostname DNS dial request = %+v (count %d)", req, count)
	}
	client2, server2 := net.Pipe()
	_ = server2.Close()
	fake.mu.Lock()
	fake.conn = client2
	fake.mu.Unlock()
	conn, err = svc.poolDialDNS(ctx, controlTestResolverIP+":443")
	if err != nil {
		t.Fatalf("poolDialDNS IP: %v", err)
	}
	_ = conn.Close()
	req, count = fake.lastRequest()
	if count != 2 || req.Destination.Kind != contract.DestIP || req.Destination.Addr.String() != controlTestResolverIP ||
		req.Destination.Port != 443 {
		t.Fatalf("IP DNS dial request = %+v (count %d)", req, count)
	}
	for _, bad := range []string{"localhost:443", "Resolver.Example:443", "203.0.113.10:0", "resolver.example:notaport"} {
		if _, err := svc.poolDialDNS(ctx, bad); err == nil {
			t.Fatalf("poolDialDNS accepted %q", bad)
		}
	}
	if _, count := fake.lastRequest(); count != 2 {
		t.Fatalf("invalid DNS destinations dialed %d times", count-2)
	}
}

func TestDNSServerNameOverrideApplySwapAndTransitions(t *testing.T) {
	fixture := startControlDoHFixtureWithCert(t,
		controlTestLeafCertFor(t, []string{controlTestResolverIP, "198.51.100.20"}, []string{"doh.example"}),
		controlAnswerA([4]byte{192, 0, 2, 202}))
	tun := newDNSTun(contract.TunOn)
	var mu sync.Mutex
	var targets []string
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		mu.Lock()
		targets = append(targets, target)
		mu.Unlock()
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	const resolver = "https://" + controlTestResolverIP + "/dns-query"
	_, st, paths, ctx := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false, resolver, contract.ModeProxyAll)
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

	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	oldTarget := call.DNS.Target
	query := func(id uint16, name string) {
		t.Helper()
		call, _ := tun.lastConfigure()
		resp := controlQueryUDP(t, call.DNS.Target, id, name)
		if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
			t.Fatalf("DNS query %s = %+v", name, resp)
		}
	}
	query(0x3102, "before-override.test.")
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != controlTestResolverIP {
		t.Fatalf("initial Host = %q, want IP authority", reqs[len(reqs)-1].Host)
	}
	pv := svc.Snapshot().State.PolicyVersion
	var hookSawApplying bool
	var swapResp dnsmessage.Message
	var swapErr error
	svc.dnsSwapHook = func() {
		applying, _, hasFwd, _ := svc.dnsRuntimeSnapshot()
		hookSawApplying = applying && hasFwd
		swapResp, swapErr = controlQueryUDPMaybe(oldTarget, 0x3103, "during-swap.test.")
	}
	setData, err := svc.configSet(ctx, "dns.resolver_server_name", "DoH.Example")
	if err != nil {
		t.Fatalf("config set dns.resolver_server_name: %v", err)
	}
	if !hookSawApplying {
		t.Fatal("server-name swap hook did not observe applying with old forwarder alive")
	}
	if swapErr != nil || swapResp.RCode != dnsmessage.RCodeServerFailure {
		t.Fatalf("query during server-name swap = %+v err %v, want SERVFAIL", swapResp, swapErr)
	}
	if setData.Values.DNSResolverServerName != "doh.example" {
		t.Fatalf("stored server name = %q, want canonical doh.example", setData.Values.DNSResolverServerName)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("server-name change bumped PolicyVersion")
	}
	call, _ = tun.lastConfigure()
	if call.DNS == nil || call.DNS.Target == oldTarget {
		t.Fatalf("server-name swap configure = %+v, want new pool target", call.DNS)
	}
	query(0x3104, "after-override.test.")
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != "doh.example" {
		t.Fatalf("override Host = %q, want doh.example", reqs[len(reqs)-1].Host)
	}
	if names := fixture.tlsServerNames(); len(names) == 0 || names[len(names)-1] != "doh.example" {
		t.Fatalf("override SNI names = %v, want doh.example", names)
	}
	mu.Lock()
	gotTargets := append([]string(nil), targets...)
	mu.Unlock()
	for _, target := range gotTargets {
		if target != controlTestResolverIP+":443" {
			t.Fatalf("override dial target = %q, want resolver IP:443", target)
		}
	}
	status, _ := svc.status(ctx)
	statusRaw, _ := json.Marshal(status)
	if strings.Contains(string(statusRaw), "doh.example") || strings.Contains(string(statusRaw), controlTestResolverIP) {
		t.Fatalf("status leaked resolver pair: %s", statusRaw)
	}

	// Idempotent set does not reconfigure or bump PolicyVersion.
	configures := tun.configureCount()
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", "doh.example"); err != nil {
		t.Fatalf("idempotent server name set: %v", err)
	}
	if tun.configureCount() != configures || svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("idempotent server-name set reconfigured or bumped PolicyVersion")
	}

	// Moving to another IP-literal resolver preserves the valid override and
	// dials the new IP through the pool.
	nextIP := "https://198.51.100.20/next-path"
	data, err := svc.configSet(ctx, "dns.resolver", nextIP)
	if err != nil {
		t.Fatalf("config set new IP resolver: %v", err)
	}
	if data.Values.DNSResolver != nextIP || data.Values.DNSResolverServerName != "doh.example" {
		t.Fatalf("IP resolver change values = %+v", data.Values)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("IP resolver change bumped PolicyVersion")
	}
	query(0x3105, "new-ip.test.")
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != "doh.example" {
		t.Fatalf("new IP Host = %q, want preserved override", reqs[len(reqs)-1].Host)
	}
	mu.Lock()
	lastTarget := targets[len(targets)-1]
	mu.Unlock()
	if lastTarget != "198.51.100.20:443" {
		t.Fatalf("new IP dial target = %q", lastTarget)
	}

	// Hostname resolver with a stored override is rejected without changing
	// anything or echoing either value.
	configures = tun.configureCount()
	if _, err := svc.configSet(ctx, "dns.resolver", "https://resolver.example/dns-query"); err == nil {
		t.Fatal("hostname resolver accepted while override stored")
	} else if strings.Contains(err.Error(), "resolver.example") || strings.Contains(err.Error(), "doh.example") {
		t.Fatalf("rejected resolver change echoed values: %v", err)
	}
	if tun.configureCount() != configures || svc.Snapshot().Config.DNSResolver != nextIP ||
		svc.Snapshot().Config.DNSResolverServerName != "doh.example" {
		t.Fatal("rejected resolver change altered configuration")
	}

	// Clearing the override applies the no-override IP behavior and is
	// idempotent.
	clearData, err := svc.configSet(ctx, "dns.resolver_server_name", "")
	if err != nil {
		t.Fatalf("clear server name: %v", err)
	}
	if clearData.Values.DNSResolverServerName != "" {
		t.Fatalf("cleared server name = %q", clearData.Values.DNSResolverServerName)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("clearing server name bumped PolicyVersion")
	}
	query(0x3106, "cleared.test.")
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != "198.51.100.20" {
		t.Fatalf("cleared Host = %q, want IP authority", reqs[len(reqs)-1].Host)
	}
	configures = tun.configureCount()
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", ""); err != nil {
		t.Fatalf("idempotent clear: %v", err)
	}
	if tun.configureCount() != configures || svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("idempotent clear reconfigured or bumped PolicyVersion")
	}

	// With no stored override, a hostname resolver is accepted, canonicalized
	// and uses its own hostname for TLS/authority.
	hostnameData, err := svc.configSet(ctx, "dns.resolver", "https://DoH.Example/a/../dns%2f")
	if err != nil {
		t.Fatalf("config set hostname resolver: %v", err)
	}
	if hostnameData.Values.DNSResolver != "https://doh.example/dns%2F" ||
		hostnameData.Values.DNSResolverServerName != "" {
		t.Fatalf("hostname resolver values = %+v", hostnameData.Values)
	}
	query(0x3107, "hostname-after-clear.test.")
	reqs := fixture.requests()
	if reqs[len(reqs)-1].Host != "doh.example" || reqs[len(reqs)-1].Path != "/dns%2F" {
		t.Fatalf("hostname resolver request = %+v", reqs[len(reqs)-1])
	}
	if names := fixture.tlsServerNames(); names[len(names)-1] != "doh.example" {
		t.Fatalf("hostname resolver SNI names = %v", names)
	}
	// An override with a hostname resolver is rejected without echoing it.
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", "override.example"); err == nil {
		t.Fatal("server name accepted with hostname resolver")
	} else if strings.Contains(err.Error(), "override.example") {
		t.Fatalf("server-name error echoed value: %v", err)
	}
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", ""); err != nil {
		t.Fatalf("clear with hostname resolver: %v", err)
	}
	// Returning to an IP-literal resolver leaves the override absent.
	backData, err := svc.configSet(ctx, "dns.resolver", resolver)
	if err != nil {
		t.Fatalf("return to IP resolver: %v", err)
	}
	if backData.Values.DNSResolverServerName != "" {
		t.Fatalf("return to IP resolver kept override: %q", backData.Values.DNSResolverServerName)
	}
	query(0x3108, "back-to-ip.test.")
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != controlTestResolverIP {
		t.Fatalf("back-to-IP Host = %q", reqs[len(reqs)-1].Host)
	}
	if svc.Snapshot().State.PolicyVersion != pv {
		t.Fatal("DNS-only transitions bumped PolicyVersion")
	}
}

func TestDNSServerNameValidationAndPersistedInvalidPair(t *testing.T) {
	ctx := context.Background()
	tun := newDNSTun(contract.TunOff)
	svc, st, paths, _ := newDNSServiceWith(t, tun, nil, nil)
	// Missing resolver: non-empty override is rejected without echo; clearing
	// is always accepted and idempotent.
	for _, value := range []string{"doh.example", "Bad_Name.example", "203.0.113.10"} {
		if _, err := svc.configSet(ctx, "dns.resolver_server_name", value); err == nil {
			t.Fatalf("server name %q accepted without a resolver", value)
		} else if strings.Contains(err.Error(), value) {
			t.Fatalf("server-name error echoed %q: %v", value, err)
		}
	}
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", ""); err != nil {
		t.Fatalf("clear without resolver: %v", err)
	}
	if _, err := svc.configSet(ctx, "dns.resolver", "https://"+controlTestResolverIP+"/dns-query"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"203.0.113.10", "[2001:db8::1]", "bad_name.example", "localhost", "doh.example.", "doh..example"} {
		if _, err := svc.configSet(ctx, "dns.resolver_server_name", value); err == nil {
			t.Fatalf("invalid server name %q accepted", value)
		} else if strings.Contains(err.Error(), value) {
			t.Fatalf("invalid server-name error echoed %q: %v", value, err)
		}
	}
	set, err := svc.configSet(ctx, "dns.resolver_server_name", "DoH.Example")
	if err != nil || set.Values.DNSResolverServerName != "doh.example" {
		t.Fatalf("valid server name = %+v err=%v", set.Values, err)
	}
	// A persisted invalid override rejects resolver changes until cleared;
	// manual edits stay loadable and classifiable as invalid.
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSResolverServerName = "bad_name.example"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc2, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun,
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
		TunLinkPresent: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc2.Close(ctx); svc2.stopDNSRuntimeLocked() })
	svc = svc2
	if _, err := svc.configSet(ctx, "dns.resolver", "https://198.51.100.20/dns-query"); err == nil {
		t.Fatal("resolver change accepted with persisted invalid override")
	} else if strings.Contains(err.Error(), "bad_name.example") {
		t.Fatalf("resolver error echoed persisted invalid override: %v", err)
	}
	if got := contract.DNSResolverStateForPair(svc.Snapshot().Config.DNSResolver, svc.Snapshot().Config.DNSResolverServerName); got != contract.DNSResolverInvalid {
		t.Fatalf("persisted invalid pair enum = %q, want invalid", got)
	}
	clear, err := svc.configSet(ctx, "dns.resolver_server_name", "")
	if err != nil || clear.Values.DNSResolverServerName != "" {
		t.Fatalf("clear persisted invalid override = %+v err=%v", clear.Values, err)
	}
	if _, err := svc.configSet(ctx, "dns.resolver", "https://198.51.100.20/dns-query"); err != nil {
		t.Fatalf("resolver change after clearing invalid override: %v", err)
	}
}

func TestDNSRedirectInvalidWarningMappingAndD21(t *testing.T) {
	canary := "rl-redirect-location-canary.example"
	raw := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Location", "https://"+canary+"/one")
		w.Header().Add("Location", "https://"+canary+"/two")
		w.WriteHeader(http.StatusFound)
	})
	fixture := startControlDoHTLSFixture(t, controlTestLeafCert(t, controlTestResolverIP), raw)
	tun := newDNSTun(contract.TunOn)
	var logBuf bytes.Buffer
	_, st, paths, ctx := newDNSServiceWith(t, tun, controlDialTo(fixture.addr), &logBuf)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: &logBuf, Tun: tun, DNSDial: controlDialTo(fixture.addr),
		Bypass: egress.NewController(), PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck: func() error { return nil }, TunTargetLive: func(string) bool { return false },
		TunLinkPresent: func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(ctx); svc.stopDNSRuntimeLocked() })
	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, call.DNS.Target, 0x3109, "redirect-invalid.test.")
	if resp.RCode != dnsmessage.RCodeServerFailure {
		t.Fatalf("invalid redirect RCODE = %v, want SERVFAIL", resp.RCode)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.DNS.Actual != contract.DNSActualUnavailable || status.DNS.State != contract.DNSStateError ||
		status.DNS.Resolver != contract.DNSResolverConfigured ||
		status.DNS.LastError != contract.DNSReason(contract.DNSWarningResolverRedirectInvalid) {
		t.Fatalf("redirect-invalid status = %+v", status.DNS)
	}
	if !slicesContains(status.Warnings, string(contract.DNSWarningResolverRedirectInvalid)) {
		t.Fatalf("redirect-invalid warnings = %v", status.Warnings)
	}
	if slicesContains(status.Warnings, string(contract.DNSWarningPoolUnavailable)) {
		t.Fatalf("redirect-invalid warning downgraded to pool unavailable: %v", status.Warnings)
	}
	dnsStatus, err := svc.dnsStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slicesContains(dnsStatus.Warnings, string(contract.DNSWarningResolverRedirectInvalid)) ||
		slicesContains(dnsStatus.Warnings, string(contract.DNSWarningPoolUnavailable)) {
		t.Fatalf("dns status warnings = %v", dnsStatus.Warnings)
	}
	doctor, err := svc.doctor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, check := range doctor.Checks {
		if check.Name == "dns" {
			found = true
			if check.Status != "warn" || !strings.Contains(check.Detail, string(contract.DNSWarningResolverRedirectInvalid)) {
				t.Fatalf("doctor redirect check = %+v", check)
			}
		}
	}
	if !found {
		t.Fatal("doctor missing dns check for redirect warning")
	}
	for name, rawValue := range map[string][]byte{
		"status":     mustJSON(t, status),
		"dns_status": mustJSON(t, dnsStatus),
		"doctor":     mustJSON(t, doctor),
		"log":        logBuf.Bytes(),
	} {
		if strings.Contains(string(rawValue), canary) {
			t.Fatalf("%s leaked redirect Location canary: %s", name, rawValue)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDNSServerNameChangeCancelsInflightQuery(t *testing.T) {
	fixture := startControlDoHFixtureWithCert(t,
		controlTestLeafCertFor(t, []string{controlTestResolverIP}, []string{"doh.example"}),
		controlAnswerA([4]byte{192, 0, 2, 203}))
	tun := newDNSTun(contract.TunOn)
	entered := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var first atomic.Bool
	first.Store(true)
	dial := func(ctx context.Context, network, target string) (net.Conn, error) {
		if first.CompareAndSwap(true, false) {
			entered <- struct{}{}
			<-ctx.Done()
			canceled <- struct{}{}
			return nil, ctx.Err()
		}
		return controlDialTo(fixture.addr)(ctx, network, target)
	}
	_, st, paths, ctx := newDNSServiceWith(t, tun, dial, nil)
	seedDNSState(t, st, []contract.Record{dnsTestRecord("x")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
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
	mustDNSOn(t, svc, ctx)
	call, _ := tun.lastConfigure()
	done := make(chan dnsmessage.Message, 1)
	go func() { done <- controlQueryUDP(t, call.DNS.Target, 0x310a, "inflight-server-name.test.") }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("query did not enter injected dial")
	}
	if _, err := svc.configSet(ctx, "dns.resolver_server_name", "doh.example"); err != nil {
		t.Fatalf("server-name change: %v", err)
	}
	select {
	case resp := <-done:
		if resp.RCode != dnsmessage.RCodeServerFailure {
			t.Fatalf("canceled in-flight response RCODE=%v, want SERVFAIL", resp.RCode)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight query did not finish after server-name change")
	}
	select {
	case <-canceled:
	default:
		t.Fatal("in-flight DNS dial context was not canceled by server-name change")
	}
	newCall, _ := tun.lastConfigure()
	resp := controlQueryUDP(t, newCall.DNS.Target, 0x310b, "after-server-name.test.")
	if resp.RCode != dnsmessage.RCodeSuccess || len(resp.Answers) != 1 {
		t.Fatalf("new server-name response = %+v", resp)
	}
	if reqs := fixture.requests(); reqs[len(reqs)-1].Host != "doh.example" {
		t.Fatalf("post-change Host = %q, want doh.example", reqs[len(reqs)-1].Host)
	}
}
