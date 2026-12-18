// R16-I-2 disposable DNS fixture. It is not product code.
//
// Subcommands:
//   - doh: RFC 8484 DoH server over TLS (HTTP/2 or HTTP/1.1), answering with
//     synthetic data and logging test-only query metadata.
//   - doh-goaway: TLS/HTTP/2 listener that sends GOAWAY before answering, to
//     test that the forwarder does not automatically retry one query.
//   - dot: DNS-over-TLS server (RFC 7858 framing, ALPN "dot").
//
// Query-name labels select test behavior (nx, nodata, large, truncate,
// wrongid, wrongq, badonce, slow, redir, badtype, status500, ipNNN).
package main

import (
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
func (s *serverState) specialResponse(kind string, msg dnsmessage.Message, b behavior) (body []byte, status int, ctype, location string) {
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
		time.Sleep(5 * time.Second)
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
		resp, status, ctype, location := st.specialResponse("doh", msg, b)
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
			_ = tc.SetDeadline(time.Now().Add(3 * time.Second))
			if err := tc.Handshake(); err != nil {
				l.event(map[string]any{"event": "doh_goaway_handshake_error", "remote": tc.RemoteAddr().String()})
				return
			}
			state := tc.ConnectionState()
			l.event(map[string]any{"event": "doh_goaway_conn", "remote": tc.RemoteAddr().String(), "alpn": state.NegotiatedProtocol})
			// Empty server SETTINGS frame, then GOAWAY(last-stream-id=0, NO_ERROR).
			settings := []byte{0, 0, 0, 4, 0, 0, 0, 0, 0}
			goaway := []byte{0, 0, 8, 7, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
			_, _ = tc.Write(append(settings, goaway...))
			time.Sleep(150 * time.Millisecond)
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
				resp, _, _, _ := st.specialResponse("dot", msg, b)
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

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: fixture doh|doh-goaway|dot [flags]")
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	addr := fs.String("addr", ":8443", "listen address")
	cert := fs.String("cert", "", "TLS certificate")
	key := fs.String("key", "", "TLS key")
	logPath := fs.String("log", "/work/logs/fixture.log", "JSONL log")
	_ = fs.Parse(os.Args[2:])

	l := &logger{path: *logPath}
	st := &serverState{log: l}
	var err error
	switch cmd {
	case "doh":
		err = runDoH(l, st, *addr, *cert, *key)
	case "doh-goaway":
		err = runDoHGoAway(l, *addr, *cert, *key)
	case "dot":
		err = runDoT(l, st, *addr, *cert, *key)
	default:
		log.Fatalf("unknown fixture command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}
