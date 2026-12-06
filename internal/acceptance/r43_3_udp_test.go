package acceptance

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// TestXHTTPUDPThroughPinnedCore drives the shipped binary and the real pinned
// core over XHTTP for both VLESS and Trojan: H2/TLS and H3/QUIC. The destination
// echo is bound to a non-loopback local address so the pool path is not treated
// as a local exception, and a static exit DNS mapping keeps the destination
// domain intact. TCP health is seeded with a real CONNECT, then UDP must leave
// samples, EWMA, selection and pool rerank untouched (R43-3).

func freeUDPPortAcceptance(t *testing.T) uint16 {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("free udp port: %v", err)
	}
	defer conn.Close()
	return uint16(conn.LocalAddr().(*net.UDPAddr).Port)
}

func TestXHTTPUDPThroughPinnedCore(t *testing.T) {
	cells := []struct {
		name     string
		protocol string
		security string
		alpn     string
		h3       bool
	}{
		{"vless-h2", "vless", "tls", "h2", false},
		{"trojan-h2", "trojan", "tls", "h2", false},
		{"vless-h3", "vless", "tls", "h3", true},
		{"trojan-h3", "trojan", "tls", "h3", true},
		{"vless-reality-h2", "vless", "reality", "", false},
		{"trojan-reality-h2", "trojan", "reality", "", false},
	}
	for _, cell := range cells {
		t.Run(cell.name, func(t *testing.T) {
			runXHTTPUDPCell(t, cell.protocol, cell.security, cell.alpn, cell.h3)
		})
	}
}

func runXHTTPUDPCell(t *testing.T, protocol, security, alpn string, h3 bool) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "r43-3")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	label := protocol + "/" + security
	if alpn != "" {
		label += "/" + alpn
	}

	ip := nonLoopbackIPv4(t)
	udpPort, udpHits := startUDPEchoIP(t, ip)
	tcpPort := startTCPEchoIP(t, ip)
	canary := "rl-xhttp-" + randomHex(t, 8) + ".rl.test"
	hosts := map[string]string{canary: ip.String()}
	allow := []string{ip.String() + "/32"}

	certName := "xhttp.rl.test"
	var certPath, keyPath, pin string
	var realityPublic string
	secret := randomUUID(t)
	port := freePort(t)
	if h3 {
		port = freeUDPPortAcceptance(t)
	}
	spec := exitSpec{
		Protocol: protocol, Port: int(port), Hosts: hosts, AllowIPs: allow,
		Transport: "xhttp", Path: "/r43-3",
	}
	if security == "reality" {
		certName = "cover.rl.test"
		realityPrivate, publicKey := realityKeypair(t)
		realityPublic = publicKey
		spec.RealityDest = newRealityCover(t, certName)
		spec.RealityServerName = certName
		spec.RealityPrivateKey = realityPrivate
		spec.RealityShortIDs = []string{"ab12"}
	} else {
		certPath, keyPath, pin = selfSignedPin(t, certName)
		spec.TLSCertFile, spec.TLSKeyFile, spec.ALPN = certPath, keyPath, []string{alpn}
	}
	if protocol == "vless" {
		spec.UUID = secret
	} else {
		spec.Password = secret
	}
	exit := startExit(t, spec)

	svc := startService(t, env, dir, serviceConfig{UDPMode: "on-block"})
	t.Cleanup(func() { _ = svc.stop() })

	q := url.Values{}
	q.Set("encryption", "none")
	q.Set("security", security)
	q.Set("type", "xhttp")
	q.Set("sni", certName)
	q.Set("path", "/r43-3")
	q.Set("mode", "auto")
	if security == "reality" {
		q.Set("fp", "chrome")
		q.Set("pbk", realityPublic)
		q.Set("sid", "ab12")
		q.Set("spx", "/")
	} else {
		q.Set("alpn", alpn)
		q.Set("pinSHA256", pin)
	}
	u := url.URL{
		Scheme:   protocol,
		User:     url.User(secret),
		Host:     "127.0.0.1:" + strconv.Itoa(int(port)),
		RawQuery: q.Encode(),
		Fragment: "r43-3-" + protocol + "-" + alpn,
	}
	link := u.String()

	imported := svc.mustOK("import", "link", link)
	counts, _ := imported.mapData(t)["records"].(map[string]any)
	if num(counts["valid"]) != 1 || num(counts["invalid"]) != 0 || num(counts["unsupported"]) != 0 {
		t.Fatalf("%s import counts=%+v, want 1/0/0 (exit logs: %s)", link, counts, exit.Logs())
	}
	rows := svc.mustOK("pool", "list").list(t, "records")
	if len(rows) != 1 {
		t.Fatalf("import produced %d records, want 1", len(rows))
	}
	id := str(rows[0]["id"])
	svc.mustOK("pool", "select", id)
	svc.mustOK("mode", "all-proxy")

	conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("%s:%d", canary, tcpPort))
	if err != nil || code != 200 {
		t.Fatalf("%s TCP CONNECT = %d/%v (exit logs: %s)", protocol, code, err, exit.Logs())
	}
	if got, err := tunnelEcho(t, conn, br, "health-xhttp"); err != nil || got != "health-xhttp" {
		t.Fatalf("%s TCP echo = %q/%v (exit logs: %s)", protocol, got, err, exit.Logs())
	}
	_ = conn.Close()
	if !waitFor(5*time.Second, func() bool {
		h, ok := healthFor(t, dir, id)
		return ok && h.Samples > 0 && h.EWMALatencyMS > 0 && h.Status == contract.HealthHealthy
	}) {
		h, _ := healthFor(t, dir, id)
		t.Fatalf("%s TCP health not recorded: %+v (exit logs: %s)", protocol, h, exit.Logs())
	}
	before, _ := healthFor(t, dir, id)
	rerankBefore := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))

	control, client, relay := udpAssociateThrough(t, svc.socksAddr)
	defer control.Close()
	payload := make([]byte, 1400)
	for i := range payload {
		payload[i] = byte(i*23 + len(protocol) + len(alpn))
	}
	packet := append(socksUDPHeader(canary, udpPort), payload...)
	if _, err := client.WriteToUDP(packet, relay); err != nil {
		t.Fatalf("%s: send datagram: %v", protocol, err)
	}
	got, err := readUDPRelay(t, client, 10*time.Second)
	if err != nil {
		status := svc.mustOK("status").mapData(t)
		t.Fatalf("%s UDP relay: %v; counters=%v hits=%d logs=%s|%s", label, err,
			status["udp_counters"], udpHits.Load(), svc.stdout.String()+svc.stderr.String(), exit.Logs())
	}
	if string(got) != string(payload) {
		t.Fatalf("%s echo %d bytes, want %d", label, len(got), len(payload))
	}

	after, _ := healthFor(t, dir, id)
	if before != after {
		t.Fatalf("%s UDP changed TCP health: before=%+v after=%+v", label, before, after)
	}
	rerankAfter := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))
	if rerankBefore != rerankAfter {
		t.Fatalf("%s UDP changed rerank: before=%s after=%s", label, rerankBefore, rerankAfter)
	}
	r.pass("R43-3", "%s UDP echo carried; TCP samples/EWMA/selection and pool rerank unchanged", label)

	// D21: the canary destination is in no public surface or persisted file.
	surfaces := []string{
		svc.stdout.String(), svc.stderr.String(),
		svc.mustOK("status").stdout,
		svc.mustOK("pool", "list").stdout,
		svc.mustOK("rules", "list").stdout,
	}
	surfaces = append(surfaces, svc.outputs...)
	for _, name := range []string{"state.json", "state.json.bak"} {
		if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			surfaces = append(surfaces, string(raw))
		}
	}
	for _, surface := range surfaces {
		if strings.Contains(surface, canary) {
			t.Fatalf("D21: the UDP destination reached a public surface: %s", canary)
		}
	}
	r.pass("R43-3", "%s UDP destination canary absent from status, warnings, logs and state (D21)", label)

	status := svc.mustOK("status").mapData(t)
	if counters, ok := status["udp_counters"].(map[string]any); ok {
		for _, counter := range []string{"blocked_pool", "blocked_capability", "blocked_payload"} {
			if num(counters[counter]) != 0 {
				t.Fatalf("successful UDP moved %s to %d", counter, num(counters[counter]))
			}
		}
	} else {
		t.Fatalf("status has no udp_counters object: %+v", status)
	}
}
