package trayui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"routelatch/internal/autostart"
	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// Options wires the controller to its boundaries. Caller is required;
// Lifecycle, Notifier, Autostart and Terminal may be nil in tests or in a
// headless controller, where the corresponding actions report a safe failure.
type Options struct {
	Caller    Caller
	Lifecycle Lifecycle
	Notifier  Notifier
	Autostart AutostartManager
	Terminal  Terminal

	// Paths are the canonical paths from store.Paths. config.path refreshes
	// Config/State/Socket; Log is the configured log path (Show log path).
	Paths Paths
	// CustomDataDir disables Start at login: XDG autostart only manages the
	// default instance (D26).
	CustomDataDir bool

	Now            func() time.Time
	CallTimeout    time.Duration
	ActionTimeout  time.Duration
	RestartTimeout time.Duration
}

const (
	defaultCallTimeout    = 1500 * time.Millisecond
	defaultActionTimeout  = 30 * time.Second
	defaultRestartTimeout = 45 * time.Second
)

// Job is the public view of one long-running operation.
type Job struct {
	ID          uint64
	Name        string
	StartedAt   time.Time
	Interrupted bool
}

type job struct {
	Job
	ctx         context.Context
	cancel      context.CancelFunc
	action      Action
	target      Target
	restart     bool
	restartSeen bool
	deadline    time.Time
}

// ResultStatus describes what Trigger did.
type ResultStatus int

const (
	ResultCompleted ResultStatus = iota
	ResultJobStarted
	ResultNoop
)

// Result is a safe, short outcome. Message never contains a destination, URL,
// credential or raw caller message.
type Result struct {
	Status  ResultStatus
	Message string
}

// View is one immutable menu model for a binder. Root is cached and reused
// while Fingerprint is unchanged; callers must not mutate the tree.
type View struct {
	Root        Node
	Fingerprint string
	Engine      EngineState
	// Tun is the coverage state for the tray icon and tooltip. The menu nodes
	// carry the same data; this copy avoids a second traversal and is immutable
	// like Root.
	Tun TunView
	// Mode, Desktop and ProxyEnv are the three independent tray layers (D50):
	// the routing mode colors the icon body, the desktop proxy gets its own
	// badge, and the managed environment is reported in the tooltip. They are
	// copies, like Root.
	Mode     contract.Mode
	Desktop  DesktopView
	ProxyEnv EnvProxyView
	// PoolAlert is the persistent pool-availability attention flag for the tray
	// icon. It is already gated on a ready engine and an alerting mode.
	PoolAlert bool
	// Job is the first (oldest) running job, kept for callers that only need
	// the primary operation. Jobs carries every running job in start order.
	Job        *Job
	Jobs       []Job
	LastAction string
	Loaded     bool
}

// Controller owns the running jobs, restart event ordering and the fingerprint
// cache. Jobs run concurrently when they mutate different resource domains; at
// most one job runs per domain, and an exclusive transition blocks new
// mutations while it runs. All methods are safe for concurrent use.
type Controller struct {
	opts Options

	refreshMu  sync.Mutex // serializes network/local refresh reads
	mu         sync.Mutex
	snap       Snapshot
	jobs       []*job
	lastAction string
	restarting bool

	// Pool-alert edge state. alertKnown separates "never observed a ready
	// status" from "observed inactive"; alertActive is the last observed
	// episode state. Both survive transient status failures (unavailable) so a
	// single failed read cannot fake a recovery or repeat an alert.
	alertKnown  bool
	alertActive bool

	// pendingAllProxyConfirm is the D70 two-step switch. The first All proxy
	// click with no healthy exit only arms this flag; a Confirm click sends the
	// unchanged OpMode request and Cancel (or any other action) clears it.
	pendingAllProxyConfirm bool

	cachedRoot Node
	cachedFP   string
	builds     int
	nextJob    uint64
}

// New validates the required boundary and applies the documented defaults.
func New(opts Options) (*Controller, error) {
	if opts.Caller == nil {
		return nil, errors.New("trayui: a Caller is required")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CallTimeout <= 0 {
		opts.CallTimeout = defaultCallTimeout
	}
	if opts.ActionTimeout <= 0 {
		opts.ActionTimeout = defaultActionTimeout
	}
	if opts.RestartTimeout <= 0 {
		opts.RestartTimeout = defaultRestartTimeout
	}
	return &Controller{
		opts: opts,
		snap: Snapshot{Engine: EngineLoading, Paths: opts.Paths},
	}, nil
}

// Snapshot returns a deep copy of the current typed data.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return copySnapshot(c.snap)
}

func copySnapshot(s Snapshot) Snapshot {
	out := s
	out.Status.Warnings = append([]string(nil), s.Status.Warnings...)
	out.Status.Tun.Warnings = append([]contract.TunWarning(nil), s.Status.Tun.Warnings...)
	if s.Status.ResumeRequiresRestart != nil {
		v := *s.Status.ResumeRequiresRestart
		out.Status.ResumeRequiresRestart = &v
	}
	out.Rules = append([]Rule(nil), s.Rules...)
	out.Bypass = append([]Rule(nil), s.Bypass...)
	out.Pool.Rows = append([]PoolRow(nil), s.Pool.Rows...)
	out.Proposals = append([]Proposal(nil), s.Proposals...)
	out.Desktop.Conflict = append([]string(nil), s.Desktop.Conflict...)
	out.Desktop.Restored = append([]string(nil), s.Desktop.Restored...)
	out.Desktop.UserModified = append([]string(nil), s.Desktop.UserModified...)
	out.Desktop.Failed = append([]string(nil), s.Desktop.Failed...)
	out.ProxyEnv.Files = append([]EnvProxyFile(nil), s.ProxyEnv.Files...)
	out.Doctor = append([]Check(nil), s.Doctor...)
	return out
}

// View evaluates restart timeouts, clamps pagination, rebuilds the tree only
// when the menu fingerprint changed, and returns the immutable model.
func (c *Controller) View() View {
	c.mu.Lock()
	notes := c.expireLocked(c.opts.Now())
	engine := c.engineLocked()
	fp := c.menuFingerprintLocked(engine)
	if fp != c.cachedFP {
		c.cachedRoot = c.buildMenuLocked(engine)
		c.cachedFP = fp
		c.builds++
	}
	view := View{
		Root:        c.cachedRoot,
		Fingerprint: fp,
		Engine:      engine,
		Tun:         copyTunView(c.snap.Status.Tun),
		Mode:        c.snap.Status.Mode,
		Desktop:     copyDesktopView(c.snap.Desktop),
		ProxyEnv:    copyEnvProxyView(c.snap.ProxyEnv),
		PoolAlert:   c.poolAlertVisibleLocked(),
		Job:         copyJob(primaryJob(c.jobs)),
		Jobs:        copyJobs(c.jobs),
		LastAction:  c.lastAction,
		Loaded:      c.snap.Engine != EngineLoading,
	}
	c.mu.Unlock()
	c.notify(notes)
	return view
}

func copyTunView(v TunView) TunView {
	out := v
	out.Warnings = append([]contract.TunWarning(nil), v.Warnings...)
	return out
}

func copyDesktopView(v DesktopView) DesktopView {
	out := v
	out.Conflict = append([]string(nil), v.Conflict...)
	out.Restored = append([]string(nil), v.Restored...)
	out.UserModified = append([]string(nil), v.UserModified...)
	out.Failed = append([]string(nil), v.Failed...)
	return out
}

func copyEnvProxyView(v EnvProxyView) EnvProxyView {
	out := v
	out.Files = append([]EnvProxyFile(nil), v.Files...)
	return out
}

func copyJob(j *job) *Job {
	if j == nil {
		return nil
	}
	out := j.Job
	return &out
}

func primaryJob(jobs []*job) *job {
	if len(jobs) == 0 {
		return nil
	}
	return jobs[0]
}

func copyJobs(jobs []*job) []Job {
	if len(jobs) == 0 {
		return nil
	}
	out := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.Job)
	}
	return out
}

func (c *Controller) engineLocked() EngineState {
	if c.restarting {
		return EngineRestarting
	}
	return c.snap.Engine
}

// alertingMode reports whether a mode can have a pool-availability alert. All-direct
// and stopped never alert (the service reports alert.active=false there); the
// tray repeats that gate so a malformed status cannot claim one.
func alertingMode(mode contract.Mode) bool {
	return mode == contract.ModeTargeted || mode == contract.ModeProxyAll
}

// allProxyConfirmNeededLocked reports the D70 confirmation condition: a real
// switch to all-proxy while the loaded pool has no exit with proven
// connectivity. It is a notice, not a block: the unchanged OpMode request is
// still one explicit Confirm click away. An already all-proxy status is
// idempotent and never prompts.
func (c *Controller) allProxyConfirmNeededLocked() bool {
	if c.snap.Status.Mode == "" || c.snap.Status.Mode == contract.ModeProxyAll {
		return false
	}
	if c.snap.Engine != EngineReady && c.snap.Engine != EngineStopped {
		return false
	}
	return c.snap.Status.Pool.Healthy == 0
}

// poolAlertVisibleLocked is the single gate for the persistent tray attention:
// a ready engine, an alerting mode and the service's alert flag.
func (c *Controller) poolAlertVisibleLocked() bool {
	return c.engineLocked() == EngineReady &&
		alertingMode(c.snap.Status.Mode) &&
		c.snap.Status.Pool.Alert.Active
}

// reconcilePoolAlertLocked turns the observed alert state into at most one
// notification per real transition. A ready status in an alerting mode is the
// only input that can start or end an episode; an unready engine or a failed
// status read keeps the last observation, so a transient failure neither
// repeats the alert nor reports a recovery that did not happen.
func (c *Controller) reconcilePoolAlertLocked(engine EngineState) []Notification {
	if engine != EngineReady {
		return nil
	}
	if !alertingMode(c.snap.Status.Mode) {
		// All-direct/stopped shape the same way as recovery but are not a
		// recovery; clear the attention and the episode silently.
		c.alertKnown = true
		c.alertActive = false
		return nil
	}
	current := c.snap.Status.Pool.Alert.Active
	previous := c.alertActive
	known := c.alertKnown
	c.alertKnown = true
	c.alertActive = current
	switch {
	case current && (!known || !previous):
		return []Notification{{
			Title: "RouteLatch",
			Body: poolAlertNotificationBody(c.snap.Status.Pool.Alert.Reason,
				c.snap.Status.Pool.Alert.Retrying),
			Persistent: true,
		}}
	case !current && previous:
		return []Notification{{
			Title: "RouteLatch", Body: "Pool recovered: an exit is available again",
		}}
	default:
		return nil
	}
}

// poolAlertNotificationBody is the fixed durable-alert text. Retrying
// distinguishes a pool that can recover from one with nothing probeable, so the
// text never promises a retry that will not happen. Neither variant carries a
// destination (D21).
func poolAlertNotificationBody(reason contract.PoolAlertReason, retrying bool) string {
	if reason == contract.PoolAlertNoHealthy {
		if retrying {
			return "No healthy exit: checking the pool every 60s."
		}
		return "No healthy exit: add or import an exit, or configure a probe target."
	}
	if retrying {
		return "No usable exit: retrying every 60s."
	}
	return "No usable exit: add or import an exit, or configure a probe target."
}

// needsFreshDesktopStatus reports whether a click must re-read desktop.status
// before it runs. A plain Quit must not rely on a stale "not applied" snapshot:
// quitting while the desktop proxy is applied leaves it pointing at a closed
// listener.
func needsFreshDesktopStatus(a Action) bool {
	return a == ActionQuit
}

// Trigger is the click entry point: an enabled menu item executes its action
// directly. Labels are never parsed.
func (c *Controller) Trigger(ctx context.Context, action Action, target Target) (Result, error) {
	if needsFreshDesktopStatus(action) {
		// The read is best effort and outside c.mu: a bounded management call
		// must not block the menu lock, and a failed read becomes the visible
		// unknown state instead of hiding the action.
		_ = c.RefreshDesktop(ctx)
	}

	c.mu.Lock()
	notes := c.expireLocked(c.opts.Now())

	if kindOf(action) == kindNone {
		c.mu.Unlock()
		c.notify(notes)
		return Result{}, ErrBlocked
	}
	// A pending all-proxy confirmation is a one-shot UI state. Any other
	// action cancels it, so it can never become a permanent block.
	if action != ActionModeAllProxy && action != ActionModeAllProxyConfirm &&
		action != ActionModeAllProxyCancel {
		c.pendingAllProxyConfirm = false
	}
	if err := c.allowedLocked(action, target); err != nil {
		message := "Action unavailable: " + errorKindLabel(err)
		if action == ActionQuit && errors.Is(err, ErrBlocked) && c.desktopAppliedOrUnknownLocked() {
			// A stale plain-Quit click is rejected after the fresh desktop read.
			// Say why instead of leaving the user with a closed menu and no
			// visible outcome.
			message = "Quit needs an explicit desktop proxy choice: restore or keep"
			if c.allowedLocked(ActionQuitRestoreDesktop, Target{}) != nil {
				message = "Quit needs an explicit desktop proxy choice: keep (restore is unavailable here)"
			}
			notes = append(notes, Notification{Title: "RouteLatch", Body: message})
		}
		c.lastAction = message
		c.mu.Unlock()
		c.notify(notes)
		return Result{}, err
	}
	switch action {
	case ActionModeAllProxyCancel:
		c.pendingAllProxyConfirm = false
		message := "All proxy switch cancelled; mode unchanged"
		c.lastAction = message
		c.mu.Unlock()
		c.notify(notes)
		return Result{Status: ResultCompleted, Message: message}, nil
	case ActionModeAllProxy:
		if c.allProxyConfirmNeededLocked() && !c.pendingAllProxyConfirm {
			c.pendingAllProxyConfirm = true
			message := "No exit has proven connectivity; confirm All proxy or cancel"
			c.lastAction = message
			notes = append(notes, Notification{
				Title: "RouteLatch",
				Body:  "No exit has proven connectivity. Confirm the All proxy switch or cancel; routing is unchanged.",
			})
			c.mu.Unlock()
			c.notify(notes)
			return Result{Status: ResultCompleted, Message: message}, nil
		}
		c.pendingAllProxyConfirm = false
	case ActionModeAllProxyConfirm:
		c.pendingAllProxyConfirm = false
	}
	c.mu.Unlock()
	c.notify(notes)
	return c.dispatch(ctx, action, target)
}

// dispatch revalidates state, starts the action's job or runs a synchronous
// management/lifecycle request.
func (c *Controller) dispatch(ctx context.Context, action Action, target Target) (Result, error) {
	c.mu.Lock()
	if err := c.allowedLocked(action, target); err != nil {
		c.lastAction = "Action unavailable: " + errorKindLabel(err)
		c.mu.Unlock()
		return Result{}, err
	}
	if name, ok := jobName(action); ok {
		j := c.startJobLocked(action, target, name)
		c.lastAction = "Job started: " + name
		c.mu.Unlock()
		go c.runJob(j)
		return Result{Status: ResultJobStarted, Message: "Job started: " + name}, nil
	}
	c.mu.Unlock()
	return c.runSync(ctx, action, target)
}

// jobBlocksLocked is the one rule behind both the disabled menu item and a
// rejected click while jobs run. At most one job runs per resource domain; a
// non-job mutation waits for a job in its own domain, except pool selection
// during a probe job. Jobs in different domains stay independent, except that
// the probe engine is shared and a process job needs every other job to finish
// first. An exclusive job (restart, quit-with-restore or a coverage transition)
// blocks every mutation while it runs; a coverage transition may itself start
// beside unrelated jobs.
func (c *Controller) jobBlocksLocked(action Action) bool {
	if len(c.jobs) == 0 {
		return false
	}
	if c.exclusiveJobLocked() != nil {
		return true
	}
	if c.selectionAllowedDuringJobLocked(action) {
		return false
	}
	if _, isJob := jobName(action); isJob {
		domain := actionDomain(action)
		if processJob(action) {
			// Restart/quit own the engine; they cannot interleave with any
			// running job because they would invalidate its work.
			return true
		}
		if c.jobForDomainLocked(domain) != nil {
			return true
		}
		// The probe engine is one shared resource across pool and proposal
		// jobs, so a second probe batch never runs beside the first.
		return probeJob(action) && c.probeJobLocked() != nil
	}
	domain := actionDomain(action)
	if domain == domainNone {
		return false
	}
	return c.jobForDomainLocked(domain) != nil
}

// selectionAllowedDuringJobLocked exempts pool selection from the probe job
// that shares its domain. A probe writes health for explicit exits and never
// reads or routes through the selection, while pool.select only rewrites the
// selection in one atomic state commit; records, health and probe targets stay
// untouched. Any other pool job still owns the record set, so selection waits.
func (c *Controller) selectionAllowedDuringJobLocked(action Action) bool {
	if action != ActionPoolSelect && action != ActionPoolSelectAuto {
		return false
	}
	for _, j := range c.jobs {
		if actionDomain(j.action) == domainPool && !probeJob(j.action) {
			return false
		}
	}
	return true
}

// jobForDomainLocked returns the running job that owns domain.
func (c *Controller) jobForDomainLocked(domain jobDomain) *job {
	for _, j := range c.jobs {
		if actionDomain(j.action) == domain {
			return j
		}
	}
	return nil
}

// exclusiveJobLocked returns the running job that owns the engine or host-wide
// coverage, if any.
func (c *Controller) exclusiveJobLocked() *job {
	for _, j := range c.jobs {
		if exclusiveJob(j.action) {
			return j
		}
	}
	return nil
}

// probeJobLocked returns a running job that uses the shared probe engine.
func (c *Controller) probeJobLocked() *job {
	for _, j := range c.jobs {
		if probeJob(j.action) {
			return j
		}
	}
	return nil
}

// jobIndexLocked finds one running job by identity.
func (c *Controller) jobIndexLocked(target *job) int {
	for i, j := range c.jobs {
		if j == target {
			return i
		}
	}
	return -1
}

// removeJobLocked removes one running job and clears the tail slot so the
// removed job (and its context) is not retained by the slice backing array.
func (c *Controller) removeJobLocked(index int) {
	copy(c.jobs[index:], c.jobs[index+1:])
	c.jobs[len(c.jobs)-1] = nil
	c.jobs = c.jobs[:len(c.jobs)-1]
}

// allowedLocked is the one availability rule used by both the menu builder and
// Trigger, so a disabled item and a rejected click cannot disagree.
func (c *Controller) allowedLocked(action Action, target Target) error {
	engine := c.engineLocked()

	switch action {
	case ActionTerminalMenu, ActionShowLogPath, ActionModeAllProxyCancel:
		if engine == EngineLoading {
			return ErrUnavailable
		}
		return nil
	case ActionQuit:
		if c.desktopAppliedOrUnknownLocked() {
			// Quit must be the explicit restore/keep choice while the desktop
			// proxy is applied or its state is unknown.
			return ErrBlocked
		}
		return nil
	case ActionQuitKeepDesktop:
		if engine == EngineLoading {
			return ErrUnavailable
		}
		return nil
	case ActionQuitRestoreDesktop:
		if c.jobBlocksLocked(action) {
			return ErrBusy
		}
		if engine == EngineLoading || engine == EngineUnavailable || engine == EngineRestarting || engine == EngineStarting {
			return ErrUnavailable
		}
		if c.snap.Desktop.Known && !c.snap.Desktop.Err && !c.snap.Desktop.Supported {
			return ErrBlocked
		}
		return nil
	case ActionRestartEngine:
		if c.jobBlocksLocked(action) {
			return ErrBusy
		}
		if engine != EngineReady && engine != EngineStopped {
			return ErrUnavailable
		}
		return nil
	case ActionAutostartToggle:
		if c.jobBlocksLocked(action) {
			return ErrBusy
		}
		if c.autostartDisabledLocked() != "" {
			return ErrBlocked
		}
		return nil
	}

	// Management operations need a live socket.
	if engine == EngineLoading || engine == EngineUnavailable || engine == EngineRestarting {
		return ErrUnavailable
	}
	// A starting engine serves status/lists but is not a safe mutation target.
	if engine == EngineStarting && action != ActionDesktopRefresh && action != ActionEnvRefresh {
		return ErrUnavailable
	}
	// Desktop/env status reads stay available while a job runs. An
	// unsupported desktop only shows its status and reason (§7.3), but a
	// failed read leaves Refresh enabled so the unknown state can recover.
	if action == ActionDesktopRefresh {
		if d := c.snap.Desktop; d.Known && !d.Err && !d.Supported {
			return ErrBlocked
		}
		return nil
	}
	if action == ActionEnvRefresh {
		return nil
	}
	if c.jobBlocksLocked(action) {
		return ErrBusy
	}
	if engine == EngineStopped {
		if !stoppedActionAllowed(action) {
			return ErrBlocked
		}
		if (action == ActionModeTargeted || action == ActionModeAllProxy ||
			action == ActionModeAllProxyConfirm || action == ActionModeAllDirect) && c.resumeBlockedLocked() {
			return ErrBlocked
		}
	}
	switch action {
	case ActionProposalAccept, ActionProposalAcceptSuffix, ActionProposalReject, ActionProposalRecheck:
		if !c.snap.Status.DiagnosticsEnabled {
			return ErrBlocked
		}
		// An unroute suggestion has no probe evidence to recheck. The menu
		// disables the item and a click must be rejected by the same rule
		// (§7.3).
		if action == ActionProposalRecheck {
			if p, ok := c.proposalByIDLocked(target.ProposalID); ok && p.Kind == contract.ProposalUnroute {
				return ErrBlocked
			}
		}
	case ActionDesktopSet:
		if !c.desktopSetAllowedLocked() {
			return ErrBlocked
		}
	case ActionDesktopRestore:
		if !c.desktopRestoreAllowedLocked() {
			return ErrBlocked
		}
	case ActionDesktopClear:
		if !c.desktopClearAllowedLocked() {
			return ErrBlocked
		}
	case ActionTunEnable, ActionTunDisable:
		if c.tunActionBlockedReasonLocked(action) != "" {
			return ErrBlocked
		}
	case ActionUDPMode:
		if !target.UDPMode.Valid() {
			return ErrBlocked
		}
		if c.udpModeBlockedReasonLocked() != "" {
			return ErrBlocked
		}
	case ActionEnvSet:
		if !target.ProxyEnvMode.Valid() {
			return ErrBlocked
		}
		if c.envModeBlockedReasonLocked() != "" {
			return ErrBlocked
		}
	}
	return nil
}

func stoppedActionAllowed(action Action) bool {
	switch action {
	case ActionModeTargeted, ActionModeAllProxy, ActionModeAllProxyConfirm, ActionModeAllProxyCancel, ActionModeAllDirect,
		ActionDesktopRefresh, ActionDesktopRestore, ActionDesktopClear, ActionBackup, ActionTunDisable,
		ActionUDPMode, ActionEnvRefresh, ActionEnvSet:
		return true
	default:
		// Pool/probe/rules mutation, proposals and diagnostics do not run while
		// the listeners are closed (§7.3).
		return false
	}
}

func (c *Controller) autostartDisabledLocked() string {
	if c.opts.Autostart == nil {
		return "autostart manager is not configured"
	}
	if c.opts.CustomDataDir {
		return "autostart manages only the default data directory"
	}
	if c.snap.Autostart.Err {
		return "autostart status is unavailable"
	}
	if !c.snap.Autostart.Known {
		return "autostart status is not loaded"
	}
	if c.snap.Autostart.Conflict != "" {
		if c.snap.Autostart.Conflict == autostart.ConflictService {
			return "a managed RouteLatch service unit exists; remove it before using autostart"
		}
		return c.snap.Autostart.Conflict
	}
	if c.snap.Autostart.Enabled && !c.snap.Autostart.Managed {
		return "the existing autostart entry is not managed by RouteLatch"
	}
	return ""
}

func (c *Controller) desktopSetAllowedLocked() bool {
	d := c.snap.Desktop
	return d.Known && !d.Err && d.Supported && c.snap.Engine == EngineReady && c.snap.Status.ListenersOpen
}

func (c *Controller) desktopRestoreAllowedLocked() bool {
	d := c.snap.Desktop
	return d.Known && !d.Err && d.Supported
}

// desktopClearAllowedLocked makes Clear available whenever a supported
// desktop backend is known: with or without a previous marker, while the
// service is stopped, and even when the proxy already reports cleared. The
// operation is idempotent and reports an already-disabled setting as a notice.
func (c *Controller) desktopClearAllowedLocked() bool {
	d := c.snap.Desktop
	return d.Known && !d.Err && d.Supported
}

func (c *Controller) desktopClearBlockedReasonLocked() string {
	d := c.snap.Desktop
	switch {
	case !d.Known || d.Err:
		return "desktop proxy status is unknown"
	case !d.Supported:
		return "this desktop environment is not supported"
	default:
		return ""
	}
}

// tunActionBlockedReasonLocked is the one rule behind both the disabled menu
// item and a rejected click. It returns a short, destination-free reason, or ""
// when the action may run. Enabling needs a ready, non-stopped engine, a known
// TUN view, a usable helper and no coverage already active or in transition;
// disabling is always allowed except when it is a proven no-op.
func (c *Controller) tunActionBlockedReasonLocked(action Action) string {
	if c.jobBlocksLocked(action) {
		return "another job is running"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "TUN status is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	case EngineStopped:
		if action == ActionTunEnable {
			return "listening is stopped; choose a mode first"
		}
	}
	t := c.snap.Status.Tun
	if !t.Known {
		return "TUN status is unavailable from this engine"
	}
	if action == ActionTunDisable {
		// Disable is idempotent and allowed in every mode (§10.3). Only a
		// proven off+unrequested state is a no-op; stopping must remain
		// actionable so a transition cannot strand the user.
		if t.State == contract.TunOff && !t.Desired {
			return "coverage is already off"
		}
		return ""
	}
	switch t.State {
	case contract.TunOn:
		return "coverage is already on"
	case contract.TunStarting:
		return "coverage is starting"
	case contract.TunStopping:
		return "coverage is stopping"
	case contract.TunOff, contract.TunStateError, contract.TunUnavailable:
		// Off, failed or unavailable is a safe retry target.
	default:
		return "the coverage state is unknown"
	}
	switch t.Helper {
	case contract.TunHelperInstalled:
		return ""
	case contract.TunHelperMissing:
		return "helper is missing; run 'sudo routelatch tun setup'"
	case contract.TunHelperIncompatible:
		return "helper is incompatible; rerun 'sudo routelatch tun setup'"
	default:
		return "the helper state is unknown"
	}
}

// udpModeBlockedReasonLocked is the one rule behind both the disabled radio
// items and a rejected click. The UDP preference is a live switch, so it needs
// an answer from this engine; while the engine is stopped it is still a
// preference change that persists for the next start.
func (c *Controller) udpModeBlockedReasonLocked() string {
	if c.jobBlocksLocked(ActionUDPMode) {
		return "another job is running"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "UDP status is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	}
	if !c.snap.Status.Tun.Known {
		return "UDP status is unavailable from this engine"
	}
	if !c.snap.Status.UDPMode.Valid() {
		return "the configured UDP mode is unknown"
	}
	return ""
}

// envModeBlockedReasonLocked is the one rule behind the disabled env radios and
// a rejected click. The preference is independent of mode and desktop state,
// and stays changeable while stopped: it is persisted for the next start.
func (c *Controller) envModeBlockedReasonLocked() string {
	if c.jobBlocksLocked(ActionEnvSet) {
		return "another job is running"
	}
	switch c.snap.Engine {
	case EngineLoading:
		return "proxy environment status is loading"
	case EngineStarting:
		return "the engine is starting"
	case EngineUnavailable:
		return "the engine is unavailable"
	case EngineRestarting:
		return "the engine is restarting"
	}
	if !c.snap.ProxyEnv.Known {
		return "proxy environment status is unavailable from this engine"
	}
	if c.snap.ProxyEnv.Err {
		return "proxy environment status could not be read"
	}
	return ""
}

func (c *Controller) startJobLocked(action Action, target Target, name string) *job {
	c.nextJob++
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{
		Job:    Job{ID: c.nextJob, Name: name, StartedAt: c.opts.Now()},
		ctx:    ctx,
		cancel: cancel,
		action: action,
		target: target,
	}
	if action == ActionRestartEngine {
		j.restart = true
		j.deadline = c.opts.Now().Add(c.opts.RestartTimeout)
	}
	c.jobs = append(c.jobs, j)
	return j
}

func (c *Controller) runJob(j *job) {
	var message string
	var err error
	switch kindOf(j.action) {
	case kindRestartJob:
		if c.opts.Lifecycle == nil {
			err = ErrNoLifecycle
		} else {
			err = c.opts.Lifecycle.RestartEngine()
			if err == nil {
				// Success is not claimed here: the job ends only after
				// restarting followed by ready (§7.5).
				return
			}
		}
	case kindQuitRestoreJob:
		message, err = c.jobQuitRestore(j.ctx)
	case kindAutostart:
		message, err = c.jobAutostart(j.ctx)
	case kindRequest:
		message, err = c.jobRequest(j.ctx, j, j.action, j.target)
	default:
		err = ErrBlocked
	}
	c.finishJob(j, message, err)
}

// jobEndedByStop reports whether a probe job ended because listening was
// stopped. The service closes the probe engine as part of that mode change, so
// the job's error is a stopped/canceled request, not probe evidence.
func jobEndedByStop(err error) bool {
	var envErr *EnvelopeError
	return errors.As(err, &envErr) &&
		(envErr.Kind == contract.Stopped || envErr.Kind == contract.Canceled)
}

func (c *Controller) finishJob(j *job, message string, err error) {
	c.mu.Lock()
	index := c.jobIndexLocked(j)
	if index < 0 {
		c.mu.Unlock()
		return
	}
	interrupted := j.Interrupted
	if err != nil && (errors.Is(err, context.Canceled) || j.ctx.Err() != nil) {
		interrupted = true
	}
	if probeJob(j.action) && jobEndedByStop(err) {
		// Stopping listening closes the probe engine; the job did not fail on
		// its own evidence and must not report a completed check.
		interrupted = true
	}
	c.removeJobLocked(index)
	switch {
	case interrupted:
		message = "Interrupted"
	case err != nil:
		message = "Failed: " + errorKindLabel(err)
	case message == "":
		message = "Done"
	}
	message = SanitizeHeader(message)
	c.lastAction = message
	c.mu.Unlock()

	c.notify([]Notification{{Title: "RouteLatch", Body: message}})
	if err == nil && !interrupted && j.action != ActionAutostartToggle && j.action != ActionQuitRestoreDesktop {
		c.refreshAfterJob()
	}
}

// interruptLocked cancels every active non-restart job. A canceled job stays in
// the list until its goroutine returns, so its resource domain stays occupied
// and the menu shows that the job was interrupted.
func (c *Controller) interruptLocked() {
	interrupted := false
	for _, j := range c.jobs {
		if j.restart {
			continue
		}
		j.Interrupted = true
		j.cancel()
		interrupted = true
	}
	if interrupted {
		c.lastAction = "Interrupted"
	}
}

// interruptProbeJob ends running probe jobs after listening was stopped. The
// jobs cannot continue: the service closed the probe engine as part of the mode
// change. Other job kinds are independent and keep running.
func (c *Controller) interruptProbeJob() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range c.jobs {
		if !probeJob(j.action) {
			continue
		}
		j.Interrupted = true
		j.cancel()
	}
}

// HandleEvent applies the supervisor ordering signals. It never blocks on the
// socket: a binder refreshes after ready on its own tick.
func (c *Controller) HandleEvent(event LifecycleEvent) {
	now := c.opts.Now()
	c.mu.Lock()
	if event.Kind == LifecycleRestarting {
		c.restarting = true
		c.lastAction = "Restarting engine…"
		for _, j := range c.jobs {
			if j.action == ActionRestartEngine {
				j.restartSeen = true
				j.deadline = now.Add(c.opts.RestartTimeout)
				continue
			}
			j.Interrupted = true
			j.cancel()
			c.lastAction = "Interrupted"
		}
		c.mu.Unlock()
		return
	}
	if event.Kind != LifecycleReady {
		c.mu.Unlock()
		return
	}
	c.restarting = false
	// A ready event proves a new engine generation only together with a fresh
	// status. Until the binder refreshes, do not let the previous snapshot's
	// ready state enable management actions or show its lists as current.
	c.snap.Engine = EngineStarting
	c.snap.ListsKnown = false
	var finished *job
	message := ""
	for i, j := range c.jobs {
		if j.action == ActionRestartEngine && j.restartSeen {
			finished = j
			c.removeJobLocked(i)
			message = "Engine restart confirmed"
			c.lastAction = message
			break
		}
	}
	if finished == nil && len(c.jobs) == 0 {
		c.lastAction = "Engine ready"
	}
	c.mu.Unlock()
	if finished != nil {
		c.notify([]Notification{{Title: "RouteLatch", Body: message}})
	}
}

// expireLocked evaluates the restart deadline. It returns the notifications
// the caller must deliver after releasing the mutex.
func (c *Controller) expireLocked(now time.Time) []Notification {
	var notes []Notification
	for i, j := range c.jobs {
		if !j.restart || now.Before(j.deadline) {
			continue
		}
		c.removeJobLocked(i)
		c.restarting = false
		// The generation may have changed. Do not let the old snapshot's ready
		// state enable management actions until a fresh status proves it.
		c.storeUnavailableLocked("restart unconfirmed")
		c.lastAction = "Engine restart unconfirmed"
		notes = append(notes, Notification{Title: "RouteLatch", Body: c.lastAction})
		break
	}
	return notes
}

// LifecycleEvents exposes the supervisor channel so a binder can forward each
// value to HandleEvent without holding a second reference to the adapter.
func (c *Controller) LifecycleEvents() <-chan LifecycleEvent {
	if c.opts.Lifecycle == nil {
		return nil
	}
	return c.opts.Lifecycle.Events()
}

// Tick exists for a binder that wants restart-timeout processing without
// applying a tree. View itself performs the same evaluation.
func (c *Controller) Tick() {
	c.mu.Lock()
	notes := c.expireLocked(c.opts.Now())
	c.mu.Unlock()
	c.notify(notes)
}

// Close cancels a running job and marks it interrupted. It does not contact
// the supervisor.
func (c *Controller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range c.jobs {
		j.Interrupted = true
		j.cancel()
	}
}

func (c *Controller) notify(notes []Notification) {
	if c.opts.Notifier == nil {
		return
	}
	for _, n := range notes {
		c.opts.Notifier.Notify(Notification{
			Title: SanitizeLabel(n.Title), Body: SanitizeHeader(n.Body), Persistent: n.Persistent,
		})
	}
}

func (c *Controller) notifyNow(body string) {
	c.notify([]Notification{{Title: "RouteLatch", Body: body}})
}

// ---------- synchronous execution ----------

func (c *Controller) runSync(ctx context.Context, action Action, target Target) (Result, error) {
	switch kindOf(action) {
	case kindTerminal:
		return c.openTerminal(ctx, action)
	case kindLocal:
		if action == ActionShowLogPath {
			return c.showLogPath()
		}
		if action == ActionModeAllProxyCancel {
			c.mu.Lock()
			c.pendingAllProxyConfirm = false
			message := "All proxy switch cancelled; mode unchanged"
			c.lastAction = message
			c.mu.Unlock()
			return Result{Status: ResultCompleted, Message: message}, nil
		}
		return Result{}, ErrBlocked
	case kindLifecycle:
		return c.runLifecycle(action)
	case kindRequest:
		return c.runRequest(ctx, action, target)
	default:
		return Result{}, ErrBlocked
	}
}

func (c *Controller) runLifecycle(action Action) (Result, error) {
	if c.opts.Lifecycle == nil {
		return c.failSync(action, ErrNoLifecycle)
	}
	c.mu.Lock()
	c.interruptLocked()
	c.mu.Unlock()
	if err := c.opts.Lifecycle.Quit(); err != nil {
		return c.failSync(action, err)
	}
	message := "Quit requested"
	if action == ActionQuitKeepDesktop {
		message = "Quit requested; desktop proxy kept"
	}
	c.mu.Lock()
	c.lastAction = SanitizeHeader(message)
	c.mu.Unlock()
	c.notifyNow(message)
	return Result{Status: ResultCompleted, Message: message}, nil
}

// openTerminal launches the CLI menu through the Terminal boundary. A missing
// terminal is an explicit, actionable outcome: the notification carries the
// exact manual command, and no shell or hidden fallback is attempted.
func (c *Controller) openTerminal(ctx context.Context, action Action) (Result, error) {
	if c.opts.Terminal == nil {
		return c.failSync(action, ErrTerminalUnavailable)
	}
	err := c.opts.Terminal.Open(ctx)
	if err == nil {
		message := "Terminal menu opened"
		c.mu.Lock()
		c.lastAction = message
		c.mu.Unlock()
		return Result{Status: ResultCompleted, Message: message}, nil
	}
	if !errors.Is(err, ErrNoTerminal) {
		return c.failSync(action, ErrTerminalUnavailable)
	}
	message := manualCommandNotification(c.opts.Terminal.ManualCommand())
	c.mu.Lock()
	c.lastAction = "No supported terminal found"
	c.mu.Unlock()
	c.notifyNow(message)
	return Result{}, ErrNoTerminal
}

func (c *Controller) showLogPath() (Result, error) {
	path := c.opts.Paths.Log
	if path == "" {
		c.mu.Lock()
		c.lastAction = "Log path unavailable"
		c.mu.Unlock()
		return Result{}, ErrBlocked
	}
	message := "Log: " + SanitizeHeader(path)
	c.mu.Lock()
	c.lastAction = "Log path shown"
	c.mu.Unlock()
	c.notifyNow(message)
	return Result{Status: ResultCompleted, Message: "Log path shown"}, nil
}

func (c *Controller) runRequest(ctx context.Context, action Action, target Target) (Result, error) {
	req, ok := requestFor(action, target)
	if !ok {
		return Result{}, ErrBlocked
	}
	callCtx, cancel := c.actionContext(ctx)
	defer cancel()
	env, err := c.call(callCtx, req)
	if err != nil {
		return c.failSync(action, err)
	}
	if action == ActionStopListening {
		// The service closed the probe engine while committing this mode; a
		// running probe job can no longer finish and must say so instead of
		// waiting for its own timeout or claiming a completed check.
		c.interruptProbeJob()
	}
	message := ""
	switch action {
	case ActionDesktopRefresh:
		var data control.DesktopData
		if err := decodeData(env, &data); err != nil {
			return c.failSync(action, err)
		}
		c.applyDesktop(desktopFromData(data))
		message = "Desktop status refreshed"
	case ActionEnvRefresh:
		var data control.EnvStateData
		if err := decodeData(env, &data); err != nil {
			return c.failSync(action, err)
		}
		c.applyProxyEnv(proxyEnvFromData(data))
		message = "Env proxy status refreshed"
	case ActionRuleSetKind:
		var data control.RuleSetKindData
		if err := decodeData(env, &data); err == nil {
			message = ruleSetKindResultLabel(data)
		}
	case ActionProposalsClear, ActionProposalsClearAll:
		var data control.ProposalStatusData
		if err := decodeData(env, &data); err == nil {
			message = fmt.Sprintf("Cleared %d proposals", data.Cleared)
		}
	case ActionRuleRemove:
		var data control.RuleRemoveData
		if err := decodeData(env, &data); err == nil {
			message = fmt.Sprintf("Rule removed (%d connections closed)", data.Closed)
		}
	case ActionPoolRemove:
		var data control.PoolRemoveData
		if err := decodeData(env, &data); err == nil {
			message = fmt.Sprintf("Exit removed (%d connections closed)", data.Closed)
		}
	case ActionModeTargeted:
		message = "Mode: targeted"
	case ActionModeAllProxy, ActionModeAllProxyConfirm:
		message = "Mode: all proxy"
	case ActionModeAllProxyCancel:
		message = "All proxy switch cancelled; mode unchanged"
	case ActionModeAllDirect:
		message = "Mode: all direct"
	case ActionStopListening:
		message = "Stopped listening"
	case ActionProposalAccept:
		message = "Proposal accepted"
		if p, ok := c.proposalSnapshot(target.ProposalID); ok && p.Kind == contract.ProposalUnroute {
			message = "Unroute accepted; rule removed"
		}
	case ActionProposalAcceptSuffix:
		message = "Proposal accepted as a domain suffix"
		if p, ok := c.proposalSnapshot(target.ProposalID); ok && p.Kind == contract.ProposalUnroute {
			message = "Unroute accepted; rule removed"
		}
	case ActionProposalReject:
		message = "Proposal rejected"
	case ActionPoolSelectAuto:
		message = "Automatic exit selection restored"
	case ActionPoolSelect:
		message = "Exit pinned"
	case ActionPoolRerank:
		message = "Pool re-ranked"
	case ActionUDPMode:
		var data control.UDPModeData
		if err := decodeData(env, &data); err != nil {
			return c.failSync(action, err)
		}
		c.applyUDPMode(data.UDPMode)
		message = udpModeResultLabel(data.UDPMode, data.Closed)
	}
	if message == "" {
		message = "Done: " + action.String()
	}
	message = SanitizeHeader(message)
	c.mu.Lock()
	c.lastAction = message
	c.mu.Unlock()
	c.notifyNow(message)
	return Result{Status: ResultCompleted, Message: message}, nil
}

func (c *Controller) proposalSnapshot(id contract.ProposalID) (Proposal, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.proposalByIDLocked(id)
}

func (c *Controller) failSync(action Action, err error) (Result, error) {
	message := "Failed: " + errorKindLabel(err)
	c.mu.Lock()
	c.lastAction = SanitizeHeader(message)
	c.mu.Unlock()
	c.notifyNow(message)
	return Result{}, err
}

// ---------- job execution ----------

func (c *Controller) jobRequest(ctx context.Context, j *job, action Action, target Target) (string, error) {
	req, ok := requestFor(action, target)
	if !ok {
		return "", ErrBlocked
	}
	if action == ActionPoolScan {
		return c.jobPoolScan(ctx, j, req)
	}
	env, err := c.call(ctx, req)
	if err != nil {
		return "", err
	}
	switch action {
	case ActionDoctor:
		var data control.DoctorData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		checks := checksFromData(data)
		warn, failed := 0, 0
		for _, ch := range checks {
			switch ch.Status {
			case "warn":
				warn++
			case "error":
				failed++
			}
		}
		c.mu.Lock()
		c.snap.Doctor = checks
		c.mu.Unlock()
		return fmt.Sprintf("Doctor finished: %d warnings, %d errors", warn, failed), nil
	case ActionDesktopSet, ActionDesktopRestore:
		var data control.DesktopData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		c.applyDesktop(desktopFromData(data))
		if action == ActionDesktopSet {
			return "Desktop proxy set", nil
		}
		// A key the user changed is deliberately left untouched, so a plain
		// "restored" would overstate the result. The service notice means there
		// was nothing to restore; use fixed tray text rather than caller text.
		return desktopRestoreSummary(data, "Desktop proxy"), nil
	case ActionDesktopClear:
		var data control.DesktopData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		c.applyDesktop(desktopFromData(data))
		switch {
		case len(data.UserModified) > 0:
			return "Desktop proxy not cleared; " + userModifiedSummary(len(data.UserModified)), nil
		case len(data.Failed) > 0:
			return "Desktop proxy could not be cleared", nil
		case len(data.ClearedKeys) > 0:
			return "Desktop proxy cleared", nil
		case data.Notice != "":
			// Already disabled or nothing to clear: say so instead of claiming
			// a write that did not happen.
			return "Desktop proxy: " + SanitizeLabel(data.Notice), nil
		case data.Cleared:
			return "Desktop proxy cleared", nil
		default:
			return "Desktop proxy could not be cleared", nil
		}
	case ActionEnvSet:
		var data control.EnvStateData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		c.applyProxyEnv(proxyEnvFromData(data))
		return envProxySetSummary(data), nil
	case ActionPoolRefresh:
		return "Sources refreshed", nil
	case ActionPoolTest, ActionPoolTestAll, ActionPoolTestFirst20:
		var data control.PoolTestData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		if data.Truncated {
			// A canceled or timed-out probe leaves the batch incomplete. Say
			// that instead of reporting a finished test with fewer rows.
			return fmt.Sprintf("Pool test stopped early (%d results; some probes were canceled or timed out)", len(data.Results)), nil
		}
		return fmt.Sprintf("Pool test finished (%d results)", len(data.Results)), nil
	case ActionProposalRecheck:
		return "Proposal rechecked", nil
	case ActionTunEnable, ActionTunDisable:
		var data contract.TunStatus
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		c.applyTun(tunFromStatus(data))
		if action == ActionTunDisable {
			// A successful disable normally reports off, but the contract also
			// allows an unresolved helper to leave coverage unavailable. Never
			// turn that into an "off" claim.
			switch data.State {
			case contract.TunOff:
				return "System-wide coverage off", nil
			case contract.TunStopping:
				return "System-wide coverage stopping", nil
			default:
				return "System-wide coverage not confirmed off", nil
			}
		}
		switch data.State {
		case contract.TunOn:
			return "System-wide coverage on", nil
		case contract.TunStarting:
			return "System-wide coverage starting", nil
		default:
			return "System-wide coverage not active", nil
		}
	case ActionBackup:
		return "Backup created", nil
	default:
		return "Done: " + action.String(), nil
	}
}

func (c *Controller) jobPoolScan(ctx context.Context, j *job, req control.Request) (string, error) {
	cursor := 0
	tested := 0
	skipped := 0
	total := 0
	rows := 0
	canceled := 0
	for {
		callReq := req
		callReq.Offset = cursor
		env, err := c.call(ctx, callReq)
		if err != nil {
			return "", err
		}
		var data control.PoolScanData
		if err := decodeData(env, &data); err != nil {
			return "", err
		}
		for _, row := range data.Results {
			rows++
			if row.Outcome == contract.OutcomeCanceled {
				canceled++
			}
		}
		total = data.Total
		tested += data.Tested
		skipped += data.Skipped
		c.setJobName(j, fmt.Sprintf("pool check %d/%d", tested+skipped, total))
		if data.Next < 0 || (data.Tested == 0 && data.Skipped == 0) || data.Next <= cursor {
			break
		}
		cursor = data.Next
	}
	// A page that makes no progress or a scan whose every row was canceled did
	// no useful work; never report it as a completed check. An exit the scan
	// could not verify is reported, never counted as checked.
	if total > 0 && tested == 0 {
		if skipped > 0 {
			return "", &contract.Failure{
				Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
				Message: fmt.Sprintf("pool check verified none of %d exits: %d need a configured egress target", total, skipped),
			}
		}
		return "", &contract.Failure{
			Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("pool check stopped without testing any of %d exits", total),
		}
	}
	if rows > 0 && canceled == rows {
		return "", &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("all %d probe results of the pool check were canceled", canceled),
		}
	}
	if skipped > 0 {
		if canceled > 0 {
			return fmt.Sprintf("Pool checked (%d of %d exits; %d unverified, %d probes canceled)", tested, total, skipped, canceled), nil
		}
		return fmt.Sprintf("Pool checked (%d of %d exits; %d unverified: no egress target)", tested, total, skipped), nil
	}
	if canceled > 0 {
		return fmt.Sprintf("Pool checked (%d of %d exits; %d probes canceled)", tested, total, canceled), nil
	}
	return fmt.Sprintf("Pool checked (%d exits)", tested), nil
}

func (c *Controller) setJobName(j *job, name string) {
	c.mu.Lock()
	if c.jobIndexLocked(j) >= 0 {
		j.Name = name
	}
	c.mu.Unlock()
}

func (c *Controller) jobAutostart(ctx context.Context) (string, error) {
	c.mu.Lock()
	enabled := c.snap.Autostart.Enabled
	disabled := c.autostartDisabledLocked()
	c.mu.Unlock()
	if disabled != "" {
		return "", ErrBlocked
	}
	ctx, cancel := context.WithTimeout(ctx, c.opts.ActionTimeout)
	defer cancel()
	var status autostart.Status
	var err error
	if enabled {
		status, err = c.opts.Autostart.Disable(ctx)
	} else {
		status, err = c.opts.Autostart.Enable(ctx)
	}
	if err != nil {
		return "", err
	}
	c.applyAutostart(autostartFromData(status))
	if enabled {
		return "Start at login disabled", nil
	}
	return "Start at login enabled", nil
}

func (c *Controller) jobQuitRestore(ctx context.Context) (string, error) {
	callCtx, cancel := c.actionContext(ctx)
	env, err := c.call(callCtx, control.Request{Op: control.OpDesktopRestore})
	cancel()
	if err != nil {
		return "", err
	}
	outcome := "desktop proxy restore result unknown"
	var data control.DesktopData
	if err := decodeData(env, &data); err == nil {
		c.applyDesktop(desktopFromData(data))
		outcome = desktopRestoreSummary(data, "desktop proxy")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if c.opts.Lifecycle == nil {
		return "", ErrNoLifecycle
	}
	if err := c.opts.Lifecycle.Quit(); err != nil {
		return "", err
	}
	return "Quit requested; " + outcome, nil
}

// desktopRestoreSummary describes exactly what a restore result did: a no-op
// reported by the service, a partial or absent restore that left user-modified
// settings untouched, a full restore, or a success that touched no key. It never
// turns a partial or absent restore into a full-restore claim
// (docs/contracts.md §7.3).
func desktopRestoreSummary(data control.DesktopData, subject string) string {
	switch {
	case data.Notice != "":
		return subject + ": nothing to restore"
	case len(data.UserModified) > 0 && len(data.Restored) == 0:
		return subject + ": no setting restored; " + userModifiedSummary(len(data.UserModified))
	case len(data.UserModified) > 0:
		return subject + " restored; " + userModifiedSummary(len(data.UserModified))
	case len(data.Restored) > 0:
		return subject + " restored"
	default:
		return subject + ": no setting was restored"
	}
}

func userModifiedSummary(n int) string {
	if n == 1 {
		return "1 user-modified setting left unchanged"
	}
	return fmt.Sprintf("%d user-modified settings left unchanged", n)
}

// udpModeResultLabel reports the applied preference and the live switch's
// close evidence, without presenting the absence of closes as a separate
// outcome. It carries no destination (D21).
func udpModeResultLabel(mode contract.UDPMode, closed control.CloseData) string {
	message := "UDP mode: " + udpModeWord(mode)
	if closed.Count > 0 {
		message += " · " + closedFlowLabel(closed.Count)
	}
	if closed.Pending > 0 {
		message += fmt.Sprintf(" · %d pending closed", closed.Pending)
	}
	return message
}

func closedFlowLabel(n int) string {
	if n == 1 {
		return "1 flow closed"
	}
	return fmt.Sprintf("%d flows closed", n)
}

// envProxySetSummary reports the persisted wish and the derived file state. A
// drifted file is named as drift instead of being reported as applied.
func envProxySetSummary(d control.EnvStateData) string {
	message := "Env proxy: " + string(d.Mode.Effective())
	switch {
	case hasEnvFileDrift(d.Files):
		message += " · drift"
	case d.Applied:
		message += " · applied"
	default:
		message += " · not applied"
	}
	return message
}

func hasEnvFileDrift(files []control.EnvFileData) bool {
	for _, f := range files {
		if f.Drifted {
			return true
		}
	}
	return false
}

// ruleSetKindResultLabel names the converted target kind. It never includes the
// rule operand, so the outcome stays destination-free (D21).
func ruleSetKindResultLabel(d control.RuleSetKindData) string {
	message := "Rule kind changed"
	switch d.Rule.Kind {
	case contract.RuleDomainSuffix:
		message = "Rule converted to a domain suffix"
	case contract.RuleDomain:
		message = "Rule converted to an exact domain"
	}
	if d.Closed > 0 {
		message += " · " + closedFlowLabel(d.Closed)
	}
	return message
}

// ---------- pool groups ----------

// poolGroupLocked returns one group in display order. Healthy and reachable
// rows are ordered by measured delay (zero/unknown last), so a checked list
// shows its best exit first; the other groups keep the stable user order.
func (c *Controller) poolGroupLocked(section Section) []PoolRow {
	var out []PoolRow
	for _, row := range c.snap.Pool.Rows {
		if poolGroupOf(row) == section {
			out = append(out, row)
		}
	}
	if section == SectionPoolHealthy || section == SectionPoolReachable {
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i].DelayMS, out[j].DelayMS
			if (a == 0) != (b == 0) {
				return a != 0
			}
			if a != b {
				return a < b
			}
			return false
		})
	}
	return out
}

// poolGroupOf maps one row to its menu group. Reachable is a display view of
// endpoint evidence; it does not change the record status or the selection.
func poolGroupOf(row PoolRow) Section {
	switch row.Status {
	case contract.RecordHealthy:
		return SectionPoolHealthy
	case contract.RecordCooling:
		return SectionPoolCooling
	case contract.RecordUnsupported, contract.RecordInvalid:
		return SectionPoolUnusable
	default:
		if row.Reachable {
			return SectionPoolReachable
		}
		return SectionPoolUntested
	}
}

// ---------- fingerprint ----------

type fingerprintPayload struct {
	Engine                 EngineState
	Detail                 string
	Status                 Status
	Rules                  []Rule
	Bypass                 []Rule
	Pool                   PoolView
	Proposals              []Proposal
	Desktop                DesktopView
	Autostart              AutostartView
	Env                    EnvView
	ProxyEnv               EnvProxyView
	Config                 ConfigView
	Paths                  Paths
	Doctor                 []Check
	Jobs                   []Job
	LastAction             string
	Restarting             bool
	IsLoaded               bool
	ListsKnown             bool
	PendingAllProxyConfirm bool
}

func (c *Controller) menuFingerprintLocked(engine EngineState) string {
	payload := fingerprintPayload{
		Engine:                 engine,
		Detail:                 c.snap.EngineDetail,
		Status:                 c.snap.Status,
		Rules:                  c.snap.Rules,
		Bypass:                 c.snap.Bypass,
		Pool:                   c.snap.Pool,
		Proposals:              c.snap.Proposals,
		Desktop:                c.snap.Desktop,
		Autostart:              c.snap.Autostart,
		Env:                    c.snap.Env,
		ProxyEnv:               c.snap.ProxyEnv,
		Config:                 c.snap.Config,
		Paths:                  c.snap.Paths,
		Doctor:                 c.snap.Doctor,
		Jobs:                   copyJobs(c.jobs),
		LastAction:             c.lastAction,
		Restarting:             c.restarting,
		IsLoaded:               c.snap.Engine != EngineLoading,
		ListsKnown:             c.snap.ListsKnown,
		PendingAllProxyConfirm: c.pendingAllProxyConfirm,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "marshal-error"
	}
	return hashBytes(raw)
}

func hashBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
