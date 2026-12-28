package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/pool"
	"routelatch/internal/update"
	"routelatch/internal/xrayexec"
)

// This file owns the external Xray engine: the only engine for Xray-native
// exits. There is no embedded routing engine. The application keeps routing
// policy, selection, probes, listeners and fail-closed behavior; every
// Xray-native outbound lives in one separate `xray` process. A refusal or
// failure is always explicit and never a silent fallback.

const (
	// externalExecEnv names an absolute Xray executable. It is the only
	// environment override; the package never searches PATH.
	externalExecEnv = "ROUTELATCH_XRAY_EXEC"

	externalEnginesDirName = "engines"
	externalEngineName     = "xray"
	externalBinaryName     = "xray"
	externalConfigDirName  = "external"

	engineModeExternal = "external"

	// minimumExternalXrayVersion is the oldest calendar-coded Xray release this
	// build supports. It is the former pinned embedded version and still
	// includes the outbound features RouteLatch emits (TLS finalmask,
	// pinnedPeerCertSha256/verifyPeerCertByName, XHTTP fields). The external
	// binary can be updated independently; newer releases are accepted.
	minimumExternalXrayVersion = "26.11.9"

	// externalUnhealthyReason is the status reason when the process that owns
	// the exits is not running. It never names a destination.
	externalUnhealthyReason = "the external Xray process is not running; exits fail closed"

	// externalFailureGate and externalFailureRuntime keep status/doctor able to
	// distinguish an unmet gate from a process that passed the gate but failed
	// to start or stay running. Both are transient conditions.
	externalFailureGate    = "gate"
	externalFailureRuntime = "runtime"
)

// externalGateResult reports whether the current external engine may be used.
// Reason names the first unmet requirement and Fix is the actionable command or
// action; both are empty when the gate is satisfied. It never carries a
// credential.
type externalGateResult struct {
	Executable string
	Version    string
	Reason     string
	Fix        string
}

func (g externalGateResult) OK() bool { return g.Reason == "" }

// externalExecutable resolves the one Xray binary RouteLatch may run. An
// absolute ROUTELATCH_XRAY_EXEC wins; otherwise the update installer's current
// pointer below the state directory is used. A relative environment value is
// refused instead of being resolved against the working directory or PATH.
func externalExecutable(stateDir string) externalGateResult {
	if raw := strings.TrimSpace(os.Getenv(externalExecEnv)); raw != "" {
		if !filepath.IsAbs(raw) {
			return externalGateResult{
				Reason: externalExecEnv + " must be an absolute path",
				Fix:    "set " + externalExecEnv + " to the absolute path of the Xray executable",
			}
		}
		return externalGateResult{Executable: raw}
	}
	if strings.TrimSpace(stateDir) == "" {
		return externalGateResult{
			Reason: "the state directory is unknown, so the Xray path cannot be resolved",
			Fix:    "run RouteLatch with its normal data directory",
		}
	}
	return externalGateResult{Executable: filepath.Join(
		stateDir, externalEnginesDirName, externalEngineName, "current", externalBinaryName)}
}

// externalGate checks the executable and version. It runs `xray version` only
// after the binary passed the existence/executable checks, and it never starts
// the engine process.
func externalGate(stateDir string) externalGateResult {
	gate := externalExecutable(stateDir)
	if gate.Reason != "" {
		return gate
	}
	info, err := os.Stat(gate.Executable)
	switch {
	case err != nil:
		return externalGateResult{
			Reason: "the Xray executable is not present at " + gate.Executable,
			Fix:    "install the Xray engine with 'routelatch update install xray' or set " + externalExecEnv + " to its absolute path",
		}
	case info.IsDir() || info.Mode().Perm()&0o111 == 0:
		return externalGateResult{
			Reason: "the Xray executable at " + gate.Executable + " is not executable",
			Fix:    "make the configured Xray binary runnable (chmod +x)",
		}
	}
	version, err := xrayexec.Version(gate.Executable)
	if err != nil {
		return externalGateResult{
			Reason: "the Xray executable did not report a usable version",
			Fix:    "check that the configured executable is a working Xray binary",
		}
	}
	cmp, err := update.CompareVersions(update.EngineXray, version, minimumExternalXrayVersion)
	switch {
	case err != nil:
		return externalGateResult{
			Reason: "the Xray executable reported version " + SanitizeTerminal(version) +
				", which is not a calendar-coded YY.MM.BUILD release",
			Fix: "install a current Xray release (calendar-coded YY.MM.BUILD)",
		}
	case cmp < 0:
		return externalGateResult{
			Reason: "the Xray version " + SanitizeTerminal(version) +
				" is older than the minimum supported version " + minimumExternalXrayVersion,
			Fix: "install a current Xray release with 'routelatch update install xray'",
		}
	}
	gate.Version = SanitizeTerminal(version)
	return gate
}

// stateDir is the directory the external engine's install pointer and config
// live under. It falls back to the store's paths so a service built with only
// Options.Store still resolves the same location.
func (s *Service) stateDir() string {
	if dir := strings.TrimSpace(s.paths.StateDir); dir != "" {
		return dir
	}
	return s.store.Paths().StateDir
}

// needsExternalEngine reports whether any record of this snapshot is an
// Xray-native outbound, i.e. whether the separate process is actually needed.
// SOCKS5 is dialed by the adapter and hysteria2 by the sing-box sidecar.
func needsExternalEngine(records []contract.Record) bool {
	for _, rec := range records {
		if needsExternalExit(rec) {
			return true
		}
	}
	return false
}

// needsExternalExit reports whether one record is served by the separate Xray
// process rather than the SOCKS5 adapter or the sidecar.
func needsExternalExit(rec contract.Record) bool {
	return rec.Protocol != contract.ProtocolSOCKS5 && !rec.Protocol.RequiresSidecar()
}

// externalRuntime adapts the process-backed runtime to the narrow engine
// interface and owns live TUN bypass switching. Replacing the bypass starts a
// fresh process with regenerated config before stopping the old one, so a
// failed switch leaves the previous safe runtime installed.
type externalRuntime struct {
	// changeMu serializes Sync, SetBypassInterface and Stop with each other.
	changeMu sync.Mutex
	mu       sync.RWMutex
	opts     xrayexec.Options
	rt       externalProcess
	exits    []xrayexec.Exit
	bypass   string
	start    func(xrayexec.Options) (externalProcess, error)
}

// externalProcess is the narrow process-backed surface that externalRuntime
// needs. *xrayexec.Runtime is the production implementation; the interface
// lets offline tests prove replacement and rollback without spawning a process.
type externalProcess interface {
	Sync(context.Context, []xrayexec.Exit) error
	SyncReplacing(context.Context, []xrayexec.Exit) error
	HandoffByID(string) (contract.SidecarHandoff, bool)
	Healthy() bool
	Stop(context.Context) error
}

var _ engine.ExternalRuntime = (*externalRuntime)(nil)

func newExternalRuntime(opts xrayexec.Options, bypass string) (*externalRuntime, error) {
	return newExternalRuntimeWith(opts, bypass, func(opts xrayexec.Options) (externalProcess, error) {
		return xrayexec.New(opts)
	})
}

func newExternalRuntimeWith(opts xrayexec.Options, bypass string, start func(xrayexec.Options) (externalProcess, error)) (*externalRuntime, error) {
	opts.BypassInterface = bypass
	rt, err := start(opts)
	if err != nil {
		return nil, err
	}
	return &externalRuntime{opts: opts, rt: rt, bypass: bypass, start: start}, nil
}

func convertExternalExits(exits []engine.ExternalExit) []xrayexec.Exit {
	converted := make([]xrayexec.Exit, 0, len(exits))
	for _, exit := range exits {
		converted = append(converted, xrayexec.Exit{
			ID: exit.ID, Tag: exit.Tag, Outbound: exit.Outbound,
		})
	}
	return converted
}

func (r *externalRuntime) Sync(ctx context.Context, exits []engine.ExternalExit) error {
	converted := convertExternalExits(exits)
	r.changeMu.Lock()
	defer r.changeMu.Unlock()
	r.mu.Lock()
	if r.rt == nil {
		r.mu.Unlock()
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "control.external",
			Message: "the external Xray engine is unavailable",
		}
	}
	r.exits = append([]xrayexec.Exit(nil), converted...)
	rt := r.rt
	r.mu.Unlock()
	return rt.Sync(ctx, converted)
}

// SetBypassInterface regenerates the external config with or without the TUN
// physical-interface binding. A new process is started before the old one is
// stopped, so a failed bind/restart leaves the previous runtime untouched and
// the caller fails closed.
func (r *externalRuntime) SetBypassInterface(ctx context.Context, name string) error {
	r.changeMu.Lock()
	defer r.changeMu.Unlock()
	r.mu.RLock()
	current := r.bypass
	opts := r.opts
	rt := r.rt
	exits := append([]xrayexec.Exit(nil), r.exits...)
	start := r.start
	r.mu.RUnlock()
	if name == current {
		return nil
	}
	opts.BypassInterface = name
	next, err := start(opts)
	if err != nil {
		return err
	}
	if len(exits) > 0 {
		syncCtx := ctx
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			syncCtx, cancel = context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
		}
		if err := next.SyncReplacing(syncCtx, exits); err != nil {
			// The previous runtime was never stopped and still owns its
			// handoffs; SyncReplacing cleaned only its staging config. Fail
			// closed for the requested switch without breaking the old safe
			// runtime or its canonical config.
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = next.Stop(stopCtx)
			stopCancel()
			return err
		}
	}
	r.mu.Lock()
	r.rt = next
	r.opts = opts
	r.bypass = name
	r.mu.Unlock()
	if rt != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = rt.Stop(stopCtx)
		cancel()
	}
	return nil
}

func (r *externalRuntime) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	r.mu.RLock()
	rt := r.rt
	r.mu.RUnlock()
	if rt == nil {
		return contract.SidecarHandoff{}, false
	}
	return rt.HandoffByID(id)
}

func (r *externalRuntime) Healthy() bool {
	r.mu.RLock()
	rt := r.rt
	r.mu.RUnlock()
	return rt != nil && rt.Healthy()
}

func (r *externalRuntime) Stop(ctx context.Context) error {
	r.changeMu.Lock()
	defer r.changeMu.Unlock()
	r.mu.Lock()
	rt := r.rt
	r.rt = nil
	r.exits = nil
	r.mu.Unlock()
	if rt == nil {
		return nil
	}
	return rt.Stop(ctx)
}

// unavailableExternal is the fail-closed stand-in used when the external gate
// failed at start. It publishes no handoff, so the engine excludes every
// Xray-native exit; nothing falls back to any internal engine.
type unavailableExternal struct{}

var _ engine.ExternalRuntime = unavailableExternal{}

func (unavailableExternal) Sync(context.Context, []engine.ExternalExit) error {
	return &contract.Failure{
		Kind:    contract.Unsupported,
		Path:    contract.PathLocal,
		Op:      "control.external",
		Message: "the external Xray engine is unavailable",
	}
}

func (unavailableExternal) HandoffByID(string) (contract.SidecarHandoff, bool) {
	return contract.SidecarHandoff{}, false
}

func (unavailableExternal) Healthy() bool { return false }

func (unavailableExternal) Stop(context.Context) error { return nil }

func (unavailableExternal) SetBypassInterface(context.Context, string) error { return nil }

// persistentExclusions filters the engine exclusions that describe the record
// from those that describe this process. An exclusion caused by the external
// runtime (gate failure, failed process start/Sync, missing handoff) is
// retried on the next engine start or reconcile instead of being written into
// state. A per-record exclusion (for example a document that cannot be
// encoded) is still persisted.
func persistentExclusions(excluded []engine.ExcludedExit) []engine.ExcludedExit {
	out := make([]engine.ExcludedExit, 0, len(excluded))
	for _, ex := range excluded {
		if ex.Transient {
			continue
		}
		out = append(out, ex)
	}
	return out
}

// externalRecoveryReason keeps the status/doctor text actionable: it names the
// unmet condition, the command or action that fixes it, and that the loaded
// exits are retried after a restart without a re-import.
func externalRecoveryReason(reason, fix string) string {
	if fix != "" {
		reason += "; " + fix
	}
	return reason + "; Xray-native exits stay loaded and are retried after the next engine start (no re-import needed)"
}

// externalRuntimeFailureReason is the status/doctor text for a gate that passed
// but whose process could not start or publish its handoffs.
func externalRuntimeFailureReason() string {
	return externalRecoveryReason(
		"the external Xray process did not start or publish its handoffs",
		"check the configured Xray executable and its log, then restart RouteLatch")
}

// externalExitsUnavailable reports whether Xray-native records are currently
// absent from the engine. That is true while the gate or runtime setup failed,
// before the engine starts, and after a live process dies. It is a view-only
// condition: the records stay loaded and no persisted verdict is rewritten.
func (s *Service) externalExitsUnavailable() bool {
	if !s.externalStarted {
		return false
	}
	return s.external == nil || s.externalReason != "" || !s.external.Healthy()
}

// poolView builds the presentation view with the current engine condition, so
// pool list, status, doctor and guardian never count an Xray-native record as
// usable or healthy while the process that owns it is unavailable.
func (s *Service) poolView(state contract.State, now time.Time) *pool.Pool {
	return pool.Build(state, now, pool.WithExternalUnavailable(s.externalExitsUnavailable()))
}

// externalUnavailableRecords counts Xray-native records the view would mark as
// temporarily unavailable. Invalid and already-unsupported records keep their
// own verdict and are not counted here.
func externalUnavailableRecords(state contract.State) int {
	n := 0
	for _, rec := range state.Records {
		if rec.Status == contract.RecordInvalid || rec.Status == contract.RecordUnsupported {
			continue
		}
		if needsExternalExit(rec) {
			n++
		}
	}
	return n
}

// setExternalVersion and knownExternalVersion keep the start-time version safe
// for release checks that run outside opMu.
func (s *Service) setExternalVersion(version string) {
	s.externalVersionMu.Lock()
	s.externalVersion = version
	s.externalVersionMu.Unlock()
}

func (s *Service) knownExternalVersion() string {
	s.externalVersionMu.RLock()
	defer s.externalVersionMu.RUnlock()
	return s.externalVersion
}

// initExternal selects the external engine for this process. It runs before
// engine.Start: the gate is re-checked here, and a broken gate or a failed
// runtime setup is reported through status (never by silently using an
// internal engine for these records).
func (s *Service) initExternal(records []contract.Record) {
	s.versions.clear()
	s.engineMode = engineModeExternal
	s.external = nil
	s.setExternalVersion("")
	s.externalReason = ""
	s.externalFailure = ""
	s.externalStarted = false
	s.externalRequired = needsExternalEngine(records)
	s.externalTransient = false
	s.externalStarted = true
	gate := externalGate(s.stateDir())
	if !gate.OK() {
		s.externalReason = externalRecoveryReason(gate.Reason, gate.Fix)
		s.externalFailure = externalFailureGate
		s.externalTransient = true
		s.external = unavailableExternal{}
		s.logger.Logf(levelWarning, "external.gate", "external Xray engine cannot start: %s", gate.Reason)
		return
	}
	s.setExternalVersion(gate.Version)
	if s.externalInjected != nil {
		s.external = s.externalInjected
		s.logger.Logf(levelInfo, "external.init", "external Xray engine configured, version %s", gate.Version)
		return
	}
	bypass := ""
	if s.bypass != nil && s.bypass.Active() {
		bypass = s.tunBypassInterface
	}
	rt, err := newExternalRuntime(xrayexec.Options{
		Executable: gate.Executable,
		ConfigDir:  filepath.Join(s.stateDir(), externalConfigDirName),
	}, bypass)
	if err != nil {
		s.externalReason = externalRecoveryReason(
			"the external Xray runtime could not be configured",
			"check that the state directory and its external subdirectory are writable and not symbolic links")
		s.externalFailure = externalFailureRuntime
		s.externalTransient = true
		s.external = unavailableExternal{}
		s.logger.Logf(levelWarning, "external.init", "external Xray engine cannot start: %s", s.externalReason)
		return
	}
	s.external = rt
	s.logger.Logf(levelInfo, "external.init", "external Xray engine configured, version %s", gate.Version)
}

// engineStatusData is the additive `status.engine` object. It reports the mode
// this process actually runs, never a stored wish.
type engineStatusData struct {
	Mode      string `json:"mode"`
	Available bool   `json:"available"`
	Healthy   bool   `json:"healthy"`
	Version   string `json:"version,omitempty"`
	// Failure distinguishes an unmet gate from a process failure. Both are
	// transient; the reason carries the actionable detail.
	Failure string `json:"failure,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// engineStatus builds the object from the runtime selected at start. There is
// only external mode; a nil runtime or missing gate means fail-closed.
func (s *Service) engineStatus() engineStatusData {
	out := engineStatusData{Mode: engineModeExternal, Version: s.knownExternalVersion()}
	out.Available = s.external != nil && s.externalReason == ""
	out.Healthy = out.Available && (!s.externalRequired || s.external.Healthy())
	switch {
	case s.externalReason != "":
		out.Failure = s.externalFailure
		out.Reason = s.externalReason
	case s.external == nil:
		out.Failure = externalFailureRuntime
		out.Reason = "the external Xray engine has not started"
	case !out.Healthy:
		out.Failure = externalFailureRuntime
		out.Reason = externalUnhealthyReason
	}
	return out
}

// clearStaleExternalConfig removes a credential-bearing config left by an
// abrupt service death. It runs at start before any new runtime is constructed
// and never follows a symlink or removes files outside the private directory.
func (s *Service) clearStaleExternalConfig() {
	xrayexec.ClearStaleConfig(filepath.Join(s.stateDir(), externalConfigDirName))
}

// setExternalBypass applies or clears the physical-interface binding on the
// running external engine. It is used by the TUN lifecycle before coverage can
// capture the external process's own outbound sockets.
func (s *Service) setExternalBypass(ctx context.Context, iface string) error {
	if s.external == nil {
		return nil
	}
	setter, ok := s.external.(interface {
		SetBypassInterface(context.Context, string) error
	})
	if !ok {
		if iface == "" {
			return nil
		}
		return &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "control.tun",
			Message: "the external Xray engine cannot bind to the physical interface; exits would loop through TUN",
		}
	}
	return setter.SetBypassInterface(ctx, iface)
}
