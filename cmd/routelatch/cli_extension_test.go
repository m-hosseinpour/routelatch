package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// TestVersionFlagAliases covers D54: -v and --version are top-level aliases of
// version with the same human and JSON output, no extra arguments and the same
// behaviour after global flags.
func TestVersionFlagAliases(t *testing.T) {
	var wantOut, wantErr bytes.Buffer
	if code := Execute(context.Background(), []string{"version"}, &wantOut, &wantErr); code != 0 {
		t.Fatalf("version exit = %d", code)
	}
	for _, flag := range []string{"-v", "--version"} {
		var out, errOut bytes.Buffer
		if code := Execute(context.Background(), []string{flag}, &out, &errOut); code != 0 {
			t.Fatalf("%s exit = %d (stderr %s)", flag, code, errOut.String())
		}
		if out.String() != wantOut.String() || errOut.String() != wantErr.String() {
			t.Fatalf("%s output = %q/%q, want %q/%q", flag, out.String(), errOut.String(), wantOut.String(), wantErr.String())
		}
	}

	// Global flags may come before the alias.
	var out, errOut bytes.Buffer
	if code := Execute(context.Background(), []string{"--json", "--version"}, &out, &errOut); code != 0 {
		t.Fatalf("--json --version exit = %d (stderr %s)", code, errOut.String())
	}
	env := decodeEnvelope(t, out.String())
	if !env.OK || env.Command != "version" || env.SchemaVersion != 1 {
		t.Fatalf("--json --version envelope = %+v", env)
	}

	// A trailing argument is a usage error, exactly like the version command.
	dir := t.TempDir()
	for _, args := range [][]string{{"--version", "extra"}, {"-v", "extra"}} {
		got := runCLI(t, dir, args...)
		if got.code != int(contract.ExitUsage) {
			t.Fatalf("%v exit = %d, want 2 (%+v)", args, got.code, got.env)
		}
		if got.env.Command != "version" || got.env.Error == nil ||
			got.env.Error.Kind != contract.InvalidDestination ||
			!strings.Contains(got.env.Error.Message, "version takes no arguments") {
			t.Fatalf("%v envelope = %+v", args, got.env)
		}
	}

	// --version stays a value/flag for another command, never the version
	// command, so a command parser still owns it.
	got := runCLI(t, startInProcess(t), "mode", "--version")
	if got.code != int(contract.ExitUsage) || got.env.Command != "mode" {
		t.Fatalf("mode --version = %d %+v, want a mode usage error", got.code, got.env)
	}

	help := runCLI(t, dir, "help", "version")
	if help.code != 0 || !strings.Contains(help.stderr, "alias: -v, --version") {
		t.Fatalf("help version = %d, missing alias line:\n%s", help.code, help.stderr)
	}
}

// TestTopLevelCommandAliases covers st -> status and diag -> diagnose at
// dispatch and in help, while the envelope keeps the canonical command name.
func TestTopLevelCommandAliases(t *testing.T) {
	dir := startInProcess(t)

	status := runCLI(t, dir, "st")
	if status.code != 0 || !status.env.OK || status.env.Command != "status" {
		t.Fatalf("st = %+v (code %d)", status.env, status.code)
	}

	// No argument: the diagnose usage error still carries the canonical name.
	diag := runCLI(t, dir, "diag")
	if diag.code != int(contract.ExitUsage) || diag.env.Command != "diagnose" {
		t.Fatalf("diag = %d %+v", diag.code, diag.env)
	}
	if diag.env.Error == nil || !strings.Contains(diag.env.Error.Message, "diagnose needs one host:port") {
		t.Fatalf("diag error = %+v", diag.env.Error)
	}

	helpDir := t.TempDir()
	for _, tc := range []struct{ alias, page, want string }{
		{"st", "status", "routelatch [--json] [--data-dir DIR] status"},
		{"diag", "diagnose", "routelatch [--json] [--data-dir DIR] diagnose [--direct] [--pool] <host:port>"},
	} {
		help := runCLI(t, helpDir, "help", tc.alias)
		if help.code != 0 {
			t.Fatalf("help %s exit = %d", tc.alias, help.code)
		}
		if !strings.Contains(help.stderr, tc.want) {
			t.Fatalf("help %s did not show the %s page:\n%s", tc.alias, tc.page, help.stderr)
		}
		if !strings.Contains(help.stderr, "alias: "+tc.alias) {
			t.Fatalf("help %s has no alias line:\n%s", tc.alias, help.stderr)
		}
	}

	// Only the exact token is an alias; a longer word stays unknown.
	unknown := runCLI(t, helpDir, "sta")
	if unknown.code != int(contract.ExitUsage) || unknown.env.Error == nil ||
		!strings.Contains(unknown.env.Error.Message, "unknown command: sta") {
		t.Fatalf("sta = %d %+v", unknown.code, unknown.env)
	}
}

// TestAliasTokensAsOperandsAreNotRewritten proves an alias word after the
// command position stays a normal operand.
func TestAliasTokensAsOperandsAreNotRewritten(t *testing.T) {
	dir := startInProcess(t)

	got := runCLI(t, dir, "rules", "remove", "st")
	if got.code != int(contract.ExitNotFound) || got.env.Command != "rules remove" {
		t.Fatalf("rules remove st = %d %+v", got.code, got.env)
	}
	if got.env.Error == nil || got.env.Error.Kind != contract.NotFound ||
		!strings.Contains(got.env.Error.Message, "rule st not found") {
		t.Fatalf("rules remove st error = %+v", got.env.Error)
	}
}

// TestEmptyValueSkipsPrefixMatching keeps the control message for an empty
// value instead of reporting it as an ambiguous prefix.
func TestEmptyValueSkipsPrefixMatching(t *testing.T) {
	dir := startInProcess(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"mode", ""}, "mode must be targeted"},
		{[]string{"udp", "mode", ""}, "udp mode must be off"},
	} {
		got := runCLI(t, dir, tc.args...)
		if got.code != int(contract.ExitUsage) || got.env.Error == nil {
			t.Fatalf("%v = %d %+v", tc.args, got.code, got.env)
		}
		if strings.Contains(got.env.Error.Message, "ambiguous") || !strings.Contains(got.env.Error.Message, tc.want) {
			t.Fatalf("%v message = %q, want %q", tc.args, got.env.Error.Message, tc.want)
		}
	}
}

// TestModeValuePrefixes expands every accepted prefix and checks that control
// sees the canonical value in the response and in the following status.
func TestModeValuePrefixes(t *testing.T) {
	dir := startInProcess(t)

	for _, tc := range []struct{ arg, want string }{
		{"t", "targeted"},
		{"all-p", "all-proxy"},
		{"all-d", "all-direct"},
	} {
		got := runCLI(t, dir, "mode", tc.arg)
		if got.code != 0 || !got.env.OK || got.env.Command != "mode" {
			t.Fatalf("mode %s = %+v (code %d)", tc.arg, got.env, got.code)
		}
		data, _ := got.env.Data.(map[string]any)
		if data["mode"] != tc.want {
			t.Fatalf("mode %s returned %v, want %s", tc.arg, data["mode"], tc.want)
		}
		status := runCLI(t, dir, "status")
		statusData, _ := status.env.Data.(map[string]any)
		if statusData["mode"] != tc.want {
			t.Fatalf("status after mode %s = %v", tc.arg, statusData["mode"])
		}
	}

	exact := runCLI(t, dir, "mode", "targeted")
	exactData, _ := exact.env.Data.(map[string]any)
	if exact.code != 0 || exactData["mode"] != "targeted" {
		t.Fatalf("mode targeted = %d %+v", exact.code, exact.env)
	}

	// Matching is case-sensitive; an unknown value keeps the existing control
	// validation instead of being expanded.
	for _, value := range []string{"T", "sideways"} {
		got := runCLI(t, dir, "mode", value)
		if got.code != int(contract.ExitUsage) || got.env.Error == nil || got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("mode %s = %d %+v, want invalid_destination/2", value, got.code, got.env)
		}
	}

	// stopped is last because leaving it in the same process needs a restart.
	stopped := runCLI(t, dir, "mode", "s")
	stoppedData, _ := stopped.env.Data.(map[string]any)
	if stopped.code != 0 || stoppedData["mode"] != "stopped" {
		t.Fatalf("mode s = %d %+v", stopped.code, stopped.env)
	}
}

// TestUDPModeValuePrefixes does the same for udp mode.
func TestUDPModeValuePrefixes(t *testing.T) {
	dir := startInProcess(t)

	for _, tc := range []struct{ arg, want string }{
		{"of", "off"},
		{"on-b", "on-block"},
		{"on-f", "on-fallback"},
	} {
		got := runCLI(t, dir, "udp", "mode", tc.arg)
		if got.code != 0 || !got.env.OK || got.env.Command != "udp mode" {
			t.Fatalf("udp mode %s = %+v (code %d)", tc.arg, got.env, got.code)
		}
		data, _ := got.env.Data.(map[string]any)
		if data["udp_mode"] != tc.want {
			t.Fatalf("udp mode %s returned %v, want %s", tc.arg, data["udp_mode"], tc.want)
		}
		status := runCLI(t, dir, "udp", "status")
		statusData, _ := status.env.Data.(map[string]any)
		if statusData["udp_mode"] != tc.want {
			t.Fatalf("udp status after udp mode %s = %v", tc.arg, statusData["udp_mode"])
		}
	}

	exact := runCLI(t, dir, "udp", "mode", "on-block")
	exactData, _ := exact.env.Data.(map[string]any)
	if exact.code != 0 || exactData["udp_mode"] != "on-block" {
		t.Fatalf("udp mode on-block = %d %+v", exact.code, exact.env)
	}

	unknown := runCLI(t, dir, "udp", "mode", "direct")
	if unknown.code != int(contract.ExitUsage) || unknown.env.Error == nil ||
		!strings.Contains(unknown.env.Error.Message, "udp mode must be") {
		t.Fatalf("udp mode direct = %d %+v", unknown.code, unknown.env)
	}
}

// TestAmbiguousValuePrefixesAreUsageErrors checks that every ambiguous prefix
// exits 2, names the candidates and changes nothing.
func TestAmbiguousValuePrefixesAreUsageErrors(t *testing.T) {
	dir := startInProcess(t)

	for _, tc := range []struct {
		args       []string
		command    string
		candidates []string
	}{
		{[]string{"mode", "a"}, "mode", []string{"all-proxy", "all-direct"}},
		{[]string{"mode", "all-"}, "mode", []string{"all-proxy", "all-direct"}},
		{[]string{"udp", "mode", "o"}, "udp mode", []string{"off", "on-block", "on-fallback"}},
		{[]string{"udp", "mode", "on-"}, "udp mode", []string{"on-block", "on-fallback"}},
	} {
		got := runCLI(t, dir, tc.args...)
		if got.code != int(contract.ExitUsage) || got.env.Error == nil ||
			got.env.Error.Kind != contract.InvalidDestination || got.env.Command != tc.command {
			t.Fatalf("%v = %d %+v", tc.args, got.code, got.env)
		}
		if !strings.Contains(got.env.Error.Message, "ambiguous") {
			t.Fatalf("%v message = %q", tc.args, got.env.Error.Message)
		}
		for _, candidate := range tc.candidates {
			if !strings.Contains(got.env.Error.Message, candidate) {
				t.Fatalf("%v message %q does not name %s", tc.args, got.env.Error.Message, candidate)
			}
		}
	}

	status := runCLI(t, dir, "status")
	data, _ := status.env.Data.(map[string]any)
	if status.code != 0 || data["mode"] != "targeted" {
		t.Fatalf("status after ambiguous prefixes = %d %+v", status.code, status.env)
	}
}

// TestResolvePrefixValueExactMatchWins pins the helper's precedence rule with a
// synthetic overlapping set, since the real canonical values do not overlap.
func TestResolvePrefixValueExactMatchWins(t *testing.T) {
	canonical := []string{"off", "offline"}

	got, err := resolvePrefixValue("mode", "off", canonical)
	if err != nil || got != "off" {
		t.Fatalf("exact off = (%q, %v)", got, err)
	}
	got, err = resolvePrefixValue("mode", "offl", canonical)
	if err != nil || got != "offline" {
		t.Fatalf("unique offl = (%q, %v)", got, err)
	}

	_, err = resolvePrefixValue("mode", "o", canonical)
	if err == nil {
		t.Fatal("ambiguous o was accepted")
	}
	var opErr *control.OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
		t.Fatalf("ambiguous error = %v, want usage", err)
	}
	for _, candidate := range canonical {
		if !strings.Contains(opErr.Message, candidate) {
			t.Fatalf("ambiguous message %q does not name %s", opErr.Message, candidate)
		}
	}

	got, err = resolvePrefixValue("mode", "sideways", canonical)
	if err != nil || got != "sideways" {
		t.Fatalf("unknown value = (%q, %v), want it unchanged", got, err)
	}
}

func decodeEnvelope(t *testing.T, raw string) contract.Envelope {
	t.Helper()
	var env contract.Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("invalid JSON envelope %q: %v", raw, err)
	}
	return env
}
