package app

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"deedles.dev/tray"

	"routelatch/internal/trayui"
)

func relativeLuminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrastRatio(a, b color.RGBA) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// A cancelled context must abort the probe before it dials the session bus.
func TestProbeTrayContextHonoursCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ProbeTrayContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("ProbeTrayContext(cancelled) = %v, want context.Canceled", err)
	}
}

// A peer that accepts the socket but never answers AUTH must not hold the
// handshake past the caller's deadline. This is the regression that made the
// old unauthenticated probe hang on a live session bus.
func TestSessionBusHandshakeHonoursDeadline(t *testing.T) {
	calls := []struct {
		name string
		call func(context.Context) error
	}{
		{"tray probe", ProbeTrayContext},
		{"tray registration", func(ctx context.Context) error {
			return TrayRegisteredContext(ctx, os.Getpid())
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := os.MkdirTemp("", "rl-dbus-")
			if err != nil {
				t.Fatal(err)
			}
			sock := filepath.Join(dir, "bus")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				os.RemoveAll(dir)
				t.Fatal(err)
			}
			var mu sync.Mutex
			var held []net.Conn
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					// Consume the client's AUTH instead of leaving it unread:
					// closing a socket with unread data can surface as
					// ECONNRESET on the other side and make this fixture fail
					// for reasons unrelated to the deadline under test.
					go func(c net.Conn) { _, _ = io.Copy(io.Discard, c) }(conn)
					mu.Lock()
					held = append(held, conn)
					mu.Unlock()
				}
			}()
			t.Cleanup(func() {
				_ = ln.Close()
				mu.Lock()
				for _, conn := range held {
					_ = conn.Close()
				}
				mu.Unlock()
				_ = os.RemoveAll(dir)
			})
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+sock)

			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- tc.call(ctx) }()
			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("handshake returned %v, want context.DeadlineExceeded", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("handshake ignored the context deadline and is stuck")
			}
		})
	}
}

func TestTrayOptionsFromEnvIncludesSocketAndDataDir(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "run", "control.sock")
	t.Setenv("ROUTELATCH_TRAY_CONTROL_FD", "4")
	t.Setenv("ROUTELATCH_TRAY_PARENT_PIDFD", "3")
	t.Setenv("ROUTELATCH_TRAY_EVENT_FD", "5")
	t.Setenv("ROUTELATCH_PARENT_PID", "4242")
	t.Setenv("ROUTELATCH_TRAY_SOCKET", socket)
	t.Setenv("ROUTELATCH_DATA_DIR", dir)
	t.Setenv("ROUTELATCH_LOG_PATH", filepath.Join(dir, "log", "app.log"))
	t.Setenv("ROUTELATCH_STATE_PATH", filepath.Join(dir, "state.json"))

	opts, err := TrayOptionsFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if opts.ControlFD != 4 || opts.ParentFD != 3 || opts.EventFD != 5 || opts.ExpectedPID != 4242 {
		t.Fatalf("descriptors = %+v", opts)
	}
	if opts.Socket != socket || opts.DataDir != dir {
		t.Fatalf("socket/data dir = %q / %q", opts.Socket, opts.DataDir)
	}
	if opts.LogPath != filepath.Join(dir, "log", "app.log") {
		t.Fatalf("log path = %q", opts.LogPath)
	}
	if opts.StatePath != filepath.Join(dir, "state.json") {
		t.Fatalf("state path = %q", opts.StatePath)
	}
}

func TestTrayOptionsFromEnvRequiresAbsoluteSocket(t *testing.T) {
	t.Setenv("ROUTELATCH_TRAY_CONTROL_FD", "4")
	t.Setenv("ROUTELATCH_TRAY_PARENT_PIDFD", "3")
	for _, socket := range []string{"", "relative/control.sock"} {
		t.Setenv("ROUTELATCH_TRAY_SOCKET", socket)
		if _, err := TrayOptionsFromEnv(); err == nil {
			t.Fatalf("socket %q was accepted", socket)
		}
	}
}

func TestTrayStatusIconDistinguishesStates(t *testing.T) {
	states := []string{"ready", "starting", "loading", "stopped", "restarting", "unavailable"}
	seen := make(map[color.RGBA]bool)
	for _, state := range states {
		img := trayStatusIcon(trayui.Tray{Icon: state})
		bounds := img.Bounds()
		if bounds.Dx() != 22 || bounds.Dy() != 22 {
			t.Fatalf("%s bounds = %v", state, bounds)
		}
		fill := color.RGBAModel.Convert(img.At(1, 11)).(color.RGBA)
		seen[fill] = true
	}
	if len(seen) < 5 {
		t.Fatalf("status icons share too many colours: %v", seen)
	}
}

// The StatusNotifierItem must offer native renders for scaled panels instead of
// one 22px bitmap that the host upscales.
func TestTrayStatusPixmapsCoverHighDPI(t *testing.T) {
	if len(trayPixmapSizes) < 2 {
		t.Fatalf("pixmap sizes = %v, want at least the 1x and 2x renders", trayPixmapSizes)
	}
	for i := 1; i < len(trayPixmapSizes); i++ {
		if trayPixmapSizes[i] <= trayPixmapSizes[i-1] {
			t.Fatalf("pixmap sizes %v are not ascending", trayPixmapSizes)
		}
	}
	pixmaps := trayStatusPixmaps(trayui.Tray{Icon: "ready", Desktop: "on", Tun: "on"})
	if len(pixmaps) != len(trayPixmapSizes) {
		t.Fatalf("pixmaps = %d, want %d", len(pixmaps), len(trayPixmapSizes))
	}
	for i, size := range trayPixmapSizes {
		img, ok := pixmaps[i].(*image.RGBA)
		if !ok {
			t.Fatalf("pixmap %d is %T", i, pixmaps[i])
		}
		if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
			t.Fatalf("pixmap %d bounds = %v, want %dx%d", i, b, size, size)
		}
		// The body, the rounded corner and the badge geometry survive every
		// resolution.
		if _, _, _, a := img.At(size/8, size/2).RGBA(); a != 0xffff {
			t.Fatalf("pixmap %d body alpha = %d", size, a)
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
			t.Fatalf("pixmap %d corner alpha = %d", size, a)
		}
		desktop := scalePoint(size, 17.5, 5.5)
		if got := color.RGBAModel.Convert(img.At(desktop.X, desktop.Y)).(color.RGBA); got != (color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff}) {
			t.Fatalf("pixmap %d desktop badge = %v", size, got)
		}
	}
	// The largest render is a real vector render: its rounded corner still has
	// anti-aliased pixels, so it is not a nearest-neighbour enlargement.
	large := pixmaps[len(pixmaps)-1].(*image.RGBA)
	partial := 0
	for y := 0; y < large.Bounds().Dy()/4; y++ {
		for x := 0; x < large.Bounds().Dx()/4; x++ {
			if _, _, _, a := large.At(x, y).RGBA(); a != 0 && a != 0xffff {
				partial++
			}
		}
	}
	if partial == 0 {
		t.Fatal("the largest pixmap has no anti-aliased edge")
	}
}

// scalePoint maps a point in the fixed 22px layout to a pixmap pixel.
func scalePoint(size int, x, y float64) image.Point {
	return image.Point{
		X: int(x * float64(size) / traySize),
		Y: int(y * float64(size) / traySize),
	}
}

// The tray uses the application icon's artwork unchanged: the same rounded
// body (transparent corners, anti-aliased edge) and the same two-stop route as
// packaging/routelatch.svg. Only the body colour varies with the state.
func TestTrayStatusIconUsesAppIcon(t *testing.T) {
	img := trayStatusIcon(trayui.Tray{Icon: "ready"}).(*image.RGBA)
	if b := img.Bounds(); b.Dx() != 22 || b.Dy() != 22 {
		t.Fatalf("bounds = %v", b)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("corner (0,0) alpha = %d, want transparent", a)
	}
	if _, _, _, a := img.At(1, 1).RGBA(); a == 0 || a == 0xffff {
		t.Fatalf("corner (1,1) alpha = %d, want an anti-aliased edge", a)
	}
	if _, _, _, a := img.At(1, 11).RGBA(); a != 0xffff {
		t.Fatalf("body edge alpha = %d", a)
	}
	// Both route stops are the same white pixels in every lifecycle state.
	for _, state := range []string{"ready", "starting", "stopped", "restarting", "unavailable"} {
		icon := trayStatusIcon(trayui.Tray{Icon: state}).(*image.RGBA)
		for _, p := range []image.Point{{5, 16}, {16, 9}} {
			r, g, b, a := icon.At(p.X, p.Y).RGBA()
			if a != 0xffff || r != 0xffff || g != 0xffff || b != 0xffff {
				t.Fatalf("%s route stop %v = %d,%d,%d,%d", state, p, r, g, b, a)
			}
		}
	}
}

// Small physical renders use the optical variant: the SVG's 12/128 route is
// only 2.1-3.1px at 22-33px, so it would otherwise blur into antialiasing
// (D72). From 39px up the SVG geometry has enough pixels and stays unchanged.
func TestTrayStatusIconOpticalSize(t *testing.T) {
	render := func(size int, bold bool) *image.RGBA {
		c := newTrayCanvas(size)
		c.bold = bold
		c.appIcon(trayBodyFill(trayui.Tray{Icon: "ready"}))
		white := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
		c.poolAlertBadge(false, white)
		c.desktopBadge("off", white)
		c.tunBadge("on", white)
		return c.finish()
	}
	state := trayui.Tray{Icon: "ready", Desktop: "off", Tun: "on"}
	for _, size := range []int{22, 28, 33} {
		got := trayStatusIconAt(state, size)
		if string(got.Pix) != string(render(size, true).Pix) {
			t.Fatalf("%dpx render does not use the optical variant", size)
		}
		if string(got.Pix) == string(render(size, false).Pix) {
			t.Fatalf("%dpx render still uses the unreadable SVG geometry", size)
		}
	}
	for _, size := range []int{39, 44, 88} {
		if string(trayStatusIconAt(state, size).Pix) != string(render(size, false).Pix) {
			t.Fatalf("%dpx render changed the SVG geometry", size)
		}
	}
	// The optical route has more solid white at every covered size, so it
	// survives the 1:1 panel draw instead of turning into a light-blue smear.
	solid := func(img *image.RGBA) int {
		n := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] == 0xff && img.Pix[i+1] == 0xff && img.Pix[i+2] == 0xff && img.Pix[i+3] == 0xff {
				n++
			}
		}
		return n
	}
	for _, size := range []int{22, 28, 33} {
		if bold, thin := solid(render(size, true)), solid(render(size, false)); bold <= thin {
			t.Fatalf("%dpx optical route has %d solid pixels, SVG geometry %d", size, bold, thin)
		}
	}
}

// image.RGBA stores alpha-premultiplied values. Writing straight colour there
// makes every consumer un-premultiply twice, which showed up as a coloured
// halo around the rounded body on a 1.25x panel.
func TestTrayStatusIconStoresPremultipliedAlpha(t *testing.T) {
	for _, size := range trayPixmapSizes {
		img := trayStatusIconAt(trayui.Tray{Icon: "ready", Desktop: "off", Tun: "on"}, size)
		partial := 0
		for i := 0; i < len(img.Pix); i += 4 {
			r, g, b, a := img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]
			if r > a || g > a || b > a {
				t.Fatalf("%dpx pixel %d is not premultiplied: %d,%d,%d,%d", size, i/4, r, g, b, a)
			}
			if a != 0 && a != 0xff {
				partial++
			}
		}
		if partial == 0 {
			t.Fatalf("%dpx icon has no anti-aliased edge", size)
		}
	}
}

// The host receives straight ARGB32. Un-premultiplying an edge pixel must
// recover the body fill; the old code made deedles divide by alpha twice, so a
// blue edge reached the panel as a pink/green tint.
func TestTrayStatusIconWireColour(t *testing.T) {
	pixmap := tray.ToPixmap(trayStatusIconAt(trayui.Tray{Icon: "ready"}, 28))
	body := routingModeFill("targeted")
	// This render has no badges and the route sits on the opaque body, so every
	// partial-alpha pixel is part of the body silhouette and must un-premultiply
	// to that body fill.
	partial := 0
	for y := 0; y < pixmap.Height; y++ {
		for x := 0; x < pixmap.Width; x++ {
			c := uint32(pixmap.At(x, y).(tray.ARGB32))
			// Below this the 8-bit premultiplied store quantises the colour,
			// but the pixel's low alpha keeps the error invisible when the
			// host composites it; moderate coverage is what must stay exact.
			if a := c >> 24; a < 96 || a == 0xff {
				continue
			}
			r, g, b := int((c>>16)&0xff), int((c>>8)&0xff), int(c&0xff)
			if absDiff(r, int(body.R)) > 4 || absDiff(g, int(body.G)) > 4 || absDiff(b, int(body.B)) > 4 {
				t.Fatalf("edge pixel (%d,%d) wire colour = %d,%d,%d, want %d,%d,%d",
					x, y, r, g, b, body.R, body.G, body.B)
			}
			partial++
		}
	}
	if partial == 0 {
		t.Fatal("wire icon has no partial-alpha edge")
	}
}

func absDiff(a, b int) int {
	if a > b {
		return a - b
	}
	return b - a
}

func TestTrayStatusIconPoolAlertBadgeKeepsEngineArt(t *testing.T) {
	plain := trayStatusIcon(trayui.Tray{Icon: "ready"})
	alert := trayStatusIcon(trayui.Tray{Icon: "ready", PoolAlert: true})
	if string(plain.(*image.RGBA).Pix) == string(alert.(*image.RGBA).Pix) {
		t.Fatal("pool alert did not change the ready icon")
	}
	// The engine fill stays the ready blue; only the top-left badge changes.
	engineFill := color.RGBA{R: 0x2f, G: 0x81, B: 0xf7, A: 0xff}
	if got := color.RGBAModel.Convert(alert.At(1, 11)).(color.RGBA); got != engineFill {
		t.Fatalf("engine fill with pool alert = %v", got)
	}
	if got := color.RGBAModel.Convert(alert.At(5, 5)).(color.RGBA); got == engineFill {
		t.Fatalf("pool alert badge reused the engine fill: %v", got)
	}
	// The alert artwork must not collide with the red unavailable icon either.
	unavailable := trayStatusIcon(trayui.Tray{Icon: "unavailable"})
	if string(alert.(*image.RGBA).Pix) == string(unavailable.(*image.RGBA).Pix) {
		t.Fatal("pool alert read as engine unavailable")
	}
}

// The ready body color is the routing mode, while the transient lifecycles keep
// their own colors (D50).
func TestTrayStatusIconReadyUsesRoutingModeColor(t *testing.T) {
	blue := color.RGBA{R: 0x2f, G: 0x81, B: 0xf7, A: 0xff}
	purple := color.RGBA{R: 0xa3, G: 0x71, B: 0xf7, A: 0xff}
	gray := color.RGBA{R: 0x6e, G: 0x76, B: 0x81, A: 0xff}
	cases := []struct {
		mode string
		want color.RGBA
	}{
		{"", blue},
		{"targeted", blue},
		{"all-proxy", purple},
		{"all-direct", gray},
		{"unknown", blue},
	}
	for _, tc := range cases {
		img := trayStatusIcon(trayui.Tray{Icon: "ready", Mode: tc.mode})
		if got := color.RGBAModel.Convert(img.At(1, 11)).(color.RGBA); got != tc.want {
			t.Fatalf("ready mode %q fill = %v, want %v", tc.mode, got, tc.want)
		}
	}
	if blue == purple || blue == gray || purple == gray {
		t.Fatal("routing mode colors are not distinct")
	}

	// A transient lifecycle keeps its own color: the mode never repaints it.
	for _, state := range []string{"starting", "loading", "stopped", "restarting", "unavailable"} {
		plain := trayStatusIcon(trayui.Tray{Icon: state})
		withMode := trayStatusIcon(trayui.Tray{Icon: state, Mode: "all-proxy"})
		if string(plain.(*image.RGBA).Pix) != string(withMode.(*image.RGBA).Pix) {
			t.Fatalf("%s icon changed with a routing mode", state)
		}
	}

	// restarting moved off purple: it is now a distinct cyan.
	restart := color.RGBAModel.Convert(trayStatusIcon(trayui.Tray{Icon: "restarting"}).At(1, 11)).(color.RGBA)
	if restart == purple {
		t.Fatal("restarting still uses the all-proxy purple")
	}
	if restart != (color.RGBA{R: 0x39, G: 0xc5, B: 0xcf, A: 0xff}) {
		t.Fatalf("restarting fill = %v, want cyan", restart)
	}
}

func TestTrayStatusIconDesktopBadge(t *testing.T) {
	base := string(trayStatusIcon(trayui.Tray{Icon: "ready"}).(*image.RGBA).Pix)
	signatures := map[string]string{}
	for _, desktop := range []string{"on", "off", "conflict"} {
		img := trayStatusIcon(trayui.Tray{Icon: "ready", Desktop: desktop}).(*image.RGBA)
		sig := string(img.Pix)
		if sig == base {
			t.Fatalf("desktop %q did not change the icon", desktop)
		}
		signatures[desktop] = sig
		// The engine fill is untouched: the badge owns only its corner.
		if got := color.RGBAModel.Convert(img.At(1, 11)).(color.RGBA); got != (color.RGBA{R: 0x2f, G: 0x81, B: 0xf7, A: 0xff}) {
			t.Fatalf("desktop %q repainted the body: %v", desktop, got)
		}
	}
	if signatures["on"] == signatures["off"] || signatures["on"] == signatures["conflict"] || signatures["off"] == signatures["conflict"] {
		t.Fatal("on/off/conflict desktop badges are not distinct")
	}
	// unknown/unsupported render no badge at all.
	for _, desktop := range []string{"", "unknown"} {
		img := trayStatusIcon(trayui.Tray{Icon: "ready", Desktop: desktop}).(*image.RGBA)
		if string(img.Pix) != base {
			t.Fatalf("desktop %q rendered a badge", desktop)
		}
	}

	// The fixed badge positions stay independent: top-right desktop, bottom-
	// right TUN. The 1px ring is sampled on the 4x render, where its width is
	// four pixels and the solid geometry is not blended by the 22px downsample.
	on := trayStatusIconAt(trayui.Tray{Icon: "ready", Desktop: "on"}, 88)
	if got := color.RGBAModel.Convert(on.At(70, 22)).(color.RGBA); got != (color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff}) {
		t.Fatalf("desktop on badge center = %v", got)
	}
	off := trayStatusIconAt(trayui.Tray{Icon: "ready", Desktop: "off"}, 88)
	ring := color.RGBAModel.Convert(off.At(70, 8)).(color.RGBA)
	if ring != (color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff}) {
		t.Fatalf("desktop off ring = %v", ring)
	}

	// MINOR 5: on the all-direct grey body the hollow ring needs the dark halo
	// behind it, and the ring must keep a real contrast against that halo.
	directOff := trayStatusIconAt(trayui.Tray{Icon: "ready", Mode: "all-direct", Desktop: "off"}, 88)
	body := color.RGBAModel.Convert(directOff.At(4, 44)).(color.RGBA)
	halo := color.RGBAModel.Convert(directOff.At(70, 4)).(color.RGBA)
	directRing := color.RGBAModel.Convert(directOff.At(70, 8)).(color.RGBA)
	if halo == body || halo == directRing {
		t.Fatalf("all-direct off badge has no contrasting halo: body=%v halo=%v ring=%v", body, halo, directRing)
	}
	if ratio := contrastRatio(directRing, halo); ratio < 3 {
		t.Fatalf("all-direct off ring/halo contrast = %.2f, want >= 3", ratio)
	}
}

// Every rendered combination of the three independent layers must be distinct,
// so no badge can be mistaken for another layer or for an engine mark.
func TestTrayStatusIconLayersDoNotCollide(t *testing.T) {
	modes := []string{"targeted", "all-proxy", "all-direct"}
	desktops := []string{"", "on", "off", "conflict"}
	tuns := []string{"", "on", "error", "off", "pending"}
	seen := make(map[string]string)
	for _, mode := range modes {
		for _, desktop := range desktops {
			for _, tun := range tuns {
				for _, alert := range []bool{false, true} {
					tray := trayui.Tray{Icon: "ready", Mode: mode, Desktop: desktop, Tun: tun, PoolAlert: alert}
					sig := string(trayStatusIcon(tray).(*image.RGBA).Pix)
					label := mode + "/" + desktop + "/" + tun
					if alert {
						label += "/alert"
					}
					if prev, dup := seen[sig]; dup {
						t.Fatalf("%s collides with %s", label, prev)
					}
					seen[sig] = label
				}
			}
		}
	}
	want := len(modes) * len(desktops) * len(tuns) * 2
	if len(seen) != want {
		t.Fatalf("icon signatures = %d, want %d", len(seen), want)
	}
}

// Every engine artwork/TUN combination must be distinct: the coverage badge
// cannot collide with an engine mark or another coverage state. loading and
// starting intentionally share the pre-existing grey artwork, so only one of
// those two identical bases is used here.
func TestTrayStatusIconTunBadgesDoNotCollide(t *testing.T) {
	states := []string{"ready", "starting", "stopped", "restarting", "unavailable"}
	tun := []string{"on", "error", "off", "pending", ""}
	seen := make(map[string]string)
	for _, state := range states {
		for _, layer := range tun {
			img := trayStatusIcon(trayui.Tray{Icon: state, Tun: layer})
			rgba, ok := img.(*image.RGBA)
			if !ok {
				t.Fatalf("%s/%q is not RGBA", state, layer)
			}
			sig := string(rgba.Pix)
			if prev, dup := seen[sig]; dup {
				t.Fatalf("%s/%q collides with %s", state, layer, prev)
			}
			seen[sig] = state + "/" + layer
		}
	}
	if len(seen) != len(states)*len(tun) {
		t.Fatalf("signatures = %d, want %d", len(seen), len(states)*len(tun))
	}

	// The loading base is unchanged and identical to starting; its TUN badges
	// must still be distinct from each other.
	loading := map[string]bool{}
	for _, layer := range tun {
		img := trayStatusIcon(trayui.Tray{Icon: "loading", Tun: layer})
		sig := string(img.(*image.RGBA).Pix)
		if loading[sig] {
			t.Fatalf("loading/%q collides with another loading badge", layer)
		}
		loading[sig] = true
	}
}
