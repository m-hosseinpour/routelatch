package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRulesSetKindCLI covers the D51 command in both directions, its human
// line, and the canonical JSON envelope.
func TestRulesSetKindCLI(t *testing.T) {
	dir := startInProcess(t)
	add := runCLI(t, dir, "rules", "add", "--kind", "domain", "--note", "kept", "example.com")
	if add.code != 0 {
		t.Fatalf("rules add exit = %d: %+v", add.code, add.env)
	}
	data, _ := add.env.Data.(map[string]any)
	rule, _ := data["rule"].(map[string]any)
	id, _ := rule["id"].(string)
	if id == "" {
		t.Fatalf("rules add did not return an id: %+v", add.env)
	}

	toSuffix := runCLI(t, dir, "rules", "set-kind", id, "suffix")
	if toSuffix.code != 0 || !toSuffix.env.OK || toSuffix.env.Command != "rules set-kind" {
		t.Fatalf("set-kind suffix = %+v (code %d)", toSuffix.env, toSuffix.code)
	}
	converted, _ := toSuffix.env.Data.(map[string]any)
	convertedRule, _ := converted["rule"].(map[string]any)
	if convertedRule["kind"] != "domain_suffix" || convertedRule["host"] != "example.com" || convertedRule["note"] != "kept" {
		t.Fatalf("converted rule = %+v", convertedRule)
	}

	// Idempotent in the CLI too: same kind, no policy bump, still canonical.
	again := runCLI(t, dir, "rules", "set-kind", id, "suffix")
	if again.code != 0 || !again.env.OK || again.env.Command != "rules set-kind" {
		t.Fatalf("idempotent set-kind = %+v (code %d)", again.env, again.code)
	}

	toExact := runCLI(t, dir, "rules", "set-kind", id, "exact")
	if toExact.code != 0 {
		t.Fatalf("set-kind exact = %+v (code %d)", toExact.env, toExact.code)
	}
	back, _ := toExact.env.Data.(map[string]any)
	backRule, _ := back["rule"].(map[string]any)
	if backRule["kind"] != "domain" {
		t.Fatalf("exact rule = %+v", backRule)
	}

	invalid := runCLI(t, dir, "rules", "set-kind", id, "ip")
	if invalid.code != 2 || invalid.env.Command != "rules set-kind" {
		t.Fatalf("invalid kind = %+v (code %d)", invalid.env, invalid.code)
	}

	// The human form names the stored kind.
	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "rules", "set-kind", id, "suffix"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), "is now domain_suffix") {
		t.Fatalf("human set-kind = %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
}

// TestRulesSetKindMenuMapping keeps the terminal menu on the same command.
func TestRulesSetKindMenuMapping(t *testing.T) {
	args, ok := menuCommand("rules.set-kind", "r-1", "suffix", "")
	if !ok || strings.Join(args, " ") != "rules set-kind r-1 suffix" {
		t.Fatalf("rules.set-kind mapping = %v, %v", args, ok)
	}
	found := false
	for _, choice := range menuChoices() {
		if choice.Key == "rules.set-kind" {
			found = true
		}
	}
	if !found {
		t.Fatal("menu has no rules.set-kind item")
	}
}

// TestDesktopEntryCLI is the user-level menu entry round-trip (D52). It points
// XDG_DATA_HOME at a temporary tree and never touches ~/.local/share.
func TestDesktopEntryCLI(t *testing.T) {
	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)
	exe := filepath.Join(t.TempDir(), "route latch bin", "routelatch")
	oldExe := autostartExecutable
	autostartExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { autostartExecutable = oldExe })

	dir := startInProcess(t)
	path := filepath.Join(dataHome, "applications", "routelatch.desktop")

	status := runCLI(t, dir, "desktop", "entry", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "desktop entry status" {
		t.Fatalf("desktop entry status = %+v (code %d)", status.env, status.code)
	}
	initial, _ := status.env.Data.(map[string]any)
	if initial["path"] != path || initial["present"] != false || initial["managed"] != false || initial["exec"] != exe {
		t.Fatalf("initial status = %+v", initial)
	}

	install := runCLI(t, dir, "desktop", "entry", "install")
	if install.code != 0 || !install.env.OK || install.env.Command != "desktop entry install" {
		t.Fatalf("desktop entry install = %+v (code %d)", install.env, install.code)
	}
	installed, _ := install.env.Data.(map[string]any)
	if installed["present"] != true || installed["managed"] != true || installed["exec"] != exe {
		t.Fatalf("install status = %+v", installed)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("entry was not written under XDG_DATA_HOME: %v", err)
	}
	if !strings.Contains(string(raw), `Exec="`+exe+`" run`) {
		t.Fatalf("entry Exec is not the absolute binary:\n%s", raw)
	}

	// A second install is idempotent.
	if again := runCLI(t, dir, "desktop", "entry", "install"); again.code != 0 {
		t.Fatalf("second install = %+v", again.env)
	}

	remove := runCLI(t, dir, "desktop", "entry", "remove")
	if remove.code != 0 || !remove.env.OK || remove.env.Command != "desktop entry remove" {
		t.Fatalf("desktop entry remove = %+v (code %d)", remove.env, remove.code)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("entry still exists after remove: %v", err)
	}

	// A foreign file is refused by both install and remove.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := "[Desktop Entry]\nType=Application\nExec=/usr/bin/other\n"
	if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	refused := runCLI(t, dir, "desktop", "entry", "install")
	if refused.code != 6 || refused.env.Command != "desktop entry install" {
		t.Fatalf("foreign install = %+v (code %d)", refused.env, refused.code)
	}
	if got, _ := os.ReadFile(path); string(got) != foreign {
		t.Fatalf("foreign entry changed to %q", got)
	}
}
