package probes

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

type probeHTTPSequenceServer struct {
	roots     *x509.CertPool
	addr      string
	requests  chan string
	accepted  atomic.Int32
	closeOnce sync.Once
	done      chan struct{}
}

func startProbeHTTPSequenceServer(t *testing.T, names []string, responses []string) *probeHTTPSequenceServer {
	t.Helper()
	roots, serverCfg := testTLSMaterialNames(t, names)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &probeHTTPSequenceServer{
		roots: roots, addr: ln.Addr().String(),
		requests: make(chan string, 16), done: make(chan struct{}),
	}
	var mu sync.Mutex
	next := 0
	var wg sync.WaitGroup
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			s.accepted.Add(1)
			wg.Add(1)
			go func(raw net.Conn) {
				defer wg.Done()
				defer raw.Close()
				tc := tls.Server(raw, serverCfg)
				if err := tc.Handshake(); err != nil {
					return
				}
				_ = tc.SetReadDeadline(time.Now().Add(2 * time.Second))
				var buf bytes.Buffer
				tmp := make([]byte, 1024)
				for buf.Len() < 4096 && !bytes.Contains(buf.Bytes(), []byte("\r\n\r\n")) {
					n, err := tc.Read(tmp)
					if n > 0 {
						buf.Write(tmp[:n])
					}
					if err != nil {
						break
					}
				}
				select {
				case s.requests <- buf.String():
				default:
				}
				mu.Lock()
				index := next
				next++
				mu.Unlock()
				response := "HTTP/1.1 500 Internal Server Error\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
				if index < len(responses) {
					response = responses[index]
				}
				_ = tc.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_, _ = io.WriteString(tc, response)
				_ = tc.Close()
			}(raw)
		}
	}()
	t.Cleanup(func() {
		s.closeOnce.Do(func() { close(s.done) })
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

func redirectResponse(status int, location string) string {
	return "HTTP/1.1 " + strings.TrimSpace(strings.Split(statusText(status), "\r\n")[0]) + "\r\n" +
		"Location: " + location + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
}

func statusText(status int) string {
	switch status {
	case 301:
		return "301 Moved Permanently\r\n"
	case 302:
		return "302 Found\r\n"
	case 303:
		return "303 See Other\r\n"
	case 307:
		return "307 Temporary Redirect\r\n"
	case 308:
		return "308 Permanent Redirect\r\n"
	case 403:
		return "403 Forbidden\r\n"
	case 451:
		return "451 Unavailable For Legal Reasons\r\n"
	case 200:
		return "200 OK\r\n"
	default:
		return "500 Internal Server Error\r\n"
	}
}

func expectedHTTPProbeRequestForPath(host, path string) string {
	return "GET " + path + " HTTP/1.1\r\nHost: " + host +
		"\r\nUser-Agent: RouteLatch-Diagnostic\r\nAccept: */*\r\nConnection: close\r\n\r\n"
}

func TestDirectHTTPSProbeFollowsRedirects(t *testing.T) {
	t.Run("cross-host redirect to forbidden", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t,
			[]string{"target.example.com", "redirect.example.com"},
			[]string{
				redirectResponse(301, "https://redirect.example.com/final"),
				"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			})
		var allowed []contract.Destination
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(_ context.Context, dst contract.Destination) bool {
			allowed = append(allowed, dst)
			return true
		}
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeForbidden || m.Result.HTTPStatus != 403 ||
			!m.Result.Eligible || m.Result.Failure != "" || m.Result.Duration <= 0 {
			t.Fatalf("redirected measurement=%+v, want eligible 403", m.Result)
		}
		if len(allowed) != 1 || allowed[0].Host != "redirect.example.com" ||
			allowed[0].Port != 443 || allowed[0].Kind != contract.DestDomain {
			t.Fatalf("redirect eligibility targets=%+v, want normalized redirect.example.com:443", allowed)
		}
		first := <-srv.requests
		second := <-srv.requests
		if first != expectedHTTPProbeRequestForPath("target.example.com", "/") {
			t.Fatalf("first redirect request=%q", first)
		}
		if second != expectedHTTPProbeRequestForPath("redirect.example.com", "/final") {
			t.Fatalf("second redirect request=%q", second)
		}
		if got := srv.accepted.Load(); got != 2 {
			t.Fatalf("redirect chain opened %d connections, want a fresh connection per hop", got)
		}
		data, err := json.Marshal(m.Result)
		if err != nil {
			t.Fatal(err)
		}
		for _, leaked := range []string{"redirect.example.com", "/final", "Location"} {
			if strings.Contains(string(data), leaked) {
				t.Fatalf("probe result leaked redirect material %q: %s", leaked, data)
			}
		}
	})

	t.Run("three redirects followed then forbidden", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{
			redirectResponse(301, "/one"),
			redirectResponse(302, "/two"),
			redirectResponse(303, "/three"),
			"HTTP/1.1 451 Unavailable For Legal Reasons\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		})
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeForbidden ||
			m.Result.HTTPStatus != 451 || !m.Result.Eligible {
			t.Fatalf("three-hop redirect measurement=%+v err=%v", m.Result, err)
		}
		for _, wantPath := range []string{"/", "/one", "/two", "/three"} {
			got := <-srv.requests
			if got != expectedHTTPProbeRequestForPath("target.example.com", wantPath) {
				t.Fatalf("redirect request for %s=%q", wantPath, got)
			}
		}
		if got := srv.accepted.Load(); got != 4 {
			t.Fatalf("three-hop redirect opened %d connections, want 4", got)
		}
	})

	t.Run("fourth redirect is not followed", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{
			redirectResponse(301, "/one"),
			redirectResponse(302, "/two"),
			redirectResponse(307, "/three"),
			redirectResponse(308, "/four"),
			"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		})
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed ||
			m.Result.HTTPStatus != 0 || m.Result.Eligible {
			t.Fatalf("fourth redirect measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
		if got := srv.accepted.Load(); got != 4 {
			t.Fatalf("fourth redirect opened %d connections, want only 4 requests", got)
		}
	})

	t.Run("disallowed redirect target is not requested", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t,
			[]string{"target.example.com", "redirect.example.com"},
			[]string{
				redirectResponse(301, "https://redirect.example.com/final"),
				"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			})
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return false }
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.Eligible {
			t.Fatalf("disallowed redirect measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
		if got := srv.accepted.Load(); got != 1 {
			t.Fatalf("disallowed redirect opened %d connections, want 1", got)
		}
	})

	t.Run("missing or multiple location is not evidence", func(t *testing.T) {
		for _, response := range []string{
			"HTTP/1.1 301 Moved Permanently\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			"HTTP/1.1 302 Found\r\nLocation: /a\r\nLocation: /b\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		} {
			srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{response})
			opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
				return net.Dial("tcp", srv.addr)
			})
			opts.RootCAs = srv.roots
			opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
			e := NewEngine(opts)
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
				Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
			})
			e.Close()
			if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
				m.Result.Failure != contract.DestinationUnconfirmed || m.Result.HTTPStatus != 0 {
				t.Fatalf("location response=%q measurement=%+v err=%v, want unconfirmed", response, m.Result, err)
			}
		}
	})

	t.Run("loop redirect is not followed", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{
			redirectResponse(301, "/a"),
			redirectResponse(302, "/"),
		})
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
		e := NewEngine(opts)
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		e.Close()
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.Eligible {
			t.Fatalf("loop redirect measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
		if got := srv.accepted.Load(); got != 2 {
			t.Fatalf("loop redirect opened %d connections, want 2", got)
		}
	})

	t.Run("unwired prober refuses redirect", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{
			redirectResponse(301, "/next"),
			"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		})
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		e := NewEngine(opts)
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
		})
		e.Close()
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.Eligible {
			t.Fatalf("unwired redirect measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
		if got := srv.accepted.Load(); got != 1 {
			t.Fatalf("unwired redirect opened %d connections, want 1", got)
		}
	})
}

func TestHTTPRedirectValidation(t *testing.T) {
	e := NewEngine(Options{Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, io.EOF
	}})
	e.opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
	t.Cleanup(e.Close)
	current := probeTLSDestination("target.example.com")
	initialVisited := func() map[string]struct{} {
		return map[string]struct{}{httpProbeVisitKey(current, "/"): {}}
	}
	for _, tc := range []struct {
		name      string
		locations []string
		redirects int
		visited   map[string]struct{}
		wantHost  string
		wantPath  string
		ok        bool
	}{
		{"absolute", []string{"https://other.example.com/path"}, 0, initialVisited(), "other.example.com", "/path", true},
		{"scheme relative", []string{"//other.example.com/path"}, 0, initialVisited(), "other.example.com", "/path", true},
		{"whitespace trimmed", []string{"  /next  "}, 0, initialVisited(), "target.example.com", "/next", true},
		{"relative path", []string{"next"}, 0, initialVisited(), "target.example.com", "/next", true},
		{"explicit 443", []string{"https://other.example.com:443/x"}, 0, initialVisited(), "other.example.com", "/x", true},
		{"other port", []string{"https://other.example.com:8443/x"}, 0, initialVisited(), "", "", false},
		{"http scheme", []string{"http://other.example.com/"}, 0, initialVisited(), "", "", false},
		{"uppercase scheme", []string{"HTTPS://other.example.com/"}, 0, initialVisited(), "", "", false},
		{"userinfo", []string{"https://user@other.example.com/"}, 0, initialVisited(), "", "", false},
		{"query", []string{"https://other.example.com/x?q=1"}, 0, initialVisited(), "", "", false},
		{"fragment", []string{"https://other.example.com/x#frag"}, 0, initialVisited(), "", "", false},
		{"ip literal", []string{"https://192.0.2.10/"}, 0, initialVisited(), "", "", false},
		{"localhost", []string{"https://localhost/"}, 0, initialVisited(), "", "", false},
		{"single label", []string{"https://intranet/"}, 0, initialVisited(), "", "", false},
		{"backslash", []string{"/a\\b"}, 0, initialVisited(), "", "", false},
		{"other scheme", []string{"ftp://other.example.com/"}, 0, initialVisited(), "", "", false},
		{"missing", nil, 0, initialVisited(), "", "", false},
		{"multiple", []string{"/a", "/b"}, 0, initialVisited(), "", "", false},
		{"empty", []string{""}, 0, initialVisited(), "", "", false},
		{"too many redirects", []string{"/next"}, 3, initialVisited(), "", "", false},
		{"visited loop", []string{"/a"}, 0, map[string]struct{}{"https://target.example.com/": {}, "https://target.example.com/a": {}}, "", "", false},
		{"oversized path", []string{"/" + strings.Repeat("a", maxHTTPProbePathBytes)}, 0, initialVisited(), "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dst, path, ok := e.nextHTTPRedirect(context.Background(), current, "/", tc.locations, tc.redirects, tc.visited)
			if ok != tc.ok || dst.Host != tc.wantHost || path != tc.wantPath {
				t.Fatalf("nextHTTPRedirect = (%+v, %q, %v), want (%q, %q, %v)", dst, path, ok, tc.wantHost, tc.wantPath, tc.ok)
			}
		})
	}
}

func TestPoolHTTPProbeFollowsRedirects(t *testing.T) {
	t.Run("accessible final response", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t,
			[]string{"target.example.com", "redirect.example.com"},
			[]string{
				redirectResponse(301, "https://redirect.example.com/final"),
				"HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			})
		var dialed []contract.PoolDialRequest
		opts := baseOptions(nil, nil)
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
		opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			dialed = append(dialed, req)
			conn, err := net.Dial("tcp", srv.addr)
			if err != nil {
				return contract.PoolDialResult{}, err
			}
			return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		e := NewEngine(opts)
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 7,
		})
		e.Close()
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeAccessible || m.Result.HTTPStatus != 200 ||
			m.Result.Exit != "x-a" || m.Result.Eligible || m.Attributable ||
			m.Result.Attribution != contract.ProbeAttributionNone {
			t.Fatalf("redirected pool measurement=%+v, want accessible 200 through x-a", m.Result)
		}
		if len(dialed) != 2 {
			t.Fatalf("pool redirect chain dialed %d times, want 2", len(dialed))
		}
		if dialed[0].Destination.Host != "target.example.com" || dialed[0].Exit != "" || dialed[0].PolicyVersion != 7 {
			t.Fatalf("first pool redirect dial=%+v", dialed[0])
		}
		if dialed[1].Destination.Host != "redirect.example.com" || dialed[1].Exit != "x-a" || dialed[1].PolicyVersion != 7 {
			t.Fatalf("second pool redirect dial=%+v, want the same exit x-a and policy 7", dialed[1])
		}
		first := <-srv.requests
		second := <-srv.requests
		if first != expectedHTTPProbeRequestForPath("target.example.com", "/") ||
			second != expectedHTTPProbeRequestForPath("redirect.example.com", "/final") {
			t.Fatalf("pool redirect requests=%q then %q", first, second)
		}
	})

	t.Run("final 403 is not accessible", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t,
			[]string{"target.example.com", "redirect.example.com"},
			[]string{
				redirectResponse(302, "https://redirect.example.com/final"),
				"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			})
		opts := baseOptions(nil, nil)
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
		opts.Pool = fakePool{fn: func(_ context.Context, _ contract.PoolDialRequest) (contract.PoolDialResult, error) {
			conn, err := net.Dial("tcp", srv.addr)
			if err != nil {
				return contract.PoolDialResult{}, err
			}
			return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		e := NewEngine(opts)
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 7,
		})
		e.Close()
		if err != nil || m.Result.Outcome != contract.OutcomeForbidden || m.Result.HTTPStatus != 403 {
			t.Fatalf("pool redirect 403 measurement=%+v err=%v", m.Result, err)
		}
	})

	t.Run("disallowed redirect target is not accessible", func(t *testing.T) {
		srv := startProbeHTTPSequenceServer(t,
			[]string{"target.example.com", "redirect.example.com"},
			[]string{
				redirectResponse(301, "https://redirect.example.com/final"),
				"HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
			})
		opts := baseOptions(nil, nil)
		opts.RootCAs = srv.roots
		opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return false }
		opts.Pool = fakePool{fn: func(_ context.Context, _ contract.PoolDialRequest) (contract.PoolDialResult, error) {
			conn, err := net.Dial("tcp", srv.addr)
			if err != nil {
				return contract.PoolDialResult{}, err
			}
			return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		e := NewEngine(opts)
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("target.example.com"), PolicyVersion: 7,
		})
		e.Close()
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.HTTPStatus != 0 {
			t.Fatalf("disallowed pool redirect measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
		if got := srv.accepted.Load(); got != 1 {
			t.Fatalf("disallowed pool redirect opened %d connections, want 1", got)
		}
	})
}

func TestDirectHTTPSRedirectHopTLSBlocked(t *testing.T) {
	srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, []string{
		redirectResponse(301, "https://redirect.example.com/final"),
	})
	drop, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var dropped atomic.Int32
	go func() {
		for {
			conn, err := drop.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
			dropped.Add(1)
		}
	}()
	t.Cleanup(func() { _ = drop.Close() })
	opts := baseOptions(nil, func(_ context.Context, _ string, address string) (net.Conn, error) {
		if strings.HasPrefix(address, "redirect.example.com:") {
			return net.Dial("tcp", drop.Addr().String())
		}
		return net.Dial("tcp", srv.addr)
	})
	opts.RootCAs = srv.roots
	opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerFailure,
		Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSBlocked || m.Result.Failure != contract.TLSFailure ||
		m.Result.HTTPStatus != 0 || m.Result.Eligible ||
		m.Result.Destination.Host != "target.example.com" || m.Result.Destination.Port != 443 {
		t.Fatalf("redirect TLS-blocked measurement=%+v, want original destination with tls_blocked", m.Result)
	}
	data, err := json.Marshal(m.Result)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"redirect.example.com", "/final", "Location"} {
		if strings.Contains(string(data), leaked) {
			t.Fatalf("redirect TLS-blocked result leaked %q: %s", leaked, data)
		}
	}
	if dropped.Load() != 1 {
		t.Fatalf("redirect TLS-blocked dialed the drop endpoint %d times, want 1", dropped.Load())
	}
	if first := <-srv.requests; first != expectedHTTPProbeRequestForPath("target.example.com", "/") {
		t.Fatalf("first redirect TLS-blocked request=%q", first)
	}
}

func TestPoolHTTPProbeRedirectFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		responses []string
		allow     bool
		wantReqs  int32
	}{
		{"loop", []string{redirectResponse(301, "/a"), redirectResponse(302, "/")}, true, 2},
		{"fourth hop", []string{
			redirectResponse(301, "/one"),
			redirectResponse(302, "/two"),
			redirectResponse(303, "/three"),
			redirectResponse(307, "/four"),
			"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		}, true, 4},
		{"nil callback", []string{
			redirectResponse(301, "/next"),
			"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
		}, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := startProbeHTTPSequenceServer(t, []string{"target.example.com"}, tc.responses)
			opts := baseOptions(nil, nil)
			opts.RootCAs = srv.roots
			if tc.allow {
				opts.HTTPRedirectAllowed = func(context.Context, contract.Destination) bool { return true }
			}
			opts.Pool = fakePool{fn: func(_ context.Context, _ contract.PoolDialRequest) (contract.PoolDialResult, error) {
				conn, err := net.Dial("tcp", srv.addr)
				if err != nil {
					return contract.PoolDialResult{}, err
				}
				return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
			}}
			e := NewEngine(opts)
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerFailure,
				Destination: probeTLSDestination("target.example.com"), PolicyVersion: 7,
			})
			e.Close()
			if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
				m.Result.Failure != contract.DestinationUnconfirmed ||
				m.Result.HTTPStatus != 0 || m.Result.Eligible || m.Result.Exit != "x-a" {
				t.Fatalf("pool redirect failure measurement=%+v err=%v, want unconfirmed", m.Result, err)
			}
			if got := srv.accepted.Load(); got != tc.wantReqs {
				t.Fatalf("pool redirect failure opened %d connections, want %d requests", got, tc.wantReqs)
			}
		})
	}
}
