package control

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/egress"
)

// TestDirectDialWithActiveBypass covers the TUN-active direct path: a live
// egress controller must not break ordinary direct destinations, whether the
// caller supplied a hostname or an IP literal (docs/contracts.md §2.5, §10.6).
// The hostname leg runs everywhere because loopback dials deliberately skip the
// interface bind; the IP leg additionally proves the bind path with a real
// local interface address and skips on hosts that have none.
func TestDirectDialWithActiveBypass(t *testing.T) {
	t.Run("hostname", func(t *testing.T) {
		echo := listenEcho(t, "127.0.0.1:0")
		ctrl := egress.NewController()
		if err := ctrl.Activate("lo"); err != nil {
			t.Fatalf("activate bypass: %v", err)
		}
		defer ctrl.Deactivate()

		dst := contract.Destination{Kind: contract.DestDomain, Host: "localhost", Port: echo.port}
		conn, err := newDirectDialer(nil, ctrl).DialDirect(context.Background(), dst)
		if err != nil {
			t.Fatalf("direct hostname dial with active bypass: %v", err)
		}
		defer conn.Close()
		assertEcho(t, conn, "tun-hostname")
	})

	t.Run("ip-bind", func(t *testing.T) {
		iface, addr, ok := localInterfaceIPv4()
		if !ok {
			t.Skip("no non-loopback IPv4 interface address is available")
		}
		echo := listenEcho(t, net.JoinHostPort(addr, "0"))
		ctrl := egress.NewController()
		if err := ctrl.Activate(iface); err != nil {
			t.Fatalf("activate bypass: %v", err)
		}
		defer ctrl.Deactivate()

		ip, err := netip.ParseAddr(addr)
		if err != nil {
			t.Fatalf("parse %q: %v", addr, err)
		}
		dst := contract.Destination{Kind: contract.DestIP, Addr: ip, Port: echo.port}
		conn, err := newDirectDialer(nil, ctrl).DialDirect(context.Background(), dst)
		if err != nil {
			if errors.Is(err, syscall.EPERM) {
				t.Skip("this kernel does not allow unprivileged SO_BINDTODEVICE")
			}
			t.Fatalf("direct IP dial with active bypass: %v", err)
		}
		defer conn.Close()
		assertEcho(t, conn, "tun-ip")
	})
}

type echoListener struct {
	ln   net.Listener
	port uint16
}

func listenEcho(t *testing.T, addr string) *echoListener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("echo listen %s: %v", addr, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 1024)
				if n, _ := c.Read(buf); n > 0 {
					_, _ = c.Write(buf[:n])
				}
			}()
		}
	}()
	return &echoListener{ln: ln, port: uint16(ln.Addr().(*net.TCPAddr).Port)}
}

func assertEcho(t *testing.T, conn net.Conn, payload string) {
	t.Helper()
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatalf("write echo: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(buf) != payload {
		t.Fatalf("echo = %q, want %q", buf, payload)
	}
}

// localInterfaceIPv4 returns the default physical interface and one of its
// IPv4 addresses. It never changes the host configuration.
func localInterfaceIPv4() (string, string, bool) {
	iface, err := egress.DiscoverInterface()
	if err != nil || iface == "" {
		return "", "", false
	}
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return "", "", false
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return "", "", false
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || ip.IsLoopback() {
			continue
		}
		return iface, ip.String(), true
	}
	return "", "", false
}
