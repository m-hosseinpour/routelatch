package diagnostics

import (
	"context"

	"routelatch/internal/contract"
)

// SubmitDirectHTTPS queues the D85/D86 observation trigger for one unapproved
// direct HTTPS hostname. It is not evidence by itself: the worker runs the
// bounded direct HTTP probe and, only on a verified 403/451 or a TLS-stage
// transport close (tls_blocked, D86), the read-only pool confirmation probe.
// It never accepts an IP literal, pool endpoint, approved destination, bypass
// destination, non-443 port or a mode other than targeted.
func (m *Manager) SubmitDirectHTTPS(ctx context.Context, dst contract.Destination) (SubmitResult, error) {
	ok, reason := m.evaluateHTTPS(ctx, dst)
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
	key := httpsTargetKey(dst)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return SubmitResult{}, ErrClosed
	}
	if !m.enabledLocked() {
		return SubmitResult{Reason: ReasonDisabled}, nil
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
		dst: dst, key: key, https: true, auto: true, ctx: probeCtx, cancel: cancel,
	})
	m.cond.Signal()
	return SubmitResult{Accepted: true, DroppedOldest: dropped}, nil
}

// evaluateHTTPS applies the D85 observation trigger gate without side effects.
func (m *Manager) evaluateHTTPS(ctx context.Context, dst contract.Destination) (bool, string) {
	if !validTarget(dst) {
		return false, ReasonInvalidTarget
	}
	if dst.Kind != contract.DestDomain || dst.Port != 443 {
		return false, ReasonHTTPSUnsupported
	}
	switch m.mode() {
	case contract.ModeStopped:
		return false, ReasonStopped
	case contract.ModeDirectAll:
		return false, ReasonAllDirect
	case contract.ModeProxyAll:
		return false, ReasonAllProxy
	}
	if m.opts.Router != nil {
		dec, err := m.opts.Router.Decide(ctx, dst)
		if err != nil {
			return false, ReasonRouterUnavailable
		}
		if dec.Route != contract.RouteDirect {
			return false, ReasonAlreadyRouted
		}
		if dec.Class != contract.ClassOther {
			return false, ReasonNotEligibleClass
		}
	}
	if m.isPoolEndpoint(dst) {
		return false, ReasonPoolEndpoint
	}
	if m.isPermanentlyRejected(dst) {
		return false, ReasonPermanentlyRejected
	}
	return true, ""
}

// probeHTTPPlan runs the bounded D85/D86 direct HTTP probe plan: a verified
// direct HTTP probe, then the read-only pool HTTP confirmation when the direct
// result is a 403/451 or a TLS-stage transport interruption (D86). The clean
// flag reports whether the direct HTTP probe completed with a non-forbidden
// success; candidates become evidence only after the pool confirmation. The
// returned policy version is the version used for both stages, so the manual
// caller can revalidate it immediately before recording evidence. No request
// material is sent.
func (m *Manager) probeHTTPPlan(ctx context.Context, dst contract.Destination, trigger contract.ProbeTrigger) ([]contract.ProbeResult, *contract.Evidence, bool, contract.PolicyVersion, error) {
	if m.opts.Prober == nil {
		return nil, nil, false, 0, ErrNoProber
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, false, 0, err
	}
	// Capture the policy version before eligibility, then require it to still
	// be current after the check. A concurrent commit must not let an old
	// eligibility decision start a probe under the new policy version.
	version := m.policyVersion()
	if ok, _ := m.evaluateHTTPS(ctx, dst); !ok || m.policyVersion() != version {
		return nil, nil, false, version, nil
	}
	var results []contract.ProbeResult
	direct, err := m.opts.Prober.Run(ctx, contract.ProbeRequest{
		Kind: contract.ProbeDirectHTTP, Destination: dst,
		Trigger: trigger, PolicyVersion: version,
	})
	if err != nil {
		return results, nil, false, version, err
	}
	results = append(results, direct)
	if err := ctx.Err(); err != nil {
		return results, nil, false, version, err
	}
	directForbidden := direct.Eligible &&
		direct.Outcome == contract.OutcomeForbidden &&
		(direct.HTTPStatus == 403 || direct.HTTPStatus == 451)
	directTLSBlocked := directTLSBlockedResult(direct)
	if directForbidden || directTLSBlocked {
		poolResult, executed, confirmed, err := m.confirmPoolHTTP(ctx, dst, version, trigger)
		if executed {
			results = append(results, poolResult)
		}
		if err != nil {
			return results, nil, false, version, err
		}
		if !confirmed {
			return results, nil, false, version, nil
		}
		at := direct.StartedAt
		if at.IsZero() {
			at = m.now()
		}
		ev := contract.Evidence{
			Kind:      contract.EvidenceDirectTLSBlocked,
			At:        at.UTC(),
			Address:   address(dst),
			ProbeKind: contract.ProbeDirectHTTP,
			Outcome:   contract.OutcomeTLSBlocked,
		}
		if directForbidden {
			ev.Kind = contract.EvidenceDirectHTTPForbidden
			ev.Outcome = contract.OutcomeForbidden
			ev.HTTPStatus = direct.HTTPStatus
		}
		return results, &ev, false, version, nil
	}
	clean := direct.Outcome == contract.OutcomeSuccess
	if clean {
		ok := m.httpsEligible(ctx, dst)
		if err := ctx.Err(); err != nil {
			return results, nil, false, version, err
		}
		if !ok || m.policyVersion() != version {
			clean = false
		}
	}
	return results, nil, clean, version, nil
}

// confirmPoolHTTP runs the D86/D85 read-only pool HTTP confirmation with the
// captured policy version. It never changes selection/health/ranking and
// returns confirmed only for a verified TLS plus HTTP status other than
// 403/451. executed reports that result came from a completed Prober.Run call
// (for attempt reporting even when ctx was canceled immediately afterwards).
func (m *Manager) confirmPoolHTTP(ctx context.Context, dst contract.Destination, version contract.PolicyVersion, trigger contract.ProbeTrigger) (result contract.ProbeResult, executed, confirmed bool, err error) {
	if err := ctx.Err(); err != nil {
		return contract.ProbeResult{}, false, false, err
	}
	ok := m.httpsEligible(ctx, dst)
	if err := ctx.Err(); err != nil {
		return contract.ProbeResult{}, false, false, err
	}
	if !ok || m.policyVersion() != version {
		return contract.ProbeResult{}, false, false, nil
	}
	poolResult, err := m.opts.Prober.Run(ctx, contract.ProbeRequest{
		Kind: contract.ProbePoolHTTP, Destination: dst,
		Trigger: trigger, PolicyVersion: version,
	})
	if err != nil {
		return contract.ProbeResult{}, false, false, err
	}
	if err := ctx.Err(); err != nil {
		return poolResult, true, false, err
	}
	if poolResult.Outcome != contract.OutcomeAccessible ||
		poolResult.HTTPStatus == 0 ||
		poolResult.HTTPStatus == 403 || poolResult.HTTPStatus == 451 {
		return poolResult, true, false, nil
	}
	ok = m.httpsEligible(ctx, dst)
	if err := ctx.Err(); err != nil {
		return poolResult, true, false, err
	}
	if !ok || m.policyVersion() != version {
		return poolResult, true, false, nil
	}
	return poolResult, true, true, nil
}

func directTLSBlockedResult(r contract.ProbeResult) bool {
	return (r.Kind == contract.ProbeDirectHTTP || r.Kind == contract.ProbeDirectTLS) &&
		r.Outcome == contract.OutcomeTLSBlocked && r.HTTPStatus == 0
}

func directTLSBlockedFromResults(results []contract.ProbeResult) (contract.ProbeResult, bool) {
	for i := len(results) - 1; i >= 0; i-- {
		if results[i].Kind == contract.ProbeDirectTLS && directTLSBlockedResult(results[i]) {
			return results[i], true
		}
	}
	return contract.ProbeResult{}, false
}

func needsHTTPSRevalidation(kind contract.EvidenceKind) bool {
	return kind == contract.EvidenceDirectHTTPForbidden ||
		kind == contract.EvidenceDirectTLSBlocked
}

func (m *Manager) httpsEligible(ctx context.Context, dst contract.Destination) bool {
	ok, _ := m.evaluateHTTPS(ctx, dst)
	return ok
}

// HTTPRedirectAllowed re-applies the D85/D86 destination gate to a redirect
// target before the fixed HTTP probe follows it. It never changes policy or
// starts work; the in-probe recheck uses the same matrix as the initial trigger.
func (m *Manager) HTTPRedirectAllowed(ctx context.Context, dst contract.Destination) bool {
	ok, _ := m.evaluateHTTPS(ctx, dst)
	return ok
}

// manualHTTPNotAccessible reports a direct 403/451 or D86 TLS transport
// interruption whose pool confirmation ran but was not an accessible HTTP
// response. It is used only to expose the stable diagnose/recheck refusal
// reason; a stage skipped before the pool probe (for example because the
// policy changed) is not reported as a pool refusal.
func manualHTTPNotAccessible(results []contract.ProbeResult) bool {
	directCandidate := false
	poolProbed := false
	poolAccessible := false
	for _, r := range results {
		switch r.Kind {
		case contract.ProbeDirectHTTP:
			if r.Outcome == contract.OutcomeForbidden &&
				(r.HTTPStatus == 403 || r.HTTPStatus == 451) {
				directCandidate = true
			}
			if directTLSBlockedResult(r) {
				directCandidate = true
			}
		case contract.ProbeDirectTLS:
			if directTLSBlockedResult(r) {
				directCandidate = true
			}
		case contract.ProbePoolHTTP:
			poolProbed = true
			if r.Outcome == contract.OutcomeAccessible &&
				r.HTTPStatus != 0 && r.HTTPStatus != 403 && r.HTTPStatus != 451 {
				poolAccessible = true
			}
		}
	}
	return directCandidate && poolProbed && !poolAccessible
}

// httpsTargetKey namespaces the D85 observation job separately from the
// D61/D81 failure job. Both share the one diagnostic worker and bounded queue,
// but an immediate TLS-record trigger must not suppress a later stall
// reproduction or its observation-ledger clean state through the failure
// job's cooldown, and the HTTP job itself never feeds that ledger.
func httpsTargetKey(dst contract.Destination) string {
	return "https|" + targetKey(dst)
}
