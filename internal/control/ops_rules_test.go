package control

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestAddRulePrependsAndSurvivesReload pins the stored newest-first contract:
// each approval becomes index 0 and a fresh service reads the same order back.
func TestAddRulePrependsAndSurvivesReload(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	for _, host := range []string{"old.example", "mid.example", "new.example"} {
		if _, err := svc.addRule(ctx, Request{Input: host}); err != nil {
			t.Fatalf("add %s: %v", host, err)
		}
	}

	wantOrder := []string{"new.example", "mid.example", "old.example"}
	assertRuleOrder(t, svc, wantOrder)

	reopened, err := openTestStore(paths)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := make([]string, len(snap.State.Rules))
	for i, rule := range snap.State.Rules {
		reloaded[i] = rule.Host
	}
	if !reflect.DeepEqual(reloaded, wantOrder) {
		t.Fatalf("reloaded order = %v, want %v", reloaded, wantOrder)
	}
}

// TestRemoveRulePreservesRemainingOrder proves removal does not reshuffle the
// newest-first list.
func TestRemoveRulePreservesRemainingOrder(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	for _, host := range []string{"old.example", "mid.example", "new.example"} {
		if _, err := svc.addRule(ctx, Request{Input: host}); err != nil {
			t.Fatalf("add %s: %v", host, err)
		}
	}
	list, err := svc.listRules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mid string
	for _, rule := range list.Rules {
		if rule.Host == "mid.example" {
			mid = string(rule.ID)
		}
	}
	if mid == "" {
		t.Fatal("fixture rule mid.example is missing")
	}
	if _, err := svc.removeRule(ctx, mid); err != nil {
		t.Fatal(err)
	}
	assertRuleOrder(t, svc, []string{"new.example", "old.example"})
}

// TestAddRuleSuffixDerivesRegistrableDomain pins D88: an explicit suffix rule
// defaults to the registrable domain (eTLD+1), while --narrow keeps the exact
// typed host. Private PSL entries are not boundaries and widen with the ICANN
// eTLD+1 unless --narrow is used.
func TestAddRuleSuffixDerivesRegistrableDomain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		input  string
		narrow bool
		want   string
	}{
		{"default derives eTLD+1", "developers.googleapis.com", false, "googleapis.com"},
		{"case and trailing dot", "API.Example.COM.", false, "example.com"},
		{"URL host derives", "https://developers.googleapis.com/path?q=1", false, "googleapis.com"},
		{"multi-label public suffix", "a.b.example.co.uk", false, "example.co.uk"},
		{"narrow keeps typed host", "developers.googleapis.com", true, "developers.googleapis.com"},
		{"narrow still normalizes", "Developers.GoogleAPIs.com.", true, "developers.googleapis.com"},
		{"private PSL widens to ICANN eTLD+1", "user.github.io", false, "github.io"},
		{"private PSL provider host widens", "raw.githubusercontent.com", false, "githubusercontent.com"},
		{"private PSL apex keeps host", "githubusercontent.com", false, "githubusercontent.com"},
		{"nested private PSL widens", "s3.amazonaws.com", false, "amazonaws.com"},
		{"nested private PSL child widens", "bucket.s3.amazonaws.com", false, "amazonaws.com"},
		{"unknown TLD keeps host", "mid.example", false, "mid.example"},
		{"unknown TLD subdomain derives", "a.mid.example", false, "mid.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, paths := newServiceStore(t)
			svc := newTestService(t, st, paths)
			got, err := svc.addRule(context.Background(), Request{
				Input: tc.input, RuleKind: "domain_suffix", NarrowSuffix: tc.narrow,
			})
			if err != nil {
				t.Fatalf("add %q: %v", tc.input, err)
			}
			if got.Rule.Kind != contract.RuleDomainSuffix || got.Rule.Host != tc.want || got.Normalized != tc.want {
				t.Fatalf("rule = %+v, normalized = %q, want host %q", got.Rule, got.Normalized, tc.want)
			}
			if got.Notice != "" {
				t.Fatalf("suffix add notice = %q, want none (only normalized reports the operand)", got.Notice)
			}
		})
	}
}

// TestAddRuleSuffixReusesDerivedRule proves two hosts under one registrable
// domain collapse onto the existing default suffix rule.
func TestAddRuleSuffixReusesDerivedRule(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	first, err := svc.addRule(ctx, Request{Input: "developers.googleapis.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.addRule(ctx, Request{Input: "storage.googleapis.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Rule.ID != first.Rule.ID || second.Rule.Host != "googleapis.com" {
		t.Fatalf("second add = %+v, want existing rule %+v", second.Rule, first.Rule)
	}
	if !strings.Contains(second.Notice, "already approved") {
		t.Fatalf("second notice = %q, want duplicate notice", second.Notice)
	}
	if rules := svc.Snapshot().State.Rules; len(rules) != 1 {
		t.Fatalf("rules = %+v, want one stored rule", rules)
	}
}

// TestAddRulePrivateSuffixNotice proves a provider-controlled PSL namespace is
// storeable: an exact rule warns that it does not cover subdomains, while an
// explicit suffix rule is the requested whole-namespace approval (D46).
func TestAddRulePrivateSuffixNotice(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	exact, err := svc.addRule(ctx, Request{Input: "GitHubUserContent.com."})
	if err != nil {
		t.Fatalf("add exact private suffix: %v", err)
	}
	if exact.Rule.Kind != contract.RuleDomain || exact.Rule.Host != "githubusercontent.com" {
		t.Fatalf("exact rule = %+v", exact.Rule)
	}
	if !strings.Contains(exact.Notice, "domain_suffix") || !strings.Contains(exact.Notice, "shared registries") || !strings.Contains(exact.Notice, "independent tenants") {
		t.Fatalf("exact private-suffix notice = %q, want the subdomain and shared-registry hint", exact.Notice)
	}

	duplicate, err := svc.addRule(ctx, Request{Input: "githubusercontent.com"})
	if err != nil {
		t.Fatalf("re-add exact private suffix: %v", err)
	}
	if !strings.Contains(duplicate.Notice, "already approved") || !strings.Contains(duplicate.Notice, "domain_suffix") {
		t.Fatalf("duplicate notice = %q, want both the duplicate and subdomain hints", duplicate.Notice)
	}

	suffix, err := svc.addRule(ctx, Request{Input: "githubusercontent.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatalf("add suffix private suffix: %v", err)
	}
	if suffix.Rule.Kind != contract.RuleDomainSuffix || suffix.Rule.Host != "githubusercontent.com" {
		t.Fatalf("suffix rule = %+v", suffix.Rule)
	}
	if suffix.Notice != "" {
		t.Fatalf("suffix private-suffix notice = %q, want none", suffix.Notice)
	}
}

func assertRuleOrder(t *testing.T, svc *Service, want []string) {
	t.Helper()
	list, err := svc.listRules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(list.Rules))
	for i, rule := range list.Rules {
		got[i] = rule.Host
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rule order = %v, want %v", got, want)
	}
}
