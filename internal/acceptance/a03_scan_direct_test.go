package acceptance

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestA03ScanKeepsUnapprovedDirect pins the user-visible promise that a
// targeted pool with no usable exit (and a manual `pool.scan` over that pool)
// never touches unapproved traffic: those destinations keep using the direct
// path, listeners stay open, the mode/policy snapshot is unchanged and the
// process is not restarted. An approved destination stays fail-closed with
// pool_unavailable. The same direct guarantees hold during a manual scan in
// all-direct mode.
func TestA03ScanKeepsUnapprovedDirect(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}

	// Two exits whose transport probe blocks in the TLS handshake until the
	// configured timeout. TCP accept succeeds, so the scan is genuinely
	// in-flight for seconds instead of failing instantly.
	stalls := []*stallTLSListener{newStallTLSListener(t), newStallTLSListener(t)}
	var links strings.Builder
	for i, s := range stalls {
		fmt.Fprintf(&links, "trojan://pw-%d@127.0.0.1:%d?security=tls&sni=stall-%d.rl.test&type=tcp#stall-%d\n",
			i, s.port(), i, i)
	}
	linkPath := filepath.Join(t.TempDir(), "stalls.txt")
	if err := os.WriteFile(linkPath, []byte(links.String()), 0o600); err != nil {
		t.Fatalf("write stall links: %v", err)
	}

	svc := startService(t, env, dir, serviceConfig{
		Diagnostics: map[string]any{"enabled": false, "queue_limit": 8, "max_concurrent": 1, "retention_days": 30},
		Probes:      map[string]any{"targets": []string{}, "timeout_ms": 1200, "cooldown_base": 60, "cooldown_max": 900},
	})
	t.Cleanup(func() { _ = svc.stop() })

	directEcho := newEchoPeer(t)

	// Import the two stalled exits and approve one destination so the
	// fail-closed half of the matrix is observable.
	imported := svc.mustOK("import", "file", linkPath).mapData(t)
	records, _ := imported["records"].(map[string]any)
	if num(records["valid"]) != 2 {
		t.Fatalf("import valid=%v, want 2", records["valid"])
	}
	svc.mustOK("rules", "add", "--kind", "domain", "exact.rl.test")

	// Cool every record so the pool has no usable exit while the records stay
	// dialable for `pool.scan` (cooling is not an invalid/unsupported record).
	svc.mustOK("pool", "tcping")
	st := svc.mustOK("status").mapData(t)
	poolCounts, _ := st["pool"].(map[string]any)
	if num(poolCounts["usable"]) != 0 || num(poolCounts["cooling"]) != 2 {
		t.Fatalf("pool after cooling: %+v, want 0 usable and 2 cooling", poolCounts)
	}

	pid := svc.proc.Process.Pid
	before := svc.mustOK("status").mapData(t)
	wantMode := str(before["mode"])
	wantPolicy := num(before["policy_version"])
	listeners, _ := before["listeners"].(map[string]any)
	wantHTTP, wantSOCKS := str(listeners["http"]), str(listeners["socks"])

	// Hold one direct tunnel open across the scan: the scan writes health
	// only, so it must not close or disturb a live direct connection.
	holdConn, holdBr, holdCode, holdErr := connectHTTP(t, svc.httpAddr, fmt.Sprintf("127.0.0.1:%d", directEcho.port()))
	if holdErr != nil || holdCode != 200 {
		t.Fatalf("pre-scan direct tunnel: code=%d err=%v", holdCode, holdErr)
	}
	defer holdConn.Close()
	if got, err := tunnelEcho(t, holdConn, holdBr, "before-scan"); err != nil || got != "before-scan" {
		t.Fatalf("pre-scan direct echo: got=%q err=%v", got, err)
	}

	// Start a real `pool.scan` over the management socket (the tray's "Test real
	// delay" uses the same operation). It must stay in flight long enough
	// for live traffic to overlap it.
	scanDone := make(chan scanReply, 1)
	go func() {
		env, err := scanCall(svc, 0)
		scanDone <- scanReply{env: env, err: err}
	}()
	select {
	case reply := <-scanDone:
		t.Fatalf("pool.scan finished before it could overlap live traffic (err=%v)", reply.err)
	case <-time.After(250 * time.Millisecond):
	}

	// While the scan runs, unapproved traffic must keep working directly.
	deadline := time.Now().Add(1200 * time.Millisecond)
	directChecks := 0
	for time.Now().Before(deadline) {
		conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("127.0.0.1:%d", directEcho.port()))
		if err != nil || code != 200 {
			t.Fatalf("direct loopback during scan: code=%d err=%v", code, err)
		}
		got, err := tunnelEcho(t, conn, br, "scan-direct")
		_ = conn.Close()
		if err != nil || got != "scan-direct" {
			t.Fatalf("direct loopback echo during scan: got=%q err=%v", got, err)
		}

		sconn, scode, serr := socksConnect(t, svc.socksAddr, "127.0.0.1", int(directEcho.port()))
		if serr != nil || scode != 0x00 {
			t.Fatalf("SOCKS direct loopback during scan: reply=%#x err=%v", scode, serr)
		}
		got, err = tunnelEcho(t, sconn, bufio.NewReader(sconn), "socks-direct")
		_ = sconn.Close()
		if err != nil || got != "socks-direct" {
			t.Fatalf("SOCKS direct echo during scan: got=%q err=%v", got, err)
		}

		// An unapproved public destination stays on the direct path: it fails
		// with a direct error (the test resolver cannot reach it) and never
		// produces the pool_unavailable reply of the pool path.
		cc, _, ccode, creason, cerr := connectHTTPStatus(t, svc.httpAddr, fmt.Sprintf("rl-a03-scan-%d.invalid:443", directChecks))
		if cc != nil {
			_ = cc.Close()
		}
		if cerr != nil || !isDirectError(ccode) || strings.Contains(creason, "pool unavailable") {
			t.Fatalf("unapproved destination during scan: code=%d reason=%q err=%v, want a direct-path error", ccode, creason, cerr)
		}

		// The approved destination must stay fail-closed while no exit is
		// usable, even though the scan is writing health.
		ac, _, acode, areason, aerr := connectHTTPStatus(t, svc.httpAddr, "exact.rl.test:443")
		if ac != nil {
			_ = ac.Close()
		}
		if aerr != nil || acode != 502 || !strings.Contains(areason, "pool unavailable") {
			t.Fatalf("approved destination during scan: code=%d reason=%q err=%v, want 502 pool_unavailable", acode, areason, aerr)
		}

		// Management must stay responsive while the scan holds a request.
		started := time.Now()
		inScan := svc.mustOK("status").mapData(t)
		if elapsed := time.Since(started); elapsed > 2*time.Second {
			t.Fatalf("status took %s during the scan; management is starved", elapsed)
		}
		if num(inScan["policy_version"]) != wantPolicy || str(inScan["mode"]) != wantMode {
			t.Fatalf("status changed during scan: mode=%v policy=%v", inScan["mode"], inScan["policy_version"])
		}
		directChecks++
	}
	if directChecks == 0 {
		t.Fatal("no live request overlapped the scan")
	}

	var scan envelope
	select {
	case reply := <-scanDone:
		if reply.err != nil {
			t.Fatalf("pool.scan: %v", reply.err)
		}
		scan = reply.env
	case <-time.After(15 * time.Second):
		t.Fatal("pool.scan did not finish within 15s")
	}
	if !scan.OK {
		t.Fatalf("pool.scan failed: %+v", scan.Error)
	}
	var scanData map[string]any
	if err := json.Unmarshal(scan.Data, &scanData); err != nil {
		t.Fatalf("decode pool.scan: %v", err)
	}
	if num(scanData["tested"]) != 2 {
		t.Fatalf("pool.scan tested=%v, want 2 (the slow probes must actually run)", scanData["tested"])
	}
	if got, err := tunnelEcho(t, holdConn, holdBr, "after-scan"); err != nil || got != "after-scan" {
		t.Fatalf("a live direct tunnel did not survive the scan: got=%q err=%v", got, err)
	}

	// Routing state, listeners and process must be untouched by the scan.
	assertScanInvariants(t, svc, pid, wantMode, wantPolicy, wantHTTP, wantSOCKS)
	r.pass("A03", "a cooling targeted pool kept unapproved HTTP/SOCKS traffic direct through %d live requests during a real pool.scan, while the approved rule stayed 502 and routing/listeners/process were unchanged", directChecks)

	// Empty pool: the same direct guarantee, and the approved rule still fails
	// closed. A scan issued here has no work but must not change anything.
	for _, row := range svc.mustOK("pool", "list").list(t, "records") {
		svc.mustOK("pool", "remove", str(row["id"]))
	}
	// Removing a record is a policy change by design (§2.6), so the scan's
	// baseline is taken after the removals, not before them.
	emptyBase := svc.mustOK("status").mapData(t)
	emptyPolicy := num(emptyBase["policy_version"])
	emptyScan, err := scanCall(svc, 0)
	if err != nil {
		t.Fatalf("empty-pool pool.scan: %v", err)
	}
	if !emptyScan.OK {
		t.Fatalf("empty-pool pool.scan failed: %+v", emptyScan.Error)
	}
	conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("127.0.0.1:%d", directEcho.port()))
	if err != nil || code != 200 {
		t.Fatalf("direct loopback with an empty pool: code=%d err=%v", code, err)
	}
	if got, e := tunnelEcho(t, conn, br, "empty-direct"); e != nil || got != "empty-direct" {
		t.Fatalf("direct echo with an empty pool: got=%q err=%v", got, e)
	}
	_ = conn.Close()
	ac, _, acode, areason, aerr := connectHTTPStatus(t, svc.httpAddr, "exact.rl.test:443")
	if ac != nil {
		_ = ac.Close()
	}
	if aerr != nil || acode != 502 || !strings.Contains(areason, "pool unavailable") {
		t.Fatalf("approved destination with an empty pool: code=%d reason=%q err=%v, want 502 pool_unavailable", acode, areason, aerr)
	}
	assertScanInvariants(t, svc, pid, wantMode, emptyPolicy, wantHTTP, wantSOCKS)
	r.pass("A03", "an empty targeted pool kept a plain direct destination working and the approved rule at 502 while a pool.scan ran")

	// All-direct: a manual scan is allowed, but it must not disturb direct
	// routing either.
	svc.mustOK("mode", "all-direct")
	svc.mustOK("pool", "add", "--file", linkPath)
	allDirect := svc.mustOK("status").mapData(t)
	adPolicy := num(allDirect["policy_version"])
	if str(allDirect["mode"]) != "all-direct" {
		t.Fatalf("mode after switch = %q, want all-direct", allDirect["mode"])
	}
	allScan, scanErr := scanCall(svc, 0)
	if scanErr != nil {
		t.Fatalf("all-direct pool.scan: %v", scanErr)
	}
	if !allScan.OK {
		t.Fatalf("all-direct pool.scan failed: %+v", allScan.Error)
	}
	conn, br, code, err = connectHTTP(t, svc.httpAddr, fmt.Sprintf("127.0.0.1:%d", directEcho.port()))
	if err != nil || code != 200 {
		t.Fatalf("all-direct loopback after scan: code=%d err=%v", code, err)
	}
	if got, e := tunnelEcho(t, conn, br, "all-direct-echo"); e != nil || got != "all-direct-echo" {
		t.Fatalf("all-direct echo after scan: got=%q err=%v", got, e)
	}
	_ = conn.Close()
	// In all-direct an approved destination is direct, so a destination that
	// cannot be reached is a direct error rather than pool_unavailable.
	dc, _, dcode, dreason, derr := connectHTTPStatus(t, svc.httpAddr, "exact.rl.test:443")
	if dc != nil {
		_ = dc.Close()
	}
	if derr != nil || !isDirectError(dcode) || strings.Contains(dreason, "pool unavailable") {
		t.Fatalf("all-direct approved destination after scan: code=%d reason=%q err=%v, want a direct-path error", dcode, dreason, derr)
	}
	assertScanInvariants(t, svc, pid, "all-direct", adPolicy, wantHTTP, wantSOCKS)
	r.pass("A03", "all-direct kept direct traffic and its mode/policy/listeners unchanged across a manual pool.scan")
}

// TestA03EmptyPoolAtStartupKeepsDirect covers the other half of the report: a
// service that starts targeted with no exit at all must still serve unapproved
// traffic directly, while an approved destination fails closed.
func TestA03EmptyPoolAtStartupKeepsDirect(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	svc := startService(t, env, dir, serviceConfig{
		Diagnostics: map[string]any{"enabled": false, "queue_limit": 8, "max_concurrent": 1, "retention_days": 30},
		Probes:      map[string]any{"targets": []string{}, "timeout_ms": 1200, "cooldown_base": 60, "cooldown_max": 900},
	})
	t.Cleanup(func() { _ = svc.stop() })

	directEcho := newEchoPeer(t)
	svc.mustOK("rules", "add", "--kind", "domain", "exact.rl.test")

	// A scan over an empty pool is a completed no-op and must not change any
	// routing surface.
	base := svc.mustOK("status").mapData(t)
	if num(base["policy_version"]) == 0 {
		t.Fatalf("status has no policy version: %+v", base)
	}
	scan, err := scanCall(svc, 0)
	if err != nil {
		t.Fatalf("empty-pool pool.scan: %v", err)
	}
	if !scan.OK {
		t.Fatalf("empty-pool pool.scan failed: %+v", scan.Error)
	}
	var data map[string]any
	if err := json.Unmarshal(scan.Data, &data); err != nil {
		t.Fatalf("decode pool.scan: %v", err)
	}
	if num(data["tested"]) != 0 || num(data["next"]) != -1 {
		t.Fatalf("empty-pool scan = %+v, want tested 0 and next -1", data)
	}

	conn, br, code, err := connectHTTP(t, svc.httpAddr, fmt.Sprintf("127.0.0.1:%d", directEcho.port()))
	if err != nil || code != 200 {
		t.Fatalf("direct loopback with a startup-empty pool: code=%d err=%v", code, err)
	}
	if got, e := tunnelEcho(t, conn, br, "startup-empty"); e != nil || got != "startup-empty" {
		t.Fatalf("direct echo with a startup-empty pool: got=%q err=%v", got, e)
	}
	_ = conn.Close()

	sconn, scode, serr := socksConnect(t, svc.socksAddr, "127.0.0.1", int(directEcho.port()))
	if serr != nil || scode != 0x00 {
		t.Fatalf("SOCKS direct with a startup-empty pool: reply=%#x err=%v", scode, serr)
	}
	if got, e := tunnelEcho(t, sconn, bufio.NewReader(sconn), "startup-socks"); e != nil || got != "startup-socks" {
		t.Fatalf("SOCKS direct echo with a startup-empty pool: got=%q err=%v", got, e)
	}
	_ = sconn.Close()

	cc, _, ccode, creason, cerr := connectHTTPStatus(t, svc.httpAddr, "rl-a03-startup.invalid:443")
	if cc != nil {
		_ = cc.Close()
	}
	if cerr != nil || !isDirectError(ccode) || strings.Contains(creason, "pool unavailable") {
		t.Fatalf("unapproved destination with a startup-empty pool: code=%d reason=%q err=%v, want a direct-path error", ccode, creason, cerr)
	}

	ac, _, acode, areason, aerr := connectHTTPStatus(t, svc.httpAddr, "exact.rl.test:443")
	if ac != nil {
		_ = ac.Close()
	}
	if aerr != nil || acode != 502 || !strings.Contains(areason, "pool unavailable") {
		t.Fatalf("approved destination with a startup-empty pool: code=%d reason=%q err=%v, want 502 pool_unavailable", acode, areason, aerr)
	}

	listeners, _ := base["listeners"].(map[string]any)
	assertScanInvariants(t, svc, svc.proc.Process.Pid, str(base["mode"]), num(base["policy_version"]),
		str(listeners["http"]), str(listeners["socks"]))
	r.pass("A03", "a service started targeted with zero exits kept HTTP/SOCKS direct destinations working, left unapproved destinations on the direct path, and returned 502 for the approved rule")
}

// assertScanInvariants checks the documented "scan never changes app
// behaviour" promise: same process, same mode and policy version, listeners
// open on the same addresses.
func assertScanInvariants(t *testing.T, svc *service, pid int, mode string, policy int, httpAddr, socksAddr string) {
	t.Helper()
	if svc.Exited() {
		t.Fatalf("the service process exited during the scan: %v", svc.ExitErr())
	}
	if got := svc.proc.Process.Pid; got != pid {
		t.Fatalf("process pid changed %d→%d during the scan", pid, got)
	}
	st := svc.mustOK("status").mapData(t)
	if str(st["mode"]) != mode {
		t.Fatalf("mode changed during scan: %q→%q", mode, str(st["mode"]))
	}
	if num(st["policy_version"]) != policy {
		t.Fatalf("policy version changed during scan: %d→%d", policy, num(st["policy_version"]))
	}
	if selected := str(st["selected_exit"]); selected != "" {
		t.Fatalf("scan changed the active exit selection to %q; these scenarios are automatic", selected)
	}
	if st["ready"] != true || st["listeners_open"] != true {
		t.Fatalf("scan left the service not ready: ready=%v listeners_open=%v", st["ready"], st["listeners_open"])
	}
	listeners, _ := st["listeners"].(map[string]any)
	if str(listeners["http"]) != httpAddr || str(listeners["socks"]) != socksAddr {
		t.Fatalf("listener addresses changed during scan: %+v", listeners)
	}
}

type scanReply struct {
	env envelope
	err error
}

// scanCall issues one documented `pool.scan` management request over the Unix
// socket, exactly like the tray's "Test real delay" job. The acceptance suite
// does not import internal/control, so the request is raw JSON on the
// documented protocol. It returns errors instead of failing the test so a
// caller can run it from a goroutine.
func scanCall(svc *service, offset int) (envelope, error) {
	socket := filepath.Join(svc.dir, "run", "control.sock")
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return envelope{}, fmt.Errorf("dial management socket: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	req := map[string]any{"schema_version": 1, "op": "pool.scan", "offset": offset}
	raw, err := json.Marshal(req)
	if err != nil {
		return envelope{}, fmt.Errorf("marshal pool.scan: %w", err)
	}
	if _, err := conn.Write(append(raw, '\n')); err != nil {
		return envelope{}, fmt.Errorf("write pool.scan: %w", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		return envelope{}, fmt.Errorf("read pool.scan reply: %w", err)
	}
	var env envelope
	if err := json.Unmarshal([]byte(line), &env); err != nil {
		return envelope{}, fmt.Errorf("decode pool.scan reply %q: %w", strings.TrimSpace(line), err)
	}
	return env, nil
}

// stallTLSListener accepts TCP connections and never writes a byte, so a TLS
// transport probe blocks until its configured timeout. This makes a pool scan
// slow enough to overlap live traffic without any real destination contact.
type stallTLSListener struct {
	ln   net.Listener
	mu   sync.Mutex
	open []net.Conn
	once sync.Once
}

func newStallTLSListener(t *testing.T) *stallTLSListener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("stall listener: %v", err)
	}
	s := &stallTLSListener{ln: ln}
	go s.serve()
	t.Cleanup(s.close)
	return s
}

func (s *stallTLSListener) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.open = append(s.open, c)
		s.mu.Unlock()
		// Hold the connection; the TLS client waits for a hello we never send.
		_, _ = io.Copy(io.Discard, c)
	}
}

func (s *stallTLSListener) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *stallTLSListener) close() {
	s.once.Do(func() {
		_ = s.ln.Close()
		s.mu.Lock()
		open := s.open
		s.open = nil
		s.mu.Unlock()
		for _, c := range open {
			_ = c.Close()
		}
	})
}
