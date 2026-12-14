package main

import (
	"strings"
	"testing"
)

// TestMenuParityCommandsFromCLIOnly keeps the menu rows that used to exist only
// in the CLI mapped to exactly the documented command words.
func TestMenuParityCommandsFromCLIOnly(t *testing.T) {
	cases := []struct {
		key     string
		operand string
		kind    string
		want    string
	}{
		{"tun.setup", "", "", "tun setup"},
		{"tun.uninstall", "", "", "tun uninstall"},
		{"autostart.status", "", "", "autostart status"},
		{"autostart.enable", "", "", "autostart enable"},
		{"autostart.disable", "", "", "autostart disable"},
		{"env.socks", "on", "", "env socks on"},
		{"env.socks", "off", "", "env socks off"},
		{"env.system.setup", "", "", "env system setup"},
		{"env.system.uninstall", "", "", "env system uninstall"},
		{"desktop.entry.install", "", "", "desktop entry install"},
		{"desktop.entry.status", "", "", "desktop entry status"},
		{"desktop.entry.remove", "", "", "desktop entry remove"},
		{"pool.sources", "", "", "pool sources"},
		{"pool.repoint", "s-1", "/tmp/nodes.txt", "pool repoint s-1 /tmp/nodes.txt"},
		{"pool.remove-source", "s-1", "keep", "pool remove-source s-1"},
		{"pool.remove-source", "s-1", "purge", "pool remove-source --purge-records s-1"},
	}
	for _, tc := range cases {
		args, ok := menuCommand(tc.key, tc.operand, tc.kind, "")
		if !ok || strings.Join(args, " ") != tc.want {
			t.Errorf("%s mapping = %v, %v; want %q", tc.key, args, ok, tc.want)
		}
		if _, declared := menuChoiceByKey(tc.key); !declared {
			t.Errorf("%s has a mapping but no menu row", tc.key)
		}
	}
}

// TestMenuParityRowsAreGrouped keeps each new row reachable from the documented
// group and visible on a desktop session.
func TestMenuParityRowsAreGrouped(t *testing.T) {
	t.Setenv("DISPLAY", ":1")
	t.Setenv("WAYLAND_DISPLAY", "")
	groups := map[string]string{
		"tun.setup":             menuGroupRuntime,
		"tun.uninstall":         menuGroupRuntime,
		"autostart.status":      menuGroupRuntime,
		"autostart.enable":      menuGroupRuntime,
		"autostart.disable":     menuGroupRuntime,
		"env.socks":             menuGroupDiagnose,
		"env.system.setup":      menuGroupDiagnose,
		"env.system.uninstall":  menuGroupDiagnose,
		"desktop.entry.install": menuGroupDesktop,
		"desktop.entry.status":  menuGroupDesktop,
		"desktop.entry.remove":  menuGroupDesktop,
		"pool.sources":          menuGroupPool,
		"pool.remove-source":    menuGroupPool,
		"pool.repoint":          menuGroupPool,
	}
	for key, group := range groups {
		choice, ok := menuChoiceByKey(key)
		if !ok || choice.Group != group {
			t.Errorf("%s group = %q, want %q", key, choice.Group, group)
		}
		found := false
		for _, visible := range menuGroupChoices(group) {
			if visible.Key == key {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not visible in group %q", key, group)
		}
	}
}

// TestMenuParitySudoRowsSaySudo keeps a privileged helper row honest: the menu
// cannot elevate, so the label names sudo and the root guard owns the refusal.
func TestMenuParitySudoRowsSaySudo(t *testing.T) {
	for _, key := range []string{"tun.setup", "tun.uninstall", "env.system.setup", "env.system.uninstall"} {
		choice, ok := menuChoiceByKey(key)
		if !ok {
			t.Fatalf("missing menu row %q", key)
		}
		if !strings.Contains(choice.Label, "sudo") {
			t.Errorf("%s label does not name sudo: %q", key, choice.Label)
		}
	}
}

// TestMenuParityTunLabelIsTun pins the renamed phase row; the CLI verb and the
// menu key stay unchanged.
func TestMenuParityTunLabelIsTun(t *testing.T) {
	choice, ok := menuChoiceByKey("tun")
	if !ok || choice.Label != "TUN mode (system-wide)" {
		t.Fatalf("tun row = %+v, %v", choice, ok)
	}
	if args, ok := menuCommand("tun", "on", "", ""); !ok || strings.Join(args, " ") != "tun on" {
		t.Fatalf("tun on mapping = %v, %v", args, ok)
	}
}

// TestSourcePickOptions covers the live-source picker: repoint offers only the
// file-backed kinds, every label carries the id and record count, the last
// error is shown, and no path or origin leaks into a label.
func TestSourcePickOptions(t *testing.T) {
	sources := []any{
		map[string]any{"id": "s-file", "kind": "file", "records": float64(4), "path": "/private/nodes.txt"},
		map[string]any{"id": "s-sub", "kind": "subscription", "records": float64(9), "error": "last refresh failed"},
		map[string]any{"id": "s-v2", "kind": "v2rayn", "records": float64(2)},
	}
	all := sourcePickOptions(sources, false)
	if len(all) != 3 {
		t.Fatalf("all source options = %d, want 3", len(all))
	}
	if all[0].Value != "s-file" || all[1].Value != "s-sub" || all[2].Value != "s-v2" {
		t.Fatalf("source option values = %+v", all)
	}
	if !strings.Contains(all[0].Key, "s-file") || !strings.Contains(all[0].Key, "4 records") {
		t.Fatalf("source label = %q", all[0].Key)
	}
	if strings.Contains(all[0].Key, "/private/nodes.txt") {
		t.Fatalf("source label leaked a path: %q", all[0].Key)
	}
	if !strings.Contains(all[1].Key, "last refresh failed") {
		t.Fatalf("source label lost the last error: %q", all[1].Key)
	}
	fileOnly := sourcePickOptions(sources, true)
	if len(fileOnly) != 2 || fileOnly[0].Value != "s-file" || fileOnly[1].Value != "s-v2" {
		t.Fatalf("file source options = %+v", fileOnly)
	}
}

func menuChoiceByKey(key string) (menuChoice, bool) {
	for _, choice := range menuChoices() {
		if choice.Key == key {
			return choice, true
		}
	}
	return menuChoice{}, false
}
