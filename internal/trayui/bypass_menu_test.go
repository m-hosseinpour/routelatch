package trayui

import (
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func TestBypassMenuShowsScopeAndRemoveAction(t *testing.T) {
	fx := newFixture()
	fx.bypass = []control.RuleView{
		{
			ID: contract.RuleID("b-suffix"), Kind: contract.RuleDomainSuffix,
			Host: "direct.example", Origin: contract.RuleOriginUser,
			AddedAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
		},
		{
			ID: contract.RuleID("b-exact"), Kind: contract.RuleDomain,
			Host: "exact.example", Origin: contract.RuleOriginUser,
			AddedAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC),
		},
		{
			ID: contract.RuleID("b-v6"), Kind: contract.RuleCIDR,
			Prefix: "2001:db8::/32", Origin: contract.RuleOriginUser,
			AddedAt: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
		},
	}
	s := newSetup(t, fx, nil)
	view := s.ctl.View()
	group, ok := findNode(view.Root, "bypass")
	if !ok || group.Label != "Direct bypass (3)" {
		t.Fatalf("bypass group = %+v, ok=%t", group, ok)
	}
	entry, ok := findNode(view.Root, "bypass.b-suffix")
	if !ok {
		t.Fatal("suffix bypass entry is missing")
	}
	remove, ok := findNode(entry, "bypass.b-suffix.remove")
	if !ok || remove.Action != ActionBypassRemove || remove.Target.RuleID != "b-suffix" {
		t.Fatalf("remove node = %+v, ok=%t", remove, ok)
	}
	noProxy, ok := findNode(view.Root, "bypass.b-suffix.details.no_proxy")
	if !ok || !strings.Contains(noProxy.Label, "NO_PROXY: eligible") {
		t.Fatalf("suffix NO_PROXY detail = %+v, ok=%t", noProxy, ok)
	}
	exact, ok := findNode(view.Root, "bypass.b-exact.details.no_proxy")
	if !ok || !strings.Contains(exact.Label, "routing only") {
		t.Fatalf("exact NO_PROXY detail = %+v, ok=%t", exact, ok)
	}
	v6, ok := findNode(view.Root, "bypass.b-v6.details.no_proxy")
	if !ok || !strings.Contains(v6.Label, "routing only") || !strings.Contains(v6.Label, "IPv6 CIDR") {
		t.Fatalf("IPv6 CIDR NO_PROXY detail = %+v, ok=%t", v6, ok)
	}
}
