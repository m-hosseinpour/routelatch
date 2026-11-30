package control

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/conns"
	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/frontend"
)

// These tests pin the direct-path payload bound added for §11.8: an oversize
// datagram must be refused deterministically (EMSGSIZE) rather than accepted by
// a loopback or jumbo-MTU socket, so the on-fallback/on-block counters are
// honest.

func echoUDPAddr(t *testing.T, ip net.IP) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
	if err != nil {
		if ip.To4() == nil {
			t.Skipf("IPv6 loopback is unavailable: %v", err)
		}
		t.Fatalf("udp echo %s: %v", ip, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], src)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr)
}

func TestDirectUDPDialerPayloadBound(t *testing.T) {
	cases := []struct {
		name string
		ip   net.IP
		host string
		cap  int
	}{
		{"ipv4", net.IPv4(127, 0, 0, 1), "127.0.0.1", contract.UDPPayloadIPv4},
		{"ipv6", net.IPv6loopback, "::1", contract.UDPPayloadIPv6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := echoUDPAddr(t, tc.ip)
			addr := net.JoinHostPort(tc.host, strconv.Itoa(echo.Port))
			dst := dest(t, addr)
			d := newDirectUDPDialer(frontend.NewSelfPorts(nil), nil)
			conn, err := d.DialUDP(context.Background(), dst)
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			defer conn.Close()

			if _, err := conn.Write(udpPayload(tc.cap)); err != nil {
				t.Fatalf("write at the cap (%d): %v", tc.cap, err)
			}
			buf := make([]byte, tc.cap)
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, err := conn.Read(buf)
			if err != nil || n != tc.cap {
				t.Fatalf("echo at the cap: n=%d err=%v", n, err)
			}

			_, err = conn.Write(udpPayload(tc.cap + 1))
			if err == nil {
				t.Fatalf("an over-cap datagram (%d) reached the direct socket", tc.cap+1)
			}
			if !errors.Is(err, syscall.EMSGSIZE) {
				t.Fatalf("over-cap error %v does not wrap EMSGSIZE", err)
			}
			if strings.Contains(err.Error(), strconv.Itoa(echo.Port)) {
				t.Fatalf("over-cap error leaked the destination: %q", err)
			}

			// The socket itself is untouched: a datagram inside the bound still
			// crosses the same direct connection.
			if _, err := conn.Write(udpPayload(1200)); err != nil {
				t.Fatalf("write after a refused datagram: %v", err)
			}
			n, err = conn.Read(buf)
			if err != nil || n != 1200 {
				t.Fatalf("echo after a refused datagram: n=%d err=%v", n, err)
			}
		})
	}
}

func udpPayload(n int) []byte {
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(i * 13)
	}
	return p
}

// poolRouter answers "pool" for every destination so the payload policy, not a
// real rule set, chooses the route.
type poolRouter struct{}

func (poolRouter) Decide(context.Context, contract.Destination) (contract.Decision, error) {
	return contract.Decision{Route: contract.RoutePool, PolicyVersion: 1}, nil
}

func (poolRouter) PolicyVersion() contract.PolicyVersion { return 1 }

type countingUDPDirect struct {
	inner frontend.UDPDirectDialer
	mu    sync.Mutex
	calls int
}

func (d *countingUDPDirect) DialUDP(ctx context.Context, dst contract.Destination) (net.Conn, error) {
	d.mu.Lock()
	d.calls++
	d.mu.Unlock()
	return d.inner.DialUDP(ctx, dst)
}

func (d *countingUDPDirect) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// TestUDPOversizeDirectPolicy covers §11.8 end to end with the production
// direct dialer: 1473/1500-byte datagrams in on-fallback are attempted directly
// (policy_fallbacks + udp_direct_fallback) and dropped as blocked_payload when
// the direct path refuses them; on-block drops them without any direct attempt.
func TestUDPOversizeDirectPolicy(t *testing.T) {
	for _, tc := range []struct {
		mode        contract.UDPMode
		size        int
		wantDirect  int
		wantBlocked uint64
		wantFall    uint64
	}{
		{contract.UDPModeOnFallback, 1473, 1, 1, 1},
		{contract.UDPModeOnFallback, 1500, 1, 1, 1},
		{contract.UDPModeOnBlock, 1473, 0, 1, 0},
		{contract.UDPModeOnBlock, 1500, 0, 1, 0},
	} {
		name := string(tc.mode) + "/" + strconv.Itoa(tc.size)
		t.Run(name, func(t *testing.T) {
			echo := echoUDPAddr(t, net.IPv4(127, 0, 0, 1))
			mode := tc.mode
			sink := &udpTestCounterSink{}
			direct := &countingUDPDirect{inner: newDirectUDPDialer(frontend.NewSelfPorts(nil), nil)}
			fe, err := frontend.New(frontend.Options{
				Router:      poolRouter{},
				Pool:        &fakePool{},
				Direct:      &countingDirect{inner: newDirectDialer(nil, nil)},
				Registry:    conns.New(),
				UDPMode:     func() contract.UDPMode { return mode },
				UDPEngine:   &engine.Engine{},
				UDPSelector: udpTestSelector{},
				UDPDirect:   direct,
				UDPCounters: sink,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := fe.Start("127.0.0.1:0", "127.0.0.1:0"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = fe.Stop(context.Background()) })

			control, relay, ok := udpAssociate(t, fe.SOCKSAddr().String())
			if !ok {
				t.Fatal("UDP association was refused")
			}
			defer control.Close()
			client, err := net.DialUDP("udp", nil, relay)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()

			// SOCKS5 UDP header: RSV(2)=0, FRAG=0, ATYP=1 IPv4 + port.
			header := []byte{0, 0, 0, 1, 127, 0, 0, 1, byte(echo.Port >> 8), byte(echo.Port)}
			datagram := append(header, udpPayload(tc.size)...)
			if _, err := client.Write(datagram); err != nil {
				t.Fatal(err)
			}

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if sink.get(contract.UDPCounterBlockedPayload) == tc.wantBlocked &&
					sink.get(contract.UDPCounterPolicyFallbacks) == tc.wantFall {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if got := sink.get(contract.UDPCounterBlockedPayload); got != tc.wantBlocked {
				t.Fatalf("blocked_payload = %d, want %d", got, tc.wantBlocked)
			}
			if got := sink.get(contract.UDPCounterPolicyFallbacks); got != tc.wantFall {
				t.Fatalf("policy_fallbacks = %d, want %d", got, tc.wantFall)
			}
			if got := direct.count(); got != tc.wantDirect {
				t.Fatalf("direct attempts = %d, want %d", got, tc.wantDirect)
			}
			// No echo may come back: the over-cap datagram was not delivered.
			_ = client.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
			buf := make([]byte, 2048)
			if n, _, err := client.ReadFromUDP(buf); err == nil {
				t.Fatalf("oversize datagram was delivered back (%d bytes)", n)
			}
		})
	}
}
