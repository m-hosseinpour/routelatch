package engine_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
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
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 1 {
		t.Fatalf("blocked_capability = %d, want 1", got)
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
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 2 {
		t.Fatalf("blocked_capability = %d, want 2", got)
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
