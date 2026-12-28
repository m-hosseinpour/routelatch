package control

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/update"
)

const (
	// externalInstallStartupTimeout bounds the automatic install attempted while
	// the service starts. A slow or unavailable network must not hold the
	// listeners forever; the failure is recorded and the bounded background
	// retry takes over.
	externalInstallStartupTimeout = 45 * time.Second
	// externalInstallRetryMaxAttempts bounds failed install attempts in one
	// process, including the mandatory startup attempt.
	externalInstallRetryMaxAttempts = 5
	externalInstallRetryBase        = time.Minute
	externalInstallRetryMaxDelay    = 16 * time.Minute
)

var errEngineInstallNotNeeded = errors.New("external Xray engine is already installed or overridden")

// externalEngineInstallNeeded reports whether the default managed Xray binary
// is absent and no explicit environment override is configured. An existing
// path (even a broken one) is left for the gate/doctor to report rather than
// overwritten behind the user's back.
func (s *Service) externalEngineInstallNeeded() bool {
	if strings.TrimSpace(os.Getenv(externalExecEnv)) != "" {
		return false
	}
	gate := externalExecutable(s.stateDir())
	if gate.Reason != "" || gate.Executable == "" {
		return false
	}
	_, err := os.Stat(gate.Executable)
	return errors.Is(err, os.ErrNotExist)
}

// startupExternalEngineInstall attempts one mandatory bounded install before
// the external runtime gate is evaluated. A failure leaves the service running
// fail-closed and arms the background retry.
func (s *Service) startupExternalEngineInstall(ctx context.Context) {
	if !s.externalEngineInstallNeeded() {
		return
	}
	if s.updateChecker == nil || s.updateInstaller == nil {
		s.logger.Logf(levelWarning, "engine.install", "the external Xray engine is missing and no verified installer is available in this process")
		return
	}
	if !s.updateInstallWritable() {
		s.logger.Logf(levelWarning, "engine.install", "the external Xray engine is missing and the install root is not writable")
		s.noteEngineInstallFailure(errors.New("the engine install root is not writable"), false)
		return
	}
	installCtx, cancel := context.WithTimeout(ctx, externalInstallStartupTimeout)
	_, err := s.attemptExternalEngineInstall(installCtx)
	cancel()
	if err != nil {
		if errors.Is(err, errEngineInstallNotNeeded) {
			return
		}
		s.logger.Logf(levelWarning, "engine.install", "automatic Xray install failed during startup: %s", err.Error())
		s.noteEngineInstallFailure(err, true)
		return
	}
	s.logger.Logf(levelInfo, "engine.install", "external Xray engine installed automatically for startup")
}

// attemptExternalEngineInstall performs one release check and verified install.
// It never starts the engine or changes the running process; a successful
// startup call is used by initExternal, a background call only installs files
// and requires a later restart.
func (s *Service) attemptExternalEngineInstall(ctx context.Context) (update.InstallResult, error) {
	if !s.externalEngineInstallNeeded() {
		return update.InstallResult{}, errEngineInstallNotNeeded
	}
	if s.updateChecker == nil || s.updateInstaller == nil {
		return update.InstallResult{}, errors.New("verified engine installs are unavailable in this process")
	}
	if !s.updateInstallWritable() {
		return update.InstallResult{}, errors.New("the engine install root is not writable")
	}
	status := s.updateChecker.Check(ctx, update.EngineXray, minimumExternalXrayVersion)
	if status.Err != nil {
		return update.InstallResult{}, status.Err
	}
	release := status.Release
	if release.Version == "" {
		return update.InstallResult{}, errors.New("the release check returned no stable Xray version")
	}
	if cmp, err := update.CompareVersions(update.EngineXray, release.Version, minimumExternalXrayVersion); err != nil {
		return update.InstallResult{}, err
	} else if cmp < 0 {
		return update.InstallResult{}, &contract.Failure{
			Kind:    contract.PolicyDenied,
			Path:    contract.PathLocal,
			Op:      "control.updates",
			Message: "the latest stable Xray release is older than the minimum supported version; no install was attempted",
		}
	}
	result, err := s.updateInstaller.Install(ctx, release, update.HostPlatform())
	if err != nil {
		return update.InstallResult{}, err
	}
	s.recordInstalledEngine(result.Engine, result.Version, result.BinaryPath)
	s.setUpdateActionError(result.Engine, "")
	return result, nil
}

// noteEngineInstallFailure records a sanitized failure and schedules the next
// bounded background retry. Startup and background attempts share the same
// retry ledger in memory only.
func (s *Service) noteEngineInstallFailure(cause error, schedule bool) {
	text := SanitizeTerminal(cause.Error())
	if text == "" {
		text = "automatic install failed"
	}
	s.updates.mu.Lock()
	if schedule && s.externalEngineInstallNeeded() && s.updateChecker != nil && s.updateInstaller != nil {
		attempts := s.updates.engineInstallAttempts + 1
		s.updates.engineInstallAttempts = attempts
		if attempts < externalInstallRetryMaxAttempts {
			delay := externalInstallRetryBase << (attempts - 1)
			if delay > externalInstallRetryMaxDelay {
				delay = externalInstallRetryMaxDelay
			}
			s.updates.engineInstallPending = true
			s.updates.engineInstallNext = s.now().Add(delay)
			s.updates.engineInstallLastErr = text
			s.updates.mu.Unlock()
			s.setUpdateActionError(update.EngineXray, "automatic install failed (retrying): "+text)
			return
		}
		s.updates.engineInstallPending = false
		s.updates.engineInstallNext = time.Time{}
		s.updates.engineInstallLastErr = text
	} else {
		s.updates.engineInstallPending = false
		s.updates.engineInstallNext = time.Time{}
		s.updates.engineInstallLastErr = text
	}
	s.updates.mu.Unlock()
	s.setUpdateActionError(update.EngineXray, "automatic install failed: "+text+"; run 'routelatch update install xray'")
}

// maybeRetryEngineInstall starts one bounded background retry when due. Like
// maybeAutoCheck it returns immediately and joins the service background wait
// group so shutdown never leaves an install running.
func (s *Service) maybeRetryEngineInstall() {
	if s.updateChecker == nil || s.updateInstaller == nil {
		return
	}
	if !s.externalEngineInstallNeeded() {
		s.clearEngineInstallRetry()
		return
	}
	now := s.now()
	s.updates.mu.Lock()
	if !s.updates.engineInstallPending || s.updates.engineInstallRunning || now.Before(s.updates.engineInstallNext) {
		s.updates.mu.Unlock()
		return
	}
	s.updates.engineInstallRunning = true
	s.updates.mu.Unlock()
	s.bgMu.Lock()
	if s.bgClosed || s.bgCtx == nil {
		s.bgMu.Unlock()
		s.updates.mu.Lock()
		s.updates.engineInstallRunning = false
		s.updates.mu.Unlock()
		return
	}
	s.bgWG.Add(1)
	ctx := s.bgCtx
	s.bgMu.Unlock()
	go func() {
		defer s.bgWG.Done()
		installCtx, cancel := context.WithTimeout(ctx, externalInstallStartupTimeout)
		result, err := s.attemptExternalEngineInstall(installCtx)
		cancel()
		if err != nil {
			if errors.Is(err, errEngineInstallNotNeeded) {
				s.clearEngineInstallRetry()
				s.finishEngineInstallRunning()
				return
			}
			if ctx.Err() == nil {
				s.logger.Logf(levelWarning, "engine.install.retry", "automatic Xray install retry failed: %s", err.Error())
				s.noteEngineInstallFailure(err, true)
			}
			s.finishEngineInstallRunning()
			return
		}
		s.clearEngineInstallRetry()
		s.logger.Logf(levelInfo, "engine.install.retry", "external Xray %s installed; restart required to use it", result.Version)
		s.markExternalInstalled(result.Version)
		s.finishEngineInstallRunning()
	}()
}

// finishEngineInstallRunning releases the in-flight marker only after the retry
// ledger (pending/next/attempts) has been updated, so a concurrent probe tick
// can never observe a due retry and start a duplicate install.
func (s *Service) finishEngineInstallRunning() {
	s.updates.mu.Lock()
	s.updates.engineInstallRunning = false
	s.updates.mu.Unlock()
}

func (s *Service) clearEngineInstallRetry() {
	s.updates.mu.Lock()
	s.updates.engineInstallPending = false
	s.updates.engineInstallAttempts = 0
	s.updates.engineInstallNext = time.Time{}
	s.updates.engineInstallLastErr = ""
	s.updates.mu.Unlock()
}

// markExternalInstalled updates the unavailable engine status when an install
// completes while the running engine still cannot use it. It never restarts the
// engine automatically.
func (s *Service) markExternalInstalled(version string) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if s.externalReason == "" && s.externalFailure == "" {
		return
	}
	s.externalReason = "the external Xray engine " + SanitizeTerminal(version) +
		" is installed; restart RouteLatch to use it"
	s.externalFailure = externalFailureGate
}

// clearExternalInstallPendingForManualInstall is called after a verified manual
// install so the background retry does not duplicate the work or keep an old
// action error visible.
func (s *Service) clearExternalInstallPendingForManualInstall(eng update.Engine) {
	if eng != update.EngineXray {
		return
	}
	s.clearEngineInstallRetry()
	s.setUpdateActionError(update.EngineXray, "")
}
