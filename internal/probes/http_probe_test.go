package probes

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
)

type probeHTTPServer struct {
	roots    *x509.CertPool
	addr     string
	requests chan string
	done     chan struct{}
	closeOne sync.Once
}

func startProbeHTTPServer(t *testing.T, dnsName string, status int, stall bool) *probeHTTPServer {
	t.Helper()
	return startProbeHTTPServerWithResponse(t, dnsName,
		fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", status, http.StatusText(status)),
		stall)
}

func startProbeHTTPServerWithResponse(t *testing.T, dnsName, response string, stall bool) *probeHTTPServer {
	t.Helper()
	roots, serverCfg := testTLSMaterial(t, dnsName)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &probeHTTPServer{
		roots: roots, addr: ln.Addr().String(),
		requests: make(chan string, 16), done: make(chan struct{}),
	}
	var wg sync.WaitGroup
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(raw net.Conn) {
				defer wg.Done()
				defer raw.Close()
				tc := tls.Server(raw, serverCfg)
				if err := tc.Handshake(); err != nil {
					return
				}
				if stall {
					<-s.done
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
				_ = tc.SetWriteDeadline(time.Now().Add(2 * time.Second))
				_, _ = io.WriteString(tc, response)
				_ = tc.Close()
			}(raw)
		}
	}()
	t.Cleanup(func() {
		s.closeOne.Do(func() { close(s.done) })
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

type probeHTTPHoldServer struct {
	roots *x509.CertPool
	addr  string
	wrote chan struct{}
	done  chan struct{}
	once  sync.Once
}

func startProbeHTTPHoldServer(t *testing.T, dnsName, prefix string) *probeHTTPHoldServer {
	t.Helper()
	roots, serverCfg := testTLSMaterial(t, dnsName)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &probeHTTPHoldServer{
		roots: roots, addr: ln.Addr().String(),
		wrote: make(chan struct{}), done: make(chan struct{}),
	}
	var wg sync.WaitGroup
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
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
				_, _ = io.WriteString(tc, prefix)
				select {
				case <-s.wrote:
				default:
					close(s.wrote)
				}
				select {
				case <-s.done:
				case <-time.After(5 * time.Second):
				}
			}(raw)
		}
	}()
	t.Cleanup(func() {
		s.once.Do(func() { close(s.done) })
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

func probeTLSDestination(host string) contract.Destination {
	return contract.Destination{Kind: contract.DestDomain, Host: host, Port: 443}
}

func directHTTPSOptions(dst *probeHTTPServer, dial func(context.Context, string, string) (net.Conn, error)) Options {
	opts := baseOptions(nil, dial)
	opts.RootCAs = dst.roots
	return opts
}

func TestDirectHTTPSProbeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		status   int
		outcome  contract.ProbeOutcome
		eligible bool
	}{
		{403, contract.OutcomeForbidden, true},
		{451, contract.OutcomeForbidden, true},
		{200, contract.OutcomeSuccess, false},
		{404, contract.OutcomeSuccess, false},
		{503, contract.OutcomeSuccess, false},
	} {
		t.Run(fmt.Sprintf("status_%d", tc.status), func(t *testing.T) {
			srv := startProbeHTTPServer(t, "target.example.com", tc.status, false)
			opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
				return net.Dial("tcp", srv.addr)
			})
			e := NewEngine(opts)
			defer e.Close()
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
				Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.Result.Kind != contract.ProbeDirectHTTP || m.Result.Outcome != tc.outcome ||
				m.Result.HTTPStatus != tc.status || m.Result.Eligible != tc.eligible {
				t.Fatalf("direct HTTP measurement=%+v, want outcome=%s status=%d eligible=%v",
					m.Result, tc.outcome, tc.status, tc.eligible)
			}
			if m.Result.Attribution != contract.ProbeAttributionNone || m.Attributable {
				t.Fatalf("direct HTTP attribution=%q attributable=%v, want none", m.Result.Attribution, m.Attributable)
			}
			select {
			case req := <-srv.requests:
				if req != expectedHTTPProbeRequest("target.example.com") {
					t.Fatalf("probe request=%q", req)
				}
			case <-time.After(time.Second):
				t.Fatal("the HTTP probe server saw no request")
			}
		})
	}
}

func expectedHTTPProbeRequest(host string) string {
	return "GET / HTTP/1.1\r\nHost: " + host +
		"\r\nUser-Agent: RouteLatch-Diagnostic\r\nAccept: */*\r\nConnection: close\r\n\r\n"
}

func TestHTTPProbeRequestHasNoUserMaterial(t *testing.T) {
	srv := startProbeHTTPServer(t, "target.example.com", 403, false)
	opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", srv.addr)
	})
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
	})
	if err != nil || m.Result.Outcome != contract.OutcomeForbidden {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	req := <-srv.requests
	for _, forbidden := range []string{"Cookie", "Authorization", "?", "/private", "body", "Referer", "login"} {
		if strings.Contains(req, forbidden) {
			t.Fatalf("probe request contains user material %q: %q", forbidden, req)
		}
	}
	if strings.Count(req, "\r\n\r\n") != 1 || strings.Count(req, "GET / HTTP/1.1") != 1 {
		t.Fatalf("probe request is not the single fixed minimal request: %q", req)
	}
}

func TestDirectHTTPSProbeSkipsInterimStatus(t *testing.T) {
	response := "HTTP/1.1 103 Early Hints\r\nLink: </style.css>; rel=preload\r\n\r\n" +
		"HTTP/1.1 451 Unavailable For Legal Reasons\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	srv := startProbeHTTPServerWithResponse(t, "interim.example.com", response, false)
	opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", srv.addr)
	})
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("interim.example.com"), PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeForbidden || m.Result.HTTPStatus != 451 || !m.Result.Eligible {
		t.Fatalf("interim HTTP measurement=%+v, want eligible 451", m.Result)
	}
	if got := <-srv.requests; got != expectedHTTPProbeRequest("interim.example.com") {
		t.Fatalf("interim request=%q", got)
	}
}

func TestDirectHTTPSProbeRejectsTLSFailureAsEvidence(t *testing.T) {
	srv := startProbeHTTPServer(t, "target.example.com", 403, false)
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", srv.addr)
	})
	// No test CA: certificate verification fails. No request may reach the
	// origin and the outcome is not Eligible evidence.
	opts.RootCAs = x509.NewCertPool()
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSFailure || m.Result.Failure != contract.TLSFailure ||
		m.Result.Eligible || m.Result.HTTPStatus != 0 {
		t.Fatalf("invalid TLS measurement=%+v, want ineligible tls_failure", m.Result)
	}
	select {
	case got := <-srv.requests:
		t.Fatalf("an unverified TLS probe sent application bytes: %q", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestDirectHTTPSProbePoolConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		outcome  contract.ProbeOutcome
		statusOK bool
	}{
		{"accessible 200", 200, contract.OutcomeAccessible, true},
		{"accessible 404", 404, contract.OutcomeAccessible, true},
		{"pool blocked 403", 403, contract.OutcomeForbidden, true},
		{"pool blocked 451", 451, contract.OutcomeForbidden, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := startProbeHTTPServer(t, "target.example.com", tc.status, false)
			var gotReq contract.PoolDialRequest
			opts := baseOptions(nil, nil)
			opts.RootCAs = srv.roots
			// A manual request with an explicit policy version must not be
			// refreshed to a newer policy version by the engine (D85). The
			// manager supplies the captured version; a test caller that leaves
			// it zero still gets the current version fallback.
			opts.PolicyVersion = func() contract.PolicyVersion { return 8 }
			opts.Pool = fakePool{fn: func(_ context.Context, r contract.PoolDialRequest) (contract.PoolDialResult, error) {
				gotReq = r
				conn, err := net.Dial("tcp", srv.addr)
				if err != nil {
					return contract.PoolDialResult{}, err
				}
				return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
			}}
			e := NewEngine(opts)
			defer e.Close()
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
				Destination: probeTLSDestination("target.example.com"), PolicyVersion: 7,
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.Result.Kind != contract.ProbePoolHTTP || m.Result.Outcome != tc.outcome ||
				m.Result.HTTPStatus != tc.status || m.Result.Exit != "x-a" {
				t.Fatalf("pool HTTP measurement=%+v, want outcome=%s status=%d exit=x-a", m.Result, tc.outcome, tc.status)
			}
			if m.Result.Eligible || m.Attributable ||
				m.Result.Attribution != contract.ProbeAttributionNone {
				t.Fatalf("pool HTTP measurement claimed eligibility/attribution: %+v", m.Result)
			}
			if gotReq.Exit != "" || gotReq.PolicyVersion != 7 {
				t.Fatalf("pool dial request=%+v, want current selection with captured policy version 7", gotReq)
			}
			st := contract.State{}
			pool.ApplyProbe(&st, m.Result, time.Now())
			if len(st.Health) != 0 {
				t.Fatalf("pool HTTP confirmation changed health: %+v", st.Health)
			}
			if got := <-srv.requests; got != expectedHTTPProbeRequest("target.example.com") {
				t.Fatalf("pool HTTP request=%q", got)
			}
		})
	}
}

func TestPoolHTTPProbeIsReadOnly(t *testing.T) {
	opts := baseOptions(nil, nil)
	opts.PolicyVersion = func() contract.PolicyVersion { return 9 }
	opts.Pool = fakePool{fn: func(_ context.Context, r contract.PoolDialRequest) (contract.PoolDialResult, error) {
		if r.Exit != "" || r.PolicyVersion != 9 {
			t.Fatalf("pool request=%+v, want current selection with current policy", r)
		}
		return contract.PoolDialResult{}, &contract.Failure{
			Kind: contract.ExitUnreachable, Message: "dead exit",
		}
	}}
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("target.example.com"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeRefused ||
		m.Result.Failure != contract.ExitUnreachable ||
		m.Result.Attribution != contract.ProbeAttributionNone || m.Attributable {
		t.Fatalf("pool HTTP failure=%+v, want non-attributable exit_unreachable", m.Result)
	}
	st := contract.State{}
	pool.ApplyProbe(&st, m.Result, time.Now())
	if len(st.Health) != 0 {
		t.Fatalf("pool HTTP failure changed health: %+v", st.Health)
	}
}

func TestHTTPStatusLineAndInterimBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		line string
		code int
		bad  bool
	}{
		{"continue", "HTTP/1.1 100 Continue\r\n", 100, false},
		{"early hints", "HTTP/1.1 103 Early Hints\r\n", 103, false},
		{"switching", "HTTP/1.1 101 Switching Protocols\r\n", 101, false},
		{"bad prefix", "NOTHTTP/1.1 200 OK\r\n", 0, true},
		{"bad code", "HTTP/1.1 nope\r\n", 0, true},
		{"merged code", "HTTP/1.1 200OK\r\n", 0, true},
		{"oversized line", "HTTP/1.1 200 " + strings.Repeat("a", 5000) + "\r\n", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := readHTTPStatusLine(bufio.NewReaderSize(strings.NewReader(tc.line), 4096))
			if tc.bad {
				if !errors.Is(err, errInvalidHTTPResponse) {
					t.Fatalf("error=%v, want invalid HTTP response", err)
				}
				return
			}
			if err != nil || code != tc.code {
				t.Fatalf("code=%d err=%v, want %d", code, err, tc.code)
			}
		})
	}
	if err := skipHTTPHeaders(bufio.NewReader(strings.NewReader("X: " + strings.Repeat("a", 9000) + "\r\n\r\n"))); !errors.Is(err, errInvalidHTTPResponse) {
		t.Fatalf("oversized interim headers error=%v, want invalid HTTP response", err)
	}
	var many strings.Builder
	for i := 0; i < 70; i++ {
		many.WriteString("X: y\r\n")
	}
	many.WriteString("\r\n")
	if err := skipHTTPHeaders(bufio.NewReader(strings.NewReader(many.String()))); !errors.Is(err, errInvalidHTTPResponse) {
		t.Fatalf("too many interim headers error=%v, want invalid HTTP response", err)
	}
}

func TestDirectHTTPSProbeInterimOutcomes(t *testing.T) {
	t.Run("four interim responses then forbidden", func(t *testing.T) {
		response := strings.Repeat("HTTP/1.1 100 Continue\r\nX-Try: 1\r\n\r\n", 4) +
			"HTTP/1.1 451 Unavailable For Legal Reasons\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
		srv := startProbeHTTPServerWithResponse(t, "interim4.example.com", response, false)
		opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("interim4.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeForbidden ||
			m.Result.HTTPStatus != 451 || !m.Result.Eligible {
			t.Fatalf("interim4 measurement=%+v err=%v, want eligible 451", m.Result, err)
		}
	})
	t.Run("five interim responses rejected", func(t *testing.T) {
		response := strings.Repeat("HTTP/1.1 100 Continue\r\n\r\n", 5) +
			"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"
		srv := startProbeHTTPServerWithResponse(t, "interim5.example.com", response, false)
		opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("interim5.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.HTTPStatus != 0 {
			t.Fatalf("interim5 measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
	})
	t.Run("oversized interim headers rejected", func(t *testing.T) {
		response := "HTTP/1.1 100 Continue\r\nX-Big: " + strings.Repeat("a", 9000) + "\r\n\r\n" +
			"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"
		srv := startProbeHTTPServerWithResponse(t, "interimbig.example.com", response, false)
		opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("interimbig.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeUnconfirmed ||
			m.Result.Failure != contract.DestinationUnconfirmed || m.Result.HTTPStatus != 0 {
			t.Fatalf("oversized interim measurement=%+v err=%v, want unconfirmed", m.Result, err)
		}
	})
	t.Run("101 is a final status not interim", func(t *testing.T) {
		srv := startProbeHTTPServer(t, "switch.example.com", 101, false)
		opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		e := NewEngine(opts)
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("switch.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeSuccess ||
			m.Result.HTTPStatus != 101 || m.Result.Eligible {
			t.Fatalf("101 measurement=%+v err=%v, want non-evidence success", m.Result, err)
		}
	})
}

func TestDirectHTTPSProbeInterimTimeoutAndCancel(t *testing.T) {
	t.Run("timeout during interim headers", func(t *testing.T) {
		srv := startProbeHTTPHoldServer(t, "slowinterim.example.com", "HTTP/1.1 100 Continue\r\nX-Slow: ")
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		e := NewEngine(opts)
		defer e.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		m, err := e.RunMeasurement(ctx, contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("slowinterim.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeTimeout ||
			m.Result.Failure != contract.Timeout || m.Result.Eligible {
			t.Fatalf("interim timeout measurement=%+v err=%v, want ineligible timeout", m.Result, err)
		}
	})
	t.Run("cancel during interim headers", func(t *testing.T) {
		srv := startProbeHTTPHoldServer(t, "cancelinterim.example.com", "HTTP/1.1 103 Early Hints\r\nX-Slow: ")
		opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
			return net.Dial("tcp", srv.addr)
		})
		opts.RootCAs = srv.roots
		e := NewEngine(opts)
		defer e.Close()
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(150*time.Millisecond, cancel)
		m, err := e.RunMeasurement(ctx, contract.ProbeRequest{
			Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: probeTLSDestination("cancelinterim.example.com"), PolicyVersion: 1,
		})
		if err != nil || m.Result.Outcome != contract.OutcomeCanceled ||
			m.Result.Failure != contract.Canceled || m.Result.Eligible {
			t.Fatalf("interim cancel measurement=%+v err=%v, want ineligible canceled", m.Result, err)
		}
	})
}

func TestPoolHTTPProbeFailureMatrix(t *testing.T) {
	srv := startProbeHTTPServer(t, "target.example.com", 200, false)
	unverified := startProbeHTTPServer(t, "target.example.com", 200, false)
	dialTo := func(addr string) contract.PoolDialResult {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}
	}
	for _, tc := range []struct {
		name    string
		result  func() (contract.PoolDialResult, error)
		outcome contract.ProbeOutcome
		failure contract.ErrorKind
	}{
		{"empty pool", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.PoolUnavailable, Message: "empty"}
		}, contract.OutcomeRejected, contract.PoolUnavailable},
		{"exit unreachable", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.ExitUnreachable, Message: "dead"}
		}, contract.OutcomeRefused, contract.ExitUnreachable},
		{"pool timeout", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.Timeout, Message: "slow"}
		}, contract.OutcomeTimeout, contract.Timeout},
		{"pool canceled", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.Canceled, Message: "canceled"}
		}, contract.OutcomeCanceled, contract.Canceled},
		{"handshake rejected", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.HandshakeRejected, Message: "rejected"}
		}, contract.OutcomeRejected, contract.HandshakeRejected},
		{"destination refused", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.DestinationRefused, Message: "refused"}
		}, contract.OutcomeRefused, contract.DestinationRefused},
		{"destination unconfirmed", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.DestinationUnconfirmed, Message: "eof"}
		}, contract.OutcomeUnconfirmed, contract.DestinationUnconfirmed},
		{"nil connection", func() (contract.PoolDialResult, error) {
			return contract.PoolDialResult{Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}, contract.OutcomeRejected, contract.Internal},
		{"pool TLS verification failure", func() (contract.PoolDialResult, error) {
			return dialTo(unverified.addr), nil
		}, contract.OutcomeTLSFailure, contract.TLSFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := baseOptions(nil, nil)
			opts.PolicyVersion = func() contract.PolicyVersion { return 5 }
			opts.RootCAs = srv.roots // does not trust the separate unverified server
			opts.Pool = fakePool{fn: func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
				return tc.result()
			}}
			e := NewEngine(opts)
			defer e.Close()
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
				Destination: probeTLSDestination("target.example.com"), PolicyVersion: 5,
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.Result.Outcome != tc.outcome || m.Result.Failure != tc.failure ||
				m.Result.Eligible || m.Attributable ||
				m.Result.Attribution != contract.ProbeAttributionNone {
				t.Fatalf("pool failure measurement=%+v, want outcome=%s failure=%s non-attributable",
					m.Result, tc.outcome, tc.failure)
			}
			st := contract.State{}
			pool.ApplyProbe(&st, m.Result, time.Now())
			if len(st.Health) != 0 {
				t.Fatalf("pool HTTP failure changed health: %+v", st.Health)
			}
		})
	}
}

type dialOnlyPool struct {
	dialed bool
}

func (p *dialOnlyPool) DialPool(_ context.Context, _ contract.PoolDialRequest) (contract.PoolDialResult, error) {
	p.dialed = true
	return contract.PoolDialResult{}, &contract.Failure{Kind: contract.PoolUnavailable}
}

func TestPoolHTTPProbeRequiresReadOnlyDialer(t *testing.T) {
	pl := &dialOnlyPool{}
	opts := baseOptions(nil, nil)
	opts.Pool = pl
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("target.example.com"), PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Internal ||
		m.Result.Eligible || pl.dialed {
		t.Fatalf("dial-only pool measurement=%+v dialed=%v, want fail-closed internal", m.Result, pl.dialed)
	}
}

func TestProbeCooldownMapIsCapped(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	opts := baseOptions(nil, nil)
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	e.mu.Lock()
	for i := 0; i < maxProbeCooldownEntries+20; i++ {
		e.lastProbe["old-"+strconv.Itoa(i)] = now
	}
	e.noteLastProbeLocked("new", now)
	size := len(e.lastProbe)
	_, present := e.lastProbe["new"]
	e.mu.Unlock()
	if size != maxProbeCooldownEntries || !present {
		t.Fatalf("lastProbe cap size=%d present=%v, want size=%d and new entry retained",
			size, present, maxProbeCooldownEntries)
	}
}

func TestProbeCooldownEntriesArePruned(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	opts := baseOptions(nil, nil)
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	old := contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("old.example.com"), PolicyVersion: 1,
	}
	oldKey := probeKey(old)
	e.mu.Lock()
	e.lastProbe[oldKey] = now
	e.mu.Unlock()
	now = now.Add(contract.ProbeCooldownBase + time.Second)
	current := contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("current.example.com"), PolicyVersion: 1,
	}
	key, err := e.admit(current)
	if err != nil {
		t.Fatal(err)
	}
	e.releaseProbe(key, current, e.opts.Clock(), true)
	e.mu.Lock()
	_, stale := e.lastProbe[oldKey]
	_, present := e.lastProbe[key]
	size := len(e.lastProbe)
	e.mu.Unlock()
	if stale || !present || size != 1 {
		t.Fatalf("lastProbe prune stale=%v present=%v size=%d, want old removed and current kept",
			stale, present, size)
	}
}

func TestHTTPProbeCooldownAndCancel(t *testing.T) {
	srv := startProbeHTTPServer(t, "target.example.com", 200, false)
	opts := directHTTPSOptions(srv, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", srv.addr)
	})
	e := NewEngine(opts)
	defer e.Close()
	dst := probeTLSDestination("target.example.com")

	for _, bad := range []struct {
		name string
		req  contract.ProbeRequest
	}{
		{"ip literal", contract.ProbeRequest{Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("192.0.2.1"), Port: 443}}},
		{"wrong port", contract.ProbeRequest{Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 8443}}},
		{"automatic rotate trigger", contract.ProbeRequest{Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerRotate,
			Destination: dst}},
		{"pool_http explicit exit", contract.ProbeRequest{Kind: contract.ProbePoolHTTP, Trigger: contract.TriggerManual,
			Exit: "x-a", Destination: dst}},
		{"host header injection", contract.ProbeRequest{Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "evil.example\r\nCookie: x=1", Port: 443}}},
	} {
		if _, err := e.Run(context.Background(), bad.req); err == nil {
			t.Fatalf("%s was accepted", bad.name)
		}
	}
	if _, err := e.Run(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual, Destination: dst,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Run(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual, Destination: dst,
	}); !errors.Is(err, ErrProbeCooldown) {
		t.Fatalf("second manual probe error=%v, want ErrProbeCooldown", err)
	}

	stallSrv := startProbeHTTPServer(t, "stall.example.com", 403, true)
	opts2 := directHTTPSOptions(stallSrv, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", stallSrv.addr)
	})
	e2 := NewEngine(opts2)
	defer e2.Close()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(150*time.Millisecond, cancel)
	m, err := e2.RunMeasurement(ctx, contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("stall.example.com"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeCanceled || m.Result.Eligible {
		t.Fatalf("canceled HTTP probe=%+v, want ineligible canceled", m.Result)
	}
}

type probeRawServer struct {
	addr string
	done chan struct{}
	once sync.Once
}

func startProbeRawServer(t *testing.T, handle func(net.Conn, <-chan struct{})) *probeRawServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &probeRawServer{addr: ln.Addr().String(), done: make(chan struct{})}
	var wg sync.WaitGroup
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				handle(c, s.done)
			}(raw)
		}
	}()
	t.Cleanup(func() {
		s.once.Do(func() { close(s.done) })
		_ = ln.Close()
		wg.Wait()
	})
	return s
}

// TestDirectHTTPSProbeTLSBlockedOutcomes verifies the D86 probe boundary:
// transport timeout/EOF/reset during the TLS stage becomes tls_blocked (still
// ineligible for a proposal until the pool confirms it), while a TLS protocol
// or malformed-record failure stays ordinary tls_failure.
func TestDirectHTTPSProbeTLSBlockedOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		action      string
		contextTime time.Duration
		outcome     contract.ProbeOutcome
		failure     contract.ErrorKind
	}{
		{"eof after client hello", "close", 0, contract.OutcomeTLSBlocked, contract.TLSFailure},
		{"reset after client hello", "reset", 0, contract.OutcomeTLSBlocked, contract.TLSFailure},
		{"timeout during handshake", "hold", 150 * time.Millisecond, contract.OutcomeTLSBlocked, contract.Timeout},
		{"plaintext record is tls failure", "http", 0, contract.OutcomeTLSFailure, contract.TLSFailure},
		{"fatal TLS alert is tls failure", "alert", 0, contract.OutcomeTLSFailure, contract.TLSFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var received []byte
			srv := startProbeRawServer(t, func(c net.Conn, done <-chan struct{}) {
				_ = c.SetReadDeadline(time.Now().Add(time.Second))
				buf := make([]byte, 4096)
				n, _ := c.Read(buf)
				mu.Lock()
				received = append(received, buf[:n]...)
				mu.Unlock()
				switch tc.action {
				case "close":
					_ = c.Close()
				case "reset":
					if tcp, ok := c.(*net.TCPConn); ok {
						_ = tcp.SetLinger(0)
					}
					_ = c.Close()
				case "http":
					_, _ = io.WriteString(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
					_ = c.Close()
				case "alert":
					_, _ = c.Write([]byte{0x15, 0x03, 0x03, 0x00, 0x02, 0x02, 0x28})
					_ = c.Close()
				case "hold":
					select {
					case <-done:
					case <-time.After(5 * time.Second):
					}
				}
			})
			opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
				return net.Dial("tcp", srv.addr)
			})
			e := NewEngine(opts)
			defer e.Close()
			ctx := context.Background()
			var cancel context.CancelFunc = func() {}
			if tc.contextTime > 0 {
				ctx, cancel = context.WithTimeout(ctx, tc.contextTime)
			}
			defer cancel()
			m, err := e.RunMeasurement(ctx, contract.ProbeRequest{
				Kind: contract.ProbeDirectHTTP, Trigger: contract.TriggerManual,
				Destination: probeTLSDestination("filtered.example.com"), PolicyVersion: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.Result.Outcome != tc.outcome || m.Result.Failure != tc.failure ||
				m.Result.Eligible || m.Result.HTTPStatus != 0 {
				t.Fatalf("measurement=%+v, want outcome=%s failure=%s ineligible",
					m.Result, tc.outcome, tc.failure)
			}
			if m.Result.Attribution != contract.ProbeAttributionNone || m.Attributable {
				t.Fatalf("attribution=%q attributable=%v, want none",
					m.Result.Attribution, m.Attributable)
			}
			mu.Lock()
			got := string(received)
			mu.Unlock()
			if strings.Contains(got, "GET /") {
				t.Fatalf("a failed TLS probe sent the HTTP request: %q", got)
			}
		})
	}
}

// TestDirectTLSProbeTransportCloseOutcome ensures the D61 probe kind reports
// a clean EOF/reset after TCP as the D86 tls_blocked candidate without making
// the raw probe eligible on its own. A TLS timeout stays the D61 timeout.
func TestDirectTLSProbeTransportCloseOutcome(t *testing.T) {
	srv := startProbeRawServer(t, func(c net.Conn, _ <-chan struct{}) {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 4096)
		_, _ = c.Read(buf)
		_ = c.Close()
	})
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		return net.Dial("tcp", srv.addr)
	})
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTLS, Trigger: contract.TriggerManual,
		Destination: probeTLSDestination("filtered.example.com"), PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSBlocked || m.Result.Failure != contract.TLSFailure ||
		m.Result.Eligible || m.Result.Attribution != contract.ProbeAttributionNone {
		t.Fatalf("direct TLS measurement=%+v, want ineligible tls_blocked", m.Result)
	}
	if m.Attributable {
		t.Fatal("a direct TLS transport close was attributed to an exit")
	}
}
