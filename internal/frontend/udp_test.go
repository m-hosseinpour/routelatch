package frontend

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/pool"
	"routelatch/internal/routing"
)

func startUDPEcho(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("udp echo listen: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return conn
}

func newUDPClient(t *testing.T, ip net.IP) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("udp client: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func clientPort(conn *net.UDPConn) uint16 {
	return uint16(conn.LocalAddr().(*net.UDPAddr).Port)
}

// udpAssociate performs the TCP handshake and UDP ASSOCIATE and returns the
// control connection plus the concrete loopback relay address.
func udpAssociate(t *testing.T, s *testStack, srcIP net.IP, srcPort uint16) (net.Conn, *net.UDPAddr) {
	t.Helper()
	c := dialProxy(t, s.f.SOCKSAddr().String())
	socksHandshake(t, c)
	var req []byte
	if srcIP == nil {
		req = []byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	} else if v4 := srcIP.To4(); v4 != nil {
		req = []byte{0x05, 0x03, 0x00, 0x01}
		req = append(req, v4...)
		req = binary.BigEndian.AppendUint16(req, srcPort)
	} else {
		req = []byte{0x05, 0x03, 0x00, 0x04}
		req = append(req, srcIP.To16()...)
		req = binary.BigEndian.AppendUint16(req, srcPort)
	}
	mustWrite(t, c, string(req))
	code, rest := readSOCKSReply(t, c)
	if code != 0x00 {
		t.Fatalf("UDP ASSOCIATE reply = 0x%02x, want 0x00 (rest=%v)", code, rest)
	}
	port := binary.BigEndian.Uint16(rest[len(rest)-2:])
	ip := net.IPv4(rest[0], rest[1], rest[2], rest[3])
	return c, &net.UDPAddr{IP: ip, Port: int(port)}
}

func sendUDPDatagram(t *testing.T, client *net.UDPConn, relay *net.UDPAddr, dst contract.Destination, payload []byte) {
	t.Helper()
	datagram, ok := encodeSOCKS5UDPDatagram(dst, payload)
	if !ok {
		t.Fatalf("encode datagram for %+v", dst)
	}
	if _, err := client.WriteToUDP(datagram, relay); err != nil {
		t.Fatalf("send datagram: %v", err)
	}
}

func readUDPReply(t *testing.T, client *net.UDPConn, timeout time.Duration) (contract.Destination, []byte) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 64<<10)
	n, _, err := client.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read udp reply: %v", err)
	}
	dst, payload, _, ok := parseSOCKS5UDPDatagram(buf[:n])
	if !ok {
		t.Fatalf("parse udp reply: %v", buf[:n])
	}
	return dst, append([]byte(nil), payload...)
}

// readUDPReplyWithin reports whether one relayed datagram arrives before d.
func readUDPReplyWithin(t *testing.T, client *net.UDPConn, d time.Duration) ([]byte, bool) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now().Add(d))
	buf := make([]byte, 64<<10)
	n, _, err := client.ReadFromUDP(buf)
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return nil, false
		}
		t.Fatalf("read udp reply: %v", err)
	}
	_, payload, _, ok := parseSOCKS5UDPDatagram(buf[:n])
	if !ok {
		t.Fatalf("parse udp reply: %v", buf[:n])
	}
	return append([]byte(nil), payload...), true
}

func mustDestination(t *testing.T, raw string) contract.Destination {
	t.Helper()
	dst, err := routing.NormalizeDestination(raw)
	if err != nil {
		t.Fatalf("normalize %q: %v", raw, err)
	}
	return dst
}

func TestUDPAssociateOffRefusedWithoutRelay(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOff })
	c := dialProxy(t, s.f.SOCKSAddr().String())
	socksHandshake(t, c)
	mustWrite(t, c, string(socksRequest(0x03, net.IPv4(127, 0, 0, 1), 0)))
	code, _ := readSOCKSReply(t, c)
	if code != 0x07 {
		t.Fatalf("off-mode UDP ASSOCIATE = 0x%02x, want 0x07", code)
	}
	if ports := s.selfPorts.UDPRelayPorts(); len(ports) != 0 {
		t.Fatalf("off mode opened relay ports: %v", ports)
	}
}

func TestUDPAssociateDirectRelaysAndReplies(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RouteDirect,
				Reason: contract.ReasonUnapproved, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.5:9999")
	sendUDPDatagram(t, client, relay, dst, []byte("ping"))
	gotDst, got := readUDPReply(t, client, 3*time.Second)
	if string(got) != "ping" || gotDst != dst {
		t.Fatalf("reply payload=%q dst=%+v, want ping/%+v", got, gotDst, dst)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("direct calls = %d, want 1", s.udpDirect.count())
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.registry.allSpecs()) == 1 }, "udp registry spec")
	spec := s.registry.allSpecs()[0]
	if spec.Kind != contract.ConnSOCKS5UDP || spec.Decision.Route != contract.RouteDirect {
		t.Fatalf("spec kind/route = %s/%s", spec.Kind, spec.Decision.Route)
	}
}

func TestUDPAssociationSourceBindingRejectsForgedDatagrams(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	allowed := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	forged := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(allowed))
	dst := mustDestination(t, "203.0.113.9:9999")
	sendUDPDatagram(t, forged, relay, dst, []byte("forged"))
	time.Sleep(100 * time.Millisecond)
	if s.udpDirect.count() != 0 {
		t.Fatalf("forged source port was accepted: direct=%d", s.udpDirect.count())
	}
	sendUDPDatagram(t, allowed, relay, dst, []byte("ok"))
	if _, got := readUDPReply(t, allowed, 3*time.Second); string(got) != "ok" {
		t.Fatalf("allowed source reply = %q", got)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("direct calls = %d, want 1", s.udpDirect.count())
	}
}

func TestUDPAssociationPinsFirstWildcardSource(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	first := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	second := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(0, 0, 0, 0), 0)
	dst := mustDestination(t, "203.0.113.10:9999")
	sendUDPDatagram(t, first, relay, dst, []byte("first"))
	if _, got := readUDPReply(t, first, 3*time.Second); string(got) != "first" {
		t.Fatalf("first source reply = %q", got)
	}
	sendUDPDatagram(t, second, relay, dst, []byte("second"))
	time.Sleep(100 * time.Millisecond)
	if got := s.udpDirect.count(); got != 1 {
		t.Fatalf("a second wildcard source was accepted: direct=%d", got)
	}
}

func TestUDPFragDroppedAndCounted(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.11:9999")
	datagram, _ := encodeSOCKS5UDPDatagram(dst, []byte("frag"))
	datagram[2] = 1
	if _, err := client.WriteToUDP(datagram, relay); err != nil {
		t.Fatalf("send frag: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedFrag) == 1 }, "blocked_frag")
	if s.udpDirect.count() != 0 || s.udpEngine.count() != 0 {
		t.Fatalf("frag reached a route: direct=%d engine=%d", s.udpDirect.count(), s.udpEngine.count())
	}
}

func TestUDPPolicySniffedDomainKeepsIPDialTarget(t *testing.T) {
	var decided contract.Destination
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
			decided = dst
			return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RoutePool,
				Reason: contract.ReasonApprovedRule, RuleID: "r-1", PolicyVersion: 1}, nil
		}
		s.udpSniff = func() UDPSniffer { return &testSniffer{domain: "example.com"} }
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	header := mustDestination(t, "203.0.113.12:443")
	sendUDPDatagram(t, client, relay, header, []byte("quic"))
	waitFor(t, 2*time.Second, func() bool { return s.udpEngine.count() == 1 }, "engine open")
	if decided.Kind != contract.DestDomain || decided.Host != "example.com" || decided.Port != 443 {
		t.Fatalf("policy destination = %+v, want domain example.com:443", decided)
	}
	req := s.udpEngine.requests()[0]
	if req.Target.Destination != header || req.Exit != "x-udp" {
		t.Fatalf("dial target/exit = %+v/%s, want %+v/x-udp", req.Target.Destination, req.Exit, header)
	}
	specs := s.registry.allSpecs()
	if len(specs) != 1 || specs[0].Destination != decided {
		t.Fatalf("registry destination = %+v, want %+v", specs, decided)
	}
	if s.udpDirect.count() != 0 {
		t.Fatalf("approved UDP flow used direct: %d", s.udpDirect.count())
	}
}

func TestUDPSplitInitialBuffersUntilDomain(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpSniff = func() UDPSniffer { return &testSniffer{domain: "split.example", deferDone: 1} }
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	header := mustDestination(t, "203.0.113.13:443")
	sendUDPDatagram(t, client, relay, header, []byte("part1"))
	sendUDPDatagram(t, client, relay, header, []byte("part2"))
	waitFor(t, 2*time.Second, func() bool { return s.udpEngine.count() == 1 }, "engine open after split")
	waitFor(t, 2*time.Second, func() bool { return len(s.udpEngine.sent()) == 2 }, "both buffered datagrams")
}

// TestUDPPoolReplyRelayedToClient pins the pool reader: a successful pooled
// UDP flow must deliver the engine's reply to the SOCKS client. The direct
// reader covers its own routes, but a missing pool reader would silently drop
// every pool reply while the datagram itself still appeared to send.
func TestUDPPoolReplyRelayedToClient(t *testing.T) {
	flowCh := make(chan *testUDPFlow, 1)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			fl := newTestUDPFlow(0)
			fl.recv = make(chan []byte, 1)
			flowCh <- fl
			return fl, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.18:9999")
	sendUDPDatagram(t, client, relay, dst, []byte("request"))
	waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 1 }, "pool flow")
	replyFlow := <-flowCh
	replyFlow.recv <- []byte("pool reply")
	gotDst, got := readUDPReply(t, client, 3*time.Second)
	if string(got) != "pool reply" || gotDst != dst {
		t.Fatalf("pool reply payload=%q dst=%+v, want %q/%+v", got, gotDst, "pool reply", dst)
	}
}

func TestUDPOnBlockPoolLimitDropsWithoutDirect(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpSelector.err = &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Message: "empty pool"}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.14:9999"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) >= 1 }, "blocked_pool")
	if s.udpDirect.count() != 0 || s.udpEngine.count() != 0 {
		t.Fatalf("on-block pool limit used a route: direct=%d engine=%d", s.udpDirect.count(), s.udpEngine.count())
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningBlocked) {
		t.Fatalf("warnings = %v, want udp_blocked", s.warnings())
	}
}

func TestUDPOnFallbackPoolLimitGoesDirectOnce(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpSelector.err = errors.New("pool unavailable")
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.15:9999")
	sendUDPDatagram(t, client, relay, dst, []byte("f"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "f" {
		t.Fatalf("fallback reply = %q", got)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("direct calls = %d, want 1", s.udpDirect.count())
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.registry.allSpecs()) == 1 }, "fallback spec")
	spec := s.registry.allSpecs()[0]
	if spec.Decision.Route != contract.RouteDirect || spec.Decision.Reason != UDPDirectFallbackReason {
		t.Fatalf("fallback decision = %+v", spec.Decision)
	}
	if s.udpCounters.get(contract.UDPCounterPolicyFallbacks) != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", s.udpCounters.get(contract.UDPCounterPolicyFallbacks))
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
		t.Fatalf("warnings = %v, want udp_direct_fallback", s.warnings())
	}
}

// TestUDPQueuedDatagramAfterExternalCloseDropped is the regression for the
// close-then-send panic: a datagram already in the flow queue, or one handed to
// send after a sweep/control-conn close, must be dropped instead of writing to
// a nil route handle.
func TestUDPQueuedDatagramAfterExternalCloseDropped(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	s.f.udpIdle = time.Minute
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.28:9999"), []byte("first"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")

	assoc := s.f.lookupUDPAssociation(uint16(relay.Port))
	if assoc == nil {
		t.Fatal("association not registered")
	}
	assoc.mu.Lock()
	var fl *udpFlow
	for _, candidate := range assoc.flows {
		fl = candidate
	}
	assoc.mu.Unlock()
	if fl == nil {
		t.Fatal("flow not registered")
	}
	for i := 0; i < contract.UDPFlowQueueDepth; i++ {
		fl.enqueue([]byte("queued"))
	}
	fl.close()
	if fl.send([]byte("late")) {
		t.Fatal("send after an external close reported success")
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "closed flow")
}

// TestUDPOnFallbackMigrationKeepsOneHandle pins §11.4: a flow that falls back
// from pool to direct keeps exactly one ConnHandle for its whole life, with the
// decision/reason and exit updated on that same entry.
func TestUDPOnFallbackMigrationKeepsOneHandle(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpEngine.payload = 3 // the pooled flow rejects anything larger
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.29:9999"), []byte("hello"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "hello" {
		t.Fatalf("fallback reply = %q, want the triggering datagram delivered", got)
	}
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterPolicyFallbacks) == 1
	}, "policy_fallbacks")
	if got := s.registry.handleCount(); got != 1 {
		t.Fatalf("registry handles = %d, want exactly one for the flow's life", got)
	}
	if got := len(s.registry.allSpecs()); got != 1 {
		t.Fatalf("registry registrations = %d, want 1", got)
	}
	infos := s.registry.Snapshot()
	if len(infos) != 1 {
		t.Fatalf("snapshot = %+v, want one entry", infos)
	}
	if infos[0].Route != contract.RouteDirect || infos[0].Reason != UDPDirectFallbackReason {
		t.Fatalf("handle decision = %s/%s, want direct/%s", infos[0].Route, infos[0].Reason, UDPDirectFallbackReason)
	}
	if infos[0].Exit != "" {
		t.Fatalf("fallback handle still names exit %q", infos[0].Exit)
	}
	if s.udpDirect.count() != 1 || s.udpEngine.count() != 1 {
		t.Fatalf("routes direct=%d engine=%d, want 1/1", s.udpDirect.count(), s.udpEngine.count())
	}
}

// TestUDPECHIdentityReason pins §11.9 row 5: an IP-only identity that a sniff
// could not prove (ECH/unknown version/incomplete Initial) reports
// udp_ech_ip_only in targeted mode instead of the generic unapproved reason.
func TestUDPECHIdentityReason(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RouteDirect,
				Reason: contract.ReasonUnapproved, PolicyVersion: 1}, nil
		}
		s.udpSniff = func() UDPSniffer { return &testSniffer{deferDone: 1} }
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.31:443"), []byte("quic"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "quic" {
		t.Fatalf("ip-only reply = %q", got)
	}
	specs := s.registry.allSpecs()
	if len(specs) != 1 {
		t.Fatalf("registry specs = %+v, want one", specs)
	}
	if specs[0].Decision.Reason != UDPECHIPOnlyReason {
		t.Fatalf("reason = %s, want %s", specs[0].Decision.Reason, UDPECHIPOnlyReason)
	}
}

func TestUDPOnFallbackCapabilityGapGoesDirect(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, &engine.UDPFlowError{
				Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
				Counter: contract.UDPCounterBlockedCapability,
			}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.16:443"), []byte("q"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "q" {
		t.Fatalf("capability fallback reply = %q", got)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("capability fallback direct = %d, want 1", s.udpDirect.count())
	}
}

func TestUDPOnBlockAmbiguousPoolFailureDropsWithoutCache(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, &engine.UDPFlowError{Failure: &contract.Failure{
				Kind: contract.DestinationUnconfirmed, Path: contract.PathPool, Message: "ambiguous",
			}}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	canary := "rl-udp-ambiguous-canary.invalid"
	sendUDPDatagram(t, client, relay, mustDestination(t, canary+":443"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedPool) == 1
	}, "blocked_pool on an ambiguous pool failure")
	if s.udpDirect.count() != 0 || s.udpEngine.count() != 1 {
		t.Fatalf("on-block ambiguous failure used a route: direct=%d engine=%d", s.udpDirect.count(), s.udpEngine.count())
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for an ambiguous failure", got)
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningBlocked) {
		t.Fatalf("warnings = %v, want udp_blocked", s.warnings())
	}
	for _, w := range s.warnings() {
		if strings.Contains(string(w), canary) {
			t.Fatalf("warning leaked the destination: %q", w)
		}
	}
}

func TestUDPOnBlockExplicitCapabilityRefusalDropsWithoutDirect(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			// A refused open has no datagram, so the engine adds no counter;
			// the frontend counts the queued datagram once.
			return nil, &engine.UDPFlowError{
				Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
				Counter: contract.UDPCounterBlockedCapability, Capability: true,
			}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	canary := "rl-udp-capability-canary.invalid"
	sendUDPDatagram(t, client, relay, mustDestination(t, canary+":443"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedCapability) == 1
	}, "blocked_capability on an explicit refusal")
	if s.udpDirect.count() != 0 {
		t.Fatalf("on-block explicit refusal fell back direct %d time(s)", s.udpDirect.count())
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedPool); got != 0 {
		t.Fatalf("blocked_pool = %d, want 0 for a typed capability refusal", got)
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningBlocked) {
		t.Fatalf("warnings = %v, want udp_blocked", s.warnings())
	}
	for _, w := range s.warnings() {
		if strings.Contains(string(w), canary) {
			t.Fatalf("warning leaked the destination: %q", w)
		}
	}
}

func TestUDPOnFallbackAmbiguousFailureGoesDirect(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, &engine.UDPFlowError{Failure: &contract.Failure{
				Kind: contract.DestinationUnconfirmed, Path: contract.PathPool, Message: "ambiguous",
			}}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	canary := "rl-udp-fallback-canary.invalid"
	sendUDPDatagram(t, client, relay, mustDestination(t, canary+":443"), []byte("q"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "q" {
		t.Fatalf("ambiguous fallback reply = %q", got)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("ambiguous fallback direct = %d, want 1", s.udpDirect.count())
	}
	if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", got)
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
		t.Fatalf("warnings = %v, want udp_direct_fallback", s.warnings())
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for an ambiguous failure", got)
	}
	for _, w := range s.warnings() {
		if strings.Contains(string(w), canary) {
			t.Fatalf("warning leaked the destination: %q", w)
		}
	}
}

func TestUDPPayloadLimitIPv6BlockAndFallback(t *testing.T) {
	for _, tt := range []struct {
		mode          contract.UDPMode
		wantDirect    int
		wantBlocked   uint64
		wantFallbacks uint64
		wantWarning   contract.UDPWarning
	}{
		{contract.UDPModeOnBlock, 0, 1, 0, contract.UDPWarningBlocked},
		{contract.UDPModeOnFallback, 1, 1, 1, contract.UDPWarningDirectFallback},
	} {
		t.Run(string(tt.mode), func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = tt.mode
				s.udpDirect.server = echo
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			payload := make([]byte, contract.UDPPayloadIPv6+1)
			sendUDPDatagram(t, client, relay, mustDestination(t, "[2001:db8::17]:9999"), payload)
			_ = client.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			buf := make([]byte, 2048)
			if n, _, err := client.ReadFromUDP(buf); err == nil {
				t.Fatalf("oversize IPv6 datagram was delivered back (%d bytes)", n)
			}
			waitFor(t, 5*time.Second, func() bool {
				return s.udpCounters.get(contract.UDPCounterPolicyFallbacks) == tt.wantFallbacks &&
					s.udpCounters.get(contract.UDPCounterBlockedPayload) == tt.wantBlocked
			}, "IPv6 payload counters")
			if s.udpDirect.count() != tt.wantDirect {
				t.Fatalf("direct = %d, want %d", s.udpDirect.count(), tt.wantDirect)
			}
			if tt.mode == contract.UDPModeOnBlock && s.udpEngine.count() != 0 {
				t.Fatalf("on-block oversized IPv6 datagram opened a pool flow")
			}
			if !hasUDPWarning(s.warnings(), tt.wantWarning) {
				t.Fatalf("warnings = %v, want %s", s.warnings(), tt.wantWarning)
			}
		})
	}
}

func TestUDPPayloadLimitBlockAndFallback(t *testing.T) {
	for _, tt := range []struct {
		mode          contract.UDPMode
		wantDirect    int
		wantBlocked   uint64
		wantFallbacks uint64
		wantWarning   contract.UDPWarning
	}{
		{contract.UDPModeOnBlock, 0, 1, 0, contract.UDPWarningBlocked},
		{contract.UDPModeOnFallback, 1, 1, 1, contract.UDPWarningDirectFallback},
	} {
		t.Run(string(tt.mode), func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = tt.mode
				s.udpDirect.server = echo
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			payload := make([]byte, contract.UDPPayloadIPv4+1)
			sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.17:9999"), payload)
			// The on-fallback attempt is bounded by the direct path MTU, so an
			// over-cap datagram is still dropped once rather than delivered over
			// a path that cannot promise it (§11.8).
			_ = client.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			buf := make([]byte, 2048)
			if n, _, err := client.ReadFromUDP(buf); err == nil {
				t.Fatalf("oversize datagram was delivered back (%d bytes)", n)
			}
			waitFor(t, 5*time.Second, func() bool {
				return s.udpCounters.get(contract.UDPCounterPolicyFallbacks) == tt.wantFallbacks &&
					s.udpCounters.get(contract.UDPCounterBlockedPayload) == tt.wantBlocked
			}, "payload counters")
			if s.udpDirect.count() != tt.wantDirect {
				t.Fatalf("direct = %d, want %d", s.udpDirect.count(), tt.wantDirect)
			}
			if tt.mode == contract.UDPModeOnBlock && s.udpEngine.count() != 0 {
				t.Fatalf("on-block oversized datagram opened a pool flow")
			}
			if !hasUDPWarning(s.warnings(), tt.wantWarning) {
				t.Fatalf("warnings = %v, want %s", s.warnings(), tt.wantWarning)
			}
		})
	}
}

// TestUDPOnFallbackOversizeDropsOnce pins §11.8: the on-fallback attempt is
// bounded by the direct path's MTU, so an over-cap datagram is dropped once as
// blocked_payload even when the direct socket could accept it, and it is never
// counted as blocked_direct_rejected.
func TestUDPOnFallbackOversizeDropsOnce(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.27:9999"),
		make([]byte, contract.UDPPayloadIPv4+1))
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedPayload) == 1
	}, "blocked_payload after the bounded fallback")
	if got := s.udpCounters.get(contract.UDPCounterBlockedDirectRejected); got != 0 {
		t.Fatalf("blocked_direct_rejected = %d, want 0 for an over-cap direct rejection", got)
	}
	if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", got)
	}
	if got := s.udpDirect.count(); got != 1 {
		t.Fatalf("direct attempts = %d, want 1", got)
	}
	_ = client.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	buf := make([]byte, 2048)
	if n, _, err := client.ReadFromUDP(buf); err == nil {
		t.Fatalf("oversize fallback datagram was delivered back (%d bytes)", n)
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "rejected flow closes")
}

// TestUDPOnFallbackLaterOversizeCountsOnce pins the §11.2 counter unit on the
// path that used to double count: a flow is already pooled when a later
// datagram exceeds the cap. The engine counts it when it refuses the pool
// attempt, the flow migrates direct, and the bounded fallback attempt must not
// count the same datagram a second time.
func TestUDPOnFallbackLaterOversizeCountsOnce(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpDirect.writeErr = errors.New("message too long")
		s.udpEngine.payload = contract.UDPPayloadIPv4
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.28:9999")

	sendUDPDatagram(t, client, relay, dst, []byte("small"))
	waitFor(t, 5*time.Second, func() bool { return len(s.udpEngine.sent()) == 1 }, "pool datagram")
	sendUDPDatagram(t, client, relay, dst, make([]byte, contract.UDPPayloadIPv4+1))
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedPayload) == 1 &&
			s.udpCounters.get(contract.UDPCounterPolicyFallbacks) == 1
	}, "one blocked_payload after the later oversize")
	// Give a duplicate count a chance to appear before the final assertion.
	time.Sleep(50 * time.Millisecond)
	if got := s.udpCounters.get(contract.UDPCounterBlockedPayload); got != 1 {
		t.Fatalf("blocked_payload = %d, want exactly 1", got)
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedDirectRejected); got != 0 {
		t.Fatalf("blocked_direct_rejected = %d, want 0", got)
	}
	if got := s.udpDirect.count(); got != 1 {
		t.Fatalf("direct attempts = %d, want 1", got)
	}
}

// TestUDPFailedOpenCountsEveryQueuedDatagram pins §11.2 for a refused open
// after the sniffer buffered several datagrams: each dropped datagram counts
// once, not just the first.
func TestUDPFailedOpenCountsEveryQueuedDatagram(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpSniff = func() UDPSniffer {
			return &testSniffer{domain: "udp-queued.example", deferDone: 2, deadline: 2 * time.Second}
		}
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			// A refused open has no datagram; the frontend counts every
			// queued datagram once.
			return nil, &engine.UDPFlowError{
				Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
				Counter: contract.UDPCounterBlockedCapability,
			}
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.29:443")
	for i := 0; i < 3; i++ {
		sendUDPDatagram(t, client, relay, dst, []byte{byte(i)})
	}
	waitFor(t, 2*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedCapability) == 3
	}, "every queued datagram counted")
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 3 {
		t.Fatalf("blocked_capability = %d, want 3", got)
	}
	if got := s.udpDirect.count(); got != 0 {
		t.Fatalf("direct attempts = %d, want 0 in on-block", got)
	}
}

// TestUDPCanceledAdmitCountsNothing pins the cancellation rule on the frontend
// side: a mode switch or Stop cancels the flow context, and a flow that was
// being admitted must not count a drop or emit udp_blocked for it.
func TestUDPCanceledAdmitCountsNothing(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	head := mustDestination(t, "203.0.113.55:9999")
	fl := &udpFlow{f: s.f, ctx: ctx, head: head}
	if fl.admit(head, [][]byte{[]byte("x")}, false) {
		t.Fatal("a canceled flow was admitted")
	}
	if len(s.warnings()) != 0 {
		t.Fatalf("a canceled admit emitted warnings: %v", s.warnings())
	}
	for _, counter := range []contract.UDPCounter{
		contract.UDPCounterBlockedPool,
		contract.UDPCounterBlockedCapability,
		contract.UDPCounterBlockedPayload,
		contract.UDPCounterBlockedDirectRejected,
	} {
		if got := s.udpCounters.get(counter); got != 0 {
			t.Fatalf("%s = %d, want 0 for a canceled admit", counter, got)
		}
	}
}

// TestUDPCanceledRunningFlowCountsNothing pins the same cancellation rule for a
// flow that already started: an oversize pre-drop after admit began, and a
// queued datagram that wins the select against a canceled context, must not
// count blocked_payload/policy_fallbacks or emit udp_blocked.
func TestUDPCanceledRunningFlowCountsNothing(t *testing.T) {
	assertNoDrops := func(t *testing.T, s *testStack) {
		t.Helper()
		if got := s.warnings(); len(got) != 0 {
			t.Fatalf("a canceled running flow emitted warnings: %v", got)
		}
		for _, counter := range []contract.UDPCounter{
			contract.UDPCounterBlockedPayload,
			contract.UDPCounterPolicyFallbacks,
		} {
			if got := s.udpCounters.get(counter); got != 0 {
				t.Fatalf("%s = %d, want 0 for a canceled running flow", counter, got)
			}
		}
	}

	t.Run("oversize admit after cancel", func(t *testing.T) {
		s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		head := mustDestination(t, "203.0.113.56:9999")
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			// Cancel after admit's entry check but before its oversize drop.
			cancel()
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
		fl := &udpFlow{f: s.f, ctx: ctx, head: head}
		if fl.admit(head, [][]byte{make([]byte, contract.UDPPayloadIPv4+1)}, false) {
			t.Fatal("a canceled flow was admitted")
		}
		assertNoDrops(t, s)
	})

	t.Run("fallback oversize after cancel", func(t *testing.T) {
		s := newStack(t, nil)
		echo := startUDPEcho(t)
		conn, err := net.Dial("udp", echo.LocalAddr().String())
		if err != nil {
			t.Fatalf("dial test udp: %v", err)
		}
		defer conn.Close()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		head := mustDestination(t, "203.0.113.57:9999")
		fl := &udpFlow{
			f: s.f, ctx: ctx, head: head,
			route: udpRouteDirect, eb: conn, fallback: true,
		}
		if fl.sendWith(make([]byte, contract.UDPPayloadIPv4+1), false) {
			t.Fatal("a canceled flow sent an oversize fallback datagram")
		}
		assertNoDrops(t, s)
	})
}

// TestUDPDirectLargeDatagramsDeliverable pins §11.8's scope: the MTU bound is
// only for the on-fallback oversize attempt. A large LAN-style datagram and a
// large DNS query on the ordinary direct route must stay deliverable.
func TestUDPDirectLargeDatagramsDeliverable(t *testing.T) {
	for _, tc := range []struct {
		name string
		dst  string
		size int
	}{
		{"lan", "203.0.113.41:9999", 8000},
		{"dns", "198.51.100.7:53", 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = contract.UDPModeOnBlock
				s.udpDirect.server = echo
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			payload := make([]byte, tc.size)
			for i := range payload {
				payload[i] = byte(i)
			}
			sendUDPDatagram(t, client, relay, mustDestination(t, tc.dst), payload)
			_, got := readUDPReply(t, client, 3*time.Second)
			if len(got) != len(payload) {
				t.Fatalf("reply length = %d, want %d", len(got), len(payload))
			}
			if got := s.udpCounters.get(contract.UDPCounterBlockedPayload); got != 0 {
				t.Fatalf("blocked_payload = %d, want 0 for a deliverable direct datagram", got)
			}
		})
	}
}

func TestUDPDNS53AlwaysDirect(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		// all-proxy would pool a public port 53; UDP must still go direct.
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Mode: contract.ModeProxyAll, Route: contract.RoutePool, Reason: contract.ReasonProxyAll, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "198.51.100.7:53")
	sendUDPDatagram(t, client, relay, dst, []byte("dns"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "dns" {
		t.Fatalf("dns reply = %q", got)
	}
	if s.udpDirect.count() != 1 || s.udpEngine.count() != 0 || s.udpSelector.calls() != 0 {
		t.Fatalf("DNS route direct=%d engine=%d selector=%d", s.udpDirect.count(), s.udpEngine.count(), s.udpSelector.calls())
	}
}

func TestUDPRelayPortIsSelfAndCannotLoop(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	if !s.selfPorts.Contains(uint16(relay.Port)) {
		t.Fatalf("relay port %d is not in the self-port set", relay.Port)
	}
	sendUDPDatagram(t, client, relay, mustDestination(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(relay.Port))), []byte("loop"))
	time.Sleep(100 * time.Millisecond)
	if s.udpDirect.count() != 0 {
		t.Fatalf("relay port loop was dialed: %d", s.udpDirect.count())
	}
}

func TestUDPFlowSweepAndAssociationCloseReleaseFlows(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.18:9999"), []byte("a"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	// CloseAll only sees handles that are already registered. The flow slot is
	// reserved before the route is registered, so waiting for the slot alone
	// can sweep an empty registry and leave a flow that starts afterwards.
	waitFor(t, 5*time.Second, func() bool { return s.registry.handleCount() == 1 }, "registered flow")
	if _, err := s.registry.CloseAll(context.Background(), contract.CloseModeSwitch); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "flow closed by sweep")
	_ = control.Close()
}

func TestUDPAssociationCloseClosesFlows(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.19:9999"), []byte("a"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	_ = control.Close()
	waitFor(t, 2*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "association close")
}

func TestUDPModeSwitchOffClosesAndRefuses(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.20:9999"), []byte("a"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	report, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOff)
	if err != nil {
		t.Fatalf("switch off: %v", err)
	}
	if report.Closed == 0 {
		t.Fatalf("switch off closed nothing")
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "off closes flow")
	if s.selfPorts.Contains(uint16(relay.Port)) {
		t.Fatalf("relay port %d stayed in the self-port set", relay.Port)
	}
	c := dialProxy(t, s.f.SOCKSAddr().String())
	socksHandshake(t, c)
	mustWrite(t, c, string(socksRequest(0x03, net.IPv4(127, 0, 0, 1), 0)))
	code, _ := readSOCKSReply(t, c)
	if code != 0x07 {
		t.Fatalf("after switch off UDP ASSOCIATE = 0x%02x, want 0x07", code)
	}
}

func TestUDPModeFallbackToBlockClosesFallbackFlows(t *testing.T) {
	echo := startUDPEcho(t)
	entered := make(chan struct{}, 1)
	hold := make(chan struct{})
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpDirect.entered = entered
		s.udpDirect.hold = hold
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
		s.udpSelector.err = errors.New("pool unavailable")
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.21:9999"), []byte("a"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "fallback flow")
	// Stop the fallback direct dial inside the admit window so the switch
	// cannot win a timing race: the flow is admitted but its route is not yet
	// committed (§11.4 D13).
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("fallback direct dial did not start")
	}
	report, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOnBlock)
	if err != nil {
		t.Fatalf("switch block: %v", err)
	}
	close(hold)
	if report.Closed != 1 {
		t.Errorf("switch closed = %d, want 1", report.Closed)
	}
	// The in-flight dial must not resurrect the direct route after the switch.
	if payload, ok := readUDPReplyWithin(t, client, 300*time.Millisecond); ok {
		t.Fatalf("datagram delivered direct after the switch: %q", payload)
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "fallback flow closed")
}

// TestUDPModeSwitchDuringMigrationClosesFlow pins the second §11.4/D13 window:
// a flow already on the pool starts its on-fallback migration; a switch to
// on-block while the direct dial is in flight must close that flow instead of
// letting the migration commit the direct route afterwards.
func TestUDPModeSwitchDuringMigrationClosesFlow(t *testing.T) {
	echo := startUDPEcho(t)
	entered := make(chan struct{}, 1)
	hold := make(chan struct{})
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpDirect.entered = entered
		s.udpDirect.hold = hold
		s.udpEngine.payload = 3 // the pooled flow rejects anything larger
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	dst := mustDestination(t, "203.0.113.30:9999")
	sendUDPDatagram(t, client, relay, dst, []byte("abc"))
	waitFor(t, 5*time.Second, func() bool { return len(s.udpEngine.sent()) == 1 }, "pool datagram")
	sendUDPDatagram(t, client, relay, dst, []byte("overflow"))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("migration direct dial did not start")
	}
	report, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOnBlock)
	if err != nil {
		t.Fatalf("switch block: %v", err)
	}
	close(hold)
	if report.Closed != 1 {
		t.Errorf("switch closed = %d, want 1", report.Closed)
	}
	if payload, ok := readUDPReplyWithin(t, client, 300*time.Millisecond); ok {
		t.Fatalf("migration delivered %q direct after the switch", payload)
	}
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "flow closed")
}

func TestUDPGlobalFlowCapDrops(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	s.f.udpFlowCount.Store(contract.MaxUDPFlows)
	defer s.f.udpFlowCount.Store(0)
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.22:9999"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) == 1 }, "cap drop")
	if s.udpDirect.count() != 0 {
		t.Fatalf("cap overflow dialed: %d", s.udpDirect.count())
	}
}

func TestUDPIdleExpiryClosesFlow(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RouteDirect, PolicyVersion: 1}, nil
		}
	})
	s.f.udpIdle = 50 * time.Millisecond
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.23:9999"), []byte("a"))
	waitFor(t, 5*time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	waitFor(t, 2*time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "idle expiry")
}

func hasUDPWarning(list []contract.UDPWarning, want contract.UDPWarning) bool {
	for _, w := range list {
		if w == want {
			return true
		}
	}
	return false
}

func TestUDPQueueOverflowDropsAndCounts(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	assoc := s.f.lookupUDPAssociation(uint16(relay.Port))
	if assoc == nil {
		t.Fatalf("association not registered")
	}
	head := mustDestination(t, "203.0.113.30:9999")
	fl := newUDPFlow(assoc, contract.UDPFlowKey{Association: assoc.id, Header: head}, head)
	fl.route = udpRouteDirect
	for i := 0; i < contract.UDPFlowQueueDepth; i++ {
		fl.in <- []byte("queued")
	}
	fl.enqueue([]byte("overflow"))
	if got := s.udpCounters.get(contract.UDPCounterBlockedDirectRejected); got != 1 {
		t.Fatalf("queue overflow counter = %d, want 1", got)
	}
}

func TestUDPPerAssociationFlowCapDrops(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	assoc := s.f.lookupUDPAssociation(uint16(relay.Port))
	if assoc == nil {
		t.Fatalf("association not registered")
	}
	assoc.mu.Lock()
	for i := 0; i < contract.MaxUDPFlowsPerAssociation; i++ {
		key := contract.UDPFlowKey{Association: assoc.id, Header: mustDestination(t, "203.0.113.40:"+strconv.Itoa(1000+i))}
		assoc.flows[key] = &udpFlow{}
	}
	assoc.mu.Unlock()
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.50:9999"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) >= 1 }, "per-association cap")
	if s.udpDirect.count() != 0 || s.udpEngine.count() != 0 {
		t.Fatalf("cap overflow used a route: direct=%d engine=%d", s.udpDirect.count(), s.udpEngine.count())
	}
	assoc.mu.Lock()
	assoc.flows = make(map[contract.UDPFlowKey]*udpFlow)
	assoc.mu.Unlock()
}

func TestUDPAssociateRejectsForeignSourceAddress(t *testing.T) {
	s := newStack(t, func(s *testStack) { s.udpMode = contract.UDPModeOnBlock })
	c := dialProxy(t, s.f.SOCKSAddr().String())
	socksHandshake(t, c)
	// The TCP peer is 127.0.0.1; a request that names another source IP must
	// not create an association.
	mustWrite(t, c, string(socksRequest(0x03, net.IPv4(192, 0, 2, 44), 1234)))
	code, _ := readSOCKSReply(t, c)
	if code == 0x00 {
		t.Fatalf("foreign source address was accepted")
	}
	if ports := s.selfPorts.UDPRelayPorts(); len(ports) != 0 {
		t.Fatalf("rejected association opened relay ports: %v", ports)
	}
}

// TestUDPBypassRuleGoesDirectInOnBlock proves a bypass decision is an explicit
// direct route, not a pool fallback: on-block keeps it, no pool selector runs,
// and no fallback counter/warning is produced (D64).
func TestUDPBypassRuleGoesDirectInOnBlock(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{
				Mode: contract.ModeProxyAll, Class: contract.ClassBypass,
				Route: contract.RouteDirect, Reason: contract.ReasonBypassRule,
				PolicyVersion: 7,
			}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.61:9999"), []byte("bypass"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "bypass" {
		t.Fatalf("bypass reply = %q", got)
	}
	if s.udpDirect.count() != 1 {
		t.Fatalf("direct calls = %d, want 1", s.udpDirect.count())
	}
	waitFor(t, 5*time.Second, func() bool { return len(s.registry.allSpecs()) == 1 }, "bypass spec")
	spec := s.registry.allSpecs()[0]
	if spec.Decision.Route != contract.RouteDirect || spec.Decision.Reason != contract.ReasonBypassRule {
		t.Fatalf("bypass decision = %+v", spec.Decision)
	}
	if s.udpCounters.get(contract.UDPCounterPolicyFallbacks) != 0 {
		t.Fatalf("policy_fallbacks = %d, want 0", s.udpCounters.get(contract.UDPCounterPolicyFallbacks))
	}
	if hasUDPWarning(s.warnings(), contract.UDPWarningDirectFallback) {
		t.Fatalf("warnings = %v, want no direct-fallback warning", s.warnings())
	}
}

// udpCapabilityError is the typed pre-send refusal the failover may retry.
func udpCapabilityError() error {
	return &engine.UDPFlowError{
		Failure:    &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
		Counter:    contract.UDPCounterBlockedCapability,
		Capability: true,
	}
}

func TestUDPFailoverRetriesOneOtherExitBeforeSend(t *testing.T) {
	echo := startUDPEcho(t)
	var carriedMu sync.Mutex
	var carried *echoUDPFlow
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		s.udpSelector.exit = "x-first"
		s.udpSelector.previewExit = "x-second"
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(req engineUDPFlowRequest) (engineUDPFlow, error) {
			if req.Exit == "x-first" {
				// A refused open has no datagram, so the engine counts
				// nothing; the successful retry carries the datagram.
				return nil, udpCapabilityError()
			}
			fl, err := newEchoUDPFlow(echo.LocalAddr().(*net.UDPAddr))
			if err != nil {
				return nil, err
			}
			carriedMu.Lock()
			carried = fl
			carriedMu.Unlock()
			return fl, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	canary := "rl-udp-failover-canary.invalid"
	sendUDPDatagram(t, client, relay, mustDestination(t, canary+":443"), []byte("one"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "one" {
		t.Fatalf("failover reply = %q", got)
	}
	waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 2 }, "failover retry")
	reqs := s.udpEngine.requests()
	if reqs[0].Exit != "x-first" || reqs[1].Exit != "x-second" {
		t.Fatalf("failover exits = %q then %q, want x-first then x-second", reqs[0].Exit, reqs[1].Exit)
	}
	if excluded := s.udpSelector.previewExcluded(); len(excluded) != 1 || excluded[0] != "x-first" {
		t.Fatalf("failover excludes = %v, want [x-first]", excluded)
	}
	carriedMu.Lock()
	finalFlow := carried
	carriedMu.Unlock()
	if finalFlow == nil || finalFlow.sent() != 1 {
		t.Fatalf("final exit carried %v datagrams, want exactly 1", finalFlow)
	}
	if h := s.registry.firstHandle(); h == nil || h.info().Exit != "x-second" {
		t.Fatalf("registered exit = %+v, want x-second", h)
	}
	if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 1 ||
		s.udpCounters.get(contract.UDPCounterFailoverSuccess) != 1 ||
		s.udpCounters.get(contract.UDPCounterFailoverRefused) != 0 {
		t.Fatalf("failover counters = attempts %d, success %d, refused %d",
			s.udpCounters.get(contract.UDPCounterFailoverAttempts),
			s.udpCounters.get(contract.UDPCounterFailoverSuccess),
			s.udpCounters.get(contract.UDPCounterFailoverRefused))
	}
	if !hasUDPWarning(s.warnings(), contract.UDPWarningFailoverUsed) {
		t.Fatalf("warnings = %v, want udp_failover_used", s.warnings())
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 0 {
		t.Fatalf("blocked_capability = %d after a successful retry, want 0", got)
	}
	for _, w := range s.warnings() {
		if strings.Contains(string(w), canary) {
			t.Fatalf("warning leaked the destination: %q", w)
		}
	}
	if extra, ok := readUDPReplyWithin(t, client, 250*time.Millisecond); ok {
		t.Fatalf("failover replayed a datagram: %q", extra)
	}
}

// splitFailoverEngine delegates the first exit to a real engine (which returns
// an engine-generated capability refusal) and carries the retry on a loopback
// echo flow, so the real pool preview path can be exercised without a network
// exit.
type splitFailoverEngine struct {
	real *engine.Engine
	echo *net.UDPAddr
}

// failoverExternalHandoff keeps the Xray-native exit registered in the real
// engine. The UDP/443 Vision static capability refusal happens before this
// loopback handoff is ever dialed, so no Xray process is needed here.
type failoverExternalHandoff struct{}

func (failoverExternalHandoff) Sync(context.Context, []engine.ExternalExit) error { return nil }
func (failoverExternalHandoff) HandoffByID(string) (contract.SidecarHandoff, bool) {
	return contract.SidecarHandoff{Address: "127.0.0.1:1", Username: "u", Password: "p"}, true
}
func (failoverExternalHandoff) Healthy() bool              { return true }
func (failoverExternalHandoff) Stop(context.Context) error { return nil }

func (s splitFailoverEngine) OpenUDPFlow(ctx context.Context, req engineUDPFlowRequest) (engineUDPFlow, error) {
	if req.Exit == "x-first" {
		return s.real.OpenUDPFlow(ctx, req)
	}
	return newEchoUDPFlow(s.echo)
}

// TestUDPFailoverUsesRealPoolPreviewAndEngineRefusal runs the failover through
// the real pool.Dialer exclude/preview path and a real engine open refusal,
// rather than a hand-built selector and UDPFlowError.
func TestUDPPreSendRetryRecognizesRecentFailureCooldown(t *testing.T) {
	if udpCapabilityRefusal(errors.New("ambiguous transport failure")) {
		t.Fatalf("an untyped failure was retryable")
	}
	if udpCapabilityRefusal(&engine.UDPFlowError{}) {
		t.Fatalf("a plain flow error was retryable")
	}
	if !udpCapabilityRefusal(&engine.UDPFlowError{Capability: true}) {
		t.Fatalf("a definitive capability refusal was not retryable")
	}
	if !udpCapabilityRefusal(&engine.UDPFlowError{Avoid: true}) {
		t.Fatalf("the short recent-failure cooldown was not retryable before send")
	}
}

func TestUDPFailoverFlagThreadedToEngine(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		enabled := enabled
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			s := newStack(t, func(s *testStack) {
				s.udpMode = contract.UDPModeOnBlock
				s.udpFailover = enabled
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.9:443"), []byte("one"))
			waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 1 }, "udp open")
			if got := s.udpEngine.requests()[0].UDPFailover; got != enabled {
				t.Fatalf("engine request UDPFailover = %v, want %v", got, enabled)
			}
		})
	}
}

// TestUDPFailoverAvoidSoftAllowsOnlyExit proves the avoid hint is soft: with no
// other candidate the preferred exit is reopened instead of losing UDP for the
// cooldown window. No datagram is replayed and the flow stays on the pool.
func TestUDPFailoverAvoidSoftAllowsOnlyExit(t *testing.T) {
	echo := startUDPEcho(t)
	var carriedMu sync.Mutex
	var carried *echoUDPFlow
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		s.udpSelector.exit = "x-only"
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(req engineUDPFlowRequest) (engineUDPFlow, error) {
			if req.Exit != "x-only" {
				return nil, errors.New("unexpected exit")
			}
			if req.UDPFailover {
				return nil, &engine.UDPFlowError{
					Failure: &contract.Failure{Kind: contract.Timeout, Path: contract.PathPool, Message: "recent failure"},
					Avoid:   true,
				}
			}
			fl, err := newEchoUDPFlow(echo.LocalAddr().(*net.UDPAddr))
			if err != nil {
				return nil, err
			}
			carriedMu.Lock()
			carried = fl
			carriedMu.Unlock()
			return fl, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.10:443"), []byte("one"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "one" {
		t.Fatalf("soft-avoid reply = %q", got)
	}
	waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 2 }, "soft avoid reopen")
	reqs := s.udpEngine.requests()
	if reqs[0].Exit != "x-only" || !reqs[0].UDPFailover {
		t.Fatalf("first request = %+v, want the opted-in preferred exit", reqs[0])
	}
	if reqs[1].Exit != "x-only" || reqs[1].UDPFailover {
		t.Fatalf("soft retry = %+v, want the same exit with the avoid hint off", reqs[1])
	}
	if s.udpSelector.previewCalls() != 1 {
		t.Fatalf("preview calls = %d, want exactly 1", s.udpSelector.previewCalls())
	}
	if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 ||
		s.udpCounters.get(contract.UDPCounterFailoverSuccess) != 0 ||
		s.udpCounters.get(contract.UDPCounterFailoverRefused) != 0 {
		t.Fatalf("soft avoid counted a failover: attempts %d, success %d, refused %d",
			s.udpCounters.get(contract.UDPCounterFailoverAttempts),
			s.udpCounters.get(contract.UDPCounterFailoverSuccess),
			s.udpCounters.get(contract.UDPCounterFailoverRefused))
	}
	if hasUDPWarning(s.warnings(), contract.UDPWarningFailoverUsed) {
		t.Fatalf("warnings = %v, want no failover warning for a soft reopen", s.warnings())
	}
	carriedMu.Lock()
	finalFlow := carried
	carriedMu.Unlock()
	if finalFlow == nil || finalFlow.sent() != 1 {
		t.Fatalf("the reopened exit carried %v datagrams, want exactly 1", finalFlow)
	}
	if h := s.registry.firstHandle(); h == nil || h.info().Exit != "x-only" {
		t.Fatalf("registered exit = %+v, want x-only", h)
	}
}

// TestUDPFailoverSoftReopenAfterRefusedRetryIsNotFailover proves that when the
// one retry is refused but the soft avoid reopen of the preferred exit then
// carries the flow, no failover counter or warning is emitted: no different exit
// actually carried the flow.
func TestUDPFailoverSoftReopenAfterRefusedRetryIsNotFailover(t *testing.T) {
	echo := startUDPEcho(t)
	var carriedMu sync.Mutex
	var carried *echoUDPFlow
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		s.udpSelector.exit = "x-first"
		s.udpSelector.previewExit = "x-second"
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(req engineUDPFlowRequest) (engineUDPFlow, error) {
			if req.UDPFailover {
				return nil, &engine.UDPFlowError{
					Failure: &contract.Failure{Kind: contract.Timeout, Path: contract.PathPool, Message: "recent failure"},
					Avoid:   true,
				}
			}
			fl, err := newEchoUDPFlow(echo.LocalAddr().(*net.UDPAddr))
			if err != nil {
				return nil, err
			}
			carriedMu.Lock()
			carried = fl
			carriedMu.Unlock()
			return fl, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.11:443"), []byte("one"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "one" {
		t.Fatalf("soft-reopen reply = %q", got)
	}
	waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 3 }, "refused retry and soft reopen")
	reqs := s.udpEngine.requests()
	if reqs[1].Exit != "x-second" || !reqs[1].UDPFailover {
		t.Fatalf("retry request = %+v, want the previewed x-second", reqs[1])
	}
	if reqs[2].Exit != "x-first" || reqs[2].UDPFailover {
		t.Fatalf("soft reopen = %+v, want the preferred x-first without the hint", reqs[2])
	}
	if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 ||
		s.udpCounters.get(contract.UDPCounterFailoverSuccess) != 0 ||
		s.udpCounters.get(contract.UDPCounterFailoverRefused) != 0 {
		t.Fatalf("soft reopen counted a failover: attempts %d, success %d, refused %d",
			s.udpCounters.get(contract.UDPCounterFailoverAttempts),
			s.udpCounters.get(contract.UDPCounterFailoverSuccess),
			s.udpCounters.get(contract.UDPCounterFailoverRefused))
	}
	if hasUDPWarning(s.warnings(), contract.UDPWarningFailoverUsed) {
		t.Fatalf("warnings = %v, want no failover warning when the preferred exit carried", s.warnings())
	}
	carriedMu.Lock()
	finalFlow := carried
	carriedMu.Unlock()
	if finalFlow == nil || finalFlow.sent() != 1 {
		t.Fatalf("the reopened exit carried %v datagrams, want exactly 1", finalFlow)
	}
	if h := s.registry.firstHandle(); h == nil || h.info().Exit != "x-first" {
		t.Fatalf("registered exit = %+v, want x-first", h)
	}
}

func TestUDPFailoverUsesRealPoolPreviewAndEngineRefusal(t *testing.T) {
	echo := startUDPEcho(t)
	uuid := "11111111-1111-4111-8111-111111111111"
	engineRecord := contract.Record{
		ID: "x-first", DedupeKey: "sha256:x-first", Protocol: contract.ProtocolVLESS,
		Server: "127.0.0.1", Port: 1, Credentials: contract.Credentials{UserID: uuid},
		Transport: contract.TransportTLS, Security: contract.SecurityTLS,
		Flow: "xtls-rprx-vision", Status: contract.RecordUnknown,
	}
	eng, err := engine.Start(engine.Options{
		Exits: []contract.Record{engineRecord}, PolicyVersion: 1, LogLevel: "none",
		External: failoverExternalHandoff{},
	})
	if err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := eng.Stop(ctx); err != nil {
			t.Errorf("stop engine: %v", err)
		}
	})
	second := engineRecord
	second.ID = "x-second"
	second.DedupeKey = "sha256:x-second"
	second.Order = 1
	state := contract.State{
		Mode: contract.ModeTargeted, PolicyVersion: 1,
		Records: []contract.Record{engineRecord, second},
	}
	dialer := pool.NewDialer(func() (contract.Snapshot, bool) {
		return contract.Snapshot{State: state}, true
	}, nil, nil)

	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
	})
	s.f.opts.UDPSelector = dialer
	s.f.opts.UDPEngine = splitFailoverEngine{real: eng, echo: echo.LocalAddr().(*net.UDPAddr)}

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.77:443"), []byte("one"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "one" {
		t.Fatalf("real-path failover reply = %q", got)
	}
	if h := s.registry.firstHandle(); h == nil || h.info().Exit != "x-second" {
		t.Fatalf("registered exit = %+v, want x-second", h)
	}
	// The preview excluded the first exit without changing the shared current
	// selection, and the successful retry blocked no datagram.
	if got := dialer.Current(); got != "x-first" {
		t.Fatalf("preview changed the shared current exit to %q", got)
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 0 {
		t.Fatalf("blocked_capability = %d after a successful retry, want 0", got)
	}
}

func TestUDPFailoverDoesNotRetryNonCapabilityFailures(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"timeout", &engine.UDPFlowError{Failure: &contract.Failure{
			Kind: contract.Timeout, Path: contract.PathPool, Message: "timeout",
		}}},
		{"ambiguous", &engine.UDPFlowError{Failure: &contract.Failure{
			Kind: contract.DestinationUnconfirmed, Path: contract.PathPool, Message: "ambiguous",
		}}},
		{"payload", &engine.UDPFlowError{
			Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "payload"},
			Counter: contract.UDPCounterBlockedPayload,
		}},
		{"sidecar", &engine.UDPFlowError{
			Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "sidecar"},
			Counter: contract.UDPCounterBlockedCapability,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = contract.UDPModeOnFallback
				s.udpFailover = true
				s.udpDirect.server = echo
				s.udpSelector.exit = "x-first"
				s.udpSelector.previewExit = "x-second"
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
				}
				s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) { return nil, tc.err }
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.71:443"), []byte("x"))
			if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "x" {
				t.Fatalf("direct fallback reply = %q", got)
			}
			if s.udpEngine.count() != 1 || s.udpSelector.previewCalls() != 0 {
				t.Fatalf("non-capability failure retried: opens=%d previews=%d", s.udpEngine.count(), s.udpSelector.previewCalls())
			}
			if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 {
				t.Fatalf("failover_attempts = %d, want 0", s.udpCounters.get(contract.UDPCounterFailoverAttempts))
			}
		})
	}
}

// TestUDPFailoverOffOrUnwiredDoesNotPreview pins the opt-in gate: the default
// off value and a nil UDPFailover wiring both keep an explicit capability
// refusal non-retryable, so a wiring defect cannot enable a preview or retry.
func TestUDPFailoverOffOrUnwiredDoesNotPreview(t *testing.T) {
	cases := []struct {
		name   string
		unwire bool
	}{
		{name: "off"},
		{name: "nil-wiring", unwire: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(t, func(s *testStack) {
				s.udpMode = contract.UDPModeOnBlock
				s.udpFailover = false
				s.udpSelector.exit = "x-first"
				s.udpSelector.previewExit = "x-second"
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
				}
				s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
					return nil, udpCapabilityError()
				}
			})
			if tc.unwire {
				s.f.opts.UDPFailover = nil
			}
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.76:443"), []byte("x"))
			waitFor(t, 5*time.Second, func() bool {
				return s.udpCounters.get(contract.UDPCounterBlockedCapability) == 1
			}, "explicit capability refusal")
			if s.udpEngine.count() != 1 || s.udpSelector.previewCalls() != 0 {
				t.Fatalf("off/unwired failover retried: opens=%d previews=%d", s.udpEngine.count(), s.udpSelector.previewCalls())
			}
			if got := s.udpCounters.get(contract.UDPCounterFailoverAttempts); got != 0 {
				t.Fatalf("failover_attempts = %d, want 0", got)
			}
			if hasUDPWarning(s.warnings(), contract.UDPWarningFailoverUsed) {
				t.Fatalf("warnings = %v, want no failover warning", s.warnings())
			}
		})
	}
}

func TestUDPFailoverDoesNotRetryAfterSend(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpFailover = true
		s.udpDirect.server = echo
		s.udpSelector.exit = "x-first"
		s.udpSelector.previewExit = "x-second"
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			fl := newTestUDPFlow(0)
			fl.sendErr = udpCapabilityError()
			return fl, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.72:443"), []byte("x"))
	if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "x" {
		t.Fatalf("direct fallback reply = %q", got)
	}
	if s.udpEngine.count() != 1 || s.udpSelector.previewCalls() != 0 {
		t.Fatalf("send-time refusal retried: opens=%d previews=%d", s.udpEngine.count(), s.udpSelector.previewCalls())
	}
	if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 {
		t.Fatalf("failover_attempts = %d, want 0", s.udpCounters.get(contract.UDPCounterFailoverAttempts))
	}
}

func TestUDPFailoverManualPinDoesNotFailOver(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		// A manual pin ignores the exclude list, so preview returns the pin.
		s.udpSelector.exit = "x-pin"
		s.udpSelector.previewExit = "x-pin"
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, udpCapabilityError()
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.73:443"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedCapability) == 1
	}, "pinned capability refusal")
	if s.udpEngine.count() != 1 {
		t.Fatalf("manual pin was retried: opens=%d", s.udpEngine.count())
	}
	if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 {
		t.Fatalf("manual pin used failover: attempts=%d", s.udpCounters.get(contract.UDPCounterFailoverAttempts))
	}
	reqs := s.udpEngine.requests()
	if reqs[0].Exit != "x-pin" {
		t.Fatalf("pinned exit = %q, want x-pin", reqs[0].Exit)
	}
}

func TestUDPFailoverRetryFailureKeepsExistingPolicy(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode contract.UDPMode
	}{
		{"on-block", contract.UDPModeOnBlock},
		{"on-fallback", contract.UDPModeOnFallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = tc.mode
				s.udpFailover = true
				s.udpDirect.server = echo
				s.udpSelector.exit = "x-first"
				s.udpSelector.previewExit = "x-second"
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
				}
				s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
					return nil, udpCapabilityError()
				}
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.74:443"), []byte("x"))
			if tc.mode == contract.UDPModeOnFallback {
				if _, got := readUDPReply(t, client, 3*time.Second); string(got) != "x" {
					t.Fatalf("all-fail fallback reply = %q", got)
				}
			} else {
				waitFor(t, 5*time.Second, func() bool {
					return s.udpCounters.get(contract.UDPCounterBlockedCapability) == 1
				}, "all-fail block")
			}
			waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 2 }, "one retry")
			if s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 1 ||
				s.udpCounters.get(contract.UDPCounterFailoverSuccess) != 0 ||
				s.udpCounters.get(contract.UDPCounterFailoverRefused) != 1 {
				t.Fatalf("all-fail counters = attempts %d, success %d, refused %d",
					s.udpCounters.get(contract.UDPCounterFailoverAttempts),
					s.udpCounters.get(contract.UDPCounterFailoverSuccess),
					s.udpCounters.get(contract.UDPCounterFailoverRefused))
			}
			// One datagram was blocked once in on-block. In on-fallback the
			// direct attempt carried it, so no blocked datagram is counted.
			wantBlocked := uint64(1)
			if tc.mode == contract.UDPModeOnFallback {
				wantBlocked = 0
			}
			if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != wantBlocked {
				t.Fatalf("blocked_capability = %d, want %d for one all-fail datagram", got, wantBlocked)
			}
			if tc.mode == contract.UDPModeOnBlock {
				if s.udpDirect.count() != 0 {
					t.Fatalf("on-block all-fail went direct %d time(s)", s.udpDirect.count())
				}
			} else if s.udpDirect.count() != 1 {
				t.Fatalf("on-fallback all-fail direct = %d, want 1", s.udpDirect.count())
			}
		})
	}
}

func TestUDPFailoverStalePreviewCancelsRetry(t *testing.T) {
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpFailover = true
		s.udpSelector.exit = "x-first"
		s.udpSelector.previewExit = "x-second"
		s.udpSelector.previewErr = &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Message: "policy changed",
		}
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1, Reason: contract.ReasonApprovedRule}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, udpCapabilityError()
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.75:443"), []byte("x"))
	waitFor(t, 5*time.Second, func() bool { return s.udpEngine.count() == 1 }, "first refusal")
	waitFor(t, 5*time.Second, func() bool { return s.udpSelector.previewCalls() == 1 }, "stale preview")
	if s.udpEngine.count() != 1 || s.udpCounters.get(contract.UDPCounterFailoverAttempts) != 0 {
		t.Fatalf("stale preview retried: opens=%d attempts=%d", s.udpEngine.count(), s.udpCounters.get(contract.UDPCounterFailoverAttempts))
	}
	if got := s.udpCounters.get(contract.UDPCounterBlockedCapability); got != 1 {
		t.Fatalf("blocked_capability = %d, want 1 for the one dropped datagram", got)
	}
}
