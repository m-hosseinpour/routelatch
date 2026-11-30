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

	notes := s.notifier.all()
	if len(notes) != 1 {
		t.Fatalf("initial notifications = %+v, want one", notes)
	}
	if notes[0] != (Notification{Title: "RouteLatch", Body: poolAlertBody, Persistent: true}) {
		t.Fatalf("alert notification = %+v", notes[0])
	}

	// While the same episode continues, the two-second poll repeats nothing.
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.notifier.all(); len(got) != 1 {
		t.Fatalf("repeated alert notifications = %+v", got)
	}

	// A transient status failure keeps the last-seen episode: no recovery is
	// claimed and a healthy read of the same episode repeats nothing.
	s.caller.setFail(control.OpStatus, contract.Timeout, "https://secret.example/x")
	if err := s.ctl.RefreshStatus(ctx); err == nil {
		t.Fatal("expected the status read to fail")
	}
	if got := s.notifier.all(); len(got) != 1 {
		t.Fatalf("status failure produced notifications: %+v", got)
	}
	s.caller.setFail("", contract.Internal, "")
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.notifier.all(); len(got) != 1 {
		t.Fatalf("same episode after a failure repeated: %+v", got)
	}

	// Recovery emits exactly one ordinary notification.
	s.caller.setStatusField("pool", poolStatusData(false))
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes = s.notifier.all()
	if len(notes) != 2 || notes[1] != (Notification{Title: "RouteLatch", Body: poolRecoveredBody}) {
		t.Fatalf("recovery notifications = %+v", notes)
	}
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.notifier.all(); len(got) != 2 {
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
	if got := s.notifier.all(); len(got) != 0 {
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
	if got := s.notifier.all(); len(got) != 0 {
		t.Fatalf("starting engine alerted: %+v", got)
	}
	if view := s.ctl.View(); view.PoolAlert {
		t.Fatal("starting engine raised tray attention")
	}
	s.caller.setStatusField("ready", true)
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes := s.notifier.all()
	if len(notes) != 1 || notes[0].Body != poolAlertBody || !notes[0].Persistent {
		t.Fatalf("first ready alert = %+v", notes)
	}

	// Stopped never alerts and never claims a recovery.
	fx = newFixture()
	fx.status["mode"] = string(contract.ModeStopped)
	fx.status["pool"] = poolStatusData(true)
	s = newSetup(t, fx, nil)
	if got := s.notifier.all(); len(got) != 0 {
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
	if got := s.notifier.all(); len(got) != 1 {
		t.Fatalf("all-direct transition notified: %+v", got)
	}
	s.caller.setStatusField("mode", string(contract.ModeTargeted))
	s.caller.setStatusField("pool", poolStatusData(true))
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	notes = s.notifier.all()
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

	notes := s.notifier.all()
	if len(notes) != 1 || notes[0] != (Notification{Title: "RouteLatch", Body: poolAlertNothingBody, Persistent: true}) {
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
