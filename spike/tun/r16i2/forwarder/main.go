// R16-I-2 disposable DNS forwarder prototype. It is not product code.
//
// It receives plain DNS over UDP/TCP on loopback, forwards the wire message to
// a DoH or DoT resolver through an optional SOCKS5 exit, validates the response
// question/ID, restores the client ID, and returns SERVFAIL on any failure. It
// deliberately uses a dedicated HTTP transport with Proxy disabled, no
// redirects, POST bodies that are not replayable, one attempt per query and no
// cache. Its log contains only fixed event/reason tokens, never a name or URL.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type eventLog struct {
	mu   sync.Mutex
	path string
}

func (l *eventLog) event(obj map[string]any) {
	if l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	obj["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(obj)
	_, _ = f.Write(append(b, '\n'))
}

type forwarder struct {
	log          *eventLog
	mode         string
	dohURL       string
	dohAddr      string
	dohTransport *http.Transport
	dohMu        sync.Mutex
	dohConn      *http.ClientConn
	dotAddr      string
	socksAddr    string
	timeout      time.Duration
	useEnvProxy  bool
	client       *http.Client
	sem          chan struct{}
	dotServer    string
	dialViaSOCKS bool
}

func parseIP(host string) net.IP {
	return net.ParseIP(strings.Trim(host, "[]"))
}

func dialTarget(ctx context.Context, socksAddr, host, port string) (net.Conn, error) {
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return nil, fmt.Errorf("bad port")
	}
	if socksAddr == "" {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", socksAddr)
	if err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(10 * time.Second)
	}
	_ = conn.SetDeadline(deadline)
	fail := func(e error) (net.Conn, error) {
		_ = conn.Close()
		return nil, e
	}
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return fail(err)
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return fail(err)
	}
	if greeting[0] != 5 || greeting[1] != 0 {
		return fail(errors.New("socks auth rejected"))
	}
	req := []byte{5, 1, 0}
	ip := parseIP(host)
	switch {
	case ip != nil && ip.To4() != nil:
		req = append(req, 1)
		req = append(req, ip.To4()...)
	case ip != nil:
		req = append(req, 4)
		req = append(req, ip.To16()...)
	default:
		if len(host) == 0 || len(host) > 255 {
			return fail(errors.New("bad domain"))
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, []byte(host)...)
	}
	req = append(req, byte(portNum>>8), byte(portNum))
	if _, err := conn.Write(req); err != nil {
		return fail(err)
	}
	var resp [4]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return fail(err)
	}
	if resp[0] != 5 || resp[1] != 0 {
		return fail(fmt.Errorf("socks connect code %d", resp[1]))
	}
	var skip int
	switch resp[3] {
	case 1:
		skip = 4 + 2
	case 4:
		skip = 16 + 2
	case 3:
		var ln [1]byte
		if _, err := io.ReadFull(conn, ln[:]); err != nil {
			return fail(err)
		}
		skip = int(ln[0]) + 2
	default:
		return fail(errors.New("bad socks address type"))
	}
	buf := make([]byte, skip)
	if _, err := io.ReadFull(conn, buf); err != nil {
		return fail(err)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

type queryInfo struct {
	id        [2]byte
	qname     string
	qtype     dnsmessage.Type
	qclass    dnsmessage.Class
	udpLimit  int
	rawQBytes []byte
	hasQ      bool
}

func skipName(msg []byte, off int) (int, bool) {
	for {
		if off >= len(msg) {
			return 0, false
		}
		n := int(msg[off])
		off++
		if n == 0 {
			return off, true
		}
		if n&0xc0 == 0xc0 {
			if off >= len(msg) {
				return 0, false
			}
			return off + 1, true
		}
		if n&0xc0 != 0 || off+n > len(msg) {
			return 0, false
		}
		off += n
	}
}

func parseQueryInfo(msg []byte) (queryInfo, error) {
	var qi queryInfo
	if len(msg) < 12 {
		return qi, errors.New("short query")
	}
	copy(qi.id[:], msg[:2])
	if binary.BigEndian.Uint16(msg[4:6]) != 1 {
		return qi, errors.New("want one question")
	}
	var p dnsmessage.Parser
	if _, err := p.Start(msg); err != nil {
		return qi, err
	}
	q, err := p.Question()
	if err != nil {
		return qi, err
	}
	qi.qname = strings.ToLower(q.Name.String())
	qi.qtype = q.Type
	qi.qclass = q.Class
	qi.hasQ = true
	end, ok := skipName(msg, 12)
	if !ok || end+4 > len(msg) {
		return qi, errors.New("bad question")
	}
	qi.rawQBytes = append([]byte(nil), msg[12:end+4]...)
	qi.udpLimit = 512
	if err := p.SkipAllQuestions(); err != nil {
		return qi, err
	}
	if err := p.SkipAllAnswers(); err != nil {
		return qi, err
	}
	if err := p.SkipAllAuthorities(); err != nil {
		return qi, err
	}
	// Inspect the additional section for an EDNS0 OPT record.
	for {
		rh, err := p.AdditionalHeader()
		if err != nil {
			break
		}
		if rh.Type == dnsmessage.TypeOPT {
			size := int(rh.Class)
			if size >= 512 && size <= 65535 {
				qi.udpLimit = size
			}
		}
		if err := p.SkipAdditional(); err != nil {
			return qi, err
		}
	}
	return qi, nil
}

func servfail(qi queryInfo, rcode dnsmessage.RCode, includeQuestion bool) []byte {
	out := make([]byte, 12)
	copy(out[:2], qi.id[:])
	out[2] = 0x81
	out[3] = 0x80 | byte(rcode)
	if includeQuestion && len(qi.rawQBytes) > 0 {
		binary.BigEndian.PutUint16(out[4:6], 1)
		out = append(out, qi.rawQBytes...)
	}
	return out
}

func validateResponse(resp []byte, qi queryInfo) error {
	if len(resp) < 12 || len(resp) > 65535 {
		return errors.New("bad response length")
	}
	if resp[0] != 0 || resp[1] != 0 {
		return errors.New("response id mismatch")
	}
	var m dnsmessage.Message
	if err := m.Unpack(resp); err != nil {
		return errors.New("malformed response")
	}
	if !m.Header.Response || m.Header.ID != 0 || len(m.Questions) != 1 {
		return errors.New("bad response header")
	}
	q := m.Questions[0]
	if strings.ToLower(q.Name.String()) != qi.qname || q.Type != qi.qtype || q.Class != qi.qclass {
		return errors.New("response question mismatch")
	}
	return nil
}

func truncateUDP(resp []byte, qi queryInfo) []byte {
	if len(resp) <= qi.udpLimit {
		out := append([]byte(nil), resp...)
		copy(out[:2], qi.id[:])
		return out
	}
	// Keep the header (TC set) and the question; the client retries over TCP.
	out := make([]byte, 12)
	copy(out, resp[:12])
	copy(out[:2], qi.id[:])
	out[2] |= 0x02 // TC
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, qi.rawQBytes...)
	return out
}

func (f *forwarder) exchange(ctx context.Context, query []byte) ([]byte, string) {
	switch f.mode {
	case "doh":
		return f.exchangeDoH(ctx, query)
	case "dot":
		return f.exchangeDoT(ctx, query)
	default:
		return nil, "internal"
	}
}

func classifyDoHError(err error) string {
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return "tls_invalid"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timeout"
	}
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return "timeout"
	}
	return "doh_transport"
}

// dohRoundTripOne sends one request on one explicitly managed connection.
// It deliberately avoids http.Transport.RoundTrip, whose HTTP/2 path retries
// certain pre-response errors (GOAWAY, REFUSED_STREAM, unusable client conn)
// up to seven times even for a non-idempotent POST with a body.
func (f *forwarder) dohRoundTripOne(ctx context.Context, req *http.Request) (*http.Response, error) {
	f.dohMu.Lock()
	conn := f.dohConn
	if conn == nil {
		var err error
		conn, err = f.dohTransport.NewClientConn(ctx, "https", f.dohAddr)
		if err != nil {
			f.dohMu.Unlock()
			return nil, err
		}
		f.dohConn = conn
	}
	f.dohMu.Unlock()

	resp, err := conn.RoundTrip(req)
	if err != nil {
		f.resetDOHConn(conn)
		return nil, err
	}
	return resp, nil
}

func (f *forwarder) resetDOHConn(conn *http.ClientConn) {
	f.dohMu.Lock()
	if f.dohConn == conn {
		f.dohConn = nil
	}
	f.dohMu.Unlock()
	_ = conn.Close()
}

func (f *forwarder) resetCurrentDOHConn() {
	f.dohMu.Lock()
	conn := f.dohConn
	f.dohConn = nil
	f.dohMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (f *forwarder) exchangeDoH(ctx context.Context, query []byte) ([]byte, string) {
	// Use a non-recognized ReadCloser so net/http does not populate GetBody;
	// the safe path still avoids Transport.RoundTrip's HTTP/2 retry loop.
	req, err := http.NewRequestWithContext(ctx, "POST", f.dohURL, io.NopCloser(bytes.NewReader(query)))
	if err != nil {
		return nil, "request_build"
	}
	req.ContentLength = int64(len(query))
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("Content-Type", "application/dns-message")
	var resp *http.Response
	if f.useEnvProxy {
		resp, err = f.client.Do(req)
	} else {
		resp, err = f.dohRoundTripOne(ctx, req)
	}
	if err != nil {
		return nil, classifyDoHError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, "http_status"
	}
	ctype := resp.Header.Get("Content-Type")
	if mt, _, err := parseMediaType(ctype); err != nil || !strings.EqualFold(mt, "application/dns-message") {
		return nil, "content_type"
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		if !f.useEnvProxy {
			f.resetCurrentDOHConn()
		}
		return nil, "body_read"
	}
	if len(body) > 65535 {
		return nil, "response_too_large"
	}
	return body, ""
}

func parseMediaType(v string) (string, map[string]string, error) {
	parts := strings.Split(v, ";")
	if len(parts) == 0 {
		return "", nil, errors.New("empty")
	}
	return strings.TrimSpace(parts[0]), nil, nil
}

func (f *forwarder) exchangeDoT(ctx context.Context, query []byte) ([]byte, string) {
	conn, err := dialTarget(ctx, f.socksAddr, f.dotHost(), f.dotPort())
	if err != nil {
		return nil, "dot_transport"
	}
	defer conn.Close()
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(f.timeout)
	}
	_ = conn.SetDeadline(deadline)
	tlsConn := tls.Client(conn, &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: f.dotHost(),
		NextProtos: []string{"dot"},
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) {
			return nil, "tls_invalid"
		}
		return nil, "dot_tls"
	}
	out := make([]byte, 2+len(query))
	binary.BigEndian.PutUint16(out[:2], uint16(len(query)))
	copy(out[2:], query)
	if _, err := tlsConn.Write(out); err != nil {
		return nil, "dot_write"
	}
	var hdr [2]byte
	if _, err := io.ReadFull(tlsConn, hdr[:]); err != nil {
		return nil, "dot_read"
	}
	n := int(binary.BigEndian.Uint16(hdr[:]))
	if n < 12 || n > 65535 {
		return nil, "dot_length"
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(tlsConn, body); err != nil {
		return nil, "dot_read"
	}
	return body, ""
}

func (f *forwarder) dotHost() string {
	h, _, _ := net.SplitHostPort(f.dotAddr)
	return h
}

func (f *forwarder) dotPort() string {
	_, p, err := net.SplitHostPort(f.dotAddr)
	if err != nil {
		return "853"
	}
	return p
}

func (f *forwarder) handle(query []byte, udp bool) []byte {
	qi, err := parseQueryInfo(query)
	if err != nil {
		var idOnly queryInfo
		if len(query) >= 2 {
			copy(idOnly.id[:], query[:2])
		}
		return servfail(idOnly, dnsmessage.RCodeFormatError, false)
	}
	upstream := append([]byte(nil), query...)
	upstream[0], upstream[1] = 0, 0
	ctx, cancel := context.WithTimeout(context.Background(), f.timeout)
	defer cancel()
	select {
	case f.sem <- struct{}{}:
		defer func() { <-f.sem }()
	default:
		f.log.event(map[string]any{"event": "query_fail", "reason": "busy"})
		return servfail(qi, dnsmessage.RCodeServerFailure, true)
	}
	body, reason := f.exchange(ctx, upstream)
	if reason != "" {
		f.log.event(map[string]any{"event": "query_fail", "reason": reason})
		return servfail(qi, dnsmessage.RCodeServerFailure, true)
	}
	if err := validateResponse(body, qi); err != nil {
		f.log.event(map[string]any{"event": "query_fail", "reason": "response_validate"})
		return servfail(qi, dnsmessage.RCodeServerFailure, true)
	}
	copy(body[:2], qi.id[:])
	if udp {
		body = truncateUDP(body, qi)
	}
	f.log.event(map[string]any{"event": "query_ok", "udp": udp, "bytes": len(body)})
	return body
}

func main() {
	mode := flag.String("mode", "doh", "doh|dot")
	urlStr := flag.String("url", "", "https://... DoH URL or dot://host:port")
	listen := flag.String("listen", "127.0.0.1:0", "loopback UDP/TCP listen address")
	listenFile := flag.String("listen-file", "", "write the bound loopback address here")
	socks := flag.String("socks", "", "SOCKS5 exit address (empty = direct)")
	timeout := flag.Duration("timeout", 3*time.Second, "per-query timeout")
	logPath := flag.String("log", "", "JSONL fixed-event log")
	useEnvProxy := flag.Bool("use-env-proxy", false, "honor HTTP(S)_PROXY (risk demonstration only)")
	flag.Parse()

	f := &forwarder{
		log:         &eventLog{path: *logPath},
		mode:        *mode,
		socksAddr:   *socks,
		timeout:     *timeout,
		useEnvProxy: *useEnvProxy,
		sem:         make(chan struct{}, 128),
	}
	switch *mode {
	case "doh":
		u, err := url.Parse(*urlStr)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
			log.Fatal("doh needs an https:// URL with a host")
		}
		f.dohURL = u.String()
		port := u.Port()
		if port == "" {
			port = "443"
		}
		f.dohAddr = net.JoinHostPort(u.Hostname(), port)
		tr := &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				return dialTarget(ctx, f.socksAddr, host, port)
			},
			TLSClientConfig:    &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()},
			ForceAttemptHTTP2:  true,
			DisableCompression: true,
		}
		if *useEnvProxy {
			// Risk demonstration only: HTTP/2 Transport.RoundTrip may retry and
			// ProxyFromEnvironment can divert the query through an env proxy.
			tr.Proxy = http.ProxyFromEnvironment
			f.client = &http.Client{
				Transport: tr,
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}
		} else {
			f.dohTransport = tr
		}
	case "dot":
		u, err := url.Parse(*urlStr)
		if err != nil || !strings.EqualFold(u.Scheme, "dot") || u.Hostname() == "" {
			log.Fatal("dot needs a dot://host[:port] URL")
		}
		port := u.Port()
		if port == "" {
			port = "853"
		}
		f.dotAddr = net.JoinHostPort(u.Hostname(), port)
	default:
		log.Fatalf("unknown mode %q", *mode)
	}

	pc, err := net.ListenPacket("udp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	ua := pc.LocalAddr().(*net.UDPAddr)
	bound := net.JoinHostPort(ua.IP.String(), strconv.Itoa(ua.Port))
	ln, err := net.Listen("tcp", bound)
	if err != nil {
		_ = pc.Close()
		log.Fatal(err)
	}
	if *listenFile != "" {
		_ = os.WriteFile(*listenFile, []byte(bound+"\n"), 0o644)
	}
	f.log.event(map[string]any{"event": "listening", "mode": *mode})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			q := append([]byte(nil), buf[:n]...)
			go func() {
				resp := f.handle(q, true)
				_, _ = pc.WriteTo(resp, addr)
			}()
		}
	}()
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var mu sync.Mutex
				for {
					_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
					var hdr [2]byte
					if _, err := io.ReadFull(c, hdr[:]); err != nil {
						return
					}
					n := int(binary.BigEndian.Uint16(hdr[:]))
					if n < 12 || n > 65535 {
						return
					}
					q := make([]byte, n)
					if _, err := io.ReadFull(c, q); err != nil {
						return
					}
					go func(q []byte) {
						resp := f.handle(q, false)
						out := make([]byte, 2+len(resp))
						binary.BigEndian.PutUint16(out[:2], uint16(len(resp)))
						copy(out[2:], resp)
						mu.Lock()
						defer mu.Unlock()
						_ = c.SetWriteDeadline(time.Now().Add(15 * time.Second))
						_, _ = c.Write(out)
					}(q)
				}
			}(c)
		}
	}()
	<-ctx.Done()
	_ = pc.Close()
	_ = ln.Close()
	wg.Wait()
}
