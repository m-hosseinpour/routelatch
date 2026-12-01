package main

import (
	"strings"
	"testing"
)

// TestShortAliasesKeepCanonicalEnvelopes covers D53: every short input spelling
// resolves to the documented subcommand, so the JSON command and the help page
// stay canonical.
func TestShortAliasesKeepCanonicalEnvelopes(t *testing.T) {
	dir := startInProcess(t)

	add := runCLI(t, dir, "rules", "add", "example.com")
	if add.code != 0 {
		t.Fatalf("rules add exit = %d: %+v", add.code, add.env)
	}
	data, _ := add.env.Data.(map[string]any)
	rule, _ := data["rule"].(map[string]any)
	id, _ := rule["id"].(string)
	if id == "" {
		t.Fatalf("rules add did not return an id: %+v", add.env)
	}

	list := runCLI(t, dir, "rules", "ls")
	if list.code != 0 || !list.env.OK || list.env.Command != "rules list" {
		t.Fatalf("rules ls = %+v (code %d)", list.env, list.code)
	}

	remove := runCLI(t, dir, "rules", "rm", id)
	if remove.code != 0 || !remove.env.OK || remove.env.Command != "rules remove" {
		t.Fatalf("rules rm = %+v (code %d)", remove.env, remove.code)
	}

	poolList := runCLI(t, dir, "pool", "ls")
	if poolList.code != 0 || !poolList.env.OK || poolList.env.Command != "pool list" {
		t.Fatalf("pool ls = %+v (code %d)", poolList.env, poolList.code)
	}

	poolRemove := runCLI(t, dir, "pool", "rm", "e-does-not-exist")
	if poolRemove.code != 5 || poolRemove.env.Command != "pool remove" {
		t.Fatalf("pool rm = %+v (code %d)", poolRemove.env, poolRemove.code)
	}

	proposals := runCLI(t, dir, "proposals", "ls")
	if proposals.code != 0 || !proposals.env.OK || proposals.env.Command != "proposals list" {
		t.Fatalf("proposals ls = %+v (code %d)", proposals.env, proposals.code)
	}

	// proposals has no remove subcommand, so its alias table has no rm and the
	// input still fails as an unknown subcommand.
	unknown := runCLI(t, dir, "proposals", "rm")
	if unknown.code != 2 || unknown.env.Error == nil || !strings.Contains(unknown.env.Error.Message, "unknown proposals subcommand: rm") {
		t.Fatalf("proposals rm = %d %+v", unknown.code, unknown.env)
	}
}

// TestAliasHelpResolvesToCanonicalPage proves help normalization happens before
// page lookup, so no separate alias page exists.
func TestAliasHelpResolvesToCanonicalPage(t *testing.T) {
	dir := t.TempDir()
	got := runCLI(t, dir, "help", "rules", "ls")
	if got.code != 0 {
		t.Fatalf("help rules ls exit = %d (%s)", got.code, got.stderr)
	}
	if !strings.Contains(got.stderr, "routelatch [--json] [--data-dir DIR] rules list") {
		t.Fatalf("help rules ls did not show the list page:\n%s", got.stderr)
	}
	if strings.Contains(got.stderr, "routelatch [--json] [--data-dir DIR] rules ls") {
		t.Fatalf("help rules ls invented an alias page:\n%s", got.stderr)
	}
}

// TestCanonicalPagesShowAliasLine keeps the one documented alias line on every
// canonical page that has one (D53).
func TestCanonicalPagesShowAliasLine(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ page, alias string }{
		{"rules list", "ls"},
		{"rules remove", "rm"},
		{"pool list", "ls"},
		{"pool remove", "rm"},
		{"proposals list", "ls"},
	} {
		got := runCLI(t, dir, append([]string{"help"}, strings.Fields(tc.page)...)...)
		if got.code != 0 {
			t.Fatalf("help %s exit = %d", tc.page, got.code)
		}
		if !strings.Contains(got.stderr, "alias: "+tc.alias) {
			t.Errorf("help %s has no 'alias: %s' line:\n%s", tc.page, tc.alias, got.stderr)
		}
	}
}

func TestNormalizeAliases(t *testing.T) {
	cases := []struct{ in, want string }{
		{"rules ls --json", "rules list --json"},
		{"pool rm e-1", "pool remove e-1"},
		{"help proposals ls", "help proposals list"},
		{"rules add example.com", "rules add example.com"},
		{"rules", "rules"},
	}
	for _, tc := range cases {
		got := strings.Join(normalizeAliases(strings.Fields(tc.in)), " ")
		if got != tc.want {
			t.Errorf("normalizeAliases(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := normalizeAliases([]string{"proposals", "rm"}); got[1] != "rm" {
		t.Fatalf("proposals rm was rewritten to %q without a remove subcommand", got[1])
	}
}
