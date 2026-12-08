package control

import (
	"context"
	"sort"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

const (
	// guardianRetryInterval is the recovery cadence after a failed attempt. It
	// matches the base pool cooldown, so a record that a successful transport
	// probe could clear is retried before its own cooldown would expire.
	guardianRetryInterval = 60 * time.Second
	// guardianRecoveryBudget bounds one whole recovery attempt, including all
	// probe chunks. The probe loop is shared with rotation, so a wedged pool
	// must not hold it for a rotation interval.
	guardianRecoveryBudget = 30 * time.Second
	// guardianProbeTimeoutCap keeps one recovery probe short. The configured
	// probe timeout can be larger; recovery values a quick answer over a full
	// egress budget.
	guardianProbeTimeoutCap = 5 * time.Second
	// guardianProbeChunk is the number of probes started before the guardian
	// re-reads usable count. It matches the health probe concurrency, so the
	// attempt uses the shared semaphore but can still stop before starting
	// another chunk once a record is usable again.
	guardianProbeChunk = 2
	// healthUrgentBudget bounds one fast-replenish batch. It is deliberately
	// shorter than the periodic sweep so the 30s loop stays responsive; work
	// that does not fit is offered again next tick.
	healthUrgentBudget = 20 * time.Second
	// healthUrgentProbeTimeoutCap keeps one replenish probe short; the
	// configured probe timeout may be larger.
	healthUrgentProbeTimeoutCap = 5 * time.Second
)

// healthUrgentTimeout is the per-probe timeout for the fast-replenish path.
func (s *Service) healthUrgentTimeout() time.Duration {
	timeout := time.Duration(s.Snapshot().Config.Probes.TimeoutMS) * time.Millisecond
	if timeout <= 0 || timeout > healthUrgentProbeTimeoutCap {
		timeout = healthUrgentProbeTimeoutCap
	}
	return timeout
}

// guardianAlert is the memory-only pool-availability state. It is never
// persisted, never changes policy and never closes a connection
// (docs/contracts.md §2.4, §6.4). A zero Since means no alert.
//
// D48 was zero-usable only. D70 keeps one episode while either condition is
// true: usable == 0 (strong alert) or healthy == 0 (light alert). reason is
// derived from the counts on every read; zeroUsable remembers that the episode
// ever passed through the zero-usable condition, so only that recovery keeps
// the original D48 rerank behavior.
type guardianAlert struct {
	since       time.Time
	zeroUsable  bool
	retrying    bool
	lastAttempt time.Time
	nextRetry   time.Time
	// offset advances the sweep start between attempts. Without it a pool
	// larger than one attempt's budget would re-probe the same cooling records
	// every 60s and never reach the rest of the probeable list.
	offset int
}

func (a guardianAlert) active() bool { return !a.since.IsZero() }

// guardianReason reports the fixed reason for the current counts. A zero
// usable pool keeps the stronger D48 reason even when healthy is also zero.
func guardianReason(usable, healthy int) contract.PoolAlertReason {
	if usable == 0 {
		return contract.PoolAlertNoUsable
	}
	if healthy == 0 {
		return contract.PoolAlertNoHealthy
	}
	return ""
}

// guardianMode reports the only modes where the pool can carry traffic. The
// guardian must not probe, re-select or alert in all-direct or stopped
// (docs/contracts.md §6.3).
func guardianMode(mode contract.Mode) bool {
	return mode == contract.ModeTargeted || mode == contract.ModeProxyAll
}

func (s *Service) guardianState() guardianAlert {
	s.guardianMu.Lock()
	defer s.guardianMu.Unlock()
	return s.guardian
}

func (s *Service) setGuardianAlert(a guardianAlert) {
	s.guardianMu.Lock()
	defer s.guardianMu.Unlock()
	s.guardian = a
}

func (s *Service) clearGuardianAlert() {
	s.setGuardianAlert(guardianAlert{})
}

// guardianStatus is the read-only view for status. It reports an alert only in
// targeted/all-proxy while no exit is usable or none is healthy; a stale
// in-memory alert after a mode change is never presented (docs/contracts.md
// §2.4, D70).
func (s *Service) guardianStatus(mode contract.Mode, usable, healthy int) (active bool, reason contract.PoolAlertReason, since, nextRetry time.Time, retrying bool) {
	if !guardianMode(mode) || guardianReason(usable, healthy) == "" {
		return false, "", time.Time{}, time.Time{}, false
	}
	a := s.guardianState()
	if !a.active() {
		return false, "", time.Time{}, time.Time{}, false
	}
	return true, guardianReason(usable, healthy), a.since, a.nextRetry, a.retrying
}

// guardianStepResult is returned for the probe loop's log line and for tests;
// production ignores everything but Attempted/Alert.
type guardianStepResult struct {
	Mode      contract.Mode
	Usable    int
	Healthy   int
	Reason    contract.PoolAlertReason
	Alert     bool
	Retrying  bool
	Attempted bool
	Probed    int
	Reranked  bool
}

// guardianStep is the pool-availability guardian. It runs once per probe tick
// in the existing loop goroutine: no new goroutine is created and every probe
// still goes through the prober's health semaphore.
//
//   - usable == 0 or healthy == 0: keep one in-memory episode and at most once
//     per 60s run a bounded recovery batch over every probeable pool record,
//     cooling first. A zero-usable attempt stops between chunks once a record is
//     usable (the original D48 gate); a no-healthy attempt continues until a
//     record is healthy. A pool with nothing probeable keeps the alert without
//     probing. D70 adds the healthy==0 trigger without a new probe budget.
//   - healthy > 0: clear the alert and refresh the automatic selection only on
//     a recovery transition from zero usable, when there is no automatic exit
//     yet (bootstrap), or when the automatic exit is no longer usable. A
//     no-healthy recovery never changes the selection. Neither step changes
//     mode, rules, policy version, listeners, engine lifecycle or live
//     connections.
func (s *Service) guardianStep(ctx context.Context) guardianStepResult {
	return s.guardianStepAt(ctx, false)
}

// guardianStepStartup keeps the original D48 immediate attempt for a
// zero-usable pool but only arms the D70 no-healthy alert. The first regular
// tick starts that sweep, so a normal restart does not rewrite committed health
// state before it has served a status request.
func (s *Service) guardianStepStartup(ctx context.Context) guardianStepResult {
	return s.guardianStepAt(ctx, true)
}

func (s *Service) guardianStepAt(ctx context.Context, startup bool) guardianStepResult {
	snap := s.Snapshot()
	res := guardianStepResult{Mode: snap.State.Mode}
	if ctx.Err() != nil {
		return res
	}
	if !guardianMode(res.Mode) {
		s.clearGuardianAlert()
		return res
	}
	now := s.now().UTC()
	p := pool.Build(snap.State, now)
	counts := p.Counts()
	res.Usable, res.Healthy = counts.Usable, counts.Healthy
	res.Reason = guardianReason(res.Usable, res.Healthy)
	a := s.guardianState()
	if res.Reason == "" {
		recoveredZeroUsable := a.active() && a.zeroUsable
		s.clearGuardianAlert()
		if s.guardianSelectionNeedsRefresh(recoveredZeroUsable, snap, p) {
			res.Reranked = s.guardianRerank(now)
		}
		return res
	}

	if !a.active() {
		a = guardianAlert{since: now}
	}
	if res.Usable == 0 {
		a.zeroUsable = true
	}
	if a.active() && a.zeroUsable && res.Usable > 0 {
		// D48's selection refresh can become due between ticks: a manual pool
		// test/diagnose may restore usability while healthy stays zero, so no
		// recovery transition will be observed inside an attempt. Run the one
		// documented refresh now without ending or changing the alert episode.
		if s.guardianRerank(now) {
			res.Reranked = true
			a.zeroUsable = false
		}
	}
	batch := s.guardianRecoveryBatch(p, snap)
	if len(batch) == 0 || s.prober == nil {
		// An empty pool or one with only invalid/unsupported records has
		// nothing honest to probe, but the user still needs the alert.
		a.retrying = false
		a.nextRetry = time.Time{}
		a.offset = 0
		s.setGuardianAlert(a)
		res.Alert = true
		return res
	}
	if res.Usable > 0 && !s.guardianHasEgressTarget() {
		// Without a configured target a transport probe can only clear a
		// cooldown; it can never produce the egress proof that ends a
		// no-healthy episode. Keep the honest alert, promise no retry, and let
		// normal rotation keep its 10-minute cadence instead of replacing it
		// with a 60-second whole-pool sweep.
		a.retrying = false
		a.nextRetry = time.Time{}
		a.offset = 0
		s.setGuardianAlert(a)
		res.Alert = true
		return res
	}
	if startup && res.Usable > 0 {
		// Keep startup read-only for a no-healthy pool: the alert is visible
		// immediately and the first bounded attempt is due at the next regular
		// tick, within the documented 60s cadence. A zero-usable pool still
		// attempts at t0.
		a.retrying = true
		a.nextRetry = now
		s.setGuardianAlert(a)
		res.Alert = true
		res.Retrying = true
		return res
	}
	if !a.lastAttempt.IsZero() && now.Before(a.nextRetry) {
		a.retrying = true
		s.setGuardianAlert(a)
		res.Alert = true
		res.Retrying = true
		return res
	}

	// Publish the next scheduled attempt before probing: the cadence is one
	// attempt per 60 seconds measured from its start, and a successful attempt
	// clears the whole state below. Keeping the retry time visible during the
	// attempt makes status honest instead of briefly reporting "no retry".
	a.retrying = true
	a.lastAttempt = now
	a.nextRetry = now.Add(guardianRetryInterval)
	s.setGuardianAlert(a)
	startedZeroUsable := res.Usable == 0
	res.Attempted = true
	total := len(batch)
	batch = guardianRotate(batch, a.offset)
	// D48 stops at the first usable record. A healthy-only episode must keep
	// probing until the stronger proof exists (or the bounded budget ends).
	res.Probed = s.guardianRecover(ctx, snap, batch, res.Usable > 0)
	if total > 0 {
		a.offset = (a.offset + res.Probed) % total
	}

	after := s.Snapshot()
	if !guardianMode(after.State.Mode) {
		// A mode change during the attempt wins: no more probing, selection or
		// alert state is allowed.
		s.clearGuardianAlert()
		return res
	}
	afterNow := s.now().UTC()
	afterPool := pool.Build(after.State, afterNow)
	afterCounts := afterPool.Counts()
	res.Usable, res.Healthy = afterCounts.Usable, afterCounts.Healthy
	res.Reason = guardianReason(res.Usable, res.Healthy)
	// The original D48 recovery rerank still happens when this attempt took the
	// pool from zero usable to selectable. A light healthy-only episode does not
	// rerank, and a later tick with usable already stable must not rerank again.
	if startedZeroUsable && res.Usable > 0 {
		res.Reranked = s.guardianRerank(afterNow)
		if res.Reranked {
			a.zeroUsable = false
		}
	}
	if res.Reason == "" {
		s.clearGuardianAlert()
		if !res.Reranked && a.zeroUsable {
			res.Reranked = s.guardianRerank(afterNow)
		}
		s.guardianLog(levelInfo, "guardian.recovered", "usable=%d healthy=%d probed=%d", res.Usable, res.Healthy, res.Probed)
		return res
	}

	if res.Usable == 0 {
		a.zeroUsable = true
	}
	a.lastAttempt = afterNow
	if res.Usable > 0 && !s.guardianHasEgressTarget() {
		// A targetless transport success restored usability but still cannot
		// create the egress proof this episode waits for. Mirror the
		// pre-attempt boundary: keep the honest alert, promise no 60-second
		// sweep, and let normal rotation keep its cadence.
		a.retrying = false
		a.nextRetry = time.Time{}
		a.offset = 0
	} else if len(s.guardianRecoveryBatch(afterPool, after)) > 0 && s.prober != nil {
		a.retrying = true
		if !a.nextRetry.After(afterNow) {
			// The attempt overran its own cadence; allow the next tick to retry.
			a.nextRetry = afterNow
		}
	} else {
		a.retrying = false
		a.nextRetry = time.Time{}
	}
	s.setGuardianAlert(a)
	res.Alert = true
	res.Retrying = a.retrying
	if res.Usable == 0 {
		s.guardianLog(levelWarning, "guardian.empty", "usable=0 healthy=0 probed=%d retrying=%t", res.Probed, a.retrying)
	} else {
		s.guardianLog(levelWarning, "guardian.no_healthy", "usable=%d healthy=0 probed=%d retrying=%t", res.Usable, res.Probed, a.retrying)
	}
	return res
}

// guardianRecover runs the recovery batch in small chunks. A zero-usable
// episode stops as soon as a chunk makes any record usable; a healthy-only
// episode keeps going until a chunk makes a record healthy. The per-probe
// timeout and the whole-attempt budget are both bounded so the shared loop
// stays responsive.
func (s *Service) guardianRecover(ctx context.Context, snap contract.Snapshot, batch []contract.ProbeRequest, stopAtHealthy bool) int {
	timeout := time.Duration(snap.Config.Probes.TimeoutMS) * time.Millisecond
	if timeout <= 0 || timeout > guardianProbeTimeoutCap {
		timeout = guardianProbeTimeoutCap
	}
	budgetCtx, cancel := context.WithTimeout(ctx, guardianRecoveryBudget)
	defer cancel()
	probed := 0
	for len(batch) > 0 && budgetCtx.Err() == nil {
		if !guardianMode(s.Snapshot().State.Mode) {
			break
		}
		n := guardianProbeChunk
		if n > len(batch) {
			n = len(batch)
		}
		result := s.prober.RunBatchBounded(budgetCtx, batch[:n], guardianRecoveryBudget, timeout)
		batch = batch[n:]
		probed += result.Started
		s.applyMeasurements(ctx, result.Measurements)
		if result.Started == 0 {
			// The budget closed the cycle or admission rejected every request;
			// another chunk cannot make progress.
			break
		}
		if stopAtHealthy {
			if s.guardianHealthy() > 0 {
				break
			}
		} else if s.guardianUsable() > 0 {
			break
		}
	}
	return probed
}

func (s *Service) guardianUsable() int {
	snap := s.Snapshot()
	return pool.Build(snap.State, s.now().UTC()).Counts().Usable
}

func (s *Service) guardianHealthy() int {
	snap := s.Snapshot()
	return pool.Build(snap.State, s.now().UTC()).Counts().Healthy
}

// guardianRerank refreshes the existing automatic selection. It honours the
// D16 hysteresis and a manual pin, and never touches routing, mode, the engine
// or the policy version. The management command uses the same call path.
//
// The reranker is installed before the probe loop starts and never replaced
// while it runs, so reading the field directly is safe; taking opMu here would
// let a restore that holds opMu and waits for this loop deadlock it.
func (s *Service) guardianRerank(now time.Time) bool {
	reranker := s.reranker
	if reranker == nil {
		return false
	}
	if _, err := reranker.Rerank(now); err != nil {
		return false
	}
	return true
}

// guardianSelectionNeedsRefresh is the narrow gate for touching the automatic
// selection while the pool is usable. Reranking on every 30s tick would re-run
// the D16 hysteresis and replace the active exit without new evidence
// (docs/contracts.md §2.4, §6.4). The manual pin is never a refresh target:
// Rerank reports it unchanged, and active_exit already follows the pin.
// recoveredZeroUsable is true only for a D48 zero-usable recovery; a D70
// healthy-only episode never selects on its own.
func (s *Service) guardianSelectionNeedsRefresh(recoveredZeroUsable bool, snap contract.Snapshot, p *pool.Pool) bool {
	recovered := recoveredZeroUsable
	if recovered {
		return true
	}
	if snap.State.SelectedExit != "" {
		return false
	}
	reranker := s.reranker
	if reranker == nil {
		return false
	}
	current := reranker.Current()
	return current == "" || !p.Usable(current)
}

// guardianHasEgressTarget reports whether the running prober has at least one
// configured egress target. Only such a probe can create the healthy proof a
// no-healthy episode is waiting for.
func (s *Service) guardianHasEgressTarget() bool {
	if s.prober == nil {
		return false
	}
	for _, raw := range s.prober.Targets() {
		if _, ok := probes.ParseTarget(raw); ok {
			return true
		}
	}
	return false
}

func (s *Service) guardianLog(level logLevel, event, format string, args ...any) {
	if s.logger != nil {
		s.logger.Logf(level, event, format, args...)
	}
}

// guardianRotate starts an attempt at offset so repeated 60s attempts walk the
// whole probeable list instead of re-probing the same head.
func guardianRotate(batch []contract.ProbeRequest, offset int) []contract.ProbeRequest {
	if len(batch) < 2 || offset <= 0 {
		return batch
	}
	offset %= len(batch)
	out := make([]contract.ProbeRequest, 0, len(batch))
	out = append(out, batch[offset:]...)
	out = append(out, batch[:offset]...)
	return out
}

// guardianRecoveryBatch builds one honest probe list for the whole probeable
// pool. Cooling records come first because a successful egress probe clears
// their cooldown and can restore healthy directly. With a configured target
// every probeable record gets one egress probe (targets rotate); without one
// the previous transport sweep still finds a reachable endpoint. The target
// list is the prober's startup set, not the live config: the running engine
// rejects an automatic egress probe for a target it was not built with, so a
// live config change must not make this last-resort recovery silently no-op. A
// sidecar protocol (hysteria2) is never TCP-probed: with no target it is left
// unprobed instead of being falsely cooled (docs/contracts.md §6.1, §6.2).
func (s *Service) guardianRecoveryBatch(p *pool.Pool, snap contract.Snapshot) []contract.ProbeRequest {
	var targets []contract.Destination
	if s.prober != nil {
		for _, raw := range s.prober.Targets() {
			if dst, ok := probes.ParseTarget(raw); ok {
				targets = append(targets, dst)
			}
		}
	}
	records := append([]contract.Record(nil), p.Records()...)
	sort.SliceStable(records, func(i, j int) bool {
		iCooling := records[i].Status == contract.RecordCooling
		jCooling := records[j].Status == contract.RecordCooling
		return iCooling && !jCooling
	})
	batch := make([]contract.ProbeRequest, 0, len(records))
	for i, rec := range records {
		if !probes.Probeable(rec) {
			continue
		}
		if len(targets) > 0 {
			batch = append(batch, contract.ProbeRequest{
				Kind: contract.ProbeEgress, Exit: contract.ExitID(rec.ID),
				Destination: targets[i%len(targets)], Trigger: contract.TriggerRotate,
				PolicyVersion: snap.State.PolicyVersion,
			})
			continue
		}
		if probes.TransportProbeable(rec) {
			batch = append(batch, contract.ProbeRequest{
				Kind: contract.ProbeTransport, Exit: contract.ExitID(rec.ID),
				Trigger: contract.TriggerRotate,
			})
		}
	}
	return batch
}
