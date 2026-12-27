package trayui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func dnsTunState(state contract.TunState, dns contract.TunDNSMode, helper contract.TunHelper) contract.TunStatus {
	desired := state == contract.TunOn || state == contract.TunStarting || state == contract.TunStopping
	return contract.TunStatus{
		Desired: desired, State: state, DNS: dns, UDP: contract.TunUDPBlocked,
		Helper: helper,
	}
}

func setDNSFixture(t *testing.T, s *controllerSetup, st contract.DNSStatus, tun contract.TunStatus, warnings ...string) {
	t.Helper()
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	s.caller.mu.Lock()
	if s.caller.fx.status == nil {
		s.caller.fx.status = map[string]any{}
	}
	s.caller.fx.status["dns"] = obj
	list := make([]any, 0, len(warnings))
	for _, w := range warnings {
		list = append(list, w)
	}
	s.caller.fx.status["warnings"] = list
	s.caller.fx.tun = tun
	s.caller.mu.Unlock()
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatalf("refresh status: %v", err)
	}
}

func dnsNode(t *testing.T, root Node, key string) Node {
	t.Helper()
	n, ok := findNode(root, key)
	if !ok {
		t.Fatalf("missing DNS menu item %q", key)
	}
	return n
}

func TestDNSMenuStatusLineMapsActualAndDesired(t *testing.T) {
	cases := []struct {
		name     string
		dns      contract.DNSStatus
		tun      contract.TunStatus
		wantLine string
		checked  bool
		action   Action
	}{
		{
			name:     "direct off",
			dns:      contract.DNSStatus{Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect, State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured},
			tun:      dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled),
			wantLine: "DNS: Direct", action: ActionDNSEnable,
		},
		{
			name: "pool desired while TUN off stays direct",
			dns: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			tun:      dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled),
			wantLine: "DNS: Direct", checked: true, action: ActionDNSDisable,
		},
		{
			name: "pool applied",
			dns: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualPool,
				State: contract.DNSStateApplied, Resolver: contract.DNSResolverConfigured,
			},
			tun:      dnsTunState(contract.TunOn, contract.TunDNSPool, contract.TunHelperInstalled),
			wantLine: "DNS: Pool (DoH)", checked: true, action: ActionDNSDisable,
		},
		{
			name: "pool unavailable",
			dns: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualUnavailable,
				State: contract.DNSStateError, Resolver: contract.DNSResolverInvalid,
			},
			tun:      dnsTunState(contract.TunOn, contract.TunDNSUnavailable, contract.TunHelperInstalled),
			wantLine: "DNS: Pool unavailable", checked: true, action: ActionDNSDisable,
		},
		{
			name: "unknown actual never becomes direct",
			dns: contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActual("future-path"),
				State: contract.DNSStateError, Resolver: contract.DNSResolverConfigured,
			},
			tun:      dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled),
			wantLine: "DNS: Pool unavailable", action: ActionDNSEnable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			setDNSFixture(t, s, tc.dns, tc.tun)
			view := s.ctl.View()
			sub, ok := findNode(view.Root, "dns")
			if !ok || sub.Kind != NodeSubmenu || sub.Label != "DNS" {
				t.Fatalf("dns submenu = %+v (found %t)", sub, ok)
			}
			line := dnsNode(t, view.Root, "dns.status")
			if line.Enabled || line.Label != tc.wantLine {
				t.Fatalf("dns.status = %+v, want %q", line, tc.wantLine)
			}
			toggle := dnsNode(t, view.Root, "dns.toggle")
			if toggle.Check != CheckCheckbox || toggle.Checked != tc.checked {
				t.Fatalf("dns.toggle checkbox = %+v, want checked=%t", toggle, tc.checked)
			}
			if toggle.Action != tc.action {
				t.Fatalf("dns.toggle action = %v, want %v", toggle.Action, tc.action)
			}
			if toggle.Label != "DNS through the pool (DoH)" {
				t.Fatalf("dns.toggle label = %q", toggle.Label)
			}
			if !toggle.Enabled {
				reason, ok := findNode(view.Root, "dns.reason")
				if !ok || reason.Enabled || !strings.HasPrefix(reason.Label, "Unavailable: ") {
					t.Fatalf("blocked toggle reason = %+v (found %t)", reason, ok)
				}
			}
			if tc.action == ActionDNSDisable && !toggle.Enabled {
				t.Fatalf("dns disable disabled unexpectedly: %+v", toggle)
			}
		})
	}
}

func TestDNSMenuUnknownAndMirrorsTunDNS(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	s.caller.mu.Lock()
	delete(s.caller.fx.status, "dns")
	s.caller.fx.tun = dnsTunState(contract.TunOn, contract.TunDNSPool, contract.TunHelperInstalled)
	s.caller.mu.Unlock()
	if err := s.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	view := s.ctl.View()
	if snap := s.ctl.Snapshot().Status.DNS; snap.Known {
		t.Fatalf("missing status.dns decoded as known: %+v", snap)
	}
	if got := dnsNode(t, view.Root, "dns.status").Label; got != "DNS: Pool (DoH)" {
		t.Fatalf("status line without status.dns = %q, want mirror of status.tun.dns", got)
	}
	toggle := dnsNode(t, view.Root, "dns.toggle")
	if toggle.Enabled || toggle.Checked || toggle.Action != ActionDNSEnable {
		t.Fatalf("dns toggle without authoritative status = %+v", toggle)
	}
	reason := dnsNode(t, view.Root, "dns.reason")
	if !strings.Contains(reason.Label, "DNS status is unavailable") {
		t.Fatalf("dns reason without status = %q", reason.Label)
	}

	// Both objects absent: the line says unavailable, never Direct.
	s2 := newSetup(t, newFixture(), nil)
	s2.caller.mu.Lock()
	delete(s2.caller.fx.status, "dns")
	s2.caller.fx.noTun = true
	s2.caller.mu.Unlock()
	if err := s2.ctl.RefreshStatus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := dnsNode(t, s2.ctl.View().Root, "dns.status").Label; got != "DNS: Pool unavailable" {
		t.Fatalf("status line without any DNS object = %q, want DNS: Pool unavailable", got)
	}
}

func TestDNSMenuDisableEveryEngineState(t *testing.T) {
	ctx := context.Background()
	// dns off always succeeds in stopped and engine.external-style error
	// states: the checked toggle stays enabled and sends dns.off.
	for _, mode := range []contract.Mode{contract.ModeTargeted, contract.ModeDirectAll, contract.ModeStopped} {
		t.Run(string(mode), func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			s.caller.mu.Lock()
			s.caller.fx.status["mode"] = string(mode)
			s.caller.mu.Unlock()
			setDNSFixture(t, s,
				contract.DNSStatus{
					Desired: contract.DNSModePool, Actual: contract.DNSActualDirect,
					State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
				},
				dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled),
				string(contract.DNSWarningPoolRequiresTun))
			view := s.ctl.View()
			toggle := dnsNode(t, view.Root, "dns.toggle")
			if !toggle.Enabled || !toggle.Checked || toggle.Action != ActionDNSDisable {
				t.Fatalf("%s dns toggle = %+v", mode, toggle)
			}
			if _, err := s.ctl.Trigger(ctx, ActionDNSDisable, Target{}); err != nil {
				t.Fatalf("%s dns off trigger = %v", mode, err)
			}
			if got := s.ctl.View().LastAction; got != "DNS through the pool off" {
				t.Fatalf("%s last action = %q", mode, got)
			}
			if got := s.ctl.Snapshot().Status.DNS.Desired; got != contract.DNSModeDirect {
				t.Fatalf("%s desired after off = %q", mode, got)
			}
			if got := s.ctl.Snapshot().Status.Tun.DNS; got != contract.TunDNSDirect {
				t.Fatalf("%s tun.dns after off = %q", mode, got)
			}
			if n := s.caller.countOp(control.OpDNSOff); n != 1 {
				t.Fatalf("%s dns.off requests = %d", mode, n)
			}
		})
	}
}

func TestDNSMenuUnsupportedExternalAndBlockedReasons(t *testing.T) {
	ctx := context.Background()
	t.Run("external engine", func(t *testing.T) {
		fx := newFixture()
		fx.engine = map[string]any{"mode": "external", "available": false, "healthy": false}
		s := newSetup(t, fx, nil)
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled))
		toggle := dnsNode(t, s.ctl.View().Root, "dns.toggle")
		if toggle.Enabled || toggle.Checked {
			t.Fatalf("dns enable offered with an external engine: %+v", toggle)
		}
		reason := dnsNode(t, s.ctl.View().Root, "dns.reason")
		if !strings.Contains(reason.Label, "unsupported with the external engine") {
			t.Fatalf("external reason = %q", reason.Label)
		}
		if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("dns enable with external = %v, want ErrBlocked", err)
		}
		if s.caller.countOp(control.OpDNSOn) != 0 {
			t.Fatal("blocked dns enable reached the socket")
		}
	})
	t.Run("missing resolver", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverMissing,
			},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled))
		if n := dnsNode(t, s.ctl.View().Root, "dns.toggle"); n.Enabled {
			t.Fatalf("dns enable offered without a resolver: %+v", n)
		}
		if reason := dnsNode(t, s.ctl.View().Root, "dns.reason"); !strings.Contains(reason.Label, "resolver is missing") {
			t.Fatalf("missing resolver reason = %q", reason.Label)
		}
		if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("dns enable without resolver = %v", err)
		}
	})
	t.Run("invalid resolver", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualUnavailable,
				State: contract.DNSStateError, Resolver: contract.DNSResolverInvalid,
			},
			dnsTunState(contract.TunOn, contract.TunDNSUnavailable, contract.TunHelperInstalled))
		// The checked toggle disables the invalid pool wish; disable stays
		// enabled even when enabling would be blocked.
		toggle := dnsNode(t, s.ctl.View().Root, "dns.toggle")
		if !toggle.Enabled || toggle.Action != ActionDNSDisable {
			t.Fatalf("dns disable with invalid resolver = %+v", toggle)
		}
	})
	t.Run("helper missing", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperMissing))
		if n := dnsNode(t, s.ctl.View().Root, "dns.toggle"); n.Enabled {
			t.Fatalf("dns enable offered with a missing helper: %+v", n)
		}
		if reason := dnsNode(t, s.ctl.View().Root, "dns.reason"); !strings.Contains(reason.Label, "helper is missing") {
			t.Fatalf("helper reason = %q", reason.Label)
		}
	})
	t.Run("unsupported helper warning", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled),
			string(contract.DNSWarningPoolUnsupported))
		if n := dnsNode(t, s.ctl.View().Root, "dns.toggle"); n.Enabled || n.Action != ActionDNSEnable {
			t.Fatalf("dns enable with unsupported warning = %+v", n)
		}
		if reason := dnsNode(t, s.ctl.View().Root, "dns.reason"); !strings.Contains(reason.Label, "unsupported") {
			t.Fatalf("unsupported reason = %q", reason.Label)
		}
	})
}

func TestDNSMenuJobsAndUnavailableStates(t *testing.T) {
	ctx := context.Background()
	ready := func(s *controllerSetup) {
		setDNSFixture(t, s,
			contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled))
	}

	t.Run("unrelated job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		ready(s)
		entered, release := s.caller.gateOn(control.OpBackup)
		if _, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		view := s.ctl.View()
		if n := dnsNode(t, view.Root, "dns.toggle"); !n.Enabled {
			t.Fatalf("dns toggle disabled during an unrelated job: %+v", n)
		}
		if _, ok := findNode(view.Root, "dns.reason"); ok {
			t.Fatal("dns reason shown for an unrelated job")
		}
		release()
		waitFor(t, "backup job end", func() bool { return s.ctl.View().Job == nil })
	})

	t.Run("exclusive TUN job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		ready(s)
		entered, release := s.caller.gateOn(control.OpTunEnable)
		if _, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		view := s.ctl.View()
		if n := dnsNode(t, view.Root, "dns.toggle"); n.Enabled {
			t.Fatalf("dns toggle enabled during a TUN transition: %+v", n)
		}
		if reason := dnsNode(t, view.Root, "dns.reason"); !strings.Contains(reason.Label, "another job is running") {
			t.Fatalf("dns reason during TUN transition = %q", reason.Label)
		}
		if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); !errors.Is(err, ErrBusy) {
			t.Fatalf("dns enable during a TUN transition = %v, want ErrBusy", err)
		}
		if s.caller.countOp(control.OpDNSOn) != 0 {
			t.Fatal("dns enable ran during an exclusive TUN transition")
		}
	})

	t.Run("loading", func(t *testing.T) {
		fx := newFixture()
		ctl, err := New(Options{Caller: newFixtureCaller(fx), Now: newFakeClock().Now})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := findNode(ctl.View().Root, "dns"); ok {
			t.Fatal("loading menu rendered a DNS submenu")
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		ready(s)
		s.caller.setTransport(true)
		_ = s.ctl.RefreshStatus(ctx)
		view := s.ctl.View()
		if n := dnsNode(t, view.Root, "dns.toggle"); n.Enabled || n.Checked {
			t.Fatalf("dns toggle during unavailable = %+v", n)
		}
		if got := dnsNode(t, view.Root, "dns.status").Label; got != "DNS: Pool unavailable" {
			t.Fatalf("dns status during unavailable = %q, want DNS: Pool unavailable", got)
		}
		if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("dns enable while unavailable = %v, want ErrUnavailable", err)
		}
	})
}

func TestDNSMenuUnavailableResultNeverFalseDirect(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		action Action
		st     contract.DNSStatus
		want   string
	}{
		{
			name:   "enable with TUN off",
			action: ActionDNSEnable,
			st: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool on; TUN is off or the mode is stopped so DNS stays direct",
		},
		{
			name:   "enable mismatch does not claim a TUN cause",
			action: ActionDNSEnable,
			st: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualDirect,
				State: contract.DNSStateMismatch, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool on; DNS path does not match the stored wish",
		},
		{
			name:   "enable direct with error stays fail-closed",
			action: ActionDNSEnable,
			st: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualDirect,
				State: contract.DNSStateError, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool on; DNS path stays fail-closed",
		},
		{
			name:   "enable unavailable",
			action: ActionDNSEnable,
			st: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualUnavailable,
				State: contract.DNSStateError, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool on; DNS path unavailable",
		},
		{
			name:   "enable refused without desire",
			action: ActionDNSEnable,
			st: contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool not enabled",
		},
		{
			name:   "disable still desired",
			action: ActionDNSDisable,
			st: contract.DNSStatus{
				Desired: contract.DNSModePool, Actual: contract.DNSActualPool,
				State: contract.DNSStateApplied, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool off not confirmed; DNS path stays fail-closed",
		},
		{
			name:   "disable unavailable",
			action: ActionDNSDisable,
			st: contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualUnavailable,
				State: contract.DNSStateError, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool off; DNS path unavailable",
		},
		{
			name:   "disable confirmed direct",
			action: ActionDNSDisable,
			st: contract.DNSStatus{
				Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
				State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
			},
			want: "DNS through the pool off",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := dnsActionResultLabel(tc.action, tc.st); got != tc.want {
				t.Fatalf("dnsActionResultLabel = %q, want %q", got, tc.want)
			}
		})
	}

	// A failed dns.off notification reports the bounded kind and no resolver.
	s := newSetup(t, newFixture(), nil)
	s.caller.setFail(control.OpDNSOff, contract.Internal, "cannot write https://203.0.113.10/doh-failed")
	if _, err := s.ctl.Trigger(ctx, ActionDNSDisable, Target{}); err == nil {
		t.Fatal("failed dns.off unexpectedly succeeded")
	}
	if got := s.ctl.View().LastAction; got != "Failed: internal" {
		t.Fatalf("failed dns.off last action = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, "203.0.113.10") || strings.Contains(note.Body, "https://") {
			t.Fatalf("failed dns.off notification leaked resolver text: %+v", note)
		}
	}
}

func TestDNSMenuToggleRoundTripUpdatesTunMirror(t *testing.T) {
	ctx := context.Background()
	const canary = "https://203.0.113.10:8443/doh-tray-canary"
	fx := newFixture()
	fx.config.DNSResolver = canary
	s := newSetup(t, fx, nil)
	setDNSFixture(t, s,
		contract.DNSStatus{
			Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
			State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
		},
		dnsTunState(contract.TunOff, contract.TunDNSDirect, contract.TunHelperInstalled))

	if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); err != nil {
		t.Fatalf("dns enable = %v", err)
	}
	if got := s.caller.countOp(control.OpDNSOn); got != 1 {
		t.Fatalf("dns.on calls = %d", got)
	}
	if req := lastReq(s.caller, control.OpDNSOn); req.Op != control.OpDNSOn {
		t.Fatalf("dns.on request = %+v", req)
	}
	snap := s.ctl.Snapshot()
	if snap.Status.DNS.Desired != contract.DNSModePool || snap.Status.DNS.Actual != contract.DNSActualDirect ||
		snap.Status.DNS.State != contract.DNSStateOff || snap.Status.DNS.Resolver != contract.DNSResolverConfigured {
		t.Fatalf("snapshot dns after enable = %+v", snap.Status.DNS)
	}
	if snap.Status.Tun.DNS != contract.TunDNSDirect {
		t.Fatalf("tun.dns mirror after enable = %q", snap.Status.Tun.DNS)
	}
	if got := s.ctl.View().LastAction; got != "DNS through the pool on; TUN is off or the mode is stopped so DNS stays direct" {
		t.Fatalf("enable last action = %q", got)
	}

	if _, err := s.ctl.Trigger(ctx, ActionDNSDisable, Target{}); err != nil {
		t.Fatalf("dns disable = %v", err)
	}
	if got := s.caller.countOp(control.OpDNSOff); got != 1 {
		t.Fatalf("dns.off calls = %d", got)
	}
	if got := s.ctl.View().LastAction; got != "DNS through the pool off" {
		t.Fatalf("disable last action = %q", got)
	}

	// The applied pool path mirrors pool into tun.dns and words the result.
	setDNSFixture(t, s,
		contract.DNSStatus{
			Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
			State: contract.DNSStateOff, Resolver: contract.DNSResolverConfigured,
		},
		dnsTunState(contract.TunOn, contract.TunDNSPool, contract.TunHelperInstalled))
	fx.dnsResult = &control.DNSStatusData{DNS: contract.DNSStatus{
		Desired: contract.DNSModePool, Actual: contract.DNSActualPool,
		State: contract.DNSStateApplied, Resolver: contract.DNSResolverConfigured,
	}}
	if _, err := s.ctl.Trigger(ctx, ActionDNSEnable, Target{}); err != nil {
		t.Fatalf("dns enable applied = %v", err)
	}
	snap = s.ctl.Snapshot()
	if snap.Status.Tun.DNS != contract.TunDNSPool {
		t.Fatalf("tun.dns mirror after applied enable = %q", snap.Status.Tun.DNS)
	}
	if got := s.ctl.View().LastAction; got != "DNS through the pool on" {
		t.Fatalf("applied enable last action = %q", got)
	}

	// Every surface stays free of the resolver URL and its canaries (D21).
	view := s.ctl.View()
	for _, label := range allLabels(view.Root) {
		if strings.Contains(label, canary) || strings.Contains(label, "203.0.113.10") ||
			strings.Contains(label, "doh-tray-canary") || strings.Contains(label, "doh-query") {
			t.Fatalf("tray label leaked the resolver: %q", label)
		}
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, canary) || strings.Contains(note.Body, "://") || strings.Contains(note.Body, "203.0.113.10") {
			t.Fatalf("notification leaked the resolver: %+v", note)
		}
	}
	cfg := s.ctl.Snapshot().Config
	if strings.Contains(cfg.HTTPListen+cfg.SOCKSListen+cfg.LogLevel, canary) {
		t.Fatalf("config view leaked the resolver: %+v", cfg)
	}
}

func lastReq(c *fixtureCaller, op string) control.Request {
	for _, req := range c.requests() {
		if req.Op == op {
			return req
		}
	}
	return control.Request{}
}
