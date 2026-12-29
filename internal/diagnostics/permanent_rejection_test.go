package diagnostics

import (
	"context"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func rejectedDestinationDst(dst contract.Destination) bool {
	return dst.Kind == contract.DestDomain && dst.Host == "rejected.example"
}

func TestPermanentRejectionBlocksAutomaticHTTPSAndRecordsNothing(t *testing.T) {
	h := newHarness(t)
	// Rebuild the manager with the production rejection guard so automatic
	// eligibility applies the same check as the service wiring.
	h.m.Close(context.Background())
	h.m = New(Options{
		Prober: h.prober, Router: h.router, Store: h.store,
		Config:                func() contract.DiagnosticsConfig { return *h.cfg },
		Mode:                  func() contract.Mode { return *h.mode },
		Clock:                 h.clock.now,
		PolicyVersion:         func() contract.PolicyVersion { return 1 },
		IsPermanentlyRejected: rejectedDestinationDst,
		RetryWait:             func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() { h.m.Close(context.Background()) })
	ctx := context.Background()
	dst := hostPort(t, "rejected.example:443")

	res, err := h.m.Submit(ctx, FailureEvent{Failure: failure(contract.ConnectRefused, dst)})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted || res.Reason != ReasonPermanentlyRejected {
		t.Fatalf("automatic submit = %+v, want permanently_rejected refusal", res)
	}
	httpsRes, err := h.m.SubmitDirectHTTPS(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	if httpsRes.Accepted || httpsRes.Reason != ReasonPermanentlyRejected {
		t.Fatalf("automatic HTTPS submit = %+v, want permanently_rejected refusal", httpsRes)
	}
	if h.m.Stats().Queued != 0 || h.m.Stats().InFlight != 0 || h.prober.callCount() != 0 || h.store.count() != 0 {
		t.Fatalf("rejected destination queued/probed/recorded: stats=%+v probes=%d store=%d",
			h.m.Stats(), h.prober.callCount(), h.store.count())
	}
}

func TestPermanentRejectionManualDiagnoseReportsReasonWithoutProposal(t *testing.T) {
	h := newHarness(t)
	h.prober.fn = func(_ context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
		return refusedProbeResult(req), nil
	}
	ctx := context.Background()
	dst := hostPort(t, "manual-rejected.example:443")
	res, err := h.m.Diagnose(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Eligible || res.ProposalID == "" {
		t.Fatalf("baseline diagnose = %+v, want proposal", res)
	}

	h.m.Close(context.Background())
	h.store = newFakeStore()
	h.m = New(Options{
		Prober: h.prober, Router: h.router, Store: h.store,
		Config:                func() contract.DiagnosticsConfig { return *h.cfg },
		Mode:                  func() contract.Mode { return *h.mode },
		Clock:                 h.clock.now,
		PolicyVersion:         func() contract.PolicyVersion { return 1 },
		IsPermanentlyRejected: func(d contract.Destination) bool { return d.Host == "manual-rejected.example" },
		RetryWait:             func(context.Context, time.Duration) bool { return true },
	})
	t.Cleanup(func() { h.m.Close(context.Background()) })
	// A new manual command must not be blocked by the old manual cooldown.
	h.clock.t = h.clock.t.Add(2 * time.Minute)
	res, err = h.m.Diagnose(ctx, dst)
	if err != nil {
		t.Fatalf("rejected diagnose error: %v", err)
	}
	if res.Eligible || res.ProposalID != "" || res.Reason != ReasonPermanentlyRejected || len(res.Attempts) == 0 {
		t.Fatalf("rejected diagnose = %+v, want attempts with permanently_rejected and no proposal", res)
	}
	if h.store.count() != 0 {
		t.Fatalf("rejected diagnose stored %d proposals", h.store.count())
	}
}
