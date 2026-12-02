package acceptance

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestShadowsocksVMessPeers proves both new protocols end to end over the real
// pinned core: a loopback exit accepts the protocol, the product imports a
// share link, a CONNECT reaches the destination exactly once, and the body
// comes back over the tunnel (D58, R32).
func TestShadowsocksVMessPeers(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "ss-vmess")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}

	dest := newHTTPPeer(t, "r32-ss-vmess-body")
	destHost := "ss-vmess-dest.rl.test"
	hosts := map[string]string{destHost: "127.0.0.1"}

	ssPassword := "ss-pw-" + randomHex(t, 8)
	ssPort := freePort(t)
	startExit(t, exitSpec{
		Protocol: "shadowsocks", Port: int(ssPort), Method: "aes-128-gcm",
		Password: ssPassword, Hosts: hosts,
	})
	vmessUUID := randomUUID(t)
	vmessPort := freePort(t)
	vmessExit := startExit(t, exitSpec{
		Protocol: "vmess", Port: int(vmessPort), UUID: vmessUUID, Hosts: hosts,
	})

	svc := startService(t, env, dir, serviceConfig{})
	t.Cleanup(func() { _ = svc.stop() })
	svc.mustOK("rules", "add", "--kind", "domain", destHost)

	checkTunnel := func(label string, before int64) {
		t.Helper()
		rows := svc.mustOK("pool", "list").list(t, "records")
		row := findRow(rows, "display_name", label)
		if row == nil {
			r.fail("R32", "%s: imported record not found in pool", label)
			t.FailNow()
		}
		svc.mustOK("pool", "select", str(row["id"]))
		conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("%s:%d", destHost, dest.port()))
		if conn != nil {
			defer conn.Close()
		}
		if err != nil || code != 200 {
			r.fail("R32", "%s: CONNECT code=%d err=%v", label, code, err)
			t.FailNow()
		}
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		if _, err := io.WriteString(conn, "GET /r32 HTTP/1.1\r\nHost: "+destHost+"\r\nConnection: close\r\n\r\n"); err != nil {
			r.fail("R32", "%s: write request: %v", label, err)
			t.FailNow()
		}
		req, _ := http.NewRequest("GET", "http://"+destHost+"/", nil)
		resp, err := http.ReadResponse(br, req)
		if err != nil {
			r.fail("R32", "%s: read response: %v", label, err)
			t.FailNow()
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			r.fail("R32", "%s: read body: %v", label, err)
			t.FailNow()
		}
		if resp.StatusCode != http.StatusMultiStatus || string(body) != dest.body {
			r.fail("R32", "%s: tunnel status=%d body=%q, want 207/%q", label, resp.StatusCode, string(body), dest.body)
			t.FailNow()
		}
		if got := dest.requests.Load(); got != before+1 {
			r.fail("R32", "%s: destination requests=%d, want %d", label, got, before+1)
			t.FailNow()
		}
		r.pass("R32", "%s: imported share link, pool select and CONNECT delivered %d body bytes with exactly 1 new destination request", label, len(body))
	}

	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:" + ssPassword))
	ssLink := fmt.Sprintf("ss://%s@127.0.0.1:%d#r32-ss", ssUser, ssPort)
	imp := svc.mustOK("import", "link", ssLink).mapData(t)["records"].(map[string]any)
	if num(imp["valid"]) != 1 || num(imp["invalid"]) != 0 || num(imp["unsupported"]) != 0 {
		r.fail("R32", "SS import counts=%+v, want 1/0/0", imp)
		t.FailNow()
	}
	checkTunnel("r32-ss", 0)

	vmessRaw := fmt.Sprintf(`{"v":"2","ps":"r32-vmess","add":"127.0.0.1","port":"%d","id":"%s","aid":"0","scy":"auto","net":"tcp","type":"none"}`, vmessPort, vmessUUID)
	vmessLink := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessRaw))
	imp = svc.mustOK("import", "link", vmessLink).mapData(t)["records"].(map[string]any)
	if num(imp["valid"]) != 1 || num(imp["invalid"]) != 0 || num(imp["unsupported"]) != 0 {
		r.fail("R32", "VMess import counts=%+v, want 1/0/0 (exit logs: %s)", imp, vmessExit.Logs())
		t.FailNow()
	}
	checkTunnel("r32-vmess", 1)
}
