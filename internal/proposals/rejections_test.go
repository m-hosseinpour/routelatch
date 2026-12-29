package proposals

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestPermanentRejectionGuardsUpsertAndSuggestUnroute(t *testing.T) {
	r, c := newTestRegistry()
	routeDst := domain("blocked.example", 443)
	p, created, err := r.Upsert(routeDst, refused("blocked.example:443", c.t), "")
	if err != nil || !created {
		t.Fatalf("seed route proposal: created=%v err=%v", created, err)
	}
	rejected := map[contract.ProposalID]bool{}
	r.SetPermanentRejectionLookup(func(id contract.ProposalID) bool { return rejected[id] })

	rejected[p.ID] = true
	if got := r.Delete(p.ID); !got {
		t.Fatal("delete pending proposal reported false")
	}
	if _, created, err := r.Upsert(domain("blocked.example", 8443), refused("blocked.example:8443", c.t), ""); !errors.Is(err, ErrPermanentlyRejected) || created {
		t.Fatalf("rejected destination upsert = created %v err %v, want ErrPermanentlyRejected", created, err)
	}
	if len(r.List()) != 0 {
		t.Fatal("blocked upsert created a proposal")
	}

	ruleID := contract.RuleID("r-1")
	unrouteID := contract.ProposalID(StableUnrouteID(ruleID))
	rejected[unrouteID] = true
	if _, created, err := r.SuggestUnroute(ruleID, routeDst, ""); !errors.Is(err, ErrPermanentlyRejected) || created {
		t.Fatalf("rejected unroute suggestion = created %v err %v, want ErrPermanentlyRejected", created, err)
	}

	delete(rejected, p.ID)
	if _, created, err := r.Upsert(routeDst, refused("blocked.example:443", c.t), ""); err != nil || !created {
		t.Fatalf("un-rejected upsert = created %v err %v, want created", created, err)
	}
}

func TestRejectionValidationAndOrphanPruning(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	routeDst := domain("example.com", 443)
	route := MakeRejection(contract.Proposal{
		ID: StableID(routeDst), Kind: contract.ProposalRoute, Destination: routeDst,
	}, at, "no")
	unrouteDst := domain("rule.example", 443)
	unroute := MakeRejection(contract.Proposal{
		ID: contract.ProposalID(StableUnrouteID("r-1")), Kind: contract.ProposalUnroute,
		RuleID: "r-1", Destination: unrouteDst,
	}, at, "")
	if err := ValidateRejections([]contract.RejectedProposal{route, unroute}); err != nil {
		t.Fatalf("valid rejections refused: %v", err)
	}
	if !HasRejection([]contract.RejectedProposal{route, unroute}, route.ID) {
		t.Fatal("HasRejection missed route id")
	}

	badID := route
	badID.ID = "p-wrong"
	if err := ValidateRejections([]contract.RejectedProposal{badID}); !errors.Is(err, ErrInvalidRejection) {
		t.Fatalf("wrong id validation = %v, want ErrInvalidRejection", err)
	}
	badKind := route
	badKind.Kind = "other"
	if err := ValidateRejections([]contract.RejectedProposal{badKind}); !errors.Is(err, ErrInvalidRejection) {
		t.Fatalf("bad kind validation = %v, want ErrInvalidRejection", err)
	}
	if err := ValidateRejections([]contract.RejectedProposal{route, route}); !errors.Is(err, ErrInvalidRejection) {
		t.Fatalf("duplicate validation = %v, want ErrInvalidRejection", err)
	}
	badUnroute := unroute
	badUnroute.RuleID = ""
	if err := ValidateRejections([]contract.RejectedProposal{badUnroute}); !errors.Is(err, ErrInvalidRejection) {
		t.Fatalf("unroute without rule id = %v, want ErrInvalidRejection", err)
	}

	// Persisted destinations must be canonical and metadata must reject
	// terminal control characters: state/backup is untrusted input at startup
	// and restore (D92).
	badNote := route
	badNote.Note = "no\x1b[31m"
	badHost := route
	badHost.Destination.Host = "EXAMPLE.COM"
	badHost.ID = StableID(badHost.Destination)
	badTrailing := route
	badTrailing.Destination.Host = "example.com."
	badTrailing.ID = StableID(badTrailing.Destination)
	badTLS := route
	badTLS.Destination.TLS = true
	badRouteRuleID := route
	badRouteRuleID.RuleID = "r-1"
	badUnrouteControl := unroute
	badUnrouteControl.RuleID = "r-1\n"
	badUnrouteControl.ID = contract.ProposalID(StableUnrouteID(badUnrouteControl.RuleID))
	badUnrouteHost := unroute
	badUnrouteHost.Destination.Host = "RULE.EXAMPLE"
	mappedDst := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("::ffff:192.0.2.1"), Port: 443}
	badMapped := contract.RejectedProposal{
		ID: StableID(mappedDst), Kind: contract.ProposalRoute, Destination: mappedDst,
		RejectedAt: at,
	}
	badPrefix := route
	badPrefix.Destination.Prefix = netip.MustParsePrefix("192.0.2.0/24")
	for name, bad := range map[string]contract.RejectedProposal{
		"control note":           badNote,
		"uppercase route host":   badHost,
		"trailing dot host":      badTrailing,
		"tls flag":               badTLS,
		"route rule id":          badRouteRuleID,
		"control unroute rule":   badUnrouteControl,
		"uppercase unroute host": badUnrouteHost,
		"mapped ipv4 route":      badMapped,
		"stray prefix":           badPrefix,
	} {
		if err := ValidateRejections([]contract.RejectedProposal{bad}); !errors.Is(err, ErrInvalidRejection) {
			t.Errorf("%s validation = %v, want ErrInvalidRejection", name, err)
		}
	}

	ipDst := contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("2001:db8::1"), Port: 8443}
	ipRoute := MakeRejection(contract.Proposal{
		ID: StableID(ipDst), Kind: contract.ProposalRoute, Destination: ipDst,
	}, at, "")
	if err := ValidateRejections([]contract.RejectedProposal{ipRoute}); err != nil {
		t.Fatalf("canonical IPv6 rejection refused: %v", err)
	}

	st := &contract.State{
		Rules:             []contract.Rule{{ID: "r-2", Kind: contract.RuleDomain, Host: "keep.example", Origin: contract.RuleOriginUser}},
		RejectedProposals: []contract.RejectedProposal{route, unroute},
	}
	if !HasOrphanUnrouteRejections(st) {
		t.Fatal("missing orphan unroute rejection was not detected")
	}
	if !PruneUnrouteRejections(st) {
		t.Fatal("prune reported no change")
	}
	if len(st.RejectedProposals) != 1 || st.RejectedProposals[0].ID != route.ID {
		t.Fatalf("pruned rejections = %+v, want only the route entry", st.RejectedProposals)
	}
	if PruneUnrouteRejections(st) {
		t.Fatal("second prune reported a change")
	}
}
