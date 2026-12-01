package frontend

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// The direct TUN path must look like one NAT mapping per source socket: ICE
// sends STUN and media to different destinations from the same socket and the
// peer later reaches the mapping STUN reported (docs/contracts.md §11.4). These
// tests pin the shared-session behavior without a TUN device.

func nonLoopbackIPv4(t *testing.T) net.IP {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("interface addresses: %v", err)
	}
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			continue
		}
		return append(net.IP(nil), ip...)
	}
	t.Skip("no non-loopback IPv4 address to exercise the direct association")
	return nil
}

func startUDPEchoOn(t *testing.T, ip net.IP) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("udp echo listen on %s: %v", ip, err)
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
	return conn.LocalAddr().(*net.UDPAddr)
}

func udpAddressDestination(t *testing.T, addr *net.UDPAddr) contract.Destination {
	t.Helper()
	return mustDestination(t, net.JoinHostPort(addr.IP.String(), strconv.Itoa(addr.Port)))
}

func TestUDPSharedDirectOneSessionPerAssociation(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	first := startUDPEchoOn(t, ip)
	second := startUDPEchoOn(t, ip)
	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpAssoc = dialer
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	firstDst := udpAddressDestination(t, first)
	secondDst := udpAddressDestination(t, second)
	sendUDPDatagram(t, client, relay, firstDst, []byte("first"))
	got, payload := readUDPReply(t, client, 2*time.Second)
	if string(payload) != "first" || got != firstDst {
		t.Fatalf("first reply = %q from %+v, want %q from %+v", payload, got, "first", firstDst)
	}
	sendUDPDatagram(t, client, relay, secondDst, []byte("second"))
	got, payload = readUDPReply(t, client, 2*time.Second)
	if string(payload) != "second" || got != secondDst {
		t.Fatalf("second reply = %q from %+v, want %q from %+v", payload, got, "second", secondDst)
	}

	sessions := dialer.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("associations opened %d direct sessions, want one shared session", len(sessions))
	}
	if dials := dialer.connectedDials(); len(dials) != 0 {
		t.Fatalf("IP destinations used the connected per-flow path: %+v", dials)
	}
}

func TestUDPSharedDirectDeliversPeerReflexiveSource(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	echo := startUDPEchoOn(t, ip)
	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpAssoc = dialer
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	sendUDPDatagram(t, client, relay, udpAddressDestination(t, echo), []byte("binding"))
	if _, payload := readUDPReply(t, client, 2*time.Second); string(payload) != "binding" {
		t.Fatalf("binding reply = %q", payload)
	}

	sessions := dialer.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	// A peer that the client never sent to reaches the mapping opened by the
	// STUN-like exchange. ICE calls this a peer-reflexive candidate; a
	// connected per-destination socket would drop it.
	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("peer listen: %v", err)
	}
	defer peer.Close()
	peerAddr := peer.LocalAddr().(*net.UDPAddr)
	mapping := &net.UDPAddr{IP: ip, Port: sessions[0].port()}
	if _, err := peer.WriteToUDP([]byte("peer-check"), mapping); err != nil {
		t.Fatalf("peer write to mapping: %v", err)
	}
	got, payload := readUDPReply(t, client, 2*time.Second)
	if string(payload) != "peer-check" {
		t.Fatalf("peer-reflexive reply = %q, want peer-check", payload)
	}
	if got.Kind != contract.DestIP || got.Addr != netip.MustParseAddr(peerAddr.IP.String()) || got.Port != uint16(peerAddr.Port) {
		t.Fatalf("reply header = %+v, want the peer source %s", got, peerAddr)
	}
}

func TestUDPOnFallbackUsesSharedSession(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	echo := startUDPEchoOn(t, ip)
	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpAssoc = dialer
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{
				Mode: contract.ModeProxyAll, Route: contract.RoutePool,
				Reason: contract.ReasonApprovedRule, PolicyVersion: 1,
			}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			return nil, &contract.Failure{Kind: contract.ConnectRefused, Path: contract.PathPool, Message: "pool exit refused"}
		}
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	sendUDPDatagram(t, client, relay, udpAddressDestination(t, echo), []byte("fallback"))
	got, payload := readUDPReply(t, client, 2*time.Second)
	if string(payload) != "fallback" {
		t.Fatalf("fallback reply = %q", payload)
	}
	if got.Port != uint16(echo.Port) {
		t.Fatalf("fallback reply header = %+v, want the echo destination", got)
	}
	sessions := dialer.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want one shared session after pool failure", len(sessions))
	}
	if dials := dialer.connectedDials(); len(dials) != 0 {
		t.Fatalf("fallback used the connected per-flow path: %+v", dials)
	}
	specs := s.registry.allSpecs()
	if len(specs) != 1 || specs[0].Decision.Route != contract.RouteDirect ||
		specs[0].Decision.Reason != UDPDirectFallbackReason {
		t.Fatalf("fallback decision = %+v, want direct/%s", specs, UDPDirectFallbackReason)
	}
}

func TestUDPOnFallbackSendFailureMigratesToSharedSession(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	echo := startUDPEchoOn(t, ip)
	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnFallback
		s.udpAssoc = dialer
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{
				Mode: contract.ModeProxyAll, Route: contract.RoutePool,
				Reason: contract.ReasonApprovedRule, PolicyVersion: 1,
			}, nil
		}
		s.udpEngine.fn = func(engineUDPFlowRequest) (engineUDPFlow, error) {
			fl := newTestUDPFlow(0)
			fl.sendErr = errors.New("the pooled stream reset")
			return fl, nil
		}
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	sendUDPDatagram(t, client, relay, udpAddressDestination(t, echo), []byte("migrate"))
	if _, payload := readUDPReply(t, client, 2*time.Second); string(payload) != "migrate" {
		t.Fatalf("migrated reply = %q", payload)
	}
	if opens := s.udpEngine.count(); opens != 1 {
		t.Fatalf("pool opens = %d, want one admitted pool flow before the Send failure", opens)
	}
	if sessions := dialer.sessionList(); len(sessions) != 1 {
		t.Fatalf("sessions = %d, want one shared session after Send migration", len(sessions))
	}
	if dials := dialer.connectedDials(); len(dials) != 0 {
		t.Fatalf("Send migration used the connected per-flow path: %+v", dials)
	}
	snap := s.registry.Snapshot()
	if len(snap) != 1 || snap[0].Route != contract.RouteDirect ||
		snap[0].Reason != UDPDirectFallbackReason {
		t.Fatalf("migrated decision = %+v, want direct/%s", snap, UDPDirectFallbackReason)
	}
}

func TestUDPSharedGateNotBypassedByPoolHeader(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	echo := startUDPEchoOn(t, ip)
	poolSink, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("pool sink: %v", err)
	}
	defer poolSink.Close()
	poolDst := udpAddressDestination(t, poolSink.LocalAddr().(*net.UDPAddr))

	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpAssoc = dialer
		s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
			if dst == poolDst {
				return contract.Decision{
					Mode: contract.ModeTargeted, Route: contract.RoutePool,
					Reason: contract.ReasonApprovedRule, PolicyVersion: 1,
				}, nil
			}
			return contract.Decision{
				Mode: contract.ModeTargeted, Route: contract.RouteDirect,
				Reason: contract.ReasonUnapproved, PolicyVersion: 1,
			}, nil
		}
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	directDst := udpAddressDestination(t, echo)
	sendUDPDatagram(t, client, relay, directDst, []byte("direct"))
	if _, payload := readUDPReply(t, client, 2*time.Second); string(payload) != "direct" {
		t.Fatalf("direct reply = %q", payload)
	}
	sendUDPDatagram(t, client, relay, poolDst, []byte("pool"))
	// The pool flow exists even though the fake engine never answers.
	a := udpAssociationFor(t, s, relay)
	waitAssociationFlows(t, a, 2)

	sessions := dialer.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	// Close the shared direct flow only; the pool flow remains. A datagram
	// whose source is the pool flow's header must not be credited to it and
	// bypass the "live shared direct flow" gate.
	_, err = s.registry.CloseConflicting(context.Background(), contract.CloseRuleChange, 2,
		func(info contract.ConnInfo) bool { return info.Destination == poolDst })
	if err != nil {
		t.Fatalf("close direct flow: %v", err)
	}
	waitAssociationFlows(t, a, 1)

	mapping := &net.UDPAddr{IP: ip, Port: sessions[0].port()}
	if _, err := poolSink.WriteToUDP([]byte("injected-from-pool-header"), mapping); err != nil {
		t.Fatalf("inject from pool header: %v", err)
	}
	if payload, ok := readUDPReplyWithin(t, client, 300*time.Millisecond); ok {
		t.Fatalf("pool-header datagram bypassed the shared-flow gate: %q", payload)
	}
}

func TestUDPSharedReaderExitReopensSession(t *testing.T) {
	ip := nonLoopbackIPv4(t)
	first := startUDPEchoOn(t, ip)
	second := startUDPEchoOn(t, ip)
	dialer := &testUDPAssocDialer{}
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpAssoc = dialer
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	control, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	defer control.Close()

	sendUDPDatagram(t, client, relay, udpAddressDestination(t, first), []byte("one"))
	if _, payload := readUDPReply(t, client, 2*time.Second); string(payload) != "one" {
		t.Fatalf("first reply = %q", payload)
	}
	sessions := dialer.sessionList()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	// Kill the reader; the association must forget the dead socket so the
	// next direct flow opens a fresh one instead of writing into a closed
	// socket with no reader.
	if err := sessions[0].Close(); err != nil {
		t.Fatalf("close session: %v", err)
	}
	a := udpAssociationFor(t, s, relay)
	waitDirectSlotEmpty(t, a)

	sendUDPDatagram(t, client, relay, udpAddressDestination(t, second), []byte("two"))
	if _, payload := readUDPReply(t, client, 2*time.Second); string(payload) != "two" {
		t.Fatalf("reply after reader exit = %q", payload)
	}
	if got := len(dialer.sessionList()); got != 2 {
		t.Fatalf("sessions after reader exit = %d, want a fresh second session", got)
	}
}

func udpAssociationFor(t *testing.T, s *testStack, relay *net.UDPAddr) *udpAssociation {
	t.Helper()
	s.f.udpMu.Lock()
	a := s.f.udpAssocs[uint16(relay.Port)]
	s.f.udpMu.Unlock()
	if a == nil {
		t.Fatalf("no UDP association for relay %s", relay)
	}
	return a
}

func waitAssociationFlows(t *testing.T, a *udpAssociation, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		got := len(a.flows)
		a.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("association flows = %d, want %d", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitDirectSlotEmpty(t *testing.T, a *udpAssociation) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.directMu.Lock()
		occupied := a.direct[0] != nil
		a.directMu.Unlock()
		if !occupied {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the dead shared direct session was not cleared")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
