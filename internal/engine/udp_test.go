package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"

	"routelatch/internal/contract"
)

// These tests exercise the UDP flow wrapper through its interfaces with local
// fakes. A real exit is covered end to end in udp_core_test.go; this file owns
// the failure classification, the capability cache, the payload cap and the
// redaction canaries, which need errors a real exit will not produce on demand.

func udpTestEngine(t *testing.T, protocol contract.Protocol, transport contract.Transport, flow string, open udpSessionOpener) (*Engine, contract.ExitID) {
	t.Helper()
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
		exit:    Exit{ID: id, Tag: "rl-x-udp"},
		sidecar: protocol.RequiresSidecar(),
	}
	e := &Engine{
		exits:   map[contract.ExitID]*exitSpec{id: spec},
		conns:   make(map[io.Closer]struct{}),
		warm:    make(map[contract.ExitID]WarmTransport),
		inst:    &core.Instance{},
		version: 1,
		udpOpen: open,
	}
	return e, id
}

func domainTarget(host string, port uint16) contract.Destination {
	return contract.Destination{Kind: contract.DestDomain, Host: host, Port: port}
}

func ip4Destination(host string, port uint16) contract.Destination {
	return contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr(host), Port: port}
}

func ip6Destination(host string, port uint16) contract.Destination {
	return contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr(host), Port: port}
}

func udpFlowRequest(exit contract.ExitID, target contract.Destination, version contract.PolicyVersion) UDPFlowRequest {
	return UDPFlowRequest{Exit: exit, Target: contract.DialTarget{Destination: target}, PolicyVersion: version}
}

// udpFailoverRequest opts one flow into the short recent-failure avoid path.
func udpFailoverRequest(exit contract.ExitID, target contract.Destination, version contract.PolicyVersion) UDPFlowRequest {
	req := udpFlowRequest(exit, target, version)
	req.UDPFailover = true
	return req
}

func asCoreFlow(t *testing.T, flow UDPFlow) *coreUDPFlow {
	t.Helper()
	core, ok := flow.(*coreUDPFlow)
	if !ok {
		t.Fatalf("flow %T is not a core-backed flow", flow)
	}
	return core
}

func asUDPError(t *testing.T, err error) *UDPFlowError {
	t.Helper()
	var flowErr *UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not a *UDPFlowError", err)
	}
	return flowErr
}

// fakeUDPConn is a net.Conn with the pinned core's deadline behaviour (a no-op)
// and programmable failures.
type fakeUDPConn struct {
	mu       sync.Mutex
	writes   [][]byte
	reads    [][]byte
	writeErr error
	readErr  error
	closed   atomic.Bool
	closing  chan struct{}
	closeOne sync.Once
}

func newFakeUDPConn() *fakeUDPConn {
	return &fakeUDPConn{closing: make(chan struct{})}
}

func (c *fakeUDPConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	c.writes = append(c.writes, append([]byte(nil), p...))
	return len(p), nil
}

func (c *fakeUDPConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	if len(c.reads) > 0 {
		data := c.reads[0]
		c.reads = c.reads[1:]
		c.mu.Unlock()
		return copy(p, data), nil
	}
	readErr := c.readErr
	c.mu.Unlock()
	select {
	case <-c.closing:
		return 0, net.ErrClosed
	default:
	}
	if readErr != nil {
		return 0, readErr
	}
	<-c.closing
	return 0, net.ErrClosed
}

func (c *fakeUDPConn) Close() error {
	c.closeOne.Do(func() {
		c.closed.Store(true)
		close(c.closing)
	})
	return nil
}

func (c *fakeUDPConn) LocalAddr() net.Addr              { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *fakeUDPConn) RemoteAddr() net.Addr             { return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)} }
func (c *fakeUDPConn) SetDeadline(time.Time) error      { return nil }
func (c *fakeUDPConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakeUDPConn) SetWriteDeadline(time.Time) error { return nil }

func (c *fakeUDPConn) writeCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.writes)
}

func (c *fakeUDPConn) lastWrite() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.writes) == 0 {
		return nil
	}
	return c.writes[len(c.writes)-1]
}

func fakeSession(conn net.Conn, tracker *errorTracker) *udpSession {
	return &udpSession{conn: conn, tracker: tracker, cancel: func() {}}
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

	// The cache is bounded and evicts the earliest-expiring entry.
	for i := 0; i < contract.UDPCapabilityCacheEntries+40; i++ {
		now = now.Add(time.Millisecond)
		cache.markIncapable(contract.ExitID("e"+strconv.Itoa(i)), uint16(1000+i))
	}
	if got := cache.entryCount(); got > contract.UDPCapabilityCacheEntries {
		t.Fatalf("cache grew to %d entries, cap is %d", got, contract.UDPCapabilityCacheEntries)
	}
}

// TestUDPCapabilityCachePassiveAggregation pins D69: a reply alone is capable, a
// refusal alone is incapable, and mixed/expired evidence is unknown. A positive
// entry never clears a live negative one.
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

// TestUDPVisionUDP443ReachesTheCorePath proves the static classifier does not
// pre-block UDP/443 for the udp443 variant: the core open path is attempted and
// no blocked_capability counter moves. A plain Vision flow on 443 is the
// opposite case and stays a static gap (TestUDPStaticGapMatrix). The destination
// side of a real UDP/443 exchange cannot be expressed by the loopback fixture
// without binding the privileged port 443, so this covers classification and
// the core-open path rather than a runtime datagram claim.
func TestUDPVisionUDP443ReachesTheCorePath(t *testing.T) {
	opened := 0
	e, id := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportTLS,
		"xtls-rprx-vision-udp443",
		func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			opened++
			return nil, errors.New("stop after the open attempt")
		})
	_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(id, domainTarget("canary-udp-443.example", 443), 1))
	if opened != 1 {
		t.Fatalf("the core path was not attempted: opened=%d err=%v", opened, err)
	}
	var flowErr *UDPFlowError
	if errors.As(err, &flowErr) && flowErr.Capability {
		t.Fatalf("the udp443 flow was pre-classified as a capability gap: %v", err)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}
}

// TestUDPVisionXHTTPIsCapabilityGap keeps the R43-3 XHTTP opening scoped to
// flow-empty VLESS/Trojan records. A Vision flow is accepted at import/config
// for TCP, but no R43-3 cell exercised it, so UDP over XHTTP stays a static
// capability gap at every destination port, including the udp443 variant.
func TestUDPVisionXHTTPIsCapabilityGap(t *testing.T) {
	for _, flow := range []string{"xtls-rprx-vision", "xtls-rprx-vision-udp443"} {
		t.Run(flow, func(t *testing.T) {
			opened := 0
			e, id := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportXHTTP, flow,
				func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
					opened++
					return nil, errors.New("the guard should keep the core path closed")
				})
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
			if opened != 0 {
				t.Fatalf("the core path was attempted %d times, want 0", opened)
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
				t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
			}
		})
	}
}

func TestUDPHysteria2WithoutSidecarIsBlockedCapability(t *testing.T) {
	e, id := udpTestEngine(t, contract.ProtocolHysteria2, contract.TransportRaw, "", nil)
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
	// A missing sidecar is not proof that the exit cannot carry UDP, so no
	// capability entry may be created (a restarted sidecar must work again).
	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("a missing sidecar created a capability entry")
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
}

func TestUDPCapabilityRejectionEvidence(t *testing.T) {
	rejections := []error{
		errors.New(`failed to process outbound traffic > XTLS rejected UDP/443 traffic`),
		errors.New("the exit does not support UDP"),
		errors.New("UDP is not supported by this server"),
	}
	for _, err := range rejections {
		if !udpCapabilityRejection(err) {
			t.Fatalf("%v was not classified as an explicit rejection", err)
		}
	}
	ambiguous := []error{
		nil,
		context.DeadlineExceeded,
		io.ErrClosedPipe,
		errors.New("EOF"),
		errors.New("failed to process outbound traffic > connection reset by peer"),
	}
	for _, err := range ambiguous {
		if udpCapabilityRejection(err) {
			t.Fatalf("%v was wrongly classified as a capability rejection", err)
		}
	}
}

// ---- flow behaviour ----

func TestUDPFlowExplicitRejectionCachesCapability(t *testing.T) {
	conn := newFakeUDPConn()
	conn.writeErr = io.ErrClosedPipe
	tracker := &errorTracker{}
	target := domainTarget("canary-reject.example", 443)

	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, tracker), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	// The core submits the refusal just after the stream write fails.
	go func() {
		time.Sleep(2 * time.Millisecond)
		tracker.SubmitError(errors.New("failed to process outbound traffic > XTLS rejected UDP/443 traffic"))
	}()
	err = flow.Send([]byte("datagram"), time.Time{})
	flowErr := asUDPError(t, err)
	if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
		t.Fatalf("send error = %+v, want a cached capability refusal", flowErr)
	}
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if !e.udpCapabilityCache().incapable(exit, 443) {
		t.Fatalf("the definitive refusal did not create a cache entry")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 1 {
		t.Fatalf("blocked_capability = %d, want 1", got)
	}
	if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", flowErr.Error())
	}

	// The next open on the same exit+port is refused from the cache, without
	// dialing again.
	called := atomic.Bool{}
	e.udpOpen = func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		called.Store(true)
		return nil, errors.New("must not be called")
	}
	_, err = e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	flowErr = asUDPError(t, err)
	if called.Load() {
		t.Fatalf("a cached incapable exit was dialed again")
	}
	if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
		t.Fatalf("cached error = %+v", flowErr)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 1 {
		t.Fatalf("blocked_capability = %d, want 1 from the failed Send only", got)
	}
}

func TestUDPSSVMessRefusalClassification(t *testing.T) {
	protocols := []struct {
		name     string
		protocol contract.Protocol
	}{
		{"shadowsocks", contract.ProtocolShadowsocks},
		{"vmess", contract.ProtocolVMess},
	}
	for _, proto := range protocols {
		t.Run(proto.name+"/explicit", func(t *testing.T) {
			conn := newFakeUDPConn()
			conn.writeErr = io.ErrClosedPipe
			tracker := &errorTracker{}
			target := domainTarget("canary-"+proto.name+"-reject.example", 443)
			e, exit := udpTestEngine(t, proto.protocol, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
				return fakeSession(conn, tracker), nil
			})
			flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer flow.Close()

			go func() {
				time.Sleep(2 * time.Millisecond)
				tracker.SubmitError(errors.New("the exit does not support UDP"))
			}()
			err = flow.Send([]byte("datagram"), time.Time{})
			flowErr := asUDPError(t, err)
			if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
				t.Fatalf("send error = %+v, want a cached capability refusal", flowErr)
			}
			if !e.udpCapabilityCache().incapable(exit, 443) {
				t.Fatalf("the definitive refusal did not create a cache entry")
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 1 {
				t.Fatalf("blocked_capability = %d, want 1", got)
			}
			if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
				t.Fatalf("error leaked the destination: %q", flowErr.Error())
			}

			called := atomic.Bool{}
			e.udpOpen = func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
				called.Store(true)
				return nil, errors.New("must not be called")
			}
			_, err = e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
			flowErr = asUDPError(t, err)
			if called.Load() {
				t.Fatalf("a cached incapable exit was dialed again")
			}
			if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
				t.Fatalf("cached error = %+v", flowErr)
			}
		})

		t.Run(proto.name+"/ambiguous", func(t *testing.T) {
			conn := newFakeUDPConn()
			conn.writeErr = io.ErrClosedPipe
			tracker := &errorTracker{}
			target := domainTarget("canary-"+proto.name+"-ambiguous.example", 443)
			e, exit := udpTestEngine(t, proto.protocol, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
				return fakeSession(conn, tracker), nil
			})
			flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer flow.Close()

			err = flow.Send([]byte("datagram"), time.Time{})
			flowErr := asUDPError(t, err)
			if flowErr.Capability || flowErr.Counter != "" {
				t.Fatalf("ambiguous failure = %+v, must not carry a capability/counter", flowErr)
			}
			if flowErr.Failure.Kind != contract.DestinationUnconfirmed {
				t.Fatalf("kind = %q, want destination_unconfirmed", flowErr.Failure.Kind)
			}
			if e.udpCapabilityCache().entryCount() != 0 {
				t.Fatalf("an ambiguous failure created a capability entry")
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
				t.Fatalf("blocked_capability = %d, want 0", got)
			}
			if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
				t.Fatalf("error leaked the destination: %q", flowErr.Error())
			}
		})
	}
}

// TestUDPXHTTPFailureClassification proves removing the XHTTP static gap did not
// widen capability learning: an explicit core refusal is cached, while a timeout
// or ambiguous transport error creates no entry and no capability flag (R43-3).
func TestUDPXHTTPFailureClassification(t *testing.T) {
	t.Run("explicit refusal", func(t *testing.T) {
		conn := newFakeUDPConn()
		conn.writeErr = io.ErrClosedPipe
		tracker := &errorTracker{}
		target := domainTarget("canary-xhttp-refusal.example", 8443)
		e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportXHTTP, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			return fakeSession(conn, tracker), nil
		})
		flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()

		tracker.SubmitError(errors.New("the exit does not support UDP"))
		flowErr := asUDPError(t, flow.Send([]byte("datagram"), time.Time{}))
		if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
			t.Fatalf("send error = %+v, want a cached capability refusal", flowErr)
		}
		if !e.udpCapabilityCache().incapable(exit, 8443) {
			t.Fatalf("the definitive refusal did not create a cache entry")
		}
		if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
			t.Fatalf("error leaked the destination: %q", flowErr.Error())
		}
	})

	t.Run("ambiguous transport error", func(t *testing.T) {
		conn := newFakeUDPConn()
		conn.writeErr = io.ErrClosedPipe
		tracker := &errorTracker{}
		target := domainTarget("canary-xhttp-ambiguous.example", 8443)
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportXHTTP, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			return fakeSession(conn, tracker), nil
		})
		flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()

		flowErr := asUDPError(t, flow.Send([]byte("datagram"), time.Time{}))
		if flowErr.Capability || flowErr.Counter != "" {
			t.Fatalf("ambiguous failure = %+v, must not carry a capability/counter", flowErr)
		}
		if flowErr.Failure.Kind != contract.DestinationUnconfirmed {
			t.Fatalf("kind = %q, want destination_unconfirmed", flowErr.Failure.Kind)
		}
		if e.udpCapabilityCache().entryCount() != 0 {
			t.Fatalf("an ambiguous failure created a capability entry")
		}
		if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
			t.Fatalf("error leaked the destination: %q", flowErr.Error())
		}
	})

	t.Run("deadline expiry", func(t *testing.T) {
		conn := newFakeUDPConn()
		tracker := &errorTracker{}
		target := domainTarget("canary-xhttp-timeout.example", 8443)
		e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportXHTTP, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			return fakeSession(conn, tracker), nil
		})
		flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()

		_, err = flow.Recv(make([]byte, contract.UDPPayloadIPv4), time.Now().Add(20*time.Millisecond))
		flowErr := asUDPError(t, err)
		if flowErr.Capability || flowErr.Counter != "" {
			t.Fatalf("timeout = %+v, must not carry a capability/counter", flowErr)
		}
		if flowErr.Failure.Kind != contract.Timeout {
			t.Fatalf("kind = %q, want timeout", flowErr.Failure.Kind)
		}
		if e.udpCapabilityCache().entryCount() != 0 {
			t.Fatalf("a timeout created a capability entry")
		}
		if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
			t.Fatalf("blocked_capability = %d, want 0", got)
		}
		if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
			t.Fatalf("error leaked the destination: %q", flowErr.Error())
		}
	})
}

func TestUDPFlowAmbiguousFailureDoesNotCache(t *testing.T) {
	conn := newFakeUDPConn()
	conn.writeErr = io.ErrClosedPipe
	tracker := &errorTracker{}
	target := domainTarget("canary-ambiguous.example", 443)
	e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, tracker), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	err = flow.Send([]byte("datagram"), time.Time{})
	flowErr := asUDPError(t, err)
	if flowErr.Capability || flowErr.Counter != "" {
		t.Fatalf("ambiguous failure = %+v, must not carry a capability/counter", flowErr)
	}
	if flowErr.Failure.Kind != contract.DestinationUnconfirmed {
		t.Fatalf("kind = %q, want destination_unconfirmed", flowErr.Failure.Kind)
	}
	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("an ambiguous failure created a capability entry")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}
	if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", flowErr.Error())
	}
}

func TestUDPFlowTrackedTransportFailureIsUnreachable(t *testing.T) {
	conn := newFakeUDPConn()
	conn.writeErr = io.ErrClosedPipe
	tracker := &errorTracker{}
	tracker.SubmitError(errors.New("failed to dial the exit"))
	target := ip4Destination("203.0.113.7", 4444)
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportTLS, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, tracker), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	err = flow.Send([]byte("datagram"), time.Time{})
	flowErr := asUDPError(t, err)
	if flowErr.Failure.Kind != contract.ExitUnreachable || flowErr.Capability {
		t.Fatalf("error = %+v, want exit_unreachable without a capability entry", flowErr)
	}
	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("a transport failure created a capability entry")
	}
}

func TestUDPFlowRecentFailureCoolsDownOnlyWhenOptedIn(t *testing.T) {
	target := domainTarget("canary-cooldown.example", 9000)
	openWith := func(conn net.Conn, tracker *errorTracker) udpSessionOpener {
		return func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			return fakeSession(conn, tracker), nil
		}
	}

	// Default (opt-out): the same exit-attributable failure records nothing.
	offConn := newFakeUDPConn()
	offConn.writeErr = io.ErrClosedPipe
	offTracker := &errorTracker{}
	offTracker.SubmitError(errors.New("failed to dial the exit"))
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportTLS, "", openWith(offConn, offTracker))
	offFlow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open default flow: %v", err)
	}
	flowErr := asUDPError(t, offFlow.Send([]byte("datagram"), time.Time{}))
	if flowErr.Failure.Kind != contract.ExitUnreachable {
		t.Fatalf("default send kind = %q, want exit_unreachable", flowErr.Failure.Kind)
	}
	if e.udpRecentFailureCache().entryCount() != 0 {
		t.Fatalf("the default path recorded an avoid entry")
	}
	_ = offFlow.Close()

	// Opt-in: the same failure records the short hint.
	onConn := newFakeUDPConn()
	onConn.writeErr = io.ErrClosedPipe
	onTracker := &errorTracker{}
	onTracker.SubmitError(errors.New("failed to dial the exit"))
	e.udpOpen = openWith(onConn, onTracker)
	onFlow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open opted-in flow: %v", err)
	}
	flowErr = asUDPError(t, onFlow.Send([]byte("datagram"), time.Time{}))
	if flowErr.Failure.Kind != contract.ExitUnreachable || flowErr.Capability || flowErr.Counter != "" {
		t.Fatalf("opted-in failure = %+v, want plain exit_unreachable", flowErr)
	}
	if !e.udpRecentFailureCache().recent(exit, target.Port) {
		t.Fatalf("an opted-in already-sent failure recorded no short avoid entry")
	}
	_ = onFlow.Close()

	if e.udpCapabilityCache().entryCount() != 0 {
		t.Fatalf("the short avoid created a capability entry")
	}
	if got := e.UDPCapability(exit); got != contract.UDPCapabilityUnknown {
		t.Fatalf("capability display = %q, want unknown for a non-definitive failure", got)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}

	// A new opted-in flow is refused before dialing or sending, and the refusal
	// is retryable by the pre-send failover without claiming incapability.
	called := atomic.Bool{}
	e.udpOpen = func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		called.Store(true)
		return nil, errors.New("must not be called")
	}
	_, err = e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
	flowErr = asUDPError(t, err)
	if called.Load() {
		t.Fatalf("a cooling exit+port was dialed again")
	}
	if !flowErr.Avoid || flowErr.Capability {
		t.Fatalf("avoid error = %+v, want Avoid without Capability", flowErr)
	}
	if flowErr.Counter != "" {
		t.Fatalf("avoid error counter = %q, want none", flowErr.Counter)
	}
	if flowErr.Failure.Kind != contract.Timeout || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("avoid kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	// A different port on the same exit is not affected.
	if e.udpRecentFailureCache().recent(exit, target.Port+1) {
		t.Fatalf("the avoid key ignored the destination port")
	}
	if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
		t.Fatalf("avoid error leaked the destination: %q", flowErr.Error())
	}

	// A default flow ignores the hint and dials.
	e.udpOpen = openWith(newFakeUDPConn(), &errorTracker{})
	defaultFlow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("default flow was refused by an opted-in hint: %v", err)
	}
	_ = defaultFlow.Close()

	// The hint is short and expires on its own.
	e.udpRecentFailureCache().setClock(func() time.Time {
		return time.Now().Add(udpRecentFailureTTL + time.Second)
	})
	if e.udpRecentFailureCache().recent(exit, target.Port) {
		t.Fatalf("avoid entry survived its TTL")
	}
	e.udpOpen = openWith(newFakeUDPConn(), &errorTracker{})
	afterExpiry, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open after expiry: %v", err)
	}
	_ = afterExpiry.Close()
}

func TestUDPFlowAvoidOnlyForExitAttributableFailures(t *testing.T) {
	target := domainTarget("canary-classify.example", 9000)
	openWith := func(conn net.Conn, tracker *errorTracker) udpSessionOpener {
		return func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
			return fakeSession(conn, tracker), nil
		}
	}

	t.Run("ambiguous destination unconfirmed", func(t *testing.T) {
		conn := newFakeUDPConn()
		conn.writeErr = io.ErrClosedPipe
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", openWith(conn, &errorTracker{}))
		flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()
		flowErr := asUDPError(t, flow.Send([]byte("datagram"), time.Time{}))
		if flowErr.Failure.Kind != contract.DestinationUnconfirmed {
			t.Fatalf("send kind = %q, want destination_unconfirmed", flowErr.Failure.Kind)
		}
		if e.udpRecentFailureCache().entryCount() != 0 {
			t.Fatalf("an ambiguous send failure recorded an avoid entry")
		}
	})

	t.Run("read eof", func(t *testing.T) {
		conn := newFakeUDPConn()
		conn.readErr = io.EOF
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", openWith(conn, &errorTracker{}))
		flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()
		if err := flow.Send([]byte("datagram"), time.Time{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		_, err = flow.Recv(make([]byte, contract.UDPPayloadIPv4), time.Time{})
		if !errors.Is(err, io.EOF) {
			t.Fatalf("recv = %v, want EOF", err)
		}
		if e.udpRecentFailureCache().entryCount() != 0 {
			t.Fatalf("a read EOF recorded an avoid entry")
		}
	})

	t.Run("local send deadline", func(t *testing.T) {
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", openWith(newFakeUDPConn(), &errorTracker{}))
		flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()
		flowErr := asUDPError(t, flow.Send([]byte("datagram"), time.Now().Add(-time.Second)))
		if flowErr.Failure.Kind != contract.Timeout {
			t.Fatalf("send kind = %q, want timeout", flowErr.Failure.Kind)
		}
		if e.udpRecentFailureCache().entryCount() != 0 {
			t.Fatalf("a local write deadline recorded an avoid entry")
		}
	})

	t.Run("idle read after a reply", func(t *testing.T) {
		conn := newFakeUDPConn()
		conn.reads = [][]byte{[]byte("reply")}
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", openWith(conn, &errorTracker{}))
		flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()
		if err := flow.Send([]byte("datagram"), time.Time{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		buf := make([]byte, contract.UDPPayloadIPv4)
		if _, err := flow.Recv(buf, time.Time{}); err != nil {
			t.Fatalf("first reply: %v", err)
		}
		flowErr := asUDPError(t, func() error {
			_, err := flow.Recv(buf, time.Now().Add(5*time.Millisecond))
			return err
		}())
		if flowErr.Failure.Kind != contract.Timeout {
			t.Fatalf("idle read kind = %q, want timeout", flowErr.Failure.Kind)
		}
		if e.udpRecentFailureCache().entryCount() != 0 {
			t.Fatalf("the idle close after a reply recorded an avoid entry")
		}
	})

	t.Run("idle read without a reply", func(t *testing.T) {
		e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", openWith(newFakeUDPConn(), &errorTracker{}))
		flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer flow.Close()
		if err := flow.Send([]byte("datagram"), time.Time{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		flowErr := asUDPError(t, func() error {
			_, err := flow.Recv(make([]byte, contract.UDPPayloadIPv4), time.Now().Add(5*time.Millisecond))
			return err
		}())
		if flowErr.Failure.Kind != contract.Timeout {
			t.Fatalf("first-reply timeout kind = %q, want timeout", flowErr.Failure.Kind)
		}
		// The frontend's idle reaper is the only production Recv deadline, so an
		// unanswered destination must not cool the exit down.
		if e.udpRecentFailureCache().entryCount() != 0 {
			t.Fatalf("an idle/no-reply read timeout recorded an avoid entry")
		}
	})
}

func TestUDPRecentFailureClearedByPositiveEvidence(t *testing.T) {
	target := domainTarget("canary-evidence.example", 9000)
	conn := newFakeUDPConn()
	conn.reads = [][]byte{[]byte("reply")}
	e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, &errorTracker{}), nil
	})
	e.udpRecentFailureCache().mark(exit, target.Port)

	// The hint applies to an opted-in flow until positive evidence arrives.
	if _, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1)); !udpAvoidError(err) {
		t.Fatalf("live avoid hint did not refuse the opted-in flow: %v", err)
	}

	// A different flow that receives a reply is positive evidence for the same
	// exit+port and must clear the avoid hint, even without opting in.
	probe, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open probe flow: %v", err)
	}
	if err := probe.Send([]byte("datagram"), time.Time{}); err != nil {
		t.Fatalf("probe send: %v", err)
	}
	if _, err := probe.Recv(make([]byte, contract.UDPPayloadIPv4), time.Time{}); err != nil {
		t.Fatalf("probe reply: %v", err)
	}
	_ = probe.Close()
	if e.udpRecentFailureCache().recent(exit, target.Port) {
		t.Fatalf("positive evidence did not clear the avoid hint")
	}
	allowed, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("opted-in flow after positive evidence: %v", err)
	}
	_ = allowed.Close()
}

// udpAvoidError reports the soft avoid refusal alone.
func udpAvoidError(err error) bool {
	var flowErr *UDPFlowError
	return errors.As(err, &flowErr) && flowErr.Avoid
}

func TestUDPFlowPayloadRefusalDoesNotCoolDown(t *testing.T) {
	conn := newFakeUDPConn()
	target := domainTarget("canary-payload.example", 9000)
	e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, &errorTracker{}), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFailoverRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	flowErr := asUDPError(t, flow.Send(make([]byte, contract.UDPPayloadIPv6+1), time.Time{}))
	if flowErr.Counter != contract.UDPCounterBlockedPayload {
		t.Fatalf("payload refusal = %+v", flowErr)
	}
	if e.udpRecentFailureCache().entryCount() != 0 {
		t.Fatalf("a payload limit recorded an avoid entry")
	}
}

func TestUDPPayloadCapCounting(t *testing.T) {
	cases := []struct {
		name   string
		target contract.Destination
		cap    int
	}{
		{"ipv4", ip4Destination("127.0.0.1", 9999), contract.UDPPayloadIPv4},
		{"ipv6", ip6Destination("::1", 9999), contract.UDPPayloadIPv6},
		{"domain", domainTarget("cap.example", 9999), contract.UDPPayloadIPv6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := newFakeUDPConn()
			e, exit := udpTestEngine(t, contract.ProtocolTrojan, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
				return fakeSession(conn, &errorTracker{}), nil
			})
			flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, tc.target, 1))
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			defer flow.Close()

			if err := flow.Send(make([]byte, tc.cap), time.Time{}); err != nil {
				t.Fatalf("send at the cap: %v", err)
			}
			if got := conn.writeCount(); got != 1 {
				t.Fatalf("writes = %d, want 1", got)
			}
			err = flow.Send(make([]byte, tc.cap+1), time.Time{})
			flowErr := asUDPError(t, err)
			if flowErr.Counter != contract.UDPCounterBlockedPayload || flowErr.Capability {
				t.Fatalf("over-cap error = %+v", flowErr)
			}
			if got := conn.writeCount(); got != 1 {
				t.Fatalf("an over-cap datagram reached the exit (%d writes)", got)
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedPayload]; got != 1 {
				t.Fatalf("blocked_payload = %d, want 1", got)
			}
			if strings.Contains(strings.ToLower(flowErr.Error()), "9999") {
				t.Fatalf("error leaked the destination port: %q", flowErr.Error())
			}
		})
	}
}

func TestUDPFlowDeadlineTearsDown(t *testing.T) {
	// A write that never completes: the deadline must return timeout and close.
	conn := newFakeUDPConn()
	blocked := make(chan struct{})
	var once sync.Once
	slow := &blockingUDPConn{fakeUDPConn: conn, unblock: blocked}
	target := ip4Destination("127.0.0.1", 4444)
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(slow, &errorTracker{}), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	start := time.Now()
	err = flow.Send([]byte("blocked"), time.Now().Add(20*time.Millisecond))
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("write deadline returned after %v", waited)
	}
	flowErr := asUDPError(t, err)
	if flowErr.Failure.Kind != contract.Timeout || flowErr.Counter != "" {
		t.Fatalf("deadline error = %+v", flowErr)
	}
	if !asCoreFlow(t, flow).closed.Load() {
		t.Fatalf("the flow was not torn down after an expired write deadline")
	}
	once.Do(func() { close(blocked) })

	// An expired deadline before the call must not touch the stream at all.
	conn2 := newFakeUDPConn()
	e2, exit2 := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn2, &errorTracker{}), nil
	})
	flow2, err := e2.OpenUDPFlow(context.Background(), udpFlowRequest(exit2, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow2.Close()
	err = flow2.Send([]byte("late"), time.Now().Add(-time.Second))
	if kind := asUDPError(t, err); kind.Failure.Kind != contract.Timeout {
		t.Fatalf("expired deadline kind = %q", kind.Failure.Kind)
	}
	if conn2.writeCount() != 0 {
		t.Fatalf("an expired deadline still wrote to the exit")
	}
	// The flow is still usable after a never-started write.
	if err := flow2.Send([]byte("ok"), time.Time{}); err != nil {
		t.Fatalf("send after an expired-before-start deadline: %v", err)
	}
	if conn2.writeCount() != 1 {
		t.Fatalf("writes = %d, want 1", conn2.writeCount())
	}
}

type blockingUDPConn struct {
	*fakeUDPConn
	unblock chan struct{}
}

func (c *blockingUDPConn) Write(p []byte) (int, error) {
	<-c.unblock
	return 0, net.ErrClosed
}

func (c *blockingUDPConn) Close() error {
	err := c.fakeUDPConn.Close()
	select {
	case <-c.unblock:
	default:
	}
	return err
}

// loopUDPConn is a net.Conn over a real loopback UDP socket. Its SetDeadline is
// a no-op, exactly like the pinned core's conn, so the flow's own deadline
// handling is what the test measures.
type loopUDPConn struct {
	conn *net.UDPConn
	peer *net.UDPAddr
	once sync.Once
}

func (c *loopUDPConn) Write(p []byte) (int, error) { return c.conn.WriteToUDP(p, c.peer) }
func (c *loopUDPConn) Read(p []byte) (int, error) {
	n, _, err := c.conn.ReadFromUDP(p)
	return n, err
}
func (c *loopUDPConn) Close() error {
	var err error
	c.once.Do(func() { err = c.conn.Close() })
	return err
}
func (c *loopUDPConn) LocalAddr() net.Addr              { return c.conn.LocalAddr() }
func (c *loopUDPConn) RemoteAddr() net.Addr             { return c.peer }
func (c *loopUDPConn) SetDeadline(time.Time) error      { return nil }
func (c *loopUDPConn) SetReadDeadline(time.Time) error  { return nil }
func (c *loopUDPConn) SetWriteDeadline(time.Time) error { return nil }

func startUDPEcho(t *testing.T) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("udp echo: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr)
}

func TestUDPFlowLoopbackEcho(t *testing.T) {
	echo := startUDPEcho(t)
	local, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("local socket: %v", err)
	}
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(&loopUDPConn{conn: local, peer: echo}, &errorTracker{}), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(exit, ip4Destination("127.0.0.1", uint16(echo.Port)), 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer flow.Close()

	for _, size := range []int{1, 1200, contract.UDPPayloadIPv4} {
		payload := make([]byte, size)
		for i := range payload {
			payload[i] = byte(i)
		}
		if err := flow.Send(payload, time.Now().Add(2*time.Second)); err != nil {
			t.Fatalf("send %d bytes: %v", size, err)
		}
		buf := make([]byte, contract.UDPPayloadIPv4)
		n, err := flow.Recv(buf, time.Now().Add(2*time.Second))
		if err != nil {
			t.Fatalf("recv %d bytes: %v", size, err)
		}
		if n != size || string(buf[:n]) != string(payload) {
			t.Fatalf("echo n=%d, want %d", n, size)
		}
	}

	// An expired receive deadline closes the flow; the pinned core has no
	// interruptible read.
	start := time.Now()
	_, err = flow.Recv(make([]byte, contract.UDPPayloadIPv4), time.Now().Add(20*time.Millisecond))
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("recv deadline returned after %v", waited)
	}
	if kind := asUDPError(t, err); kind.Failure.Kind != contract.Timeout {
		t.Fatalf("recv deadline kind = %q", kind.Failure.Kind)
	}
	if !asCoreFlow(t, flow).closed.Load() {
		t.Fatalf("the flow was not torn down after an expired read deadline")
	}
}

func TestUDPFlowCloseIsRedactedAndIdempotent(t *testing.T) {
	conn := &closeErrConn{fakeUDPConn: newFakeUDPConn(), err: errors.New("close canary-close.example")}
	target := domainTarget("canary-close.example", 8443)
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(conn, &errorTracker{}), nil
	})
	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := flow.Close(); err == nil {
		t.Fatalf("a failing close was reported as success")
	} else if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("close error leaked the cause: %q", err)
	}
	if err := flow.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if conn.writeCount() != 0 {
		t.Fatalf("closed flow wrote to the exit")
	}
}

// ---- fences and counters ----

func TestOpenUDPFlowFences(t *testing.T) {
	open := func(context.Context, *exitSpec, contract.Destination) (*udpSession, error) {
		return fakeSession(newFakeUDPConn(), &errorTracker{}), nil
	}
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", open)
	target := ip4Destination("127.0.0.1", 4444)

	flow, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = flow.Close()

	if _, err := e.OpenUDPFlow(context.Background(), udpFlowRequest("", target, 1)); kindOf(err) != contract.PoolUnavailable {
		t.Fatalf("empty exit kind = %v", err)
	}
	if _, err := e.OpenUDPFlow(context.Background(), udpFlowRequest("nope", target, 1)); kindOf(err) != contract.PoolUnavailable {
		t.Fatalf("unknown exit kind = %v", err)
	}
	if _, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 0)); kindOf(err) != contract.Canceled {
		t.Fatalf("stale version kind = %v", err)
	}
	if _, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, ip4Destination("127.0.0.1", 0), 1)); kindOf(err) != contract.InvalidDestination {
		t.Fatalf("port 0 kind = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.OpenUDPFlow(ctx, udpFlowRequest(exit, target, 1)); kindOf(err) != contract.Canceled {
		t.Fatalf("canceled context kind = %v", err)
	}

	e.stopped = true
	if _, err := e.OpenUDPFlow(context.Background(), udpFlowRequest(exit, target, 1)); kindOf(err) != contract.Stopped {
		t.Fatalf("stopped kind = %v", err)
	}
}

func kindOf(err error) contract.ErrorKind {
	var failure *contract.Failure
	if errors.As(err, &failure) {
		return failure.Kind
	}
	return ""
}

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

// closeErrHook lets fakeUDPConn report a close failure without a second type.
type closeErrConn struct {
	*fakeUDPConn
	err error
}

func (c *closeErrConn) Close() error {
	_ = c.fakeUDPConn.Close()
	return c.err
}

// TestUDPCapabilityDisplay pins the destination-free tri-state: no evidence is
// unknown, an unconditional static gap is incapable, and passive cache evidence
// decides capable/incapable/unknown without dialing.
func TestUDPCapabilityDisplay(t *testing.T) {
	e, exit := udpTestEngine(t, contract.ProtocolVLESS, contract.TransportRaw, "", nil)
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

	httpEngine, httpExit := udpTestEngine(t, contract.ProtocolHTTP, contract.TransportRaw, "", nil)
	if got := httpEngine.UDPCapability(httpExit); got != contract.UDPCapabilityIncapable {
		t.Fatalf("HTTP static gap = %q, want incapable", got)
	}
}
