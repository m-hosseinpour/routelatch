package control

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/frontend"
)

// The production direct socket must accept a reply from any source, not only
// from the destination a flow last sent to. That is the endpoint-independent
// half of the full-cone mapping ICE needs (docs/contracts.md §11.4).
func TestDirectUDPAssociationCarriesPeerSource(t *testing.T) {
	echo, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("echo listen: %v", err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := echo.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteToUDP(buf[:n], addr)
		}
	}()

	dialer := newDirectUDPDialer(frontend.NewSelfPorts(nil), nil)
	session, err := dialer.OpenUDPAssociation(context.Background(), false)
	if err != nil {
		t.Fatalf("open association: %v", err)
	}
	defer session.Close()

	echoAddr := echo.LocalAddr().(*net.UDPAddr)
	target := contract.Destination{
		Kind: contract.DestIP,
		Addr: netip.MustParseAddr("127.0.0.1"),
		Port: uint16(echoAddr.Port),
	}
	if err := session.Send(target, []byte("probe"), time.Now().Add(time.Second)); err != nil {
		t.Fatalf("send: %v", err)
	}
	buf := make([]byte, 2048)
	n, src, err := session.Receive(buf, time.Now().Add(time.Second))
	if err != nil {
		t.Fatalf("receive echo: %v", err)
	}
	if string(buf[:n]) != "probe" || src.Port != target.Port {
		t.Fatalf("echo reply = %q from %+v, want probe from %+v", buf[:n], src, target)
	}

	peer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("peer listen: %v", err)
	}
	defer peer.Close()
	concrete, ok := session.(*directUDPSession)
	if !ok {
		t.Fatalf("session type = %T", session)
	}
	mapping := concrete.conn.LocalAddr().(*net.UDPAddr)
	peerAddr := peer.LocalAddr().(*net.UDPAddr)
	if _, err := peer.WriteToUDP([]byte("peer"), mapping); err != nil {
		t.Fatalf("peer write: %v", err)
	}
	n, src, err = session.Receive(buf, time.Now().Add(time.Second))
	if err != nil {
		t.Fatalf("receive peer: %v", err)
	}
	if string(buf[:n]) != "peer" || src.Port != uint16(peerAddr.Port) {
		t.Fatalf("peer reply = %q from %+v, want peer from %s", buf[:n], src, peerAddr)
	}
}

func TestDirectUDPAssociationIPv6(t *testing.T) {
	echo, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback})
	if err != nil {
		t.Skipf("IPv6 loopback is unavailable: %v", err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := echo.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteToUDP(buf[:n], addr)
		}
	}()

	dialer := newDirectUDPDialer(frontend.NewSelfPorts(nil), nil)
	session, err := dialer.OpenUDPAssociation(context.Background(), true)
	if err != nil {
		t.Fatalf("open IPv6 association: %v", err)
	}
	defer session.Close()

	echoAddr := echo.LocalAddr().(*net.UDPAddr)
	target := contract.Destination{
		Kind: contract.DestIP,
		Addr: netip.MustParseAddr("::1"),
		Port: uint16(echoAddr.Port),
	}
	if err := session.Send(target, []byte("v6"), time.Now().Add(time.Second)); err != nil {
		t.Fatalf("send IPv6: %v", err)
	}
	buf := make([]byte, 2048)
	n, src, err := session.Receive(buf, time.Now().Add(time.Second))
	if err != nil {
		t.Fatalf("receive IPv6: %v", err)
	}
	if string(buf[:n]) != "v6" || src.Port != target.Port || !src.Addr.Is6() {
		t.Fatalf("IPv6 reply = %q from %+v, want v6 from %+v", buf[:n], src, target)
	}
}
