package frontend

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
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
	waitFor(t, time.Second, func() bool { return len(s.registry.allSpecs()) == 1 }, "udp registry spec")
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
	waitFor(t, time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedFrag) == 1 }, "blocked_frag")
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
	waitFor(t, time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) >= 1 }, "blocked_pool")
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
	waitFor(t, time.Second, func() bool { return len(s.registry.allSpecs()) == 1 }, "fallback spec")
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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")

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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "closed flow")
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
	waitFor(t, time.Second, func() bool {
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

func TestUDPPayloadLimitBlockAndFallback(t *testing.T) {
	for _, tt := range []struct {
		mode          contract.UDPMode
		wantDirect    int
		wantBlocked   uint64
		wantFallbacks uint64
		wantWarning   contract.UDPWarning
	}{
		{contract.UDPModeOnBlock, 0, 1, 0, contract.UDPWarningBlocked},
		{contract.UDPModeOnFallback, 1, 0, 1, contract.UDPWarningDirectFallback},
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
			if tt.mode == contract.UDPModeOnFallback {
				// The direct attempt delivers the same oversized datagram, so it
				// is a visible policy fallback, not a blocked payload.
				if _, got := readUDPReply(t, client, 3*time.Second); len(got) != len(payload) {
					t.Fatalf("fallback reply length = %d, want %d", len(got), len(payload))
				}
			}
			waitFor(t, time.Second, func() bool {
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

// TestUDPOnFallbackPayloadDirectRejected pins §11.8: when the direct attempt
// rejects an over-cap datagram, the drop is blocked_payload (not a silent
// fallback and not blocked_direct_rejected).
func TestUDPOnFallbackPayloadDirectRejected(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.udpDirect.writeErr = errors.New("message too long")
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.27:9999"),
		make([]byte, contract.UDPPayloadIPv4+1))
	waitFor(t, time.Second, func() bool {
		return s.udpCounters.get(contract.UDPCounterBlockedPayload) == 1
	}, "blocked_payload after direct rejection")
	if got := s.udpCounters.get(contract.UDPCounterBlockedDirectRejected); got != 0 {
		t.Fatalf("blocked_direct_rejected = %d, want 0 for an over-cap direct rejection", got)
	}
	if got := s.udpCounters.get(contract.UDPCounterPolicyFallbacks); got != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", got)
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "rejected flow closes")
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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	if _, err := s.registry.CloseAll(context.Background(), contract.CloseModeSwitch); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "flow closed by sweep")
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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
	report, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOff)
	if err != nil {
		t.Fatalf("switch off: %v", err)
	}
	if report.Closed == 0 {
		t.Fatalf("switch off closed nothing")
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "off closes flow")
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
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
		}
		s.udpSelector.err = errors.New("pool unavailable")
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	sendUDPDatagram(t, client, relay, mustDestination(t, "203.0.113.21:9999"), []byte("a"))
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "fallback flow")
	report, err := s.f.ApplyUDPMode(context.Background(), contract.UDPModeOnBlock)
	if err != nil {
		t.Fatalf("switch block: %v", err)
	}
	if report.Closed != 1 {
		t.Fatalf("switch closed = %d, want 1", report.Closed)
	}
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 0 }, "fallback flow closed")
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
	waitFor(t, time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) == 1 }, "cap drop")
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
	waitFor(t, time.Second, func() bool { return s.f.udpFlowCount.Load() == 1 }, "flow")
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
	waitFor(t, time.Second, func() bool { return s.udpCounters.get(contract.UDPCounterBlockedPool) >= 1 }, "per-association cap")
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
