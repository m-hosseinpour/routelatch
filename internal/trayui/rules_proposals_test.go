package trayui

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// TestRulesRenderNewestFirstAcrossNestedPages covers newest-first order from
// the stored data through the menu, and that every rule is reachable exactly
// once through the nested page submenus.
func TestRulesRenderNewestFirstAcrossNestedPages(t *testing.T) {
	fx := newFixture()
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	// The service returns the stored newest-first order; the menu preserves it.
	if len(fx.rules) != 117 || fx.rules[0].ID != "r-116" || fx.rules[116].ID != "r-000" {
		t.Fatalf("fixture order = first=%q last=%q", fx.rules[0].ID, fx.rules[116].ID)
	}
	snap := s.ctl.Snapshot()
	if len(snap.Rules) != 117 || snap.Rules[0].ID != "r-116" || snap.Rules[116].ID != "r-000" {
		t.Fatalf("snapshot order = first %q, last %q; want newest first", snap.Rules[0].ID, snap.Rules[116].ID)
	}

	rules, ok := findNode(view.Root, "rules")
	if !ok || rules.Label != "Approved rules (117)" {
		t.Fatalf("rules label = %q", rules.Label)
	}
	if keys := directRuleKeys(rules); len(keys) != PageSize || keys[0] != "rules.r-116" {
		t.Fatalf("page 1 keys = %v", keys)
	}
	page2, ok := directChild(rules, "rules.page.2")
	if !ok {
		t.Fatal("rules page 2 is not a child of page 1")
	}
	if keys := directRuleKeys(page2); len(keys) != PageSize || keys[0] != "rules.r-096" {
		t.Fatalf("page 2 keys = %v, want 20 keys starting at r-096", keys)
	}

	// Walk only the page chain, not each rule's own Details submenu.
	seen := make(map[string]bool, 117)
	var order []string
	var collect func(Node)
	collect = func(n Node) {
		for _, child := range n.Children {
			rest := strings.TrimPrefix(child.Key, "rules.")
			switch {
			case strings.HasPrefix(child.Key, "rules.page."):
				collect(child)
			case strings.HasPrefix(rest, "r-") && !strings.Contains(rest, "."):
				if seen[child.Key] {
					t.Fatalf("rule %q appears on more than one page", child.Key)
				}
				seen[child.Key] = true
				order = append(order, child.Key)
			}
		}
	}
	collect(rules)
	if len(seen) != 117 {
		t.Fatalf("reachable rules = %d, want 117", len(seen))
	}
	if order[0] != "rules.r-116" || order[len(order)-1] != "rules.r-000" {
		t.Fatalf("nested order = first %q, last %q", order[0], order[len(order)-1])
	}
}

func directRuleKeys(n Node) []string {
	out := make([]string, 0, PageSize)
	for _, child := range n.Children {
		rest := strings.TrimPrefix(child.Key, "rules.")
		if strings.HasPrefix(rest, "r-") && !strings.Contains(rest, ".") {
			out = append(out, child.Key)
		}
	}
	return out
}

func TestRuleRemoveRunsOnClickWithTheSelectedRule(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	view := s.ctl.View()
	node, ok := findNode(view.Root, "rules.r-005.remove")
	if !ok || !node.Enabled || node.Action != ActionRuleRemove || node.Target.RuleID != "r-005" {
		t.Fatalf("remove node = %+v", node)
	}
	res, err := s.ctl.Trigger(ctx, node.Action, node.Target)
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("remove trigger = %+v, %v", res, err)
	}
	reqs := s.caller.requests()
	removes := 0
	for _, req := range reqs {
		if req.Op == control.OpRulesRemove {
			removes++
			if req.ID != "r-005" {
				t.Fatalf("rules.remove id = %q, want the selected r-005", req.ID)
			}
		}
	}
	if removes != 1 {
		t.Fatalf("rules.remove requests = %d, want 1", removes)
	}
	if got := s.ctl.View().LastAction; got != "Rule removed (1 connections closed)" {
		t.Fatalf("last action = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, "rule-005.example") {
			t.Fatalf("notification leaked the rule destination: %q", note.Body)
		}
	}
}

// TestRuleKindConversion covers the D51 conversion item: a domain rule offers
// exactly one conversion, the request carries the selected id and target kind,
// and an IP/CIDR rule shows a disabled explanation instead.
func TestRuleKindConversion(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()

	node, ok := findNode(view.Root, "rules.r-005.convert-suffix")
	if !ok || !node.Enabled || node.Action != ActionRuleSetKind ||
		node.Target.RuleID != "r-005" || node.Target.RuleKind != contract.RuleDomainSuffix || node.Target.NarrowSuffix {
		t.Fatalf("convert-suffix node = %+v", node)
	}
	if node.Label != "Convert to domain suffix" {
		t.Fatalf("convert label = %q", node.Label)
	}
	narrow, ok := findNode(view.Root, "rules.r-005.convert-suffix-narrow")
	if !ok || !narrow.Enabled || narrow.Action != ActionRuleSetKind ||
		narrow.Target.RuleID != "r-005" || narrow.Target.RuleKind != contract.RuleDomainSuffix || !narrow.Target.NarrowSuffix ||
		narrow.Label != "Convert to domain suffix (narrow)" {
		t.Fatalf("narrow convert node = %+v, ok=%t", narrow, ok)
	}
	if _, ok := findNode(view.Root, "rules.r-005.convert-exact"); ok {
		t.Fatal("a domain rule offered the exact-domain conversion")
	}

	if _, err := s.ctl.Trigger(context.Background(), node.Action, node.Target); err != nil {
		t.Fatalf("convert trigger: %v", err)
	}
	var sent control.Request
	for _, req := range s.caller.requests() {
		if req.Op == control.OpRulesSetKind {
			sent = req
		}
	}
	if sent.ID != "r-005" || sent.RuleKind != string(contract.RuleDomainSuffix) {
		t.Fatalf("rules.set-kind request = %+v", sent)
	}
	if got := s.ctl.View().LastAction; got != "Rule converted to a domain suffix" {
		t.Fatalf("last action = %q", got)
	}

	// The service answers with the converted rule; the binder refresh after the
	// click re-reads the list, so the menu flips to the exact-domain conversion.
	if err := s.ctl.RefreshLists(context.Background()); err != nil {
		t.Fatalf("list refresh after conversion: %v", err)
	}
	if n, _ := findNode(s.ctl.View().Root, "rules.r-005.convert-exact"); !n.Enabled || n.Target.RuleKind != contract.RuleDomain {
		t.Fatalf("converted rule menu = %+v", n)
	}

	// A suffix rule offers the reverse conversion.
	suffix := newFixture()
	suffix.rules[0].Kind = contract.RuleDomainSuffix
	view = newSetup(t, suffix, nil).ctl.View()
	ruleKey := "rules." + stableKeyPart(string(suffix.rules[0].ID))
	if n, ok := findNode(view.Root, ruleKey+".convert-exact"); !ok || !n.Enabled ||
		n.Target.RuleKind != contract.RuleDomain || n.Label != "Convert to exact domain" {
		t.Fatalf("suffix conversion = %+v", n)
	}

	// IP/CIDR rules keep their kind: no dead conversion pseudo-option is
	// rendered, and Details still shows the kind.
	ipRule := control.RuleView{ID: "r-ip", Kind: contract.RuleIP, Addr: "192.0.2.10", Origin: contract.RuleOriginUser}
	fixed := newFixture()
	fixed.rules[0] = ipRule
	view = newSetup(t, fixed, nil).ctl.View()
	ruleKey = "rules." + stableKeyPart(string(ipRule.ID))
	for _, suffix := range []string{".convert-suffix", ".convert-suffix-narrow", ".convert-exact", ".convert.reason"} {
		if n, ok := findNode(view.Root, ruleKey+suffix); ok {
			t.Fatalf("an IP rule rendered conversion %s: %+v", suffix, n)
		}
	}
	if kindRow, ok := findNode(view.Root, ruleKey+".details.kind"); !ok || !strings.Contains(kindRow.Label, string(contract.RuleIP)) {
		t.Fatalf("IP details kind row = %+v, ok=%t", kindRow, ok)
	}
}

// TestStaleOrUnknownProposalActionsAreRejectedSilently covers stale
// notification buttons: a decided, expired or unknown proposal target is
// blocked before any management request, Last action or outcome notification.
func TestStaleOrUnknownProposalActionsAreRejectedSilently(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	requestsBefore := len(s.caller.requests())
	notesBefore := len(resultNotes(s.notifier.all()))
	lastActionBefore := s.ctl.View().LastAction
	for _, action := range []Action{ActionProposalAccept, ActionProposalAcceptSuffix, ActionProposalReject, ActionProposalRejectPermanent, ActionProposalRecheck, ActionProposalUnreject} {
		for _, id := range []contract.ProposalID{"p-missing", "p-accepted", "p-expired"} {
			if _, err := s.ctl.Trigger(ctx, action, Target{ProposalID: id}); !errors.Is(err, ErrBlocked) {
				t.Fatalf("%v on %q = %v, want ErrBlocked", action, id, err)
			}
		}
	}
	if got := len(s.caller.requests()); got != requestsBefore {
		t.Fatalf("stale proposal actions sent %d management requests", got-requestsBefore)
	}
	if got := len(resultNotes(s.notifier.all())); got != notesBefore {
		t.Fatalf("stale proposal actions emitted outcome notifications: %+v", resultNotes(s.notifier.all()))
	}
	if got := s.ctl.View().LastAction; got != lastActionBefore {
		t.Fatalf("stale proposal action changed Last action to %q", got)
	}
}

// TestStaleProposalServiceRejectionIsSilent covers the refresh window: the
// snapshot still shows pending, but the service rejects the call as already
// decided/expired or missing. Sync accept/reject/recheck and the recheck job
// must neither emit an outcome notification nor change Last action.
func TestStaleProposalServiceRejectionIsSilent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    contract.ErrorKind
		message string
	}{
		{"already decided", contract.StateLocked, "proposal was already decided"},
		{"expired", contract.StateLocked, "proposal expired"},
		{"missing", contract.NotFound, "proposal not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			ctx := context.Background()
			notesBefore := len(resultNotes(s.notifier.all()))
			lastBefore := s.ctl.View().LastAction
			s.caller.setFail(control.OpProposalsAccept, tc.kind, tc.message)
			if _, err := s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: "p-route-1"}); err == nil {
				t.Fatal("stale accept unexpectedly succeeded")
			}
			s.caller.setFail(control.OpProposalsReject, tc.kind, tc.message)
			if _, err := s.ctl.Trigger(ctx, ActionProposalReject, Target{ProposalID: "p-route-1"}); err == nil {
				t.Fatal("stale reject unexpectedly succeeded")
			}
			s.caller.setFail(control.OpProposalsRecheck, tc.kind, tc.message)
			res, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-route-1"})
			if err != nil || res.Status != ResultJobStarted {
				t.Fatalf("recheck trigger = %+v, %v", res, err)
			}
			waitFor(t, "stale recheck job to finish", func() bool { return s.ctl.View().Job == nil })
			if got := len(resultNotes(s.notifier.all())); got != notesBefore {
				t.Fatalf("stale proposal rejection emitted outcome notifications: %+v", resultNotes(s.notifier.all()))
			}
			if got := s.ctl.View().LastAction; got != lastBefore {
				t.Fatalf("stale proposal rejection changed Last action to %q", got)
			}
		})
	}
}

// TestProposalStateLockedNonStaleFailuresStillReport covers state_locked
// outcomes that are not stale proposals: cooldown/in-flight recheck and an
// unroute acceptance whose rule disappeared after acceptance still report a
// failure instead of being silently swallowed.
func TestProposalStateLockedNonStaleFailuresStillReport(t *testing.T) {
	for _, message := range []string{
		"probe cooldown has not elapsed",
		"a probe for this destination is already running",
	} {
		t.Run(message, func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			ctx := context.Background()
			notesBefore := len(resultNotes(s.notifier.all()))
			s.caller.setFail(control.OpProposalsRecheck, contract.StateLocked, message)
			res, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-route-1"})
			if err != nil || res.Status != ResultJobStarted {
				t.Fatalf("recheck trigger = %+v, %v", res, err)
			}
			waitFor(t, "failed recheck job", func() bool { return s.ctl.View().Job == nil })
			if got := len(resultNotes(s.notifier.all())); got != notesBefore+1 {
				t.Fatalf("recheck failure notifications = %d, want %d: %+v", got-notesBefore, 1, resultNotes(s.notifier.all()))
			}
			last := resultNotes(s.notifier.all())
			if last[len(last)-1].Body != "Failed: state_locked" {
				t.Fatalf("recheck failure body = %q", last[len(last)-1].Body)
			}
			if got := s.ctl.View().LastAction; got != "Failed: state_locked" {
				t.Fatalf("recheck failure Last action = %q", got)
			}
		})
	}

	if staleProposalError(ActionProposalAccept, &EnvelopeError{Kind: contract.NotFound, Message: "rule not found"}) {
		t.Fatal("accept unroute missing-rule failure was classified as stale")
	}
	if !staleProposalError(ActionProposalAccept, &EnvelopeError{Kind: contract.StateLocked, Message: "proposal was already decided"}) {
		t.Fatal("stale accept was not classified as stale")
	}
	if staleProposalError(ActionProposalAccept, &EnvelopeError{Kind: contract.Internal, Message: "proposal was already decided"}) {
		t.Fatal("unrelated internal error was classified as stale")
	}
}

func TestProposalAcceptRouteRunsOnTheClick(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	view := s.ctl.View()
	node, ok := findNode(view.Root, "proposals.pending.p-route-2.accept")
	if !ok || !node.Enabled || node.Target.ProposalID != "p-route-2" {
		t.Fatalf("accept node = %+v", node)
	}
	res, err := s.ctl.Trigger(ctx, node.Action, node.Target)
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("accept route = %+v, %v", res, err)
	}
	reqs := s.caller.requests()
	accepts := 0
	for _, req := range reqs {
		if req.Op == control.OpProposalsAccept {
			accepts++
			if req.ID != "p-route-2" {
				t.Fatalf("accept id = %q, want p-route-2", req.ID)
			}
		}
	}
	if accepts != 1 {
		t.Fatalf("accept requests = %d, want 1", accepts)
	}
	if got := s.ctl.View().LastAction; got != "Proposal accepted" {
		t.Fatalf("last action = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, "other.example") {
			t.Fatalf("notification leaked the proposal destination: %q", note.Body)
		}
	}
}

// TestProposalAcceptSuffixOnlyForHostnameRoutes covers the suffix acceptance
// action: it is offered only for hostname route proposals and sends
// rule_kind=domain_suffix, while plain Accept stays exact-domain.
func TestProposalAcceptSuffixOnlyForHostnameRoutes(t *testing.T) {
	fx := newFixture()
	fx.proposals = append(fx.proposals, control.ProposalView{
		ID: "p-ip-route", Kind: contract.ProposalRoute,
		Destination: contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("192.0.2.10"), Port: 443},
		Status:      contract.ProposalPending,
	})
	s := newSetup(t, fx, nil)
	view := s.ctl.View()

	for _, id := range []string{"p-ip-route", "p-unroute-1"} {
		if n, ok := findNode(view.Root, "proposals.pending."+id+".accept-suffix"); ok {
			t.Fatalf("%s offered suffix acceptance: %+v", id, n)
		}
	}
	node, ok := findNode(view.Root, "proposals.pending.p-route-1.accept-suffix")
	if !ok || !node.Enabled || node.Action != ActionProposalAcceptSuffix || node.Target.ProposalID != "p-route-1" {
		t.Fatalf("suffix node = %+v", node)
	}
	if node.Label != "Accept as domain suffix (routed.example)" {
		t.Fatalf("suffix label = %q", node.Label)
	}

	res, err := s.ctl.Trigger(context.Background(), node.Action, node.Target)
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("suffix accept = %+v, %v", res, err)
	}
	var last control.Request
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsAccept {
			last = req
		}
	}
	if last.ID != "p-route-1" || last.RuleKind != string(contract.RuleDomainSuffix) {
		t.Fatalf("suffix accept request = %+v", last)
	}
	if got := s.ctl.View().LastAction; got != "Proposal accepted as a domain suffix" {
		t.Fatalf("last action = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, "routed.example") {
			t.Fatalf("notification leaked the proposal destination: %q", note.Body)
		}
	}

	// Plain Accept does not choose a rule kind: the service keeps the exact
	// domain rule it proposed.
	if _, err := s.ctl.Trigger(context.Background(), ActionProposalAccept, Target{ProposalID: "p-route-2"}); err != nil {
		t.Fatalf("plain accept: %v", err)
	}
	last = control.Request{}
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsAccept {
			last = req
		}
	}
	if last.ID != "p-route-2" || last.RuleKind != "" {
		t.Fatalf("plain accept request = %+v", last)
	}
}

// TestRedactedPoolProposalWithholdsAccept covers a stale pool-endpoint
// proposal: the tray shows the redacted marker, withholds both accept actions,
// and keeps Reject and Recheck available (D65). A normal route keeps both
// accept actions.
func TestRedactedPoolProposalWithholdsAccept(t *testing.T) {
	fx := newFixture()
	fx.proposals = append(fx.proposals,
		control.ProposalView{
			ID: "p-redacted-domain", Kind: contract.ProposalRoute,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: control.PoolExitDestinationLabel},
			Status:      contract.ProposalPending, DestinationRedacted: true,
		},
		control.ProposalView{
			ID: "p-redacted-ip", Kind: contract.ProposalRoute,
			Destination: contract.Destination{Kind: contract.DestIP},
			Status:      contract.ProposalPending, DestinationRedacted: true,
		},
	)
	s := newSetup(t, fx, nil)
	ctx := context.Background()
	view := s.ctl.View()
	for _, id := range []string{"p-redacted-domain", "p-redacted-ip"} {
		accept, ok := findNode(view.Root, "proposals.pending."+id+".accept")
		if !ok || accept.Enabled {
			t.Fatalf("%s accept = %+v, want it disabled", id, accept)
		}
		if n, ok := findNode(view.Root, "proposals.pending."+id+".accept-suffix"); ok {
			t.Fatalf("%s offered suffix acceptance: %+v", id, n)
		}
		if reject, ok := findNode(view.Root, "proposals.pending."+id+".reject"); !ok || !reject.Enabled {
			t.Fatalf("%s reject = %+v, want it enabled", id, reject)
		}
		if recheck, ok := findNode(view.Root, "proposals.pending."+id+".recheck"); !ok || !recheck.Enabled {
			t.Fatalf("%s recheck = %+v, want it enabled", id, recheck)
		}
		if _, err := s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: contract.ProposalID(id)}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("%s accept trigger = %v, want ErrBlocked", id, err)
		}
		if got := s.caller.countOp(control.OpProposalsAccept); got != 0 {
			t.Fatalf("%s accept reached the socket %d times", id, got)
		}
	}
	if n, _ := findNode(view.Root, "proposals.pending.p-redacted-ip"); !strings.Contains(n.Label, control.PoolExitDestinationLabel) {
		t.Fatalf("redacted label = %q, want the display marker", n.Label)
	}
	if n, ok := findNode(view.Root, "proposals.pending.p-route-1.accept"); !ok || !n.Enabled {
		t.Fatalf("normal accept = %+v, want it enabled", n)
	}
	if n, ok := findNode(view.Root, "proposals.pending.p-route-1.accept-suffix"); !ok || !n.Enabled {
		t.Fatalf("normal suffix accept = %+v, want it enabled", n)
	}
}

// TestRedactedPoolUnrouteKeepsAccept covers the D65 edge case where the stale
// proposal is an unroute suggestion: its destination is hidden like a route
// proposal's, but accepting it only removes a rule, so Accept stays enabled and
// suffix acceptance is still not offered.
func TestRedactedPoolUnrouteKeepsAccept(t *testing.T) {
	fx := newFixture()
	fx.proposals = []control.ProposalView{{
		ID: "p-redacted-unroute", Kind: contract.ProposalUnroute, RuleID: "r-000",
		Destination: contract.Destination{Kind: contract.DestDomain, Host: control.PoolExitDestinationLabel},
		Status:      contract.ProposalPending, DestinationRedacted: true,
	}}
	s := newSetup(t, fx, nil)
	ctx := context.Background()
	view := s.ctl.View()
	accept, ok := findNode(view.Root, "proposals.pending.p-redacted-unroute.accept")
	if !ok || !accept.Enabled {
		t.Fatalf("redacted unroute accept = %+v, want it enabled", accept)
	}
	if n, ok := findNode(view.Root, "proposals.pending.p-redacted-unroute.accept-suffix"); ok {
		t.Fatalf("redacted unroute offered suffix acceptance: %+v", n)
	}
	if reject, ok := findNode(view.Root, "proposals.pending.p-redacted-unroute.reject"); !ok || !reject.Enabled {
		t.Fatalf("redacted unroute reject = %+v, want it enabled", reject)
	}
	if recheck, ok := findNode(view.Root, "proposals.pending.p-redacted-unroute.recheck"); !ok || recheck.Enabled {
		t.Fatalf("redacted unroute recheck = %+v, want it disabled", recheck)
	}

	res, err := s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: "p-redacted-unroute"})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("redacted unroute accept = %+v, %v", res, err)
	}
	if got := s.caller.countOp(control.OpProposalsAccept); got != 1 {
		t.Fatalf("accept requests = %d, want 1", got)
	}
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsAccept && req.ID != "p-redacted-unroute" {
			t.Fatalf("accept id = %q, want p-redacted-unroute", req.ID)
		}
	}
	if got := s.ctl.View().LastAction; got != "Unroute accepted; rule removed" {
		t.Fatalf("last action = %q", got)
	}
}

// TestProposalAcceptSuffixWithoutHint keeps the action available when a
// service response does not carry the additive suffix hint: the base label is
// shown and the action stays enabled.
func TestProposalAcceptSuffixWithoutHint(t *testing.T) {
	fx := newFixture()
	fx.proposals[0].Suffix = ""
	s := newSetup(t, fx, nil)
	node, ok := findNode(s.ctl.View().Root, "proposals.pending.p-route-1.accept-suffix")
	if !ok || !node.Enabled || node.Action != ActionProposalAcceptSuffix || node.Label != "Accept as domain suffix" {
		t.Fatalf("suffix node without hint = %+v", node)
	}
}

func TestProposalAcceptUnrouteRunsOnClickWithTheSelectedProposal(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	view := s.ctl.View()
	node, ok := findNode(view.Root, "proposals.pending.p-unroute-1.accept")
	if !ok || !node.Enabled || node.Target.ProposalID != "p-unroute-1" {
		t.Fatalf("accept node = %+v", node)
	}
	res, err := s.ctl.Trigger(ctx, node.Action, node.Target)
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("accept unroute = %+v, %v", res, err)
	}
	reqs := s.caller.requests()
	accepts := 0
	for _, req := range reqs {
		if req.Op == control.OpProposalsAccept {
			accepts++
			if req.ID != "p-unroute-1" {
				t.Fatalf("accept id = %q, want p-unroute-1", req.ID)
			}
		}
	}
	if accepts != 1 {
		t.Fatalf("accept requests = %d, want 1", accepts)
	}
	if got := s.ctl.View().LastAction; got != "Unroute accepted; rule removed" {
		t.Fatalf("last action = %q", got)
	}
	for _, note := range resultNotes(s.notifier.all()) {
		if strings.Contains(note.Body, "rule-000.example") {
			t.Fatalf("notification leaked the unroute destination: %q", note.Body)
		}
	}
}

func TestUnrouteRecheckIsRejectedByTheAvailabilityRule(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	view := s.ctl.View()
	node, ok := findNode(view.Root, "proposals.pending.p-unroute-1.recheck")
	if !ok || node.Enabled {
		t.Fatalf("unroute recheck menu node = %+v", node)
	}
	if _, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-unroute-1"}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("unroute recheck trigger = %v, want ErrBlocked", err)
	}
	if s.caller.countOp(control.OpProposalsRecheck) != 0 {
		t.Fatal("unroute recheck reached the socket")
	}

	// A route proposal still rechecks, exactly once through the job slot.
	if res, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-route-2"}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("route recheck = %+v, %v", res, err)
	}
	waitFor(t, "recheck job", func() bool { return s.ctl.View().Job == nil })
	if s.caller.countOp(control.OpProposalsRecheck) != 1 {
		t.Fatalf("recheck requests = %d, want 1", s.caller.countOp(control.OpProposalsRecheck))
	}
}

func TestProposalRejectRecheckAndClearReachTheSocketOnce(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()

	res, err := s.ctl.Trigger(ctx, ActionProposalReject, Target{ProposalID: "p-route-1"})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("reject = %+v, %v", res, err)
	}
	if s.caller.countOp(control.OpProposalsReject) != 1 {
		t.Fatal("reject did not reach the socket once")
	}
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsReject && req.ID != "p-route-1" {
			t.Fatalf("reject id = %q, want p-route-1", req.ID)
		}
	}
	if got := s.ctl.View().LastAction; got != "Proposal rejected" {
		t.Fatalf("last action after reject = %q", got)
	}

	if res, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-route-2"}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("recheck = %+v, %v", res, err)
	}
	waitFor(t, "recheck job", func() bool { return s.ctl.View().Job == nil })
	if s.caller.countOp(control.OpProposalsRecheck) != 1 {
		t.Fatalf("recheck requests = %d, want 1", s.caller.countOp(control.OpProposalsRecheck))
	}
	if got := s.ctl.View().LastAction; got != "Proposal rechecked" {
		t.Fatalf("last action after recheck = %q", got)
	}

	res, err = s.ctl.Trigger(ctx, ActionProposalsClear, Target{})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("clear = %+v, %v", res, err)
	}
	if s.caller.countOp(control.OpProposalsClear) != 1 {
		t.Fatal("clear did not reach the socket once")
	}
	if got := s.ctl.View().LastAction; got != "Cleared 2 proposals" {
		t.Fatalf("last action after clear = %q", got)
	}

	res, err = s.ctl.Trigger(ctx, ActionProposalsClearAll, Target{})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("clear all = %+v, %v", res, err)
	}
	if s.caller.countOp(control.OpProposalsClearAll) != 1 {
		t.Fatal("clear all did not reach the socket once")
	}
	if got := s.ctl.View().LastAction; got != "Cleared 5 proposals" {
		t.Fatalf("last action after clear all = %q", got)
	}
}

func TestMaliciousProposalAndRuleIDsStayOutOfKeysAndLabels(t *testing.T) {
	bad := "id-\x1b[2J\u202e\r\n" + strings.Repeat("z", 100)
	fx := newFixture()
	fx.rules[0].ID = contract.RuleID(bad)
	fx.proposals[0].ID = contract.ProposalID("p-" + bad)
	fx.proposals[0].Kind = contract.ProposalUnroute
	fx.proposals[0].RuleID = contract.RuleID(bad)
	s := newSetup(t, fx, nil)
	ctx := context.Background()

	walk(s.ctl.View().Root, func(n Node) {
		if containsControl(n.Key) {
			t.Fatalf("unsafe menu key: %q", n.Key)
		}
		if containsControl(n.Label) || runeLen(n.Label) > LabelLimit {
			t.Fatalf("unsafe label at %q: %q", n.Key, n.Label)
		}
	})

	if _, err := s.ctl.Trigger(ctx, ActionRuleRemove, Target{RuleID: contract.RuleID(bad)}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, req := range s.caller.requests() {
		if req.Op == control.OpRulesRemove {
			found = true
			if req.ID != bad {
				t.Fatalf("click sent %q, want the selected id", req.ID)
			}
		}
	}
	if !found {
		t.Fatal("click did not send the selected rule id")
	}
}

func TestProposalActionsNeverPutDestinationsInOutcomeText(t *testing.T) {
	const canary = "d21-canary.example"
	fx := newFixture()
	fx.proposals = []control.ProposalView{
		{ID: "p-d21-accept", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: canary, Port: 443}, Status: contract.ProposalPending},
		{ID: "p-d21-suffix", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: canary, Port: 443}, Status: contract.ProposalPending},
		{ID: "p-d21-reject", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: canary, Port: 443}, Status: contract.ProposalPending},
		{ID: "p-d21-recheck", Kind: contract.ProposalRoute, Destination: contract.Destination{Kind: contract.DestDomain, Host: canary, Port: 443}, Status: contract.ProposalPending},
		{ID: "p-d21-unroute", Kind: contract.ProposalUnroute, RuleID: "r-000", Destination: contract.Destination{Kind: contract.DestDomain, Host: canary, Port: 443}, Status: contract.ProposalPending},
	}
	s := newSetup(t, fx, nil)
	ctx := context.Background()

	var texts []string
	record := func() {
		view := s.ctl.View()
		texts = append(texts, view.LastAction)
	}
	step := func(action Action, target Target) {
		t.Helper()
		res, err := s.ctl.Trigger(ctx, action, target)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		texts = append(texts, res.Message)
	}
	step(ActionProposalAccept, Target{ProposalID: "p-d21-accept"})
	record()
	step(ActionProposalAcceptSuffix, Target{ProposalID: "p-d21-suffix"})
	record()
	step(ActionProposalReject, Target{ProposalID: "p-d21-reject"})
	record()
	step(ActionProposalRecheck, Target{ProposalID: "p-d21-recheck"})
	waitFor(t, "recheck job", func() bool { return s.ctl.View().Job == nil })
	record()
	step(ActionProposalAccept, Target{ProposalID: "p-d21-unroute"})
	record()
	step(ActionProposalsClear, Target{})
	record()

	for _, note := range resultNotes(s.notifier.all()) {
		texts = append(texts, note.Title, note.Body)
	}
	for _, text := range texts {
		lower := strings.ToLower(text)
		for _, forbidden := range []string{"d21-canary", "example", "http", "://", "secret"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("outcome text leaked %q: %q", forbidden, text)
			}
		}
	}
	// D21 allows the destination only as the live in-memory menu view.
	if snap := s.ctl.Snapshot(); len(snap.Proposals) != 5 || snap.Proposals[0].Destination == "" {
		t.Fatalf("live proposal view lost its destination: %+v", snap.Proposals)
	}
}

func TestProposalGroupingSeparatesPendingFromDecided(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()
	if n, _ := findNode(view.Root, "proposals"); n.Label != "Proposals (3)" {
		t.Fatalf("pending count label = %q", n.Label)
	}
	if n, _ := findNode(view.Root, "proposals.decided"); n.Label != "Show decided (2)" {
		t.Fatalf("decided count label = %q", n.Label)
	}
	pending, ok := findNode(view.Root, "proposals")
	if !ok {
		t.Fatal("no proposals submenu")
	}
	pendingKeys := make(map[string]bool)
	for _, child := range pending.Children {
		pendingKeys[child.Key] = true
	}
	for _, key := range []string{"proposals.pending.p-route-1", "proposals.pending.p-route-2", "proposals.pending.p-unroute-1"} {
		if !pendingKeys[key] {
			t.Fatalf("pending group is missing %q", key)
		}
	}
	if pendingKeys["proposals.decided.p-accepted"] {
		t.Fatal("accepted proposal is in the pending group")
	}
	decided, _ := findNode(view.Root, "proposals.decided")
	var decidedLabels []string
	for _, child := range decided.Children {
		decidedLabels = append(decidedLabels, child.Key)
	}
	joined := strings.Join(decidedLabels, ",")
	if !strings.Contains(joined, "p-accepted") || !strings.Contains(joined, "p-expired") {
		t.Fatalf("decided group keys = %v", decidedLabels)
	}
	if strings.Contains(joined, "p-route-1") {
		t.Fatalf("pending proposal is in the decided group: %v", decidedLabels)
	}
}

func TestConcurrentProposalActionAndRefresh(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	ctx := context.Background()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if i%2 == 0 {
				_ = s.ctl.RefreshLists(ctx)
				return
			}
			_ = s.ctl.View()
		}(i)
	}
	var acceptErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, acceptErr = s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: "p-unroute-1"})
	}()
	close(start)
	wg.Wait()
	if acceptErr != nil {
		t.Fatalf("accept = %v", acceptErr)
	}
	if got := s.caller.countOp(control.OpProposalsAccept); got != 1 {
		t.Fatalf("accept requests = %d, want exactly 1", got)
	}
	for _, req := range s.caller.requests() {
		if req.Op == control.OpProposalsAccept && req.ID != "p-unroute-1" {
			t.Fatalf("concurrent accept used %q", req.ID)
		}
	}
}

func TestProposalsFromDataComposeDNSHintLabels(t *testing.T) {
	d := control.ProposalsData{Proposals: []control.ProposalView{
		{
			ID: "p-hint", Kind: contract.ProposalRoute, Status: contract.ProposalPending,
			Destination:     contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.10"), Port: 443},
			DestinationHint: "api.example.com",
		},
		{
			ID: "p-iponly", Kind: contract.ProposalRoute, Status: contract.ProposalPending,
			Destination:       contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.20"), Port: 443},
			DestinationIPOnly: true,
		},
		{
			ID: "p-domain", Kind: contract.ProposalRoute, Status: contract.ProposalPending,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "plain.example", Port: 443},
		},
		{
			ID: "p-redacted", Kind: contract.ProposalRoute, Status: contract.ProposalPending,
			Destination:         contract.Destination{Kind: contract.DestIP},
			DestinationRedacted: true,
			DestinationHint:     "hidden.example",
			DestinationIPOnly:   true,
		},
	}}
	proposals := proposalsFromData(d)
	if len(proposals) != 4 {
		t.Fatalf("proposals = %+v", proposals)
	}
	byID := make(map[contract.ProposalID]Proposal, len(proposals))
	for _, p := range proposals {
		byID[p.ID] = p
	}
	for id, want := range map[contract.ProposalID]string{
		"p-hint":     "api.example.com (198.51.100.10:443)",
		"p-iponly":   "198.51.100.20:443 (IP only)",
		"p-domain":   "plain.example:443",
		"p-redacted": control.PoolExitDestinationLabel,
	} {
		if got := byID[id].Destination; got != want {
			t.Fatalf("destination for %s = %q, want %q", id, got, want)
		}
		if got := proposalLabel(byID[id]); !strings.Contains(got, want) {
			t.Fatalf("menu label for %s = %q, want %q", id, got, want)
		}
	}
	if byID["p-redacted"].SuffixOK {
		t.Fatal("redacted proposal gained suffix acceptance")
	}
	if proposalAcceptAllowed(byID["p-redacted"].Kind, byID["p-redacted"].DestinationRedacted) {
		t.Fatal("redacted route proposal became acceptable")
	}

	// Hints stay display-only under the tray's header/label bounds.
	longHint := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + ".example"
	long := proposalsFromData(control.ProposalsData{Proposals: []control.ProposalView{{
		ID: "p-long", Kind: contract.ProposalRoute, Status: contract.ProposalPending,
		Destination:     contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("198.51.100.30"), Port: 443},
		DestinationHint: longHint + "\x1b[31m",
	}}})
	if len(long) != 1 || strings.ContainsRune(long[0].Destination, 0x1b) {
		t.Fatalf("long hint destination = %+v", long)
	}
	if len([]rune(long[0].Destination)) > HeaderLimit || len([]rune(proposalLabel(long[0]))) > LabelLimit {
		t.Fatalf("long hint exceeded label bounds: dest=%d label=%d", len([]rune(long[0].Destination)), len([]rune(proposalLabel(long[0]))))
	}
}
