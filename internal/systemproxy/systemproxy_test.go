package systemproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func testPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	aptDir := filepath.Join(root, "apt", "apt.conf.d")
	dnfDir := filepath.Join(root, "dnf", "libdnf5.conf.d")
	if err := os.MkdirAll(aptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dnfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return Paths{
		APT:  filepath.Join(aptDir, "95-routelatch-proxy.conf"),
		DNF5: filepath.Join(dnfDir, "95-routelatch-proxy.conf"),
	}
}

func TestValidateProxyAcceptsOnlyLoopbackHTTP(t *testing.T) {
	got, err := ValidateProxy("http://127.0.0.1:8317")
	if err != nil || got != "http://127.0.0.1:8317" {
		t.Fatalf("valid proxy = %q, %v", got, err)
	}
	got, err = ValidateProxy("http://[::1]:8317/")
	if err != nil || got != "http://[::1]:8317" {
		t.Fatalf("valid IPv6 proxy = %q, %v", got, err)
	}
	for _, raw := range []string{
		"", "https://127.0.0.1:8317", "http://proxy.example:8317",
		"http://127.0.0.1", "http://127.0.0.1:0", "http://127.0.0.1:8317/path",
		"http://user:pass@127.0.0.1:8317", "http://127.0.0.1:8317?x=1",
		"http://127.0.0.1:8317\"", "http://127.0.0.1:8317 #x",
	} {
		if _, err := ValidateProxy(raw); err == nil {
			t.Fatalf("ValidateProxy(%q) succeeded", raw)
		}
	}
}

func TestApplyInspectRevertRoundTrip(t *testing.T) {
	paths := testPaths(t)
	result, err := Apply(paths, "http://127.0.0.1:8317")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !result.Applied || !result.Changed || len(result.Files) != 2 {
		t.Fatalf("apply result = %+v", result)
	}
	apt, err := os.ReadFile(paths.APT)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(apt), "Acquire::http::Proxy \"http://127.0.0.1:8317/\"") ||
		!strings.Contains(string(apt), "Acquire::https::Proxy \"http://127.0.0.1:8317/\"") {
		t.Fatalf("APT content = %q", apt)
	}
	dnf, err := os.ReadFile(paths.DNF5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dnf), "[main]\nproxy=http://127.0.0.1:8317\n") {
		t.Fatalf("DNF5 content = %q", dnf)
	}
	if mode := fileMode(t, paths.APT); mode != 0o644 {
		t.Fatalf("APT mode = %o", mode)
	}
	inspection, err := Inspect(paths, "http://127.0.0.1:8317")
	if err != nil || !inspection.Applied || inspection.Changed {
		t.Fatalf("inspect = %+v, %v", inspection, err)
	}
	for _, file := range inspection.Files {
		if !file.Managed || file.Drifted || !file.Present {
			t.Fatalf("file state = %+v", file)
		}
	}
	// A second apply is a no-op.
	second, err := Apply(paths, "http://127.0.0.1:8317")
	if err != nil || second.Changed {
		t.Fatalf("second apply = %+v, %v", second, err)
	}
	drifted, err := Inspect(paths, "http://127.0.0.1:9317")
	if err != nil || !drifted.Applied || !drifted.Files[0].Drifted {
		t.Fatalf("drift inspect = %+v, %v", drifted, err)
	}
	reverted, err := Revert(paths)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if !reverted.Changed || reverted.Applied {
		t.Fatalf("revert = %+v", reverted)
	}
	for _, path := range []string{paths.APT, paths.DNF5} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists after revert (err=%v)", path, err)
		}
	}
}

func TestManagedFilesPresentIsReadOnlyAndMarkerAware(t *testing.T) {
	paths := testPaths(t)
	if ManagedFilesPresentAt(paths) {
		t.Fatal("empty tree reported managed files")
	}
	if _, err := Apply(paths, "http://127.0.0.1:8317"); err != nil {
		t.Fatal(err)
	}
	if !ManagedFilesPresentAt(paths) {
		t.Fatal("applied files were not detected")
	}
	if err := os.Remove(paths.APT); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.DNF5, []byte("[main]\nproxy=http://foreign:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ManagedFilesPresentAt(paths) {
		t.Fatal("a foreign file was treated as managed")
	}
}

func TestForeignFileIsNeverOverwrittenOrRemoved(t *testing.T) {
	paths := testPaths(t)
	if err := os.WriteFile(paths.APT, []byte("Acquire::http::Proxy \"http://foreign:1/\";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(paths, "http://127.0.0.1:8317")
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("apply error = %v, want ConflictError", err)
	}
	if _, err := os.Stat(paths.DNF5); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("DNF5 was written despite the APT conflict (err=%v)", err)
	}
	reverted, err := Revert(paths)
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if !strings.Contains(reverted.Notice, "not managed by RouteLatch") {
		t.Fatalf("revert notice = %q", reverted.Notice)
	}
	content, err := os.ReadFile(paths.APT)
	if err != nil || !strings.Contains(string(content), "http://foreign:1/") {
		t.Fatalf("foreign file changed: %q, %v", content, err)
	}
}

func TestUnsupportedManagerIsANotice(t *testing.T) {
	root := t.TempDir()
	paths := Paths{
		APT:  filepath.Join(root, "missing-apt", "95.conf"),
		DNF5: filepath.Join(root, "missing-dnf", "95.conf"),
	}
	result, err := Apply(paths, "http://127.0.0.1:8317")
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.Applied || !strings.Contains(result.Notice, "no supported") {
		t.Fatalf("result = %+v", result)
	}
}

func TestHandleRequiresTheAllowedPeerAndWritesOnlyAfterApply(t *testing.T) {
	paths := testPaths(t)
	var out bytes.Buffer
	request := `{"op":"apply","proxy":"http://127.0.0.1:8317"}` + "\n"
	if err := Handle(context.Background(), strings.NewReader(request), &out, 1000, 1000, "http://127.0.0.1:8317", paths); err != nil {
		t.Fatalf("handle: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !resp.Applied {
		t.Fatalf("response = %+v", resp)
	}
	out.Reset()
	if err := Handle(context.Background(), strings.NewReader(request), &out, 1001, 1000, "http://127.0.0.1:8317", paths); err == nil {
		t.Fatal("handle accepted another uid")
	}
	if !strings.Contains(out.String(), "not available") {
		t.Fatalf("denied response = %q", out.String())
	}
}

func TestHandleRefusesADifferentListener(t *testing.T) {
	paths := testPaths(t)
	var out bytes.Buffer
	request := `{"op":"apply","proxy":"http://127.0.0.1:9317"}` + "\n"
	if err := Handle(context.Background(), strings.NewReader(request), &out, 1000, 1000, "http://127.0.0.1:8317", paths); err == nil {
		t.Fatal("handle accepted a different listener")
	}
	if _, err := os.Stat(paths.APT); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("APT file was written despite the listener mismatch (err=%v)", err)
	}
}

func TestPeerUIDUsesSO_PEERCRED(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Skipf("socketpair: %v", err)
	}
	a, b := os.NewFile(uintptr(fds[0]), "a"), os.NewFile(uintptr(fds[1]), "b")
	defer a.Close()
	defer b.Close()
	uid, err := peerUID(a)
	if err != nil {
		t.Fatalf("peerUID: %v", err)
	}
	if uid != os.Getuid() {
		t.Fatalf("peer uid = %d, want %d", uid, os.Getuid())
	}
}

func TestClientRoundTripOverUnixSocket(t *testing.T) {
	paths := testPaths(t)
	dir := t.TempDir()
	socket := filepath.Join(dir, "control.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	done := make(chan error, 2)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		done <- Handle(context.Background(), conn, conn, 1000, 1000, "http://127.0.0.1:8317", paths)
	}()
	client := &Client{Path: socket, Timeout: time.Second}
	result, err := client.Apply(context.Background(), "http://127.0.0.1:8317")
	if err != nil || !result.Applied {
		t.Fatalf("client apply = %+v, %v", result, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("server: %v", err)
	}
	// The socket is gone after the single test listener; a missing socket is
	// the documented not-installed state.
	ln.Close()
	time.Sleep(10 * time.Millisecond)
	if _, err := client.Status(context.Background(), "http://127.0.0.1:8317"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("status on a closed socket = %v, want ErrUnavailable", err)
	}
}

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}
