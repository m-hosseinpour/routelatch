package trayui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/update"
)

func TestDNSResolverActionsAndSafeReasons(t *testing.T) {
	ctx := context.Background()
	const (
		resolverCanary = "https://dns-canary.example/doh?token=secret"
		serverCanary   = "server-name-canary.example"
	)
	fx := newFixture()
	fx.config.DNSResolver = resolverCanary
	fx.config.DNSResolverServerName = serverCanary
	resolverInput := "  " + resolverCanary + " "
	dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return resolverInput, true, nil }}
	s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })

	// DNSResolver/DNSResolverServerName are deliberately absent from ConfigView.
	cfgText := fmt.Sprintf("%+v", s.ctl.Snapshot().Config)
	for _, canary := range []string{"dns-canary", "server-name-canary", "token=secret"} {
		if strings.Contains(cfgText, canary) {
			t.Fatalf("ConfigView stored DNS resolver data %q: %+v", canary, s.ctl.Snapshot().Config)
		}
	}

	view := s.ctl.View()
	resolver, ok := findNode(view.Root, "dns.resolver.set")
	if !ok || resolver.Label != "Set DNS resolver…" || resolver.Action != ActionDNSResolver || !resolver.Enabled {
		t.Fatalf("set resolver node = %+v, ok=%t", resolver, ok)
	}
	serverName, ok := findNode(view.Root, "dns.resolver.server_name")
	if !ok || serverName.Label != "Set resolver server name…" || serverName.Action != ActionDNSResolverServerName || !serverName.Enabled {
		t.Fatalf("set server name node = %+v, ok=%t", serverName, ok)
	}

	if res, err := s.ctl.Trigger(ctx, ActionDNSResolver, Target{}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("resolver trigger = %+v, %v", res, err)
	}
	waitFor(t, "DNS resolver job", func() bool { return s.ctl.View().Job == nil })
	reqs := requestsWithOp(s.caller, control.OpConfigSet)
	if len(reqs) != 1 || reqs[0].Key != "dns.resolver" || reqs[0].Value != resolverCanary {
		t.Fatalf("dns.resolver requests = %+v", reqs)
	}
	if got := s.ctl.View().LastAction; got != "DNS resolver updated" {
		t.Fatalf("resolver last action = %q", got)
	}
	assertNoLeak(t, s, resolverCanary, "dns-canary", "token=secret")
	if text := fmt.Sprintf("%+v", s.ctl.Snapshot().Config); strings.Contains(text, "dns-canary") {
		t.Fatalf("resolver response entered ConfigView: %+v", s.ctl.Snapshot().Config)
	}

	resolverInput = " " + serverCanary + " "
	if res, err := s.ctl.Trigger(ctx, ActionDNSResolverServerName, Target{}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("server name trigger = %+v, %v", res, err)
	}
	waitFor(t, "DNS server name job", func() bool { return s.ctl.View().Job == nil })
	reqs = requestsWithOp(s.caller, control.OpConfigSet)
	if len(reqs) != 2 || reqs[1].Key != "dns.resolver_server_name" || reqs[1].Value != serverCanary {
		t.Fatalf("server name requests = %+v", reqs)
	}
	if got := s.ctl.View().LastAction; got != "DNS resolver server name updated" {
		t.Fatalf("server name last action = %q", got)
	}
	assertNoLeak(t, s, serverCanary)

	// Resolver actions remain available in stopped mode.
	stopped := newFixture()
	stopped.status["mode"] = string(contract.ModeStopped)
	stopped.status["listeners_open"] = false
	stopped.status["resume_requires_restart"] = false
	stoppedDlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "https://stopped-resolver.example/doh", true, nil }}
	s = newSetup(t, stopped, func(o *Options) { o.Dialog = stoppedDlg })
	for _, key := range []string{"dns.resolver.set", "dns.resolver.server_name"} {
		if n, ok := findNode(s.ctl.View().Root, key); !ok || !n.Enabled {
			t.Fatalf("%s in stopped mode = %+v, ok=%t", key, n, ok)
		}
	}
	if res, err := s.ctl.Trigger(ctx, ActionDNSResolver, Target{}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("stopped resolver trigger = %+v, %v", res, err)
	}
	waitFor(t, "stopped DNS resolver job", func() bool { return s.ctl.View().Job == nil })

	// Missing/invalid resolver and missing helper reasons point at in-tray fixes
	// and never instruct terminal/CLI/sudo.
	for _, resolverState := range []contract.DNSResolverState{contract.DNSResolverMissing, contract.DNSResolverInvalid} {
		s = newSetup(t, newFixture(), nil)
		setDNSFixture(t, s,
			contract.DNSStatus{Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect, State: contract.DNSStateOff, Resolver: resolverState},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled))
		reason, ok := findNode(s.ctl.View().Root, "dns.reason")
		if !ok || reason.Enabled {
			t.Fatalf("resolver reason = %+v, ok=%t", reason, ok)
		}
		if !strings.Contains(reason.Label, "Set DNS resolver") {
			t.Fatalf("resolver reason does not point at the tray action: %q", reason.Label)
		}
		for _, forbidden := range []string{"sudo", "Terminal", "CLI"} {
			if strings.Contains(reason.Label, forbidden) {
				t.Fatalf("resolver reason mentions %q: %q", forbidden, reason.Label)
			}
		}
	}
	s = newSetup(t, newFixture(), nil)
	setDNSFixture(t, s,
		contract.DNSStatus{Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect, State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured},
		dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperMissing))
	reason, _ := findNode(s.ctl.View().Root, "dns.reason")
	if !strings.Contains(reason.Label, "TUN menu") {
		t.Fatalf("helper reason does not point at the TUN menu: %q", reason.Label)
	}
	for _, forbidden := range []string{"sudo", "Terminal", "CLI"} {
		if strings.Contains(reason.Label, forbidden) {
			t.Fatalf("helper reason mentions %q: %q", forbidden, reason.Label)
		}
	}
}

func TestConfigViewAdvancedSettingsRestartAndValidation(t *testing.T) {
	ctx := context.Background()

	newConfigSetup := func(mutate func(*fixture)) (*controllerSetup, *fakeDialog) {
		fx := newFixture()
		fx.config.LogLevel = "warning"
		fx.config.Diagnostics = contract.DiagnosticsConfig{Enabled: true, QueueLimit: 32, MaxConcurrent: 1, RetentionDays: 30}
		fx.config.Probes = contract.ProbeConfig{Targets: []string{"tls://probe-secret.example:443"}, TimeoutMS: 2000, CooldownBase: 5, CooldownMax: 600}
		fx.config.DNSResolver = "https://resolver-view-secret.example/doh"
		fx.config.DNSResolverServerName = "resolver-name-secret.example"
		if mutate != nil {
			mutate(&fx)
		}
		dlg := &fakeDialog{}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		return s, dlg
	}

	t.Run("snapshot decodes advanced non-secret fields", func(t *testing.T) {
		s, _ := newConfigSetup(nil)
		cfg := s.ctl.Snapshot().Config
		if !cfg.Known || cfg.LogLevel != "warning" || !cfg.DiagnosticsEnabled ||
			cfg.DiagnosticsQueueLimit != 32 || cfg.DiagnosticsMaxConcurrent != 1 || cfg.DiagnosticsRetentionDays != 30 ||
			cfg.ProbesTimeoutMS != 2000 || cfg.ProbesCooldownBase != 5 || cfg.ProbesCooldownMax != 600 ||
			len(cfg.ProbesTargets) != 1 || cfg.ProbesTargets[0] != "tls://probe-secret.example:443" {
			t.Fatalf("advanced ConfigView = %+v", cfg)
		}
		if strings.Contains(fmt.Sprintf("%+v", cfg), "resolver-view-secret") || strings.Contains(fmt.Sprintf("%+v", cfg), "resolver-name-secret") {
			t.Fatalf("ConfigView leaked DNS resolver fields: %+v", cfg)
		}
	})

	t.Run("settings menu rows and checked state", func(t *testing.T) {
		s, _ := newConfigSetup(nil)
		view := s.ctl.View()
		advanced, ok := findNode(view.Root, "settings.advanced")
		if !ok || advanced.Kind != NodeSubmenu || advanced.Label != "Advanced configuration" {
			t.Fatalf("advanced configuration submenu = %+v, ok=%t", advanced, ok)
		}
		for key, tc := range map[string]struct {
			label  string
			action Action
			config string
		}{
			"settings.advanced.http_listen":                {"HTTP listener (applies at next engine start)…", ActionConfigSetValue, "http_listen"},
			"settings.advanced.socks_listen":               {"SOCKS listener (applies at next engine start)…", ActionConfigSetValue, "socks_listen"},
			"settings.advanced.diagnostics.queue_limit":    {"Queue limit…", ActionConfigSetValue, "diagnostics.queue_limit"},
			"settings.advanced.diagnostics.max_concurrent": {"Max concurrent…", ActionConfigSetValue, "diagnostics.max_concurrent"},
			"settings.advanced.diagnostics.retention_days": {"Retention days…", ActionConfigSetValue, "diagnostics.retention_days"},
			"settings.advanced.probes.targets":             {"Probe targets…", ActionConfigSetValue, "probes.targets"},
			"settings.advanced.probes.timeout_ms":          {"Probe timeout (ms)…", ActionConfigSetValue, "probes.timeout_ms"},
			"settings.advanced.probes.cooldown_base":       {"Cooldown base (s)…", ActionConfigSetValue, "probes.cooldown_base"},
			"settings.advanced.probes.cooldown_max":        {"Cooldown max (s)…", ActionConfigSetValue, "probes.cooldown_max"},
		} {
			n, ok := findNode(view.Root, key)
			if !ok || !n.Enabled || n.Label != tc.label || n.Action != tc.action || n.Target.ConfigKey != tc.config || n.Target.ConfigValue != "" {
				t.Fatalf("%s = %+v, ok=%t", key, n, ok)
			}
		}
		logMenu, ok := findNode(view.Root, "settings.advanced.log_level")
		if !ok || logMenu.Label != "Log level" || logMenu.Kind != NodeSubmenu {
			t.Fatalf("log level submenu = %+v, ok=%t", logMenu, ok)
		}
		for _, lvl := range []struct{ value, label string }{
			{"debug", "Debug"}, {"info", "Info"}, {"warning", "Warning"}, {"error", "Error"}, {"none", "None"},
		} {
			n, ok := findNode(view.Root, "settings.advanced.log_level."+lvl.value)
			if !ok || n.Label != lvl.label || n.Action != ActionConfigSet || n.Target.ConfigKey != "log_level" ||
				n.Target.ConfigValue != lvl.value || n.Check != CheckRadio || n.Checked != (lvl.value == "warning") {
				t.Fatalf("log level %s = %+v, ok=%t", lvl.value, n, ok)
			}
		}
		diag, ok := findNode(view.Root, "settings.advanced.diagnostics.enabled")
		if !ok || diag.Label != "Diagnostics enabled" || diag.Action != ActionConfigSet ||
			diag.Target.ConfigKey != "diagnostics.enabled" || diag.Target.ConfigValue != "false" ||
			diag.Check != CheckCheckbox || !diag.Checked || !diag.Enabled {
			t.Fatalf("diagnostics enabled checkbox = %+v, ok=%t", diag, ok)
		}
		for _, key := range []string{"settings.advanced.diagnostics.state", "settings.advanced.probes.state"} {
			n, ok := findNode(view.Root, key)
			if !ok || n.Enabled || n.Action != ActionNone || n.Label == "" {
				t.Fatalf("%s = %+v, ok=%t, want a disabled state row", key, n, ok)
			}
		}
		if n, _ := findNode(view.Root, "settings.advanced.probes.state"); strings.Contains(n.Label, "probe-secret") {
			t.Fatalf("probe state row leaked target: %q", n.Label)
		}
		if _, ok := findNode(view.Root, "settings.restart.apply"); ok {
			t.Fatal("restart pending row shown before any restart-only change")
		}
		if _, ok := findNode(view.Root, "updates.restart"); ok {
			t.Fatal("updates restart row shown before any restart-only change")
		}
	})

	t.Run("fixed toggles and enums validate and restart conditionally", func(t *testing.T) {
		s, _ := newConfigSetup(nil)
		// diagnostics.enabled is a fixed true/false toggle and does not require a
		// restart.
		diag, _ := findNode(s.ctl.View().Root, "settings.advanced.diagnostics.enabled")
		if res, err := s.ctl.Trigger(ctx, diag.Action, diag.Target); err != nil || res.Status != ResultCompleted {
			t.Fatalf("diagnostics toggle = %+v, %v", res, err)
		}
		reqs := requestsWithOp(s.caller, control.OpConfigSet)
		if len(reqs) != 1 || reqs[0].Key != "diagnostics.enabled" || reqs[0].Value != "false" {
			t.Fatalf("diagnostics toggle requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Diagnostics: false" {
			t.Fatalf("diagnostics toggle last action = %q", got)
		}
		if s.ctl.Snapshot().Config.DiagnosticsEnabled {
			t.Fatal("diagnostics enabled state did not update")
		}
		if _, ok := findNode(s.ctl.View().Root, "settings.restart.apply"); ok {
			t.Fatal("diagnostics toggle marked a restart pending")
		}

		// log_level is an enum radio and requires the next engine start.
		radio, ok := findNode(s.ctl.View().Root, "settings.advanced.log_level.debug")
		if !ok {
			t.Fatal("debug log level radio missing")
		}
		if res, err := s.ctl.Trigger(ctx, radio.Action, radio.Target); err != nil || res.Status != ResultCompleted {
			t.Fatalf("log level set = %+v, %v", res, err)
		}
		reqs = requestsWithOp(s.caller, control.OpConfigSet)
		if len(reqs) != 2 || reqs[1].Key != "log_level" || reqs[1].Value != "debug" {
			t.Fatalf("log level requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; !strings.Contains(got, "Log level: debug") || !strings.Contains(got, "restart") {
			t.Fatalf("log level last action = %q", got)
		}
		if s.ctl.Snapshot().Config.LogLevel != "debug" {
			t.Fatalf("log level config = %q", s.ctl.Snapshot().Config.LogLevel)
		}
		if n, ok := findNode(s.ctl.View().Root, "settings.advanced.log_level.debug"); !ok || !n.Checked {
			t.Fatalf("debug log level radio after set = %+v, ok=%t", n, ok)
		}
		for _, key := range []string{"settings.restart.notice", "settings.restart.apply", "updates.restart"} {
			if n, ok := findNode(s.ctl.View().Root, key); !ok || !n.Enabled && key != "settings.restart.notice" {
				t.Fatalf("restart row %q after log level set = %+v, ok=%t", key, n, ok)
			}
		}
		// A ready event clears restartPending and hides both restart rows.
		s.ctl.HandleEvent(LifecycleEvent{Kind: LifecycleReady})
		if _, ok := findNode(s.ctl.View().Root, "settings.restart.apply"); ok {
			t.Fatal("settings restart row survived the ready event")
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("updates restart row survived the ready event")
		}
		if err := s.ctl.RefreshStatus(ctx); err != nil {
			t.Fatal(err)
		}

		// Fixed validation rejects wrong values and keys before the socket.
		bad := []Target{
			{ConfigKey: "diagnostics.enabled", ConfigValue: "on"},
			{ConfigKey: "log_level", ConfigValue: "trace"},
			{ConfigKey: "engine.external", ConfigValue: "on"},
		}
		before := len(s.caller.requests())
		for _, target := range bad {
			if _, err := s.ctl.Trigger(ctx, ActionConfigSet, target); !errors.Is(err, ErrBlocked) {
				t.Fatalf("bad config set %+v = %v, want ErrBlocked", target, err)
			}
		}
		for _, key := range []string{"log_level", "diagnostics.enabled", "updates.check", "unknown.key"} {
			if _, err := s.ctl.Trigger(ctx, ActionConfigSetValue, Target{ConfigKey: key}); !errors.Is(err, ErrBlocked) {
				t.Fatalf("config set value with %q = %v, want ErrBlocked", key, err)
			}
		}
		if len(s.caller.requests()) != before {
			t.Fatal("an invalid config set reached the socket")
		}
	})

	t.Run("config set value keys, restart pending and read-only snapshot values", func(t *testing.T) {
		cases := []struct {
			key          string
			value        string
			wantsRestart bool
			check        func(t *testing.T, cfg ConfigView)
		}{
			{"http_listen", "127.0.0.1:19090", true, func(t *testing.T, cfg ConfigView) {
				if cfg.HTTPListen != "127.0.0.1:19090" {
					t.Fatalf("http_listen = %q", cfg.HTTPListen)
				}
			}},
			{"socks_listen", "127.0.0.1:19091", true, func(t *testing.T, cfg ConfigView) {
				if cfg.SOCKSListen != "127.0.0.1:19091" {
					t.Fatalf("socks_listen = %q", cfg.SOCKSListen)
				}
			}},
			{"diagnostics.queue_limit", "8", false, func(t *testing.T, cfg ConfigView) {
				if cfg.DiagnosticsQueueLimit != 8 {
					t.Fatalf("queue_limit = %d", cfg.DiagnosticsQueueLimit)
				}
			}},
			{"diagnostics.max_concurrent", "3", false, func(t *testing.T, cfg ConfigView) {
				if cfg.DiagnosticsMaxConcurrent != 3 {
					t.Fatalf("max_concurrent = %d", cfg.DiagnosticsMaxConcurrent)
				}
			}},
			{"diagnostics.retention_days", "14", false, func(t *testing.T, cfg ConfigView) {
				if cfg.DiagnosticsRetentionDays != 14 {
					t.Fatalf("retention_days = %d", cfg.DiagnosticsRetentionDays)
				}
			}},
			{"probes.targets", "tls://new-probe.example:443,tcp://second.example:80", true, func(t *testing.T, cfg ConfigView) {
				if len(cfg.ProbesTargets) != 2 || cfg.ProbesTargets[0] != "tls://new-probe.example:443" {
					t.Fatalf("probes targets = %v", cfg.ProbesTargets)
				}
			}},
			{"probes.timeout_ms", "1500", true, func(t *testing.T, cfg ConfigView) {
				if cfg.ProbesTimeoutMS != 1500 {
					t.Fatalf("timeout_ms = %d", cfg.ProbesTimeoutMS)
				}
			}},
			{"probes.cooldown_base", "10", true, func(t *testing.T, cfg ConfigView) {
				if cfg.ProbesCooldownBase != 10 {
					t.Fatalf("cooldown_base = %d", cfg.ProbesCooldownBase)
				}
			}},
			{"probes.cooldown_max", "60", true, func(t *testing.T, cfg ConfigView) {
				if cfg.ProbesCooldownMax != 60 {
					t.Fatalf("cooldown_max = %d", cfg.ProbesCooldownMax)
				}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.key, func(t *testing.T) {
				fx := newFixture()
				if tc.key == "probes.targets" {
					fx.config.Probes.Targets = []string{"tls://probe-secret.example:443"}
				}
				dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return tc.value, true, nil }}
				s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
				res, err := s.ctl.Trigger(ctx, ActionConfigSetValue, Target{ConfigKey: tc.key})
				if err != nil || res.Status != ResultCompleted {
					t.Fatalf("config set value = %+v, %v", res, err)
				}
				reqs := requestsWithOp(s.caller, control.OpConfigSet)
				if len(reqs) != 1 || reqs[0].Key != tc.key || reqs[0].Value != tc.value {
					t.Fatalf("config set requests = %+v", reqs)
				}
				wantLast := "Setting updated: " + tc.key
				if got := s.ctl.View().LastAction; got != wantLast {
					t.Fatalf("config set last action = %q, want %q", got, wantLast)
				}
				if tc.key == "probes.targets" {
					assertOutcomesNoLeak(t, s, "new-probe.example", "second.example")
				}
				cfg := s.ctl.Snapshot().Config
				if !cfg.Known {
					t.Fatal("config view became unknown")
				}
				tc.check(t, cfg)
				_, restartSetting := findNode(s.ctl.View().Root, "settings.restart.apply")
				_, restartUpdate := findNode(s.ctl.View().Root, "updates.restart")
				if restartSetting != tc.wantsRestart || restartUpdate != tc.wantsRestart {
					t.Fatalf("restart rows setting=%t updates=%t, want %t", restartSetting, restartUpdate, tc.wantsRestart)
				}
			})
		}
	})
}

func TestEnvSocksCheckboxAndSystemHelperLifecycle(t *testing.T) {
	ctx := context.Background()

	t.Run("env socks toggles state and request", func(t *testing.T) {
		fx := newFixture()
		fx.proxyEnv = envProxyFixture()
		fx.proxyEnv.SOCKS = true
		s := newSetup(t, fx, nil)
		if !s.ctl.Snapshot().ProxyEnv.SOCKS {
			t.Fatal("EnvProxyView did not decode SOCKS")
		}
		node, ok := findNode(s.ctl.View().Root, "envproxy.socks")
		if !ok || node.Label != "SOCKS ALL_PROXY (socks5h)" || node.Action != ActionEnvSocks ||
			node.Check != CheckCheckbox || !node.Checked || !node.Enabled || node.Target.SOCKS {
			t.Fatalf("socks checkbox = %+v, ok=%t", node, ok)
		}
		if res, err := s.ctl.Trigger(ctx, node.Action, node.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("socks off trigger = %+v, %v", res, err)
		}
		waitFor(t, "socks off job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpEnvSocks)
		if len(reqs) != 1 || reqs[0].SOCKS != "off" {
			t.Fatalf("env.socks requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "SOCKS ALL_PROXY: off" {
			t.Fatalf("socks off last action = %q", got)
		}
		if s.ctl.Snapshot().ProxyEnv.SOCKS {
			t.Fatal("SOCKS state did not follow the response")
		}
		node, _ = findNode(s.ctl.View().Root, "envproxy.socks")
		if node.Checked || !node.Target.SOCKS || !node.Enabled {
			t.Fatalf("socks checkbox after off = %+v", node)
		}
		if res, err := s.ctl.Trigger(ctx, node.Action, node.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("socks on trigger = %+v, %v", res, err)
		}
		waitFor(t, "socks on job", func() bool { return s.ctl.View().Job == nil })
		reqs = requestsWithOp(s.caller, control.OpEnvSocks)
		if len(reqs) != 2 || reqs[1].SOCKS != "on" {
			t.Fatalf("env.socks on request = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "SOCKS ALL_PROXY: on" {
			t.Fatalf("socks on last action = %q", got)
		}

		// Stopped mode keeps the preference editable.
		stopped := newFixture()
		stopped.status["mode"] = string(contract.ModeStopped)
		stopped.status["listeners_open"] = false
		stopped.status["resume_requires_restart"] = false
		stopped.proxyEnv = envProxyFixture()
		s = newSetup(t, stopped, nil)
		if n, ok := findNode(s.ctl.View().Root, "envproxy.socks"); !ok || !n.Enabled {
			t.Fatalf("stopped socks checkbox = %+v, ok=%t", n, ok)
		}

		// Unknown env status disables it with the shared reason row.
		s = newSetup(t, newFixture(), nil)
		s.caller.setFail(control.OpEnvStatus, contract.ExternalToolFailed, "tool failed")
		if err := s.ctl.RefreshProxyStatus(ctx); err == nil {
			t.Fatal("expected env status failure")
		}
		if n, _ := findNode(s.ctl.View().Root, "envproxy.socks"); n.Enabled {
			t.Fatalf("socks checkbox enabled with unknown env status: %+v", n)
		}
	})

	t.Run("system helper install/remove uses admin and refreshes env status", func(t *testing.T) {
		fx := newFixture()
		fx.proxyEnv = envProxyFixture()
		fx.proxyEnv.System = control.EnvSystemData{Installed: false}
		admin := &fakeAdmin{}
		term := &fakeTerminal{}
		var s *controllerSetup
		admin.onEnvSetup = func(_ context.Context, proxy string) error {
			s.caller.mu.Lock()
			s.caller.fx.proxyEnv.System.Installed = true
			s.caller.mu.Unlock()
			return nil
		}
		admin.onEnvUninstall = func(context.Context) error {
			s.caller.mu.Lock()
			s.caller.fx.proxyEnv.System.Installed = false
			s.caller.mu.Unlock()
			return nil
		}
		s = newSetup(t, fx, func(o *Options) { o.Admin = admin; o.Terminal = term })
		install, ok := findNode(s.ctl.View().Root, "envproxy.system.action")
		if !ok || !install.Enabled || install.Action != ActionEnvSystemSetup ||
			install.Label != "Install/repair package-manager proxy helper…" || install.Target.Input != "" {
			t.Fatalf("system helper install node = %+v, ok=%t", install, ok)
		}
		for _, key := range []string{"envproxy.system", "envproxy.system.action"} {
			n, _ := findNode(s.ctl.View().Root, key)
			for _, forbidden := range []string{"sudo", "Terminal", "CLI"} {
				if strings.Contains(n.Label, forbidden) {
					t.Fatalf("%s label mentions %q: %q", key, forbidden, n.Label)
				}
			}
		}
		envStatusBefore := s.caller.countOp(control.OpEnvStatus)
		desktopBefore := s.caller.countOp(control.OpDesktopStatus)
		if res, err := s.ctl.Trigger(ctx, install.Action, install.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("system install trigger = %+v, %v", res, err)
		}
		waitFor(t, "system helper install job", func() bool { return s.ctl.View().Job == nil })
		tunSetups, tunUninstalls, envSetups, envUninstalls := admin.snapshot()
		if len(tunSetups) != 0 || tunUninstalls != 0 || envUninstalls != 0 ||
			len(envSetups) != 1 || envSetups[0] != "http://127.0.0.1:18080" {
			t.Fatalf("admin calls = %v/%d/%v/%d", tunSetups, tunUninstalls, envSetups, envUninstalls)
		}
		if got := s.ctl.View().LastAction; got != "Package-manager proxy helper installed" {
			t.Fatalf("system install last action = %q", got)
		}
		assertOutcomesNoLeak(t, s, "127.0.0.1:18080")
		if term.count() != 0 {
			t.Fatalf("admin helper opened terminal %d times", term.count())
		}
		waitFor(t, "env status refresh after helper install", func() bool {
			return s.caller.countOp(control.OpEnvStatus) > envStatusBefore &&
				s.caller.countOp(control.OpDesktopStatus) > desktopBefore
		})
		remove, ok := findNode(s.ctl.View().Root, "envproxy.system.remove")
		if !ok || remove.Label != "Remove package-manager proxy helper…" || !remove.Enabled {
			t.Fatalf("system helper remove node = %+v, ok=%t", remove, ok)
		}
		if res, err := s.ctl.Trigger(ctx, remove.Action, remove.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("system remove trigger = %+v, %v", res, err)
		}
		waitFor(t, "system helper remove job", func() bool { return s.ctl.View().Job == nil })
		_, _, _, envUninstalls = admin.snapshot()
		if envUninstalls != 1 {
			t.Fatalf("env uninstalls = %d, want 1", envUninstalls)
		}
		if got := s.ctl.View().LastAction; got != "Package-manager proxy helper removed" {
			t.Fatalf("system remove last action = %q", got)
		}
	})

	t.Run("system helper gates engine states and loading", func(t *testing.T) {
		// Stopped remains allowed.
		stopped := newFixture()
		stopped.status["mode"] = string(contract.ModeStopped)
		stopped.status["listeners_open"] = false
		stopped.status["resume_requires_restart"] = false
		stopped.proxyEnv = envProxyFixture()
		admin := &fakeAdmin{}
		s := newSetup(t, stopped, func(o *Options) { o.Admin = admin })
		if n, ok := findNode(s.ctl.View().Root, "envproxy.system.action"); !ok || !n.Enabled {
			t.Fatalf("stopped system action = %+v, ok=%t", n, ok)
		}
		if res, err := s.ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("stopped system setup = %+v, %v", res, err)
		}
		waitFor(t, "stopped system setup job", func() bool { return s.ctl.View().Job == nil })
		_, _, envSetups, _ := admin.snapshot()
		if len(envSetups) != 1 {
			t.Fatalf("stopped admin calls = %v", envSetups)
		}

		// Loading without a configuration must not silently fix a default
		// listener: the helper install is blocked until config is known.
		admin = &fakeAdmin{}
		dlg := &fakeDialog{}
		ctl, err := New(Options{Caller: newFixtureCaller(newFixture()), Admin: admin, Dialog: dlg, Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("loading system setup = %v, want ErrUnavailable", err)
		}
		if _, err := ctl.Trigger(ctx, ActionEnvSystemUninstall, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("loading system uninstall = %v, want ErrUnavailable while status loads", err)
		}
		_, _, envSetups, envUninstalls := admin.snapshot()
		if len(envSetups) != 0 || envUninstalls != 0 {
			t.Fatalf("loading admin operands = setups %v, uninstalls %d", envSetups, envUninstalls)
		}

		// A ready engine with an unreadable config also blocks installer jobs
		// rather than passing defaults for an unknown listener.
		unknownCfg := newFixture()
		admin = &fakeAdmin{}
		caller := newFixtureCaller(unknownCfg)
		caller.setFail(control.OpConfigGet, contract.Internal, "config read failed")
		ctl, err = New(Options{Caller: caller, Admin: admin, Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		_ = ctl.RefreshAll(ctx)
		if n, ok := findNode(ctl.View().Root, "envproxy.system.action"); !ok || n.Enabled {
			t.Fatalf("system action with unknown config = %+v, ok=%t", n, ok)
		}
		reason, ok := findNode(ctl.View().Root, "envproxy.system.reason")
		if !ok || reason.Enabled || !strings.Contains(reason.Label, "configuration is unavailable") {
			t.Fatalf("system reason with unknown config = %+v, ok=%t", reason, ok)
		}
		if _, err := ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("system setup with unknown config = %v, want ErrBlocked", err)
		}
		if _, _, setups, _ := admin.snapshot(); len(setups) != 0 {
			t.Fatalf("unknown-config setup reached admin: %v", setups)
		}

		// Unavailable and starting block it.
		fx := newFixture()
		fx.proxyEnv = envProxyFixture()
		s = newSetup(t, fx, func(o *Options) { o.Admin = &fakeAdmin{} })
		s.caller.setTransport(true)
		_ = s.ctl.RefreshStatus(ctx)
		if n, ok := findNode(s.ctl.View().Root, "envproxy.system.action"); !ok || n.Enabled {
			t.Fatalf("system action while unavailable = %+v, ok=%t", n, ok)
		}
		if reason, ok := findNode(s.ctl.View().Root, "envproxy.system.reason"); !ok || reason.Enabled || !strings.Contains(reason.Label, "unavailable") {
			t.Fatalf("system reason while unavailable = %+v, ok=%t", reason, ok)
		}
		if _, err := s.ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("system setup while unavailable = %v, want ErrUnavailable", err)
		}
		s = newSetup(t, fx, func(o *Options) { o.Admin = &fakeAdmin{} })
		s.caller.setStatusField("ready", false)
		if err := s.ctl.RefreshStatus(ctx); err != nil {
			t.Fatal(err)
		}
		if n, _ := findNode(s.ctl.View().Root, "envproxy.system.action"); n.Enabled {
			t.Fatalf("system action while starting = %+v", n)
		}
		if _, err := s.ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("system setup while starting = %v, want ErrUnavailable", err)
		}

		// Unknown env status hides the helper action entirely.
		s = newSetup(t, newFixture(), func(o *Options) { o.Admin = &fakeAdmin{} })
		s.caller.setFail(control.OpEnvStatus, contract.ExternalToolFailed, "tool failed")
		_ = s.ctl.RefreshProxyStatus(ctx)
		if n, ok := findNode(s.ctl.View().Root, "envproxy.system.action"); ok {
			t.Fatalf("system action shown with unknown env status: %+v", n)
		}
	})
}

func TestTunHelperAdminGatesCorrectiveActionsAndErrorMapping(t *testing.T) {
	ctx := context.Background()

	t.Run("install/remove call admin with configured address", func(t *testing.T) {
		fx := newFixture()
		fx.tun = contract.TunStatus{
			Desired: false, State: contract.TunOff, Helper: contract.TunHelperMissing,
			DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked,
		}
		admin := &fakeAdmin{}
		term := &fakeTerminal{}
		s := newSetup(t, fx, func(o *Options) { o.Admin = admin; o.Terminal = term })
		view := s.ctl.View()
		helper, _ := findNode(view.Root, "coverage.helper")
		if helper.Label != "Helper: missing" {
			t.Fatalf("helper label = %q", helper.Label)
		}
		for _, forbidden := range []string{"sudo", "Terminal", "CLI"} {
			if strings.Contains(helper.Label, forbidden) {
				t.Fatalf("helper label mentions %q: %q", forbidden, helper.Label)
			}
		}
		toggle, _ := findNode(view.Root, "coverage.toggle")
		if toggle.Enabled {
			t.Fatalf("TUN toggle enabled with a missing helper: %+v", toggle)
		}
		reason, _ := findNode(view.Root, "coverage.reason")
		if !strings.Contains(reason.Label, "install it from the TUN menu") {
			t.Fatalf("missing helper reason = %q", reason.Label)
		}
		for _, forbidden := range []string{"sudo", "Terminal", "CLI"} {
			if strings.Contains(reason.Label, forbidden) {
				t.Fatalf("helper reason mentions %q: %q", forbidden, reason.Label)
			}
		}
		install, ok := findNode(view.Root, "coverage.helper.install")
		if !ok || !install.Enabled || install.Action != ActionTunSetup || install.Label != "Install/repair TUN helper…" {
			t.Fatalf("helper install node = %+v, ok=%t", install, ok)
		}
		remove, ok := findNode(view.Root, "coverage.helper.remove")
		if !ok || !remove.Enabled || remove.Action != ActionTunUninstall || remove.Label != "Remove TUN helper…" {
			t.Fatalf("helper remove node = %+v, ok=%t", remove, ok)
		}
		if _, ok := findNode(view.Root, "coverage.helper.reason"); ok {
			t.Fatal("helper reason row shown while actions are enabled")
		}

		if res, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("TUN setup trigger = %+v, %v", res, err)
		}
		waitFor(t, "TUN setup job", func() bool { return s.ctl.View().Job == nil })
		tunSetups, tunUninstalls, _, _ := admin.snapshot()
		if len(tunSetups) != 1 || tunSetups[0] != "127.0.0.1:18081" || tunUninstalls != 0 {
			t.Fatalf("TUN setup admin calls = %v/%d", tunSetups, tunUninstalls)
		}
		if got := s.ctl.View().LastAction; got != "TUN helper installed" {
			t.Fatalf("TUN setup last action = %q", got)
		}
		assertOutcomesNoLeak(t, s, "127.0.0.1:18081")
		if term.count() != 0 {
			t.Fatalf("TUN helper install opened terminal %d times", term.count())
		}

		if res, err := s.ctl.Trigger(ctx, ActionTunUninstall, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("TUN uninstall trigger = %+v, %v", res, err)
		}
		waitFor(t, "TUN uninstall job", func() bool { return s.ctl.View().Job == nil })
		_, tunUninstalls, _, _ = admin.snapshot()
		if tunUninstalls != 1 {
			t.Fatalf("TUN uninstall calls = %d, want 1", tunUninstalls)
		}
		if got := s.ctl.View().LastAction; got != "TUN helper removed" {
			t.Fatalf("TUN uninstall last action = %q", got)
		}
	})

	t.Run("TUN state gates and MAC corrective action", func(t *testing.T) {
		// TUN on: helper actions blocked with a fixed reason; privacy offers the
		// explicit Turn off TUN action without changing anything automatically.
		fx := newFixture()
		fx.tun = contract.TunStatus{
			Desired: true, State: contract.TunOn, Helper: contract.TunHelperInstalled,
			DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked,
		}
		admin := &fakeAdmin{}
		s := newSetup(t, fx, func(o *Options) { o.Admin = admin })
		view := s.ctl.View()
		for _, key := range []string{"coverage.helper.install", "coverage.helper.remove"} {
			n, ok := findNode(view.Root, key)
			if !ok || n.Enabled {
				t.Fatalf("%s while TUN on = %+v, ok=%t", key, n, ok)
			}
		}
		reason, ok := findNode(view.Root, "coverage.helper.reason")
		if !ok || reason.Enabled || !strings.Contains(reason.Label, "TUN must be off") {
			t.Fatalf("helper reason while TUN on = %+v, ok=%t", reason, ok)
		}
		for _, key := range []string{"privacy.mac.stable", "privacy.mac.random", "privacy.mac.revert"} {
			n, _ := findNode(view.Root, key)
			if n.Enabled {
				t.Fatalf("%s enabled while TUN on: %+v", key, n)
			}
		}
		macReason, _ := findNode(view.Root, "privacy.mac.reason")
		if !strings.Contains(macReason.Label, "TUN must be off") {
			t.Fatalf("MAC reason = %q", macReason.Label)
		}
		corrective, ok := findNode(view.Root, "privacy.mac.tun-off")
		if !ok || !corrective.Enabled || corrective.Action != ActionTunDisable || corrective.Label != "Turn off TUN to change MAC" {
			t.Fatalf("MAC TUN-off corrective = %+v, ok=%t", corrective, ok)
		}
		if s.caller.countOp(control.OpTunDisable) != 0 {
			t.Fatal("viewing the corrective action turned TUN off automatically")
		}
		if _, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("TUN setup while TUN on = %v, want ErrBlocked", err)
		}
		if _, err := s.ctl.Trigger(ctx, ActionMACApply, Target{MACMode: macModeStable}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("MAC apply while TUN on = %v, want ErrBlocked", err)
		}
		if res, err := s.ctl.Trigger(ctx, corrective.Action, corrective.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("corrective TUN off trigger = %+v, %v", res, err)
		}
		waitFor(t, "corrective TUN off job", func() bool { return s.ctl.View().Job == nil })
		if s.caller.countOp(control.OpTunDisable) != 1 {
			t.Fatalf("corrective TUN disable requests = %d, want 1", s.caller.countOp(control.OpTunDisable))
		}
		tunSetups, _, _, _ := admin.snapshot()
		if len(tunSetups) != 0 {
			t.Fatal("blocked TUN setup reached admin")
		}

		// Transitional and unknown TUN states block the helper actions.
		for _, state := range []contract.TunState{contract.TunStarting, contract.TunStopping} {
			fx := newFixture()
			fx.tun = contract.TunStatus{Desired: true, State: state, Helper: contract.TunHelperInstalled, DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked}
			s := newSetup(t, fx, nil)
			reason, ok := findNode(s.ctl.View().Root, "coverage.helper.reason")
			if !ok || !strings.Contains(reason.Label, string(state)) {
				t.Fatalf("%s helper reason = %+v, ok=%t", state, reason, ok)
			}
		}
		fx = newFixture()
		fx.noTun = true
		s = newSetup(t, fx, nil)
		reason, ok = findNode(s.ctl.View().Root, "coverage.helper.reason")
		if !ok || !strings.Contains(reason.Label, "TUN status is unavailable") {
			t.Fatalf("unknown TUN helper reason = %+v, ok=%t", reason, ok)
		}
		fx = newFixture()
		fx.tun = contract.TunStatus{Desired: false, State: contract.TunStateError, Helper: contract.TunHelperInstalled, DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked}
		s = newSetup(t, fx, nil)
		if n, ok := findNode(s.ctl.View().Root, "coverage.helper.install"); !ok || !n.Enabled {
			t.Fatalf("helper install in TUN error state = %+v, ok=%t", n, ok)
		}
		fx = newFixture()
		fx.tun = contract.TunStatus{Desired: false, State: contract.TunUnavailable, Helper: contract.TunHelperInstalled, DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked}
		s = newSetup(t, fx, nil)
		if n, ok := findNode(s.ctl.View().Root, "coverage.helper.install"); !ok || !n.Enabled {
			t.Fatalf("helper install in TUN unavailable state = %+v, ok=%t", n, ok)
		}
	})

	t.Run("admin jobs gate engine states and stopped allows TUN helper", func(t *testing.T) {
		// Stopped with TUN off allows helper install.
		fx := newFixture()
		fx.status["mode"] = string(contract.ModeStopped)
		fx.status["listeners_open"] = false
		fx.status["resume_requires_restart"] = false
		admin := &fakeAdmin{}
		s := newSetup(t, fx, func(o *Options) { o.Admin = admin })
		if n, ok := findNode(s.ctl.View().Root, "coverage.helper.install"); !ok || !n.Enabled {
			t.Fatalf("stopped TUN helper install = %+v, ok=%t", n, ok)
		}
		if res, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("stopped TUN setup = %+v, %v", res, err)
		}
		waitFor(t, "stopped TUN setup job", func() bool { return s.ctl.View().Job == nil })
		tunSetups, _, _, _ := admin.snapshot()
		if len(tunSetups) != 1 {
			t.Fatalf("stopped TUN admin calls = %v", tunSetups)
		}

		// Engine loading/unavailable block TUN helper actions.
		admin = &fakeAdmin{}
		ctl, err := New(Options{Caller: newFixtureCaller(newFixture()), Admin: admin, Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ctl.Trigger(ctx, ActionTunSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("loading TUN setup = %v, want ErrUnavailable", err)
		}
		fx = newFixture()
		fx.tun = contract.TunStatus{Desired: false, State: contract.TunOff, Helper: contract.TunHelperInstalled, DNS: contract.TunDNSDirect, UDP: contract.TunUDPBlocked}
		s = newSetup(t, fx, func(o *Options) { o.Admin = admin })
		s.caller.setTransport(true)
		_ = s.ctl.RefreshStatus(ctx)
		if n, ok := findNode(s.ctl.View().Root, "coverage.helper.install"); !ok || n.Enabled {
			t.Fatalf("unavailable TUN helper install = %+v, ok=%t", n, ok)
		}
		if _, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("unavailable TUN setup = %v, want ErrUnavailable", err)
		}
	})

	t.Run("admin errors map to fixed safe outcomes", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			want string
		}{
			{"failed raw error", errors.New("admin-secret https://203.0.113.9/x"), "Failed: admin failed"},
			{"canceled", ErrAdminCanceled, "Failed: admin canceled"},
			{"unavailable", ErrAdminUnavailable, "Failed: admin unavailable"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fx := newFixture()
				admin := &fakeAdmin{onTunSetup: func(context.Context, string) error { return tc.err }}
				s := newSetup(t, fx, func(o *Options) { o.Admin = admin })
				if res, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); err != nil || res.Status != ResultJobStarted {
					t.Fatalf("TUN setup trigger = %+v, %v", res, err)
				}
				waitFor(t, "failing admin job", func() bool { return s.ctl.View().Job == nil })
				if got := s.ctl.View().LastAction; got != tc.want {
					t.Fatalf("admin failure last action = %q, want %q", got, tc.want)
				}
				assertNoLeak(t, s, "admin-secret", "203.0.113.9", "https://")
				if notes := resultNotes(s.notifier.all()); len(notes) == 0 || notes[len(notes)-1].Body != tc.want {
					t.Fatalf("admin failure notifications = %+v", notes)
				}
			})
		}
		// Missing Administrator boundary reports the same safe unavailable error.
		s := newSetup(t, newFixture(), nil)
		if _, err := s.ctl.Trigger(ctx, ActionTunSetup, Target{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "missing admin job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "Failed: admin unavailable" {
			t.Fatalf("missing admin last action = %q", got)
		}
	})
}

func TestHelperInstallersRequireKnownConfig(t *testing.T) {
	ctx := context.Background()
	unknownConfig := func(admin *fakeAdmin) (*Controller, *fixtureCaller) {
		caller := newFixtureCaller(newFixture())
		caller.setFail(control.OpConfigGet, contract.Internal, "config read failed")
		ctl, err := New(Options{Caller: caller, Admin: admin, Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		_ = ctl.RefreshAll(ctx)
		return ctl, caller
	}

	t.Run("TUN helper", func(t *testing.T) {
		admin := &fakeAdmin{}
		ctl, _ := unknownConfig(admin)
		view := ctl.View()
		install, ok := findNode(view.Root, "coverage.helper.install")
		if !ok || install.Enabled {
			t.Fatalf("TUN helper install with unknown config = %+v, ok=%t", install, ok)
		}
		reason, ok := findNode(view.Root, "coverage.helper.reason")
		if !ok || reason.Enabled || !strings.Contains(reason.Label, "configuration is unavailable") {
			t.Fatalf("TUN helper reason with unknown config = %+v, ok=%t", reason, ok)
		}
		remove, ok := findNode(view.Root, "coverage.helper.remove")
		if !ok || !remove.Enabled {
			t.Fatalf("TUN helper remove with unknown config = %+v, ok=%t", remove, ok)
		}
		if _, err := ctl.Trigger(ctx, ActionTunSetup, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("TUN setup with unknown config = %v, want ErrBlocked", err)
		}
		if _, err := ctl.Trigger(ctx, ActionTunUninstall, Target{}); err != nil {
			t.Fatalf("TUN uninstall with unknown config = %v", err)
		}
		waitFor(t, "unknown-config TUN uninstall", func() bool { return ctl.View().Job == nil })
		tunSetups, tunUninstalls, _, _ := admin.snapshot()
		if len(tunSetups) != 0 || tunUninstalls != 1 {
			t.Fatalf("unknown-config TUN admin calls = %v/%d", tunSetups, tunUninstalls)
		}
	})

	t.Run("env helper", func(t *testing.T) {
		admin := &fakeAdmin{}
		ctl, _ := unknownConfig(admin)
		view := ctl.View()
		install, ok := findNode(view.Root, "envproxy.system.action")
		if !ok || install.Enabled {
			t.Fatalf("env helper install with unknown config = %+v, ok=%t", install, ok)
		}
		reason, ok := findNode(view.Root, "envproxy.system.reason")
		if !ok || reason.Enabled || !strings.Contains(reason.Label, "configuration is unavailable") {
			t.Fatalf("env helper reason with unknown config = %+v, ok=%t", reason, ok)
		}
		remove, ok := findNode(view.Root, "envproxy.system.remove")
		if !ok || !remove.Enabled {
			t.Fatalf("env helper remove with unknown config = %+v, ok=%t", remove, ok)
		}
		if _, err := ctl.Trigger(ctx, ActionEnvSystemSetup, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("env setup with unknown config = %v, want ErrBlocked", err)
		}
		if _, err := ctl.Trigger(ctx, ActionEnvSystemUninstall, Target{}); err != nil {
			t.Fatalf("env uninstall with unknown config = %v", err)
		}
		waitFor(t, "unknown-config env uninstall", func() bool { return ctl.View().Job == nil })
		_, _, envSetups, envUninstalls := admin.snapshot()
		if len(envSetups) != 0 || envUninstalls != 1 {
			t.Fatalf("unknown-config env admin calls = %v/%d", envSetups, envUninstalls)
		}
	})
}

func TestUpdateAnyInstallAndRestartPendingConditional(t *testing.T) {
	ctx := context.Background()

	t.Run("fixed install actions work without an offered update", func(t *testing.T) {
		fx := newFixture()
		fx.engine, fx.update = fixtureEngineUpdate()
		s := newSetup(t, fx, nil)
		view := s.ctl.View()
		offered, ok := findNode(view.Root, "updates.install.xray")
		if !ok || !offered.Enabled || offered.Target.UpdateAny || offered.Target.UpdateEngine != "xray" || offered.Label != "Install xray update" {
			t.Fatalf("offered install row = %+v, ok=%t", offered, ok)
		}
		if n, ok := findNode(view.Root, "updates.install.sing-box"); ok {
			t.Fatalf("offered install row for no-update engine: %+v", n)
		}
		for key, want := range map[string]struct{ label, engine string }{
			"updates.install-fixed.xray":     {"Install/update xray", "xray"},
			"updates.install-fixed.sing-box": {"Install/update sing-box", "sing-box"},
		} {
			n, ok := findNode(view.Root, key)
			if !ok || !n.Enabled || n.Action != ActionUpdateInstall || n.Label != want.label ||
				n.Target.UpdateEngine != want.engine || !n.Target.UpdateAny {
				t.Fatalf("%s = %+v, ok=%t", key, n, ok)
			}
		}
		if _, ok := findNode(view.Root, "updates.restart"); ok {
			t.Fatal("updates restart row shown before any install")
		}

		// Strict per-row availability still rejects an unoffered engine.
		if _, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: "sing-box"}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("strict unoffered install = %v, want ErrBlocked", err)
		}
		if s.caller.countOp(control.OpUpdateInstall) != 0 {
			t.Fatal("rejected strict install reached the socket")
		}

		fixed, _ := findNode(view.Root, "updates.install-fixed.sing-box")
		if res, err := s.ctl.Trigger(ctx, fixed.Action, fixed.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("fixed install trigger = %+v, %v", res, err)
		}
		waitFor(t, "fixed install job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpUpdateInstall)
		if len(reqs) != 1 || reqs[0].ID != "sing-box" {
			t.Fatalf("fixed install requests = %+v", reqs)
		}
		got := s.ctl.View().LastAction
		if !strings.Contains(got, "Installed sing-box") || !strings.Contains(got, "restart the engine to use it") {
			t.Fatalf("fixed install result = %q", got)
		}
		for _, key := range []string{"updates.restart", "settings.restart.notice", "settings.restart.apply"} {
			if n, ok := findNode(s.ctl.View().Root, key); !ok || (key != "settings.restart.notice" && !n.Enabled) {
				t.Fatalf("restart row %q after install = %+v, ok=%t", key, n, ok)
			}
		}

		// The ready event clears restartPending and removes the rows again.
		s.ctl.HandleEvent(LifecycleEvent{Kind: LifecycleReady})
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("updates restart row survived ready")
		}
		if _, ok := findNode(s.ctl.View().Root, "settings.restart.apply"); ok {
			t.Fatal("settings restart row survived ready")
		}
	})

	t.Run("override install does not require restart", func(t *testing.T) {
		fx := newFixture()
		fx.engine, fx.update = fixtureEngineUpdate()
		fx.installResult = &control.UpdateInstallData{
			Engine: update.EngineXray, Installed: true, Version: "27.2.1",
			Notice: "installed under the data directory; ROUTELATCH_XRAY_EXEC still takes precedence, so a restart keeps using /data/engines/xray/27.2.1/xray and the managed binary is not used until that override is removed",
		}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: "xray", UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("override install trigger = %+v, %v", res, err)
		}
		waitFor(t, "override install job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "Installed xray 27.2.1; an environment override is still in use" {
			t.Fatalf("override install result = %q", got)
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("override install marked a restart pending")
		}
		if _, ok := findNode(s.ctl.View().Root, "settings.restart.apply"); ok {
			t.Fatal("override install marked settings restart pending")
		}
	})

	t.Run("up-to-date fixed install is not reported as failed", func(t *testing.T) {
		fx := newFixture()
		fx.installResult = &control.UpdateInstallData{Engine: update.EngineXray, Installed: false, Notice: "already up to date; no install was attempted"}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: updateEngineXray, UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("up-to-date install trigger = %+v, %v", res, err)
		}
		waitFor(t, "up-to-date install job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "xray is already up to date" {
			t.Fatalf("up-to-date install result = %q", got)
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("up-to-date install marked a restart pending")
		}
	})

	t.Run("already-installed current engine is not reported as a new install", func(t *testing.T) {
		fx := newFixture()
		fx.installResult = &control.UpdateInstallData{
			Engine: update.EngineXray, Current: "27.2.1", Version: "27.2.1", Installed: true,
			Notice: "already installed; restart required to use it (the running engine is unchanged)",
		}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: updateEngineXray, UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("already-installed trigger = %+v, %v", res, err)
		}
		waitFor(t, "already-installed job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "xray 27.2.1 is already installed" {
			t.Fatalf("already-installed result = %q", got)
		}
		for _, key := range []string{"updates.restart", "settings.restart.apply"} {
			if _, ok := findNode(s.ctl.View().Root, key); ok {
				t.Fatalf("already-current install showed restart row %q", key)
			}
		}
	})

	t.Run("already-installed older running engine does not claim a new install", func(t *testing.T) {
		fx := newFixture()
		fx.installResult = &control.UpdateInstallData{
			Engine: update.EngineXray, Current: "26.12.1", Version: "27.2.1", Installed: true,
			Notice: "already installed; restart required to use it (the running engine is unchanged)",
		}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: updateEngineXray, UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("already-installed older trigger = %+v, %v", res, err)
		}
		waitFor(t, "already-installed older job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "xray 27.2.1 is already installed; restart the engine to use it" {
			t.Fatalf("already-installed older result = %q", got)
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); !ok {
			t.Fatal("already-installed older engine did not offer the restart action")
		}
	})

	t.Run("already-installed under an override reports the override without restart", func(t *testing.T) {
		fx := newFixture()
		fx.installResult = &control.UpdateInstallData{
			Engine: update.EngineXray, Current: "27.1.1", Version: "27.2.1", Installed: true,
			Notice: "already installed under the data directory; ROUTELATCH_XRAY_EXEC takes precedence and remains the running executable",
		}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: updateEngineXray, UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("already-installed override trigger = %+v, %v", res, err)
		}
		waitFor(t, "already-installed override job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "xray 27.2.1 is already installed; an environment override is still in use" {
			t.Fatalf("already-installed override result = %q", got)
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("already-installed override marked a restart pending")
		}
	})

	t.Run("failed install does not mark a restart pending", func(t *testing.T) {
		fx := newFixture()
		fx.installResult = &control.UpdateInstallData{Engine: update.EngineXray, Installed: false, Notice: "nothing installed"}
		s := newSetup(t, fx, nil)
		if res, err := s.ctl.Trigger(ctx, ActionUpdateInstall, Target{UpdateEngine: "xray", UpdateAny: true}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("failed install trigger = %+v, %v", res, err)
		}
		waitFor(t, "failed install job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "Install did not complete: nothing installed" {
			t.Fatalf("failed install result = %q", got)
		}
		if _, ok := findNode(s.ctl.View().Root, "updates.restart"); ok {
			t.Fatal("failed install marked a restart pending")
		}
	})
}

func TestNewActionClassificationAndAvailabilityGates(t *testing.T) {
	ctx := context.Background()
	// Every new action has the documented kind and domain, and real-delay target
	// joins the shared probe jobs.
	wantDomains := map[Action]jobDomain{
		ActionRuleAdd: domainRules, ActionBypassAdd: domainRules,
		ActionPoolAdd: domainPool, ActionPoolImport: domainPool, ActionPoolRepoint: domainPool,
		ActionPoolRemoveSource: domainPool, ActionPoolRealDelayTarget: domainPool,
		ActionDiagnose: domainDiagnostics, ActionRestore: domainData,
		ActionDNSResolver: domainDNS, ActionDNSResolverServerName: domainDNS,
		ActionEnvSocks: domainEnv, ActionConfigSetValue: domainSettings,
		ActionTunSetup: domainCoverage, ActionTunUninstall: domainCoverage,
		ActionEnvSystemSetup: domainEnv, ActionEnvSystemUninstall: domainEnv,
	}
	for action, want := range wantDomains {
		if got := actionDomain(action); got != want {
			t.Errorf("%s domain = %v, want %v", action, got, want)
		}
		if kindOf(action) == kindNone {
			t.Errorf("%s has no action kind", action)
		}
	}
	for _, action := range []Action{ActionRuleAdd, ActionBypassAdd, ActionPoolAdd, ActionPoolImport, ActionPoolRepoint,
		ActionPoolRemoveSource, ActionPoolRealDelayTarget, ActionDiagnose, ActionRestore,
		ActionDNSResolver, ActionDNSResolverServerName, ActionEnvSocks} {
		if kindOf(action) != kindRequest {
			t.Errorf("%s kind = %v, want kindRequest", action, kindOf(action))
		}
	}
	if kindOf(ActionConfigSetValue) != kindRequest {
		t.Errorf("config set value kind = %v", kindOf(ActionConfigSetValue))
	}
	for _, action := range []Action{ActionTunSetup, ActionTunUninstall, ActionEnvSystemSetup, ActionEnvSystemUninstall} {
		if kindOf(action) != kindAdmin {
			t.Errorf("%s kind = %v, want kindAdmin", action, kindOf(action))
		}
		if _, ok := requestFor(action, Target{}); ok {
			t.Errorf("admin action %s produced a management request", action)
		}
	}
	if !probeJob(ActionPoolRealDelayTarget) {
		t.Fatal("real-delay target must be a probe job")
	}
	if !probeJob(ActionDiagnose) {
		t.Fatal("diagnose shares the probe engine and must be a probe job")
	}
	for _, action := range []Action{ActionDNSResolver, ActionDNSResolverServerName, ActionEnvSocks,
		ActionEnvSystemSetup, ActionEnvSystemUninstall, ActionTunSetup, ActionTunUninstall, ActionRestore, ActionConfigSetValue} {
		if !stoppedActionAllowed(action) {
			t.Errorf("%s should be allowed while stopped", action)
		}
	}
	for _, action := range []Action{ActionRuleAdd, ActionBypassAdd, ActionPoolAdd, ActionPoolImport, ActionPoolRepoint,
		ActionPoolRemoveSource, ActionPoolRealDelayTarget, ActionDiagnose} {
		if stoppedActionAllowed(action) {
			t.Errorf("%s should not be allowed while stopped", action)
		}
	}
	if actionDomain(ActionEnvSystemSetup) == domainNone || actionDomain(ActionTunSetup) == domainNone {
		t.Fatal("admin actions need job domains")
	}

	t.Run("stopped gates prompt actions before the dialog", func(t *testing.T) {
		fx := newFixture()
		fx.status["mode"] = string(contract.ModeStopped)
		fx.status["listeners_open"] = false
		fx.status["resume_requires_restart"] = false
		dlg := &fakeDialog{}
		admin := &fakeAdmin{}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg; o.Admin = admin })
		view := s.ctl.View()
		for _, key := range []string{
			"rules.add.domain", "bypass.add.domain", "pool.add.link", "pool.add.file",
			"pool.import.link", "pool.import.file", "pool.realdelay.target", "diagnostics.diagnose",
		} {
			n, ok := findNode(view.Root, key)
			if !ok || n.Enabled {
				t.Fatalf("%s in stopped mode = %+v, ok=%t", key, n, ok)
			}
		}
		// Sources menu actions are pool jobs, disabled while stopped.
		fx.sources = []control.SourceRow{{ID: "s-1", Kind: contract.SourceFile, OK: true, Records: 1}}
		s = newSetup(t, fx, func(o *Options) { o.Dialog = dlg; o.Admin = admin })
		for _, key := range []string{"pool.source.s-1.refresh", "pool.source.s-1.repoint", "pool.source.s-1.remove", "pool.source.s-1.remove-purge"} {
			if n, ok := findNode(s.ctl.View().Root, key); !ok || n.Enabled {
				t.Fatalf("%s in stopped mode = %+v, ok=%t", key, n, ok)
			}
		}
		before := len(s.caller.requests())
		for _, action := range []Action{ActionRuleAdd, ActionPoolAdd, ActionPoolImport, ActionPoolRealDelayTarget, ActionDiagnose, ActionRestore} {
			target := Target{RuleKind: contract.RuleDomain, InputKind: "link"}
			if action == ActionRestore {
				target = Target{}
			}
			if action != ActionRestore {
				if _, err := s.ctl.Trigger(ctx, action, target); !errors.Is(err, ErrBlocked) {
					t.Fatalf("stopped %s = %v, want ErrBlocked", action, err)
				}
			}
		}
		if in, file := dlg.counts(); in != 0 || file != 0 {
			t.Fatalf("stopped prompt actions opened dialogs %d/%d", in, file)
		}
		if len(s.caller.requests()) != before {
			t.Fatal("stopped prompt actions reached the socket")
		}
		// Allowed stopped actions remain enabled.
		for _, key := range []string{"dns.resolver.set", "dns.resolver.server_name", "envproxy.socks", "data.restore",
			"coverage.helper.install", "envproxy.system.action", "settings.advanced.http_listen"} {
			if n, ok := findNode(s.ctl.View().Root, key); !ok || !n.Enabled {
				t.Fatalf("%s in stopped mode = %+v, ok=%t", key, n, ok)
			}
		}
	})

	t.Run("loading and unavailable reject new actions safely", func(t *testing.T) {
		dlg := &fakeDialog{}
		admin := &fakeAdmin{}
		ctl, err := New(Options{Caller: newFixtureCaller(newFixture()), Dialog: dlg, Admin: admin, Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: contract.RuleDomain}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("loading rule add = %v, want ErrUnavailable", err)
		}
		if _, err := ctl.Trigger(ctx, ActionTunSetup, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("loading TUN setup = %v, want ErrUnavailable", err)
		}
		if in, file := dlg.counts(); in != 0 || file != 0 {
			t.Fatalf("loading action opened a dialog %d/%d", in, file)
		}

		fx := newFixture()
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg; o.Admin = admin })
		s.caller.setTransport(true)
		_ = s.ctl.RefreshStatus(ctx)
		view := s.ctl.View()
		for _, key := range []string{"rules.add.domain", "pool.add.link", "pool.realdelay.target", "diagnostics.diagnose",
			"dns.resolver.set", "envproxy.socks", "data.restore", "coverage.helper.install", "envproxy.system.action"} {
			if n, ok := findNode(view.Root, key); !ok || n.Enabled {
				t.Fatalf("%s while unavailable = %+v, ok=%t", key, n, ok)
			}
		}
		for _, action := range []Action{ActionDiagnose, ActionDNSResolver, ActionEnvSocks, ActionEnvSystemSetup} {
			if _, err := s.ctl.Trigger(ctx, action, Target{}); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("unavailable %s = %v, want ErrUnavailable", action, err)
			}
		}
		if in, file := dlg.counts(); in != 0 || file != 0 {
			t.Fatalf("unavailable action opened a dialog %d/%d", in, file)
		}
		tunSetups, _, envSetups, _ := admin.snapshot()
		if len(tunSetups) != 0 || len(envSetups) != 0 {
			t.Fatal("unavailable admin action reached the administrator")
		}
	})
}

func TestMenuRowsSanitizedBoundedAndDeadRowsRemoved(t *testing.T) {
	fx := newFixture()
	fx.sources = []control.SourceRow{{ID: "s-bad", Kind: contract.SourceFile, OK: false, Error: "bad\x1b[31m https://203.0.113.9/secret /tmp/private"}}
	fx.status["warnings"] = []string{"warning\x1b[31m\u202e " + strings.Repeat("w", 200)}
	x := newSetup(t, fx, nil)
	view := x.ctl.View()

	seen := map[string]bool{}
	walk(view.Root, func(n Node) {
		if n.Key == "" {
			t.Fatal("empty node key")
		}
		if seen[n.Key] {
			t.Fatalf("duplicate menu key %q", n.Key)
		}
		seen[n.Key] = true
		if n.Label == "" {
			t.Fatalf("empty label at %q", n.Key)
		}
		if containsControl(n.Label) || runeLen(n.Label) > LabelLimit {
			t.Fatalf("unsafe label at %q: %q", n.Key, n.Label)
		}
		if strings.Contains(n.Label, "203.0.113.9") || strings.Contains(n.Label, "secret") || strings.Contains(n.Label, "/tmp/private") {
			t.Fatalf("label at %q leaked sensitive text: %q", n.Key, n.Label)
		}
	})

	// Removed dead rows stay gone.
	for _, key := range []string{"pool.pinned", "rules.r-000.convert.reason", "data.restore.cli"} {
		if n, ok := findNode(view.Root, key); ok {
			t.Fatalf("dead row %q rendered: %+v", key, n)
		}
	}
	for _, key := range []string{"rules.add.terminal", "bypass.add.terminal", "pool.import.terminal"} {
		if n, ok := findNode(view.Root, key); ok {
			t.Fatalf("terminal row %q rendered: %+v", key, n)
		}
	}
	if n, ok := findNode(view.Root, "updates.restart"); ok {
		t.Fatalf("restart row rendered without pending restart: %+v", n)
	}
	// Info rows remain disabled labels, not clickable options.
	for _, key := range []string{"status", "pool.summary", "coverage.summary", "settings.config", "settings.paths",
		"settings.advanced.diagnostics.state", "settings.advanced.probes.state", "last_action"} {
		n, ok := findNode(view.Root, key)
		if !ok || n.Enabled || n.Action != ActionNone {
			t.Fatalf("info row %q = %+v, ok=%t, want a disabled label", key, n, ok)
		}
	}
	// A fresh fingerprint does not rebuild on an unchanged poll.
	before := x.ctl.builds
	if err := x.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = x.ctl.View()
	if x.ctl.builds != before {
		t.Fatalf("identical poll rebuilt the menu: %d -> %d", before, x.ctl.builds)
	}
}

func TestDiagnoseActionRequiresTargetedMode(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []contract.Mode{contract.ModeProxyAll, contract.ModeDirectAll} {
		t.Run(string(mode), func(t *testing.T) {
			fx := newFixture()
			fx.status["mode"] = string(mode)
			dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "example.com:443", true, nil }}
			s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
			node, ok := findNode(s.ctl.View().Root, "diagnostics.diagnose")
			if !ok || node.Enabled || node.Action != ActionDiagnose {
				t.Fatalf("diagnose node in %s = %+v, ok=%t, want disabled", mode, node, ok)
			}
			reason, ok := findNode(s.ctl.View().Root, "diagnostics.diagnose.reason")
			if !ok || reason.Enabled || reason.Label != "Diagnose unavailable: diagnose runs only in targeted mode" {
				t.Fatalf("diagnose reason in %s = %+v, ok=%t", mode, reason, ok)
			}
			if _, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); !errors.Is(err, ErrBlocked) {
				t.Fatalf("diagnose trigger in %s = %v, want ErrBlocked", mode, err)
			}
			if inputs, _ := dlg.counts(); inputs != 0 {
				t.Fatalf("diagnose in %s opened %d dialog(s)", mode, inputs)
			}
			if got := s.caller.countOp(control.OpDiagnose); got != 0 {
				t.Fatalf("diagnose in %s sent %d request(s)", mode, got)
			}
		})
	}

	t.Run("targeted mode stays available with automatic diagnostics off", func(t *testing.T) {
		fx := newFixture()
		fx.config.Diagnostics.Enabled = false
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "example.com:443", true, nil }}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		node, ok := findNode(s.ctl.View().Root, "diagnostics.diagnose")
		if !ok || !node.Enabled {
			t.Fatalf("diagnose node = %+v, ok=%t, want enabled", node, ok)
		}
		if _, ok := findNode(s.ctl.View().Root, "diagnostics.diagnose.reason"); ok {
			t.Fatal("targeted mode rendered a diagnose reason row")
		}
		if res, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("diagnose trigger = %+v, %v", res, err)
		}
		waitFor(t, "diagnose job", func() bool { return s.ctl.View().Job == nil })
		if got := s.caller.countOp(control.OpDiagnose); got != 1 {
			t.Fatalf("diagnose requests = %d, want 1", got)
		}
	})
}
