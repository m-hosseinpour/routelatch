package trayui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/update"
)

func fixtureEngineUpdate() (map[string]any, map[string]any) {
	engine := map[string]any{
		"mode": "external", "available": false, "healthy": false,
		"version": "26.1.1", "failure": "gate",
		"reason": "the Xray executable is not present; install it with 'routelatch update install xray'",
	}
	update := map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray", "current": "26.3.27", "latest": "26.3.28",
				"update_available": true, "kind": "patch", "installed": true,
			},
			map[string]any{
				"engine": "sing-box", "current": "", "latest": "",
				"update_available": false, "installed": false,
				"reason": "optional engine not installed",
			},
		},
	}
	return engine, update
}

func TestStatusParsesEngineUpdateAndSettings(t *testing.T) {
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	checked := false
	fx.config.Updates = contract.UpdatesConfig{Check: &checked, AutoInstall: true}
	fx.config.TLSFragment = true
	fx.config.UDPFailover = true
	s := newSetup(t, fx, nil)
	snap := s.ctl.Snapshot()

	if !snap.Status.Known || !snap.Status.Engine.Known || snap.Status.Engine.Mode != "external" {
		t.Fatalf("engine view = %+v", snap.Status.Engine)
	}
	if snap.Status.Engine.Version != "26.1.1" || !strings.Contains(snap.Status.Engine.Reason, "Xray executable is not present") {
		t.Fatalf("engine detail = %+v", snap.Status.Engine)
	}
	if !snap.Status.Update.Known || len(snap.Status.Update.Engines) != 2 {
		t.Fatalf("update view = %+v", snap.Status.Update)
	}
	if row := snap.Status.Update.Engines[0]; row.Engine != "xray" || !row.UpdateAvailable || row.Current != "26.3.27" || row.Latest != "26.3.28" {
		t.Fatalf("xray row = %+v", row)
	}
	if !snap.Config.Known || snap.Config.UpdatesCheck || !snap.Config.UpdatesAutoInstall ||
		!snap.Config.TLSFragment || !snap.Config.UDPFailover {
		t.Fatalf("config view = %+v", snap.Config)
	}
}

func TestSettingsCheckboxStatesAndConfigSet(t *testing.T) {
	checked := true
	fx := newFixture()
	fx.config.Updates = contract.UpdatesConfig{Check: &checked}
	fx.config.TLSFragment = true
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	rows := []struct {
		key     string
		label   string
		checked bool
		config  string
		value   string
	}{
		{"settings.updates.check", "Check for updates", true, "updates.check", "off"},
		{"settings.updates.auto_install", "Install updates automatically", false, "updates.auto_install", "on"},
		{"settings.privacy.tls_fragment", "TLS fragmentation (stealth)", true, "privacy.tls_fragment", "off"},
		{"settings.udp.failover", "UDP failover", false, "udp_failover", "on"},
	}
	for _, tc := range rows {
		n, ok := findNode(view.Root, tc.key)
		if !ok {
			t.Fatalf("missing settings row %q", tc.key)
		}
		if n.Label != tc.label || n.Check != CheckCheckbox || n.Checked != tc.checked || !n.Enabled {
			t.Fatalf("%s = %+v, want label %q checked %t", tc.key, n, tc.label, tc.checked)
		}
		if n.Action != ActionConfigSet || n.Target.ConfigKey != tc.config || n.Target.ConfigValue != tc.value {
			t.Fatalf("%s target = %+v", tc.key, n.Target)
		}
	}

	if _, ok := findNode(view.Root, "settings.engine.external"); ok {
		t.Fatal("removed external engine toggle is still rendered")
	}
	if _, ok := findNode(view.Root, "settings.engine.external.reason"); ok {
		t.Fatal("removed external engine gate reason is still rendered")
	}
	res, err := s.ctl.Trigger(context.Background(), ActionConfigSet, Target{ConfigKey: "updates.check", ConfigValue: "off"})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("config set = %+v, %v", res, err)
	}
	if got := s.caller.countOp(control.OpConfigSet); got != 1 {
		t.Fatalf("config.set requests = %d, want 1", got)
	}
	req := s.caller.requests()[len(s.caller.requests())-1]
	if req.Key != "updates.check" || req.Value != "off" {
		t.Fatalf("config.set request = %+v", req)
	}
	if s.ctl.Snapshot().Config.UpdatesCheck {
		t.Fatal("checkbox state did not follow the returned config")
	}
	if n, _ := findNode(s.ctl.View().Root, "settings.updates.check"); n.Checked {
		t.Fatalf("checkbox stayed checked: %+v", n)
	}
	if got := s.ctl.View().LastAction; got != "Update checks: off" {
		t.Fatalf("last action = %q", got)
	}

	res, err = s.ctl.Trigger(context.Background(), ActionConfigSet, Target{ConfigKey: "privacy.tls_fragment", ConfigValue: "off"})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("TLS config set = %+v, %v", res, err)
	}
	view = s.ctl.View()
	if n, ok := findNode(view.Root, "settings.restart.notice"); !ok || n.Label != "Applies at the next engine start" {
		t.Fatalf("restart notice = %+v", n)
	}
	if n, ok := findNode(view.Root, "settings.restart.apply"); !ok || !n.Enabled || n.Action != ActionRestartEngine {
		t.Fatalf("restart action = %+v", n)
	}
	if got := s.ctl.View().LastAction; !strings.Contains(got, "TLS fragmentation: off") || !strings.Contains(got, "restart") {
		t.Fatalf("TLS last action = %q", got)
	}

	res, err = s.ctl.Trigger(context.Background(), ActionConfigSet, Target{ConfigKey: "privacy.tls_fragment", ConfigValue: "on"})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("TLS config set on = %+v, %v", res, err)
	}
	if got := s.ctl.View().LastAction; !strings.Contains(got, "TLS fragmentation: on") ||
		!strings.Contains(got, "Cloudflare-fronted") || !strings.Contains(got, "time out") {
		t.Fatalf("enabling TLS fragmentation did not warn: %q", got)
	}
}

func TestExternalToggleRemovedFromSettings(t *testing.T) {
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	fx.tun = contract.TunStatus{Desired: true, State: contract.TunOn, Helper: contract.TunHelperInstalled}
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	for _, key := range []string{"settings.engine.external", "settings.engine.external.reason"} {
		if n, ok := findNode(view.Root, key); ok {
			t.Fatalf("removed external engine row %q is still rendered: %+v", key, n)
		}
	}
	if _, ok := findNode(view.Root, "settings.engine.info"); !ok {
		t.Fatal("engine info row is missing")
	}
	if _, err := s.ctl.Trigger(context.Background(), ActionConfigSet, Target{ConfigKey: "engine.external", ConfigValue: "on"}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("removed engine.external setting trigger = %v, want ErrBlocked", err)
	}
	if s.caller.countOp(control.OpConfigSet) != 0 {
		t.Fatal("removed engine.external setting reached the socket")
	}
}

func TestUpdatesMenuRowsRootIndicationAndJobs(t *testing.T) {
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	if n, _ := findNode(view.Root, "update.available"); n.Label != "Update available · xray" || n.Enabled {
		t.Fatalf("root update row = %+v", n)
	}
	if n, _ := findNode(view.Root, "updates.engine.xray"); n.Label != "xray · 26.3.27 → 26.3.28" || n.Enabled {
		t.Fatalf("xray engine row = %+v", n)
	}
	if n, _ := findNode(view.Root, "updates.engine.sing-box"); n.Label != "sing-box · optional, not installed" {
		t.Fatalf("sing-box row = %+v", n)
	}
	install, ok := findNode(view.Root, "updates.install.xray")
	if !ok || !install.Enabled || install.Target.UpdateEngine != "xray" || install.Action != ActionUpdateInstall {
		t.Fatalf("xray install row = %+v", install)
	}
	if _, ok := findNode(view.Root, "updates.install.sing-box"); ok {
		t.Fatal("an install row was offered for an engine without an update")
	}

	res, err := s.ctl.Trigger(context.Background(), ActionUpdateCheck, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("update check = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	if got := s.caller.countOp(control.OpUpdateCheck); got != 1 {
		t.Fatalf("update.check requests = %d, want 1", got)
	}
	if got := s.ctl.View().LastAction; got != "Update check finished: 1 update available" {
		t.Fatalf("last action = %q", got)
	}

	// A checking status suppresses both the root claim and install rows.
	fx.update["checking"] = true
	s.caller.mu.Lock()
	s.caller.fx.update = fx.update
	s.caller.mu.Unlock()
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	view = s.ctl.View()
	if n, _ := findNode(view.Root, "updates.engine.xray"); n.Label != "xray · checking…" {
		t.Fatalf("checking row = %+v", n)
	}
	if _, ok := findNode(view.Root, "update.available"); ok {
		t.Fatal("root update row survived a checking state")
	}
	if _, ok := findNode(view.Root, "updates.install.xray"); ok {
		t.Fatal("install row survived a checking state")
	}
}

func TestSettingsShowsEngineModeAvailabilityVersionAndReason(t *testing.T) {
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	info, ok := findNode(view.Root, "settings.engine.info")
	if !ok || info.Enabled {
		t.Fatalf("engine info row = %+v (found %t), want a disabled info row", info, ok)
	}
	for _, want := range []string{"external", "unavailable", "26.1.1"} {
		if !strings.Contains(info.Label, want) {
			t.Fatalf("engine info %q does not show %q", info.Label, want)
		}
	}
	reason, ok := findNode(view.Root, "settings.engine.info.reason")
	if !ok || !strings.Contains(reason.Label, "Xray executable is not present") {
		t.Fatalf("engine reason row = %+v (found %t)", reason, ok)
	}
}

func TestUpdateCheckReportsAllEngineErrors(t *testing.T) {
	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray", "installed": true,
				"error": "release check failed: Get \"https://api.github.com/repos/XTLS/Xray-core/releases/latest\": dial tcp 203.0.113.9:443: connection refused",
			},
			map[string]any{"engine": "sing-box", "error": "read release response: unexpected EOF"},
		},
	}
	s := newSetup(t, fx, nil)
	res, err := s.ctl.Trigger(context.Background(), ActionUpdateCheck, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("update check = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	got := s.ctl.View().LastAction
	if !strings.HasPrefix(got, "Update check finished with errors: ") {
		t.Fatalf("update check result = %q, want an error completion", got)
	}
	if strings.Contains(strings.ToLower(got), "no updates") {
		t.Fatalf("all-failed check claimed no updates: %q", got)
	}
	if !strings.Contains(got, "release check failed") {
		t.Fatalf("update check does not surface the first reason: %q", got)
	}
	for _, forbidden := range []string{"https", "api.github.com", "203.0.113.9"} {
		if strings.Contains(strings.ToLower(got), forbidden) {
			t.Fatalf("update check leaked %q: %q", forbidden, got)
		}
	}
}

func TestUpdateLabelsRedactURLAndHost(t *testing.T) {
	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray",
				"error":  "release check failed: Get \"https://api.github.com/repos/XTLS/Xray-core/releases/latest\": dial tcp 203.0.113.9:443: connection refused",
			},
		},
	}
	s := newSetup(t, fx, nil)
	row, ok := findNode(s.ctl.View().Root, "updates.engine.xray")
	if !ok {
		t.Fatal("missing xray update row")
	}
	if !strings.Contains(row.Label, "error:") || !strings.Contains(row.Label, "release check failed") {
		t.Fatalf("update row lost its reason: %q", row.Label)
	}
	if len([]rune(row.Label)) > LabelLimit {
		t.Fatalf("update row is %d runes, want <= %d", len([]rune(row.Label)), LabelLimit)
	}
	walk(s.ctl.View().Root, func(n Node) {
		if strings.HasPrefix(n.Key, "diagnostics.env") {
			return
		}
		lower := strings.ToLower(n.Label)
		for _, forbidden := range []string{"https://", "http://", "api.github.com", "203.0.113.9"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("menu label %q leaked %q: %q", n.Key, forbidden, n.Label)
			}
		}
	})
}

func TestUpdateCheckReportsPartialEngineError(t *testing.T) {
	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray", "current": "26.3.27", "latest": "26.3.28",
				"update_available": true, "installed": true,
				"error": "release check failed: Get \"https://api.github.com/repos/XTLS/Xray-core/releases/latest\": dial tcp 203.0.113.9:443: connection refused",
			},
			map[string]any{
				"engine": "sing-box", "current": "1.14.4", "latest": "1.14.4",
				"update_available": false, "installed": true,
			},
		},
	}
	s := newSetup(t, fx, nil)
	res, err := s.ctl.Trigger(context.Background(), ActionUpdateCheck, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("update check = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	got := s.ctl.View().LastAction
	if !strings.HasPrefix(got, "Update check finished with errors: ") {
		t.Fatalf("partial failure result = %q, want an error completion", got)
	}
	if strings.Contains(strings.ToLower(got), "no updates") {
		t.Fatalf("partial failure claimed no updates: %q", got)
	}
	if !strings.Contains(got, "release check failed") {
		t.Fatalf("partial failure does not surface the first reason: %q", got)
	}
	for _, forbidden := range []string{"https", "api.github.com", "203.0.113.9"} {
		if strings.Contains(strings.ToLower(got), forbidden) {
			t.Fatalf("partial failure leaked %q: %q", forbidden, got)
		}
	}
}

func TestUpdateRedactionKeepsArtifactNames(t *testing.T) {
	const asset = "xray-26.12.1-linux-64.zip"
	reason := redactUpdateReason("asset " + asset + " digest mismatch")
	if reason != "asset "+asset+" digest mismatch" {
		t.Fatalf("artifact name changed: %q", reason)
	}
	if strings.Contains(reason, "[host]") {
		t.Fatalf("artifact name became a host: %q", reason)
	}
	for raw, want := range map[string]string{
		"see https://api.github.com/repos/x":   "see [link]",
		"see //api.github.com/repos/x now":     "see [link] now",
		"dial tcp 203.0.113.9:443: refused":    "dial tcp [host]: refused",
		"unexpected HTTP status 500 from host": "unexpected HTTP status 500 from host",
	} {
		if got := redactUpdateReason(raw); got != want {
			t.Fatalf("redactUpdateReason(%q) = %q, want %q", raw, got, want)
		}
	}

	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{"engine": "xray", "error": "asset " + asset + " digest mismatch"},
		},
	}
	s := newSetup(t, fx, nil)
	row, ok := findNode(s.ctl.View().Root, "updates.engine.xray")
	if !ok || !strings.Contains(row.Label, asset) || strings.Contains(row.Label, "[host]") {
		t.Fatalf("update row = %+v, want the artifact name kept", row)
	}
}

func TestUpdateRowShowsInstalledVersionAndRunningOverride(t *testing.T) {
	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray", "current": "27.1.1", "latest": "27.2.1",
				"update_available": true, "installed": true,
				"installed_version": "27.2.1", "installed_path": "/data/engines/xray/27.2.1/xray",
				"reason": "ROUTELATCH_XRAY_EXEC takes precedence and remains the running executable; the managed install is unused until that override is removed",
			},
		},
	}
	s := newSetup(t, fx, nil)
	row, ok := findNode(s.ctl.View().Root, "updates.engine.xray")
	if !ok {
		t.Fatal("missing xray update row")
	}
	for _, want := range []string{"27.1.1", "27.2.1", "installed 27.2.1", "not running"} {
		if !strings.Contains(row.Label, want) {
			t.Fatalf("update row %q does not show %q", row.Label, want)
		}
	}
	if strings.Contains(row.Label, "up to date") {
		t.Fatalf("update row claimed up to date while the running override is older: %q", row.Label)
	}
}

func TestUpdateInstallMissingEngineOfferedAndCompletes(t *testing.T) {
	fx := newFixture()
	fx.update = map[string]any{
		"enabled": true, "auto_install": false, "checking": false,
		"engines": []any{
			map[string]any{
				"engine": "xray", "current": "26.3.27", "latest": "26.3.28",
				"update_available": true, "installed": true,
			},
			map[string]any{
				"engine": "sing-box", "current": "", "latest": "1.14.4",
				"update_available": true, "installed": false,
			},
		},
	}
	s := newSetup(t, fx, nil)
	if row, _ := findNode(s.ctl.View().Root, "updates.engine.sing-box"); !strings.Contains(row.Label, "not installed") {
		t.Fatalf("sing-box row = %+v, want it marked not installed", row)
	}
	install, ok := findNode(s.ctl.View().Root, "updates.install.sing-box")
	if !ok || !install.Enabled || install.Target.UpdateEngine != "sing-box" || install.Action != ActionUpdateInstall {
		t.Fatalf("sing-box install row = %+v", install)
	}

	res, err := s.ctl.Trigger(context.Background(), ActionUpdateInstall, Target{UpdateEngine: "sing-box"})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("install click = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	req := lastRequestWithOp(s.caller.requests(), control.OpUpdateInstall)
	if req == nil || req.ID != "sing-box" {
		t.Fatalf("install request = %+v", req)
	}
	got := s.ctl.View().LastAction
	if !strings.Contains(got, "Installed sing-box") || !strings.Contains(got, "restart the engine to use it") {
		t.Fatalf("install result = %q, want the short restart completion", got)
	}
	if strings.Contains(got, "restart the engine to apply") {
		t.Fatalf("install result invented a restart claim: %q", got)
	}
}

func TestUDPFailoverRowIsUnique(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	count := 0
	var row Node
	walk(s.ctl.View().Root, func(n Node) {
		if n.Label == "UDP failover" {
			count++
			row = n
		}
	})
	if count != 1 {
		t.Fatalf("UDP failover rows = %d, want exactly 1", count)
	}
	if row.Key != "settings.udp.failover" || row.Action != ActionConfigSet ||
		row.Target.ConfigKey != "udp_failover" {
		t.Fatalf("UDP failover row = %+v, want the Settings checkbox", row)
	}
}

func TestUpdateInstallCompletionUsesShortActionSpecificLine(t *testing.T) {
	cases := []struct {
		name, notice, want string
	}{
		{
			name:   "ordinary",
			notice: "restart required: the new engine is installed; restart the service to use it (the running engine is unchanged)",
			want:   "Installed xray 27.2.1; restart the engine to use it",
		},
		{
			name:   "override",
			notice: "installed under the data directory; ROUTELATCH_XRAY_EXEC still takes precedence, so a restart keeps using /data/engines/xray/27.2.1/xray and the managed binary is not used until that override is removed",
			want:   "Installed xray 27.2.1; an environment override is still in use",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture()
			fx.engine, fx.update = fixtureEngineUpdate()
			fx.installResult = &control.UpdateInstallData{
				Engine: update.EngineXray, Installed: true, Version: "27.2.1", Notice: tc.notice,
			}
			s := newSetup(t, fx, nil)
			res, err := s.ctl.Trigger(context.Background(), ActionUpdateInstall, Target{UpdateEngine: "xray"})
			if err != nil || res.Status != ResultJobStarted {
				t.Fatalf("install click = %+v, %v", res, err)
			}
			waitForJobEnd(t, s)
			got := s.ctl.View().LastAction
			if got != tc.want {
				t.Fatalf("completion = %q, want %q", got, tc.want)
			}
			if len([]rune(got)) > LabelLimit {
				t.Fatalf("completion is %d runes, want <= %d: %q", len([]rune(got)), LabelLimit, got)
			}
			if strings.Contains(got, "…") {
				t.Fatalf("completion was elided mid-phrase: %q", got)
			}
		})
	}
}

func TestUpdateInstallCompletionBoundDropsVersionNotAction(t *testing.T) {
	long := strings.Repeat("9", LabelLimit)
	got := installCompletionLabel("xray", long, "restart required")
	if len([]rune(got)) > LabelLimit {
		t.Fatalf("completion is %d runes, want <= %d: %q", len([]rune(got)), LabelLimit, got)
	}
	if !strings.HasSuffix(got, "; "+installRestartAction) || strings.Contains(got, "…") {
		t.Fatalf("completion = %q, want the action phrase kept without elision", got)
	}
}

func TestUpdateInstallIsOneClick(t *testing.T) {
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	s := newSetup(t, fx, nil)
	ctx := context.Background()

	res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: "xray"})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("install click = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	if got := s.caller.countOp(control.OpUpdateInstall); got != 1 {
		t.Fatalf("install requests = %d, want 1", got)
	}
	req := lastRequestWithOp(s.caller.requests(), control.OpUpdateInstall)
	if req == nil || req.ID != "xray" {
		t.Fatalf("install request = %+v", req)
	}
	if got := s.ctl.View().LastAction; !strings.Contains(got, "Installed xray 26.12.1") || !strings.Contains(got, "restart") {
		t.Fatalf("install result = %q", got)
	}
	if _, ok := findNode(s.ctl.View().Root, "updates.confirm"); ok {
		t.Fatal("install still rendered a tray confirmation row")
	}
}

func TestPrivacyMACRowsTunGateAndOneClickActions(t *testing.T) {
	fx := newFixture()
	fx.tun = contract.TunStatus{Desired: true, State: contract.TunOn, Helper: contract.TunHelperInstalled}
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	for _, key := range []string{
		"privacy.mac.stable", "privacy.mac.random", "privacy.mac.revert",
	} {
		n, _ := findNode(view.Root, key)
		if n.Enabled {
			t.Fatalf("%s enabled while TUN is on: %+v", key, n)
		}
	}
	if n, _ := findNode(view.Root, "privacy.mac.reset"); !n.Enabled {
		t.Fatalf("reset row = %+v, want it available under TUN", n)
	}
	if n, _ := findNode(view.Root, "privacy.mac.status"); !n.Enabled {
		t.Fatalf("status row = %+v, want it available under TUN", n)
	}
	reason, ok := findNode(view.Root, "privacy.mac.reason")
	if !ok || !strings.Contains(reason.Label, "TUN must be off") {
		t.Fatalf("MAC gate reason = %+v", reason)
	}
	if _, err := s.ctl.Trigger(context.Background(), ActionMACApply, Target{MACMode: "stable"}); err == nil {
		t.Fatal("MAC apply was accepted while TUN is on")
	}

	// TUN off: every MAC action runs on the first click.
	s.caller.setTun(contract.TunStatus{Desired: false, State: contract.TunOff, Helper: contract.TunHelperInstalled})
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := s.ctl.Trigger(ctx, ActionMACApply, Target{MACMode: "random"})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("MAC apply click = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	req := lastRequestWithOp(s.caller.requests(), control.OpMACApply)
	if req == nil || req.MACMode != "random" {
		t.Fatalf("MAC apply request = %+v", req)
	}
	if got := s.ctl.View().LastAction; got != "MAC random: applied" {
		t.Fatalf("MAC apply result = %q", got)
	}
	if _, ok := findNode(s.ctl.View().Root, "privacy.confirm"); ok {
		t.Fatal("MAC apply still rendered a tray confirmation row")
	}

	res, err = s.ctl.Trigger(ctx, ActionMACRevert, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("MAC revert click = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	if got := s.caller.countOp(control.OpMACRevert); got != 1 {
		t.Fatalf("MAC revert requests = %d, want 1", got)
	}

	// Reset is available under TUN and also runs on the first click.
	s.caller.setTun(contract.TunStatus{Desired: true, State: contract.TunOn, Helper: contract.TunHelperInstalled})
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	res, err = s.ctl.Trigger(ctx, ActionMACReset, Target{})
	if err != nil || res.Status != ResultJobStarted {
		t.Fatalf("MAC reset click = %+v, %v", res, err)
	}
	waitForJobEnd(t, s)
	req = lastRequestWithOp(s.caller.requests(), control.OpMACReset)
	if req == nil || !req.Force {
		t.Fatalf("MAC reset request = %+v", req)
	}
	if got := s.ctl.View().LastAction; got != "MAC change record discarded" {
		t.Fatalf("MAC reset result = %q", got)
	}
	if _, ok := findNode(s.ctl.View().Root, "privacy.confirm"); ok {
		t.Fatal("MAC reset still rendered a tray confirmation row")
	}
}

func TestPrivacyMACStatusOnDemand(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	res, err := s.ctl.Trigger(context.Background(), ActionMACStatus, Target{})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("mac status = %+v, %v", res, err)
	}
	if got := s.caller.countOp(control.OpMACStatus); got != 1 {
		t.Fatalf("mac.status requests = %d", got)
	}
	view := s.ctl.View()
	preview, ok := findNode(view.Root, "privacy.mac.preview")
	if !ok || !strings.Contains(preview.Label, "home") || !strings.Contains(preview.Label, "02:00:00:00:00:01") {
		t.Fatalf("MAC preview = %+v", preview)
	}
}

func TestPoolRootLabelUsesStatusHealthyCount(t *testing.T) {
	fx := newFixture()
	fx.status["pool"] = map[string]any{"total": 176, "usable": 140, "healthy": 7, "cooling": 20}
	s := newSetup(t, fx, nil)
	if n, _ := findNode(s.ctl.View().Root, "pool"); n.Label != "Pool · 7 healthy" {
		t.Fatalf("pool root = %q, want the status count", n.Label)
	}

	s.caller.setTransport(true)
	_ = s.ctl.RefreshStatus(context.Background())
	if n, _ := findNode(s.ctl.View().Root, "pool"); n.Label != "Pool" {
		t.Fatalf("pool root = %q, want the plain unknown label", n.Label)
	}
}

func lastRequestWithOp(requests []control.Request, op string) *control.Request {
	for i := len(requests) - 1; i >= 0; i-- {
		if requests[i].Op == op {
			return &requests[i]
		}
	}
	return nil
}

func TestTrayLabelsDoNotSayCoverage(t *testing.T) {
	fx := newFixture()
	fx.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, Helper: contract.TunHelperInstalled,
		LastError: contract.TunReasonConflict,
	}
	s := newSetup(t, fx, nil)
	snapshot := s.ctl.Snapshot()
	for _, label := range allLabels(s.ctl.View().Root) {
		if strings.Contains(strings.ToLower(label), "coverage") {
			t.Fatalf("tray label still says coverage: %q", label)
		}
	}
	if strings.Contains(strings.ToLower(snapshot.Status.Tun.Detail), "coverage") {
		t.Fatalf("tun detail still says coverage: %q", snapshot.Status.Tun.Detail)
	}
}
