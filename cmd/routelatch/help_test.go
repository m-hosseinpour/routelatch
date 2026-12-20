package main

import (
	"strings"
	"testing"
)

// TestExplicitHelpForEveryCommand exercises both documented help forms for
// every registry entry: `help <path>` and `<path> --help`. It stays
// substring-based so wording can change without rewriting the test.
func TestExplicitHelpForEveryCommand(t *testing.T) {
	dir := t.TempDir()
	for _, entry := range helpEntries {
		fields := strings.Fields(entry.path)
		invocations := map[string][]string{
			"help command": append([]string{"help"}, fields...),
			"command flag": append(append([]string(nil), fields...), "--help"),
		}
		// `help --help` intentionally means global help, so the help page
		// itself is exercised with `help help`.
		if entry.path == "help" {
			invocations["command flag"] = []string{"help", "help"}
		}
		for name, args := range invocations {
			t.Run(entry.path+"/"+name, func(t *testing.T) {
				got := runCLI(t, dir, args...)
				if got.code != 0 {
					t.Fatalf("%v exit = %d, want 0 (stderr %q)", args, got.code, got.stderr)
				}
				if got.stdout != "" {
					t.Fatalf("%v wrote help to stdout: %q", args, got.stdout)
				}
				// Help text documents fixed identifiers such as
				// dns_resolver_invalid, so only the error: prefix means help
				// was mistaken for a command error.
				for _, marker := range []string{"error: invalid flag", "error: invalid argument", "error: invalid command", "error: unknown command", "error: unknown flag"} {
					if strings.Contains(got.stderr, marker) {
						t.Fatalf("%v reported help as invalid (%q): %q", args, marker, got.stderr)
					}
				}
				if !strings.Contains(got.stderr, entry.usage[0]) {
					t.Fatalf("%v missing usage %q:\n%s", args, entry.usage[0], got.stderr)
				}
				for _, field := range append(append([]helpField(nil), entry.args...), entry.flags...) {
					if !strings.Contains(got.stderr, field.spec) {
						t.Errorf("%v does not document %q:\n%s", args, field.spec, got.stderr)
					}
				}
				for _, child := range helpChildren(entry.path) {
					name := strings.TrimPrefix(child.path, entry.path+" ")
					if !strings.Contains(got.stderr, name) {
						t.Errorf("%v does not list subcommand %q:\n%s", args, name, got.stderr)
					}
				}
			})
		}
	}
}

// TestHelpDoesNotSayCoverage keeps operator-facing help on the product term
// "TUN"; "coverage" was internal design prose.
func TestHelpDoesNotSayCoverage(t *testing.T) {
	for _, entry := range helpEntries {
		texts := append([]string{entry.summary}, entry.notes...)
		for _, field := range append(append([]helpField(nil), entry.args...), entry.flags...) {
			texts = append(texts, field.desc)
		}
		for _, text := range texts {
			if strings.Contains(strings.ToLower(text), "coverage") {
				t.Errorf("%s help still says coverage: %q", entry.path, text)
			}
		}
	}
}

// TestHelpFlagsDocumentDefaultsAndRequiredForms keeps the two conventions the
// pages rely on: every flag names a default and every argument marks itself
// required (<...>) or optional ([...]).
func TestHelpFlagsDocumentDefaultsAndRequiredForms(t *testing.T) {
	for _, entry := range helpEntries {
		for _, flag := range entry.flags {
			if !strings.Contains(flag.desc, "default:") {
				t.Errorf("%s flag %q does not document its default: %q", entry.path, flag.spec, flag.desc)
			}
		}
		for _, arg := range entry.args {
			if !strings.HasPrefix(arg.spec, "<") && !strings.HasPrefix(arg.spec, "[") {
				t.Errorf("%s argument %q is neither required nor optional", entry.path, arg.spec)
			}
		}
	}
}

// TestGlobalUsageAndHiddenCommands derives the expected top-level commands from
// the registry, so the root usage cannot silently omit one.
func TestGlobalUsageAndHiddenCommands(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"help"}, {"--help"}, {"-h"}} {
		got := runCLI(t, dir, args...)
		if got.code != 0 {
			t.Fatalf("%v exit = %d, want 0", args, got.code)
		}
		for _, entry := range helpEntries {
			if !isTopLevelHelp(entry) {
				continue
			}
			if !strings.Contains(got.stderr, "  "+entry.path) {
				t.Errorf("%v does not list command %q:\n%s", args, entry.path, got.stderr)
			}
		}
		for _, hidden := range []string{"__app-supervisor", "__app-tray", "__tun-service"} {
			if strings.Contains(got.stderr, hidden) {
				t.Errorf("%v exposed hidden command %q:\n%s", args, hidden, got.stderr)
			}
		}
	}
}

// TestHiddenCommandsAbsentFromEveryPage checks every page, not just the root,
// in case a page ever mentions an internal entrypoint.
func TestHiddenCommandsAbsentFromEveryPage(t *testing.T) {
	dir := t.TempDir()
	for _, entry := range helpEntries {
		got := runCLI(t, dir, append([]string{"help"}, strings.Fields(entry.path)...)...)
		if got.code != 0 {
			t.Fatalf("help %s exit = %d", entry.path, got.code)
		}
		for _, hidden := range []string{"__app-supervisor", "__app-tray", "__tun-service"} {
			if strings.Contains(got.stderr, hidden) {
				t.Errorf("help %s exposed hidden command %q", entry.path, hidden)
			}
		}
	}
}

// TestExecDoesNotStealChildHelp keeps everything after the exec separator out
// of the help path, so `exec -- --help` still reaches the child command.
func TestExecDoesNotStealChildHelp(t *testing.T) {
	if path, ok := helpRequest([]string{"exec", "--", "--help"}); ok {
		t.Fatalf("exec -- --help was treated as help for %q", path)
	}
	for _, args := range [][]string{{"exec", "--help"}, {"exec", "help"}, {"exec", "-h"}} {
		if path, ok := helpRequest(args); !ok || path != "exec" {
			t.Fatalf("%v = %q/%v, want exec help", args, path, ok)
		}
	}
}

// TestUnknownHelpPathsPointAtHelp keeps a typo actionable and confirms help
// never falls through to a command parser.
func TestUnknownHelpPathsPointAtHelp(t *testing.T) {
	dir := t.TempDir()
	cases := [][]string{
		{"help", "frobnicate"},
		{"pool", "frobnicate"},
		{"rules", "frobnicate"},
		{"udp", "frobnicate"},
		{"config", "frobnicate"},
		{"service", "frobnicate"},
	}
	for _, args := range cases {
		got := runCLI(t, dir, args...)
		if got.code != 2 {
			t.Fatalf("%v exit = %d, want 2", args, got.code)
		}
		combined := got.stdout + got.stderr
		if !strings.Contains(combined, "routelatch help") {
			t.Fatalf("%v does not point at help: %q", args, combined)
		}
		if strings.Contains(combined, "invalid flag") {
			t.Fatalf("%v reported an invalid flag: %q", args, combined)
		}
	}
}
