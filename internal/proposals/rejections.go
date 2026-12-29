package proposals

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"routelatch/internal/contract"
	"routelatch/internal/routing"
)

// ErrInvalidRejection marks a persisted permanent-rejection entry that does
// not match its own stable ID or kind.
var ErrInvalidRejection = errors.New("invalid permanently rejected proposal")

// MakeRejection builds the persisted rejection entry for a pending proposal.
// The caller owns the state mutation and the pending registry removal.
func MakeRejection(p contract.Proposal, at time.Time, note string) contract.RejectedProposal {
	return contract.RejectedProposal{
		ID:          p.ID,
		Kind:        p.Kind,
		RuleID:      p.RuleID,
		Destination: p.Destination,
		RejectedAt:  at.UTC(),
		Note:        note,
	}
}

// ValidateRejections checks every persisted permanent rejection before the
// service trusts state.json or a backup. It never mutates the input.
func ValidateRejections(list []contract.RejectedProposal) error {
	seen := make(map[contract.ProposalID]struct{}, len(list))
	for _, r := range list {
		if err := validRejection(r); err != nil {
			return err
		}
		if _, dup := seen[r.ID]; dup {
			return ErrInvalidRejection
		}
		seen[r.ID] = struct{}{}
	}
	return nil
}

func validRejection(r contract.RejectedProposal) error {
	if !validRejectionDestination(r.Destination) || r.RejectedAt.IsZero() {
		return ErrInvalidRejection
	}
	if strings.ContainsFunc(string(r.ID), unicode.IsControl) ||
		strings.ContainsFunc(string(r.RuleID), unicode.IsControl) ||
		strings.ContainsFunc(r.Note, unicode.IsControl) {
		return ErrInvalidRejection
	}
	switch r.Kind {
	case contract.ProposalRoute:
		if r.RuleID != "" || r.ID != StableID(r.Destination) {
			return ErrInvalidRejection
		}
	case contract.ProposalUnroute:
		if r.RuleID == "" || r.ID != contract.ProposalID(StableUnrouteID(r.RuleID)) {
			return ErrInvalidRejection
		}
	default:
		return ErrInvalidRejection
	}
	return nil
}

// validRejectionDestination requires the persisted destination to be exactly
// what the producer records for normal diagnosis: a canonical hostname or IP
// with a nonzero port, no TLS probe flag and no stray fields. Without this a
// crafted state/backup could store an uppercase or trailing-dot host whose
// StableID differs from the normalized failures the service later sees, or
// smuggle terminal control characters into persisted data.
func validRejectionDestination(dst contract.Destination) bool {
	if dst.Port == 0 || dst.TLS || dst.Prefix.IsValid() {
		return false
	}
	port := strconv.Itoa(int(dst.Port))
	switch dst.Kind {
	case contract.DestDomain:
		if dst.Host == "" || dst.Addr.IsValid() {
			return false
		}
		canonical, err := routing.NormalizeDestination(dst.Host + ":" + port)
		return err == nil && canonical.Kind == contract.DestDomain &&
			canonical.Host == dst.Host && !canonical.Addr.IsValid() &&
			!canonical.Prefix.IsValid() && canonical.Port == dst.Port && !canonical.TLS
	case contract.DestIP:
		if dst.Host != "" || !dst.Addr.IsValid() || dst.Addr.Zone() != "" || dst.Addr.IsUnspecified() {
			return false
		}
		raw := netip.AddrPortFrom(dst.Addr, dst.Port).String()
		canonical, err := routing.NormalizeDestination(raw)
		return err == nil && canonical.Kind == contract.DestIP &&
			canonical.Host == "" && canonical.Addr == dst.Addr &&
			!canonical.Prefix.IsValid() && canonical.Port == dst.Port && !canonical.TLS
	default:
		return false
	}
}

// HasRejection reports whether the persisted list already contains id.
func HasRejection(list []contract.RejectedProposal, id contract.ProposalID) bool {
	for _, r := range list {
		if r.ID == id {
			return true
		}
	}
	return false
}

// HasOrphanUnrouteRejections reports whether an unroute rejection names a
// rule that no longer exists in st.Rules.
func HasOrphanUnrouteRejections(st *contract.State) bool {
	rules := make(map[contract.RuleID]struct{}, len(st.Rules))
	for _, rule := range st.Rules {
		rules[rule.ID] = struct{}{}
	}
	for _, r := range st.RejectedProposals {
		if r.Kind == contract.ProposalUnroute {
			if _, ok := rules[r.RuleID]; !ok {
				return true
			}
		}
	}
	return false
}

// PruneUnrouteRejections drops unroute rejections whose rule no longer exists.
// Rule IDs are never reused, so such an entry can never suppress anything and
// would only retain a stale destination. Route rejections are kept until the
// user explicitly un-rejects them.
func PruneUnrouteRejections(st *contract.State) bool {
	if !HasOrphanUnrouteRejections(st) {
		return false
	}
	rules := make(map[contract.RuleID]struct{}, len(st.Rules))
	for _, rule := range st.Rules {
		rules[rule.ID] = struct{}{}
	}
	out := st.RejectedProposals[:0]
	for _, r := range st.RejectedProposals {
		if r.Kind == contract.ProposalUnroute {
			if _, ok := rules[r.RuleID]; !ok {
				continue
			}
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		st.RejectedProposals = nil
	} else {
		st.RejectedProposals = out
	}
	return true
}
