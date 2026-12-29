package control

import (
	"context"
	"net/url"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/proposals"
	"routelatch/internal/routing"
)

// CloseData is the sweep evidence a mode/rule change reports.
type CloseData struct {
	Count   int `json:"count"`
	Pending int `json:"pending"`
}

// ModeData is the `mode` payload.
type ModeData struct {
	Mode          contract.Mode          `json:"mode"`
	PolicyVersion contract.PolicyVersion `json:"policy_version"`
	Closed        CloseData              `json:"closed"`
	Kept          int                    `json:"kept"`
	DurationMS    int64                  `json:"duration_ms"`
}

func modeResult(mode contract.Mode, version contract.PolicyVersion, report contract.CloseReport) ModeData {
	return ModeData{
		Mode: mode, PolicyVersion: version,
		Closed: CloseData{Count: report.Closed, Pending: report.PendingCancel},
		Kept:   report.Kept, DurationMS: report.Duration.Milliseconds(),
	}
}

func (s *Service) setMode(ctx context.Context, raw string) (ModeData, error) {
	mode := contract.Mode(raw)
	if !validMode(mode) {
		return ModeData{}, usage("mode must be targeted, all-proxy, all-direct or stopped")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap := s.Snapshot()
	cur := snap.State.Mode
	if s.stopped {
		if mode == contract.ModeStopped {
			return modeResult(mode, snap.State.PolicyVersion, contract.CloseReport{}), nil
		}
		if s.stoppedByThisProcess {
			return ModeData{}, &OpError{
				Kind: contract.StateLocked, Exit: contract.ExitConflict,
				Message: "service is stopped; leaving stopped mode needs a process restart",
			}
		}
		// A process that started in the persisted stopped state has not opened
		// the engine yet. This command is the restart, so it may start it once.
		after, _, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
			st.Mode = mode
			st.PolicyVersion++
			return nil
		})
		if err != nil {
			return ModeData{}, err
		}
		nextVersion := after.State.PolicyVersion
		s.stopped = false
		if err := s.startNetworkLocked(ctx); err != nil {
			// A partially started engine may already have been stopped; §2.7
			// forbids trying again in this process. Persist stopped so a restart
			// is the only recovery, and never claim the requested mode.
			s.stopped = true
			s.stoppedByThisProcess = true
			_, _, _ = s.mutateAndCommit(ctx, func(st *contract.State) error {
				st.Mode = contract.ModeStopped
				st.PolicyVersion = after.State.PolicyVersion + 1
				return nil
			})
			return ModeData{}, err
		}
		s.logger.Logf(levelInfo, "mode.change", "mode=%s policy=%d fresh-start", mode, nextVersion)
		if notice, rerr := s.reconcileProxyEnvLocked(ctx, false, "start"); rerr != nil {
			s.logger.Logf(levelWarning, "env.start_reconcile", "%s", notice)
		}
		return modeResult(mode, nextVersion, contract.CloseReport{}), nil
	}
	if mode == cur {
		return modeResult(mode, snap.State.PolicyVersion, contract.CloseReport{}), nil
	}

	if mode == contract.ModeStopped {
		// §10.1 ordering: close TUN before listeners/process. A failure aborts
		// the stop so the host is not left redirected into a dead listener.
		if err := s.stopTunForModeStopped(ctx); err != nil {
			return ModeData{}, err
		}
		// Apply the new snapshot, then close every conflicting live and pending
		// connection. Success is reported only after the sweep completes.
		after, _, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
			st.Mode = contract.ModeStopped
			st.PolicyVersion++
			return nil
		})
		if err != nil {
			return ModeData{}, err
		}
		nextVersion := after.State.PolicyVersion
		s.cancelDiagnosticsOnPolicyChange()
		report, err := s.sweep(ctx, contract.CloseModeSwitch, nextVersion, nil)
		if err != nil {
			return modeResult(mode, nextVersion, report), err
		}
		if s.diag != nil {
			s.diag.Close(ctx)
		}
		if s.prober != nil {
			s.prober.Close()
		}
		if s.fe != nil {
			if err := s.fe.Stop(ctx); err != nil {
				return modeResult(mode, nextVersion, report), err
			}
		}
		if s.engine != nil {
			if err := s.engine.Stop(ctx); err != nil {
				return modeResult(mode, nextVersion, report), err
			}
		}
		s.listenersOpen = false
		s.stopped = true
		s.stoppedByThisProcess = true
		// The listener is gone: new processes must not point at it (D49).
		if notice, err := s.revertProxyEnvLocked(ctx, false, "stopped"); err != nil {
			s.logger.Logf(levelWarning, "env.stopped_revert", "%s", notice)
		} else if notice != "" {
			s.logger.Logf(levelWarning, "env.stopped_revert_notice", "%s", notice)
		}
		s.logger.Logf(levelInfo, "mode.change", "mode=stopped policy=%d closed=%d pending=%d kept=%d", nextVersion, report.Closed, report.PendingCancel, report.Kept)
		return modeResult(mode, nextVersion, report), nil
	}

	after, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		st.Mode = mode
		st.PolicyVersion++
		return nil
	})
	if err != nil {
		return ModeData{}, err
	}
	nextVersion := after.State.PolicyVersion
	// The policy commit already changed eligibility; cancel queued and
	// in-flight diagnostic work before the sweep so an error sweep path cannot
	// skip the cancellation. Health probes keep their own budget
	// (docs/contracts.md §6.3).
	if s.prober != nil {
		_, _ = s.prober.CancelQueued(ctx)
	}
	s.cancelDiagnosticsOnPolicyChange()
	report, err := s.sweep(ctx, contract.CloseModeSwitch, nextVersion, routeKeep(nextPolicy))
	if err != nil {
		return modeResult(mode, nextVersion, report), err
	}
	s.logger.Logf(levelInfo, "mode.change", "mode=%s policy=%d closed=%d pending=%d kept=%d", mode, nextVersion, report.Closed, report.PendingCancel, report.Kept)
	return modeResult(mode, nextVersion, report), nil
}

// RuleView is the CLI shape of a rule. Note is sanitized before it leaves the
// service.
type RuleView struct {
	ID      contract.RuleID     `json:"id"`
	Kind    contract.RuleKind   `json:"kind"`
	Host    string              `json:"host,omitempty"`
	Addr    string              `json:"addr,omitempty"`
	Prefix  string              `json:"prefix,omitempty"`
	Note    string              `json:"note,omitempty"`
	Origin  contract.RuleOrigin `json:"origin"`
	AddedAt time.Time           `json:"added_at"`
}

func ruleView(r contract.Rule) RuleView {
	v := RuleView{ID: r.ID, Kind: r.Kind, Host: r.Host, Note: SanitizeTerminal(r.Note), Origin: r.Origin, AddedAt: r.AddedAt}
	if r.Addr.IsValid() {
		v.Addr = r.Addr.String()
	}
	if r.Prefix.IsValid() {
		v.Prefix = r.Prefix.String()
	}
	return v
}

// RulesListData is the `rules list` payload. Rules keep the stored newest-first
// order so CLI output matches state.json and the tray.
type RulesListData struct {
	Rules []RuleView `json:"rules"`
}

func (s *Service) listRules(ctx context.Context) (RulesListData, error) {
	if err := ctx.Err(); err != nil {
		return RulesListData{}, err
	}
	snap := s.Snapshot()
	out := make([]RuleView, 0, len(snap.State.Rules))
	for _, r := range snap.State.Rules {
		out = append(out, ruleView(r))
	}
	return RulesListData{Rules: out}, nil
}

// RuleAddData is the `rules add` payload.
type RuleAddData struct {
	Rule       RuleView `json:"rule"`
	Normalized string   `json:"normalized"`
	Notice     string   `json:"notice,omitempty"`
}

func parseRuleKind(raw string) (contract.RuleKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return "", true
	case "domain", "exact":
		return contract.RuleDomain, true
	case "domain_suffix", "suffix":
		return contract.RuleDomainSuffix, true
	case "ip":
		return contract.RuleIP, true
	case "cidr":
		return contract.RuleCIDR, true
	default:
		return "", false
	}
}

func normalizeRule(kind contract.RuleKind, input string) (contract.Rule, error) {
	if kind == "" {
		return routing.NormalizeRule(input)
	}
	return routing.NormalizeRuleAs(kind, input)
}

// normalizeSuffixPolicy applies the D88 default for explicit suffix rules:
// unless the caller asks for a narrow operand, a domain_suffix rule is stored
// on the host's registrable domain (eTLD+1). The derived operand goes through
// the same NormalizeRuleAs validation as the input.
func normalizeSuffixPolicy(parsed contract.Rule, narrow bool) (contract.Rule, error) {
	if parsed.Kind != contract.RuleDomainSuffix || narrow {
		return parsed, nil
	}
	derived := routing.RegistrableDomain(parsed.Host)
	if derived == parsed.Host {
		return parsed, nil
	}
	return routing.NormalizeRuleAs(contract.RuleDomainSuffix, derived)
}

func sameRule(a, b contract.Rule) bool {
	return a.Kind == b.Kind && a.Host == b.Host && a.Addr == b.Addr && a.Prefix == b.Prefix
}

func (s *Service) addRule(ctx context.Context, req Request) (RuleAddData, error) {
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return RuleAddData{}, usage("rules add needs a hostname, IP or CIDR")
	}
	kind, ok := parseRuleKind(req.RuleKind)
	if !ok {
		return RuleAddData{}, usage("rule kind must be domain, domain_suffix, ip or cidr")
	}
	parsed, err := normalizeRule(kind, input)
	if err != nil {
		return RuleAddData{}, err
	}
	parsed, err = normalizeSuffixPolicy(parsed, req.NarrowSuffix)
	if err != nil {
		return RuleAddData{}, err
	}
	parsed.ID = contract.RuleID(newRuleID())
	parsed.Origin = contract.RuleOriginUser
	parsed.AddedAt = s.now().UTC()
	parsed.Note = SanitizeTerminal(req.Note)
	if err := routing.ValidateRule(parsed); err != nil {
		return RuleAddData{}, err
	}

	notice := ruleAddNotice(input, parsed)
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	for _, existing := range before.State.Rules {
		if sameRule(existing, parsed) {
			return RuleAddData{Rule: ruleView(existing), Normalized: ruleOperand(existing), Notice: joinNotices("destination is already approved", notice)}, nil
		}
	}
	added := false
	after, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		for _, existing := range st.Rules {
			if sameRule(existing, parsed) {
				return nil
			}
		}
		// Stored order is newest first: a new rule becomes index 0. The CLI,
		// state.json and the tray all read this one order.
		st.Rules = append([]contract.Rule{parsed}, st.Rules...)
		st.PolicyVersion++
		added = true
		return nil
	})
	if err != nil {
		return RuleAddData{}, err
	}
	if !added {
		for _, existing := range after.State.Rules {
			if sameRule(existing, parsed) {
				return RuleAddData{Rule: ruleView(existing), Normalized: ruleOperand(existing), Notice: joinNotices("destination is already approved", notice)}, nil
			}
		}
	}
	// The commit already advanced PolicyVersion; cancel diagnostic work before
	// the sweep so a sweep error cannot leave stale automatic jobs running.
	s.cancelDiagnosticsOnPolicyChange()
	_, err = s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy))
	if err != nil {
		return RuleAddData{Rule: ruleView(parsed), Normalized: ruleOperand(parsed), Notice: notice}, err
	}
	s.logger.Logf(levelInfo, "rules.add", "rule=%s kind=%s", parsed.ID, parsed.Kind)
	return RuleAddData{Rule: ruleView(parsed), Normalized: ruleOperand(parsed), Notice: notice}, nil
}

// ruleAddNotice combines the notices that keep the stored rule's meaning
// visible: a discarded URL port, and an exact rule on a private suffix where a
// suffix rule covers the whole namespace (D46).
func ruleAddNotice(input string, rule contract.Rule) string {
	var exactSuffix string
	if rule.Kind == contract.RuleDomain && routing.IsPrivateSuffix(rule.Host) {
		// Attach the shared-registry risk to the suffix action: some private
		// suffixes are provider-owned (githubusercontent.com), while others are
		// shared registries (github.io, cloudfront.net) whose subdomains belong
		// to independent tenants.
		exactSuffix = "this rule matches only " + rule.Host +
			"; use --kind domain_suffix to cover its subdomains; many private suffixes are shared registries, so a suffix rule may also cover independent tenants"
	}
	return joinNotices(ruleInputNotice(input), exactSuffix)
}

func joinNotices(notices ...string) string {
	kept := make([]string, 0, len(notices))
	for _, notice := range notices {
		if notice != "" {
			kept = append(kept, notice)
		}
	}
	return strings.Join(kept, "; ")
}

// ruleInputNotice tells the user when a URL's port was discarded. A rule is
// port-agnostic, and silently widening its scope would be misleading (§1.1,
// §1.3).
func ruleInputNotice(input string) string {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || u.Port() == "" {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return "the URL port was removed: the destination entry covers every port"
	default:
		return ""
	}
}

// RuleSetKindData is the `rules set-kind` payload (D51). The rule keeps its
// ID, note, origin and added time; only the kind and its resolved operand move.
type RuleSetKindData struct {
	Rule       RuleView `json:"rule"`
	Normalized string   `json:"normalized"`
	Closed     int      `json:"closed"`
}

// parseDomainRuleKind accepts the exact and suffix aliases the CLI and tray
// use. A conversion target is deliberately narrower than rules.add: an ip or
// cidr rule cannot become a domain rule.
func parseDomainRuleKind(raw string) (contract.RuleKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "domain", "exact":
		return contract.RuleDomain, true
	case "domain_suffix", "suffix":
		return contract.RuleDomainSuffix, true
	default:
		return "", false
	}
}

// setRuleKind converts one domain or domain_suffix rule in place. It runs as a
// rule change: one atomic mutation, one policy bump, and the same D13 sweep as
// adding or removing a rule. An unchanged kind is an idempotent no-op.
func (s *Service) setRuleKind(ctx context.Context, rawID, rawKind string, narrow bool) (RuleSetKindData, error) {
	id := contract.RuleID(strings.TrimSpace(rawID))
	if id == "" {
		return RuleSetKindData{}, usage("rules set-kind needs a rule id")
	}
	target, ok := parseDomainRuleKind(rawKind)
	if !ok {
		return RuleSetKindData{}, usage("rule kind must be exact (domain) or suffix (domain_suffix)")
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	var current contract.Rule
	found := false
	for _, r := range before.State.Rules {
		if r.ID == id {
			current, found = r, true
			break
		}
	}
	if !found {
		return RuleSetKindData{}, NotFound("rule " + string(id))
	}
	if current.Kind != contract.RuleDomain && current.Kind != contract.RuleDomainSuffix {
		return RuleSetKindData{}, usage("rules set-kind applies only to domain or domain_suffix rules")
	}
	if current.Kind == target {
		return RuleSetKindData{Rule: ruleView(current), Normalized: ruleOperand(current)}, nil
	}

	updated, err := routing.NormalizeRuleAs(target, ruleOperand(current))
	if err != nil {
		return RuleSetKindData{}, err
	}
	updated, err = normalizeSuffixPolicy(updated, narrow)
	if err != nil {
		return RuleSetKindData{}, err
	}
	updated.ID = current.ID
	updated.Note = current.Note
	updated.Origin = current.Origin
	updated.AddedAt = current.AddedAt
	if err := routing.ValidateRule(updated); err != nil {
		return RuleSetKindData{}, err
	}
	for _, existing := range before.State.Rules {
		if existing.ID != id && sameRule(existing, updated) {
			return RuleSetKindData{}, duplicateRule()
		}
	}

	applied := false
	_, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		for i := range st.Rules {
			if st.Rules[i].ID != id {
				continue
			}
			for j := range st.Rules {
				if j != i && sameRule(st.Rules[j], updated) {
					return duplicateRule()
				}
			}
			// Replacing in place keeps the stored newest-first order.
			st.Rules[i] = updated
			st.PolicyVersion++
			applied = true
			return nil
		}
		return NotFound("rule " + string(id))
	})
	if err != nil {
		return RuleSetKindData{}, err
	}
	if !applied {
		return RuleSetKindData{}, NotFound("rule " + string(id))
	}
	s.cancelDiagnosticsOnPolicyChange()
	report, err := s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy))
	if err != nil {
		return RuleSetKindData{Rule: ruleView(updated), Normalized: ruleOperand(updated), Closed: report.Closed}, err
	}
	s.logger.Logf(levelInfo, "rules.set-kind", "rule=%s kind=%s closed=%d", updated.ID, updated.Kind, report.Closed)
	return RuleSetKindData{Rule: ruleView(updated), Normalized: ruleOperand(updated), Closed: report.Closed}, nil
}

// duplicateRule is the refusal shape rules.set-kind shares with the other rule
// commands: a usage failure, never a second error vocabulary.
func duplicateRule() error {
	return usage("an approved rule with this kind and operand already exists")
}

// RuleRemoveData is the `rules remove` payload.
type RuleRemoveData struct {
	Removed contract.RuleID `json:"removed"`
	Closed  int             `json:"closed"`
}

func (s *Service) removeRule(ctx context.Context, rawID string) (RuleRemoveData, error) {
	id := contract.RuleID(strings.TrimSpace(rawID))
	if id == "" {
		return RuleRemoveData{}, usage("rules remove needs a rule id")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	found := false
	for _, r := range before.State.Rules {
		if r.ID == id {
			found = true
			break
		}
	}
	if !found {
		return RuleRemoveData{}, NotFound("rule " + string(id))
	}
	_, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		// Filtering in place keeps the relative order of the remaining rules,
		// so a removal never reshuffles the newest-first list.
		out := st.Rules[:0]
		for _, r := range st.Rules {
			if r.ID == id {
				continue
			}
			out = append(out, r)
		}
		st.Rules = out
		st.PolicyVersion++
		proposals.PruneUnrouteRejections(st)
		return nil
	})
	if err != nil {
		return RuleRemoveData{}, err
	}
	s.cancelDiagnosticsOnPolicyChange()
	report, err := s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy))
	if err != nil {
		return RuleRemoveData{Removed: id, Closed: report.Closed}, err
	}
	s.logger.Logf(levelInfo, "rules.remove", "rule=%s closed=%d", id, report.Closed)
	return RuleRemoveData{Removed: id, Closed: report.Closed}, nil
}
