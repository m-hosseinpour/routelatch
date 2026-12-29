package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/proposals"
	"routelatch/internal/store"
)

type proposalDecisionStub struct {
	reqs []control.Request
}

func (h *proposalDecisionStub) Handle(_ context.Context, req control.Request) (any, error) {
	h.reqs = append(h.reqs, req)
	switch req.Op {
	case control.OpProposalsReject:
		if req.Permanent {
			return control.ProposalStatusData{Status: contract.ProposalRejectedPermanently}, nil
		}
		return control.ProposalStatusData{Status: contract.ProposalRejected}, nil
	case control.OpProposalsUnreject:
		if req.ID == "p-missing" {
			return nil, control.NotFound("permanent rejection")
		}
		return control.ProposalStatusData{Status: contract.ProposalUnrejected}, nil
	default:
		return nil, &contract.Failure{Kind: contract.Unsupported, Path: contract.PathLocal, Op: req.Op, Message: "unexpected op"}
	}
}

func TestCLIProposalRejectPermanentAndUnrejectRequests(t *testing.T) {
	dir := t.TempDir()
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	handler := &proposalDecisionStub{}
	srv, err := control.NewServer(control.ServerOptions{Path: paths.Socket, Handler: handler, AllowStale: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	rejected := runCLI(t, dir, "proposals", "reject", "--permanent", "--note", "once", "p-1")
	if rejected.code != 0 || !rejected.env.OK || rejected.env.Command != "proposals reject" {
		t.Fatalf("reject --permanent = %d %+v stderr=%s", rejected.code, rejected.env, rejected.stderr)
	}
	data, _ := rejected.env.Data.(map[string]any)
	if data["status"] != string(contract.ProposalRejectedPermanently) {
		t.Fatalf("reject --permanent status = %v", data["status"])
	}
	temporary := runCLI(t, dir, "proposals", "reject", "p-2")
	if temporary.code != 0 {
		t.Fatalf("temporary reject = %d %+v", temporary.code, temporary.env)
	}
	unreject := runCLI(t, dir, "proposals", "un-reject", "p-3")
	if unreject.code != 0 || !unreject.env.OK || unreject.env.Command != "proposals un-reject" {
		t.Fatalf("un-reject = %d %+v", unreject.code, unreject.env)
	}
	missing := runCLI(t, dir, "proposals", "un-reject", "p-missing")
	if missing.code != 5 || missing.env.Error == nil || missing.env.Error.Kind != contract.NotFound {
		t.Fatalf("un-reject missing = %d %+v, want exit 5 not_found", missing.code, missing.env)
	}

	if len(handler.reqs) != 4 {
		t.Fatalf("requests = %+v, want 4", handler.reqs)
	}
	if got := handler.reqs[0]; got.Op != control.OpProposalsReject || got.ID != "p-1" || !got.Permanent || got.Note != "once" {
		t.Fatalf("reject --permanent request = %+v", got)
	}
	if got := handler.reqs[1]; got.Op != control.OpProposalsReject || got.ID != "p-2" || got.Permanent {
		t.Fatalf("temporary reject request = %+v", got)
	}
	if got := handler.reqs[2]; got.Op != control.OpProposalsUnreject || got.ID != "p-3" {
		t.Fatalf("un-reject request = %+v", got)
	}
}

func TestCLIProposalPermanentHelpAndUsage(t *testing.T) {
	dir := t.TempDir()
	help := runCLI(t, dir, "help", "proposals", "reject")
	if help.code != 0 || !strings.Contains(help.stderr, "--permanent") || !strings.Contains(help.stderr, "default: off") {
		t.Fatalf("help proposals reject = %d:\n%s", help.code, help.stderr)
	}
	unrejectHelp := runCLI(t, dir, "help", "proposals", "un-reject")
	if unrejectHelp.code != 0 || !strings.Contains(unrejectHelp.stderr, "proposals un-reject <proposal-id>") {
		t.Fatalf("help proposals un-reject = %d:\n%s", unrejectHelp.code, unrejectHelp.stderr)
	}
	diagnoseHelp := runCLI(t, dir, "help", "diagnose")
	if diagnoseHelp.code != 0 || !strings.Contains(diagnoseHelp.stderr, "permanently_rejected") {
		t.Fatalf("help diagnose = %d:\n%s", diagnoseHelp.code, diagnoseHelp.stderr)
	}
	if got := runCLI(t, dir, "proposals", "un-reject"); got.code != 2 {
		t.Fatalf("un-reject without id exit = %d, want 2", got.code)
	}
	if got := runCLI(t, dir, "proposals", "reject", "--permanent"); got.code != 2 {
		t.Fatalf("reject --permanent without id exit = %d, want 2", got.code)
	}
	// Without a service the parsed permanent reject reaches the stopped check.
	if got := runCLI(t, dir, "proposals", "reject", "--permanent", "p-1"); got.code != 3 || got.env.Command != "proposals reject" {
		t.Fatalf("offline reject --permanent = %d %+v", got.code, got.env)
	}
	if got := runCLI(t, dir, "proposals", "un-reject", "p-1"); got.code != 3 || got.env.Command != "proposals un-reject" {
		t.Fatalf("offline un-reject = %d %+v", got.code, got.env)
	}
}

func TestProposalsListHumanShowsRejectedSeparately(t *testing.T) {
	var out, errOut bytes.Buffer
	c := &cli{stdout: &out, stderr: &errOut}
	c.human(contract.Envelope{SchemaVersion: 1, OK: true, Command: "proposals list", Data: map[string]any{
		"proposals": []any{},
		"rejected_permanently": []any{
			map[string]any{
				"id": "p-1", "kind": "route", "rejected_at": "2026-12-29T10:00:00Z",
				"destination": map[string]any{"kind": "domain", "host": "rejected.example", "port": 443},
			},
			map[string]any{
				"id": "p-2", "kind": "route", "rejected_at": "2026-12-29T10:05:00Z",
				"destination":          map[string]any{"kind": "domain", "host": "hidden.example", "port": 443},
				"destination_redacted": true,
			},
		},
	}})
	text := out.String()
	if !strings.Contains(text, "no proposals") || !strings.Contains(text, "permanently rejected:") ||
		!strings.Contains(text, "p-1") || !strings.Contains(text, "rejected.example") ||
		!strings.Contains(text, control.PoolExitDestinationLabel) || strings.Contains(text, "hidden.example") {
		t.Fatalf("human proposals list =\n%s", text)
	}
}

func TestMenuPermanentRejectMapping(t *testing.T) {
	args, ok := menuCommand("proposals.reject_permanent", "p-1", "", "")
	if !ok || strings.Join(args, " ") != "proposals reject --permanent p-1" {
		t.Fatalf("permanent reject mapping = %v, %v", args, ok)
	}
	args, ok = menuCommand("proposals.unreject", "p-1", "", "")
	if !ok || strings.Join(args, " ") != "proposals un-reject p-1" {
		t.Fatalf("unreject mapping = %v, %v", args, ok)
	}
}

func TestCLIOfflineRestoreValidatesAndPrunesPermanentRejections(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rlcli")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ctx := context.Background()
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	open := func() *store.Store {
		t.Helper()
		st, err := store.Open(store.Options{Paths: paths})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	dst := contract.Destination{Kind: contract.DestDomain, Host: "offline-rejected.example", Port: 443}
	valid := contract.RejectedProposal{
		ID: proposals.StableID(dst), Kind: contract.ProposalRoute, Destination: dst,
		RejectedAt: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC), Note: "offline",
	}
	st := open()
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = []contract.RejectedProposal{valid}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := st.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := runCLI(t, dir, "restore", ref.Path); res.code != 0 || !res.env.OK {
		t.Fatalf("offline restore valid rejection = %d %+v", res.code, res.env)
	}
	if loaded, err := open().Load(ctx); err != nil {
		t.Fatal(err)
	} else if len(loaded.State.RejectedProposals) != 1 || loaded.State.RejectedProposals[0].ID != valid.ID {
		t.Fatalf("offline restore lost rejections = %+v", loaded.State.RejectedProposals)
	}

	// An invalid rejection is refused before the live state changes.
	st = open()
	bad := valid
	bad.ID = "p-wrong"
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = []contract.RejectedProposal{bad}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	badRef, err := st.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	badRestore := runCLI(t, dir, "restore", badRef.Path)
	if badRestore.code != 10 || badRestore.env.Error == nil || badRestore.env.Error.Kind != contract.StateCorrupt {
		t.Fatalf("offline restore invalid rejection = %d %+v, want state_corrupt", badRestore.code, badRestore.env)
	}
	if loaded, err := open().Load(ctx); err != nil {
		t.Fatal(err)
	} else if len(loaded.State.RejectedProposals) != 0 {
		t.Fatalf("failed offline restore changed state: %+v", loaded.State.RejectedProposals)
	}

	// An orphan unroute rejection in a backup is pruned by offline restore.
	orphan := contract.RejectedProposal{
		ID: contract.ProposalID(proposals.StableUnrouteID("r-gone")), Kind: contract.ProposalUnroute,
		RuleID: "r-gone", Destination: dst, RejectedAt: valid.RejectedAt,
	}
	st = open()
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = []contract.RejectedProposal{valid, orphan}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	orphanRef, err := st.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.RejectedProposals = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if res := runCLI(t, dir, "restore", orphanRef.Path); res.code != 0 || !res.env.OK {
		t.Fatalf("offline restore orphan = %d %+v", res.code, res.env)
	}
	if loaded, err := open().Load(ctx); err != nil {
		t.Fatal(err)
	} else if len(loaded.State.RejectedProposals) != 1 || loaded.State.RejectedProposals[0].ID != valid.ID {
		t.Fatalf("offline restore orphan pruning = %+v", loaded.State.RejectedProposals)
	}
}

func TestCLIPermanentRejectionSurvivesRestartAndUnreject(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rlcli")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	svc, srv := startNetworkService(t, dir)
	target := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(closedLoopbackPort(t))))
	diag := runCLI(t, dir, "diagnose", target)
	if diag.code != 0 || !diag.env.OK {
		t.Fatalf("diagnose exit = %d: %+v", diag.code, diag.env)
	}
	diagData, _ := diag.env.Data.(map[string]any)
	proposalID, _ := diagData["proposal_id"].(string)
	if proposalID == "" {
		t.Fatalf("diagnose produced no proposal: %+v", diagData)
	}
	rejected := runCLI(t, dir, "proposals", "reject", "--permanent", "--note", "forever", proposalID)
	if rejected.code != 0 || !rejected.env.OK {
		t.Fatalf("reject --permanent exit = %d: %+v stderr=%s", rejected.code, rejected.env, rejected.stderr)
	}
	rejectData, _ := rejected.env.Data.(map[string]any)
	if rejectData["status"] != string(contract.ProposalRejectedPermanently) {
		t.Fatalf("reject --permanent status = %v", rejectData["status"])
	}
	checkList := func(want int) string {
		t.Helper()
		list := runCLI(t, dir, "proposals", "list")
		if list.code != 0 || !list.env.OK {
			t.Fatalf("proposals list exit = %d: %+v", list.code, list.env)
		}
		data, _ := list.env.Data.(map[string]any)
		if proposals, _ := data["proposals"].([]any); len(proposals) != 0 {
			t.Fatalf("proposals list still has pending proposals: %+v", proposals)
		}
		rejs, _ := data["rejected_permanently"].([]any)
		if len(rejs) != want {
			t.Fatalf("rejected_permanently = %d, want %d (%+v)", len(rejs), want, rejs)
		}
		if want == 1 {
			row, _ := rejs[0].(map[string]any)
			if row["id"] != proposalID || row["note"] != "forever" {
				t.Fatalf("rejected row = %+v", row)
			}
		}
		return list.stdout
	}
	checkList(1)
	// The explicit list is stored in state.json (D92), while logs stay
	// destination-free.
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	state, err := os.ReadFile(paths.State)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(state), `"rejected_proposals"`) || !strings.Contains(string(state), proposalID) {
		t.Fatalf("state file missing the explicit rejection list:\n%s", state)
	}
	if logRaw, err := os.ReadFile(paths.LogDir + "/routelatch.log"); err == nil && strings.Contains(string(logRaw), target) {
		t.Fatalf("log leaked the rejected destination %q", target)
	}

	_ = srv.Close()
	_ = svc.Close(context.Background())

	svc2, srv2 := startNetworkService(t, dir)
	defer func() {
		_ = srv2.Close()
		_ = svc2.Close(context.Background())
	}()
	checkList(1)
	// A new manual diagnose for the rejected destination reports the reason
	// without creating a proposal (a fresh service has no manual cooldown).
	again := runCLI(t, dir, "diagnose", target)
	if again.code != 0 || !again.env.OK {
		t.Fatalf("rejected diagnose exit = %d: %+v", again.code, again.env)
	}
	againData, _ := again.env.Data.(map[string]any)
	if againData["eligible"] != false || againData["reason"] != "permanently_rejected" {
		t.Fatalf("rejected diagnose = %+v", againData)
	}
	if _, ok := againData["proposal_id"]; ok {
		t.Fatalf("rejected diagnose still returned a proposal: %+v", againData)
	}
	unreject := runCLI(t, dir, "proposals", "un-reject", proposalID)
	if unreject.code != 0 || !unreject.env.OK {
		t.Fatalf("un-reject exit = %d: %+v", unreject.code, unreject.env)
	}
	checkList(0)
}
