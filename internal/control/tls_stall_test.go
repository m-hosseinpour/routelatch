package control

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
)

// tlsStallProber answers the TCP stage and reproduces a silent TLS handshake,
// so the reporter test exercises the real manager without any network dial.
type tlsStallProber struct{ now func() time.Time }

func (p tlsStallProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }

func (p tlsStallProber) Run(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	res := contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: p.now(), Outcome: contract.OutcomeSuccess,
	}
	if req.Kind == contract.ProbeDirectTLS {
		res.Outcome = contract.OutcomeTimeout
		res.Failure = contract.Timeout
		res.Eligible = true
	}
	return res, nil
}

func (p tlsStallProber) CancelQueued(context.Context) (int, error) { return 0, nil }

// TestDirectTLSStallReporterReachesProposal wires the production reporter to a
// real manager. It fails if the trigger stops submitting its candidate or the
// TLS-stage evidence stops becoming a pending proposal.
func TestDirectTLSStallReporterReachesProposal(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: tlsStallProber{now: svc.now}, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "stall.example.com", Port: 443}
	reportDirectTLSStall(svc.diag, dst)

	deadline := time.Now().Add(3 * time.Second)
	for {
		pending := svc.props.Pending()
		if len(pending) == 1 {
			if pending[0].Destination != dst {
				t.Fatalf("proposal destination = %+v, want %+v", pending[0].Destination, dst)
			}
			if len(pending[0].Evidence) != 1 ||
				pending[0].Evidence[0].ProbeKind != contract.ProbeDirectTLS ||
				pending[0].Evidence[0].Kind != contract.EvidenceDirectTimeout ||
				!strings.Contains(pending[0].Note, "did not complete within the probe deadline") {
				t.Fatalf("proposal evidence = %+v note=%q", pending[0].Evidence, pending[0].Note)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the TLS stall trigger produced %d pending proposals, want 1", len(pending))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDirectTLSStallReporterWithoutManagerIsNoop(t *testing.T) {
	reportDirectTLSStall(nil, contract.Destination{Kind: contract.DestDomain, Host: "stall.example.com", Port: 443})
}

// cleanProber answers every direct probe with success, like an independent
// probe that fails to reproduce an intermittent user-visible stall.
type cleanProber struct {
	now  func() time.Time
	runs *atomic.Int32
}

func (p cleanProber) Enqueue(context.Context, contract.ProbeRequest) error { return nil }
func (p cleanProber) Run(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	if p.runs != nil {
		p.runs.Add(1)
	}
	return contract.ProbeResult{
		Kind: req.Kind, Trigger: req.Trigger, Destination: req.Destination,
		StartedAt: p.now(), Outcome: contract.OutcomeSuccess,
	}, nil
}
func (p cleanProber) CancelQueued(context.Context) (int, error) { return 0, nil }

// TestRepeatedObservedTLSStallsReachObservedProposal wires D81 through the
// production reporter and the real in-memory registry.
func TestRepeatedObservedTLSStallsReachObservedProposal(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	base := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := base
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}
	svc.now = clock
	var runs atomic.Int32
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober: cleanProber{now: clock, runs: &runs}, Router: routerView{s: svc}, Store: svc.props,
		Config:        func() contract.DiagnosticsConfig { return svc.Snapshot().Config.Diagnostics },
		ProbeConfig:   func() contract.ProbeConfig { return svc.Snapshot().Config.Probes },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.policy.Load().PolicyVersion() },
		Clock:         clock,
		RetryWait:     func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	dst := contract.Destination{Kind: contract.DestDomain, Host: "stall.example.com", Port: 443}
	reportDirectTLSStall(svc.diag, dst)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if runs.Load() == 6 && svc.diag.Stats().Queued == 0 && svc.diag.Stats().InFlight == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("clean probes = %d, want 3 rounds x TCP+TLS", runs.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(svc.props.Pending()) != 0 {
		t.Fatalf("one observation produced %d proposals", len(svc.props.Pending()))
	}

	advance(contract.ObservedFailureCoalesce + time.Second)
	reportDirectTLSStall(svc.diag, dst)
	deadline = time.Now().Add(3 * time.Second)
	for len(svc.props.Pending()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("repeated observed TLS stalls produced no proposal")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if runs.Load() != 6 {
		t.Fatalf("observed evidence triggered %d new probes, want none inside cooldown", runs.Load()-6)
	}
	pending := svc.props.Pending()
	if len(pending) != 1 || pending[0].Destination != dst {
		t.Fatalf("pending = %#v", pending)
	}
	ev := pending[0].Evidence
	if len(ev) != 1 || ev[0].Kind != contract.EvidenceObservedDirectTimeout ||
		ev[0].ProbeKind != "" || ev[0].Outcome != contract.OutcomeTimeout {
		t.Fatalf("observed evidence = %#v", ev)
	}
	if !strings.Contains(pending[0].Note, "repeated observed direct timeout") {
		t.Fatalf("observed note = %q", pending[0].Note)
	}
}
