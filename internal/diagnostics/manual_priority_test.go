package diagnostics

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/probes"
)

func refusedProbeResult(req contract.ProbeRequest) contract.ProbeResult {
	return contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: time.Now(), Outcome: contract.OutcomeRefused, Failure: contract.ConnectRefused,
		Eligible: req.Kind == contract.ProbeDirectTCP || req.Kind == contract.ProbeDirectTLS,
	}
}

func TestManualDiagnosePreemptsAutomaticFailureJob(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "preempt.example:443")
	started := make(chan struct{})
	var calls int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-ctx.Done()
			return contract.ProbeResult{}, ctx.Err()
		}
		return refusedProbeResult(req), nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("automatic failure probe did not start")
	}
	res, err := h.m.Diagnose(context.Background(), dst)
	if err != nil {
		t.Fatalf("manual diagnose blocked by automatic probe: %v", err)
	}
	if !res.Eligible || res.ProposalID == "" || h.store.count() != 1 {
		t.Fatalf("manual diagnose = %#v store=%d, want one manual proposal", res, h.store.count())
	}
	p := h.store.all()[0]
	if len(p.Evidence) != 1 || p.Evidence[0].Kind != contract.EvidenceDirectRefused {
		t.Fatalf("evidence = %#v, want only the manual direct_refused evidence", p.Evidence)
	}
}

func TestManualRecheckPreemptsAutomaticHTTPSJob(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "preempt-https.example.com:443")
	p, _, err := h.store.Upsert(dst, contract.Evidence{
		Kind: contract.EvidenceDirectRefused, At: h.clock.now(), Address: dst.Host + ":443",
		ProbeKind: contract.ProbeDirectTCP, Outcome: contract.OutcomeRefused,
	}, "direct TCP probe reproduced direct_refused")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var calls int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			if req.Kind != contract.ProbeDirectHTTP || req.Trigger != contract.TriggerFailure {
				t.Fatalf("first probe = %+v, want automatic direct_http", req)
			}
			close(started)
			<-ctx.Done()
			return contract.ProbeResult{}, ctx.Err()
		}
		return refusedProbeResult(req), nil
	}
	if res, err := h.m.SubmitDirectHTTPS(context.Background(), dst); err != nil || !res.Accepted {
		t.Fatalf("submit https = %#v err=%v", res, err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("automatic HTTPS probe did not start")
	}
	res, err := h.m.Recheck(context.Background(), p.ID)
	if err != nil {
		t.Fatalf("manual recheck blocked by automatic HTTPS probe: %v", err)
	}
	if !res.Eligible || !res.EvidenceAdded || len(res.Proposal.Evidence) != 2 {
		t.Fatalf("recheck = %#v, want fresh manual evidence", res)
	}
	if got := res.Proposal.Evidence[1].Kind; got != contract.EvidenceDirectRefused {
		t.Fatalf("recheck evidence = %#v, want manual direct_refused", res.Proposal.Evidence)
	}
}

// TestAutomaticProbesCannotSatisfyOrBlockManualCooldown pins the D81 revision:
// an automatic probe's own destination cooldown does not reject a manual
// diagnose/recheck, while the manual cooldown still rejects both a second
// manual command and automatic diagnostics for its window.
func TestAutomaticProbesCannotSatisfyOrBlockManualCooldown(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "cooldown-priority.example.com:443")
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}, nil
	}
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil || !res.Accepted {
		t.Fatalf("automatic submit = %#v err=%v", res, err)
	}
	waitFor(t, "automatic rounds", func() bool {
		s := h.m.Stats()
		return s.Queued == 0 && s.InFlight == 0 && h.prober.callCount() == 6
	})
	if _, err := h.m.Diagnose(context.Background(), dst); err != nil {
		t.Fatalf("manual diagnose rejected by automatic cooldown: %v", err)
	}
	before := h.prober.callCount()
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil || res.Reason != ReasonCooldown {
		t.Fatalf("automatic failure submit inside manual cooldown = %#v err=%v, want cooldown", res, err)
	}
	if res, err := h.m.SubmitDirectHTTPS(context.Background(), dst); err != nil || res.Reason != ReasonCooldown {
		t.Fatalf("automatic https submit inside manual cooldown = %#v err=%v, want cooldown", res, err)
	}
	if h.prober.callCount() != before {
		t.Fatalf("automatic probes ran inside manual cooldown: %d -> %d", before, h.prober.callCount())
	}
	if _, err := h.m.Diagnose(context.Background(), dst); !errors.Is(err, ErrCooldown) {
		t.Fatalf("second manual diagnose err=%v, want ErrCooldown", err)
	}
	h.clock.advance(contract.ProbeCooldownBase + time.Second)
	if res, err := h.m.SubmitDirectHTTPS(context.Background(), dst); err != nil || !res.Accepted {
		t.Fatalf("automatic https submit after manual cooldown = %#v err=%v", res, err)
	}
}

func TestPolicyChangeCancelsManualWhileWaitingForAutomaticProbe(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "preempt-cancel.example.com:443")
	p, _, err := h.store.Upsert(dst, contract.Evidence{
		Kind: contract.EvidenceDirectRefused, At: h.clock.now(), Address: dst.Host + ":443",
		ProbeKind: contract.ProbeDirectTCP, Outcome: contract.OutcomeRefused,
	}, "direct TCP probe reproduced direct_refused")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Kind == contract.ProbeDirectHTTP && req.Trigger == contract.TriggerFailure {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
			return contract.ProbeResult{}, ctx.Err()
		}
		return refusedProbeResult(req), nil
	}
	if res, err := h.m.SubmitDirectHTTPS(context.Background(), dst); err != nil || !res.Accepted {
		t.Fatalf("submit https = %#v err=%v", res, err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("automatic HTTPS probe did not start")
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.m.Recheck(context.Background(), p.ID)
		done <- err
	}()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("manual recheck did not cancel the automatic probe")
	}
	if res, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.Timeout, dst)}); err != nil || res.Reason != ReasonCooldown {
		t.Fatalf("automatic failure submit while manual waits = %#v err=%v, want cooldown", res, err)
	}
	if n := h.m.CancelOnPolicyChange(); n < 1 {
		t.Fatalf("CancelOnPolicyChange canceled %d work item(s)", n)
	}
	close(release)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("recheck error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("manual recheck did not stop after policy-change cancellation")
	}
}

func TestManualDiagnoseWaitsForDisableUnwind(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "disable-wait.example:443")
	started := make(chan struct{})
	canceled := make(chan struct{})
	release := make(chan struct{})
	var calls int32
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-release
			return contract.ProbeResult{}, ctx.Err()
		}
		return refusedProbeResult(req), nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("automatic probe did not start")
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.m.Diagnose(context.Background(), dst)
		done <- err
	}()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("manual diagnose did not cancel the automatic probe")
	}
	if queued, inflight := h.m.Disable(context.Background()); queued != 0 || inflight != 1 {
		t.Fatalf("disable canceled queued=%d inflight=%d, want 0/1", queued, inflight)
	}
	select {
	case err := <-done:
		t.Fatalf("manual diagnose returned before the automatic probe unwound: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("manual diagnose after unwind: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("manual diagnose did not finish after unwind")
	}
	if got := len(h.prober.clearedDestinations()); got == 0 {
		t.Fatal("manual diagnose did not clear stale engine stage cooldown")
	}
}

func TestManualDiagnosePreemptsQueuedAutomaticCandidate(t *testing.T) {
	h := newHarness(t)
	a := hostPort(t, "queued-a.example:443")
	b := hostPort(t, "queued-b.example:443")
	block := make(chan struct{})
	startedA := make(chan struct{})
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if req.Destination == a {
			select {
			case <-startedA:
			default:
				close(startedA)
			}
			select {
			case <-block:
			case <-ctx.Done():
				return contract.ProbeResult{}, ctx.Err()
			}
			return refusedProbeResult(req), nil
		}
		if req.Destination != b {
			t.Fatalf("unexpected probe destination %+v", req.Destination)
		}
		if req.Trigger != contract.TriggerManual {
			t.Fatalf("queued automatic probe for b ran with trigger %s", req.Trigger)
		}
		return refusedProbeResult(req), nil
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, a)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-startedA:
	case <-time.After(time.Second):
		t.Fatal("destination A automatic probe did not start")
	}
	if _, err := h.m.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, b)}); err != nil {
		t.Fatal(err)
	}
	if s := h.m.Stats(); s.Queued != 1 || s.InFlight != 1 {
		t.Fatalf("stats before manual preemption = %+v, want queued=1 inflight=1", s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res, err := h.m.Diagnose(ctx, b)
	close(block)
	if err != nil {
		t.Fatalf("manual diagnose of queued destination: %v", err)
	}
	if !res.Eligible || res.ProposalID == "" {
		t.Fatalf("manual diagnose = %#v, want manual proposal", res)
	}
	for _, req := range h.prober.requests() {
		if req.Destination == b && req.Trigger == contract.TriggerFailure {
			t.Fatalf("preempted automatic candidate for b still ran: %+v", req)
		}
	}
}

func TestManualDiagnoseClearsStaleEngineStageCooldown(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "stage-cooldown.example:443")
	var stale atomic.Bool
	stale.Store(true)
	h.prober.clearFn = func(got contract.Destination) {
		if got == dst {
			stale.Store(false)
		}
	}
	h.prober.fn = func(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		if stale.Load() && req.Kind == contract.ProbeDirectHTTP {
			return contract.ProbeResult{}, probes.ErrProbeCooldown
		}
		return contract.ProbeResult{
			Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
			StartedAt: time.Now(), Outcome: contract.OutcomeSuccess,
		}, nil
	}
	if _, err := h.m.Diagnose(context.Background(), dst); err != nil {
		t.Fatalf("manual diagnose rejected by stale stage cooldown: %v", err)
	}
	if got := h.prober.clearedDestinations(); len(got) != 1 || got[0] != dst {
		t.Fatalf("cleared destinations = %+v, want %+v", got, dst)
	}
}

func TestManualDiagnosePreemptsRealEngineAutomaticProbe(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "real-engine-preempt.example:443")
	started := make(chan struct{})
	var calls int32
	eng := probes.NewEngine(probes.Options{
		Mode:               func() contract.Mode { return contract.ModeTargeted },
		Clock:              h.clock.now,
		DiagnosticsEnabled: func() bool { return true },
		Timeout:            time.Second,
		FirstByte:          time.Second,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if atomic.AddInt32(&calls, 1) == 1 {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			client, server := net.Pipe()
			server.Close()
			return client, nil
		},
	})
	diag := New(Options{
		Prober:        eng,
		Router:        h.router,
		Store:         h.store,
		Config:        func() contract.DiagnosticsConfig { return *h.cfg },
		Mode:          func() contract.Mode { return *h.mode },
		Clock:         h.clock.now,
		PolicyVersion: func() contract.PolicyVersion { return 1 },
		RetryWait:     func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() {
		diag.Close(context.Background())
		eng.Close()
	})
	if _, err := diag.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("real engine automatic probe did not start")
	}
	if _, err := diag.Diagnose(context.Background(), dst); err != nil {
		t.Fatalf("manual diagnose failed after preempting real engine probe: %v", err)
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatalf("real engine probe calls = %d, want automatic canceled plus manual probe", calls)
	}
}

func TestManualDiagnoseWaitsForRealEngineAfterDisable(t *testing.T) {
	h := newHarness(t)
	dst := hostPort(t, "real-engine-disable.example:443")
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int32
	eng := probes.NewEngine(probes.Options{
		Mode:               func() contract.Mode { return contract.ModeTargeted },
		Clock:              h.clock.now,
		DiagnosticsEnabled: func() bool { return true },
		Timeout:            time.Second,
		FirstByte:          time.Second,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if atomic.AddInt32(&calls, 1) == 1 {
				close(started)
				<-ctx.Done()
				<-release
				return nil, ctx.Err()
			}
			client, server := net.Pipe()
			server.Close()
			return client, nil
		},
	})
	diag := New(Options{
		Prober:        eng,
		Router:        h.router,
		Store:         h.store,
		Config:        func() contract.DiagnosticsConfig { return *h.cfg },
		Mode:          func() contract.Mode { return *h.mode },
		Clock:         h.clock.now,
		PolicyVersion: func() contract.PolicyVersion { return 1 },
		RetryWait:     func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() {
		diag.Close(context.Background())
		eng.Close()
	})
	if _, err := diag.Submit(context.Background(), FailureEvent{Failure: failure(contract.ConnectRefused, dst)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("real engine automatic probe did not start")
	}
	done := make(chan error, 1)
	go func() {
		_, err := diag.Diagnose(context.Background(), dst)
		done <- err
	}()
	if _, _ = diag.Disable(context.Background()); atomic.LoadInt32(&calls) != 1 {
		t.Fatal("automatic probe did not cancel before disable")
	}
	select {
	case err := <-done:
		t.Fatalf("manual diagnose returned before real engine unwound after disable: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("manual diagnose after real engine unwind: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("manual diagnose did not finish after real engine unwind")
	}
	if atomic.LoadInt32(&calls) < 2 {
		t.Fatalf("real engine probe calls = %d, want automatic canceled plus manual probe", calls)
	}
}
