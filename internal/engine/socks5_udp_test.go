package engine_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// The SOCKS5 exit UDP tests use the same loopback peer as the CONNECT adapter.
// The peer answers CMD=0x03 with a real relay socket and echoes framed
// datagrams, so these tests exercise the association handshake, ATYP encoding,
// BND wildcard replacement, FRAG handling and source filtering end to end
// without leaving loopback.

func openSocksUDPFlow(t *testing.T, e *engine.Engine, exit contract.ExitID, target contract.Destination) engine.UDPFlow {
	t.Helper()
	flow, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit:          exit,
		Target:        contract.DialTarget{Destination: target},
		PolicyVersion: 1,
	})
	if err != nil {
		t.Fatalf("open UDP flow: %v", err)
	}
	t.Cleanup(func() { _ = flow.Close() })
	return flow
}

func payloadOfSize(size int) []byte {
	p := make([]byte, size)
	for i := range p {
		p[i] = byte(i)
	}
	return p
}

func exchangeUDP(t *testing.T, flow engine.UDPFlow, payload []byte) {
	t.Helper()
	if err := flow.Send(payload, time.Now().Add(2*time.Second)); err != nil {
		t.Fatalf("send %d bytes: %v", len(payload), err)
	}
	buf := make([]byte, contract.UDPPayloadIPv4)
	n, err := flow.Recv(buf, time.Now().Add(2*time.Second))
	if err != nil {
		t.Fatalf("recv %d bytes: %v", len(payload), err)
	}
	if n != len(payload) || string(buf[:n]) != string(payload) {
		t.Fatalf("echo n=%d len=%d; payload mismatch", n, len(payload))
	}
}

func TestSocks5UDPExitDomainTargetAndSizes(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-socks", "127.0.0.1", p.port(), "", ""))
	flow := openSocksUDPFlow(t, e, "x-udp-socks", domainDestination("canary-udp.example", 9999))

	req, ok := p.request()
	if !ok {
		t.Fatalf("peer saw no UDP ASSOCIATE request")
	}
	if req.cmd != 0x03 {
		t.Fatalf("command = %#x, want 0x03 (UDP ASSOCIATE)", req.cmd)
	}
	if req.atyp != 0x01 || req.host != "0.0.0.0" || req.port != 0 {
		t.Fatalf("associate address = %#x %s:%d, want 0.0.0.0:0", req.atyp, req.host, req.port)
	}

	for _, size := range []int{1, 1200, 1400} {
		exchangeUDP(t, flow, payloadOfSize(size))
	}

	target, ok := p.udpTarget()
	if !ok {
		t.Fatalf("peer relay saw no datagram")
	}
	if target.atyp != 0x03 || target.host != "canary-udp.example" || target.port != 9999 {
		t.Fatalf("datagram header = %#x %s:%d, want domain canary-udp.example:9999", target.atyp, target.host, target.port)
	}

	// The control connection is held for the flow's lifetime.
	if got := p.open.Load(); got != 1 {
		t.Fatalf("open control connections = %d, want 1 while the flow is live", got)
	}
}

// TestSocks5UDPExitReplyMarksCapable proves the positive passive-evidence
// branch: a relayed reply marks the exit+port capable, while the open alone
// stays unknown.
func TestSocks5UDPExitReplyMarksCapable(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-capable", "127.0.0.1", p.port(), "", ""))
	target := domainDestination("capable.example", 9999)
	flow := openSocksUDPFlow(t, e, "x-udp-capable", target)
	if got := e.UDPCapabilityForTest("x-udp-capable"); got != contract.UDPCapabilityUnknown {
		t.Fatalf("capability immediately after open = %q, want unknown", got)
	}
	exchangeUDP(t, flow, []byte("capable"))
	if got := e.UDPCapabilityForTest("x-udp-capable"); got != contract.UDPCapabilityCapable {
		t.Fatalf("capability after a reply = %q, want capable", got)
	}
}

func TestSocks5UDPExitAuthenticatedAssociation(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{requireAuth: true, user: "alice", pass: "s3cret"})
	e := startEngine(t, 1, socksRecord("x-udp-auth", "127.0.0.1", p.port(), "alice", "s3cret"))
	flow := openSocksUDPFlow(t, e, "x-udp-auth", domainDestination("auth.example", 9999))

	req, _ := p.request()
	if req.method != 0x02 || req.user != "alice" || req.password != "s3cret" || req.cmd != 0x03 {
		t.Fatalf("peer saw %+v, want authenticated UDP ASSOCIATE", req)
	}
	exchangeUDP(t, flow, []byte("authenticated"))
}

func TestSocks5UDPExitIPv4PayloadSizes(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-v4", "127.0.0.1", p.port(), "", ""))
	target := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("127.0.0.1"), Port: 9999}
	flow := openSocksUDPFlow(t, e, "x-udp-v4", target)

	for _, size := range []int{1200, 1400, contract.UDPPayloadIPv4} {
		exchangeUDP(t, flow, payloadOfSize(size))
	}
	last, ok := p.udpTarget()
	if !ok || last.atyp != 0x01 || last.host != "127.0.0.1" || last.port != 9999 {
		t.Fatalf("datagram header = %#x %s:%d, want IPv4 127.0.0.1:9999", last.atyp, last.host, last.port)
	}
}

func TestSocks5UDPExitIPv6Target(t *testing.T) {
	p := newSocksPeer6(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-v6", "::1", p.port(), "", ""))
	target := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("::1"), Port: 9999}
	flow := openSocksUDPFlow(t, e, "x-udp-v6", target)

	for _, size := range []int{1200, 1400, contract.UDPPayloadIPv6} {
		exchangeUDP(t, flow, payloadOfSize(size))
	}
	last, ok := p.udpTarget()
	if !ok || last.atyp != 0x04 || last.host != "::1" || last.port != 9999 {
		t.Fatalf("datagram header = %#x %s:%d, want IPv6 ::1:9999", last.atyp, last.host, last.port)
	}
}

// TestSocks5UDPExitWildcardBND: the exit answers 0.0.0.0:port. That address is
// not reachable, so the adapter must replace it with the server address it
// actually connected to.
func TestSocks5UDPExitWildcardBND(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{udpWildcard: true})
	e := startEngine(t, 1, socksRecord("x-udp-wild", "127.0.0.1", p.port(), "", ""))
	flow := openSocksUDPFlow(t, e, "x-udp-wild", domainDestination("wild.example", 9999))

	exchangeUDP(t, flow, []byte("wildcard relay"))
	if relay := p.relayAddr(); relay == nil || !relay.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("fixture relay = %v, want a loopback relay", relay)
	}
}

func TestSocks5UDPExitFRAGDroppedAndCounted(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{udpFragFirst: true})
	e := startEngine(t, 1, socksRecord("x-udp-frag", "127.0.0.1", p.port(), "", ""))
	flow := openSocksUDPFlow(t, e, "x-udp-frag", domainDestination("frag.example", 9999))

	exchangeUDP(t, flow, []byte("genuine"))
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedFrag]; got != 1 {
		t.Fatalf("blocked_frag = %d, want 1", got)
	}
}

// TestSocks5UDPExitIgnoresNonRelaySource: only the relay address is an accepted
// reply source, so a datagram from another local socket is ignored.
func TestSocks5UDPExitIgnoresNonRelaySource(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{udpRoguePeer: true})
	e := startEngine(t, 1, socksRecord("x-udp-rogue", "127.0.0.1", p.port(), "", ""))
	flow := openSocksUDPFlow(t, e, "x-udp-rogue", domainDestination("rogue.example", 9999))

	exchangeUDP(t, flow, []byte("genuine"))
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedFrag]; got != 0 {
		t.Fatalf("a non-relay source moved blocked_frag to %d", got)
	}
}

func TestSocks5UDPExitRefusalCachesCapability(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{replyCode: 0x07})
	e := startEngine(t, 1, socksRecord("x-udp-refuse", "127.0.0.1", p.port(), "", ""))
	target := domainDestination("canary-refuse.example", 9999)

	_, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit: "x-udp-refuse", Target: contract.DialTarget{Destination: target}, PolicyVersion: 1,
	})
	var flowErr *engine.UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("refusal error %v is not a *UDPFlowError", err)
	}
	if !flowErr.Capability || flowErr.Counter != contract.UDPCounterBlockedCapability {
		t.Fatalf("refusal = %+v, want a cached capability refusal", flowErr)
	}
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if !e.UDPIncapableForTest("x-udp-refuse", 9999) {
		t.Fatalf("0x07 did not create a capability cache entry")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
	}
	if strings.Contains(strings.ToLower(flowErr.Error()), "canary") {
		t.Fatalf("refusal error leaked the destination: %q", flowErr.Error())
	}

	conns := p.conns.Load()
	_, err = e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit: "x-udp-refuse", Target: contract.DialTarget{Destination: target}, PolicyVersion: 1,
	})
	if !errors.As(err, &flowErr) || !flowErr.Capability {
		t.Fatalf("second open = %v, want a cached capability refusal", err)
	}
	if p.conns.Load() != conns {
		t.Fatalf("a cached incapable exit was dialed again")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a cached refused open", got)
	}
}

func TestSocks5UDPExitMalformedReplyDoesNotCache(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{replyATYP: 0x09})
	e := startEngine(t, 1, socksRecord("x-udp-bad", "127.0.0.1", p.port(), "", ""))
	target := domainDestination("canary-malformed.example", 9999)

	_, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit: "x-udp-bad", Target: contract.DialTarget{Destination: target}, PolicyVersion: 1,
	})
	if err == nil {
		t.Fatalf("a malformed reply was accepted")
	}
	if kind := failureKind(t, err); kind != contract.HandshakeRejected {
		t.Fatalf("kind = %q, want handshake_rejected", kind)
	}
	if e.UDPIncapableForTest("x-udp-bad", 9999) {
		t.Fatalf("an ambiguous protocol failure created a capability entry")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("malformed-reply error leaked the destination: %q", err.Error())
	}
}

func TestSocks5UDPExitDeadlinesAndRedaction(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-deadline", "127.0.0.1", p.port(), "", ""))
	flow := openSocksUDPFlow(t, e, "x-udp-deadline", domainDestination("canary-deadline.example", 9999))

	err := flow.Send([]byte("late"), time.Now().Add(-time.Second))
	if err == nil {
		t.Fatalf("a write with an expired deadline was reported as success")
	}
	if kind := failureKind(t, err); kind != contract.Timeout {
		t.Fatalf("expired write kind = %q, want timeout", kind)
	}
	if got := p.udpRecv.Load(); got != 0 {
		t.Fatalf("an expired deadline still sent %d datagrams", got)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("deadline error leaked the destination: %q", err.Error())
	}

	// The flow is still usable after a never-started write.
	exchangeUDP(t, flow, []byte("after expired"))

	start := time.Now()
	_, err = flow.Recv(make([]byte, contract.UDPPayloadIPv4), time.Now().Add(30*time.Millisecond))
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("receive deadline returned after %v", waited)
	}
	if kind := failureKind(t, err); kind != contract.Timeout {
		t.Fatalf("receive deadline kind = %q, want timeout", kind)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("receive error leaked the destination: %q", err.Error())
	}
	if e.UDPIncapableForTest("x-udp-deadline", 9999) {
		t.Fatalf("a deadline created a capability entry")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0", got)
	}
}

// TestSocks5UDPBypassReachesControlAndRelay pins §11.4: the engine's own SOCKS5
// UDP sockets are engine egress too, so the TUN bypass control must reach both
// the TCP control dial and the relay datagram socket. The relay BND is a
// non-loopback address so the relay socket is treated as egress (a loopback
// sidecar relay is deliberately exempt).
func TestSocks5UDPBypassReachesControlAndRelay(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{udpReplyIP: net.IPv4(203, 0, 113, 7)})
	e := startEngine(t, 1, socksRecord("x-udp-bypass", "127.0.0.1", p.port(), "", ""))

	var mu sync.Mutex
	var calls []string
	e.SetBypassForTest(func(network, address string, c syscall.RawConn) error {
		mu.Lock()
		calls = append(calls, network+" "+address)
		mu.Unlock()
		return nil
	})

	flow := openSocksUDPFlow(t, e, "x-udp-bypass", domainDestination("bypass.example", 9999))
	_ = flow

	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	var control, relay bool
	for _, call := range got {
		if strings.HasPrefix(call, "tcp4 127.0.0.1:") {
			control = true
		}
		if call == "udp4 0.0.0.0:0" {
			relay = true
		}
	}
	if !control {
		t.Fatalf("bypass did not reach the TCP control dial: %v", got)
	}
	if !relay {
		t.Fatalf("bypass did not reach the UDP relay socket: %v", got)
	}
}

// TestSocks5UDPLoopbackRelaySkipsBypass documents the loopback exemption: the
// sing-box sidecar's mixed inbound is loopback, so binding its relay socket to
// the physical interface would break it. The TCP control dial still receives
// the control callback; the controller itself leaves loopback alone.
func TestSocks5UDPLoopbackRelaySkipsBypass(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-loop", "127.0.0.1", p.port(), "", ""))

	var mu sync.Mutex
	var udpCalls int
	e.SetBypassForTest(func(network, address string, c syscall.RawConn) error {
		if network == "udp4" || network == "udp6" {
			mu.Lock()
			udpCalls++
			mu.Unlock()
		}
		return nil
	})

	flow := openSocksUDPFlow(t, e, "x-udp-loop", domainDestination("loop.example", 9999))
	_ = flow
	mu.Lock()
	got := udpCalls
	mu.Unlock()
	if got != 0 {
		t.Fatalf("a loopback relay socket was bound to the physical interface (%d calls)", got)
	}
}

// TestSocks5UDPRefusalCodesCacheOnlyExplicitRefusals pins §11.4: only an
// explicit unsupported/denied reply may create a capability entry. 0x02, 0x07
// and 0x08 refuse the capability; 0x01/0x03/0x04/0x05/0x06 are ambiguous or
// transient and must stay per-datagram failures.
func TestSocks5UDPRefusalCodesCacheOnlyExplicitRefusals(t *testing.T) {
	for _, tc := range []struct {
		code  byte
		cache bool
	}{
		{0x01, false},
		{0x02, true},
		{0x03, false},
		{0x04, false},
		{0x05, false},
		{0x06, false},
		{0x07, true},
		{0x08, true},
	} {
		t.Run(fmt.Sprintf("0x%02x", tc.code), func(t *testing.T) {
			p := newSocksPeer(t, socksPeerConfig{replyCode: tc.code})
			id := contract.ExitID(fmt.Sprintf("x-udp-refuse-%02x", tc.code))
			e := startEngine(t, 1, socksRecord(string(id), "127.0.0.1", p.port(), "", ""))
			target := domainDestination("canary-refusal.example", 9999)
			req := engine.UDPFlowRequest{Exit: id, Target: contract.DialTarget{Destination: target}, PolicyVersion: 1}

			_, err := e.OpenUDPFlow(context.Background(), req)
			var flowErr *engine.UDPFlowError
			if tc.cache {
				if !errors.As(err, &flowErr) {
					t.Fatalf("refusal error %v is not a *UDPFlowError", err)
				}
				if !flowErr.Capability {
					t.Fatalf("0x%02x refusal did not report capability", tc.code)
				}
			} else {
				if errors.As(err, &flowErr) && flowErr.Capability {
					t.Fatalf("0x%02x transient refusal created a capability claim", tc.code)
				}
				if kind := failureKind(t, err); kind != contract.ExitUnreachable {
					t.Fatalf("0x%02x kind = %q, want exit_unreachable", tc.code, kind)
				}
			}
			if got := e.UDPIncapableForTest(id, 9999); got != tc.cache {
				t.Fatalf("0x%02x capability entry = %v, want %v", tc.code, got, tc.cache)
			}
			// A refused open has no datagram yet, so it never moves the
			// datagram-unit counter; the caller that drops queued datagrams
			// counts them once.
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
				t.Fatalf("0x%02x blocked_capability = %d, want 0 for a refused open", tc.code, got)
			}

			// A cached refusal is never dialed again; a transient one is a
			// fresh per-datagram attempt.
			conns := p.conns.Load()
			_, _ = e.OpenUDPFlow(context.Background(), req)
			if tc.cache && p.conns.Load() != conns {
				t.Fatalf("0x%02x: a cached incapable exit was dialed again", tc.code)
			}
			if !tc.cache && p.conns.Load() == conns {
				t.Fatalf("0x%02x: a transient refusal did not allow the next attempt", tc.code)
			}
		})
	}
}

// TestHysteria2UDPCancellationMapsToCanceled pins the cancellation rule: a
// caller-context cancellation during the sidecar handshake is a mode-switch or
// stop, not proof that the exit cannot carry UDP. It must be canceled with no
// capability entry or counter, so no spurious udp_blocked warning is produced.
func TestHysteria2UDPCancellationMapsToCanceled(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{silent: true})
	sidecar := &staticSidecar{
		handoff: handoffAt(net.JoinHostPort("127.0.0.1", fmt.Sprint(p.port()))),
		ok:      true,
	}
	e := startEngineWithSidecar(t, sidecar, hysteria2Record("x-hy-cancel"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := e.OpenUDPFlow(ctx, engine.UDPFlowRequest{
			Exit: "x-hy-cancel", Target: contract.DialTarget{Destination: domainDestination("cancel.example", 9999)},
			PolicyVersion: 1,
		})
		done <- err
	}()

	deadline := time.Now().Add(2 * time.Second)
	for p.open.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if p.open.Load() == 0 {
		t.Fatalf("the sidecar peer never accepted the control connection")
	}
	cancel()

	select {
	case err := <-done:
		if kind := failureKind(t, err); kind != contract.Canceled {
			t.Fatalf("canceled sidecar open kind = %q, want canceled", kind)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("canceled sidecar open did not return")
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a canceled open", got)
	}
	if e.UDPIncapableForTest("x-hy-cancel", 9999) {
		t.Fatalf("a canceled open created a capability entry")
	}
}

// TestSocks5UDPReadBufferBound pins the per-flow memory bound: the relay read
// buffer is one payload cap plus framing overhead, not 64 KiB.
func TestSocks5UDPReadBufferBound(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	e := startEngine(t, 1, socksRecord("x-udp-buf", "127.0.0.1", p.port(), "", ""))
	target := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("127.0.0.1"), Port: 9999}
	flow := openSocksUDPFlow(t, e, "x-udp-buf", target)
	exchangeUDP(t, flow, []byte("buffer"))
	if got := engine.SOCKS5UDPReadBufferLenForTest(flow); got != contract.UDPPayloadIPv4+engine.SOCKS5UDPHeaderMaxForTest() {
		t.Fatalf("relay read buffer = %d, want %d", got, contract.UDPPayloadIPv4+engine.SOCKS5UDPHeaderMaxForTest())
	}
}
