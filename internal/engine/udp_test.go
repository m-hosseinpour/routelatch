package engine

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// These tests own the destination-free UDP capability cache, the static
// protocol/transport gap matrix and the engine-owned counters. Real datagram
// transport is exercised against a separate external Xray process in the
// engine_test package.

func udpTestEngine(protocol contract.Protocol, transport contract.Transport, flow string) (*Engine, contract.ExitID) {
	id := contract.ExitID("x-udp")
	spec := &exitSpec{
		record: contract.Record{
			ID:        contract.RecordID(id),
			Protocol:  protocol,
			Transport: transport,
			Flow:      flow,
			Server:    "127.0.0.1",
			Port:      443,
			Status:    contract.RecordUnknown,
		},
		exit:     Exit{ID: id, Tag: "rl-x-udp"},
		sidecar:  protocol.RequiresSidecar(),
		external: protocol != contract.ProtocolSOCKS5 && !protocol.RequiresSidecar(),
	}
	e := &Engine{
		exits:   map[contract.ExitID]*exitSpec{id: spec},
		conns:   make(map[io.Closer]struct{}),
		version: 1,
	}
	return e, id
}

func domainTarget(host string, port uint16) contract.Destination {
	return contract.Destination{Kind: contract.DestDomain, Host: host, Port: port}
}

func udpFlowRequest(exit contract.ExitID, target contract.Destination, version contract.PolicyVersion) UDPFlowRequest {
	return UDPFlowRequest{Exit: exit, Target: contract.DialTarget{Destination: target}, PolicyVersion: version}
}

func asUDPError(t *testing.T, err error) *UDPFlowError {
	t.Helper()
	var flowErr *UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not a *UDPFlowError", err)
	}
	return flowErr
}

// ---- capability cache ----

func TestUDPCapabilityCacheTTLSizeAndIsolation(t *testing.T) {
	cache := newUDPCapabilityCache()
	now := time.Unix(5000, 0)
	cache.now = func() time.Time { return now }

	if cache.incapable("a", 443) {
		t.Fatalf("empty cache reported incapable")
	}
	cache.markIncapable("a", 443)
	if !cache.incapable("a", 443) {
		t.Fatalf("entry not cached")
	}
	if cache.incapable("a", 80) {
		t.Fatalf("cache key ignored the port")
	}
	if cache.incapable("b", 443) {
		t.Fatalf("cache key ignored the exit")
	}

	now = now.Add(contract.UDPCapabilityCacheTTL - time.Second)
	if !cache.incapable("a", 443) {
		t.Fatalf("entry expired before its TTL")
	}
	now = now.Add(2 * time.Second)
	if cache.incapable("a", 443) {
		t.Fatalf("entry survived its TTL")
	}
	if cache.entryCount() != 0 {
		t.Fatalf("expired entry was not removed: %d", cache.entryCount())
	}

	for i := 0; i < contract.UDPCapabilityCacheEntries+40; i++ {
		now = now.Add(time.Millisecond)
		cache.markIncapable(contract.ExitID("e"+strconv.Itoa(i)), uint16(1000+i))
	}
	if got := cache.entryCount(); got > contract.UDPCapabilityCacheEntries {
		t.Fatalf("cache grew to %d entries, cap is %d", got, contract.UDPCapabilityCacheEntries)
	}
}

func TestUDPCapabilityCachePassiveAggregation(t *testing.T) {
	cache := newUDPCapabilityCache()
	now := time.Unix(6000, 0)
	cache.now = func() time.Time { return now }

	if got := cache.capability("a"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("empty cache = %q, want unknown", got)
	}
	cache.markCapable("a", 443)
	cache.markCapable("a", 8443)
	if got := cache.capability("a"); got != contract.UDPCapabilityCapable {
		t.Fatalf("positive entries = %q, want capable", got)
	}
	if cache.incapable("a", 443) {
		t.Fatalf("a reply marked the exit incapable")
	}
	if got := cache.capability("b"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("per-exit isolation = %q, want unknown", got)
	}

	cache.markIncapable("a", 443)
	if !cache.incapable("a", 443) {
		t.Fatalf("a later reply cleared the live negative entry")
	}
	if got := cache.capability("a"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("mixed evidence = %q, want unknown", got)
	}

	cache.markIncapable("b", 443)
	if got := cache.capability("b"); got != contract.UDPCapabilityIncapable {
		t.Fatalf("negative entries = %q, want incapable", got)
	}

	now = now.Add(contract.UDPCapabilityCacheTTL + time.Second)
	if got := cache.capability("a"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("expired evidence = %q, want unknown", got)
	}
	if cache.entryCount() != 0 {
		t.Fatalf("expired entries were not pruned: %d", cache.entryCount())
	}
}

// ---- capability classification ----

func TestUDPStaticGapMatrix(t *testing.T) {
	cases := []struct {
		name      string
		protocol  contract.Protocol
		transport contract.Transport
		flow      string
		port      uint16
		gap       bool
	}{
		{"vless raw", contract.ProtocolVLESS, contract.TransportRaw, "", 443, false},
		{"vless ws", contract.ProtocolVLESS, contract.TransportWS, "", 8443, false},
		{"vless grpc", contract.ProtocolVLESS, contract.TransportGRPC, "", 8443, false},
		{"vless xhttp", contract.ProtocolVLESS, contract.TransportXHTTP, "", 8443, false},
		{"vless vision xhttp 443", contract.ProtocolVLESS, contract.TransportXHTTP, "xtls-rprx-vision", 443, true},
		{"vless vision xhttp 8443", contract.ProtocolVLESS, contract.TransportXHTTP, "xtls-rprx-vision", 8443, true},
		{"vless vision udp443 xhttp 443", contract.ProtocolVLESS, contract.TransportXHTTP, "xtls-rprx-vision-udp443", 443, true},
		{"vless vision udp443 xhttp 8443", contract.ProtocolVLESS, contract.TransportXHTTP, "xtls-rprx-vision-udp443", 8443, true},
		{"vless vision 443", contract.ProtocolVLESS, contract.TransportTLS, "xtls-rprx-vision", 443, true},
		{"vless vision 8443", contract.ProtocolVLESS, contract.TransportTLS, "xtls-rprx-vision", 8443, false},
		{"vless vision udp443", contract.ProtocolVLESS, contract.TransportTLS, "xtls-rprx-vision-udp443", 443, false},
		{"vless vision udp443 8443", contract.ProtocolVLESS, contract.TransportTLS, "xtls-rprx-vision-udp443", 8443, false},
		{"trojan tls", contract.ProtocolTrojan, contract.TransportTLS, "", 443, false},
		{"trojan xhttp", contract.ProtocolTrojan, contract.TransportXHTTP, "", 8443, false},
		{"socks5", contract.ProtocolSOCKS5, contract.TransportRaw, "", 443, false},
		{"hysteria2", contract.ProtocolHysteria2, contract.TransportRaw, "", 443, false},
		{"shadowsocks", contract.ProtocolShadowsocks, contract.TransportRaw, "", 443, false},
		{"vmess", contract.ProtocolVMess, contract.TransportRaw, "", 443, false},
		{"http", contract.ProtocolHTTP, contract.TransportRaw, "", 443, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := &exitSpec{record: contract.Record{Protocol: tc.protocol, Transport: tc.transport, Flow: tc.flow}}
			reason := udpStaticGap(spec, tc.port)
			if (reason != "") != tc.gap {
				t.Fatalf("udpStaticGap = %q, want gap=%v", reason, tc.gap)
			}
			if strings.Contains(reason, "127.0.0.1") {
				t.Fatalf("reason carries an address: %q", reason)
			}
		})
	}
}

func TestUDPVisionUDP443UsesExternalPathWithoutStaticGap(t *testing.T) {
	e, id := udpTestEngine(contract.ProtocolVLESS, contract.TransportTLS, "xtls-rprx-vision-udp443")
	_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(id, domainTarget("canary-udp-443.example", 443), 1))
	flowErr := asUDPError(t, err)
	if flowErr.Failure.Kind != contract.Unsupported {
		t.Fatalf("kind = %q, want unsupported", flowErr.Failure.Kind)
	}
	if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
		t.Fatalf("counter/capability = %q/%v, want transient blocked_capability", flowErr.Counter, flowErr.Capability)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
}

func TestUDPVisionXHTTPIsCapabilityGap(t *testing.T) {
	for _, flow := range []string{"xtls-rprx-vision", "xtls-rprx-vision-udp443"} {
		t.Run(flow, func(t *testing.T) {
			e, id := udpTestEngine(contract.ProtocolVLESS, contract.TransportXHTTP, flow)
			for _, port := range []uint16{443, 8443} {
				target := domainTarget("canary-vision-xhttp.example", port)
				_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(id, target, 1))
				flowErr := asUDPError(t, err)
				if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
					t.Fatalf("port %d: capability=%v counter=%q", port, flowErr.Capability, flowErr.Counter)
				}
				if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
					t.Fatalf("port %d: kind/path = %q/%q", port, flowErr.Failure.Kind, flowErr.Failure.Path)
				}
				if strings.Contains(strings.ToLower(err.Error()), "canary") {
					t.Fatalf("port %d: error leaked the destination: %q", port, err.Error())
				}
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
				t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
			}
		})
	}
}

func TestUDPHysteria2WithoutSidecarIsBlockedCapability(t *testing.T) {
	e, id := udpTestEngine(contract.ProtocolHysteria2, contract.TransportRaw, "")
	target := domainTarget("canary-hy2.example", 443)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := e.OpenUDPFlow(ctx, udpFlowRequest(id, target, 1))
	flowErr := asUDPError(t, err)
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
		t.Fatalf("refusal = %+v, want a transient blocked_capability without a cache claim", flowErr)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
	}
	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("a missing sidecar created a capability entry")
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
}

func TestUDPExternalWithoutRuntimeIsTransientCapability(t *testing.T) {
	e, id := udpTestEngine(contract.ProtocolVLESS, contract.TransportTLS, "")
	target := domainTarget("canary-ext.example", 8443)
	_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(id, target, 1))
	flowErr := asUDPError(t, err)
	if flowErr.Failure.Kind != contract.Unsupported {
		t.Fatalf("kind = %q, want unsupported", flowErr.Failure.Kind)
	}
	if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
		t.Fatalf("counter/capability = %q/%v, want transient blocked_capability", flowErr.Counter, flowErr.Capability)
	}
	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("a missing external runtime created a capability entry")
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
}

// ---- counters and display ----

func TestUDPCountersSet(t *testing.T) {
	e := &Engine{}
	counters := e.UDPCounters()
	if counters != e.UDPCounters() {
		t.Fatalf("counter accessor returned two different sets")
	}
	snapshot := counters.Snapshot()
	for _, id := range contract.EngineUDPCounters() {
		if _, ok := snapshot[id]; !ok {
			t.Fatalf("snapshot is missing %q", id)
		}
	}
	counters.Add(contract.UDPCounterBlockedPool, 3)
	counters.Add(contract.UDPCounterPolicyFallbacks, 1)
	counters.Add(contract.UDPCounterBlockedEngineDown, 5) // TUN-owned, ignored
	counters.Add("unknown", 5)
	counters.Add(contract.UDPCounterBlockedPool, 0)

	snapshot = counters.Snapshot()
	if snapshot[contract.UDPCounterBlockedPool] != 3 || snapshot[contract.UDPCounterPolicyFallbacks] != 1 {
		t.Fatalf("snapshot = %v", snapshot)
	}
	if _, ok := snapshot[contract.UDPCounterBlockedEngineDown]; ok {
		t.Fatalf("snapshot contains a TUN-owned counter")
	}

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				counters.Add(contract.UDPCounterBlockedFrag, 1)
			}
		}()
	}
	wg.Wait()
	if got := counters.Snapshot()[contract.UDPCounterBlockedFrag]; got != 5000 {
		t.Fatalf("concurrent blocked_frag = %d, want 5000", got)
	}
}

// TestUDPCapabilityDisplay pins the destination-free tri-state: no evidence is
// unknown, an unconditional static gap is incapable, and passive cache evidence
// decides capable/incapable/unknown without dialing.
func TestUDPCapabilityDisplay(t *testing.T) {
	e, exit := udpTestEngine(contract.ProtocolVLESS, contract.TransportRaw, "")
	if got := e.UDPCapability(exit); got != contract.UDPCapabilityUnknown {
		t.Fatalf("no evidence = %q, want unknown", got)
	}
	if got := e.UDPCapability("x-missing"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("unknown exit = %q, want unknown", got)
	}
	e.udpCapabilityCache().markCapable(exit, 443)
	if got := e.UDPCapability(exit); got != contract.UDPCapabilityCapable {
		t.Fatalf("reply evidence = %q, want capable", got)
	}
	e.udpCapabilityCache().markIncapable(exit, 443)
	if got := e.UDPCapability(exit); got != contract.UDPCapabilityUnknown {
		t.Fatalf("mixed evidence = %q, want unknown", got)
	}

	httpEngine, httpExit := udpTestEngine(contract.ProtocolHTTP, contract.TransportRaw, "")
	if got := httpEngine.UDPCapability(httpExit); got != contract.UDPCapabilityIncapable {
		t.Fatalf("HTTP static gap = %q, want incapable", got)
	}
}
