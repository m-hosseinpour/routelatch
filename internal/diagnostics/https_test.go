package diagnostics

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func directHTTPSResult(req contract.ProbeRequest, outcome contract.ProbeOutcome, status int) contract.ProbeResult {
	return contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: time.Now(), Outcome: outcome, HTTPStatus: status,
		Eligible: req.Kind == contract.ProbeDirectHTTP && outcome == contract.OutcomeForbidden &&
			(status == 403 || status == 451),
	}
}

func TestDirectHTTPSProposalRequiresPoolConfirmation(t *testing.T) {
	t.Run("403 confirmed 200", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			t.Fatalf("unexpected probe kind %s", req.Kind)
			return contract.ProbeResult{}, nil
		}
		dst := hostPort(t, "blocked.example.com:443")
		res, err := h.m.SubmitDirectHTTPS(context.Background(), dst)
		if err != nil || !res.Accepted {
			t.Fatalf("submit = %#v err=%v", res, err)
		}
		waitFor(t, "403 proposal", func() bool { return h.store.count() == 1 })
		reqs := h.prober.requests()
		if len(reqs) != 2 || reqs[0].Kind != contract.ProbeDirectHTTP || reqs[1].Kind != contract.ProbePoolHTTP {
			t.Fatalf("probe requests = %#v, want direct_http then pool_http", reqs)
		}
		if reqs[0].Destination != dst || reqs[1].Destination != dst ||
			reqs[1].Exit != "" || reqs[0].Trigger != contract.TriggerFailure {
			t.Fatalf("probe requests = %#v", reqs)
		}
		p := h.store.all()[0]
		if len(p.Evidence) != 1 {
			t.Fatalf("evidence = %#v", p.Evidence)
		}
		ev := p.Evidence[0]
		if ev.Kind != contract.EvidenceDirectHTTPForbidden || ev.ProbeKind != contract.ProbeDirectHTTP ||
			ev.Outcome != contract.OutcomeForbidden || ev.HTTPStatus != 403 ||
			ev.Address != "blocked.example.com:443" {
			t.Fatalf("evidence = %#v", ev)
		}
		if !strings.Contains(p.Note, "HTTP 403") || !strings.Contains(p.Note, "pool HTTP probe returned an accessible response") {
			t.Fatalf("note = %q", p.Note)
		}
	})
	t.Run("451 confirmed 404", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return directHTTPSResult(req, contract.OutcomeForbidden, 451), nil
			}
			return directHTTPSResult(req, contract.OutcomeAccessible, 404), nil
		}
		res, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "legal.example.com:443"))
		if err != nil || !res.Accepted {
			t.Fatalf("submit = %#v err=%v", res, err)
		}
		waitFor(t, "451 proposal", func() bool { return h.store.count() == 1 })
		ev := h.store.all()[0].Evidence[0]
		if ev.HTTPStatus != 451 || ev.Kind != contract.EvidenceDirectHTTPForbidden {
			t.Fatalf("evidence = %#v", ev)
		}
	})
	t.Run("pool blocked creates no proposal", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "poolblocked.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 2
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("pool-blocked HTTPS probe produced %d proposals", got)
		}
	})
	t.Run("direct 200 no pool probe", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			return directHTTPSResult(req, contract.OutcomeSuccess, 200), nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "ok.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("direct HTTP 200 produced %d proposals", got)
		}
	})
}

func TestDirectHTTPSFirstObservationNoRetry(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectHTTP {
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		}
		return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "first.example.com:443")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "proposal", func() bool { return h.store.count() == 1 })
	s := h.m.Stats()
	if s.Queued != 0 || s.InFlight != 0 {
		t.Fatalf("stats after first observation = %#v", s)
	}
	if reqs := h.prober.requests(); len(reqs) != 2 {
		t.Fatalf("first observation ran %d probes, want one direct + one pool", len(reqs))
	}
}

func TestDirectHTTPSEligibilityMatrix(t *testing.T) {
	ctx := context.Background()
	t.Run("shape and pool endpoint", func(t *testing.T) {
		h := newHarness(t)
		if ok, reason := h.m.evaluateHTTPS(ctx, hostPort(t, "example.com:8443")); ok || reason != ReasonHTTPSUnsupported {
			t.Fatalf("port 8443 = ok=%v reason=%q", ok, reason)
		}
		if ok, reason := h.m.evaluateHTTPS(ctx, hostPort(t, "192.0.2.7:443")); ok || reason != ReasonHTTPSUnsupported {
			t.Fatalf("IP literal = ok=%v reason=%q", ok, reason)
		}
		if ok, reason := h.m.evaluateHTTPS(ctx, contract.Destination{Kind: contract.DestCIDR}); ok || reason != ReasonInvalidTarget {
			t.Fatalf("CIDR = ok=%v reason=%q", ok, reason)
		}
		h.m.opts.IsPoolEndpoint = func(dst contract.Destination) bool { return dst.Host == "pool.example.com" }
		if ok, reason := h.m.evaluateHTTPS(ctx, hostPort(t, "pool.example.com:443")); ok || reason != ReasonPoolEndpoint {
			t.Fatalf("pool endpoint = ok=%v reason=%q", ok, reason)
		}
	})
	t.Run("modes and router", func(t *testing.T) {
		dst := hostPort(t, "example.com:443")
		h := newHarness(t)
		*h.mode = contract.ModeStopped
		if ok, reason := h.m.evaluateHTTPS(ctx, dst); ok || reason != ReasonStopped {
			t.Fatalf("stopped = ok=%v reason=%q", ok, reason)
		}
		*h.mode = contract.ModeDirectAll
		if ok, reason := h.m.evaluateHTTPS(ctx, dst); ok || reason != ReasonAllDirect {
			t.Fatalf("all-direct = ok=%v reason=%q", ok, reason)
		}
		*h.mode = contract.ModeProxyAll
		if ok, reason := h.m.evaluateHTTPS(ctx, dst); ok || reason != ReasonAllProxy {
			t.Fatalf("all-proxy = ok=%v reason=%q", ok, reason)
		}
		*h.mode = contract.ModeTargeted
		h.router.dec = contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassOther, Route: contract.RoutePool, PolicyVersion: 1}
		if ok, reason := h.m.evaluateHTTPS(ctx, dst); ok || reason != ReasonAlreadyRouted {
			t.Fatalf("routed = ok=%v reason=%q", ok, reason)
		}
		for _, class := range []contract.DestClass{contract.ClassApproved, contract.ClassBypass, contract.ClassLocal, contract.ClassLAN} {
			h.router.dec = contract.Decision{Mode: contract.ModeTargeted, Class: class, Route: contract.RouteDirect, PolicyVersion: 1}
			if ok, reason := h.m.evaluateHTTPS(ctx, dst); ok || reason != ReasonNotEligibleClass {
				t.Fatalf("class %s = ok=%v reason=%q", class, ok, reason)
			}
		}
	})
	t.Run("disabled starts no probe", func(t *testing.T) {
		h := newHarness(t)
		h.cfg.Enabled = false
		res, err := h.m.SubmitDirectHTTPS(ctx, hostPort(t, "example.com:443"))
		if err != nil || res.Accepted || res.Reason != ReasonDisabled {
			t.Fatalf("disabled submit = %#v err=%v", res, err)
		}
		if got := h.prober.callCount(); got != 0 {
			t.Fatalf("disabled HTTPS trigger started %d probes", got)
		}
	})
}

func TestDirectHTTPSManualDiagnoseAndRecheck(t *testing.T) {
	t.Run("confirmed proposal", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTCP, contract.ProbeDirectTLS:
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			case contract.ProbeDirectHTTP:
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			default:
				t.Fatalf("unexpected probe kind %s", req.Kind)
			}
			return contract.ProbeResult{}, nil
		}
		dst := hostPort(t, "manual.example.com:443")
		res, err := h.m.Diagnose(context.Background(), dst)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Eligible || res.ProposalID == "" || res.Reason != "" || len(res.Attempts) != 4 {
			t.Fatalf("diagnose = %#v", res)
		}
		wantKinds := []contract.ProbeKind{
			contract.ProbeDirectTCP, contract.ProbeDirectTLS,
			contract.ProbeDirectHTTP, contract.ProbePoolHTTP,
		}
		for i, want := range wantKinds {
			if res.Attempts[i].Kind != want {
				t.Fatalf("attempt %d = %+v, want kind %s", i, res.Attempts[i], want)
			}
		}
		if res.Attempts[2].HTTPStatus != 403 || res.Attempts[3].HTTPStatus != 200 {
			t.Fatalf("attempts = %#v", res.Attempts)
		}
		p := h.store.all()[0]
		if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceDirectHTTPForbidden ||
			p.Evidence[0].HTTPStatus != 403 {
			t.Fatalf("evidence = %#v", p.Evidence)
		}

		h.clock.advance(contract.ProbeCooldownBase + time.Second)
		again, err := h.m.Recheck(context.Background(), res.ProposalID)
		if err != nil {
			t.Fatal(err)
		}
		if !again.Eligible || !again.EvidenceAdded || len(again.Attempts) != 4 {
			t.Fatalf("recheck = %#v", again)
		}
		if got := len(again.Proposal.Evidence); got != 2 {
			t.Fatalf("recheck evidence count = %d, want 2", got)
		}
	})
	t.Run("pool not accessible gives stable reason", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTCP, contract.ProbeDirectTLS:
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			case contract.ProbeDirectHTTP:
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			return contract.ProbeResult{}, nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "blocked.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.ProposalID != "" || res.Reason != ReasonPoolNotAccessible || len(res.Attempts) != 4 {
			t.Fatalf("diagnose = %#v", res)
		}
		if got := h.store.count(); got != 0 {
			t.Fatalf("unconfirmed HTTP block produced %d proposals", got)
		}
	})
	t.Run("approved or bypassed destination skips HTTP probe", func(t *testing.T) {
		for _, class := range []contract.DestClass{contract.ClassApproved, contract.ClassBypass} {
			h := newHarness(t)
			h.router.dec = contract.Decision{
				Mode: contract.ModeTargeted, Class: class, Route: contract.RouteDirect, PolicyVersion: 1,
			}
			h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
				if req.Kind == contract.ProbeDirectHTTP || req.Kind == contract.ProbePoolHTTP {
					t.Fatalf("class %s ran HTTP probe %s", class, req.Kind)
				}
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			}
			res, err := h.m.Diagnose(context.Background(), hostPort(t, "existing.example.com:443"))
			if err != nil {
				t.Fatal(err)
			}
			if res.Eligible || len(res.Attempts) != 2 {
				t.Fatalf("class %s diagnose=%#v, want only TCP/TLS attempts", class, res)
			}
		}
	})
	t.Run("direct non-forbidden has no pool attempt", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return directHTTPSResult(req, contract.OutcomeSuccess, 200), nil
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "open.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 3 {
			t.Fatalf("diagnose = %#v", res)
		}
		for _, a := range res.Attempts {
			if a.Kind == contract.ProbePoolHTTP {
				t.Fatalf("non-forbidden diagnose ran a pool HTTP probe: %#v", res.Attempts)
			}
		}
	})
}

func TestDirectHTTPSModeChangeBeforePoolConfirmation(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	release := make(chan struct{})
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectHTTP {
			close(started)
		}
		<-release
		if req.Kind == contract.ProbePoolHTTP {
			t.Fatal("a mode change still ran the pool confirmation probe")
		}
		return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "late-mode.example.com:443")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("direct HTTP probe did not start")
	}
	*h.mode = contract.ModeDirectAll
	close(release)
	waitFor(t, "idle", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
	})
	if got := h.store.count(); got != 0 {
		t.Fatalf("mode-changed HTTP trigger produced %d proposals", got)
	}
}

func TestDirectHTTPSManualStageGating(t *testing.T) {
	t.Run("mode change during transport skips HTTP stages", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectTLS {
				*h.mode = contract.ModeDirectAll
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			}
			if req.Kind == contract.ProbeDirectHTTP || req.Kind == contract.ProbePoolHTTP {
				t.Fatalf("mode change still ran %s", req.Kind)
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "during-transport.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 2 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d, want only TCP/TLS attempts without evidence", res, h.store.count())
		}
	})
	t.Run("mode change during direct HTTP skips pool", func(t *testing.T) {
		h := newHarness(t)
		started := make(chan struct{})
		release := make(chan struct{})
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				close(started)
				<-release
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("a manual mode change still ran pool_http")
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		done := make(chan DiagnoseResult, 1)
		errs := make(chan error, 1)
		go func() {
			res, err := h.m.Diagnose(context.Background(), hostPort(t, "manual-mode.example.com:443"))
			done <- res
			errs <- err
			_ = res
		}()
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("direct HTTP did not start")
		}
		*h.mode = contract.ModeDirectAll
		close(release)
		res := <-done
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 3 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d, want no pool/evidence/reason", res, h.store.count())
		}
	})
	t.Run("policy version change during direct HTTP skips pool", func(t *testing.T) {
		h := newHarness(t)
		version := contract.PolicyVersion(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return version }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				version = 2
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("a policy change still ran pool_http with a refreshed version")
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "manual-version.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 3 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d, want no pool/evidence after version change", res, h.store.count())
		}
	})
	t.Run("policy version change during pool drops accessible result", func(t *testing.T) {
		h := newHarness(t)
		version := contract.PolicyVersion(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return version }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectHTTP:
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			case contract.ProbePoolHTTP:
				version = 2
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "pool-version.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 4 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d, want accessible pool result discarded after version change", res, h.store.count())
		}
	})
	t.Run("automatic policy version change skips pool", func(t *testing.T) {
		h := newHarness(t)
		version := contract.PolicyVersion(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return version }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				version = 2
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("automatic policy change still ran pool_http")
			}
			return contract.ProbeResult{}, nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "auto-version.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("policy-changed automatic HTTP trigger produced %d proposals", got)
		}
	})
}

func TestDirectHTTPSCancelOnPolicyChange(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	var calls atomic.Int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		n := calls.Add(1)
		if req.Kind == contract.ProbeDirectHTTP && n == 1 {
			close(started)
			<-ctx.Done()
			return contract.ProbeResult{}, ctx.Err()
		}
		return directHTTPSResult(req, contract.OutcomeTimeout, 0), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "cancel-auto.example.com:443")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("HTTP probe did not start")
	}
	if canceled := h.m.CancelOnPolicyChange(); canceled != 1 {
		t.Fatalf("CancelOnPolicyChange canceled %d work item(s), want the in-flight HTTP job", canceled)
	}
	waitFor(t, "idle after cancel", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0
	})
	if h.prober.callCount() != 1 || h.store.count() != 0 {
		t.Fatalf("canceled HTTP job calls=%d proposals=%d, want 1/0", h.prober.callCount(), h.store.count())
	}
	// Without advancing the clock, the canceled job released its destination
	// cooldown, so the same destination is accepted immediately.
	res, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "cancel-auto.example.com:443"))
	if err != nil || !res.Accepted || res.Duplicate || res.Reason != "" {
		t.Fatalf("resubmit after cancel = %#v err=%v, want accepted fresh job", res, err)
	}
	waitFor(t, "idle after resubmit", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && calls.Load() == 2
	})
	if h.store.count() != 0 {
		t.Fatalf("resubmitted timeout job produced %d proposals", h.store.count())
	}
}

func TestDirectHTTPSCancelQueuedOnPolicyChange(t *testing.T) {
	h := newHarness(t)
	firstStarted := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectHTTP && req.Destination.Host == "running.example.com" {
			close(firstStarted)
			<-ctx.Done()
			return contract.ProbeResult{}, ctx.Err()
		}
		if req.Destination.Host == "queued.example.com" {
			t.Fatal("a queued D85 job ran after policy-change cancellation")
		}
		return directHTTPSResult(req, contract.OutcomeTimeout, 0), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "running.example.com:443")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first HTTP probe did not start")
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "queued.example.com:443")); err != nil {
		t.Fatal(err)
	}
	if s := h.m.Stats(); s.Queued != 1 || s.InFlight != 1 {
		t.Fatalf("stats before cancel = %+v, want one queued and one in flight", s)
	}
	if canceled := h.m.CancelOnPolicyChange(); canceled != 2 {
		t.Fatalf("CancelOnPolicyChange canceled %d work item(s), want queued and in-flight jobs", canceled)
	}
	waitFor(t, "idle after cancel", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0
	})
	if h.prober.callCount() != 1 || h.store.count() != 0 {
		t.Fatalf("canceled queue calls=%d proposals=%d, want 1/0", h.prober.callCount(), h.store.count())
	}
}

func TestDirectHTTPSManualJobCanceledOnPolicyChange(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectTCP {
			close(started)
			<-ctx.Done()
			return contract.ProbeResult{}, ctx.Err()
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	dst := hostPort(t, "manual-cancel.example.com:443")
	done := make(chan error, 1)
	go func() {
		_, err := h.m.Diagnose(context.Background(), dst)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("manual diagnose did not start")
	}
	if canceled := h.m.CancelOnPolicyChange(); canceled != 1 {
		t.Fatalf("CancelOnPolicyChange canceled %d work item(s), want the manual job", canceled)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("manual diagnose error=%v, want canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("manual diagnose did not stop after policy-change cancellation")
	}
	key := targetKey(dst)
	manualKey := manualProbeKey(dst)
	h.m.mu.Lock()
	_, inflight := h.m.inflight[key]
	_, cooldown := h.m.lastProbe[manualKey]
	h.m.mu.Unlock()
	if inflight || cooldown {
		t.Fatalf("canceled manual job left inflight=%v cooldown=%v", inflight, cooldown)
	}
}

func TestDirectHTTPSCancelOnClose(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		close(started)
		<-ctx.Done()
		return contract.ProbeResult{}, ctx.Err()
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "close.example.com:443")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("HTTP probe did not start")
	}
	h.m.Close(context.Background())
	if h.store.count() != 0 || h.prober.callCount() != 1 {
		t.Fatalf("closed manager calls=%d proposals=%d, want 1/0", h.prober.callCount(), h.store.count())
	}
}

func TestDirectHTTPSLastProbeMapIsPruned(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectHTTP {
			return directHTTPSResult(req, contract.OutcomeSuccess, 200), nil
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	first := hostPort(t, "first-visited.example.com:443")
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first clean HTTP job", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
	})
	firstKey := httpsTargetKey(first)
	h.m.mu.Lock()
	_, kept := h.m.lastProbe[firstKey]
	h.m.mu.Unlock()
	if !kept {
		t.Fatalf("lastProbe missing first destination %q", firstKey)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	second := hostPort(t, "second-visited.example.com:443")
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second clean HTTP job", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 2
	})
	h.m.mu.Lock()
	_, stale := h.m.lastProbe[firstKey]
	size := len(h.m.lastProbe)
	h.m.mu.Unlock()
	if stale || size != 1 {
		t.Fatalf("lastProbe prune kept stale=%v size=%d, want stale removed and one current entry", stale, size)
	}
}

type versionRaceRouter struct {
	dec    contract.Decision
	calls  atomic.Int32
	onCall func(int)
}

func (r *versionRaceRouter) Decide(context.Context, contract.Destination) (contract.Decision, error) {
	n := int(r.calls.Add(1))
	if r.onCall != nil {
		r.onCall(n)
	}
	return r.dec, nil
}

func (r *versionRaceRouter) PolicyVersion() contract.PolicyVersion { return r.dec.PolicyVersion }

// TestDirectHTTPSPolicyVersionCapturedBeforeEligibility pins the ordering
// guard: if a policy commit lands between eligibility evaluation and the old
// post-evaluation version capture, the plan must not start a direct probe.
func TestDirectHTTPSLastProbeMapIsCappedAndPrunedOnDisable(t *testing.T) {
	h := newHarness(t)
	now := h.m.now()
	h.m.mu.Lock()
	for i := 0; i < maxCooldownEntries+20; i++ {
		h.m.lastProbe[strconv.Itoa(i)] = now
	}
	h.m.noteLastProbeLocked("new", now)
	size := len(h.m.lastProbe)
	_, present := h.m.lastProbe["new"]
	h.m.mu.Unlock()
	if size != maxCooldownEntries || !present {
		t.Fatalf("lastProbe cap size=%d present=%v, want size=%d and new entry retained",
			size, present, maxCooldownEntries)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	h.m.Disable(context.Background())
	h.m.mu.Lock()
	size = len(h.m.lastProbe)
	h.m.mu.Unlock()
	if size != 0 {
		t.Fatalf("Disable left %d expired cooldown entries, want 0", size)
	}
}

func TestDirectHTTPSPolicyVersionCapturedBeforeEligibility(t *testing.T) {
	h := newHarness(t)
	var version atomic.Int32
	version.Store(1)
	h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
	dec := h.router.dec
	dec.PolicyVersion = 1
	router := &versionRaceRouter{dec: dec}
	// SubmitDirectHTTPS evaluates once, the worker re-evaluates once, and the
	// D85 plan's own evaluation is the third call. Mutating on that call
	// simulates a policy commit between capture and the eligibility result.
	router.onCall = func(n int) {
		if n == 3 {
			version.Store(2)
		}
	}
	h.m.opts.Router = router
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "capture-race.example.com:443")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after capture race", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && router.calls.Load() >= 3
	})
	if h.prober.callCount() != 0 || h.store.count() != 0 {
		t.Fatalf("stale eligibility started probes=%d proposals=%d, want none",
			h.prober.callCount(), h.store.count())
	}
}

func TestDirectHTTPSManualCanceledOutcomeBecomesError(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectTCP {
			// The real probe engine returns an ordinary canceled result with a
			// nil error when its context is canceled during measurement.
			h.m.CancelOnPolicyChange()
			return directHTTPSResult(req, contract.OutcomeCanceled, 0), nil
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	dst := hostPort(t, "manual-canceled-result.example.com:443")
	_, err := h.m.Diagnose(context.Background(), dst)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("manual canceled result error=%v, want context.Canceled", err)
	}
	if h.store.count() != 0 {
		t.Fatalf("canceled manual probe produced %d proposals", h.store.count())
	}
	key := targetKey(dst)
	manualKey := manualProbeKey(dst)
	h.m.mu.Lock()
	_, inflight := h.m.inflight[key]
	_, cooldown := h.m.lastProbe[manualKey]
	h.m.mu.Unlock()
	if inflight || cooldown {
		t.Fatalf("canceled manual probe left inflight=%v cooldown=%v", inflight, cooldown)
	}
}

// TestDirectHTTPSFinalEligibilityRevalidatesVersion pins the final ordering:
// a policy commit during the last eligibility evaluation must not let stale
// accessible evidence be returned or recorded.
func TestDirectHTTPSFinalEligibilityRevalidatesVersion(t *testing.T) {
	h := newHarness(t)
	var version atomic.Int32
	version.Store(1)
	h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
	dec := h.router.dec
	dec.PolicyVersion = 1
	router := &versionRaceRouter{dec: dec}
	// Calls: Submit eval (1), worker precheck (2), plan capture eval (3),
	// pre-pool eval (4), final post-pool eval (5).
	router.onCall = func(n int) {
		if n == 5 {
			version.Store(2)
		}
	}
	h.m.opts.Router = router
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		switch req.Kind {
		case contract.ProbeDirectHTTP:
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		case contract.ProbePoolHTTP:
			return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "final-race.example.com:443")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after final race", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && router.calls.Load() >= 5
	})
	if h.prober.callCount() != 2 || h.store.count() != 0 {
		t.Fatalf("final eligibility race probes=%d proposals=%d, want 2/0",
			h.prober.callCount(), h.store.count())
	}
}

// TestDirectHTTPSManualCanceledResultWithoutContextCancel covers engines that
// return an ordinary canceled probe result with a nil error while the job
// context is still live (for example the read-only preview policy fence).
func TestDirectHTTPSManualCanceledResultWithoutContextCancel(t *testing.T) {
	for _, canceledKind := range []contract.ProbeKind{
		contract.ProbeDirectHTTP,
		contract.ProbePoolHTTP,
	} {
		t.Run(string(canceledKind), func(t *testing.T) {
			h := newHarness(t)
			h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
				if req.Kind == canceledKind {
					return directHTTPSResult(req, contract.OutcomeCanceled, 0), nil
				}
				switch req.Kind {
				case contract.ProbeDirectHTTP:
					return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
				case contract.ProbePoolHTTP:
					return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
				default:
					return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
				}
			}
			dst := hostPort(t, "manual-canceled-outcome.example.com:443")
			res, err := h.m.Diagnose(context.Background(), dst)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("manual canceled result error=%v, want context.Canceled", err)
			}
			if res.Eligible || res.ProposalID != "" || res.Reason != "" || h.store.count() != 0 {
				t.Fatalf("canceled manual result = %#v proposals=%d, want no proposal or pool_not_accessible reason",
					res, h.store.count())
			}
			key := targetKey(dst)
			manualKey := manualProbeKey(dst)
			h.m.mu.Lock()
			_, inflight := h.m.inflight[key]
			_, cooldown := h.m.lastProbe[manualKey]
			h.m.mu.Unlock()
			if inflight || cooldown {
				t.Fatalf("canceled manual result left inflight=%v cooldown=%v", inflight, cooldown)
			}
		})
	}
}

// TestDirectHTTPSEvidenceRecordRevalidatesPolicyVersion covers a policy bump
// during the worker's post-plan eligibility evaluation: the plan finished
// under the old version and the destination is still eligible, but evidence
// must not be recorded once the current policy version moved on.
func TestDirectHTTPSEvidenceRecordRevalidatesPolicyVersion(t *testing.T) {
	h := newHarness(t)
	var version atomic.Int32
	version.Store(1)
	h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
	dec := h.router.dec
	dec.PolicyVersion = 1
	router := &versionRaceRouter{dec: dec}
	// Calls: Submit eval (1), worker precheck (2), plan capture eval (3),
	// pre-pool eval (4), post-pool eval (5), worker post-plan eval (6).
	router.onCall = func(n int) {
		if n == 6 {
			version.Store(2)
		}
	}
	h.m.opts.Router = router
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		switch req.Kind {
		case contract.ProbeDirectHTTP:
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		case contract.ProbePoolHTTP:
			return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "record-race.example.com:443")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle after record race", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && router.calls.Load() >= 6
	})
	if h.prober.callCount() != 2 || h.store.count() != 0 {
		t.Fatalf("post-plan eligibility version race probes=%d proposals=%d, want 2/0",
			h.prober.callCount(), h.store.count())
	}
}

func TestDirectHTTPSRecheckPoolNotAccessible(t *testing.T) {
	h := newHarness(t)
	poolBlocked := false
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		switch req.Kind {
		case contract.ProbeDirectHTTP:
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		case contract.ProbePoolHTTP:
			if poolBlocked {
				return directHTTPSResult(req, contract.OutcomeForbidden, 451), nil
			}
			return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
		}
		return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
	}
	dst := hostPort(t, "recheck.example.com:443")
	first, err := h.m.Diagnose(context.Background(), dst)
	if err != nil || !first.Eligible || first.ProposalID == "" {
		t.Fatalf("initial diagnose = %#v err=%v", first, err)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	poolBlocked = true
	rechecked, err := h.m.Recheck(context.Background(), first.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	if rechecked.Eligible || rechecked.EvidenceAdded ||
		rechecked.Reason != ReasonPoolNotAccessible || len(rechecked.Attempts) != 4 {
		t.Fatalf("recheck = %#v, want pool_not_accessible without added evidence", rechecked)
	}
	if got := len(h.store.all()[0].Evidence); got != 1 {
		t.Fatalf("recheck evidence count = %d, want original 1", got)
	}
}

func TestDirectHTTPSCancelOnDisable(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	release := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-ctx.Done():
			return contract.ProbeResult{}, ctx.Err()
		case <-release:
			return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
		}
	}
	if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "cancel.example.com:443")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("HTTP probe did not start")
	}
	h.m.Disable(context.Background())
	close(release)
	waitFor(t, "idle after disable", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0
	})
	if got := h.store.count(); got != 0 {
		t.Fatalf("disabled HTTP probe produced %d proposals", got)
	}
}

func tlsBlockedProbeResult(req contract.ProbeRequest, failure contract.ErrorKind) contract.ProbeResult {
	res := directHTTPSResult(req, contract.OutcomeTLSBlocked, 0)
	res.Failure = failure
	return res
}

func TestDirectHTTPSTLSBlockedRequiresPoolConfirmation(t *testing.T) {
	t.Run("TLS close confirmed 200", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectHTTP:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			t.Fatalf("unexpected probe kind %s", req.Kind)
			return contract.ProbeResult{}, nil
		}
		dst := hostPort(t, "tls-blocked.example.com:443")
		res, err := h.m.SubmitDirectHTTPS(context.Background(), dst)
		if err != nil || !res.Accepted {
			t.Fatalf("submit = %#v err=%v", res, err)
		}
		waitFor(t, "TLS blocked proposal", func() bool { return h.store.count() == 1 })
		reqs := h.prober.requests()
		if len(reqs) != 2 || reqs[0].Kind != contract.ProbeDirectHTTP || reqs[1].Kind != contract.ProbePoolHTTP {
			t.Fatalf("probe requests = %#v, want direct_http then pool_http", reqs)
		}
		p := h.store.all()[0]
		if len(p.Evidence) != 1 {
			t.Fatalf("evidence = %#v", p.Evidence)
		}
		ev := p.Evidence[0]
		if ev.Kind != contract.EvidenceDirectTLSBlocked || ev.ProbeKind != contract.ProbeDirectHTTP ||
			ev.Outcome != contract.OutcomeTLSBlocked || ev.HTTPStatus != 0 ||
			ev.Address != "tls-blocked.example.com:443" {
			t.Fatalf("evidence = %#v", ev)
		}
		if !strings.Contains(p.Note, "direct TLS handshake") ||
			!strings.Contains(p.Note, "accessible response") {
			t.Fatalf("note = %q", p.Note)
		}
	})
	t.Run("TLS timeout confirmed 404", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return tlsBlockedProbeResult(req, contract.Timeout), nil
			}
			return directHTTPSResult(req, contract.OutcomeAccessible, 404), nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "tls-timeout.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "TLS timeout proposal", func() bool { return h.store.count() == 1 })
		ev := h.store.all()[0].Evidence[0]
		if ev.Kind != contract.EvidenceDirectTLSBlocked || ev.Outcome != contract.OutcomeTLSBlocked ||
			ev.HTTPStatus != 0 {
			t.Fatalf("evidence = %#v", ev)
		}
	})
	t.Run("pool blocked creates no proposal", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			}
			return directHTTPSResult(req, contract.OutcomeForbidden, 451), nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "poolblocked-tls.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 2
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("pool-blocked TLS candidate produced %d proposals", got)
		}
	})
	t.Run("TLS alert or certificate failure stays ineligible", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			res := directHTTPSResult(req, contract.OutcomeTLSFailure, 0)
			res.Failure = contract.TLSFailure
			return res, nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "alert.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("TLS alert produced %d proposals", got)
		}
	})
}

func TestDirectHTTPSTLSBlockedManualDiagnoseAndRecheck(t *testing.T) {
	t.Run("confirmed proposal and recheck", func(t *testing.T) {
		h := newHarness(t)
		poolStatus := 200
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTCP:
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			case contract.ProbeDirectTLS:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeAccessible, poolStatus), nil
			default:
				t.Fatalf("unexpected probe kind %s", req.Kind)
			}
			return contract.ProbeResult{}, nil
		}
		dst := hostPort(t, "manual-tls-blocked.example.com:443")
		res, err := h.m.Diagnose(context.Background(), dst)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Eligible || res.ProposalID == "" || res.Reason != "" || len(res.Attempts) != 3 {
			t.Fatalf("diagnose = %#v", res)
		}
		wantKinds := []contract.ProbeKind{
			contract.ProbeDirectTCP, contract.ProbeDirectTLS, contract.ProbePoolHTTP,
		}
		for i, want := range wantKinds {
			if res.Attempts[i].Kind != want {
				t.Fatalf("attempt %d = %+v, want kind %s", i, res.Attempts[i], want)
			}
		}
		p := h.store.all()[0]
		if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceDirectTLSBlocked ||
			p.Evidence[0].ProbeKind != contract.ProbeDirectTLS ||
			p.Evidence[0].Outcome != contract.OutcomeTLSBlocked || p.Evidence[0].HTTPStatus != 0 {
			t.Fatalf("evidence = %#v", p.Evidence)
		}
		h.clock.advance(contract.ProbeCooldownBase + time.Second)
		poolStatus = 404
		again, err := h.m.Recheck(context.Background(), res.ProposalID)
		if err != nil {
			t.Fatal(err)
		}
		if !again.Eligible || !again.EvidenceAdded || len(again.Attempts) != 3 {
			t.Fatalf("recheck = %#v", again)
		}
		if got := len(again.Proposal.Evidence); got != 2 {
			t.Fatalf("recheck evidence count = %d, want 2", got)
		}
	})
	t.Run("pool not accessible gives stable reason", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTCP:
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			case contract.ProbeDirectTLS:
				return tlsBlockedProbeResult(req, contract.Timeout), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeForbidden, 403), nil
			}
			return contract.ProbeResult{}, nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "manual-tls-poolblocked.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.ProposalID != "" || res.Reason != ReasonPoolNotAccessible || len(res.Attempts) != 3 {
			t.Fatalf("diagnose = %#v, want pool_not_accessible without evidence", res)
		}
		if got := h.store.count(); got != 0 {
			t.Fatalf("unconfirmed TLS block produced %d proposals", got)
		}
	})
	t.Run("recheck pool not accessible keeps evidence unchanged", func(t *testing.T) {
		h := newHarness(t)
		poolBlocked := false
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTCP:
				return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
			case contract.ProbeDirectTLS:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				if poolBlocked {
					return directHTTPSResult(req, contract.OutcomeForbidden, 451), nil
				}
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			return contract.ProbeResult{}, nil
		}
		dst := hostPort(t, "recheck-tls-blocked.example.com:443")
		first, err := h.m.Diagnose(context.Background(), dst)
		if err != nil || !first.Eligible || first.ProposalID == "" {
			t.Fatalf("initial diagnose = %#v err=%v", first, err)
		}
		h.clock.advance(contract.ProbeCooldownBase + time.Second)
		poolBlocked = true
		rechecked, err := h.m.Recheck(context.Background(), first.ProposalID)
		if err != nil {
			t.Fatal(err)
		}
		if rechecked.Eligible || rechecked.EvidenceAdded ||
			rechecked.Reason != ReasonPoolNotAccessible || len(rechecked.Attempts) != 3 {
			t.Fatalf("recheck = %#v, want pool_not_accessible without added evidence", rechecked)
		}
		if got := len(h.store.all()[0].Evidence); got != 1 {
			t.Fatalf("recheck evidence count = %d, want original 1", got)
		}
	})
	t.Run("TLS alert skips pool probe", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectTLS {
				res := directHTTPSResult(req, contract.OutcomeTLSFailure, 0)
				res.Failure = contract.TLSFailure
				return res, nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("TLS alert/certificate failure ran pool confirmation")
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "manual-alert.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 2 || h.store.count() != 0 {
			t.Fatalf("diagnose = %#v proposals=%d, want no pool confirmation", res, h.store.count())
		}
	})
}

func TestDirectHTTPSTLSBlockedStageGating(t *testing.T) {
	t.Run("mode change during direct HTTP TLS candidate skips pool", func(t *testing.T) {
		h := newHarness(t)
		started := make(chan struct{})
		release := make(chan struct{})
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				close(started)
				<-release
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("mode change still ran the pool confirmation probe")
			}
			return contract.ProbeResult{}, nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "late-tls-mode.example.com:443")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("direct HTTP probe did not start")
		}
		*h.mode = contract.ModeDirectAll
		close(release)
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("mode-changed TLS trigger produced %d proposals", got)
		}
	})
	t.Run("policy version change during direct HTTP TLS candidate skips pool", func(t *testing.T) {
		h := newHarness(t)
		var version atomic.Int32
		version.Store(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectHTTP {
				version.Store(2)
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("policy change still ran pool_http")
			}
			return contract.ProbeResult{}, nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "version-tls.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 1
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("version-changed TLS trigger produced %d proposals", got)
		}
	})
	t.Run("policy version change during pool drops accessible TLS evidence", func(t *testing.T) {
		h := newHarness(t)
		var version atomic.Int32
		version.Store(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectHTTP:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				version.Store(2)
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			return contract.ProbeResult{}, nil
		}
		if _, err := h.m.SubmitDirectHTTPS(context.Background(), hostPort(t, "pool-version-tls.example.com:443")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "idle", func() bool {
			s := h.m.Stats()
			return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 2
		})
		if got := h.store.count(); got != 0 {
			t.Fatalf("stale accessible TLS evidence produced %d proposals", got)
		}
	})
	t.Run("manual mode change during direct TLS candidate skips pool", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			if req.Kind == contract.ProbeDirectTLS {
				*h.mode = contract.ModeDirectAll
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			}
			if req.Kind == contract.ProbePoolHTTP {
				t.Fatal("manual mode change still ran pool_http")
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "during-tls.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 2 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d", res, h.store.count())
		}
	})
	t.Run("manual policy version change during pool discards accessible result", func(t *testing.T) {
		h := newHarness(t)
		var version atomic.Int32
		version.Store(1)
		h.m.opts.PolicyVersion = func() contract.PolicyVersion { return contract.PolicyVersion(version.Load()) }
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTLS:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				version.Store(2)
				return directHTTPSResult(req, contract.OutcomeAccessible, 200), nil
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		res, err := h.m.Diagnose(context.Background(), hostPort(t, "manual-pool-version-tls.example.com:443"))
		if err != nil {
			t.Fatal(err)
		}
		if res.Eligible || res.Reason != "" || len(res.Attempts) != 3 || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d", res, h.store.count())
		}
	})
	t.Run("manual canceled pool result clears cooldown", func(t *testing.T) {
		h := newHarness(t)
		h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
			switch req.Kind {
			case contract.ProbeDirectTLS:
				return tlsBlockedProbeResult(req, contract.TLSFailure), nil
			case contract.ProbePoolHTTP:
				return directHTTPSResult(req, contract.OutcomeCanceled, 0), nil
			}
			return directHTTPSResult(req, contract.OutcomeSuccess, 0), nil
		}
		dst := hostPort(t, "manual-tls-canceled-pool.example.com:443")
		res, err := h.m.Diagnose(context.Background(), dst)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("diagnose error=%v, want context.Canceled", err)
		}
		if res.Eligible || res.Reason != "" || h.store.count() != 0 {
			t.Fatalf("diagnose=%#v proposals=%d, want canceled without proposal", res, h.store.count())
		}
		key := targetKey(dst)
		manualKey := manualProbeKey(dst)
		h.m.mu.Lock()
		_, inflight := h.m.inflight[key]
		_, cooldown := h.m.lastProbe[manualKey]
		h.m.mu.Unlock()
		if inflight || cooldown {
			t.Fatalf("canceled pool confirmation left inflight=%v cooldown=%v", inflight, cooldown)
		}
	})
}
