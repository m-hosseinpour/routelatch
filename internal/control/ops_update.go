package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/update"
	"routelatch/internal/xrayexec"
)

// autoCheckInterval bounds automatic release checks. A process checks at most
// once per day; the 30s probe ticker only decides when that check may start.
const autoCheckInterval = 24 * time.Hour

// engineVersionCacheTTL keeps a probed engine version fresh long enough that a
// 2s status poll does not exec it on every call, while a newly installed or
// reconfigured engine is still observed promptly.
const engineVersionCacheTTL = 5 * time.Minute

// errEngineNotInstalled distinguishes an absent optional engine (which status
// reports as such, not as an error) from a configured binary that is broken.
var errEngineNotInstalled = errors.New("engine not installed")

// engineUnusedEmbeddedReason explains a managed Xray install that the running
// embedded core does not use until the external engine is enabled.
const engineUnusedEmbeddedReason = "managed install under the data directory is unused until engine.external is enabled"

// UpdateEngineStatus is one engine row in the additive status/update view.
type UpdateEngineStatus struct {
	Engine               update.Engine `json:"engine"`
	Current              string        `json:"current"`
	Latest               string        `json:"latest"`
	UpdateAvailable      bool          `json:"update_available"`
	Kind                 string        `json:"kind"`
	Installed            bool          `json:"installed"`
	Path                 string        `json:"path"`
	InstalledVersion     string        `json:"installed_version,omitempty"`
	InstalledPath        string        `json:"installed_path,omitempty"`
	Error                string        `json:"error"`
	ConfirmationRequired bool          `json:"confirmation_required"`
	Reason               string        `json:"reason"`
}

// UpdateStatusData is the `update.status` payload and the additive
// `status.update` object. It never performs a network request.
type UpdateStatusData struct {
	Enabled     bool                 `json:"enabled"`
	AutoInstall bool                 `json:"auto_install"`
	Checking    bool                 `json:"checking"`
	CheckedAt   string               `json:"checked_at"`
	Engines     []UpdateEngineStatus `json:"engines"`
}

// UpdateInstallData reports a manual verified install.
type UpdateInstallData struct {
	Engine          update.Engine `json:"engine"`
	Current         string        `json:"current,omitempty"`
	Version         string        `json:"version,omitempty"`
	Path            string        `json:"path,omitempty"`
	PreviousVersion string        `json:"previous_version,omitempty"`
	Installed       bool          `json:"installed"`
	Notice          string        `json:"notice,omitempty"`
}

func updateEngines() []update.Engine {
	return []update.Engine{update.EngineXray, update.EngineSingBox}
}

// status builds the update view from local files and the last in-memory check.
func (s *Service) updateStatusData(ctx context.Context) UpdateStatusData {
	snap := s.Snapshot()
	out := UpdateStatusData{
		Enabled:     snap.Config.Updates.CheckEnabled(),
		AutoInstall: snap.Config.Updates.AutoInstall,
		Engines:     make([]UpdateEngineStatus, 0, 2),
	}
	s.updates.mu.Lock()
	out.Checking = s.updates.checking
	checkedAt := s.updates.checkedAt
	cached := make(map[update.Engine]update.Status, len(s.updates.statuses))
	for engine, status := range s.updates.statuses {
		cached[engine] = status
	}
	actionErrs := make(map[update.Engine]string, len(s.updates.actionErrs))
	for engine, errText := range s.updates.actionErrs {
		actionErrs[engine] = errText
	}
	installed := make(map[update.Engine]installedEngine, len(s.updates.installed))
	for engine, entry := range s.updates.installed {
		installed[engine] = entry
	}
	s.updates.mu.Unlock()
	if !checkedAt.IsZero() {
		out.CheckedAt = checkedAt.UTC().Format(time.RFC3339)
	}
	for _, eng := range updateEngines() {
		current, path, isInstalled, versionErr := s.currentEngineVersion(ctx, eng)
		inst, wasInstalled := installed[eng]
		managedVersion, managedPath := s.managedEngineInstall(eng)
		if managedVersion == "" && wasInstalled && inst.version != "" {
			// Keep the just-installed record even if the installer seam cannot
			// read its own pointer back.
			managedVersion, managedPath = inst.version, inst.path
		}
		overrideName, overrideActive := s.engineExecOverride(snap, eng)
		embeddedXray := eng == update.EngineXray && !snap.Config.EngineExternal
		overlayApplied := managedVersion != "" && !overrideActive
		switch eng {
		case update.EngineXray:
			// Embedded mode runs the pinned core, so a managed install is not
			// the engine even when no environment override is set.
			overlayApplied = overlayApplied && !embeddedXray
		case update.EngineSingBox:
			// An explicit sidecar executable keeps its own version; overlay
			// only when the resolved binary is the managed pointer.
			overlayApplied = overlayApplied && sameExecutable(path, managedPath)
		}
		if overlayApplied {
			// The running engine may still be the previous build; status
			// describes the verified install the next start will use.
			current = managedVersion
			isInstalled = true
			if managedPath != "" {
				path = managedPath
			}
			versionErr = nil
		}
		row := UpdateEngineStatus{
			Engine: eng, Current: current, Installed: isInstalled || managedVersion != "", Path: path,
			Kind:             update.UpdateNone.String(),
			InstalledVersion: managedVersion,
			InstalledPath:    managedPath,
		}
		if managedVersion != "" {
			row.Latest = managedVersion
		}
		status, checked := cached[eng]
		switch {
		case checked:
			latest := status.Latest
			if managedVersion != "" {
				// A stale cached release must never point below the version
				// already installed; a genuinely newer release still shows.
				if cmp, err := update.CompareVersions(eng, managedVersion, latest); err == nil && cmp > 0 {
					latest = managedVersion
				}
			}
			row.Latest = latest
			if status.Err == nil && current != "" && latest != "" {
				// Compare against the running binary, not the managed install:
				// an environment override older than the latest release still
				// needs an update even when a newer managed binary exists.
				if cmp, err := update.CompareVersions(eng, current, latest); err == nil {
					row.UpdateAvailable = cmp < 0
					if kind, err := update.ClassifyUpdate(eng, current, latest); err == nil {
						row.Kind = kind.String()
					}
				}
			}
			if status.Err != nil {
				row.Error = SanitizeTerminal(status.Err.Error())
			}
			if status.Release.Engine.Valid() && current != "" {
				if decision, err := update.DecideAutoInstall(update.AutoInstallInput{
					Engine: eng, Current: current, Release: status.Release,
					Platform: update.HostPlatform(),
				}); err == nil {
					row.ConfirmationRequired = decision.NeedsConfirmation
					if decision.Reason != "" {
						row.Reason = SanitizeTerminal(decision.Reason)
					}
				}
			}
		case managedVersion != "":
			if overrideActive {
				row.Reason = "installed under the data directory; " + overrideName + " takes precedence and remains the running executable; the managed install is unused until that override is removed"
			} else if embeddedXray {
				row.Reason = engineUnusedEmbeddedReason
			} else {
				row.Reason = "installed; restart the service to use it (the running engine is unchanged); no release check has run since"
			}
		default:
			switch {
			case !out.Enabled:
				row.Reason = "automatic update checks are disabled"
			case s.updateChecker == nil:
				row.Reason = "not checked; update checks are unavailable in this process"
			default:
				row.Reason = "not checked yet"
			}
		}
		if overrideActive && managedVersion != "" && !strings.Contains(row.Reason, "takes precedence") {
			reason := overrideName + " takes precedence and remains the running executable; the managed install is unused until that override is removed"
			if row.Reason == "" {
				row.Reason = "installed under the data directory; " + reason
			} else {
				row.Reason += "; " + reason
			}
		}
		if embeddedXray && managedVersion != "" && !strings.Contains(row.Reason, "engine.external") {
			if row.Reason == "" {
				row.Reason = engineUnusedEmbeddedReason
			} else {
				row.Reason += "; " + engineUnusedEmbeddedReason
			}
		}
		if versionErr != nil && row.Error == "" {
			switch {
			case errors.Is(versionErr, errEngineNotInstalled):
				if s.engineRequired(snap, eng) {
					row.Error = "the " + string(eng) + " engine is required by the loaded configuration but is not installed"
				} else {
					row.Reason = "optional engine not installed"
				}
			default:
				row.Error = SanitizeTerminal(versionErr.Error())
			}
		}
		if actionErr := actionErrs[eng]; actionErr != "" {
			row.Error = SanitizeTerminal(actionErr)
		}
		out.Engines = append(out.Engines, row)
	}
	return out
}

// engineRequired reports whether an engine's absence would break a feature the
// user actually uses: hysteria2 records need sing-box, and engine.external
// explicitly asks for the external Xray binary.
func (s *Service) engineRequired(snap contract.Snapshot, eng update.Engine) bool {
	switch eng {
	case update.EngineSingBox:
		for _, rec := range snap.State.Records {
			if rec.Protocol.RequiresSidecar() {
				return true
			}
		}
		return false
	case update.EngineXray:
		return snap.Config.EngineExternal
	default:
		return false
	}
}

// engineExecOverride names the environment variable that takes executable
// precedence over the managed install. The Xray override applies only in
// external mode; sing-box accepts its documented aliases.
func (s *Service) engineExecOverride(snap contract.Snapshot, eng update.Engine) (string, bool) {
	switch eng {
	case update.EngineXray:
		if !snap.Config.EngineExternal {
			return "", false
		}
		if strings.TrimSpace(os.Getenv(externalExecEnv)) != "" {
			return externalExecEnv, true
		}
	case update.EngineSingBox:
		for _, name := range []string{sidecarExecutableEnv, sidecarExecutableAlt, sidecarExecutableAlt2} {
			if strings.TrimSpace(os.Getenv(name)) != "" {
				return name, true
			}
		}
	}
	return "", false
}

// managedEngineInstall reports the engine version and path selected by the
// installer's current pointer, independent of executable precedence. Status
// uses it so installed_version/installed_path survive a service restart and
// stay visible while an environment override is the running binary.
func (s *Service) managedEngineInstall(eng update.Engine) (string, string) {
	if s.updateInstaller == nil {
		return "", ""
	}
	version, err := s.updateInstaller.Current(eng)
	if err != nil || version == "" {
		return "", ""
	}
	path, err := s.updateInstaller.CurrentPath(eng)
	if err != nil {
		return version, ""
	}
	return version, path
}

// sameFile reports whether two paths resolve to the same regular file, which
// is true for the managed `current` symlink and its version-directory target.
func sameFile(a, b string) bool {
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	return aerr == nil && berr == nil && os.SameFile(ai, bi)
}

// sameExecutable reports whether two path strings name the same executable.
// The lexical check covers a fake or not-yet-created install pointer; the
// stat check follows a `current` symlink to its version-directory target.
func sameExecutable(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	return sameFile(a, b)
}

// currentEngineVersion resolves the version this process would run for an
// engine. Xray mirrors the runtime gate: an absolute ROUTELATCH_XRAY_EXEC wins,
// then the installer's current pointer; it never describes a binary the engine
// would not run. sing-box uses the resolved sidecar executable. It never
// searches PATH. Results are cached briefly because status is polled often.
func (s *Service) currentEngineVersion(ctx context.Context, eng update.Engine) (string, string, bool, error) {
	if version, path, installed, err, ok := s.versions.get(eng, s.now()); ok {
		return version, path, installed, err
	}
	gen := s.versions.generation()
	version, path, installed, err := s.probeEngineVersion(ctx, eng)
	if ctx.Err() == nil {
		s.versions.put(eng, version, path, installed, err, gen, s.now())
	}
	return version, path, installed, err
}

func (s *Service) probeEngineVersion(ctx context.Context, eng update.Engine) (string, string, bool, error) {
	snap := s.Snapshot()
	switch eng {
	case update.EngineXray:
		if !snap.Config.EngineExternal {
			// Embedded mode runs the pinned core and has no external path; the
			// managed install is reported separately by installed_version/path.
			return engine.CoreVersion(), "", false, nil
		}
		gate := externalExecutable(s.stateDir())
		if gate.Reason != "" {
			return "", "", false, fmt.Errorf("%w: %s", errEngineNotInstalled, SanitizeTerminal(gate.Reason))
		}
		managedPath := ""
		if s.updateInstaller != nil {
			if p, err := s.updateInstaller.CurrentPath(update.EngineXray); err == nil {
				managedPath = p
			} else if !errors.Is(err, update.ErrNotInstalled) {
				return "", "", false, fmt.Errorf("the installed Xray pointer is broken: %w", err)
			}
		}
		envSet := strings.TrimSpace(os.Getenv(externalExecEnv)) != ""
		installed := false
		if !envSet && managedPath != "" {
			installed = sameFile(managedPath, gate.Executable)
		}
		// The engine status already holds the version of the binary this
		// process started; reuse it instead of probing the same executable.
		if snap.Config.EngineExternal && s.knownExternalVersion() != "" {
			return s.knownExternalVersion(), gate.Executable, installed, nil
		}
		info, statErr := os.Stat(gate.Executable)
		if statErr != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
			if !envSet && managedPath != "" {
				return "", gate.Executable, installed, fmt.Errorf("the installed Xray executable is missing or not executable")
			}
			if envSet {
				return "", gate.Executable, installed, fmt.Errorf("the configured Xray executable is not present or not executable")
			}
			return "", "", false, fmt.Errorf("%w: the external Xray engine is not installed", errEngineNotInstalled)
		}
		version, err := xrayexec.Version(gate.Executable)
		return version, gate.Executable, installed, err
	case update.EngineSingBox:
		path := s.sidecarPath
		if path == "" && s.updateInstaller != nil {
			p, err := s.updateInstaller.CurrentPath(update.EngineSingBox)
			switch {
			case err == nil:
				path = p
			case !errors.Is(err, update.ErrNotInstalled):
				return "", "", false, fmt.Errorf("the installed sing-box pointer is broken: %w", err)
			}
		}
		if path == "" {
			return "", "", false, fmt.Errorf("%w: no sing-box executable is configured", errEngineNotInstalled)
		}
		version, err := update.VersionOf(ctx, update.EngineSingBox, path)
		return version, path, true, err
	default:
		return "", "", false, fmt.Errorf("unknown engine %q", eng)
	}
}

func (s *Service) currentEngineVersions() map[update.Engine]string {
	out := make(map[update.Engine]string, 2)
	for _, eng := range updateEngines() {
		version, _, _, _ := s.currentEngineVersion(context.Background(), eng)
		out[eng] = version
	}
	return out
}

// engineVersionCache stores one probe per engine for a short TTL. The lock is
// held only for the map access, never across the subprocess. gen guards against
// a probe that started before an invalidation reinserting its stale result.
type engineVersionCache struct {
	mu      sync.Mutex
	gen     uint64
	entries map[update.Engine]engineVersionEntry
}

type engineVersionEntry struct {
	version   string
	path      string
	installed bool
	err       error
	at        time.Time
}

func (c *engineVersionCache) get(eng update.Engine, now time.Time) (string, string, bool, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[eng]
	if !ok || now.Sub(entry.at) > engineVersionCacheTTL {
		return "", "", false, nil, false
	}
	return entry.version, entry.path, entry.installed, entry.err, true
}

func (c *engineVersionCache) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *engineVersionCache) put(eng update.Engine, version, path string, installed bool, err error, gen uint64, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		// A clear or clearEngine happened while this probe was running.
		return false
	}
	if c.entries == nil {
		c.entries = make(map[update.Engine]engineVersionEntry)
	}
	c.entries[eng] = engineVersionEntry{version: version, path: path, installed: installed, err: err, at: now}
	return true
}

func (c *engineVersionCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.entries = nil
}

func (c *engineVersionCache) clearEngine(eng update.Engine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	delete(c.entries, eng)
}

// recordInstalledEngine marks a verified install for status and drops the
// cached probe so the next status reflects the new current pointer.
func (s *Service) recordInstalledEngine(eng update.Engine, version, path string) {
	if version == "" {
		return
	}
	s.updates.mu.Lock()
	if s.updates.installed == nil {
		s.updates.installed = make(map[update.Engine]installedEngine)
	}
	s.updates.installed[eng] = installedEngine{version: version, path: path, at: s.now()}
	s.updates.mu.Unlock()
	s.versions.clearEngine(eng)
}

func (s *Service) performUpdateCheck(ctx context.Context) []update.Status {
	current := s.currentEngineVersions()
	statuses := make([]update.Status, 0, 2)
	for _, eng := range updateEngines() {
		statuses = append(statuses, s.updateChecker.Check(ctx, eng, current[eng]))
	}
	now := s.now().UTC()
	s.updates.mu.Lock()
	s.updates.checking = false
	s.updates.checkedAt = now
	if s.updates.statuses == nil {
		s.updates.statuses = make(map[update.Engine]update.Status, len(statuses))
	}
	for _, status := range statuses {
		s.updates.statuses[status.Engine] = status
	}
	s.updates.mu.Unlock()
	return statuses
}

// runUpdateCheck performs one explicit check. It joins the same single-flight
// flag as the automatic path, so two checks never overlap.
func (s *Service) runUpdateCheck(ctx context.Context) ([]update.Status, error) {
	if s.updateChecker == nil {
		return nil, &contract.Failure{
			Kind: contract.Unsupported, Path: contract.PathLocal, Op: "control.updates",
			Message: "update checks are unavailable in this process; start the service with its normal data directory",
		}
	}
	s.updates.mu.Lock()
	if s.updates.checking {
		s.updates.mu.Unlock()
		return nil, &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "an update check is already running"}
	}
	s.updates.checking = true
	s.updates.mu.Unlock()
	return s.performUpdateCheck(ctx), nil
}

// maybeAutoCheck starts at most one background check per 24h. It returns
// immediately; a disabled preference, a missing seam, a shutting-down service,
// or an in-flight check makes no request at all.
func (s *Service) maybeAutoCheck() {
	if s.updateChecker == nil {
		return
	}
	if !s.Snapshot().Config.Updates.CheckEnabled() {
		return
	}
	now := s.now()
	s.updates.mu.Lock()
	due := !s.updates.checking &&
		(s.updates.checkedAt.IsZero() || now.Sub(s.updates.checkedAt) >= autoCheckInterval)
	if !due {
		s.updates.mu.Unlock()
		return
	}
	s.updates.checking = true
	s.updates.mu.Unlock()
	s.bgMu.Lock()
	if s.bgClosed || s.bgCtx == nil {
		s.bgMu.Unlock()
		s.clearUpdateChecking()
		return
	}
	s.bgWG.Add(1)
	ctx := s.bgCtx
	s.bgMu.Unlock()
	go func() {
		defer s.bgWG.Done()
		statuses := s.performUpdateCheck(ctx)
		if ctx.Err() != nil {
			// A shutdown canceled the check; no install may start.
			return
		}
		s.autoInstallUpdates(ctx, statuses)
	}()
}

func (s *Service) clearUpdateChecking() {
	s.updates.mu.Lock()
	s.updates.checking = false
	s.updates.mu.Unlock()
}

// autoInstallUpdates applies the fail-closed automatic policy only when the
// user enabled it and the install root is writable. It never restarts the
// engine; the new files take effect on the next start. ctx is the service
// lifetime context: a canceled shutdown aborts before and during an install.
func (s *Service) autoInstallUpdates(ctx context.Context, statuses []update.Status) {
	if ctx.Err() != nil {
		return
	}
	snap := s.Snapshot()
	if !snap.Config.Updates.AutoInstall || s.updateInstaller == nil {
		return
	}
	if !s.updateInstallWritable() {
		s.logger.Logf(levelWarning, "update.auto_install", "the engine install root is not writable; no update was installed")
		return
	}
	for _, status := range statuses {
		if ctx.Err() != nil {
			return
		}
		if !status.OK() || !status.UpdateAvailable {
			continue
		}
		decision, err := update.DecideAutoInstall(update.AutoInstallInput{
			Engine: status.Engine, Current: status.Current, Release: status.Release,
			Platform: update.HostPlatform(),
		})
		if err != nil {
			s.setUpdateActionError(status.Engine, "automatic update decision failed")
			continue
		}
		if !decision.Install {
			if decision.NeedsConfirmation {
				s.logger.Logf(levelInfo, "update.auto_install", "engine=%s needs confirmation: %s", status.Engine, decision.Reason)
			}
			continue
		}
		if installed, err := s.updateInstaller.Current(status.Engine); err == nil && installed == status.Release.Version {
			// The current pointer already selects this release; reinstalling
			// would only fail with ErrVersionExists. The running engine still
			// needs a restart to pick it up.
			path, _ := s.updateInstaller.CurrentPath(status.Engine)
			s.recordInstalledEngine(status.Engine, installed, path)
			s.setUpdateActionError(status.Engine, "")
			continue
		}
		result, err := s.updateInstaller.Install(ctx, status.Release, update.HostPlatform())
		if err != nil {
			s.setUpdateActionError(status.Engine, "automatic install failed: "+err.Error())
			s.logger.Logf(levelWarning, "update.auto_install", "engine=%s install failed: %s", status.Engine, err.Error())
			continue
		}
		s.recordInstalledEngine(result.Engine, result.Version, result.BinaryPath)
		s.setUpdateActionError(status.Engine, "")
		s.logger.Logf(levelInfo, "update.auto_install", "engine=%s version=%s installed; restart required", result.Engine, result.Version)
	}
}

func (s *Service) setUpdateActionError(eng update.Engine, text string) {
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	if s.updates.actionErrs == nil {
		s.updates.actionErrs = make(map[update.Engine]string)
	}
	if text == "" {
		delete(s.updates.actionErrs, eng)
		return
	}
	s.updates.actionErrs[eng] = text
}

func (s *Service) updateInstallWritable() bool {
	if s.updateInstaller == nil {
		return false
	}
	dir := strings.TrimSpace(s.updateInstaller.Dir())
	if dir == "" {
		return false
	}
	if info, err := os.Stat(dir); err == nil {
		return info.IsDir() && info.Mode().Perm()&0o200 != 0
	}
	info, err := os.Stat(filepath.Dir(dir))
	return err == nil && info.IsDir() && info.Mode().Perm()&0o200 != 0
}

func (s *Service) updateStatusOp(ctx context.Context) (UpdateStatusData, error) {
	return s.updateStatusData(ctx), nil
}

func (s *Service) updateCheckOp(ctx context.Context) (UpdateStatusData, error) {
	if _, err := s.runUpdateCheck(ctx); err != nil {
		return UpdateStatusData{}, err
	}
	return s.updateStatusData(ctx), nil
}

func (s *Service) updateInstallOp(ctx context.Context, rawID string) (UpdateInstallData, error) {
	eng := update.Engine(strings.ToLower(strings.TrimSpace(rawID)))
	if !eng.Valid() {
		return UpdateInstallData{}, usage("update install needs xray or sing-box")
	}
	if s.updateChecker == nil || s.updateInstaller == nil {
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.Unsupported, Path: contract.PathLocal, Op: "control.updates",
			Message: "verified engine installs are unavailable in this process; start the service with its normal data directory",
		}
	}
	if !s.updateInstallWritable() {
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "control.updates",
			Message: "the engine install root is not writable; no update was installed",
		}
	}
	// The installer's current pointer, not the embedded core, answers whether
	// an external binary is actually installed. Embedded mode reports the core
	// version even when no install exists, so it cannot decide this alone.
	installedVersion, installedErr := s.updateInstaller.Current(eng)
	installedPath := ""
	switch {
	case installedErr == nil:
		path, pathErr := s.updateInstaller.CurrentPath(eng)
		if pathErr != nil {
			return UpdateInstallData{}, &contract.Failure{
				Kind: contract.Internal, Path: contract.PathLocal, Op: "control.updates",
				Message: "the installed " + string(eng) + " pointer could not be resolved; no install was attempted",
				Err:     pathErr,
			}
		}
		installedPath = path
	case errors.Is(installedErr, update.ErrNotInstalled):
		installedVersion = ""
	default:
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.updates",
			Message: "the installed " + string(eng) + " pointer could not be read; no install was attempted",
			Err:     installedErr,
		}
	}
	isInstalled := installedVersion != ""
	current, currentPath, _, versionErr := s.currentEngineVersion(ctx, eng)
	currentForCheck := current
	if isInstalled {
		currentForCheck = installedVersion
	}
	if currentForCheck == "" {
		// An absent engine has no probed version. Xray still has a pinned core
		// to compare against; sing-box uses a zero baseline.
		if eng == update.EngineXray {
			currentForCheck = engine.CoreVersion()
		} else {
			currentForCheck = "0.0.0"
		}
	}
	if !isInstalled && versionErr != nil && !errors.Is(versionErr, errEngineNotInstalled) {
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.updates",
			Message: "the current " + string(eng) + " version could not be determined; no install was attempted",
			Err:     versionErr,
		}
	}
	status := s.updateChecker.Check(ctx, eng, currentForCheck)
	if status.Err != nil {
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathLocal, Op: "control.updates",
			Message: "the release check failed; no install was attempted",
			Err:     status.Err,
		}
	}
	latest := status.Release.Version
	if latest == "" {
		latest = status.Latest
	}
	snap := s.Snapshot()
	overrideName, overrideActive := s.engineExecOverride(snap, eng)
	embeddedXray := eng == update.EngineXray && !snap.Config.EngineExternal
	if latest == "" {
		return UpdateInstallData{
			Engine: eng, Current: current,
			Notice: "already up to date; no install was attempted",
		}, nil
	}
	if isInstalled {
		if cmp, err := update.CompareVersions(eng, installedVersion, latest); err == nil && cmp >= 0 {
			s.recordInstalledEngine(eng, installedVersion, installedPath)
			notice := "already installed; restart required to use it (the running engine is unchanged)"
			switch {
			case overrideActive:
				notice = "already installed under the data directory; " + overrideName +
					" takes precedence and remains the running executable; the managed install is unused until that override is removed"
			case embeddedXray:
				notice = "already installed under the data directory; the embedded Xray engine remains active until engine.external is on; the managed install is unused"
			}
			return UpdateInstallData{
				Engine: eng, Current: current, Version: installedVersion,
				Path: installedPath, Installed: true,
				Notice: notice,
			}, nil
		}
	}
	// An external binary must be at least as new as the core it replaces;
	// otherwise the running engine would refuse it at the version gate.
	floor := currentForCheck
	if eng == update.EngineXray {
		floor = engine.CoreVersion()
	}
	if cmp, err := update.CompareVersions(eng, latest, floor); err == nil && cmp < 0 {
		var reason string
		if eng == update.EngineXray {
			reason = "the latest stable Xray release " + latest + " is older than the embedded core " +
				floor + "; external mode requires a binary at least as new as the embedded core"
		} else {
			reason = "the latest stable " + string(eng) + " release " + latest +
				" is older than the current version " + floor +
				"; an external binary must be at least as new as the version it replaces"
		}
		return UpdateInstallData{}, &contract.Failure{
			Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "control.updates",
			Message: reason + "; no install was attempted",
		}
	}
	result, err := s.updateInstaller.Install(ctx, status.Release, update.HostPlatform())
	if err != nil {
		s.setUpdateActionError(eng, "install failed: "+err.Error())
		return UpdateInstallData{}, err
	}
	s.recordInstalledEngine(result.Engine, result.Version, result.BinaryPath)
	s.setUpdateActionError(eng, "")
	notice := "restart required: the new engine is installed; restart the service to use it (the running engine is unchanged)"
	switch {
	case overrideActive:
		notice = "installed under the data directory; " + overrideName +
			" still takes precedence, so a restart keeps using " + currentPath +
			" and the managed binary is not used until that override is removed"
	case embeddedXray:
		notice = "installed under the data directory; the embedded Xray engine remains active until engine.external is on, so the managed binary is unused"
	}
	return UpdateInstallData{
		Engine: result.Engine, Current: current, Version: result.Version,
		Path: result.BinaryPath, PreviousVersion: result.PreviousVersion, Installed: true,
		Notice: notice,
	}, nil
}

// updateDoctorCheck is the network-free doctor summary. It reads only the
// in-memory check cache and local installed versions.
func (s *Service) updateDoctorCheck(ctx context.Context) Check {
	snap := s.Snapshot()
	if !snap.Config.Updates.CheckEnabled() {
		return Check{
			Name: "updates", Status: "ok",
			Detail: "automatic update checks are off",
			Fix:    "routelatch config set updates.check on",
		}
	}
	if s.updateChecker == nil {
		return Check{
			Name: "updates", Status: "warn",
			Detail: "automatic update checks are unavailable in this process; no release information is cached",
			Fix:    "start the service with its normal data directory",
		}
	}
	status := s.updateStatusData(ctx)
	if status.CheckedAt == "" {
		return Check{
			Name: "updates", Status: "warn",
			Detail: "automatic update checks are enabled but no check has completed yet",
			Fix:    "routelatch update check",
		}
	}
	var findings []string
	for _, row := range status.Engines {
		if row.Error != "" {
			findings = append(findings, string(row.Engine)+": "+row.Error)
			continue
		}
		if row.UpdateAvailable {
			findings = append(findings, string(row.Engine)+" "+row.Current+" -> "+row.Latest)
		}
	}
	if len(findings) > 0 {
		return Check{
			Name: "updates", Status: "warn",
			Detail: "last check " + status.CheckedAt + ": " + strings.Join(findings, "; "),
			Fix:    "routelatch update install xray|sing-box",
		}
	}
	return Check{
		Name: "updates", Status: "ok",
		Detail: "last check " + status.CheckedAt + "; no newer stable release is known",
	}
}
