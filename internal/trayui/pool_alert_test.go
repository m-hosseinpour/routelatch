package trayui

import (
	"context"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

const (
	poolAlertBody        = "No usable exit: retrying every 60s."
	poolAlertNothingBody = "No usable exit: add or import an exit, or configure a probe target."
	poolRecoveredBody    = "Pool recovered: an exit is available again"
)

const (
	poolAlertRow     = "No usable exit — checking the pool every 60s"
	poolAlertNoRetry = "No usable exit — add or import an exit, or configure a probe target"
)

// poolStatusData builds one status.pool object. active adds the complete alert
// object; inactive emits the documented shape an idle service sends.
func poolStatusData(active bool) map[string]any {
	pool := map[string]any{"total": 0, "usable": 0, "healthy": 0, "cooling": 0, "active_exit": ""}
	if active {
		pool["alert"] = map[string]any{
			"active": true, "since": "2026-11-30T12:00:00Z", "retrying": true,
			"next_retry_at": "2026-11-30T12:01:00Z",
		}
	} else {
		pool["alert"] = map[string]any{"active": false, "retrying": false}
	}
	return pool
}

// poolStatusActiveNoRetry is an active alert whose pool has nothing
// probeable (empty or only unprobeable records): retrying is false.
func poolStatusActiveNoRetry() map[string]any {
	pool := map[string]any{"total": 0, "usable": 0, "healthy": 0, "cooling": 0, "active_exit": ""}
	pool["alert"] = map[string]any{
		"active": true, "since": "2026-11-30T12:00:00Z", "retrying": false,
	}
	return pool
}

func TestPoolAlertStatusFieldsAreMapped(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = map[string]any{
		"total": 0, "usable": 0, "healthy": 0, "cooling": 0,
		"active_exit": "x-active",
		"alert": map[string]any{
			"active": true, "since": "2026-11-30T12:00:00Z", "retrying": true,
			"next_retry_at": "2026-11-30T12:01:00Z",
		},
	}
	s := newSetup(t, fx, nil)
	got := s.ctl.Snapshot().Status.Pool
	if got.ActiveExit != contract.ExitID("x-active") {
		t.Fatalf("active exit = %q", got.ActiveExit)
	}
	if !got.Alert.Active || !got.Alert.Retrying {
		t.Fatalf("alert = %+v", got.Alert)
	}
	since, next := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), time.Date(2026, 11, 30, 12, 1, 0, 0, time.UTC)
	if !got.Alert.Since.Equal(since) || !got.Alert.NextRetryAt.Equal(next) {
		t.Fatalf("alert times = %v / %v", got.Alert.Since, got.Alert.NextRetryAt)
	}
}

// A malformed instant or opaque ID must not reach a label as free text.
func TestPoolAlertMalformedValuesAreDropped(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = map[string]any{
		"total": 0, "usable": 0,
		"active_exit": "\x1b[31mevil\nhttps://secret.example",
		"alert": map[string]any{
			"active": true, "since": "not-a-time", "next_retry_at": "<script>",
		},
	}
	s := newSetup(t, fx, nil)
	got := s.ctl.Snapshot().Status.Pool
	if got.ActiveExit != "evil https://secret.example" {
		t.Fatalf("active exit was not sanitized: %q", got.ActiveExit)
	}
	if !got.Alert.Since.IsZero() || !got.Alert.NextRetryAt.IsZero() {
		t.Fatalf("malformed times survived: %v / %v", got.Alert.Since, got.Alert.NextRetryAt)
	}
}

func TestPoolAlertNotifiesOncePerEpisodeAndOnRecovery(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = poolStatusData(true)
	s := newSetup(t, fx, nil)
	ctx := context.Background()

	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 {
		t.Fatalf("initial notifications = %+v, want one", notes)
	}
	if !sameNotification(notes[0], "RouteLatch", poolAlertBody, true) {
		t.Fatalf("alert notification = %+v", notes[0])
	}

	// While the same episode continues, the two-second poll repeats nothing.
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resultNotes(s.notifier.all()); len(got) != 1 {
		t.Fatalf("repeated alert notifications = %+v", got)
	}

	// A transient status failure keeps the last-seen episode: no recovery is
	// claimed and a healthy read of the same episode repeats nothing.
	s.caller.setFail(control.OpStatus, contract.Timeout, "https://secret.example/x")
	if err := s.ctl.RefreshStatus(ctx); err == nil {
		t.Fatal("expected the status read to fail")
	}
	if got := resultNotes(s.notifier.all()); len(got) != 1 {
		t.Fatalf("status failure produced notifications: %+v", got)
	}
	s.caller.setFail("", contract.Internal, "")
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resultNotes(s.notifier.all()); len(got) != 1 {
		t.Fatalf("same episode after a failure repeated: %+v", got)
	}

	// Recovery emits exactly one ordinary notification.
	s.caller.setStatusField("pool", poolStatusData(false))
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes = resultNotes(s.notifier.all())
	if len(notes) != 2 || !sameNotification(notes[1], "RouteLatch", poolRecoveredBody, false) {
		t.Fatalf("recovery notifications = %+v", notes)
	}
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resultNotes(s.notifier.all()); len(got) != 2 {
		t.Fatalf("recovery repeated: %+v", got)
	}
}

func TestPoolAlertNeverAlertsOutsideTargetedOrAllProxy(t *testing.T) {
	ctx := context.Background()

	// All-direct is a valid ready state but must never alert, even if a
	// malformed status sets alert.active.
	fx := newFixture()
	fx.status["mode"] = string(contract.ModeDirectAll)
	fx.status["pool"] = poolStatusData(true)
	s := newSetup(t, fx, nil)
	if got := resultNotes(s.notifier.all()); len(got) != 0 {
		t.Fatalf("all-direct alerted: %+v", got)
	}
	if view := s.ctl.View(); view.PoolAlert {
		t.Fatal("all-direct raised tray attention")
	}
	if _, ok := findNode(s.ctl.View().Root, "pool.alert"); ok {
		t.Fatal("all-direct rendered the pool alert row")
	}

	// A starting engine never alerts; the first ready status starts the
	// episode once.
	fx = newFixture()
	fx.status["ready"] = false
	fx.status["pool"] = poolStatusData(true)
	s = newSetup(t, fx, nil)
	if got := resultNotes(s.notifier.all()); len(got) != 0 {
		t.Fatalf("starting engine alerted: %+v", got)
	}
	if view := s.ctl.View(); view.PoolAlert {
		t.Fatal("starting engine raised tray attention")
	}
	s.caller.setStatusField("ready", true)
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 || notes[0].Body != poolAlertBody || !notes[0].Persistent {
		t.Fatalf("first ready alert = %+v", notes)
	}

	// Stopped never alerts and never claims a recovery.
	fx = newFixture()
	fx.status["mode"] = string(contract.ModeStopped)
	fx.status["pool"] = poolStatusData(true)
	s = newSetup(t, fx, nil)
	if got := resultNotes(s.notifier.all()); len(got) != 0 {
		t.Fatalf("stopped alerted: %+v", got)
	}
	if view := s.ctl.View(); view.PoolAlert {
		t.Fatal("stopped raised tray attention")
	}

	// Leaving an alerting mode for all-direct is not a recovery: it emits
	// nothing, and returning to targeted starts a new episode.
	fx = newFixture()
	fx.status["pool"] = poolStatusData(true)
	s = newSetup(t, fx, nil)
	s.caller.setStatusField("mode", string(contract.ModeDirectAll))
	s.caller.setStatusField("pool", poolStatusData(false))
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resultNotes(s.notifier.all()); len(got) != 1 {
		t.Fatalf("all-direct transition notified: %+v", got)
	}
	s.caller.setStatusField("mode", string(contract.ModeTargeted))
	s.caller.setStatusField("pool", poolStatusData(true))
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes = resultNotes(s.notifier.all())
	if len(notes) != 2 || notes[1].Body != poolAlertBody || !notes[1].Persistent {
		t.Fatalf("new targeted episode = %+v", notes)
	}
}

func TestPoolAlertMenuAttentionAndTooltip(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = poolStatusData(true)
	s := newSetup(t, fx, nil)

	view := s.ctl.View()
	if !view.PoolAlert {
		t.Fatal("ready targeted alert did not raise the tray flag")
	}
	keys := rootKeys(view.Root)
	if len(keys) < 2 || keys[0] != "status" || keys[1] != "pool.alert" {
		t.Fatalf("root keys = %v, want pool.alert right after status", keys)
	}
	row, ok := findNode(view.Root, "pool.alert")
	if !ok || row.Enabled || row.Label != poolAlertRow {
		t.Fatalf("pool alert row = %+v, found=%v", row, ok)
	}
	status, _ := findNode(view.Root, "status")
	if status.Label != "Targeted · no usable exit · retrying" {
		t.Fatalf("status label = %q", status.Label)
	}
	tray := trayFor(view)
	if !tray.PoolAlert {
		t.Fatal("tray did not carry PoolAlert")
	}
	if !strings.Contains(tray.Tooltip, "Targeted · no usable exit · retrying") {
		t.Fatalf("tooltip = %q", tray.Tooltip)
	}

	// All-proxy uses the same fixed text with its own mode word.
	s.caller.setStatusField("mode", string(contract.ModeProxyAll))
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	status, _ = findNode(s.ctl.View().Root, "status")
	if status.Label != "All proxy · no usable exit · retrying" {
		t.Fatalf("all-proxy status label = %q", status.Label)
	}

	// Recovery clears the row, the label, the view flag and the tray flag.
	s.caller.setStatusField("pool", poolStatusData(false))
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	view = s.ctl.View()
	if view.PoolAlert || trayFor(view).PoolAlert {
		t.Fatal("recovery kept the tray attention")
	}
	if strings.Contains(trayFor(view).Tooltip, "no usable exit") {
		t.Fatalf("recovered tooltip = %q", trayFor(view).Tooltip)
	}
	if _, ok := findNode(view.Root, "pool.alert"); ok {
		t.Fatal("recovery kept the pool alert row")
	}
	status, _ = findNode(view.Root, "status")
	if status.Label == "All proxy · no usable exit · retrying" || !strings.Contains(status.Label, "usable") {
		t.Fatalf("recovered status label = %q", status.Label)
	}
}

// A pool with nothing probeable must not promise a retry that cannot happen:
// the notification and root row name both remedies, and the tooltip says there
// is nothing to check.
func TestPoolAlertNothingProbeableUsesNoRetryText(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = poolStatusActiveNoRetry()
	s := newSetup(t, fx, nil)

	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 || !sameNotification(notes[0], "RouteLatch", poolAlertNothingBody, true) {
		t.Fatalf("no-retry alert notification = %+v", notes)
	}
	view := s.ctl.View()
	row, ok := findNode(view.Root, "pool.alert")
	if !ok || row.Label != poolAlertNoRetry {
		t.Fatalf("pool alert row = %+v, found=%v", row, ok)
	}
	status, _ := findNode(view.Root, "status")
	if status.Label != "Targeted · no usable exit · nothing to check" {
		t.Fatalf("status label = %q", status.Label)
	}
	if tooltip := trayFor(view).Tooltip; !strings.Contains(tooltip, "nothing to check") || strings.Contains(tooltip, "retrying") {
		t.Fatalf("tooltip = %q", tooltip)
	}
}

const (
	poolNoHealthyBody        = "No healthy exit: checking the pool every 60s."
	poolNoHealthyNothingBody = "No healthy exit: add or import an exit, or configure a probe target."
	poolNoHealthyRow         = "No healthy exit — checking the pool every 60s"
)

// TestPoolAlertNoHealthyReasonAndCounts covers D70/A+D: the light alert has a
// different fixed reason, the header shows usable and healthy separately, and a
// reason change inside one episode neither repeats the alert nor claims a
// recovery.
func TestPoolAlertNoHealthyReasonAndCounts(t *testing.T) {
	ctx := context.Background()
	fx := newFixture()
	fx.status["pool"] = map[string]any{
		"total": 3, "usable": 3, "healthy": 0, "cooling": 0, "active_exit": "x-a",
		"usable_count": 3, "healthy_count": 0,
		"alert": map[string]any{
			"active": true, "reason": string(contract.PoolAlertNoHealthy),
			"since": "2026-12-08T01:00:00Z", "retrying": true,
			"next_retry_at": "2026-12-08T01:01:00Z",
		},
	}
	s := newSetup(t, fx, nil)

	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 || !sameNotification(notes[0], "RouteLatch", poolNoHealthyBody, true) {
		t.Fatalf("no-healthy alert notification = %+v", notes)
	}
	view := s.ctl.View()
	row, ok := findNode(view.Root, "pool.alert")
	if !ok || row.Label != poolNoHealthyRow {
		t.Fatalf("pool alert row = %+v, found=%v", row, ok)
	}
	status, _ := findNode(view.Root, "status")
	if status.Label != "Targeted · no healthy exit · 3 usable · retrying" {
		t.Fatalf("status label = %q", status.Label)
	}
	if !strings.Contains(trayFor(view).Tooltip, "no healthy exit · 3 usable") {
		t.Fatalf("tooltip = %q", trayFor(view).Tooltip)
	}

	// The same episode moving from no-usable to no-healthy is not a new alert.
	fx2 := newFixture()
	fx2.status["pool"] = poolStatusData(true)
	s2 := newSetup(t, fx2, nil)
	s2.caller.setStatusField("pool", map[string]any{
		"total": 3, "usable": 3, "healthy": 0, "cooling": 0,
		"alert": map[string]any{
			"active": true, "reason": string(contract.PoolAlertNoHealthy),
			"since": "2026-11-30T12:00:00Z", "retrying": true,
		},
	})
	if err := s2.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := resultNotes(s2.notifier.all()); len(got) != 1 {
		t.Fatalf("reason change repeated the alert: %+v", got)
	}

	// Recovery is one ordinary notification and the normal header carries both
	// counts again.
	s.caller.setStatusField("pool", map[string]any{
		"total": 3, "usable": 3, "healthy": 1, "cooling": 0,
		"alert": map[string]any{"active": false, "retrying": false},
	})
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes = resultNotes(s.notifier.all())
	if len(notes) != 2 || !sameNotification(notes[1], "RouteLatch", poolRecoveredBody, false) {
		t.Fatalf("recovery notifications = %+v", notes)
	}
	view = s.ctl.View()
	status, _ = findNode(view.Root, "status")
	if status.Label != "Targeted · 3 usable · 1 healthy · 3 open" {
		t.Fatalf("recovered status label = %q", status.Label)
	}
	if _, ok := findNode(view.Root, "pool.alert"); ok {
		t.Fatal("recovery kept the pool alert row")
	}
}

// TestPoolAlertAndAllProxyConfirmationD21 keeps the new D70 alert and
// confirmation surfaces destination-free: neither a live proposal, a rule
// operand nor a status warning may reach the notification, Last action, tooltip,
// status row, pool alert row or Mode submenu.
func TestPoolAlertAndAllProxyConfirmationD21(t *testing.T) {
	const canary = "rl-a21-canary.example"
	fx := newFixture()
	fx.status["pool"] = map[string]any{
		"total": 1, "usable": 1, "healthy": 0, "cooling": 0, "active_exit": "x-a",
		"usable_count": 1, "healthy_count": 0,
		"alert": map[string]any{
			"active": true, "reason": string(contract.PoolAlertNoHealthy),
			"since": "2026-12-08T01:00:00Z", "retrying": false,
		},
	}
	fx.status["warnings"] = []string{"probe target http://" + canary + "/share?token=secret"}
	fx.proposals[0].Destination.Host = canary
	fx.proposals[0].Suffix = canary
	fx.rules[0].Host = canary
	s := newSetup(t, fx, nil)

	if _, err := s.ctl.Trigger(context.Background(), ActionModeAllProxy, Target{}); err != nil {
		t.Fatalf("arm the all-proxy confirmation: %v", err)
	}
	view := s.ctl.View()
	texts := []string{view.LastAction, trayFor(view).Tooltip}
	for _, key := range []string{"status", "pool.alert", "mode"} {
		node, ok := findNode(view.Root, key)
		if !ok {
			t.Fatalf("menu node %q missing", key)
		}
		walk(node, func(n Node) { texts = append(texts, n.Label) })
	}
	for _, note := range resultNotes(s.notifier.all()) {
		texts = append(texts, note.Title, note.Body)
	}
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, forbidden := range []string{"rl-a21-canary", "http://", "https://", "token=", "secret", "share?"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("D70 alert/confirmation leaked %q: %q", forbidden, text)
			}
		}
	}
	if _, ok := findNode(view.Root, "mode.all-proxy.confirm"); !ok {
		t.Fatal("the confirmation path was not armed for the D21 check")
	}
}

// TestPoolAlertNoHealthyNothingProbeable keeps the no-retry promise honest for
// D70 as well.
func TestPoolAlertNoHealthyNothingProbeable(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = map[string]any{
		"total": 1, "usable": 1, "healthy": 0, "cooling": 0,
		"alert": map[string]any{
			"active": true, "reason": string(contract.PoolAlertNoHealthy),
			"since": "2026-12-08T01:00:00Z", "retrying": false,
		},
	}
	s := newSetup(t, fx, nil)
	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 || notes[0].Body != poolNoHealthyNothingBody || !notes[0].Persistent {
		t.Fatalf("no-healthy no-retry notification = %+v", notes)
	}
	status, _ := findNode(s.ctl.View().Root, "status")
	if status.Label != "Targeted · no healthy exit · 1 usable · nothing to check" {
		t.Fatalf("status label = %q", status.Label)
	}
}
