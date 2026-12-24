package dnsforwarder

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
)

func assertServFail(t *testing.T, wire []byte, wantID uint16) {
	t.Helper()
	id, qr, _, rcode := responseHeader(t, wire)
	if id != wantID {
		t.Fatalf("response ID = %d, want %d", id, wantID)
	}
	if !qr {
		t.Fatalf("response QR = 0, want 1")
	}
	if rcode != rcodeServFail {
		t.Fatalf("response RCODE = %d, want SERVFAIL(%d)", rcode, rcodeServFail)
	}
	msg := parseDNSMessage(t, wire)
	if len(msg.Questions) != 1 {
		t.Fatalf("SERVFAIL questions = %d, want 1", len(msg.Questions))
	}
}

func firstAnswerA(t *testing.T, wire []byte) [4]byte {
	t.Helper()
	msg := parseDNSMessage(t, wire)
	if len(msg.Answers) == 0 {
		t.Fatalf("response has no answers")
	}
	a, ok := msg.Answers[0].Body.(*dnsmessage.AResource)
	if !ok {
		t.Fatalf("first answer is %T, want A", msg.Answers[0].Body)
	}
	return a.A
}

func TestDoHRequestAndResponsePassthrough(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	var respMu sync.Mutex
	var fixtureResponse []byte
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		name := req.Questions[0].Name
		wire, err := responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(name, [4]byte{192, 0, 2, 10})},
			[]dnsmessage.Resource{soaAnswer(name, "ns.example.test.", "hostmaster.example.test.")},
			[]dnsmessage.Resource{aAnswer(dnsmessage.MustNewName("ns.example.test."), [4]byte{192, 0, 2, 53})},
		)
		if err != nil {
			return nil, err
		}
		respMu.Lock()
		fixtureResponse = append([]byte(nil), wire...)
		respMu.Unlock()
		return wire, nil
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, true, handler)

	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	var failures []FailureReason
	var failMu sync.Mutex
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		OnFailure: func(reason FailureReason) {
			failMu.Lock()
			failures = append(failures, reason)
			failMu.Unlock()
		},
	})
	if got := f.Target(); got != target {
		t.Fatalf("Target() = %v, want %v", got, target)
	}
	defer f.Close()

	query := buildQuery(t, 0x1234, "example.test.", dnsmessage.TypeA, 1232, nil)
	got := mustUDPExchange(t, target, query)

	reqs := log.list()
	if len(reqs) != 1 {
		t.Fatalf("upstream requests = %d, want 1", len(reqs))
	}
	req := reqs[0]
	if req.Proto != "HTTP/2.0" {
		t.Fatalf("upstream proto = %q, want HTTP/2.0", req.Proto)
	}
	if req.Path != "/dns-query" {
		t.Fatalf("upstream path = %q, want /dns-query", req.Path)
	}
	if !bytes.Equal(req.Body, rewriteIDZero(query)) {
		t.Fatalf("upstream query wire was not preserved with ID=0")
	}
	if rec.Count() != 1 {
		t.Fatalf("dial count = %d, want 1", rec.Count())
	}
	if addrs := rec.Addrs(); len(addrs) != 1 || addrs[0] != testResolverV4+":443" {
		t.Fatalf("dial addrs = %v, want [%s:443]", addrs, testResolverV4)
	}
	for _, sni := range fixture.SNIs() {
		if sni != "" {
			t.Fatalf("TLS SNI = %q, want empty for IP-literal resolver", sni)
		}
	}

	respMu.Lock()
	want := append([]byte(nil), fixtureResponse...)
	respMu.Unlock()
	binary.BigEndian.PutUint16(want[0:2], 0x1234)
	if !bytes.Equal(got, want) {
		t.Fatalf("forwarded response bytes differ from validated upstream answer")
	}
	failMu.Lock()
	defer failMu.Unlock()
	if len(failures) != 0 || f.LastFailure() != "" {
		t.Fatalf("unexpected failures: %v / %q", failures, f.LastFailure())
	}
}

func TestResolverPathsAndInvalidResolverErrors(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)

	cases := []struct {
		name string
		url  string
		path string
	}{
		{"default-empty", "https://" + testResolverV4, "/dns-query"},
		{"default-root", "https://" + testResolverV4 + "/", "/dns-query"},
		{"explicit-default", "https://" + testResolverV4 + "/dns-query", "/dns-query"},
		{"custom", "https://" + testResolverV4 + "/custom-doh/endpoint", "/custom-doh/endpoint"},
		{"escaped", "https://" + testResolverV4 + "/custom%20path", "/custom%20path"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := log.count()
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			_, target := startTestForwarder(t, tc.url, rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x2222, "example.test.")
			got := mustUDPExchange(t, target, query)
			if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
				t.Fatalf("response RCODE = %d, want 0", rcode)
			}
			reqs := log.list()
			if len(reqs) != before+1 {
				t.Fatalf("upstream requests = %d, want %d", len(reqs), before+1)
			}
			if reqs[len(reqs)-1].Path != tc.path {
				t.Fatalf("path = %q, want %q", reqs[len(reqs)-1].Path, tc.path)
			}
		})
	}

	t.Run("invalid-rejected-without-dial-or-leak", func(t *testing.T) {
		canary := "https://user:secret@" + testResolverV4 + "/dns-query?token=canary-query"
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, err := New(canary, rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		if err == nil || f != nil {
			t.Fatalf("New accepted invalid resolver URL")
		}
		if !strings.Contains(err.Error(), contract.ErrDNSResolverInvalid.Error()) {
			t.Fatalf("error = %q, want fixed resolver error", err)
		}
		for _, leak := range []string{"203.0.113.10", "secret", "canary-query", "dns-query"} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("error leaked %q: %q", leak, err)
			}
		}
		if rec.Count() != 0 {
			t.Fatalf("dial count = %d, want 0", rec.Count())
		}
	})

	t.Run("hostname-accepted-and-invalid-rejected", func(t *testing.T) {
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, err := New("https://dns.example/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		if err != nil || f == nil {
			t.Fatalf("New valid hostname URL error = %v, want accepted", err)
		}
		_ = f.Close()
		if rec.Count() != 0 {
			t.Fatalf("dial count = %d, want 0 before Start", rec.Count())
		}
		if _, err := New("https://localhost/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout}); err != contract.ErrDNSResolverInvalid {
			t.Fatalf("New single-label hostname URL error = %v, want ErrDNSResolverInvalid", err)
		}
		if rec.Count() != 0 {
			t.Fatalf("dial count = %d, want 0 for rejected hostname", rec.Count())
		}
	})
}

func TestDuplicateQueriesHaveNoCache(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	var n atomic.Int64
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		call := n.Add(1)
		ip := [4]byte{192, 0, 2, byte(call)}
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, ip)}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})

	q1 := queryA(t, 1, "same.example.test.")
	q2 := queryA(t, 2, "same.example.test.")
	r1 := mustUDPExchange(t, target, q1)
	r2 := mustUDPExchange(t, target, q2)
	if log.count() != 2 {
		t.Fatalf("upstream requests = %d, want 2 (no cache)", log.count())
	}
	if rec.Count() != 2 {
		t.Fatalf("dial count = %d, want 2 fresh connections", rec.Count())
	}
	if got := firstAnswerA(t, r1); got != [4]byte{192, 0, 2, 1} {
		t.Fatalf("first answer = %v", got)
	}
	if got := firstAnswerA(t, r2); got != [4]byte{192, 0, 2, 2} {
		t.Fatalf("second answer = %v, want fresh second upstream answer", got)
	}
}

func TestNegativeResponsesPassThrough(t *testing.T) {
	cases := []struct {
		name   string
		rcode  dnsmessage.RCode
		wantRC int
	}{
		{"nxdomain", dnsmessage.RCodeNameError, 3},
		{"nodata", dnsmessage.RCodeSuccess, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			log := &requestLog{}
			var respMu sync.Mutex
			var fixtureResp []byte
			handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
				name := req.Questions[0].Name
				var auth []dnsmessage.Resource
				if tc.name == "nodata" || tc.name == "nxdomain" {
					auth = []dnsmessage.Resource{soaAnswer(name, "ns.example.test.", "hostmaster.example.test.")}
				}
				wire, err := responseFor(req, tc.rcode, nil, auth, nil)
				if err != nil {
					return nil, err
				}
				respMu.Lock()
				fixtureResp = append([]byte(nil), wire...)
				respMu.Unlock()
				return wire, nil
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			var failCount atomic.Int64
			_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
				QueryTimeout: MinQueryTimeout,
				OnFailure:    func(FailureReason) { failCount.Add(1) },
			})
			query := queryA(t, 0x3333, "missing.example.test.")
			got := mustUDPExchange(t, target, query)
			if _, _, _, rcode := responseHeader(t, got); rcode != tc.wantRC {
				t.Fatalf("rcode = %d, want %d", rcode, tc.wantRC)
			}
			respMu.Lock()
			want := append([]byte(nil), fixtureResp...)
			respMu.Unlock()
			binary.BigEndian.PutUint16(want[0:2], 0x3333)
			if !bytes.Equal(got, want) {
				t.Fatalf("negative response bytes changed in transit")
			}
			if failCount.Load() != 0 {
				t.Fatalf("failure callback calls = %d, want 0", failCount.Load())
			}
			if got := log.count(); got != 1 {
				t.Fatalf("upstream requests = %d, want 1", got)
			}
		})
	}
}

func TestResponseValidationFailures(t *testing.T) {
	cases := []struct {
		name string
		make func(req dnsmessage.Message) []byte
	}{
		{"id-mismatch", func(req dnsmessage.Message) []byte {
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
			binary.BigEndian.PutUint16(wire[0:2], 0xbeef)
			return wire
		}},
		{"question-name-mismatch", func(req dnsmessage.Message) []byte {
			resp := dnsmessage.Message{
				Header: dnsmessage.Header{ID: 0, Response: true, RecursionDesired: true, RecursionAvailable: true, RCode: dnsmessage.RCodeSuccess},
				Questions: []dnsmessage.Question{{
					Name:  dnsmessage.MustNewName("other.example.test."),
					Type:  dnsmessage.TypeA,
					Class: dnsmessage.ClassINET,
				}},
				Answers: []dnsmessage.Resource{aAnswer(dnsmessage.MustNewName("other.example.test."), [4]byte{192, 0, 2, 1})},
			}
			wire, _ := resp.Pack()
			return wire
		}},
		{"question-type-mismatch", func(req dnsmessage.Message) []byte {
			resp := dnsmessage.Message{
				Header: dnsmessage.Header{ID: 0, Response: true, RecursionDesired: true, RecursionAvailable: true, RCode: dnsmessage.RCodeSuccess},
				Questions: []dnsmessage.Question{{
					Name:  req.Questions[0].Name,
					Type:  dnsmessage.TypeAAAA,
					Class: req.Questions[0].Class,
				}},
			}
			wire, _ := resp.Pack()
			return wire
		}},
		{"missing-question", func(req dnsmessage.Message) []byte {
			resp := dnsmessage.Message{
				Header: dnsmessage.Header{ID: 0, Response: true, RecursionDesired: true, RecursionAvailable: true, RCode: dnsmessage.RCodeSuccess},
			}
			wire, _ := resp.Pack()
			return wire
		}},
		{"not-a-response", func(req dnsmessage.Message) []byte {
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess, nil, nil, nil)
			wire[2] &^= 0x80
			return wire
		}},
		{"truncated-wire", func(req dnsmessage.Message) []byte {
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
			return wire[:len(wire)-3]
		}},
		{"trailing-garbage", func(req dnsmessage.Message) []byte {
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess, nil, nil, nil)
			return append(wire, 0x00)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			log := &requestLog{}
			handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
				return tc.make(req), nil
			})
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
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
			query := queryA(t, 0x4444, "example.test.")
			got := mustUDPExchange(t, target, query)
			assertServFail(t, got, 0x4444)
			if got := log.count(); got != 1 {
				t.Fatalf("upstream requests = %d, want 1", got)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(reasons) == 0 || reasons[len(reasons)-1] != FailurePoolUnavailable {
				t.Fatalf("failure reasons = %v, want %s", reasons, FailurePoolUnavailable)
			}
			if f.LastFailure() != FailurePoolUnavailable {
				t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), FailurePoolUnavailable)
			}
		})
	}

	t.Run("oversized-upstream-body", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		handler := func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", dnsMediaType)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bytes.Repeat([]byte{'x'}, MaxResponseSize+1))
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x4545, "example.test.")
		got := mustUDPExchange(t, target, query)
		assertServFail(t, got, 0x4545)
		if f.LastFailure() != FailurePoolUnavailable {
			t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), FailurePoolUnavailable)
		}
	})

	t.Run("case-insensitive-question-match", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		var respMu sync.Mutex
		var fixtureResp []byte
		handler := func(w http.ResponseWriter, r *http.Request) {
			req, _, err := readDNSRequest(r)
			if err != nil {
				t.Errorf("bad request: %v", err)
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			resp := dnsmessage.Message{
				Header: dnsmessage.Header{ID: 0, Response: true, RecursionDesired: true, RecursionAvailable: true, RCode: dnsmessage.RCodeSuccess},
				Questions: []dnsmessage.Question{{
					Name:  dnsmessage.MustNewName("EXAMPLE.TEST."),
					Type:  req.Questions[0].Type,
					Class: req.Questions[0].Class,
				}},
				Answers: []dnsmessage.Resource{aAnswer(dnsmessage.MustNewName("EXAMPLE.TEST."), [4]byte{192, 0, 2, 7})},
			}
			wire, err := resp.Pack()
			if err != nil {
				t.Errorf("pack: %v", err)
				http.Error(w, "bad", http.StatusInternalServerError)
				return
			}
			respMu.Lock()
			fixtureResp = append([]byte(nil), wire...)
			respMu.Unlock()
			writeDNSFixtureResponse(w, wire)
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		query := queryA(t, 0x4646, "example.test.")
		got := mustUDPExchange(t, target, query)
		if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
			t.Fatalf("RCODE = %d, want 0 for case-insensitive matching question", rcode)
		}
		respMu.Lock()
		want := append([]byte(nil), fixtureResp...)
		respMu.Unlock()
		binary.BigEndian.PutUint16(want[0:2], 0x4646)
		if !bytes.Equal(got, want) {
			t.Fatalf("response bytes changed")
		}
	})
}

func TestHTTPFailureClassification(t *testing.T) {
	cases := []struct {
		name   string
		status int
		ct     string
		body   []byte
		want   FailureReason
	}{
		{"redirect-302-missing-location", http.StatusFound, dnsMediaType, nil, FailureRedirectInvalid},
		{"redirect-301-missing-location", http.StatusMovedPermanently, dnsMediaType, nil, FailureRedirectInvalid},
		{"redirect-303-missing-location", http.StatusSeeOther, dnsMediaType, nil, FailureRedirectInvalid},
		{"redirect-307-missing-location", http.StatusTemporaryRedirect, dnsMediaType, nil, FailureRedirectInvalid},
		{"redirect-308-missing-location", http.StatusPermanentRedirect, dnsMediaType, nil, FailureRedirectInvalid},
		{"status-300-not-followed", http.StatusMultipleChoices, dnsMediaType, nil, FailurePoolUnavailable},
		{"status-304-not-followed", http.StatusNotModified, dnsMediaType, nil, FailurePoolUnavailable},
		{"status-204", http.StatusNoContent, dnsMediaType, nil, FailurePoolUnavailable},
		{"status-500", http.StatusInternalServerError, dnsMediaType, nil, FailurePoolUnavailable},
		{"status-503", http.StatusServiceUnavailable, dnsMediaType, nil, FailurePoolUnavailable},
		{"bad-media-json", http.StatusOK, "application/json", nil, FailurePoolUnavailable},
		{"bad-media-empty", http.StatusOK, "", nil, FailurePoolUnavailable},
		{"bad-media-text", http.StatusOK, "text/plain", nil, FailurePoolUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cert := testLeafCert(t, certIPs(testResolverV4), nil)
			var hits atomic.Int64
			handler := func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				req, _, err := readDNSRequest(r)
				if err != nil {
					t.Errorf("bad request: %v", err)
					http.Error(w, "bad", http.StatusBadRequest)
					return
				}
				wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
					[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
				if tc.body != nil {
					wire = tc.body
				}
				if tc.ct != "" {
					w.Header().Set("Content-Type", tc.ct)
				}
				w.WriteHeader(tc.status)
				if tc.status == http.StatusOK || isFollowableRedirect(tc.status) {
					_, _ = w.Write(wire)
				}
			}
			fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
			rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
			f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
			query := queryA(t, 0x5555, "example.test.")
			got := mustUDPExchange(t, target, query)
			assertServFail(t, got, 0x5555)
			if hits.Load() != 1 {
				t.Fatalf("upstream HTTP hits = %d, want 1 (no followable redirect)", hits.Load())
			}
			if rec.Count() != 1 {
				t.Fatalf("dial count = %d, want 1", rec.Count())
			}
			if f.LastFailure() != tc.want {
				t.Fatalf("LastFailure = %q, want %q", f.LastFailure(), tc.want)
			}
		})
	}
}

func TestTimeoutIsBoundedSingleAttempt(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	entered := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	var hits atomic.Int64
	handler := func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		select {
		case canceled <- struct{}{}:
		default:
		}
	}
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	var reasons []FailureReason
	var mu sync.Mutex
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout: MinQueryTimeout,
		OnFailure: func(reason FailureReason) {
			mu.Lock()
			reasons = append(reasons, reason)
			mu.Unlock()
		},
	})
	query := queryA(t, 0x6666, "slow.example.test.")
	start := time.Now()
	got, err := exchangeUDP(target, query, 6*time.Second)
	if err != nil {
		t.Fatalf("UDP exchange after timeout: %v", err)
	}
	elapsed := time.Since(start)
	assertServFail(t, got, 0x6666)
	if elapsed < MinQueryTimeout/2 || elapsed > 5*time.Second {
		t.Fatalf("timeout elapsed = %v, want bounded around %v", elapsed, MinQueryTimeout)
	}
	select {
	case <-entered:
	default:
		t.Fatalf("fixture handler never saw the request")
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatalf("upstream request context was not canceled on timeout")
	}
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1 single attempt", hits.Load())
	}
	if rec.Count() != 1 {
		t.Fatalf("dial count = %d, want 1 single connection attempt", rec.Count())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reasons) == 0 || reasons[len(reasons)-1] != FailurePoolUnavailable {
		t.Fatalf("reasons = %v, want %q", reasons, FailurePoolUnavailable)
	}
}

func TestCapsQueueAndRateLimits(t *testing.T) {
	t.Run("concurrency-and-queue", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 4)
		release := make(chan struct{}, 4)
		var cur, maxCur, hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			req, _, err := readDNSRequest(r)
			if err != nil {
				t.Errorf("bad request: %v", err)
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			hits.Add(1)
			c := cur.Add(1)
			for {
				m := maxCur.Load()
				if c <= m || maxCur.CompareAndSwap(m, c) {
					break
				}
			}
			entered <- struct{}{}
			<-release
			cur.Add(-1)
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
			writeDNSFixtureResponse(w, wire)
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
			QueryTimeout:  MinQueryTimeout,
			MaxConcurrent: 1,
			MaxQueue:      1,
			RatePerSecond: 1000,
			RateBurst:     1000,
		})
		client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		send := func(id uint16) {
			if _, err := client.WriteToUDPAddrPort(queryA(t, id, "cap.example.test."), target); err != nil {
				t.Fatalf("write query %d: %v", id, err)
			}
		}
		send(1)
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("first query did not reach upstream")
		}
		send(2) // queued
		send(3) // queue full -> immediate SERVFAIL
		_ = client.SetDeadline(time.Now().Add(500 * time.Millisecond))
		buf := make([]byte, 4096)
		n, _, err := client.ReadFromUDPAddrPort(buf)
		if err != nil {
			t.Fatalf("expected immediate SERVFAIL for queue-full query: %v", err)
		}
		quick := append([]byte(nil), buf[:n]...)
		id, _, _, rcode := responseHeader(t, quick)
		if id != 3 || rcode != rcodeServFail {
			t.Fatalf("queue-full response id=%d rcode=%d, want id=3 SERVFAIL", id, rcode)
		}
		if hits.Load() != 1 {
			t.Fatalf("upstream hits while blocked = %d, want 1", hits.Load())
		}
		release <- struct{}{}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("queued second query did not reach upstream")
		}
		release <- struct{}{}
		_ = client.SetDeadline(time.Now().Add(2 * time.Second))
		seen := map[uint16]int{}
		for i := 0; i < 2; i++ {
			n, _, err := client.ReadFromUDPAddrPort(buf)
			if err != nil {
				t.Fatalf("read response %d: %v", i, err)
			}
			resp := append([]byte(nil), buf[:n]...)
			id, _, _, rcode := responseHeader(t, resp)
			seen[id] = rcode
		}
		if seen[1] != 0 || seen[2] != 0 {
			t.Fatalf("completed rcode map = %v, want 1,2 NOERROR", seen)
		}
		if hits.Load() != 2 {
			t.Fatalf("total upstream hits = %d, want 2", hits.Load())
		}
		if maxCur.Load() > 1 {
			t.Fatalf("max upstream concurrency = %d, want <= 1", maxCur.Load())
		}
	})

	t.Run("rate-limit", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		var hits atomic.Int64
		handler := standardDoHHandler(t, nil, func(req dnsmessage.Message, body []byte) ([]byte, error) {
			hits.Add(1)
			return responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
		})
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
			QueryTimeout:  MinQueryTimeout,
			MaxConcurrent: 4,
			MaxQueue:      4,
			RatePerSecond: 1,
			RateBurst:     1,
		})
		client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		_ = client.SetDeadline(time.Now().Add(2 * time.Second))
		for i := uint16(1); i <= 3; i++ {
			if _, err := client.WriteToUDPAddrPort(queryA(t, i, "rate.example.test."), target); err != nil {
				t.Fatal(err)
			}
		}
		seen := map[uint16]int{}
		buf := make([]byte, 4096)
		for i := 0; i < 3; i++ {
			n, _, err := client.ReadFromUDPAddrPort(buf)
			if err != nil {
				t.Fatalf("read rate response %d: %v", i, err)
			}
			resp := append([]byte(nil), buf[:n]...)
			id, _, _, rcode := responseHeader(t, resp)
			seen[id] = rcode
		}
		if seen[1] != 0 {
			t.Fatalf("first response rcode = %d, want 0", seen[1])
		}
		if seen[2] != rcodeServFail || seen[3] != rcodeServFail {
			t.Fatalf("rate-limited responses = %v, want SERVFAIL for 2 and 3", seen)
		}
		if hits.Load() != 1 {
			t.Fatalf("upstream hits = %d, want 1 under rate cap", hits.Load())
		}
	})
}

func TestShutdownAndInvalidateCancelUpstream(t *testing.T) {
	t.Run("invalidate-cancels-inflight-and-next-query-fresh", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		var hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			req, _, err := readDNSRequest(r)
			if err != nil {
				t.Errorf("bad request: %v", err)
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			n := hits.Add(1)
			if n == 1 {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case canceled <- struct{}{}:
				default:
				}
				return
			}
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 2})}, nil, nil)
			writeDNSFixtureResponse(w, wire)
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		firstDone := make(chan []byte, 1)
		go func() {
			resp, err := exchangeUDP(target, queryA(t, 0x7777, "inflight.example.test."), 3*time.Second)
			if err == nil {
				firstDone <- resp
			}
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("in-flight query did not reach upstream")
		}
		f.Invalidate()
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("invalidate did not cancel upstream request")
		}
		select {
		case resp := <-firstDone:
			assertServFail(t, resp, 0x7777)
		case <-time.After(2 * time.Second):
			t.Fatalf("in-flight query did not receive SERVFAIL after Invalidate")
		}
		got := mustUDPExchange(t, target, queryA(t, 0x7778, "fresh.example.test."))
		if _, _, _, rcode := responseHeader(t, got); rcode != 0 {
			t.Fatalf("post-invalidate RCODE = %d, want 0", rcode)
		}
		if got := firstAnswerA(t, got); got != [4]byte{192, 0, 2, 2} {
			t.Fatalf("post-invalidate answer = %v", got)
		}
		if rec.Count() != 2 {
			t.Fatalf("dial count = %d, want 2 (fresh connection after invalidate)", rec.Count())
		}
		if hits.Load() != 2 {
			t.Fatalf("upstream hits = %d, want 2", hits.Load())
		}
	})

	t.Run("close-cancels-inflight-and-waits", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		handler := func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		go func() {
			_, _ = exchangeUDP(target, queryA(t, 0x8888, "shutdown.example.test."), 2*time.Second)
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("query did not reach upstream before Close")
		}
		closed := make(chan struct{})
		go func() {
			_ = f.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not return promptly")
		}
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not cancel upstream request")
		}
		if err := f.Close(); err != nil {
			t.Fatalf("second Close = %v, want nil", err)
		}
		if rec.Count() != 1 {
			t.Fatalf("dial count = %d, want 1", rec.Count())
		}
	})

	t.Run("invalidate-cancels-queued-udp-query", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		var hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			req, _, err := readDNSRequest(r)
			if err != nil {
				t.Errorf("bad request: %v", err)
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			if hits.Add(1) == 1 {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case canceled <- struct{}{}:
				default:
				}
				return
			}
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 3})}, nil, nil)
			writeDNSFixtureResponse(w, wire)
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
			QueryTimeout:  MinQueryTimeout,
			MaxConcurrent: 1,
			MaxQueue:      1,
			RatePerSecond: 1000,
			RateBurst:     1000,
		})
		client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if _, err := client.WriteToUDPAddrPort(queryA(t, 0x7301, "queued-owner.example.test."), target); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("first query did not reach upstream")
		}
		if _, err := client.WriteToUDPAddrPort(queryA(t, 0x7302, "queued-waiting.example.test."), target); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for len(f.udpQueue) != 1 {
			if time.Now().After(deadline) {
				t.Fatalf("second query was not queued")
			}
			time.Sleep(5 * time.Millisecond)
		}
		f.Invalidate()
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Invalidate did not cancel in-flight query")
		}
		_ = client.SetDeadline(time.Now().Add(2 * time.Second))
		seen := map[uint16]int{}
		buf := make([]byte, 4096)
		for i := 0; i < 2; i++ {
			n, _, err := client.ReadFromUDPAddrPort(buf)
			if err != nil {
				t.Fatalf("read response %d after Invalidate: %v", i, err)
			}
			resp := append([]byte(nil), buf[:n]...)
			id, _, _, rcode := responseHeader(t, resp)
			seen[id] = rcode
		}
		if seen[0x7301] != rcodeServFail || seen[0x7302] != rcodeServFail {
			t.Fatalf("post-Invalidate rcodes = %v, want SERVFAIL for both in-flight and queued queries", seen)
		}
		if hits.Load() != 1 || rec.Count() != 1 {
			t.Fatalf("upstream hits=%d dials=%d, want 1/1", hits.Load(), rec.Count())
		}
		fresh := mustUDPExchange(t, target, queryA(t, 0x7303, "after-queued-invalidate.example.test."))
		if _, _, _, rcode := responseHeader(t, fresh); rcode != 0 {
			t.Fatalf("fresh post-Invalidate RCODE = %d, want 0", rcode)
		}
		if hits.Load() != 2 || rec.Count() != 2 {
			t.Fatalf("post-Invalidate upstream hits=%d dials=%d, want 2/2", hits.Load(), rec.Count())
		}
	})

	t.Run("invalidate-cancels-tcp-inflight", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		var hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			req, _, err := readDNSRequest(r)
			if err != nil {
				t.Errorf("bad request: %v", err)
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			if hits.Add(1) == 1 {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case canceled <- struct{}{}:
				default:
				}
				return
			}
			wire, _ := responseFor(req, dnsmessage.RCodeSuccess,
				[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 4})}, nil, nil)
			writeDNSFixtureResponse(w, wire)
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		if err := writeTCPMessage(conn, queryA(t, 0x7401, "tcp-inflight.example.test.")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("TCP query did not reach upstream")
		}
		f.Invalidate()
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Invalidate did not cancel TCP in-flight query")
		}
		resp, err := readTCPMessage(conn, 2*time.Second)
		if err != nil {
			t.Fatalf("read TCP response after Invalidate: %v", err)
		}
		assertServFail(t, resp, 0x7401)
		if err := writeTCPMessage(conn, queryA(t, 0x7402, "tcp-after-invalidate.example.test.")); err != nil {
			t.Fatal(err)
		}
		resp, err = readTCPMessage(conn, 2*time.Second)
		if err != nil {
			t.Fatalf("read fresh TCP response after Invalidate: %v", err)
		}
		if id, _, _, rcode := responseHeader(t, resp); id != 0x7402 || rcode != 0 {
			t.Fatalf("fresh TCP response id=%d rcode=%d", id, rcode)
		}
		if hits.Load() != 2 || rec.Count() != 2 {
			t.Fatalf("TCP upstream hits=%d dials=%d, want 2/2", hits.Load(), rec.Count())
		}
	})

	t.Run("close-cancels-queued-udp-query", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		var hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			hits.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
			QueryTimeout:  MinQueryTimeout,
			MaxConcurrent: 1,
			MaxQueue:      1,
			RatePerSecond: 1000,
			RateBurst:     1000,
		})
		client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		if _, err := client.WriteToUDPAddrPort(queryA(t, 0x7501, "close-owner.example.test."), target); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("query did not reach upstream before Close")
		}
		if _, err := client.WriteToUDPAddrPort(queryA(t, 0x7502, "close-queued.example.test."), target); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for len(f.udpQueue) != 1 {
			if time.Now().After(deadline) {
				t.Fatalf("second query was not queued before Close")
			}
			time.Sleep(5 * time.Millisecond)
		}
		closed := make(chan struct{})
		go func() {
			_ = f.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not cancel queued query promptly")
		}
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not cancel in-flight query")
		}
		if hits.Load() != 1 || rec.Count() != 1 {
			t.Fatalf("upstream hits=%d dials=%d, want 1/1 (queued query canceled)", hits.Load(), rec.Count())
		}
	})

	t.Run("close-cancels-tcp-inflight", func(t *testing.T) {
		cert := testLeafCert(t, certIPs(testResolverV4), nil)
		entered := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		var hits atomic.Int64
		handler := func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			hits.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-r.Context().Done()
			select {
			case canceled <- struct{}{}:
			default:
			}
		}
		fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
		rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
		f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		if err := writeTCPMessage(conn, queryA(t, 0x7601, "tcp-close-inflight.example.test.")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("TCP query did not reach upstream before Close")
		}
		closed := make(chan struct{})
		go func() {
			_ = f.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not cancel TCP in-flight query promptly")
		}
		select {
		case <-canceled:
		case <-time.After(2 * time.Second):
			t.Fatalf("Close did not cancel TCP upstream request")
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 64)
		for {
			if _, err := conn.Read(buf); err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() {
					t.Fatalf("TCP client connection stayed open after Close")
				}
				break
			}
		}
		if hits.Load() != 1 || rec.Count() != 1 {
			t.Fatalf("TCP upstream hits=%d dials=%d, want 1/1", hits.Load(), rec.Count())
		}
	})

	t.Run("close-and-start-errors-are-fixed", func(t *testing.T) {
		rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, context.Canceled
		}}
		f, err := New("https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if _, err := f.Start(context.Background()); err != ErrAlreadyStarted {
			t.Fatalf("second Start error = %v, want ErrAlreadyStarted", err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Start(context.Background()); err != ErrClosed {
			t.Fatalf("Start after Close error = %v, want ErrClosed", err)
		}
		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		rec2 := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, context.Canceled
		}}
		f2, err := New("https://"+testResolverV4+"/dns-query", rec2.Dial, Options{QueryTimeout: MinQueryTimeout})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f2.Start(canceledCtx); err != ErrStartCanceled {
			t.Fatalf("Start canceled context error = %v, want ErrStartCanceled", err)
		}
		_ = f2.Close()
	})
}

func TestUnavailableForwarderFailsClosed(t *testing.T) {
	var failureCalls atomic.Int64
	f, err := NewUnavailable(Options{
		QueryTimeout: MinQueryTimeout,
		OnFailure:    func(FailureReason) { failureCalls.Add(1) },
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !target.Addr().IsLoopback() {
		t.Fatalf("target %v is not loopback", target)
	}
	query := queryA(t, 0x7070, "unavailable.example.test.")
	got := mustUDPExchange(t, target, query)
	assertServFail(t, got, 0x7070)
	msg := parseDNSMessage(t, got)
	if len(msg.Questions) != 1 || msg.Questions[0].Name.String() != "unavailable.example.test." {
		t.Fatalf("SERVFAIL question = %+v", msg.Questions)
	}
	tcpResp := mustTCPRoundTrip(t, target, query)
	assertServFail(t, tcpResp, 0x7070)
	malformed := make([]byte, 12)
	copy(malformed, []byte{0, 8, 1, 0, 0, 1})
	formerr := mustUDPExchange(t, target, malformed)
	if _, qr, _, rcode := responseHeader(t, formerr); !qr || rcode != rcodeFormErr {
		t.Fatalf("unavailable FORMERR header qr=%v rcode=%d", qr, rcode)
	}
	if failureCalls.Load() != 0 {
		t.Fatalf("unavailable forwarder invoked OnFailure %d times", failureCalls.Load())
	}
	if f.LastFailure() != "" {
		t.Fatalf("LastFailure = %q, want empty", f.LastFailure())
	}
}

func TestOptionsAndDialValidation(t *testing.T) {
	rec := &dialRecorder{fn: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return nil, context.Canceled
	}}
	if _, err := New("https://"+testResolverV4+"/dns-query", nil, Options{}); err != ErrDialRequired {
		t.Fatalf("nil dial error = %v, want ErrDialRequired", err)
	}
	for _, opts := range []Options{
		{QueryTimeout: MinQueryTimeout - time.Millisecond},
		{QueryTimeout: MaxQueryTimeout + time.Millisecond},
		{TCPIdleTimeout: -time.Second},
		{MaxConcurrent: -1},
		{MaxQueue: -1},
		{RatePerSecond: -1},
		{RateBurst: -1},
		{MaxTCPConnections: -1},
	} {
		if _, err := New("https://"+testResolverV4+"/dns-query", rec.Dial, opts); err != ErrInvalidOptions {
			t.Fatalf("options %+v error = %v, want ErrInvalidOptions", opts, err)
		}
	}
	if _, err := New("https://"+testResolverV5Bad()+"/dns-query", rec.Dial, Options{}); err == nil {
		t.Fatalf("invalid resolver accepted")
	}
}

func testResolverV5Bad() string {
	// Not a valid IP literal; helper keeps the test name readable.
	return "2001:db8::zz"
}

func TestNonLoopbackSourceRejectedByHelper(t *testing.T) {
	if !isLoopbackAddr(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("127.0.0.1 not loopback")
	}
	if !isLoopbackAddr(netip.MustParseAddr("::1")) {
		t.Fatal("::1 not loopback")
	}
	if !isLoopbackAddr(netip.MustParseAddr("::ffff:127.0.0.1")) {
		t.Fatal("IPv4-mapped loopback not loopback")
	}
	if isLoopbackAddr(netip.MustParseAddr("203.0.113.10")) {
		t.Fatal("documentation address treated as loopback")
	}
	if isLoopbackAddr(netip.MustParseAddr("2001:db8::1")) {
		t.Fatal("IPv6 documentation address treated as loopback")
	}
	if !isLoopbackNetAddr(&net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}) {
		t.Fatal("TCP loopback addr rejected")
	}
	if isLoopbackNetAddr(&net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 1}) {
		t.Fatal("non-loopback TCP addr accepted")
	}
}
