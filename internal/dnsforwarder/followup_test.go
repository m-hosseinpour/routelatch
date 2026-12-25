package dnsforwarder

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
)

func loggedDoHHandler(t *testing.T, reqLog *requestLog, handle func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message)) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		msg, body, err := readDNSRequest(r)
		if err != nil {
			t.Errorf("DoH request failed contract: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if reqLog != nil {
			reqLog.add(r, msg, body)
		}
		handle(w, r, msg)
	}
}

func writeTestAnswer(t *testing.T, w http.ResponseWriter, req dnsmessage.Message) {
	t.Helper()
	wire := mustResponseFor(t, req, dnsmessage.RCodeSuccess,
		[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
	writeDNSFixtureResponse(w, wire)
}

func assertQuerySuccess(t *testing.T, wire []byte, wantID uint16) {
	t.Helper()
	id, qr, _, rcode := responseHeader(t, wire)
	if id != wantID || !qr || rcode != 0 {
		t.Fatalf("response id=%d qr=%v rcode=%d, want id=%d qr=true rcode=0", id, qr, rcode, wantID)
	}
}

func assertFixedFailure(t *testing.T, f *Forwarder, wire []byte, wantID uint16, want FailureReason) {
	t.Helper()
	assertServFail(t, wire, wantID)
	if got := f.LastFailure(); got != want {
		t.Fatalf("LastFailure = %q, want %q", got, want)
	}
	if !want.Valid() {
		t.Fatalf("failure reason %q is not valid", want)
	}
}

func TestHostnameResolverTLSAndAuthority(t *testing.T) {
	cases := []struct {
		name     string
		resolver string
		dnsName  string
		wantHost string
		wantDial string
	}{
		{
			name:     "default-port-canonical-lowercase",
			resolver: "https://Resolver.Example/dns-query",
			dnsName:  "resolver.example",
			wantHost: "resolver.example",
			wantDial: "resolver.example:443",
		},
		{
			name:     "non-default-port",
			resolver: "https://resolver.example:8443/dns-query",
			dnsName:  "resolver.example",
			wantHost: "resolver.example:8443",
			wantDial: "resolver.example:8443",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, nil, []string{tc.dnsName})
			reqLog := &requestLog{}
			handler := standardDoHHandler(t, reqLog, func(req dnsmessage.Message, body []byte) ([]byte, error) {
				return responseFor(req, dnsmessage.RCodeSuccess,
					[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 44})}, nil, nil)
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, tc.resolver, rec.Dial, Options{QueryTimeout: MinQueryTimeout})

			query := queryA(t, 0x4242, "hostname-resolver.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x4242)

			reqs := reqLog.list()
			if len(reqs) != 1 {
				t.Fatalf("upstream requests = %d, want 1", len(reqs))
			}
			wantBody := rewriteIDZero(query)
			req := reqs[0]
			if req.Method != http.MethodPost || req.Path != "/dns-query" || req.RequestURI != "/dns-query" {
				t.Fatalf("request method/path = %s %s (%s)", req.Method, req.Path, req.RequestURI)
			}
			if req.Host != tc.wantHost {
				t.Fatalf("Host = %q, want %q", req.Host, tc.wantHost)
			}
			if req.ContentLength != int64(len(wantBody)) || !bytes.Equal(req.Body, wantBody) {
				t.Fatalf("body/content-length = %d/%v, want %d/%v", req.ContentLength, req.Body, len(wantBody), wantBody)
			}
			if addrs := rec.Addrs(); len(addrs) != 1 || addrs[0] != tc.wantDial {
				t.Fatalf("dial addrs = %v, want [%s]", addrs, tc.wantDial)
			}
			snis := fixture.SNIs()
			if len(snis) != 1 || snis[0] != tc.dnsName {
				t.Fatalf("SNIs = %v, want [%s]", snis, tc.dnsName)
			}
			if f.LastFailure() != "" {
				t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
			}
		})
	}
}

func TestHostnameResolverSameOriginRedirect(t *testing.T) {
	const hostname = "resolver.example"
	cert := testLeafCert(t, nil, []string{hostname})
	reqLog := &requestLog{}
	handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
		switch r.URL.EscapedPath() {
		case "/start":
			writeRedirect(w, http.StatusFound, "/final")
		case "/final":
			writeTestAnswer(t, w, msg)
		default:
			t.Errorf("unexpected hostname redirect path %q", r.URL.EscapedPath())
			http.NotFound(w, r)
		}
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	f, target := startTestForwarder(t, "https://"+hostname+"/start", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	query := queryA(t, 0x4243, "hostname-redirect.example.test.")
	assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x4243)

	reqs := reqLog.list()
	if len(reqs) != 2 || reqs[0].Path != "/start" || reqs[1].Path != "/final" {
		t.Fatalf("requests = %+v, want /start then /final", reqs)
	}
	assertRedirectHops(t, reqs, hostname, query)
	if addrs := rec.Addrs(); len(addrs) != 2 || addrs[0] != hostname+":443" || addrs[1] != hostname+":443" {
		t.Fatalf("dial addrs = %v, want both %s:443", addrs, hostname)
	}
	if snis := fixture.SNIs(); len(snis) != 2 || snis[0] != hostname || snis[1] != hostname {
		t.Fatalf("SNIs = %v, want two %q handshakes", snis, hostname)
	}
	if f.LastFailure() != "" {
		t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
	}
}

func TestServerNameOverrideIPResolver(t *testing.T) {
	cases := []struct {
		name         string
		resolver     string
		serverName   string
		wantName     string
		wantHost     string
		wantDialAddr string
	}{
		{
			name:         "default-port",
			resolver:     "https://203.0.113.10/dns-query",
			serverName:   "Resolver.Override.Example",
			wantName:     "resolver.override.example",
			wantHost:     "resolver.override.example",
			wantDialAddr: "203.0.113.10:443",
		},
		{
			name:         "non-default-port",
			resolver:     "https://203.0.113.10:8443/dns-query",
			serverName:   "resolver.override.example",
			wantName:     "resolver.override.example",
			wantHost:     "resolver.override.example:8443",
			wantDialAddr: "203.0.113.10:8443",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The certificate covers only the override name, proving
			// verification uses the override instead of the IP SAN.
			cert := testLeafCert(t, nil, []string{tc.wantName})
			reqLog := &requestLog{}
			handler := standardDoHHandler(t, reqLog, func(req dnsmessage.Message, body []byte) ([]byte, error) {
				return responseFor(req, dnsmessage.RCodeSuccess,
					[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 45})}, nil, nil)
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, tc.resolver, rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				ServerName:   tc.serverName,
			})

			query := queryA(t, 0x4343, "override-resolver.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x4343)

			reqs := reqLog.list()
			if len(reqs) != 1 || reqs[0].Host != tc.wantHost {
				t.Fatalf("requests = %+v, want one with Host %q", reqs, tc.wantHost)
			}
			if addrs := rec.Addrs(); len(addrs) != 1 || addrs[0] != tc.wantDialAddr {
				t.Fatalf("dial addrs = %v, want [%s]", addrs, tc.wantDialAddr)
			}
			snis := fixture.SNIs()
			if len(snis) != 1 || snis[0] != tc.wantName {
				t.Fatalf("SNIs = %v, want [%s]", snis, tc.wantName)
			}
			if f.LastFailure() != "" {
				t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
			}
		})
	}
}

func TestResolverPairValidation(t *testing.T) {
	rec := &dialRecorder{fn: dialToTarget("127.0.0.1:1")}
	cases := []struct {
		name       string
		resolver   string
		serverName string
		want       error
	}{
		{"hostname-resolver-with-override", "https://resolver.example/dns-query", "override.example", contract.ErrDNSResolverServerNameInvalid},
		{"missing-resolver-with-override", "", "override.example", contract.ErrDNSResolverServerNameInvalid},
		{"ip-literal-override-value", "https://203.0.113.10/dns-query", "203.0.113.11", contract.ErrDNSResolverServerNameInvalid},
		{"invalid-server-name", "https://203.0.113.10/dns-query", "bad_canary_override.example", contract.ErrDNSResolverServerNameInvalid},
		{"invalid-resolver-with-override", "https://127.0.0.1/dns-query", "override.example", contract.ErrDNSResolverServerNameInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := New(tc.resolver, rec.Dial, Options{QueryTimeout: MinQueryTimeout, ServerName: tc.serverName})
			if f != nil || !errors.Is(err, tc.want) {
				t.Fatalf("New error = %v (f=%v), want %v", err, f, tc.want)
			}
			for _, leak := range []string{"canary", "override.example", "resolver.example", "203.0.113", "dns-query"} {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("error leaked %q: %q", leak, err)
				}
			}
		})
	}
	if rec.Count() != 0 {
		t.Fatalf("dial count = %d, want 0 for rejected pairs", rec.Count())
	}

	f, err := New("https://203.0.113.10/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout, ServerName: ""})
	if err != nil || f == nil {
		t.Fatalf("New with explicitly empty server name error = %v, want accepted", err)
	}
	_ = f.Close()
}

func TestFailureReasonVocabulary(t *testing.T) {
	reasons := []FailureReason{FailurePoolUnavailable, FailureResolverTLSInvalid, FailureRedirectInvalid}
	for _, r := range reasons {
		if !r.Valid() {
			t.Fatalf("failure reason %q is not valid", r)
		}
	}
	if FailureRedirectInvalid != FailureReason(contract.DNSWarningResolverRedirectInvalid) {
		t.Fatalf("FailureRedirectInvalid = %q, want contract warning %q", FailureRedirectInvalid, contract.DNSWarningResolverRedirectInvalid)
	}
	if FailureReason("unknown_failure").Valid() {
		t.Fatalf("unknown failure reason reported valid")
	}
}

func TestDoHRedirectStatusesAndHopLimit(t *testing.T) {
	for _, status := range []int{
		http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect,
	} {
		t.Run("status-"+strconv.Itoa(status), func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			reqLog := &requestLog{}
			targetPath := "/next-" + strconv.Itoa(status)
			handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				switch r.URL.Path {
				case "/dns-query":
					w.Header().Set("Location", targetPath)
					w.WriteHeader(status)
					_, _ = w.Write([]byte("not a DNS answer"))
				case targetPath:
					writeTestAnswer(t, w, msg)
				default:
					t.Errorf("unexpected redirect path %q", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x5001, "redirect-status.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5001)

			reqs := reqLog.list()
			if len(reqs) != 2 || reqs[0].Path != "/dns-query" || reqs[1].Path != targetPath {
				t.Fatalf("requests = %+v, want paths /dns-query then %s", reqs, targetPath)
			}
			assertRedirectHops(t, reqs, testResolverV4, query)
			if rec.Count() != 2 {
				t.Fatalf("dial count = %d, want 2", rec.Count())
			}
			if snis := fixture.SNIs(); len(snis) != 2 {
				t.Fatalf("TLS handshakes = %d, want 2 fresh handshakes", len(snis))
			}
			if f.LastFailure() != "" {
				t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
			}
		})
	}

	runChain := func(t *testing.T, redirects int, wantSuccess bool) {
		t.Helper()
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLog := &requestLog{}
		var remoteMu sync.Mutex
		remotes := map[string]int{}
		handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			remoteMu.Lock()
			remotes[r.RemoteAddr]++
			remoteMu.Unlock()
			path := r.URL.Path
			if !strings.HasPrefix(path, "/step/") {
				t.Errorf("unexpected chain path %q", path)
				http.NotFound(w, r)
				return
			}
			step, err := strconv.Atoi(strings.TrimPrefix(path, "/step/"))
			if err != nil {
				t.Errorf("bad chain step path %q", path)
				http.NotFound(w, r)
				return
			}
			if step < redirects {
				w.Header().Set("Location", "/step/"+strconv.Itoa(step+1))
				w.WriteHeader(http.StatusFound)
				_, _ = w.Write([]byte("redirect body"))
				return
			}
			writeTestAnswer(t, w, msg)
		})
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		var failMu sync.Mutex
		var failures []FailureReason
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/step/0", rec.Dial, Options{
			QueryTimeout: MinQueryTimeout,
			OnFailure: func(reason FailureReason) {
				failMu.Lock()
				failures = append(failures, reason)
				failMu.Unlock()
			},
		})
		query := queryA(t, 0x5002, "redirect-chain.example.test.")
		got := mustUDPExchange(t, target, query)
		if wantSuccess {
			assertQuerySuccess(t, got, 0x5002)
		} else {
			assertFixedFailure(t, f, got, 0x5002, FailureRedirectInvalid)
			failMu.Lock()
			failedLast := len(failures) > 0 && failures[len(failures)-1] == FailureRedirectInvalid
			failMu.Unlock()
			if !failedLast {
				t.Fatalf("OnFailure reasons = %v, want trailing %q", failures, FailureRedirectInvalid)
			}
		}

		wantRequests := redirects + 1
		if !wantSuccess {
			wantRequests = maxDoHRedirects + 1
		}
		reqs := reqLog.list()
		if len(reqs) != wantRequests {
			t.Fatalf("upstream requests = %d, want %d", len(reqs), wantRequests)
		}
		for i, req := range reqs {
			wantPath := "/step/" + strconv.Itoa(i)
			if req.Path != wantPath {
				t.Fatalf("request %d path = %q, want %q", i, req.Path, wantPath)
			}
		}
		assertRedirectHops(t, reqs, testResolverV4, query)
		if rec.Count() != wantRequests {
			t.Fatalf("dial count = %d, want %d", rec.Count(), wantRequests)
		}
		if snis := fixture.SNIs(); len(snis) != wantRequests {
			t.Fatalf("TLS handshakes = %d, want %d", len(snis), wantRequests)
		}
		remoteMu.Lock()
		uniqueRemotes := len(remotes)
		remoteMu.Unlock()
		if uniqueRemotes != wantRequests {
			t.Fatalf("unique client connections = %d, want %d", uniqueRemotes, wantRequests)
		}
	}
	t.Run("hops-0", func(t *testing.T) { runChain(t, 0, true) })
	t.Run("hops-1", func(t *testing.T) { runChain(t, 1, true) })
	t.Run("hops-3-four-requests", func(t *testing.T) { runChain(t, 3, true) })
	t.Run("hops-4-cap-fails-after-four-requests", func(t *testing.T) { runChain(t, 4, false) })
}

func TestDoHRedirectOversizedBodyNotDrained(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	reqLog := &requestLog{}
	handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Location", "/final")
			w.WriteHeader(http.StatusFound)
			flusher, _ := w.(http.Flusher)
			chunk := bytes.Repeat([]byte("r"), 16<<10)
			for i := 0; i < 128; i++ { // 2 MiB chunked redirect body.
				if _, err := w.Write(chunk); err != nil {
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
		case "/final":
			writeTestAnswer(t, w, msg)
		default:
			t.Errorf("unexpected redirect body path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, false, false, handler)
	var mu sync.Mutex
	var conns []*readCountingConn
	rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
		d := net.Dialer{}
		c, err := d.DialContext(ctx, "tcp", fixture.addr)
		if err != nil {
			return nil, err
		}
		cc := &readCountingConn{Conn: c, closeDelay: 100 * time.Millisecond}
		mu.Lock()
		conns = append(conns, cc)
		mu.Unlock()
		return cc, nil
	}}
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/start", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	query := queryA(t, 0x5016, "redirect-body-bound.example.test.")
	assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5016)

	reqs := reqLog.list()
	if len(reqs) != 2 || reqs[0].Path != "/start" || reqs[1].Path != "/final" {
		t.Fatalf("requests = %+v, want /start then /final", reqs)
	}
	if f.LastFailure() != "" {
		t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(conns) != 2 {
		t.Fatalf("upstream connections = %d, want 2 fresh one-shot connections", len(conns))
	}
	// The bounded discard reads at most redirectBodyLimit body bytes plus
	// bounded header/TLS/bufio read-ahead, never the rest of the 2 MiB body.
	const maxRead = redirectBodyLimit + 64<<10
	if got := conns[0].n.Load(); got > maxRead {
		t.Fatalf("redirect hop read %d bytes from resolver, want <= %d", got, maxRead)
	}
}

type readCountingConn struct {
	net.Conn
	n          atomic.Int64
	closeDelay time.Duration
	closeOnce  sync.Once
}

func (c *readCountingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// Close delays the actual teardown so an HTTP client drain racing with an
// immediate close is observable instead of hidden by the socket disappearing.
func (c *readCountingConn) Close() error {
	c.closeOnce.Do(func() {
		if c.closeDelay > 0 {
			time.Sleep(c.closeDelay)
		}
	})
	return c.Conn.Close()
}

func assertRedirectHops(t *testing.T, reqs []loggedRequest, wantHost string, query []byte) {
	t.Helper()
	wantBody := rewriteIDZero(query)
	for i, req := range reqs {
		if req.Method != http.MethodPost {
			t.Fatalf("hop %d method = %q, want POST", i, req.Method)
		}
		if req.Host != wantHost {
			t.Fatalf("hop %d Host = %q, want %q", i, req.Host, wantHost)
		}
		if req.ContentLength != int64(len(wantBody)) {
			t.Fatalf("hop %d ContentLength = %d, want %d", i, req.ContentLength, len(wantBody))
		}
		if !bytes.Equal(req.Body, wantBody) {
			t.Fatalf("hop %d body differs from the shared ID=0 query wire", i)
		}
	}
}

func TestDoHRedirectLocationValidation(t *testing.T) {
	multiple := func() []string { return []string{"/a", "/b"} }
	cases := []struct {
		name      string
		locations []string
	}{
		{"missing", nil},
		{"empty", []string{""}},
		{"whitespace-only", []string{" \t "}},
		{"multiple", multiple()},
		{"non-https", []string{"http://203.0.113.10/next"}},
		{"uppercase-scheme", []string{"HTTPS://203.0.113.10/next"}},
		{"query", []string{"/next?x=1"}},
		{"empty-query", []string{"/next?"}},
		{"fragment", []string{"/next#frag"}},
		{"empty-fragment", []string{"/next#"}},
		{"userinfo", []string{"https://user:pass@203.0.113.10/next"}},
		{"forbidden-ip", []string{"https://127.0.0.1/next"}},
		{"numeric-hostname", []string{"https://1234/next"}},
		{"single-label-hostname", []string{"https://localhost/next"}},
		{"trailing-dot-hostname", []string{"https://resolver.example./next"}},
		{"invalid-port", []string{"https://203.0.113.10:0/next"}},
		{"zone", []string{"https://[fe80::1%25eth0]/next"}},
		{"backslash", []string{"/next\\evil"}},
		{"internal-space", []string{"/ne xt"}},
		{"empty-host", []string{"https:///next"}},
		{"other-scheme", []string{"ftp://203.0.113.10/next"}},
		{"bad-escape", []string{"/bad%zz"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			reqLog := &requestLog{}
			handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				if r.URL.Path != "/dns-query" {
					t.Errorf("redirect target unexpectedly requested: %q", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				for _, loc := range tc.locations {
					w.Header().Add("Location", loc)
				}
				w.WriteHeader(http.StatusFound)
				_, _ = w.Write([]byte("redirect"))
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			var failMu sync.Mutex
			var failures []FailureReason
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				OnFailure: func(reason FailureReason) {
					failMu.Lock()
					failures = append(failures, reason)
					failMu.Unlock()
				},
			})
			query := queryA(t, 0x5003, "invalid-redirect.example.test.")
			got := mustUDPExchange(t, target, query)
			assertFixedFailure(t, f, got, 0x5003, FailureRedirectInvalid)
			failMu.Lock()
			failedLast := len(failures) > 0 && failures[len(failures)-1] == FailureRedirectInvalid
			failMu.Unlock()
			if !failedLast {
				t.Fatalf("OnFailure reasons = %v, want trailing %q", failures, FailureRedirectInvalid)
			}
			if reqLog.count() != 1 {
				t.Fatalf("upstream HTTP requests = %d, want 1", reqLog.count())
			}
			if rec.Count() != 1 {
				t.Fatalf("dial count = %d, want 1", rec.Count())
			}
		})
	}
}

func TestDoHRedirectRelativeAndAbsoluteTargets(t *testing.T) {
	cases := []struct {
		name     string
		location string
		wantPath string
	}{
		{"relative", "next", "/base/next"},
		{"relative-parent", "../next", "/next"},
		{"absolute-path", "/abs/next", "/abs/next"},
		{"network-path", "//203.0.113.10/net/next", "/net/next"},
		{"absolute-url", "https://203.0.113.10:443/abs/next", "/abs/next"},
		{"trimmed-ows", "  /abs/trimmed  ", "/abs/trimmed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			reqLog := &requestLog{}
			handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				switch r.URL.Path {
				case "/base/dns-query":
					w.Header().Set("Location", tc.location)
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				case tc.wantPath:
					writeTestAnswer(t, w, msg)
				default:
					t.Errorf("unexpected path %q, want %q", r.URL.Path, tc.wantPath)
					http.NotFound(w, r)
				}
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/base/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x5004, "relative-redirect.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5004)

			reqs := reqLog.list()
			if len(reqs) != 2 || reqs[0].Path != "/base/dns-query" || reqs[1].Path != tc.wantPath {
				t.Fatalf("requests = %+v, want /base/dns-query then %s", reqs, tc.wantPath)
			}
			assertRedirectHops(t, reqs, testResolverV4, query)
			if rec.Count() != 2 {
				t.Fatalf("dial count = %d, want 2", rec.Count())
			}
			if snis := fixture.SNIs(); len(snis) != 2 {
				t.Fatalf("TLS handshakes = %d, want 2", len(snis))
			}
			if f.LastFailure() != "" {
				t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
			}
		})
	}
}

func TestDoHRedirectLoopDetection(t *testing.T) {
	cases := []struct {
		name         string
		resolverPath string
		locations    map[string]string
		wantPaths    []string
	}{
		{
			name:         "self",
			resolverPath: "/dns-query",
			locations:    map[string]string{"/dns-query": "/dns-query"},
			wantPaths:    []string{"/dns-query"},
		},
		{
			name:         "canonical-dot-self",
			resolverPath: "/a/b",
			locations:    map[string]string{"/a/b": "/a/./b"},
			wantPaths:    []string{"/a/b"},
		},
		{
			name:         "two-hop-cycle",
			resolverPath: "/a",
			locations:    map[string]string{"/a": "/b", "/b": "/a"},
			wantPaths:    []string{"/a", "/b"},
		},
		{
			name:         "default-path-loop",
			resolverPath: "",
			locations:    map[string]string{"/dns-query": "/"},
			wantPaths:    []string{"/dns-query"},
		},
		{
			name:         "percent-hex-case-loop",
			resolverPath: "/a%2fb/",
			locations:    map[string]string{"/a%2Fb/": "/a%2fb/"},
			wantPaths:    []string{"/a%2Fb/"},
		},
		{
			name:         "encoded-dot-loop",
			resolverPath: "/x/%2e%2e/y",
			locations:    map[string]string{"/x/%2E%2E/y": "/x/%2e%2e/y"},
			wantPaths:    []string{"/x/%2E%2E/y"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			reqLog := &requestLog{}
			handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				loc, ok := tc.locations[r.URL.EscapedPath()]
				if !ok {
					t.Errorf("unexpected loop path %q", r.URL.EscapedPath())
					writeTestAnswer(t, w, msg)
					return
				}
				w.Header().Set("Location", loc)
				w.WriteHeader(http.StatusFound)
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, "https://"+testResolverV4+tc.resolverPath, rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x5005, "loop-redirect.example.test.")
			got := mustUDPExchange(t, target, query)
			assertFixedFailure(t, f, got, 0x5005, FailureRedirectInvalid)

			reqs := reqLog.list()
			if len(reqs) != len(tc.wantPaths) {
				t.Fatalf("upstream requests = %d, want %d", len(reqs), len(tc.wantPaths))
			}
			for i, wantPath := range tc.wantPaths {
				if reqs[i].Path != wantPath {
					t.Fatalf("request %d path = %q, want %q", i, reqs[i].Path, wantPath)
				}
			}
			if rec.Count() != len(tc.wantPaths) {
				t.Fatalf("dial count = %d, want %d", rec.Count(), len(tc.wantPaths))
			}
		})
	}
}

func TestDoHRedirectCanonicalPath(t *testing.T) {
	initialCases := []struct {
		name     string
		resolver string
		wantPath string
	}{
		{"dot-segments-hex-case", "https://" + testResolverV4 + "/a/../b/./c%2e%2f%2F/", "/b/c%2E%2F%2F/"},
		{"percent-encoded-dots-preserved", "https://" + testResolverV4 + "/x/%2e%2e/y/", "/x/%2E%2E/y/"},
		{"trailing-slash-preserved", "https://" + testResolverV4 + "/a/b/", "/a/b/"},
		{"trailing-dot-slash", "https://" + testResolverV4 + "/a/.", "/a/"},
		{"distinct-trailing-slash", "https://" + testResolverV4 + "/dns-query/", "/dns-query/"},
	}
	for _, tc := range initialCases {
		t.Run("initial-"+tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			reqLog := &requestLog{}
			handler := standardDoHHandler(t, reqLog, func(req dnsmessage.Message, body []byte) ([]byte, error) {
				return responseFor(req, dnsmessage.RCodeSuccess,
					[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			_, target := startTestForwarder(t, tc.resolver, rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x5006, "canonical-initial.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5006)
			reqs := reqLog.list()
			if len(reqs) != 1 {
				t.Fatalf("upstream requests = %d, want 1", len(reqs))
			}
			if reqs[0].Path != tc.wantPath || reqs[0].RequestURI != tc.wantPath {
				t.Fatalf("request target path=%q URI=%q, want %q", reqs[0].Path, reqs[0].RequestURI, tc.wantPath)
			}
		})
	}

	t.Run("redirect-target-canonical-path", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLog := &requestLog{}
		const wantTarget = "/x/%2E%2E/z/"
		handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			switch r.URL.EscapedPath() {
			case "/start":
				w.Header().Set("Location", "/x/%2e%2e/./y%2f/../z/")
				w.WriteHeader(http.StatusFound)
			case wantTarget:
				writeTestAnswer(t, w, msg)
			default:
				t.Errorf("unexpected redirect canonical path %q, want %q", r.URL.EscapedPath(), wantTarget)
				http.NotFound(w, r)
			}
		})
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/start", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x5007, "canonical-redirect.example.test.")
		assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5007)
		reqs := reqLog.list()
		if len(reqs) != 2 || reqs[0].Path != "/start" || reqs[1].Path != wantTarget || reqs[1].RequestURI != wantTarget {
			t.Fatalf("requests = %+v, want /start then %s", reqs, wantTarget)
		}
		if rec.Count() != 2 {
			t.Fatalf("dial count = %d, want 2", rec.Count())
		}
		if f.LastFailure() != "" {
			t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
		}
	})

	t.Run("trailing-slash-is-not-a-loop", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLog := &requestLog{}
		handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			switch r.URL.Path {
			case "/dns-query":
				w.Header().Set("Location", "/dns-query/")
				w.WriteHeader(http.StatusFound)
			case "/dns-query/":
				writeTestAnswer(t, w, msg)
			default:
				t.Errorf("unexpected trailing-slash path %q", r.URL.Path)
				http.NotFound(w, r)
			}
		})
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x5008, "trailing-slash-redirect.example.test.")
		assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5008)
		reqs := reqLog.list()
		if len(reqs) != 2 || reqs[0].Path != "/dns-query" || reqs[1].Path != "/dns-query/" {
			t.Fatalf("requests = %+v, want /dns-query then /dns-query/", reqs)
		}
	})
}

func writeRedirect(w http.ResponseWriter, status int, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(status)
	_, _ = w.Write([]byte("redirect"))
}

func TestRedirectServerNameOverrideScope(t *testing.T) {
	t.Run("same-origin-keeps-override", func(t *testing.T) {
		locations := []string{
			"/final",
			"https://203.0.113.10/final",
			"https://203.0.113.10:443/final",
		}
		for _, location := range locations {
			t.Run(location, func(t *testing.T) {
				const override = "resolved.override.example"
				cert := testLeafCert(t, nil, []string{override})
				reqLog := &requestLog{}
				handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
					switch r.URL.Path {
					case "/start":
						writeRedirect(w, http.StatusFound, location)
					case "/final":
						writeTestAnswer(t, w, msg)
					default:
						t.Errorf("unexpected same-origin path %q", r.URL.Path)
						http.NotFound(w, r)
					}
				})
				fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)
				rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
				f, target := startTestForwarder(t, "https://203.0.113.10/start", rec.Dial, Options{
					QueryTimeout: MinQueryTimeout,
					ServerName:   "Resolved.Override.Example",
				})
				query := queryA(t, 0x5009, "same-origin-override.example.test.")
				assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5009)
				reqs := reqLog.list()
				if len(reqs) != 2 || reqs[0].Path != "/start" || reqs[1].Path != "/final" {
					t.Fatalf("requests = %+v, want /start then /final", reqs)
				}
				assertRedirectHops(t, reqs, override, query)
				if addrs := rec.Addrs(); len(addrs) != 2 || addrs[0] != "203.0.113.10:443" || addrs[1] != "203.0.113.10:443" {
					t.Fatalf("dial addrs = %v, want both configured IP:443", addrs)
				}
				snis := fixture.SNIs()
				if len(snis) != 2 || snis[0] != override || snis[1] != override {
					t.Fatalf("SNIs = %v, want two %q verifications", snis, override)
				}
				if f.LastFailure() != "" {
					t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
				}
			})
		}
	})

	type crossCase struct {
		name           string
		location       string
		secondAddr     string
		secondCert     func(t *testing.T) tls.Certificate
		wantSecondHost string
		wantSecondSNI  string
	}
	crossCases := []crossCase{
		{
			name:           "different-ip",
			location:       "https://203.0.113.11/final",
			secondAddr:     "203.0.113.11:443",
			secondCert:     func(t *testing.T) tls.Certificate { return testLeafCert(t, certIPs("203.0.113.11"), nil) },
			wantSecondHost: "203.0.113.11",
			wantSecondSNI:  "",
		},
		{
			name:           "different-port-same-ip",
			location:       "https://203.0.113.10:8443/final",
			secondAddr:     "203.0.113.10:8443",
			secondCert:     func(t *testing.T) tls.Certificate { return testLeafCert(t, certIPs("203.0.113.10"), nil) },
			wantSecondHost: "203.0.113.10:8443",
			wantSecondSNI:  "",
		},
		{
			name:           "different-hostname",
			location:       "https://other.example/final",
			secondAddr:     "other.example:443",
			secondCert:     func(t *testing.T) tls.Certificate { return testLeafCert(t, nil, []string{"other.example"}) },
			wantSecondHost: "other.example",
			wantSecondSNI:  "other.example",
		},
	}
	for _, tc := range crossCases {
		t.Run("cross-origin-drops-override-"+tc.name, func(t *testing.T) {
			const override = "override.example"
			certA := testLeafCert(t, nil, []string{override})
			reqLogA := &requestLog{}
			handlerA := loggedDoHHandler(t, reqLogA, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				if r.URL.Path != "/start" {
					t.Errorf("fixture A unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				writeRedirect(w, http.StatusFound, tc.location)
			})
			fixtureA := startDoHFixture(t, "tcp4", "127.0.0.1:0", certA, true, true, handlerA)

			reqLogB := &requestLog{}
			handlerB := loggedDoHHandler(t, reqLogB, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
				if r.URL.Path != "/final" {
					t.Errorf("fixture B unexpected path %q", r.URL.Path)
					http.NotFound(w, r)
					return
				}
				writeTestAnswer(t, w, msg)
			})
			fixtureB := startDoHFixture(t, "tcp4", "127.0.0.1:0", tc.secondCert(t), true, true, handlerB)

			targets := map[string]string{
				"203.0.113.10:443": fixtureA.addr,
				tc.secondAddr:      fixtureB.addr,
			}
			rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
				target, ok := targets[addr]
				if !ok {
					return nil, fmt.Errorf("unexpected dial address %s", addr)
				}
				d := net.Dialer{}
				return d.DialContext(ctx, "tcp", target)
			}}
			f, target := startTestForwarder(t, "https://203.0.113.10/start", rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				ServerName:   override,
			})
			query := queryA(t, 0x5010, "cross-origin-override.example.test.")
			assertQuerySuccess(t, mustUDPExchange(t, target, query), 0x5010)

			reqsA := reqLogA.list()
			reqsB := reqLogB.list()
			if len(reqsA) != 1 || reqsA[0].Host != override || reqsA[0].Path != "/start" {
				t.Fatalf("initial requests = %+v, want Host %q /start", reqsA, override)
			}
			if len(reqsB) != 1 || reqsB[0].Host != tc.wantSecondHost || reqsB[0].Path != "/final" {
				t.Fatalf("redirect target requests = %+v, want Host %q /final", reqsB, tc.wantSecondHost)
			}
			if addrs := rec.Addrs(); len(addrs) != 2 || addrs[0] != "203.0.113.10:443" || addrs[1] != tc.secondAddr {
				t.Fatalf("dial addrs = %v, want [203.0.113.10:443 %s]", addrs, tc.secondAddr)
			}
			if snis := fixtureA.SNIs(); len(snis) != 1 || snis[0] != override {
				t.Fatalf("initial SNIs = %v, want [%s]", snis, override)
			}
			if snis := fixtureB.SNIs(); len(snis) != 1 || snis[0] != tc.wantSecondSNI {
				t.Fatalf("target SNIs = %v, want [%q]", snis, tc.wantSecondSNI)
			}
			if f.LastFailure() != "" {
				t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
			}
		})
	}
}

func TestRedirectHopFailuresClassification(t *testing.T) {
	t.Run("target-tls-failure", func(t *testing.T) {
		certA := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLogA := &requestLog{}
		handlerA := loggedDoHHandler(t, reqLogA, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			writeRedirect(w, http.StatusFound, "https://203.0.113.11/final")
		})
		fixtureA := startDoHFixture(t, "tcp4", "127.0.0.1:0", certA, true, true, handlerA)

		certB := testLeafCert(t, certIPs("203.0.113.99"), nil)
		var hitsB atomic.Int64
		handlerB := func(w http.ResponseWriter, r *http.Request) {
			hitsB.Add(1)
			http.Error(w, "should not be reached", http.StatusInternalServerError)
		}
		fixtureB := startDoHFixture(t, "tcp4", "127.0.0.1:0", certB, true, true, handlerB)

		targets := map[string]string{
			"203.0.113.10:443": fixtureA.addr,
			"203.0.113.11:443": fixtureB.addr,
		}
		rec := &dialRecorder{fn: dialViaMap(targets)}
		var failMu sync.Mutex
		var failures []FailureReason
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
			QueryTimeout: MinQueryTimeout,
			OnFailure: func(reason FailureReason) {
				failMu.Lock()
				failures = append(failures, reason)
				failMu.Unlock()
			},
		})
		query := queryA(t, 0x5011, "target-tls-failure.example.test.")
		got := mustUDPExchange(t, target, query)
		assertFixedFailure(t, f, got, 0x5011, FailureResolverTLSInvalid)
		failMu.Lock()
		failedLast := len(failures) > 0 && failures[len(failures)-1] == FailureResolverTLSInvalid
		failMu.Unlock()
		if !failedLast {
			t.Fatalf("OnFailure reasons = %v, want trailing %q", failures, FailureResolverTLSInvalid)
		}
		if reqLogA.count() != 1 {
			t.Fatalf("initial HTTP requests = %d, want 1", reqLogA.count())
		}
		if hitsB.Load() != 0 {
			t.Fatalf("redirect target HTTP hits = %d, want 0 after TLS failure", hitsB.Load())
		}
		if rec.Count() != 2 {
			t.Fatalf("dial count = %d, want 2 (initial plus failed target, no retry)", rec.Count())
		}
	})

	t.Run("target-dial-failure", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLog := &requestLog{}
		handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			if r.URL.Path == "/dns-query" {
				writeRedirect(w, http.StatusFound, "https://203.0.113.11/final")
				return
			}
			t.Errorf("redirect target HTTP should not be reached: %q", r.URL.Path)
			http.NotFound(w, r)
		})
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		var calls atomic.Int64
		rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if calls.Add(1) == 1 {
				d := net.Dialer{}
				return d.DialContext(ctx, "tcp", fixture.addr)
			}
			return nil, errors.New("pool dial canary failure")
		}}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x5012, "target-dial-failure.example.test.")
		got := mustUDPExchange(t, target, query)
		assertFixedFailure(t, f, got, 0x5012, FailurePoolUnavailable)
		if rec.Count() != 2 {
			t.Fatalf("dial count = %d, want 2", rec.Count())
		}
		if reqLog.count() != 1 {
			t.Fatalf("HTTP requests = %d, want 1", reqLog.count())
		}
	})

	t.Run("target-http-protocol-failure", func(t *testing.T) {
		certA := testLeafCert(t, certIPs(testResolverV4), nil)
		reqLogA := &requestLog{}
		handlerA := loggedDoHHandler(t, reqLogA, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			writeRedirect(w, http.StatusFound, "https://203.0.113.11/final")
		})
		fixtureA := startDoHFixture(t, "tcp4", "127.0.0.1:0", certA, true, false, handlerA)

		certB := testLeafCert(t, certIPs("203.0.113.11"), nil)
		reqLogB := &requestLog{}
		handlerB := loggedDoHHandler(t, reqLogB, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
			if r.URL.Path != "/final" {
				t.Errorf("unexpected target path %q", r.URL.Path)
			}
			w.Header().Set("Content-Type", dnsMediaType)
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		fixtureB := startDoHFixture(t, "tcp4", "127.0.0.1:0", certB, true, false, handlerB)

		rec := &dialRecorder{fn: dialViaMap(map[string]string{
			"203.0.113.10:443": fixtureA.addr,
			"203.0.113.11:443": fixtureB.addr,
		})}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x5013, "target-http-failure.example.test.")
		got := mustUDPExchange(t, target, query)
		assertFixedFailure(t, f, got, 0x5013, FailurePoolUnavailable)
		if rec.Count() != 2 {
			t.Fatalf("dial count = %d, want 2", rec.Count())
		}
		if reqLogA.count() != 1 || reqLogB.count() != 1 {
			t.Fatalf("HTTP requests initial=%d target=%d, want 1 each", reqLogA.count(), reqLogB.count())
		}
	})
}

func dialViaMap(targets map[string]string) DialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		target, ok := targets[addr]
		if !ok {
			return nil, fmt.Errorf("unexpected dial address %s", addr)
		}
		d := net.Dialer{}
		return d.DialContext(ctx, "tcp", target)
	}
}

func TestRedirectSharedQueryTimeout(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	reqLog := &requestLog{}
	secondEntered := make(chan struct{}, 1)
	secondCanceled := make(chan struct{}, 1)
	handler := loggedDoHHandler(t, reqLog, func(w http.ResponseWriter, r *http.Request, msg dnsmessage.Message) {
		switch r.URL.Path {
		case "/start":
			select {
			case <-time.After(2200 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
			writeRedirect(w, http.StatusFound, "/final")
		case "/final":
			select {
			case secondEntered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case secondCanceled <- struct{}{}:
			default:
			}
		default:
			t.Errorf("unexpected timeout path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	var failMu sync.Mutex
	var failures []FailureReason
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/start", rec.Dial, Options{
		QueryTimeout: MinQueryTimeout,
		OnFailure: func(reason FailureReason) {
			failMu.Lock()
			failures = append(failures, reason)
			failMu.Unlock()
		},
	})
	query := queryA(t, 0x5014, "shared-timeout.example.test.")
	start := time.Now()
	got, err := exchangeUDP(target, query, 6*time.Second)
	if err != nil {
		t.Fatalf("UDP exchange after shared timeout: %v", err)
	}
	elapsed := time.Since(start)
	assertFixedFailure(t, f, got, 0x5014, FailurePoolUnavailable)
	if elapsed < time.Second || elapsed >= 4500*time.Millisecond {
		t.Fatalf("elapsed = %v, want shared ~%v deadline rather than a fresh per-hop timeout", elapsed, MinQueryTimeout)
	}
	select {
	case <-secondEntered:
	default:
		t.Fatalf("second hop never started")
	}
	select {
	case <-secondCanceled:
	case <-time.After(2 * time.Second):
		t.Fatalf("second hop request context was not canceled at the shared deadline")
	}
	if reqLog.count() != 2 {
		t.Fatalf("upstream requests = %d, want 2 (no retry)", reqLog.count())
	}
	if rec.Count() != 2 {
		t.Fatalf("dial count = %d, want 2 (no retry)", rec.Count())
	}
	failMu.Lock()
	failedLast := len(failures) > 0 && failures[len(failures)-1] == FailurePoolUnavailable
	failMu.Unlock()
	if !failedLast {
		t.Fatalf("OnFailure reasons = %v, want trailing %q", failures, FailurePoolUnavailable)
	}
}

func TestFollowupD21NoServerNameOrLocationLeak(t *testing.T) {
	var logBuf lockedBuffer
	oldWriter := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldWriter)

	const (
		serverNameCanary = "canary-override.example"
		locationCanary   = "http://canary-target.example/canary-path?token=canary-query"
	)
	cert := testLeafCert(t, nil, []string{serverNameCanary})
	var failMu sync.Mutex
	var failures []FailureReason
	handler := func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := readDNSRequest(r); err != nil {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		w.Header().Set("Location", locationCanary)
		w.WriteHeader(http.StatusFound)
	}
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout: MinQueryTimeout,
		ServerName:   serverNameCanary,
		OnFailure: func(reason FailureReason) {
			failMu.Lock()
			failures = append(failures, reason)
			failMu.Unlock()
		},
	})
	query := queryA(t, 0x5015, "canary-qname.example.test.")
	got := mustUDPExchange(t, target, query)
	assertFixedFailure(t, f, got, 0x5015, FailureRedirectInvalid)
	if rec.Count() != 1 {
		t.Fatalf("dial count = %d, want 1 (invalid redirect not requested)", rec.Count())
	}
	combined := logBuf.String()
	failMu.Lock()
	for _, reason := range failures {
		combined += string(reason)
	}
	failMu.Unlock()
	combined += string(f.LastFailure())
	for _, leak := range []string{"canary-override", "canary-target", "canary-path", "canary-query", "canary-qname", testResolverV4} {
		if strings.Contains(combined, leak) {
			t.Fatalf("follow-up failure/log output leaked %q: %q", leak, combined)
		}
	}
}
