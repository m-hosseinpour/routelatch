package acceptance

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// This test drives Shadowsocks and VMess UDP through the shipped binary and the
// real pinned core. Destinations are loopback-local only: an echo peer bound to
// a non-loopback local address proves the pool path is not treated as a local
// exception, and a static exit DNS mapping keeps the destination domain intact.
// It also seeds TCP health with a real CONNECT and asserts UDP leaves the TCP
// samples, EWMA, selection and pool rerank untouched (D58 as amended
// 2026-12-06, R43-2).

func nonLoopbackIPv4(t *testing.T) net.IP {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatalf("interface addresses: %v", err)
	}
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			continue
		}
		return append(net.IP(nil), ip...)
	}
	t.Skip("no non-loopback IPv4 address to exercise the pool UDP path")
	return nil
}

func startUDPEchoIP(t *testing.T, ip net.IP) (uint16, *atomic.Int64) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
	if err != nil {
		t.Fatalf("udp echo listen on %s: %v", ip, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var hits atomic.Int64
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			hits.Add(1)
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return uint16(conn.LocalAddr().(*net.UDPAddr).Port), &hits
}

func startTCPEchoIP(t *testing.T, ip net.IP) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
	if err != nil {
		t.Fatalf("tcp echo listen on %s: %v", ip, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(c, c)
				_ = c.Close()
			}()
		}
	}()
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

// udpAssociateThrough performs a SOCKS5 UDP ASSOCIATE and returns the control
// connection, the UDP client socket and the concrete relay address.
func udpAssociateThrough(t *testing.T, proxyAddr string) (net.Conn, *net.UDPConn, *net.UDPAddr) {
	t.Helper()
	control, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("control dial: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	_ = control.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := control.Write([]byte{5, 1, 0}); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	br := bufio.NewReader(control)
	var greet [2]byte
	if _, err := io.ReadFull(br, greet[:]); err != nil {
		t.Fatalf("greeting reply: %v", err)
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("UDP ASSOCIATE: %v", err)
	}
	var head [4]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		t.Fatalf("associate reply: %v", err)
	}
	if head[0] != 5 || head[1] != 0 {
		t.Fatalf("UDP ASSOCIATE reply = %v", head)
	}
	host, port, err := readSocksAddr(br, head[3])
	if err != nil {
		t.Fatalf("associate address: %v", err)
	}
	relay, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		t.Fatalf("relay address %s:%d: %v", host, port, err)
	}
	client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("udp client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	_ = control.SetDeadline(time.Time{})
	return control, client, relay
}

func socksUDPHeader(host string, port uint16) []byte {
	out := []byte{0, 0, 0}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			out = append(out, 0x01)
			out = append(out, ip4...)
		} else {
			out = append(out, 0x04)
			out = append(out, ip.To16()...)
		}
	} else {
		out = append(out, 0x03, byte(len(host)))
		out = append(out, host...)
	}
	return binary.BigEndian.AppendUint16(out, port)
}

func readUDPRelay(t *testing.T, client *net.UDPConn, timeout time.Duration) ([]byte, error) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 64<<10)
	n, _, err := client.ReadFromUDP(buf)
	if err != nil {
		return nil, err
	}
	raw := buf[:n]
	if len(raw) < 4 || raw[2] != 0 {
		return nil, fmt.Errorf("malformed relay datagram: %v", raw[:min(len(raw), 16)])
	}
	off := 4
	switch raw[3] {
	case 0x01:
		off += 4
	case 0x04:
		off += 16
	case 0x03:
		if len(raw) < 5 {
			return nil, fmt.Errorf("truncated domain relay datagram")
		}
		off += 1 + int(raw[4])
	default:
		return nil, fmt.Errorf("unknown relay ATYP %#x", raw[3])
	}
	off += 2
	if off > len(raw) {
		return nil, fmt.Errorf("truncated relay header")
	}
	return raw[off:], nil
}

func stateHealth(t *testing.T, dir string) []contract.ExitHealth {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	var st contract.State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	return st.Health
}

func healthFor(t *testing.T, dir string, exit string) (contract.ExitHealth, bool) {
	t.Helper()
	for _, h := range stateHealth(t, dir) {
		if string(h.Exit) == exit {
			return h, true
		}
	}
	return contract.ExitHealth{}, false
}

func rerankSignature(t *testing.T, data map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"after":  data["selected_after"],
		"skip":   data["skipped"],
		"policy": data["policy_version"],
	})
	if err != nil {
		t.Fatalf("marshal rerank: %v", err)
	}
	return string(raw)
}

func TestSSVMessUDPThroughPinnedCore(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "r43-2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}

	ip := nonLoopbackIPv4(t)
	udpPort, udpHits := startUDPEchoIP(t, ip)
	tcpPort := startTCPEchoIP(t, ip)
	canary := "rl-udp-" + randomHex(t, 8) + ".rl.test"
	hosts := map[string]string{canary: ip.String()}
	allow := []string{ip.String() + "/32"}

	ssPassword := "ss-udp-pw-" + randomHex(t, 8)
	ssPort := freePort(t)
	ssExit := startExit(t, exitSpec{
		Protocol: "shadowsocks", Port: int(ssPort), Method: "aes-128-gcm",
		Password: ssPassword, Hosts: hosts, AllowIPs: allow,
	})
	vmessUUID := randomUUID(t)
	vmessPort := freePort(t)
	vmessExit := startExit(t, exitSpec{
		Protocol: "vmess", Port: int(vmessPort), UUID: vmessUUID, Hosts: hosts, AllowIPs: allow,
	})

	svc := startService(t, env, dir, serviceConfig{UDPMode: "on-block"})
	t.Cleanup(func() { _ = svc.stop() })

	ssLink := fmt.Sprintf("ss://%s@127.0.0.1:%d#r43-2-ss", base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:"+ssPassword)), ssPort)
	ssImport := svc.mustOK("import", "link", ssLink).mapData(t)["records"].(map[string]any)
	if num(ssImport["valid"]) != 1 {
		t.Fatalf("SS import = %+v", ssImport)
	}
	vmessRaw := fmt.Sprintf(`{"v":"2","ps":"r43-2-vmess","add":"127.0.0.1","port":"%d","id":"%s","aid":"0","scy":"auto","net":"tcp","type":"none"}`, vmessPort, vmessUUID)
	vmessImport := svc.mustOK("import", "link", "vmess://"+base64.StdEncoding.EncodeToString([]byte(vmessRaw))).mapData(t)["records"].(map[string]any)
	if num(vmessImport["valid"]) != 1 {
		t.Fatalf("VMess import = %+v", vmessImport)
	}

	// All-proxy keeps the destination free of an approved rule, so the canary
	// must never be persisted; the pool still carries it.
	svc.mustOK("mode", "all-proxy")

	var ids = map[string]string{}
	for _, row := range svc.mustOK("pool", "list").list(t, "records") {
		switch str(row["protocol"]) {
		case "shadowsocks":
			ids["shadowsocks"] = str(row["id"])
		case "vmess":
			ids["vmess"] = str(row["id"])
		}
	}
	if ids["shadowsocks"] == "" || ids["vmess"] == "" {
		t.Fatalf("record ids = %+v", ids)
	}

	checkUDP := func(label string) {
		t.Helper()
		control, client, relay := udpAssociateThrough(t, svc.socksAddr)
		defer control.Close()
		payload := make([]byte, 1400)
		for i := range payload {
			payload[i] = byte(i*17 + len(label))
		}
		packet := append(socksUDPHeader(canary, udpPort), payload...)
		if _, err := client.WriteToUDP(packet, relay); err != nil {
			t.Fatalf("%s: send datagram: %v", label, err)
		}
		got, err := readUDPRelay(t, client, 10*time.Second)
		if err != nil {
			status := svc.mustOK("status").mapData(t)
			t.Fatalf("%s: UDP relay: %v; counters=%v hits=%d logs=%s exits=%s|%s", label, err, status["udp_counters"], udpHits.Load(),
				svc.stdout.String()+svc.stderr.String(), ssExit.Logs(), vmessExit.Logs())
		}
		if string(got) != string(payload) {
			t.Fatalf("%s: echo %d bytes, want %d", label, len(got), len(payload))
		}
	}

	for _, protocol := range []string{"shadowsocks", "vmess"} {
		id := ids[protocol]
		svc.mustOK("pool", "select", id)

		conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("%s:%d", canary, tcpPort))
		if err != nil || code != 200 {
			t.Fatalf("%s TCP CONNECT = %d/%v", protocol, code, err)
		}
		if got, err := tunnelEcho(t, conn, br, "health-"+protocol); err != nil || got != "health-"+protocol {
			t.Fatalf("%s TCP echo = %q/%v", protocol, got, err)
		}
		_ = conn.Close()
		if !waitFor(5*time.Second, func() bool {
			h, ok := healthFor(t, dir, id)
			return ok && h.Samples > 0 && h.EWMALatencyMS > 0 && h.Status == contract.HealthHealthy
		}) {
			h, _ := healthFor(t, dir, id)
			t.Fatalf("%s TCP health not recorded: %+v", protocol, h)
		}
		before, _ := healthFor(t, dir, id)
		rerankBefore := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))

		checkUDP(protocol)

		after, _ := healthFor(t, dir, id)
		if before != after {
			t.Fatalf("%s UDP changed TCP health: before=%+v after=%+v", protocol, before, after)
		}
		rerankAfter := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))
		if rerankBefore != rerankAfter {
			t.Fatalf("%s UDP changed rerank: before=%s after=%s", protocol, rerankBefore, rerankAfter)
		}
		r.pass("R43-2", "%s UDP echo carried; TCP samples/EWMA/selection and pool rerank unchanged", protocol)
	}

	// Automatic selection follows the same selector: UDP must not change it.
	svc.mustOK("pool", "select", "auto")
	autoBefore := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))
	healthBefore := stateHealth(t, dir)
	checkUDP("auto")
	healthAfter := stateHealth(t, dir)
	autoAfter := rerankSignature(t, svc.mustOK("pool", "rerank").mapData(t))
	if autoAfter != autoBefore {
		t.Fatalf("automatic selection changed after UDP: before=%s after=%s", autoBefore, autoAfter)
	}
	if fmt.Sprint(healthBefore) != fmt.Sprint(healthAfter) {
		t.Fatalf("automatic UDP changed TCP health: before=%v after=%v", healthBefore, healthAfter)
	}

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
	r.pass("R43-2", "UDP destination canary absent from status, warnings, logs and state (D21)")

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
