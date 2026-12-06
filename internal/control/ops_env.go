package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/platform"
	"routelatch/internal/systemproxy"
)

// This file owns the system-wide proxy environment surface (D49). The mode is a
// persisted wish; applied-ness is derived from the managed files, so a manual
// edit or delete appears as drift instead of being reported as success. Only new
// processes read these variables; an already-running process keeps its
// environment and is outside this feature's control.

// EnvFileData is one managed path in the `env status` payload.
type EnvFileData struct {
	Path    string `json:"path"`
	Scope   string `json:"scope"`
	Present bool   `json:"present"`
	Managed bool   `json:"managed"`
	Drifted bool   `json:"drifted"`
}

// EnvSystemData is the optional root-helper layer for APT/DNF5 (D62). Applied
// is derived from the helper's files, not from the mode; installed is false
// when the helper socket is absent.
type EnvSystemData struct {
	Installed bool          `json:"installed"`
	Applied   bool          `json:"applied"`
	Files     []EnvFileData `json:"files"`
	Notice    string        `json:"notice"`
}

// EnvStateData is the stable `env.status` / `env.set` payload. Every field is
// always present so the tray can render the same shape for both operations.
type EnvStateData struct {
	Mode           contract.ProxyEnvMode `json:"mode"`
	FollowDesktop  bool                  `json:"follow_desktop"`
	SOCKS          bool                  `json:"socks"`
	Applied        bool                  `json:"applied"`
	AppliedAt      string                `json:"applied_at"`
	DesktopApplied bool                  `json:"desktop_applied"`
	Files          []EnvFileData         `json:"files"`
	System         EnvSystemData         `json:"system"`
	Keys           []string              `json:"keys"`
	Notice         string                `json:"notice"`
}

// envStatusOp reports the preference and the derived file state. It never
// changes files and never calls systemctl.
func (s *Service) envStatusOp() (EnvStateData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.envStateLocked(""), nil
}

// envSetOp validates and persists one three-state switch, then reconciles the
// managed files for the new wish. Auto reuses the desktop proxy's applied
// marker; explicit on/off is never overridden by a later desktop transition.
func (s *Service) envSetOp(ctx context.Context, raw string) (EnvStateData, error) {
	mode, ok := contract.ParseProxyEnvMode(raw)
	if !ok {
		return EnvStateData{}, usage("env mode must be auto, on or off")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	snap, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.ProxyEnv.Mode = mode
		return nil
	})
	if err == nil {
		s.snap.Store(&snap)
	}
	s.pubMu.Unlock()
	if err != nil {
		return EnvStateData{}, err
	}
	notice, reconcileErr := s.reconcileProxyEnvLocked(ctx, false, "env.set")
	data := s.envStateLocked(notice)
	if reconcileErr != nil {
		return data, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.env_set",
			Message: "the proxy environment mode was saved but the managed files could not be updated",
			Err:     reconcileErr,
		}
	}
	return data, nil
}

// envSocksOp toggles the D66 ALL_PROXY rendering. It persists the preference
// first, then reconciles exactly like a mode change: while the managed env is
// applied and a listener runs, the files and restore point are rewritten with
// the new ALL_PROXY value; while env is off only the preference is stored.
func (s *Service) envSocksOp(ctx context.Context, raw string) (EnvStateData, error) {
	enabled, ok := parseSOCKSEnabled(raw)
	if !ok {
		return EnvStateData{}, usage("env socks must be on or off")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	snap, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.ProxyEnv.SOCKS = enabled
		return nil
	})
	if err == nil {
		s.snap.Store(&snap)
	}
	s.pubMu.Unlock()
	if err != nil {
		return EnvStateData{}, err
	}
	notice, reconcileErr := s.reconcileProxyEnvLocked(ctx, false, "env.socks")
	data := s.envStateLocked(notice)
	if reconcileErr != nil {
		return data, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.env_socks",
			Message: "the ALL_PROXY preference was saved but the managed files could not be updated",
			Err:     reconcileErr,
		}
	}
	return data, nil
}

// parseSOCKSEnabled accepts the two canonical values only; the CLI expands a
// unique on/off prefix before the request reaches control.
func parseSOCKSEnabled(raw string) (bool, bool) {
	switch raw {
	case "on":
		return true, true
	case "off":
		return false, true
	default:
		return false, false
	}
}

// envStateLocked builds the status payload. The caller holds opMu.
func (s *Service) envStateLocked(notice string) EnvStateData {
	snap := s.Snapshot()
	mode := snap.State.ProxyEnv.Mode.Effective()
	out := EnvStateData{
		Mode: mode, FollowDesktop: mode == contract.ProxyEnvAuto,
		SOCKS:          snap.State.ProxyEnv.SOCKS,
		DesktopApplied: snap.State.Desktop.Applied && !snap.State.Desktop.Cleared,
		Keys:           platform.ProxyEnvKeys(),
		Files:          []EnvFileData{},
	}
	if !snap.State.ProxyEnv.AppliedAt.IsZero() {
		out.AppliedAt = snap.State.ProxyEnv.AppliedAt.UTC().Format(time.RFC3339)
	}
	if s.proxyEnv == nil {
		out.Notice = "the managed proxy environment is not available in this process; use the running service ('routelatch run')"
		out.System = s.systemProxyState("")
		return out
	}
	values, valueErr := s.proxyEnvValues(snap)
	if valueErr != nil {
		out.System = s.systemProxyState("")
		out.Notice = "the listener configuration is not usable for the proxy environment"
		return out
	}
	inspection, err := s.proxyEnv.Inspect(values)
	if err != nil {
		out.System = s.systemProxyState(values.HTTPProxy)
		out.Notice = "the managed proxy environment files could not be inspected"
		return out
	}
	out.System = s.systemProxyState(values.HTTPProxy)
	out.Applied = inspection.Applied
	for _, file := range inspection.Files {
		out.Files = append(out.Files, EnvFileData{
			Path: SanitizeTerminal(file.Path), Scope: file.Scope,
			Present: file.Present, Managed: file.Managed, Drifted: file.Drifted,
		})
	}
	if notice == "" {
		notice = proxyEnvNotice(mode, s.listenersOpen, out.DesktopApplied, out.Applied,
			hasEnvDrift(inspection.Files), envForeignFile(inspection.Files))
	}
	if !out.System.Installed {
		if s.systemProxyManagedFilesPresent() {
			out.System.Notice = "the system package-manager proxy helper is not available and marked drop-ins may remain; run 'sudo routelatch env system uninstall'"
		} else if mode == contract.ProxyEnvOff && strings.Contains(out.System.Notice, "not installed or not running") {
			// Do not nag to install the helper after an explicit off. Keep a
			// real read/permission error untouched.
			out.System.Notice = ""
		}
	}
	// The restore point can hold a previous proxy URL with credentials. Status
	// names the recorded variables only; their values never leave the 0600 file.
	if keys, keyErr := s.proxyEnv.RestorePointKeys(); keyErr == nil && len(keys) > 0 {
		restore := "a systemd user environment restore point exists for " +
			strings.Join(keys, ", ") + "; it is restored on revert"
		if notice == "" {
			notice = restore
		} else {
			notice += "; " + restore
		}
	}
	out.Notice = SanitizeTerminal(notice)
	return out
}

func hasEnvDrift(files []platform.ProxyEnvFileState) bool {
	for _, file := range files {
		if file.Drifted {
			return true
		}
	}
	return false
}

// envForeignFile names one whole file that exists without our marker. Rc files
// are excluded: their normal state is "present but no block".
func envForeignFile(files []platform.ProxyEnvFileState) string {
	for _, file := range files {
		if isProxyEnvBlockScope(file.Scope) || !file.Present || file.Managed {
			continue
		}
		return filepath.Base(file.Path)
	}
	return ""
}

// isProxyEnvBlockScope reports files whose normal state is "present without
// our block". Only whole files can be foreign and block a write.
func isProxyEnvBlockScope(scope string) bool {
	switch scope {
	case platform.ProxyEnvScopeShellRC, platform.ProxyEnvScopeGitInclude,
		platform.ProxyEnvScopeNpm, platform.ProxyEnvScopePip:
		return true
	default:
		return false
	}
}

func proxyEnvNotice(mode contract.ProxyEnvMode, listenersOpen, desktopApplied, applied, drifted bool, foreign string) string {
	switch {
	case foreign != "":
		return foreign + " exists without RouteLatch markers; the proxy environment was not changed (move or remove it, then run 'routelatch env on')"
	case drifted:
		return "a managed proxy environment file changed outside RouteLatch; run 'routelatch env on' or 'routelatch env auto' to re-apply"
	case !listenersOpen && mode != contract.ProxyEnvOff:
		return "no traffic listener is running; the proxy environment is applied again on the next start"
	case mode == contract.ProxyEnvOn && !applied:
		return "the system-wide proxy environment is not applied; run 'routelatch env on' to apply it"
	case mode == contract.ProxyEnvAuto && desktopApplied && !applied:
		return "the desktop proxy is applied but the proxy environment is not; run 'routelatch env auto' to re-apply"
	case applied && mode == contract.ProxyEnvOff:
		return "proxy environment files are present although the mode is off; run 'routelatch env off' to revert"
	default:
		return ""
	}
}

// proxyEnvDesired is the mode/desktop wish, without the listener gate.
func proxyEnvDesired(snap contract.Snapshot) bool {
	switch snap.State.ProxyEnv.Mode.Effective() {
	case contract.ProxyEnvOn:
		return true
	case contract.ProxyEnvAuto:
		return snap.State.Desktop.Applied && !snap.State.Desktop.Cleared
	default:
		return false
	}
}

// proxyEnvValues reuses the launcher builder. While listeners are open the
// actual bound loopback addresses are used, so a configured-but-not-yet-bound
// listener change cannot point new processes at a closed port.
func (s *Service) proxyEnvValues(snap contract.Snapshot) (platform.ProxyEnvValues, error) {
	httpListen, socksListen := snap.Config.HTTPListen, snap.Config.SOCKSListen
	if s.listenersOpen && s.httpAddr != "" && s.socksAddr != "" {
		httpListen, socksListen = s.httpAddr, s.socksAddr
	}
	return platform.ProxyEnvValuesFor(platform.Targets{
		HTTPListen: httpListen, SOCKSListen: socksListen,
		NoProxy:       platform.NoProxyFor(snap.State.Bypass),
		SOCKSAllProxy: snap.State.ProxyEnv.SOCKS,
	})
}

// reconcileProxyEnvLocked applies or reverts for the current mode and desktop
// marker. Callers hold opMu. pubHeld reports that the caller already holds pubMu
// for snapshot publication. A closed listener makes the wish false, so new
// processes are never pointed at a loopback port nobody serves; the actual
// revert still requires a recorded apply (see applyProxyEnvDesiredLocked).
func (s *Service) reconcileProxyEnvLocked(ctx context.Context, pubHeld bool, cause string) (string, error) {
	desired := proxyEnvDesired(s.Snapshot())
	if !s.listenersOpen {
		desired = false
	}
	return s.applyProxyEnvDesiredLocked(ctx, desired, pubHeld, false, cause)
}

// revertProxyEnvLocked is the shutdown/stopped path: it overrides the mode wish
// but, like every implicit revert, only removes files this state recorded
// applying. An explicit off still reverts through the normal reconcile.
func (s *Service) revertProxyEnvLocked(ctx context.Context, pubHeld bool, cause string) (string, error) {
	return s.applyProxyEnvDesiredLocked(ctx, false, pubHeld, false, cause)
}

// desktopProxyEnvLocked reconciles only in auto mode: an explicit on/off must
// never be overridden by a desktop transition (D49). Callers already hold opMu
// and, when pubHeld is true, pubMu.
func (s *Service) desktopProxyEnvLocked(ctx context.Context, pubHeld bool) {
	if s.Snapshot().State.ProxyEnv.Mode.Effective() != contract.ProxyEnvAuto {
		return
	}
	if notice, err := s.reconcileProxyEnvLocked(ctx, pubHeld, "desktop"); err != nil {
		s.logger.Logf(levelWarning, "env.desktop_reconcile", "%s", notice)
	}
}

func (s *Service) applyProxyEnvDesiredLocked(ctx context.Context, desired, pubHeld, forceRevert bool, cause string) (string, error) {
	if s.proxyEnv == nil {
		return "the managed proxy environment is not available in this process", nil
	}
	snap := s.Snapshot()
	// An implicit revert only touches files this state recorded applying.
	// Auto mode that never applied (a fresh data dir, another instance, or a
	// process that started stopped) must not strip a managed environment that
	// belongs to someone else. Explicit off and a recorded apply always revert.
	// Restore can force a revert when the pre-restore snapshot proves the files
	// were applied but the restored state no longer wants them.
	if !desired && !forceRevert && snap.State.ProxyEnv.Mode.Effective() != contract.ProxyEnvOff &&
		snap.State.ProxyEnv.AppliedAt.IsZero() {
		return "", nil
	}
	var result platform.ProxyEnvResult
	var err error
	systemNotice := ""
	if desired {
		values, valueErr := s.proxyEnvValues(snap)
		if valueErr != nil {
			return "the listener configuration is not usable for the proxy environment", valueErr
		}
		result, err = s.proxyEnv.Apply(ctx, values)
		if err == nil {
			systemNotice = s.applySystemProxyLocked(ctx, values.HTTPProxy)
		}
	} else {
		result, err = s.proxyEnv.Revert(ctx)
		// A user-file revert failure must not leave APT/DNF5 pointing at a
		// listener this process is about to close.
		systemNotice = s.revertSystemProxyLocked(ctx)
	}
	if err != nil {
		var conflict *platform.ProxyEnvConflict
		if errors.As(err, &conflict) {
			notice := filepath.Base(conflict.Path) + " exists without RouteLatch markers; the proxy environment was not changed"
			s.logger.Logf(levelWarning, "env.conflict", "cause=%s path=%s", cause, SanitizeTerminal(conflict.Path))
			return notice, nil
		}
		s.logger.Logf(levelWarning, "env.reconcile_failed", "cause=%s", cause)
		return mergeProxyEnvNotices("the proxy environment could not be updated; no file was left half-written", systemNotice), err
	}
	// AppliedAt is the last successful apply; revert clears it. Every write is
	// per-file atomic, so a failure above cannot leave a partial file.
	at := time.Time{}
	if desired && result.Inspection.Applied {
		at = s.now().UTC()
	}
	if persistErr := s.persistProxyEnvAppliedAtLocked(ctx, at, pubHeld); persistErr != nil {
		s.logger.Logf(levelWarning, "env.applied_at", "cause=%s", cause)
		// The files and user-manager values are live now, but without the
		// recorded apply a later stop would not revert them. Roll the apply back
		// while the restore point still exists so no new process is left
		// pointing at this listener.
		if !at.IsZero() {
			reverted, revertErr := s.proxyEnv.Revert(ctx)
			if revertErr != nil {
				s.logger.Logf(levelWarning, "env.rollback_failed", "cause=%s", cause)
				return "the proxy environment could not record its applied time and the rollback failed; new processes may still point at the listener", errors.Join(persistErr, revertErr)
			}
			reverted.Notice = mergeProxyEnvNotices(reverted.Notice, s.revertSystemProxyLocked(ctx))
			if reverted.Notice != "" {
				// The files came back but the user manager kept the values
				// (the restore point is kept for a retry), so this is not a
				// complete rollback and must not be reported as one.
				s.logger.Logf(levelWarning, "env.rollback_incomplete", "cause=%s", cause)
				return "the proxy environment could not record its applied time and the user-manager values could not be reverted: " + reverted.Notice, persistErr
			}
			return "the proxy environment could not record its applied time; the change was rolled back", persistErr
		}
		return "the proxy environment files were updated but the applied time could not be saved", persistErr
	}
	s.logger.Logf(levelInfo, "env.reconcile", "cause=%s desired=%t applied=%t changed=%t",
		cause, desired, result.Inspection.Applied, result.Changed)
	return mergeProxyEnvNotices(result.Notice, systemNotice), nil
}

// systemProxyState reads the optional root-helper layer. A missing helper is a
// normal not-installed state, never a reason to fail env.status.
func (s *Service) systemProxyState(proxy string) EnvSystemData {
	out := EnvSystemData{Files: []EnvFileData{}}
	if s.systemProxy == nil {
		out.Notice = "the system package-manager proxy is not available in this process"
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := s.systemProxy.Status(ctx, proxy)
	if err != nil {
		if errors.Is(err, systemproxy.ErrUnavailable) {
			out.Notice = "the system package-manager proxy helper is not installed or not running; install it with 'sudo routelatch env system setup'"
		} else {
			out.Notice = "the system package-manager proxy status could not be read"
		}
		return out
	}
	out.Installed = true
	out.Applied = result.Applied
	for _, file := range result.Files {
		out.Files = append(out.Files, EnvFileData{
			Path: SanitizeTerminal(file.Path), Scope: file.Scope,
			Present: file.Present, Managed: file.Managed, Drifted: file.Drifted,
		})
	}
	out.Notice = SanitizeTerminal(result.Notice)
	return out
}

func (s *Service) applySystemProxyLocked(ctx context.Context, proxy string) string {
	if s.systemProxy == nil {
		return ""
	}
	result, err := s.systemProxy.Apply(ctx, proxy)
	if err != nil {
		if errors.Is(err, systemproxy.ErrUnavailable) {
			return "the system package-manager proxy helper is not installed or not running; user-level files were still applied (install with 'sudo routelatch env system setup')"
		}
		var remote *systemproxy.RemoteError
		if errors.As(err, &remote) {
			return "the system package-manager proxy could not be updated: " + SanitizeTerminal(remote.Message)
		}
		s.logger.Logf(levelWarning, "env.system_proxy_failed", "op=apply")
		return "the system package-manager proxy could not be updated; user-level files were still applied"
	}
	return SanitizeTerminal(result.Notice)
}

func (s *Service) systemProxyManagedFilesPresent() bool {
	if s.systemProxyFilesPresent != nil {
		return s.systemProxyFilesPresent()
	}
	return systemproxy.ManagedFilesPresent()
}

func (s *Service) revertSystemProxyLocked(ctx context.Context) string {
	if s.systemProxy == nil {
		return ""
	}
	result, err := s.systemProxy.Revert(ctx)
	if err != nil {
		if errors.Is(err, systemproxy.ErrUnavailable) {
			if s.systemProxyManagedFilesPresent() {
				return "the system package-manager proxy helper is not available, so its APT/DNF5 drop-ins could not be removed; run 'sudo routelatch env system uninstall' or remove the marked files"
			}
			return ""
		}
		s.logger.Logf(levelWarning, "env.system_proxy_failed", "op=revert")
		return "the system package-manager proxy could not be reverted"
	}
	return SanitizeTerminal(result.Notice)
}

func mergeProxyEnvNotices(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "; " + b
	}
}

func (s *Service) persistProxyEnvAppliedAtLocked(ctx context.Context, at time.Time, pubHeld bool) error {
	if s.Snapshot().State.ProxyEnv.AppliedAt.Equal(at) {
		return nil
	}
	if !pubHeld {
		s.pubMu.Lock()
		defer s.pubMu.Unlock()
	}
	snap, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.ProxyEnv.AppliedAt = at
		return nil
	})
	if err != nil {
		return err
	}
	s.snap.Store(&snap)
	return nil
}
