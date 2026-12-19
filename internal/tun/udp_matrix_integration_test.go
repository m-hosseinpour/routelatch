package tun

// This file is the R16-J-3 gated UDP matrix. It runs only inside the
// disposable container described in integration_test.go (RL_TUN_TEST=1,
// RL_TUN_ISOLATED_NETNS=1, root, CAP_NET_ADMIN, /dev/net/tun, iproute2). It
// never touches a host network: the peer, the exit and every sink live in a
// private namespace created here.
//
// The fixture separates the two observable paths by address:
//
//	direct  -> 198.51.100.2:9999 (sink A, bound by the fixture)
//	proxied -> 198.51.102.2:9999 (sink B, the VLESS exit's redirect target)
//
// A datagram that reaches A did not use the engine; a datagram that reaches B
// was carried by the engine through the pool exit. The exit is a child process
// in the fixture namespace, so killing the engine cannot involve it and the
// "engine down" cases are a real process death, not a fake error.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	xcore "github.com/xtls/xray-core/core"
	confserial "github.com/xtls/xray-core/infra/conf/serial"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/egress"
	"routelatch/internal/store"
)

const (
	matrixFlowIP     = "198.51.100.2"
	matrixFlowAddr   = matrixFlowIP + ":9999"
	matrixDNSAddr    = matrixFlowIP + ":53"
	matrixExitIP     = "10.77.1.2"
	matrixRedirectIP = "198.51.102.2"
	matrixDomainIP   = "198.51.104.2"
	matrixDomainAddr = matrixDomainIP + ":8443"
	matrixV6         = "2001:db8:51:100::2"
	matrixV6Addr     = "[" + matrixV6 + "]:9999"
	matrixApproved   = "approved.invalid"
	// The full-cone probe uses an unapproved IP so targeted mode sends it
	// direct, and a reply source the client never contacted.
	matrixFullConeAddr   = "198.51.104.2:9997"
	matrixPeerSourceAddr = "198.51.104.2:9996"
)

// ---- fixture process helpers ----

type sinkBinding struct {
	Tag  string `json:"tag"`
	Addr string `json:"addr"`
}

// TestTunMatrixUDPSink is the fixture sink. It binds every address in
// RL_TUN_SINK_ADDRS and logs one line per datagram with the receive timestamp,
// so the parent can measure first-datagram latency and path, not just
// reachability. It only runs inside the disposable fixture namespace.
func TestTunMatrixUDPSink(t *testing.T) {
	raw := os.Getenv("RL_TUN_SINK_ADDRS")
	if raw == "" {
		t.Skip("UDP matrix sink helper only")
	}
	logPath := os.Getenv("RL_TUN_SINK_LOG")
	var bindings []sinkBinding
	if err := json.Unmarshal([]byte(raw), &bindings); err != nil {
		t.Fatalf("sink bindings: %v", err)
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("sink log: %v", err)
	}
	defer f.Close()
	replyFrom := os.Getenv("RL_TUN_SINK_REPLY_FROM")
	var mu sync.Mutex
	write := func(line string) {
		mu.Lock()
		_, _ = fmt.Fprintln(f, line)
		_ = f.Sync()
		mu.Unlock()
	}
	for _, b := range bindings {
		conn, err := net.ListenPacket("udp", b.Addr)
		if err != nil {
			t.Fatalf("sink bind %s: %v", b.Addr, err)
		}
		defer conn.Close()
		tag := b.Tag
		go func(c net.PacketConn) {
			buf := make([]byte, 4096)
			for {
				n, from, err := c.ReadFrom(buf)
				if err != nil {
					return
				}
				payload := buf[:n]
				sum := sha256.Sum256(payload)
				text := "-"
				if printable(payload) {
					text = string(payload)
				}
				write(fmt.Sprintf("datagram tag=%s ns=%d len=%d sha=%s text=%s",
					tag, time.Now().UnixNano(), n, hex.EncodeToString(sum[:]), text))
				// A full-cone check: answer from an address the client never
				// contacted. A per-destination connected socket drops this
				// reply; a shared association socket delivers it.
				if replyFrom != "" && strings.HasPrefix(text, "fc:") {
					local, lerr := net.ResolveUDPAddr("udp", replyFrom)
					if lerr != nil {
						continue
					}
					remote, ok := from.(*net.UDPAddr)
					if !ok {
						continue
					}
					reply, derr := net.DialUDP("udp", local, remote)
					if derr != nil {
						continue
					}
					_, _ = reply.Write([]byte("fc:reply"))
					_ = reply.Close()
				}
			}
		}(conn)
	}
	write("listening")
	select {}
}

func printable(b []byte) bool {
	if len(b) == 0 || len(b) > 96 {
		return false
	}
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

// TestTunMatrixExit is a real pinned-core VLESS exit in the fixture namespace.
// Its freedom outbound redirects every datagram to sink B, which is what makes
// "came through the exit" observable without logging any destination.
func TestTunMatrixExit(t *testing.T) {
	uuid := os.Getenv("RL_TUN_EXIT_UUID")
	if uuid == "" {
		t.Skip("UDP matrix exit helper only")
	}
	logPath := os.Getenv("RL_TUN_EXIT_LOG")
	redirect := os.Getenv("RL_TUN_EXIT_REDIRECT")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("exit log: %v", err)
	}
	defer f.Close()

	// A port bound in this namespace is free for this namespace; the parent
	// should not guess one from outside.
	probe, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("exit port: %v", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	doc := map[string]any{
		"log": map[string]any{"loglevel": "warning", "access": "none", "error": "none"},
		"inbounds": []any{map[string]any{
			"tag": "in", "listen": "0.0.0.0", "port": port, "protocol": "vless",
			"settings":       map[string]any{"clients": []any{map[string]any{"id": uuid}}, "decryption": "none"},
			"streamSettings": map[string]any{"network": "tcp"},
		}},
		"outbounds": []any{map[string]any{
			"tag": "direct", "protocol": "freedom",
			"settings": map[string]any{"redirect": redirect},
		}},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("exit config: %v", err)
	}
	parsed, err := confserial.LoadJSONConfig(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("exit config parse: %v", err)
	}
	inst, err := xcore.New(parsed)
	if err != nil {
		t.Fatalf("exit core: %v", err)
	}
	if err := inst.Start(); err != nil {
		t.Fatalf("exit start: %v", err)
	}
	fmt.Fprintf(f, "READY %d\n", port)
	_ = f.Sync()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	<-ctx.Done()
	_ = inst.Close()
}

// TestTunEngineUDPMatrixHelper is the real engine in its own process so the
// parent can SIGKILL it while the separate TUN service keeps coverage. It
// serves the documented management socket; the parent drives mode changes and
// reads status.tun through it.
func TestTunEngineUDPMatrixHelper(t *testing.T) {
	if os.Getenv("RL_TUN_ENGINE_UDP_HELPER") != "1" {
		t.Skip("engine UDP matrix helper only")
	}
	dir := os.Getenv("RL_TUN_ENGINE_DATA")
	mgmtPath := os.Getenv("RL_TUN_ENGINE_MGMT")
	tunSocket := os.Getenv("RL_TUN_SOCKET")
	if dir == "" || mgmtPath == "" || tunSocket == "" {
		t.Fatal("engine helper environment is incomplete")
	}
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	svc, err := control.NewService(ctx, control.Options{
		Store: st, Paths: paths, Bypass: egress.NewController(), LogOutput: io.Discard,
		Tun: &Client{Path: tunSocket, Timeout: 20 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("start network: %v", err)
	}
	srv, err := control.NewServer(control.ServerOptions{Path: mgmtPath, Handler: svc, AllowStale: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(ctx); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(os.Stdout, "READY")
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Close()
	_ = svc.StopCoverage(shutdownCtx)
	_ = svc.Close(shutdownCtx)
}

// ---- fixture namespace ----

type udpMatrixPeer struct {
	ns           string
	savedDefault string
	hostLink     string
	peerLink     string
	logPath      string
	exitLog      string
	sink         *exec.Cmd
	exit         *exec.Cmd
	exitPort     int
	mu           sync.Mutex
	acc          []string
	offset       int
}

func setupUDPMatrixPeer(t *testing.T) *udpMatrixPeer {
	t.Helper()
	suffix := fmt.Sprintf("%d", os.Getpid()%100000)
	dir := t.TempDir()
	p := &udpMatrixPeer{
		ns:       "rlmat" + suffix,
		hostLink: "rlmath" + suffix,
		peerLink: "rlmatp" + suffix,
		logPath:  filepath.Join(dir, "sink.log"),
		exitLog:  filepath.Join(dir, "exit.log"),
	}
	mustIP(t, "netns", "add", p.ns)
	t.Cleanup(func() {
		_ = exec.Command("ip", "netns", "del", p.ns).Run()
		_ = exec.Command("ip", "link", "del", p.hostLink).Run()
	})
	mustIP(t, "link", "add", p.hostLink, "type", "veth", "peer", "name", p.peerLink)
	mustIP(t, "link", "set", p.peerLink, "netns", p.ns)
	for _, octet := range []string{"100", "102", "104", "106"} {
		mustIP(t, "addr", "add", "198.51."+octet+".1/30", "dev", p.hostLink)
		mustIP(t, "netns", "exec", p.ns, "ip", "addr", "add", "198.51."+octet+".2/30", "dev", p.peerLink)
	}
	// The exit is a private address: the engine refuses plaintext VLESS to a
	// public server, and a non-loopback address also exercises the egress bind.
	mustIP(t, "addr", "add", "10.77.1.1/30", "dev", p.hostLink)
	mustIP(t, "netns", "exec", p.ns, "ip", "addr", "add", matrixExitIP+"/30", "dev", p.peerLink)
	mustIP(t, "-6", "addr", "add", "2001:db8:51:100::1/64", "dev", p.hostLink, "nodad")
	mustIP(t, "netns", "exec", p.ns, "ip", "-6", "addr", "add", matrixV6+"/64", "dev", p.peerLink, "nodad")
	mustIP(t, "link", "set", p.hostLink, "up")
	mustIP(t, "netns", "exec", p.ns, "ip", "link", "set", "lo", "up")
	mustIP(t, "netns", "exec", p.ns, "ip", "link", "set", p.peerLink, "up")

	// The TUN core and the engine both bind their own egress to the interface
	// that owns the default route (R16-A §10.5-10.6). Pointing the default at
	// the fixture veth makes that interface the test peer, so the direct and
	// proxied paths are reachable without touching the host. The original
	// default is restored in cleanup.
	p.savedDefault = strings.TrimSpace(mustIP(t, "route", "show", "default"))
	mustIP(t, "route", "replace", "default", "via", "198.51.106.2", "dev", p.hostLink)
	t.Logf("fixture default route: was %q, now %q", p.savedDefault,
		strings.TrimSpace(mustIP(t, "route", "show", "default")))
	t.Cleanup(func() { p.restoreDefaultRoute(t) })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bindings := []sinkBinding{
		{Tag: "A", Addr: matrixFlowAddr},
		{Tag: "ADNS", Addr: matrixDNSAddr},
		{Tag: "ADOMAIN", Addr: matrixDomainAddr},
		{Tag: "A2", Addr: matrixFullConeAddr},
		{Tag: "A6", Addr: matrixV6Addr},
		{Tag: "B", Addr: matrixRedirectIP + ":9999"},
	}
	raw, err := json.Marshal(bindings)
	if err != nil {
		t.Fatal(err)
	}
	p.sink = startFixtureProcess(t, p.ns, exe, p.logPath, map[string]string{
		"RL_TUN_SINK_ADDRS":      string(raw),
		"RL_TUN_SINK_LOG":        p.logPath + ".datagrams",
		"RL_TUN_SINK_REPLY_FROM": matrixPeerSourceAddr,
	}, "^TestTunMatrixUDPSink$")
	p.waitFor(t, "listening", 5*time.Second)

	uuid := "11111111-2222-3333-4444-555555555555"
	p.exit = startFixtureProcess(t, p.ns, exe, p.exitLog, map[string]string{
		"RL_TUN_EXIT_UUID":     uuid,
		"RL_TUN_EXIT_LOG":      p.exitLog,
		"RL_TUN_EXIT_REDIRECT": matrixRedirectIP + ":9999",
	}, "^TestTunMatrixExit$")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if port := p.readExitPort(); port != 0 {
			p.exitPort = port
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p.exitPort == 0 {
		t.Fatalf("the VLESS exit did not start:\n%s", readFile(p.exitLog))
	}
	return p
}

// restoreDefaultRoute puts the container's original default route back so other
// gated tests in the same process see their usual environment.
func (p *udpMatrixPeer) restoreDefaultRoute(t *testing.T) {
	t.Helper()
	_ = exec.Command("ip", "route", "del", "default", "dev", p.hostLink).Run()
	if p.savedDefault == "" {
		return
	}
	fields := strings.Fields(strings.TrimPrefix(p.savedDefault, "default "))
	if len(fields) == 0 {
		return
	}
	args := append([]string{"route", "replace", "default"}, fields...)
	if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
		t.Logf("restore default route: %v\n%s", err, out)
	}
}

func (p *udpMatrixPeer) readExitPort() int {
	for _, line := range strings.Split(readFile(p.exitLog), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "READY" {
			port, err := strconv.Atoi(fields[1])
			if err == nil {
				return port
			}
		}
	}
	return 0
}

func startFixtureProcess(t *testing.T, ns, exe, logPath string, env map[string]string, run string) *exec.Cmd {
	t.Helper()
	lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("ip", "netns", "exec", ns, exe, "-test.run", run, "-test.v")
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		_ = lf.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil && cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
		_ = lf.Close()
	})
	return cmd
}

type sinkLine struct {
	Tag  string
	NS   int64
	Len  int
	SHA  string
	Text string
}

func (p *udpMatrixPeer) waitFor(t *testing.T, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, line := range p.lines() {
			if line == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the fixture did not log %q:\n%s", want, readFile(p.logPath))
}

// lines returns newly appended sink lines; the fixture sink writes to
// <sink log>.datagrams while the "listening" marker is in the primary log.
func (p *udpMatrixPeer) lines() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, err := os.ReadFile(p.logPath + ".datagrams")
	if err != nil {
		return nil
	}
	text := string(b)
	if len(text) <= p.offset {
		return nil
	}
	next := text[p.offset:]
	p.offset = len(text)
	for _, line := range strings.Split(next, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			p.acc = append(p.acc, line)
		}
	}
	out := make([]string, len(p.acc))
	copy(out, p.acc)
	return out
}

func parseSinkLine(t *testing.T, line string) sinkLine {
	t.Helper()
	var out sinkLine
	for _, field := range strings.Fields(line) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch key {
		case "tag":
			out.Tag = value
		case "ns":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				t.Fatalf("sink line %q: %v", line, err)
			}
			out.NS = n
		case "len":
			n, err := strconv.Atoi(value)
			if err != nil {
				t.Fatalf("sink line %q: %v", line, err)
			}
			out.Len = n
		case "sha":
			out.SHA = value
		case "text":
			out.Text = value
		}
	}
	return out
}

func (p *udpMatrixPeer) waitSink(t *testing.T, tag, text string, timeout time.Duration) sinkLine {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, line := range p.lines() {
			got := parseSinkLine(t, line)
			if got.Tag == tag && got.Text == text {
				return got
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sink %s did not receive %q:\n%s", tag, text, strings.Join(p.lines(), "\n"))
	return sinkLine{}
}

func (p *udpMatrixPeer) waitSinkSHA(t *testing.T, tag, sha string, timeout time.Duration) sinkLine {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, line := range p.lines() {
			got := parseSinkLine(t, line)
			if got.Tag == tag && got.SHA == sha {
				return got
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sink %s did not receive sha %s:\n%s", tag, sha, strings.Join(p.lines(), "\n"))
	return sinkLine{}
}

func (p *udpMatrixPeer) assertSinkAbsent(t *testing.T, tag, text string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		for _, line := range p.lines() {
			got := parseSinkLine(t, line)
			if got.Tag == tag && got.Text == text {
				t.Fatalf("sink %s received %q on the wrong path", tag, text)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *udpMatrixPeer) assertSinkSHAbsent(t *testing.T, tag, sha string, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		for _, line := range p.lines() {
			got := parseSinkLine(t, line)
			if got.Tag == tag && got.SHA == sha {
				t.Fatalf("sink %s received sha %s on the wrong path", tag, sha)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ---- engine process and management helpers ----

type matrixEngine struct {
	t             *testing.T
	dir           string
	mgmt          *control.Client
	tunSocketPath string
	cmd           *exec.Cmd
	wait          chan error
	logPath       string
}

func matrixEngineEnv(dir, mgmtPath, tunSocket string) []string {
	return []string{
		"RL_TUN_ENGINE_UDP_HELPER=1",
		"RL_TUN_ENGINE_DATA=" + dir,
		"RL_TUN_ENGINE_MGMT=" + mgmtPath,
		"RL_TUN_SOCKET=" + tunSocket,
	}
}

func (e *matrixEngine) start() {
	e.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	lf, err := os.OpenFile(e.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run", "^TestTunEngineUDPMatrixHelper$", "-test.v")
	cmd.Env = append(os.Environ(), matrixEngineEnv(e.dir, e.mgmt.Path, e.tunSocketPath)...)
	cmd.Stdout = lf
	cmd.Stderr = lf
	if err := cmd.Start(); err != nil {
		_ = lf.Close()
		e.t.Fatal(err)
	}
	e.cmd = cmd
	e.wait = make(chan error, 1)
	go func() {
		e.wait <- cmd.Wait()
		_ = lf.Close()
	}()
}

func (e *matrixEngine) close() {
	e.t.Helper()
	if e.cmd != nil && e.cmd.Process != nil {
		_ = e.cmd.Process.Kill()
		select {
		case <-e.wait:
		case <-time.After(5 * time.Second):
		}
		e.cmd = nil
	}
}

func (e *matrixEngine) kill() {
	e.t.Helper()
	if e.cmd == nil || e.cmd.Process == nil {
		e.t.Fatal("engine is not running")
	}
	_ = e.cmd.Process.Kill()
	select {
	case <-e.wait:
	case <-time.After(10 * time.Second):
		e.t.Fatal("the engine did not die")
	}
	e.cmd = nil
}

type matrixStatus struct {
	control.StatusData
}

func (e *matrixEngine) status() (matrixStatus, error) {
	env, err := e.mgmt.Call(context.Background(), control.Request{Op: control.OpStatus})
	if err != nil {
		return matrixStatus{}, err
	}
	if env.Error != nil {
		return matrixStatus{}, fmt.Errorf("status envelope: %s: %s", env.Error.Kind, env.Error.Message)
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return matrixStatus{}, err
	}
	var data control.StatusData
	if err := json.Unmarshal(raw, &data); err != nil {
		return matrixStatus{}, err
	}
	return matrixStatus{StatusData: data}, nil
}

func (e *matrixEngine) waitStatus(ok func(matrixStatus) bool, timeout time.Duration) matrixStatus {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		st, err := e.status()
		if err == nil {
			if ok(st) {
				return st
			}
			last = nil
		} else {
			last = err
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("engine status did not reach the expected state (last err=%v)", last)
	return matrixStatus{}
}

func (e *matrixEngine) setUDPMode(mode contract.UDPMode) {
	e.t.Helper()
	env, err := e.mgmt.Call(context.Background(), control.Request{
		Op: control.OpConfigSet, Key: "udp_mode", Value: string(mode),
	})
	if err != nil {
		e.t.Fatalf("config set udp_mode=%s: %v", mode, err)
	}
	if env.Error != nil {
		e.t.Fatalf("config set udp_mode=%s: %s: %s", mode, env.Error.Kind, env.Error.Message)
	}
}

// ---- assertions ----

func warningsContain(warnings []string, want contract.UDPWarning) bool {
	for _, warning := range warnings {
		if warning == string(want) {
			return true
		}
	}
	return false
}

func counterValue(st matrixStatus, id contract.UDPCounter) (uint64, bool) {
	if st.UDPCounters == nil {
		return 0, false
	}
	value, ok := st.UDPCounters[id]
	if !ok || value == nil {
		return 0, false
	}
	return *value, true
}

func tunStatusNow(t *testing.T, client *Client) contract.TunStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("tun service status: %v", err)
	}
	return st
}

func waitTunRoute(t *testing.T, client *Client, want contract.TunUDPRoute, timeout time.Duration) (contract.TunStatus, time.Duration) {
	t.Helper()
	start := time.Now()
	deadline := start.Add(timeout)
	for time.Now().Before(deadline) {
		st := tunStatusNow(t, client)
		if st.UDPView != nil && st.UDPView.Route == want {
			return st, time.Since(start)
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := tunStatusNow(t, client)
	t.Fatalf("TUN UDP route did not become %q within %s; status=%+v", want, timeout, st.UDPView)
	return st, 0
}

func addMatrixRoutes(t *testing.T) {
	t.Helper()
	// replace keeps this idempotent: a service restart removes the routes with
	// rl-tun0, and the same helper must be usable after the link is rebuilt.
	mustIP(t, "route", "replace", matrixFlowIP+"/32", "dev", InterfaceName)
	mustIP(t, "route", "replace", matrixDomainIP+"/32", "dev", InterfaceName)
	mustIP(t, "-6", "route", "replace", matrixV6+"/128", "dev", InterfaceName)
	for _, check := range [][]string{
		{"route", "get", matrixFlowIP},
		{"route", "get", matrixDomainIP},
		{"-6", "route", "get", matrixV6},
	} {
		out := mustIP(t, check...)
		t.Logf("route state: ip %s -> %s", strings.Join(check, " "), strings.TrimSpace(out))
		if !strings.Contains(out, "dev "+InterfaceName) {
			t.Fatalf("test destination did not enter the TUN: %s", out)
		}
	}
}

func delMatrixRoutes(t *testing.T) {
	t.Helper()
	_ = exec.Command("ip", "route", "del", matrixFlowIP+"/32", "dev", InterfaceName).Run()
	_ = exec.Command("ip", "route", "del", matrixDomainIP+"/32", "dev", InterfaceName).Run()
	_ = exec.Command("ip", "-6", "route", "del", matrixV6+"/128", "dev", InterfaceName).Run()
}

func matrixAppSocket(t *testing.T, dest string) *net.UDPConn {
	t.Helper()
	conn, err := net.Dial("udp", dest)
	if err != nil {
		t.Fatalf("app socket %s: %v", dest, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn.(*net.UDPConn)
}

func sendMarker(t *testing.T, conn *net.UDPConn, text string) int64 {
	t.Helper()
	at := time.Now().UnixNano()
	if _, err := conn.Write([]byte(text)); err != nil {
		t.Fatalf("send %q: %v", text, err)
	}
	return at
}

func socksUDPAssociateReply(t *testing.T, socksAddr string) byte {
	t.Helper()
	conn, err := net.DialTimeout("tcp", socksAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("socks associate dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatalf("socks greeting: %v", err)
	}
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		t.Fatalf("socks greeting reply: %v", err)
	}
	if _, err := conn.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("socks associate: %v", err)
	}
	var reply [4]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		t.Fatalf("socks associate reply: %v", err)
	}
	if reply[0] != 5 {
		t.Fatalf("socks associate reply version %d", reply[0])
	}
	return reply[1]
}

// TestTunEngineUDPMatrix is the J-3 runtime matrix: a real pinned TUN core, a
// real engine in a separate process, and a real VLESS exit in the fixture
// namespace. Every assertion below is about an observed datagram path or a
// reported counter/timestamp, not about an API reply alone.
func TestTunEngineUDPMatrix(t *testing.T) {
	requireDisposableTunEnvironment(t)

	t.Cleanup(func() {
		delMatrixRoutes(t)
		_ = exec.Command("ip", "link", "del", InterfaceName).Run()
	})
	peer := setupUDPMatrixPeer(t)

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	httpAddr := freeLoopback(t)
	socksAddr := freeLoopback(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Mode = contract.ModeTargeted
		state.PolicyVersion++
		state.Records = []contract.Record{{
			ID: "x-udp-exit", DedupeKey: "sha256:x-udp-exit", Status: contract.RecordUnknown,
			Protocol: contract.ProtocolVLESS, Server: matrixExitIP, Port: uint16(peer.exitPort),
			Credentials: contract.Credentials{UserID: "11111111-2222-3333-4444-555555555555"},
			Transport:   contract.TransportRaw, Security: contract.SecurityNone,
		}}
		state.Rules = []contract.Rule{
			{ID: "r-flow", Kind: contract.RuleIP, Addr: netip.MustParseAddr(matrixFlowIP), Origin: contract.RuleOriginUser, AddedAt: time.Now().UTC()},
			{ID: "r-domain", Kind: contract.RuleDomain, Host: matrixApproved, Origin: contract.RuleOriginUser, AddedAt: time.Now().UTC()},
			{ID: "r-v6", Kind: contract.RuleIP, Addr: netip.MustParseAddr(matrixV6), Origin: contract.RuleOriginUser, AddedAt: time.Now().UTC()},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		cfg.UDPMode = contract.UDPModeOnBlock
		cfg.HTTPListen = httpAddr
		cfg.SOCKSListen = socksAddr
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "tun.json")
	body := fmt.Sprintf(`{"allowed_uid":%d,"socks_address":%q}`, os.Getuid(), socksAddr)
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(dir, "control.sock")
	leasePath := filepath.Join(dir, "lease.json")
	mgmtPath := filepath.Join(dir, "mgmt.sock")
	tunLog := filepath.Join(dir, "tun-helper.log")

	resolvBefore, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		t.Fatal(err)
	}
	resolvHash := sha256.Sum256(resolvBefore)

	tunCmd, tunWait := startTunHelperProcess(t, cfgPath, socketPath, leasePath, tunLog)
	t.Cleanup(func() {
		if tunCmd != nil && tunCmd.Process != nil && tunCmd.ProcessState == nil {
			_ = tunCmd.Process.Kill()
			select {
			case <-tunWait:
			case <-time.After(5 * time.Second):
			}
		}
		if t.Failed() {
			t.Logf("TUN helper log:\n%s", readFile(tunLog))
		}
	})
	client := &Client{Path: socketPath, Timeout: 20 * time.Second}
	waitService(t, client, "off", 10*time.Second)

	eng := &matrixEngine{
		t: t, dir: dir, tunSocketPath: socketPath,
		mgmt:    &control.Client{Path: mgmtPath, Timeout: 20 * time.Second},
		logPath: filepath.Join(dir, "engine.log"),
	}
	t.Cleanup(eng.close)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("engine log:\n%s", readFile(eng.logPath))
			t.Logf("VLESS exit log:\n%s", readFile(peer.exitLog))
		}
	})
	eng.start()
	eng.waitStatus(func(st matrixStatus) bool { return st.ListenersOpen }, 20*time.Second)
	waitService(t, client, "on", 20*time.Second)
	waitLink(t, true, 5*time.Second)
	addMatrixRoutes(t)

	stOnBlock := eng.waitStatus(func(st matrixStatus) bool {
		return st.Tun != nil && st.Tun.State == contract.TunOn &&
			st.Tun.UDP == contract.TunUDPProxied && st.Tun.UDPState == contract.TunUDPStateApplied
	}, 10*time.Second)
	if stOnBlock.UDPMode != contract.UDPModeOnBlock {
		t.Fatalf("engine udp_mode=%q, want on-block", stOnBlock.UDPMode)
	}
	flow := matrixAppSocket(t, matrixFlowAddr)

	// ---- on-block: approved IP and approved QUIC domain both use the pool ----
	t.Run("on-block/pool-ip", func(t *testing.T) {
		at := sendMarker(t, flow, "ob-ip")
		got := peer.waitSink(t, "B", "ob-ip", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "ob-ip", 250*time.Millisecond)
		t.Logf("on-block approved IP: proxied datagram arrived at sink B %dms after send", (got.NS-at)/int64(time.Millisecond))
	})
	t.Run("on-block/pool-quic-domain", func(t *testing.T) {
		conn := matrixAppSocket(t, matrixDomainAddr)
		initial := matrixQUICInitial(t, matrixApproved)
		sum := sha256.Sum256(initial)
		sha := hex.EncodeToString(sum[:])
		if _, err := conn.Write(initial); err != nil {
			t.Fatal(err)
		}
		peer.waitSinkSHA(t, "B", sha, 3*time.Second)
		peer.assertSinkSHAbsent(t, "ADOMAIN", sha, 250*time.Millisecond)
		t.Logf("QUIC Initial SNI %q was approved by policy and carried through the pool exit", matrixApproved)
	})
	t.Run("on-block/pool-ipv6", func(t *testing.T) {
		conn := matrixAppSocket(t, matrixV6Addr)
		sendMarker(t, conn, "ob-v6")
		peer.waitSink(t, "B", "ob-v6", 3*time.Second)
		peer.assertSinkAbsent(t, "A6", "ob-v6", 250*time.Millisecond)
		t.Logf("approved IPv6 UDP target was carried through the pool exit (redirect to sink B)")
	})
	t.Run("on-block/direct-peer-reflexive", func(t *testing.T) {
		// WebRTC sends STUN and media from one source socket to several
		// destinations and expects the peer to reach the mapping STUN saw. An
		// unconnected app socket plus a reply from an address it never
		// contacted exercises that endpoint-independent mapping end to end.
		app, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
		if err != nil {
			t.Fatalf("app socket: %v", err)
		}
		defer app.Close()
		_ = app.SetDeadline(time.Now().Add(3 * time.Second))
		to, err := net.ResolveUDPAddr("udp", matrixFullConeAddr)
		if err != nil {
			t.Fatalf("resolve full-cone sink: %v", err)
		}
		if _, err := app.WriteToUDP([]byte("fc:probe"), to); err != nil {
			t.Fatalf("send full-cone probe: %v", err)
		}
		peer.waitSink(t, "A2", "fc:probe", 3*time.Second)
		buf := make([]byte, 2048)
		n, from, err := app.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("no peer-reflexive reply through the shared mapping: %v", err)
		}
		if string(buf[:n]) != "fc:reply" {
			t.Fatalf("peer-reflexive payload = %q, want fc:reply", buf[:n])
		}
		want, err := net.ResolveUDPAddr("udp", matrixPeerSourceAddr)
		if err != nil {
			t.Fatalf("resolve reply source: %v", err)
		}
		if from.String() != want.String() {
			t.Fatalf("reply source = %s, want %s", from, want)
		}
		peer.assertSinkAbsent(t, "A", "fc:reply", 250*time.Millisecond)
		t.Logf("peer-reflexive reply from %s reached the app on the STUN mapping", from)
	})

	// ---- on-block: engine kill drops, counts and never goes direct ----
	var blockedCounts uint64
	t.Run("on-block/engine-down", func(t *testing.T) {
		before := tunStatusNow(t, client)
		beforeFlush := before.UDPView.FlushedFlows
		t0 := time.Now()
		eng.kill()
		down, switchTime := waitTunRoute(t, client, contract.TunUDPRouteBlocked, 3*time.Second)
		t.Logf("on-block engine kill -> rl-block route in %s", switchTime)
		if switchTime > 2*time.Second {
			t.Fatalf("on-block engine-down switch took %s, want <=2s", switchTime)
		}
		if down.UDPView == nil || down.UDPView.Mode != contract.UDPModeOnBlock {
			t.Fatalf("status after kill=%+v", down.UDPView)
		}
		if down.UDPView.EngineDown == nil || !down.UDPView.EngineDown.Active() ||
			down.UDPView.EngineDown.Route != contract.TunUDPRouteBlocked ||
			down.UDPView.EngineDown.Count < 1 {
			t.Fatalf("engine_down=%+v, want an active blocked window", down.UDPView.EngineDown)
		}
		if down.UDPView.Last.Route != contract.TunUDPRouteBlocked {
			t.Fatalf("udp_last=%+v, want blocked", down.UDPView.Last)
		}
		if down.UDPView.FlushedFlows <= beforeFlush {
			t.Fatalf("flushed_flows=%d did not grow past %d on the engine-down switch",
				down.UDPView.FlushedFlows, beforeFlush)
		}

		for i := 0; i < 3; i++ {
			sendMarker(t, flow, fmt.Sprintf("ob-down-%d", i))
		}
		time.Sleep(600 * time.Millisecond)
		for i := 0; i < 3; i++ {
			peer.assertSinkAbsent(t, "A", fmt.Sprintf("ob-down-%d", i), 0)
			peer.assertSinkAbsent(t, "B", fmt.Sprintf("ob-down-%d", i), 0)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && blockedCounts < 3 {
			cur := tunStatusNow(t, client)
			if cur.UDPView != nil {
				blockedCounts = cur.UDPView.BlockedEngineDown
			}
			time.Sleep(20 * time.Millisecond)
		}
		if blockedCounts < 3 {
			t.Fatalf("blocked_engine_down=%d after 3 dropped datagrams, want >=3", blockedCounts)
		}
		t.Logf("blocked_engine_down=%d after 3 datagrams while the engine was dead", blockedCounts)
		t.Logf("engine kill -> blocked route measured at %s; no datagram reached direct or proxied sinks", time.Since(t0))
	})

	t.Run("dns-and-system-resolver", func(t *testing.T) {
		conn := matrixAppSocket(t, matrixDNSAddr)
		sendMarker(t, conn, "dns-block")
		peer.waitSink(t, "ADNS", "dns-block", 2*time.Second)
		peer.assertSinkAbsent(t, "B", "dns-block", 250*time.Millisecond)
		after, err := os.ReadFile("/etc/resolv.conf")
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(after) != resolvHash {
			t.Fatal("/etc/resolv.conf changed while the TUN was up")
		}
	})

	// ---- on-block: recovery and the persisted blocked window ----
	t.Run("on-block/engine-recovery", func(t *testing.T) {
		eng.start()
		first, err := eng.waitFirstStatus(15 * time.Second)
		if err != nil {
			t.Fatalf("first status after engine restart: %v", err)
		}
		firstUDP := first.Tun.UDP
		t.Logf("first status after engine restart: tun.udp=%s udp_state=%s warnings=%v",
			firstUDP, first.Tun.UDPState, first.Warnings)
		if firstUDP == contract.TunUDPDirect {
			t.Fatalf("on-block reported direct after the engine restart: %v", first.Tun)
		}
		if firstUDP == contract.TunUDPBlocked &&
			!warningsContain(first.Warnings, contract.UDPWarningTunBlocked) {
			t.Fatalf("blocked path without tun_udp_blocked: %v", first.Warnings)
		}
		recovered, _ := waitTunRoute(t, client, contract.TunUDPRouteProxied, 5*time.Second)
		if recovered.UDPView.EngineDown == nil || recovered.UDPView.EngineDown.Active() {
			t.Fatalf("engine_down after recovery=%+v, want a closed window", recovered.UDPView.EngineDown)
		}
		if recovered.UDPView.EngineDown.Route != contract.TunUDPRouteBlocked || recovered.UDPView.EngineDown.Count < 1 {
			t.Fatalf("engine_down=%+v, want route blocked count>=1", recovered.UDPView.EngineDown)
		}
		status := eng.waitStatus(func(st matrixStatus) bool {
			return st.Tun != nil && st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)
		if !warningsContain(status.Warnings, contract.UDPWarningTunBlocked) {
			t.Fatalf("warnings after restart=%v, want tun_udp_blocked from the lease window", status.Warnings)
		}
		if warningsContain(status.Warnings, contract.UDPWarningDirectUnexpected) ||
			warningsContain(status.Warnings, contract.UDPWarningDirectEngineDown) {
			t.Fatalf("on-block recovery claimed a direct path: %v", status.Warnings)
		}
		if got, ok := counterValue(status, contract.UDPCounterBlockedEngineDown); !ok || got < 3 {
			t.Fatalf("status blocked_engine_down=%v, want >=3", status.UDPCounters[contract.UDPCounterBlockedEngineDown])
		}
		sendMarker(t, flow, "ob-back")
		peer.waitSink(t, "B", "ob-back", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "ob-back", 250*time.Millisecond)
		t.Logf("recovery restored the proxied route; the same source-port flow moved back to sink B")
	})

	// ---- off: direct, 0x07, tun.udp=direct and udp_direct ----
	t.Run("off/direct-and-0x07", func(t *testing.T) {
		// Keep at least one proxied source-keyed flow open across the switch so
		// the bounded flush has something real to close and count.
		burstStop := make(chan struct{})
		var burst sync.WaitGroup
		burst.Add(1)
		go func() {
			defer burst.Done()
			for i := 0; ; i++ {
				select {
				case <-burstStop:
					return
				default:
				}
				_, _ = flow.Write([]byte(fmt.Sprintf("off-burst-%d", i)))
				time.Sleep(5 * time.Millisecond)
			}
		}()
		time.Sleep(60 * time.Millisecond)
		before := tunStatusNow(t, client)
		eng.setUDPMode(contract.UDPModeOff)
		close(burstStop)
		burst.Wait()
		status := eng.waitStatus(func(st matrixStatus) bool {
			return st.UDPMode == contract.UDPModeOff && st.Tun != nil && st.Tun.UDP == contract.TunUDPDirect
		}, 10*time.Second)
		if !warningsContain(status.Warnings, contract.UDPWarningDirect) {
			t.Fatalf("warnings=%v, want udp_direct in off with coverage on", status.Warnings)
		}
		for _, bad := range []contract.UDPWarning{
			contract.UDPWarningDirectUnexpected, contract.UDPWarningTunBlocked,
			contract.UDPWarningDirectEngineDown,
		} {
			if warningsContain(status.Warnings, bad) {
				t.Fatalf("off status claimed %s: %v", bad, status.Warnings)
			}
		}
		after := tunStatusNow(t, client)
		if after.UDPView == nil || after.UDPView.Route != contract.TunUDPRouteDirect {
			t.Fatalf("TUN route after off=%+v, want direct", after.UDPView)
		}
		if after.UDPView.FlushedFlows <= before.UDPView.FlushedFlows {
			t.Fatalf("flushed_flows=%d did not grow past %d on on-block->off",
				after.UDPView.FlushedFlows, before.UDPView.FlushedFlows)
		}
		code := socksUDPAssociateReply(t, socksAddr)
		if code != 0x07 {
			t.Fatalf("off-mode SOCKS UDP ASSOCIATE reply=0x%02x, want 0x07", code)
		}
		sendMarker(t, flow, "off-flow")
		peer.waitSink(t, "A", "off-flow", 3*time.Second)
		peer.assertSinkAbsent(t, "B", "off-flow", 250*time.Millisecond)
		t.Logf("off: same-source-port flow left directly; SOCKS UDP ASSOCIATE answered 0x07")
	})

	t.Run("off/direct-peer-reflexive", func(t *testing.T) {
		// off sends non-DNS UDP straight to the TUN freedom outbound, not the
		// engine's shared session. The pinned TUN stack still keys one UDP
		// connection by application source address:port, and the freedom
		// socket is unconnected, so a reply from a peer address the app never
		// contacted must reach the same app socket. This is the test that
		// keeps the documented direct/STUN behavior honest for off mode.
		eng.setUDPMode(contract.UDPModeOff)
		off := eng.waitStatus(func(st matrixStatus) bool {
			return st.UDPMode == contract.UDPModeOff && st.Tun != nil &&
				st.Tun.UDP == contract.TunUDPDirect && st.Tun.UDPState == contract.TunUDPStateApplied
		}, 10*time.Second)
		if off.UDPMode != contract.UDPModeOff || off.Tun == nil || off.Tun.UDP != contract.TunUDPDirect {
			t.Fatalf("active mode/tun.udp = %q/%+v, want off/direct", off.UDPMode, off.Tun)
		}
		view := tunStatusNow(t, client)
		if view.UDPView == nil || view.UDPView.Mode != contract.UDPModeOff ||
			view.UDPView.Route != contract.TunUDPRouteDirect {
			t.Fatalf("TUN UDP view = %+v, want mode off route direct", view.UDPView)
		}
		// Off mode's non-DNS UDP rule must reference the fixed direct outbound;
		// the proxied tag would be on-block's route, not this one.
		routing, err := buildXrayRouting(contract.UDPModeOff, contract.DNSModeDirect)
		if err != nil {
			t.Fatalf("off routing table: %v", err)
		}
		udpTag := ""
		for _, rule := range routing.Rules {
			if rule.Network == "udp" {
				udpTag = rule.OutboundTag
			}
		}
		if udpTag != udpDirectTag {
			t.Fatalf("off UDP routing tag = %q, want %q", udpTag, udpDirectTag)
		}

		app, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
		if err != nil {
			t.Fatalf("app socket: %v", err)
		}
		defer app.Close()
		_ = app.SetDeadline(time.Now().Add(3 * time.Second))
		to, err := net.ResolveUDPAddr("udp", matrixFullConeAddr)
		if err != nil {
			t.Fatalf("resolve full-cone sink: %v", err)
		}
		if _, err := app.WriteToUDP([]byte("fc:off-probe"), to); err != nil {
			t.Fatalf("send off-mode full-cone probe: %v", err)
		}
		peer.waitSink(t, "A2", "fc:off-probe", 3*time.Second)
		buf := make([]byte, 2048)
		n, from, err := app.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("no peer-reflexive reply in off mode: %v", err)
		}
		if string(buf[:n]) != "fc:reply" {
			t.Fatalf("off-mode peer-reflexive payload = %q, want fc:reply", buf[:n])
		}
		want, err := net.ResolveUDPAddr("udp", matrixPeerSourceAddr)
		if err != nil {
			t.Fatalf("resolve reply source: %v", err)
		}
		if from.String() != want.String() {
			t.Fatalf("off-mode reply source = %s, want %s", from, want)
		}
		peer.assertSinkAbsent(t, "B", "fc:off-probe", 250*time.Millisecond)
		t.Logf("off-mode peer-reflexive reply from %s reached the app on the direct mapping", from)
	})

	t.Run("off/latency", func(t *testing.T) {
		samples := measureFirstDatagram(t, peer, matrixFlowAddr, "A", 5)
		median := medianDuration(samples)
		t.Logf("off first-datagram to direct sink: %v (median %v)", samples, median)
		if median > 10*time.Millisecond {
			t.Fatalf("first non-QUIC datagram median %v, want <10ms with TCP sniff on", median)
		}
		dns := measureFirstDatagram(t, peer, matrixDNSAddr, "ADNS", 5)
		dnsMedian := medianDuration(dns)
		t.Logf("off first DNS/53 datagram to direct sink: %v (median %v)", dns, dnsMedian)
		if dnsMedian > 10*time.Millisecond {
			t.Fatalf("first DNS datagram median %v, want <10ms with TCP sniff on", dnsMedian)
		}
		conn := matrixAppSocket(t, matrixV6Addr)
		sendMarker(t, conn, "off-v6")
		peer.waitSink(t, "A6", "off-v6", 3*time.Second)
		t.Logf("off IPv6 UDP left directly to the dual-stack sink")
	})

	// ---- switch back: off -> on-block must not reuse the direct flow ----
	t.Run("on-block/switch-back", func(t *testing.T) {
		before := tunStatusNow(t, client)
		eng.setUDPMode(contract.UDPModeOnBlock)
		status := eng.waitStatus(func(st matrixStatus) bool {
			return st.UDPMode == contract.UDPModeOnBlock && st.Tun != nil && st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)
		if warningsContain(status.Warnings, contract.UDPWarningDirect) {
			t.Fatalf("on-block kept udp_direct: %v", status.Warnings)
		}
		after := tunStatusNow(t, client)
		if after.UDPView.FlushedFlows <= before.UDPView.FlushedFlows {
			t.Fatalf("flushed_flows=%d did not grow past %d on off->on-block",
				after.UDPView.FlushedFlows, before.UDPView.FlushedFlows)
		}
		sendMarker(t, flow, "back-onblock")
		peer.waitSink(t, "B", "back-onblock", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "back-onblock", 250*time.Millisecond)
		t.Logf("off->on-block: the same source-port flow moved to the proxied route (flushed_flows=%d)",
			after.UDPView.FlushedFlows)
	})

	// ---- on-fallback: engine kill switches to direct within 2s ----
	t.Run("on-fallback/engine-down-and-recovery", func(t *testing.T) {
		eng.setUDPMode(contract.UDPModeOnFallback)
		eng.waitStatus(func(st matrixStatus) bool {
			return st.UDPMode == contract.UDPModeOnFallback && st.Tun != nil &&
				st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)
		sendMarker(t, flow, "of-proxied")
		peer.waitSink(t, "B", "of-proxied", 3*time.Second)

		before := tunStatusNow(t, client)
		eng.kill()
		direct, switchTime := waitTunRoute(t, client, contract.TunUDPRouteDirect, 3*time.Second)
		t.Logf("on-fallback engine kill -> direct route in %s", switchTime)
		if switchTime > 2*time.Second {
			t.Fatalf("on-fallback engine-down switch took %s, want <=2s", switchTime)
		}
		if direct.UDPView.EngineDown == nil || !direct.UDPView.EngineDown.Active() ||
			direct.UDPView.EngineDown.Route != contract.TunUDPRouteDirect {
			t.Fatalf("engine_down=%+v, want an active direct window", direct.UDPView.EngineDown)
		}
		if direct.UDPView.Last.Route != contract.TunUDPRouteDirect {
			t.Fatalf("udp_last=%+v, want direct", direct.UDPView.Last)
		}
		if direct.UDPView.FlushedFlows <= before.UDPView.FlushedFlows {
			t.Fatalf("flushed_flows=%d did not grow past %d on the fallback switch",
				direct.UDPView.FlushedFlows, before.UDPView.FlushedFlows)
		}
		sendMarker(t, flow, "of-down")
		peer.waitSink(t, "A", "of-down", 3*time.Second)
		peer.assertSinkAbsent(t, "B", "of-down", 250*time.Millisecond)
		time.Sleep(700 * time.Millisecond)
		if cur := tunStatusNow(t, client); cur.UDPView.Route != contract.TunUDPRouteDirect {
			t.Fatalf("on-fallback engine-down route=%q, want direct", cur.UDPView.Route)
		}

		eng.start()
		eng.waitFirstStatus(15 * time.Second)
		recovered, _ := waitTunRoute(t, client, contract.TunUDPRouteProxied, 5*time.Second)
		if recovered.UDPView.EngineDown == nil || recovered.UDPView.EngineDown.Active() ||
			recovered.UDPView.EngineDown.Route != contract.TunUDPRouteDirect {
			t.Fatalf("engine_down after fallback recovery=%+v", recovered.UDPView.EngineDown)
		}
		status := eng.waitStatus(func(st matrixStatus) bool {
			return st.Tun != nil && st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)
		if !warningsContain(status.Warnings, contract.UDPWarningDirectEngineDown) {
			t.Fatalf("warnings=%v, want udp_direct_engine_down after the fallback window", status.Warnings)
		}
		if warningsContain(status.Warnings, contract.UDPWarningDirectUnexpected) {
			t.Fatalf("fallback window was reported as an unexpected direct route: %v", status.Warnings)
		}
		sendMarker(t, flow, "of-back")
		peer.waitSink(t, "B", "of-back", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "of-back", 250*time.Millisecond)
		t.Logf("on-fallback recovery restored proxied; the same source-port flow moved back to sink B")
	})

	// ---- the engine-down window survives a TUN service restart ----
	t.Run("on-fallback/window-survives-service-restart", func(t *testing.T) {
		eng.kill()
		waitTunRoute(t, client, contract.TunUDPRouteDirect, 3*time.Second)
		before := tunStatusNow(t, client)
		if before.UDPView.EngineDown == nil {
			t.Fatal("no engine_down window before the service restart")
		}
		count := before.UDPView.EngineDown.Count

		_ = tunCmd.Process.Kill()
		select {
		case <-tunWait:
		case <-time.After(10 * time.Second):
			t.Fatal("the TUN helper did not die")
		}
		waitLink(t, false, 5*time.Second)
		tunCmd, tunWait = startTunHelperProcess(t, cfgPath, socketPath, leasePath, tunLog)
		waitService(t, client, "on", 20*time.Second)
		waitLink(t, true, 5*time.Second)
		// The kernel dropped the test /32 and /128 with the killed link; the
		// fixture has to re-enter the TUN before any post-restart datagram is
		// evidence about the TUN path at all.
		addMatrixRoutes(t)

		restarted := tunStatusNow(t, client)
		if restarted.UDPView == nil || restarted.UDPView.Route != contract.TunUDPRouteDirect {
			t.Fatalf("route after service restart=%+v, want the leased direct window", restarted.UDPView)
		}
		if restarted.UDPView.EngineDown == nil || !restarted.UDPView.EngineDown.Active() ||
			restarted.UDPView.EngineDown.Route != contract.TunUDPRouteDirect ||
			restarted.UDPView.EngineDown.Count < count {
			t.Fatalf("engine_down after restart=%+v, want an active direct window count>=%d",
				restarted.UDPView.EngineDown, count)
		}
		if restarted.UDPView.BlockedEngineDown != 0 {
			t.Fatalf("blocked_engine_down=%d after a service restart, want the documented reset to 0",
				restarted.UDPView.BlockedEngineDown)
		}
		// The old connected socket cached a route on the destroyed rl-tun0;
		// the flow table is gone with the service, so a fresh socket is the
		// honest post-restart path.
		restartFlow := matrixAppSocket(t, matrixFlowAddr)
		sendMarker(t, restartFlow, "of-svc-restart")
		peer.waitSink(t, "A", "of-svc-restart", 3*time.Second)
		peer.assertSinkAbsent(t, "B", "of-svc-restart", 250*time.Millisecond)

		eng.start()
		eng.waitFirstStatus(15 * time.Second)
		waitTunRoute(t, client, contract.TunUDPRouteProxied, 5*time.Second)
		status := eng.waitStatus(func(st matrixStatus) bool {
			return st.Tun != nil && st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)
		if !warningsContain(status.Warnings, contract.UDPWarningDirectEngineDown) {
			t.Fatalf("warnings after the service restart=%v, want udp_direct_engine_down", status.Warnings)
		}
		if status.Tun.EngineDown == nil || status.Tun.EngineDown.Count < count {
			t.Fatalf("status engine_down=%+v, want count>=%d from the lease", status.Tun.EngineDown, count)
		}
		finalFlow := matrixAppSocket(t, matrixFlowAddr)
		sendMarker(t, finalFlow, "of-final")
		peer.waitSink(t, "B", "of-final", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "of-final", 250*time.Millisecond)
		t.Logf("window survived the service restart: count=%d, direct fallback kept working with the engine dead, recovery restored proxied",
			status.Tun.EngineDown.Count)
	})

	// ---- tun off/on with an active UDP flow: coverage removal is a real stop,
	// not a mode switch, and a fresh coverage session still carries UDP ----
	t.Run("tun/disable-enable-active-flow", func(t *testing.T) {
		active := matrixAppSocket(t, matrixFlowAddr)
		sendMarker(t, active, "tun-active")
		peer.waitSink(t, "B", "tun-active", 3*time.Second)

		if err := client.Disable(context.Background()); err != nil {
			t.Fatalf("disable: %v", err)
		}
		select {
		case <-tunWait:
		case <-time.After(10 * time.Second):
			t.Fatal("the TUN helper did not exit after disable")
		}
		waitLink(t, false, 5*time.Second)
		t.Logf("tun off with an active UDP flow stopped coverage and the helper exited")

		tunCmd, tunWait = startTunHelperProcess(t, cfgPath, socketPath, leasePath, tunLog)
		waitService(t, client, "off", 20*time.Second)
		if err := client.Enable(context.Background()); err != nil {
			t.Fatalf("re-enable: %v", err)
		}
		waitService(t, client, "on", 20*time.Second)
		waitLink(t, true, 5*time.Second)
		addMatrixRoutes(t)
		eng.waitStatus(func(st matrixStatus) bool {
			return st.Tun != nil && st.Tun.State == contract.TunOn &&
				st.Tun.UDP == contract.TunUDPProxied
		}, 10*time.Second)

		fresh := matrixAppSocket(t, matrixFlowAddr)
		sendMarker(t, fresh, "tun-reon")
		peer.waitSink(t, "B", "tun-reon", 3*time.Second)
		peer.assertSinkAbsent(t, "A", "tun-reon", 250*time.Millisecond)
		t.Logf("tun on after the stop carried a fresh UDP flow through the pool again")
	})

	after, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(after) != resolvHash {
		t.Fatal("/etc/resolv.conf changed during the matrix")
	}
}

// waitFirstStatus returns the first successful management status after a
// restart. It is how the matrix observes the lease-backed engine-down window
// before the liveness probe has recovered the route.
func (e *matrixEngine) waitFirstStatus(timeout time.Duration) (matrixStatus, error) {
	deadline := time.Now().Add(timeout)
	var last error
	for time.Now().Before(deadline) {
		st, err := e.status()
		if err == nil {
			return st, nil
		}
		last = err
		time.Sleep(10 * time.Millisecond)
	}
	return matrixStatus{}, last
}

func measureFirstDatagram(t *testing.T, peer *udpMatrixPeer, dest, tag string, samples int) []time.Duration {
	t.Helper()
	out := make([]time.Duration, 0, samples)
	for i := 0; i < samples; i++ {
		conn, err := net.Dial("udp", dest)
		if err != nil {
			t.Fatalf("latency socket %s: %v", dest, err)
		}
		marker := fmt.Sprintf("lat-%d", i)
		at := time.Now().UnixNano()
		if _, err := conn.Write([]byte(marker)); err != nil {
			_ = conn.Close()
			t.Fatalf("latency send: %v", err)
		}
		got := peer.waitSink(t, tag, marker, 2*time.Second)
		_ = conn.Close()
		out = append(out, time.Duration(got.NS-at))
	}
	return out
}

func medianDuration(values []time.Duration) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), values...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j] < sorted[j-1]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	return sorted[len(sorted)/2]
}
