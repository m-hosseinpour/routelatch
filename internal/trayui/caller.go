package trayui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"routelatch/internal/autostart"
	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// Caller is the management boundary. *control.Client satisfies it directly.
// The implementation is responsible for the protocol schema version and the
// per-operation deadlines; the controller adds only the short read deadline
// documented for polling (§7.3).
type Caller interface {
	Call(ctx context.Context, req control.Request) (contract.Envelope, error)
}

// The production adapters satisfy these boundaries by construction.
var (
	_ Caller           = (*control.Client)(nil)
	_ AutostartManager = (*autostart.Manager)(nil)
)

// Lifecycle is the supervisor boundary for the two process-level requests and
// the supervisor-to-tray events. An internal/app adapter implements it; the
// controller never restarts the engine in-process (D26/R-4).
//
// Quit and RestartEngine enqueue a bounded request and return without waiting
// for the engine. Restart success is only the restarting-then-ready event
// sequence in Events, never the return value.
type Lifecycle interface {
	Quit() error
	RestartEngine() error
	// Events is a bounded channel. The binder owns reading it and forwards
	// each value to HandleEvent; the supervisor side must never block on it.
	Events() <-chan LifecycleEvent
}

// LifecycleEventKind is the closed supervisor event set (§7.5).
type LifecycleEventKind int

const (
	LifecycleRestarting LifecycleEventKind = iota + 1
	LifecycleReady
)

func (k LifecycleEventKind) String() string {
	switch k {
	case LifecycleRestarting:
		return "restarting"
	case LifecycleReady:
		return "ready"
	default:
		return "unknown"
	}
}

// LifecycleEvent is one supervisor->tray event. No payload is needed: these
// are ordering signals, not business data.
type LifecycleEvent struct {
	Kind LifecycleEventKind
}

// NotificationAction is one optional button on a desktop notification. The
// action and target stay in the closed controller vocabulary; the D-Bus
// adapter maps them to opaque button keys and never parses labels for them.
type NotificationAction struct {
	Label  string
	Action Action
	Target Target
}

// Notification is already sanitized and bounded. Body never contains a
// destination, URL, credential or raw caller message, except the dedicated
// live new-proposal notification whose text is an in-memory display view
// (D87) and is never logged or persisted. Persistent marks the durable pool
// alert the host keeps until the user dismisses it; every other notification
// stays an ordinary, dismissible result.
type Notification struct {
	Title      string
	Body       string
	Persistent bool
	// Actions are the optional notification buttons. An empty slice keeps the
	// ordinary one-way result notification.
	Actions []NotificationAction
}

// Notifier receives completed action/job outcomes and one alert per new
// pending proposal. Polling and rejected clicks do not notify.
type Notifier interface {
	Notify(Notification)
}

// Terminal is the terminal-menu boundary. Open starts `<exe> [--data-dir
// <dir>] menu` in one allowlisted terminal emulator; the implementation owns
// the fixed allowlist and the explicit argv. There is no shell, no $TERMINAL
// lookup and no user text in that argv (docs/contracts.md §7.3).
//
// ManualCommand is the exact argv to show the user when Open reports
// ErrNoTerminal. It never carries a destination, URL or credential.
type Terminal interface {
	Open(ctx context.Context) error
	ManualCommand() string
}

// AutostartManager is the local XDG-autostart boundary. *autostart.Manager
// satisfies it; no management socket operation is involved.
type AutostartManager interface {
	Status(ctx context.Context) (autostart.Status, error)
	Enable(ctx context.Context) (autostart.Status, error)
	Disable(ctx context.Context) (autostart.Status, error)
}

// Errors returned by Trigger/Refresh. They are safe to show as short reasons;
// none contains caller text.
var (
	ErrUnavailable = errors.New("the engine is unavailable")
	ErrBusy        = errors.New("another job is already running")
	ErrBlocked     = errors.New("the action is not available in this state")
	ErrNoLifecycle = errors.New("the lifecycle channel is not configured")

	// ErrNoTerminal means none of the allowlisted terminals is on PATH; the
	// controller reports the exact manual command instead of starting a
	// shell or a hidden fallback. ErrTerminalUnavailable is any other launch
	// failure (a terminal exists but the process could not start).
	ErrNoTerminal          = errors.New("no supported terminal was found")
	ErrTerminalUnavailable = errors.New("the terminal could not be started")
)

// EnvelopeError is a management result with OK=false. It is deliberately
// distinct from a transport error: the server answered, but the operation did
// not succeed (for example a StateLocked or Timeout kind). Message is kept for
// callers that need the documented, already-sanitized text, but Error() only
// names the kind so a log line cannot carry a payload.
type EnvelopeError struct {
	Kind    contract.ErrorKind
	Message string
}

func (e *EnvelopeError) Error() string {
	return "management operation failed: " + string(e.Kind)
}

func asEnvelopeError(err error, target **EnvelopeError) bool {
	return errors.As(err, target)
}

func isUnavailable(err error) bool { return errors.Is(err, ErrUnavailable) }
func isCanceled(err error) bool {
	return errors.Is(err, context.Canceled)
}
func isTimeout(err error) bool { return errors.Is(err, context.DeadlineExceeded) }

// call sends one request and enforces the OK flag. Transport failures are
// wrapped with ErrUnavailable; an error envelope becomes *EnvelopeError.
func (c *Controller) call(ctx context.Context, req control.Request) (contract.Envelope, error) {
	env, err := c.opts.Caller.Call(ctx, req)
	if err != nil {
		return contract.Envelope{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if !env.OK {
		kind := contract.Internal
		message := ""
		if env.Error != nil {
			if env.Error.Kind != "" {
				kind = env.Error.Kind
			}
			message = SanitizeHeader(env.Error.Message)
		}
		return env, &EnvelopeError{Kind: kind, Message: message}
	}
	return env, nil
}

func (c *Controller) readContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, c.opts.CallTimeout)
}

func (c *Controller) actionContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, c.opts.ActionTimeout)
}

// ---------- refresh ----------

type coreLoad struct {
	engine     EngineState
	detail     string
	status     Status
	rules      []Rule
	bypass     []Rule
	pool       PoolView
	proposals  []Proposal
	rejections []Rejection
}

type statusLoad struct {
	engine EngineState
	detail string
	status Status
}

type listLoad struct {
	rules      []Rule
	bypass     []Rule
	pool       PoolView
	proposals  []Proposal
	rejections []Rejection
}

func unavailableCore(detail string) coreLoad {
	return coreLoad{engine: EngineUnavailable, detail: SanitizeLabel(detail)}
}

// loadStatus reads only `status`. The two-second poll uses this; lists have a
// separate slower cadence (§7.3).
func (c *Controller) loadStatus(ctx context.Context) (statusLoad, error) {
	readCtx, cancel := c.readContext(ctx)
	env, err := c.call(readCtx, control.Request{Op: control.OpStatus})
	cancel()
	if err != nil {
		return statusLoad{engine: EngineUnavailable, detail: SanitizeLabel(errorKindLabel(err))}, err
	}
	var statusData control.StatusData
	if err := decodeData(env, &statusData); err != nil {
		return statusLoad{engine: EngineUnavailable, detail: SanitizeLabel(errorKindLabel(err))}, err
	}
	out := statusLoad{status: statusFromData(statusData)}
	switch {
	case statusData.Mode == contract.ModeStopped:
		out.engine = EngineStopped
	case !statusData.Ready:
		out.engine = EngineStarting
	default:
		out.engine = EngineReady
	}
	return out, nil
}

// loadLists reads the list payloads. A status/list failure is the documented
// "engine unavailable" state; stale lists are never presented as current
// (§7.3).
func (c *Controller) loadLists(ctx context.Context) (listLoad, error) {
	readCtx, cancel := c.readContext(ctx)
	env, err := c.call(readCtx, control.Request{Op: control.OpRulesList})
	cancel()
	if err != nil {
		return listLoad{}, err
	}
	var rules control.RulesListData
	if err := decodeData(env, &rules); err != nil {
		return listLoad{}, err
	}
	readCtx, cancel = c.readContext(ctx)
	env, err = c.call(readCtx, control.Request{Op: control.OpBypassList})
	cancel()
	if err != nil {
		return listLoad{}, err
	}
	var bypass control.BypassListData
	if err := decodeData(env, &bypass); err != nil {
		return listLoad{}, err
	}
	pool, err := c.loadPool(ctx)
	if err != nil {
		return listLoad{}, err
	}
	readCtx, cancel = c.readContext(ctx)
	env, err = c.call(readCtx, control.Request{Op: control.OpProposalsList})
	cancel()
	if err != nil {
		return listLoad{}, err
	}
	var proposals control.ProposalsData
	if err := decodeData(env, &proposals); err != nil {
		return listLoad{}, err
	}
	return listLoad{
		rules: rulesFromData(rules), bypass: bypassFromData(bypass),
		pool: pool, proposals: proposalsFromData(proposals),
		rejections: rejectionsFromData(proposals),
	}, nil
}

// loadCore reads status and all list data for a full refresh.
func (c *Controller) loadCore(ctx context.Context) (coreLoad, error) {
	st, err := c.loadStatus(ctx)
	if err != nil {
		return unavailableCore(errorKindLabel(err)), err
	}
	lists, err := c.loadLists(ctx)
	if err != nil {
		return unavailableCore(errorKindLabel(err)), err
	}
	return coreLoad{
		engine: st.engine, detail: st.detail, status: st.status,
		rules: lists.rules, bypass: lists.bypass, pool: lists.pool, proposals: lists.proposals,
		rejections: lists.rejections,
	}, nil
}

// loadPool fetches every page the service has. The service's default is 100
// rows; the tray asks for 2000 per request so a fixture of a few hundred rows
// needs one round trip and larger pools still finish. Pagination for display
// is local and fixed at PageSize rows.
func (c *Controller) loadPool(ctx context.Context) (PoolView, error) {
	const fetchLimit = 2000
	var out PoolView
	for offset := 0; ; {
		readCtx, cancel := c.readContext(ctx)
		env, err := c.call(readCtx, control.Request{Op: control.OpPoolList, Limit: fetchLimit, Offset: offset})
		cancel()
		if err != nil {
			return PoolView{}, err
		}
		var page control.PoolListData
		if err := decodeData(env, &page); err != nil {
			return PoolView{}, err
		}
		view := poolFromData(page)
		out.Rows = append(out.Rows, view.Rows...)
		out.Counts = view.Counts
		out.Truncated = view.Truncated
		if !page.Truncated || len(page.Records) == 0 {
			break
		}
		offset += len(page.Records)
		if offset > 200000 {
			return PoolView{}, &EnvelopeError{Kind: contract.Internal, Message: "pool list exceeds the tray bound"}
		}
	}
	readCtx, cancel := c.readContext(ctx)
	env, err := c.call(readCtx, control.Request{Op: control.OpPoolSources})
	cancel()
	if err != nil {
		return PoolView{}, err
	}
	var sources control.PoolSourcesData
	if err := decodeData(env, &sources); err != nil {
		return PoolView{}, err
	}
	out.Sources = poolSourcesFromData(sources)
	return out, nil
}

func (c *Controller) storeCore(core coreLoad) []Notification {
	now := c.opts.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.LoadedAt = now
	if core.engine == EngineUnavailable {
		c.storeUnavailableLocked(core.detail)
		return nil
	}
	c.snap.Engine = core.engine
	c.snap.EngineDetail = core.detail
	c.snap.Status = core.status
	c.snap.Rules = core.rules
	c.snap.Bypass = core.bypass
	c.snap.Pool = core.pool
	c.snap.Proposals = core.proposals
	c.snap.Rejected = core.rejections
	c.snap.ListsKnown = true
	c.proposalListRefresh = false
	notes := c.reconcileProposalNotificationsLocked(core.proposals)
	return append(notes, c.reconcilePoolAlertLocked(core.engine)...)
}

func (c *Controller) storeStatus(st statusLoad) []Notification {
	now := c.opts.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.LoadedAt = now
	if st.engine == EngineUnavailable {
		c.storeUnavailableLocked(st.detail)
		return nil
	}
	c.snap.Engine = st.engine
	c.snap.EngineDetail = st.detail
	c.snap.Status = st.status
	if st.status.PendingProposalsKnown &&
		st.status.PendingProposals != pendingProposalCount(c.snap.Proposals) {
		c.proposalListRefresh = true
	}
	return c.reconcilePoolAlertLocked(st.engine)
}

func (c *Controller) storeLists(lists listLoad, err error) []Notification {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.LoadedAt = c.opts.Now()
	if err != nil {
		c.storeUnavailableLocked(errorKindLabel(err))
		return nil
	}
	c.snap.Rules = lists.rules
	c.snap.Bypass = lists.bypass
	c.snap.Pool = lists.pool
	c.snap.Proposals = lists.proposals
	c.snap.Rejected = lists.rejections
	c.snap.ListsKnown = true
	c.proposalListRefresh = false
	return c.reconcileProposalNotificationsLocked(lists.proposals)
}

func (c *Controller) storeUnavailableLocked(detail string) {
	detail = SanitizeLabel(detail)
	c.snap.Engine = EngineUnavailable
	c.snap.EngineDetail = detail
	// Dynamic data is cleared: stale rows must not look current.
	c.snap.Status = Status{}
	c.snap.Rules = nil
	c.snap.Bypass = nil
	c.snap.Pool = PoolView{}
	c.snap.Proposals = nil
	c.snap.Rejected = nil
	c.snap.Doctor = nil
	c.snap.ListsKnown = false
	c.snap.Env = EnvView{Reason: detail}
	c.interruptLocked()
}

func (c *Controller) loadEnv(ctx context.Context) (EnvView, error) {
	readCtx, cancel := c.readContext(ctx)
	defer cancel()
	env, err := c.call(readCtx, control.Request{Op: control.OpEnv})
	if err != nil {
		return EnvView{Reason: errorKindLabel(err)}, err
	}
	var data control.EnvData
	if err := decodeData(env, &data); err != nil {
		return EnvView{Reason: errorKindLabel(err)}, err
	}
	return envFromData(data), nil
}

func (c *Controller) loadConfig(ctx context.Context) (ConfigView, Paths, string, error) {
	readCtx, cancel := c.readContext(ctx)
	env, err := c.call(readCtx, control.Request{Op: control.OpConfigGet})
	cancel()
	if err != nil {
		return ConfigView{}, Paths{}, "", err
	}
	var get control.ConfigData
	if err := decodeData(env, &get); err != nil {
		return ConfigView{}, Paths{}, "", err
	}
	readCtx, cancel = c.readContext(ctx)
	env, err = c.call(readCtx, control.Request{Op: control.OpConfigPath})
	cancel()
	if err != nil {
		return ConfigView{}, Paths{}, "", err
	}
	var pathData control.ConfigPathData
	if err := decodeData(env, &pathData); err != nil {
		return ConfigView{}, Paths{}, "", err
	}
	paths := pathsFromData(pathData, c.opts.Paths.Log)
	if paths.Log == "" {
		paths.Log = SanitizeHeader(c.opts.Paths.Log)
	}
	// Keep the exact state path for the restore picker separately from the
	// sanitized display copy in paths; canonicalStatePath rejects NUL and
	// non-absolute values without logging the raw path.
	return configFromData(get), paths, canonicalStatePath(pathData.State), nil
}

func (c *Controller) loadDesktop(ctx context.Context) (DesktopView, error) {
	readCtx, cancel := c.readContext(ctx)
	defer cancel()
	env, err := c.call(readCtx, control.Request{Op: control.OpDesktopStatus})
	if err != nil {
		return DesktopView{}, err
	}
	var data control.DesktopData
	if err := decodeData(env, &data); err != nil {
		return DesktopView{}, err
	}
	return desktopFromData(data), nil
}

func (c *Controller) loadProxyEnv(ctx context.Context) (EnvProxyView, error) {
	readCtx, cancel := c.readContext(ctx)
	defer cancel()
	env, err := c.call(readCtx, control.Request{Op: control.OpEnvStatus})
	if err != nil {
		return EnvProxyView{Err: true}, err
	}
	var data control.EnvStateData
	if err := decodeData(env, &data); err != nil {
		return EnvProxyView{Err: true}, err
	}
	return proxyEnvFromData(data), nil
}

func (c *Controller) loadAutostart(ctx context.Context) (AutostartView, error) {
	if c.opts.Autostart == nil {
		return AutostartView{}, errors.New("autostart manager is not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, c.opts.ActionTimeout)
	defer cancel()
	status, err := c.opts.Autostart.Status(ctx)
	if err != nil {
		return AutostartView{}, err
	}
	return autostartFromData(status), nil
}

// RefreshAll loads the complete snapshot. Management data is required; the
// local desktop/autostart/env/config reads are best-effort because a tray must
// still be able to quit when the socket is gone.
func (c *Controller) RefreshAll(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	core, coreErr := c.loadCore(ctx)
	c.notify(c.storeCore(core))
	if desktop, err := c.loadDesktop(ctx); err != nil {
		c.applyDesktopError()
	} else {
		c.applyDesktop(desktop)
	}
	if proxyEnv, err := c.loadProxyEnv(ctx); err != nil {
		c.applyProxyEnvError()
	} else {
		c.applyProxyEnv(proxyEnv)
	}
	if autostart, err := c.loadAutostart(ctx); err != nil {
		c.applyAutostartError()
	} else {
		c.applyAutostart(autostart)
	}
	if env, err := c.loadEnv(ctx); err != nil {
		c.applyEnv(env)
	} else {
		c.applyEnv(env)
	}
	if cfg, paths, statePath, err := c.loadConfig(ctx); err == nil {
		c.applyConfig(cfg, paths, statePath)
	}
	return coreErr
}

// RefreshCore loads status and the three lists together. It is the immediate
// refresh after an action; the periodic poll uses RefreshStatus and
// RefreshLists separately.
func (c *Controller) RefreshCore(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	core, err := c.loadCore(ctx)
	c.notify(c.storeCore(core))
	if err == nil {
		// The launcher environment follows listener readiness; refresh it with
		// the action so a resumed engine does not keep the old stopped reason.
		env, _ := c.loadEnv(ctx)
		c.applyEnv(env)
	}
	return err
}

// RefreshStatus is the two-second poll: status only. A failed status is the
// unavailable state and clears dynamic lists.
func (c *Controller) RefreshStatus(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	st, err := c.loadStatus(ctx)
	c.notify(c.storeStatus(st))
	return err
}

// RefreshLists is the slower list poll (§7.3: status every 2s, lists every
// 15s). A list failure is the unavailable state, not a stale-list success.
func (c *Controller) RefreshLists(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	lists, err := c.loadLists(ctx)
	c.notify(c.storeLists(lists, err))
	if err == nil {
		env, _ := c.loadEnv(ctx)
		c.applyEnv(env)
	}
	return err
}

// RefreshDesktop re-reads the expensive desktop-proxy status. It is called at
// start, after an action and before a plain Quit, not by the polling loop.
func (c *Controller) RefreshDesktop(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	desktop, err := c.loadDesktop(ctx)
	if err != nil {
		c.applyDesktopError()
		return err
	}
	c.applyDesktop(desktop)
	return nil
}

// RefreshProxyStatus re-reads the desktop proxy and the system-wide proxy
// environment together. It is the independent 20s cadence (D50): a manual or
// third-party desktop-proxy change must show up in the icon and the menu. A
// failed read marks only that layer's Err; the engine state is untouched.
func (c *Controller) RefreshProxyStatus(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	var firstErr error
	if desktop, err := c.loadDesktop(ctx); err != nil {
		c.applyDesktopError()
		firstErr = err
	} else {
		c.applyDesktop(desktop)
	}
	if proxyEnv, err := c.loadProxyEnv(ctx); err != nil {
		c.applyProxyEnvError()
		if firstErr == nil {
			firstErr = err
		}
	} else {
		c.applyProxyEnv(proxyEnv)
	}
	return firstErr
}

// RefreshAutostart re-reads the local autostart entry.
func (c *Controller) RefreshAutostart(ctx context.Context) error {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()
	autostart, err := c.loadAutostart(ctx)
	if err != nil {
		c.applyAutostartError()
		return err
	}
	c.applyAutostart(autostart)
	return nil
}

func (c *Controller) applyDesktop(v DesktopView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Desktop = v
}

// applyTun stores the TUN object returned by tun.enable/tun.disable so the
// coverage view reacts immediately. The warning set is cleared and marked
// stale until the next status poll, which is the sole owner of the derived
// warning set; showing the previous state's warnings (or "no warnings") would
// be worse than showing "refreshing".
func (c *Controller) applyTun(v TunView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Status.Tun = v
}

// applyDNS stores the authoritative status.dns returned by dns.on/dns.off and
// mirrors its actual path into status.tun.dns so the two views cannot disagree
// until the next poll (docs/contracts.md §12.5). The returned payload carries
// no resolver URL, query, destination or exit.
func (c *Controller) applyDNS(st contract.DNSStatus) {
	view := dnsFromStatus(st)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Status.DNS = view
	c.snap.Status.Tun.DNS = contract.TunDNSModeForActual(view.Actual)
}

// applyUDPMode stores the preference returned by udp.mode so the radio and the
// status line react immediately. The applied route is not in that response, so
// the route word stays whatever the last status read proved until the post-action
// refresh; this never turns an unknown route into a claim.
func (c *Controller) applyUDPMode(mode contract.UDPMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Status.UDPMode = mode
}

func (c *Controller) applyDesktopError() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Desktop.Err = true
}

// applyProxyEnv stores the `env status`/`env set` view. It never touches the
// engine state: a missing user bus or unreadable file is a notice, not an
// unavailable engine.
func (c *Controller) applyProxyEnv(v EnvProxyView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.ProxyEnv = v
}

// applyProxyEnvError marks the env layer as unknown while keeping the last known
// mode so the radios can still show the persisted preference. As with the
// desktop read, this must not mark the engine unavailable.
func (c *Controller) applyProxyEnvError() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.ProxyEnv.Err = true
}

func (c *Controller) applyAutostart(v AutostartView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Autostart = v
}

func (c *Controller) applyAutostartError() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Autostart.Err = true
}

func (c *Controller) applyEnv(v EnvView) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Env = v
}

func (c *Controller) applyConfig(v ConfigView, paths Paths, statePath string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap.Config = v
	c.snap.Paths = paths
	if exact := canonicalStatePath(c.opts.StatePath); exact != "" {
		c.statePath = exact
	} else {
		c.statePath = canonicalStatePath(statePath)
	}
}

// applyConfigSet stores the returned values immediately and words the result.
// Keys whose effect starts with the next engine generation (TLS shaping,
// listener addresses, log level and probe configuration) keep a Restart engine
// action visible until a ready event confirms the new start.
func (c *Controller) applyConfigSet(data control.ConfigData, key, value string) string {
	cfg := configFromData(data)
	c.mu.Lock()
	c.snap.Config = cfg
	if configNeedsRestart(key) {
		c.restartPending = true
	}
	c.mu.Unlock()
	switch key {
	case "updates.check":
		return "Update checks: " + value
	case "updates.auto_install":
		return "Automatic installs: " + value
	case "privacy.tls_fragment":
		message := "TLS fragmentation: " + value + "; restart the engine to apply"
		if value == "on" {
			message = "TLS fragmentation: on; restart engine. Warning: Cloudflare-fronted exits may reject it and time out every exit"
		}
		return message
	case "udp_failover":
		return "UDP failover: " + value
	case "diagnostics.enabled":
		return "Diagnostics: " + value
	case "log_level":
		return "Log level: " + value + "; restart the engine to apply"
	default:
		return "Setting updated: " + key
	}
}

func configNeedsRestart(key string) bool {
	switch key {
	case "privacy.tls_fragment", "http_listen", "socks_listen",
		"log_level", "probes.targets", "probes.timeout_ms",
		"probes.cooldown_base", "probes.cooldown_max":
		return true
	default:
		return false
	}
}

// refreshAfterJob runs after a successful mutation so lists reflect it
// immediately without blocking the D-Bus handler (the job already runs in a
// background goroutine). A restore can change every layer, and an env helper
// install/removal changes the derived proxy-env status, so those refresh more
// than the core view.
func (c *Controller) refreshAfterJob(action Action) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch action {
	case ActionRestore:
		_ = c.RefreshAll(ctx)
	case ActionEnvSystemSetup, ActionEnvSystemUninstall:
		_ = c.RefreshCore(ctx)
		_ = c.RefreshProxyStatus(ctx)
	default:
		_ = c.RefreshCore(ctx)
	}
}
