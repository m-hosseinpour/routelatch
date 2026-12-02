package control

import (
	"context"
	"strings"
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
