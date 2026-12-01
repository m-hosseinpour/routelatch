package trayui

import (
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// TestMenuModeAxisIsFourRadios covers the exclusive Mode axis (D51): every
// option is a radio, exactly one is checked, and Stop listening is the stopped
// option rather than a plain command.
func TestMenuModeAxisIsFourRadios(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	want := []struct {
		key     string
		label   string
		checked bool
	}{
		{"mode.targeted", "Targeted", true},
		{"mode.all-proxy", "All proxy", false},
		{"mode.all-direct", "All direct", false},
		{"mode.stop", "Stop listening", false},
	}
	for _, tc := range want {
		n, ok := findNode(view.Root, tc.key)
		if !ok {
			t.Fatalf("missing %q", tc.key)
		}
		if n.Check != CheckRadio || n.Checked != tc.checked || n.Label != tc.label {
			t.Fatalf("%s = %+v, want a radio checked=%t", tc.key, n, tc.checked)
		}
	}

	stopped := newFixture()
	stopped.status["mode"] = string(contract.ModeStopped)
	stopped.status["listeners_open"] = false
	stopped.status["resume_requires_restart"] = false
	view = newSetup(t, stopped, nil).ctl.View()
	if n, _ := findNode(view.Root, "mode.stop"); !n.Checked || n.Check != CheckRadio {
		t.Fatalf("stopped radio = %+v, want checked", n)
	}
	for _, key := range []string{"mode.targeted", "mode.all-proxy", "mode.all-direct"} {
		n, _ := findNode(view.Root, key)
		if n.Checked || n.Check != CheckRadio {
			t.Fatalf("%s = %+v, want an unchecked radio", key, n)
		}
	}
}

// TestMenuUDPAxisStaysRadiosWithUnknownMode covers the documented case where the
// configured mode is unknown: the three radios still render (none checked) and
// the whole group is disabled instead of being demoted to plain items.
func TestMenuUDPAxisStaysRadiosWithUnknownMode(t *testing.T) {
	fx := newFixture()
	delete(fx.status, "udp_mode")
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	for _, key := range []string{"udp.mode.off", "udp.mode.on-block", "udp.mode.on-fallback"} {
		n, _ := findNode(view.Root, key)
		if n.Check != CheckRadio || n.Checked || n.Enabled {
			t.Fatalf("%s = %+v, want an unchecked disabled radio", key, n)
		}
	}
	if reason, _ := findNode(view.Root, "udp.mode.reason"); reason.Enabled {
		t.Fatalf("udp reason = %+v", reason)
	}
}

// TestMenuPoolAxisAlwaysHasAutoAndPinnedRadios covers the pool selection axis
// (D51): the pinned row exists in auto mode as an unchecked, disabled radio.
func TestMenuPoolAxisAlwaysHasAutoAndPinnedRadios(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	auto, _ := findNode(view.Root, "pool.auto")
	if auto.Check != CheckRadio || !auto.Checked || !auto.Enabled {
		t.Fatalf("auto = %+v, want a checked radio", auto)
	}
	pinned, ok := findNode(view.Root, "pool.pinned")
	if !ok || pinned.Label != "Pinned: none" || pinned.Check != CheckRadio || pinned.Checked || pinned.Enabled {
		t.Fatalf("pinned in auto mode = %+v, want an unchecked disabled radio", pinned)
	}

	fx := newFixture()
	fx.status["selected_exit"] = string(fixturePoolID(0))
	view = newSetup(t, fx, nil).ctl.View()
	auto, _ = findNode(view.Root, "pool.auto")
	if auto.Checked || auto.Check != CheckRadio {
		t.Fatalf("auto with a pin = %+v, want an unchecked radio", auto)
	}
	pinned, _ = findNode(view.Root, "pool.pinned")
	if !pinned.Checked || pinned.Check != CheckRadio || pinned.Target.ExitID != contract.ExitID(fixturePoolID(0)) {
		t.Fatalf("pinned with a pin = %+v", pinned)
	}
}

// TestMenuIndependentTogglesAreCheckboxes covers the independent toggles (D51):
// coverage, desktop proxy and autostart always render as checkboxes, including
// when off or unavailable.
func TestMenuIndependentTogglesAreCheckboxes(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	for _, key := range []string{"coverage.toggle", "desktop.toggle", "settings.autostart"} {
		n, ok := findNode(view.Root, key)
		if !ok {
			t.Fatalf("missing %q", key)
		}
		if n.Check != CheckCheckbox {
			t.Fatalf("%s = %+v, want a checkbox even while off", key, n)
		}
	}
	if n, _ := findNode(view.Root, "coverage.toggle"); n.Checked {
		t.Fatalf("coverage toggle checked while off: %+v", n)
	}
	if n, _ := findNode(view.Root, "desktop.toggle"); n.Checked || n.Label != "Desktop proxy (system settings)" {
		t.Fatalf("desktop toggle = %+v", n)
	}

	applied := newFixture()
	applied.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, Helper: contract.TunHelperInstalled,
	}
	applied.desktop = control.DesktopData{Environment: "GNOME", Supported: true, Applied: true}
	view = newSetup(t, applied, nil).ctl.View()
	for _, key := range []string{"coverage.toggle", "desktop.toggle"} {
		if n, _ := findNode(view.Root, key); !n.Checked || n.Check != CheckCheckbox {
			t.Fatalf("%s = %+v, want a checked checkbox", key, n)
		}
	}

	// The autostart checkbox stays a checkbox when unavailable, with its reason.
	unavailable := newSetup(t, newFixture(), func(o *Options) { o.CustomDataDir = true })
	view = unavailable.ctl.View()
	if n, _ := findNode(view.Root, "settings.autostart"); n.Check != CheckCheckbox || n.Enabled {
		t.Fatalf("unavailable autostart = %+v, want a disabled checkbox", n)
	}
}
