package diagnostics

import (
	"context"
	"time"

	"routelatch/internal/contract"
)

// probePlan runs the bounded independent check for one destination: TCP first,
// then, for a hostname on port 443 that accepted TCP, a TLS handshake with SNI
// and full verification. An IP literal never gets a TLS probe, so its evidence
// is labelled as the TCP stage only. No application byte is sent and the
// failed request is never replayed (D09, §6.1).
//
// The third result is true only when every probe in the plan completed with
// OutcomeSuccess and produced no evidence. An ineligible probe outcome (for
// example a TLS verification failure) is not clean (D81).
func (m *Manager) probePlan(ctx context.Context, dst contract.Destination, trigger contract.ProbeTrigger) ([]contract.ProbeResult, *contract.Evidence, bool, error) {
	if m.opts.Prober == nil {
		return nil, nil, false, ErrNoProber
	}
	var results []contract.ProbeResult
	tcp, err := m.opts.Prober.Run(ctx, contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Destination: dst,
		Trigger: trigger, PolicyVersion: m.policyVersion(),
	})
	if err != nil {
		return results, nil, false, err
	}
	results = append(results, tcp)
	if ev, ok := evidenceFor(dst, tcp, m.opts.Clock); ok {
		return results, &ev, false, nil
	}
	if dst.Kind != contract.DestDomain || dst.Port != 443 {
		return results, nil, tcp.Outcome == contract.OutcomeSuccess, nil
	}
	if tcp.Outcome != contract.OutcomeSuccess {
		return results, nil, false, nil
	}

	tlsResult, err := m.opts.Prober.Run(ctx, contract.ProbeRequest{
		Kind: contract.ProbeDirectTLS, Destination: dst,
		Trigger: trigger, PolicyVersion: m.policyVersion(),
	})
	if err != nil {
		return results, nil, false, err
	}
	results = append(results, tlsResult)
	if ev, ok := evidenceFor(dst, tlsResult, m.opts.Clock); ok {
		return results, &ev, false, nil
	}
	return results, nil, tlsResult.Outcome == contract.OutcomeSuccess, nil
}

func (m *Manager) policyVersion() contract.PolicyVersion {
	if m.opts.PolicyVersion == nil {
		return 0
	}
	return m.opts.PolicyVersion()
}

// evidenceFor is the only place a probe result becomes evidence. A probe that
// merely proved TCP (a successful connection) produces nothing; a TLS
// verification failure is refused by the eligibility matrix.
func evidenceFor(dst contract.Destination, r contract.ProbeResult, clock func() time.Time) (contract.Evidence, bool) {
	if !r.Eligible {
		return contract.Evidence{}, false
	}
	if r.Kind != contract.ProbeDirectTCP && r.Kind != contract.ProbeDirectTLS {
		return contract.Evidence{}, false
	}
	var kind contract.EvidenceKind
	switch r.Failure {
	case contract.ConnectRefused:
		if r.Outcome != contract.OutcomeRefused {
			return contract.Evidence{}, false
		}
		kind = contract.EvidenceDirectRefused
	case contract.Timeout:
		if r.Outcome != contract.OutcomeTimeout {
			return contract.Evidence{}, false
		}
		kind = contract.EvidenceDirectTimeout
	case contract.DNSFailure:
		if r.Outcome != contract.OutcomeDNSFailure {
			return contract.Evidence{}, false
		}
		kind = contract.EvidenceDirectDNS
	default:
		return contract.Evidence{}, false
	}
	addr := address(dst)
	if addr == "" {
		return contract.Evidence{}, false
	}
	at := r.StartedAt
	if at.IsZero() && clock != nil {
		at = clock()
	}
	return contract.Evidence{
		Kind:      kind,
		At:        at.UTC(),
		Address:   addr,
		ProbeKind: r.Kind,
		Outcome:   r.Outcome,
	}, true
}

// noteFor describes the stage in controlled text. It never includes a URL,
// header, query, body, cookie or anything from the original request.
func noteFor(dst contract.Destination, ev contract.Evidence) string {
	var note string
	switch {
	case ev.Kind == contract.EvidenceObservedDirectTimeout:
		note = "repeated observed direct timeout; independent probe did not reproduce the failure"
	case ev.Kind == contract.EvidenceDirectHTTPForbidden:
		note = "direct HTTP probe returned HTTP " + httpStatusText(ev.HTTPStatus) +
			"; independent pool HTTP probe returned an accessible response"
	case ev.Kind == contract.EvidenceDirectTLSBlocked:
		note = "direct TLS handshake (SNI, full certificate verification) was interrupted by a transport timeout, close, reset or premature EOF before completion; independent pool HTTP probe returned an accessible response"
	case ev.ProbeKind == contract.ProbeDirectTLS && ev.Kind == contract.EvidenceDirectTimeout:
		note = "direct TLS probe (SNI, full certificate verification) did not complete within the probe deadline"
	case ev.ProbeKind == contract.ProbeDirectTLS:
		note = "direct TLS (SNI, full certificate verification) probe reproduced " + string(ev.Kind)
	default:
		note = "direct TCP probe reproduced " + string(ev.Kind)
	}
	if dst.Kind == contract.DestIP {
		note += "; IP literal: evidence covers the TCP stage only"
	}
	return note
}

func httpStatusText(status int) string {
	switch status {
	case 403:
		return "403"
	case 451:
		return "451"
	default:
		return "blocked"
	}
}
