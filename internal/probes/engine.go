// Package probes owns measurement concurrency, scheduling limits, retention
// and evidence attribution. It never replays a user request and never sends
// user data: a probe touches an exit endpoint, completes a dial and waits for
// one downlink byte or a TLS handshake, or runs the D85 fixed minimal HTTP GET
// probe (docs/contracts.md §3.5, §6).
package probes

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"routelatch/internal/contract"
)

// Options wires the prober to the service. Only Pool, Records and Targets are
// required for egress/transport probes; the rest have contract defaults.
type Options struct {
	Pool               contract.PoolDialer
	Record             func(contract.ExitID) (contract.Record, bool)
	AllRecords         func() []contract.Record
	Health             func(contract.ExitID) (contract.ExitHealth, bool)
	Mode               func() contract.Mode
	DiagnosticsEnabled func() bool
	PolicyVersion      func() contract.PolicyVersion
	// HTTPRedirectAllowed re-applies D85/D86 destination eligibility to a
	// redirect target before the fixed direct_http/pool_http probe follows it.
	// Nil refuses every redirect so an unwired prober never leaves the
	// original destination.
	HTTPRedirectAllowed func(ctx context.Context, dst contract.Destination) bool
	Clock               func() time.Time
	Sink                func(contract.ProbeResult)
	OnMeasurement       func(Measurement)
	// Dial and TLSHandshake are injectable for loopback tests. The production
	// defaults use net.Dialer and crypto/tls with full verification.
	Dial         func(ctx context.Context, network, address string) (net.Conn, error)
	TLSHandshake func(ctx context.Context, conn net.Conn, cfg *tls.Config) (net.Conn, error)
	// RootCAs and TLSNow override the egress TLS trust store and clock. Both
	// are nil in production, which keeps the system roots and wall clock; they
	// exist so offline tests can verify against a local test CA.
	RootCAs *x509.CertPool
	TLSNow  func() time.Time
	// LocalControl is an optional caller-supplied check of the machine's own
	// network. It is never run to compare direct against pool and is nil by
	// default; only a configured check can mark a failure as a local outage.
	LocalControl func(ctx context.Context) error

	Timeout              time.Duration
	FirstByte            time.Duration
	QueueLimit           int
	HealthConcurrent     int
	DiagnosticConcurrent int
	RotationInterval     time.Duration
	RotationBatch        int
	RotationBudget       time.Duration
	Targets              []string
}

// Phase names where a failure happened so first-byte stalls are not confused
// with dial-phase transport failures.
type Phase string

const (
	PhaseNone      Phase = ""
	PhaseDial      Phase = "dial"
	PhaseHandshake Phase = "handshake"
	PhaseFirstByte Phase = "first_byte"
)

// Measurement is a probe result plus the attribution the pool needs. Result
// carries the contract attribution (ProbeResult.Attribution); Attributable and
// LocalOutage stay as the prober's phase-level view for scheduling tests.
type Measurement struct {
	Result       contract.ProbeResult
	Attributable bool
	LocalOutage  bool
	Phase        Phase
}

// BatchResult is one automatic rotation cycle. Measurements are in request
// order. Remaining counts requests the cycle budget stopped before starting;
// their health is untouched, so the next rotation offers them again.
type BatchResult struct {
	Measurements []Measurement
	Started      int
	Remaining    int
}

var _ contract.Prober = (*Engine)(nil)

// Engine implements contract.Prober.
type Engine struct {
	opts Options

	healthSem chan struct{}
	diagSem   chan struct{}

	mu         sync.Mutex
	queue      []*queued
	closed     bool
	cond       *sync.Cond
	lastRotate time.Time
	rotations  uint64
	urgent     uint64
	lastProbe  map[string]time.Time
	inflight   map[string]bool
	// attempts remembers when a health probe last actually started for an
	// exit. Rotation orders by this time as well as applied evidence, so a
	// record whose probes produce no applicable evidence (canceled,
	// non-attributable, unconfirmed) cannot hold the batch head forever. It is
	// memory-only: coverage is a live scheduling property, not persisted data.
	attempts map[contract.ExitID]time.Time

	retention *Retention
}

type queued struct {
	req    contract.ProbeRequest
	cancel bool
}

// ErrQueueFull means the bounded automatic queue has no health slot left.
var ErrQueueFull = errors.New("probe queue is full")

const maxProbeCooldownEntries = 512

// ErrProbeInFlight and ErrProbeCooldown make duplicate destination probes
// observable without turning them into a routing failure.
var (
	ErrProbeInFlight = errors.New("a probe for this destination or exit is already in flight")
	ErrProbeCooldown = errors.New("destination probe cooldown has not elapsed")
)

// NewEngine starts the dispatcher. Close releases it.
func NewEngine(opts Options) *Engine {
	if opts.Timeout <= 0 {
		opts.Timeout = contract.ProbeTimeout
	}
	if opts.FirstByte <= 0 {
		opts.FirstByte = contract.ProbeFirstByte
	}
	if opts.QueueLimit <= 0 {
		opts.QueueLimit = 32
	}
	if opts.HealthConcurrent <= 0 {
		opts.HealthConcurrent = 2
	}
	if opts.DiagnosticConcurrent <= 0 {
		opts.DiagnosticConcurrent = 1
	}
	if opts.RotationInterval <= 0 {
		opts.RotationInterval = contract.HealthProbeInterval
	}
	if opts.RotationBatch <= 0 {
		opts.RotationBatch = contract.HealthProbeBatch
	}
	if opts.RotationBudget <= 0 {
		opts.RotationBudget = contract.HealthCycleBudget
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	if opts.Dial == nil {
		d := &net.Dialer{}
		opts.Dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			return d.DialContext(ctx, network, address)
		}
	}
	e := &Engine{
		opts:      opts,
		healthSem: make(chan struct{}, opts.HealthConcurrent),
		diagSem:   make(chan struct{}, opts.DiagnosticConcurrent),
		retention: NewRetention(opts.Clock),
		lastProbe: make(map[string]time.Time),
		inflight:  make(map[string]bool),
		attempts:  make(map[contract.ExitID]time.Time),
	}
	e.cond = sync.NewCond(&e.mu)
	go e.dispatch()
	return e
}

// Close stops the dispatcher and cancels queued work.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	for _, q := range e.queue {
		q.cancel = true
	}
	e.queue = nil
	e.cond.Broadcast()
	e.mu.Unlock()
	e.cond.Broadcast()
}

// Enqueue implements contract.Prober. A full queue drops the oldest automatic
// diagnostic request; a health sample is never dropped for a diagnostic.
func (e *Engine) Enqueue(ctx context.Context, req contract.ProbeRequest) error {
	if err := e.checkPolicy(req); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return canceledFailure("probes.enqueue")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return &contract.Failure{Kind: contract.Canceled, Path: contract.PathLocal, Op: "probes.enqueue", Message: "prober is closed"}
	}
	if len(e.queue) >= e.opts.QueueLimit {
		index := -1
		for i, q := range e.queue {
			if isDiagnostic(q.req) {
				index = i
				break
			}
		}
		if index < 0 {
			return ErrQueueFull
		}
		e.queue = append(e.queue[:index], e.queue[index+1:]...)
	}
	e.queue = append(e.queue, &queued{req: req})
	e.cond.Signal()
	return nil
}

// Run implements contract.Prober. It acquires the same semaphore as queued work
// so a caller cannot bypass the concurrency cap.
func (e *Engine) Run(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	m, err := e.RunMeasurement(ctx, req)
	return m.Result, err
}

// RunMeasurement is Run with attribution. Callers that update pool health must
// use this so a local outage or an unconfirmed result cannot cool an exit.
func (e *Engine) RunMeasurement(ctx context.Context, req contract.ProbeRequest) (Measurement, error) {
	return e.runMeasurement(ctx, req, true)
}

func (e *Engine) runMeasurement(ctx context.Context, req contract.ProbeRequest, acquire bool) (Measurement, error) {
	return e.measureRequest(ctx, req, acquire, true, e.opts.Timeout)
}

// measureRequest is runMeasurement with the callback and deadline left to the
// caller, so a concurrent batch can bound and report its own cycle.
func (e *Engine) measureRequest(ctx context.Context, req contract.ProbeRequest, acquire, notify bool, timeout time.Duration) (Measurement, error) {
	if err := e.checkPolicy(req); err != nil {
		return Measurement{}, err
	}
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return Measurement{}, canceledFailure("probes.run")
	}
	key, err := e.admit(req)
	if err != nil {
		return Measurement{}, err
	}
	parentCtx := ctx
	var start time.Time
	measured := false
	defer func() {
		e.releaseProbe(key, req, start, measured && parentCtx.Err() == nil)
	}()
	var sem chan struct{}
	if acquire {
		sem = e.semaphore(req)
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
		case <-parentCtx.Done():
			return Measurement{}, canceledFailure("probes.run")
		}
	}
	// A probe that starts is an attempt even when its result carries no
	// applicable evidence; rotation uses this timestamp to rotate the head.
	e.recordAttempt(req.Exit)

	probeCtx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	start = e.opts.Clock()
	measured = true
	m := e.measure(probeCtx, req, start)
	switch {
	case m.Result.Kind == contract.ProbePoolHTTP:
		// A pool HTTP confirmation is read-only for selection/health and is
		// never attributed to an exit (D85).
		m.Result.Attribution = contract.ProbeAttributionNone
	case m.Result.Kind == contract.ProbeDirectTCP || m.Result.Kind == contract.ProbeDirectTLS || m.Result.Kind == contract.ProbeDirectHTTP:
		// A direct probe is destination evidence, never exit evidence.
		m.Result.Attribution = contract.ProbeAttributionNone
	case m.LocalOutage:
		m.Result.Attribution = contract.ProbeAttributionLocalOutage
	case m.Attributable:
		m.Result.Attribution = contract.ProbeAttributionExit
	default:
		m.Result.Attribution = contract.ProbeAttributionNone
	}
	if m.Result.Kind == contract.ProbeTransport && m.Result.Outcome == contract.OutcomeSuccess {
		// Transport probes measure the endpoint only and never prove egress.
		m.Result.Eligible = false
	}
	if m.Result.Exit != "" && (m.Result.Kind == contract.ProbeTransport || m.Result.Kind == contract.ProbeEgress) {
		e.retention.Add(Sample{
			Exit: m.Result.Exit, Kind: m.Result.Kind, Destination: m.Result.Destination,
			At: start.UTC(), DurationMS: m.Result.Duration.Milliseconds(),
			Outcome: m.Result.Outcome, Failure: m.Result.Failure,
			Eligible: m.Result.Eligible, BytesDown: m.Result.BytesDown,
			LocalOutage: m.LocalOutage,
		})
	}
	if e.opts.OnMeasurement != nil && notify {
		e.opts.OnMeasurement(m)
	}
	return m, nil
}

func (e *Engine) admit(req contract.ProbeRequest) (string, error) {
	key := probeKey(req)
	now := e.opts.Clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pruneLastProbeLocked(now)
	if e.inflight[key] {
		return "", ErrProbeInFlight
	}
	// A destination has at most one probe per cooldown window and one probe in
	// flight regardless of trigger. Automatic failure-triggered probes skip the
	// per-kind destination cooldown and do not record it (D81 revision); manual
	// probes keep their own per-kind destination cooldown.
	if isDestinationProbe(req) && req.Trigger != contract.TriggerFailure {
		if last, ok := e.lastProbe[key]; ok && now.Sub(last) < contract.ProbeCooldownBase {
			return "", ErrProbeCooldown
		}
	}
	e.inflight[key] = true
	return key, nil
}

// pruneLastProbeLocked drops cooldown entries whose window has elapsed so
// destination probes (including every visited D85 HTTPS hostname) do not retain
// keys for the lifetime of the process. The caller holds e.mu.
func (e *Engine) pruneLastProbeLocked(now time.Time) {
	for key, last := range e.lastProbe {
		if now.Sub(last) >= contract.ProbeCooldownBase {
			delete(e.lastProbe, key)
		}
	}
}

// noteLastProbeLocked records one cooldown entry and caps the map even during a
// burst of distinct destinations inside one cooldown window. The oldest entry
// is evicted deterministically; the caller holds e.mu.
func (e *Engine) noteLastProbeLocked(key string, now time.Time) {
	e.noteLastProbeAtLocked(key, now, now)
}

// noteLastProbeAtLocked records a cooldown entry whose window starts at at
// (the probe start) while pruning against now. Measuring from the probe start
// keeps the engine and diagnostics cooldowns aligned for slow probes; a probe
// already older than one window leaves no entry behind. The caller holds e.mu.
func (e *Engine) noteLastProbeAtLocked(key string, at, now time.Time) {
	e.pruneLastProbeLocked(now)
	if at.IsZero() || now.Sub(at) >= contract.ProbeCooldownBase {
		return
	}
	if _, exists := e.lastProbe[key]; !exists {
		for len(e.lastProbe) >= maxProbeCooldownEntries {
			var oldestKey string
			var oldest time.Time
			for candidate, last := range e.lastProbe {
				if oldestKey == "" || last.Before(oldest) {
					oldestKey, oldest = candidate, last
				}
			}
			if oldestKey == "" {
				break
			}
			delete(e.lastProbe, oldestKey)
		}
	}
	e.lastProbe[key] = at
}

// releaseProbe releases the in-flight admission. Automatic failure destination
// probes (TriggerFailure) and canceled destination probes record no cooldown,
// so background diagnostics can never block a later manual diagnose/recheck;
// other destination probes record the window from their start. Transport and
// egress probe keys keep completion-time bookkeeping.
func (e *Engine) releaseProbe(key string, req contract.ProbeRequest, start time.Time, record bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if isDestinationProbe(req) {
		if record && req.Trigger != contract.TriggerFailure {
			e.noteLastProbeAtLocked(key, start, e.opts.Clock())
		}
	} else {
		// Preserve the existing completion-time cooldown bookkeeping for
		// transport/egress probe keys.
		e.noteLastProbeLocked(key, e.opts.Clock())
	}
	delete(e.inflight, key)
}

// ClearDestinationCooldown removes the per-kind destination cooldown entries
// for dst. A manual diagnose/recheck that passed the diagnostics manager's
// manual cooldown calls this before probing so an earlier stage or canceled
// attempt cannot leave a stale engine cooldown that rejects a later stage with
// ErrProbeCooldown.
func (e *Engine) ClearDestinationCooldown(dst contract.Destination) {
	dest := destinationKey(dst)
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, kind := range []contract.ProbeKind{
		contract.ProbeDirectTCP, contract.ProbeDirectTLS,
		contract.ProbeDirectHTTP, contract.ProbePoolHTTP,
	} {
		delete(e.lastProbe, string(kind)+"|"+dest)
	}
}

// recordAttempt remembers that a health probe started for an exit. It is the
// rotation ordering's fallback evidence: a probe that is canceled, fails
// non-attributably, or reports an unconfirmed stream writes no health, but it
// still consumed a slot and must move behind records that have not been tried.
func (e *Engine) recordAttempt(exit contract.ExitID) {
	if exit == "" {
		return
	}
	at := e.opts.Clock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if prev, ok := e.attempts[exit]; !ok || at.After(prev) {
		e.attempts[exit] = at
	}
}

// attemptTimes snapshots the in-memory attempt times and drops entries for
// records no longer in the pool, so a long-lived process does not accumulate
// ids across refreshes.
func (e *Engine) attemptTimes(records []contract.Record) map[contract.ExitID]time.Time {
	keep := make(map[contract.ExitID]struct{}, len(records))
	for _, rec := range records {
		keep[contract.ExitID(rec.ID)] = struct{}{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.attempts {
		if _, ok := keep[id]; !ok {
			delete(e.attempts, id)
		}
	}
	out := make(map[contract.ExitID]time.Time, len(e.attempts))
	for id, at := range e.attempts {
		out[id] = at
	}
	return out
}

func isDestinationProbe(req contract.ProbeRequest) bool {
	return req.Kind == contract.ProbeDirectTCP || req.Kind == contract.ProbeDirectTLS ||
		req.Kind == contract.ProbeDirectHTTP || req.Kind == contract.ProbePoolHTTP
}

func probeKey(req contract.ProbeRequest) string {
	if isDestinationProbe(req) {
		return string(req.Kind) + "|" + destinationKey(req.Destination)
	}
	if req.Kind == contract.ProbeEgress {
		return string(req.Kind) + "|exit:" + string(req.Exit) + "|" + destinationKey(req.Destination)
	}
	return string(req.Kind) + "|exit:" + string(req.Exit)
}

func destinationKey(dst contract.Destination) string {
	scheme := ""
	if dst.TLS {
		scheme = "tls://"
	}
	switch dst.Kind {
	case contract.DestDomain:
		return scheme + dst.Host + ":" + strconv.Itoa(int(dst.Port))
	case contract.DestIP:
		return scheme + dst.Addr.String() + ":" + strconv.Itoa(int(dst.Port))
	default:
		return scheme + string(dst.Kind)
	}
}

// CancelQueued implements contract.Prober. It removes queued diagnostic probes
// and never cancels one already reporting a health result.
func (e *Engine) CancelQueued(ctx context.Context) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, canceledFailure("probes.cancel")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	kept := e.queue[:0]
	canceled := 0
	for _, q := range e.queue {
		if isDiagnostic(q.req) {
			q.cancel = true
			canceled++
			continue
		}
		kept = append(kept, q)
	}
	e.queue = kept
	return canceled, nil
}

// Rotate returns the next automatic health batch when the interval elapsed.
// With configured egress targets it is egress-only: fresh healthy exits are
// skipped, stale healthy exits and non-healthy candidates are ordered by oldest
// positive evidence (then last attempt), so promotion and re-verification share
// one fair round-robin without a cursor. Without a target it keeps the previous
// transport rotation, which can prove reachability but never healthy. Unseen and
// least-recently checked exits come first in both paths. It returns nothing
// outside targeted/all-proxy modes, so all-direct and stopped never generate
// background activity; it still prunes stale attempt ids there.
func (e *Engine) Rotate(now time.Time) []contract.ProbeRequest {
	// Prune before the mode gate: manual tcping/real-delay probes also record attempts,
	// so all-direct/stopped must not accumulate ids for records that left the
	// pool even though rotation itself never runs there.
	records, attempts := e.recordsAndAttempts()
	mode := e.mode()
	if mode != contract.ModeTargeted && mode != contract.ModeProxyAll {
		return nil
	}
	if e.opts.AllRecords == nil || len(records) == 0 {
		return nil
	}
	e.mu.Lock()
	if !e.lastRotate.IsZero() && now.Sub(e.lastRotate) < e.opts.RotationInterval {
		e.mu.Unlock()
		return nil
	}
	rotation := e.rotations + 1
	e.mu.Unlock()
	targets := e.validTargets()
	var batch []contract.ProbeRequest
	if len(targets) > 0 {
		candidates := e.egressCandidates(records, attempts, now, false)
		batch = e.egressBatch(candidates, targets, rotation, e.opts.RotationBatch)
	} else {
		batch = e.transportBatch(records, attempts, e.opts.RotationBatch)
	}
	if len(batch) > 0 {
		// Advance the sweep clock only when there was work. An empty sweep
		// (every healthy exit is fresh) is re-evaluated on the next tick, so a
		// newly imported record does not wait a full interval.
		e.mu.Lock()
		e.lastRotate = now
		e.rotations = rotation
		e.mu.Unlock()
	}
	return batch
}

// Replenish is the fast promotion path and has no healthy cap: whenever a
// probeable record is not healthy, it returns a small egress batch immediately
// instead of waiting for the next ten-minute sweep. Rotate keeps the larger
// sweep and re-verifies stale healthy exits. A record with an active cooling
// cooldown is left to the sweep or the zero-usable guardian, and a record that
// already failed the verification threshold backs off while healthy exits
// exist; when healthy is empty the 60s cadence continues so recovery is not
// delayed by that backoff. It only runs in targeted/all-proxy with at least one
// configured egress target; without a target no automatic probe can create
// healthy evidence.
func (e *Engine) Replenish(now time.Time) []contract.ProbeRequest {
	records, attempts := e.recordsAndAttempts()
	mode := e.mode()
	if mode != contract.ModeTargeted && mode != contract.ModeProxyAll {
		return nil
	}
	targets := e.validTargets()
	if len(targets) == 0 || len(records) == 0 {
		return nil
	}
	probeableCount, healthy := 0, 0
	for _, rec := range records {
		if !probeable(rec) {
			continue
		}
		probeableCount++
		if e.effectiveHealthy(rec) {
			healthy++
		}
	}
	if healthy >= probeableCount {
		return nil
	}
	e.mu.Lock()
	e.urgent++
	seq := e.urgent
	e.mu.Unlock()
	candidates := e.egressCandidates(records, attempts, now, true)
	ready := candidates[:0]
	empty := healthy == 0
	for _, candidate := range candidates {
		id := contract.ExitID(candidate.rec.ID)
		at := attempts[id]
		if !at.IsZero() && now.Sub(at) < contract.ProbeCooldownBase {
			continue
		}
		if e.opts.Health != nil {
			if h, ok := e.opts.Health(id); ok {
				// An active cooldown is owned by the sweep and the zero-usable
				// guardian; re-probing it every minute would extend the
				// cooldown and contact the target through a dead exit.
				if h.Status == contract.HealthCooling && h.CooldownUntil.After(now) {
					continue
				}
				// A record that failed enough automatic egress checks is
				// retried by the slower sweep first while another healthy
				// exit exists. With healthy empty, recovery outranks the
				// backoff and the 60s cadence above still applies.
				if !empty && h.EgressCheckFailures >= contract.HealthVerificationFailures &&
					!at.IsZero() && now.Sub(at) < contract.HealthReverifyInterval {
					continue
				}
			}
		}
		ready = append(ready, candidate)
	}
	return e.egressBatch(ready, targets, seq, contract.HealthUrgentBatch)
}

func (e *Engine) recordsAndAttempts() ([]contract.Record, map[contract.ExitID]time.Time) {
	if e.opts.AllRecords == nil {
		return nil, nil
	}
	records := e.opts.AllRecords()
	return records, e.attemptTimes(records)
}

func (e *Engine) validTargets() []contract.Destination {
	targets := make([]contract.Destination, 0, len(e.opts.Targets))
	for _, rawTarget := range e.opts.Targets {
		if dst, ok := ParseTarget(rawTarget); ok {
			targets = append(targets, dst)
		}
	}
	return targets
}

// effectiveHealthy treats the health row as authoritative when it exists: an
// expired cooling row or a demoted egress check is not healthy even when the
// persisted record status has not been normalized yet.
func (e *Engine) effectiveHealthy(rec contract.Record) bool {
	id := contract.ExitID(rec.ID)
	if e.opts.Health != nil {
		if h, ok := e.opts.Health(id); ok {
			return h.Status == contract.HealthHealthy
		}
	}
	return rec.Status == contract.RecordHealthy
}

// egressCandidate is one exit due for an egress probe. last is its most recent
// applicable evidence or attempt; zero means never seen and sorts first.
type egressCandidate struct {
	rec  contract.Record
	last time.Time
}

// egressCandidates builds the fair egress queue. unstableOnly skips healthy
// exits entirely (the urgent replenish path); otherwise a healthy exit is kept
// only when its last positive egress sample is older than HealthReverifyInterval.
func (e *Engine) egressCandidates(records []contract.Record, attempts map[contract.ExitID]time.Time, now time.Time, unstableOnly bool) []egressCandidate {
	candidates := make([]egressCandidate, 0, len(records))
	for _, rec := range records {
		if !probeable(rec) {
			continue
		}
		id := contract.ExitID(rec.ID)
		var h contract.ExitHealth
		if e.opts.Health != nil {
			h, _ = e.opts.Health(id)
		}
		healthy := e.effectiveHealthy(rec)
		if healthy {
			if unstableOnly {
				continue
			}
			if !h.LastEgressSuccessAt.IsZero() && now.Sub(h.LastEgressSuccessAt) < contract.HealthReverifyInterval {
				continue
			}
		}
		last := h.LastEgressSuccessAt
		if !healthy && h.LastFailureAt.After(last) {
			last = h.LastFailureAt
		}
		// An attempt that produced no applicable evidence still advances the
		// record, so a non-attributable or canceled result cannot pin it to the
		// front of every batch while later records are never reached.
		if at := attempts[id]; at.After(last) {
			last = at
		}
		candidates = append(candidates, egressCandidate{rec: rec, last: last})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		aSeen, bSeen := !a.last.IsZero(), !b.last.IsZero()
		if aSeen != bSeen {
			return !aSeen
		}
		if !a.last.Equal(b.last) {
			return a.last.Before(b.last)
		}
		if a.rec.Order != b.rec.Order {
			return a.rec.Order < b.rec.Order
		}
		return a.rec.ID < b.rec.ID
	})
	return candidates
}

// egressBatch turns candidates into one egress request each, rotating the
// target so neither configured target monopolizes the queue. limit <= 0 means
// the full rotation batch.
func (e *Engine) egressBatch(candidates []egressCandidate, targets []contract.Destination, seq uint64, limit int) []contract.ProbeRequest {
	if len(candidates) == 0 || len(targets) == 0 {
		return nil
	}
	if limit <= 0 || limit > e.opts.RotationBatch {
		limit = e.opts.RotationBatch
	}
	if limit > len(candidates) {
		limit = len(candidates)
	}
	version := contract.PolicyVersion(0)
	if e.opts.PolicyVersion != nil {
		version = e.opts.PolicyVersion()
	}
	start := int(seq % uint64(len(targets)))
	batch := make([]contract.ProbeRequest, 0, limit)
	for i := 0; i < limit; i++ {
		// Name the exit explicitly so a probe never moves the user's automatic
		// selection through the shared DialPool selector.
		batch = append(batch, contract.ProbeRequest{
			Kind: contract.ProbeEgress, Trigger: contract.TriggerRotate,
			Exit:          contract.ExitID(candidates[i].rec.ID),
			Destination:   targets[(start+i)%len(targets)],
			PolicyVersion: version,
		})
	}
	return batch
}

// transportBatch is the no-target path. It measures only the exit endpoint;
// its success is reachability evidence, never healthy (docs/contracts.md §6.2).
func (e *Engine) transportBatch(records []contract.Record, attempts map[contract.ExitID]time.Time, limit int) []contract.ProbeRequest {
	type candidate struct {
		rec  contract.Record
		last time.Time
	}
	candidates := make([]candidate, 0, len(records))
	for _, rec := range records {
		if !probeable(rec) {
			continue
		}
		var last time.Time
		if e.opts.Health != nil {
			if h, ok := e.opts.Health(contract.ExitID(rec.ID)); ok {
				last = h.LastSuccessAt
				if h.LastFailureAt.After(last) {
					last = h.LastFailureAt
				}
			}
		}
		if at := attempts[contract.ExitID(rec.ID)]; at.After(last) {
			last = at
		}
		candidates = append(candidates, candidate{rec: rec, last: last})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		aSeen, bSeen := !a.last.IsZero(), !b.last.IsZero()
		if aSeen != bSeen {
			return !aSeen
		}
		if !a.last.Equal(b.last) {
			return a.last.Before(b.last)
		}
		if a.rec.Order != b.rec.Order {
			return a.rec.Order < b.rec.Order
		}
		return a.rec.ID < b.rec.ID
	})
	if limit <= 0 {
		limit = e.opts.RotationBatch
	}
	batch := make([]contract.ProbeRequest, 0, limit)
	for i := 0; i < len(candidates) && len(batch) < limit; i++ {
		// A sidecar protocol (hysteria2) is reached over QUIC/UDP; a TCP
		// transport probe would falsely report it unreachable and cool it. Its
		// honest automatic evidence is an egress probe.
		if !transportProbeable(candidates[i].rec) {
			continue
		}
		batch = append(batch, contract.ProbeRequest{
			Kind: contract.ProbeTransport, Exit: contract.ExitID(candidates[i].rec.ID),
			Trigger: contract.TriggerRotate,
		})
	}
	return batch
}

// RunBatch runs one rotation batch with at most the health semaphore's
// concurrency. The cycle budget bounds how long new probes are started: work
// that cannot fit leaves its record untouched for the next rotation instead of
// stacking a second cycle. Automatic Rotate batches are single-kind; a caller
// that mixes kinds is ordered egress-first so a cutoff cannot starve one side.
// Results are aggregated and reported by the caller in one step; per-cycle
// state is owned by its single writer.
func (e *Engine) RunBatch(ctx context.Context, reqs []contract.ProbeRequest) BatchResult {
	return e.runBatch(ctx, reqs, e.opts.RotationBudget, e.batchTimeout())
}

// RunBatchBounded is RunBatch with a caller-supplied cycle budget and per-probe
// timeout. The zero-usable recovery guardian uses it to keep one attempt short
// instead of the five-minute rotation window; concurrency still comes from the
// shared health semaphore.
func (e *Engine) RunBatchBounded(ctx context.Context, reqs []contract.ProbeRequest, budget, timeout time.Duration) BatchResult {
	if budget <= 0 {
		budget = e.opts.RotationBudget
	}
	if timeout <= 0 {
		timeout = e.batchTimeout()
	}
	return e.runBatch(ctx, reqs, budget, timeout)
}

// runBatch is the shared body of RunBatch and RunBatchBounded. The cycle budget
// bounds how long new probes are started: work that cannot fit leaves its record
// untouched for the next rotation instead of stacking a second cycle. Egress and
// transport slots are interleaved so a cutoff reduces both. Results are
// aggregated and reported by the caller in one step; per-cycle state is owned by
// its single writer.
func (e *Engine) runBatch(ctx context.Context, reqs []contract.ProbeRequest, budget, timeout time.Duration) BatchResult {
	if len(reqs) == 0 {
		return BatchResult{}
	}
	order := batchOrder(reqs)
	workers := cap(e.healthSem)
	if workers < 1 {
		workers = 1
	}
	if workers > len(order) {
		workers = len(order)
	}
	cycleCtx, cancelCycle := context.WithTimeout(ctx, budget)
	defer cancelCycle()
	deadline := e.opts.Clock().Add(budget)

	results := make([]Measurement, len(reqs))
	done := make([]bool, len(reqs))
	var next, started atomic.Int64

	// A fixed worker count keeps goroutines bounded; the shared health
	// semaphore keeps the batch inside the same probe concurrency limit as
	// user-triggered work.
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				if !e.cycleOpen(ctx, cycleCtx, deadline) {
					return
				}
				select {
				case e.healthSem <- struct{}{}:
				case <-cycleCtx.Done():
					return
				}
				if !e.cycleOpen(ctx, cycleCtx, deadline) {
					<-e.healthSem
					return
				}
				i := int(next.Add(1)) - 1
				if i >= len(order) {
					<-e.healthSem
					return
				}
				request := reqs[order[i]]
				started.Add(1)
				m, err := e.measureRequest(ctx, request, false, false, timeout)
				<-e.healthSem
				if err != nil {
					continue
				}
				results[order[i]] = m
				done[order[i]] = true
			}
		}()
	}
	wg.Wait()

	out := make([]Measurement, 0, len(reqs))
	for i := range results {
		if done[i] {
			out = append(out, results[i])
		}
	}
	if e.opts.OnMeasurement != nil {
		for _, m := range out {
			e.opts.OnMeasurement(m)
		}
	}
	n := int(started.Load())
	return BatchResult{Measurements: out, Started: n, Remaining: len(reqs) - n}
}

func (e *Engine) cycleOpen(ctx context.Context, cycle context.Context, deadline time.Time) bool {
	return ctx.Err() == nil && cycle.Err() == nil && e.opts.Clock().Before(deadline)
}

// batchTimeout caps the configured timeout to half the interval headroom, so a
// probe started just before the budget cutoff cannot make the cycle overrun.
func (e *Engine) batchTimeout() time.Duration {
	timeout := e.opts.Timeout
	if headroom := e.opts.RotationInterval - e.opts.RotationBudget; headroom > 0 {
		if limit := headroom / 2; limit > 0 && timeout > limit {
			timeout = limit
		}
	}
	return timeout
}

// batchOrder interleaves egress probes with transports, starting with egress.
// Automatic batches no longer mix the two, but a caller-built mixed batch still
// has both kinds reached before a cutoff can starve one side.
func batchOrder(reqs []contract.ProbeRequest) []int {
	egress := make([]int, 0, len(reqs))
	transports := make([]int, 0, len(reqs))
	for i, req := range reqs {
		if req.Kind == contract.ProbeEgress {
			egress = append(egress, i)
			continue
		}
		transports = append(transports, i)
	}
	order := make([]int, 0, len(reqs))
	for i := 0; i < len(egress) || i < len(transports); i++ {
		if i < len(egress) {
			order = append(order, egress[i])
		}
		if i < len(transports) {
			order = append(order, transports[i])
		}
	}
	return order
}

// Retention exposes the bounded sample store for status/rerank consumers.
func (e *Engine) Retention() *Retention { return e.retention }

// Targets returns the egress targets this engine validates automatic probes
// against. It is a copy of the startup set: a live `probes.targets` change does
// not reach the running prober until a restart, so callers that build automatic
// probes (the availability guardian) must use the same set or the engine will
// reject their requests.
func (e *Engine) Targets() []string {
	return append([]string(nil), e.opts.Targets...)
}

func canceledFailure(op string) *contract.Failure {
	return &contract.Failure{
		Kind: contract.Canceled, Path: contract.PathLocal, Op: op,
		Message: "probe canceled",
	}
}

func (e *Engine) dispatch() {
	for {
		e.mu.Lock()
		for len(e.queue) == 0 && !e.closed {
			e.cond.Wait()
		}
		if e.closed {
			e.mu.Unlock()
			return
		}
		q := e.queue[0]
		sem := e.semaphore(q.req)
		e.mu.Unlock()

		// Acquire the same semaphore as direct callers. The request stays in
		// the queue while it waits, so CancelQueued can still cancel it.
		sem <- struct{}{}
		e.mu.Lock()
		if e.closed || q.cancel || len(e.queue) == 0 || e.queue[0] != q {
			e.mu.Unlock()
			<-sem
			continue
		}
		e.queue = e.queue[1:]
		e.mu.Unlock()

		m, err := e.runMeasurement(context.Background(), q.req, false)
		<-sem
		if err != nil {
			continue
		}
		if e.opts.Sink != nil {
			e.opts.Sink(m.Result)
		}
	}
}

func (e *Engine) semaphore(req contract.ProbeRequest) chan struct{} {
	if isDiagnostic(req) {
		return e.diagSem
	}
	return e.healthSem
}

func (e *Engine) checkPolicy(req contract.ProbeRequest) error {
	mode := e.mode()
	if mode == contract.ModeStopped {
		return &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "probes.policy", Message: "service is stopped"}
	}
	if mode == contract.ModeDirectAll && req.Trigger != contract.TriggerManual {
		return &contract.Failure{Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "probes.policy", Message: "automatic probes do not run in all-direct mode"}
	}
	if req.Trigger == contract.TriggerFailure && e.opts.DiagnosticsEnabled != nil && !e.opts.DiagnosticsEnabled() {
		return &contract.Failure{Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "probes.policy", Message: "automatic diagnostics are disabled"}
	}
	if !triggerAllowed(req.Kind, req.Trigger) {
		return &contract.Failure{Kind: contract.Unsupported, Path: contract.PathLocal, Op: "probes.policy", Message: "probe kind is not allowed for this trigger"}
	}
	if req.Kind == contract.ProbeEgress {
		if req.Exit == "" {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "egress probe needs an exit"}
		}
		if req.Destination.Kind == "" || req.Destination.Port == 0 ||
			(req.Destination.Kind == contract.DestDomain && req.Destination.Host == "") ||
			(req.Destination.Kind == contract.DestIP && (!req.Destination.Addr.IsValid() || req.Destination.Addr.IsUnspecified())) {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "egress probe needs an explicit target"}
		}
		if req.Trigger != contract.TriggerManual && !e.isConfiguredTarget(req.Destination) {
			return &contract.Failure{Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "probes.policy", Message: "automatic egress probes use configured targets only"}
		}
	}
	if req.Kind == contract.ProbeTransport && req.Exit == "" {
		return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "transport probe needs an exit"}
	}
	if req.Kind == contract.ProbeDirectTCP || req.Kind == contract.ProbeDirectTLS {
		if req.Destination.Kind == "" || req.Destination.Port == 0 ||
			(req.Destination.Kind == contract.DestDomain && req.Destination.Host == "") ||
			(req.Destination.Kind == contract.DestIP && (!req.Destination.Addr.IsValid() || req.Destination.Addr.IsUnspecified())) {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "direct probe needs an explicit destination"}
		}
		if req.Kind == contract.ProbeDirectTLS && req.Destination.Kind != contract.DestDomain {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "direct TLS probe needs a hostname, not an IP literal"}
		}
	}
	if req.Kind == contract.ProbeDirectHTTP || req.Kind == contract.ProbePoolHTTP {
		if req.Destination.Kind != contract.DestDomain || req.Destination.Port != 443 ||
			!validHTTPProbeHost(req.Destination.Host) {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "HTTP probe needs a hostname on port 443"}
		}
		if req.Kind == contract.ProbePoolHTTP && req.Exit != "" {
			return &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "probes.policy", Message: "pool HTTP probe uses the current pool selection"}
		}
	}
	return nil
}

// validHTTPProbeHost prevents header/request injection into the fixed D85
// GET / probe. Normalized destinations are ASCII lowercase host labels; this
// check is a defense at the probe boundary as well.
func validHTTPProbeHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func triggerAllowed(kind contract.ProbeKind, trigger contract.ProbeTrigger) bool {
	switch kind {
	case contract.ProbeTransport:
		switch trigger {
		case contract.TriggerStartup, contract.TriggerRotate, contract.TriggerRerank,
			contract.TriggerManual, contract.TriggerFailure:
			return true
		}
	case contract.ProbeEgress:
		switch trigger {
		case contract.TriggerManual, contract.TriggerRerank, contract.TriggerRotate:
			return true
		}
	case contract.ProbeDirectTCP, contract.ProbeDirectTLS, contract.ProbeDirectHTTP, contract.ProbePoolHTTP:
		switch trigger {
		case contract.TriggerFailure, contract.TriggerManual:
			return true
		}
	}
	return false
}

func isDiagnostic(req contract.ProbeRequest) bool {
	// Only destination diagnostics use the diagnostic slot. A transport or
	// egress probe triggered by a failure is still a health sample and must
	// never be evicted for a diagnostic request.
	return req.Kind == contract.ProbeDirectTCP || req.Kind == contract.ProbeDirectTLS ||
		req.Kind == contract.ProbeDirectHTTP || req.Kind == contract.ProbePoolHTTP
}

func (e *Engine) mode() contract.Mode {
	if e.opts.Mode == nil {
		return contract.ModeTargeted
	}
	return e.opts.Mode()
}

func (e *Engine) isConfiguredTarget(dst contract.Destination) bool {
	for _, t := range e.opts.Targets {
		parsed, ok := ParseTarget(t)
		if !ok {
			continue
		}
		if parsed.Kind == dst.Kind && parsed.Port == dst.Port && parsed.Host == dst.Host && parsed.Addr == dst.Addr && parsed.TLS == dst.TLS {
			return true
		}
	}
	return false
}

// ParseTarget converts a configured egress target to a Destination without
// resolving it. Accepted forms are:
//
//	host:port          read the first downlink byte (banner-style targets)
//	tcp://host:port    the same read, stated explicitly
//	tls://host:port    complete a TLS handshake with SNI set to host
//
// An unknown scheme is rejected rather than silently treated as a hostname.
func ParseTarget(raw string) (contract.Destination, bool) {
	raw = strings.TrimSpace(raw)
	useTLS := false
	if i := strings.Index(raw, "://"); i >= 0 {
		switch strings.ToLower(raw[:i]) {
		case "tcp":
			useTLS = false
		case "tls":
			useTLS = true
		default:
			return contract.Destination{}, false
		}
		raw = raw[i+3:]
	}
	host, portRaw, err := net.SplitHostPort(raw)
	if err != nil {
		return contract.Destination{}, false
	}
	port, err := strconv.ParseUint(portRaw, 10, 16)
	if err != nil || port == 0 {
		return contract.Destination{}, false
	}
	host = strings.Trim(host, "[]")
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if !ip.IsValid() || ip.IsUnspecified() {
			return contract.Destination{}, false
		}
		return contract.Destination{Kind: contract.DestIP, Addr: ip, Port: uint16(port), TLS: useTLS}, true
	}
	if host == "" || strings.ContainsAny(host, " /@?#\t\r\n") {
		return contract.Destination{}, false
	}
	return contract.Destination{Kind: contract.DestDomain, Host: strings.ToLower(host), Port: uint16(port), TLS: useTLS}, true
}
