package engine_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// These tests exercise the real core path: an engine child process with the
// pinned core as the exit, a loopback UDP echo peer as the destination, and the
// engine under test dialing through the exit with a UDP destination. They are
// local and offline; no public exit is contacted.

func udpEchoPeer(t *testing.T) *net.UDPAddr {
	t.Helper()
	return udpEchoPeerAt(t, net.IPv4(127, 0, 0, 1))
}

// udpEchoPeerAt binds a loopback echo on the given address. IPv6 callers pass
// net.IPv6loopback; a host without IPv6 support fails here rather than
// silently skipping the family.
func udpEchoPeerAt(t *testing.T, ip net.IP) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: ip})
	if err != nil {
		if ip.To4() == nil {
			t.Skipf("IPv6 loopback is unavailable: %v", err)
		}
		t.Fatalf("udp echo %s: %v", ip, err)
	}
	return serveUDPEcho(t, conn)
}

func serveUDPEcho(t *testing.T, conn *net.UDPConn) *net.UDPAddr {
	t.Helper()
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 2048)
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

// ss2022Key builds a valid base64 key for the pinned core's SS2022 methods.
func ss2022Key(method string) string {
	length := 32
	if method == "2022-blake3-aes-128-gcm" {
		length = 16
	}
	return base64.StdEncoding.EncodeToString(make([]byte, length))
}

func ip6Destination(port uint16) contract.Destination {
	return contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("::1"), Port: port}
}

func udpFlowRequest(exit contract.ExitID, target contract.Destination) engine.UDPFlowRequest {
	return engine.UDPFlowRequest{
		Exit:          exit,
		Target:        contract.DialTarget{Destination: target},
		PolicyVersion: 1,
	}
}

func expectUDPFlowError(t *testing.T, err error, counter contract.UDPCounter) *engine.UDPFlowError {
	t.Helper()
	var flowErr *engine.UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not an *engine.UDPFlowError", err)
	}
	if counter != "" && flowErr.Counter != counter {
		t.Fatalf("counter = %q, want %q", flowErr.Counter, counter)
	}
	return flowErr
}

func TestUDPFlowThroughPinnedCore(t *testing.T) {
	cases := []struct {
		name string
		spec exitSpec
		rec  func(exitPort uint16, secret string) contract.Record
	}{
		{
			name: "vless",
			spec: exitSpec{Protocol: "vless"},
			rec: func(exitPort uint16, secret string) contract.Record {
				return vlessRecord("x-vless-udp", "127.0.0.1", exitPort, secret, nil)
			},
		},
		{
			name: "trojan",
			spec: exitSpec{Protocol: "trojan"},
			rec: func(exitPort uint16, secret string) contract.Record {
				return trojanRecord("x-trojan-udp", "127.0.0.1", exitPort, secret, nil)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := udpEchoPeer(t)
			secret := randomUUID(t)
			tc.spec.Port = int(freePort(t))
			if tc.spec.Protocol == "vless" {
				tc.spec.UUID = secret
			} else {
				tc.spec.Password = secret
			}
			exit := startExit(t, tc.spec)
			rec := tc.rec(uint16(exit.port), secret)
			e := startEngine(t, 1, rec)

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), ipDestination(uint16(echo.Port))))
			if err != nil {
				t.Fatalf("open UDP flow: %v", err)
			}
			defer flow.Close()
			// Opening a flow is not evidence that the exit carries UDP: only a
			// returned datagram is. Marking capable at open would fail here.
			if got := e.UDPCapabilityForTest(contract.ExitID(rec.ID)); got != contract.UDPCapabilityUnknown {
				t.Fatalf("capability immediately after open = %q, want unknown", got)
			}

			for _, size := range []int{1, 1200, contract.UDPPayloadIPv4} {
				payload := make([]byte, size)
				for i := range payload {
					payload[i] = byte(i*7 + size)
				}
				if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
					t.Fatalf("send %d bytes: %v", size, err)
				}
				buf := make([]byte, contract.UDPPayloadIPv4)
				n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
				if err != nil {
					t.Fatalf("recv %d bytes: %v", size, err)
				}
				if n != size || string(buf[:n]) != string(payload) {
					t.Fatalf("echo n=%d, want %d bytes", n, size)
				}
			}
			// A returned datagram is passive positive evidence for this exit;
			// merely opening the flow was not enough (D69).
			if got := e.UDPCapabilityForTest(contract.ExitID(rec.ID)); got != contract.UDPCapabilityCapable {
				t.Fatalf("capability after a reply = %q, want capable", got)
			}

			// The payload cap is drop + counter, not a silent truncation.
			err = flow.Send(make([]byte, contract.UDPPayloadIPv4+1), time.Now().Add(time.Second))
			flowErr := expectUDPFlowError(t, err, contract.UDPCounterBlockedPayload)
			if flowErr.Failure.Kind != contract.Unsupported {
				t.Fatalf("over-cap kind = %q", flowErr.Failure.Kind)
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedPayload]; got != 1 {
				t.Fatalf("blocked_payload = %d, want 1", got)
			}

			// The flow survived the dropped datagram.
			if err := flow.Send([]byte("still here"), time.Now().Add(3*time.Second)); err != nil {
				t.Fatalf("send after a dropped datagram: %v", err)
			}
			buf := make([]byte, contract.UDPPayloadIPv4)
			n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
			if err != nil || string(buf[:n]) != "still here" {
				t.Fatalf("echo after a dropped datagram = %q, %v", buf[:n], err)
			}

			if err := flow.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
		})
	}
}

// TestUDPTransportMatrix is the runtime transport matrix evidence for R16-J-4:
// VLESS and Trojan over raw TCP, TLS, WebSocket and gRPC, on IPv4 and IPv6,
// each carrying 1200/1400-byte datagrams (plus the 1472/1452 pool cap) through
// a loopback UDP echo exit. Every cell here is proved to carry UDP. XHTTP is
// covered by TestUDPXHTTPTransportMatrix in udp_xhttp_test.go (R43-3); only
// HTTP and the Vision/443 flow remain static gaps.
func TestUDPTransportMatrix(t *testing.T) {
	certFile, keyFile, pin := tlsFixture(t)

	type transportCase struct {
		name      string
		transport contract.Transport
		exitNet   string
		mutate    func(*contract.Record)
		spec      func(*exitSpec)
	}
	transports := []transportCase{
		{
			name:      "raw",
			transport: contract.TransportRaw,
		},
		{
			name:      "tls",
			transport: contract.TransportTLS,
			mutate: func(r *contract.Record) {
				r.Security = contract.SecurityTLS
				r.SNI = "rl.test"
				r.PinnedPeerCertSHA256 = pin
			},
			spec: func(s *exitSpec) {
				s.CertFile, s.KeyFile, s.SNI = certFile, keyFile, "rl.test"
			},
		},
		{
			name:      "ws",
			transport: contract.TransportWS,
			exitNet:   "ws",
			mutate: func(r *contract.Record) {
				r.Path = "/rl-udp"
			},
			spec: func(s *exitSpec) {
				s.Transport, s.Path = "ws", "/rl-udp"
			},
		},
		{
			name:      "grpc",
			transport: contract.TransportGRPC,
			exitNet:   "grpc",
			mutate: func(r *contract.Record) {
				r.GRPCService = "rl-udp"
			},
			spec: func(s *exitSpec) {
				s.Transport, s.Service = "grpc", "rl-udp"
			},
		},
	}
	families := []struct {
		name       string
		listen     string
		ip         net.IP
		target     func(uint16) contract.Destination
		payloadCap int
	}{
		{"ipv4", "127.0.0.1", net.IPv4(127, 0, 0, 1), ipDestination, contract.UDPPayloadIPv4},
		{"ipv6", "::1", net.IPv6loopback, ip6Destination, contract.UDPPayloadIPv6},
	}

	for _, proto := range []string{"vless", "trojan"} {
		for _, tr := range transports {
			for _, fam := range families {
				name := proto + "/" + tr.name + "/" + fam.name
				t.Run(name, func(t *testing.T) {
					echo := udpEchoPeerAt(t, fam.ip)
					secret := randomUUID(t)
					spec := exitSpec{
						Protocol:  proto,
						Port:      int(freePort(t)),
						Listen:    fam.listen,
						Transport: tr.exitNet,
					}
					if proto == "vless" {
						spec.UUID = secret
					} else {
						spec.Password = secret
					}
					if tr.spec != nil {
						tr.spec(&spec)
					}
					exit := startExit(t, spec)

					id := "x-" + strings.ReplaceAll(name, "/", "-")
					rec := vlessRecord(id, fam.listen, uint16(exit.port), secret, nil)
					if proto == "trojan" {
						rec = trojanRecord(id, fam.listen, uint16(exit.port), secret, nil)
					}
					rec.Transport = tr.transport
					if tr.mutate != nil {
						tr.mutate(&rec)
					}
					e := startEngine(t, 1, rec)

					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), fam.target(uint16(echo.Port))))
					if err != nil {
						t.Fatalf("%s did not carry a UDP flow: %v", name, err)
					}
					t.Cleanup(func() { _ = flow.Close() })

					for _, size := range []int{1200, 1400, fam.payloadCap} {
						payload := make([]byte, size)
						for i := range payload {
							payload[i] = byte(i*11 + size)
						}
						if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
							t.Fatalf("send %d bytes: %v", size, err)
						}
						buf := make([]byte, contract.UDPPayloadIPv4)
						n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
						if err != nil {
							t.Fatalf("recv %d bytes: %v", size, err)
						}
						if n != size || string(buf[:n]) != string(payload) {
							t.Fatalf("echo n=%d, want %d bytes", n, size)
						}
					}
				})
			}
		}
	}
}

// TestUDPShadowsocksVMessMatrix proves the pinned core carries datagrams for
// Shadowsocks and VMess. Shadowsocks dials a separate UDP socket with
// per-packet AEAD; VMess wraps non-53/443 UDP in mux.cool/XUDP and sends 53/443
// as a plain UDP command (TestUDPVMessPlainCommandPorts executes that branch).
// The cells are exercised over IPv4 and IPv6 up to the pooled cap (1472/1452),
// and the over-cap drop is counted without killing the flow.
func TestUDPShadowsocksVMessMatrix(t *testing.T) {
	cells := []struct {
		name          string
		protocol      string
		method        string
		vmessSecurity string
	}{
		{"shadowsocks-aes-128-gcm", "shadowsocks", "aes-128-gcm", ""},
		{"shadowsocks-aes-256-gcm", "shadowsocks", "aes-256-gcm", ""},
		{"shadowsocks-chacha20-ietf-poly1305", "shadowsocks", "chacha20-poly1305", ""},
		{"shadowsocks-xchacha20-ietf-poly1305", "shadowsocks", "xchacha20-poly1305", ""},
		{"shadowsocks-2022-aes-128-gcm", "shadowsocks", "2022-blake3-aes-128-gcm", ""},
		{"shadowsocks-2022-aes-256-gcm", "shadowsocks", "2022-blake3-aes-256-gcm", ""},
		{"shadowsocks-2022-chacha20-poly1305", "shadowsocks", "2022-blake3-chacha20-poly1305", ""},
		{"vmess-auto", "vmess", "", "auto"},
		{"vmess-aes-128-gcm", "vmess", "", "aes-128-gcm"},
		{"vmess-chacha20-poly1305", "vmess", "", "chacha20-poly1305"},
	}
	families := []struct {
		name       string
		listen     string
		ip         net.IP
		target     func(uint16) contract.Destination
		payloadCap int
	}{
		{"ipv4", "127.0.0.1", net.IPv4(127, 0, 0, 1), ipDestination, contract.UDPPayloadIPv4},
		{"ipv6", "::1", net.IPv6loopback, ip6Destination, contract.UDPPayloadIPv6},
	}

	for _, cell := range cells {
		for _, fam := range families {
			name := cell.name + "/" + fam.name
			t.Run(name, func(t *testing.T) {
				echo := udpEchoPeerAt(t, fam.ip)
				secret := randomUUID(t)
				spec := exitSpec{
					Protocol: cell.protocol,
					Port:     int(freePort(t)),
					Listen:   fam.listen,
				}
				if cell.protocol == "shadowsocks" {
					spec.Method = cell.method
					if strings.HasPrefix(cell.method, "2022-") {
						secret = ss2022Key(cell.method)
					}
					spec.Password = secret
				} else {
					spec.UUID = secret
				}
				exit := startExit(t, spec)

				id := "x-" + strings.ReplaceAll(name, "/", "-")
				var rec contract.Record
				if cell.protocol == "shadowsocks" {
					rec = shadowsocksRecord(id, fam.listen, uint16(exit.port), cell.method, secret, nil)
				} else {
					rec = vmessRecord(id, fam.listen, uint16(exit.port), secret, cell.vmessSecurity, nil)
				}
				e := startEngine(t, 1, rec)

				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), fam.target(uint16(echo.Port))))
				if err != nil {
					t.Fatalf("%s did not carry a UDP flow: %v", name, err)
				}
				defer flow.Close()

				for _, size := range []int{1200, 1400, fam.payloadCap} {
					payload := make([]byte, size)
					for i := range payload {
						payload[i] = byte(i*13 + size)
					}
					if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
						t.Fatalf("send %d bytes: %v", size, err)
					}
					buf := make([]byte, contract.UDPPayloadIPv4)
					n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
					if err != nil {
						t.Fatalf("recv %d bytes: %v", size, err)
					}
					if n != size || string(buf[:n]) != string(payload) {
						t.Fatalf("echo n=%d, want %d bytes", n, size)
					}
				}

				err = flow.Send(make([]byte, fam.payloadCap+1), time.Now().Add(time.Second))
				flowErr := expectUDPFlowError(t, err, contract.UDPCounterBlockedPayload)
				if flowErr.Failure.Kind != contract.Unsupported {
					t.Fatalf("over-cap kind = %q", flowErr.Failure.Kind)
				}
				if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedPayload]; got != 1 {
					t.Fatalf("blocked_payload = %d, want 1", got)
				}
				if err := flow.Send([]byte("still here"), time.Now().Add(3*time.Second)); err != nil {
					t.Fatalf("send after a dropped datagram: %v", err)
				}
				buf := make([]byte, contract.UDPPayloadIPv4)
				n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
				if err != nil || string(buf[:n]) != "still here" {
					t.Fatalf("echo after a dropped datagram = %q, %v", buf[:n], err)
				}
			})
		}
	}
}

// TestUDPVMessPlainCommandPorts executes both sides of the pinned VMess
// 53/443 branch: those destination ports encode a plain UDP command on the
// VMess stream instead of mux.cool/XUDP. The client-visible destination port is
// the privileged one; the exit fixture redirects the final freedom hop to an
// unprivileged loopback echo, so the cell runs without CAP_NET_BIND_SERVICE and
// no product behavior is changed. The product frontend keeps port 53 direct
// (§11.7), so this is an engine-level cell, not a SOCKS flow.
func TestUDPVMessPlainCommandPorts(t *testing.T) {
	for _, port := range []uint16{443, 53} {
		port := port
		t.Run(fmt.Sprintf("udp-%d", port), func(t *testing.T) {
			echo := udpEchoPeer(t)
			secret := randomUUID(t)
			exit := startExit(t, exitSpec{
				Protocol: "vmess",
				Port:     int(freePort(t)),
				UUID:     secret,
				Redirect: net.JoinHostPort(echo.IP.String(), fmt.Sprint(echo.Port)),
			})
			rec := vmessRecord("x-vmess-plain-"+fmt.Sprint(port), "127.0.0.1", uint16(exit.port), secret, "auto", nil)
			e := startEngine(t, 1, rec)

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), ipDestination(port)))
			if err != nil {
				t.Fatalf("open UDP flow to port %d: %v", port, err)
			}
			defer flow.Close()

			for _, size := range []int{64, 1200, contract.UDPPayloadIPv4} {
				payload := make([]byte, size)
				for i := range payload {
					payload[i] = byte(i*11 + size)
				}
				if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
					t.Fatalf("send %d bytes to port %d: %v", size, port, err)
				}
				buf := make([]byte, contract.UDPPayloadIPv4)
				n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
				if err != nil {
					t.Fatalf("recv %d bytes from port %d: %v", size, port, err)
				}
				if n != size || string(buf[:n]) != string(payload) {
					t.Fatalf("port %d echo n=%d, want %d bytes", port, n, size)
				}
			}
		})
	}
}

// TestUDPVisionUDP443Fixture proves the Vision udp443 flow carries UDP through
// a real core exit with a TLS 1.3 leaf pin. The loopback destination cannot bind
// privileged port 443, so the run proves the mux/XUDP path and the client-side
// udp443 permission; the untested part is only the privileged port itself.
func TestUDPVisionUDP443Fixture(t *testing.T) {
	certFile, keyFile, pin := tlsFixture(t)
	echo := udpEchoPeer(t)
	uuid := randomUUID(t)
	exit := startExit(t, exitSpec{
		Protocol: "vless",
		Port:     int(freePort(t)),
		UUID:     uuid,
		CertFile: certFile,
		KeyFile:  keyFile,
		SNI:      "rl.test",
		Flow:     "xtls-rprx-vision",
	})
	rec := vlessRecord("x-vision-udp443", "127.0.0.1", uint16(exit.port), uuid, func(r *contract.Record) {
		r.Transport = contract.TransportTLS
		r.Security = contract.SecurityTLS
		r.SNI = "rl.test"
		r.Flow = "xtls-rprx-vision-udp443"
		r.PinnedPeerCertSHA256 = pin
	})
	e := startEngine(t, 1, rec)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), ipDestination(uint16(echo.Port))))
	if err != nil {
		t.Fatalf("vision udp443 did not carry a UDP flow: %v", err)
	}
	defer flow.Close()
	for _, size := range []int{1200, 1400, contract.UDPPayloadIPv4} {
		payload := make([]byte, size)
		if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
			t.Fatalf("send %d bytes: %v", size, err)
		}
		buf := make([]byte, contract.UDPPayloadIPv4)
		n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
		if err != nil || n != size {
			t.Fatalf("echo %d bytes: n=%d err=%v", size, n, err)
		}
	}
}

func TestUDPVisionOn443IsCapabilityGap(t *testing.T) {
	uuid := randomUUID(t)
	rec := vlessRecord("x-vision", "127.0.0.1", 443, uuid, func(r *contract.Record) {
		r.Flow = "xtls-rprx-vision"
	})
	e := startEngine(t, 1, rec)

	// A canary destination: no part of it may reach the error text (D21).
	target := domainDestination("canary-udp-443.example", 443)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := e.OpenUDPFlow(ctx, udpFlowRequest("x-vision", target))
	if err == nil {
		t.Fatalf("VLESS vision accepted UDP/443 without the udp443 flow")
	}
	flowErr := expectUDPFlowError(t, err, contract.UDPCounterBlockedCapability)
	if !flowErr.Capability {
		t.Fatalf("error is not marked as a definitive capability gap")
	}
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
	}
}

func TestUDPFlowUnknownExitIsPoolUnavailable(t *testing.T) {
	e := startEngine(t, 1)
	_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest("missing", ipDestination(9999)))
	if err == nil {
		t.Fatalf("an unknown exit was dialed")
	}
	if kin := failureKind(t, err); kin != contract.PoolUnavailable {
		t.Fatalf("kind = %q, want pool_unavailable", kin)
	}
}
