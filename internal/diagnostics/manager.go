// Package diagnostics turns an eligible direct-path failure, or a D85/D86
// direct HTTP observation (403/451 or a TLS-stage transport close), into
// bounded independent probe evidence and a proposal. It never replays the
// user's request, never sends user data and never creates a rule or changes
// routing (D09, D86, docs/contracts.md §3.5, §6). The only application request
// it sends is the D85/D86 fixed minimal GET / probe, which follows at most
// three eligible HTTPS:443 redirects (D93) without replaying the user request.
//
// Health probes and pool ranking are owned by the Prober/pool packages and are
// deliberately not reached from here.
package diagnostics

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"time"

	"routelatch/internal/contract"
)

// ProposalStore is the registry contract used by the control layer. The
// concrete registry lives in internal/proposals; diagnostics depends on this
// narrow interface so it cannot write state or create rules.
type ProposalStore interface {
	Upsert(dst contract.Destination, ev contract.Evidence, note string) (contract.Proposal, bool, error)
	Pending() []contract.Proposal
	Get(id contract.ProposalID) (contract.Proposal, bool)
	Accept(id contract.ProposalID) (contract.Destination, error)
	Reject(id contract.ProposalID, note string) error
	Recheck(id contract.ProposalID, ev contract.Evidence, note string) (contract.Proposal, bool, error)
}

// Options wires the manager to the service. Prober is the only component that
// performs network activity; Store is optional for callers that only need the
// diagnostic result.
type Options struct {
	Prober        contract.Prober
	Router        contract.Router
	Store         ProposalStore
	Config        func() contract.DiagnosticsConfig
	ProbeConfig   func() contract.ProbeConfig
	Mode          func() contract.Mode
	PolicyVersion func() contract.PolicyVersion
	// IsPoolEndpoint marks a destination that is exactly one of the imported
	// exits' server addresses. Such a destination is never eligible for a route
	// proposal: the pool's own dial is direct/bypass, so a rule can only send
	// user traffic to an exit through the pool, never repair the exit.
	IsPoolEndpoint func(contract.Destination) bool
	// IsPermanentlyRejected marks a route destination the user rejected forever
	// (D92). Automatic diagnostics never probes or proposes it, and manual
	// diagnose reports its attempts with reason permanently_rejected without
	// recording evidence.
	IsPermanentlyRejected func(contract.Destination) bool
	Clock                 func() time.Time
	// RetryWait pauses between bounded automatic diagnostic retry rounds. Nil
	// uses a context-aware timer; tests may replace it to avoid wall-clock
	// sleeps (D81).
	RetryWait func(context.Context, time.Duration) bool
}

// Errors exposed to the control layer. They are command outcomes, not routing
// failures, so they do not invent a contract ErrorKind.
var (
	ErrClosed   = errors.New("diagnostics manager is closed")
	ErrCooldown = errors.New("destination probe cooldown has not elapsed")
	ErrInFlight = errors.New("a probe for this destination is already in flight")
	ErrNoProber = errors.New("diagnostics manager has no prober")

	ErrProposalNotFound = errors.New("proposal not found")
	ErrProposalDecided  = errors.New("proposal was already decided")
	ErrProposalExpired  = errors.New("proposal expired")
)

// Stats is the `diagnostics` block of status.
type Stats struct {
	Queued   int  `json:"queued"`
	InFlight int  `json:"inflight"`
	Disabled bool `json:"disabled"`
}

// SubmitResult reports whether a failure became a queued candidate.
type SubmitResult struct {
	Accepted      bool
	Duplicate     bool
	DroppedOldest bool
	Reason        string
}

// Attempt is one bounded probe outcome for `diagnose`/`proposals recheck`.
type Attempt struct {
	Kind       contract.ProbeKind    `json:"kind"`
	Outcome    contract.ProbeOutcome `json:"outcome"`
	Failure    contract.ErrorKind    `json:"failure,omitempty"`
	HTTPStatus int                   `json:"http_status,omitempty"`
	Duration   time.Duration         `json:"duration_ns"`
}

// DiagnoseResult is the manual command's bounded answer.
type DiagnoseResult struct {
	Destination contract.Destination `json:"destination"`
	Attempts    []Attempt            `json:"attempts"`
	Eligible    bool                 `json:"eligible"`
	// Reason is set when an otherwise eligible destination is refused before a
	// proposal is recorded. The current values are pool_endpoint and
	// pool_not_accessible.
	Reason     string              `json:"reason,omitempty"`
	ProposalID contract.ProposalID `json:"proposal_id,omitempty"`
	Scope      string              `json:"scope"`
}

// RecheckResult is the proposal recheck answer. A rejected proposal keeps its
// status even when fresh evidence is added.
type RecheckResult struct {
	Proposal      contract.Proposal
	Attempts      []Attempt
	Eligible      bool
	EvidenceAdded bool
	// Reason mirrors DiagnoseResult.Reason when the manual probe still ran but
	// the destination is not eligible for evidence. The current values are
	// pool_endpoint (a stale proposal whose destination became an imported
	// exit is probed for the user but no evidence is appended, D65) and
	// pool_not_accessible (direct 403/451 or TLS-stage tls_blocked without an
	// accessible pool confirmation, D85/D86).
	Reason string
}

const diagnoseScope = "one destination, direct probes (TCP, plus verified TLS and the bounded fixed HTTP GET / with up to three eligible HTTPS:443 redirects on hostname port 443), then one read-only pool HTTP confirmation following the same chain only for a direct HTTP 403/451 or a TLS-stage transport interruption; no user request replay and no request material"

type job struct {
	dst    contract.Destination
	key    string
	kind   contract.ErrorKind
	https  bool // D85/D86 direct HTTP observation job, not a transport failure
	auto   bool // automatic failure-triggered candidate, not a manual command
	ctx    context.Context
	cancel context.CancelFunc
}

// observedFailures is the bounded in-memory ledger for one destination's
// repeated user-observed timeouts (D81). It is never persisted, logged or
// exposed in status (D21).
type observedFailures struct {
	stamps      []time.Time // counted observations inside ObservedFailureWindow
	lastCounted time.Time   // coalesces a burst into one observation
	cleanAt     time.Time   // last independent probe whose plan was fully clean
	seenAt      time.Time   // last observation or probe note; bounds retention
}

const maxCooldownEntries = 256

// Manager owns the bounded candidate queue, diagnostic probe budget and
// cancel-on-disable behaviour. Health management is independent and never
// reaches this queue.
type Manager struct {
	opts Options

	mu            sync.Mutex
	cond          *sync.Cond
	wg            sync.WaitGroup
	queue         []*job
	inflight      map[string]*job
	active        map[*job]bool // probes that have started and not yet unwound
	manualWaiting map[string]int
	lastProbe     map[string]time.Time
	observations  map[string]*observedFailures
	closed        bool
	disabled      bool
	// cancelEpoch increments on every policy-change cancellation so a manual
	// command waiting for an in-flight automatic probe to release can stop
	// before it starts probing under the new policy.
	cancelEpoch uint64
}

// New starts the diagnostic worker. Call Close when the service stops.
func New(opts Options) *Manager {
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	m := &Manager{
		opts:          opts,
		inflight:      make(map[string]*job),
		active:        make(map[*job]bool),
		manualWaiting: make(map[string]int),
		lastProbe:     make(map[string]time.Time),
		observations:  make(map[string]*observedFailures),
	}
	m.cond = sync.NewCond(&m.mu)
	// §6.4 fixes the diagnostic budget at one concurrent probe: the manager
	// runs one worker and a configured MaxConcurrent cannot raise that cap.
	m.wg.Add(1)
	go m.worker()
	return m
}

func (m *Manager) now() time.Time { return m.opts.Clock().UTC() }

func (m *Manager) mode() contract.Mode {
	if m.opts.Mode == nil {
		return contract.ModeTargeted
	}
	return m.opts.Mode()
}

func (m *Manager) isPoolEndpoint(dst contract.Destination) bool {
	return m.opts.IsPoolEndpoint != nil && m.opts.IsPoolEndpoint(dst)
}

func (m *Manager) isPermanentlyRejected(dst contract.Destination) bool {
	return m.opts.IsPermanentlyRejected != nil && m.opts.IsPermanentlyRejected(dst)
}

func (m *Manager) config() contract.DiagnosticsConfig {
	cfg := contract.DiagnosticsConfig{Enabled: true, QueueLimit: 32, MaxConcurrent: 1, RetentionDays: 30}
	if m.opts.Config != nil {
		cfg = m.opts.Config()
	}
	if cfg.QueueLimit <= 0 {
		cfg.QueueLimit = 32
	}
	return cfg
}

func (m *Manager) enabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enabledLocked()
}

func (m *Manager) enabledLocked() bool {
	if m.disabled {
		return false
	}
	return m.config().Enabled
}

// Evaluate implements the eligibility matrix without side effects.
func (m *Manager) Evaluate(ctx context.Context, ev FailureEvent) (bool, string) {
	return m.evaluate(ctx, ev)
}

// Submit queues one eligible failure as a diagnostic candidate. It never
// blocks on the probe and never returns the user's failure text.
func (m *Manager) Submit(ctx context.Context, ev FailureEvent) (SubmitResult, error) {
	ok, reason := m.evaluate(ctx, ev)
	if !ok {
		return SubmitResult{Reason: reason}, nil
	}
	if err := ctx.Err(); err != nil {
		return SubmitResult{}, err
	}
	if m.opts.Prober == nil {
		return SubmitResult{Reason: ReasonNoProber}, nil
	}
	if !m.enabled() {
		return SubmitResult{Reason: ReasonDisabled}, nil
	}
	f := ev.Failure
	dst := f.Destination
	key := targetKey(dst)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return SubmitResult{}, ErrClosed
	}
	if !m.enabledLocked() {
		return SubmitResult{Reason: ReasonDisabled}, nil
	}
	if f.Kind == contract.Timeout {
		m.observeTimeoutLocked(dst, key, now)
	}
	m.pruneLastProbeLocked(now)
	if m.manualBlocksAutoLocked(dst, now) {
		return SubmitResult{Reason: ReasonCooldown}, nil
	}
	for _, q := range m.queue {
		if q.key == key {
			return SubmitResult{Accepted: true, Duplicate: true}, nil
		}
	}
	if _, busy := m.inflight[key]; busy {
		return SubmitResult{Accepted: true, Duplicate: true}, nil
	}
	if last, seen := m.lastProbe[key]; seen && now.Sub(last) < m.cooldown() {
		return SubmitResult{Reason: ReasonCooldown}, nil
	}

	dropped := false
	if limit := m.config().QueueLimit; len(m.queue) >= limit {
		old := m.queue[0]
		old.cancel()
		m.queue = m.queue[1:]
		dropped = true
	}
	probeCtx, cancel := context.WithCancel(context.Background())
	m.queue = append(m.queue, &job{
		dst: dst, key: key, kind: f.Kind, auto: true, ctx: probeCtx, cancel: cancel,
	})
	m.cond.Signal()
	return SubmitResult{Accepted: true, DroppedOldest: dropped}, nil
}

// SubmitFailure is the common path for a typed direct failure.
func (m *Manager) SubmitFailure(ctx context.Context, f *contract.Failure) (SubmitResult, error) {
	return m.Submit(ctx, FailureEvent{Failure: f})
}

// observeTimeoutLocked records one eligible user-observed direct timeout and
// promotes it to observation evidence once the threshold is reached and a
// clean independent probe is on record (D81). The caller holds m.mu and has
// already passed the eligibility matrix.
func (m *Manager) observeTimeoutLocked(dst contract.Destination, key string, now time.Time) {
	if m.closed || !m.enabledLocked() {
		return
	}
	obs := m.observationEntryLocked(key, now)
	if !obs.lastCounted.IsZero() && now.Sub(obs.lastCounted) < contract.ObservedFailureCoalesce {
		return
	}
	cutoff := now.Add(-contract.ObservedFailureWindow)
	kept := obs.stamps[:0]
	for _, at := range obs.stamps {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	obs.stamps = append(kept, now)
	if len(obs.stamps) > contract.ObservedFailureThreshold {
		obs.stamps = obs.stamps[len(obs.stamps)-contract.ObservedFailureThreshold:]
	}
	obs.lastCounted = now
	m.maybeRecordObservedLocked(dst, key, now)
}

func (m *Manager) observationEntryLocked(key string, now time.Time) *observedFailures {
	m.pruneObservationsLocked(now)
	obs := m.observations[key]
	if obs == nil {
		if len(m.observations) >= contract.ObservedFailureMaxEntries {
			m.evictOldestObservationLocked()
		}
		obs = &observedFailures{}
		m.observations[key] = obs
	}
	obs.seenAt = now
	return obs
}

// pruneLastProbeLocked drops destination cooldown entries whose window has
// elapsed. Without it the map would retain every visited HTTPS destination for
// the life of the process (D21 bounded memory), even though an expired entry
// no longer blocks anything. The caller holds m.mu.
func (m *Manager) pruneLastProbeLocked(now time.Time) {
	cooldown := m.cooldown()
	for key, last := range m.lastProbe {
		if now.Sub(last) >= cooldown {
			delete(m.lastProbe, key)
		}
	}
}

// noteLastProbeLocked records one active cooldown and enforces a hard ceiling
// even when many distinct destinations arrive inside a single cooldown window.
// The oldest entry is evicted deterministically; the caller holds m.mu.
func (m *Manager) noteLastProbeLocked(key string, now time.Time) {
	m.pruneLastProbeLocked(now)
	if _, exists := m.lastProbe[key]; !exists {
		for len(m.lastProbe) >= maxCooldownEntries {
			var oldestKey string
			var oldest time.Time
			for candidate, last := range m.lastProbe {
				if oldestKey == "" || last.Before(oldest) {
					oldestKey, oldest = candidate, last
				}
			}
			if oldestKey == "" {
				break
			}
			delete(m.lastProbe, oldestKey)
		}
	}
	m.lastProbe[key] = now
}

func (m *Manager) pruneObservationsLocked(now time.Time) {
	cutoff := now.Add(-contract.ObservedFailureWindow)
	for key, obs := range m.observations {
		if obs.seenAt.Before(cutoff) {
			delete(m.observations, key)
		}
	}
}

func (m *Manager) evictOldestObservationLocked() {
	var oldestKey string
	var oldest time.Time
	for key, obs := range m.observations {
		if oldestKey == "" || obs.seenAt.Before(oldest) {
			oldestKey, oldest = key, obs.seenAt
		}
	}
	if oldestKey != "" {
		delete(m.observations, oldestKey)
	}
}

func (m *Manager) hasPendingProbeLocked(key string) bool {
	if _, busy := m.inflight[key]; busy {
		return true
	}
	for _, q := range m.queue {
		if q.key == key {
			return true
		}
	}
	return false
}

// maybeRecordObservedLocked appends one observation evidence when repeated
// observed timeouts crossed the threshold, the last independent probe was
// clean, no probe for this destination is still pending and the destination
// stayed eligible. The caller holds m.mu.
func (m *Manager) maybeRecordObservedLocked(dst contract.Destination, key string, now time.Time) {
	obs := m.observations[key]
	if obs == nil {
		return
	}
	cutoff := now.Add(-contract.ObservedFailureWindow)
	kept := obs.stamps[:0]
	for _, at := range obs.stamps {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	obs.stamps = kept
	if len(obs.stamps) < contract.ObservedFailureThreshold {
		return
	}
	if obs.cleanAt.IsZero() || now.Sub(obs.cleanAt) > contract.ObservedFailureWindow {
		return
	}
	if m.hasPendingProbeLocked(key) {
		return
	}
	if m.opts.Store == nil || m.isPoolEndpoint(dst) || m.isPermanentlyRejected(dst) {
		return
	}
	ev := contract.Evidence{
		Kind:    contract.EvidenceObservedDirectTimeout,
		At:      now.UTC(),
		Address: address(dst),
		Outcome: contract.OutcomeTimeout,
	}
	_, _ = m.record(dst, ev)
	obs.stamps = nil
}

// jobEligible re-applies the eligibility matrix to a queued or retried
// automatic job without side effects; Router.Decide is pure and never dials.
func (m *Manager) jobEligible(dst contract.Destination, kind contract.ErrorKind) bool {
	ok, _ := m.evaluate(context.Background(), FailureEvent{Failure: &contract.Failure{
		Kind: kind, Path: contract.PathDirect, Destination: dst,
	}})
	return ok
}

// noteManualProbeResult keeps the observation ledger's "last independent
// probe was clean" state truthful when a manual diagnose or recheck runs.
// Reproduced or non-clean results invalidate it; a clean result records the
// state and can promote observations already at threshold (D81).
func (m *Manager) noteManualProbeResult(dst contract.Destination, ev *contract.Evidence, clean bool, err error) {
	if err != nil {
		return
	}
	key := targetKey(dst)
	eligible := false
	if ev == nil {
		ok, _ := m.evaluate(context.Background(), FailureEvent{Failure: &contract.Failure{
			Kind: contract.Timeout, Path: contract.PathDirect, Destination: dst,
		}})
		eligible = ok
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || !m.enabledLocked() {
		return
	}
	if ev != nil {
		delete(m.observations, key)
		return
	}
	if !eligible {
		delete(m.observations, key)
		return
	}
	if clean {
		obs := m.observationEntryLocked(key, now)
		obs.cleanAt = now
		m.maybeRecordObservedLocked(dst, key, now)
		return
	}
	if obs := m.observations[key]; obs != nil {
		obs.cleanAt = time.Time{}
		obs.seenAt = now
	}
}

// retryWait pauses between bounded automatic probe rounds. A cancelled context
// ends the wait early so Disable/Close cannot leave a retry sleeping.
func (m *Manager) retryWait(ctx context.Context, d time.Duration) bool {
	if m.opts.RetryWait != nil {
		return m.opts.RetryWait(ctx, d)
	}
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Stats reports the bounded queue and in-flight count for status.
func (m *Manager) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLastProbeLocked(m.now())
	auto := 0
	for _, j := range m.inflight {
		if j.auto {
			auto++
		}
	}
	return Stats{Queued: len(m.queue), InFlight: auto, Disabled: !m.enabledLocked()}
}

// Disable cancels queued and in-flight diagnostic probes, stops new automatic
// candidates and calls the Prober's CancelQueued. Pool health is untouched.
func (m *Manager) Disable(ctx context.Context) (queued int, inflight int) {
	m.mu.Lock()
	m.disabled = true
	m.pruneLastProbeLocked(m.now())
	queued = len(m.queue)
	for _, q := range m.queue {
		q.cancel()
	}
	m.queue = nil
	for key, j := range m.inflight {
		if !j.auto {
			continue
		}
		inflight++
		j.cancel()
		delete(m.inflight, key)
	}
	for j := range m.active {
		if j.auto {
			j.cancel()
		}
	}
	m.observations = make(map[string]*observedFailures)
	m.cond.Broadcast()
	m.mu.Unlock()
	if m.opts.Prober != nil {
		_, _ = m.opts.Prober.CancelQueued(ctx)
	}
	return queued, inflight
}

// Enable clears the manager's local disable latch. The configuration source
// still has to say Enabled=true for automatic diagnosis to resume.
func (m *Manager) Enable() {
	m.mu.Lock()
	m.disabled = false
	m.mu.Unlock()
}

// CancelOnPolicyChange cancels queued automatic candidates and all in-flight
// diagnostic jobs, including manual diagnose/recheck stages, after a mode,
// rule or bypass commit. Canceling the job context closes its current probe
// (including a pool HTTP preview connection); the worker still owns inflight
// cleanup and the final eligibility check.
func (m *Manager) CancelOnPolicyChange() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0
	}
	m.cancelEpoch++
	canceled := 0
	for _, q := range m.queue {
		q.cancel()
		canceled++
	}
	m.queue = nil
	for _, j := range m.inflight {
		j.cancel()
		canceled++
	}
	return canceled
}

// Close stops the worker and cancels all outstanding diagnostic work.
func (m *Manager) Close(ctx context.Context) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	for _, q := range m.queue {
		q.cancel()
	}
	m.queue = nil
	for _, j := range m.inflight {
		j.cancel()
	}
	m.observations = make(map[string]*observedFailures)
	m.cond.Broadcast()
	m.mu.Unlock()
	m.wg.Wait()
	if m.opts.Prober != nil {
		_, _ = m.opts.Prober.CancelQueued(ctx)
	}
}

// ListPending reports proposals that still await a decision.
func (m *Manager) ListPending() []contract.Proposal {
	if m.opts.Store == nil {
		return nil
	}
	return m.opts.Store.Pending()
}

// Accept returns exactly the destination of a pending proposal. Applying a
// rule is the caller's explicit, confirmed action; this package writes no rule
// and no state.
func (m *Manager) Accept(id contract.ProposalID) (contract.Destination, error) {
	if m.opts.Store == nil {
		return contract.Destination{}, ErrNoStore
	}
	return m.opts.Store.Accept(id)
}

// Reject records a user rejection.
func (m *Manager) Reject(id contract.ProposalID, note string) error {
	if m.opts.Store == nil {
		return ErrNoStore
	}
	return m.opts.Store.Reject(id, note)
}

// ErrNoStore means the caller asked for proposal operations without wiring a
// registry.
var ErrNoStore = errors.New("no proposal store configured")

// Diagnose runs one explicit, bounded diagnosis. It is independent of
// Diagnostics.Enabled and of pool health, but it never runs while stopped.
// For a hostname on port 443 it uses the D85 fixed minimal HTTP probe; the
// user's request is never replayed.
func (m *Manager) Diagnose(ctx context.Context, dst contract.Destination) (DiagnoseResult, error) {
	if m.mode() == contract.ModeStopped {
		return DiagnoseResult{}, &contract.Failure{
			Kind: contract.Stopped, Path: contract.PathLocal, Op: "diagnostics.diagnose",
			Message: "service is stopped",
		}
	}
	if m.mode() != contract.ModeTargeted {
		// Only targeted mode compares a direct attempt with the pool. In
		// all-proxy the destination is meant to use the pool, and all-direct is
		// an explicit no-proposal mode (docs/contracts.md §6.3).
		return DiagnoseResult{}, &contract.Failure{
			Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "diagnostics.diagnose",
			Message: "diagnostics and proposals run only in targeted mode",
		}
	}
	if !validTarget(dst) {
		return DiagnoseResult{}, &contract.Failure{
			Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "diagnostics.diagnose",
			Message: "diagnose needs a normalized host:port or ip:port",
		}
	}
	// The checks run before the probe so the result still names the refusal if
	// the probe itself cannot start. They are repeated after the probe in case
	// a pool source was imported or the destination was rejected meanwhile.
	poolEndpoint := m.isPoolEndpoint(dst)
	permanentlyRejected := m.isPermanentlyRejected(dst)
	results, ev, clean, version, err := m.runManual(ctx, dst)
	m.noteManualProbeResult(dst, ev, clean, err)
	res := DiagnoseResult{
		Destination: dst,
		Attempts:    attempts(results),
		Scope:       diagnoseScope,
	}
	if poolEndpoint || m.isPoolEndpoint(dst) {
		res.Reason = ReasonPoolEndpoint
	} else if permanentlyRejected || m.isPermanentlyRejected(dst) {
		res.Reason = ReasonPermanentlyRejected
	}
	if err != nil {
		return res, err
	}
	if res.Reason != "" {
		return res, nil
	}
	if ev == nil && manualHTTPNotAccessible(results) {
		res.Reason = ReasonPoolNotAccessible
		return res, nil
	}
	if ev != nil {
		// Revalidate the captured D85 policy version and eligibility
		// immediately before recording; a commit after the probe must not
		// append stale evidence.
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		if needsHTTPSRevalidation(ev.Kind) {
			ok := m.httpsEligible(ctx, dst)
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			if !ok || m.policyVersion() != version {
				return res, nil
			}
		}
		res.Eligible = true
		if id, err := m.record(dst, *ev); err == nil {
			res.ProposalID = id
		} else if m.isPermanentlyRejected(dst) {
			// A permanent rejection committed after the post-probe check makes
			// the registry refuse the evidence; report the refusal instead of
			// a generic failure.
			res.Eligible = false
			res.Reason = ReasonPermanentlyRejected
			return res, nil
		} else {
			return res, err
		}
	}
	return res, nil
}

// Recheck runs the same bounded direct probe for an existing proposal and
// appends fresh evidence. It never revives a rejected or expired proposal.
func (m *Manager) Recheck(ctx context.Context, id contract.ProposalID) (RecheckResult, error) {
	if m.mode() == contract.ModeStopped {
		return RecheckResult{}, &contract.Failure{
			Kind: contract.Stopped, Path: contract.PathLocal, Op: "diagnostics.recheck",
			Message: "service is stopped",
		}
	}
	if m.mode() != contract.ModeTargeted {
		return RecheckResult{}, &contract.Failure{
			Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "diagnostics.recheck",
			Message: "diagnostics and proposals run only in targeted mode",
		}
	}
	if m.opts.Store == nil {
		return RecheckResult{}, ErrNoStore
	}
	p, ok := m.opts.Store.Get(id)
	if !ok {
		return RecheckResult{}, ErrProposalNotFound
	}
	switch p.Status {
	case contract.ProposalAccepted:
		return RecheckResult{}, ErrProposalDecided
	case contract.ProposalExpired:
		return RecheckResult{}, ErrProposalExpired
	}
	// Pending and rejected proposals may both be rechecked; the registry keeps
	// a rejected one rejected.
	//
	// A stale proposal whose destination became a pool exit is still probed as
	// a manual recheck (D65), but the result must match diagnose: ineligible
	// with reason pool_endpoint and no evidence appended, so recheck can never
	// turn the hidden endpoint into an accepted rule.
	poolEndpoint := m.isPoolEndpoint(p.Destination)
	results, ev, clean, version, err := m.runManual(ctx, p.Destination)
	m.noteManualProbeResult(p.Destination, ev, clean, err)
	out := RecheckResult{Proposal: p, Attempts: attempts(results)}
	if poolEndpoint || m.isPoolEndpoint(p.Destination) {
		out.Reason = ReasonPoolEndpoint
	}
	if err != nil {
		return out, err
	}
	if out.Reason != "" {
		return out, nil
	}
	if ev == nil && manualHTTPNotAccessible(results) {
		out.Reason = ReasonPoolNotAccessible
		return out, nil
	}
	if ev != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if needsHTTPSRevalidation(ev.Kind) {
			ok := m.httpsEligible(ctx, p.Destination)
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if !ok || m.policyVersion() != version {
				return out, nil
			}
		}
		out.Eligible = true
		updated, added, err := m.opts.Store.Recheck(id, *ev, noteFor(p.Destination, *ev))
		if err != nil {
			return out, err
		}
		out.Proposal = updated
		out.EvidenceAdded = added
	}
	return out, nil
}

func (m *Manager) runManual(ctx context.Context, dst contract.Destination) ([]contract.ProbeResult, *contract.Evidence, bool, contract.PolicyVersion, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, false, 0, ErrClosed
	}
	key := targetKey(dst)
	manualKey := manualProbeKey(dst)
	now := m.now()
	m.pruneLastProbeLocked(now)
	if last, seen := m.lastProbe[manualKey]; seen && now.Sub(last) < m.cooldown() {
		m.mu.Unlock()
		return nil, nil, false, 0, ErrCooldown
	}
	if j, ok := m.inflight[key]; ok && !j.auto {
		m.mu.Unlock()
		return nil, nil, false, 0, ErrInFlight
	}
	// A manual diagnose/recheck takes priority over background diagnostics for
	// the same destination: drop queued automatic candidates and cancel any
	// automatic probe already running, then wait for the worker to release the
	// shared gate/probe before starting the user's probe.
	epoch := m.cancelEpoch
	m.manualWaiting[key]++
	releaseWaiting := func() {
		if m.manualWaiting[key] <= 1 {
			delete(m.manualWaiting, key)
		} else {
			m.manualWaiting[key]--
		}
	}
	m.preemptAutomaticLocked(key)
	for m.autoInflightLocked(key) {
		if m.closed {
			releaseWaiting()
			m.mu.Unlock()
			return nil, nil, false, 0, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			releaseWaiting()
			m.mu.Unlock()
			return nil, nil, false, 0, err
		}
		m.cond.Wait()
	}
	if m.closed {
		releaseWaiting()
		m.mu.Unlock()
		return nil, nil, false, 0, ErrClosed
	}
	if m.cancelEpoch != epoch {
		releaseWaiting()
		m.mu.Unlock()
		return nil, nil, false, 0, context.Canceled
	}
	now = m.now()
	m.pruneLastProbeLocked(now)
	if last, seen := m.lastProbe[manualKey]; seen && now.Sub(last) < m.cooldown() {
		releaseWaiting()
		m.mu.Unlock()
		return nil, nil, false, 0, ErrCooldown
	}
	if _, busy := m.inflight[key]; busy {
		releaseWaiting()
		m.mu.Unlock()
		return nil, nil, false, 0, ErrInFlight
	}
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	j := &job{dst: dst, key: key, auto: false, ctx: jobCtx, cancel: cancel}
	m.inflight[key] = j
	releaseWaiting()
	m.noteLastProbeLocked(manualKey, now)
	m.mu.Unlock()
	// A manual command owns the destination for its window; clear any stale
	// per-stage engine cooldown left by an earlier manual attempt (or a
	// canceled stage) so no stage can partially reject it with state_locked.
	if clearer, ok := m.opts.Prober.(destinationCooldownClearer); ok {
		clearer.ClearDestinationCooldown(dst)
	}

	canceledOutcome := false
	defer func() {
		m.mu.Lock()
		if m.inflight[key] == j {
			delete(m.inflight, key)
			if j.ctx.Err() != nil || canceledOutcome {
				delete(m.lastProbe, manualKey)
			}
			m.cond.Broadcast()
		}
		m.mu.Unlock()
	}()

	// A manual command is bounded to one destination and at most two
	// transport probes plus the D85/D86 HTTP confirmation stages (direct then
	// pool on a direct 403/451, or one pool confirmation after a direct
	// TLS-stage transport interruption) on a hostname:443.
	probeCtx, timeout := context.WithTimeout(jobCtx, 4*contract.ProbeTimeout)
	defer timeout()
	results, ev, clean, err := m.probePlan(probeCtx, dst, contract.TriggerManual)
	if err == nil && jobCtx.Err() != nil {
		err = jobCtx.Err()
	}
	if err != nil {
		return results, nil, false, 0, err
	}
	if canceledProbeResult(results) {
		canceledOutcome = true
		return results, nil, false, 0, context.Canceled
	}
	if ev != nil {
		return results, ev, clean, 0, nil
	}
	if dst.Kind != contract.DestDomain || dst.Port != 443 || m.isPoolEndpoint(dst) {
		return results, nil, clean, 0, nil
	}
	if tlsBlocked, blocked := directTLSBlockedFromResults(results); blocked {
		httpVersion := m.policyVersion()
		ok, _ := m.evaluateHTTPS(context.Background(), dst)
		if err := jobCtx.Err(); err != nil {
			return results, nil, false, 0, err
		}
		if !ok || m.policyVersion() != httpVersion {
			return results, nil, false, 0, nil
		}
		poolResult, executed, confirmed, httpErr := m.confirmPoolHTTP(probeCtx, dst, httpVersion, contract.TriggerManual)
		if executed {
			results = append(results, poolResult)
		}
		if httpErr == nil && jobCtx.Err() != nil {
			httpErr = jobCtx.Err()
			confirmed = false
		}
		if httpErr != nil {
			return results, nil, false, 0, httpErr
		}
		if canceledProbeResult(results) {
			canceledOutcome = true
			return results, nil, false, 0, context.Canceled
		}
		if !confirmed {
			return results, nil, false, 0, nil
		}
		at := tlsBlocked.StartedAt
		if at.IsZero() {
			at = m.now()
		}
		tlsEvidence := contract.Evidence{
			Kind:      contract.EvidenceDirectTLSBlocked,
			At:        at.UTC(),
			Address:   address(dst),
			ProbeKind: contract.ProbeDirectTLS,
			Outcome:   contract.OutcomeTLSBlocked,
		}
		return results, &tlsEvidence, false, httpVersion, nil
	}
	if !clean {
		return results, nil, clean, 0, nil
	}
	httpVersion := m.policyVersion()
	ok, _ := m.evaluateHTTPS(context.Background(), dst)
	if err := jobCtx.Err(); err != nil {
		return results, nil, false, 0, err
	}
	if !ok || m.policyVersion() != httpVersion {
		return results, nil, false, 0, nil
	}
	httpResults, httpEv, httpClean, planVersion, httpErr := m.probeHTTPPlan(probeCtx, dst, contract.TriggerManual)
	results = append(results, httpResults...)
	if httpErr == nil && jobCtx.Err() != nil {
		httpErr = jobCtx.Err()
		httpEv = nil
		httpClean = false
	}
	if httpErr != nil {
		return results, nil, false, 0, httpErr
	}
	if canceledProbeResult(results) {
		canceledOutcome = true
		return results, nil, false, 0, context.Canceled
	}
	if httpEv != nil {
		return results, httpEv, false, planVersion, nil
	}
	return results, nil, httpClean, 0, nil
}

// canceledProbeResult reports whether any probe stage returned the canceled
// outcome. The engine reports cancellation as a normal canceled result with a
// nil error, so manual commands must translate it instead of treating the
// stage as a completed non-accessible probe (D85).
func canceledProbeResult(results []contract.ProbeResult) bool {
	for _, r := range results {
		if r.Outcome == contract.OutcomeCanceled {
			return true
		}
	}
	return false
}

func (m *Manager) record(dst contract.Destination, ev contract.Evidence) (contract.ProposalID, error) {
	if m.opts.Store == nil {
		return "", nil
	}
	p, _, err := m.opts.Store.Upsert(dst, ev, noteFor(dst, ev))
	if err != nil {
		return "", err
	}
	return p.ID, nil
}

func (m *Manager) worker() {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		for len(m.queue) == 0 && !m.closed {
			m.cond.Wait()
		}
		if m.closed {
			m.mu.Unlock()
			return
		}
		j := m.queue[0]
		m.queue = m.queue[1:]
		if !m.enabledLocked() {
			j.cancel()
			m.mu.Unlock()
			continue
		}
		now := m.now()
		m.pruneLastProbeLocked(now)
		if m.manualBlocksAutoLocked(j.dst, now) {
			j.cancel()
			m.mu.Unlock()
			continue
		}
		if j.https {
			if ok, _ := m.evaluateHTTPS(context.Background(), j.dst); !ok {
				j.cancel()
				m.mu.Unlock()
				continue
			}
			if last, seen := m.lastProbe[j.key]; seen && now.Sub(last) < m.cooldown() {
				j.cancel()
				m.mu.Unlock()
				continue
			}
			m.noteLastProbeLocked(j.key, now)
			m.inflight[j.key] = j
			m.active[j] = true
			m.mu.Unlock()

			probeCtx, cancel := context.WithTimeout(j.ctx, 3*contract.ProbeTimeout)
			_, ev, _, planVersion, err := m.probeHTTPPlan(probeCtx, j.dst, contract.TriggerFailure)
			cancel()
			stillEligible := false
			if err == nil && j.ctx.Err() == nil {
				ok, _ := m.evaluateHTTPS(context.Background(), j.dst)
				stillEligible = ok
			}
			now = m.now()
			m.mu.Lock()
			if m.inflight[j.key] == j {
				delete(m.inflight, j.key)
			}
			if m.active[j] {
				delete(m.active, j)
				m.cond.Broadcast()
			}
			canceled := errors.Is(err, context.Canceled) || j.ctx.Err() != nil
			if canceled || !m.enabledLocked() {
				delete(m.lastProbe, j.key)
			}
			m.pruneObservationsLocked(now)
			if err == nil && ev != nil && !canceled && stillEligible &&
				m.enabledLocked() && !m.isPoolEndpoint(j.dst) &&
				m.policyVersion() == planVersion {
				_, _ = m.record(j.dst, *ev)
			}
			m.mu.Unlock()
			j.cancel()
			continue
		}
		// Re-check eligibility at execution time: a mode or rule change while
		// the candidate waited must not turn into a probe. Router.Decide is
		// pure and never dials.
		if ok, _ := m.evaluate(context.Background(), FailureEvent{Failure: &contract.Failure{
			Kind: j.kind, Path: contract.PathDirect, Destination: j.dst,
		}}); !ok {
			j.cancel()
			m.mu.Unlock()
			continue
		}
		now = m.now()
		if last, seen := m.lastProbe[j.key]; seen && now.Sub(last) < m.cooldown() {
			j.cancel()
			m.mu.Unlock()
			continue
		}
		m.noteLastProbeLocked(j.key, now)
		m.inflight[j.key] = j
		m.active[j] = true
		m.mu.Unlock()

		var ev *contract.Evidence
		var err error
		clean := false
		for attempt := 1; attempt <= contract.DiagnosticProbeAttempts; attempt++ {
			if attempt > 1 {
				// A mode or rule change before or during the retry wait stops
				// further rounds, both before sleeping and before probing.
				if !m.jobEligible(j.dst, j.kind) {
					break
				}
				if !m.retryWait(j.ctx, contract.DiagnosticProbeRetryDelay) {
					break
				}
				if !m.jobEligible(j.dst, j.kind) {
					break
				}
			}
			_, ev, clean, err = m.probePlan(j.ctx, j.dst, contract.TriggerFailure)
			if err != nil || ev != nil || attempt == contract.DiagnosticProbeAttempts {
				break
			}
		}
		// Both reproduced evidence and observation evidence are only recorded
		// for a destination that is still eligible after the probe rounds;
		// evaluate reads the current mode and rules without dialing.
		stillEligible := false
		if err == nil && j.ctx.Err() == nil {
			stillEligible = m.jobEligible(j.dst, j.kind)
		}
		now = m.now()
		m.mu.Lock()
		if m.inflight[j.key] == j {
			delete(m.inflight, j.key)
		}
		if m.active[j] {
			delete(m.active, j)
			m.cond.Broadcast()
		}
		canceled := errors.Is(err, context.Canceled) || j.ctx.Err() != nil
		if canceled || !m.enabledLocked() {
			delete(m.lastProbe, j.key)
		}
		m.pruneObservationsLocked(now)
		// Record while holding the lock so Disable cannot return before an
		// already-finishing probe has either been canceled or kept out of the
		// store. The pool-endpoint check is repeated here because a pool source
		// could be imported while the probe was running. The store is the
		// in-memory proposal registry, not disk.
		if err == nil && ev != nil && !canceled {
			if stillEligible && m.enabledLocked() && !m.isPoolEndpoint(j.dst) {
				_, _ = m.record(j.dst, *ev)
			}
			delete(m.observations, j.key)
		} else if err == nil && ev == nil && !canceled && m.enabledLocked() && !m.isPoolEndpoint(j.dst) {
			if !stillEligible {
				delete(m.observations, j.key)
			} else if clean {
				obs := m.observationEntryLocked(j.key, now)
				obs.cleanAt = now
				m.maybeRecordObservedLocked(j.dst, j.key, now)
			} else if obs := m.observations[j.key]; obs != nil {
				// A probe that completed without evidence but not clean (for
				// example a TLS verification failure) must not leave an older
				// clean probe standing as the latest result.
				obs.cleanAt = time.Time{}
				obs.seenAt = now
			}
		}
		m.mu.Unlock()
		j.cancel()
	}
}

func (m *Manager) cooldown() time.Duration {
	base := contract.ProbeConfig{}
	if m.opts.ProbeConfig != nil {
		base = m.opts.ProbeConfig()
	}
	if base.CooldownBase <= 0 {
		return contract.ProbeCooldownBase
	}
	return time.Duration(base.CooldownBase) * time.Second
}

func attempts(results []contract.ProbeResult) []Attempt {
	out := make([]Attempt, 0, len(results))
	for _, r := range results {
		out = append(out, Attempt{
			Kind: r.Kind, Outcome: r.Outcome, Failure: r.Failure,
			HTTPStatus: r.HTTPStatus, Duration: r.Duration,
		})
	}
	return out
}

// destinationCooldownClearer is implemented by the production probe engine so
// a manual command that passed the manual cooldown cannot be partially rejected
// by a per-stage engine cooldown left from an earlier attempt.
type destinationCooldownClearer interface {
	ClearDestinationCooldown(contract.Destination)
}

// manualProbeKey namespaces the manual diagnose/recheck cooldown so automatic
// background diagnostics can never satisfy or extend it. A manual operation is
// still bounded against the previous manual operation on the same destination.
func manualProbeKey(dst contract.Destination) string {
	return "manual|" + targetKey(dst)
}

// manualBlocksAutoLocked reports whether an automatic diagnostic for dst must
// stay out of the way of a manual diagnose/recheck: either a manual probe is
// running now or one ran within the manual cooldown window.
func (m *Manager) manualBlocksAutoLocked(dst contract.Destination, now time.Time) bool {
	key := targetKey(dst)
	if m.manualWaiting[key] > 0 {
		return true
	}
	if j, ok := m.inflight[key]; ok && !j.auto {
		return true
	}
	if last, seen := m.lastProbe[manualProbeKey(dst)]; seen && now.Sub(last) < m.cooldown() {
		return true
	}
	return false
}

func (m *Manager) autoInflightLocked(key string) bool {
	for _, j := range m.inflight {
		if j.auto && targetKey(j.dst) == key {
			return true
		}
	}
	for j := range m.active {
		if j.auto && targetKey(j.dst) == key {
			return true
		}
	}
	return false
}

// preemptAutomaticLocked removes queued automatic candidates for dst and
// cancels automatic probes for it that are already in flight. The worker owns
// cleanup of canceled in-flight entries; runManual waits for that release.
func (m *Manager) preemptAutomaticLocked(key string) {
	kept := m.queue[:0]
	for _, q := range m.queue {
		if targetKey(q.dst) == key {
			q.cancel()
			continue
		}
		kept = append(kept, q)
	}
	for i := len(kept); i < len(m.queue); i++ {
		m.queue[i] = nil
	}
	m.queue = kept
	for _, j := range m.inflight {
		if j.auto && targetKey(j.dst) == key {
			j.cancel()
		}
	}
	for j := range m.active {
		if j.auto && targetKey(j.dst) == key {
			j.cancel()
		}
	}
}

func targetKey(dst contract.Destination) string {
	switch dst.Kind {
	case contract.DestDomain:
		return "domain|" + dst.Host + "|" + strconv.Itoa(int(dst.Port))
	case contract.DestIP:
		return "ip|" + dst.Addr.Unmap().String() + "|" + strconv.Itoa(int(dst.Port))
	default:
		return "invalid|" + string(dst.Kind)
	}
}

func address(dst contract.Destination) string {
	switch dst.Kind {
	case contract.DestDomain:
		return net.JoinHostPort(dst.Host, strconv.Itoa(int(dst.Port)))
	case contract.DestIP:
		return net.JoinHostPort(dst.Addr.Unmap().String(), strconv.Itoa(int(dst.Port)))
	default:
		return ""
	}
}
