package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/proposals"
)

func TestPermanentRejectionsPersistBackupAndRestore(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "rejected.example", Port: 443}
	entry := contract.RejectedProposal{
		ID: proposals.StableID(dst), Kind: contract.ProposalRoute, Destination: dst,
		RejectedAt: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC), Note: "keep out",
	}
	snap, err := s.Mutate(ctx, func(st *contract.State) error {
		st.RejectedProposals = []contract.RejectedProposal{entry}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.RejectedProposals) != 1 || snap.State.RejectedProposals[0].ID != entry.ID {
		t.Fatalf("mutated rejections = %+v", snap.State.RejectedProposals)
	}
	raw := readStateFile(t, s)
	if !strings.Contains(string(raw), `"rejected_proposals"`) || !strings.Contains(string(raw), "rejected.example") {
		t.Fatalf("state file lost the explicit rejection list:\n%s", raw)
	}
	ref, err := s.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutate(ctx, func(st *contract.State) error {
		st.RejectedProposals = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(readStateFile(t, s)), `"rejected_proposals"`) {
		t.Fatalf("empty rejection list was not omitted:\n%s", readStateFile(t, s))
	}
	restored, err := s.Restore(ctx, ref)
	if err != nil {
		t.Fatalf("restore with rejections: %v", err)
	}
	if len(restored.State.RejectedProposals) != 1 || restored.State.RejectedProposals[0].ID != entry.ID {
		t.Fatalf("restored rejections = %+v, want %+v", restored.State.RejectedProposals, entry)
	}
}

// TestPreRejectionBackupStillVerifies covers the upgrade boundary: a backup
// written before RejectedProposals existed has no rejected_proposals key, and
// its checksum must still match the unchanged payload because the empty field
// is omitted.
func TestPreRejectionBackupStillVerifies(t *testing.T) {
	type preRejectionState struct {
		SchemaVersion contract.SchemaVersion     `json:"schema_version"`
		PolicyVersion contract.PolicyVersion     `json:"policy_version"`
		Mode          contract.Mode              `json:"mode"`
		SelectedExit  contract.ExitID            `json:"selected_exit,omitempty"`
		Rules         []contract.Rule            `json:"rules"`
		Bypass        []contract.Rule            `json:"bypass,omitempty"`
		Sources       []contract.Source          `json:"sources"`
		Records       []contract.Record          `json:"records"`
		Health        []contract.ExitHealth      `json:"health"`
		Desktop       contract.DesktopProxyState `json:"desktop"`
		UpdatedAt     time.Time                  `json:"updated_at"`
	}
	payload, err := json.Marshal(preRejectionState{
		SchemaVersion: contract.SchemaVersionCurrent,
		PolicyVersion: 7,
		Mode:          contract.ModeTargeted,
		Rules: []contract.Rule{{
			ID: "r-keep", Kind: contract.RuleDomain, Host: "keep.example",
			Origin: contract.RuleOriginUser,
		}},
		Bypass: []contract.Rule{{
			ID: "r-bypass", Kind: contract.RuleDomainSuffix, Host: "direct.example",
			Origin: contract.RuleOriginUser,
		}},
		Sources: []contract.Source{}, Records: []contract.Record{},
		Health: []contract.ExitHealth{}, Desktop: contract.DesktopProxyState{},
		UpdatedAt: time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), `"rejected_proposals"`) {
		t.Fatalf("pre-change fixture unexpectedly names rejected_proposals: %s", payload)
	}
	sum := sha256.Sum256(payload)
	s := newTestStore(t)
	path := writeLegacyBackup(t, s, payload, "sha256:"+hex.EncodeToString(sum[:]))
	if _, state, err := s.InspectBackup(path); err != nil {
		t.Fatalf("pre-rejection backup did not verify: %v", err)
	} else if len(state.Rules) != 1 || len(state.Bypass) != 1 || len(state.RejectedProposals) != 0 {
		t.Fatalf("decoded pre-rejection backup = %+v", state)
	}
}

func TestLegacyProposalScrubKeepsRejectedProposalsList(t *testing.T) {
	in := []byte(`{"mode":"targeted","proposals":[{"destination":{"host":"old.invalid"}}],"rejected_proposals":[{"id":"p-1","destination":{"host":"explicit.invalid"}}],"rules":[]}`)
	out := scrubProposalHistory(in)
	if strings.Contains(string(out), `"proposals"`) || strings.Contains(string(out), "old.invalid") {
		t.Fatalf("legacy proposals survived scrub: %s", out)
	}
	if !strings.Contains(string(out), `"rejected_proposals"`) || !strings.Contains(string(out), "explicit.invalid") {
		t.Fatalf("scrub removed the explicit rejection list: %s", out)
	}
}
