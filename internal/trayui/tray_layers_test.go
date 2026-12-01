package trayui

import (
	"context"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// TestModeIconTokens covers the routing-mode token used for the icon body.
func TestModeIconTokens(t *testing.T) {
	cases := map[contract.Mode]string{
		contract.ModeTargeted:  "targeted",
		contract.ModeProxyAll:  "all-proxy",
		contract.ModeDirectAll: "all-direct",
		contract.ModeStopped:   "",
		"":                     "",
		"future":               "",
	}
	for mode, want := range cases {
		if got := ModeIcon(mode); got != want {
			t.Fatalf("ModeIcon(%q) = %q, want %q", mode, got, want)
		}
	}
}

// TestDesktopIconTokens covers the desktop-proxy badge token (D50).
func TestDesktopIconTokens(t *testing.T) {
	cases := []struct {
		name string
		d    DesktopView
		want string
	}{
		{"never read", DesktopView{}, ""},
		{"unsupported", DesktopView{Known: true, Supported: false}, ""},
		{"known and off", DesktopView{Known: true, Supported: true}, "off"},
		{"applied", DesktopView{Known: true, Supported: true, Applied: true}, "on"},
		{"cleared", DesktopView{Known: true, Supported: true, Applied: true, Cleared: true}, "off"},
		{"conflict", DesktopView{Known: true, Supported: true, Applied: true, Conflict: []string{"http_proxy"}}, "conflict"},
		{"user modified", DesktopView{Known: true, Supported: true, Applied: true, UserModified: []string{"http_proxy"}}, "conflict"},
		{"failed keys", DesktopView{Known: true, Supported: true, Failed: []string{"http_proxy"}}, "conflict"},
		{"read error", DesktopView{Err: true}, "conflict"},
	}
	for _, tc := range cases {
		if got := DesktopIcon(tc.d); got != tc.want {
			t.Fatalf("%s token = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestTrayForCarriesThreeLayers checks that the view carries Mode, Desktop and
// ProxyEnv into the tray and that the tooltip says all three textually without
// a destination or host (D21, D50).
func TestTrayForCarriesThreeLayers(t *testing.T) {
	fx := newFixture()
	fx.desktop = control.DesktopData{Environment: "GNOME", Supported: true, Applied: true}
	s := newSetup(t, fx, nil)

	view := s.ctl.View()
	if view.Mode != contract.ModeTargeted {
		t.Fatalf("view mode = %q", view.Mode)
	}
	tray := trayFor(view)
	if tray.Mode != "targeted" || tray.Desktop != "on" || tray.Tun != "off" {
		t.Fatalf("tray layers = %+v", tray)
	}
	for _, segment := range []string{"· TUN off", "· desktop on", "· env off"} {
		if !strings.Contains(tray.Tooltip, segment) {
			t.Fatalf("tooltip %q is missing %q", tray.Tooltip, segment)
		}
	}
	for _, forbidden := range []string{"example", "://", "rule-", "/data"} {
		if strings.Contains(tray.Tooltip, forbidden) {
			t.Fatalf("tooltip leaked %q: %q", forbidden, tray.Tooltip)
		}
	}
	if containsControl(tray.Tooltip) || runeLen(tray.Tooltip) > HeaderLimit {
		t.Fatalf("unsafe tooltip %q", tray.Tooltip)
	}

	// A manual desktop change and an applied environment show up after the
	// proxy refresh, which is what the 20s cadence calls.
	s.caller.setDesktop(control.DesktopData{Environment: "GNOME", Supported: true})
	s.caller.setProxyEnv(control.EnvStateData{
		Mode: contract.ProxyEnvOn, Applied: true,
		Files: []control.EnvFileData{
			{Path: "/data/env.d/90-routelatch-proxy.conf", Scope: "environment.d", Present: true, Managed: true},
		},
	})
	if err := s.ctl.RefreshProxyStatus(context.Background()); err != nil {
		t.Fatalf("proxy status refresh: %v", err)
	}
	view = s.ctl.View()
	tray = trayFor(view)
	if tray.Desktop != "off" || !strings.Contains(tray.Tooltip, "· desktop off") {
		t.Fatalf("desktop off tray = %+v", tray)
	}
	if !strings.Contains(tray.Tooltip, "· env on") {
		t.Fatalf("tooltip %q is missing the applied env", tray.Tooltip)
	}
}

// TestTrayForUnknownDesktopSaysUnknown covers the badge-less unknown state.
func TestTrayForUnknownDesktopSaysUnknown(t *testing.T) {
	view := menuView(EngineReady, disabledItem("status", "Targeted · 3 usable"))
	tray := trayFor(view)
	if tray.Desktop != "" || !strings.Contains(tray.Tooltip, "· desktop unknown") {
		t.Fatalf("unknown desktop tray = %+v", tray)
	}
	if strings.Contains(tray.Tooltip, "env ") {
		t.Fatalf("unknown env was rendered: %q", tray.Tooltip)
	}
}
