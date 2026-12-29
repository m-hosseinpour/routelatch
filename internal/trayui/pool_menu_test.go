package trayui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/pool"
)

func fixturePoolID(i int) contract.RecordID {
	return contract.RecordID(fmt.Sprintf("x-%036d", i))
}

func poolRowKey(id contract.RecordID) string {
	return "pool.row." + stableKeyPart(string(id))
}

func countDirectChildrenWithPrefix(n Node, prefix string) int {
	count := 0
	for _, child := range n.Children {
		if strings.HasPrefix(child.Key, prefix) {
			count++
		}
	}
	return count
}

// TestPoolGroupsShowCountsAndNestedPages covers the 176-row fixture, the five
// display groups, their counts, and the fixed 20-row nested local pagination.
func TestPoolGroupsShowCountsAndNestedPages(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	if n, _ := findNode(view.Root, "pool.summary"); n.Label != "176 records · 140 usable · 100 healthy · 0 reachable · 20 cooling" {
		t.Fatalf("pool summary = %q", n.Label)
	}

	poolMenu, _ := findNode(view.Root, "pool")
	var groupOrder []string
	for _, child := range poolMenu.Children {
		if strings.HasPrefix(child.Key, "pool.group.") {
			groupOrder = append(groupOrder, child.Key)
		}
	}
	wantOrder := []string{
		"pool.group.pool.healthy", "pool.group.pool.reachable", "pool.group.pool.untested",
		"pool.group.pool.cooling", "pool.group.pool.unsupported",
	}
	if !reflect.DeepEqual(groupOrder, wantOrder) {
		t.Fatalf("pool group order = %v, want %v", groupOrder, wantOrder)
	}
	scan, ok := findNode(view.Root, "pool.realdelay")
	if !ok || !scan.Enabled || scan.Action != ActionPoolRealDelay || scan.Label != "Test real delay" {
		t.Fatalf("real-delay node = %+v", scan)
	}
	if _, ok := findNode(view.Root, "pool.tcping.first20"); ok {
		t.Fatal("the removed 20-exit menu item still exists")
	}

	groups := []struct {
		key      string
		label    string
		nextPage string
		rows     int
	}{
		{"pool.group.pool.healthy", "Healthy (100)", "Page 2/5", 20},
		{"pool.group.pool.reachable", "Reachable · tcping checked (0)", "", 0},
		{"pool.group.pool.untested", "Untested (40)", "Page 2/2", 20},
		{"pool.group.pool.cooling", "Cooling (20)", "", 20},
		{"pool.group.pool.unsupported", "Unsupported/Invalid (16)", "", 16},
	}
	for _, tc := range groups {
		group, ok := findNode(view.Root, tc.key)
		if !ok {
			t.Fatalf("missing group %q", tc.key)
		}
		if group.Label != tc.label {
			t.Fatalf("%s label = %q, want %q", tc.key, group.Label, tc.label)
		}
		if got := countDirectChildrenWithPrefix(group, "pool.row."); got != tc.rows {
			t.Fatalf("%s rows = %d, want %d", tc.key, got, tc.rows)
		}
		page, ok := findNode(group, tc.key+".page.2")
		if tc.nextPage == "" {
			if ok {
				t.Fatalf("%s rendered a page submenu for a single page", tc.key)
			}
			continue
		}
		if !ok || page.Label != tc.nextPage {
			t.Fatalf("%s page 2 = %+v, want %q", tc.key, page, tc.nextPage)
		}
	}

	// Page 2 of the healthy group lives inside page 1 and keeps the stable
	// user order (no measured delay to sort by in this fixture).
	healthy, _ := findNode(view.Root, "pool.group.pool.healthy")
	page2, _ := findNode(healthy, "pool.group.pool.healthy.page.2")
	if want := poolRowKey(fixturePoolID(PageSize)); countDirectChildrenWithPrefix(page2, "pool.row.") != PageSize {
		t.Fatalf("healthy page 2 rows = %d", countDirectChildrenWithPrefix(page2, "pool.row."))
	} else if _, ok := findNode(page2, want); !ok {
		t.Fatalf("healthy page 2 does not contain %q", want)
	}
}

// TestPoolMenuHasNoTwentyItemAndOffersTargetDialog pins the D84/D91 surface:
// Test tcping, Test real delay and Test real delay with a target (a native
// dialog prompt, never a target menu row) exist; the removed first-20 item
// cannot return.
func TestPoolMenuHasNoTwentyItemAndOffersTargetDialog(t *testing.T) {
	fx := newFixture()
	fx.status["selected_exit"] = string(fixturePoolID(0))
	s := newSetup(t, fx, nil)
	poolMenu, ok := findNode(s.ctl.View().Root, "pool")
	if !ok {
		t.Fatal("pool submenu missing")
	}
	seen := map[string]string{}
	for _, child := range poolMenu.Children {
		seen[child.Key] = child.Label
	}
	if seen["pool.tcping.all"] != "Test tcping" || seen["pool.realdelay"] != "Test real delay" ||
		seen["pool.realdelay.target"] != "Test real delay with a target…" {
		t.Fatalf("pool test items = %v", seen)
	}
	if n, _ := findNode(s.ctl.View().Root, "pool.realdelay.target"); n.Action != ActionPoolRealDelayTarget || n.Target.Input != "" {
		t.Fatalf("real delay target item = %+v, want a dialog prompt without a stored target", n)
	}
	for key, label := range seen {
		if strings.Contains(key, "first20") || strings.Contains(label, "first 20") || strings.Contains(label, "20 usable") {
			t.Fatalf("removed 20-exit item survived: %s=%q", key, label)
		}
	}
}

// TestPoolRowDisabledStatesFollowStatus covers select/test only for usable
// rows, remove for every row, and the stopped-mode shutdown of row mutations.
func TestPoolRowDisabledStatesFollowStatus(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	cases := []struct {
		index      int
		usable     bool
		statusName string
	}{
		{0, true, "healthy"},
		{100, true, "untested"},
		{140, false, "cooling"},
		{160, false, "unsupported"},
		{170, false, "invalid"},
	}
	for _, tc := range cases {
		row := poolRowKey(fixturePoolID(tc.index))
		for suffix, want := range map[string]bool{
			".select": tc.usable,
			".test":   tc.usable,
			".remove": true,
		} {
			n, ok := findNode(view.Root, row+suffix)
			if !ok {
				t.Fatalf("missing %s%s (%s)", row, suffix, tc.statusName)
			}
			if n.Enabled != want {
				t.Fatalf("%s%s enabled = %t, want %t", row, suffix, n.Enabled, want)
			}
		}
	}

	// A stored skip-verify record without a pin is not selectable/probeable even
	// if its cached status says healthy; removal stays available.
	insecure := newFixture()
	insecure.pool[0].InsecureTLS = true
	s = newSetup(t, insecure, nil)
	view = s.ctl.View()
	row := poolRowKey(fixturePoolID(0))
	for _, suffix := range []string{".select", ".test"} {
		if n, _ := findNode(view.Root, row+suffix); n.Enabled {
			t.Fatalf("%s%s enabled for an insecure record", row, suffix)
		}
	}
	if n, _ := findNode(view.Root, row+".remove"); !n.Enabled {
		t.Fatal("remove disabled for an insecure record")
	}

	// Stopped mode disables pool mutation and probes but keeps read-only rows
	// visible (docs/contracts.md §7.3).
	stopped := newFixture()
	stopped.status["mode"] = string(contract.ModeStopped)
	stopped.status["listeners_open"] = false
	stopped.status["resume_requires_restart"] = false
	s = newSetup(t, stopped, nil)
	view = s.ctl.View()
	for _, suffix := range []string{".select", ".test", ".remove"} {
		if n, _ := findNode(view.Root, row+suffix); n.Enabled {
			t.Fatalf("%s%s enabled in stopped mode", row, suffix)
		}
	}

	// Auto/pin radio state follows the service status selection.
	pinned := newFixture()
	pinned.status["selected_exit"] = string(fixturePoolID(0))
	s = newSetup(t, pinned, nil)
	view = s.ctl.View()
	if n, _ := findNode(view.Root, "pool.auto"); n.Checked {
		t.Fatal("Auto select checked while an exit is pinned")
	}
	node, ok := findNode(view.Root, "pool.pinned")
	if !ok || !node.Checked || node.Check != CheckRadio || node.Target.ExitID != contract.ExitID(fixturePoolID(0)) {
		t.Fatalf("pinned node = %+v", node)
	}
}

// TestPoolSelectAndRemoveReachTheSocketOnce covers the non-job pool actions:
// a click sends exactly one request.
func TestPoolSelectAndRemoveReachTheSocketOnce(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	id := fixturePoolID(0)

	if _, err := s.ctl.Trigger(ctx, ActionPoolSelectAuto, Target{}); err != nil {
		t.Fatal(err)
	}
	if got := poolLastRequest(t, s, control.OpPoolSelect); got.ID != "auto" {
		t.Fatalf("auto request id = %q", got.ID)
	}
	if got := s.ctl.View().LastAction; got != "Automatic exit selection restored" {
		t.Fatalf("auto last action = %q", got)
	}

	if _, err := s.ctl.Trigger(ctx, ActionPoolSelect, Target{ExitID: contract.ExitID(id)}); err != nil {
		t.Fatal(err)
	}
	if got := poolLastRequest(t, s, control.OpPoolSelect); got.ID != string(id) {
		t.Fatalf("pin request id = %q", got.ID)
	}
	if got := s.ctl.View().LastAction; got != "Exit pinned" {
		t.Fatalf("pin last action = %q", got)
	}

	before := s.caller.countOp(control.OpPoolRemove)
	res, err := s.ctl.Trigger(ctx, ActionPoolRemove, Target{ExitID: contract.ExitID(id)})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("remove trigger = %+v, %v", res, err)
	}
	if got := poolLastRequest(t, s, control.OpPoolRemove); got.ID != string(id) {
		t.Fatalf("remove request id = %q", got.ID)
	}
	if s.caller.countOp(control.OpPoolRemove) != before+1 {
		t.Fatal("remove did not run exactly once")
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) == 0 || notes[len(notes)-1].Body != "Exit removed (0 connections closed)" {
		t.Fatalf("remove notification = %+v", notes)
	}
	if strings.Contains(notes[len(notes)-1].Body, string(id)) {
		t.Fatalf("remove notification leaked the exit id: %q", notes[len(notes)-1].Body)
	}
}

// TestPoolTCPingJobsUseBatchAndSelectedOnce covers the job classification,
// the full-batch request shape, the duplicate-job rule, and the selected-exit
// variant after the quick 20-exit menu item was removed.
func TestPoolTCPingJobsUseBatchAndSelectedOnce(t *testing.T) {
	fx := newFixture()
	selected := fixturePoolID(0)
	fx.status["selected_exit"] = string(selected)
	s := newSetup(t, fx, nil)
	ctx := context.Background()
	view := s.ctl.View()

	all, ok := findNode(view.Root, "pool.tcping.all")
	if !ok || all.Label != "Test tcping" {
		t.Fatalf("all-exits node = %+v", all)
	}
	if _, ok := findNode(view.Root, "pool.tcping.first20"); ok {
		t.Fatal("the removed 20-exit menu item still exists")
	}
	selectedNode, ok := findNode(view.Root, "pool.tcping.selected")
	if !ok || selectedNode.Label != "Test tcping selected exit" || selectedNode.Target.ExitID != contract.ExitID(selected) {
		t.Fatalf("selected test node = %+v", selectedNode)
	}

	entered, release := s.caller.gateOn(control.OpPoolTest)
	res, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("all-exits trigger = %+v, %v", res, err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("pool test job never reached the socket")
	}
	view = s.ctl.View()
	if view.Job == nil || view.Job.Name != "pool tcping" {
		t.Fatalf("job = %+v", view.Job)
	}
	// The full batch carries no id and no limit: the service tests every
	// usable exit.
	req := poolLastRequest(t, s, control.OpPoolTest)
	if req.ID != "" || req.Limit != 0 {
		t.Fatalf("all-exits request = %+v, want the no-id, no-limit form", req)
	}
	if s.caller.countOp(control.OpPoolTest) != 1 {
		t.Fatal("duplicate pool test request was sent")
	}
	if _, err := s.ctl.Trigger(ctx, ActionPoolTCPing, Target{ExitID: contract.ExitID(selected)}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second tcping while a job runs = %v, want ErrBusy", err)
	}
	if s.caller.countOp(control.OpPoolTest) != 1 {
		t.Fatal("a blocked duplicate reached the socket")
	}

	release()
	waitFor(t, "first tcping notification", func() bool {
		notes := resultNotes(s.notifier.all())
		return len(notes) > 0 && notes[len(notes)-1].Body == "Tcping finished (176 results)"
	})
	notes := resultNotes(s.notifier.all())
	if notes[len(notes)-1].Body != "Tcping finished (176 results)" {
		t.Fatalf("tcping notification = %+v", notes)
	}
	if strings.Contains(notes[len(notes)-1].Body, "destination") || containsControl(notes[len(notes)-1].Body) {
		t.Fatalf("unsafe tcping notification: %q", notes[len(notes)-1].Body)
	}

	// A selected-exit tcping is one targeted request, not another batch.
	if _, err := s.ctl.Trigger(ctx, ActionPoolTCPing, Target{ExitID: contract.ExitID(selected)}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "selected tcping job", func() bool { return s.ctl.View().Job == nil })
	if got := poolLastRequest(t, s, control.OpPoolTest); got.ID != string(selected) {
		t.Fatalf("selected test request id = %q", got.ID)
	}
}

// TestLegacyUndialableRowsAreUnsupportedNotUsable uses the real pool view
// derivation to prove a stored-unknown but undialable record is never counted
// usable, never lands in Untested, and a forced select surfaces the service's
// clear rejection instead of claiming success.
func TestLegacyUndialableRowsAreUnsupportedNotUsable(t *testing.T) {
	legacy := func(id string, order int, protocol contract.Protocol) contract.Record {
		return contract.Record{
			ID: contract.RecordID(id), Order: order, Protocol: protocol,
			Server: "127.0.0.1", Port: uint16(4100 + order),
			Transport: contract.TransportRaw, Security: contract.SecurityNone,
			Status: contract.RecordUnknown,
		}
	}
	state := contract.State{Records: []contract.Record{
		legacy("x-legacy-http", 0, contract.ProtocolHTTP),
		legacy("x-legacy-tuic", 1, contract.Protocol("tuic")),
		legacy("x-live-socks", 2, contract.ProtocolSOCKS5),
	}}
	built := pool.Build(state, time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC))
	rows := built.List()
	counts := built.Counts()
	if counts.Total != 3 || counts.Usable != 1 || counts.Unknown != 1 || counts.Unsupported != 2 {
		t.Fatalf("derived counts = %+v", counts)
	}

	fx := newFixture()
	fx.pool = rows
	fx.counts = counts
	fx.status["pool"] = map[string]any{
		"total": counts.Total, "usable": counts.Usable,
		"healthy": counts.Healthy, "cooling": counts.Cooling,
	}
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	if n, _ := findNode(view.Root, "pool.summary"); n.Label != "3 records · 1 usable · 0 healthy · 0 reachable · 0 cooling" {
		t.Fatalf("summary = %q", n.Label)
	}
	for key, label := range map[string]string{
		"pool.group.pool.healthy":     "Healthy (0)",
		"pool.group.pool.untested":    "Untested (1)",
		"pool.group.pool.cooling":     "Cooling (0)",
		"pool.group.pool.unsupported": "Unsupported/Invalid (2)",
	} {
		if n, _ := findNode(view.Root, key); n.Label != label {
			t.Fatalf("%s label = %q, want %q", key, n.Label, label)
		}
	}

	httpKey := poolRowKey("x-legacy-http")
	if _, ok := findNode(view.Root, httpKey); !ok {
		t.Fatal("legacy http row missing from the menu")
	}
	unsupported, _ := findNode(view.Root, "pool.group.pool.unsupported")
	if _, ok := findNode(unsupported, httpKey); !ok {
		t.Fatal("legacy http row is not in Unsupported/Invalid")
	}
	untested, _ := findNode(view.Root, "pool.group.pool.untested")
	if _, ok := findNode(untested, httpKey); ok {
		t.Fatal("legacy http row is claimed as untested/usable")
	}
	row, _ := findNode(view.Root, httpKey)
	if !strings.Contains(row.Label, contract.ReasonHTTPExitNotVerified) {
		t.Fatalf("legacy http label = %q", row.Label)
	}
	for _, suffix := range []string{".select", ".test"} {
		if n, _ := findNode(view.Root, httpKey+suffix); n.Enabled {
			t.Fatalf("%s enabled for a derived-unsupported record", suffix)
		}
	}
	live := poolRowKey("x-live-socks")
	for _, suffix := range []string{".select", ".test"} {
		if n, _ := findNode(view.Root, live+suffix); !n.Enabled {
			t.Fatalf("%s disabled for an unknown but dialable socks5 record", suffix)
		}
	}

	// A forced select (as if a stale UI sent it) is answered by the service
	// with a clear state_locked error, not a usable claim.
	s.caller.setFail(control.OpPoolSelect, contract.StateLocked, "https://secret.example/exit\x1b[31m\u202e")
	_, err := s.ctl.Trigger(context.Background(), ActionPoolSelect, Target{ExitID: "x-legacy-http"})
	var envErr *EnvelopeError
	if !errors.As(err, &envErr) || envErr.Kind != contract.StateLocked {
		t.Fatalf("legacy select error = %v, want state_locked EnvelopeError", err)
	}
	view = s.ctl.View()
	if view.LastAction != "Failed: state_locked" {
		t.Fatalf("last action = %q", view.LastAction)
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) == 0 {
		t.Fatal("legacy select produced no notification")
	}
	last := notes[len(notes)-1].Body
	if last != "Failed: state_locked" || containsControl(last) || strings.Contains(last, "secret") || strings.Contains(last, "http") {
		t.Fatalf("legacy select notification = %q", last)
	}
}

// TestPoolJobFailureNotificationIsSanitized covers the notification boundary
// for a pool job error whose raw service message carries a URL and controls.
func TestPoolJobFailureNotificationIsSanitized(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	s.caller.setFail(control.OpPoolTest, contract.Timeout, "https://secret.example/exit\x1b[31m\u202e\r\n")
	if _, err := s.ctl.Trigger(context.Background(), ActionPoolTCPingAll, Target{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed pool test notification", func() bool {
		notes := resultNotes(s.notifier.all())
		return len(notes) > 0 && notes[len(notes)-1].Body == "Failed: timeout"
	})
	if got := s.ctl.View().LastAction; got != "Failed: timeout" {
		t.Fatalf("last action = %q", got)
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) == 0 {
		t.Fatal("failed pool job produced no notification")
	}
	last := notes[len(notes)-1]
	if last.Body != "Failed: timeout" {
		t.Fatalf("notification body = %q", last.Body)
	}
	if containsControl(last.Body) || runeLen(last.Body) > HeaderLimit ||
		strings.Contains(last.Body, "secret") || strings.Contains(last.Body, "http") {
		t.Fatalf("notification leaked raw service text: %q", last.Body)
	}
}

// TestPoolGroupsSortByDelayAndLabelEachExit covers the display groups, the
// delay-ascending order inside Healthy/Reachable (unmeasured last), and the
// per-exit delay label. Endpoint success alone must never land in Healthy.
func TestPoolGroupsSortByDelayAndLabelEachExit(t *testing.T) {
	probed := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	row := func(id, name string, status contract.RecordStatus, h *contract.ExitHealth) pool.Row {
		return pool.Row{
			ID: contract.RecordID(id), Status: status, DisplayName: name,
			Protocol: contract.ProtocolVLESS, Health: h,
		}
	}
	healthy := func(latency int64) *contract.ExitHealth {
		return &contract.ExitHealth{Status: contract.HealthHealthy, TransportLatencyMS: latency, TransportSuccessAt: probed}
	}
	reachable := func(latency int64) *contract.ExitHealth {
		return &contract.ExitHealth{Status: contract.HealthUnknown, TransportLatencyMS: latency, TransportSuccessAt: probed}
	}

	fx := newFixture()
	fx.pool = []pool.Row{
		row("x-h-slow", "healthy slow", contract.RecordHealthy, healthy(120)),
		row("x-h-ewma", "healthy ewma", contract.RecordHealthy, &contract.ExitHealth{Status: contract.HealthHealthy, EWMALatencyMS: 10}),
		row("x-h-fast", "healthy fast", contract.RecordHealthy, healthy(40)),
		row("x-h-none", "healthy unmeasured", contract.RecordHealthy, &contract.ExitHealth{Status: contract.HealthHealthy}),
		row("x-r-slow", "reachable slow", contract.RecordUnknown, reachable(90)),
		row("x-r-fast", "reachable fast", contract.RecordUnknown, reachable(30)),
		row("x-r-none", "reachable unmeasured", contract.RecordUnknown, &contract.ExitHealth{Status: contract.HealthUnknown, TransportSuccessAt: probed}),
		row("x-u-plain", "never probed", contract.RecordUnknown, nil),
		row("x-c-cooling", "cooling", contract.RecordCooling, nil),
		row("x-s-unsupported", "unsupported", contract.RecordUnsupported, nil),
	}
	fx.counts = pool.Counts{Total: 10, Usable: 8, Healthy: 4, Unknown: 4, Cooling: 1, Unsupported: 1}
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	if n, _ := findNode(view.Root, "pool.summary"); n.Label != "10 records · 8 usable · 4 healthy · 3 reachable · 1 cooling" {
		t.Fatalf("pool summary = %q", n.Label)
	}
	for key, label := range map[string]string{
		"pool.group.pool.healthy":     "Healthy (4)",
		"pool.group.pool.reachable":   "Reachable · tcping checked (3)",
		"pool.group.pool.untested":    "Untested (1)",
		"pool.group.pool.cooling":     "Cooling (1)",
		"pool.group.pool.unsupported": "Unsupported/Invalid (1)",
	} {
		if n, _ := findNode(view.Root, key); n.Label != label {
			t.Fatalf("%s label = %q, want %q", key, n.Label, label)
		}
	}

	wantRowKeys := func(ids ...string) []string {
		out := make([]string, 0, len(ids))
		for _, id := range ids {
			out = append(out, poolRowKey(contract.RecordID(id)))
		}
		return out
	}
	cases := []struct {
		group string
		want  []string
	}{
		{"pool.group.pool.healthy", wantRowKeys("x-h-ewma", "x-h-fast", "x-h-slow", "x-h-none")},
		{"pool.group.pool.reachable", wantRowKeys("x-r-fast", "x-r-slow", "x-r-none")},
		{"pool.group.pool.untested", wantRowKeys("x-u-plain")},
		{"pool.group.pool.cooling", wantRowKeys("x-c-cooling")},
		{"pool.group.pool.unsupported", wantRowKeys("x-s-unsupported")},
	}
	for _, tc := range cases {
		group, _ := findNode(view.Root, tc.group)
		var got []string
		for _, child := range group.Children {
			if strings.HasPrefix(child.Key, "pool.row.") {
				got = append(got, child.Key)
			}
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s order = %v, want %v", tc.group, got, tc.want)
		}
	}

	// Endpoint evidence is not egress proof: a transport-only success is
	// Reachable, never Healthy.
	healthyGroup, _ := findNode(view.Root, "pool.group.pool.healthy")
	if _, ok := findNode(healthyGroup, poolRowKey("x-r-fast")); ok {
		t.Fatal("a transport-only success was displayed as Healthy")
	}
	reachableGroup, _ := findNode(view.Root, "pool.group.pool.reachable")
	if _, ok := findNode(reachableGroup, poolRowKey("x-h-fast")); ok {
		t.Fatal("a healthy exit was displayed as Reachable")
	}

	labels := map[string]string{
		"x-h-ewma":    "· 10 ms",
		"x-r-fast":    "· 30 ms",
		"x-h-none":    "· tcping —",
		"x-u-plain":   "· tcping —",
		"x-c-cooling": "· tcping —",
	}
	for id, want := range labels {
		node, ok := findNode(view.Root, poolRowKey(contract.RecordID(id)))
		if !ok {
			t.Fatalf("missing row %q", id)
		}
		if !strings.Contains(node.Label, want) {
			t.Fatalf("%s label = %q, want it to contain %q", id, node.Label, want)
		}
	}
}

// TestPoolScanJobLoopsWithCursorAndProgress covers the tray-side pool scan:
// each call carries the previous Next cursor, the job name shows progress, and
// the loop stops at Next == -1.
func TestPoolScanJobLoopsWithCursorAndProgress(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(7)
	fx.pool, fx.counts = rows, counts
	fx.scanBatch = 3

	var mu sync.Mutex
	var cursors []string
	var limits []int
	var names []string
	var s *controllerSetup
	s = newSetup(t, fx, nil)
	s.caller.mu.Lock()
	s.caller.onCall = func(req control.Request) {
		if req.Op != control.OpPoolScan {
			return
		}
		mu.Lock()
		cursors = append(cursors, req.Cursor)
		limits = append(limits, req.Limit)
		mu.Unlock()
		job := s.ctl.View().Job
		name := ""
		if job != nil {
			name = job.Name
		}
		mu.Lock()
		names = append(names, name)
		mu.Unlock()
	}
	s.caller.mu.Unlock()

	res, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("scan trigger = %+v, %v", res, err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; got != "Real delay finished (7 exits)" {
		t.Fatalf("last action = %q", got)
	}
	if got := s.caller.countOp(control.OpPoolScan); got != 3 {
		t.Fatalf("pool.scan calls = %d, want 3", got)
	}

	mu.Lock()
	defer mu.Unlock()
	if want := []string{"", "pos-3", "pos-6"}; !reflect.DeepEqual(cursors, want) {
		t.Fatalf("scan cursors = %v, want %v", cursors, want)
	}
	for i, limit := range limits {
		if limit != contract.PoolScanBatch {
			t.Fatalf("call %d limit = %d, want %d", i, limit, contract.PoolScanBatch)
		}
	}
	if want := []string{"pool real delay", "pool real delay 3/7", "pool real delay 6/7"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("job progress names = %v, want %v", names, want)
	}
}

// TestPoolScanJobFallsBackToLegacyNext keeps the new tray compatible with a
// pre-change service that ignores Cursor and returns only legacy Offset/Next.
func TestPoolScanJobFallsBackToLegacyNext(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(7)
	fx.pool, fx.counts = rows, counts
	fx.scanBatch = 3
	fx.scanLegacy = true

	var mu sync.Mutex
	var offsets []int
	var cursors []string
	var s *controllerSetup
	s = newSetup(t, fx, nil)
	s.caller.mu.Lock()
	s.caller.onCall = func(req control.Request) {
		if req.Op != control.OpPoolScan {
			return
		}
		mu.Lock()
		offsets = append(offsets, req.Offset)
		cursors = append(cursors, req.Cursor)
		mu.Unlock()
	}
	s.caller.mu.Unlock()

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "legacy pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; got != "Real delay finished (7 exits)" {
		t.Fatalf("last action = %q, want legacy completion", got)
	}
	if got := s.caller.countOp(control.OpPoolScan); got != 3 {
		t.Fatalf("pool.scan calls = %d, want 3", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []int{0, 3, 6}; !reflect.DeepEqual(offsets, want) {
		t.Fatalf("legacy offsets = %v, want %v", offsets, want)
	}
	for i, cursor := range cursors {
		if cursor != "" {
			t.Fatalf("legacy call %d cursor = %q, want empty", i, cursor)
		}
	}
}

// TestPoolScanJobFailsOnNoProgressContinuation keeps a later no-progress page
// from turning partial work into a completed "Real delay finished" result.
func TestPoolScanJobFailsOnNoProgressContinuation(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(4)
	fx.pool, fx.counts = rows, counts
	fx.scanBatch = 1
	var mu sync.Mutex
	scanCalls := 0
	var s *controllerSetup
	s = newSetup(t, fx, nil)
	s.caller.mu.Lock()
	s.caller.onCall = func(req control.Request) {
		if req.Op != control.OpPoolScan {
			return
		}
		mu.Lock()
		scanCalls++
		n := scanCalls
		mu.Unlock()
		if n == 2 {
			s.caller.mu.Lock()
			s.caller.fx.scanStuck = true
			s.caller.mu.Unlock()
		}
	}
	s.caller.mu.Unlock()

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "stalled pool scan job", func() bool { return s.ctl.View().Job == nil })
	got := s.ctl.View().LastAction
	if !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Real delay finished") {
		t.Fatalf("last action = %q, want failed incomplete continuation", got)
	}
}

// TestPoolScanJobFailsOnFinalTruncated keeps a final truncated result from
// being reported as a completed check even after some exits passed.
func TestPoolScanJobFailsOnFinalTruncated(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(3)
	fx.pool, fx.counts = rows, counts
	fx.scanTruncated = true
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "truncated pool scan job", func() bool { return s.ctl.View().Job == nil })
	got := s.ctl.View().LastAction
	if !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Real delay finished") {
		t.Fatalf("last action = %q, want failed truncated check", got)
	}
}

func TestPoolScanJobDoesNotClaimSuccessWhenEveryRowIsCanceled(t *testing.T) {
	fx := newFixture()
	fx.pool, fx.counts = fixturePool(2)
	canceled := contract.OutcomeCanceled
	fx.scanOutcome = &canceled
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatalf("scan trigger: %v", err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Real delay finished") {
		t.Fatalf("last action = %q, want a failed check, not success", got)
	}
}

// TestPoolScanJobReportsUnverifiedExits keeps the visible check honest: an
// exit the scan could not verify is reported, never counted as checked.
func TestPoolScanJobReportsUnverifiedExits(t *testing.T) {
	fx := newFixture()
	fx.pool, fx.counts = fixturePool(3)
	tested := 2
	fx.scanTested = &tested
	fx.scanSkipped = 1
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatalf("scan trigger: %v", err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got, want := s.ctl.View().LastAction, "Real delay finished (2 of 3 exits; 1 unverified: no egress target)"; got != want {
		t.Fatalf("last action = %q, want %q", got, want)
	}
}

// TestPoolScanJobFailsWhenNoExitCouldBeVerified covers a pool where every exit
// needs a configured egress target: the check must not report success.
func TestPoolScanJobFailsWhenNoExitCouldBeVerified(t *testing.T) {
	fx := newFixture()
	fx.pool, fx.counts = fixturePool(2)
	zero := 0
	fx.scanTested = &zero
	fx.scanSkipped = 2
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatalf("scan trigger: %v", err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Real delay finished") {
		t.Fatalf("last action = %q, want a failed check that names the missing target", got)
	}
}

// TestPoolScanJobNamesCanceledProbes keeps the all-canceled failure honest even
// when some exits were also unverified: cancellation is the real outcome.
func TestPoolScanJobNamesCanceledProbes(t *testing.T) {
	fx := newFixture()
	fx.pool, fx.counts = fixturePool(3)
	fx.scanSkipped = 1
	canceled := contract.OutcomeCanceled
	fx.scanOutcome = &canceled
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatalf("scan trigger: %v", err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	got := s.ctl.View().LastAction
	if !strings.Contains(strings.ToLower(got), "canceled") {
		t.Fatalf("last action = %q, want it to name the canceled probes", got)
	}
}

func TestPoolScanJobDoesNotClaimSuccessOnZeroProgress(t *testing.T) {
	fx := newFixture()
	fx.pool, fx.counts = fixturePool(2)
	noProgress := 0
	fx.scanTested = &noProgress
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolRealDelay, Target{}); err != nil {
		t.Fatalf("scan trigger: %v", err)
	}
	waitFor(t, "pool scan job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Real delay finished") {
		t.Fatalf("last action = %q, want a failed check, not success", got)
	}
	if got := s.caller.countOp(control.OpPoolScan); got != 1 {
		t.Fatalf("pool.scan calls = %d, want 1: a no-progress page must stop the loop", got)
	}
}

// TestPoolTestJobLoopsWithCursorAndProgress covers the tray-side cursor walk:
// each all/first-N test call carries the previous Next cursor, and the job does
// not stop early when page budgets split the batch across several calls.
func TestPoolTestJobLoopsWithCursorAndProgress(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(7)
	fx.pool, fx.counts = rows, counts
	fx.poolTestBatch = 3

	var mu sync.Mutex
	var cursors []string
	var limits []int
	var s *controllerSetup
	s = newSetup(t, fx, nil)
	s.caller.mu.Lock()
	s.caller.onCall = func(req control.Request) {
		if req.Op != control.OpPoolTest {
			return
		}
		mu.Lock()
		cursors = append(cursors, req.Cursor)
		limits = append(limits, req.Limit)
		mu.Unlock()
	}
	s.caller.mu.Unlock()

	res, err := s.ctl.Trigger(context.Background(), ActionPoolTCPingAll, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("pool test trigger = %+v, %v", res, err)
	}
	waitFor(t, "pool test job", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; got != "Tcping finished (7 results)" {
		t.Fatalf("last action = %q", got)
	}
	if got := s.caller.countOp(control.OpPoolTest); got != 3 {
		t.Fatalf("pool.test calls = %d, want 3", got)
	}

	mu.Lock()
	if want := []string{"", "pos-3", "pos-6"}; !reflect.DeepEqual(cursors, want) {
		t.Fatalf("test cursors = %v, want %v", cursors, want)
	}
	if want := []int{0, 0, 0}; !reflect.DeepEqual(limits, want) {
		t.Fatalf("test limits = %v, want %v", limits, want)
	}
	mu.Unlock()

	mu.Lock()
	defer mu.Unlock()
	if want := []string{"", "pos-3", "pos-6"}; !reflect.DeepEqual(cursors, want) {
		t.Fatalf("tcping cursors = %v, want %v", cursors, want)
	}
}

func TestPoolTestJobFailsOnSameCursorWithoutTruncation(t *testing.T) {
	fx := newFixture()
	rows, counts := fixturePool(2)
	fx.pool, fx.counts = rows, counts
	fx.poolTestBatch = 1
	fx.poolTestStuck = true
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolTCPingAll, Target{}); err != nil {
		t.Fatalf("pool test trigger: %v", err)
	}
	waitFor(t, "stalled pool test job", func() bool { return s.ctl.View().Job == nil })
	got := s.ctl.View().LastAction
	if !strings.HasPrefix(got, "Failed:") || strings.Contains(got, "Tcping finished") {
		t.Fatalf("last action = %q, want failed stalled continuation", got)
	}
}

func TestPoolTestTruncatedIsNotReportedAsFinished(t *testing.T) {
	fx := newFixture()
	fx.poolTestTruncated = true
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionPoolTCPingAll, Target{}); err != nil {
		t.Fatalf("pool test trigger: %v", err)
	}
	waitFor(t, "pool test job", func() bool { return s.ctl.View().Job == nil })
	got := s.ctl.View().LastAction
	if !strings.Contains(got, "stopped early") || strings.Contains(got, "Tcping finished") {
		t.Fatalf("last action = %q, want an incomplete result, not a finished test", got)
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) == 0 || !strings.Contains(notes[len(notes)-1].Body, "stopped early") {
		t.Fatalf("notifications = %+v, want the incomplete result", notes)
	}
}

func poolLastRequest(t *testing.T, s *controllerSetup, op string) control.Request {
	t.Helper()
	reqs := s.caller.requests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i].Op == op {
			return reqs[i]
		}
	}
	t.Fatalf("no %s request was sent", op)
	return control.Request{}
}
