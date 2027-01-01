package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/platform"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

type listenersData struct {
	HTTP  string `json:"http"`
	SOCKS string `json:"socks"`
}

type poolAlertData struct {
	Active bool `json:"active"`
	// Reason is the fixed alert condition: no_usable_exit (D48) or
	// no_healthy_exit (D70). It is omitted while the alert is inactive.
	Reason contract.PoolAlertReason `json:"reason,omitempty"`
	// Since is the RFC3339 instant the alert episode began (zero usable or zero
	// healthy, whichever came first). It is omitted while the alert is inactive.
	Since string `json:"since,omitempty"`
	// Retrying reports that the pool still has at least one honest probe, so a
	// recovery attempt is scheduled or in progress.
	Retrying bool `json:"retrying"`
	// NextRetryAt is the next scheduled recovery attempt. It is omitted when no
	// retry is scheduled, for example when the pool has no probeable record.
	NextRetryAt string `json:"next_retry_at,omitempty"`
}

type poolStatusData struct {
	Total   int `json:"total"`
	Usable  int `json:"usable"`
	Healthy int `json:"healthy"`
	// UsableCount and HealthyCount are additive aliases with explicit count
	// names (D70). They always equal usable/healthy; the older keys are kept so
	// no consumer breaks.
	UsableCount  int `json:"usable_count"`
	HealthyCount int `json:"healthy_count"`
	Cooling      int `json:"cooling"`
	// ActiveExit is the exit the pool path uses now: the manual pin when
	// selected_exit is set, otherwise the automatic selector's current exit.
	// It is empty before the first automatic choice (docs/contracts.md §2.5).
	ActiveExit contract.ExitID `json:"active_exit"`
	// Alert is the pool availability state. It is active in targeted/all-proxy
	// while no exit is usable or none is healthy (docs/contracts.md §2.4, D70).
	Alert poolAlertData `json:"alert"`
}

type proofStatusData struct {
	Confirmed int `json:"confirmed"`
	Accepted  int `json:"accepted"`
}

type connectionsData struct {
	Open    int             `json:"open"`
	Dialing int             `json:"dialing"`
	Proofs  proofStatusData `json:"proofs"`
}

type diagnosticsData struct {
	Enabled bool `json:"enabled"`
	Queued  int  `json:"queued"`
	// PendingProposals is the additive count of pending diagnostic proposals
	// in service memory. Older payloads omit the key; the pointer keeps
	// "not reported" distinct from a real zero so the tray can use count
	// changes as a fast refresh signal without inventing refreshes on skew.
	PendingProposals *int `json:"pending_proposals,omitempty"`
}

// StatusData is the documented `status` payload.
type StatusData struct {
	// Ready is true only while management serves this request and, unless the
	// stored mode is stopped, both traffic listeners are bound and accepting.
	// Stopped is a valid ready state with listeners_open=false (§7.1).
	Ready         bool                   `json:"ready"`
	ListenersOpen bool                   `json:"listeners_open"`
	Mode          contract.Mode          `json:"mode"`
	PolicyVersion contract.PolicyVersion `json:"policy_version"`
	// SelectedExit is the manual pin, not the automatic choice: empty means
	// automatic ranking. It is reported because a pin silently disables the
	// D16 ranking and is never replaced on failure (docs/contracts.md §2.5).
	SelectedExit contract.ExitID `json:"selected_exit"`
	// ResumeRequiresRestart is true only when this process entered stopped
	// mode, so a restart is the only way back (§2.7). It is false for a fresh
	// process that started in the stored stopped state and in every other mode.
	// The pointer keeps "unknown" distinct from false: status always emits an
	// explicit true/false, but a consumer decoding an older payload without the
	// key sees nil and must treat the answer as unknown (docs/contracts.md §7.1).
	ResumeRequiresRestart *bool           `json:"resume_requires_restart"`
	Listeners             listenersData   `json:"listeners"`
	Pool                  poolStatusData  `json:"pool"`
	Connections           connectionsData `json:"connections"`
	Diagnostics           diagnosticsData `json:"diagnostics"`
	// Tun is additive. Older status payloads have no `tun` key, so a consumer
	// decoding them sees nil/unknown; this process always emits the object.
	Tun *contract.TunStatus `json:"tun"`
	// DNS is the additive authoritative DNS-through-pool view (§12.5). Older
	// payloads lack the key; this process always emits the object and status.dns
	// itself has no warnings field.
	DNS contract.DNSStatus `json:"dns"`
	// UDPMode is the configured UDP proxy preference (the wish), not proof of
	// the applied TUN route. It is additive and older payloads lack the key
	// (docs/contracts.md §11.2).
	UDPMode contract.UDPMode `json:"udp_mode"`
	// Engine is the additive engine status view. Older payloads lack the key;
	// this process always emits the object with mode=external.
	Engine engineStatusData `json:"engine"`
	// Update is the additive release-check view. Older payloads lack the key;
	// this process always emits the object and never performs network I/O here.
	Update UpdateStatusData `json:"update"`
	// UDPCounters merges the owner-scoped counters. A nil value is JSON null:
	// the owner is unavailable, and a fabricated zero would claim it counted
	// nothing (docs/contracts.md §11.2).
	UDPCounters map[contract.UDPCounter]*uint64 `json:"udp_counters"`
	Warnings    []string                        `json:"warnings"`
}

func (s *Service) status(ctx context.Context) (StatusData, error) {
	// A version probe can run an engine binary. Resolve it before taking opMu
	// so a status poll never holds command mutations across a subprocess; the
	// version cache makes the usual poll a memory read.
	update := s.updateStatusData(ctx)
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap := s.Snapshot()
	now := s.now().UTC()
	p := s.poolView(snap.State, now)
	counts := p.Counts()
	resumeRequiresRestart := s.stopped && s.stoppedByThisProcess
	activeExit := snap.State.SelectedExit
	if activeExit == "" && s.reranker != nil {
		activeExit = s.reranker.Current()
	}
	alertActive, alertReason, alertSince, alertNext, alertRetrying := s.guardianStatus(snap.State.Mode, counts.Usable, counts.Healthy)
	alert := poolAlertData{Active: alertActive, Reason: alertReason, Retrying: alertRetrying}
	if alertActive {
		alert.Since = alertSince.UTC().Format(time.RFC3339)
		if !alertNext.IsZero() {
			alert.NextRetryAt = alertNext.UTC().Format(time.RFC3339)
		}
	}
	out := StatusData{
		Ready:         s.stopped || s.listenersOpen,
		ListenersOpen: s.listenersOpen,
		Mode:          snap.State.Mode, PolicyVersion: snap.State.PolicyVersion,
		SelectedExit:          snap.State.SelectedExit,
		ResumeRequiresRestart: &resumeRequiresRestart,
		Listeners:             listenersData{HTTP: s.httpAddr, SOCKS: s.socksAddr},
		Pool: poolStatusData{
			Total: counts.Total, Usable: counts.Usable, Healthy: counts.Healthy,
			UsableCount: counts.Usable, HealthyCount: counts.Healthy, Cooling: counts.Cooling,
			ActiveExit: activeExit, Alert: alert,
		},
		Diagnostics: diagnosticsData{Enabled: snap.Config.Diagnostics.Enabled},
		UDPMode:     effectiveUDPMode(snap.Config.UDPMode),
		Engine:      s.engineStatus(),
		Update:      update,
	}
	if s.diag != nil {
		st := s.diag.Stats()
		out.Diagnostics.Queued = st.Queued
	} else {
		// Proposals are memory only (D21); report pending in-process entries
		// instead of reading a persisted list that no longer exists.
		out.Diagnostics.Queued = len(s.props.Pending())
	}
	pendingProposals := s.props.PendingCount()
	out.Diagnostics.PendingProposals = &pendingProposals
	for _, ci := range s.reg.Snapshot() {
		switch ci.State {
		case contract.ConnDialing:
			out.Connections.Dialing++
		case contract.ConnOpen:
			out.Connections.Open++
		}
		switch ci.Proof {
		case contract.ProofConfirmed:
			out.Connections.Proofs.Confirmed++
		case contract.ProofAccepted:
			out.Connections.Proofs.Accepted++
		}
	}
	warmTransports := 0
	if s.engine != nil {
		warmTransports = len(s.engine.WarmTransports())
	}
	if !s.listenersOpen {
		out.Listeners = listenersData{HTTP: s.httpListen, SOCKS: s.socksListen}
	}
	tun, dnsStatus, dnsWarnings := s.dnsAndTunStatusLocked(ctx, snap)
	out.DNS = dnsStatus
	out.Tun = &tun
	out.UDPCounters = s.udpCountersStatus(&tun)
	out.Warnings = statusWarnings(snap, now, s.listenersOpen, s.stopped, resumeRequiresRestart, warmTransports, s.externalExitsUnavailable())
	if s.egressFailureRecent(now) {
		out.Warnings = append(out.Warnings, egressFailureWarning)
	}
	out.Warnings = append(out.Warnings, tunWarnings(out.Tun, snap.State.Mode, snap.State.Desktop.Applied)...)
	out.Warnings = append(out.Warnings, s.udpStatusWarnings(snap, out.Tun, s.listenersOpen, s.stopped)...)
	out.Warnings = append(out.Warnings, dnsWarnings...)
	return out, nil
}

func statusWarnings(snap contract.Snapshot, now time.Time, listenersOpen, stopped, resumeRequiresRestart bool, engineTransports int, externalUnavailable bool) []string {
	var warnings []string
	p := pool.Build(snap.State, now, pool.WithExternalUnavailable(externalUnavailable))
	counts := p.Counts()
	insecure := 0
	for _, rec := range p.Records() {
		// p.Records carries the derived status, so this warning and the
		// unsupported count below agree with `pool list` and `doctor`.
		if rec.Status == contract.RecordUnsupported &&
			(rec.StatusReason == contract.ReasonInsecureTLSRemoved || rec.InsecureTLS) {
			insecure++
		}
	}
	if externalUnavailable {
		if n := externalUnavailableRecords(snap.State); n > 0 {
			warnings = append(warnings, fmt.Sprintf("%d Xray-native exit(s) are temporarily unavailable because the external Xray engine is not running; they stay loaded and are retried after restart (no re-import needed)", n))
		}
	}
	if counts.Unsupported > 0 {
		warnings = append(warnings, fmt.Sprintf("%d record(s) are unsupported or quarantined", counts.Unsupported))
	}
	if insecure > 0 {
		warnings = append(warnings, "TLS verification was disabled in an imported link; replace it with a valid certificate or pinnedPeerCertSha256")
	}
	if counts.Usable == 0 && (snap.State.Mode == contract.ModeTargeted || snap.State.Mode == contract.ModeProxyAll) {
		warnings = append(warnings, "pool has no usable exit; approved destinations fail with pool_unavailable; run 'pool refresh' or 'pool add <link>'")
	}
	if counts.Usable > 0 && counts.Healthy == 0 &&
		(snap.State.Mode == contract.ModeTargeted || snap.State.Mode == contract.ModeProxyAll) {
		warnings = append(warnings, "pool has usable exits but none has proven connectivity; approved destinations may fail until a probe target proves an exit")
	}
	if snap.State.SelectedExit != "" && !poolHas(p, snap.State.SelectedExit) {
		warnings = append(warnings, "the manually selected exit no longer exists; run 'pool select auto'")
	}
	if stopped {
		if resumeRequiresRestart {
			warnings = append(warnings, "service is stopped; traffic listeners are closed and leaving this mode needs a process restart")
		} else {
			// A fresh process that started in the stored stopped mode has not
			// opened the engine yet, so a mode change is the resume; do not send
			// the user looking for a restart that is not needed.
			warnings = append(warnings, "service is stopped; traffic listeners are closed; choose a mode to resume, no process restart is needed")
		}
	} else if !listenersOpen {
		warnings = append(warnings, "traffic listeners are not running; management is available but no traffic can be routed")
	}
	if snap.State.Desktop.Applied && !listenersOpen {
		warnings = append(warnings, "desktop proxy is recorded as applied but no listener is running; run 'desktop proxy restore'")
	}
	if snap.State.Mode == contract.ModeDirectAll {
		warnings = append(warnings, "all-direct mode: pool is unused and automatic probing is off")
	}
	if engineTransports > 0 {
		warnings = append(warnings, fmt.Sprintf("%d engine transport(s) are warm outside the registry; only a process restart clears them", engineTransports))
	}
	if warnings == nil {
		warnings = []string{}
	}
	for i := range warnings {
		warnings[i] = SanitizeTerminal(warnings[i])
	}
	return warnings
}

// ---------- doctor ----------

// Check is one doctor finding. Detail is factual; Fix is an actionable command
// or empty. No check claims a protection the service does not provide.
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | error
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// DoctorData is the `doctor` payload.
type DoctorData struct {
	Checks []Check `json:"checks"`
}

// capabilityProbeTimeout bounds the advisory tray probe. A wedged session bus
// must not hold the management operation that serves doctor.
var capabilityProbeTimeout = time.Second

func (s *Service) doctor(ctx context.Context) (DoctorData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap, err := s.store.Load(ctx)
	if err != nil {
		return DoctorData{}, withResidueNote(err, s.store.Residue())
	}
	paths := s.paths
	if paths.State == "" {
		paths = s.store.Paths()
	}
	var checks []Check
	add := func(name, status, detail, fix string) {
		checks = append(checks, Check{Name: name, Status: status, Detail: SanitizeTerminal(detail), Fix: SanitizeTerminal(fix)})
	}

	for _, item := range []struct {
		name string
		path string
		dir  bool
		perm os.FileMode
	}{
		{"state_dir", paths.StateDir, true, 0o700},
		{"state_file", paths.State, false, 0o600},
		{"config_dir", paths.ConfigDir, true, 0o700},
		{"runtime_dir", paths.RuntimeDir, true, 0o700},
		{"config_file", paths.Config, false, 0o600},
	} {
		info, err := os.Stat(item.path)
		if os.IsNotExist(err) {
			if item.name == "state_file" || item.name == "config_file" {
				add(item.name, "ok", "not created yet; defaults will be used", "")
			} else {
				add(item.name, "warn", "directory does not exist yet", "")
			}
			continue
		}
		if err != nil {
			add(item.name, "error", "cannot inspect: permission denied or unreadable", "check the path and its parent permissions")
			continue
		}
		want := item.perm
		if info.Mode().Perm() != want {
			fix := "chmod " + strconv.FormatUint(uint64(want.Perm()), 8) + " " + filepath.Base(item.path)
			add(item.name, "warn", fmt.Sprintf("mode is %04o, expected %04o", info.Mode().Perm(), want), fix)
		} else {
			add(item.name, "ok", fmt.Sprintf("mode %04o", info.Mode().Perm()), "")
		}
	}

	if info, err := os.Stat(paths.Socket); err == nil {
		mode := info.Mode().Perm()
		detail := fmt.Sprintf("socket mode %04o", mode)
		if info.Mode()&os.ModeSocket == 0 {
			add("management_socket", "error", "path exists but is not a Unix socket", "remove the stale path or choose another data dir")
		} else if mode&0o077 != 0 {
			add("management_socket", "warn", detail+"; group/other can open it", "chmod 600 "+filepath.Base(paths.Socket))
		} else if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
			add("management_socket", "warn", detail+"; owned by another uid", "inspect the instance directory")
		} else {
			add("management_socket", "ok", detail+"; same-uid peer check is enforced (root and same-uid processes are inside the boundary)", "")
		}
	} else if os.IsNotExist(err) {
		if s.listenersOpen || s.stopped {
			add("management_socket", "warn", "management socket is not set up in this process", "")
		} else {
			add("management_socket", "warn", "service is not running", "start it with 'routelatch run'")
		}
	}

	listenerOK := isLoopbackListen(snap.Config.HTTPListen) && isLoopbackListen(snap.Config.SOCKSListen)
	if listenerOK {
		add("listeners", "ok", "both traffic listeners are literal loopback addresses: "+snap.Config.HTTPListen+", "+snap.Config.SOCKSListen, "")
	} else {
		add("listeners", "error", "listener configuration is not a loopback host:port pair", "set http_listen/socks_listen to 127.0.0.1 or ::1")
	}
	if s.listenersOpen {
		bound := isLoopbackListen(s.httpAddr) && isLoopbackListen(s.socksAddr)
		if bound {
			add("bound_listeners", "ok", "traffic listeners are bound on loopback", "")
		} else {
			add("bound_listeners", "error", "a bound listener is not loopback", "stop the service and check the listener configuration")
		}
	}

	p := s.poolView(snap.State, s.now().UTC())
	counts := p.Counts()
	switch {
	case counts.Total == 0:
		add("pool", "warn", "pool is empty; approved destinations fail with pool_unavailable", "routelatch pool refresh --all or routelatch pool add <link>")
	case counts.Usable == 0:
		add("pool", "warn", fmt.Sprintf("no usable exit (total %d, cooling %d, unsupported %d, invalid %d)", counts.Total, counts.Cooling, counts.Unsupported, counts.Invalid), "run 'pool tcping' or 'pool real-delay' or refresh the source")
	default:
		add("pool", "ok", fmt.Sprintf("%d usable of %d records", counts.Usable, counts.Total), "")
	}
	if counts.Unsupported > 0 || counts.Invalid > 0 {
		fix := "routelatch pool list"
		if hasInsecure(snap.State.Records) {
			fix = "replace skip-verify links with a valid certificate or pinnedPeerCertSha256"
		}
		add("quarantined_records", "warn", fmt.Sprintf("%d unsupported and %d invalid records are kept for reporting and never dialed", counts.Unsupported, counts.Invalid), fix)
	}
	// The external engine condition is reported from the same gate and the same
	// executable resolution the service uses, so doctor never promises a mode
	// the next start would refuse.
	gate := externalGate(s.stateDir())
	switch {
	case !gate.OK():
		add("engine", "warn",
			"the external Xray engine cannot start: "+gate.Reason+
				"; Xray-native exits stay loaded and are retried after the next engine start (no re-import needed)",
			gate.Fix)
	case s.externalStarted && s.externalFailure == externalFailureGate:
		add("engine", "warn", "the external Xray engine is unavailable until restart after the earlier unmet requirement: "+s.externalReason,
			"restart RouteLatch after fixing the requirement")
	case s.externalStarted && s.externalFailure == externalFailureRuntime:
		add("engine", "warn", "the external Xray engine runtime failed: "+s.externalReason,
			"check the configured Xray executable and its log, then restart RouteLatch")
	case s.externalStarted && s.externalRequired && s.external != nil && !s.external.Healthy():
		add("engine", "warn", externalUnhealthyReason+
			"; Xray-native exits stay loaded and are retried after restart (no re-import needed)",
			"check the external Xray process, then restart RouteLatch")
	default:
		add("engine", "ok", fmt.Sprintf("external Xray %s at %s (TCP and UDP; TUN uses the physical-interface bypass)", gate.Version, gate.Executable), "")
	}
	updateCheck := s.updateDoctorCheck(ctx)
	add(updateCheck.Name, updateCheck.Status, updateCheck.Detail, updateCheck.Fix)
	if snap.State.SchemaVersion != contract.SchemaVersionCurrent {
		add("schema_version", "error", fmt.Sprintf("state schema %d, expected %d", snap.State.SchemaVersion, contract.SchemaVersionCurrent), "restore a compatible backup")
	} else {
		add("schema_version", "ok", fmt.Sprintf("state schema %d", snap.State.SchemaVersion), "")
	}

	residue := s.store.Residue()
	switch {
	case len(residue.Warnings) > 0:
		add("proposal_residue", "warn", strings.Join(residue.Warnings, "; "),
			"inspect the named file; RouteLatch leaves a file it cannot parse or verify untouched")
	case residue.Rewritten > 0:
		add("proposal_residue", "ok", fmt.Sprintf("legacy proposal history was removed from %d file(s) on open", residue.Rewritten), "")
	default:
		add("proposal_residue", "ok", "no legacy proposal history in state or backups", "")
	}

	logPath := s.logPath
	if logPath == "" {
		logPath = filepath.Join(paths.LogDir, "routelatch.log")
	}
	if err := logFileWritable(logPath); err != nil {
		add("log_file", "warn", "log file "+logPath+" is not writable: "+err.Error(), "check the log directory permissions; the service keeps serving without a file log")
	} else {
		add("log_file", "ok", "log file "+logPath+" is writable", "")
	}

	// App-mode capability. Both are required by the default `run` and by
	// autostart, which has no headless fallback (§7.5, R-21). A failure is a
	// warning, not a doctor error: `run --headless` and the service do not
	// need either.
	if s.trayProbe == nil {
		add("tray_available", "warn", "tray availability was not probed in this process", "start the app from a desktop session to check the tray")
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, capabilityProbeTimeout)
		probeErr := s.trayProbe(probeCtx)
		timedOut := errors.Is(probeErr, context.DeadlineExceeded) || errors.Is(probeCtx.Err(), context.DeadlineExceeded)
		cancel()
		switch {
		case timedOut:
			add("tray_available", "warn", "the tray probe did not answer within its deadline; the tray is not verified",
				"use 'routelatch run --headless' (autostart needs a desktop session with a tray)")
		case probeErr != nil:
			add("tray_available", "warn", "no StatusNotifier tray host is available for the app: "+probeErr.Error(),
				"use 'routelatch run --headless' (autostart needs a desktop session with a tray)")
		default:
			add("tray_available", "ok", "a StatusNotifier tray host is registered", "")
		}
	}
	if s.pidfdProbe == nil {
		add("pidfd_available", "warn", "pidfd availability was not probed in this process", "start the app to check pidfd support")
	} else if err := s.pidfdProbe(); err != nil {
		add("pidfd_available", "warn", "pidfd_open is not available for the app: "+err.Error(),
			"use 'routelatch run --headless' or the opt-in service (the app needs Linux >= 5.3 with pidfd_open allowed)")
	} else {
		add("pidfd_available", "ok", "pidfd_open is allowed", "")
	}

	tun := s.tunStatus(ctx, snap)
	tun, dnsSt, dnsWarnings := s.dnsAndTunStatusForTunLocked(snap, tun)
	tunStale := tun.State == contract.TunOn && tun.SocksAddress != "" && !s.tunTargetMatches(tun)
	switch {
	case snap.State.Mode == contract.ModeStopped:
		// A stopped service suppresses normal TUN warnings, so doctor must
		// inspect the actual state instead of always claiming TUN is off.
		switch tun.State {
		case contract.TunOff:
			add("tun", "ok", "service is stopped; TUN is off (the saved preference is kept)", "")
		case contract.TunOn:
			add("tun", "warn", "service is stopped but TUN is still on", "run 'routelatch tun off'; if the engine is unavailable, run 'sudo routelatch tun uninstall' or stop routelatch-tun.socket then routelatch-tun.service")
		default:
			add("tun", "warn", "service is stopped and TUN could not be verified off: state="+string(tun.State), "stop routelatch-tun.socket then routelatch-tun.service if TUN is still active, or run 'sudo routelatch tun uninstall'")
		}
	case tun.State == contract.TunOn:
		detail := "TUN is on: DNS is " + string(tun.DNS) + " and non-DNS UDP is " + string(tun.UDP)
		fix := ""
		if snap.State.Mode == contract.ModeDirectAll {
			detail += "; all-direct mode still blocks UDP but gains nothing from the pool"
		}
		if !tun.Desired {
			detail += "; TUN is on although it is not requested"
			fix = "run 'routelatch tun off' to close the unwanted TUN layer"
		} else if tunStale {
			detail += "; the running service targets a different SOCKS listener"
			fix = "disable and re-enable TUN after the listener change"
		}
		if tun.LastError == contract.TunReasonConflict && !tunStale && tun.Desired {
			detail += "; a TUN conflict was reported"
		}
		if fix != "" {
			add("tun", "warn", detail, fix)
		} else {
			add("tun", "ok", detail, "")
		}
	case tun.Helper == contract.TunHelperIncompatible:
		add("tun", "warn", "the installed TUN helper is incompatible with this build", "reinstall the helper with 'routelatch tun setup'")
	case tun.Desired:
		fix := "install the optional helper with 'routelatch tun setup'"
		switch tun.LastError {
		case contract.TunReasonServiceUnavailable:
			fix = "start the TUN service or reinstall it with 'routelatch tun setup'"
		case contract.TunReasonPlatformUnsupported:
			fix = "TUN needs Linux 5.7 or newer with a physical default route; keep TUN off on this system"
		case contract.TunReasonConflict:
			fix = "disable and re-enable TUN after the listener change; if TUN is stuck, run 'sudo routelatch tun uninstall' or stop routelatch-tun.socket then routelatch-tun.service"
		case contract.TunReasonSidecarLoopRisk:
			fix = "remove the hysteria2 exit or update the pinned sidecar so it can bind route.default_interface"
		}
		add("tun", "warn", "TUN is requested but not active: "+string(tun.LastError), fix)
	case tun.LastError == contract.TunReasonConflict:
		// The helper did not confirm a clean off at startup. This is not a
		// healthy default: crash-left TUN may still capture traffic.
		add("tun", "warn", "TUN could not be verified off; the helper did not confirm a clean stop", "run 'routelatch tun off' or 'sudo routelatch tun uninstall'; stopping routelatch-tun.socket then routelatch-tun.service is the engine-independent path; the engine keeps its own dials outside TUN meanwhile")
	default:
		add("tun", "ok", "TUN is off; the proxy listeners work normally", "")
	}

	// DNS-through-pool reads the same conditions as status.dns/status.warnings
	// and never prints the resolver URL, a query, a domain or an exit.
	dnsCheck := dnsDoctorFinding(snap, dnsSt, dnsWarnings)
	add(dnsCheck.Name, dnsCheck.Status, dnsCheck.Detail, dnsCheck.Fix)

	var conflicts []string
	if snap.State.Desktop.Applied && !s.listenersOpen {
		conflicts = append(conflicts, "desktop proxy is applied while no listener is running")
	}
	if snap.State.SelectedExit != "" && !poolHas(p, snap.State.SelectedExit) {
		conflicts = append(conflicts, "selected exit does not exist")
	}
	if snap.State.Mode == contract.ModeStopped {
		conflicts = append(conflicts, "state is stopped; a new process is needed to listen again")
	}
	if len(conflicts) > 0 {
		add("conflicting_state", "warn", strings.Join(conflicts, "; "), "routelatch desktop proxy restore (if applied) or review 'status'")
	} else {
		add("conflicting_state", "ok", "no conflicting persisted marker found", "")
	}
	return DoctorData{Checks: checks}, nil
}

func hasInsecure(records []contract.Record) bool {
	for _, rec := range records {
		if rec.InsecureTLS || rec.StatusReason == contract.ReasonInsecureTLSRemoved {
			return true
		}
	}
	return false
}

// ---------- env ----------

// EnvData is the launcher environment. It advertises only the two loopback
// listeners plus the local/LAN NO_PROXY list and the safe bypass entries.
type EnvData struct {
	HTTPProxy  string `json:"HTTP_PROXY"`
	HTTPSProxy string `json:"HTTPS_PROXY"`
	ALLProxy   string `json:"ALL_PROXY"`
	NoProxy    string `json:"NO_PROXY"`
	// SOCKS is the additive D66 view: true when ALL_PROXY uses the SOCKS5
	// listener. The four proxy values above already reflect it.
	SOCKS  bool   `json:"socks"`
	Notice string `json:"notice"`
}

func (s *Service) env() (EnvData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if !s.listenersOpen {
		return EnvData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "control.env", Message: "service has no traffic listener; direct fallback is not offered"}
	}
	snap := s.Snapshot()
	targets := platform.Targets{
		HTTPListen: snap.Config.HTTPListen, SOCKSListen: snap.Config.SOCKSListen,
		NoProxy:       platform.NoProxyFor(snap.State.Bypass),
		SOCKSAllProxy: snap.State.ProxyEnv.SOCKS,
	}
	if err := targets.Validate(); err != nil {
		return EnvData{}, err
	}
	env, err := platform.BuildProxyEnvironment(nil, targets)
	if err != nil {
		return EnvData{}, err
	}
	values := make(map[string]string, len(env))
	for _, entry := range env {
		if i := strings.IndexByte(entry, '='); i > 0 {
			values[entry[:i]] = entry[i+1:]
		}
	}
	return EnvData{
		HTTPProxy: values["HTTP_PROXY"], HTTPSProxy: values["HTTPS_PROXY"],
		ALLProxy: values["ALL_PROXY"], NoProxy: values["NO_PROXY"],
		SOCKS: snap.State.ProxyEnv.SOCKS, Notice: platform.LaunchNotice,
	}, nil
}

// ---------- config ----------

// ConfigData is `config get` / `config set`.
type ConfigData struct {
	Path   string          `json:"path"`
	Values contract.Config `json:"values"`
	Notice string          `json:"notice,omitempty"`
	// Closed is the close evidence a live `config set udp_mode` produces, in
	// the same shape as the mode/rule operations; other keys close nothing and
	// omit it.
	Closed *CloseData `json:"closed,omitempty"`
}

func (s *Service) configGet() (ConfigData, error) {
	snap := s.Snapshot()
	return ConfigData{Path: SanitizeTerminal(s.paths.Config), Values: snap.Config}, nil
}

// ConfigPathData is `config path`.
type ConfigPathData struct {
	Config string `json:"config"`
	State  string `json:"state"`
	Socket string `json:"socket"`
	Log    string `json:"log"`
}

func (s *Service) configPath() ConfigPathData {
	logPath := ""
	if s.paths.LogDir != "" {
		logPath = filepath.Join(s.paths.LogDir, "routelatch.log")
	}
	return ConfigPathData{
		Config: SanitizeTerminal(s.paths.Config),
		State:  SanitizeTerminal(s.paths.State),
		Socket: SanitizeTerminal(s.paths.Socket),
		Log:    SanitizeTerminal(logPath),
	}
}

// TLSFragmentWarning is the user-facing notice shown whenever TLS ClientHello
// fragmentation is enabled. The fragmentation can be rejected by the endpoint
// itself, so enabling it can make every pool connection time out.
const TLSFragmentWarning = "Warning: some TLS endpoints reject a fragmented ClientHello (for example Cloudflare-fronted exits); all exit connections may time out and the pool may show no healthy exit. Turn it off and restart the engine if exits stop connecting"

func (s *Service) configSet(ctx context.Context, key, value string) (ConfigData, error) {
	if key == "" {
		return ConfigData{}, usage("config set needs a key and a value")
	}
	if key == "udp_mode" {
		return s.setUDPMode(ctx, value)
	}
	if key == "dns.resolver" {
		return s.setDNSResolver(ctx, value)
	}
	if key == "dns.resolver_server_name" {
		return s.setDNSResolverServerName(ctx, value)
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap, err := s.store.MutateConfig(ctx, func(cfg *contract.Config) error {
		return applyConfigValue(cfg, key, value)
	})
	if err != nil {
		return ConfigData{}, err
	}
	s.snap.Store(&snap)
	s.versions.clear()
	s.logger.SetLevel(snap.Config.LogLevel)
	notice := ""
	switch key {
	case "log_level", "probes.targets", "probes.timeout_ms", "probes.cooldown_base", "probes.cooldown_max":
		notice = key + " is stored but the running engine/prober keeps its startup value until a restart"
	case "udp_failover":
		notice = "udp_failover applies to new UDP flow admission; open flows are unchanged"
	case "privacy.tls_fragment":
		notice = "privacy.tls_fragment applies at the next engine start; the running engine keeps its current stream shaping"
		if snap.Config.TLSFragment {
			notice += ". " + TLSFragmentWarning
		}
	case "updates.check", "updates.auto_install":
		notice = key + " applies to the next automatic update check"
	}
	if s.diag != nil {
		if snap.Config.Diagnostics.Enabled {
			s.diag.Enable()
		} else {
			_, _ = s.diag.Disable(ctx)
		}
	}
	// A listener change may alter the managed proxy environment values. The
	// bound addresses are used while listeners are open, so this is a safe
	// no-op until a restart actually binds the new pair (D49).
	if key == "http_listen" || key == "socks_listen" {
		if envNotice, rerr := s.reconcileProxyEnvLocked(ctx, true, "listener-config"); rerr != nil {
			s.logger.Logf(levelWarning, "env.listener_config", "%s", envNotice)
		}
	}
	return ConfigData{Path: SanitizeTerminal(s.paths.Config), Values: snap.Config, Notice: notice}, nil
}

func applyConfigValue(cfg *contract.Config, key, value string) error {
	switch key {
	case "http_listen", "socks_listen":
		if !isLoopbackListen(value) {
			// D14 / §4.2: a listener that is not literal loopback is outside
			// v1, not a malformed command line.
			return &contract.Failure{
				Kind: contract.Unsupported, Path: contract.PathLocal, Op: "config.set",
				Message: "listener must be a literal loopback host:port (127.0.0.1 or ::1); other listeners are unsupported",
			}
		}
		if key == "http_listen" {
			cfg.HTTPListen = value
		} else {
			cfg.SOCKSListen = value
		}
	case "log_level":
		switch value {
		case "debug", "info", "warning", "error", "none":
			cfg.LogLevel = value
		default:
			return usage("log_level must be debug, info, warning, error or none")
		}
	case "diagnostics.enabled":
		b, err := strconv.ParseBool(value)
		if err != nil {
			return usage("diagnostics.enabled must be true or false")
		}
		cfg.Diagnostics.Enabled = b
	case "diagnostics.queue_limit":
		n, err := positiveInt(value)
		if err != nil {
			return usage("diagnostics.queue_limit must be a positive integer")
		}
		cfg.Diagnostics.QueueLimit = n
	case "diagnostics.max_concurrent":
		n, err := positiveInt(value)
		if err != nil {
			return usage("diagnostics.max_concurrent must be a positive integer")
		}
		cfg.Diagnostics.MaxConcurrent = n
	case "diagnostics.retention_days":
		n, err := positiveInt(value)
		if err != nil {
			return usage("diagnostics.retention_days must be a positive integer")
		}
		cfg.Diagnostics.RetentionDays = n
	case "probes.timeout_ms":
		n, err := positiveInt(value)
		if err != nil {
			return usage("probes.timeout_ms must be a positive integer")
		}
		cfg.Probes.TimeoutMS = n
	case "probes.cooldown_base":
		n, err := positiveInt(value)
		if err != nil {
			return usage("probes.cooldown_base must be a positive integer (seconds)")
		}
		cfg.Probes.CooldownBase = n
	case "probes.cooldown_max":
		n, err := positiveInt(value)
		if err != nil {
			return usage("probes.cooldown_max must be a positive integer (seconds)")
		}
		cfg.Probes.CooldownMax = n
	case "probes.targets":
		targets := []string{}
		if strings.TrimSpace(value) != "" {
			for _, raw := range strings.Split(value, ",") {
				raw = strings.TrimSpace(raw)
				if raw == "" {
					continue
				}
				if _, ok := probes.ParseTarget(raw); !ok {
					return usage("probes.targets must be comma-separated host:port, tcp://host:port or tls://host:port values; empty clears the list")
				}
				targets = append(targets, raw)
			}
		}
		cfg.Probes.Targets = targets
	case "udp_mode":
		mode, ok := contract.ParseUDPMode(value)
		if !ok {
			return usage("udp_mode must be off, on-block or on-fallback")
		}
		cfg.UDPMode = mode
	case "udp_failover":
		enabled, ok := parseUDPFailover(value)
		if !ok {
			return usage("udp_failover must be on or off")
		}
		cfg.UDPFailover = enabled
	case "updates.check":
		enabled, ok := parseUDPFailover(value)
		if !ok {
			return usage("updates.check must be on or off")
		}
		cfg.Updates.Check = &enabled
	case "updates.auto_install":
		enabled, ok := parseUDPFailover(value)
		if !ok {
			return usage("updates.auto_install must be on or off")
		}
		cfg.Updates.AutoInstall = enabled
	case "privacy.tls_fragment":
		enabled, ok := parseUDPFailover(value)
		if !ok {
			return usage("privacy.tls_fragment must be on or off")
		}
		cfg.TLSFragment = enabled
	case "dns_via_pool":
		// The switch changes only through the explicit dns on/off operations so
		// a generic config write can never bypass validation and TUN apply.
		return usage("dns_via_pool changes only through 'dns on' or 'dns off'")
	case "dns.resolver":
		return usage("dns.resolver must be changed with its validated apply path")
	case "dns.resolver_server_name":
		return usage("dns.resolver_server_name must be changed with its validated apply path")
	default:
		return usage("unknown config key; use http_listen, socks_listen, log_level, udp_mode, udp_failover, dns.resolver, dns.resolver_server_name, privacy.tls_fragment, updates.check, updates.auto_install, diagnostics.* or probes.*")
	}
	cfg.SchemaVersion = contract.SchemaVersionCurrent
	return nil
}

func positiveInt(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("not a positive integer")
	}
	return n, nil
}

func usage(message string) error {
	return &OpError{Kind: contract.InvalidDestination, Message: message, Exit: contract.ExitUsage}
}

func poolHas(p *pool.Pool, exit contract.ExitID) bool {
	_, ok := p.Record(exit)
	return ok
}
