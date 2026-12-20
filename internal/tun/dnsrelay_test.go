package tun

import (
	"context"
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
		_ = second.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = first.Write([]byte("held"))
		select {
		case <-peer.udpSeen:
		case <-time.After(time.Second):
			t.Fatal("first datagram did not reach the peer")
		}
		_, _ = second.Write([]byte("over-limit"))
		// Give the relay time to read and drop the overflow while the single
		// concurrency slot is still held.
		time.Sleep(100 * time.Millisecond)
		if peer.seenUDP() != nil {
			t.Fatal("concurrency-limited datagram reached the peer")
		}
		close(peer.gate)
		buf := make([]byte, 32)
		if n, err := first.Read(buf); err != nil || string(buf[:n]) != "held" {
			t.Fatalf("first datagram reply=%q err=%v", buf[:n], err)
		}
		// Once the slot is free the dropped datagram must not surface from a
		// hidden queue at either the peer or the overflow client.
		select {
		case queued := <-peer.udpSeen:
			t.Fatalf("overflow datagram was queued and forwarded: %q", queued)
		case <-time.After(250 * time.Millisecond):
		}
		_ = second.SetDeadline(time.Now().Add(150 * time.Millisecond))
		if n, err := second.Read(buf); err == nil {
			t.Fatalf("overflow datagram received a reply: %q", buf[:n])
		}
	})
}

func waitRelayIdle(t *testing.T, relay *dnsRelay, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		relay.mu.Lock()
		upstream := len(relay.upstream)
		relay.mu.Unlock()
		if len(relay.sem) == 0 && upstream == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay goroutines/upstream connections linger: sem=%d upstream=%d", len(relay.sem), upstream)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDNSRelayUpdateAndCloseRejectStaleUpstreamBeforeWrite(t *testing.T) {
	t.Run("update-switches-target", func(t *testing.T) {
		peerA := startRelayPeer(t)
		peerB := startRelayPeer(t)
		dialed := make(chan struct{})
		release := make(chan struct{})
		opts := defaultRelayOptions()
		opts.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{Timeout: opts.dialTimeout}).DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if address == peerA.target {
				close(dialed)
				<-release
			}
			return conn, nil
		}
		relay, err := newDNSRelay(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer relay.Close()
		relay.Update(contract.DNSModePool, peerA.target, true)
		client, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if _, err := client.Write([]byte("stale-a")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-dialed:
		case <-time.After(time.Second):
			t.Fatal("stale query did not dial the old target")
		}
		// Switch while the old-generation goroutine is between dial and write.
		relay.Update(contract.DNSModePool, peerB.target, true)
		close(release)
		waitRelayIdle(t, relay, time.Second)
		select {
		case got := <-peerA.udpSeen:
			t.Fatalf("old target received post-switch datagram: %q", got)
		default:
		}
		_ = client.SetDeadline(time.Now().Add(150 * time.Millisecond))
		buf := make([]byte, 32)
		if n, err := client.Read(buf); err == nil {
			t.Fatalf("stale query received a reply: %q", buf[:n])
		}
		_ = client.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := client.Write([]byte("fresh-b")); err != nil {
			t.Fatal(err)
		}
		n, err := client.Read(buf)
		if err != nil || string(buf[:n]) != "fresh-b" {
			t.Fatalf("fresh query reply=%q err=%v", buf[:n], err)
		}
		select {
		case got := <-peerB.udpSeen:
			if string(got) != "fresh-b" {
				t.Fatalf("new target received %q", got)
			}
		case <-time.After(time.Second):
			t.Fatal("new target did not receive the fresh datagram")
		}
		if got := peerA.seenUDP(); got != nil {
			t.Fatalf("old target received stray datagram: %q", got)
		}
	})

	t.Run("close-during-dial", func(t *testing.T) {
		peer := startRelayPeer(t)
		dialed := make(chan struct{})
		release := make(chan struct{})
		opts := defaultRelayOptions()
		opts.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{Timeout: opts.dialTimeout}).DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			if address == peer.target {
				close(dialed)
				<-release
			}
			return conn, nil
		}
		relay, err := newDNSRelay(opts)
		if err != nil {
			t.Fatal(err)
		}
		relay.Update(contract.DNSModePool, peer.target, true)
		client, err := net.Dial("udp", relay.Target())
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if _, err := client.Write([]byte("stale-close")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-dialed:
		case <-time.After(time.Second):
			t.Fatal("query did not dial the target")
		}
		if err := relay.Close(); err != nil {
			t.Fatal(err)
		}
		close(release)
		waitRelayIdle(t, relay, time.Second)
		select {
		case got := <-peer.udpSeen:
			t.Fatalf("closed relay sent datagram: %q", got)
		default:
		}
	})
}

func TestDNSRelayUpdateClosesInFlightUDP(t *testing.T) {
	peerA := startRelayPeerGated(t, true)
	peerB := startRelayPeer(t)
	opts := defaultRelayOptions()
	opts.responseWindow = 5 * time.Second
	relay, err := newDNSRelay(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	relay.Update(contract.DNSModePool, peerA.target, true)
	client, err := net.Dial("udp", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Write([]byte("held-a")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-peerA.udpSeen:
	case <-time.After(time.Second):
		t.Fatal("in-flight query did not reach the old target")
	}
	relay.Update(contract.DNSModePool, peerB.target, true)
	// The old upstream socket must be closed even though the gated peer has
	// not answered; cancellation must not wait for the response window.
	waitRelayIdle(t, relay, 500*time.Millisecond)
	close(peerA.gate)
	_ = client.SetDeadline(time.Now().Add(150 * time.Millisecond))
	buf := make([]byte, 32)
	if n, err := client.Read(buf); err == nil {
		t.Fatalf("old in-flight reply reached the client: %q", buf[:n])
	}
	_ = client.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Write([]byte("new-b")); err != nil {
		t.Fatal(err)
	}
	if n, err := client.Read(buf); err != nil || string(buf[:n]) != "new-b" {
		t.Fatalf("new target reply=%q err=%v", buf[:n], err)
	}
}

type holdingTCPPeer struct {
	target         string
	ln             net.Listener
	seen           chan []byte
	upstreamClosed chan struct{}
}

func startHoldingTCPPeer(t *testing.T) *holdingTCPPeer {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &holdingTCPPeer{
		target:         ln.Addr().String(),
		ln:             ln,
		seen:           make(chan []byte, 8),
		upstreamClosed: make(chan struct{}, 8),
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				var length [2]byte
				if _, err := io.ReadFull(conn, length[:]); err != nil {
					p.upstreamClosed <- struct{}{}
					return
				}
				payload := make([]byte, int(binary.BigEndian.Uint16(length[:])))
				if _, err := io.ReadFull(conn, payload); err != nil {
					p.upstreamClosed <- struct{}{}
					return
				}
				p.seen <- payload
				_, _ = io.Copy(io.Discard, conn)
				p.upstreamClosed <- struct{}{}
			}(conn)
		}
	}()
	return p
}

func TestDNSRelayUpdateAndCloseCloseEstablishedUpstreamTCP(t *testing.T) {
	for _, closeRelay := range []bool{false, true} {
		name := "update"
		if closeRelay {
			name = "close"
		}
		t.Run(name, func(t *testing.T) {
			peer := startHoldingTCPPeer(t)
			opts := defaultRelayOptions()
			opts.responseWindow = 5 * time.Second
			relay, err := newDNSRelay(opts)
			if err != nil {
				t.Fatal(err)
			}
			relay.Update(contract.DNSModePool, peer.target, true)
			client, err := net.Dial("tcp", relay.Target())
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			writeDNSFrame(t, client, []byte("held-tcp"))
			select {
			case got := <-peer.seen:
				if string(got) != "held-tcp" {
					t.Fatalf("upstream saw %q", got)
				}
			case <-time.After(time.Second):
				t.Fatal("query did not reach the upstream TCP peer")
			}
			if closeRelay {
				if err := relay.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				relay.Update(contract.DNSModeDirect, "", false)
			}
			select {
			case <-peer.upstreamClosed:
			case <-time.After(time.Second):
				t.Fatal("established upstream TCP connection lingered")
			}
			_ = client.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := client.Read(make([]byte, 1)); err == nil {
				t.Fatal("client TCP session remained open after the relay switch")
			}
			if !closeRelay {
				defer relay.Close()
			}
			waitRelayIdle(t, relay, time.Second)
		})
	}
}

func relayNonLoopbackIPv4(t *testing.T) net.IP {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Skipf("interfaces unavailable: %v", err)
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip != nil && !ip.IsLoopback() && !ip.IsUnspecified() {
				return ip
			}
		}
	}
	t.Skip("no non-loopback IPv4 interface for a real-socket source check")
	return nil
}

func TestDNSRelayRejectsNonLoopbackRealSocketSources(t *testing.T) {
	sourceIP := relayNonLoopbackIPv4(t)
	peer := startRelayPeer(t)
	relay, err := newDNSRelay(defaultRelayOptions())
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	relay.Update(contract.DNSModePool, peer.target, true)

	udp, err := net.ListenPacket("udp4", net.JoinHostPort(sourceIP.String(), "0"))
	if err != nil {
		t.Skipf("cannot bind non-loopback UDP source: %v", err)
	}
	defer udp.Close()
	relayAddr, err := net.ResolveUDPAddr("udp4", relay.Target())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := udp.WriteTo([]byte("foreign-udp"), relayAddr); err != nil {
		t.Skipf("cannot send from non-loopback UDP source: %v", err)
	}
	_ = udp.SetDeadline(time.Now().Add(200 * time.Millisecond))
	if n, _, err := udp.ReadFrom(make([]byte, 32)); err == nil {
		t.Fatalf("relay answered non-loopback UDP source (%d bytes)", n)
	}
	if got := peer.seenUDP(); got != nil {
		t.Fatalf("relay forwarded non-loopback UDP source: %q", got)
	}

	dialer := &net.Dialer{Timeout: time.Second, LocalAddr: &net.TCPAddr{IP: sourceIP}}
	client, err := dialer.Dial("tcp", relay.Target())
	if err != nil {
		t.Skipf("cannot connect from non-loopback TCP source: %v", err)
	}
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(500 * time.Millisecond))
	_, _ = client.Write([]byte{0, 4, 'b', 'a', 'd', '!'})
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Fatal("relay kept a non-loopback TCP source session open")
	}
	time.Sleep(100 * time.Millisecond)
	if got := peer.seenTCP(); got != nil {
		t.Fatalf("relay forwarded non-loopback TCP source: %q", got)
	}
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
