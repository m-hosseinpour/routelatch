package tun

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
)

type relayPeer struct {
	target  string
	udpSeen chan []byte
	tcpSeen chan []byte
	gate    chan struct{}
	mu      sync.Mutex
	closed  bool
	tcpLn   net.Listener
	udpConn net.PacketConn
}

func startRelayPeer(t *testing.T) *relayPeer {
	t.Helper()
	return startRelayPeerGated(t, false)
}

func startRelayPeerGated(t *testing.T, gated bool) *relayPeer {
	t.Helper()
	var tcp net.Listener
	var udp net.PacketConn
	var err error
	for i := 0; i < 8; i++ {
		tcp, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := tcp.Addr().(*net.TCPAddr).Port
		udp, err = net.ListenPacket("udp4", net.JoinHostPort("127.0.0.1", itoa(port)))
		if err == nil {
			break
		}
		_ = tcp.Close()
		tcp = nil
	}
	if tcp == nil || udp == nil {
		t.Fatalf("bind relay peer: %v", err)
	}
	p := &relayPeer{
		target:  tcp.Addr().String(),
		udpSeen: make(chan []byte, 64),
		tcpSeen: make(chan []byte, 64),
		tcpLn:   tcp,
		udpConn: udp,
	}
	if gated {
		p.gate = make(chan struct{})
	}
	t.Cleanup(func() { _ = tcp.Close(); _ = udp.Close() })
	go func() {
		buf := make([]byte, maxRelayUDPSize+1)
		for {
			n, addr, err := udp.ReadFrom(buf)
			if err != nil {
				return
			}
			payload := append([]byte(nil), buf[:n]...)
			select {
			case p.udpSeen <- payload:
			default:
			}
			if p.gate != nil {
				<-p.gate
			}
			_, _ = udp.WriteTo(payload, addr)
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var length [2]byte
				if _, err := io.ReadFull(conn, length[:]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(length[:]))
				payload := make([]byte, n)
				if _, err := io.ReadFull(conn, payload); err != nil {
					return
				}
				p.mu.Lock()
				select {
				case p.tcpSeen <- payload:
				default:
				}
				p.mu.Unlock()
				if _, err := conn.Write(length[:]); err != nil {
					return
				}
				_, _ = conn.Write(payload)
			}(conn)
		}
	}()
	return p
}

func (p *relayPeer) seenUDP() []byte {
	select {
	case b := <-p.udpSeen:
		return b
	default:
		return nil
	}
}

func (p *relayPeer) seenTCP() []byte {
	select {
	case b := <-p.tcpSeen:
		return b
	default:
		return nil
	}
}

func writeDNSFrame(t *testing.T, conn net.Conn, payload []byte) {
	t.Helper()
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(payload)))
	if _, err := conn.Write(append(length[:], payload...)); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func readDNSFrame(t *testing.T, conn net.Conn) []byte {
	t.Helper()
	var length [2]byte
	if _, err := io.ReadFull(conn, length[:]); err != nil {
		t.Fatalf("read frame length: %v", err)
	}
	payload := make([]byte, int(binary.BigEndian.Uint16(length[:])))
	if _, err := io.ReadFull(conn, payload); err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return payload
}

func TestDNSRelayForwardsRawUDPAndTCPAndSwitchesTarget(t *testing.T) {
	peerA := startRelayPeer(t)
	peerB := startRelayPeer(t)
	relay, err := newDNSRelay(defaultRelayOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if normalized, ok := contract.NormalizeLoopbackTarget(relay.Target()); !ok || normalized != relay.Target() {
		t.Fatalf("relay target=%q, want canonical loopback", relay.Target())
	}
	relay.Update(contract.DNSModePool, peerA.target, true)
	if !relay.Healthy() {
		t.Fatal("fresh pool relay is not healthy")
	}

	udpClient, err := net.Dial("udp", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	defer udpClient.Close()
	_ = udpClient.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := udpClient.Write([]byte("raw-udp")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 64)
	n, err := udpClient.Read(got)
	if err != nil {
		t.Fatalf("UDP relay reply: %v", err)
	}
	if string(got[:n]) != "raw-udp" {
		t.Fatalf("UDP reply=%q", got[:n])
	}
	select {
	case seen := <-peerA.udpSeen:
		if string(seen) != "raw-udp" {
			t.Fatalf("peer UDP=%q", seen)
		}
	case <-time.After(time.Second):
		t.Fatal("peer did not see forwarded UDP")
	}

	tcpClient, err := net.Dial("tcp", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	defer tcpClient.Close()
	_ = tcpClient.SetDeadline(time.Now().Add(2 * time.Second))
	writeDNSFrame(t, tcpClient, []byte("raw-tcp"))
	if got := string(readDNSFrame(t, tcpClient)); got != "raw-tcp" {
		t.Fatalf("TCP reply=%q", got)
	}
	select {
	case seen := <-peerA.tcpSeen:
		if string(seen) != "raw-tcp" {
			t.Fatalf("peer TCP=%q", seen)
		}
	case <-time.After(time.Second):
		t.Fatal("peer did not see forwarded TCP")
	}

	// Switching the target cancels the old state and forwards only to the new
	// loopback target.
	relay.Update(contract.DNSModePool, peerB.target, true)
	if _, err := udpClient.Write([]byte("to-b")); err != nil {
		t.Fatal(err)
	}
	n, err = udpClient.Read(got)
	if err != nil || string(got[:n]) != "to-b" {
		t.Fatalf("target switch UDP reply=%q err=%v", got[:n], err)
	}
	select {
	case seen := <-peerB.udpSeen:
		if string(seen) != "to-b" {
			t.Fatalf("peer B UDP=%q", seen)
		}
	case <-time.After(time.Second):
		t.Fatal("peer B did not see forwarded UDP")
	}
	if seen := peerA.seenUDP(); seen != nil {
		t.Fatalf("old target saw post-switch datagram: %q", seen)
	}
}

func TestDNSRelayInertWhenDirectOrInvalidTarget(t *testing.T) {
	peer := startRelayPeer(t)
	relay, err := newDNSRelay(defaultRelayOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	sendUDP := func() {
		conn, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(150 * time.Millisecond))
		_, _ = conn.Write([]byte("inert"))
		buf := make([]byte, 16)
		if n, err := conn.Read(buf); err == nil {
			t.Fatalf("inert relay answered %q", buf[:n])
		}
	}
	assertTCPClosed := func() {
		conn, err := net.DialTimeout("tcp", relay.Target(), time.Second)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(150 * time.Millisecond))
		buf := make([]byte, 1)
		if _, err := conn.Read(buf); err == nil {
			t.Fatal("inert relay kept a TCP session open")
		}
	}

	relay.Update(contract.DNSModeDirect, "", false)
	sendUDP()
	assertTCPClosed()
	relay.Update(contract.DNSModePool, "", true)
	sendUDP()
	assertTCPClosed()
	relay.Update(contract.DNSModePool, "192.0.2.1:53", true)
	sendUDP()
	assertTCPClosed()
	relay.Update(contract.DNSModePool, "example.invalid:53", true)
	sendUDP()
	assertTCPClosed()
	if relay.Healthy() {
		t.Fatal("an inert relay reported healthy")
	}
	if peer.seenUDP() != nil || peer.seenTCP() != nil {
		t.Fatal("inert relay forwarded to the peer")
	}
}

func TestDNSRelaySourceValidation(t *testing.T) {
	cases := []struct {
		addr net.Addr
		want bool
	}{
		{&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53}, true},
		{&net.UDPAddr{IP: net.ParseIP("127.99.1.2"), Port: 1}, true},
		{&net.UDPAddr{IP: net.ParseIP("::1"), Port: 53}, true},
		{&net.UDPAddr{IP: net.ParseIP("192.0.2.1"), Port: 53}, false},
		{&net.UDPAddr{IP: net.ParseIP("2001:db8::1"), Port: 53}, false},
		{&net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 53}, true},
		{&net.TCPAddr{IP: net.ParseIP("198.51.100.1"), Port: 53}, false},
		{nil, false},
	}
	for _, tc := range cases {
		if got := relayLoopbackAddr(tc.addr); got != tc.want {
			t.Fatalf("relayLoopbackAddr(%v)=%v want %v", tc.addr, got, tc.want)
		}
	}
}

func TestDNSRelayCapsSizeConcurrencyRate(t *testing.T) {
	t.Run("size", func(t *testing.T) {
		peer := startRelayPeer(t)
		opts := defaultRelayOptions()
		opts.maxUDPPayload = 24
		opts.maxTCPMessage = 16
		relay, err := newDNSRelay(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer relay.Close()
		relay.Update(contract.DNSModePool, peer.target, true)
		conn, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(300 * time.Millisecond))
		_, _ = conn.Write(make([]byte, 25))
		buf := make([]byte, 32)
		if _, err := conn.Read(buf); err == nil {
			t.Fatal("oversize UDP datagram was answered")
		}
		if peer.seenUDP() != nil {
			t.Fatal("oversize UDP datagram was forwarded")
		}
		tcp, err := net.Dial("tcp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer tcp.Close()
		_ = tcp.SetDeadline(time.Now().Add(300 * time.Millisecond))
		writeDNSFrame(t, tcp, make([]byte, 17))
		if _, err := io.ReadFull(tcp, make([]byte, 1)); err == nil {
			t.Fatal("oversize TCP frame was answered")
		}
		if peer.seenTCP() != nil {
			t.Fatal("oversize TCP frame was forwarded")
		}
	})

	t.Run("rate", func(t *testing.T) {
		peer := startRelayPeer(t)
		opts := defaultRelayOptions()
		opts.ratePerSecond = 0.001
		opts.rateBurst = 1
		relay, err := newDNSRelay(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer relay.Close()
		relay.Update(contract.DNSModePool, peer.target, true)
		conn, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, _ = conn.Write([]byte("first"))
		buf := make([]byte, 32)
		if n, err := conn.Read(buf); err != nil || string(buf[:n]) != "first" {
			t.Fatalf("first datagram reply=%q err=%v", buf[:n], err)
		}
		select {
		case <-peer.udpSeen:
		case <-time.After(time.Second):
			t.Fatal("peer did not see first datagram")
		}
		_, _ = conn.Write([]byte("second"))
		_ = conn.SetDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := conn.Read(buf); err == nil {
			t.Fatal("rate-limited datagram was answered")
		}
		if peer.seenUDP() != nil {
			t.Fatal("rate-limited datagram was forwarded")
		}
	})

	t.Run("concurrency", func(t *testing.T) {
		peer := startRelayPeerGated(t, true)
		opts := defaultRelayOptions()
		opts.maxConcurrent = 1
		opts.ratePerSecond = 0
		opts.responseWindow = 2 * time.Second
		relay, err := newDNSRelay(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer relay.Close()
		relay.Update(contract.DNSModePool, peer.target, true)
		first, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer first.Close()
		second, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		_ = first.SetDeadline(time.Now().Add(2 * time.Second))
		_ = second.SetDeadline(time.Now().Add(600 * time.Millisecond))
		_, _ = first.Write([]byte("held"))
		select {
		case <-peer.udpSeen:
		case <-time.After(time.Second):
			t.Fatal("first datagram did not reach the peer")
		}
		_, _ = second.Write([]byte("over-limit"))
		if peer.seenUDP() != nil {
			// The peer might only queue the first one; drain and verify the
			// over-limit payload is not present.
			t.Fatal("concurrency-limited datagram reached the peer")
		}
		close(peer.gate)
		buf := make([]byte, 32)
		if _, err := first.Read(buf); err != nil {
			t.Fatalf("first datagram did not complete: %v", err)
		}
	})
}

func TestDNSRelayDeadTargetFailsClosed(t *testing.T) {
	addr, err := net.ResolveTCPAddr("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.ListenTCP("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	deadTarget := ln.Addr().String()
	_ = ln.Close()

	opts := defaultRelayOptions()
	opts.dialTimeout = 100 * time.Millisecond
	opts.responseWindow = 200 * time.Millisecond
	relay, err := newDNSRelay(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	relay.Update(contract.DNSModePool, deadTarget, true)
	if !relay.Healthy() {
		t.Fatal("relay did not start with the supplied fresh state")
	}
	conn, err := net.Dial("tcp", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	writeDNSFrame(t, conn, []byte("dead"))
	if _, err := io.ReadFull(conn, make([]byte, 1)); err == nil {
		t.Fatal("dead target produced a response")
	}
	deadline := time.Now().Add(time.Second)
	for relay.Healthy() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if relay.Healthy() {
		t.Fatal("dead target left the relay healthy")
	}
	// UDP dead target likewise produces no direct reply and no healthy claim.
	udp, err := net.Dial("udp", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	_ = udp.SetDeadline(time.Now().Add(400 * time.Millisecond))
	_, _ = udp.Write([]byte("dead-udp"))
	buf := make([]byte, 16)
	if _, err := udp.Read(buf); err == nil {
		t.Fatal("dead UDP target produced a response")
	}
}
