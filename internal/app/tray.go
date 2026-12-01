package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/trayui"
)

// WatcherNames lists the StatusNotifierWatcher bus names in probe order. KDE
// exposes the first; some implementations provide the second.
var WatcherNames = []string{
	"org.kde.StatusNotifierWatcher",
	"org.freedesktop.StatusNotifierWatcher",
}

// trayProbeTimeout bounds ProbeTray and the supervisor/registration checks so
// a wedged session bus cannot hold app preflight, autostart or doctor.
const trayProbeTimeout = 2 * time.Second

// ProbeTray verifies that a StatusNotifier watcher exists and that a host is
// registered, with a bounded deadline. The app owns this probe: the tray
// library does not provide a readiness signal, and D26 needs it for
// status.ready and tray-loss handling.
func ProbeTray() error {
	ctx, cancel := context.WithTimeout(context.Background(), trayProbeTimeout)
	defer cancel()
	return ProbeTrayContext(ctx)
}

// ProbeTrayContext is the context-aware tray probe. Cancellation aborts the
// in-flight bus calls; no deadline is imposed here, so callers choose the bound.
func ProbeTrayContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, err := connectSessionBus(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	watcher, err := findWatcher(ctx, conn)
	if err != nil {
		return err
	}
	if watcher == "" {
		return errors.New("no StatusNotifierWatcher on the session bus")
	}
	host, err := hostRegistered(ctx, conn, watcher)
	if err != nil {
		return err
	}
	if !host {
		return errors.New("the StatusNotifierWatcher has no registered host")
	}
	return nil
}

// connectSessionBus returns an authenticated private session-bus connection
// without autolaunch. godbus's Auth and Hello take no context and do blocking
// socket I/O, so the connection is closed when ctx is done; otherwise a peer
// that accepts but stalls mid-handshake would hang the probe past its deadline.
func connectSessionBus(ctx context.Context) (*dbus.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// No autolaunch: a probe must not start a session bus just to discover
	// that it has no host. A desktop session already has DBUS_SESSION_BUS_ADDRESS
	// or /run/user/<uid>/bus; anywhere else there is no tray to find.
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, fmt.Errorf("session bus is unavailable: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	// Private connections are unauthenticated by construction: calls on them
	// without Auth/Hello never complete, which made the old probe hang on a
	// live session bus.
	err = conn.Auth(nil)
	if err == nil {
		err = conn.Hello()
	}
	stop()
	if err != nil {
		_ = conn.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("session bus handshake failed: %w", err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		_ = conn.Close()
		return nil, ctxErr
	}
	return conn, nil
}

func findWatcher(ctx context.Context, conn *dbus.Conn) (string, error) {
	obj := conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus")
	for _, name := range WatcherNames {
		var owned bool
		if err := obj.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, name).Store(&owned); err != nil {
			return "", fmt.Errorf("NameHasOwner(%s): %w", name, err)
		}
		if owned {
			return name, nil
		}
	}
	return "", nil
}

func watcherProperty(ctx context.Context, conn *dbus.Conn, watcher, property string, out any) error {
	ifaces := []string{watcher}
	for _, fallback := range []string{"org.kde.StatusNotifierWatcher", "org.freedesktop.StatusNotifierWatcher"} {
		if fallback != watcher {
			ifaces = append(ifaces, fallback)
		}
	}
	var lastErr error
	for _, iface := range ifaces {
		err := conn.Object(watcher, "/StatusNotifierWatcher").CallWithContext(
			ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, property,
		).Store(out)
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return lastErr
}

func hostRegistered(ctx context.Context, conn *dbus.Conn, watcher string) (bool, error) {
	var host bool
	if err := watcherProperty(ctx, conn, watcher, "IsStatusNotifierHostRegistered", &host); err != nil {
		return false, fmt.Errorf("get IsStatusNotifierHostRegistered: %w", err)
	}
	return host, nil
}

func registeredItems(ctx context.Context, conn *dbus.Conn, watcher string) ([]string, error) {
	var items []string
	if err := watcherProperty(ctx, conn, watcher, "RegisteredStatusNotifierItems", &items); err != nil {
		return nil, fmt.Errorf("get RegisteredStatusNotifierItems: %w", err)
	}
	return items, nil
}

func itemRegistered(items []string, pid int) bool {
	needle := fmt.Sprintf("-%d-", pid)
	for _, item := range items {
		if contains(item, needle) {
			return true
		}
	}
	return false
}

func waitRegistered(ctx context.Context, conn *dbus.Conn, watcher string, pid int, timeout time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		items, err := registeredItems(waitCtx, conn, watcher)
		if err == nil && itemRegistered(items, pid) {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("the tray item for pid %d did not register within %s: %w", pid, timeout, waitCtx.Err())
		case <-ticker.C:
		}
	}
}

func contains(haystack, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// Notify sends one destination-free desktop notification.
func Notify(conn *dbus.Conn, summary, body string) error {
	return NotifyContext(context.Background(), conn, summary, body, false)
}

// NotifyContext is Notify with a caller-chosen bound so the tray's
// notification worker can never wait indefinitely on a rate-limited host.
// persistent asks the host to keep the alert until the user dismisses it.
func NotifyContext(ctx context.Context, conn *dbus.Conn, summary, body string, persistent bool) error {
	if conn == nil {
		return errors.New("no session bus")
	}
	var id uint32
	return conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(
		ctx, "org.freedesktop.Notifications.Notify", 0,
		"RouteLatch", uint32(0), "", summary, body,
		[]string{}, notificationHints(persistent), int32(-1),
	).Store(&id)
}

// notificationHints returns the D-Bus hints for one notification. A persistent
// pool alert is critical and never expires on its own; an ordinary result keeps
// today's quiet desktop-entry hint and lets the host dismiss it normally.
func notificationHints(persistent bool) map[string]dbus.Variant {
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("routelatch")}
	if persistent {
		hints["urgency"] = dbus.MakeVariant(byte(2))
		hints["expire_timeout"] = dbus.MakeVariant(int32(0))
	}
	return hints
}

// TrayRegistered verifies that this app's tray item is still registered with
// the current watcher using a bounded deadline.
func TrayRegistered(pid int) error {
	ctx, cancel := context.WithTimeout(context.Background(), trayProbeTimeout)
	defer cancel()
	return TrayRegisteredContext(ctx, pid)
}

// TrayRegisteredContext is the context-aware registration check. It closes
// over a fresh connection so it does not depend on the tray child's own bus
// handle.
func TrayRegisteredContext(ctx context.Context, pid int) error {
	conn, err := connectSessionBus(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	watcher, err := findWatcher(ctx, conn)
	if err != nil {
		return err
	}
	if watcher == "" {
		return errors.New("no StatusNotifierWatcher")
	}
	items, err := registeredItems(ctx, conn, watcher)
	if err != nil {
		return err
	}
	if !itemRegistered(items, pid) {
		return fmt.Errorf("tray item for pid %d is not registered", pid)
	}
	return nil
}

// TrayOptions configures the standalone tray child.
type TrayOptions struct {
	ControlFD int
	// EventFD is the inherited supervisor->tray lifecycle pipe. The tray
	// adapter reads `restarting`/`ready` from it; readiness is only published
	// to the controller after both events arrive in order.
	EventFD     int
	ParentFD    int
	ExpectedPID int
	// Socket is the canonical management socket from store.Paths. The tray is
	// a thin client on it and never reads configuration or state directly.
	Socket  string
	DataDir string
	LogPath string
	// ReadyWait bounds the registration check before `ready` is sent.
	ReadyWait time.Duration
}

// RunTray is the tray child: one StatusNotifierItem driven by the trayui
// controller, a control pipe to the supervisor and the supervisor lifecycle
// event pipe. It never retries tray.New on a missing watcher; the supervisor
// restarts the process instead.
func RunTray(opts TrayOptions) error {
	if opts.ReadyWait <= 0 {
		opts.ReadyWait = 3 * time.Second
	}
	// The tray starts one child of its own (the Terminal menu); the inherited
	// supervisor descriptors must not survive that exec or a still-running
	// terminal would keep the supervisor pipes open.
	sealInheritedDescriptors(opts)
	lifecycle, err := newTrayLifecycle(opts.ControlFD, opts.EventFD)
	if err != nil {
		return internalFailure("app.tray", "the tray descriptors are invalid", err)
	}
	defer lifecycle.Close()

	parentGone, err := watchParent(opts.ParentFD, opts.ExpectedPID)
	if err != nil {
		_ = lifecycle.Send("error parent_watch_failed")
		return internalFailure("app.tray", "cannot watch the supervisor pidfd", err)
	}
	select {
	case <-parentGone:
		return nil
	default:
	}

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		_ = lifecycle.Send("error tray_unavailable")
		return unsupportedTray(err)
	}
	defer conn.Close()
	watcher, err := findWatcher(context.Background(), conn)
	if err != nil || watcher == "" {
		_ = lifecycle.Send("error tray_unavailable")
		return unsupportedTray(firstErr(err, errors.New("no StatusNotifierWatcher")))
	}
	host, err := hostRegistered(context.Background(), conn, watcher)
	if err != nil || !host {
		_ = lifecycle.Send("error tray_unavailable")
		return unsupportedTray(firstErr(err, errors.New("no StatusNotifierHost")))
	}

	notifier := newTrayNotifier(func(ctx context.Context, title, body string, persistent bool) error {
		return NotifyContext(ctx, conn, title, body, persistent)
	})
	defer notifier.Close()

	ctl, err := trayui.New(trayui.Options{
		Caller:        &control.Client{Path: opts.Socket},
		Lifecycle:     lifecycle,
		Notifier:      notifier,
		Autostart:     trayAutostartManager(),
		Terminal:      newTrayTerminal(opts.DataDir),
		Paths:         trayui.Paths{Socket: opts.Socket, Log: opts.LogPath},
		CustomDataDir: opts.DataDir != "",
	})
	if err != nil {
		_ = lifecycle.Send("error tray_menu_failed")
		return internalFailure("app.tray", "cannot create the tray controller", err)
	}
	defer ctl.Close()

	// The backend closure resolves a D-Bus click through the runner's stable
	// key map; Runner.Click performs Binder.Lookup and enqueues the action
	// without waiting for management work in the D-Bus handler.
	var runner *trayui.Runner
	backend := newTrayBackend(func(key string) error {
		if runner == nil {
			return nil
		}
		if err := runner.Click(key); err != nil {
			trayLogf("tray: click rejected: %v", err)
		}
		return nil
	})
	runner, err = trayui.NewRunner(ctl, trayui.RunnerOptions{Backend: backend, Logf: trayLogf})
	if err != nil {
		_ = lifecycle.Send("error tray_menu_failed")
		return internalFailure("app.tray", "cannot create the tray runner", err)
	}
	if err := runner.Start(context.Background()); err != nil {
		if errors.Is(err, errTrayUnavailable) {
			_ = lifecycle.Send("error tray_unavailable")
			return unsupportedTray(err)
		}
		_ = lifecycle.Send("error tray_menu_failed")
		return internalFailure("app.tray", "cannot render the tray menu", err)
	}
	defer runner.Stop()

	register := func() error {
		return waitRegistered(context.Background(), conn, watcher, os.Getpid(), opts.ReadyWait)
	}
	if err := announceTrayReady(register, lifecycle.Send); err != nil {
		return internalFailure("app.tray", "the tray item did not register", err)
	}
	trayLogf("tray ready pid=%d", os.Getpid())

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)

	monitor := time.NewTicker(2 * time.Second)
	defer monitor.Stop()
	for {
		select {
		case <-parentGone:
			return nil
		case <-sigCh:
			return nil
		case <-monitor.C:
			watcher, err := findWatcher(context.Background(), conn)
			if err != nil || watcher == "" {
				_ = lifecycle.Send("lost")
				return &Failure{Exit: 3, Kind: contract.Internal, Op: "app.tray", Message: "the StatusNotifierWatcher disappeared"}
			}
			host, err := hostRegistered(context.Background(), conn, watcher)
			if err != nil || !host {
				_ = lifecycle.Send("lost")
				return &Failure{Exit: 3, Kind: contract.Internal, Op: "app.tray", Message: "the StatusNotifierHost disappeared"}
			}
			items, err := registeredItems(context.Background(), conn, watcher)
			if err != nil || !itemRegistered(items, os.Getpid()) {
				_ = lifecycle.Send("lost")
				return &Failure{Exit: 3, Kind: contract.Internal, Op: "app.tray", Message: "the tray item is no longer registered"}
			}
		}
	}
}

// sealInheritedDescriptors marks the supervisor descriptors inherited by the
// tray as close-on-exec. They are for this process only; a terminal emulator
// started later must not inherit the control or lifecycle pipe write ends.
func sealInheritedDescriptors(opts TrayOptions) {
	for _, fd := range []int{opts.ParentFD, opts.ControlFD, opts.EventFD} {
		if fd >= 3 {
			unix.CloseOnExec(fd)
		}
	}
}

// announceTrayReady publishes `ready` only after registration succeeded. A
// registration failure reports its documented reason and never claims
// readiness; a failed ready write is returned so the supervisor sees a dead
// child instead of a silently unready one.
func announceTrayReady(register func() error, send func(string) error) error {
	if err := register(); err != nil {
		_ = send("error tray_registration_failed")
		return err
	}
	return send("ready")
}

// trayLogf writes one sanitized operational line to the supervisor log. Menu
// labels and targets are never passed here (docs/contracts.md §7.3).
func trayLogf(format string, args ...any) {
	msg := control.SanitizeTerminal(fmt.Sprintf(format, args...))
	fmt.Fprintf(os.Stderr, "%s app.tray: %s\n", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), msg)
}

// watchParent returns a channel that closes when the supervisor pidfd becomes
// readable. Without an inherited pidfd it falls back to the current parent,
// but app mode always supplies one.
func watchParent(fd, expected int) (<-chan struct{}, error) {
	gone := make(chan struct{})
	if fd >= 3 {
		f := os.NewFile(uintptr(fd), "supervisor-pidfd")
		if f == nil {
			return nil, errors.New("invalid supervisor pidfd")
		}
		go func() {
			defer f.Close()
			poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			for {
				n, err := unix.Poll(poll, -1)
				if err == unix.EINTR {
					continue
				}
				if err != nil || n > 0 {
					close(gone)
					return
				}
			}
		}()
		return gone, nil
	}
	ppid := os.Getppid()
	if ppid <= 1 || (expected > 0 && ppid != expected) {
		close(gone)
		return gone, nil
	}
	fd, err := unix.PidfdOpen(ppid, 0)
	if err != nil {
		return nil, err
	}
	return watchParent(fd, expected)
}

func firstErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// traySize is the fixed 22px StatusNotifier pixmap, and trayCornerRadius is the
// rounded-square body radius that mirrors packaging/routelatch.svg.
const (
	traySize         = 22
	trayCornerRadius = 5
)

// trayStatusIcon draws the 22px status icon for one semantic tray state. The
// icon has three independent layers (D50): the rounded-square body colour and
// inner mark are the engine lifecycle, with the routing mode coloring a ready
// body; the bottom-right badge is the TUN layer; the top-right badge is the
// desktop proxy; the top-left badge is the persistent pool alert. The body is a
// rounded square with the same route motif as the desktop-entry icon; the ready
// route stays clear of the three fixed badge corners. The badge positions and
// shapes are fixed so they cannot be confused with each other
// (docs/contracts.md §10.2, D29, D48, D50).
func trayStatusIcon(t trayui.Tray) image.Image {
	type iconStyle struct {
		fill color.RGBA
	}
	styles := map[string]iconStyle{
		"ready":       {color.RGBA{R: 0x2f, G: 0x81, B: 0xf7, A: 0xff}},
		"starting":    {color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff}},
		"loading":     {color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff}},
		"stopped":     {color.RGBA{R: 0xd2, G: 0x99, B: 0x22, A: 0xff}},
		"restarting":  {color.RGBA{R: 0x39, G: 0xc5, B: 0xcf, A: 0xff}},
		"unavailable": {color.RGBA{R: 0xf8, G: 0x51, B: 0x49, A: 0xff}},
	}
	state := t.Icon
	style, ok := styles[state]
	if !ok {
		style = styles["loading"]
	}
	if state == "ready" {
		style = iconStyle{fill: routingModeFill(t.Mode)}
	}
	img := image.NewRGBA(image.Rect(0, 0, traySize, traySize))
	white := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	fillRoundedSquare(img, style.fill)
	switch state {
	case "ready":
		drawRouteMark(img, white)
	case "starting", "loading":
		for y := 9; y < 13; y++ {
			for x := 7; x < 15; x++ {
				img.Set(x, y, white)
			}
		}
	case "stopped":
		for y := 12; y < 14; y++ {
			for x := 7; x < 15; x++ {
				img.Set(x, y, white)
			}
		}
	case "restarting":
		for y := 7; y < 15; y++ {
			for x := 8; x < 12; x++ {
				img.Set(x, y, white)
			}
		}
		img.Set(6, 9, white)
		img.Set(13, 9, white)
	case "unavailable":
		for i := 0; i < 8; i++ {
			img.Set(7+i, 7+i, white)
			img.Set(14-i, 7+i, white)
		}
	}
	drawPoolAlertBadge(img, t.PoolAlert, white)
	drawDesktopBadge(img, t.Desktop, white)
	drawTunBadge(img, t.Tun, white)
	return img
}

// fillRoundedSquare paints the 22px body. A 5px radius matches the 28px radius
// of the 128px desktop icon at this scale, so the tray and application icon
// read as the same mark.
func fillRoundedSquare(img *image.RGBA, fill color.RGBA) {
	for y := 0; y < traySize; y++ {
		for x := 0; x < traySize; x++ {
			cx, cy := x, y
			if cx < trayCornerRadius {
				cx = trayCornerRadius
			}
			if cx > traySize-1-trayCornerRadius {
				cx = traySize - 1 - trayCornerRadius
			}
			if cy < trayCornerRadius {
				cy = trayCornerRadius
			}
			if cy > traySize-1-trayCornerRadius {
				cy = traySize - 1 - trayCornerRadius
			}
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= trayCornerRadius*trayCornerRadius {
				img.Set(x, y, fill)
			}
		}
	}
}

// drawRouteMark paints the compact route used for the ready state: two stops
// joined by a stepped path, the same motif as the desktop icon. It occupies the
// lower-left/centre so the three fixed status badges (top-left, top-right,
// bottom-right) never sit on top of it.
func drawRouteMark(img *image.RGBA, white color.RGBA) {
	fillTrayRect(img, 5, 13, 8, 14, white)
	fillTrayRect(img, 7, 9, 8, 14, white)
	fillTrayRect(img, 7, 9, 11, 10, white)
	fillTrayDisc(img, 5, 14, 2, white)
	fillTrayDisc(img, 11, 9, 2, white)
}

func fillTrayRect(img *image.RGBA, x0, y0, x1, y1 int, fill color.RGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			img.Set(x, y, fill)
		}
	}
}

func fillTrayDisc(img *image.RGBA, cx, cy, r int, fill color.RGBA) {
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				img.Set(x, y, fill)
			}
		}
	}
}

// routingModeFill is the ready-state body colour. An unknown or empty mode
// keeps the long-standing ready blue; all-proxy purple and all-direct grey are
// deliberately distinct from the lifecycle colours (restarting is cyan).
func routingModeFill(mode string) color.RGBA {
	switch mode {
	case "all-proxy":
		return color.RGBA{R: 0xa3, G: 0x71, B: 0xf7, A: 0xff}
	case "all-direct":
		return color.RGBA{R: 0x6e, G: 0x76, B: 0x81, A: 0xff}
	default:
		return color.RGBA{R: 0x2f, G: 0x81, B: 0xf7, A: 0xff}
	}
}

// drawDesktopBadge paints the fixed top-right desktop-proxy badge: filled white
// for an applied proxy, a hollow grey ring for off, and an orange "!" for a
// conflict or failed read. A thin dark halo is drawn behind every state so the
// badge stays legible on every body colour, including all-direct grey where the
// hollow ring would otherwise disappear. No token (unsupported/unknown) leaves
// the icon unchanged, so absence is distinguishable from off (D50).
func drawDesktopBadge(img *image.RGBA, desktop string, white color.RGBA) {
	const cx, cy, r = 17, 5, 4
	inside := func(x, y, radius int) bool {
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= radius*radius
	}
	fillCircle := func(radius int, fill color.RGBA) {
		for y := cy - radius; y <= cy+radius; y++ {
			for x := cx - radius; x <= cx+radius; x++ {
				if inside(x, y, radius) {
					img.Set(x, y, fill)
				}
			}
		}
	}
	switch desktop {
	case "on", "conflict", "off":
		fillCircle(r+1, color.RGBA{R: 0x1f, G: 0x23, B: 0x28, A: 0xff})
	default:
		return
	}
	switch desktop {
	case "on":
		fillCircle(r, color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff})
	case "conflict":
		fillCircle(r, color.RGBA{R: 0xdb, G: 0x6d, B: 0x28, A: 0xff})
		for _, y := range []int{cy - 2, cy - 1, cy + 1} {
			img.Set(cx, y, white)
		}
	case "off":
		ring := color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff}
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				dx, dy := x-cx, y-cy
				if d := dx*dx + dy*dy; d <= r*r && d >= (r-1)*(r-1) {
					img.Set(x, y, ring)
				}
			}
		}
	}
}

// drawPoolAlertBadge paints a fixed top-left amber badge while the pool has no
// usable exit. It is separate in position and colour from the engine fill and
// the bottom-right TUN badge: the engine may be healthy while only the pool
// path has no exit, so the engine artwork must not be replaced.
func drawPoolAlertBadge(img *image.RGBA, active bool, white color.RGBA) {
	if !active {
		return
	}
	const cx, cy, r = 5, 5, 4
	fill := color.RGBA{R: 0xc8, G: 0x8a, B: 0x04, A: 0xff}
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				img.Set(x, y, fill)
			}
		}
	}
	// A white exclamation mark keeps the badge distinct from the TUN marks.
	img.Set(cx, cy-2, white)
	img.Set(cx, cy-1, white)
	img.Set(cx, cy+1, white)
}

// drawTunBadge paints the fixed bottom-right coverage badge. "off" is a hollow
// ring so an explicitly disabled layer stays visible but quiet; no token (an
// engine that does not report TUN) leaves the engine artwork unchanged.
func drawTunBadge(img *image.RGBA, tun string, white color.RGBA) {
	const cx, cy, r = 17, 17, 4
	inside := func(x, y, radius int) bool {
		dx, dy := x-cx, y-cy
		return dx*dx+dy*dy <= radius*radius
	}
	switch tun {
	case "on":
		fill := color.RGBA{R: 0x2e, G: 0xa0, B: 0x43, A: 0xff}
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				if inside(x, y, r) {
					img.Set(x, y, fill)
				}
			}
		}
	case "error":
		fill := color.RGBA{R: 0xdb, G: 0x6d, B: 0x28, A: 0xff}
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				if inside(x, y, r) {
					img.Set(x, y, fill)
				}
			}
		}
		for _, y := range []int{cy - 2, cy - 1, cy + 1} {
			img.Set(cx, y, white)
		}
	case "pending":
		fill := color.RGBA{R: 0x58, G: 0xa6, B: 0xff, A: 0xff}
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				if inside(x, y, r) {
					img.Set(x, y, fill)
				}
			}
		}
		img.Set(cx-1, cy, white)
		img.Set(cx, cy, white)
		img.Set(cx+1, cy, white)
	case "off":
		ring := color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff}
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				dx, dy := x-cx, y-cy
				if d := dx*dx + dy*dy; d <= r*r && d >= (r-1)*(r-1) {
					img.Set(x, y, ring)
				}
			}
		}
	}
}

// TrayOptionsFromEnv is the hidden command's environment contract.
func TrayOptionsFromEnv() (TrayOptions, error) {
	control, err := strconv.Atoi(os.Getenv("ROUTELATCH_TRAY_CONTROL_FD"))
	if err != nil || control < 3 {
		return TrayOptions{}, fmt.Errorf("invalid ROUTELATCH_TRAY_CONTROL_FD")
	}
	parent, err := strconv.Atoi(os.Getenv("ROUTELATCH_TRAY_PARENT_PIDFD"))
	if err != nil || parent < 3 {
		return TrayOptions{}, fmt.Errorf("invalid ROUTELATCH_TRAY_PARENT_PIDFD")
	}
	expected, _ := strconv.Atoi(os.Getenv("ROUTELATCH_PARENT_PID"))
	event := 0
	if raw := os.Getenv("ROUTELATCH_TRAY_EVENT_FD"); raw != "" {
		event, err = strconv.Atoi(raw)
		if err != nil || event < 3 {
			return TrayOptions{}, fmt.Errorf("invalid ROUTELATCH_TRAY_EVENT_FD")
		}
	}
	socket := os.Getenv("ROUTELATCH_TRAY_SOCKET")
	if socket == "" || !filepath.IsAbs(socket) {
		return TrayOptions{}, fmt.Errorf("invalid ROUTELATCH_TRAY_SOCKET")
	}
	return TrayOptions{
		ControlFD: control, EventFD: event, ParentFD: parent, ExpectedPID: expected,
		Socket: socket, DataDir: os.Getenv("ROUTELATCH_DATA_DIR"),
		LogPath: os.Getenv("ROUTELATCH_LOG_PATH"),
	}, nil
}

// ParentWatchFromEnv arms the headless engine's parent-death watchdog. It
// returns a cancel function that stops the watcher and whether this process is
// the app supervisor's own engine child. That exception is not granted from an
// environment marker alone: the inherited pidfd must name this process's real
// parent, and that parent must equal ROUTELATCH_PARENT_PID. A stale or forged
// marker therefore stays an ordinary headless engine.
func ParentWatchFromEnv() (context.Context, context.CancelFunc, bool, error) {
	fdRaw := os.Getenv("ROUTELATCH_PARENT_PIDFD")
	if fdRaw == "" {
		return nil, nil, false, nil
	}
	fd, err := strconv.Atoi(fdRaw)
	if err != nil || fd < 3 {
		return nil, nil, false, fmt.Errorf("invalid ROUTELATCH_PARENT_PIDFD")
	}
	expected := 0
	if expectedRaw := os.Getenv("ROUTELATCH_PARENT_PID"); expectedRaw != "" {
		expected, err = strconv.Atoi(expectedRaw)
		if err != nil || expected <= 1 {
			return nil, nil, false, fmt.Errorf("invalid ROUTELATCH_PARENT_PID")
		}
		// A readable fdinfo target that differs from the advertised parent is
		// a forged/stale inherited descriptor: ignore it entirely. If the
		// supervisor already died, the pidfd still names it, so arming the
		// watch below makes this child exit instead of orphaning it.
		if target := pidfdTargetPID(fd); target != 0 && target != expected {
			return nil, nil, false, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		defer cancel()
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			n, err := unix.Poll(fds, -1)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n > 0 {
				return
			}
		}
	}()
	supervised := os.Getenv("ROUTELATCH_APP_ENGINE") == "1" && expected > 1 && os.Getppid() == expected
	return ctx, cancel, supervised, nil
}

// pidfdTargetPID reads the pid a pidfd was opened on from /proc fdinfo. It
// returns 0 when the descriptor is not a pidfd or cannot be inspected, which
// keeps the caller on the conservative (non-supervised) path.
func pidfdTargetPID(fd int) int {
	raw, err := os.ReadFile(fmt.Sprintf("%s/self/fdinfo/%d", procRoot, fd))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "Pid:") {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Pid:")))
		if err != nil || pid <= 1 {
			return 0
		}
		return pid
	}
	return 0
}
