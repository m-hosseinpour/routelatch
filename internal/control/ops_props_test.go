package control

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/routing"
)

// newProposalService wires the in-memory proposal registry to the diagnostics
// manager so acceptProposal can run offline, without a listener or a probe.
func newProposalService(t *testing.T) *Service {
	t.Helper()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	svc.diag = diagnostics.New(diagnostics.Options{Store: svc.props})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })
	return svc
}

func seedRouteProposal(t *testing.T, svc *Service, dst contract.Destination) contract.Proposal {
	t.Helper()
	host := dst.Host
	if dst.Kind == contract.DestIP {
		host = dst.Addr.Unmap().String()
	}
	p, created, err := svc.props.Upsert(dst, contract.Evidence{
		Kind:      contract.EvidenceDirectRefused,
		Outcome:   contract.OutcomeRefused,
		ProbeKind: contract.ProbeDirectTCP,
		Address:   net.JoinHostPort(host, "443"),
	}, "")
	if err != nil {
		t.Fatalf("seed proposal: %v", err)
	}
	if !created {
		t.Fatal("seed proposal was not created")
	}
	return p
}

func acceptViaHandle(t *testing.T, svc *Service, id contract.ProposalID, kind string) (ProposalAcceptData, error) {
	t.Helper()
	out, err := svc.Handle(context.Background(), Request{Op: OpProposalsAccept, ID: string(id), RuleKind: kind})
	if err != nil {
		return ProposalAcceptData{}, err
	}
	data, ok := out.(ProposalAcceptData)
	if !ok {
		t.Fatalf("proposals.accept returned %T, want ProposalAcceptData", out)
	}
	return data, nil
}

func proposalStatus(t *testing.T, svc *Service, id contract.ProposalID) contract.ProposalStatus {
	t.Helper()
	p, ok := svc.props.Get(id)
	if !ok {
		t.Fatalf("proposal %s disappeared from the registry", id)
	}
	return p.Status
}

func requireUsageError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("request was accepted, want a protocol error")
	}
	var opErr *OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("error = %v (%T), want *OpError", err, err)
	}
	if opErr.Exit != contract.ExitUsage {
		t.Fatalf("exit = %d, want usage %d: %v", opErr.Exit, contract.ExitUsage, err)
	}
}

// probeRecording counts manual probe runs so a refusal can be proven not to
// have reached the prober.
type probeRecording struct {
	fixedProber
	runs *int
}

func (p probeRecording) Run(ctx context.Context, req contract.ProbeRequest) (contract.ProbeResult, error) {
	*p.runs++
	return p.fixedProber.Run(ctx, req)
}

func TestStatusReportsPendingProposalCountAdditively(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Diagnostics.PendingProposals == nil || *status.Diagnostics.PendingProposals != 0 {
		t.Fatalf("empty pending proposals = %v, want a known 0", status.Diagnostics.PendingProposals)
	}
	dst := contract.Destination{Kind: contract.DestDomain, Host: "count.example", Port: 443}
	p := seedRouteProposal(t, svc, dst)
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Diagnostics.PendingProposals == nil || *status.Diagnostics.PendingProposals != 1 {
		t.Fatalf("pending proposals = %v, want 1", status.Diagnostics.PendingProposals)
	}
	rule, err := svc.addRule(ctx, Request{Input: "count-unroute.example"})
	if err != nil {
		t.Fatalf("seed unroute rule: %v", err)
	}
	unrouteDst := contract.Destination{Kind: contract.DestDomain, Host: "count-unroute.example", Port: 443}
	unroute, _, err := svc.props.SuggestUnroute(rule.Rule.ID, unrouteDst, "")
	if err != nil {
		t.Fatalf("seed unroute suggestion: %v", err)
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Diagnostics.PendingProposals == nil || *status.Diagnostics.PendingProposals != 2 {
		t.Fatalf("pending proposals with unroute = %v, want 2", status.Diagnostics.PendingProposals)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"pending_proposals":2`) {
		t.Fatalf("status JSON missing pending_proposals:2: %s", raw)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(p.ID)}); err != nil {
		t.Fatal(err)
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Diagnostics.PendingProposals == nil || *status.Diagnostics.PendingProposals != 1 {
		t.Fatalf("pending proposals after route reject = %v, want 1 (unroute still pending)", status.Diagnostics.PendingProposals)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(unroute.ID)}); err != nil {
		t.Fatal(err)
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Diagnostics.PendingProposals == nil || *status.Diagnostics.PendingProposals != 0 {
		t.Fatalf("pending proposals after both rejects = %v, want 0", status.Diagnostics.PendingProposals)
	}
}

// TestStalePoolEndpointProposalIsRedactedAndRecheckable covers proposals
// recorded before their destination became an imported pool exit: the view
// hides the endpoint, its port and any derived suffix in list, recheck and
// unroute paths while preserving the destination kind. Accept is refused, but
// recheck stays available (D65), and reject still works.
func TestStalePoolEndpointProposalIsRedactedAndRecheckable(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	const (
		endpointHost = "pool.example.com"
		endpointIP   = "203.0.113.9"
		endpointPort = 8443
	)
	domainDst := contract.Destination{Kind: contract.DestDomain, Host: endpointHost, Port: endpointPort}
	ipDst := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr(endpointIP), Port: endpointPort}
	domainProposal := seedRouteProposal(t, svc, domainDst)
	ipProposal := seedRouteProposal(t, svc, ipDst)
	normalDst := contract.Destination{Kind: contract.DestDomain, Host: "api.ordinary.example", Port: 443}
	normal := seedRouteProposal(t, svc, normalDst)
	rule, err := svc.addRule(ctx, Request{Input: "stale-unroute.example"})
	if err != nil {
		t.Fatalf("seed unroute rule: %v", err)
	}
	unroute, _, err := svc.props.SuggestUnroute(rule.Rule.ID, domainDst, "")
	if err != nil {
		t.Fatalf("seed unroute suggestion: %v", err)
	}

	// The sources are imported after the proposals already exist.
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{
		{ID: "exit-domain", Server: endpointHost, Port: 443},
		{ID: "exit-ip", Server: endpointIP, Port: 443},
	}
	svc.snap.Store(&snap)

	svc.diag.Close(ctx)
	runs := 0
	svc.diag = diagnostics.New(svc.diagnosticsOptions(probeRecording{fixedProber{now: svc.now}, &runs}))
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	out, err := svc.Handle(ctx, Request{Op: OpProposalsList})
	if err != nil {
		t.Fatalf("proposals list: %v", err)
	}
	if runs != 0 {
		t.Fatalf("proposals list ran %d probes; listing must not probe", runs)
	}
	list := out.(ProposalsData)
	byID := make(map[contract.ProposalID]ProposalView, len(list.Proposals))
	for _, v := range list.Proposals {
		byID[v.ID] = v
	}
	requireRedacted := func(t *testing.T, got ProposalView) {
		t.Helper()
		if !got.DestinationRedacted {
			t.Fatalf("view = %#v, want destination_redacted", got)
		}
		if got.Suffix != "" {
			t.Fatalf("view = %#v, want an empty suffix", got)
		}
		if got.Destination.Port != 0 {
			t.Fatalf("view = %#v, want no port", got)
		}
	}
	for _, tc := range []struct {
		name string
		id   contract.ProposalID
		kind contract.DestKind
	}{
		{"hostname endpoint", domainProposal.ID, contract.DestDomain},
		{"IP endpoint", ipProposal.ID, contract.DestIP},
	} {
		got := byID[tc.id]
		requireRedacted(t, got)
		if got.Destination.Kind != tc.kind {
			t.Fatalf("%s view kind = %s, want the original %s", tc.name, got.Destination.Kind, tc.kind)
		}
	}
	if got := byID[domainProposal.ID]; got.Destination.Host != PoolExitDestinationLabel {
		t.Fatalf("hostname redacted host = %q, want the display marker", got.Destination.Host)
	}
	if got := byID[ipProposal.ID]; got.Destination.Host != "" || got.Destination.Addr.IsValid() {
		t.Fatalf("IP redacted destination = %#v, want address hidden", got.Destination)
	}
	got := byID[contract.ProposalID(unroute.ID)]
	requireRedacted(t, got)
	if got.Destination.Kind != contract.DestDomain || got.Destination.Host != PoolExitDestinationLabel {
		t.Fatalf("stale unroute view = %#v, want the redacted domain marker", got)
	}
	if got := byID[normal.ID]; got.Destination != normalDst || got.Suffix != "ordinary.example" || got.DestinationRedacted {
		t.Fatalf("normal view = %#v, want unchanged destination and suffix", got)
	}

	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("marshal proposals: %v", err)
	}
	for _, leak := range []string{endpointHost, endpointIP, "8443"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("proposal list leaks %q:\n%s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), normalDst.Host) {
		t.Fatalf("proposal list lost the ordinary destination:\n%s", raw)
	}
	if !strings.Contains(string(raw), `"destination_redacted":true`) {
		t.Fatalf("proposal list is missing the additive redaction field:\n%s", raw)
	}
	normalRaw, err := json.Marshal(byID[normal.ID])
	if err != nil {
		t.Fatalf("marshal normal proposal: %v", err)
	}
	if strings.Contains(string(normalRaw), "destination_redacted") {
		t.Fatalf("normal proposal gained the additive field:\n%s", normalRaw)
	}

	// Recheck stays available for a stale proposal (D65), but its payload uses
	// the same redacted view: the probe target is never echoed back. The probe
	// still runs, yet the destination must not become eligible and no evidence
	// may be appended.
	for _, id := range []contract.ProposalID{domainProposal.ID, ipProposal.ID} {
		before, ok := svc.props.Get(id)
		if !ok {
			t.Fatalf("recheck target %s disappeared", id)
		}
		out, err := svc.Handle(ctx, Request{Op: OpProposalsRecheck, ID: string(id)})
		if err != nil {
			t.Fatalf("recheck stale proposal %s: %v", id, err)
		}
		data, ok := out.(ProposalRecheckData)
		if !ok {
			t.Fatalf("recheck returned %T, want ProposalRecheckData", out)
		}
		requireRedacted(t, data.Proposal)
		if data.Eligible || data.EvidenceAdded || data.Reason != diagnostics.ReasonPoolEndpoint {
			t.Fatalf("recheck of stale proposal %s = %#v, want ineligible with pool_endpoint and no evidence", id, data)
		}
		after, ok := svc.props.Get(id)
		if !ok {
			t.Fatalf("recheck target %s disappeared", id)
		}
		if len(after.Evidence) != len(before.Evidence) {
			t.Fatalf("recheck of stale proposal %s appended evidence: %d -> %d", id, len(before.Evidence), len(after.Evidence))
		}
		if after.Status != contract.ProposalPending {
			t.Fatalf("recheck of stale proposal %s changed status to %s", id, after.Status)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatalf("marshal recheck: %v", err)
		}
		for _, leak := range []string{endpointHost, endpointIP, "8443"} {
			if strings.Contains(string(raw), leak) {
				t.Fatalf("recheck payload leaks %q:\n%s", leak, raw)
			}
		}
	}
	if runs == 0 {
		t.Fatal("recheck of a stale proposal did not run a probe")
	}

	// Accept is closed for both endpoint kinds.
	for _, id := range []contract.ProposalID{domainProposal.ID, ipProposal.ID} {
		_, err = acceptViaHandle(t, svc, id, "")
		var failure *contract.Failure
		if !errors.As(err, &failure) || failure.Kind != contract.PolicyDenied {
			t.Fatalf("accept pool endpoint %s = %v, want policy_denied", id, err)
		}
		for _, leak := range []string{endpointHost, endpointIP, "8443"} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("accept refusal leaks %q: %v", leak, err)
			}
		}
		if got := proposalStatus(t, svc, id); got != contract.ProposalPending {
			t.Fatalf("refused accept changed %s to %s", id, got)
		}
	}
	// A hostname endpoint never advertises suffix acceptance, and asking for
	// one is still refused.
	if got := byID[domainProposal.ID].Suffix; got != "" {
		t.Fatalf("stale hostname suffix hint = %q, want empty", got)
	}
	_, err = acceptViaHandle(t, svc, domainProposal.ID, string(contract.RuleDomainSuffix))
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PolicyDenied {
		t.Fatalf("suffix accept pool endpoint = %v, want policy_denied", err)
	}

	out, err = svc.Handle(ctx, Request{Op: OpProposalsReject, ID: string(ipProposal.ID)})
	if err != nil {
		t.Fatalf("reject stale proposal: %v", err)
	}
	if status := out.(ProposalStatusData).Status; status != contract.ProposalRejected {
		t.Fatalf("reject status = %s, want rejected", status)
	}
	if got := proposalStatus(t, svc, ipProposal.ID); got != contract.ProposalRejected {
		t.Fatalf("stale proposal status = %s, want rejected", got)
	}

	// A redacted unroute suggestion stays acceptable: accepting it only removes
	// the approved rule, and its hidden destination is never needed.
	out, err = svc.Handle(ctx, Request{Op: OpProposalsAccept, ID: string(unroute.ID)})
	if err != nil {
		t.Fatalf("accept redacted unroute: %v", err)
	}
	accepted, ok := out.(ProposalAcceptData)
	if !ok || accepted.RuleID != rule.Rule.ID {
		t.Fatalf("redacted unroute accept = %#v, want rule %s", out, rule.Rule.ID)
	}
	if got := proposalStatus(t, svc, contract.ProposalID(unroute.ID)); got != contract.ProposalAccepted {
		t.Fatalf("redacted unroute status = %s, want accepted", got)
	}
	for _, existing := range svc.Snapshot().State.Rules {
		if existing.ID == rule.Rule.ID {
			t.Fatalf("redacted unroute accept left rule %s in place", rule.Rule.ID)
		}
	}

	// Clear still removes redacted rows; it touches registry memory only.
	out, err = svc.Handle(ctx, Request{Op: OpProposalsClearAll})
	if err != nil {
		t.Fatalf("clear all proposals: %v", err)
	}
	if cleared := out.(ProposalStatusData).Cleared; cleared != 4 {
		t.Fatalf("clear all removed %d proposals, want 4", cleared)
	}
	for _, id := range []contract.ProposalID{domainProposal.ID, ipProposal.ID} {
		if _, ok := svc.props.Get(id); ok {
			t.Fatalf("cleared stale proposal %s is still present", id)
		}
	}
}

// TestProposalViewNormalJSONUnchanged pins the normal view bytes: the additive
// destination_redacted field is omitted, so existing consumers see exactly the
// documented proposal shape.
func TestProposalViewNormalJSONUnchanged(t *testing.T) {
	svc := newProposalService(t)
	expires := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	view := svc.proposalView("p-normal", contract.ProposalRoute, "", contract.Destination{
		Kind: contract.DestDomain, Host: "api.ordinary.example", Port: 443,
	}, contract.ProposalPending, expires, "", nil)
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal normal view: %v", err)
	}
	want := `{"id":"p-normal","kind":"route","destination":{"kind":"domain","host":"api.ordinary.example","port":443},"status":"pending","expires_at":"2026-12-14T10:00:00Z","suffix":"ordinary.example"}`
	if string(raw) != want {
		t.Fatalf("normal view JSON changed:\n got %s\nwant %s", raw, want)
	}
}

func TestPoolEndpointDiagnoseAndAcceptAreRefused(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{{ID: "exit-1", Server: "pool.example.com", Port: 443}}
	svc.snap.Store(&snap)

	svc.diag.Close(context.Background())
	svc.diag = diagnostics.New(diagnostics.Options{
		Prober:         fixedProber{now: svc.now},
		Store:          svc.props,
		IsPoolEndpoint: svc.poolEndpoint,
		Clock:          svc.now,
	})
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	out, err := svc.Handle(ctx, Request{Op: OpDiagnose, Input: "pool.example.com:443"})
	if err != nil {
		t.Fatalf("diagnose pool endpoint: %v", err)
	}
	data, ok := out.(DiagnoseData)
	if !ok {
		t.Fatalf("diagnose returned %T, want DiagnoseData", out)
	}
	if data.Eligible || data.Reason != diagnostics.ReasonPoolEndpoint || data.ProposalID != "" {
		t.Fatalf("pool endpoint diagnose = %#v, want ineligible with pool_endpoint", data)
	}
	if got := len(svc.props.List()); got != 0 {
		t.Fatalf("pool endpoint diagnose stored %d proposals", got)
	}

	ordinary, err := svc.diagnose(ctx, Request{Input: "ordinary.example.com:443"})
	if err != nil {
		t.Fatalf("diagnose ordinary destination: %v", err)
	}
	if !ordinary.Eligible || ordinary.ProposalID == "" {
		t.Fatalf("ordinary diagnose = %#v, want a proposal", ordinary)
	}

	// A proposal recorded before the destination became a pool endpoint is
	// still refusable: accept must not create a rule that targets the exit.
	p := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "pool.example.com", Port: 80})
	_, err = acceptViaHandle(t, svc, p.ID, "")
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PolicyDenied {
		t.Fatalf("accept pool endpoint error = %v, want policy_denied", err)
	}
	if got := proposalStatus(t, svc, p.ID); got != contract.ProposalPending {
		t.Fatalf("refused accept changed the proposal status to %s", got)
	}
	if got := len(svc.Snapshot().State.Rules); got != 0 {
		t.Fatalf("refused accept created %d rules", got)
	}

	// A decided proposal keeps its status error even when its destination is a
	// pool endpoint; the endpoint guard only pre-empts a pending acceptance.
	if err := svc.props.Reject(p.ID, ""); err != nil {
		t.Fatalf("reject seed proposal: %v", err)
	}
	_, err = acceptViaHandle(t, svc, p.ID, "")
	var statusErr *OpError
	if !errors.As(err, &statusErr) || statusErr.Exit != contract.ExitConflict {
		t.Fatalf("decided endpoint accept error = %v, want the status conflict", err)
	}
}

func TestDiagnosticsOptionsWirePoolEndpoint(t *testing.T) {
	svc := newProposalService(t)
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{{ID: "exit-1", Server: "pool.example.com", Port: 443}}
	svc.snap.Store(&snap)

	diag := diagnostics.New(svc.diagnosticsOptions(fixedProber{now: svc.now}))
	t.Cleanup(func() { diag.Close(context.Background()) })
	res, err := diag.Diagnose(context.Background(), contract.Destination{Kind: contract.DestDomain, Host: "pool.example.com", Port: 443})
	if err != nil {
		t.Fatalf("diagnose through production options: %v", err)
	}
	if res.Eligible || res.Reason != diagnostics.ReasonPoolEndpoint || res.ProposalID != "" {
		t.Fatalf("production options diagnose = %#v, want pool_endpoint refusal", res)
	}
	if got := len(svc.props.List()); got != 0 {
		t.Fatalf("production options recorded %d proposals", got)
	}
}

func TestStartNetworkWiresPoolEndpoint(t *testing.T) {
	svc, ctx := configuredService(t)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{{ID: "exit-1", Server: "pool.example.com", Port: 443}}
	svc.snap.Store(&snap)
	if svc.diag == nil {
		t.Fatal("StartNetwork left diagnostics unwired")
	}
	ok, reason := svc.diag.Evaluate(ctx, diagnostics.FailureEvent{Failure: &contract.Failure{
		Kind: contract.ConnectRefused, Path: contract.PathDirect,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "pool.example.com", Port: 443},
	}})
	if ok || reason != diagnostics.ReasonPoolEndpoint {
		t.Fatalf("StartNetwork diagnostics evaluate = %t %q, want pool_endpoint", ok, reason)
	}
}

func TestAcceptProposalSuffixRefusesPoolEndpointCoverage(t *testing.T) {
	svc := newProposalService(t)
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{{ID: "exit-1", Server: "edge.provider.com", Port: 443}}
	svc.snap.Store(&snap)
	dst := contract.Destination{Kind: contract.DestDomain, Host: "api.provider.com", Port: 443}
	p := seedRouteProposal(t, svc, dst)

	_, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix))
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PolicyDenied {
		t.Fatalf("suffix accept covering a pool endpoint = %v, want policy_denied", err)
	}
	if got := proposalStatus(t, svc, p.ID); got != contract.ProposalPending {
		t.Fatalf("refused suffix accept changed the proposal status to %s", got)
	}
	if got := len(svc.Snapshot().State.Rules); got != 0 {
		t.Fatalf("refused suffix accept created %d rules", got)
	}

	// The exact accept is still available: it creates api.provider.com, which
	// does not cover the exit endpoint edge.provider.com.
	data, err := acceptViaHandle(t, svc, p.ID, "")
	if err != nil {
		t.Fatalf("exact accept after refused suffix: %v", err)
	}
	if data.RuleID == "" {
		t.Fatal("exact accept returned no rule id")
	}
	rules := svc.Snapshot().State.Rules
	if len(rules) != 1 || rules[0].Host != "api.provider.com" || rules[0].Kind != contract.RuleDomain {
		t.Fatalf("exact rule = %+v, want an exact api.provider.com domain rule", rules)
	}
	if _, ok := routing.Match(rules, contract.Destination{Kind: contract.DestDomain, Host: "edge.provider.com"}); ok {
		t.Fatal("the exact accepted rule covers the pool exit endpoint")
	}
}

// TestClearAllProposalsRemovesEveryStatusAndKeepsRules covers the explicit
// all-clear operation: pending, decided and suggestion records go, while
// approved rules and routing state stay exactly as they were.
func TestClearAllProposalsRemovesEveryStatusAndKeepsRules(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	added, err := svc.addRule(ctx, Request{Input: "keep.example"})
	if err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	keepDst := contract.Destination{Kind: contract.DestDomain, Host: "keep.example", Port: 443}
	accepted := seedRouteProposal(t, svc, keepDst)
	if _, err := acceptViaHandle(t, svc, accepted.ID, ""); err != nil {
		t.Fatalf("accept seed proposal: %v", err)
	}
	seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "pending.example", Port: 443})
	rejected := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "rejected.example", Port: 443})
	if err := svc.props.Reject(rejected.ID, "not now"); err != nil {
		t.Fatalf("reject seed proposal: %v", err)
	}
	if _, _, err := svc.props.SuggestUnroute(added.Rule.ID, keepDst, ""); err != nil {
		t.Fatalf("seed unroute suggestion: %v", err)
	}
	if got := len(svc.props.List()) + len(svc.props.ListUnroutes()); got != 4 {
		t.Fatalf("seeded proposals = %d, want 4", got)
	}

	out, err := svc.Handle(ctx, Request{Op: OpProposalsClearAll})
	if err != nil {
		t.Fatalf("clear all: %v", err)
	}
	data, ok := out.(ProposalStatusData)
	if !ok || data.Cleared != 4 {
		t.Fatalf("clear all returned %#v, want 4 cleared", out)
	}
	if got := len(svc.props.List()) + len(svc.props.ListUnroutes()); got != 0 {
		t.Fatalf("proposals after clear all = %d, want 0", got)
	}
	rules := svc.Snapshot().State.Rules
	if len(rules) != 1 || rules[0].ID != added.Rule.ID || rules[0].Host != "keep.example" {
		t.Fatalf("rules after clear all = %+v, want the untouched keep.example rule", rules)
	}
	if _, ok := routing.Match(rules, keepDst); !ok {
		t.Fatal("clear all removed an approved rule from routing")
	}

	out, err = svc.Handle(ctx, Request{Op: OpProposalsClearAll})
	if err != nil {
		t.Fatalf("second clear all: %v", err)
	}
	if data, ok := out.(ProposalStatusData); !ok || data.Cleared != 0 {
		t.Fatalf("second clear all returned %#v, want 0 cleared", out)
	}
}

// TestAcceptProposalDomainSuffix covers the tray's "Accept as domain suffix"
// request end to end through the protocol handler: one suffix rule on the
// proposal's registrable domain (the same host when it is already eTLD+1), the
// proposal consumed, and a replay refused without a duplicate rule.
func TestAcceptProposalDomainSuffix(t *testing.T) {
	svc := newProposalService(t)
	dst := contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443}
	p := seedRouteProposal(t, svc, dst)

	data, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix))
	if err != nil {
		t.Fatalf("accept suffix: %v", err)
	}
	if data.RuleID == "" {
		t.Fatal("accept returned no rule id")
	}
	rules := svc.Snapshot().State.Rules
	if len(rules) != 1 {
		t.Fatalf("rules = %+v, want exactly one", rules)
	}
	rule := rules[0]
	if rule.ID != data.RuleID || rule.Kind != contract.RuleDomainSuffix || rule.Host != "example.com" {
		t.Fatalf("rule = %+v, want id %s kind domain_suffix host example.com", rule, data.RuleID)
	}
	if rule.Origin != contract.RuleOriginUser || rule.AddedAt.IsZero() {
		t.Fatalf("rule provenance = %+v, want a user rule with an added_at", rule)
	}
	if got := proposalStatus(t, svc, p.ID); got != contract.ProposalAccepted {
		t.Fatalf("proposal status = %s, want accepted", got)
	}

	// The suffix must match the bare host and label-boundary subdomains, and
	// must never widen to a lookalike or an unrelated host.
	for host, want := range map[string]bool{
		"example.com":      true,
		"api.example.com":  true,
		"a.b.example.com":  true,
		"badexample.com":   false,
		"notexample.com":   false,
		"example.com.evil": false,
		"other.com":        false,
	} {
		got, ok := routing.Match(rules, contract.Destination{Kind: contract.DestDomain, Host: host})
		if ok != want {
			t.Fatalf("match %s = %t, want %t", host, ok, want)
		}
		if want && got.ID != data.RuleID {
			t.Fatalf("match %s chose rule %s, want %s", host, got.ID, data.RuleID)
		}
	}

	if _, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix)); err == nil {
		t.Fatal("replayed accept succeeded, want conflict")
	} else {
		var opErr *OpError
		if !errors.As(err, &opErr) || opErr.Exit != contract.ExitConflict {
			t.Fatalf("replay error = %v, want conflict", err)
		}
	}
	if got := len(svc.Snapshot().State.Rules); got != 1 {
		t.Fatalf("replay changed the rule count to %d, want 1", got)
	}
}

// TestAcceptProposalSuffixUsesRegistrableDomain covers the revised D34/D88: a
// hostname proposal is widened to its registrable domain (eTLD+1), so one
// suffix rule covers the provider instead of a single endpoint. The derivation
// uses only the ICANN public suffix section, so a private PSL namespace also
// widens to its provider domain.
func TestAcceptProposalSuffixUsesRegistrableDomain(t *testing.T) {
	for _, tc := range []struct{ host, want string }{
		{"shared.akamai.steamstatic.com", "steamstatic.com"},
		{"api.example.com", "example.com"},
		{"layer.edge.example.co.uk", "example.co.uk"},
		{"developers.googleapis.com", "googleapis.com"},
		{"user.github.io", "github.io"},
		{"raw.githubusercontent.com", "githubusercontent.com"},
	} {
		t.Run(tc.host, func(t *testing.T) {
			svc := newProposalService(t)
			dst := contract.Destination{Kind: contract.DestDomain, Host: tc.host, Port: 443}
			p := seedRouteProposal(t, svc, dst)

			data, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix))
			if err != nil {
				t.Fatalf("accept suffix: %v", err)
			}
			rules := svc.Snapshot().State.Rules
			if len(rules) != 1 {
				t.Fatalf("rules = %+v, want exactly one", rules)
			}
			rule := rules[0]
			if data.RuleID == "" || data.RuleID != rule.ID {
				t.Fatalf("accept returned rule id %q, created %q", data.RuleID, rule.ID)
			}
			if rule.Kind != contract.RuleDomainSuffix || rule.Host != tc.want {
				t.Fatalf("rule = %+v, want kind domain_suffix host %s", rule, tc.want)
			}
			for host, want := range map[string]bool{
				tc.host:            true,
				"other." + tc.want: true,
				tc.want:            true,
				"not" + tc.want:    false,
				tc.want + ".evil":  false,
			} {
				got, ok := routing.Match(rules, contract.Destination{Kind: contract.DestDomain, Host: host})
				if ok != want {
					t.Fatalf("match %s = %t, want %t", host, ok, want)
				}
				if want && got.ID != rule.ID {
					t.Fatalf("match %s chose rule %s, want %s", host, got.ID, rule.ID)
				}
			}
		})
	}
}

// TestAcceptProposalSuffixRefusalLeavesProposalPending proves the derived
// operand is validated before the proposal is consumed. A registry-valid
// destination whose registrable/suffix operand is not a legal rule (an ICANN
// public suffix or a single LAN label) is refused with the proposal still
// pending and no rule created.
func TestAcceptProposalSuffixRefusalLeavesProposalPending(t *testing.T) {
	for _, host := range []string{"co.uk", "intranet"} {
		t.Run(host, func(t *testing.T) {
			svc := newProposalService(t)
			p := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: host, Port: 443})

			if _, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix)); err == nil {
				t.Fatal("invalid derived suffix operand was accepted")
			} else {
				var failure *contract.Failure
				if !errors.As(err, &failure) || failure.Kind != contract.InvalidDestination {
					t.Fatalf("error = %v, want invalid_destination", err)
				}
				if got := contract.ExitCodeFor[failure.Kind]; got != contract.ExitUsage {
					t.Fatalf("exit = %d, want usage %d", got, contract.ExitUsage)
				}
			}
			if got := len(svc.Snapshot().State.Rules); got != 0 {
				t.Fatalf("refused suffix acceptance created %d rule(s)", got)
			}
			if got := proposalStatus(t, svc, p.ID); got != contract.ProposalPending {
				t.Fatalf("proposal status = %s, want pending", got)
			}
		})
	}
}

// TestAcceptProposalSuffixPreservesDecidedStatusError pins the status
// precedence: an already-decided proposal reports its conflict even when the
// derived suffix operand itself would also be invalid.
func TestAcceptProposalSuffixPreservesDecidedStatusError(t *testing.T) {
	svc := newProposalService(t)
	p := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "co.uk", Port: 443})
	if err := svc.props.Reject(p.ID, "not now"); err != nil {
		t.Fatalf("reject proposal: %v", err)
	}
	_, err := acceptViaHandle(t, svc, p.ID, string(contract.RuleDomainSuffix))
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitConflict {
		t.Fatalf("error = %v, want the already-decided conflict", err)
	}
	if got := len(svc.Snapshot().State.Rules); got != 0 {
		t.Fatalf("decided suffix acceptance created %d rule(s)", got)
	}
}

// TestAcceptProposalSuffixReusesExistingRule covers the duplicate branch that
// eTLD+1 derivation makes common: two endpoints under one registrable domain
// must produce one suffix rule, and both acceptances must name that rule.
func TestAcceptProposalSuffixReusesExistingRule(t *testing.T) {
	svc := newProposalService(t)
	first := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "api.example.com", Port: 443})
	second := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "www.example.com", Port: 443})

	firstData, err := acceptViaHandle(t, svc, first.ID, string(contract.RuleDomainSuffix))
	if err != nil {
		t.Fatalf("first suffix accept: %v", err)
	}
	secondData, err := acceptViaHandle(t, svc, second.ID, string(contract.RuleDomainSuffix))
	if err != nil {
		t.Fatalf("second suffix accept: %v", err)
	}
	if firstData.RuleID == "" || firstData.RuleID != secondData.RuleID {
		t.Fatalf("rule ids = %q and %q, want the same non-empty id", firstData.RuleID, secondData.RuleID)
	}
	rules := svc.Snapshot().State.Rules
	if len(rules) != 1 || rules[0].ID != firstData.RuleID || rules[0].Host != "example.com" {
		t.Fatalf("rules = %+v, want one example.com suffix rule with id %s", rules, firstData.RuleID)
	}
	if got := proposalStatus(t, svc, first.ID); got != contract.ProposalAccepted {
		t.Fatalf("first proposal status = %s, want accepted", got)
	}
	if got := proposalStatus(t, svc, second.ID); got != contract.ProposalAccepted {
		t.Fatalf("second proposal status = %s, want accepted", got)
	}
}

// TestProposalListExposesSuffixHint keeps the tray's widened-action label
// driven by the service: a hostname route carries its derived suffix, while an
// IP route and an unroute suggestion carry no suffix hint.
func TestProposalListExposesSuffixHint(t *testing.T) {
	svc := newProposalService(t)
	host := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "shared.akamai.steamstatic.com", Port: 443})
	ip := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.8"), Port: 443})
	rule, err := svc.addRule(context.Background(), Request{Input: "unroute.example"})
	if err != nil {
		t.Fatalf("seed unroute rule: %v", err)
	}
	suggestion, _, err := svc.props.SuggestUnroute(rule.Rule.ID, contract.Destination{Kind: contract.DestDomain, Host: "unroute.example", Port: 443}, "")
	if err != nil {
		t.Fatalf("seed unroute suggestion: %v", err)
	}

	out, err := svc.Handle(context.Background(), Request{Op: OpProposalsList})
	if err != nil {
		t.Fatalf("proposals list: %v", err)
	}
	data, ok := out.(ProposalsData)
	if !ok {
		t.Fatalf("proposals list returned %T", out)
	}
	if len(data.Proposals) != 3 {
		t.Fatalf("proposals = %d, want 3", len(data.Proposals))
	}
	got := map[contract.ProposalID]string{}
	for _, p := range data.Proposals {
		got[p.ID] = p.Suffix
	}
	if got[host.ID] != "steamstatic.com" {
		t.Fatalf("hostname suffix hint = %q, want steamstatic.com", got[host.ID])
	}
	if suffix, ok := got[ip.ID]; !ok || suffix != "" {
		t.Fatalf("IP suffix hint = %q (present %t), want present and empty", suffix, ok)
	}
	if suffix, ok := got[contract.ProposalID(suggestion.ID)]; !ok || suffix != "" {
		t.Fatalf("unroute suffix hint = %q (present %t), want present and empty", suffix, ok)
	}
}

// TestAcceptProposalDefaultExactRule pins the unchanged default: no rule_kind
// still creates an exact hostname rule that does not cover subdomains.
func TestAcceptProposalDefaultExactRule(t *testing.T) {
	svc := newProposalService(t)
	dst := contract.Destination{Kind: contract.DestDomain, Host: "exact.example", Port: 443}
	p := seedRouteProposal(t, svc, dst)

	data, err := acceptViaHandle(t, svc, p.ID, "")
	if err != nil {
		t.Fatalf("accept default: %v", err)
	}
	rules := svc.Snapshot().State.Rules
	if len(rules) != 1 {
		t.Fatalf("rules = %+v, want exactly one", rules)
	}
	rule := rules[0]
	if rule.ID != data.RuleID || rule.Kind != contract.RuleDomain || rule.Host != "exact.example" {
		t.Fatalf("rule = %+v, want id %s kind domain host exact.example", rule, data.RuleID)
	}
	if _, ok := routing.Match(rules, contract.Destination{Kind: contract.DestDomain, Host: "exact.example"}); !ok {
		t.Fatal("exact rule does not match its own host")
	}
	if _, ok := routing.Match(rules, contract.Destination{Kind: contract.DestDomain, Host: "api.exact.example"}); ok {
		t.Fatal("exact rule widened to a subdomain")
	}
}

// TestAcceptProposalRefusesKindMismatch proves a refused request creates no
// rule and leaves the proposal pending, so the user can still accept it
// correctly afterwards.
func TestAcceptProposalRefusesKindMismatch(t *testing.T) {
	svc := newProposalService(t)
	ipDst := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.8"), Port: 443}
	ipProposal := seedRouteProposal(t, svc, ipDst)
	domainDst := contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443}
	domainProposal := seedRouteProposal(t, svc, domainDst)

	for _, tc := range []struct {
		name string
		id   contract.ProposalID
		kind string
	}{
		{"suffix on ip", ipProposal.ID, string(contract.RuleDomainSuffix)},
		{"domain on ip", ipProposal.ID, string(contract.RuleDomain)},
		{"unknown kind", domainProposal.ID, "bogus"},
		{"cidr kind", domainProposal.ID, string(contract.RuleCIDR)},
		{"ip kind", domainProposal.ID, string(contract.RuleIP)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := acceptViaHandle(t, svc, tc.id, tc.kind)
			requireUsageError(t, err)
			if data.RuleID != "" {
				t.Fatalf("refused request returned rule id %q", data.RuleID)
			}
			if got := len(svc.Snapshot().State.Rules); got != 0 {
				t.Fatalf("refused request created %d rule(s)", got)
			}
			if got := proposalStatus(t, svc, tc.id); got != contract.ProposalPending {
				t.Fatalf("proposal status = %s, want pending", got)
			}
		})
	}

	// The untouched proposals still accept normally.
	if _, err := acceptViaHandle(t, svc, domainProposal.ID, ""); err != nil {
		t.Fatalf("accept domain after refusals: %v", err)
	}
	if _, err := acceptViaHandle(t, svc, ipProposal.ID, ""); err != nil {
		t.Fatalf("accept ip after refusals: %v", err)
	}
	if got := len(svc.Snapshot().State.Rules); got != 2 {
		t.Fatalf("rules after recovery = %d, want 2", got)
	}
}

type fakeHintTun struct {
	fakeTun
	hints    []contract.TunDNSHint
	hintsErr error
	block    bool
}

func (f *fakeHintTun) DNSHints(ctx context.Context) ([]contract.TunDNSHint, error) {
	if f.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return f.hints, f.hintsErr
}

func TestNormalizeDNSHintName(t *testing.T) {
	long := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{"Example.COM.", "example.com", true},
		{"a.b-c0.example", "a.b-c0.example", true},
		{"name.", "name", true},
		{long, long, true},
		{long + "x", "", false},
		{"", "", false},
		{".", "", false},
		{".leading.example", "", false},
		{"double..dot.example", "", false},
		{"trailing..", "", false},
		{"bad name.example", "", false},
		{"under_score.example", "", false},
		{"slash/name.example", "", false},
		{"unicodé.example", "", false},
	} {
		got, ok := normalizeDNSHintName(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("normalizeDNSHintName(%q) = (%q, %t), want (%q, %t)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestProposalViewsExposeDNSHintsDisplayOnly(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	svc.now = func() time.Time { return now }

	hinted := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.10"), Port: 443})
	missing := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.20"), Port: 443})
	invalidName := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.30"), Port: 443})
	mapped := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("::ffff:198.51.100.40"), Port: 443})
	expired := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.50"), Port: 443})
	domain := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "api.ordinary.example", Port: 443})
	redactedIP := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.9"), Port: 8443})
	redactedDomain := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestDomain, Host: "pool.example.com", Port: 8443})
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{
		{ID: "exit-ip", Server: "203.0.113.9", Port: 443},
		{ID: "exit-domain", Server: "pool.example.com", Port: 443},
	}
	svc.snap.Store(&snap)

	svc.tun = &fakeHintTun{hints: []contract.TunDNSHint{
		{Addr: "198.51.100.10", Name: "API.Example.COM.", ExpiresAt: now.Add(time.Minute)},
		{Addr: "::ffff:198.51.100.40", Name: "mapped.example", ExpiresAt: now.Add(time.Minute)},
		{Addr: "198.51.100.30", Name: "bad name", ExpiresAt: now.Add(time.Minute)},
		{Addr: "198.51.100.50", Name: "expired.example", ExpiresAt: now},
		{Addr: "203.0.113.9", Name: "hidden-hint.example", ExpiresAt: now.Add(time.Minute)},
	}}

	out, err := svc.Handle(ctx, Request{Op: OpProposalsList})
	if err != nil {
		t.Fatalf("proposals list: %v", err)
	}
	list, ok := out.(ProposalsData)
	if !ok {
		t.Fatalf("proposals list returned %T", out)
	}
	byID := make(map[contract.ProposalID]ProposalView, len(list.Proposals))
	for _, v := range list.Proposals {
		byID[v.ID] = v
	}
	if got := byID[hinted.ID]; got.DestinationHint != "api.example.com" || got.DestinationIPOnly || got.Destination.Addr.String() != "198.51.100.10" {
		t.Fatalf("hinted IP view = %#v", got)
	}
	if got := byID[mapped.ID]; got.DestinationHint != "mapped.example" || got.DestinationIPOnly {
		t.Fatalf("mapped IP view = %#v, want canonical lookup", got)
	}
	for _, tc := range []struct {
		name string
		id   contract.ProposalID
	}{
		{"missing", missing.ID}, {"invalid name", invalidName.ID}, {"expired", expired.ID},
	} {
		got := byID[tc.id]
		if got.DestinationHint != "" || !got.DestinationIPOnly {
			t.Fatalf("%s IP view = %#v, want IP-only without hint", tc.name, got)
		}
	}
	if got := byID[domain.ID]; got.DestinationHint != "" || got.DestinationIPOnly || got.Destination.Host != "api.ordinary.example" {
		t.Fatalf("domain view = %#v, want unchanged domain", got)
	}
	for _, id := range []contract.ProposalID{redactedIP.ID, redactedDomain.ID} {
		got := byID[id]
		if !got.DestinationRedacted || got.DestinationHint != "" || got.DestinationIPOnly {
			t.Fatalf("redacted view = %#v, want no hint or IP-only flag", got)
		}
	}

	// Accept still creates an IP rule from the stored destination, not the hint.
	accepted, err := acceptViaHandle(t, svc, hinted.ID, "")
	if err != nil {
		t.Fatalf("accept hinted proposal: %v", err)
	}
	var found *contract.Rule
	for i := range svc.Snapshot().State.Rules {
		if svc.Snapshot().State.Rules[i].ID == accepted.RuleID {
			found = &svc.Snapshot().State.Rules[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("accepted rule %s not found", accepted.RuleID)
	}
	if found.Kind != contract.RuleIP || !found.Addr.IsValid() || found.Addr.Unmap().String() != "198.51.100.10" || found.Host != "" {
		t.Fatalf("accepted rule = %#v, want IP rule for the stored address", found)
	}
	stateRaw, err := json.Marshal(svc.Snapshot().State)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if strings.Contains(string(stateRaw), "api.example.com") {
		t.Fatalf("state persisted the DNS hint:\n%s", stateRaw)
	}
}

func TestProposalHintsFailOpen(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		tun  contract.TunRuntime
	}{
		{"missing capability", &fakeTun{}},
		{"nil runtime", nil},
		{"rpc error", &fakeHintTun{hintsErr: errors.New("hint rpc failed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newProposalService(t)
			p := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.77"), Port: 443})
			svc.tun = tc.tun
			out, err := svc.Handle(ctx, Request{Op: OpProposalsList})
			if err != nil {
				t.Fatalf("proposals list: %v", err)
			}
			list, ok := out.(ProposalsData)
			if !ok || len(list.Proposals) != 1 {
				t.Fatalf("proposals list = %#v", out)
			}
			if got := list.Proposals[0]; got.ID != p.ID || got.DestinationHint != "" || !got.DestinationIPOnly {
				t.Fatalf("view = %#v, want harmless IP-only", got)
			}
		})
	}

	svc := newProposalService(t)
	seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.78"), Port: 443})
	svc.tun = &fakeHintTun{block: true}
	start := time.Now()
	out, err := svc.Handle(ctx, Request{Op: OpProposalsList})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("proposals list on hint timeout: %v", err)
	}
	list := out.(ProposalsData)
	if len(list.Proposals) != 1 || list.Proposals[0].DestinationIPOnly != true || list.Proposals[0].DestinationHint != "" {
		t.Fatalf("timed-out hint view = %#v", list.Proposals)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("hint timeout took %s, want a short bound", elapsed)
	}
}

func TestRecheckProposalEnrichesDNSHints(t *testing.T) {
	svc := newProposalService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	svc.now = func() time.Time { return now }
	if svc.diag != nil {
		svc.diag.Close(ctx)
	}
	svc.diag = diagnostics.New(svc.diagnosticsOptions(fixedProber{now: svc.now}))
	t.Cleanup(func() { svc.diag.Close(context.Background()) })

	hinted := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.81"), Port: 443})
	missing := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.82"), Port: 443})
	redacted := seedRouteProposal(t, svc, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("203.0.113.19"), Port: 8443})
	snap := svc.Snapshot()
	snap.State.Records = []contract.Record{{ID: "exit-ip", Server: "203.0.113.19", Port: 443}}
	svc.snap.Store(&snap)
	svc.tun = &fakeHintTun{hints: []contract.TunDNSHint{
		{Addr: "198.51.100.81", Name: "recheck.example", ExpiresAt: now.Add(time.Minute)},
		{Addr: "203.0.113.19", Name: "hidden.example", ExpiresAt: now.Add(time.Minute)},
	}}

	for _, tc := range []struct {
		name     string
		id       contract.ProposalID
		hint     string
		ipOnly   bool
		redacted bool
	}{
		{"hinted", hinted.ID, "recheck.example", false, false},
		{"missing", missing.ID, "", true, false},
		{"redacted", redacted.ID, "", false, true},
	} {
		out, err := svc.Handle(ctx, Request{Op: OpProposalsRecheck, ID: string(tc.id)})
		if err != nil {
			t.Fatalf("recheck %s: %v", tc.name, err)
		}
		data := out.(ProposalRecheckData)
		got := data.Proposal
		if got.DestinationHint != tc.hint || got.DestinationIPOnly != tc.ipOnly || got.DestinationRedacted != tc.redacted {
			t.Fatalf("recheck %s view = %#v", tc.name, got)
		}
	}
}
