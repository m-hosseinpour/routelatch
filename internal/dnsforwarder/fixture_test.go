package dnsforwarder

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	testResolverV4 = "203.0.113.10"
	testResolverV6 = "2001:db8::1"
)

type dohFixture struct {
	t      *testing.T
	srv    *http.Server
	ln     net.Listener
	addr   string
	sniMu  sync.Mutex
	snis   []string
	closed atomic.Bool
}

func startDoHFixture(t *testing.T, network, listenAddr string, cert tls.Certificate, enableHTTP2, recordSNI bool, handler http.HandlerFunc) *dohFixture {
	t.Helper()
	ln, err := net.Listen(network, listenAddr)
	if err != nil {
		t.Fatalf("listen %s %s: %v", network, listenAddr, err)
	}
	f := &dohFixture{t: t, ln: ln, addr: ln.Addr().String()}
	tlsCfg := &tls.Config{}
	if recordSNI {
		tlsCfg.GetCertificate = func(chi *tls.ClientHelloInfo) (*tls.Certificate, error) {
			f.sniMu.Lock()
			f.snis = append(f.snis, chi.ServerName)
			f.sniMu.Unlock()
			return &cert, nil
		}
	} else {
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	if enableHTTP2 {
		protocols.SetHTTP2(true)
	}
	srv := &http.Server{
		Handler:   handler,
		TLSConfig: tlsCfg,
		Protocols: protocols,
		ErrorLog:  log.New(io.Discard, "", 0),
	}
	f.srv = srv
	go func() {
		_ = srv.ServeTLS(ln, "", "")
	}()
	t.Cleanup(func() {
		f.closed.Store(true)
		_ = srv.Close()
		_ = ln.Close()
	})
	return f
}

func (f *dohFixture) SNIs() []string {
	f.sniMu.Lock()
	defer f.sniMu.Unlock()
	out := make([]string, len(f.snis))
	copy(out, f.snis)
	return out
}

func certIPs(ips ...string) []net.IP {
	out := make([]net.IP, 0, len(ips))
	for _, raw := range ips {
		a := netip.MustParseAddr(raw)
		out = append(out, net.IP(a.AsSlice()))
	}
	return out
}

func readDNSRequest(r *http.Request) (dnsmessage.Message, []byte, error) {
	if r.Method != http.MethodPost {
		return dnsmessage.Message{}, nil, fmt.Errorf("method = %q", r.Method)
	}
	if got := r.Header.Get("Content-Type"); got != dnsMediaType {
		return dnsmessage.Message{}, nil, fmt.Errorf("content-type = %q", got)
	}
	if got := r.Header.Get("Accept"); got != dnsMediaType {
		return dnsmessage.Message{}, nil, fmt.Errorf("accept = %q", got)
	}
	if r.Header.Get("Cookie") != "" || len(r.Cookies()) != 0 {
		return dnsmessage.Message{}, nil, fmt.Errorf("request carried a cookie")
	}
	if r.Header.Get("Authorization") != "" {
		return dnsmessage.Message{}, nil, fmt.Errorf("request carried authorization")
	}
	if r.URL.User != nil || r.URL.RawQuery != "" || r.URL.Fragment != "" || r.URL.ForceQuery {
		return dnsmessage.Message{}, nil, fmt.Errorf("request URL carried userinfo, query or fragment")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxResponseSize+1))
	if err != nil {
		return dnsmessage.Message{}, nil, err
	}
	var msg dnsmessage.Message
	if err := msg.Unpack(body); err != nil {
		return dnsmessage.Message{}, nil, fmt.Errorf("unpack request: %w", err)
	}
	if msg.ID != 0 {
		return dnsmessage.Message{}, nil, fmt.Errorf("upstream query ID = %d, want 0", msg.ID)
	}
	return msg, body, nil
}

func writeDNSFixtureResponse(w http.ResponseWriter, wire []byte) {
	w.Header().Set("Content-Type", dnsMediaType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(wire)
}

func packMessage(msg dnsmessage.Message) ([]byte, error) {
	return msg.Pack()
}

func mustPackMessage(t *testing.T, msg dnsmessage.Message) []byte {
	t.Helper()
	wire, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack DNS message: %v", err)
	}
	return wire
}

func buildQuery(t *testing.T, id uint16, name string, qtype dnsmessage.Type, ednsPayload uint16, opts []dnsmessage.Option) []byte {
	t.Helper()
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:               id,
			Response:         false,
			OpCode:           dnsmessage.OpCode(0),
			RecursionDesired: true,
		},
		Questions: []dnsmessage.Question{{
			Name:  dnsmessage.MustNewName(name),
			Type:  qtype,
			Class: dnsmessage.ClassINET,
		}},
	}
	if ednsPayload > 0 {
		msg.Additionals = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{
				Name:  dnsmessage.MustNewName("."),
				Type:  dnsmessage.TypeOPT,
				Class: dnsmessage.Class(ednsPayload),
			},
			Body: &dnsmessage.OPTResource{Options: opts},
		}}
	}
	return mustPackMessage(t, msg)
}

func queryA(t *testing.T, id uint16, name string) []byte {
	t.Helper()
	return buildQuery(t, id, name, dnsmessage.TypeA, 0, nil)
}

type loggedRequest struct {
	Method        string
	Proto         string
	Path          string
	RequestURI    string
	Host          string
	ContentLength int64
	Body          []byte
	Message       dnsmessage.Message
}

type requestLog struct {
	mu   sync.Mutex
	reqs []loggedRequest
}

func (l *requestLog) add(r *http.Request, msg dnsmessage.Message, body []byte) {
	bodyCopy := append([]byte(nil), body...)
	l.mu.Lock()
	l.reqs = append(l.reqs, loggedRequest{
		Method:        r.Method,
		Proto:         r.Proto,
		Path:          r.URL.EscapedPath(),
		RequestURI:    r.URL.RequestURI(),
		Host:          r.Host,
		ContentLength: r.ContentLength,
		Body:          bodyCopy,
		Message:       msg,
	})
	l.mu.Unlock()
}

func (l *requestLog) list() []loggedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]loggedRequest, len(l.reqs))
	copy(out, l.reqs)
	return out
}

func (l *requestLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.reqs)
}

// standardDoHHandler validates the DoH request contract, logs it, asks
// respond for the wire answer, and writes it with the DNS media type.
func standardDoHHandler(t *testing.T, log *requestLog, respond func(req dnsmessage.Message, body []byte) ([]byte, error)) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		msg, body, err := readDNSRequest(r)
		if err != nil {
			t.Errorf("DoH request failed contract: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if log != nil {
			log.add(r, msg, body)
		}
		wire, err := respond(msg, body)
		if err != nil {
			t.Errorf("build fixture response: %v", err)
			http.Error(w, "fixture failure", http.StatusInternalServerError)
			return
		}
		writeDNSFixtureResponse(w, wire)
	}
}

func responseFor(req dnsmessage.Message, rcode dnsmessage.RCode, answers, authorities, additionals []dnsmessage.Resource) ([]byte, error) {
	resp := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:                 0,
			Response:           true,
			OpCode:             req.OpCode,
			RecursionDesired:   req.Header.RecursionDesired,
			RecursionAvailable: true,
			RCode:              rcode,
		},
		Questions:   append([]dnsmessage.Question(nil), req.Questions...),
		Answers:     answers,
		Authorities: authorities,
		Additionals: additionals,
	}
	return resp.Pack()
}

func mustResponseFor(t *testing.T, req dnsmessage.Message, rcode dnsmessage.RCode, answers, authorities, additionals []dnsmessage.Resource) []byte {
	t.Helper()
	wire, err := responseFor(req, rcode, answers, authorities, additionals)
	if err != nil {
		t.Fatalf("pack DNS response: %v", err)
	}
	return wire
}

func aAnswer(name dnsmessage.Name, a [4]byte) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  name,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
			TTL:   60,
		},
		Body: &dnsmessage.AResource{A: a},
	}
}

func aaaaAnswer(name dnsmessage.Name, aaaa [16]byte) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  name,
			Type:  dnsmessage.TypeAAAA,
			Class: dnsmessage.ClassINET,
			TTL:   60,
		},
		Body: &dnsmessage.AAAAResource{AAAA: aaaa},
	}
}

func soaAnswer(name dnsmessage.Name, ns, mbox string) dnsmessage.Resource {
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  name,
			Type:  dnsmessage.TypeSOA,
			Class: dnsmessage.ClassINET,
			TTL:   60,
		},
		Body: &dnsmessage.SOAResource{
			NS:      dnsmessage.MustNewName(ns),
			MBox:    dnsmessage.MustNewName(mbox),
			Serial:  1,
			Refresh: 60,
			Retry:   60,
			Expire:  60,
			MinTTL:  60,
		},
	}
}

func buildSizedResponse(req dnsmessage.Message, minLen int) ([]byte, error) {
	name := req.Questions[0].Name
	answers := make([]dnsmessage.Resource, 0, 256)
	for i := 0; i < 4000; i++ {
		answers = append(answers, aAnswer(name, [4]byte{192, 0, byte(i >> 8), byte(i)}))
		wire, err := responseFor(req, dnsmessage.RCodeSuccess, answers, nil, nil)
		if err != nil {
			return nil, err
		}
		if len(wire) >= minLen {
			return wire, nil
		}
	}
	return nil, fmt.Errorf("could not build response of at least %d bytes", minLen)
}

func parseDNSMessage(t *testing.T, wire []byte) dnsmessage.Message {
	t.Helper()
	var msg dnsmessage.Message
	if err := msg.Unpack(wire); err != nil {
		t.Fatalf("unpack response: %v", err)
	}
	return msg
}

func responseHeader(t *testing.T, wire []byte) (uint16, bool, bool, int) {
	t.Helper()
	if len(wire) < 12 {
		t.Fatalf("response too short: %d", len(wire))
	}
	id := binary.BigEndian.Uint16(wire[0:2])
	flags := binary.BigEndian.Uint16(wire[2:4])
	return id, flags&0x8000 != 0, flags&0x0200 != 0, int(flags & 0x000f)
}

func exchangeUDP(target netip.AddrPort, msg []byte, timeout time.Duration) ([]byte, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	if _, err := conn.WriteToUDPAddrPort(msg, target); err != nil {
		return nil, err
	}
	buf := make([]byte, 65536)
	n, _, err := conn.ReadFromUDPAddrPort(buf)
	if err != nil {
		return nil, err
	}
	out := make([]byte, n)
	copy(out, buf[:n])
	return out, nil
}

func mustUDPExchange(t *testing.T, target netip.AddrPort, msg []byte) []byte {
	t.Helper()
	resp, err := exchangeUDP(target, msg, 3*time.Second)
	if err != nil {
		t.Fatalf("UDP exchange: %v", err)
	}
	return resp
}

func expectNoUDPResponse(t *testing.T, target netip.AddrPort, msg []byte, timeout time.Duration) {
	t.Helper()
	resp, err := exchangeUDP(target, msg, timeout)
	if err == nil {
		t.Fatalf("unexpected UDP response of %d bytes", len(resp))
	}
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("expected UDP read timeout, got %v", err)
	}
}

func dialTCPForwarder(t *testing.T, target netip.AddrPort) *net.TCPConn {
	t.Helper()
	conn, err := net.DialTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0}, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(target.Port())})
	if err != nil {
		t.Fatalf("dial TCP forwarder: %v", err)
	}
	return conn
}

func writeTCPMessage(conn net.Conn, msg []byte) error {
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(msg)))
	if err := writeAll(conn, length[:]); err != nil {
		return err
	}
	return writeAll(conn, msg)
}

func readTCPMessage(conn net.Conn, timeout time.Duration) ([]byte, error) {
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	var length [2]byte
	if _, err := io.ReadFull(conn, length[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(length[:]))
	buf := make([]byte, n)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func mustTCPRoundTrip(t *testing.T, target netip.AddrPort, msg []byte) []byte {
	t.Helper()
	conn := dialTCPForwarder(t, target)
	defer conn.Close()
	if err := writeTCPMessage(conn, msg); err != nil {
		t.Fatalf("write TCP query: %v", err)
	}
	resp, err := readTCPMessage(conn, 3*time.Second)
	if err != nil {
		t.Fatalf("read TCP response: %v", err)
	}
	return resp
}

type dialRecorder struct {
	n     atomic.Int64
	mu    sync.Mutex
	addrs []string
	fn    DialFunc
}

func (d *dialRecorder) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d.n.Add(1)
	d.mu.Lock()
	d.addrs = append(d.addrs, addr)
	d.mu.Unlock()
	return d.fn(ctx, network, addr)
}

func (d *dialRecorder) Count() int {
	return int(d.n.Load())
}

func (d *dialRecorder) Addrs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.addrs))
	copy(out, d.addrs)
	return out
}

func dialToTarget(target string) DialFunc {
	d := net.Dialer{}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return d.DialContext(ctx, "tcp", target)
	}
}

func startTestForwarder(t *testing.T, resolverURL string, dial DialFunc, opts Options) (*Forwarder, netip.AddrPort) {
	t.Helper()
	f, err := New(resolverURL, dial, opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	target, err := f.Start(context.Background())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		_ = f.Close()
	})
	if !target.Addr().IsLoopback() {
		t.Fatalf("target %v is not loopback", target)
	}
	if target.Port() == 0 {
		t.Fatalf("target %v has zero port", target)
	}
	return f, target
}
