package engine_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// These tests are the R43-3 loopback evidence for XHTTP UDP: the pinned core is
// the exit, a loopback UDP echo is the destination, and the engine dials through
// the exit. H2 TLS, REALITY over H2 and H3/QUIC are exercised on IPv4 and IPv6
// with the pooled payload caps. No public exit or network destination is used.

// realityTestKeypair returns a REALITY server private key and the matching
// client public key in the raw base64 form the pinned core expects.
func realityTestKeypair(t *testing.T) (privateKey, publicKey string) {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("reality key: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(key.Bytes()),
		base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
}

// newRealityCoverTest starts a loopback TLS server whose certificate the REALITY
// exit steals. It never receives authenticated traffic.
func newRealityCoverTest(t *testing.T, certFile, keyFile string) string {
	t.Helper()
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("cover certificate: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"http/1.1"},
	})
	if err != nil {
		t.Fatalf("cover listen: %v", err)
	}
	srv := &http.Server{
		ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

// TestUDPXHTTPTransportMatrix proves the pinned core carries datagrams over
// XHTTP for VLESS and Trojan. TLS H2 uses packet-up/stream-up/stream-one;
// REALITY is H2-only and its default is stream-one, so it is exercised with
// stream-one and stream-up. H3 requires TLS ALPN exactly ["h3"] and is the same
// XHTTP-over-XUDP path over QUIC.
func TestUDPXHTTPTransportMatrix(t *testing.T) {
	certFile, keyFile, pin := tlsFixture(t)
	coverAddr := newRealityCoverTest(t, certFile, keyFile)
	realityPrivate, realityPublic := realityTestKeypair(t)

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
	cells := []struct {
		name     string
		security contract.Security
		alpn     []string
		modes    []string
		h3       bool
	}{
		{"tls-h2", contract.SecurityTLS, []string{"h2"}, []string{"packet-up", "stream-up", "stream-one"}, false},
		{"reality-h2", contract.SecurityReality, nil, []string{"stream-one", "stream-up"}, false},
		{"tls-h3", contract.SecurityTLS, []string{"h3"}, []string{"packet-up", "stream-up", "stream-one"}, true},
	}

	for _, proto := range []string{"vless", "trojan"} {
		for _, cell := range cells {
			for _, mode := range cell.modes {
				for _, fam := range families {
					name := proto + "/" + cell.name + "/" + mode + "/" + fam.name
					t.Run(name, func(t *testing.T) {
						echo := udpEchoPeerAt(t, fam.ip)
						secret := randomUUID(t)
						port := freePort(t)
						if cell.h3 {
							port = freeUDPPort(t, fam.ip)
						}
						spec := exitSpec{
							Protocol:  proto,
							Port:      int(port),
							Listen:    fam.listen,
							Transport: "xhttp",
							Path:      "/rl-udp-xhttp",
							Mode:      "auto",
						}
						if proto == "vless" {
							spec.UUID = secret
						} else {
							spec.Password = secret
						}
						switch cell.security {
						case contract.SecurityTLS:
							spec.CertFile, spec.KeyFile, spec.SNI, spec.ALPN = certFile, keyFile, "rl.test", cell.alpn
						case contract.SecurityReality:
							spec.RealityDest = coverAddr
							spec.RealityServerName = "rl.test"
							spec.RealityPrivateKey = realityPrivate
							spec.RealityShortIDs = []string{"ab12"}
						}
						exit := startExit(t, spec)

						id := "x-" + sanitizedTestName(name)
						var rec contract.Record
						if proto == "vless" {
							rec = vlessRecord(id, fam.listen, uint16(exit.port), secret, nil)
						} else {
							rec = trojanRecord(id, fam.listen, uint16(exit.port), secret, nil)
						}
						rec.Transport = contract.TransportXHTTP
						rec.Path = "/rl-udp-xhttp"
						rec.XHTTPExtra = map[string]any{"mode": mode}
						rec.Security = cell.security
						switch cell.security {
						case contract.SecurityTLS:
							rec.SNI = "rl.test"
							rec.ALPN = cell.alpn
							rec.PinnedPeerCertSHA256 = pin
						case contract.SecurityReality:
							rec.SNI = "rl.test"
							rec.Fingerprint = "chrome"
							rec.PublicKey = realityPublic
							rec.ShortID = "ab12"
							rec.SpiderX = "/"
						}
						e := startEngine(t, 1, rec)

						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), fam.target(uint16(echo.Port))))
						if err != nil {
							t.Fatalf("%s did not carry a UDP flow: %v", name, err)
						}
						defer flow.Close()

						for _, size := range []int{1200, 1400, fam.payloadCap} {
							payload := make([]byte, size)
							for i := range payload {
								payload[i] = byte(i*19 + size)
							}
							if err := flow.Send(payload, time.Now().Add(5*time.Second)); err != nil {
								t.Fatalf("send %d bytes: %v", size, err)
							}
							buf := make([]byte, contract.UDPPayloadIPv4)
							n, err := flow.Recv(buf, time.Now().Add(10*time.Second))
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
					})
				}
			}
		}
	}
}

func sanitizedTestName(name string) string {
	out := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		switch name[i] {
		case '/', ' ':
			out = append(out, '-')
		default:
			out = append(out, name[i])
		}
	}
	return string(out)
}
