package control

import (
	"context"
	"errors"
	"net"
	"testing"

	"routelatch/internal/contract"
)

func setKindFixture(t *testing.T, input, kind, note string) (*Service, string) {
	t.Helper()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	added, err := svc.addRule(context.Background(), Request{Input: input, RuleKind: kind, Note: note})
	if err != nil {
		t.Fatalf("add %s: %v", input, err)
	}
	return svc, string(added.Rule.ID)
}

func ruleByID(t *testing.T, svc *Service, id string) contract.Rule {
	t.Helper()
	for _, rule := range svc.Snapshot().State.Rules {
		if string(rule.ID) == id {
			return rule
		}
	}
	t.Fatalf("rule %s is missing from the snapshot", id)
	return contract.Rule{}
}

// TestSetRuleKindBothDirections keeps the identity and metadata of the rule
// while the kind and its operand move, and persists the result.
func TestSetRuleKindBothDirections(t *testing.T) {
	svc, id := setKindFixture(t, "Example.COM.", "", "kept note")
	ctx := context.Background()
	before := ruleByID(t, svc, id)
	versionBefore := svc.Snapshot().State.PolicyVersion

	toSuffix, err := svc.setRuleKind(ctx, id, "suffix", false)
	if err != nil {
		t.Fatalf("set kind suffix: %v", err)
	}
	if toSuffix.Rule.Kind != contract.RuleDomainSuffix || toSuffix.Rule.Host != "example.com" {
		t.Fatalf("suffix result = %+v", toSuffix.Rule)
	}
	after := ruleByID(t, svc, id)
	if after.Kind != contract.RuleDomainSuffix || after.Host != "example.com" {
		t.Fatalf("stored rule = %+v", after)
	}
	if after.ID != before.ID || after.Note != "kept note" || after.Origin != before.Origin || !after.AddedAt.Equal(before.AddedAt) {
		t.Fatalf("metadata changed: before %+v after %+v", before, after)
	}
	if svc.Snapshot().State.PolicyVersion != versionBefore+1 {
		t.Fatalf("policy version = %d, want %d", svc.Snapshot().State.PolicyVersion, versionBefore+1)
	}

	toExact, err := svc.setRuleKind(ctx, id, "exact", false)
	if err != nil {
		t.Fatalf("set kind exact: %v", err)
	}
	if toExact.Rule.Kind != contract.RuleDomain || toExact.Rule.Host != "example.com" {
		t.Fatalf("exact result = %+v", toExact.Rule)
	}
	if got := ruleByID(t, svc, id); got.Kind != contract.RuleDomain {
		t.Fatalf("stored kind = %s, want domain", got.Kind)
	}
}

// TestSetRuleKindIsIdempotent proves an unchanged kind does not bump the
// policy version or rewrite the rule.
func TestSetRuleKindIsIdempotent(t *testing.T) {
	svc, id := setKindFixture(t, "example.com", "domain_suffix", "")
	before := svc.Snapshot()

	got, err := svc.setRuleKind(context.Background(), id, "domain_suffix", false)
	if err != nil {
		t.Fatalf("idempotent set: %v", err)
	}
	if got.Closed != 0 || got.Rule.Kind != contract.RuleDomainSuffix {
		t.Fatalf("result = %+v", got)
	}
	after := svc.Snapshot()
	if after.State.PolicyVersion != before.State.PolicyVersion {
		t.Fatalf("policy version moved from %d to %d", before.State.PolicyVersion, after.State.PolicyVersion)
	}
	if len(after.State.Rules) != len(before.State.Rules) {
		t.Fatalf("rule count changed from %d to %d", len(before.State.Rules), len(after.State.Rules))
	}
}

func TestSetRuleKindUnknownID(t *testing.T) {
	svc, _ := setKindFixture(t, "example.com", "", "")
	_, err := svc.setRuleKind(context.Background(), "r-missing", "suffix", false)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.NotFound {
		t.Fatalf("error = %v, want not_found", err)
	}
	if _, dispatchErr := svc.Handle(context.Background(), Request{Op: OpRulesSetKind, ID: "r-missing", RuleKind: "suffix"}); dispatchErr == nil {
		t.Fatal("service dispatch accepted an unknown rule id")
	}
}

// TestSetRuleKindRejectsIPAndCIDR is the D51 rule: only domain rules convert.
func TestSetRuleKindRejectsIPAndCIDR(t *testing.T) {
	for _, tc := range []struct{ input, kind string }{
		{"203.0.113.9", "ip"},
		{"203.0.113.0/28", "cidr"},
	} {
		svc, id := setKindFixture(t, tc.input, tc.kind, "")
		if _, err := svc.setRuleKind(context.Background(), id, "suffix", false); err == nil {
			t.Fatalf("%s rule was converted", tc.kind)
		}
		if got := ruleByID(t, svc, id); string(got.Kind) != tc.kind {
			t.Fatalf("%s rule kind changed to %s", tc.kind, got.Kind)
		}
	}
}

func TestSetRuleKindRejectsDuplicate(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	exact, err := svc.addRule(ctx, Request{Input: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	suffix, err := svc.addRule(ctx, Request{Input: "example.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.setRuleKind(ctx, string(suffix.Rule.ID), "exact", false); err == nil {
		t.Fatal("duplicate conversion was accepted")
	}
	if got := ruleByID(t, svc, string(suffix.Rule.ID)); got.Kind != contract.RuleDomainSuffix {
		t.Fatalf("suffix rule changed to %s despite refusal", got.Kind)
	}
	if got := ruleByID(t, svc, string(exact.Rule.ID)); got.Kind != contract.RuleDomain {
		t.Fatalf("exact rule changed to %s", got.Kind)
	}
}

// TestSetRuleKindRejectsInvalidKind keeps the conversion target narrow even
// though rules.add accepts ip and cidr.
func TestSetRuleKindRejectsInvalidKind(t *testing.T) {
	svc, id := setKindFixture(t, "example.com", "", "")
	version := svc.Snapshot().State.PolicyVersion
	for _, kind := range []string{"", "auto", "ip", "cidr", "nonsense"} {
		if _, err := svc.setRuleKind(context.Background(), id, kind, false); err == nil {
			t.Fatalf("kind %q was accepted", kind)
		}
	}
	if got := svc.Snapshot().State.PolicyVersion; got != version {
		t.Fatalf("policy version moved to %d", got)
	}
}

// COVERAGE (D13): converting a suffix rule to an exact rule changes the route
// for a subdomain, and the same rule-change sweep closes the live connection.
// The registry is real; only the dial/route decision is supplied by the policy.
func TestSetRuleKindClosesFlowsWhoseRouteChanges(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	added, err := svc.addRule(ctx, Request{Input: "example.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatalf("add suffix rule: %v", err)
	}
	dst := dest(t, "sub.example.com:443")
	decision, err := svc.policy.Load().Decide(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Route != contract.RoutePool {
		t.Fatalf("suffix policy route = %q, want pool", decision.Route)
	}
	handle, err := svc.reg.Register(contract.ConnSpec{
		ID: "d13-set-kind", Kind: contract.ConnSOCKS5Connect,
		Destination: dst, Decision: decision, StartedAt: svc.now(),
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	client, clientPeer := net.Pipe()
	upstream, upstreamPeer := net.Pipe()
	t.Cleanup(func() { _ = clientPeer.Close(); _ = upstreamPeer.Close() })
	if err := handle.SetClient(client); err != nil {
		t.Fatal(err)
	}
	if err := handle.SetUpstream(upstream); err != nil {
		t.Fatal(err)
	}

	result, err := svc.setRuleKind(ctx, string(added.Rule.ID), "exact", false)
	if err != nil {
		t.Fatalf("set kind: %v", err)
	}
	if result.Closed != 1 {
		t.Fatalf("set-kind closed %d flows, want 1: %+v", result.Closed, result)
	}
	if left := svc.reg.Snapshot(); len(left) != 0 {
		t.Fatalf("%d connection(s) survived the route change: %+v", len(left), left)
	}
}

// TestSetRuleKindNormalizesOperand proves the stored host is re-normalized with
// the requested kind and that a suffix conversion derives the registrable
// domain unless --narrow keeps the exact host (D88).
func TestSetRuleKindNormalizesOperand(t *testing.T) {
	svc, id := setKindFixture(t, "Sub.Example.COM", "", "")
	got, err := svc.setRuleKind(context.Background(), id, "domain_suffix", false)
	if err != nil {
		t.Fatalf("set kind: %v", err)
	}
	if got.Normalized != "example.com" || got.Rule.Host != "example.com" {
		t.Fatalf("normalized = %q, rule host = %q", got.Normalized, got.Rule.Host)
	}

	narrowSvc, narrowID := setKindFixture(t, "Sub.Example.COM", "", "")
	narrow, err := narrowSvc.setRuleKind(context.Background(), narrowID, "domain_suffix", true)
	if err != nil {
		t.Fatalf("set narrow kind: %v", err)
	}
	if narrow.Normalized != "sub.example.com" || narrow.Rule.Host != "sub.example.com" {
		t.Fatalf("narrow normalized = %q, rule host = %q", narrow.Normalized, narrow.Rule.Host)
	}
}
