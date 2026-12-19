package dnsforwarder

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestTLSVerificationFailClosed(t *testing.T) {
	cases := []struct {
		name string
		cert func(t *testing.T) tls.Certificate
	}{
		{
			name: "wrong-ip-san-trusted-ca",
			cert: func(t *testing.T) tls.Certificate {
				return testLeafCert(t, certIPs("203.0.113.99"), nil)
			},
		},
		{
			name: "untrusted-ca-correct-ip-san",
			cert: func(t *testing.T) tls.Certificate {
				return testUntrustedLeafCert(t, certIPs(testResolverV4), nil)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var httpHits atomic.Int64
			handler := func(w http.ResponseWriter, r *http.Request) {
				httpHits.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				http.Error(w, "should not be reached", http.StatusInternalServerError)
			}
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", tc.cert(t), true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			var reasons []FailureReason
			var mu sync.Mutex
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				OnFailure: func(reason FailureReason) {
					mu.Lock()
					reasons = append(reasons, reason)
					mu.Unlock()
				},
			})
			query := queryA(t, 0x9999, "secret-canary.example.test.")
			got := mustUDPExchange(t, target, query)
			assertServFail(t, got, 0x9999)
			if rec.Count() != 1 {
				t.Fatalf("dial count = %d, want 1 (fail closed, no retry)", rec.Count())
			}
			if httpHits.Load() != 0 {
				t.Fatalf("HTTP request count = %d, want 0 after TLS rejection", httpHits.Load())
			}
			for _, sni := range fixture.SNIs() {
				if sni != "" {
					t.Fatalf("unexpected SNI %q for IP-literal resolver", sni)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(reasons) == 0 || reasons[len(reasons)-1] != FailureResolverTLSInvalid {
				t.Fatalf("failure reasons = %v, want %q", reasons, FailureResolverTLSInvalid)
			}
			if f.LastFailure() != FailureResolverTLSInvalid {
				t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), FailureResolverTLSInvalid)
			}
		})
	}
}

func TestIPv6UpstreamAndIPLiteralNoSNI(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV6), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		aaaa := [16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x42}
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aaaaAnswer(req.Questions[0].Name, aaaa)}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp6", "[::1]:0", cert, true, true, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://["+testResolverV6+"]/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	query := buildQuery(t, 0xaaaa, "ipv6.example.test.", dnsmessage.TypeAAAA, 1232, nil)
	got := mustUDPExchange(t, target, query)
	if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
		t.Fatalf("RCODE = %d, want 0", rcode)
	}
	msg := parseDNSMessage(t, got)
	if len(msg.Answers) != 1 {
		t.Fatalf("answers = %d, want 1", len(msg.Answers))
	}
	aaaa, ok := msg.Answers[0].Body.(*dnsmessage.AAAAResource)
	if !ok || aaaa.AAAA[15] != 0x42 {
		t.Fatalf("AAAA answer = %#v", msg.Answers[0].Body)
	}
	reqs := log.list()
	if len(reqs) != 1 || reqs[0].Proto != "HTTP/2.0" {
		t.Fatalf("requests = %+v", reqs)
	}
	addrs := rec.Addrs()
	if len(addrs) != 1 || addrs[0] != "["+testResolverV6+"]:443" {
		t.Fatalf("dial addrs = %v", addrs)
	}
	snis := fixture.SNIs()
	if len(snis) == 0 {
		t.Fatalf("fixture did not observe a TLS ClientHello")
	}
	for _, sni := range snis {
		if sni != "" {
			t.Fatalf("SNI = %q, want empty for IPv6 IP literal", sni)
		}
	}
}

func TestHTTP11NegotiatedFallback(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 8})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, false, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	got := mustUDPExchange(t, target, queryA(t, 0xabcd, "h1.example.test."))
	if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
		t.Fatalf("RCODE = %d, want 0", rcode)
	}
	reqs := log.list()
	if len(reqs) != 1 {
		t.Fatalf("upstream requests = %d, want 1", len(reqs))
	}
	if reqs[0].Proto != "HTTP/1.1" {
		t.Fatalf("proto = %q, want HTTP/1.1 when only h1 is negotiated", reqs[0].Proto)
	}
}

func TestFailedConnectionFreshNextQuery(t *testing.T) {
	badLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var badConns atomic.Int64
	go func() {
		for {
			c, err := badLn.Accept()
			if err != nil {
				return
			}
			badConns.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() { _ = badLn.Close() })

	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 9})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	var calls atomic.Int64
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		n := calls.Add(1)
		target := fixture.addr
		if n == 1 {
			target = badLn.Addr().String()
		}
		d := net.Dialer{}
		return d.DialContext(ctx, "tcp", target)
	}
	rec := &dialRecorder{fn: dial}
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})

	first := mustUDPExchange(t, target, queryA(t, 1, "fail.example.test."))
	assertServFail(t, first, 1)
	if rec.Count() != 1 {
		t.Fatalf("first query dials = %d, want 1 (no retry)", rec.Count())
	}
	if badConns.Load() != 1 {
		t.Fatalf("bad connection accepts = %d, want 1", badConns.Load())
	}
	if log.count() != 0 {
		t.Fatalf("fixture requests after failed dial = %d, want 0", log.count())
	}
	if f.LastFailure() != FailurePoolUnavailable {
		t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), FailurePoolUnavailable)
	}

	second := mustUDPExchange(t, target, queryA(t, 2, "ok.example.test."))
	if _, _, _, rcode := responseHeader(t, second); rcode != 0 {
		t.Fatalf("second query RCODE = %d, want 0 on fresh connection", rcode)
	}
	if rec.Count() != 2 {
		t.Fatalf("total dials = %d, want 2", rec.Count())
	}
	if log.count() != 1 {
		t.Fatalf("fixture requests = %d, want 1", log.count())
	}
}

func TestEnvProxyDecoySeesZeroHits(t *testing.T) {
	decoyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var decoyHits atomic.Int64
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			c, err := decoyLn.Accept()
			if err != nil {
				return
			}
			decoyHits.Add(1)
			_ = c.Close()
		}
	}()
	t.Cleanup(func() {
		_ = decoyLn.Close()
		<-acceptDone
	})
	proxyURL := "http://" + decoyLn.Addr().String()
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(key, proxyURL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 11})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	got := mustUDPExchange(t, target, queryA(t, 0x1212, "proxy.example.test."))
	if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
		t.Fatalf("RCODE = %d, want 0", rcode)
	}
	time.Sleep(50 * time.Millisecond)
	if decoyHits.Load() != 0 {
		t.Fatalf("decoy proxy hits = %d, want 0", decoyHits.Load())
	}
	if log.count() != 1 {
		t.Fatalf("fixture requests = %d, want 1", log.count())
	}
}

func TestGOAWAYAndRefusedStreamSingleAttempt(t *testing.T) {
	cases := []struct {
		name string
		mode rawH2Mode
	}{
		{"goaway", rawH2GoAway},
		{"refused-stream", rawH2RefusedStream},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			raw := startRawH2Server(t, cert, tc.mode)
			rec := &dialRecorder{fn: dialToTarget(raw.addr)}
			var reasons []FailureReason
			var mu sync.Mutex
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				OnFailure: func(reason FailureReason) {
					mu.Lock()
					reasons = append(reasons, reason)
					mu.Unlock()
				},
			})
			query := queryA(t, 0x2323, "inject.example.test.")
			got := mustUDPExchange(t, target, query)
			assertServFail(t, got, 0x2323)
			time.Sleep(150 * time.Millisecond)
			if accepts := raw.accepts.Load(); accepts != 1 {
				t.Fatalf("connections = %d, want 1 single attempt (no replay)", accepts)
			}
			if headers := raw.headers.Load(); headers != 1 {
				t.Fatalf("HEADERS frames = %d, want 1 single attempt (no replay)", headers)
			}
			if rec.Count() != 1 {
				t.Fatalf("dial count = %d, want 1", rec.Count())
			}
			mu.Lock()
			defer mu.Unlock()
			if len(reasons) == 0 || reasons[len(reasons)-1] != FailurePoolUnavailable {
				t.Fatalf("reasons = %v, want %q", reasons, FailurePoolUnavailable)
			}
			if f.LastFailure() != FailurePoolUnavailable {
				t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), FailurePoolUnavailable)
			}
		})
	}
}

type rawH2Mode int

const (
	rawH2GoAway rawH2Mode = iota
	rawH2RefusedStream
)

type rawH2Server struct {
	ln      net.Listener
	addr    string
	accepts atomic.Int64
	headers atomic.Int64
	mu      sync.Mutex
	conns   map[net.Conn]struct{}
	wg      sync.WaitGroup
}

func startRawH2Server(t *testing.T, cert tls.Certificate, mode rawH2Mode) *rawH2Server {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsLn := tls.NewListener(ln, &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2"},
	})
	s := &rawH2Server{ln: ln, addr: ln.Addr().String(), conns: make(map[net.Conn]struct{})}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := tlsLn.Accept()
			if err != nil {
				return
			}
			s.accepts.Add(1)
			s.mu.Lock()
			s.conns[conn] = struct{}{}
			s.mu.Unlock()
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.handle(conn, mode)
				s.mu.Lock()
				delete(s.conns, conn)
				s.mu.Unlock()
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.mu.Lock()
		for c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	return s
}

func (s *rawH2Server) handle(conn net.Conn, mode rawH2Mode) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	var preface [24]byte
	if _, err := io.ReadFull(conn, preface[:]); err != nil {
		return
	}
	if string(preface[:]) != "PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n" {
		return
	}
	if err := writeH2Frame(conn, 0x4, 0, 0, nil); err != nil {
		return
	}
	for {
		var hdr [9]byte
		if _, err := io.ReadFull(conn, hdr[:]); err != nil {
			return
		}
		length := int(hdr[0])<<16 | int(hdr[1])<<8 | int(hdr[2])
		typ := hdr[3]
		flags := hdr[4]
		streamID := binary.BigEndian.Uint32(hdr[5:9]) & 0x7fffffff
		payload := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(conn, payload); err != nil {
				return
			}
		}
		switch typ {
		case 0x4: // SETTINGS
			if flags&0x1 == 0 {
				if err := writeH2Frame(conn, 0x4, 0x1, 0, nil); err != nil {
					return
				}
			}
		case 0x1: // HEADERS
			s.headers.Add(1)
			if mode == rawH2RefusedStream {
				var code [4]byte
				binary.BigEndian.PutUint32(code[:], 7) // REFUSED_STREAM
				_ = writeH2Frame(conn, 0x3, 0, streamID, code[:])
			} else {
				var payload [8]byte
				binary.BigEndian.PutUint32(payload[0:4], 0)
				binary.BigEndian.PutUint32(payload[4:8], 0)
				_ = writeH2Frame(conn, 0x7, 0, 0, payload[:])
			}
		}
	}
}

func writeH2Frame(w io.Writer, typ, flags byte, streamID uint32, payload []byte) error {
	var hdr [9]byte
	l := len(payload)
	hdr[0] = byte(l >> 16)
	hdr[1] = byte(l >> 8)
	hdr[2] = byte(l)
	hdr[3] = typ
	hdr[4] = flags
	binary.BigEndian.PutUint32(hdr[5:9], streamID&0x7fffffff)
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestD21NoURLQueryOrDestinationInErrorsOrLogs(t *testing.T) {
	var logBuf lockedBuffer
	oldWriter := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldWriter)

	const canaryQuery = "canary-qname-7f3a9.example.test."
	const canaryPath = "/canary-path-7f3a9"
	const canaryURL = "https://user:canary-pass@203.0.113.10" + canaryPath + "?token=canary-query"
	rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, errors.New("canary-dial-error")
	}}
	if _, err := New(canaryURL, rec.Dial, Options{QueryTimeout: MinQueryTimeout}); err == nil {
		t.Fatalf("invalid canary URL accepted")
	} else {
		for _, leak := range []string{canaryPath, "canary-pass", "canary-query", testResolverV4, "canary-dial-error"} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("New error leaked %q: %q", leak, err)
			}
		}
	}

	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	handler := func(w http.ResponseWriter, r *http.Request) {
		_, _, _ = readDNSRequest(r)
		w.Header().Set("Content-Type", dnsMediaType)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("malformed-canary-answer"))
	}
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	var failureTexts []string
	var mu sync.Mutex
	f, target := startTestForwarder(t, "https://"+testResolverV4+canaryPath, dialToTarget(fixture.addr), Options{
		QueryTimeout: MinQueryTimeout,
		OnFailure: func(reason FailureReason) {
			mu.Lock()
			failureTexts = append(failureTexts, string(reason))
			mu.Unlock()
		},
	})
	query := queryA(t, 0x3131, canaryQuery)
	got := mustUDPExchange(t, target, query)
	assertServFail(t, got, 0x3131)
	if err := f.Close(); err != nil {
		if strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), testResolverV4) {
			t.Fatalf("Close error leaked data: %v", err)
		}
	}
	mu.Lock()
	for _, reason := range failureTexts {
		if !FailureReason(reason).Valid() {
			t.Fatalf("non-fixed failure reason %q", reason)
		}
		for _, leak := range []string{"canary-qname", "canary-path", "canary-query", testResolverV4, "203.0.113"} {
			if strings.Contains(reason, leak) {
				t.Fatalf("failure reason leaked %q: %q", leak, reason)
			}
		}
	}
	mu.Unlock()
	combined := logBuf.String()
	for _, leak := range []string{"canary-qname", "canary-path", "canary-query", "canary-pass", testResolverV4, "example.test"} {
		if strings.Contains(combined, leak) {
			t.Fatalf("log output leaked %q: %q", leak, combined)
		}
	}
}
