package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/store"
)

type envCLIHandler struct {
	mu       sync.Mutex
	requests []control.Request
}

func (h *envCLIHandler) Handle(_ context.Context, req control.Request) (any, error) {
	h.mu.Lock()
	h.requests = append(h.requests, req)
	h.mu.Unlock()
	switch req.Op {
	case control.OpEnv:
		return map[string]any{
			"HTTP_PROXY": "http://127.0.0.1:8317", "HTTPS_PROXY": "http://127.0.0.1:8317",
			"ALL_PROXY": "http://127.0.0.1:8317", "NO_PROXY": "localhost", "notice": "",
		}, nil
	case control.OpEnvStatus, control.OpEnvSet, control.OpEnvSocks:
		mode := "auto"
		socks := false
		switch req.Op {
		case control.OpEnvSet:
			mode = req.Mode
		case control.OpEnvSocks:
			socks = req.SOCKS == "on"
		}
		return map[string]any{
			"mode": mode, "follow_desktop": mode == "auto", "socks": socks, "applied": mode == "on",
			"applied_at": "", "desktop_applied": false,
			"files": []any{map[string]any{
				"path": "/home/u/.config/routelatch/env.sh", "scope": "shell-env",
				"present": mode == "on", "managed": mode == "on", "drifted": false,
			}},
			"keys":   []any{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"},
			"notice": "best-effort systemd notice",
		}, nil
	default:
		return nil, &contract.Failure{Kind: contract.Unsupported, Path: contract.PathLocal, Message: "unexpected op"}
	}
}

func (h *envCLIHandler) lastRequest(t *testing.T) control.Request {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) == 0 {
		t.Fatalf("no request reached the handler")
	}
	return h.requests[len(h.requests)-1]
}

func (h *envCLIHandler) requestCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.requests)
}

func startEnvCLIServer(t *testing.T) (string, *envCLIHandler) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rlcli-env")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	handler := &envCLIHandler{}
	srv, err := control.NewServer(control.ServerOptions{Path: paths.Socket, Handler: handler, AllowStale: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return dir, handler
}

func runEnvCLI(t *testing.T, dir string, args ...string) cliResult {
	t.Helper()
	return runCLI(t, dir, args...)
}

func TestCLIEnvBareStaysCompatible(t *testing.T) {
	dir, handler := startEnvCLIServer(t)
	result := runEnvCLI(t, dir, "env")
	if result.code != 0 || !result.env.OK || result.env.Command != "env" {
		t.Fatalf("env = %+v (code %d)", result.env, result.code)
	}
	if op := handler.lastRequest(t).Op; op != control.OpEnv {
		t.Fatalf("bare env sent %q, want %q", op, control.OpEnv)
	}

	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "env"}, &out, &errOut)
	want := "HTTP_PROXY=http://127.0.0.1:8317\n" +
		"HTTPS_PROXY=http://127.0.0.1:8317\n" +
		"ALL_PROXY=http://127.0.0.1:8317\n" +
		"NO_PROXY=localhost\n"
	if code != 0 || out.String() != want {
		t.Fatalf("human env output = %q (code %d), want %q", out.String(), code, want)
	}
}

func TestCLIEnvSubcommands(t *testing.T) {
	dir, handler := startEnvCLIServer(t)

	status := runEnvCLI(t, dir, "env", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "env status" {
		t.Fatalf("env status = %+v (code %d)", status.env, status.code)
	}
	if op := handler.lastRequest(t).Op; op != control.OpEnvStatus {
		t.Fatalf("env status sent %q", op)
	}
	data, _ := status.env.Data.(map[string]any)
	if data["mode"] != "auto" || data["follow_desktop"] != true {
		t.Fatalf("env status data = %v", data)
	}

	on := runEnvCLI(t, dir, "env", "on")
	if on.code != 0 || !on.env.OK || on.env.Command != "env set" {
		t.Fatalf("env on = %+v (code %d)", on.env, on.code)
	}
	req := handler.lastRequest(t)
	if req.Op != control.OpEnvSet || req.Mode != "on" {
		t.Fatalf("env on sent %+v", req)
	}

	for _, mode := range []string{"off", "auto"} {
		result := runEnvCLI(t, dir, "env", mode)
		if result.code != 0 {
			t.Fatalf("env %s exit = %d", mode, result.code)
		}
		if req := handler.lastRequest(t); req.Op != control.OpEnvSet || req.Mode != mode {
			t.Fatalf("env %s sent %+v", mode, req)
		}
	}
}

// D66: exec passes the bare env map through replaceProxyEnv, so a socks
// ALL_PROXY reaches the child as both ALL_PROXY and all_proxy while
// HTTP_PROXY stays HTTP.
func TestExecChildEnvironmentUsesSOCKSAllProxy(t *testing.T) {
	inherited := []string{
		"PATH=/usr/bin",
		"ALL_PROXY=http://old.example:1",
		"all_proxy=http://old.example:1",
		"HTTP_PROXY=http://old.example:1",
		"no_proxy=corp",
	}
	values := map[string]any{
		"HTTP_PROXY":  "http://127.0.0.1:8317",
		"HTTPS_PROXY": "http://127.0.0.1:8317",
		"ALL_PROXY":   "socks5h://127.0.0.1:8318",
		"NO_PROXY":    "localhost,127.0.0.1",
	}
	got := replaceProxyEnv(inherited, values)
	counts := map[string]int{}
	seen := map[string]string{}
	for _, entry := range got {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("child env entry without '=': %q", entry)
		}
		counts[key]++
		seen[key] = value
	}
	want := map[string]string{
		"PATH":       "/usr/bin",
		"HTTP_PROXY": "http://127.0.0.1:8317", "HTTPS_PROXY": "http://127.0.0.1:8317",
		"http_proxy": "http://127.0.0.1:8317", "https_proxy": "http://127.0.0.1:8317",
		"ALL_PROXY": "socks5h://127.0.0.1:8318", "all_proxy": "socks5h://127.0.0.1:8318",
		"NO_PROXY": "localhost,127.0.0.1", "no_proxy": "localhost,127.0.0.1",
	}
	for key, value := range want {
		if counts[key] != 1 || seen[key] != value {
			t.Fatalf("child env %s = %q (x%d), want exactly %q", key, seen[key], counts[key], value)
		}
	}
	for key := range seen {
		if _, ok := want[key]; !ok {
			t.Fatalf("child env kept an unexpected key %q", key)
		}
	}
}

func TestCLIEnvHumanStatus(t *testing.T) {
	dir, _ := startEnvCLIServer(t)
	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "env", "on"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("env on exit = %d (%s)", code, errOut.String())
	}
	for _, want := range []string{
		"env mode: on (follows desktop: no)",
		"applied: yes",
		"desktop proxy applied: no",
		"file: /home/u/.config/routelatch/env.sh (shell-env)",
		"keys: HTTP_PROXY, HTTPS_PROXY, ALL_PROXY, NO_PROXY",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("human output missing %q:\n%s", want, out.String())
		}
	}
	if !strings.Contains(errOut.String(), "notice: best-effort systemd notice") {
		t.Fatalf("human notice was not on stderr: %q", errOut.String())
	}
}

func TestCLIEnvRejectsUnknownForms(t *testing.T) {
	dir, handler := startEnvCLIServer(t)
	before := handler.requestCount()
	for _, args := range [][]string{
		{"env", "sideways"},
		{"env", "status", "extra"},
	} {
		result := runEnvCLI(t, dir, args...)
		if result.code != 2 {
			t.Fatalf("%v exit = %d, want 2", args, result.code)
		}
	}
	if got := handler.requestCount(); got != before {
		t.Fatalf("invalid forms reached the service (%d new requests)", got-before)
	}
}

func TestCLIEnvHelpPages(t *testing.T) {
	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"help", "env"}, &out, &errOut)
	if code != 0 || !strings.Contains(errOut.String(), "env [status|on|off|auto]") ||
		!strings.Contains(errOut.String(), "env socks on|off") {
		t.Fatalf("help env exit = %d, stderr:\n%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"help", "env", "on"}, &out, &errOut)
	if code != 0 || !strings.Contains(errOut.String(), "env on") {
		t.Fatalf("help env on exit = %d, stderr:\n%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"help", "env", "socks"}, &out, &errOut)
	if code != 0 || !strings.Contains(errOut.String(), "socks5h://") {
		t.Fatalf("help env socks exit = %d, stderr:\n%s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"help", "env", "system", "setup"}, &out, &errOut)
	if code != 0 || !strings.Contains(errOut.String(), "SUDO_UID") || !strings.Contains(errOut.String(), "PKEXEC_UID") {
		t.Fatalf("help env system setup exit = %d, stderr:\n%s", code, errOut.String())
	}
}

func TestCLIEnvSocksSubcommand(t *testing.T) {
	dir, handler := startEnvCLIServer(t)

	on := runEnvCLI(t, dir, "env", "socks", "on")
	if on.code != 0 || !on.env.OK || on.env.Command != "env socks" {
		t.Fatalf("env socks on = %+v (code %d)", on.env, on.code)
	}
	if req := handler.lastRequest(t); req.Op != control.OpEnvSocks || req.SOCKS != "on" {
		t.Fatalf("env socks on sent %+v", req)
	}

	// A unique prefix is expanded before control, which receives the canonical
	// value.
	off := runEnvCLI(t, dir, "env", "socks", "of")
	if off.code != 0 {
		t.Fatalf("env socks of exit = %d", off.code)
	}
	if req := handler.lastRequest(t); req.Op != control.OpEnvSocks || req.SOCKS != "off" {
		t.Fatalf("env socks of sent %+v", req)
	}

	// "o" is ambiguous between on and off and never reaches the service.
	before := handler.requestCount()
	ambiguous := runEnvCLI(t, dir, "env", "socks", "o")
	if ambiguous.code != 2 {
		t.Fatalf("env socks o exit = %d, want 2", ambiguous.code)
	}
	if got := handler.requestCount(); got != before {
		t.Fatalf("ambiguous env socks reached the service (%d new requests)", got-before)
	}

	// Human status includes the additive socks line.
	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "env", "socks", "on"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "socks5 ALL_PROXY: yes") {
		t.Fatalf("env socks human output = %q (code %d)", out.String(), code)
	}
}

func TestEnvMenuEntries(t *testing.T) {
	labels := map[string]string{}
	for _, choice := range menuChoices() {
		labels[choice.Key] = choice.Label
	}
	for _, key := range []string{"env.status", "env.mode"} {
		if labels[key] == "" {
			t.Fatalf("menu is missing %s", key)
		}
	}
	args, ok := menuCommand("env.status", "", "", "")
	if !ok || strings.Join(args, " ") != "env status" {
		t.Fatalf("env.status maps to %v", args)
	}
	args, ok = menuCommand("env.mode", "on", "", "")
	if !ok || strings.Join(args, " ") != "env on" {
		t.Fatalf("env.mode maps to %v", args)
	}
}
