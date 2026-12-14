package xrayexec

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperXray is a local stand-in for the real executable. It listens on
// every generated port, authenticates the generated SOCKS5 credentials and
// stays alive until killed. It proves the runtime's handshake readiness gate
// and handoff without starting a public exit.
func TestHelperXray(t *testing.T) {
	configPath := helperConfigPath()
	if configPath == "" {
		t.Skip("helper process")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "xray helper: read config:", err)
		os.Exit(2)
	}
	var cfg struct {
		Inbounds []struct {
			Listen   string `json:"listen"`
			Port     uint16 `json:"port"`
			Protocol string `json:"protocol"`
			Settings struct {
				Accounts []struct {
					User string `json:"user"`
					Pass string `json:"pass"`
				} `json:"accounts"`
			} `json:"settings"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintln(os.Stderr, "xray helper: decode config:", err)
		os.Exit(2)
	}
	for _, inbound := range cfg.Inbounds {
		if inbound.Listen != "127.0.0.1" || inbound.Protocol != "socks" || len(inbound.Settings.Accounts) != 1 {
			fmt.Fprintln(os.Stderr, "xray helper: unexpected inbound")
			os.Exit(2)
		}
		account := inbound.Settings.Accounts[0]
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", inbound.Listen, inbound.Port))
		if err != nil {
			fmt.Fprintln(os.Stderr, "xray helper: listen:", err)
			os.Exit(2)
		}
		go func(ln net.Listener) {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go serveHelperSOCKS(conn, account.User, account.Pass)
			}
		}(ln)
	}
	select {}
}

// TestHelperNonSOCKS accepts connections and closes them without a SOCKS5
// handshake. The runtime must refuse it even though the port is listening.
func TestHelperNonSOCKS(t *testing.T) {
	configPath := helperConfigPath()
	if configPath == "" {
		t.Skip("helper process")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "non-socks helper: read config:", err)
		os.Exit(2)
	}
	var cfg struct {
		Inbounds []struct {
			Listen string `json:"listen"`
			Port   uint16 `json:"port"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintln(os.Stderr, "non-socks helper: decode config:", err)
		os.Exit(2)
	}
	for _, inbound := range cfg.Inbounds {
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", inbound.Listen, inbound.Port))
		if err != nil {
			fmt.Fprintln(os.Stderr, "non-socks helper: listen:", err)
			os.Exit(2)
		}
		go func(ln net.Listener) {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}(ln)
	}
	select {}
}

func helperConfigPath() string {
	for i, arg := range os.Args {
		if arg == "-c" && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return ""
}

func serveHelperSOCKS(conn net.Conn, user, pass string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))

	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	method := byte(0xff)
	for _, offered := range methods {
		if offered == 0x02 {
			method = 0x02
			break
		}
	}
	if _, err := conn.Write([]byte{0x05, method}); err != nil || method != 0x02 {
		return
	}

	length := make([]byte, 2)
	if _, err := io.ReadFull(conn, length); err != nil || length[0] != 0x01 {
		return
	}
	username := make([]byte, int(length[1]))
	if _, err := io.ReadFull(conn, username); err != nil {
		return
	}
	passLength := make([]byte, 1)
	if _, err := io.ReadFull(conn, passLength); err != nil {
		return
	}
	password := make([]byte, int(passLength[0]))
	if _, err := io.ReadFull(conn, password); err != nil {
		return
	}
	if string(username) != user || string(password) != pass {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return
	}
	_, _ = conn.Write([]byte{0x01, 0x00})
}

func fakeExecutable(t *testing.T, dir string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatalf("absolute executable: %v", err)
	}
	path := filepath.Join(dir, "xray-fake")
	body := "#!/bin/sh\n" +
		"if [ \"$1\" = version ]; then\n" +
		"  printf 'Xray 1.260327.1 (Xray, Penetrates Everything.) 4d1bd21\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exec \"" + exe + "\" -test.run=^TestHelperXray$ \"$@\"\n"
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	return path
}

func scriptExecutable(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatalf("write script: %v", err)
	}
	return path
}

func TestNewValidatesPaths(t *testing.T) {
	if _, err := New(Options{ConfigDir: ""}); err == nil {
		t.Fatal("an empty config directory was accepted")
	}
	if _, err := New(Options{ConfigDir: "   "}); err == nil {
		t.Fatal("a whitespace config directory was accepted")
	}
	if _, err := New(Options{ConfigDir: t.TempDir(), Executable: "xray"}); err == nil {
		t.Fatal("a PATH-relative executable was accepted")
	}
	if _, err := New(Options{ConfigDir: t.TempDir(), Executable: "/usr/local/bin/xray"}); err != nil {
		t.Fatalf("absolute executable: %v", err)
	}
	if _, err := New(Options{ConfigDir: t.TempDir()}); err != nil {
		t.Fatalf("missing executable must fail closed later: %v", err)
	}
}

func TestSyncFailsClosedWithoutExecutable(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("sync without an executable reported success")
	}
	if rt.Healthy() {
		t.Fatal("a failed runtime is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("a failed runtime published a handoff")
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
}

func TestSyncEmptyStops(t *testing.T) {
	rt, err := New(Options{ConfigDir: t.TempDir(), Executable: "/does/not/exist"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Sync(context.Background(), nil); err != nil {
		t.Fatalf("empty sync: %v", err)
	}
	status := rt.Status()
	if status.Healthy || status.Running || status.Exits != 0 {
		t.Fatalf("empty status=%+v", status)
	}
}

func TestRuntimeLifecycle(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{Executable: fakeExecutable(t, dir), ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	exits := []Exit{testExit("x1", "rl-x1", vlessOutbound), testExit("x2", "rl-x2", trojanOutbound)}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := rt.Sync(ctx, exits); err != nil {
		t.Fatalf("sync: %v", err)
	}
	status := rt.Status()
	if !status.Healthy || !status.Running || status.Exits != 2 || status.PID <= 0 {
		t.Fatalf("status=%+v", status)
	}
	for _, tag := range []string{"rl-x1", "rl-x2"} {
		handoff, ok := rt.Handoff(tag)
		if !ok || handoff.Username == "" || handoff.Password == "" {
			t.Fatalf("handoff %s=%+v ok=%v", tag, handoff, ok)
		}
		conn, err := net.Dial("tcp", handoff.Address)
		if err != nil {
			t.Fatalf("handoff %s did not listen: %v", tag, err)
		}
		_ = conn.Close()
	}
	if _, ok := rt.Handoff("unknown"); ok {
		t.Fatal("an unknown tag produced a handoff")
	}
	byTag, _ := rt.Handoff("rl-x1")
	byID, ok := rt.HandoffByID("x1")
	if !ok || byID != byTag {
		t.Fatalf("id lookup does not match the tag lookup: ok=%v", ok)
	}
	if _, ok := rt.HandoffByID("unknown"); ok {
		t.Fatal("an unknown id produced a handoff")
	}

	info, err := os.Stat(filepath.Join(dir, configFileName))
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("config is readable by others: %v", info.Mode())
	}

	// A regeneration replaces the published credentials, not adds to them.
	first, _ := rt.Handoff("rl-x1")
	if err := rt.Sync(ctx, exits); err != nil {
		t.Fatalf("resync: %v", err)
	}
	second, _ := rt.Handoff("rl-x1")
	if first == second {
		t.Fatal("regeneration reused a handoff")
	}

	// A failed restart must withdraw the previous handoffs.
	bad := []Exit{testExit("x1", "rl-x1", `[]`)}
	if err := rt.Sync(ctx, bad); err == nil {
		t.Fatal("a malformed exit restarted the process")
	}
	if rt.Healthy() {
		t.Fatal("a failed restart is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("a failed restart kept a handoff")
	}

	if err := rt.Sync(ctx, exits); err != nil {
		t.Fatalf("recover: %v", err)
	}
	handoff, ok := rt.Handoff("rl-x1")
	if !ok {
		t.Fatal("recovered runtime has no handoff")
	}
	if err := rt.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if rt.Healthy() {
		t.Fatal("stopped runtime is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("stopped runtime published a handoff")
	}
	if _, ok := rt.HandoffByID("x1"); ok {
		t.Fatal("stopped runtime published an id handoff")
	}
	assertDialFails(t, handoff.Address)
	if err := rt.Stop(ctx); err != nil {
		t.Fatalf("second stop: %v", err)
	}
}

func assertDialFails(t *testing.T, address string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("listener %s still accepts after stop", address)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// reexecHelper runs one named test in this binary as the stand-in executable.
func reexecHelper(t *testing.T, dir, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		t.Fatalf("absolute executable: %v", err)
	}
	return scriptExecutable(t, dir, "xray-"+name, `exec "`+exe+`" -test.run=^`+name+`$ "$@"`)
}

func TestSyncRejectsNonSOCKSStandIn(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{Executable: reexecHelper(t, dir, "TestHelperNonSOCKS"), ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rt.startTimeout = 300 * time.Millisecond
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("a process that accepts TCP but does not speak SOCKS was reported ready")
	}
	if rt.Healthy() {
		t.Fatal("a non-SOCKS process is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("a non-SOCKS process published a handoff")
	}
}

func TestProcessGroupCleanupOnReadinessFailure(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	body := "/bin/sleep 30 &\necho $! > " + shellQuote(pidFile) + "\nexec /bin/sleep 30"
	rt, err := New(Options{Executable: scriptExecutable(t, dir, "xray-spawner", body), ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rt.startTimeout = 100 * time.Millisecond
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("a spawning process with no inbound was reported ready")
	}

	var pid int
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, err := os.ReadFile(pidFile)
		if err == nil {
			pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatalf("child pid %q: %v", raw, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child pid file did not appear: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	for {
		err := syscall.Kill(pid, 0)
		if err == syscall.ESRCH {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("spawned child %d survived the failed start (kill probe: %v)", pid, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSymlinkedConfigDirRejected(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "config")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{ConfigDir: link, Executable: "/usr/local/bin/xray"}); err == nil {
		t.Fatal("a symlinked config directory was accepted")
	}
	if _, err := writeConfig(link, []byte("{}")); err == nil {
		t.Fatal("a symlinked config directory was written")
	}
}

func TestWriteConfigOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	path, err := writeConfig(dir, []byte("{}"))
	if err != nil {
		t.Fatalf("write config: %v", err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("config directory mode=%v", dirInfo.Mode().Perm())
	}
	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("config file mode=%v", fileInfo.Mode().Perm())
	}
}

func TestStopRemovesConfig(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{Executable: fakeExecutable(t, dir), ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	path := filepath.Join(dir, configFileName)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config before stop: %v", err)
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("credential config survived stop: %v", err)
	}
}

func TestFailedStartRemovesConfig(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{
		Executable: scriptExecutable(t, dir, "xray-silent", "exec /bin/sleep 5"),
		ConfigDir:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.startTimeout = 100 * time.Millisecond
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("a silent process was reported ready")
	}
	if _, err := os.Stat(filepath.Join(dir, configFileName)); !os.IsNotExist(err) {
		t.Fatalf("credential config survived a failed start: %v", err)
	}
}

func TestStopInterruptsPendingStart(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{
		Executable: scriptExecutable(t, dir, "xray-slow", "exec /bin/sleep 30"),
		ConfigDir:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.startTimeout = 30 * time.Second

	done := make(chan error, 1)
	go func() {
		done <- rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)})
	}()
	configPath := filepath.Join(dir, configFileName)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(configPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the pending start never wrote its config")
		}
		time.Sleep(10 * time.Millisecond)
	}

	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	if err := rt.Stop(stopCtx); err != nil {
		t.Fatalf("stop during start: %v", err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("sync reported success after stop")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sync did not return after stop")
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("stop during start took %s", elapsed)
	}
	if rt.Healthy() {
		t.Fatal("a stopped runtime is healthy")
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("credential config survived stop during start: %v", err)
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func TestSyncReadinessTimeout(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{
		Executable: scriptExecutable(t, dir, "xray-silent", "exec /bin/sleep 5"),
		ConfigDir:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	rt.startTimeout = 100 * time.Millisecond
	started := time.Now()
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("a process with no inbound was reported ready")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("readiness timeout took %s", elapsed)
	}
	if rt.Healthy() {
		t.Fatal("a timed-out runtime is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("a timed-out runtime published a handoff")
	}
}

func TestSyncEarlyCrash(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{
		Executable: scriptExecutable(t, dir, "xray-crash", "exit 1"),
		ConfigDir:  dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := rt.Sync(context.Background(), []Exit{testExit("x1", "rl-x1", vlessOutbound)}); err == nil {
		t.Fatal("a crashing process was reported ready")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("early crash took %s to report", elapsed)
	}
	if rt.Healthy() {
		t.Fatal("a crashed runtime is healthy")
	}
	if _, ok := rt.Handoff("rl-x1"); ok {
		t.Fatal("a crashed runtime published a handoff")
	}
}

func TestProcessExitWithdrawsHandoffs(t *testing.T) {
	dir := t.TempDir()
	rt, err := New(Options{Executable: fakeExecutable(t, dir), ConfigDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	exits := []Exit{testExit("x1", "rl-x1", vlessOutbound), testExit("x2", "rl-x2", trojanOutbound)}
	if err := rt.Sync(context.Background(), exits); err != nil {
		t.Fatalf("sync: %v", err)
	}
	rt.mu.Lock()
	proc := rt.proc
	rt.mu.Unlock()
	if proc == nil {
		t.Fatal("no process after sync")
	}
	if err := proc.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for rt.Healthy() {
		if time.Now().After(deadline) {
			t.Fatal("a crashed process stayed healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, tag := range []string{"rl-x1", "rl-x2"} {
		if _, ok := rt.Handoff(tag); ok {
			t.Fatalf("%s survived the process exit", tag)
		}
	}
	if status := rt.Status(); status.Running || status.Exits != 0 {
		t.Fatalf("status after exit=%+v", status)
	}
	if err := rt.Stop(context.Background()); err != nil {
		t.Fatalf("stop after crash: %v", err)
	}
}

func TestVersion(t *testing.T) {
	dir := t.TempDir()
	version, err := Version(fakeExecutable(t, dir))
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if version != "1.260327.1" {
		t.Fatalf("version=%q", version)
	}
	if _, err := Version("xray"); err == nil {
		t.Fatal("a PATH-relative executable was accepted")
	}
	if _, err := Version(scriptExecutable(t, dir, "xray-no-version", "exit 1")); err == nil {
		t.Fatal("a failing version command was accepted")
	}
}

func TestParseVersion(t *testing.T) {
	cases := []struct {
		out  string
		want string
		ok   bool
	}{
		{"Xray 1.8.24 (Xray, Penetrates Everything.) 4d1bd21 (go1.22.5 linux/amd64)", "1.8.24", true},
		{"Xray v1.260327.1 (Xray, Penetrates Everything.)", "1.260327.1", true},
		{"", "", false},
		{"not a version", "", false},
	}
	for _, tc := range cases {
		got, ok := parseVersion(tc.out)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("parseVersion(%q)=(%q,%v), want (%q,%v)", tc.out, got, ok, tc.want, tc.ok)
		}
	}
}
