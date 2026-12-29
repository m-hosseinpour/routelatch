package trayui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func envProxyFixture() control.EnvStateData {
	return control.EnvStateData{
		Mode: contract.ProxyEnvAuto, FollowDesktop: true,
		Applied: true, DesktopApplied: true,
		AppliedAt: "2026-12-01T10:00:00Z",
		Keys:      []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"},
		Files: []control.EnvFileData{
			{Path: "/data/env.d/90-routelatch-proxy.conf", Scope: "environment.d", Present: true, Managed: true},
			{Path: "/data/routelatch/env.sh", Scope: "shell", Present: true, Managed: true, Drifted: true},
		},
		Notice: "a managed proxy environment file changed outside RouteLatch",
	}
}

// TestEnvProxyMenuRendersStatusRadiosFilesAndNotice covers the Env proxy root
// submenu (D49) right after Desktop proxy: one status row, the three exclusive
// mode radios, a refresh action and a read-only file view with drift.
func TestEnvProxyMenuRendersStatusRadiosFilesAndNotice(t *testing.T) {
	fx := newFixture()
	fx.proxyEnv = envProxyFixture()
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	keys := rootKeys(view.Root)
	desktopIndex, envIndex := -1, -1
	for i, key := range keys {
		switch key {
		case "desktop":
			desktopIndex = i
		case "envproxy":
			envIndex = i
		}
	}
	if desktopIndex < 0 || envIndex != desktopIndex+1 {
		t.Fatalf("root order = %v, want Env proxy directly after Desktop proxy", keys)
	}
	menu, ok := findNode(view.Root, "envproxy")
	if !ok || menu.Kind != NodeSubmenu || menu.Label != "Env proxy" {
		t.Fatalf("env submenu = %+v", menu)
	}
	if status, _ := findNode(view.Root, "envproxy.status"); status.Enabled || status.Label != "Env proxy: auto · applied" {
		t.Fatalf("env status = %+v", status)
	}

	want := []struct {
		key     string
		label   string
		mode    contract.ProxyEnvMode
		checked bool
	}{
		{"envproxy.mode.auto", "Follow desktop proxy", contract.ProxyEnvAuto, true},
		{"envproxy.mode.on", "Always on", contract.ProxyEnvOn, false},
		{"envproxy.mode.off", "Off", contract.ProxyEnvOff, false},
	}
	for _, tc := range want {
		n, ok := findNode(view.Root, tc.key)
		if !ok || n.Check != CheckRadio || n.Checked != tc.checked || !n.Enabled {
			t.Fatalf("%s = %+v", tc.key, n)
		}
		if n.Label != tc.label || n.Action != ActionEnvSet || n.Target.ProxyEnvMode != tc.mode {
			t.Fatalf("%s label/action = %+v", tc.key, n)
		}
	}
	if n, _ := findNode(view.Root, "envproxy.refresh"); !n.Enabled || n.Action != ActionEnvRefresh {
		t.Fatalf("env refresh = %+v", n)
	}

	files, ok := findNode(view.Root, "envproxy.files")
	if !ok || files.Label != "Files (2)" || files.Kind != NodeSubmenu {
		t.Fatalf("files = %+v", files)
	}
	file0, _ := findNode(files, "envproxy.file.0")
	if file0.Enabled || !strings.Contains(file0.Label, "managed") ||
		!strings.Contains(file0.Label, "environment.d") || !strings.Contains(file0.Label, "90-routelatch-proxy.conf") {
		t.Fatalf("file 0 = %+v", file0)
	}
	file1, _ := findNode(files, "envproxy.file.1")
	if !strings.Contains(file1.Label, "drift") {
		t.Fatalf("drifted file = %+v", file1)
	}
	if notice, _ := findNode(view.Root, "envproxy.notice"); notice.Enabled || !strings.Contains(notice.Label, "changed outside RouteLatch") {
		t.Fatalf("env notice = %+v", notice)
	}
	// The env surface is a status view: it carries no proxy value or secret.
	env, _ := findNode(view.Root, "envproxy")
	walk(env, func(n Node) {
		if n.Key == "envproxy.socks" {
			if n.Label != "SOCKS ALL_PROXY (socks5h)" {
				t.Fatalf("socks label = %q", n.Label)
			}
			return
		}
		for _, forbidden := range []string{"://", "127.0.0.1", "socks5", "secret"} {
			if strings.Contains(n.Label, forbidden) {
				t.Fatalf("env label leaked %q: %q", forbidden, n.Label)
			}
		}
		if containsControl(n.Label) || runeLen(n.Label) > LabelLimit {
			t.Fatalf("unsafe env label: %q", n.Label)
		}
	})
}

// TestEnvProxyModeSendsTheDocumentedRequest covers the single-click mode radio:
// it sends env.set with the selected mode and reflects the returned state.
func TestEnvProxyModeSendsTheDocumentedRequest(t *testing.T) {
	fx := newFixture()
	fx.proxyEnv = envProxyFixture()
	fx.proxyEnv.Applied = false
	for i := range fx.proxyEnv.Files {
		fx.proxyEnv.Files[i].Drifted = false
	}
	s := newSetup(t, fx, nil)

	node, ok := findNode(s.ctl.View().Root, "envproxy.mode.on")
	if !ok || !node.Enabled {
		t.Fatalf("always-on radio = %+v", node)
	}
	if _, err := s.ctl.Trigger(context.Background(), node.Action, node.Target); err != nil {
		t.Fatalf("env set trigger: %v", err)
	}
	waitFor(t, "env set job", func() bool { return s.ctl.View().Job == nil })
	if got := s.caller.countOp(control.OpEnvSet); got != 1 {
		t.Fatalf("env.set requests = %d, want 1", got)
	}
	var sent control.Request
	for _, req := range s.caller.requests() {
		if req.Op == control.OpEnvSet {
			sent = req
		}
	}
	if sent.Mode != string(contract.ProxyEnvOn) {
		t.Fatalf("env.set mode = %q, want on", sent.Mode)
	}
	view := s.ctl.View()
	if got := s.ctl.Snapshot().ProxyEnv.Mode; got != contract.ProxyEnvOn {
		t.Fatalf("snapshot env mode = %q", got)
	}
	if n, _ := findNode(view.Root, "envproxy.mode.on"); !n.Checked || n.Check != CheckRadio {
		t.Fatalf("always-on radio after the change = %+v", n)
	}
	if n, _ := findNode(view.Root, "envproxy.mode.auto"); n.Checked {
		t.Fatalf("auto stayed checked: %+v", n)
	}
	if got := view.LastAction; got != "Env proxy: on · not applied" {
		t.Fatalf("last action = %q", got)
	}
	if got := s.caller.countOp(control.OpEnvStatus); got < 1 {
		t.Fatal("the env status was never read")
	}
}

// TestEnvProxyRefreshAndFailure covers the refresh action and the failure rule:
// an env read failure disables the radios with a reason but never marks the
// engine unavailable or fakes an off state.
func TestEnvProxyRefreshAndFailure(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	before := s.caller.countOp(control.OpEnvStatus)
	if _, err := s.ctl.Trigger(ctx, ActionEnvRefresh, Target{}); err != nil {
		t.Fatalf("env refresh: %v", err)
	}
	if got := s.caller.countOp(control.OpEnvStatus); got != before+1 {
		t.Fatalf("env.status requests = %d, want %d", got, before+1)
	}
	if got := s.ctl.View().LastAction; got != "Env proxy status refreshed" {
		t.Fatalf("last action = %q", got)
	}

	s.caller.setFail(control.OpEnvStatus, contract.ExternalToolFailed, "tool failed")
	if err := s.ctl.RefreshProxyStatus(ctx); err == nil {
		t.Fatal("expected the env read to fail")
	}
	view := s.ctl.View()
	if view.Engine != EngineReady {
		t.Fatalf("engine = %s after an env read failure", view.Engine)
	}
	if !s.ctl.Snapshot().ProxyEnv.Err {
		t.Fatal("env error was not recorded")
	}
	for _, key := range []string{"envproxy.mode.auto", "envproxy.mode.on", "envproxy.mode.off"} {
		if n, _ := findNode(view.Root, key); n.Enabled {
			t.Fatalf("%s enabled with an unknown env status", key)
		}
	}
	if reason, _ := findNode(view.Root, "envproxy.mode.reason"); !strings.Contains(reason.Label, "could not be read") {
		t.Fatalf("env reason = %q", reason.Label)
	}
	if n, _ := findNode(view.Root, "envproxy.status"); !strings.Contains(n.Label, "read failed") {
		t.Fatalf("env status = %q", n.Label)
	}
}

// TestEnvMenuGatingDuringJobs pins the per-domain rule: env.set is its own job,
// so it waits for an env.set already running and is blocked by an exclusive
// transition, but an unrelated job (such as a backup) leaves the radios usable.
func TestEnvMenuGatingDuringJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("unrelated job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpBackup)
		if _, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		view := s.ctl.View()
		for _, mode := range contract.ProxyEnvModes() {
			if n, _ := findNode(view.Root, "envproxy.mode."+string(mode)); !n.Enabled {
				t.Fatalf("env radio %s disabled during an unrelated job", mode)
			}
		}
		if _, ok := findNode(view.Root, "envproxy.mode.reason"); ok {
			t.Fatal("env reason row shown during an unrelated job")
		}
		if res, err := s.ctl.Trigger(ctx, ActionEnvSet, Target{ProxyEnvMode: contract.ProxyEnvOn}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("env.set during an unrelated job = %+v, %v", res, err)
		}
		waitFor(t, "env.set request", func() bool { return s.caller.countOp(control.OpEnvSet) == 1 })
		release()
		waitFor(t, "jobs end", func() bool { return len(s.ctl.View().Jobs) == 0 })
	})

	t.Run("exclusive job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpTunEnable)
		if _, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		view := s.ctl.View()
		for _, mode := range contract.ProxyEnvModes() {
			if n, _ := findNode(view.Root, "envproxy.mode."+string(mode)); n.Enabled {
				t.Fatalf("env radio %s enabled while an exclusive job runs", mode)
			}
		}
		reason, ok := findNode(view.Root, "envproxy.mode.reason")
		if !ok || !strings.Contains(reason.Label, "another job is running") {
			t.Fatalf("env reason = %+v, want the exclusive-job reason", reason)
		}
		if _, err := s.ctl.Trigger(ctx, ActionEnvSet, Target{ProxyEnvMode: contract.ProxyEnvOn}); !errors.Is(err, ErrBusy) {
			t.Fatalf("env.set during an exclusive job = %v, want ErrBusy", err)
		}
		if got := s.caller.countOp(control.OpEnvSet); got != 0 {
			t.Fatalf("a blocked env.set reached the socket %d times", got)
		}
		release()
		waitFor(t, "job completion", func() bool { return s.ctl.View().Job == nil })
	})

	t.Run("env job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpEnvSet)
		if _, err := s.ctl.Trigger(ctx, ActionEnvSet, Target{ProxyEnvMode: contract.ProxyEnvOn}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		view := s.ctl.View()
		for _, mode := range contract.ProxyEnvModes() {
			if n, _ := findNode(view.Root, "envproxy.mode."+string(mode)); n.Enabled {
				t.Fatalf("env radio %s enabled while env.set runs", mode)
			}
		}
		if _, err := s.ctl.Trigger(ctx, ActionEnvSet, Target{ProxyEnvMode: contract.ProxyEnvOff}); !errors.Is(err, ErrBusy) {
			t.Fatalf("second env.set = %v, want ErrBusy", err)
		}
		release()
		waitFor(t, "env.set completion", func() bool { return s.ctl.View().Job == nil })
	})
}

// TestEnvProxyUnavailableFromOldEngine covers a payload without the env surface:
// the submenu is still rendered, the radios are disabled and the reason names
// the missing status instead of claiming the environment is off.
func TestEnvProxyUnavailableFromOldEngine(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	s.caller.setFail(control.OpEnvStatus, contract.Unsupported, "unsupported")
	if err := s.ctl.RefreshProxyStatus(context.Background()); err == nil {
		t.Fatal("expected the unsupported env read to fail")
	}
	view := s.ctl.View()
	if n, _ := findNode(view.Root, "envproxy.mode.auto"); n.Enabled {
		t.Fatalf("auto radio enabled without an env payload: %+v", n)
	}
	if _, err := s.ctl.Trigger(context.Background(), ActionEnvSet, Target{ProxyEnvMode: contract.ProxyEnvOn}); err == nil {
		t.Fatal("env set succeeded without an env payload")
	}
	if got := s.caller.countOp(control.OpEnvSet); got != 0 {
		t.Fatalf("a blocked env.set reached the socket %d times", got)
	}
}
