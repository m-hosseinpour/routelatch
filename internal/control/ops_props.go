package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/diagnostics"
	"routelatch/internal/platform"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
	"routelatch/internal/proposals"
	"routelatch/internal/routing"
)

// ---------- diagnose ----------

// AttemptView is one bounded probe outcome in the documented duration_ms
// shape (the diagnostics package keeps nanoseconds internally).
type AttemptView struct {
	Kind       contract.ProbeKind    `json:"kind"`
	Outcome    contract.ProbeOutcome `json:"outcome"`
	Failure    contract.ErrorKind    `json:"failure,omitempty"`
	HTTPStatus int                   `json:"http_status,omitempty"`
	DurationMS int64                 `json:"duration_ms"`
}

func attemptViews(in []diagnostics.Attempt) []AttemptView {
	out := make([]AttemptView, 0, len(in))
	for _, a := range in {
		out = append(out, AttemptView{
			Kind: a.Kind, Outcome: a.Outcome, Failure: a.Failure,
			HTTPStatus: a.HTTPStatus, DurationMS: a.Duration.Milliseconds(),
		})
	}
	return out
}

// DiagnoseData is the `diagnose` payload.
type DiagnoseData struct {
	Destination contract.Destination `json:"destination"`
	Kind        string               `json:"kind"`
	Attempts    []AttemptView        `json:"attempts"`
	Eligible    bool                 `json:"eligible"`
	// Reason explains an otherwise eligible destination that was refused, for
	// example pool_endpoint or pool_not_accessible. It is additive and absent
	// for ordinary answers.
	Reason     string              `json:"reason,omitempty"`
	ProposalID contract.ProposalID `json:"proposal_id,omitempty"`
	Scope      string              `json:"scope"`
}

func (s *Service) diagnose(ctx context.Context, req Request) (DiagnoseData, error) {
	if strings.EqualFold(req.Kind, "pool") {
		return DiagnoseData{}, &contract.Failure{
			Kind: contract.Unsupported, Path: contract.PathLocal, Op: "diagnostics.diagnose",
			Message: "pool-path diagnosis is outside v1; only direct, bounded probes are supported",
		}
	}
	if s.diag == nil {
		return DiagnoseData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "diagnostics.diagnose", Message: "diagnostics are not running"}
	}
	dst, err := routing.NormalizeDestination(strings.TrimSpace(req.Input))
	if err != nil {
		return DiagnoseData{}, err
	}
	if dst.Port == 0 {
		return DiagnoseData{}, usage("diagnose needs host:port")
	}
	res, err := s.diag.Diagnose(ctx, dst)
	if err != nil {
		return DiagnoseData{}, mapDiagnosticsError(err)
	}
	s.logger.Logf(levelInfo, "diagnose", "kind=direct eligible=%t attempts=%d", res.Eligible, len(res.Attempts))
	return DiagnoseData{
		Destination: res.Destination, Kind: "direct", Attempts: attemptViews(res.Attempts),
		Eligible: res.Eligible, Reason: res.Reason, ProposalID: res.ProposalID, Scope: res.Scope,
	}, nil
}

func mapDiagnosticsError(err error) error {
	switch {
	case errors.Is(err, diagnostics.ErrProposalNotFound):
		return NotFound("proposal")
	case errors.Is(err, diagnostics.ErrProposalDecided):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "proposal was already decided"}
	case errors.Is(err, diagnostics.ErrProposalExpired):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "proposal expired"}
	case errors.Is(err, diagnostics.ErrCooldown):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "probe cooldown has not elapsed"}
	case errors.Is(err, probes.ErrProbeCooldown):
		// The prober enforces its own fixed destination cooldown, which can
		// still be running after the diagnostics cooldown has elapsed. It is
		// the same "come back later" outcome, not an internal defect: the
		// documented proposals exit set is 0/3/5/6 (docs/contracts.md §7.1).
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "probe cooldown has not elapsed"}
	case errors.Is(err, probes.ErrProbeInFlight):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "a probe for this destination is already running"}
	case errors.Is(err, diagnostics.ErrInFlight):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "a probe for this destination is already running"}
	case errors.Is(err, diagnostics.ErrClosed):
		return &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "diagnostics", Message: "diagnostics manager is closed"}
	default:
		return err
	}
}

// ---------- proposals ----------

// ProposalView is the CLI shape of one proposal.
type ProposalView struct {
	ID          contract.ProposalID     `json:"id"`
	Kind        contract.ProposalKind   `json:"kind,omitempty"`
	RuleID      contract.RuleID         `json:"rule_id,omitempty"`
	Destination contract.Destination    `json:"destination"`
	Status      contract.ProposalStatus `json:"status"`
	ExpiresAt   time.Time               `json:"expires_at"`
	Note        string                  `json:"note,omitempty"`
	// Suffix is the registrable domain a suffix acceptance would approve for a
	// hostname route proposal. It is empty when suffix acceptance is not
	// offered. It lives only in the live view (D21), never in persisted state.
	Suffix string `json:"suffix,omitempty"`
	// DestinationRedacted marks a proposal whose destination became a pool exit
	// endpoint. Destination carries a display-only placeholder with its original
	// kind; the endpoint, its port and any derived suffix are never emitted.
	// Consumers use this to withhold acceptance of route proposals while
	// keeping recheck available; an unroute suggestion stays acceptable because
	// accepting it only removes a rule (D65).
	DestinationRedacted bool `json:"destination_redacted,omitempty"`
	// DestinationHint is a display-only passive DNS domain hint for an IP
	// destination. Accept never uses it; it is never persisted.
	DestinationHint string `json:"destination_hint,omitempty"`
	// DestinationIPOnly marks a non-redacted IP proposal with no live DNS hint.
	DestinationIPOnly bool `json:"destination_ip_only,omitempty"`
}

// ProposalsData is the `proposals list` payload. RejectedPermanently is the
// separate persisted list of proposals the user refused forever (D92).
type ProposalsData struct {
	Proposals           []ProposalView         `json:"proposals"`
	RejectedPermanently []RejectedProposalView `json:"rejected_permanently,omitempty"`
}

// RejectedProposalView is the CLI/tray shape of one persisted permanent
// rejection. Destination redaction and IP display hints follow ProposalView.
type RejectedProposalView struct {
	ID                  contract.ProposalID   `json:"id"`
	Kind                contract.ProposalKind `json:"kind"`
	RuleID              contract.RuleID       `json:"rule_id,omitempty"`
	Destination         contract.Destination  `json:"destination"`
	RejectedAt          time.Time             `json:"rejected_at"`
	Note                string                `json:"note,omitempty"`
	DestinationRedacted bool                  `json:"destination_redacted,omitempty"`
	DestinationHint     string                `json:"destination_hint,omitempty"`
	DestinationIPOnly   bool                  `json:"destination_ip_only,omitempty"`
}

// PoolExitDestinationLabel is the display replacement for a proposal whose
// destination became an imported exit endpoint after the proposal was
// recorded. The view never carries the endpoint address (D65); the stable
// proposal ID still identifies the entry for reject/clear/recheck.
const PoolExitDestinationLabel = "pool exit (address hidden)"

// poolExitProposalRefusal is the reason accept refuses a stale pool-endpoint
// proposal. The address stays hidden and a rule cannot target the exit.
// Reject, clear and recheck remain available (D65).
const poolExitProposalRefusal = "destination is a pool exit server; its address is hidden and it cannot be accepted as a rule"

// proposalView renders one proposal. A destination that matches a pool exit
// endpoint keeps its original kind but loses its address, port and derived
// suffix, so list, recheck and unroute paths cannot print the exit endpoint.
// The kind is not rewritten to domain, so an address proposal never appears to
// offer suffix acceptance.
const proposalHintTimeout = 300 * time.Millisecond

// normalizeDNSHintName accepts only display-safe, canonical DNS names.
func normalizeDNSHintName(raw string) (string, bool) {
	name := strings.TrimSuffix(raw, ".")
	if name == "" || len(name) > 253 {
		return "", false
	}
	name = strings.ToLower(name)
	if name[0] == '.' || name[len(name)-1] == '.' || strings.Contains(name, "..") {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			continue
		}
		return "", false
	}
	return name, true
}

// proposalDNSHints reads short-lived passive DNS hints from the TUN runtime.
// Missing capability, errors and timeouts degrade to no hints without affecting
// proposal listing. Hints are display-only and never logged.
func (s *Service) proposalDNSHints(ctx context.Context) map[string]string {
	out := make(map[string]string)
	src, ok := s.tun.(contract.TunDNSHintSource)
	if !ok {
		return out
	}
	hctx, cancel := context.WithTimeout(ctx, proposalHintTimeout)
	defer cancel()
	hints, err := src.DNSHints(hctx)
	if err != nil || hctx.Err() != nil {
		return out
	}
	now := s.now()
	for _, h := range hints {
		if !h.ExpiresAt.After(now) {
			continue
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(h.Addr))
		if err != nil {
			continue
		}
		name, ok := normalizeDNSHintName(h.Name)
		if !ok {
			continue
		}
		out[addr.Unmap().String()] = name
	}
	return out
}

func (s *Service) proposalView(id contract.ProposalID, kind contract.ProposalKind, ruleID contract.RuleID, dst contract.Destination, status contract.ProposalStatus, expiresAt time.Time, note string, hints map[string]string) ProposalView {
	v := ProposalView{
		ID: id, Kind: kind, RuleID: ruleID, Destination: dst,
		Status: status, ExpiresAt: expiresAt, Note: SanitizeTerminal(note),
	}
	if s.poolEndpoint(dst) {
		v.Destination = contract.Destination{Kind: dst.Kind}
		if dst.Kind == contract.DestDomain {
			v.Destination.Host = PoolExitDestinationLabel
		}
		v.DestinationRedacted = true
		return v
	}
	if kind == contract.ProposalRoute && dst.Kind == contract.DestDomain {
		v.Suffix = routing.RegistrableDomain(dst.Host)
	}
	if dst.Kind == contract.DestIP {
		if dst.Addr.IsValid() {
			if hint, ok := hints[dst.Addr.Unmap().String()]; ok && hint != "" {
				v.DestinationHint = hint
				return v
			}
		}
		v.DestinationIPOnly = true
	}
	return v
}

func (s *Service) proposalViewOf(p contract.Proposal, hints map[string]string) ProposalView {
	return s.proposalView(p.ID, p.Kind, p.RuleID, p.Destination, p.Status, p.ExpiresAt, p.Note, hints)
}

func (s *Service) rejectedViewOf(r contract.RejectedProposal, hints map[string]string) RejectedProposalView {
	p := s.proposalView(r.ID, r.Kind, r.RuleID, r.Destination, contract.ProposalRejectedPermanently, time.Time{}, r.Note, hints)
	return RejectedProposalView{
		ID: p.ID, Kind: p.Kind, RuleID: p.RuleID, Destination: p.Destination,
		RejectedAt: r.RejectedAt, Note: p.Note,
		DestinationRedacted: p.DestinationRedacted, DestinationHint: p.DestinationHint,
		DestinationIPOnly: p.DestinationIPOnly,
	}
}

func (s *Service) listProposals(ctx context.Context) ProposalsData {
	hints := s.proposalDNSHints(ctx)
	list := s.props.List()
	out := make([]ProposalView, 0, len(list))
	for _, p := range list {
		out = append(out, s.proposalViewOf(p, hints))
	}
	for _, u := range s.props.ListUnroutes() {
		out = append(out, s.proposalView(contract.ProposalID(u.ID), contract.ProposalUnroute, u.RuleID, u.Destination, u.Status, u.ExpiresAt, u.Note, hints))
	}
	data := ProposalsData{Proposals: out}
	for _, r := range s.Snapshot().State.RejectedProposals {
		data.RejectedPermanently = append(data.RejectedPermanently, s.rejectedViewOf(r, hints))
	}
	return data
}

// ProposalAcceptData reports the rule created from an accepted proposal.
type ProposalAcceptData struct {
	RuleID contract.RuleID `json:"rule_id"`
}

// acceptRuleKind maps the optional `rule_kind` of proposals.accept to the rule
// kind to create. An empty kind keeps the proposal's natural rule (exact
// domain or exact IP); a hostname proposal can widen to domain_suffix. A kind
// that does not fit the proposal is refused before the proposal is consumed,
// so a request never silently creates a different kind than it asked for.
func acceptRuleKind(raw string, dst contract.Destination) (contract.RuleKind, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		switch dst.Kind {
		case contract.DestDomain:
			return contract.RuleDomain, nil
		case contract.DestIP:
			return contract.RuleIP, nil
		default:
			return "", usage("proposals accept needs a domain or IP proposal")
		}
	case "domain", "exact":
		if dst.Kind != contract.DestDomain {
			return "", usage("an address proposal cannot become a domain rule; omit rule_kind")
		}
		return contract.RuleDomain, nil
	case "domain_suffix", "suffix":
		if dst.Kind != contract.DestDomain {
			return "", usage("rule kind domain_suffix needs a hostname proposal; this proposal is an address")
		}
		return contract.RuleDomainSuffix, nil
	default:
		return "", usage("rule kind must be domain, domain_suffix or empty")
	}
}

func (s *Service) acceptProposal(ctx context.Context, rawID, rawKind string) (ProposalAcceptData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	id := contract.ProposalID(strings.TrimSpace(rawID))
	if id == "" {
		return ProposalAcceptData{}, usage("proposals accept needs a proposal id")
	}
	if s.diag == nil {
		return ProposalAcceptData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "proposals.accept", Message: "diagnostics are not running"}
	}
	p, found := s.props.Get(id)
	if found && p.Kind == contract.ProposalUnroute {
		if strings.TrimSpace(rawKind) != "" {
			return ProposalAcceptData{}, usage("an unroute proposal removes a rule; rule_kind does not apply")
		}
		ruleID, err := s.props.AcceptUnroute(proposals.UnrouteID(id))
		if err != nil {
			return ProposalAcceptData{}, mapProposalError(err)
		}
		// Accepting an unroute suggestion is the user's confirmation to remove
		// the rule; removal still runs through the normal sweep.
		if _, err := s.removeRule(ctx, string(ruleID)); err != nil {
			return ProposalAcceptData{}, err
		}
		return ProposalAcceptData{RuleID: ruleID}, nil
	}
	// Validate the requested kind against the pending proposal before Accept
	// consumes it: a refused request must leave the proposal pending.
	if !found {
		return ProposalAcceptData{}, mapProposalError(proposals.ErrNotFound)
	}
	kind, err := acceptRuleKind(rawKind, p.Destination)
	if err != nil {
		return ProposalAcceptData{}, err
	}
	operand := p.Destination.Host
	if p.Destination.Kind == contract.DestIP {
		operand = p.Destination.Addr.Unmap().String()
	}
	if kind == contract.RuleDomainSuffix {
		// A suffix acceptance covers the whole registrable domain, not just the
		// proposed endpoint (D34): shared.akamai.steamstatic.com becomes
		// steamstatic.com. Validate the derived operand before Accept consumes
		// the proposal, so a refused request still leaves it pending. A
		// non-pending proposal keeps its status error (expired/already decided)
		// instead of being pre-empted by an operand error.
		operand = routing.RegistrableDomain(operand)
		if p.Status == contract.ProposalPending {
			if _, err := normalizeRule(kind, operand); err != nil {
				return ProposalAcceptData{}, err
			}
		}
	}
	if p.Status == contract.ProposalPending {
		// A proposal can only reach here if the destination became a pool exit
		// after the proposal was recorded (the eligibility guard stops new
		// ones), or if a suffix acceptance would widen a normal proposal over a
		// pool endpoint. Refuse before Accept consumes the proposal, so the user
		// can still reject it and no rule points at pool infrastructure (D65).
		if s.poolEndpoint(p.Destination) {
			return ProposalAcceptData{}, &contract.Failure{
				Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "proposals.accept",
				Message: poolExitProposalRefusal,
			}
		}
		if kind == contract.RuleDomainSuffix &&
			pool.EndpointCoveredBySuffix(s.Snapshot().State.Records, operand) {
			return ProposalAcceptData{}, &contract.Failure{
				Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "proposals.accept",
				Message: "the accepted suffix would cover a pool exit server; accept the exact proposal or choose a narrower domain",
			}
		}
	}
	if _, err := s.diag.Accept(id); err != nil {
		return ProposalAcceptData{}, mapProposalError(err)
	}
	added, err := s.addRule(ctx, Request{Input: operand, RuleKind: string(kind), Note: "accepted from diagnostic proposal " + string(id)})
	if err != nil {
		return ProposalAcceptData{}, err
	}
	return ProposalAcceptData{RuleID: added.Rule.ID}, nil
}

// ProposalStatusData is the reject/clear payload.
type ProposalStatusData struct {
	Status  contract.ProposalStatus `json:"status,omitempty"`
	Cleared int                     `json:"cleared,omitempty"`
}

func (s *Service) rejectProposal(ctx context.Context, rawID, note string, permanent bool) (ProposalStatusData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	id := contract.ProposalID(strings.TrimSpace(rawID))
	if id == "" {
		return ProposalStatusData{}, usage("proposals reject needs a proposal id")
	}
	if s.diag == nil {
		return ProposalStatusData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "proposals.reject", Message: "diagnostics are not running"}
	}
	if permanent {
		return s.rejectProposalPermanently(ctx, id, note)
	}
	if p, ok := s.props.Get(id); ok && p.Kind == contract.ProposalUnroute {
		if err := s.props.RejectUnroute(proposals.UnrouteID(id), SanitizeTerminal(note)); err != nil {
			return ProposalStatusData{}, mapProposalError(err)
		}
	} else if err := s.diag.Reject(id, SanitizeTerminal(note)); err != nil {
		return ProposalStatusData{}, mapProposalError(err)
	}
	return ProposalStatusData{Status: contract.ProposalRejected}, nil
}

// rejectProposalPermanently persists the destination/rule refusal in state
// before removing the pending proposal from memory (D92).
func (s *Service) rejectProposalPermanently(ctx context.Context, id contract.ProposalID, note string) (ProposalStatusData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	p, found := s.props.Get(id)
	if !found {
		return ProposalStatusData{}, mapProposalError(proposals.ErrNotFound)
	}
	switch p.Status {
	case contract.ProposalPending:
	case contract.ProposalExpired:
		return ProposalStatusData{}, mapProposalError(proposals.ErrExpired)
	default:
		return ProposalStatusData{}, mapProposalError(proposals.ErrNotPending)
	}
	note = SanitizeTerminal(note)
	rejection := proposals.MakeRejection(p, s.now().UTC(), note)
	if err := proposals.ValidateRejections([]contract.RejectedProposal{rejection}); err != nil {
		return ProposalStatusData{}, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "proposals.reject", Message: "proposal cannot be permanently rejected", Err: err}
	}
	if _, _, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		out := make([]contract.RejectedProposal, 0, len(st.RejectedProposals)+1)
		out = append(out, rejection)
		for _, existing := range st.RejectedProposals {
			if existing.ID == rejection.ID {
				continue
			}
			out = append(out, existing)
		}
		st.RejectedProposals = out
		return nil
	}); err != nil {
		return ProposalStatusData{}, err
	}
	s.props.Delete(id)
	s.logger.Logf(levelInfo, "proposals.reject_permanent", "kind=%s", p.Kind)
	return ProposalStatusData{Status: contract.ProposalRejectedPermanently}, nil
}

// unrejectProposal removes one persisted permanent rejection so the
// destination or rule may be suggested again (D92).
func (s *Service) unrejectProposal(ctx context.Context, rawID string) (ProposalStatusData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	s.opMu.Lock()
	defer s.opMu.Unlock()
	id := contract.ProposalID(strings.TrimSpace(rawID))
	if id == "" {
		return ProposalStatusData{}, usage("proposals un-reject needs a proposal id")
	}
	if !proposals.HasRejection(s.Snapshot().State.RejectedProposals, id) {
		return ProposalStatusData{}, NotFound("permanent rejection")
	}
	if _, _, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		if !proposals.HasRejection(st.RejectedProposals, id) {
			return NotFound("permanent rejection")
		}
		out := make([]contract.RejectedProposal, 0, len(st.RejectedProposals))
		for _, existing := range st.RejectedProposals {
			if existing.ID == id {
				continue
			}
			out = append(out, existing)
		}
		if len(out) == 0 {
			st.RejectedProposals = nil
		} else {
			st.RejectedProposals = out
		}
		return nil
	}); err != nil {
		return ProposalStatusData{}, err
	}
	s.logger.Logf(levelInfo, "proposals.unreject", "cleared=1")
	return ProposalStatusData{Status: contract.ProposalUnrejected}, nil
}

// dropPermanentlyRejectedPending removes in-memory proposals that conflict
// with the committed permanent rejection list, for example after a restore
// brought a list that did not exist in memory when the proposal was created.
func (s *Service) dropPermanentlyRejectedPending() {
	for _, p := range s.props.List() {
		if s.permanentlyRejectedID(p.ID) {
			s.props.Delete(p.ID)
		}
	}
	for _, u := range s.props.ListUnroutes() {
		if s.permanentlyRejectedID(contract.ProposalID(u.ID)) {
			s.props.Delete(contract.ProposalID(u.ID))
		}
	}
}

// ProposalRecheckData is the `proposals recheck` payload.
type ProposalRecheckData struct {
	Proposal      ProposalView  `json:"proposal"`
	Attempts      []AttemptView `json:"attempts"`
	Eligible      bool          `json:"eligible"`
	EvidenceAdded bool          `json:"evidence_added"`
	// Reason matches diagnose when the recheck probe ran for a destination that
	// is not eligible for evidence: pool_endpoint (D65) or
	// pool_not_accessible (D85/D86).
	Reason string `json:"reason,omitempty"`
}

func (s *Service) recheckProposal(ctx context.Context, rawID string) (ProposalRecheckData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	id := contract.ProposalID(strings.TrimSpace(rawID))
	if id == "" {
		return ProposalRecheckData{}, usage("proposals recheck needs a proposal id")
	}
	if s.diag == nil {
		return ProposalRecheckData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "proposals.recheck", Message: "diagnostics are not running"}
	}
	if p, ok := s.props.Get(id); ok && p.Kind == contract.ProposalUnroute {
		return ProposalRecheckData{}, &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "an unroute proposal has no probe evidence to recheck"}
	}
	// A stale proposal whose destination became a pool exit endpoint stays
	// manually recheckable (D65). The probe target is the stored destination,
	// but the recheck payload goes through proposalViewOf, so the response never
	// carries the endpoint, its port or a derived suffix.
	res, err := s.diag.Recheck(ctx, id)
	if err != nil {
		return ProposalRecheckData{}, mapDiagnosticsError(err)
	}
	hints := s.proposalDNSHints(ctx)
	return ProposalRecheckData{
		Proposal: s.proposalViewOf(res.Proposal, hints), Attempts: attemptViews(res.Attempts),
		Eligible: res.Eligible, EvidenceAdded: res.EvidenceAdded, Reason: res.Reason,
	}, nil
}

func (s *Service) clearProposals(ctx context.Context) (ProposalStatusData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	n := s.props.Clear()
	return ProposalStatusData{Cleared: n}, nil
}

// clearAllProposals removes every proposal regardless of status or retention.
// It never touches approved rules: those live in the store, not the registry.
func (s *Service) clearAllProposals(ctx context.Context) (ProposalStatusData, error) {
	s.propsMu.Lock()
	defer s.propsMu.Unlock()
	n := s.props.ClearAll()
	return ProposalStatusData{Cleared: n}, nil
}

func mapProposalError(err error) error {
	switch {
	case errors.Is(err, proposals.ErrNotFound):
		return NotFound("proposal")
	case errors.Is(err, proposals.ErrNotPending):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "proposal was already decided"}
	case errors.Is(err, proposals.ErrExpired):
		return &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "proposal expired"}
	default:
		return err
	}
}

// ---------- desktop ----------

// DesktopData is the `desktop proxy status` payload.
type DesktopData struct {
	Environment  string   `json:"environment,omitempty"`
	Supported    bool     `json:"supported"`
	Applied      bool     `json:"applied"`
	Cleared      bool     `json:"cleared,omitempty"`
	ClearedKeys  []string `json:"cleared_keys,omitempty"`
	PreviousSet  bool     `json:"previous_set"`
	Conflict     []string `json:"conflict,omitempty"`
	Restored     []string `json:"restored,omitempty"`
	UserModified []string `json:"user_modified,omitempty"`
	Failed       []string `json:"failed,omitempty"`
	Notice       string   `json:"notice,omitempty"`
}

func (s *Service) desktopAdapterFor(health platform.HealthChecker) *platform.DesktopAdapter {
	if s.desktopAdapter != nil {
		return s.desktopAdapter(health)
	}
	return &platform.DesktopAdapter{Runner: platform.ExecRunner{}, Health: health, Now: s.now}
}

func (s *Service) desktopStatus(ctx context.Context) (DesktopData, error) {
	s.opMu.Lock()
	snap := s.Snapshot()
	s.opMu.Unlock()
	kind, err := platform.DetectDesktop(os.LookupEnv)
	out := DesktopData{
		Applied: snap.State.Desktop.Applied, Cleared: snap.State.Desktop.Cleared,
		PreviousSet: len(snap.State.Desktop.Keys) > 0,
	}
	if snap.State.Desktop.Environment != "" {
		out.Environment = SanitizeTerminal(snap.State.Desktop.Environment)
	}
	if err == nil {
		out.Environment = string(kind)
		out.Supported = true
	}
	if snap.State.Desktop.Applied {
		// Reading the desktop settings can block on an external tool, so it
		// happens after opMu is released: status must not stall mutations.
		adapter := s.desktopAdapterFor(nil)
		changed, verifyErr := adapter.Conflicts(ctx, snap.State.Desktop)
		switch {
		case verifyErr != nil:
			out.Notice = "could not verify the desktop proxy ownership; check the desktop settings tool and the recorded state"
		case len(changed) > 0:
			out.Conflict = changed
			out.Notice = "the desktop setting changed since RouteLatch applied it; run 'routelatch desktop proxy set' to re-apply or 'routelatch desktop proxy restore' to revert"
		}
	}
	return out, nil
}

type serviceHealth struct{ s *Service }

func (h serviceHealth) Check(ctx context.Context) (platform.Health, error) {
	if err := ctx.Err(); err != nil {
		return platform.Health{}, err
	}
	if !h.s.listenersOpen {
		return platform.Health{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "platform.health", Message: "no traffic listener is running"}
	}
	return platform.Health{HTTPListen: h.s.httpAddr, SOCKSListen: h.s.socksAddr}, nil
}

func (s *Service) desktopApply(ctx context.Context) (DesktopData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if !s.listenersOpen {
		return DesktopData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "desktop.apply", Message: "cannot point the desktop at a listener that is not running"}
	}
	kind, err := platform.DetectDesktop(os.LookupEnv)
	if err != nil {
		return DesktopData{}, &contract.Failure{Kind: contract.Unsupported, Path: contract.PathLocal, Op: "desktop.apply", Message: "this desktop environment is not supported; only GNOME and KDE are changed"}
	}
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap := s.Snapshot()
	targets := platform.Targets{
		HTTPListen: s.httpAddr, SOCKSListen: s.socksAddr,
		NoProxy: platform.NoProxyFor(snap.State.Bypass),
	}
	adapter := s.desktopAdapterFor(serviceHealth{s: s})
	state, err := adapter.Apply(ctx, platform.ApplyOptions{
		Kind: kind, Targets: targets, Previous: snap.State.Desktop, InstanceID: randomID("d-"),
		Save: func(ctx context.Context, marker contract.DesktopProxyState) error {
			_, err := s.store.Mutate(ctx, func(st *contract.State) error {
				st.Desktop = marker
				return nil
			})
			return err
		},
	})
	if err != nil {
		return DesktopData{}, err
	}
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.Desktop = state
		return nil
	})
	if err != nil {
		return DesktopData{}, err
	}
	s.snap.Store(&after)
	s.desktopProxyEnvLocked(ctx, true)
	return DesktopData{Environment: string(kind), Supported: true, Applied: state.Applied, PreviousSet: len(state.Keys) > 0}, nil
}

func (s *Service) desktopRestore(ctx context.Context) (DesktopData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap := s.Snapshot()
	if !snap.State.Desktop.Applied && len(snap.State.Desktop.Keys) == 0 {
		return DesktopData{Applied: false, PreviousSet: false, Notice: "no desktop proxy setting was applied by RouteLatch"}, nil
	}
	adapter := s.desktopAdapterFor(nil)
	result, err := adapter.Restore(ctx, snap.State.Desktop)
	if err != nil {
		return DesktopData{}, err
	}
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.Desktop = result.State
		return nil
	})
	if err != nil {
		return DesktopData{}, err
	}
	s.snap.Store(&after)
	s.desktopProxyEnvLocked(ctx, true)
	return DesktopData{
		Environment: snap.State.Desktop.Environment, Supported: true,
		Applied: result.State.Applied, PreviousSet: len(result.State.Keys) > 0,
		Restored: result.Restored, UserModified: result.UserModified, Failed: result.Failed,
	}, nil
}

// desktopClear disables the system proxy while keeping (or creating) the
// ownership marker, so a later restore still returns the user's original
// values. It needs no live listener, so it also works while listening is
// stopped; without a recorded environment it uses the detected desktop kind.
func (s *Service) desktopClear(ctx context.Context) (DesktopData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap := s.Snapshot()
	state := snap.State.Desktop
	kind := platform.Kind(state.Environment)
	if kind != platform.KindGNOME && kind != platform.KindKDE {
		detected, err := platform.DetectDesktop(os.LookupEnv)
		if err != nil {
			return DesktopData{}, &contract.Failure{
				Kind: contract.Unsupported, Path: contract.PathLocal, Op: "desktop.clear",
				Message: "this desktop environment is not supported; only GNOME and KDE desktop proxy settings can be cleared",
			}
		}
		kind = detected
	}
	adapter := s.desktopAdapterFor(nil)
	var saved *contract.Snapshot
	result, err := adapter.Clear(ctx, platform.ClearOptions{
		Kind: kind, State: state,
		// Persist the restore point before the desktop write, mirroring Apply:
		// a crash or a failed state write must not leave a disabled desktop
		// without the marker Restore needs.
		Save: func(ctx context.Context, marker contract.DesktopProxyState) error {
			after, merr := s.store.Mutate(ctx, func(st *contract.State) error {
				st.Desktop = marker
				return nil
			})
			if merr != nil {
				return merr
			}
			saved = &after
			return nil
		},
	})
	if saved != nil {
		s.snap.Store(saved)
	}
	if err != nil {
		return DesktopData{}, err
	}
	environment := state.Environment
	if environment == "" {
		environment = string(kind)
	}
	// Clear disables the desktop proxy without a restore, so auto mode reverts
	// the environment now (D49).
	s.desktopProxyEnvLocked(ctx, true)
	return DesktopData{
		Environment: environment, Supported: true,
		Applied: result.State.Applied, Cleared: result.State.Cleared,
		PreviousSet: len(result.State.Keys) > 0,
		ClearedKeys: result.Cleared, Notice: result.Notice,
		UserModified: result.UserModified, Failed: result.Failed,
	}, nil
}

// ---------- backup / restore ----------

// BackupData is the `backup` payload.
type BackupData struct {
	Ref contract.BackupRef `json:"ref"`
}

func (s *Service) backup(ctx context.Context) (BackupData, error) {
	ref, err := s.store.Backup(ctx)
	if err != nil {
		return BackupData{}, err
	}
	return BackupData{Ref: ref}, nil
}

// RestoreData reports the committed state after a restore.
type RestoreData struct {
	Mode          contract.Mode          `json:"mode"`
	PolicyVersion contract.PolicyVersion `json:"policy_version"`
	Closed        int                    `json:"closed"`
	Notice        string                 `json:"notice,omitempty"`
}

func (s *Service) restore(ctx context.Context, ref string) (RestoreData, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return RestoreData{}, usage("restore needs a backup path inside the backup directory")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	wasStopped := s.stopped
	_, backupState, ierr := s.store.InspectBackup(ref)
	if ierr != nil {
		return RestoreData{}, ierr
	}
	if !validMode(backupState.Mode) {
		return RestoreData{}, &contract.Failure{Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "store.restore", Message: "backup has an unknown routing mode; nothing was changed"}
	}
	if _, perr := routing.NewPolicy(backupState.PolicyVersion, routing.Config{
		Mode: backupState.Mode, Rules: backupState.Rules, Bypass: backupState.Bypass,
		SelfPorts: selfPorts(s.Snapshot().Config),
	}); perr != nil {
		return RestoreData{}, &contract.Failure{Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "store.restore", Message: "backup contains an invalid routing policy; nothing was changed", Err: perr}
	}
	if rerr := proposals.ValidateRejections(backupState.RejectedProposals); rerr != nil {
		return RestoreData{}, &contract.Failure{Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "store.restore", Message: "backup contains an invalid permanently rejected proposal; nothing was changed", Err: rerr}
	}
	if wasStopped && backupState.Mode != contract.ModeStopped && s.stoppedByThisProcess {
		return RestoreData{}, &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "service is stopped; restart it before restoring an active state"}
	}
	// Restoring a stopped state closes TUN before listeners/engine, exactly
	// like a mode-stopped change. A disable failure aborts before the backup is
	// committed, so the host is never left redirected into a dead listener.
	if !wasStopped && backupState.Mode == contract.ModeStopped {
		if err := s.stopTunForModeStopped(ctx); err != nil {
			return RestoreData{}, err
		}
	}
	before := s.Snapshot()
	after, err := s.store.RestorePath(ctx, ref)
	if err != nil {
		return RestoreData{}, err
	}
	// Orphan unroute rejections cannot suppress anything; drop them together
	// with a possible policy-version bump in one commit (D92). Rule IDs are
	// never reused, so a re-added rule cannot match an old rejection.
	orphanRejections := proposals.HasOrphanUnrouteRejections(&after.State)
	if after.State.PolicyVersion <= before.State.PolicyVersion || orphanRejections {
		after, err = s.store.Mutate(ctx, func(st *contract.State) error {
			if after.State.PolicyVersion <= before.State.PolicyVersion {
				st.PolicyVersion = before.State.PolicyVersion + 1
			}
			proposals.PruneUnrouteRejections(st)
			return nil
		})
		if err != nil {
			return RestoreData{}, err
		}
	}
	desktopNotice := s.restoreDesktopNoProxyLocked(ctx, &after, before.State.Desktop)
	notices, err := s.reconcileExitsReport(ctx, before, after)
	if err != nil {
		return RestoreData{}, err
	}
	engineNotice := strings.Join(notices, "; ")
	nextPolicy, err := s.rebuildPolicy(after)
	if err != nil {
		return RestoreData{}, err
	}
	s.commitSnapshotLocked(after, nextPolicy)
	s.dropPermanentlyRejectedPending()
	s.versions.clear()
	s.cancelDiagnosticsOnPolicyChange()
	if after.State.Mode == contract.ModeStopped {
		if wasStopped {
			return RestoreData{
				Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(),
				Notice: joinNotices(desktopNotice, engineNotice, s.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)),
			}, nil
		}
		report, err := s.sweep(ctx, contract.CloseStop, nextPolicy.PolicyVersion(), nil)
		if err != nil {
			return RestoreData{Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(), Closed: report.Closed}, err
		}
		s.stopProbeLoop()
		if s.diag != nil {
			s.diag.Close(ctx)
		}
		if s.prober != nil {
			s.prober.Close()
		}
		if s.fe != nil {
			_ = s.fe.Stop(ctx)
		}
		if s.engine != nil {
			_ = s.engine.Stop(ctx)
		}
		s.listenersOpen = false
		s.stopped = true
		s.stoppedByThisProcess = true
		return RestoreData{
			Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(), Closed: report.Closed,
			Notice: joinNotices(desktopNotice, engineNotice, s.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)),
		}, nil
	}
	if wasStopped {
		// A fresh process that started in stopped mode has not opened the
		// engine, so this restore may start it once.
		s.stopped = false
		if err := s.startNetworkLockedHeld(ctx); err != nil {
			s.stopped = true
			s.stoppedByThisProcess = true
			if reverted, rerr := s.store.Mutate(ctx, func(st *contract.State) error {
				st.Mode = contract.ModeStopped
				st.PolicyVersion = after.State.PolicyVersion + 1
				return nil
			}); rerr == nil {
				if p, perr := s.rebuildPolicy(reverted); perr == nil {
					s.commitSnapshotLocked(reverted, p)
				}
			}
			return RestoreData{}, err
		}
		return RestoreData{
			Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(),
			Notice: joinNotices(desktopNotice, engineNotice, s.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)),
		}, nil
	}
	report, err := s.sweep(ctx, contract.CloseShutdown, nextPolicy.PolicyVersion(), routeKeep(nextPolicy))
	if err != nil {
		return RestoreData{Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(), Closed: report.Closed}, err
	}
	return RestoreData{
		Mode: after.State.Mode, PolicyVersion: nextPolicy.PolicyVersion(), Closed: report.Closed,
		Notice: joinNotices(desktopNotice, engineNotice, s.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)),
	}, nil
}

// restoreDesktopNoProxyLocked repairs the live desktop ignore-hosts using the
// marker that owned it before the restore, then keeps that live marker in the
// restored state. A backup marker is history from the backup, not proof of the
// desktop this process is running on; adopting it would make a later refresh
// mistake the live RouteLatch value for a user edit.
func (s *Service) restoreDesktopNoProxyLocked(ctx context.Context, after *contract.Snapshot, owner contract.DesktopProxyState) string {
	if !owner.Applied && len(owner.Keys) == 0 {
		return ""
	}
	chosen := owner
	notice := ""
	if owner.Applied && !owner.Cleared {
		next, changed, refreshNotice := s.refreshDesktopNoProxyOwnerPubHeldLocked(ctx, owner, platform.NoProxyFor(after.State.Bypass))
		notice = refreshNotice
		if changed {
			chosen = next
		}
	}
	if reflect.DeepEqual(after.State.Desktop, chosen) {
		return notice
	}
	updated, err := s.store.Mutate(ctx, func(st *contract.State) error {
		st.Desktop = chosen
		return nil
	})
	if err != nil {
		// Keep the published snapshot at least consistent with the marker the
		// UpdateNoProxy save callback already wrote.
		after.State.Desktop = chosen
		s.logger.Logf(levelWarning, "restore.desktop_marker", "%v", err)
		return joinNotices(notice, "the restored desktop proxy marker could not be saved; run 'routelatch desktop proxy status'")
	}
	*after = updated
	return notice
}

func randomID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return prefix + hex.EncodeToString([]byte(time.Now().String()))
	}
	return prefix + hex.EncodeToString(b[:])
}
