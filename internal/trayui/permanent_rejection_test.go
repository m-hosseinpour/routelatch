package trayui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func permanentRejectionFixture() fixture {
	fx := newFixture()
	fx.rejected = []control.RejectedProposalView{{
		ID: "p-route-1", Kind: contract.ProposalRoute,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "rejected.example", Port: 443},
		RejectedAt:  time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
		Note:        "not needed",
	}}
	return fx
}

func TestRejectForeverActionAndRejectedList(t *testing.T) {
	fx := permanentRejectionFixture()
	s := newSetup(t, fx, nil)
	ctx := context.Background()
	view := s.ctl.View()

	node, ok := findNode(view.Root, "proposals.pending.p-route-2.reject-forever")
	if !ok || !node.Enabled || node.Action != ActionProposalRejectPermanent || node.Label != "Reject forever" {
		t.Fatalf("reject forever node = %+v, ok=%t", node, ok)
	}
	submenuNode, ok := findNode(view.Root, "proposals.rejected")
	if !ok || submenuNode.Label != "Rejected forever (1)" {
		t.Fatalf("rejected submenu = %+v, ok=%t", submenuNode, ok)
	}
	allow, ok := findNode(view.Root, "proposals.rejected."+stableKeyPart("p-route-1")+".allow")
	if !ok || !allow.Enabled || allow.Action != ActionProposalUnreject || allow.Label != "Allow again" ||
		allow.Target.ProposalID != "p-route-1" {
		t.Fatalf("allow again node = %+v, ok=%t", allow, ok)
	}
	rejectedNode, _ := findNode(view.Root, "proposals.rejected."+stableKeyPart("p-route-1"))
	if !strings.Contains(rejectedNode.Label, "rejected.example:443") ||
		!strings.Contains(rejectedNode.Label, "not needed") {
		t.Fatalf("rejected node label = %q", rejectedNode.Label)
	}

	res, err := s.ctl.Trigger(ctx, ActionProposalRejectPermanent, Target{ProposalID: "p-route-2"})
	if err != nil || res.Status != ResultCompleted || res.Message != "Proposal rejected forever" {
		t.Fatalf("reject forever trigger = %+v, %v", res, err)
	}
	foundPermanent := false
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsReject {
			if req.ID != "p-route-2" || !req.Permanent {
				t.Fatalf("reject request = %+v, want p-route-2 permanent", req)
			}
			foundPermanent = true
		}
	}
	if !foundPermanent {
		t.Fatal("reject forever did not send a permanent proposals.reject")
	}
	if got := s.ctl.View().LastAction; got != "Proposal rejected forever" {
		t.Fatalf("last action after reject forever = %q", got)
	}

	res, err = s.ctl.Trigger(ctx, ActionProposalUnreject, Target{ProposalID: "p-route-1"})
	if err != nil || res.Status != ResultCompleted || res.Message != "Permanent rejection cleared" {
		t.Fatalf("unreject trigger = %+v, %v", res, err)
	}
	foundUnreject := false
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsUnreject && req.ID == "p-route-1" {
			foundUnreject = true
		}
	}
	if !foundUnreject {
		t.Fatal("allow again did not send proposals.unreject")
	}
	if got := s.ctl.View().LastAction; got != "Permanent rejection cleared" {
		t.Fatalf("last action after unreject = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		low := strings.ToLower(note.Body)
		if strings.Contains(low, "rejected.example") || strings.Contains(low, "example") {
			t.Fatalf("outcome notification leaked a destination: %q", note.Body)
		}
	}
}

func TestRejectedListRedactsPoolEndpointAndStaysIndependentOfDiagnostics(t *testing.T) {
	fx := newFixture()
	fx.status["diagnostics"] = map[string]any{"enabled": false, "queued": 0}
	fx.rejected = []control.RejectedProposalView{{
		ID: "p-redacted", Kind: contract.ProposalRoute,
		Destination:         contract.Destination{Kind: contract.DestDomain, Host: "pool-edge.example", Port: 443},
		DestinationRedacted: true,
		RejectedAt:          time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC),
	}}
	s := newSetup(t, fx, nil)
	ctx := context.Background()
	view := s.ctl.View()

	allow, ok := findNode(view.Root, "proposals.rejected."+stableKeyPart("p-redacted")+".allow")
	if !ok || !allow.Enabled {
		t.Fatalf("allow again with diagnostics off = %+v, ok=%t", allow, ok)
	}
	node, _ := findNode(view.Root, "proposals.rejected."+stableKeyPart("p-redacted"))
	if strings.Contains(node.Label, "pool-edge.example") || !strings.Contains(node.Label, control.PoolExitDestinationLabel) {
		t.Fatalf("rejected redacted label = %q", node.Label)
	}
	if reject, ok := findNode(view.Root, "proposals.pending.p-route-1.reject-forever"); !ok || reject.Enabled {
		t.Fatalf("reject forever with diagnostics off = %+v, ok=%t", reject, ok)
	}
	if _, err := s.ctl.Trigger(ctx, ActionProposalUnreject, Target{ProposalID: "p-missing"}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("stale unreject = %v, want ErrBlocked", err)
	}
	if s.caller.countOp(control.OpProposalsUnreject) != 0 {
		t.Fatal("stale unreject reached the socket")
	}
}

func TestRejectedListDisabledInStoppedMode(t *testing.T) {
	fx := permanentRejectionFixture()
	fx.status["mode"] = string(contract.ModeStopped)
	fx.status["listeners_open"] = false
	fx.status["resume_requires_restart"] = false
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	allow, ok := findNode(view.Root, "proposals.rejected."+stableKeyPart("p-route-1")+".allow")
	if !ok || allow.Enabled {
		t.Fatalf("allow again in stopped mode = %+v, ok=%t", allow, ok)
	}
	reject, ok := findNode(view.Root, "proposals.pending.p-route-2.reject-forever")
	if !ok || reject.Enabled {
		t.Fatalf("reject forever in stopped mode = %+v, ok=%t", reject, ok)
	}
}
