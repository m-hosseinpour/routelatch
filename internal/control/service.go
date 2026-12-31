// Package control owns the management surface and the service orchestration
// that sits between the persisted state, the routing policy, the connection
// registry and the network packages (docs/contracts.md §2.6, §4.6, §7).
//
// The service is the only writer: every CLI and menu mutation reaches it over
// the protected Unix socket. It applies a committed policy snapshot, sweeps
// conflicting live and pending connections, and only then reports success.
package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"routelatch/internal/conns"
	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/egress"
	"routelatch/internal/engine"
	"routelatch/internal/frontend"
	"routelatch/internal/imports"
	"routelatch/internal/platform"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
	"routelatch/internal/proposals"
	"routelatch/internal/routing"
	"routelatch/internal/store"
	"routelatch/internal/systemproxy"
)

// SystemProxyClient is the engine-side seam for the optional root helper. It is
// intentionally small so tests can provide a fake without touching /etc.
type SystemProxyClient interface {
	Apply(ctx context.Context, proxy string) (systemproxy.Result, error)
	Revert(ctx context.Context) (systemproxy.Result, error)
	Status(ctx context.Context, proxy string) (systemproxy.Result, error)
}

// Options wires the service. Store is the single writer; Direct is an optional
// test seam (production builds the loopback-aware direct dialer).
type Options struct {
	Store  *store.Store
	Paths  store.Paths
	Now    func() time.Time
	Direct contract.Dialer
	// Sidecar is an optional injected runtime for hysteria2 exits. It mirrors
	// the Direct test seam: when set, the service uses it instead of building a
	// sing-box runtime from the configured executable path.
	Sidecar contract.SidecarRuntime
	// External is an optional injected external-engine runtime. When set, the
	// service uses it instead of building the process-backed runtime; the
	// executable gate is still enforced, so a test still needs a resolvable
	// executable that reports a version.
	External engine.ExternalRuntime
	// SidecarExecutable overrides the sing-box executable path. Production
	// leaves it empty and uses the environment/packaged-location resolver in
	// sidecar.go. An absent executable makes hysteria2 exits fail closed.
	SidecarExecutable string
	// LogOutput is the foreground log stream. Production passes stdout; tests
	// pass io.Discard. The file log is always at Paths.LogDir/routelatch.log.
	LogOutput io.Writer
	// TrayProbe and PIDFDProbe report app-mode capability for the doctor
	// checks. The CLI injects internal/app's probes; a nil probe is reported
	// as "not probed" rather than treated as available. TrayProbe is
	// context-aware because a busy session bus must not hold the doctor
	// operation.
	TrayProbe  func(context.Context) error
	PIDFDProbe func() error
	// ProxyEnv manages the system-wide proxy environment files and the live
	// systemd user environment (D49). Production `run` passes
	// platform.NewProxyEnvManager(); nil keeps the feature unavailable in this
	// process (offline helpers and unit tests), and the env operations report
	// that instead of touching an unknown home directory.
	ProxyEnv *platform.ProxyEnvManager
	// SystemProxy is the optional root-helper layer for APT/DNF5 (D62).
	// Production passes systemproxy.NewClient(); nil reports the layer as
	// unavailable without changing the user-level applied state.
	SystemProxy SystemProxyClient
	// Tun is the TUN control seam. Production passes the internal/tun client;
	// a nil runtime keeps the honest R16-B fallback (off/unavailable, enable
	// unsupported) and the TUN lifecycle becomes a no-op.
	Tun contract.TunRuntime
	// Bypass is the process dial controller that binds RouteLatch's own
	// non-loopback dials to the physical interface while TUN is active. Nil
	// uses egress.Default.
	Bypass *egress.Controller
	// PhysicalInterface and TunBindingCheck are injectable for tests. Nil uses
	// egress.DiscoverInterface and egress.KernelSupported.
	PhysicalInterface func() (string, error)
	TunBindingCheck   func() error
	// UpdateChecker and UpdateInstaller are direct test seams for the release
	// checks and verified installs. UpdateFactory is the production seam that
	// receives the service's egress dial; nil keeps automatic checks off and
	// status reports "not checked".
	UpdateChecker   UpdateChecker
	UpdateInstaller UpdateInstaller
	UpdateFactory   UpdateFactory
	// TunTargetLive reports whether a loopback listener is accepting on an
	// already-sanitized host:port. It is the live-target check that keeps one
	// engine from disabling coverage a different instance is serving
	// (docs/contracts.md §10.4). Nil dials the target with a short timeout.
	TunTargetLive func(target string) bool
	// TunLinkPresent reports whether the pinned rl-tun0 link exists. A missing
	// control socket alone is not proof that no overlay survives, so startup
	// and Quit keep the engine bypass unless the link is also absent. Nil checks
	// the pinned interface name (§10.4).
	TunLinkPresent func() bool
	// MAC is the optional MAC-randomization seam. Production passes
	// NewMACController(StateDir); nil reports the feature as unavailable
	// instead of constructing a real client and touching NetworkManager.
	MAC MACController
	// PreserveTunOnShutdown keeps an active TUN service/routes when this
	// process exits for a supervisor-managed engine restart. Supervisor Quit
	// writes TunShutdownMarker first, which turns the ordinary disable path
	// back on. A direct engine (run --headless without supervisor) leaves this
	// false so Quit always closes coverage.
	PreserveTunOnShutdown bool
	TunShutdownMarker     string
	// DNSDial is an optional test seam for the DNS-egress exception dial used
	// by the forwarder. Production leaves it nil and dials the validated
	// resolver IP through the current pool selector.
	DNSDial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Service implements Handler and owns the in-process runtime.
type Service struct {
	store *store.Store
	paths store.Paths
	now   func() time.Time

	reg       *conns.Registry
	props     *proposals.Registry
	refresher *imports.Refresher

	engine   *engine.Engine
	fe       *frontend.Frontend
	prober   *probes.Engine
	diag     *diagnostics.Manager
	pool     contract.PoolDialer
	reranker *pool.Dialer
	direct   contract.Dialer
	// sidecar is the runtime for hysteria2 exits. It is nil when no executable
	// is configured, in which case the engine fails those exits closed.
	sidecar contract.SidecarRuntime
	// external is the runtime for Xray-native exits. There is no embedded
	// routing engine; nil or a nil runtime with externalReason explains the
	// fail-closed refusal.
	external         engine.ExternalRuntime
	externalInjected engine.ExternalRuntime
	externalVersion  string
	// externalVersionMu guards the version string that status and release
	// checks read outside opMu.
	externalVersionMu sync.RWMutex
	externalReason    string
	externalFailure   string
	externalStarted   bool
	externalRequired  bool
	engineMode        string
	// sidecarPath is the resolved sing-box executable, kept for the update
	// status view even when the runtime is injected or failed to configure.
	sidecarPath string
	// updateChecker/updateInstaller are nil when this process has no update
	// seam (offline helpers and unit tests); automatic checks then stay off and
	// status reports "not checked".
	updateChecker   UpdateChecker
	updateInstaller UpdateInstaller
	updates         updateState
	// versions caches engine version probes so a status poll (the tray polls
	// every 2s) does not exec an engine on every call. Install and configuration
	// changes invalidate it; a restart starts empty.
	versions engineVersionCache
	// bgCtx/bgWG own the automatic release check and its installs. Close
	// cancels and joins the work so a shutdown never leaves a check or an
	// install running mid-commit.
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgMu     sync.Mutex
	bgClosed bool
	bgWG     sync.WaitGroup
	// externalTransient marks a start whose external runtime was replaced by
	// the fail-closed stand-in (gate failure or runtime setup failure). The
	// engine then excludes every Xray-native exit with external_unavailable,
	// but that verdict is per-session: it must not be persisted, so the next
	// engine start retries those exits without a refresh or re-import.
	externalTransient bool
	// tun is nil when no runtime is wired; the R16-B operations remain callable
	// and report unavailable/off rather than claiming activation.
	tun contract.TunRuntime
	// bypass binds RouteLatch's own dials to the physical interface while TUN
	// is active. The external Xray process receives the same interface through
	// its generated config.
	bypass *egress.Controller
	// tunBypassInterface is the physical interface discovered for the active
	// TUN bypass. The external Xray process receives the same name so its
	// outbounds use sockopt.interface and cannot loop through TUN.
	tunBypassInterface string
	// discoverInterface and bindingCheck are the TUN bypass feasibility seams.
	discoverInterface func() (string, error)
	bindingCheck      func() error
	// tunTargetLive and tunLinkPresent distinguish coverage owned by another
	// engine from crash-left coverage this one may remove (§10.4). The link
	// check also keeps a missing socket from being read as proof of no
	// coverage while rl-tun0 still holds routes.
	tunTargetLive  func(target string) bool
	tunLinkPresent func() bool
	// preserveTunOnShutdown and tunShutdownMarker distinguish a supervisor
	// restart (keep coverage fail-closed) from Quit (disable first).
	preserveTunOnShutdown bool
	tunShutdownMarker     string
	// tunBypassReason records a failed engine-egress bypass so status can tell
	// the truth even when the service itself is off.
	tunBypassReason contract.TunReason
	// tunCoverageUncertain is set when a startup could not prove that crash-left
	// coverage is off. It keeps the egress bypass active and makes status/doctor
	// say so instead of claiming a clean off state.
	tunCoverageUncertain bool
	// dns owns the loopback forwarder lifetime and its in-memory runtime view
	// (docs/contracts.md §12.3). It is separate from TUN coverage and mode:
	// DNS is an independent switch and never bumps PolicyVersion.
	dns          dnsRuntime
	dnsDial      func(ctx context.Context, network, addr string) (net.Conn, error)
	runtimeSince time.Time
	// dnsSwapHook is a test observability seam called while a resolver/target
	// swap is in the applying state.
	dnsSwapHook func()

	snap   atomic.Pointer[contract.Snapshot]
	policy atomic.Pointer[routing.Policy]

	opMu    sync.Mutex // serializes command-level mutations and their sweeps
	propsMu sync.Mutex // serializes proposal decisions and the rule they confirm
	// pubMu orders every "store result -> s.snap" publication. Without one
	// publisher, a health or proposal write could publish an older snapshot
	// after a mode commit and make the in-memory mode regress (§4.4).
	pubMu sync.Mutex

	// fenceMu orders policy publication against a pool dial's admission and
	// completion checks. It is held only for those short checks, never across
	// the dial, so a mode/rule change can commit and sweep at once: the sweep
	// cancels a pending dial through the handle context instead of waiting for
	// its deadline (docs/contracts.md §2.6, §3.4). A dial that still finishes
	// against a superseded version is rejected and closed by fencedPool.
	fenceMu sync.RWMutex

	// usageMu guards the per-exit coalescing map for real-usage health
	// evidence; it is separate from pubMu so the data path never waits for a
	// store write to decide whether to record.
	usageMu sync.Mutex
	usageAt map[contract.ExitID]time.Time

	// udpWarnMu guards the in-memory 60s warning window for the UDP data path;
	// udpSwitchMu serializes live udp_mode switches (docs/contracts.md §11.2).
	udpWarnMu   sync.Mutex
	udpWarnAt   map[contract.UDPWarning]time.Time
	udpSwitchMu sync.Mutex
	// udpModeMismatch records a failed live rollback after a config write
	// failed. It is guarded by opMu and keeps status from presenting the
	// mismatch as success (docs/contracts.md §11.2 guarantee 3).
	udpModeMismatch bool

	// egressMu guards the in-memory timestamp of the last approved-egress dial
	// failure. It is never persisted and never feeds health or ranking; status
	// only reports it for a bounded TTL (docs/contracts.md R-28).
	egressMu       sync.Mutex
	egressFailedAt time.Time

	logger  *serviceLogger
	logPath string
	logErr  error

	trayProbe  func(context.Context) error
	pidfdProbe func() error
	// proxyEnv is nil when this process does not own the user environment
	// (offline helpers, tests). env.status then reports unavailable.
	proxyEnv *platform.ProxyEnvManager
	// systemProxy is nil when this process was not wired with the optional
	// root helper client; env.status reports the layer as unavailable.
	systemProxy SystemProxyClient
	// systemProxyFilesPresent is a read-only check used when the helper socket
	// is unavailable. Nil uses systemproxy.ManagedFilesPresent; tests inject a
	// hermetic result instead of reading the host's /etc.
	systemProxyFilesPresent func() bool
	// mac is nil when this process has no MAC seam; the MAC operations then
	// report the feature as unavailable instead of panicking.
	mac MACController
	// desktopAdapter is a test seam for the desktop proxy adapter. Production
	// code leaves it nil and gets the platform ExecRunner.
	desktopAdapter func(platform.HealthChecker) *platform.DesktopAdapter

	httpListen    string
	socksListen   string
	httpAddr      string
	socksAddr     string
	listenersOpen bool
	stopped       bool
	// stoppedByThisProcess distinguishes "I closed the engine here" (only a
	// new process may leave stopped, §2.7) from a process that started in the
	// persisted stopped state and has not yet opened the engine at all.
	stoppedByThisProcess bool

	probeStop   chan struct{}
	probeDone   chan struct{}
	probeCancel context.CancelFunc
	probeOnce   sync.Once
	// probeTicks is an optional test seam replacing the 30s ticker. Production
	// leaves it nil and uses the real ticker.
	probeTicks <-chan time.Time

	// guardianMu guards the memory-only pool-availability alert. It is never
	// persisted and never changes policy (docs/contracts.md §2.4).
	guardianMu sync.Mutex
	guardian   guardianAlert
}

// NewService loads the snapshot, builds the initial policy and creates an
// empty in-memory proposal registry. It does not start the engine or listeners;
// StartNetwork does that. Proposals are deliberately not restored from the
// snapshot: a destination is never persisted, so a restart starts with no
// proposal history (D21).
func NewService(ctx context.Context, opts Options) (*Service, error) {
	if opts.Store == nil {
		return nil, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "control.new", Message: "service has no store"}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	bypass := opts.Bypass
	if bypass == nil {
		bypass = egress.Default
	}
	discoverInterface := opts.PhysicalInterface
	if discoverInterface == nil {
		discoverInterface = egress.DiscoverInterface
	}
	bindingCheck := opts.TunBindingCheck
	if bindingCheck == nil {
		bindingCheck = egress.KernelSupported
	}
	targetLive := opts.TunTargetLive
	if targetLive == nil {
		targetLive = tunTargetListening
	}
	linkPresent := opts.TunLinkPresent
	if linkPresent == nil {
		linkPresent = tunLinkExists
	}
	// Subscription fetches are engine egress too: they must leave through the
	// physical interface while TUN is active (§10.6).
	fetcher := imports.NewFetcherWithDialer(func(ctx context.Context, network, address string) (net.Conn, error) {
		return bypass.Dialer(contract.SourceConnectTimeout).DialContext(ctx, network, address)
	})
	snap, err := opts.Store.Load(ctx)
	if err != nil {
		return nil, withResidueNote(err, opts.Store.Residue())
	}
	if !validMode(snap.State.Mode) {
		return nil, &contract.Failure{Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "control.new", Message: "state has an unknown routing mode"}
	}
	if err := proposals.ValidateRejections(snap.State.RejectedProposals); err != nil {
		return nil, &contract.Failure{Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "control.new", Message: "state has an invalid permanently rejected proposal", Err: err}
	}
	if proposals.PruneUnrouteRejections(&snap.State) {
		pruned, perr := opts.Store.Mutate(ctx, func(st *contract.State) error {
			proposals.PruneUnrouteRejections(st)
			return nil
		})
		if perr != nil {
			return nil, perr
		}
		snap = pruned
	}
	policy, err := routing.NewPolicy(snap.State.PolicyVersion, routing.Config{
		Mode: snap.State.Mode, Rules: snap.State.Rules, Bypass: snap.State.Bypass,
		SelfPorts: selfPorts(snap.Config),
	})
	if err != nil {
		return nil, err
	}
	props := proposals.New(opts.Now)
	reg := conns.New()
	reg.SetPolicyVersion(snap.State.PolicyVersion)
	refresher := imports.NewRefresher(opts.Store, fetcher)
	s := &Service{
		store: opts.Store, paths: opts.Paths, now: opts.Now,
		reg: reg, props: props,
		refresher:             refresher,
		direct:                opts.Direct,
		tun:                   opts.Tun,
		bypass:                bypass,
		discoverInterface:     discoverInterface,
		bindingCheck:          bindingCheck,
		tunTargetLive:         targetLive,
		tunLinkPresent:        linkPresent,
		preserveTunOnShutdown: opts.PreserveTunOnShutdown,
		tunShutdownMarker:     opts.TunShutdownMarker,
		dnsDial:               opts.DNSDial,
		runtimeSince:          opts.Now().UTC(),
		httpListen:            snap.Config.HTTPListen, socksListen: snap.Config.SOCKSListen,
		stopped:   snap.State.Mode == contract.ModeStopped,
		trayProbe: opts.TrayProbe, pidfdProbe: opts.PIDFDProbe,
		proxyEnv:         opts.ProxyEnv,
		systemProxy:      opts.SystemProxy,
		mac:              opts.MAC,
		externalInjected: opts.External,
		engineMode:       engineModeExternal,
	}
	s.snap.Store(&snap)
	s.policy.Store(policy)
	props.SetPermanentRejectionLookup(s.permanentlyRejectedID)
	s.bgCtx, s.bgCancel = context.WithCancel(context.Background())
	s.httpAddr = snap.Config.HTTPListen
	s.socksAddr = snap.Config.SOCKSListen
	// The preview must validate the exact document this process would start,
	// including the opt-in TLS fragment, so import and engine agree.
	refresher.BuildCheck = s.buildCheck
	// The engine mode is external only; initExternal re-validates the gate and
	// publishes the runtime once StartNetwork runs.
	paths := opts.Paths
	if paths.LogDir == "" {
		paths = opts.Store.Paths()
	}
	s.logPath = filepath.Join(paths.LogDir, "routelatch.log")
	out := opts.LogOutput
	if out == nil {
		out = os.Stdout
	}
	logger, logErr := newServiceLogger(s.logPath, snap.Config.LogLevel, out)
	s.logger = logger
	s.logErr = logErr
	if logErr != nil {
		s.logger.Logf(levelWarning, "log.open", "operational log is unavailable at %s: %s; the service continues", s.logPath, logErr.Error())
	}
	s.logger.Logf(levelInfo, "service.init", "mode=%s policy=%d", snap.State.Mode, snap.State.PolicyVersion)
	s.initUpdates(opts)
	// Resolve the hysteria2 sidecar here, not at the cmd layer: NewService is
	// the single owner of runtime wiring. No executable means a nil runtime,
	// which makes the engine exclude (never silently direct) hysteria2 exits.
	s.initSidecar(opts, paths)
	if residue := s.store.Residue(); residue.Rewritten > 0 || len(residue.Warnings) > 0 {
		// Only counts reach the log; doctor carries the destination-free detail.
		if residue.Rewritten > 0 {
			s.logger.Logf(levelInfo, "residue.scrub", "legacy proposal history removed from %d file(s)", residue.Rewritten)
		}
		if len(residue.Warnings) > 0 {
			s.logger.Logf(levelWarning, "residue.warning", "%d legacy file(s) were left untouched; run 'doctor' for details", len(residue.Warnings))
		}
	}
	return s, nil
}

// withResidueNote appends the destination-free residue warnings Open recorded
// to a load failure, so doctor can still name an unreadable legacy file whose
// corrupt live state prevents the normal checks from running.
func withResidueNote(err error, residue store.Residue) error {
	note := residue.Note()
	if note == "" {
		return err
	}
	var failure *contract.Failure
	if errors.As(err, &failure) {
		copy := *failure
		copy.Message = failure.Message + "; legacy proposal residue: " + note
		return &copy
	}
	return fmt.Errorf("%w (legacy proposal residue: %s)", err, note)
}

// stoppedFailure rejects operations that would touch the network while the
// service has no engine or listener (docs/contracts.md §6.3). It reads the flag
// under opMu so a concurrent stop is observed.
func (s *Service) stoppedFailure(op string) error {
	s.opMu.Lock()
	stopped := s.stopped
	s.opMu.Unlock()
	if !stopped {
		return nil
	}
	return &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: op, Message: "service is stopped; no network operation is available until a restart"}
}

// Store exposes the writer for the run command's offline lifecycle.
func (s *Service) Store() *store.Store { return s.store }

// Snapshot returns the current consistent view.
func (s *Service) Snapshot() contract.Snapshot {
	if p := s.snap.Load(); p != nil {
		return *p
	}
	return contract.Snapshot{}
}

// poolEndpoint reports whether dst is exactly one of the imported exits'
// server addresses. Diagnostics must not propose a rule for these addresses:
// the exit dial itself is direct/bypass, so a rule cannot repair the exit and
// can only route user traffic to it through the pool (D65). Only Record.Server
// is compared; SNI/Host are camouflage names, not endpoints.
func (s *Service) poolEndpoint(dst contract.Destination) bool {
	return pool.EndpointMatches(s.Snapshot().State.Records, dst)
}

// permanentlyRejectedID reports whether the persisted permanent rejection list
// contains id (D92). It reads the published snapshot, so the diagnostics
// manager and the proposal registry observe committed rejections only.
func (s *Service) permanentlyRejectedID(id contract.ProposalID) bool {
	return proposals.HasRejection(s.Snapshot().State.RejectedProposals, id)
}

func (s *Service) routePermanentlyRejected(dst contract.Destination) bool {
	return s.permanentlyRejectedID(proposals.StableID(dst))
}

// diagnosticsOptions is the single wiring point for the diagnostics manager.
// It stays separate so a test can prove that production supplies the live pool
// endpoint guard, not just that the guard works when wired by hand.
func (s *Service) diagnosticsOptions(prober contract.Prober) diagnostics.Options {
	return diagnostics.Options{
		Prober: prober, Router: routerView{s: s}, Store: s.props,
		Config:                func() contract.DiagnosticsConfig { return s.Snapshot().Config.Diagnostics },
		ProbeConfig:           func() contract.ProbeConfig { return s.Snapshot().Config.Probes },
		Mode:                  func() contract.Mode { return s.Snapshot().State.Mode },
		PolicyVersion:         func() contract.PolicyVersion { return s.policy.Load().PolicyVersion() },
		IsPoolEndpoint:        s.poolEndpoint,
		IsPermanentlyRejected: s.routePermanentlyRejected,
		Clock:                 s.now,
	}
}

// redirectAllowedFromDiagSlot binds the prober's D93 redirect eligibility
// callback to this start generation's diagnostics manager. The slot is
// populated before listeners can trigger a probe; nil fails closed.
func redirectAllowedFromDiagSlot(slot *atomic.Pointer[diagnostics.Manager]) func(context.Context, contract.Destination) bool {
	return func(ctx context.Context, dst contract.Destination) bool {
		diag := slot.Load()
		return diag != nil && diag.HTTPRedirectAllowed(ctx, dst)
	}
}

// Registry exposes the connection registry (tests and status).
func (s *Service) Registry() *conns.Registry { return s.reg }

// StartNetwork starts the engine, both loopback listeners and the probe and
// diagnostics workers. It is skipped in stopped mode.
func (s *Service) StartNetwork(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.startNetworkLocked(ctx); err != nil {
		return err
	}
	// A process that starts in stopped mode has no listener, so this reverts
	// stale files from a previous run; a normal start applies them (D49).
	if notice, err := s.reconcileProxyEnvLocked(ctx, false, "start"); err != nil {
		s.logger.Logf(levelWarning, "env.start_reconcile", "%s", notice)
	}
	return nil
}

func (s *Service) startNetworkLocked(ctx context.Context) error {
	return s.startNetwork(ctx, false)
}

// startNetworkLockedHeld is for callers that already hold pubMu (restore).
func (s *Service) startNetworkLockedHeld(ctx context.Context) error {
	return s.startNetwork(ctx, true)
}

func (s *Service) startNetwork(ctx context.Context, pubHeld bool) error {
	// A previous abrupt death may have left the external credential config
	// behind before its child was killed; drop that stale file before any
	// runtime is constructed. Read-only offline commands do not run this path.
	s.clearStaleExternalConfig()
	if s.stopped {
		// A process that starts stopped must not leave crash coverage pointing
		// at no listener. A missing helper is a warning, but a coverage state
		// that is active/unknown and cannot be closed aborts readiness (§10.1).
		return s.stopTunForStoppedStart(ctx)
	}
	snap := s.Snapshot()
	if err := (platform.Targets{HTTPListen: snap.Config.HTTPListen, SOCKSListen: snap.Config.SOCKSListen}).Validate(); err != nil {
		return err
	}
	// Engine egress must be outside TUN before any listener or TUN service can
	// capture a dial. A failure disables TUN start, never the proxy (A15).
	bypassReady := false
	if snap.Config.TunEnabled {
		if err := s.prepareTunBypass(ctx); err != nil {
			s.logger.Logf(levelWarning, "tun.bypass_unavailable", logTunUnavailable, err.Error())
		} else {
			bypassReady = true
		}
	}
	// A missing mandatory Xray binary is installed automatically at startup.
	// Only dial the network when the egress bypass covers any possible TUN
	// coverage; otherwise the install waits for the background retry.
	installDialsSafe := !snap.Config.TunEnabled || bypassReady
	if !snap.Config.TunEnabled && s.tunCoverageMayExist(ctx) {
		if err := s.prepareTunBypass(ctx); err != nil {
			installDialsSafe = false
			s.logger.Logf(levelWarning, "tun.bypass_unavailable", logTunUnavailable, err.Error())
		}
	}
	if installDialsSafe {
		s.startupExternalEngineInstall(ctx)
	}
	records := dialableRecords(snap.State)
	// The external engine gate is re-checked here; a broken gate or failed
	// runtime setup is reported through status/doctor and stays fail-closed.
	s.initExternal(records)
	eng, err := engine.Start(engine.Options{
		Exits: records, PolicyVersion: snap.State.PolicyVersion, LogLevel: snap.Config.LogLevel,
		Sidecar: s.sidecar, External: s.external, Bypass: s.bypass,
		FragmentTLSHello: snap.Config.TLSFragment,
	})
	if err != nil {
		s.clearTunBypass()
		return err
	}
	s.engine = eng
	if excluded := eng.Excluded(); len(excluded) > 0 {
		for _, ex := range excluded {
			s.logger.Logf(levelWarning, "engine.excluded", "exit=%s kind=%s detail=%s", ex.ID, ex.Kind, ex.Detail)
		}
		// A gate/runtime failure is a per-session condition, not a record
		// verdict: persisting external_unavailable would mark every Xray-native
		// exit unsupported and force a pool refresh or re-import even after the
		// cause is fixed. The records stay loaded so the next engine start
		// retries them; only a genuine per-record exclusion is persisted.
		persist := persistentExclusions(excluded)
		if skipped := len(excluded) - len(persist); skipped > 0 {
			if s.engineMode == engineModeExternal && !s.externalTransient {
				// The gate passed, so this is a process start/Sync/handoff
				// failure: report it as a runtime condition, distinct from an
				// unmet gate, while keeping it transient.
				s.externalFailure = externalFailureRuntime
				s.externalReason = externalRuntimeFailureReason()
			}
			s.logger.Logf(levelWarning, "engine.excluded.transient",
				"%d Xray-native exit(s) stay loaded; fix the engine condition and restart; no re-import is needed", skipped)
		}
		if len(persist) > 0 {
			var markErr error
			if pubHeld {
				markErr = s.markEngineExcludedLocked(ctx, persist)
			} else {
				s.pubMu.Lock()
				markErr = s.markEngineExcludedLocked(ctx, persist)
				s.pubMu.Unlock()
			}
			if markErr != nil {
				s.logger.Logf(levelWarning, "engine.excluded.persist", "could not record the exclusion: %s", markErr.Error())
			} else {
				snap = s.Snapshot()
			}
		}
	}
	innerPool := pool.NewDialer(
		func() (contract.Snapshot, bool) { v := s.Snapshot(); return v, true },
		func(ctx context.Context, exit contract.ExitID, dst contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			res, err := eng.Dial(ctx, engine.DialRequest{
				Exit: exit, Destination: dst, PolicyVersion: s.policy.Load().PolicyVersion(),
			})
			if err != nil {
				return nil, contract.ProofUnknown, "", err
			}
			return res.Conn, res.Proof, res.Tag, nil
		},
		s.now,
	)
	innerPool.SetSelectionChangedHook(s.invalidateDNSUpstream)
	s.reranker = innerPool
	fenced := &fencedPool{svc: s, inner: innerPool}
	s.pool = fenced

	direct := s.direct
	if direct == nil {
		direct = newDirectDialer(selfPorts(snap.Config), s.bypass)
	}
	s.direct = &diagnosticDialer{inner: direct, svc: s}
	udpSelfPorts := frontend.NewSelfPorts(selfPorts(snap.Config))
	udpDirect := newDirectUDPDialer(udpSelfPorts, s.bypass)

	// A TUN service that cannot start must not block listener readiness; the
	// status/doctor surface reports the safe reason instead (§10.2). The
	// failure reason is recorded so status does not fall back to a generic
	// service_unavailable or advise reinstalling a healthy helper.
	if bypassReady {
		if err := s.startTunCoverageLocked(ctx); err != nil {
			s.tunBypassReason = tunReasonFromError(err)
			s.logger.Logf(levelWarning, "tun.start_failed", logTunUnavailable, err.Error())
			if !s.clearTunBypassIfOff(ctx) {
				// Coverage may still be active. The bypass was active before the
				// attempt, so the engine cannot loop; keep it and tell status.
				s.tunCoverageUncertain = true
				if s.tunBypassReason == "" {
					s.tunBypassReason = contract.TunReasonConflict
				}
			} else {
				s.stopDNSRuntimeLocked()
			}
		}
	} else {
		// A missing or unusable helper must not take the normal proxy down. The
		// best-effort disable removes crash-left coverage; if that cannot be
		// proven, keep the engine's own dials outside TUN and open listeners
		// with a truthful warning. Abort only when a possible loop cannot be
		// avoided at all (§10.1, §10.2).
		uncertain := s.reconcileUnwantedTun(ctx)
		if uncertain {
			if !s.bypass.Active() {
				if err := s.prepareTunBypass(ctx); err != nil {
					_ = eng.Stop(ctx)
					return &contract.Failure{
						Kind:    contract.StateLocked,
						Path:    contract.PathLocal,
						Op:      "control.tun_startup",
						Message: "TUN may still be active and the engine cannot keep its own dials outside it; traffic listeners stay closed to avoid an unbound loop",
						Err:     err,
					}
				}
			}
			s.tunCoverageUncertain = true
			// prepareTunBypass clears the reason on entry; restore the
			// uncertainty reason now that the bypass is active.
			s.tunBypassReason = contract.TunReasonConflict
		}
	}

	// Only the frontend sees real user traffic; the prober keeps the unwrapped
	// dialer because ApplyProbe already records its positive evidence. The
	// reporter captures this start generation's diagnostics manager through a
	// slot: a timer that outlives Frontend.Stop can then only reach its own
	// closed manager, never a later generation (D61).
	var diagSlot atomic.Pointer[diagnostics.Manager]
	fe, err := frontend.New(frontend.Options{
		Router: routerView{s: s}, Pool: &usagePool{svc: s, inner: s.pool}, Direct: s.direct, Registry: s.reg,
		ReportExitFailure: s.recordTunnelFailure,
		ReportDirectTLSStall: func(dst contract.Destination) {
			reportDirectTLSStall(diagSlot.Load(), dst)
		},
		ReportDirectHTTPS: func(dst contract.Destination) {
			diag := diagSlot.Load()
			go reportDirectHTTPS(diag, dst)
		},
		UDPMode:          s.currentUDPMode,
		UDPFailover:      s.currentUDPFailover,
		UDPEngine:        eng,
		UDPSelector:      fenced,
		UDPDirect:        udpDirect,
		NewSniffer:       frontend.EngineSniffer,
		UDPCounters:      eng.UDPCounters(),
		ReportUDPWarning: s.noteUDPWarning,
		SelfPorts:        udpSelfPorts,
	})
	if err != nil {
		s.stopTunAfterListenerFailure(ctx)
		s.clearTunBypassIfOff(ctx)
		_ = eng.Stop(ctx)
		return err
	}
	// Build and publish this start generation's diagnostics manager before the
	// frontend binds its listeners. The D85 trigger fires immediately on a TLS
	// record, so a listener-start callback must never observe an empty slot.
	prober := probes.NewEngine(probes.Options{
		Pool: s.pool,
		Record: func(id contract.ExitID) (contract.Record, bool) {
			v := s.Snapshot()
			for _, rec := range v.State.Records {
				if contract.ExitID(rec.ID) == id {
					return rec, true
				}
			}
			return contract.Record{}, false
		},
		AllRecords: func() []contract.Record { return s.Snapshot().State.Records },
		Health: func(id contract.ExitID) (contract.ExitHealth, bool) {
			for _, h := range s.Snapshot().State.Health {
				if h.Exit == id {
					return h, true
				}
			}
			return contract.ExitHealth{}, false
		},
		Mode:                func() contract.Mode { return s.Snapshot().State.Mode },
		DiagnosticsEnabled:  func() bool { return s.Snapshot().Config.Diagnostics.Enabled },
		PolicyVersion:       func() contract.PolicyVersion { return s.policy.Load().PolicyVersion() },
		Clock:               s.now,
		HTTPRedirectAllowed: redirectAllowedFromDiagSlot(&diagSlot),
		Targets:             append([]string(nil), snap.Config.Probes.Targets...),
		Timeout:             time.Duration(snap.Config.Probes.TimeoutMS) * time.Millisecond,
		FirstByte:           contract.ProbeFirstByte,
		QueueLimit:          snap.Config.Diagnostics.QueueLimit,
		HealthConcurrent:    2, DiagnosticConcurrent: 1,
		// Probe dials are engine egress: bind to the physical interface while
		// TUN is active so a probe never enters coverage (§10.6).
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return s.bypass.Dialer(0).DialContext(ctx, network, address)
		},
	})
	s.prober = prober
	s.diag = diagnostics.New(s.diagnosticsOptions(prober))
	diagSlot.Store(s.diag)
	if err := fe.Start(snap.Config.HTTPListen, snap.Config.SOCKSListen); err != nil {
		// TUN is active but no listener can serve it: remove coverage before
		// returning so the host is not left blackholed (§10.1).
		if s.diag != nil {
			s.diag.Close(ctx)
			s.diag = nil
		}
		if s.prober != nil {
			s.prober.Close()
			s.prober = nil
		}
		s.stopTunAfterListenerFailure(ctx)
		s.clearTunBypassIfOff(ctx)
		_ = eng.Stop(ctx)
		// The addresses stay in the operational log: EnvelopeFor truncates
		// dynamic text to contract.MaxNodeNameRunes, and a long loopback IPv6
		// literal would push the actionable tail out of the message.
		s.logger.Logf(levelError, "listeners.bind_failed", "http=%s socks=%s",
			snap.Config.HTTPListen, snap.Config.SOCKSListen)
		return &contract.Failure{
			Kind: contract.StateLocked, Path: contract.PathLocal, Op: "control.listen",
			Message: "a traffic listener could not bind; no traffic was redirected and no fallback port exists",
			Err:     err,
		}
	}
	s.fe = fe
	s.httpAddr = fe.HTTPAddr().String()
	s.socksAddr = fe.SOCKSAddr().String()
	s.listenersOpen = true
	s.logger.Logf(levelInfo, "listeners.start", "http=%s socks=%s mode=%s", s.httpAddr, s.socksAddr, snap.State.Mode)
	s.startProbeLoop()
	return nil
}

// Close stops the network stack in the documented order: TUN coverage first
// (so the host is never left redirected into a dead listener), then listeners
// and registry (so copy loops see Canceled), then probe work, then the engine.
// A failed TUN disable aborts the close and leaves the listeners serving; the
// caller reports the error instead of pretending the stop completed (§10.1).
func (s *Service) Close(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.logger.Logf(levelInfo, "service.close", "shutting down")
	// New processes must not inherit a proxy that points at the listener this
	// shutdown is about to close (D49). Reverting is best-effort for the user
	// manager but the files are removed atomically; a later start applies them
	// again from the persisted mode.
	if notice, err := s.revertProxyEnvLocked(ctx, false, "shutdown"); err != nil {
		s.logger.Logf(levelWarning, "env.shutdown_revert", "%s", notice)
	} else if notice != "" {
		s.logger.Logf(levelWarning, "env.shutdown_revert_notice", "%s", notice)
	}
	if err := s.stopTunForShutdown(ctx); err != nil {
		return err
	}
	defer s.logger.Close()
	s.stopProbeLoop()
	s.bgMu.Lock()
	s.bgClosed = true
	if s.bgCancel != nil {
		s.bgCancel()
	}
	s.bgMu.Unlock()
	s.bgWG.Wait()
	if s.diag != nil {
		s.diag.Close(ctx)
	}
	if s.prober != nil {
		s.prober.Close()
	}
	if s.fe != nil {
		_ = s.fe.Stop(ctx)
	}
	_, _ = s.reg.CloseAll(ctx, contract.CloseShutdown)
	if s.engine != nil {
		return s.engine.Stop(ctx)
	}
	return nil
}

// StopCoverage closes TUN before a Quit/stop while keeping management and the
// listeners alive. It is the retryable first step for the run command, so a
// disable failure aborts the stop instead of leaving a blackhole. It preserves
// the tun_enabled preference, exactly like `mode stopped`.
func (s *Service) StopCoverage(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.stopTunForShutdown(ctx)
}

// StartProbeLoop starts automatic rotation; safe to call once.
func (s *Service) startProbeLoop() {
	if s.probeStop != nil || s.prober == nil {
		return
	}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	s.probeDone = done
	s.probeCancel = cancel
	s.probeStop = make(chan struct{})
	go func() {
		defer close(done)
		// One guardian step before the first tick: a process that starts with
		// zero usable exits must alert and attempt recovery at t0, not 30s later.
		// A healthy-only episode only arms its alert here; its first bounded
		// sweep waits for the regular tick so startup does not rewrite state.
		s.guardianStepStartup(ctx)
		// A due release check or missing-engine install retry also starts at
		// t0; the cache makes later ticks no-ops and the work runs off this loop.
		s.maybeRetryEngineInstall()
		s.maybeAutoCheck()
		ticks := s.probeTicks
		if ticks == nil {
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			ticks = ticker.C
		}
		for {
			select {
			case <-s.probeStop:
				return
			case <-ticks:
				s.maybeRetryEngineInstall()
				s.maybeAutoCheck()
				// The guardian runs first: a zero-usable pool must get its
				// bounded recovery attempt before rotation can occupy the loop.
				// A long rotation batch must not starve a scheduled retry, so
				// rotation is skipped only while the guardian is retrying or the
				// pool has no usable exit; a targetless no-healthy alert keeps
				// the normal 10-minute rotation.
				step := s.guardianStep(ctx)
				if step.Alert && (step.Usable == 0 || step.Retrying) {
					continue
				}
				now := s.now()
				reqs := s.prober.Rotate(now)
				if len(reqs) == 0 {
					// No sweep is due. If any probeable exit is not healthy,
					// promote a bounded batch now instead of waiting for the
					// next 10-minute sweep. Healthy has no cap: existing
					// healthy exits are never replaced to make room.
					reqs = s.prober.Replenish(now)
					if len(reqs) == 0 {
						continue
					}
					result := s.prober.RunBatchBounded(ctx, reqs, healthUrgentBudget, s.healthUrgentTimeout())
					s.applyMeasurements(ctx, result.Measurements)
					s.logger.Logf(levelInfo, "probes.replenish",
						"started=%d remaining=%d", result.Started, result.Remaining)
					continue
				}
				result := s.prober.RunBatch(ctx, reqs)
				s.applyMeasurements(ctx, result.Measurements)
				s.logger.Logf(levelInfo, "probes.rotate",
					"started=%d remaining=%d", result.Started, result.Remaining)
			}
		}
	}()
}

func (s *Service) stopProbeLoop() {
	s.probeOnce.Do(func() {
		stop, done, cancel := s.probeStop, s.probeDone, s.probeCancel
		if stop == nil {
			return
		}
		close(stop)
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
	})
}

// applyMeasurement publishes a single measurement through the same one-write
// path as a cycle.
func (s *Service) applyMeasurement(m probes.Measurement) {
	s.applyMeasurements(context.Background(), []probes.Measurement{m})
}

// applyMeasurements publishes one rotation cycle with a single store mutation.
// The cycle is the only writer of its health results; applying each sample
// separately would let an older snapshot be published after a newer one.
// Acquisition is cancellation-aware: a caller such as restore may already hold
// pubMu while it waits for this loop to stop.
func (s *Service) applyMeasurements(ctx context.Context, ms []probes.Measurement) {
	if len(ms) == 0 || ctx.Err() != nil {
		return
	}
	for !s.pubMu.TryLock() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Millisecond):
		}
	}
	defer s.pubMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := s.now().UTC()
	prev := s.Snapshot()
	snap, err := s.store.Mutate(ctx, func(st *contract.State) error {
		for _, m := range ms {
			pool.ApplyProbe(st, m.Result, now)
		}
		pool.SyncStatuses(st, now)
		return nil
	})
	if err != nil {
		return
	}
	s.publishStateSnapshot(prev, snap)
}

// Handle implements Handler. Every operation goes through the store; nothing
// outside the service writes a file.
func (s *Service) Handle(ctx context.Context, req Request) (any, error) {
	switch req.Op {
	case OpStatus:
		return s.status(ctx)
	case OpMode:
		return s.setMode(ctx, req.Mode)
	case OpRulesList:
		return s.listRules(ctx)
	case OpRulesAdd:
		return s.addRule(ctx, req)
	case OpRulesSetKind:
		return s.setRuleKind(ctx, req.ID, req.RuleKind, req.NarrowSuffix)
	case OpRulesRemove:
		return s.removeRule(ctx, req.ID)
	case OpBypassList:
		return s.listBypass(ctx)
	case OpBypassAdd:
		return s.addBypass(ctx, req)
	case OpBypassRemove:
		return s.removeBypass(ctx, req.ID)
	case OpPoolList:
		return s.listPool(ctx, req.Limit, req.Offset)
	case OpPoolSources:
		return s.listPoolSources(ctx)
	case OpPoolRepoint:
		return s.poolRepoint(ctx, req)
	case OpPoolRemoveSource:
		return s.poolRemoveSource(ctx, req)
	case OpPoolAdd:
		return s.poolAdd(ctx, req)
	case OpPoolRemove:
		return s.poolRemove(ctx, req.ID)
	case OpPoolRefresh:
		return s.poolRefresh(ctx, req)
	case OpPoolTest:
		return s.poolTest(ctx, req)
	case OpPoolScan:
		return s.poolScan(ctx, req)
	case OpPoolSelect:
		return s.poolSelect(ctx, req.ID)
	case OpPoolRerank:
		return s.rerank(ctx)
	case OpImport:
		return s.importSource(ctx, req)
	case OpDiagnose:
		return s.diagnose(ctx, req)
	case OpProposalsList:
		return s.listProposals(ctx), nil
	case OpProposalsAccept:
		return s.acceptProposal(ctx, req.ID, req.RuleKind)
	case OpProposalsReject:
		return s.rejectProposal(ctx, req.ID, req.Note, req.Permanent)
	case OpProposalsUnreject:
		return s.unrejectProposal(ctx, req.ID)
	case OpProposalsRecheck:
		return s.recheckProposal(ctx, req.ID)
	case OpProposalsClear:
		return s.clearProposals(ctx)
	case OpProposalsClearAll:
		return s.clearAllProposals(ctx)
	case OpConfigGet:
		return s.configGet()
	case OpConfigSet:
		return s.configSet(ctx, req.Key, req.Value)
	case OpConfigPath:
		return s.configPath(), nil
	case OpDoctor:
		return s.doctor(ctx)
	case OpEnv:
		return s.env()
	case OpEnvStatus:
		return s.envStatusOp()
	case OpEnvSet:
		return s.envSetOp(ctx, req.Mode)
	case OpEnvSocks:
		return s.envSocksOp(ctx, req.SOCKS)
	case OpDesktopStatus:
		return s.desktopStatus(ctx)
	case OpDesktopSet:
		return s.desktopApply(ctx)
	case OpDesktopRestore:
		return s.desktopRestore(ctx)
	case OpDesktopClear:
		return s.desktopClear(ctx)
	case OpBackup:
		return s.backup(ctx)
	case OpRestore:
		return s.restore(ctx, req.Ref)
	case OpTunStatus:
		return s.tunStatusOp(ctx)
	case OpTunEnable:
		return s.tunEnable(ctx)
	case OpTunDisable:
		return s.tunDisable(ctx)
	case OpUDPStatus:
		return s.udpStatusOp(ctx)
	case OpUDPMode:
		return s.udpModeOp(ctx, req.Mode)
	case OpUDPFailover:
		return s.udpFailoverOp(ctx, req.Failover)
	case OpDNSStatus:
		return s.dnsStatusOp(ctx)
	case OpDNSOn:
		if req.DNS == "off" {
			return s.dnsOffOp(ctx)
		}
		if req.DNS != "" && req.DNS != "on" {
			return nil, usage("dns switch must be on or off")
		}
		return s.dnsOnOp(ctx)
	case OpDNSOff:
		if req.DNS != "" && req.DNS != "off" {
			return nil, usage("dns switch must be on or off")
		}
		return s.dnsOffOp(ctx)
	case OpUpdateStatus:
		return s.updateStatusOp(ctx)
	case OpUpdateCheck:
		return s.updateCheckOp(ctx)
	case OpUpdateInstall:
		return s.updateInstallOp(ctx, req.ID)
	case OpMACStatus:
		return s.macStatusOp(ctx)
	case OpMACApply:
		return s.macApplyOp(ctx, req.MACMode)
	case OpMACRevert:
		return s.macRevertOp(ctx)
	case OpMACReset:
		return s.macResetOp(req.Force)
	default:
		return nil, &contract.Failure{Kind: contract.Unsupported, Path: contract.PathLocal, Op: "control.handle", Message: "unknown management operation"}
	}
}

// routerView resolves the current immutable policy for the frontend and
// probes. A nil policy is a programming error, never a permissive fallback.
type routerView struct{ s *Service }

func (r routerView) Decide(ctx context.Context, dst contract.Destination) (contract.Decision, error) {
	p := r.s.policy.Load()
	if p == nil {
		return contract.Decision{}, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "control.router", Message: "routing policy is not initialized"}
	}
	return p.Decide(ctx, dst)
}

func (r routerView) PolicyVersion() contract.PolicyVersion {
	p := r.s.policy.Load()
	if p == nil {
		return 0
	}
	return p.PolicyVersion()
}

// mutateAndCommit holds pubMu across the read-modify-write, policy rebuild and
// snapshot publication, so a health or proposal write cannot publish an older
// version after this commit. Callers hold opMu; sweeps happen afterwards.
func (s *Service) mutateAndCommit(ctx context.Context, fn func(*contract.State) error) (contract.Snapshot, *routing.Policy, error) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap, err := s.store.Mutate(ctx, fn)
	if err != nil {
		return contract.Snapshot{}, nil, err
	}
	policy, err := s.rebuildPolicy(snap)
	if err != nil {
		return contract.Snapshot{}, nil, err
	}
	s.commitSnapshotLocked(snap, policy)
	return snap, policy, nil
}

// commitSnapshotLocked is commitSnapshot for callers that already hold pubMu.
func (s *Service) commitSnapshotLocked(snap contract.Snapshot, policy *routing.Policy) {
	s.fenceMu.Lock()
	var prev contract.Snapshot
	if p := s.snap.Load(); p != nil {
		prev = *p
	}
	s.snap.Store(&snap)
	s.policy.Store(policy)
	s.httpListen = snap.Config.HTTPListen
	s.socksListen = snap.Config.SOCKSListen
	if s.engine != nil {
		s.engine.SetPolicyVersion(policy.PolicyVersion())
	}
	changed := s.dnsSelectionChanged(prev.State, snap.State)
	s.fenceMu.Unlock()
	if changed {
		s.invalidateDNSUpstream()
	}
}

// publishStateSnapshot publishes a snapshot after a health/usage/scan write
// that bypasses commitSnapshotLocked, invalidating DNS upstream work only when
// the DNS-relevant selection, health or record state actually changed.
func (s *Service) publishStateSnapshot(prev, next contract.Snapshot) {
	s.snap.Store(&next)
	if s.dnsSelectionChanged(prev.State, next.State) {
		s.invalidateDNSUpstream()
	}
}

func (s *Service) rebuildPolicy(snap contract.Snapshot) (*routing.Policy, error) {
	return routing.NewPolicy(snap.State.PolicyVersion, routing.Config{
		Mode: snap.State.Mode, Rules: snap.State.Rules, Bypass: snap.State.Bypass,
		SelfPorts: selfPorts(snap.Config),
	})
}

func (s *Service) sweep(ctx context.Context, cause contract.CloseCause, next contract.PolicyVersion, keep func(contract.ConnInfo) bool) (contract.CloseReport, error) {
	report, err := s.reg.CloseConflicting(ctx, cause, next, keep)
	if err != nil {
		return report, err
	}
	if len(report.Errors) > 0 {
		return report, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.sweep",
			Message: "a conflicting connection did not close cleanly; the change is not reported as successful",
			Err:     errors.Join(report.Errors...),
		}
	}
	return report, nil
}

// routeKeep keeps a connection only when the new policy still chooses the same
// route for its destination. It is pure and is called under the registry fence.
//
// A UDP flow that fell back to direct is pinned to direct for its lifetime by
// matching the reason and policy destination: the router still says pool for
// that destination, so a bare Route comparison would close an unchanged
// fallback flow on every unrelated sweep. Port 53 is always direct for UDP, so
// a policy that says pool there must not close the flow (docs/contracts.md
// §11.4, D13).
func routeKeep(p *routing.Policy) func(contract.ConnInfo) bool {
	return func(ci contract.ConnInfo) bool {
		if p == nil {
			return false
		}
		dec, err := p.Decide(context.Background(), ci.Destination)
		if err != nil {
			return false
		}
		if ci.Kind == contract.ConnSOCKS5UDP {
			switch ci.Reason {
			case frontend.UDPDirectFallbackReason:
				return dec.Route == contract.RoutePool
			case frontend.UDPDNSDirectReason:
				return ci.Route == contract.RouteDirect && dec.Route != contract.RouteRefuse
			}
		}
		return dec.Route == ci.Route
	}
}

func validMode(mode contract.Mode) bool {
	switch mode {
	case contract.ModeTargeted, contract.ModeProxyAll, contract.ModeDirectAll, contract.ModeStopped:
		return true
	}
	return false
}

func selfPorts(cfg contract.Config) []uint16 {
	var ports []uint16
	for _, addr := range []string{cfg.HTTPListen, cfg.SOCKSListen} {
		_, portRaw, err := net.SplitHostPort(addr)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portRaw)
		if err == nil && port > 0 && port <= 65535 {
			ports = append(ports, uint16(port))
		}
	}
	return ports
}

func dialableRecords(st contract.State) []contract.Record {
	out := make([]contract.Record, 0, len(st.Records))
	for _, rec := range st.Records {
		if rec.Status == contract.RecordInvalid || rec.Status == contract.RecordUnsupported {
			continue
		}
		if !pool.Dialable(rec) {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func newRuleID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "r-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "r-" + hex.EncodeToString(b[:])
}

func ruleOperand(r contract.Rule) string {
	switch r.Kind {
	case contract.RuleDomain, contract.RuleDomainSuffix:
		return r.Host
	case contract.RuleIP:
		return r.Addr.String()
	case contract.RuleCIDR:
		return r.Prefix.String()
	}
	return ""
}

func isLoopbackListen(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

var _ Handler = (*Service)(nil)

// fencedPool enforces the policy fence around a pool dial without holding a
// lease for the dial's whole lifetime.
//
// The read lease covers two short moments: the admission check (so a dial can
// never observe a half-published snapshot/policy pair) and the completion
// revalidation. It is deliberately not held across the dial: a mode/rule change
// must be able to commit and sweep immediately, so the sweep can cancel a
// pending dial inside the documented bound instead of waiting for its deadline
// (docs/contracts.md §3.4, finding F3).
//
// Safety does not depend on the lease. A dial that finishes after the policy
// moved is revalidated when it completes and is closed and reported Canceled
// unless the new policy still keeps it (same pool route, usable exit); and
// every pool dial runs on the registry handle's context, so the sweep's close
// cancels it. Together they preserve §2.7's rule that a stale dial can never
// complete against a superseded policy, while §2.5's audit-only version bump
// does not cancel work the sweep itself would have kept.
type fencedPool struct {
	svc   *Service
	inner contract.PoolDialer
}

var _ contract.PreviewPoolDialer = (*fencedPool)(nil)

func (p *fencedPool) DialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	if err := p.admitted(req.PolicyVersion); err != nil {
		return contract.PoolDialResult{}, err
	}
	res, err := p.inner.DialPool(ctx, req)
	if err != nil {
		return res, err
	}
	if !p.current(req.PolicyVersion) && !p.completedUnderCurrentPolicy(ctx, req.Destination, res.Exit) {
		// The dial crossed a policy commit that superseded it. The registry
		// sweep has already closed the handle this dial belongs to; close the
		// connection it produced instead of letting it be attached and used.
		if res.Conn != nil {
			_ = res.Conn.Close()
		}
		return contract.PoolDialResult{}, &contract.Failure{
			Kind:        contract.Canceled,
			Path:        contract.PathLocal,
			Op:          "control.pool",
			Destination: req.Destination,
			Retryable:   true,
			Message:     "policy changed while the dial was in flight; the stale connection was closed",
		}
	}
	return res, nil
}

// PreviewDialPool is the read-only D85 pool HTTP confirmation through the same
// policy fence and selector rules. It never invokes the selector's
// selection-changed hook or changes the automatic current exit, switch time,
// health, ranking or cooldown. A policy version change while the dial is in
// flight closes the stale connection instead of admitting it under the new
// policy.
func (p *fencedPool) PreviewDialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	if err := p.admitted(req.PolicyVersion); err != nil {
		return contract.PoolDialResult{}, err
	}
	pd, ok := p.inner.(contract.PreviewPoolDialer)
	if !ok {
		return contract.PoolDialResult{}, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathPool, Op: "control.pool",
			Destination: req.Destination, Message: "the pool dialer cannot perform a read-only preview dial",
		}
	}
	res, err := pd.PreviewDialPool(ctx, req)
	if err != nil {
		return res, err
	}
	if !p.current(req.PolicyVersion) {
		if res.Conn != nil {
			_ = res.Conn.Close()
		}
		return contract.PoolDialResult{}, &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Op: "control.pool",
			Destination: req.Destination, Retryable: true,
			Message: "policy changed while the read-only pool dial was in flight; the stale connection was closed",
		}
	}
	if res.Conn != nil {
		// Keep the preview connection fenced for the subsequent TLS and GET
		// stage: a policy commit after the dial returns must not let one more
		// request be written or read under a superseded policy version.
		res.Conn = &previewPolicyConn{Conn: res.Conn, current: func() bool { return p.current(req.PolicyVersion) }}
	}
	return res, nil
}

var errPreviewPolicyChanged = fmt.Errorf("read-only pool confirmation canceled after policy change: %w", context.Canceled)

// previewPolicyConn guards every I/O call on a D85 pool confirmation
// connection against a policy version change. The service also cancels the
// diagnostic job on a policy commit, which closes a blocked read; this wrapper
// closes the remaining commit-before-cancel race at the next read/write.
type previewPolicyConn struct {
	net.Conn
	current func() bool
}

func (c *previewPolicyConn) Read(p []byte) (int, error) {
	if !c.current() {
		_ = c.Conn.Close()
		return 0, errPreviewPolicyChanged
	}
	return c.Conn.Read(p)
}

func (c *previewPolicyConn) Write(p []byte) (int, error) {
	if !c.current() {
		_ = c.Conn.Close()
		return 0, errPreviewPolicyChanged
	}
	return c.Conn.Write(p)
}

// DialDNS is the production DNS-egress exception through the fence. It keeps
// the admission/fence checks, current policy version and current selector, but
// does not re-apply the approved-destination policy filter to the resolver IP.
// The inner pool dialer still uses the current selector and never mutates
// health, ranking, cooldown or replays on another exit.
func (p *fencedPool) DialDNS(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	if err := p.admitted(req.PolicyVersion); err != nil {
		return contract.PoolDialResult{}, err
	}
	dd, ok := p.inner.(interface {
		DialDNS(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)
	})
	if !ok {
		return contract.PoolDialResult{}, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathPool, Op: "control.pool",
			Destination: req.Destination, Message: "the pool dialer cannot perform the DNS-egress exception",
		}
	}
	res, err := dd.DialDNS(ctx, req)
	if err != nil {
		return res, err
	}
	if !p.current(req.PolicyVersion) && !p.dnsCompletedUnderCurrentPolicy(ctx, res.Exit) {
		if res.Conn != nil {
			_ = res.Conn.Close()
		}
		return contract.PoolDialResult{}, &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Op: "control.pool",
			Destination: req.Destination, Retryable: true,
			Message: "policy changed while the DNS dial was in flight; the stale connection was closed",
		}
	}
	return res, nil
}

func (p *fencedPool) SelectUDPExit(ctx context.Context, req contract.PoolDialRequest) (contract.ExitID, error) {
	if err := p.admitted(req.PolicyVersion); err != nil {
		return "", err
	}
	selector, ok := p.inner.(interface {
		SelectUDPExit(context.Context, contract.PoolDialRequest) (contract.ExitID, error)
	})
	if !ok {
		return "", &contract.Failure{
			Kind: contract.Internal, Path: contract.PathPool, Op: "control.udp",
			Destination: req.Destination, Message: "the pool dialer cannot select a UDP exit",
		}
	}
	exit, err := selector.SelectUDPExit(ctx, req)
	if err != nil {
		return "", err
	}
	if !p.current(req.PolicyVersion) && !p.completedUnderCurrentPolicy(ctx, req.Destination, exit) {
		return "", &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Op: "control.udp",
			Destination: req.Destination, Retryable: true,
			Message: "policy changed while the UDP exit was selected; select again",
		}
	}
	return exit, nil
}

// PreviewUDPExit is the read-only selection used by the opt-in pre-send
// failover. It keeps the same policy fence as SelectUDPExit and never mutates
// the shared selector's current exit or switch time (D69).
func (p *fencedPool) PreviewUDPExit(ctx context.Context, req contract.PoolDialRequest, exclude contract.ExitID) (contract.ExitID, error) {
	if err := p.admitted(req.PolicyVersion); err != nil {
		return "", err
	}
	selector, ok := p.inner.(interface {
		PreviewUDPExit(context.Context, contract.PoolDialRequest, contract.ExitID) (contract.ExitID, error)
	})
	if !ok {
		return "", &contract.Failure{
			Kind: contract.Internal, Path: contract.PathPool, Op: "control.udp",
			Destination: req.Destination, Message: "the pool dialer cannot preview a UDP exit",
		}
	}
	exit, err := selector.PreviewUDPExit(ctx, req, exclude)
	if err != nil {
		return "", err
	}
	if !p.current(req.PolicyVersion) && !p.completedUnderCurrentPolicy(ctx, req.Destination, exit) {
		return "", &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Op: "control.udp",
			Destination: req.Destination, Retryable: true,
			Message: "policy changed while the UDP failover exit was selected; select again",
		}
	}
	return exit, nil
}

// admitted reports whether reqVersion is the currently published policy
// version. It runs under the read lease, so it cannot see a snapshot/policy
// pair that is only half stored.
func (p *fencedPool) admitted(reqVersion contract.PolicyVersion) error {
	p.svc.fenceMu.RLock()
	policy := p.svc.policy.Load()
	p.svc.fenceMu.RUnlock()
	if policy == nil || reqVersion != policy.PolicyVersion() {
		return &contract.Failure{
			Kind:      contract.Canceled,
			Path:      contract.PathLocal,
			Op:        "control.pool",
			Retryable: true,
			Message:   "connection was admitted under a stale policy version",
		}
	}
	return nil
}

// current reports whether version is still the published policy version.
func (p *fencedPool) current(version contract.PolicyVersion) bool {
	p.svc.fenceMu.RLock()
	policy := p.svc.policy.Load()
	p.svc.fenceMu.RUnlock()
	return policy != nil && policy.PolicyVersion() == version
}

// completedUnderCurrentPolicy reports whether a connection that finished
// dialing after the policy moved may still be used. The rule mirrors the
// sweep's keep predicate for connections that were already live — the new
// policy must still route the destination to the pool — and adds the exit
// check a pending dial cannot get from the registry, because its exit is
// unknown until the dial returns. That keeps an audit-only version bump
// (`pool select`, which §2.5 says closes no connection) from cancelling a
// pending dial, while a mode/rule change or a removed/unusable exit still
// rejects it. §2.5, §2.6, §2.7.
func (p *fencedPool) completedUnderCurrentPolicy(ctx context.Context, dst contract.Destination, exit contract.ExitID) bool {
	p.svc.fenceMu.RLock()
	policy := p.svc.policy.Load()
	snap := p.svc.Snapshot()
	p.svc.fenceMu.RUnlock()
	if policy == nil {
		return false
	}
	dec, err := policy.Decide(ctx, dst)
	if err != nil || dec.Route != contract.RoutePool {
		return false
	}
	return pool.Build(snap.State, p.svc.now()).Usable(exit)
}

// dnsCompletedUnderCurrentPolicy is the DNS-egress completion rule. The
// resolver IP is exempt from the approved-destination policy filter, so it
// checks only that the current policy still permits a pool DNS path and the
// selected exit is still usable under the current state (records/rules/health).
func (p *fencedPool) dnsCompletedUnderCurrentPolicy(_ context.Context, exit contract.ExitID) bool {
	p.svc.fenceMu.RLock()
	policy := p.svc.policy.Load()
	snap := p.svc.Snapshot()
	p.svc.fenceMu.RUnlock()
	if policy == nil || policy.Mode() == contract.ModeStopped {
		return false
	}
	return pool.Build(snap.State, p.svc.now()).Usable(exit)
}

// directDialer is the production direct path: system resolver allowed, but a
// resolved loopback address that names one of our own listener ports is refused
// before connect (docs/contracts.md §1.4). TCP conns expose CloseWrite.
type directDialer struct {
	selfPorts map[uint16]struct{}
	dialer    net.Dialer
	bypass    *egress.Controller
}

func newDirectDialer(ports []uint16, bypass *egress.Controller) *directDialer {
	set := make(map[uint16]struct{}, len(ports))
	for _, p := range ports {
		set[p] = struct{}{}
	}
	d := &directDialer{selfPorts: set, dialer: net.Dialer{Timeout: contract.DirectDialDeadline}, bypass: bypass}
	return d
}

func (d *directDialer) DialDirect(ctx context.Context, dst contract.Destination) (net.Conn, error) {
	port := strconv.Itoa(int(dst.Port))
	address := net.JoinHostPort(hostOf(dst), port)
	dialer := d.dialer
	dialer.Control = func(network, address string, c syscall.RawConn) error {
		if d.bypass != nil {
			if err := d.bypass.Control(network, address, c); err != nil {
				return err
			}
		}
		host, p, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err == nil && ip.IsLoopback() {
			if n, err := strconv.Atoi(p); err == nil {
				if _, self := d.selfPorts[uint16(n)]; self {
					return &contract.Failure{
						Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "direct.dial",
						Destination: dst, Message: "destination resolves to a RouteLatch listener; refusing the proxy loop",
					}
				}
			}
		}
		return nil
	}
	return dialer.DialContext(ctx, "tcp", address)
}

func hostOf(dst contract.Destination) string {
	if dst.Kind == contract.DestDomain {
		return dst.Host
	}
	return dst.Addr.Unmap().String()
}

// diagnosticDialer reports eligible direct-path failures to the diagnostics
// manager. It never changes the failure, never replays the request and never
// interferes with the direct path.
type diagnosticDialer struct {
	inner contract.Dialer
	svc   *Service
}

func (d *diagnosticDialer) DialDirect(ctx context.Context, dst contract.Destination) (net.Conn, error) {
	conn, err := d.inner.DialDirect(ctx, dst)
	if err == nil {
		return conn, nil
	}
	failure := directFailure(err, dst)
	if d.svc != nil && d.svc.diag != nil {
		if ok, _ := d.svc.diag.Evaluate(ctx, diagnostics.FailureEvent{Failure: failure}); ok {
			_, _ = d.svc.diag.SubmitFailure(ctx, failure)
		}
	}
	return conn, failure
}

// cancelDiagnosticsOnPolicyChange cancels queued and in-flight diagnostic work
// after a routing policy commit, including manual diagnose/recheck stages.
func (s *Service) cancelDiagnosticsOnPolicyChange() {
	if s.diag != nil {
		s.diag.CancelOnPolicyChange()
	}
}

// reportDirectHTTPS submits the D85 observation trigger for a direct HTTPS
// destination. It is called asynchronously by the service so the user's write
// path is never delayed; like the D61 stall trigger it never touches the
// user tunnel. The diagnostics manager decides whether the destination is
// eligible.
func reportDirectHTTPS(diag *diagnostics.Manager, dst contract.Destination) {
	if diag == nil {
		return
	}
	_, _ = diag.SubmitDirectHTTPS(context.Background(), dst)
}

// reportDirectTLSStall turns a silent direct TLS tunnel into a diagnostic
// candidate. It is a trigger, not evidence: the manager's independent probe
// decides whether the destination becomes a proposal. A destination that
// answers the probe produces nothing from this trigger alone, while repeated
// observed timeouts still follow the bounded observation ledger (D81) (docs/
// contracts.md §3.5, D61). The manager is captured per start generation, so a
// timer that outlives Frontend.Stop can never feed a later generation.
func reportDirectTLSStall(diag *diagnostics.Manager, dst contract.Destination) {
	if diag == nil {
		return
	}
	_, _ = diag.SubmitFailure(context.Background(), &contract.Failure{
		Kind: contract.Timeout, Path: contract.PathDirect, Op: "direct.tls",
		Destination: dst,
		Message:     "the direct destination returned no byte after the TLS handshake started",
	})
}

// directFailure classifies a raw direct dial error without echoing the address
// or resolver text. Only the three documented direct kinds are produced.
func directFailure(err error, dst contract.Destination) *contract.Failure {
	var existing *contract.Failure
	if errors.As(err, &existing) {
		return existing
	}
	kind := contract.ConnectRefused
	message := "the direct connection failed"
	switch {
	case errors.Is(err, context.Canceled):
		kind = contract.Canceled
		message = "the direct dial was canceled"
	case errors.Is(err, context.DeadlineExceeded):
		kind = contract.Timeout
		message = "the direct dial timed out"
	case errors.Is(err, syscall.ECONNREFUSED):
		kind = contract.ConnectRefused
		message = "the destination refused the direct connection"
	default:
		var dnsErr *net.DNSError
		var netErr net.Error
		if errors.As(err, &dnsErr) {
			kind = contract.DNSFailure
			message = "the local resolver could not resolve the destination"
		} else if errors.As(err, &netErr) && netErr.Timeout() {
			kind = contract.Timeout
			message = "the direct dial timed out"
		}
	}
	return &contract.Failure{
		Kind: kind, Path: contract.PathDirect, Op: "direct.dial",
		Destination: dst, Message: message, Err: err,
	}
}
