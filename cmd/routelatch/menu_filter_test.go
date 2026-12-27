package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/store"
)

// runCLIHuman runs one command without --json so the table output is exercised.
func runCLIHuman(t *testing.T, dir string, args ...string) cliResult {
	t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{"--data-dir", dir}, args...)
	code := Execute(context.Background(), full, &out, &errOut)
	return cliResult{code: code, stdout: out.String(), stderr: errOut.String()}
}

// TestHelpProposalsRecheckDocumentsD85 keeps the recheck help page aligned with
// diagnose for the D85 HTTP stages, additive attempt field and refusal reason.
func TestHelpProposalsRecheckDocumentsD85(t *testing.T) {
	got := runCLIHuman(t, t.TempDir(), "help", "proposals", "recheck")
	if got.code != 0 {
		t.Fatalf("help proposals recheck exit=%d stderr=%q", got.code, got.stderr)
	}
	for _, want := range []string{
		"direct HTTP 403/451", "GET /", "direct_http/pool_http",
		"http_status", "pool_not_accessible", "tls_blocked",
		"direct_tls", "D61 direct_timeout",
		"accepted or expired proposals are refused",
	} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("help proposals recheck missing %q:\n%s", want, got.stderr)
		}
	}
}

// TestMenuGroupsCoverEveryChoice keeps the two-level menu and the command
// registry from drifting: every grouped item belongs to a listed group, every
// group has at least one item, and no key is declared twice.
func TestMenuGroupsCoverEveryChoice(t *testing.T) {
	groups := menuGroups()
	if len(groups) < 5 {
		t.Fatalf("menu has %d groups, want the documented sections", len(groups))
	}
	seen := make(map[string]bool, len(groups))
	for _, group := range groups {
		if seen[group] {
			t.Errorf("group %q is listed twice", group)
		}
		seen[group] = true
		if len(menuGroupChoices(group)) == 0 && !(menuHeadless() && group == menuGroupDesktop) {
			t.Errorf("group %q has no visible items", group)
		}
	}
	keys := make(map[string]bool)
	for _, choice := range menuChoices() {
		if keys[choice.Key] {
			t.Errorf("menu key %q is declared twice", choice.Key)
		}
		keys[choice.Key] = true
		if choice.Group != "" && !seen[choice.Group] {
			t.Errorf("choice %q belongs to unlisted group %q", choice.Key, choice.Group)
		}
	}
}

// TestMenuHeadlessHidesTrayAndDesktop covers the VPS case: with no display the
// tray start (which exits 7) and the desktop-proxy items are not offered, while
// service and env items stay available.
func TestMenuHeadlessHidesTrayAndDesktop(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if !menuHeadless() {
		t.Fatal("empty DISPLAY/WAYLAND_DISPLAY is not headless")
	}
	if items := menuGroupChoices(menuGroupDesktop); len(items) != 0 {
		t.Fatalf("headless menu still offers desktop items: %+v", items)
	}
	foundService, foundTray := false, false
	for _, choice := range menuGroupChoices(menuGroupRuntime) {
		switch choice.Key {
		case "service.install", "service.status", "service.uninstall":
			foundService = true
		case "run":
			foundTray = true
		}
	}
	if foundTray {
		t.Fatal("headless menu still offers the tray start")
	}
	if !foundService {
		t.Fatal("headless menu lost the service items")
	}

	t.Setenv("DISPLAY", ":1")
	if menuHeadless() {
		t.Fatal("a display is still treated as headless")
	}
	if items := menuGroupChoices(menuGroupDesktop); len(items) == 0 {
		t.Fatal("desktop menu items disappeared with a display")
	}
	foundTray = false
	for _, choice := range menuGroupChoices(menuGroupRuntime) {
		if choice.Key == "run" {
			foundTray = true
		}
	}
	if !foundTray {
		t.Fatal("tray start is missing with a display")
	}
}

// TestMenuStatusLine covers the header tokens for a ready service, a stopped
// listener and the zero-usable alert.
func TestMenuStatusLine(t *testing.T) {
	line := menuStatusLine(map[string]any{
		"mode":           "targeted",
		"ready":          true,
		"listeners_open": false,
		"pool": map[string]any{
			"usable": 2, "total": 5,
			"alert": map[string]any{"active": true},
		},
		"connections": map[string]any{"open": 3},
		"tun":         map[string]any{"state": "on"},
	})
	for _, want := range []string{"targeted", "ready", "listeners closed", "pool 2/5 usable", "no usable exit", "3 conns", "TUN on"} {
		if !strings.Contains(line, want) {
			t.Errorf("status line %q is missing %q", line, want)
		}
	}
	off := menuStatusLine(map[string]any{
		"mode": "all-direct", "ready": true,
		"pool": map[string]any{"usable": 3, "total": 3},
		"tun":  map[string]any{"state": "off"},
	})
	if strings.Contains(off, "TUN") {
		t.Errorf("status line shows TUN while it is off: %q", off)
	}
	if got := menuStatusLine(nil); !strings.Contains(got, "unavailable") {
		t.Errorf("nil payload line = %q", got)
	}
}

// TestMenuStatusWithoutService keeps an absent socket a clear line instead of
// an error or a false "ready".
func TestMenuStatusWithoutService(t *testing.T) {
	c := &cli{paths: store.Paths{Socket: filepath.Join(t.TempDir(), "absent.sock")}}
	if got := c.menuStatus(context.Background()); !strings.Contains(got, "not running") {
		t.Fatalf("status without a service = %q", got)
	}
	c = &cli{}
	if got := c.menuStatus(context.Background()); !strings.Contains(got, "not running") {
		t.Fatalf("status without a socket path = %q", got)
	}
}

func TestDestinationTextAndPoolDelay(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"host and port", map[string]any{"kind": "domain", "host": "example.com", "port": float64(443)}, "example.com:443"},
		{"ip", map[string]any{"kind": "ip", "addr": "203.0.113.7"}, "203.0.113.7"},
		{"cidr", map[string]any{"kind": "cidr", "prefix": "10.0.0.0/8"}, "10.0.0.0/8"},
		{"tls", map[string]any{"kind": "domain", "host": "example.com", "tls": true}, "tls://example.com"},
	}
	for _, tc := range cases {
		if got := destinationText(tc.in); got != tc.want {
			t.Errorf("%s: destinationText = %q, want %q", tc.name, got, tc.want)
		}
	}
	healthy := map[string]any{"status": "healthy", "health": map[string]any{
		"transport_latency_ms": float64(120), "ewma_latency_ms": float64(300),
	}}
	if got := poolDelayMS(healthy); got != 120 {
		t.Errorf("delay = %d, want the transport measurement 120", got)
	}
	ewmaOnly := map[string]any{"status": "healthy", "health": map[string]any{"ewma_latency_ms": float64(300)}}
	if got := poolDelayMS(ewmaOnly); got != 300 {
		t.Errorf("delay = %d, want the healthy EWMA fallback 300", got)
	}
	untested := map[string]any{"status": "unknown", "health": map[string]any{"ewma_latency_ms": float64(300)}}
	if got := poolDelayMS(untested); got != 0 {
		t.Errorf("delay = %d, want 0 without transport evidence", got)
	}
	if got := poolEndpoint(map[string]any{"server": "2001:db8::1", "port": float64(443)}); got != "[2001:db8::1]:443" {
		t.Errorf("IPv6 endpoint = %q", got)
	}
	if got := poolEndpoint(map[string]any{"server": "example.com", "port": float64(443)}); got != "example.com:443" {
		t.Errorf("host endpoint = %q", got)
	}
	if got := poolEndpoint(map[string]any{"port": float64(443)}); got != ":443" {
		t.Errorf("empty-server endpoint = %q", got)
	}
}

// TestHumanListsHaveHeaders drives the human tables end to end. The JSON
// envelope stays the machine contract; these headers only make SSH use easier.
func TestHumanListsHaveHeaders(t *testing.T) {
	dir := startInProcess(t)
	link := "trojan://fixture-token@example.com:443?security=tls&type=raw#node"
	if res := runCLI(t, dir, "pool", "add", link); res.code != 0 {
		t.Fatalf("pool add exit = %d: %+v", res.code, res.env)
	}
	if res := runCLI(t, dir, "rules", "add", "--kind", "domain_suffix", "example.com"); res.code != 0 {
		t.Fatalf("rules add exit = %d: %+v", res.code, res.env)
	}

	pool := runCLIHuman(t, dir, "pool", "list")
	if pool.code != 0 {
		t.Fatalf("pool list exit = %d: %s", pool.code, pool.stderr)
	}
	for _, want := range []string{"ID", "STATUS", "TCPING", "PROTOCOL", "EXIT", "TRANSPORT", "SECURITY", "NAME", "example.com:443", "trojan", "node"} {
		if !strings.Contains(pool.stdout, want) {
			t.Errorf("pool list is missing %q:\n%s", want, pool.stdout)
		}
	}

	rules := runCLIHuman(t, dir, "rules", "list")
	if rules.code != 0 {
		t.Fatalf("rules list exit = %d: %s", rules.code, rules.stderr)
	}
	for _, want := range []string{"ID", "KIND", "OPERAND", "NOTE", "domain_suffix", "example.com"} {
		if !strings.Contains(rules.stdout, want) {
			t.Errorf("rules list is missing %q:\n%s", want, rules.stdout)
		}
	}
}

// TestRulesAddBypassSuffixDeriveRegistrableDomain drives D88 through the CLI
// and management request: the default suffix operand is the registrable
// domain, --narrow keeps the typed host, and rules set-kind follows the same
// default.
func TestRulesAddBypassSuffixDeriveRegistrableDomain(t *testing.T) {
	dir := startInProcess(t)
	add := runCLI(t, dir, "rules", "add", "--kind", "domain_suffix", "developers.googleapis.com")
	if add.code != 0 {
		t.Fatalf("rules add exit = %d: %+v", add.code, add.env)
	}
	addData, _ := add.env.Data.(map[string]any)
	rule, _ := addData["rule"].(map[string]any)
	if addData["normalized"] != "googleapis.com" || rule["host"] != "googleapis.com" {
		t.Fatalf("default suffix add = %+v, want googleapis.com", add.env.Data)
	}

	narrow := runCLI(t, dir, "rules", "add", "--kind", "domain_suffix", "--narrow", "storage.googleapis.com")
	if narrow.code != 0 {
		t.Fatalf("narrow rules add exit = %d: %+v", narrow.code, narrow.env)
	}
	narrowData, _ := narrow.env.Data.(map[string]any)
	narrowRule, _ := narrowData["rule"].(map[string]any)
	if narrowData["normalized"] != "storage.googleapis.com" || narrowRule["host"] != "storage.googleapis.com" {
		t.Fatalf("narrow suffix add = %+v, want storage.googleapis.com", narrow.env.Data)
	}
	ruleID, _ := rule["id"].(string)

	exact := runCLI(t, dir, "rules", "add", "api.developer.example.com")
	if exact.code != 0 {
		t.Fatalf("exact add exit = %d: %+v", exact.code, exact.env)
	}
	exactData, _ := exact.env.Data.(map[string]any)
	exactRule, _ := exactData["rule"].(map[string]any)
	exactID, _ := exactRule["id"].(string)

	converted := runCLI(t, dir, "rules", "set-kind", exactID, "suffix")
	if converted.code != 0 {
		t.Fatalf("set-kind exit = %d: %+v", converted.code, converted.env)
	}
	convertedData, _ := converted.env.Data.(map[string]any)
	convertedRule, _ := convertedData["rule"].(map[string]any)
	if convertedData["normalized"] != "example.com" || convertedRule["host"] != "example.com" {
		t.Fatalf("default set-kind = %+v, want example.com", converted.env.Data)
	}

	bypass := runCLI(t, dir, "bypass", "add", "--kind", "domain_suffix", "developers.googleapis.com")
	if bypass.code != 0 {
		t.Fatalf("bypass add exit = %d: %+v", bypass.code, bypass.env)
	}
	bypassData, _ := bypass.env.Data.(map[string]any)
	entry, _ := bypassData["bypass"].(map[string]any)
	if bypassData["normalized"] != "googleapis.com" || entry["host"] != "googleapis.com" {
		t.Fatalf("default bypass suffix add = %+v, want googleapis.com", bypass.env.Data)
	}

	narrowBypass := runCLI(t, dir, "bypass", "add", "--kind", "domain_suffix", "--narrow", "storage.googleapis.com")
	if narrowBypass.code != 0 {
		t.Fatalf("narrow bypass add exit = %d: %+v", narrowBypass.code, narrowBypass.env)
	}
	narrowBypassData, _ := narrowBypass.env.Data.(map[string]any)
	narrowEntry, _ := narrowBypassData["bypass"].(map[string]any)
	if narrowBypassData["normalized"] != "storage.googleapis.com" || narrowEntry["host"] != "storage.googleapis.com" {
		t.Fatalf("narrow bypass suffix add = %+v, want storage.googleapis.com", narrowBypass.env.Data)
	}

	// The default conversion of developers.googleapis.com collides with the
	// existing googleapis.com suffix and must be refused as a duplicate.
	dupExact := runCLI(t, dir, "rules", "add", "developers.googleapis.com")
	if dupExact.code != 0 {
		t.Fatalf("dup exact add exit = %d: %+v", dupExact.code, dupExact.env)
	}
	dupData, _ := dupExact.env.Data.(map[string]any)
	dupRule, _ := dupData["rule"].(map[string]any)
	dupID, _ := dupRule["id"].(string)
	duplicate := runCLI(t, dir, "rules", "set-kind", dupID, "suffix")
	if duplicate.code != 2 || duplicate.env.Error == nil || duplicate.env.Error.Kind != contract.InvalidDestination {
		t.Fatalf("duplicate set-kind exit = %d envelope = %+v, want usage refusal", duplicate.code, duplicate.env)
	}
	if ruleID == "" || ruleID == dupID {
		t.Fatalf("fixture rule ids = %q, %q", ruleID, dupID)
	}
}

// TestMenuGroupDocumentedOrder pins the section order documented in
// docs/contracts.md §7.3 so a registry reshuffle is a visible change.
func TestMenuGroupDocumentedOrder(t *testing.T) {
	want := []string{
		menuGroupRuntime, menuGroupUpdates, menuGroupPrivacy, menuGroupPool, menuGroupRules, menuGroupBypass,
		menuGroupProposals, menuGroupDiagnose, menuGroupSettings, menuGroupData, menuGroupDesktop,
	}
	if got := menuGroups(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("menu groups = %v, want %v", got, want)
	}
}

// TestMenuSelectDescriptionKeepsAction keeps the action name visible while the
// filter input replaces the select title, and stops advertising "/ filter".
func TestMenuSelectDescriptionKeepsAction(t *testing.T) {
	got := menuSelectDescription("Remove which exit?", "live connections close")
	for _, want := range []string{"Remove which exit?", "live connections close", "type to filter", "Enter select"} {
		if !strings.Contains(got, want) {
			t.Errorf("description %q is missing %q", got, want)
		}
	}
	if strings.Contains(got, "/ filter") {
		t.Errorf("description still advertises the slash filter: %q", got)
	}
	// A long status must not truncate the trusted hint at the sanitizer bound.
	long := menuSelectDescription("Remove which exit?", strings.Repeat("x", 300))
	if !strings.HasSuffix(long, menuFilterHint) {
		t.Errorf("long description lost the hint: %q", long)
	}
}

// TestProposalKindAndRecheck covers the manual-id kind lookup and the recheck
// eligibility predicate, including the unroute refusal.
func TestProposalKindAndRecheck(t *testing.T) {
	list := []any{
		map[string]any{"id": "p-1", "kind": "route", "status": "pending"},
		map[string]any{"id": "p-3", "kind": "unroute", "status": "pending"},
	}
	if got := proposalKind(list, "p-1"); got != "route" {
		t.Fatalf("proposalKind(route) = %q", got)
	}
	if got := proposalKind(list, "p-3"); got != "unroute" {
		t.Fatalf("proposalKind(unroute) = %q", got)
	}
	if got := proposalKind(list, "p-missing"); got != "" {
		t.Fatalf("proposalKind(unknown) = %q", got)
	}
	if proposalRecheckAllowed("unroute") {
		t.Fatal("recheck accepted an unroute proposal")
	}
	if !proposalRecheckAllowed("route") || !proposalRecheckAllowed("") {
		t.Fatal("recheck refused a route or unknown proposal")
	}
}

// TestProposalAcceptRedactionKeepsUnrouteAcceptable covers the D65 accept
// boundary for manually typed ids and the live list: a redacted route proposal
// is refused, while a redacted unroute suggestion stays acceptable because
// accepting it only removes an approved rule. The accept picker's empty message
// stays the same after acceptance.
func TestProposalAcceptRedactionKeepsUnrouteAcceptable(t *testing.T) {
	list := []any{
		map[string]any{
			"id": "p-redacted-route", "kind": "route", "status": "pending",
			"destination":          map[string]any{"kind": "domain", "host": "hidden.example", "port": float64(8443)},
			"destination_redacted": true,
		},
		map[string]any{
			"id": "p-redacted-unroute", "kind": "unroute", "status": "pending",
			"destination":          map[string]any{"kind": "domain", "host": "hidden.example", "port": float64(8443)},
			"destination_redacted": true,
		},
		map[string]any{
			"id": "p-normal", "kind": "route", "status": "pending",
			"destination": map[string]any{"kind": "domain", "host": "example.com", "port": float64(443)},
		},
	}

	options, pending := proposalPickOptions(list, true, false)
	if pending != 2 || len(options) != 2 {
		t.Fatalf("accept options = %+v, pending = %d; want the normal route and the redacted unroute", options, pending)
	}
	found := map[string]bool{}
	for _, option := range options {
		found[option.Value] = true
		if option.Value == "p-redacted-unroute" && !strings.Contains(option.Key, control.PoolExitDestinationLabel) {
			t.Fatalf("redacted unroute label = %q, want the display marker", option.Key)
		}
	}
	if found["p-redacted-route"] {
		t.Fatalf("accept listed a redacted route proposal: %+v", options)
	}
	if !found["p-redacted-unroute"] || !found["p-normal"] {
		t.Fatalf("accept options = %+v, want p-normal and p-redacted-unroute", options)
	}

	for id, wantRefusal := range map[string]bool{
		"p-redacted-route":   true,
		"p-redacted-unroute": false,
		"p-normal":           false,
		"p-missing":          false,
	} {
		refusal := proposalManualAcceptRefusal(list, id)
		if (refusal != "") != wantRefusal {
			t.Fatalf("manual accept refusal for %s = %q, want refused=%t", id, refusal, wantRefusal)
		}
	}

	// After the redacted unroute is accepted, the accept picker has nothing
	// left and its message stays "no pending proposals", not recheck's wording.
	accepted := []any{map[string]any{
		"id": "p-redacted-unroute", "kind": "unroute", "status": "accepted",
		"destination":          map[string]any{"kind": "domain", "host": control.PoolExitDestinationLabel},
		"destination_redacted": true,
	}}
	if remaining, n := proposalPickOptions(accepted, true, false); n != 0 || len(remaining) != 0 {
		t.Fatalf("accept options after acceptance = %+v, pending = %d", remaining, n)
	}
	if got := proposalEmptyMessage(true); got != "no pending proposals" {
		t.Fatalf("accept empty message = %q", got)
	}
	if got := proposalEmptyMessage(false); got != "no pending route proposals to recheck" {
		t.Fatalf("recheck empty message = %q", got)
	}
}

// TestOfflineDesktopRestoreNotice guards the offline path that has no service:
// the "nothing was applied" notice must reach stdout instead of a terse line
// with nil fields.
func TestOfflineDesktopRestoreNotice(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rlrestore")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res := runCLIHuman(t, dir, "desktop", "proxy", "restore")
	if res.code != 0 {
		t.Fatalf("offline desktop restore exit = %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, "no desktop proxy setting was applied") {
		t.Fatalf("offline restore did not print its notice:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, "<nil>") {
		t.Fatalf("offline restore printed a nil field:\n%s", res.stdout)
	}
}

// TestHumanDesktopRestoreFields covers the successful restore wording: an empty
// user_modified list reads "none" and a failed key list is reported.
func TestHumanDesktopRestoreFields(t *testing.T) {
	var out bytes.Buffer
	c := &cli{stdout: &out, stderr: &out}
	c.human(contract.Envelope{OK: true, Command: "desktop proxy restore", Data: map[string]any{
		"user_modified": []any{},
		"failed":        []any{"org.gnome.system.proxy mode"},
	}})
	text := out.String()
	if !strings.Contains(text, "modified by user: none") {
		t.Fatalf("restore output = %q", text)
	}
	if !strings.Contains(text, "failed to restore") || !strings.Contains(text, "org.gnome.system.proxy mode") {
		t.Fatalf("restore did not report the failed key: %q", text)
	}
}

// TestConfigPathLogFallback covers a CLI newer than the running service: the
// additive log key is absent and the line says so instead of printing <nil>.
func TestConfigPathLogFallback(t *testing.T) {
	var out bytes.Buffer
	c := &cli{stdout: &out, stderr: &out}
	c.human(contract.Envelope{OK: true, Command: "config path", Data: map[string]any{
		"config": "/c/config.json", "state": "/s", "socket": "/r/control.sock",
	}})
	if !strings.Contains(out.String(), "log: unknown") {
		t.Fatalf("config path fallback = %q", out.String())
	}
	if strings.Contains(out.String(), "<nil>") {
		t.Fatalf("config path printed <nil>: %q", out.String())
	}
}

// TestHumanDestinationRendering checks the two printers that used to render a
// Destination as a Go map, including the redacted proposals-list branch.
func TestHumanDestinationRendering(t *testing.T) {
	var out bytes.Buffer
	c := &cli{stdout: &out, stderr: &out}
	c.human(contract.Envelope{OK: true, Command: "proposals list", Data: map[string]any{
		"proposals": []any{
			map[string]any{
				"id": "p-1", "kind": "route", "status": "pending",
				"destination": map[string]any{"kind": "domain", "host": "example.com", "port": float64(443)},
				"expires_at":  "2026-12-02T00:00:00Z",
			},
			map[string]any{
				"id": "p-redacted", "kind": "route", "status": "pending",
				"destination":          map[string]any{"kind": "domain", "host": "hidden.example", "port": float64(8443)},
				"destination_redacted": true,
				"expires_at":           "2026-12-02T00:00:00Z",
			},
		},
	}})
	text := out.String()
	if !strings.Contains(text, "example.com:443") || strings.Contains(text, "map[") {
		t.Fatalf("proposals table = %q", text)
	}
	if !strings.Contains(text, control.PoolExitDestinationLabel) {
		t.Fatalf("redacted proposals row lost the display marker: %q", text)
	}
	if strings.Contains(text, "hidden.example") || strings.Contains(text, "8443") {
		t.Fatalf("redacted proposals row leaked the endpoint: %q", text)
	}

	out.Reset()
	c.human(contract.Envelope{OK: true, Command: "diagnose", Data: map[string]any{
		"destination": map[string]any{"kind": "ip", "addr": "203.0.113.7"},
		"kind":        "direct", "attempts": []any{}, "eligible": false, "reason": "pool_endpoint",
	}})
	text = out.String()
	if !strings.Contains(text, "203.0.113.7") || !strings.Contains(text, "pool_endpoint") || strings.Contains(text, "map[") {
		t.Fatalf("diagnose output = %q", text)
	}

	out.Reset()
	c.human(contract.Envelope{OK: true, Command: "diagnose", Data: map[string]any{
		"destination": map[string]any{"kind": "domain", "host": "blocked.example.com", "port": float64(443)},
		"kind":        "direct",
		"attempts": []any{
			map[string]any{"kind": "direct_tls", "outcome": "tls_blocked", "duration_ms": float64(8)},
			map[string]any{"kind": "direct_http", "outcome": "forbidden", "http_status": float64(403), "duration_ms": float64(12)},
			map[string]any{"kind": "pool_http", "outcome": "accessible", "http_status": float64(404), "duration_ms": float64(18)},
		},
		"eligible": true, "proposal_id": "p-blocked", "scope": "test",
	}})
	text = out.String()
	for _, want := range []string{"direct_tls: tls_blocked", "direct_http: forbidden HTTP 403", "pool_http: accessible HTTP 404", "proposal: p-blocked"} {
		if !strings.Contains(text, want) {
			t.Fatalf("D85 diagnose output missing %q: %q", want, text)
		}
	}
}

// TestOfflineDoctorHumanOutput covers the no-service path used from the menu
// on a fresh VPS: doctor built its envelope in-process, so its typed payload
// must still render as the documented [status] lines, not raw JSON.
func TestOfflineDoctorHumanOutput(t *testing.T) {
	dir := t.TempDir()
	res := runCLIHuman(t, dir, "doctor")
	if res.code != 0 {
		t.Fatalf("offline doctor exit = %d: %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, "[ok]") {
		t.Fatalf("offline doctor did not print check lines:\n%s", res.stdout)
	}
	if strings.Contains(res.stdout, `"schema_version"`) {
		t.Fatalf("offline doctor printed the raw envelope:\n%s", res.stdout)
	}
}

func TestPickOptionsKeepRawIDsAndSanitizeLabels(t *testing.T) {
	rules := []any{
		map[string]any{"id": "r-1", "kind": "domain", "host": "example.com", "note": "ok\x1b[2J"},
		map[string]any{"id": "r-2", "kind": "ip", "addr": "203.0.113.7"},
	}
	all := rulePickOptions(rules, false)
	if len(all) != 2 {
		t.Fatalf("rule options = %d, want 2", len(all))
	}
	if all[0].Value != "r-1" || all[0].Key == "" {
		t.Fatalf("rule option = %+v", all[0])
	}
	if strings.ContainsRune(all[0].Key, 0x1b) {
		t.Fatalf("rule label kept an escape: %q", all[0].Key)
	}
	if domainOnly := rulePickOptions(rules, true); len(domainOnly) != 1 || domainOnly[0].Value != "r-1" {
		t.Fatalf("domain-only rule options = %+v", domainOnly)
	}

	records := []any{map[string]any{
		"id": "x-1", "status": "healthy", "protocol": "vless",
		"display_name": "node\x1b[31m", "health": map[string]any{"transport_latency_ms": float64(120)},
	}}
	pool := poolPickOptions(records, true, "", true)
	if len(pool) != 2 || pool[0].Value != "auto" || pool[1].Value != "x-1" {
		t.Fatalf("pool options = %+v", pool)
	}
	if strings.ContainsRune(pool[1].Key, 0x1b) {
		t.Fatalf("pool label kept an escape: %q", pool[1].Key)
	}
	if !strings.Contains(pool[1].Key, "120 ms") {
		t.Fatalf("pool label is missing the delay: %q", pool[1].Key)
	}
	if !strings.Contains(pool[1].Key, "x-1") {
		t.Fatalf("pool label is missing the record id: %q", pool[1].Key)
	}
	if !strings.Contains(pool[0].Key, "current") {
		t.Fatalf("auto label does not mark the automatic current choice: %q", pool[0].Key)
	}
	pinned := poolPickOptions(records, true, "x-1", true)
	if !strings.Contains(pinned[1].Key, "current pin") {
		t.Fatalf("pinned row is not marked: %q", pinned[1].Key)
	}
	if strings.Contains(pinned[0].Key, "current") {
		t.Fatalf("auto is marked current while a pin is set: %q", pinned[0].Key)
	}
	unknown := poolPickOptions(records, true, "", false)
	if strings.Contains(unknown[0].Key, "current") || strings.Contains(unknown[1].Key, "current pin") {
		t.Fatalf("an unknown selection was marked: %+v", unknown)
	}

	proposals := []any{
		map[string]any{"id": "p-1", "kind": "route", "status": "pending", "destination": map[string]any{"kind": "domain", "host": "example.com"}},
		map[string]any{"id": "p-2", "kind": "route", "status": "accepted", "destination": map[string]any{"kind": "domain", "host": "old.example"}},
		map[string]any{"id": "p-3", "kind": "unroute", "status": "pending", "destination": map[string]any{"kind": "domain", "host": "remove.example"}},
	}
	opts, pending := proposalPickOptions(proposals, true, true)
	if pending != 2 || len(opts) != 2 || opts[0].Value != "p-1" || opts[1].Value != "p-3" {
		t.Fatalf("proposal options = %+v, pending = %d", opts, pending)
	}
	if !strings.Contains(opts[0].Key, "example.com") {
		t.Fatalf("proposal label did not render the destination: %q", opts[0].Key)
	}
	if recheck, n := proposalPickOptions(proposals, false, true); n != 1 || len(recheck) != 1 || recheck[0].Value != "p-1" {
		t.Fatalf("recheck must skip unroute proposals: %+v, %d", recheck, n)
	}
	if got := proposalAcceptConfirm("unroute", "p-3"); !strings.Contains(got, "removes an approved rule") {
		t.Fatalf("unroute confirm = %q", got)
	}
	if got := proposalAcceptConfirm("route", "p-1"); !strings.Contains(got, "adds one approved destination") {
		t.Fatalf("route confirm = %q", got)
	}
	if got := proposalAcceptConfirm("", "p-x"); !strings.Contains(got, "adds or removes") {
		t.Fatalf("unknown-kind confirm = %q", got)
	}

	// A redacted pool-endpoint proposal is not offered for accept, but reject
	// and recheck still list it with the redacted label (D65).
	proposals = append(proposals,
		map[string]any{
			"id": "p-redacted-domain", "kind": "route", "status": "pending",
			"destination":          map[string]any{"kind": "domain", "host": control.PoolExitDestinationLabel},
			"destination_redacted": true,
		},
		map[string]any{
			"id": "p-redacted-ip", "kind": "route", "status": "pending",
			"destination":          map[string]any{"kind": "ip"},
			"destination_redacted": true,
		},
	)
	if accept, n := proposalPickOptions(proposals, true, false); n != 2 || len(accept) != 2 || accept[0].Value != "p-1" || accept[1].Value != "p-3" {
		t.Fatalf("accept must skip redacted proposals: %+v, %d", accept, n)
	}
	for _, allowUnroute := range []bool{true, false} {
		opts, n := proposalPickOptions(proposals, allowUnroute, true)
		found := map[string]bool{}
		for _, o := range opts {
			found[o.Value] = true
			if o.Value == "p-redacted-domain" || o.Value == "p-redacted-ip" {
				if !strings.Contains(o.Key, control.PoolExitDestinationLabel) {
					t.Fatalf("redacted proposal label = %q, want the display marker", o.Key)
				}
			}
		}
		if !found["p-redacted-domain"] || !found["p-redacted-ip"] {
			t.Fatalf("redacted proposals missing (allowUnroute=%t): %+v", allowUnroute, opts)
		}
		if !allowUnroute && found["p-3"] {
			t.Fatalf("recheck listed an unroute proposal: %+v", opts)
		}
		if n < 2 {
			t.Fatalf("pending count = %d, want the redacted rows included", n)
		}
	}
	if !proposalRedacted(proposals, "p-redacted-ip") || proposalRedacted(proposals, "p-1") {
		t.Fatal("proposalRedacted did not read the additive field")
	}
}

// TestHumanConfigPathShowsLog is the VPS answer to "where are the logs?".
func TestHumanConfigPathShowsLog(t *testing.T) {
	dir := startInProcess(t)
	res := runCLIHuman(t, dir, "config", "path")
	if res.code != 0 {
		t.Fatalf("config path exit = %d: %s", res.code, res.stderr)
	}
	want := "log: " + filepath.Join(dir, "log", "routelatch.log")
	if !strings.Contains(res.stdout, want) {
		t.Fatalf("config path is missing %q:\n%s", want, res.stdout)
	}
}

func TestProposalHintLabelsMatchAcrossTableAndPicker(t *testing.T) {
	list := []any{
		map[string]any{
			"id": "p-hint", "kind": "route", "status": "pending",
			"destination":      map[string]any{"kind": "ip", "addr": "198.51.100.10", "port": float64(443)},
			"destination_hint": "api.example.com",
			"expires_at":       "2026-12-16T00:00:00Z",
		},
		map[string]any{
			"id": "p-iponly", "kind": "route", "status": "pending",
			"destination":         map[string]any{"kind": "ip", "addr": "198.51.100.20", "port": float64(443)},
			"destination_ip_only": true,
			"expires_at":          "2026-12-16T00:00:00Z",
		},
		map[string]any{
			"id": "p-domain", "kind": "route", "status": "pending",
			"destination": map[string]any{"kind": "domain", "host": "plain.example", "port": float64(443)},
			"expires_at":  "2026-12-16T00:00:00Z",
		},
		map[string]any{
			"id": "p-redacted", "kind": "route", "status": "pending",
			"destination":          map[string]any{"kind": "ip"},
			"destination_redacted": true,
			"destination_hint":     "hidden.example",
			"destination_ip_only":  true,
			"expires_at":           "2026-12-16T00:00:00Z",
		},
	}
	var out bytes.Buffer
	c := &cli{stdout: &out, stderr: &out}
	c.human(contract.Envelope{OK: true, Command: "proposals list", Data: map[string]any{"proposals": list}})
	text := out.String()
	for _, want := range []string{
		"api.example.com (198.51.100.10:443)",
		"198.51.100.20:443 (IP only)",
		"plain.example:443",
		control.PoolExitDestinationLabel,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("proposals table missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "plain.example:443 (IP only)") || strings.Contains(text, "hidden.example") {
		t.Fatalf("proposals table changed a domain or exposed a redacted hint:\n%s", text)
	}

	options, pending := proposalPickOptions(list, true, true)
	if pending != 4 || len(options) != 4 {
		t.Fatalf("picker options = %+v, pending = %d", options, pending)
	}
	byID := make(map[string]string, len(options))
	for _, option := range options {
		byID[option.Value] = option.Key
	}
	for id, want := range map[string]string{
		"p-hint":     "api.example.com (198.51.100.10:443)",
		"p-iponly":   "198.51.100.20:443 (IP only)",
		"p-domain":   "plain.example:443",
		"p-redacted": control.PoolExitDestinationLabel,
	} {
		if !strings.Contains(byID[id], want) {
			t.Fatalf("picker label for %s = %q, want %q", id, byID[id], want)
		}
	}
}
