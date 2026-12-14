package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/pool"
	"routelatch/internal/update"
	"routelatch/internal/xrayexec"
)

// This file owns the optional external Xray engine (`engine.external`). The
// application keeps routing policy, selection, probes, listeners and the
// fail-closed behavior; only the Xray-native outbounds move to a separate
// `xray` process. The first version is gated: TCP only, so TUN must be off and
// udp_mode must be off. A refusal is always explicit and never a silent
// fallback to the embedded core (see engine.external).

const (
	// externalExecEnv names an absolute Xray executable. It is the only
	// environment override; the package never searches PATH.
	externalExecEnv = "ROUTELATCH_XRAY_EXEC"

	externalEnginesDirName = "engines"
	externalEngineName     = "xray"
	externalBinaryName     = "xray"
	externalConfigDirName  = "external"

	engineModeEmbedded = "embedded"
	engineModeExternal = "external"

	// externalUnhealthyReason is the status reason when the process that owns
	// the exits is not running. It never names a destination.
	externalUnhealthyReason = "the external Xray process is not running; exits fail closed"

	// externalFailureGate and externalFailureRuntime keep status/doctor able to
	// distinguish an unmet gate from a process that passed the gate but failed
	// to start or stay running. Both are transient conditions.
	externalFailureGate    = "gate"
	externalFailureRuntime = "runtime"
)

// externalGateResult reports whether the gated mode may be used. Reason names
// the first unmet requirement and Fix is the actionable command or action; both
// are empty when the gate is satisfied. It never carries a credential.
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

// externalGate checks the executable and the documented environment gates. It
// runs `xray version` only after the binary passed the existence/executable
// checks, and it never starts the engine process.
func externalGate(cfg contract.Config, stateDir string) externalGateResult {
	gate := externalExecutable(stateDir)
	if gate.Reason != "" {
		return gate
	}
	info, err := os.Stat(gate.Executable)
	switch {
	case err != nil:
		return externalGateResult{
			Reason: "the Xray executable is not present at " + gate.Executable,
			Fix:    "install the Xray engine under the state directory or set " + externalExecEnv + " to its absolute path",
		}
	case info.IsDir() || info.Mode().Perm()&0o111 == 0:
		return externalGateResult{
			Reason: "the Xray executable at " + gate.Executable + " is not executable",
			Fix:    "make the configured Xray binary runnable (chmod +x)",
		}
	}
	if cfg.TunEnabled {
		return externalGateResult{
			Reason: "engine.external requires TUN off",
			Fix:    "run 'routelatch tun off'",
		}
	}
	if effectiveUDPMode(cfg.UDPMode) != contract.UDPModeOff {
		return externalGateResult{
			Reason: "engine.external requires udp_mode=off",
			Fix:    "run 'routelatch config set udp_mode off'",
		}
	}
	version, err := xrayexec.Version(gate.Executable)
	if err != nil {
		return externalGateResult{
			Reason: "the Xray executable did not report a usable version",
			Fix:    "check that the configured executable is a working Xray binary",
		}
	}
	embedded := engine.CoreVersion()
	cmp, err := update.CompareVersions(update.EngineXray, version, embedded)
	switch {
	case err != nil:
		// Anything outside the calendar-coded YY.MM.BUILD form cannot be
		// ordered against the pinned core; an old semantic "1.x" release lands
		// here too, so it is refused rather than silently accepted.
		return externalGateResult{
			Reason: "the Xray executable reported version " + SanitizeTerminal(version) +
				", which cannot be compared with the embedded core " + embedded,
			Fix: "install a current Xray release (calendar-coded YY.MM.BUILD)",
		}
	case cmp < 0:
		return externalGateResult{
			Reason: "the external Xray version " + SanitizeTerminal(version) +
				" is older than the embedded core " + embedded,
			Fix: "install a current Xray release; the external binary must not be older than the embedded core",
		}
	}
	gate.Version = SanitizeTerminal(version)
	return gate
}

// parseEngineExternal accepts the documented on/off pair only.
//
// Downgrade note: a binary that predates this key ignores engine_external=true
// and runs the embedded core. Turn engine.external off before downgrading; the
// installed configuration is not silently rewritten for the older binary.
func parseEngineExternal(raw string) (bool, bool) {
	switch raw {
	case "on":
		return true, true
	case "off":
		return false, true
	default:
		return false, false
	}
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
// process rather than the embedded core, the SOCKS5 adapter or the sidecar.
func needsExternalExit(rec contract.Record) bool {
	return rec.Protocol != contract.ProtocolSOCKS5 && !rec.Protocol.RequiresSidecar()
}

// externalRuntime adapts the process-backed runtime to the narrow engine
// interface, so internal/engine does not import internal/xrayexec.
type externalRuntime struct{ rt *xrayexec.Runtime }

var _ engine.ExternalRuntime = externalRuntime{}

func (r externalRuntime) Sync(ctx context.Context, exits []engine.ExternalExit) error {
	converted := make([]xrayexec.Exit, 0, len(exits))
	for _, exit := range exits {
		converted = append(converted, xrayexec.Exit{
			ID: exit.ID, Tag: exit.Tag, Outbound: exit.Outbound,
		})
	}
	return r.rt.Sync(ctx, converted)
}

func (r externalRuntime) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	return r.rt.HandoffByID(id)
}

func (r externalRuntime) Healthy() bool { return r.rt.Healthy() }

func (r externalRuntime) Stop(ctx context.Context) error { return r.rt.Stop(ctx) }

// unavailableExternal is the fail-closed stand-in used when engine.external is
// configured but its gate failed at start. It publishes no handoff, so the
// engine excludes every Xray-native exit; nothing falls back to the embedded
// core, whose document does not contain those outbounds in this mode.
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
	if s.engineMode != engineModeExternal {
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

// initExternal selects the engine mode for this process. It runs before
// engine.Start: the gate is re-checked here, and a broken gate or a failed
// runtime setup is reported through status (never by silently using the
// embedded core for these records).
func (s *Service) initExternal(cfg contract.Config, records []contract.Record) {
	s.versions.clear()
	s.engineMode = engineModeEmbedded
	s.external = nil
	s.setExternalVersion("")
	s.externalReason = ""
	s.externalFailure = ""
	s.externalStarted = false
	s.externalRequired = needsExternalEngine(records)
	s.externalTransient = false
	if !cfg.EngineExternal {
		return
	}
	s.engineMode = engineModeExternal
	s.externalStarted = true
	gate := externalGate(cfg, s.stateDir())
	if !gate.OK() {
		s.externalReason = externalRecoveryReason(gate.Reason, gate.Fix)
		s.externalFailure = externalFailureGate
		s.externalTransient = true
		s.external = unavailableExternal{}
		s.logger.Logf(levelWarning, "external.gate", "engine.external cannot start: %s", gate.Reason)
		return
	}
	s.setExternalVersion(gate.Version)
	if s.externalInjected != nil {
		s.external = s.externalInjected
		s.logger.Logf(levelInfo, "external.init", "external Xray engine configured, version %s", gate.Version)
		return
	}
	rt, err := xrayexec.New(xrayexec.Options{
		Executable: gate.Executable,
		ConfigDir:  filepath.Join(s.stateDir(), externalConfigDirName),
	})
	if err != nil {
		s.externalReason = externalRecoveryReason(
			"the external Xray runtime could not be configured",
			"check that the state directory and its external subdirectory are writable and not symbolic links")
		s.externalFailure = externalFailureRuntime
		s.externalTransient = true
		s.external = unavailableExternal{}
		s.logger.Logf(levelWarning, "external.init", "engine.external cannot start: %s", s.externalReason)
		return
	}
	s.external = externalRuntime{rt: rt}
	s.logger.Logf(levelInfo, "external.init", "external Xray engine configured, version %s", gate.Version)
}

// engineStatusData is the additive `status.engine` object. It reports the mode
// this process actually runs, never the stored wish alone.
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

// engineStatus builds the object from the mode selected at start. A nil
// external runtime in external mode means the gate refused it; the reason is
// the same one doctor reports.
func (s *Service) engineStatus() engineStatusData {
	if s.engineMode != engineModeExternal {
		return engineStatusData{
			Mode: engineModeEmbedded, Available: true, Healthy: true,
			Version: engine.CoreVersion(),
		}
	}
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

// setEngineExternal validates and persists the gated mode switch. Enabling is
// refused unless every documented requirement is met; disabling is always
// allowed. The switch takes effect at the next engine start.
func (s *Service) setEngineExternal(ctx context.Context, value string) (ConfigData, error) {
	enabled, ok := parseEngineExternal(value)
	if !ok {
		return ConfigData{}, usage("engine.external must be on or off")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	if enabled {
		gate := externalGate(s.Snapshot().Config, s.stateDir())
		if !gate.OK() {
			message := "engine.external cannot be enabled: " + gate.Reason
			if gate.Fix != "" {
				message += "; " + gate.Fix
			}
			return ConfigData{}, &contract.Failure{
				Kind: contract.Unsupported, Path: contract.PathLocal,
				Op: "config.set", Message: message,
			}
		}
	}
	snap, err := s.store.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = enabled
		cfg.SchemaVersion = contract.SchemaVersionCurrent
		return nil
	})
	if err != nil {
		return ConfigData{}, err
	}
	s.snap.Store(&snap)
	s.versions.clear()
	return ConfigData{
		Path: SanitizeTerminal(s.paths.Config), Values: snap.Config,
		Notice: "engine.external applies at the next engine start; the running engine keeps its current mode",
	}, nil
}
