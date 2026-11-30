package engine_test

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"routelatch/internal/contract"
)

// TestSocks5ConnectBypassReachesControlDial pins §10.6: the SOCKS5 exit is
// dialed by this package, so that TCP dial is engine egress too and must carry
// the TUN bypass control. The record's address is non-loopback TEST-NET-3; the
// fake control rejects the dial before any packet leaves, so the test stays
// offline and fast.
func TestSocks5ConnectBypassReachesControlDial(t *testing.T) {
	e := startEngine(t, 1, socksRecord("x-socks-bypass", "203.0.113.9", 1080, "", ""))

	errBypass := errors.New("fake bypass applied")
	var mu sync.Mutex
	var calls []string
	e.SetBypassForTest(func(network, address string, c syscall.RawConn) error {
		mu.Lock()
		calls = append(calls, network+" "+address)
		mu.Unlock()
		return errBypass
	})

	_, err := e.Dial(context.Background(), dialRequest("x-socks-bypass", domainDestination("canary.example", 443), 1))
	if !errors.Is(err, errBypass) {
		t.Fatalf("dial error = %v, want the bypass control's error", err)
	}
	mu.Lock()
	got := append([]string(nil), calls...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "tcp4 203.0.113.9:1080" {
		t.Fatalf("bypass calls = %v, want one on the non-loopback exit dial", got)
	}
}

// TestSocks5ConnectLoopbackSidecarSkipsBypass pins the loopback exemption: the
// hysteria2 sidecar's mixed inbound is 127.0.0.1, so its CONNECT dial must not
// be bound to the physical interface. The strict fake fails any dial it sees;
// the sidecar handshake still completes.
func TestSocks5ConnectLoopbackSidecarSkipsBypass(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{})
	sidecar := &staticSidecar{
		handoff: handoffAt(net.JoinHostPort("127.0.0.1", strconv.Itoa(int(p.port())))),
		ok:      true,
	}
	e := startEngineWithSidecar(t, sidecar, hysteria2Record("x-hy-connect"))

	var called atomic.Bool
	e.SetBypassForTest(func(network, address string, c syscall.RawConn) error {
		called.Store(true)
		return errors.New("a loopback sidecar must stay unbound")
	})

	res, err := e.Dial(context.Background(), dialRequest("x-hy-connect", domainDestination("canary.example", 443), 1))
	if err != nil {
		t.Fatalf("dial loopback sidecar: %v", err)
	}
	defer res.Conn.Close()
	if called.Load() {
		t.Fatalf("the bypass control was applied to the loopback sidecar dial")
	}
	if res.Proof != contract.ProofConfirmed {
		t.Fatalf("proof = %q, want confirmed", res.Proof)
	}
}
