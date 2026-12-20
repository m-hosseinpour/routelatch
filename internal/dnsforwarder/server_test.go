package dnsforwarder

import (
	"bytes"
	"encoding/binary"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestMalformedShortAndOversizedQueryRules(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	var failCalls atomic.Int64
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout: MinQueryTimeout,
		OnFailure:    func(FailureReason) { failCalls.Add(1) },
	})

	expectFormErr := func(t *testing.T, resp []byte, wantID uint16) {
		t.Helper()
		if len(resp) != 12 {
			t.Fatalf("FORMERR length = %d, want 12", len(resp))
		}
		id, qr, _, rcode := responseHeader(t, resp)
		if id != wantID || !qr || rcode != rcodeFormErr {
			t.Fatalf("FORMERR header id=%d qr=%v rcode=%d, want id=%d qr=true rcode=1", id, qr, rcode, wantID)
		}
		if qd := binary.BigEndian.Uint16(resp[4:6]); qd != 0 {
			t.Fatalf("FORMERR QDCOUNT = %d, want 0", qd)
		}
	}

	t.Run("udp-short-dropped", func(t *testing.T) {
		for _, n := range []int{0, 1, 3, 11} {
			if n == 0 {
				continue // zero-byte UDP datagram is still dropped by the server
			}
			expectNoUDPResponse(t, target, make([]byte, n), 80*time.Millisecond)
		}
	})
	t.Run("udp-response-bit-dropped", func(t *testing.T) {
		msg := queryA(t, 0x1111, "response.example.test.")
		msg[2] |= 0x80
		expectNoUDPResponse(t, target, msg, 100*time.Millisecond)
	})
	t.Run("udp-header-without-question-formerr", func(t *testing.T) {
		msg := []byte{0x00, 0x09, 0x01, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
		resp := mustUDPExchange(t, target, msg)
		expectFormErr(t, resp, 9)
	})
	t.Run("udp-trailing-bytes-formerr", func(t *testing.T) {
		msg := append(queryA(t, 0x0010, "trail.example.test."), 0x00)
		expectFormErr(t, mustUDPExchange(t, target, msg), 0x0010)
	})
	t.Run("udp-two-questions-formerr", func(t *testing.T) {
		msg := dnsmessage.Message{
			Header: dnsmessage.Header{ID: 0x0011, RecursionDesired: true},
			Questions: []dnsmessage.Question{
				{Name: dnsmessage.MustNewName("a.example.test."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
				{Name: dnsmessage.MustNewName("b.example.test."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET},
			},
		}
		expectFormErr(t, mustUDPExchange(t, target, mustPackMessage(t, msg)), 0x0011)
	})
	t.Run("udp-bad-opcode-formerr", func(t *testing.T) {
		msg := queryA(t, 0x0012, "opcode.example.test.")
		flags := binary.BigEndian.Uint16(msg[2:4])
		flags = (flags &^ 0x7800) | (2 << 11)
		binary.BigEndian.PutUint16(msg[2:4], flags)
		expectFormErr(t, mustUDPExchange(t, target, msg), 0x0012)
	})
	t.Run("udp-bad-name-formerr", func(t *testing.T) {
		msg := append([]byte{0x00, 0x13, 0x01, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}, 5, 'a', 'b')
		expectFormErr(t, mustUDPExchange(t, target, msg), 0x0013)
	})
	t.Run("udp-pointer-loop-formerr", func(t *testing.T) {
		msg := []byte{0x00, 0x14, 0x01, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0, 0xc0, 0x0c, 0, 1, 0, 1}
		expectFormErr(t, mustUDPExchange(t, target, msg), 0x0014)
	})
	t.Run("udp-two-opt-formerr", func(t *testing.T) {
		msg := dnsmessage.Message{
			Header: dnsmessage.Header{ID: 0x0015, RecursionDesired: true},
			Questions: []dnsmessage.Question{{
				Name: dnsmessage.MustNewName("opt.example.test."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET,
			}},
			Additionals: []dnsmessage.Resource{
				{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("."), Type: dnsmessage.TypeOPT, Class: 1232}, Body: &dnsmessage.OPTResource{}},
				{Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName("."), Type: dnsmessage.TypeOPT, Class: 1232}, Body: &dnsmessage.OPTResource{}},
			},
		}
		expectFormErr(t, mustUDPExchange(t, target, mustPackMessage(t, msg)), 0x0015)
	})
	t.Run("udp-oversized-dropped", func(t *testing.T) {
		msg := make([]byte, MaxQuerySize+1)
		copy(msg, queryA(t, 0x0016, "large.example.test."))
		expectNoUDPResponse(t, target, msg, 100*time.Millisecond)
	})
	if log.count() != 0 || rec.Count() != 0 || failCalls.Load() != 0 {
		t.Fatalf("malformed queries reached upstream: log=%d dial=%d fail=%d", log.count(), rec.Count(), failCalls.Load())
	}

	t.Run("tcp-short-frame-closes", func(t *testing.T) {
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		_, _ = conn.Write([]byte{0, 5, 1, 2, 3, 4, 5})
		buf := make([]byte, 64)
		if _, err := conn.Read(buf); err == nil {
			t.Fatalf("TCP short frame got a response, want closed connection")
		}
	})
	t.Run("tcp-oversized-frame-closes", func(t *testing.T) {
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(time.Second))
		var hdr [2]byte
		binary.BigEndian.PutUint16(hdr[:], uint16(MaxQuerySize+1))
		_, _ = conn.Write(hdr[:])
		buf := make([]byte, 64)
		if _, err := conn.Read(buf); err == nil {
			t.Fatalf("TCP oversized frame got a response, want closed connection")
		}
	})
	t.Run("tcp-malformed-then-valid-serialized", func(t *testing.T) {
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		bad := []byte{0x00, 0x07, 0x01, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
		if err := writeTCPMessage(conn, bad); err != nil {
			t.Fatal(err)
		}
		resp, err := readTCPMessage(conn, time.Second)
		if err != nil {
			t.Fatalf("read FORMERR frame: %v", err)
		}
		expectFormErr(t, resp, 7)
		query := queryA(t, 0x0017, "valid-after-formerr.example.test.")
		if err := writeTCPMessage(conn, query); err != nil {
			t.Fatal(err)
		}
		resp, err = readTCPMessage(conn, time.Second)
		if err != nil {
			t.Fatalf("read valid TCP response: %v", err)
		}
		id, _, _, rcode := responseHeader(t, resp)
		if id != 0x0017 || rcode != 0 {
			t.Fatalf("valid TCP response id=%d rcode=%d", id, rcode)
		}
		if log.count() != 1 {
			t.Fatalf("upstream hits = %d, want 1", log.count())
		}
	})
}

func TestEDNSResponseCapsTruncationAndTCPRetry(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		name := req.Questions[0].Name.String()
		size := 400
		switch {
		case strings.HasPrefix(name, "big."):
			size = 1500
		case strings.HasPrefix(name, "mid."):
			size = 700
		}
		return buildSizedResponse(req, size)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})

	cases := []struct {
		name       string
		qname      string
		edns       uint16
		wantTC     bool
		minRespLen int
	}{
		{"edns-4096-big-truncated-at-1232", "big.example.test.", 4096, true, 0},
		{"edns-800-mid-fits", "mid.example.test.", 800, false, 700},
		{"edns-600-mid-truncated", "mid.example.test.", 600, true, 0},
		{"no-edns-mid-truncated-at-512", "mid.example.test.", 0, true, 0},
		{"edns-4096-small-fits", "small.example.test.", 4096, false, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			query := buildQuery(t, 0x4040, tc.qname, dnsmessage.TypeTXT, tc.edns, nil)
			before := log.count()
			resp := mustUDPExchange(t, target, query)
			if log.count() != before+1 {
				t.Fatalf("upstream requests = %d, want %d", log.count(), before+1)
			}
			req := log.list()[len(log.list())-1]
			if !bytes.Equal(req.Body, rewriteIDZero(query)) {
				t.Fatalf("upstream query wire changed")
			}
			id, qr, truncated, rcode := responseHeader(t, resp)
			if id != 0x4040 || !qr || rcode != 0 {
				t.Fatalf("response id=%d qr=%v rcode=%d", id, qr, rcode)
			}
			if truncated != tc.wantTC {
				t.Fatalf("TC = %v, want %v (len=%d)", truncated, tc.wantTC, len(resp))
			}
			msg := parseDNSMessage(t, resp)
			if len(msg.Questions) != 1 || msg.Questions[0].Name.String() != tc.qname {
				t.Fatalf("response question = %+v", msg.Questions)
			}
			if tc.wantTC {
				if len(msg.Answers) != 0 || len(msg.Authorities) != 0 || len(msg.Additionals) != 0 {
					t.Fatalf("truncated minimal response carried extra sections: %+v", msg)
				}
			} else {
				if len(resp) < tc.minRespLen {
					t.Fatalf("full response length = %d, want >= %d", len(resp), tc.minRespLen)
				}
				if len(msg.Answers) == 0 {
					t.Fatalf("full response has no answers")
				}
			}
			if tc.edns != 0 {
				max := int(tc.edns)
				if max > MaxUDPPayload {
					max = MaxUDPPayload
				}
				if len(resp) > max && !tc.wantTC {
					t.Fatalf("response length %d exceeds client cap %d", len(resp), max)
				}
			} else if len(resp) > defaultUDPPayload && !tc.wantTC {
				t.Fatalf("response length %d exceeds classic 512 cap", len(resp))
			}
		})
	}

	t.Run("tcp-retry-gets-full-answer", func(t *testing.T) {
		query := buildQuery(t, 0x4141, "big.example.test.", dnsmessage.TypeTXT, 4096, nil)
		before := log.count()
		resp := mustTCPRoundTrip(t, target, query)
		if log.count() != before+1 {
			t.Fatalf("upstream requests = %d, want %d", log.count(), before+1)
		}
		id, qr, tc, rcode := responseHeader(t, resp)
		if id != 0x4141 || !qr || tc || rcode != 0 {
			t.Fatalf("TCP response id=%d qr=%v tc=%v rcode=%d", id, qr, tc, rcode)
		}
		if len(resp) < 1500 {
			t.Fatalf("TCP full response length = %d, want >= 1500", len(resp))
		}
		msg := parseDNSMessage(t, resp)
		if len(msg.Answers) == 0 {
			t.Fatalf("TCP full response has no answers")
		}
	})
}

func TestEDNSClientPayloadFloorAndCap(t *testing.T) {
	queryWithEDNS := func(t *testing.T, id uint16, name string, payload uint16) []byte {
		t.Helper()
		msg := dnsmessage.Message{
			Header: dnsmessage.Header{
				ID:               id,
				OpCode:           dnsmessage.OpCode(0),
				RecursionDesired: true,
			},
			Questions: []dnsmessage.Question{{
				Name:  dnsmessage.MustNewName(name),
				Type:  dnsmessage.TypeTXT,
				Class: dnsmessage.ClassINET,
			}},
			Additionals: []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{
					Name:  dnsmessage.MustNewName("."),
					Type:  dnsmessage.TypeOPT,
					Class: dnsmessage.Class(payload),
				},
				Body: &dnsmessage.OPTResource{},
			}},
		}
		return mustPackMessage(t, msg)
	}

	payloadCases := []struct {
		advertised uint16
		want       int
	}{
		{0, 512},
		{1, 512},
		{511, 512},
		{512, 512},
		{513, 513},
		{1232, 1232},
		{1233, 1232},
		{4096, 1232},
	}
	for _, tc := range payloadCases {
		msg := queryWithEDNS(t, 0x6060, "floor.example.test.", tc.advertised)
		q, class := classifyQuery(msg)
		if class != queryValid {
			t.Fatalf("EDNS payload %d classified as %v, want valid", tc.advertised, class)
		}
		if q.udpPayload != tc.want {
			t.Fatalf("EDNS payload %d yields payload limit %d, want %d", tc.advertised, q.udpPayload, tc.want)
		}
	}

	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	handler := standardDoHHandler(t, nil, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return buildSizedResponse(req, 600)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})

	for _, tc := range payloadCases {
		t.Run("live-payload-"+strconv.Itoa(int(tc.advertised)), func(t *testing.T) {
			resp := mustUDPExchange(t, target, queryWithEDNS(t, 0x6061, "edge.example.test.", tc.advertised))
			_, qr, truncated, rcode := responseHeader(t, resp)
			if !qr || rcode != 0 {
				t.Fatalf("response qr=%v rcode=%d", qr, rcode)
			}
			wantTC := tc.want < 600
			if truncated != wantTC {
				t.Fatalf("EDNS payload %d TC=%v, want %v", tc.advertised, truncated, wantTC)
			}
		})
	}
}

func TestEDNSOptionsAndECSPreservedWithoutAddingECS(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	var respMu sync.Mutex
	var lastResp []byte
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		additionals := []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{
				Name:  dnsmessage.MustNewName("."),
				Type:  dnsmessage.TypeOPT,
				Class: 1232,
			},
			Body: &dnsmessage.OPTResource{Options: []dnsmessage.Option{
				{Code: 8, Data: []byte{0, 1, 0, 1, 192, 0, 2, 0}},
				{Code: 65001, Data: []byte{9, 8, 7}},
			}},
		}}
		wire, err := responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 1})}, nil, additionals)
		if err != nil {
			return nil, err
		}
		respMu.Lock()
		lastResp = append([]byte(nil), wire...)
		respMu.Unlock()
		return wire, nil
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})

	t.Run("client-ecs-and-options-forwarded-unchanged", func(t *testing.T) {
		query := buildQuery(t, 0x5050, "ecs.example.test.", dnsmessage.TypeA, 1232, []dnsmessage.Option{
			{Code: 8, Data: []byte{0, 1, 0, 1, 192, 0, 2, 0}},
			{Code: 65001, Data: []byte{1, 2, 3, 4}},
		})
		got := mustUDPExchange(t, target, query)
		reqs := log.list()
		if len(reqs) == 0 {
			t.Fatalf("no upstream request")
		}
		if !bytes.Equal(reqs[len(reqs)-1].Body, rewriteIDZero(query)) {
			t.Fatalf("client EDNS/ECS query wire was not preserved")
		}
		respMu.Lock()
		want := append([]byte(nil), lastResp...)
		respMu.Unlock()
		binary.BigEndian.PutUint16(want[0:2], 0x5050)
		if !bytes.Equal(got, want) {
			t.Fatalf("response EDNS options wire was not preserved")
		}
		msg := parseDNSMessage(t, got)
		if len(msg.Additionals) != 1 {
			t.Fatalf("response additionals = %d, want 1 OPT", len(msg.Additionals))
		}
		opt, ok := msg.Additionals[0].Body.(*dnsmessage.OPTResource)
		if !ok || len(opt.Options) != 2 {
			t.Fatalf("response OPT = %#v", msg.Additionals[0].Body)
		}
	})

	t.Run("no-ecs-added-when-client-has-no-edns", func(t *testing.T) {
		before := log.count()
		query := queryA(t, 0x5151, "plain.example.test.")
		got := mustUDPExchange(t, target, query)
		if id, _, _, rcode := responseHeader(t, got); id != 0x5151 || rcode != 0 {
			t.Fatalf("response id=%d rcode=%d", id, rcode)
		}
		reqs := log.list()
		if len(reqs) != before+1 {
			t.Fatalf("upstream requests = %d, want %d", len(reqs), before+1)
		}
		if !bytes.Equal(reqs[len(reqs)-1].Body, rewriteIDZero(query)) {
			t.Fatalf("forwarder added/changed wire options for a plain query")
		}
	})
}

func TestTCPFramingIdleAndSerializedWrites(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	handler := standardDoHHandler(t, nil, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 20})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout:   MinQueryTimeout,
		TCPIdleTimeout: 200 * time.Millisecond,
	})

	t.Run("pipelined-frames-serialized-in-order", func(t *testing.T) {
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		q1 := queryA(t, 0x0101, "one.example.test.")
		q2 := queryA(t, 0x0202, "two.example.test.")
		if err := writeTCPMessage(conn, q1); err != nil {
			t.Fatal(err)
		}
		if err := writeTCPMessage(conn, q2); err != nil {
			t.Fatal(err)
		}
		r1, err := readTCPMessage(conn, 2*time.Second)
		if err != nil {
			t.Fatalf("read first response: %v", err)
		}
		r2, err := readTCPMessage(conn, 2*time.Second)
		if err != nil {
			t.Fatalf("read second response: %v", err)
		}
		if id, _, _, rcode := responseHeader(t, r1); id != 0x0101 || rcode != 0 {
			t.Fatalf("first response id=%d rcode=%d", id, rcode)
		}
		if id, _, _, rcode := responseHeader(t, r2); id != 0x0202 || rcode != 0 {
			t.Fatalf("second response id=%d rcode=%d", id, rcode)
		}
	})

	t.Run("idle-timeout-closes", func(t *testing.T) {
		conn := dialTCPForwarder(t, target)
		defer conn.Close()
		start := time.Now()
		buf := make([]byte, 16)
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		_, err := conn.Read(buf)
		if err == nil {
			t.Fatalf("idle TCP connection stayed open")
		}
		if elapsed := time.Since(start); elapsed < 100*time.Millisecond || elapsed > 900*time.Millisecond {
			t.Fatalf("idle close elapsed = %v, want around 200ms", elapsed)
		}
	})
}

func TestFloodCapsAreBounded(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	var cur, maxCur, hits atomic.Int64
	handler := standardDoHHandler(t, nil, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		hits.Add(1)
		c := cur.Add(1)
		for {
			m := maxCur.Load()
			if c <= m || maxCur.CompareAndSwap(m, c) {
				break
			}
		}
		time.Sleep(3 * time.Millisecond)
		cur.Add(-1)
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 30})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	f, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout:  MinQueryTimeout,
		MaxConcurrent: 4,
		MaxQueue:      4,
		RatePerSecond: 1000,
		RateBurst:     1000,
	})

	const total = 80
	var wg sync.WaitGroup
	results := make(chan error, total)
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			query := queryA(t, uint16(i+1), "flood.example.test.")
			resp, err := exchangeUDP(target, query, 4*time.Second)
			if err != nil {
				results <- err
				return
			}
			_, qr, _, rcode := responseHeader(t, resp)
			if !qr || (rcode != 0 && rcode != rcodeServFail) {
				results <- io.ErrUnexpectedEOF
				return
			}
			results <- nil
		}(i)
	}
	wg.Wait()
	close(results)
	bad := 0
	for err := range results {
		if err != nil {
			bad++
		}
	}
	if bad != 0 {
		t.Fatalf("flood queries failed with %d transport/protocol errors", bad)
	}
	if maxCur.Load() > 4 {
		t.Fatalf("max upstream concurrency = %d, want <= 4", maxCur.Load())
	}
	if hits.Load() > total || hits.Load() == 0 {
		t.Fatalf("upstream hits = %d, want between 1 and %d", hits.Load(), total)
	}
	done := make(chan struct{})
	go func() {
		_ = f.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Close after flood did not return promptly")
	}
}
