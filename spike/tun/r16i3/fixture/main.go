// R16-I-3 disposable runtime-proof fixture. It is not product code.
//
// Subcommands:
//   - doh: RFC 8484 DoH server over TLS (HTTP/2 or HTTP/1.1), answering with
//     synthetic data and logging test-only query metadata.
//   - doh-goaway: TLS/HTTP/2 listener that reads the request HEADERS then
//     sends GOAWAY before answering, counting attempts to expose any replay.
//   - doh-refused: HTTP/2 listener that resets each request stream with
//     REFUSED_STREAM and counts HEADERS attempts to expose any replay.
//   - socks: SOCKS5 CONNECT relay logging only the requested target (no payload).
//   - dot: DNS-over-TLS server (RFC 7858 framing, ALPN "dot").
//
// Query-name labels select test behavior (nx, nodata, large, truncate,
// wrongid, wrongq, badonce, slow, redir, badtype, status500, ipNNN).
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type logger struct {
	mu   sync.Mutex
	path string
}

func (l *logger) event(obj map[string]any) {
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

type behavior struct {
	name   string
	label  string
	qtype  string
	qclass string
}

func parseQuery(body []byte) (dnsmessage.Message, behavior, error) {
	var msg dnsmessage.Message
	if err := msg.Unpack(body); err != nil {
		return msg, behavior{}, err
	}
	if len(msg.Questions) != 1 {
		return msg, behavior{}, fmt.Errorf("want exactly one question")
	}
	q := msg.Questions[0]
	raw := strings.ToLower(q.Name.String())
	trimmed := strings.TrimSuffix(raw, ".")
	first := trimmed
	if i := strings.IndexByte(trimmed, '.'); i >= 0 {
		first = trimmed[:i]
	}
	return msg, behavior{
		name:   raw,
		label:  first,
		qtype:  q.Type.String(),
		qclass: q.Class.String(),
	}, nil
}

func aName(s string) dnsmessage.Name {
	n, err := dnsmessage.NewName(s)
	if err != nil {
		return dnsmessage.Name{Data: [255]byte{'.'}, Length: 1}
	}
	return n
}

var soaAuthority = []dnsmessage.Resource{{
	Header: dnsmessage.ResourceHeader{
		Name:  aName("canary-r16i.invalid."),
		Type:  dnsmessage.TypeSOA,
		Class: dnsmessage.ClassINET,
		TTL:   60,
	},
	Body: &dnsmessage.SOAResource{
		NS:      aName("ns.canary-r16i.invalid."),
		MBox:    aName("hostmaster.canary-r16i.invalid."),
		Serial:  1,
		Refresh: 3600,
		Retry:   600,
		Expire:  86400,
		MinTTL:  60,
	},
}}

func answerFor(msg dnsmessage.Message, b behavior) (dnsmessage.Message, int) {
	resp := dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:                 msg.ID,
			Response:           true,
			RecursionDesired:   msg.RecursionDesired,
			RecursionAvailable: true,
			RCode:              dnsmessage.RCodeSuccess,
			CheckingDisabled:   msg.CheckingDisabled,
		},
		Questions: msg.Questions,
	}
	q := msg.Questions[0]
	qname := q.Name.String()
	switch {
	case b.label == "nx":
		resp.Header.RCode = dnsmessage.RCodeNameError
		resp.Authorities = soaAuthority
	case b.label == "nodata":
		resp.Authorities = soaAuthority
	case b.label == "large", b.label == "medium":
		n := 30
		if b.label == "medium" {
			n = 9 // ~1.8 KiB: larger than the 1500-byte TUN MTU
		}
		parts := make([]string, n)
		for i := range parts {
			parts[i] = strings.Repeat(string(rune('a'+i%26)), 200)
		}
		resp.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.TXTResource{TXT: parts},
		}}
	case b.label == "truncate":
		resp.Header.Truncated = true
	case strings.HasPrefix(b.label, "ip") && q.Type == dnsmessage.TypeA:
		last, err := strconv.Atoi(strings.TrimPrefix(b.label, "ip"))
		if err != nil || last < 0 || last > 255 {
			last = 201
		}
		resp.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AResource{A: [4]byte{203, 0, 113, byte(last)}},
		}}
	case q.Type == dnsmessage.TypeA:
		resp.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AResource{A: [4]byte{203, 0, 113, 201}},
		}}
	case q.Type == dnsmessage.TypeAAAA:
		resp.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.AAAAResource{AAAA: [16]byte{0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x02, 0x01}},
		}}
	case q.Type == dnsmessage.TypeTXT:
		resp.Answers = []dnsmessage.Resource{{
			Header: dnsmessage.ResourceHeader{Name: q.Name, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET, TTL: 60},
			Body:   &dnsmessage.TXTResource{TXT: []string{"ok:" + qname}},
		}}
	default:
		resp.Authorities = soaAuthority
	}
	return resp, 0
}

func pack(msg dnsmessage.Message) []byte {
	b, err := msg.Pack()
	if err != nil {
		return nil
	}
	return b
}

type counter struct {
	mu sync.Mutex
	m  map[string]int
}

func (c *counter) inc(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = make(map[string]int)
	}
	c.m[key]++
	return c.m[key]
}

type serverState struct {
	log *logger
	cnt counter
}

// specialResponse applies wire-level faults and HTTP-level behavior.
// It returns the response bytes, an HTTP status, a content type and an optional
// redirect location. status=-1 means "normal 200 response".
func (s *serverState) specialResponse(ctx context.Context, kind string, msg dnsmessage.Message, b behavior) (body []byte, status int, ctype, location string) {
	status = http.StatusOK
	ctype = "application/dns-message"
	resp, _ := answerFor(msg, b)
	switch b.label {
	case "wrongid":
		resp.Header.ID = msg.ID ^ 0x5a5a
	case "wrongq":
		resp.Questions = []dnsmessage.Question{{
			Name:  aName("wrong." + b.name),
			Type:  msg.Questions[0].Type,
			Class: msg.Questions[0].Class,
		}}
		resp.Answers = nil
	case "badonce":
		n := s.cnt.inc(b.name)
		if n == 1 {
			resp.Header.ID = msg.ID ^ 0x5a5a
		}
	}
	switch b.label {
	case "slow":
		started := time.Now()
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			s.log.event(map[string]any{
				"event": "doh_slow_aborted", "name": b.name, "qid": msg.ID,
				"elapsed_ms": time.Since(started).Milliseconds(), "reason": ctx.Err().Error(),
			})
			return nil, -1, "", ""
		case <-timer.C:
			s.log.event(map[string]any{
				"event": "doh_slow_completed", "name": b.name, "qid": msg.ID,
				"elapsed_ms": time.Since(started).Milliseconds(),
			})
		}
	case "malformed":
		body = []byte{0x00, 0x01, 0x02}
		return
	case "redir":
		status = http.StatusFound
		location = "https://172.31.77.20:8443/dns-query"
		body = pack(resp)
		return
	case "badtype":
		ctype = "text/plain"
	case "status500":
		status = http.StatusInternalServerError
		body = []byte("fixture error")
		return
	}
	body = pack(resp)
	if body == nil {
		status = http.StatusInternalServerError
		ctype = "text/plain"
	}
	return
}

func runDoH(l *logger, st *serverState, addr, certFile, keyFile string) error {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 65536))
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		msg, b, err := parseQuery(body)
		if err != nil {
			l.event(map[string]any{"event": "doh_bad_query", "error": err.Error(), "remote": r.RemoteAddr})
			http.Error(w, "dns", http.StatusBadRequest)
			return
		}
		sni, proto, version := "", r.Proto, ""
		if r.TLS != nil {
			sni = r.TLS.ServerName
			version = tls.VersionName(r.TLS.Version)
		}
		l.event(map[string]any{
			"event": "doh_query", "name": b.name, "qtype": b.qtype, "qclass": b.qclass,
			"qid": msg.ID, "behavior": b.label, "remote": r.RemoteAddr,
			"proto": proto, "tls_version": version, "sni": sni,
			"method": r.Method, "path": r.URL.RequestURI(),
			"content_type": r.Header.Get("Content-Type"), "accept": r.Header.Get("Accept"),
			"user_agent": r.Header.Get("User-Agent"), "body_len": len(body),
		})
		resp, status, ctype, location := st.specialResponse(r.Context(), "doh", msg, b)
		if status < 0 {
			return
		}
		if location != "" {
			w.Header().Set("Location", location)
		}
		if ctype != "" {
			w.Header().Set("Content-Type", ctype)
		}
		w.WriteHeader(status)
		_, _ = w.Write(resp)
	})
	srv := &http.Server{
		Addr:      addr,
		Handler:   handler,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		ErrorLog:  log.New(io.Discard, "", 0),
	}
	l.event(map[string]any{"event": "doh_listen", "addr": addr})
	return srv.ListenAndServeTLS(certFile, keyFile)
}

type h2Frame struct {
	typ     byte
	flags   byte
	stream  uint32
	payload []byte
}

func readH2Frame(r io.Reader) (h2Frame, error) {
	var hdr [9]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return h2Frame{}, err
	}
	n := int(hdr[0])<<16 | int(hdr[1])<<8 | int(hdr[2])
	if n > 1<<20 {
		return h2Frame{}, fmt.Errorf("http2 frame too large")
	}
	f := h2Frame{typ: hdr[3], flags: hdr[4], stream: binary.BigEndian.Uint32(hdr[5:9]) & 0x7fffffff}
	if n > 0 {
		f.payload = make([]byte, n)
		if _, err := io.ReadFull(r, f.payload); err != nil {
			return h2Frame{}, err
		}
	}
	return f, nil
}

func readH2Preface(c net.Conn) error {
	preface := []byte("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")
	buf := make([]byte, len(preface))
	if _, err := io.ReadFull(c, buf); err != nil {
		return err
	}
	if string(buf) != string(preface) {
		return fmt.Errorf("bad http2 preface")
	}
	return nil
}

func writeH2Settings(c net.Conn) error {
	_, err := c.Write([]byte{0, 0, 0, 4, 0, 0, 0, 0, 0})
	return err
}

func writeH2RSTStream(c net.Conn, stream uint32, code uint32) error {
	frame := []byte{0, 0, 4, 3, 0, byte(stream >> 24), byte(stream >> 16), byte(stream >> 8), byte(stream), byte(code >> 24), byte(code >> 16), byte(code >> 8), byte(code)}
	_, err := c.Write(frame)
	return err
}

func runDoHGoAway(l *logger, addr, certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	ln, err := tls.Listen("tcp", addr, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2"},
	})
	if err != nil {
		return err
	}
	l.event(map[string]any{"event": "doh_goaway_listen", "addr": addr})
	var seq counter
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func(c net.Conn) {
			defer c.Close()
			tc, ok := c.(*tls.Conn)
			if !ok {
				return
			}
			_ = tc.SetDeadline(time.Now().Add(4 * time.Second))
			if err := tc.Handshake(); err != nil {
				l.event(map[string]any{"event": "doh_goaway_handshake_error", "remote": tc.RemoteAddr().String()})
				return
			}
			state := tc.ConnectionState()
			connNo := seq.inc("conn")
			l.event(map[string]any{"event": "doh_goaway_conn", "conn": connNo, "remote": tc.RemoteAddr().String(), "alpn": state.NegotiatedProtocol})
			if err := readH2Preface(tc); err != nil {
				l.event(map[string]any{"event": "doh_goaway_preface_error", "conn": connNo})
				return
			}
			if err := writeH2Settings(tc); err != nil {
				return
			}
			requests := 0
			_ = tc.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
			for requests == 0 {
				f, err := readH2Frame(tc)
				if err != nil {
					l.event(map[string]any{"event": "doh_goaway_done", "conn": connNo, "requests": requests})
					return
				}
				if f.typ == 0x1 { // HEADERS: one request attempt on the stream
					requests++
					l.event(map[string]any{"event": "doh_goaway_request", "conn": connNo, "attempt": requests, "stream": f.stream, "flags": f.flags})
				}
			}
			// GOAWAY(last-stream-id=0, NO_ERROR) after observing the request,
			// then keep reading to expose any automatic HTTP/2 replay attempt.
			goaway := []byte{0, 0, 8, 7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
			if _, err := tc.Write(goaway); err != nil {
				l.event(map[string]any{"event": "doh_goaway_done", "conn": connNo, "requests": requests})
				return
			}
			_ = tc.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
			for {
				f, err := readH2Frame(tc)
				if err != nil {
					break
				}
				if f.typ == 0x1 {
					requests++
					l.event(map[string]any{"event": "doh_goaway_request", "conn": connNo, "attempt": requests, "stream": f.stream, "flags": f.flags})
				}
			}
			l.event(map[string]any{"event": "doh_goaway_done", "conn": connNo, "requests": requests})
		}(c)
	}
}

func runDoHRefused(l *logger, addr, certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	ln, err := tls.Listen("tcp", addr, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2"},
	})
	if err != nil {
		return err
	}
	l.event(map[string]any{"event": "doh_refused_listen", "addr": addr})
	var seq counter
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func(c net.Conn) {
			defer c.Close()
			tc, ok := c.(*tls.Conn)
			if !ok {
				return
			}
			_ = tc.SetDeadline(time.Now().Add(4 * time.Second))
			if err := tc.Handshake(); err != nil {
				l.event(map[string]any{"event": "doh_refused_handshake_error"})
				return
			}
			state := tc.ConnectionState()
			connNo := seq.inc("conn")
			l.event(map[string]any{"event": "doh_refused_conn", "conn": connNo, "remote": tc.RemoteAddr().String(), "alpn": state.NegotiatedProtocol, "sni": state.ServerName})
			if err := readH2Preface(tc); err != nil {
				l.event(map[string]any{"event": "doh_refused_preface_error", "conn": connNo})
				return
			}
			if err := writeH2Settings(tc); err != nil {
				return
			}
			requests := 0
			_ = tc.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
			for {
				f, err := readH2Frame(tc)
				if err != nil {
					break
				}
				if f.typ == 0x1 { // HEADERS: one request attempt on a new or replayed stream
					requests++
					l.event(map[string]any{"event": "doh_refused_request", "conn": connNo, "attempt": requests, "stream": f.stream, "flags": f.flags})
					if err := writeH2RSTStream(tc, f.stream, 7); err != nil {
						break
					}
					l.event(map[string]any{"event": "doh_refused_rst", "conn": connNo, "attempt": requests, "stream": f.stream, "code": 7})
					// Keep the connection open briefly to observe a replay on a
					// new stream before closing.
					_ = tc.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
				}
			}
			l.event(map[string]any{"event": "doh_refused_done", "conn": connNo, "requests": requests})
		}(c)
	}
}

func parseSocksMap(raw string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) == 2 && kv[0] != "" && kv[1] != "" {
			out[kv[0]] = kv[1]
		}
	}
	return out
}

func runSocks(l *logger, addr string, denyIPv6 bool, resolve map[string]string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	l.event(map[string]any{"event": "socks_listen", "addr": addr})
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			head := make([]byte, 2)
			if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
				return
			}
			methods := make([]byte, int(head[1]))
			if _, err := io.ReadFull(c, methods); err != nil {
				return
			}
			if _, err := c.Write([]byte{5, 0}); err != nil {
				return
			}
			req := make([]byte, 4)
			if _, err := io.ReadFull(c, req); err != nil || req[0] != 5 {
				return
			}
			cmd, atyp := req[1], req[3]
			var host string
			switch atyp {
			case 1:
				raw := make([]byte, 4)
				if _, err := io.ReadFull(c, raw); err != nil {
					return
				}
				host = net.IP(raw).String()
			case 4:
				raw := make([]byte, 16)
				if _, err := io.ReadFull(c, raw); err != nil {
					return
				}
				host = net.IP(raw).String()
			case 3:
				var ln1 [1]byte
				if _, err := io.ReadFull(c, ln1[:]); err != nil {
					return
				}
				raw := make([]byte, int(ln1[0]))
				if _, err := io.ReadFull(c, raw); err != nil {
					return
				}
				host = string(raw)
			default:
				return
			}
			var portRaw [2]byte
			if _, err := io.ReadFull(c, portRaw[:]); err != nil {
				return
			}
			port := int(portRaw[0])<<8 | int(portRaw[1])
			if denyIPv6 && strings.Contains(host, ":") {
				l.event(map[string]any{"event": "socks_deny_ipv6", "target": net.JoinHostPort(host, strconv.Itoa(port)), "atyp": atyp})
				_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
				return
			}
			target := net.JoinHostPort(host, strconv.Itoa(port))
			dialTarget := target
			mapped := false
			if m, ok := resolve[target]; ok {
				dialTarget = m
				mapped = true
			}
			if cmd != 1 {
				l.event(map[string]any{"event": "socks_unsupported_cmd", "cmd": cmd, "target": target, "atyp": atyp})
				_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
				return
			}
			up, err := net.DialTimeout("tcp", dialTarget, 3*time.Second)
			if err != nil {
				l.event(map[string]any{"event": "socks_connect_failed", "target": target, "dial_target": dialTarget, "mapped": mapped, "atyp": atyp})
				_, _ = c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
				return
			}
			l.event(map[string]any{"event": "socks_connect", "target": target, "dial_target": dialTarget, "mapped": mapped, "atyp": atyp, "remote": c.RemoteAddr().String()})
			_, _ = c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
			_ = c.SetDeadline(time.Time{})
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
			go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
			<-done
			_ = up.Close()
			_ = c.Close()
		}(c)
	}
}

func runDoT(l *logger, st *serverState, addr, certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	ln, err := tls.Listen("tcp", addr, &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"dot"},
	})
	if err != nil {
		return err
	}
	l.event(map[string]any{"event": "dot_listen", "addr": addr})
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func(c net.Conn) {
			defer c.Close()
			tc, ok := c.(*tls.Conn)
			if !ok {
				return
			}
			_ = tc.SetDeadline(time.Now().Add(15 * time.Second))
			if err := tc.Handshake(); err != nil {
				l.event(map[string]any{"event": "dot_handshake_error", "remote": tc.RemoteAddr().String()})
				return
			}
			state := tc.ConnectionState()
			for {
				var hdr [2]byte
				if _, err := io.ReadFull(tc, hdr[:]); err != nil {
					return
				}
				n := int(binary.BigEndian.Uint16(hdr[:]))
				if n < 12 || n > 65535 {
					return
				}
				body := make([]byte, n)
				if _, err := io.ReadFull(tc, body); err != nil {
					return
				}
				msg, b, err := parseQuery(body)
				if err != nil {
					return
				}
				l.event(map[string]any{
					"event": "dot_query", "name": b.name, "qtype": b.qtype, "qclass": b.qclass,
					"qid": msg.ID, "behavior": b.label, "remote": tc.RemoteAddr().String(),
					"alpn": state.NegotiatedProtocol, "sni": state.ServerName,
					"tls_version": tls.VersionName(state.Version),
				})
				resp, _, _, _ := st.specialResponse(context.Background(), "dot", msg, b)
				out := make([]byte, 2+len(resp))
				binary.BigEndian.PutUint16(out, uint16(len(resp)))
				copy(out[2:], resp)
				if _, err := tc.Write(out); err != nil {
					return
				}
			}
		}(c)
	}
}

// runDoHFollow is the R16-I-3D runtime-proof DoH fixture. It logs the exact
// request target, authority/Host, TLS SNI, one-shot body hash and fresh TLS
// handshakes, and selects bounded-redirect behaviors from the first query-name
// label so local tests can drive every redirect/loop/canonical path case.
func runDoHFollow(l *logger, addr, certFile, keyFile string) error {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return err
	}
	writeAnswer := func(w http.ResponseWriter, msg dnsmessage.Message, b behavior) {
		resp, _ := answerFor(msg, b)
		body := pack(resp)
		if body == nil {
			http.Error(w, "pack", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
	writeRedirect := func(w http.ResponseWriter, status int, body []byte, locations ...string) {
		for _, loc := range locations {
			w.Header().Add("Location", loc)
		}
		w.WriteHeader(status)
		if len(body) > 0 {
			_, _ = w.Write(body)
		}
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 65536))
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		msg, b, err := parseQuery(body)
		if err != nil {
			l.event(map[string]any{"event": "followup_bad_query", "error": err.Error(), "remote": r.RemoteAddr})
			http.Error(w, "dns", http.StatusBadRequest)
			return
		}
		sni := ""
		if r.TLS != nil {
			sni = r.TLS.ServerName
		}
		sum := sha256.Sum256(body)
		localAddr := ""
		if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
			localAddr = la.String()
		}
		l.event(map[string]any{
			"event": "followup_query", "name": b.name, "qid": msg.ID, "behavior": b.label,
			"method": r.Method, "host": r.Host, "path": r.URL.RequestURI(),
			"request_uri": r.RequestURI, "proto": r.Proto, "sni": sni,
			"remote": r.RemoteAddr, "local": localAddr,
			"body_len": len(body), "body_sha256": fmt.Sprintf("%x", sum),
			"content_type": r.Header.Get("Content-Type"), "accept": r.Header.Get("Accept"),
		})
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" ||
			r.Header.Get("Accept") != "application/dns-message" || msg.ID != 0 {
			l.event(map[string]any{"event": "followup_contract_violation", "name": b.name})
			http.Error(w, "contract", http.StatusBadRequest)
			return
		}
		path := r.RequestURI
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" {
			l.event(map[string]any{"event": "followup_unexpected_query", "name": b.name, "path": path})
		}
		notFound := func() {
			l.event(map[string]any{"event": "followup_unexpected_path", "name": b.name, "behavior": b.label, "path": path})
			http.NotFound(w, r)
		}
		redirectBody := []byte("fixture redirect body")
		switch b.label {
		case "status301", "status302", "status303", "status307", "status308":
			status, _ := strconv.Atoi(strings.TrimPrefix(b.label, "status"))
			final := "/done-" + strings.TrimPrefix(b.label, "status")
			switch path {
			case "/dns-query":
				writeRedirect(w, status, redirectBody, final)
			case final:
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "relnext":
			switch path {
			case "/base/start":
				writeRedirect(w, http.StatusFound, nil, "next")
			case "/base/next":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "relparent":
			switch path {
			case "/base/start":
				writeRedirect(w, http.StatusTemporaryRedirect, nil, "../next")
			case "/next":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "relows":
			// HTTP/2 preserves leading/trailing whitespace in header values
			// (HTTP/1.1 trims OWS on write/parse), so the S10 HTTP/2 cell
			// exercises the product's trim in internal/dnsforwarder.
			switch path {
			case "/base/start":
				writeRedirect(w, http.StatusTemporaryRedirect, nil, "  /abs/trimmed  ")
			case "/abs/trimmed":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "absnext":
			switch path {
			case "/base/dns-query":
				writeRedirect(w, http.StatusFound, redirectBody, "/abs/final")
			case "/abs/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "netpath":
			switch path {
			case "/base/dns-query":
				writeRedirect(w, http.StatusPermanentRedirect, nil, "//resolver-v2.r16i3d.test:8450/final")
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "absurl":
			switch path {
			case "/base/start":
				writeRedirect(w, http.StatusSeeOther, nil, "https://resolver-v2.r16i3d.test:8450/final")
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "hop3", "hop4":
			if !strings.HasPrefix(path, "/hop/") {
				notFound()
				return
			}
			step, err := strconv.Atoi(strings.TrimPrefix(path, "/hop/"))
			if err != nil {
				notFound()
				return
			}
			limit := 3
			if b.label == "hop4" {
				limit = 4
			}
			if step < limit {
				writeRedirect(w, http.StatusFound, redirectBody, "/hop/"+strconv.Itoa(step+1))
				return
			}
			writeAnswer(w, msg, b)
		case "canonre":
			switch path {
			case "/b/c%2E%2F%2F/":
				writeRedirect(w, http.StatusFound, redirectBody, "/b/x/../d%2f")
			case "/b/d%2F":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "canonloop":
			switch path {
			case "/b/c%2E%2F%2F/":
				writeRedirect(w, http.StatusFound, redirectBody, "/b/x/../c%2e%2f%2F/")
			default:
				notFound()
			}
		case "hexloop":
			switch path {
			case "/x/%2E%2E/y":
				writeRedirect(w, http.StatusFound, redirectBody, "/x/%2E%2E/y")
			default:
				notFound()
			}
		case "defaultloop":
			switch path {
			case "/dns-query":
				writeRedirect(w, http.StatusFound, redirectBody, "/")
			default:
				notFound()
			}
		case "slashnonloop":
			switch path {
			case "/dns-query":
				writeRedirect(w, http.StatusFound, redirectBody, "/dns-query/")
			case "/dns-query/":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "abloop":
			switch path {
			case "/a":
				writeRedirect(w, http.StatusFound, redirectBody, "/b")
			case "/b":
				writeRedirect(w, http.StatusFound, redirectBody, "/a")
			default:
				notFound()
			}
		case "slowhop":
			switch path {
			case "/start":
				started := time.Now()
				timer := time.NewTimer(2200 * time.Millisecond)
				select {
				case <-r.Context().Done():
					if !timer.Stop() {
						<-timer.C
					}
					l.event(map[string]any{"event": "followup_slow_aborted", "name": b.name, "qid": msg.ID, "phase": "hop1", "elapsed_ms": time.Since(started).Milliseconds(), "reason": r.Context().Err().Error()})
					return
				case <-timer.C:
				}
				writeRedirect(w, http.StatusFound, redirectBody, "/slow")
			case "/slow":
				started := time.Now()
				<-r.Context().Done()
				l.event(map[string]any{"event": "followup_slow_aborted", "name": b.name, "qid": msg.ID, "phase": "hop2", "elapsed_ms": time.Since(started).Milliseconds(), "reason": r.Context().Err().Error()})
			default:
				notFound()
			}
		case "slow":
			started := time.Now()
			timer := time.NewTimer(5 * time.Second)
			select {
			case <-r.Context().Done():
				if !timer.Stop() {
					<-timer.C
				}
				l.event(map[string]any{"event": "followup_slow_aborted", "name": b.name, "qid": msg.ID, "elapsed_ms": time.Since(started).Milliseconds(), "reason": r.Context().Err().Error()})
				return
			case <-timer.C:
				l.event(map[string]any{"event": "followup_slow_completed", "name": b.name, "qid": msg.ID, "elapsed_ms": time.Since(started).Milliseconds()})
			}
			writeAnswer(w, msg, b)
		case "crosshost":
			switch path {
			case "/dns-query":
				writeRedirect(w, http.StatusFound, redirectBody, "https://redirect-v2.r16i3d.test:8451/final")
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "crossip":
			switch path {
			case "/dns-query":
				writeRedirect(w, http.StatusFound, redirectBody, "https://172.31.77.20:8451/final")
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "sameorigin", "diffport", "diffhost", "crosshostpath":
			location := map[string]string{
				"sameorigin":    "/final",
				"diffport":      "https://172.31.77.20:8451/final",
				"diffhost":      "https://redirect-v2.r16i3d.test:8451/final",
				"crosshostpath": "https://redirect-v2.r16i3d.test:8451/final",
			}[b.label]
			switch path {
			case "/start":
				writeRedirect(w, http.StatusFound, redirectBody, location)
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "redirbigbody":
			switch path {
			case "/start":
				w.Header().Set("Location", "/final")
				w.WriteHeader(http.StatusFound)
				flusher, _ := w.(http.Flusher)
				chunk := bytes.Repeat([]byte("r"), 16<<10)
				const chunks = 128
				written := 0
				complete := true
				for i := 0; i < chunks; i++ {
					n, err := w.Write(chunk)
					written += n
					if err != nil {
						complete = false
						break
					}
					if flusher != nil {
						flusher.Flush()
					}
				}
				l.event(map[string]any{
					"event": "followup_redirect_body", "name": b.name, "behavior": b.label,
					"bytes_written": written, "total_bytes": chunks * (16 << 10), "complete": complete,
				})
			case "/final":
				writeAnswer(w, msg, b)
			default:
				notFound()
			}
		case "redirbadmulti":
			writeRedirect(w, http.StatusFound, redirectBody,
				"https://canary-r16i3d.invalid/one?token=canary-location-query", "https://canary-r16i3d.invalid/two")
		case "redircanary":
			writeRedirect(w, http.StatusFound, redirectBody,
				"https://canary-r16i3d.invalid/canary-path?token=canary-location-query",
				"https://canary-r16i3d.invalid/two")
		case "redirbadmissing":
			writeRedirect(w, http.StatusFound, redirectBody)
		case "redirbadempty":
			writeRedirect(w, http.StatusFound, redirectBody, "")
		case "redirbadspace":
			writeRedirect(w, http.StatusFound, redirectBody, "   ")
		case "redirbadhttp":
			writeRedirect(w, http.StatusFound, redirectBody, "http://resolver-v2.r16i3d.test:8450/final")
		case "redirbadhttpsupper":
			writeRedirect(w, http.StatusFound, redirectBody, "HTTPS://resolver-v2.r16i3d.test:8450/final")
		case "redirbadquery":
			writeRedirect(w, http.StatusFound, redirectBody, "/final?x=1")
		case "redirbademptyquery":
			writeRedirect(w, http.StatusFound, redirectBody, "/final?")
		case "redirbadfragment":
			writeRedirect(w, http.StatusFound, redirectBody, "/final#frag")
		case "redirbademptyfragment":
			writeRedirect(w, http.StatusFound, redirectBody, "/final#")
		case "redirbaduserinfo":
			writeRedirect(w, http.StatusFound, redirectBody, "https://user:pass@resolver-v2.r16i3d.test:8450/final")
		case "redirbadip":
			writeRedirect(w, http.StatusFound, redirectBody, "https://127.0.0.1:8450/final")
		case "redirbadport":
			writeRedirect(w, http.StatusFound, redirectBody, "https://resolver-v2.r16i3d.test:0/final")
		case "redirbadnumeric":
			writeRedirect(w, http.StatusFound, redirectBody, "https://1234/final")
		case "redirbadhostname":
			writeRedirect(w, http.StatusFound, redirectBody, "https://bad_name.example/final")
		case "redirbadbackslash":
			writeRedirect(w, http.StatusFound, redirectBody, "/final\\evil")
		case "redirfailstatus":
			switch path {
			case "/start":
				writeRedirect(w, http.StatusFound, redirectBody, "/fail")
			case "/fail":
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("fixture target error"))
			default:
				notFound()
			}
		case "redirtlsbad":
			switch path {
			case "/start":
				writeRedirect(w, http.StatusFound, redirectBody, "https://tlsfail-v2.r16i3d.test:8444/final")
			default:
				notFound()
			}
		case "redirbadstatus300":
			writeRedirect(w, http.StatusMultipleChoices, redirectBody, "/final")
		default:
			writeAnswer(w, msg, b)
		}
	})
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	srv := &http.Server{
		Addr:    addr,
		Handler: handler,
		TLSConfig: &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{cert},
			GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				l.event(map[string]any{
					"event": "followup_tls_handshake", "sni": hello.ServerName,
					"remote": hello.Conn.RemoteAddr().String(),
					"local":  hello.Conn.LocalAddr().String(),
				})
				return nil, nil
			},
		},
		Protocols: protocols,
		ErrorLog:  log.New(io.Discard, "", 0),
	}
	l.event(map[string]any{"event": "followup_listen", "addr": addr})
	return srv.ListenAndServeTLS(certFile, keyFile)
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: fixture doh|doh-follow|doh-goaway|doh-refused|socks|dot [flags]")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	addr := fs.String("addr", ":8443", "listen address")
	cert := fs.String("cert", "", "TLS certificate")
	key := fs.String("key", "", "TLS key")
	logPath := fs.String("log", "/work/logs/fixture.log", "JSONL log")
	denyIPv6 := fs.Bool("deny-ipv6", false, "SOCKS mode: fail CONNECT to IPv6 targets")
	mapRaw := fs.String("map", "", "SOCKS mode: comma-separated host:port=dial-target overrides")
	_ = fs.Parse(os.Args[2:])

	l := &logger{path: *logPath}
	st := &serverState{log: l}
	var err error
	switch cmd {
	case "doh":
		err = runDoH(l, st, *addr, *cert, *key)
	case "doh-follow":
		err = runDoHFollow(l, *addr, *cert, *key)
	case "doh-goaway":
		err = runDoHGoAway(l, *addr, *cert, *key)
	case "doh-refused":
		err = runDoHRefused(l, *addr, *cert, *key)
	case "socks":
		err = runSocks(l, *addr, *denyIPv6, parseSocksMap(*mapRaw))
	case "dot":
		err = runDoT(l, st, *addr, *cert, *key)
	default:
		log.Fatalf("unknown fixture command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}
