package acceptance

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// TestRealityPeer proves a REALITY link end to end: the pinned core exits over
// REALITY (not TLS), the product imports the public key/shortId, and a CONNECT
// reaches a loopback destination exactly once. The cover server only supplies
// the certificate the REALITY handshake steals; the destination is separate.
func TestRealityPeer(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "reality")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}

	dest := newHTTPPeer(t, "r31-reality-body")
	destHost := "reality-dest.rl.test"
	coverAddr := newRealityCover(t, "cover.rl.test")
	privateKey, publicKey := realityKeypair(t)
	uuid := randomUUID(t)
	exitPort := freePort(t)

	exit := startExit(t, exitSpec{
		Protocol: "vless", Port: int(exitPort), UUID: uuid,
		Hosts:             map[string]string{destHost: "127.0.0.1"},
		RealityDest:       coverAddr,
		RealityServerName: "cover.rl.test",
		RealityPrivateKey: privateKey,
		RealityShortIDs:   []string{"ab12"},
	})

	svc := startService(t, env, dir, serviceConfig{})
	t.Cleanup(func() { _ = svc.stop() })
	svc.mustOK("rules", "add", "--kind", "domain", destHost)

	q := url.Values{}
	q.Set("encryption", "none")
	q.Set("security", "reality")
	q.Set("type", "tcp")
	q.Set("sni", "cover.rl.test")
	q.Set("fp", "chrome")
	q.Set("pbk", publicKey)
	q.Set("sid", "ab12")
	q.Set("spx", "/")
	u := url.URL{
		Scheme:   "vless",
		User:     url.User(uuid),
		Host:     "127.0.0.1:" + strconv.Itoa(int(exitPort)),
		RawQuery: q.Encode(),
		Fragment: "r31-reality",
	}
	link := u.String()

	imported := svc.mustOK("import", "link", link)
	counts, _ := imported.mapData(t)["records"].(map[string]any)
	if num(counts["valid"]) != 1 || num(counts["invalid"]) != 0 || num(counts["unsupported"]) != 0 {
		r.fail("R31", "REALITY link import counts=%+v, want 1/0/0", counts)
		t.FailNow()
	}
	rows := svc.mustOK("pool", "list").list(t, "records")
	if len(rows) != 1 {
		r.fail("R31", "REALITY import produced %d records, want 1", len(rows))
		t.FailNow()
	}
	if got := str(rows[0]["security"]); got != "reality" {
		r.fail("R31", "record security=%q, want reality", got)
		t.FailNow()
	}
	goodID := str(rows[0]["id"])
	svc.mustOK("pool", "select", goodID)

	conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("%s:%d", destHost, dest.port()))
	if conn != nil {
		defer conn.Close()
	}
	if err != nil || code != 200 {
		r.fail("R31", "CONNECT code=%d err=%v (exit logs: %s)", code, err, exit.Logs())
		t.FailNow()
	}
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(conn, "GET /r31 HTTP/1.1\r\nHost: "+destHost+"\r\nConnection: close\r\n\r\n"); err != nil {
		r.fail("R31", "write request over REALITY: %v (exit logs: %s)", err, exit.Logs())
		t.FailNow()
	}
	req, _ := http.NewRequest("GET", "http://"+destHost+"/", nil)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		r.fail("R31", "read response over REALITY: %v (exit logs: %s)", err, exit.Logs())
		t.FailNow()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		r.fail("R31", "read body over REALITY: %v (exit logs: %s)", err, exit.Logs())
		t.FailNow()
	}
	if resp.StatusCode != http.StatusMultiStatus || string(body) != dest.body {
		r.fail("R31", "REALITY tunnel status=%d body=%q, want 207/%q (exit logs: %s)",
			resp.StatusCode, string(body), dest.body, exit.Logs())
		t.FailNow()
	}
	if got := dest.requests.Load(); got != 1 {
		r.fail("R31", "REALITY tunnel delivered %d destination requests, want exactly 1", got)
		t.FailNow()
	}
	r.pass("R31", "REALITY: link imported, rule + pool select, CONNECT delivered %d body bytes to %s with exactly 1 destination request",
		len(body), destHost)

	// A wrong public key must not reach the destination. CONNECT itself is
	// lazy in the core, so the assertion is measured at the destination.
	wrongQuery := url.Values{}
	for key, values := range q {
		wrongQuery[key] = append([]string(nil), values...)
	}
	wrongBytes, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil {
		t.Fatalf("decode REALITY public key: %v", err)
	}
	wrongBytes[0] ^= 0x01
	wrongPublicKey := base64.RawURLEncoding.EncodeToString(wrongBytes)
	if wrongPublicKey == publicKey {
		t.Fatal("the negative case did not change the REALITY public key")
	}
	wrongQuery.Set("pbk", wrongPublicKey)
	wrongLink := url.URL{
		Scheme:   "vless",
		User:     url.User(uuid),
		Host:     "127.0.0.1:" + strconv.Itoa(int(exitPort)),
		RawQuery: wrongQuery.Encode(),
		Fragment: "r31-reality-wrong-key",
	}
	svc.mustOK("import", "link", wrongLink.String())
	rows = svc.mustOK("pool", "list").list(t, "records")
	if len(rows) != 2 {
		r.fail("R31", "wrong-key import produced %d records, want 2", len(rows))
		t.FailNow()
	}
	var wrongID string
	for _, row := range rows {
		if id := str(row["id"]); id != goodID {
			wrongID = id
		}
	}
	svc.mustOK("pool", "select", wrongID)
	before := dest.requests.Load()
	badConn, badBR, badCode, badErr := connectHTTP(t, svc.httpAddr, fmt.Sprintf("%s:%d", destHost, dest.port()))
	if badConn != nil {
		defer badConn.Close()
	}
	if badErr == nil && badCode == 200 {
		_ = badConn.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.WriteString(badConn, "GET /wrong-key HTTP/1.1\r\nHost: "+destHost+"\r\nConnection: close\r\n\r\n")
		if resp, err := http.ReadResponse(badBR, req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
	}
	if got := dest.requests.Load(); got != before {
		r.fail("R31", "a wrong REALITY public key reached the destination (%d new requests)", got-before)
		t.FailNow()
	}
	if _, up := svc.statusNow(); !up {
		r.fail("R31", "the service stopped answering after the wrong-key attempt")
		t.FailNow()
	}
	svc.mustOK("pool", "select", goodID)
	r.pass("R31", "REALITY: a wrong public key delivers no destination data and the service stays up")
}

// newRealityCover is the TLS cover target whose certificate the REALITY server
// presents to the client. It never sees authenticated traffic; it only needs to
// answer a ClientHello.
func newRealityCover(t *testing.T, name string) string {
	t.Helper()
	certPath, keyPath, _ := selfSignedPin(t, name)
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		t.Fatalf("cover certificate: %v", err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"http/1.1"},
	})
	if err != nil {
		t.Fatalf("cover listen: %v", err)
	}
	srv := &http.Server{
		ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func realityKeypair(t *testing.T) (privateKey, publicKey string) {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("reality key: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(key.Bytes()),
		base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
}
