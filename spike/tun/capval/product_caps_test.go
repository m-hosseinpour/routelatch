package capval

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// local SOCKS5 UDP fixture (the "exit")
// ---------------------------------------------------------------------------

// socksRelay answers SOCKS5 UDP ASSOCIATE and echoes every framed datagram
// unchanged. It never dials a real destination, so the whole product pool path
// stays local; the destination header is preserved exactly as sent.
type socksRelay struct {
	tcp net.Listener
	udp *net.UDPConn

	mu    sync.Mutex
	conns []net.Conn
	stop  chan struct{}
}

func newSocksRelay(t *testing.T) *socksRelay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("relay tcp: %v", err)
	}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		_ = ln.Close()
		t.Fatalf("relay udp: %v", err)
	}
	r := &socksRelay{tcp: ln, udp: udp, stop: make(chan struct{})}
	t.Cleanup(r.close)
	go r.accept()
	go r.echo()
	return r
}

func (r *socksRelay) close() {
	select {
	case <-r.stop:
		return
	default:
	}
	close(r.stop)
	_ = r.tcp.Close()
	_ = r.udp.Close()
	r.mu.Lock()
	for _, c := range r.conns {
		_ = c.Close()
	}
	r.conns = nil
	r.mu.Unlock()
}

func (r *socksRelay) accept() {
	for {
		c, err := r.tcp.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns = append(r.conns, c)
		r.mu.Unlock()
		go r.serveControl(c)
	}
}

func (r *socksRelay) serveControl(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(30 * time.Second))
	br := bufio.NewReader(c)
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[0] != 5 || req[1] != 3 {
		return
	}
	// Consume the request address (ATYP + address + port); the wildcard form is
	// what the engine sends.
	switch req[3] {
	case 1:
		_, _ = io.CopyN(io.Discard, br, 4+2)
	case 4:
		_, _ = io.CopyN(io.Discard, br, 16+2)
	case 3:
		l, _ := br.ReadByte()
		_, _ = io.CopyN(io.Discard, br, int64(l)+2)
	default:
		return
	}
	port := r.udp.LocalAddr().(*net.UDPAddr).Port
	reply := []byte{5, 0, 0, 1, 127, 0, 0, 1, byte(port >> 8), byte(port)}
	if _, err := c.Write(reply); err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	_, _ = io.Copy(io.Discard, br) // hold the association open
}

func (r *socksRelay) echo() {
	buf := make([]byte, 65535)
	for {
		n, addr, err := r.udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		_, _ = r.udp.WriteToUDP(append([]byte(nil), buf[:n]...), addr)
	}
}

// ---------------------------------------------------------------------------
// product process
// ---------------------------------------------------------------------------

type product struct {
	t    *testing.T
	bin  string
	dir  string
	env  []string
	cmd  *exec.Cmd
	http string
	sock string

	stopSampler chan struct{}
	maxRSS      atomic.Int64
	stopOnce    sync.Once
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

const liveTunControl = "/run/routelatch-tun/control.sock"

// requireMaskedTun fails closed. The product path must never reach the installed
// TUN helper: a reachable control socket means the empty bind mount is missing,
// and a product start could send status/disable to the live helper. Canonical
// runs execute under `unshare -rmn` with an empty directory mounted over
// /run/routelatch-tun.
func requireMaskedTun(t *testing.T) {
	t.Helper()
	if info, err := os.Stat(liveTunControl); err == nil {
		t.Fatalf("refusing to run: installed TUN helper socket %s is reachable (mode %s); run under unshare -rmn with an empty bind mount over /run/routelatch-tun", liveTunControl, info.Mode())
	} else if !os.IsNotExist(err) {
		t.Fatalf("cannot prove the installed TUN helper is masked: stat %s: %v", liveTunControl, err)
	}
}

func startProduct(t *testing.T, bin string) *product {
	t.Helper()
	requireMaskedTun(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod data dir: %v", err)
	}
	httpPort, socksPort := freePort(t), freePort(t)
	p := &product{
		t: t, bin: bin, dir: dir,
		http:        fmt.Sprintf("127.0.0.1:%d", httpPort),
		sock:        fmt.Sprintf("127.0.0.1:%d", socksPort),
		stopSampler: make(chan struct{}),
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatalf("chmod env dir: %v", err)
	}
	p.env = []string{
		"HOME=" + root,
		"XDG_CONFIG_HOME=" + root + "/config",
		"XDG_STATE_HOME=" + root + "/state",
		"XDG_RUNTIME_DIR=" + root + "/run",
		"TMPDIR=" + root + "/tmp",
		"PATH=" + os.Getenv("PATH"),
		"LANG=C",
	}
	for _, d := range []string{root + "/config", root + "/state", root + "/run", root + "/tmp"} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("env dir: %v", err)
		}
	}
	cfg := map[string]any{
		"schema_version": 1,
		"http_listen":    p.http,
		"socks_listen":   p.sock,
		"log_level":      "info",
		"udp_mode":       "on-block",
		"diagnostics":    map[string]any{"enabled": true, "queue_limit": 32, "max_concurrent": 1, "retention_days": 30},
		"probes":         map[string]any{"targets": []string{}, "timeout_ms": 20000, "cooldown_base": 60, "cooldown_max": 900},
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(dir+"/config.json", append(raw, '\n'), 0o600); err != nil {
		t.Fatalf("config: %v", err)
	}
	cmd := exec.Command(bin, "--data-dir", dir, "run", "--headless")
	cmd.Env = p.env
	cmd.Dir = root + "/tmp"
	logFile, err := os.Create(dir + "/run.log")
	if err != nil {
		t.Fatalf("run log: %v", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start product: %v", err)
	}
	p.cmd = cmd
	t.Cleanup(p.stop)
	go p.sampleRSS()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := p.tryCLI("status"); ok {
			return p
		}
		time.Sleep(50 * time.Millisecond)
	}
	raw, _ = os.ReadFile(dir + "/run.log")
	t.Fatalf("product did not answer status: %s", raw)
	return nil
}

func (p *product) stop() {
	p.stopOnce.Do(func() {
		close(p.stopSampler)
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(os.Interrupt)
			done := make(chan struct{})
			go func() { _, _ = p.cmd.Process.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				_ = p.cmd.Process.Kill()
			}
		}
	})
}

func (p *product) sampleRSS() {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-p.stopSampler:
			return
		case <-tick.C:
			if kb := readProcRSS(p.cmd.Process.Pid); kb > 0 {
				for {
					cur := p.maxRSS.Load()
					if int64(kb) <= cur || p.maxRSS.CompareAndSwap(cur, int64(kb)) {
						break
					}
				}
			}
		}
	}
}

func readProcRSS(pid int) int {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.Atoi(f[1])
				return n
			}
		}
	}
	return 0
}

func readProcCPU(pid int) uint64 {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	i := strings.LastIndexByte(string(raw), ')')
	if i < 0 || i+2 >= len(raw) {
		return 0
	}
	f := strings.Fields(string(raw)[i+2:])
	if len(f) < 13 {
		return 0
	}
	utime, _ := strconv.ParseUint(f[11], 10, 64)
	stime, _ := strconv.ParseUint(f[12], 10, 64)
	return utime + stime
}

func (p *product) cli(args ...string) map[string]any {
	p.t.Helper()
	res, ok := p.tryCLI(args...)
	if !ok {
		p.t.Fatalf("cli %v failed", args)
	}
	return res
}

func (p *product) tryCLI(args ...string) (map[string]any, bool) {
	full := append([]string{"--json", "--data-dir", p.dir}, args...)
	cmd := exec.Command(p.bin, full...)
	cmd.Env = p.env
	cmd.Dir = p.dir
	raw, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	var out map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var env map[string]any
		if json.Unmarshal([]byte(line), &env) == nil {
			out = env
		}
	}
	if out == nil {
		return nil, false
	}
	ok, _ := out["ok"].(bool)
	return out, ok
}

func (p *product) data(res map[string]any) map[string]any {
	d, _ := res["data"].(map[string]any)
	return d
}

func (p *product) counters() map[string]uint64 {
	res, ok := p.tryCLI("udp", "status")
	if !ok {
		return nil
	}
	out := map[string]uint64{}
	raw, _ := p.data(res)["udp_counters"].(map[string]any)
	for k, v := range raw {
		if v == nil {
			continue
		}
		if f, ok := v.(float64); ok {
			out[k] = uint64(f)
		}
	}
	return out
}

func (p *product) openConnections() int {
	res, ok := p.tryCLI("status")
	if !ok {
		return -1
	}
	conns, _ := p.data(res)["connections"].(map[string]any)
	n, _ := conns["open"].(float64)
	return int(n)
}

func waitCounter(t *testing.T, p *product, name string, want uint64, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var got uint64
	for time.Now().Before(deadline) {
		got = p.counters()[name]
		if got >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s=%d, want >=%d", name, got, want)
}

// ---------------------------------------------------------------------------
// SOCKS5 UDP client
// ---------------------------------------------------------------------------

type udpClient struct {
	control net.Conn
	sock    *net.UDPConn
	relay   *net.UDPAddr
}

func associate(t *testing.T, proxy string) *udpClient {
	t.Helper()
	c, err := net.DialTimeout("tcp", proxy, 5*time.Second)
	if err != nil {
		t.Fatalf("associate control: %v", err)
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		t.Fatalf("greeting: %v", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(c, reply); err != nil || reply[0] != 5 || reply[1] != 0 {
		t.Fatalf("greeting reply=%v err=%v", reply, err)
	}
	if _, err := c.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("associate: %v", err)
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 || head[1] != 0 {
		t.Fatalf("associate reply=%v err=%v", head, err)
	}
	var host string
	switch head[3] {
	case 1:
		addr := make([]byte, 4)
		if _, err := io.ReadFull(c, addr); err != nil {
			t.Fatalf("bnd addr: %v", err)
		}
		host = net.IP(addr).String()
	case 4:
		addr := make([]byte, 16)
		if _, err := io.ReadFull(c, addr); err != nil {
			t.Fatalf("bnd addr: %v", err)
		}
		host = net.IP(addr).String()
	default:
		t.Fatalf("bnd atyp=%d", head[3])
	}
	pb := make([]byte, 2)
	if _, err := io.ReadFull(c, pb); err != nil {
		t.Fatalf("bnd port: %v", err)
	}
	relay := &net.UDPAddr{IP: net.ParseIP(host), Port: int(binary.BigEndian.Uint16(pb))}
	if relay.IP == nil || relay.IP.IsUnspecified() {
		relay.IP = net.IPv4(127, 0, 0, 1)
	}
	sock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("udp client: %v", err)
	}
	_ = sock.SetReadBuffer(8 << 20)
	_ = sock.SetWriteBuffer(8 << 20)
	_ = c.SetDeadline(time.Time{})
	u := &udpClient{control: c, sock: sock, relay: relay}
	t.Cleanup(func() { _ = c.Close(); _ = sock.Close() })
	return u
}

func frameUDP(dest string, payload []byte, frag byte) []byte {
	host, portStr, _ := net.SplitHostPort(dest)
	port, _ := strconv.Atoi(portStr)
	ip := net.ParseIP(host)
	out := []byte{0, 0, frag}
	if v4 := ip.To4(); v4 != nil {
		out = append(out, 1)
		out = append(out, v4...)
	} else {
		out = append(out, 4)
		out = append(out, ip.To16()...)
	}
	out = binary.BigEndian.AppendUint16(out, uint16(port))
	return append(out, payload...)
}

func (u *udpClient) send(dest string, payload []byte, frag byte) error {
	_, err := u.sock.WriteToUDP(frameUDP(dest, payload, frag), u.relay)
	return err
}

func (u *udpClient) recv(timeout time.Duration) ([]byte, bool) {
	_ = u.sock.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 65535)
	n, _, err := u.sock.ReadFromUDP(buf)
	if err != nil {
		return nil, false
	}
	if n < 4 || buf[0] != 0 || buf[1] != 0 || buf[2] != 0 {
		return nil, false
	}
	pos := 4
	switch buf[3] {
	case 1:
		pos += 4
	case 4:
		pos += 16
	case 3:
		l := int(buf[pos])
		pos += 1 + l
	default:
		return nil, false
	}
	pos += 2
	if pos > n {
		return nil, false
	}
	return append([]byte(nil), buf[pos:n]...), true
}

func sendEcho(t *testing.T, u *udpClient, dest string, payload []byte, timeout time.Duration) []byte {
	t.Helper()
	if err := u.send(dest, payload, 0); err != nil {
		t.Fatalf("send %d bytes: %v", len(payload), err)
	}
	got, ok := u.recv(timeout)
	if !ok {
		t.Fatalf("no echo for %d bytes to %s", len(payload), dest)
	}
	if len(got) != len(payload) {
		t.Fatalf("echo length=%d, want %d (truncation)", len(got), len(payload))
	}
	for i := range payload {
		if got[i] != payload[i] {
			t.Fatalf("echo byte %d differs", i)
		}
	}
	return got
}

func runProductCaps(t *testing.T, bin string) {
	relay := newSocksRelay(t)
	p := startProduct(t, bin)
	relayAddr := relay.tcp.Addr().String()
	imported := p.cli("import", "link", "socks://"+relayAddr+"#r43-8-local")
	counts, _ := p.data(imported)["records"].(map[string]any)
	if v, _ := counts["valid"].(float64); v != 1 {
		t.Fatalf("import counts=%v, want one valid SOCKS5 exit", counts)
	}
	rows, _ := p.data(p.cli("pool", "list"))["records"].([]any)
	if len(rows) != 1 {
		t.Fatalf("pool records=%d, want 1", len(rows))
	}
	id, _ := rows[0].(map[string]any)["id"].(string)
	p.cli("pool", "select", id)
	p.cli("mode", "all-proxy")

	baseCounters := p.counters()
	baseRSS := readProcRSS(p.cmd.Process.Pid)
	baseCPU := readProcCPU(p.cmd.Process.Pid)
	u := associate(t, p.sock)

	v4 := "203.0.113.7:9999"
	v6 := "[2001:db8::7]:9999"
	small := make([]byte, 1200)
	for i := range small {
		small[i] = byte(i)
	}

	// Payload boundaries: the pooled caps are 1472 (IPv4) and 1452 (IPv6).
	var payloadLog []string
	for _, c := range []struct {
		name string
		dest string
		size int
		pass bool
	}{
		{"ipv4-1472", v4, 1472, true},
		{"ipv4-1473", v4, 1473, false},
		{"ipv6-1452", v6, 1452, true},
		{"ipv6-1453", v6, 1453, false},
		{"quic-like-1200", v4, 1200, true},
		{"pq-like-9000", v4, 9000, false},
		{"large-60000", v4, 60000, false},
	} {
		payload := make([]byte, c.size)
		for i := range payload {
			payload[i] = byte(i)
		}
		if c.pass {
			sendEcho(t, u, c.dest, payload, 3*time.Second)
			payloadLog = append(payloadLog, fmt.Sprintf("%s=%d carried", c.name, c.size))
			continue
		}
		if err := u.send(c.dest, payload, 0); err != nil {
			t.Fatalf("%s send: %v", c.name, err)
		}
		if _, ok := u.recv(300 * time.Millisecond); ok {
			t.Fatalf("%s (%d bytes) was carried past the pooled cap", c.name, c.size)
		}
		payloadLog = append(payloadLog, fmt.Sprintf("%s=%d blocked", c.name, c.size))
	}
	wantBlocked := uint64(4)
	waitCounter(t, p, "blocked_payload", baseCounters["blocked_payload"]+wantBlocked, 3*time.Second)
	payloadLog = append(payloadLog, fmt.Sprintf("blocked_payload=%d", p.counters()["blocked_payload"]-baseCounters["blocked_payload"]))

	// FRAG != 0 is dropped before the address is considered.
	beforeFrag := p.counters()["blocked_frag"]
	if err := u.send(v4, small, 1); err != nil {
		t.Fatalf("frag send: %v", err)
	}
	waitCounter(t, p, "blocked_frag", beforeFrag+1, 2*time.Second)
	if _, ok := u.recv(200 * time.Millisecond); ok {
		t.Fatalf("a FRAG!=0 datagram was delivered")
	}
	t.Logf("payload: %s", strings.Join(payloadLog, " "))
	t.Logf("blocked_frag delta=%d", p.counters()["blocked_frag"]-beforeFrag)

	// Sequential latency baseline (same flow, 100 datagrams).
	var rtts []time.Duration
	for i := 0; i < 100; i++ {
		start := time.Now()
		sendEcho(t, u, v4, small, 3*time.Second)
		rtts = append(rtts, time.Since(start))
	}
	sort.Slice(rtts, func(i, j int) bool { return rtts[i] < rtts[j] })
	var sum time.Duration
	for _, d := range rtts {
		sum += d
	}
	t.Logf("sequential n=100 payload=1200 mean=%s p50=%s p95=%s max=%s throughput=%.0f pkt/s",
		(sum / time.Duration(len(rtts))).Round(time.Microsecond), rtts[50].Round(time.Microsecond),
		rtts[95].Round(time.Microsecond), rtts[len(rtts)-1].Round(time.Microsecond),
		float64(len(rtts))/sum.Seconds())

	// Windowed burst: 2000 datagrams, 16 in flight, same flow. The window is a
	// real in-flight bound: a permit is returned only when its echo arrives, so
	// this is the throughput cell, not an overflow cell.
	burstStart := time.Now()
	const burst = 2000
	const window = 16
	beforeBurst := p.counters()
	tokens := make(chan struct{}, window)
	for i := 0; i < window; i++ {
		tokens <- struct{}{}
	}
	gotCh := make(chan int, burst)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		deadline := time.Now().Add(30 * time.Second)
		for i := 0; i < burst; i++ {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return
			}
			p, ok := u.recv(remaining)
			if !ok {
				return
			}
			gotCh <- len(p)
			select {
			case tokens <- struct{}{}:
			default:
			}
		}
	}()
	for i := 0; i < burst; i++ {
		select {
		case <-tokens:
		case <-time.After(30 * time.Second):
			t.Fatalf("burst window stalled at %d/%d", i, burst)
		}
		if err := u.send(v4, small, 0); err != nil {
			t.Fatalf("burst send: %v", err)
		}
	}
	select {
	case <-readerDone:
	case <-time.After(3 * time.Second):
		_ = u.sock.SetReadDeadline(time.Now())
		<-readerDone
	}
	close(gotCh)
	got := 0
	bad := 0
	for n := range gotCh {
		got++
		if n != len(small) {
			bad++
		}
	}
	elapsed := time.Since(burstStart)
	afterBurst := p.counters()
	peakRSS := p.maxRSS.Load()
	cpu := readProcCPU(p.cmd.Process.Pid)
	t.Logf("burst n=%d window=%d echoed=%d elapsed=%s throughput=%.0f pkt/s %.1f MiB/s bad=%d blocked_pool_delta=%d blocked_direct_delta=%d rss_kb=%d->%d peak=%d cpu_ticks=%d",
		burst, window, got, elapsed.Round(time.Millisecond), float64(got)/elapsed.Seconds(),
		float64(got*len(small))/elapsed.Seconds()/1048576, bad,
		afterBurst["blocked_pool"]-beforeBurst["blocked_pool"],
		afterBurst["blocked_direct_rejected"]-beforeBurst["blocked_direct_rejected"],
		baseRSS, readProcRSS(p.cmd.Process.Pid), peakRSS, cpu-baseCPU)

	// Deliberate overflow: a fresh association sends 2000 datagrams with no
	// reader in flight. The product must count what it drops; kernel socket
	// drops are outside the product and are reported as a measurement limit.
	overU := associate(t, p.sock)
	beforeOver := p.counters()
	const overBurst = 128
	for i := 0; i < overBurst; i++ {
		if err := overU.send(v4, small, 0); err != nil {
			t.Fatalf("overflow send %d: %v", i, err)
		}
	}
	overGot := 0
	overDeadline := time.Now().Add(2 * time.Second)
	for {
		remaining := time.Until(overDeadline)
		if remaining <= 0 {
			break
		}
		p, ok := overU.recv(remaining)
		if !ok {
			break
		}
		if len(p) == len(small) {
			overGot++
		}
	}
	afterOver := p.counters()
	overDrops := (afterOver["blocked_pool"] - beforeOver["blocked_pool"]) +
		(afterOver["blocked_direct_rejected"] - beforeOver["blocked_direct_rejected"])
	t.Logf("overflow_burst n=%d echoed=%d product_drops=%d unexplained=%d",
		overBurst, overGot, overDrops, int64(overBurst-overGot)-int64(overDrops))

	// WebRTC-like many flows: 6 associations x 32 destinations x 4 datagrams.
	beforeMany := p.counters()
	baselineOpen := p.openConnections()
	assocs := []*udpClient{u}
	for i := 0; i < 5; i++ {
		assocs = append(assocs, associate(t, p.sock))
	}
	manyStart := time.Now()
	total := len(assocs) * 32 * 4
	results := make(chan int, total)
	var wg sync.WaitGroup
	for ai, a := range assocs {
		wg.Add(1)
		go func(ai int, a *udpClient) {
			defer wg.Done()
			for d := 0; d < 32; d++ {
				dest := fmt.Sprintf("203.0.113.9:%d", 10000+ai*100+d)
				for n := 0; n < 4; n++ {
					if err := a.send(dest, small, 0); err != nil {
						results <- -1
						continue
					}
					p, ok := a.recv(5 * time.Second)
					if !ok {
						results <- -1
						continue
					}
					results <- len(p)
				}
			}
		}(ai, a)
	}
	wg.Wait()
	close(results)
	badMany := 0
	for n := range results {
		if n != len(small) {
			badMany++
		}
	}
	openAfter := p.openConnections()
	afterMany := p.counters()
	t.Logf("many_flows associations=%d destinations=%d datagrams=%d bad=%d elapsed=%s open_connections=%d->%d blocked_pool_delta=%d blocked_direct_delta=%d rss_peak_kb=%d",
		len(assocs), len(assocs)*32, total, badMany, time.Since(manyStart).Round(time.Millisecond),
		baselineOpen, openAfter,
		afterMany["blocked_pool"]-beforeMany["blocked_pool"],
		afterMany["blocked_direct_rejected"]-beforeMany["blocked_direct_rejected"], p.maxRSS.Load())

	// Per-association flow cap: 300 distinct destinations from one association.
	// Pace the sends so the relay socket does not drop them in the kernel before
	// the frontend can apply the documented 256-flow cap.
	time.Sleep(750 * time.Millisecond)
	capStart := p.counters()["blocked_pool"]
	capU := associate(t, p.sock)
	capTotal := 300
	for i := 0; i < capTotal; i++ {
		dest := fmt.Sprintf("203.0.113.10:%d", 20000+i)
		if err := capU.send(dest, []byte("flow-cap"), 0); err != nil {
			t.Fatalf("cap send %d: %v", i, err)
		}
		if i%8 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	wantCap := capTotal - 256
	waitCounter(t, p, "blocked_pool", capStart+uint64(wantCap), 5*time.Second)
	t.Logf("per_association_cap destinations=%d expected_drops=%d blocked_pool_delta=%d open_connections=%d",
		capTotal, wantCap, p.counters()["blocked_pool"]-capStart, p.openConnections())

	// High-churn short associations: 32 associations x 8 destinations x 1
	// datagram, each association closed after its flows. Bounded at 256
	// datagrams/flows, well below the 2048 global and 256 per-association caps.
	churnStart := time.Now()
	beforeChurn := p.counters()
	const churnAssocs = 32
	const churnDest = 8
	churnOK, churnBad := 0, 0
	for a := 0; a < churnAssocs; a++ {
		c := associate(t, p.sock)
		for d := 0; d < churnDest; d++ {
			dest := fmt.Sprintf("203.0.113.11:%d", 30000+a*churnDest+d)
			if err := c.send(dest, []byte("churn"), 0); err != nil {
				churnBad++
				continue
			}
			got, ok := c.recv(2 * time.Second)
			if !ok || len(got) != len("churn") {
				churnBad++
				continue
			}
			churnOK++
		}
		_ = c.control.Close()
		_ = c.sock.Close()
	}
	afterChurn := p.counters()
	t.Logf("high_churn associations=%d per_assoc=%d datagrams=%d echoed=%d bad=%d elapsed=%s blocked_pool_delta=%d blocked_direct_delta=%d",
		churnAssocs, churnDest, churnAssocs*churnDest, churnOK, churnBad,
		time.Since(churnStart).Round(time.Millisecond),
		afterChurn["blocked_pool"]-beforeChurn["blocked_pool"],
		afterChurn["blocked_direct_rejected"]-beforeChurn["blocked_direct_rejected"])

	finalRSS := readProcRSS(p.cmd.Process.Pid)
	finalCPU := readProcCPU(p.cmd.Process.Pid)
	t.Logf("product baseline rss_kb=%d peak_rss_kb=%d final_rss_kb=%d cpu_ticks_total=%d",
		baseRSS, p.maxRSS.Load(), finalRSS, finalCPU-baseCPU)
}

func TestProductCaps(t *testing.T) {
	skipUnlessSpike(t)
	bin := os.Getenv("RL_BIN")
	if bin == "" {
		t.Skip("set RL_BIN to a built routelatch binary")
	}
	runProductCaps(t, bin)
}
