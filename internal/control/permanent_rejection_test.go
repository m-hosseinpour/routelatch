package control

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/proposals"
	"routelatch/internal/store"
)

func newPermanentRejectionService(t *testing.T) (*Service, store.Paths) {
	t.Helper()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	svc.diag = diagnostics.New(svc.diagnosticsOptions(fixedProber{now: svc.now}))
	t.Cleanup(func() { svc.diag.Close(context.Background()) })
	return svc, paths
}

func TestPermanentRouteRejectionPersistsAcrossRestartAndSuppressesProposals(t *testing.T) {
	svc, paths := newPermanentRejectionService(t)
	ctx := context.Background()
	dst443 := contract.Destination{Kind: contract.DestDomain, Host: "reject.example", Port: 443}
	p := seedRouteProposal(t, svc, dst443)

	out, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(p.ID), Note: "stop suggesting", Permanent: true})
	if err != nil {
		t.Fatalf("permanent reject: %v", err)
	}
	data, ok := out.(ProposalStatusData)
	if !ok || data.Status != contract.ProposalRejectedPermanently {
		t.Fatalf("permanent reject returned %#v, want rejected_permanently", out)
	}
	if got := len(svc.props.List()); got != 0 {
		t.Fatalf("pending proposals after permanent reject = %d, want 0", got)
	}
	state := svc.Snapshot().State
	if len(state.RejectedProposals) != 1 {
		t.Fatalf("rejected proposals = %+v, want 1", state.RejectedProposals)
	}
	entry := state.RejectedProposals[0]
	if entry.ID != p.ID || entry.Kind != contract.ProposalRoute || entry.Destination != dst443 || entry.Note != "stop suggesting" {
		t.Fatalf("stored rejection = %+v", entry)
	}

	listed, err := svc.Handle(ctx, Request{Op: OpProposalsList})
	if err != nil {
		t.Fatal(err)
	}
	listData := listed.(ProposalsData)
	if len(listData.Proposals) != 0 || len(listData.RejectedPermanently) != 1 ||
		listData.RejectedPermanently[0].ID != p.ID || listData.RejectedPermanently[0].RejectedAt.IsZero() {
		t.Fatalf("proposals list = %+v", listData)
	}

	// Port-independent suppression: the same host on another port is refused.
	diag := diagnostics.New(svc.diagnosticsOptions(fixedProber{now: svc.now}))
	t.Cleanup(func() { diag.Close(context.Background()) })
	okEval, reason := diag.Evaluate(ctx, diagnostics.FailureEvent{Failure: &contract.Failure{
		Kind: contract.ConnectRefused, Path: contract.PathDirect,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "reject.example", Port: 80},
	}})
	if okEval || reason != diagnostics.ReasonPermanentlyRejected {
		t.Fatalf("automatic evaluate = %t %q, want permanently_rejected", okEval, reason)
	}
	manual, err := diag.Diagnose(ctx, contract.Destination{Kind: contract.DestDomain, Host: "reject.example", Port: 80})
	if err != nil {
		t.Fatalf("manual diagnose: %v", err)
	}
	if manual.Eligible || manual.ProposalID != "" || manual.Reason != diagnostics.ReasonPermanentlyRejected || len(manual.Attempts) == 0 {
		t.Fatalf("manual diagnose = %+v, want attempts with permanently_rejected and no proposal", manual)
	}
	if got := len(svc.props.List()); got != 0 {
		t.Fatalf("manual diagnose revived a proposal: %d", got)
	}
	if _, created, err := svc.props.Upsert(dst443, contract.Evidence{
		Kind: contract.EvidenceDirectRefused, Outcome: contract.OutcomeRefused,
		ProbeKind: contract.ProbeDirectTCP, Address: "reject.example:443",
	}, ""); !errors.Is(err, proposals.ErrPermanentlyRejected) || created {
		t.Fatalf("direct registry upsert = created %v err %v, want ErrPermanentlyRejected", created, err)
	}

	// clear and clear --all only touch memory and keep the explicit list.
	for _, op := range []string{OpProposalsClear, OpProposalsClearAll} {
		if _, err := svc.Handle(ctx, Request{Op: op}); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
	if got := len(svc.Snapshot().State.RejectedProposals); got != 1 {
		t.Fatalf("clear removed permanent rejections: %d", got)
	}

	// Restart from the same files: the rejection list survives.
	st2, err := store.Open(store.Options{Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	svc2 := newTestService(t, st2, paths)
	if got := len(svc2.Snapshot().State.RejectedProposals); got != 1 {
		t.Fatalf("restart rejections = %d, want 1", got)
	}
	diag2 := diagnostics.New(svc2.diagnosticsOptions(fixedProber{now: svc2.now}))
	t.Cleanup(func() { diag2.Close(context.Background()) })
	if ok, reason := diag2.Evaluate(ctx, diagnostics.FailureEvent{Failure: &contract.Failure{
		Kind: contract.ConnectRefused, Path: contract.PathDirect, Destination: dst443,
	}}); ok || reason != diagnostics.ReasonPermanentlyRejected {
		t.Fatalf("post-restart evaluate = %t %q, want permanently_rejected", ok, reason)
	}

	// Un-reject removes it and future eligible failures can propose again.
	out, err = svc2.Handle(ctx, Request{Op: OpProposalsUnreject, ID: string(p.ID)})
	if err != nil {
		t.Fatalf("un-reject: %v", err)
	}
	if data, ok := out.(ProposalStatusData); !ok || data.Status != contract.ProposalUnrejected {
		t.Fatalf("un-reject returned %#v, want unrejected", out)
	}
	if got := len(svc2.Snapshot().State.RejectedProposals); got != 0 {
		t.Fatalf("un-reject left %d rejections", got)
	}
	if ok, reason := diag2.Evaluate(ctx, diagnostics.FailureEvent{Failure: &contract.Failure{
		Kind: contract.ConnectRefused, Path: contract.PathDirect, Destination: dst443,
	}}); !ok {
		t.Fatalf("post-unreject evaluate refused: %s", reason)
	}
	if def, created, err := svc2.props.Upsert(dst443, contract.Evidence{
		Kind: contract.EvidenceDirectRefused, Outcome: contract.OutcomeRefused,
		ProbeKind: contract.ProbeDirectTCP, Address: "reject.example:443",
	}, ""); err != nil || !created || def.ID != p.ID {
		t.Fatalf("post-unreject upsert = %+v created=%t err=%v", def, created, err)
	}
}

func TestPermanentUnrouteRejectionIsPrunedWhenRuleRemoved(t *testing.T) {
	svc, _ := newPermanentRejectionService(t)
	ctx := context.Background()
	added, err := svc.Handle(ctx, Request{Op: OpRulesAdd, Input: "keep.example"})
	if err != nil {
		t.Fatal(err)
	}
	rule := added.(RuleAddData).Rule
	dst := contract.Destination{Kind: contract.DestDomain, Host: "keep.example", Port: 443}
	suggestion, _, err := svc.props.SuggestUnroute(rule.ID, dst, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(suggestion.ID), Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	if status := out.(ProposalStatusData).Status; status != contract.ProposalRejectedPermanently {
		t.Fatalf("unroute permanent reject status = %s", status)
	}
	state := svc.Snapshot().State
	if len(state.RejectedProposals) != 1 || state.RejectedProposals[0].Kind != contract.ProposalUnroute ||
		state.RejectedProposals[0].RuleID != rule.ID {
		t.Fatalf("unroute rejection = %+v", state.RejectedProposals)
	}
	if _, created, err := svc.props.SuggestUnroute(rule.ID, dst, ""); !errors.Is(err, proposals.ErrPermanentlyRejected) || created {
		t.Fatalf("suppressed suggestion = created %v err %v", created, err)
	}

	if _, err := svc.Handle(ctx, Request{Op: OpRulesRemove, ID: string(rule.ID)}); err != nil {
		t.Fatal(err)
	}
	if got := len(svc.Snapshot().State.RejectedProposals); got != 0 {
		t.Fatalf("removing the rule left %d rejections", got)
	}
	list, _ := svc.Handle(ctx, Request{Op: OpProposalsList})
	if len(list.(ProposalsData).RejectedPermanently) != 0 {
		t.Fatalf("orphan unroute rejection still listed: %+v", list)
	}
	// A re-added rule gets a fresh rule ID and can be suggested again.
	readded, err := svc.Handle(ctx, Request{Op: OpRulesAdd, Input: "keep.example"})
	if err != nil {
		t.Fatal(err)
	}
	if _, created, err := svc.props.SuggestUnroute(readded.(RuleAddData).Rule.ID, dst, ""); err != nil || !created {
		t.Fatalf("re-added rule suggestion = created %t err %v", created, err)
	}
}

func TestPermanentRejectionUnrejectMissingAndRedactedView(t *testing.T) {
	svc, _ := newPermanentRejectionService(t)
	ctx := context.Background()
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsUnreject, ID: "p-missing"}); err == nil {
		t.Fatal("unreject of a missing id succeeded")
	} else {
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.NotFound {
			t.Fatalf("unreject missing error = %v, want not_found", err)
		}
	}
	dst := contract.Destination{Kind: contract.DestDomain, Host: "edge.provider.com", Port: 443}
	p := seedRouteProposal(t, svc, dst)
	if _, err := svc.store.Mutate(ctx, func(st *contract.State) error {
		st.Records = []contract.Record{{ID: "exit-1", Server: "edge.provider.com", Port: 443}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(p.ID), Permanent: true}); err != nil {
		t.Fatal(err)
	}
	list, _ := svc.Handle(ctx, Request{Op: OpProposalsList})
	view := list.(ProposalsData).RejectedPermanently[0]
	if !view.DestinationRedacted || view.Destination.Host == "edge.provider.com" {
		t.Fatalf("redacted rejection view = %+v", view)
	}
	// State keeps the explicit entry as written, but the management view hides it.
	if got := svc.Snapshot().State.RejectedProposals[0].Destination.Host; got != "edge.provider.com" {
		t.Fatalf("stored rejection destination = %q", got)
	}
	// Temporary reject still leaves a pending-style decided entry; no permanent record.
	p2 := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "temp.example", Port: 443})
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(p2.ID)}); err != nil {
		t.Fatal(err)
	}
	if got := len(svc.Snapshot().State.RejectedProposals); got != 1 {
		t.Fatalf("temporary reject added a permanent entry: %d", got)
	}
}

func TestPermanentRejectionStateAndRestoreValidation(t *testing.T) {
	svc, _ := newPermanentRejectionService(t)
	ctx := context.Background()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "kept.example", Port: 443}
	valid := contract.RejectedProposal{
		ID: proposals.StableID(dst), Kind: contract.ProposalRoute, Destination: dst,
		RejectedAt: svc.now().UTC(), Note: "kept",
	}
	if _, err := svc.store.Mutate(ctx, func(st *contract.State) error {
		st.RejectedProposals = []contract.RejectedProposal{valid}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := svc.store.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Mutate(ctx, func(st *contract.State) error {
		st.RejectedProposals = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpRestore, Ref: ref.Path}); err != nil {
		t.Fatalf("restore valid rejection: %v", err)
	}
	if got := len(svc.Snapshot().State.RejectedProposals); got != 1 {
		t.Fatalf("restore did not bring back the rejection: %d", got)
	}

	// An orphan unroute rejection is format-valid but semantically meaningless;
	// restoring it prunes it and commits the pruned state.
	orphan := contract.RejectedProposal{
		ID: contract.ProposalID(proposals.StableUnrouteID("r-gone")), Kind: contract.ProposalUnroute,
		RuleID: "r-gone", Destination: dst, RejectedAt: svc.now().UTC(),
	}
	if _, err := svc.store.Mutate(ctx, func(st *contract.State) error {
		st.RejectedProposals = []contract.RejectedProposal{orphan}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	orphanRef, err := svc.store.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpRestore, Ref: orphanRef.Path}); err != nil {
		t.Fatalf("restore orphan rejection: %v", err)
	}
	if got := len(svc.Snapshot().State.RejectedProposals); got != 0 {
		t.Fatalf("orphan rejection survived restore: %d", got)
	}

	// Invalid IDs and non-canonical destinations are refused before restore.
	badID := valid
	badID.ID = "p-wrong"
	badHost := valid
	badHost.Destination.Host = "KEPT.EXAMPLE"
	badHost.ID = proposals.StableID(badHost.Destination)
	badNote := valid
	badNote.Note = "kept\x1b[31m"
	for name, bad := range map[string]contract.RejectedProposal{
		"wrong id": badID, "non-canonical host": badHost, "control note": badNote,
	} {
		if _, err := svc.store.Mutate(ctx, func(st *contract.State) error {
			st.RejectedProposals = []contract.RejectedProposal{bad}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		badRef, err := svc.store.Backup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Handle(ctx, Request{Op: OpRestore, Ref: badRef.Path}); err == nil {
			t.Errorf("%s: restore accepted an invalid permanent rejection", name)
		} else {
			var failure *contract.Failure
			if !errors.As(err, &failure) || failure.Kind != contract.StateCorrupt {
				t.Errorf("%s: restore error = %v, want state_corrupt", name, err)
			}
		}
	}
}

func TestPermanentRejectionLogsStayDestinationFree(t *testing.T) {
	st, paths := newServiceStore(t)
	var logs bytes.Buffer
	svc, err := NewService(context.Background(), Options{Store: st, Paths: paths, LogOutput: &logs})
	if err != nil {
		t.Fatal(err)
	}
	svc.diag = diagnostics.New(svc.diagnosticsOptions(fixedProber{now: svc.now}))
	t.Cleanup(func() { svc.diag.Close(context.Background()) })
	ctx := context.Background()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "private-log.example", Port: 443}
	p := seedRouteProposal(t, svc, dst)
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(p.ID), Permanent: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsUnreject, ID: string(p.ID)}); err != nil {
		t.Fatal(err)
	}
	text := logs.String()
	if !strings.Contains(text, "proposals.reject_permanent") || !strings.Contains(text, "kind=route") || !strings.Contains(text, "proposals.unreject") {
		t.Fatalf("permanent rejection actions were not logged: %q", text)
	}
	for _, forbidden := range []string{"private-log.example", string(p.ID)} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("log leaked %q: %q", forbidden, text)
		}
	}
}

func TestNewServiceRefusesInvalidPersistedRejection(t *testing.T) {
	st, paths := newServiceStore(t)
	ctx := context.Background()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "bad.example", Port: 443}
	valid := contract.RejectedProposal{
		ID: proposals.StableID(dst), Kind: contract.ProposalRoute, Destination: dst,
		RejectedAt: time.Now().UTC(),
	}
	badID := valid
	badID.ID = "p-wrong"
	badHost := valid
	badHost.Destination.Host = "BAD.EXAMPLE"
	badHost.ID = proposals.StableID(badHost.Destination)
	badNote := valid
	badNote.Note = "bad\x1b[31m"
	for name, bad := range map[string]contract.RejectedProposal{
		"wrong id": badID, "non-canonical host": badHost, "control note": badNote,
	} {
		if _, err := st.Mutate(ctx, func(state *contract.State) error {
			state.RejectedProposals = []contract.RejectedProposal{bad}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		_, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
		if err == nil {
			t.Errorf("%s: NewService accepted invalid persisted rejections", name)
			continue
		}
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.StateCorrupt {
			t.Errorf("%s: NewService rejection error = %v, want state_corrupt", name, err)
		}
	}
}
