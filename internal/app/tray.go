package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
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
// Actionable proposal notifications use notifyWithActionsContext instead.
func NotifyContext(ctx context.Context, conn *dbus.Conn, summary, body string, persistent bool) error {
	_, err := notifyWithActionsContext(ctx, conn, summary, body, persistent, false, nil)
	return err
}

// NotifyButton is one D-Bus action button: an opaque key chosen by this
// process and an already-sanitized label. The key is never parsed from text.
type NotifyButton struct {
	Key   string
	Label string
}

// notifyWithActionsContext sends one notification and returns the host's
// notification id so the caller can bind button keys to the exact action and
// proposal target until ActionInvoked or NotificationClosed.
func notifyWithActionsContext(ctx context.Context, conn *dbus.Conn, summary, body string, persistent, transient bool, buttons []NotifyButton) (uint32, error) {
	if conn == nil {
		return 0, errors.New("no session bus")
	}
	actions := notificationActionPairs(buttons)
	var id uint32
	err := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(
		ctx, "org.freedesktop.Notifications.Notify", 0,
		"RouteLatch", uint32(0), "", summary, body,
		actions, notificationHints(persistent, transient), int32(-1),
	).Store(&id)
	return id, err
}

// proposalNotificationTransient marks only new-proposal notifications as
// transient, even when action dispatch is unavailable and no buttons attach.
func proposalNotificationTransient(note trayui.Notification) bool {
	return !note.Persistent && len(note.Actions) > 0
}

// notificationActionPairs builds the D-Bus action array: alternating opaque
// key and label strings, as required by the notification protocol.
func notificationActionPairs(buttons []NotifyButton) []string {
	actions := make([]string, 0, len(buttons)*2)
	for _, b := range buttons {
		actions = append(actions, b.Key, b.Label)
	}
	return actions
}

// notificationHints returns the D-Bus hints for one notification. A persistent
// pool alert is critical and never expires on its own; an ordinary result keeps
// today's quiet desktop-entry hint and lets the host dismiss it normally. Only
// new-proposal notifications ask the host to treat them as transient so a
// compliant daemon discards them instead of keeping them in history.
func notificationHints(persistent, transient bool) map[string]dbus.Variant {
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("routelatch")}
	if transient {
		hints["transient"] = dbus.MakeVariant(true)
	}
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
	// StatePath is the exact canonical state.json path from store.Paths. It is
	// used only to derive the restore picker StartDir and is never displayed.
	StatePath string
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
	// The tray starts child processes of its own (the Terminal menu, native
	// dialogs and pkexec); the inherited supervisor descriptors must not survive
	// those execs or a still-running helper would keep the supervisor pipes open.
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

	var runner *trayui.Runner
	var dispatcher *notificationActionDispatcher
	if d, err := newNotificationActionDispatcher(conn, func(action trayui.Action, target trayui.Target) {
		if runner == nil {
			return
		}
		if err := runner.ClickAction(action, target); err != nil {
			trayLogf("tray: notification action %s rejected: %s", action.String(), err)
		}
	}); err != nil {
		trayLogf("tray: notification actions unavailable")
	} else {
		dispatcher = d
	}
	if dispatcher != nil {
		defer dispatcher.Close()
	}

	notifier := newTrayActionNotifier(func(ctx context.Context, note trayui.Notification) (uint32, error) {
		var buttons []NotifyButton
		var registered []trayui.NotificationAction
		if dispatcher != nil && len(note.Actions) > 0 {
			buttons = make([]NotifyButton, 0, len(note.Actions))
			registered = make([]trayui.NotificationAction, 0, len(note.Actions))
			for i, action := range note.Actions {
				buttons = append(buttons, NotifyButton{Key: strconv.Itoa(i), Label: action.Label})
				registered = append(registered, action)
			}
		}
		send := func() (uint32, error) {
			return notifyWithActionsContext(ctx, conn, note.Title, note.Body, note.Persistent, proposalNotificationTransient(note), buttons)
		}
		if dispatcher != nil && len(registered) > 0 {
			return dispatcher.sendAndRegister(send, registered)
		}
		return send()
	})
	defer notifier.Close()

	ctl, err := trayui.New(trayui.Options{
		Caller:        &control.Client{Path: opts.Socket},
		Lifecycle:     lifecycle,
		Notifier:      notifier,
		Autostart:     trayAutostartManager(),
		Terminal:      newTrayTerminal(opts.DataDir),
		Dialog:        newTrayDialog(),
		Admin:         newTrayAdmin(),
		Paths:         trayui.Paths{Socket: opts.Socket, Log: opts.LogPath},
		StatePath:     opts.StatePath,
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
// tray as close-on-exec. They are for this process only; a terminal emulator,
// native dialog or authorization helper started later must not inherit the
// control or lifecycle pipe write ends.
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

// traySize is the logical 22px panel size. StatusNotifierItem delivers the
// artwork at trayPixmapSizes, so a HiDPI or larger panel picks a native render
// instead of upscaling the 22px bitmap (user decision 2026-12-08). The artwork
// itself is the 128px application icon (packaging/routelatch.svg); every
// resolution is rendered from that geometry on a supersampled grid.
const (
	traySize        = 22
	traySupersample = 8
	// A larger canvas already has more device pixels per icon unit, so 4x
	// supersampling keeps the edges smooth with less work.
	trayLargeSupersample = 4
	// Up to this physical size the artwork uses an optical variant with a
	// bolder route and badge marks. At 22-33px the SVG's 12/128 route stroke
	// is only 2.1-3.1px wide, so antialiasing leaves it without a solid core
	// and the panel icon looks washed out; above it the same geometry has
	// enough pixels and keeps the SVG's exact shape.
	trayOpticalMaxSize = 33
	// Optical route geometry in the SVG's 128-unit space.
	trayStrokeWidth = 12.0
	trayStopRadius  = 11.0
	trayBoldStroke  = 15.0
	trayBoldStop    = 12.5
	// Badge bar half-width in 22px units (the ring uses twice this).
	trayMarkHalf     = 0.5
	trayBoldMarkHalf = 0.75
)

// trayPixmapSizes are the resolutions sent in the IconPixmap array, smallest
// logical size first. They cover the default 22px panel icon at the usual
// scale factors (1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4), so the host can pick an
// exact physical render instead of resampling a much larger one. Qt picks the
// smallest pixmap whose area covers the requested physical size; a missing step
// forces a soft rescale (44px to 28px on a 1.25x panel). 22 stays first so a
// host that only reads the first entry keeps the previous logical size.
var trayPixmapSizes = [...]int{22, 28, 33, 39, 44, 55, 66, 88}

// trayStatusIcon renders the logical 22px icon for tests and callers that do
// not need the HiDPI variants.
func trayStatusIcon(t trayui.Tray) image.Image {
	return trayStatusIconAt(t, traySize)
}

// trayStatusPixmaps renders every resolution the StatusNotifier host may
// choose from. Sending one 22px bitmap forced scaled panels to blur it.
func trayStatusPixmaps(t trayui.Tray) []image.Image {
	pixmaps := make([]image.Image, 0, len(trayPixmapSizes))
	for _, size := range trayPixmapSizes {
		pixmaps = append(pixmaps, trayStatusIconAt(t, size))
	}
	return pixmaps
}

// trayStatusIconAt draws the application icon at size px: the same rounded
// body and two-stop route as packaging/routelatch.svg, with the body colour
// carrying the engine lifecycle and the routing mode. Sizes up to
// trayOpticalMaxSize thicken the route and badge marks (D72); larger sizes keep
// the SVG's exact geometry. The route is not moved for the badges, so a desktop
// badge covers its upper stop (user decision 2026-12-01). The three
// independent badge layers are unchanged
// (D50): the bottom-right badge is the TUN layer; the top-right badge is the
// desktop proxy; the top-left badge is the persistent pool alert. Their
// positions are fixed so they cannot be confused with each other, and only the
// thin marks get the small-size optical thickness
// (docs/contracts.md §10.2, D29, D48, D50, D72).
func trayStatusIconAt(t trayui.Tray, size int) *image.RGBA {
	canvas := newTrayCanvas(size)
	canvas.appIcon(trayBodyFill(t))
	white := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	canvas.poolAlertBadge(t.PoolAlert, white)
	canvas.desktopBadge(t.Desktop, white)
	canvas.tunBadge(t.Tun, white)
	return canvas.finish()
}

// trayBodyFill maps the engine lifecycle and routing mode to the body colour.
func trayBodyFill(t trayui.Tray) color.RGBA {
	switch t.Icon {
	case "ready":
		return routingModeFill(t.Mode)
	case "stopped":
		return color.RGBA{R: 0xd2, G: 0x99, B: 0x22, A: 0xff}
	case "restarting":
		return color.RGBA{R: 0x39, G: 0xc5, B: 0xcf, A: 0xff}
	case "unavailable":
		return color.RGBA{R: 0xf8, G: 0x51, B: 0x49, A: 0xff}
	default: // starting, loading and unknown states keep the grey artwork.
		return color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff}
	}
}

// trayCanvas is one icon render. Shapes are evaluated on a supersampled grid
// and box-filtered down, so every resolution gets smooth vector edges and
// badges are anti-aliased instead of pixel-stepped.
type trayCanvas struct {
	img  *image.RGBA
	size int
	ss   int
	// bold selects the optical variant for small physical sizes.
	bold bool
}

func newTrayCanvas(size int) trayCanvas {
	ss := traySupersample
	if size > traySize {
		ss = trayLargeSupersample
	}
	return trayCanvas{
		img:  image.NewRGBA(image.Rect(0, 0, size*ss, size*ss)),
		size: size,
		ss:   ss,
		bold: size <= trayOpticalMaxSize,
	}
}

// paint fills one shape. The predicate receives the centre of each subpixel in
// final-icon coordinates.
func (c trayCanvas) paint(inside func(x, y float64) bool, fill color.RGBA) {
	bounds := c.img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if inside((float64(x)+0.5)/float64(c.ss), (float64(y)+0.5)/float64(c.ss)) {
				c.img.SetRGBA(x, y, fill)
			}
		}
	}
}

// u scales the fixed 22px badge layout to this canvas.
func (c trayCanvas) u(v float64) float64 { return v * float64(c.size) / traySize }

func (c trayCanvas) circle(cx, cy, r float64, fill color.RGBA) {
	c.paint(func(x, y float64) bool {
		return math.Hypot(x-c.u(cx), y-c.u(cy)) <= c.u(r)
	}, fill)
}

func (c trayCanvas) ring(cx, cy, r, width float64, fill color.RGBA) {
	mid, half := c.u(r-width/2), c.u(width/2)
	c.paint(func(x, y float64) bool {
		return math.Abs(math.Hypot(x-c.u(cx), y-c.u(cy))-mid) <= half
	}, fill)
}

// rect paints a block in the 22px badge layout, so the small state marks stay
// crisp at every resolution while the badge circles are anti-aliased.
func (c trayCanvas) rect(x0, y0, x1, y1 float64, fill color.RGBA) {
	c.paint(func(x, y float64) bool {
		return x >= c.u(x0) && x <= c.u(x1) && y >= c.u(y0) && y <= c.u(y1)
	}, fill)
}

// appIcon paints packaging/routelatch.svg. Coordinates are the SVG's 128-unit
// space scaled to this canvas, which keeps the route's arc and round caps
// crisp without hand-tuned pixels.
func (c trayCanvas) appIcon(fill color.RGBA) {
	s := float64(c.size) / 128.0
	white := color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	c.paint(func(x, y float64) bool {
		return trayRoundedRect(x, y, 0, 0, float64(c.size), float64(c.size), 28*s)
	}, fill)

	px := func(v float64) float64 { return v * s }
	stroke, stop := trayStrokeWidth, trayStopRadius
	if c.bold {
		stroke, stop = trayBoldStroke, trayBoldStop
	}
	half := stroke / 2 * s
	// M32 94h20 a12 12 0 0 0 12-12 V70 a12 12 0 0 1 12-12 h20,
	// stroke-width 12 with round caps/joins, plus the two r=11 stops. The
	// optical variant thickens the same path for small physical sizes.
	c.paint(func(x, y float64) bool {
		return traySegmentDistance(x, y, px(32), px(94), px(52), px(94)) <= half
	}, white)
	c.paint(func(x, y float64) bool {
		return trayArcDistance(x, y, px(52), px(82), 12*s, 0, math.Pi/2) <= half
	}, white)
	c.paint(func(x, y float64) bool {
		return traySegmentDistance(x, y, px(64), px(82), px(64), px(70)) <= half
	}, white)
	c.paint(func(x, y float64) bool {
		return trayArcDistance(x, y, px(76), px(70), 12*s, math.Pi, 1.5*math.Pi) <= half
	}, white)
	c.paint(func(x, y float64) bool {
		return traySegmentDistance(x, y, px(76), px(58), px(96), px(58)) <= half
	}, white)
	c.paint(func(x, y float64) bool {
		return math.Hypot(x-px(32), y-px(94)) <= stop*s
	}, white)
	c.paint(func(x, y float64) bool {
		return math.Hypot(x-px(96), y-px(58)) <= stop*s
	}, white)
}

// finish box-filters the supersampled canvas with premultiplied alpha so
// transparent corners and anti-aliased edges composite correctly.
func (c trayCanvas) finish() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, c.size, c.size))
	samples := c.ss * c.ss
	for y := 0; y < c.size; y++ {
		for x := 0; x < c.size; x++ {
			var r, g, b, a int
			for sy := 0; sy < c.ss; sy++ {
				for sx := 0; sx < c.ss; sx++ {
					px := c.img.RGBAAt(x*c.ss+sx, y*c.ss+sy)
					r += int(px.R) * int(px.A)
					g += int(px.G) * int(px.A)
					b += int(px.B) * int(px.A)
					a += int(px.A)
				}
			}
			if a == 0 {
				continue
			}
			// image.RGBA stores premultiplied values: the box filter of the
			// coverage-weighted samples already is that average, so dividing
			// by the coverage again would leave the edge colours un-premultiplied.
			out.SetRGBA(x, y, color.RGBA{
				R: uint8(r / samples / 255),
				G: uint8(g / samples / 255),
				B: uint8(b / samples / 255),
				A: uint8(a / samples),
			})
		}
	}
	return out
}

func trayRoundedRect(px, py, x0, y0, x1, y1, r float64) bool {
	cx := math.Max(x0+r, math.Min(px, x1-r))
	cy := math.Max(y0+r, math.Min(py, y1-r))
	dx, dy := px-cx, py-cy
	return dx*dx+dy*dy <= r*r
}

// traySegmentDistance is the distance from a point to a line segment, which
// gives a round-capped stroke when compared against the half stroke width.
func traySegmentDistance(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	length := dx*dx + dy*dy
	t := 0.0
	if length > 0 {
		t = ((px-ax)*dx + (py-ay)*dy) / length
		t = math.Max(0, math.Min(1, t))
	}
	return math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
}

// trayArcDistance is the distance from a point to a circular arc between a0
// and a1, including the round end caps.
func trayArcDistance(px, py, cx, cy, r, a0, a1 float64) float64 {
	angle := math.Atan2(py-cy, px-cx)
	if angle < a0 {
		angle += 2 * math.Pi
	}
	if angle >= a0 && angle <= a1 {
		return math.Abs(math.Hypot(px-cx, py-cy) - r)
	}
	return math.Min(math.Hypot(px-cx, py-cy), math.Min(
		math.Hypot(px-(cx+r*math.Cos(a0)), py-(cy+r*math.Sin(a0))),
		math.Hypot(px-(cx+r*math.Cos(a1)), py-(cy+r*math.Sin(a1)))))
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
func (c trayCanvas) desktopBadge(desktop string, white color.RGBA) {
	const cx, cy, r = 17.5, 5.5, 4.0
	switch desktop {
	case "on", "conflict", "off":
		c.circle(cx, cy, r+1, color.RGBA{R: 0x1f, G: 0x23, B: 0x28, A: 0xff})
	default:
		return
	}
	switch desktop {
	case "on":
		c.circle(cx, cy, r, color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff})
	case "conflict":
		c.circle(cx, cy, r, color.RGBA{R: 0xdb, G: 0x6d, B: 0x28, A: 0xff})
		c.exclamation(cx, cy, white)
	case "off":
		c.ring(cx, cy, r, 2*c.markHalf(), color.RGBA{R: 0x8b, G: 0x94, B: 0x9e, A: 0xff})
	}
}

// markHalf is the half width of a badge bar; small renders widen it so the
// mark keeps a solid core instead of dissolving into antialiasing.
func (c trayCanvas) markHalf() float64 {
	if c.bold {
		return trayBoldMarkHalf
	}
	return trayMarkHalf
}

// exclamation paints the shared "!" mark: a two-unit bar and a one-unit dot
// with the same gap as the original 22px pixel art.
func (c trayCanvas) exclamation(cx, cy float64, white color.RGBA) {
	w := c.markHalf()
	c.rect(cx-w, cy-2.5, cx+w, cy-0.5, white)
	c.rect(cx-w, cy+0.5, cx+w, cy+1.5, white)
}

// drawPoolAlertBadge paints a fixed top-left amber badge while the pool has no
// usable exit. It is separate in position and colour from the engine fill and
// the bottom-right TUN badge: the engine may be healthy while only the pool
// path has no exit, so the engine artwork must not be replaced.
func (c trayCanvas) poolAlertBadge(active bool, white color.RGBA) {
	if !active {
		return
	}
	const cx, cy, r = 5.5, 5.5, 4.0
	c.circle(cx, cy, r, color.RGBA{R: 0xc8, G: 0x8a, B: 0x04, A: 0xff})
	// A white exclamation mark keeps the badge distinct from the TUN marks.
	c.exclamation(cx, cy, white)
}

// drawTunBadge paints the fixed bottom-right coverage badge. "off" is a hollow
// ring so an explicitly disabled layer stays visible but quiet; no token (an
// engine that does not report TUN) leaves the engine artwork unchanged.
func (c trayCanvas) tunBadge(tun string, white color.RGBA) {
	const cx, cy, r = 17.5, 17.5, 4.0
	switch tun {
	case "on":
		c.circle(cx, cy, r, color.RGBA{R: 0x2e, G: 0xa0, B: 0x43, A: 0xff})
	case "error":
		c.circle(cx, cy, r, color.RGBA{R: 0xdb, G: 0x6d, B: 0x28, A: 0xff})
		c.exclamation(cx, cy, white)
	case "pending":
		c.circle(cx, cy, r, color.RGBA{R: 0x58, G: 0xa6, B: 0xff, A: 0xff})
		c.rect(cx-1.5, cy-c.markHalf(), cx+1.5, cy+c.markHalf(), white)
	case "off":
		c.ring(cx, cy, r, 2*c.markHalf(), color.RGBA{R: 0xf0, G: 0xf6, B: 0xfc, A: 0xff})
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
		LogPath: os.Getenv("ROUTELATCH_LOG_PATH"), StatePath: os.Getenv("ROUTELATCH_STATE_PATH"),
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
