package control

import (
	"context"
	"strings"

	"routelatch/internal/contract"
	"routelatch/internal/platform"
	"routelatch/internal/routing"
)

// The bypass list is the user's direct-route exception list (D64). It uses the
// same normalized operands as an approved rule, but lives in State.Bypass and
// always wins over an approved rule. A bypass change is a routing change: it
// advances PolicyVersion and sweeps connections whose route no longer matches.

// BypassListData is the `bypass list` payload. Entries keep the stored
// newest-first order.
type BypassListData struct {
	Bypass []RuleView `json:"bypass"`
}

func (s *Service) listBypass(ctx context.Context) (BypassListData, error) {
	if err := ctx.Err(); err != nil {
		return BypassListData{}, err
	}
	snap := s.Snapshot()
	out := make([]RuleView, 0, len(snap.State.Bypass))
	for _, entry := range snap.State.Bypass {
		out = append(out, ruleView(entry))
	}
	return BypassListData{Bypass: out}, nil
}

// BypassAddData is the `bypass add` payload.
type BypassAddData struct {
	Bypass     RuleView `json:"bypass"`
	Normalized string   `json:"normalized"`
	Notice     string   `json:"notice,omitempty"`
}

func newBypassID() string {
	id := newRuleID()
	if strings.HasPrefix(id, "r-") {
		return "b-" + strings.TrimPrefix(id, "r-")
	}
	return "b-" + id
}

func (s *Service) addBypass(ctx context.Context, req Request) (BypassAddData, error) {
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return BypassAddData{}, usage("bypass add needs a hostname, IP or CIDR")
	}
	kind, ok := parseRuleKind(req.RuleKind)
	if !ok {
		return BypassAddData{}, usage("bypass kind must be domain, domain_suffix, ip or cidr")
	}
	parsed, err := normalizeRule(kind, input)
	if err != nil {
		return BypassAddData{}, err
	}
	parsed, err = normalizeSuffixPolicy(parsed, req.NarrowSuffix)
	if err != nil {
		return BypassAddData{}, err
	}
	parsed.ID = contract.RuleID(newBypassID())
	parsed.Origin = contract.RuleOriginUser
	parsed.AddedAt = s.now().UTC()
	parsed.Note = SanitizeTerminal(req.Note)
	if err := routing.ValidateRule(parsed); err != nil {
		return BypassAddData{}, err
	}

	notice := bypassAddNotice(input, parsed)
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	for _, existing := range before.State.Bypass {
		if sameRule(existing, parsed) {
			return BypassAddData{
				Bypass: ruleView(existing), Normalized: ruleOperand(existing),
				Notice: joinNotices("destination is already in the bypass list", notice),
			}, nil
		}
	}
	added := false
	after, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		for _, existing := range st.Bypass {
			if sameRule(existing, parsed) {
				return nil
			}
		}
		st.Bypass = append([]contract.Rule{parsed}, st.Bypass...)
		st.PolicyVersion++
		added = true
		return nil
	})
	if err != nil {
		return BypassAddData{}, err
	}
	if !added {
		for _, existing := range after.State.Bypass {
			if sameRule(existing, parsed) {
				return BypassAddData{
					Bypass: ruleView(existing), Normalized: ruleOperand(existing),
					Notice: joinNotices("destination is already in the bypass list", notice),
				}, nil
			}
		}
	}
	s.cancelDiagnosticsOnPolicyChange()
	if _, err := s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy)); err != nil {
		return BypassAddData{Bypass: ruleView(parsed), Normalized: ruleOperand(parsed), Notice: notice}, err
	}
	notice = joinNotices(notice, s.refreshBypassSurfacesLocked(ctx))
	s.logger.Logf(levelInfo, "bypass.add", "bypass=%s kind=%s", parsed.ID, parsed.Kind)
	return BypassAddData{Bypass: ruleView(parsed), Normalized: ruleOperand(parsed), Notice: notice}, nil
}

// bypassAddNotice keeps the scope and the NO_PROXY limitation visible.
func bypassAddNotice(input string, rule contract.Rule) string {
	var domainSuffix string
	if rule.Kind == contract.RuleDomainSuffix {
		domainSuffix = "this entry also sends every subdomain of " + rule.Host + " direct"
	}
	var exact string
	if rule.Kind == contract.RuleDomain {
		exact = "an exact domain is enforced by RouteLatch; it is not copied to NO_PROXY because clients would treat it as a subdomain suffix"
		if routing.IsPrivateSuffix(rule.Host) {
			exact += "; use --kind domain_suffix to cover its subdomains"
		}
	}
	var privateSuffix string
	if rule.Kind == contract.RuleDomainSuffix && routing.IsPrivateSuffix(rule.Host) {
		privateSuffix = "this private PSL suffix may cover independent tenants; NO_PROXY also treats it as a whole suffix"
	}
	var ipv6Prefix string
	if rule.Kind == contract.RuleCIDR && rule.Prefix.IsValid() && rule.Prefix.Addr().Is6() {
		ipv6Prefix = "an IPv6 CIDR prefix is enforced by RouteLatch but is not copied to NO_PROXY because httpx 0.27-0.29 fails to construct a client on one; the router still sends it direct"
	}
	return joinNotices(ruleInputNotice(input), domainSuffix, exact, privateSuffix, ipv6Prefix)
}

// BypassRemoveData is the `bypass remove` payload.
type BypassRemoveData struct {
	Removed contract.RuleID `json:"removed"`
	Closed  int             `json:"closed"`
	Notice  string          `json:"notice,omitempty"`
}

func (s *Service) removeBypass(ctx context.Context, rawID string) (BypassRemoveData, error) {
	id := contract.RuleID(strings.TrimSpace(rawID))
	if id == "" {
		return BypassRemoveData{}, usage("bypass remove needs a bypass id")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	found := false
	for _, entry := range before.State.Bypass {
		if entry.ID == id {
			found = true
			break
		}
	}
	if !found {
		return BypassRemoveData{}, NotFound("bypass entry " + string(id))
	}
	_, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		out := st.Bypass[:0]
		for _, entry := range st.Bypass {
			if entry.ID == id {
				continue
			}
			out = append(out, entry)
		}
		st.Bypass = out
		st.PolicyVersion++
		return nil
	})
	if err != nil {
		return BypassRemoveData{}, err
	}
	s.cancelDiagnosticsOnPolicyChange()
	report, err := s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy))
	if err != nil {
		return BypassRemoveData{Removed: id, Closed: report.Closed}, err
	}
	notice := s.refreshBypassSurfacesLocked(ctx)
	s.logger.Logf(levelInfo, "bypass.remove", "bypass=%s closed=%d", id, report.Closed)
	return BypassRemoveData{Removed: id, Closed: report.Closed, Notice: notice}, nil
}

// refreshBypassSurfacesLocked updates the optional NO_PROXY consumers after a
// bypass change. The router already enforces the list; these updates only save
// a proxy hop and are therefore best-effort notices, never reasons to undo a
// committed routing change. The caller holds opMu.
func (s *Service) refreshBypassSurfacesLocked(ctx context.Context) string {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	return s.refreshBypassSurfacesPubHeldLocked(ctx)
}

// refreshBypassSurfacesPubHeldLocked is the same refresh for callers that
// already hold pubMu (restore). It must not take pubMu again.
func (s *Service) refreshBypassSurfacesPubHeldLocked(ctx context.Context) string {
	snap := s.Snapshot()
	var notices []string
	if snap.State.Desktop.Applied && !snap.State.Desktop.Cleared {
		next, changed, notice := s.refreshDesktopNoProxyOwnerPubHeldLocked(ctx, snap.State.Desktop, platform.NoProxyFor(snap.State.Bypass))
		if notice != "" {
			notices = append(notices, notice)
		}
		if changed {
			after, saveErr := s.store.Mutate(ctx, func(st *contract.State) error {
				st.Desktop = next
				return nil
			})
			if saveErr != nil {
				s.logger.Logf(levelWarning, "bypass.desktop_noproxy", "%v", saveErr)
				notices = append(notices, "the bypass list was saved but the desktop ignore-hosts marker could not be updated; run 'routelatch desktop proxy set' to refresh it")
			} else {
				s.snap.Store(&after)
			}
		}
	}
	if notice := s.refreshBypassEnvPubHeldLocked(ctx, snap); notice != "" {
		notices = append(notices, notice)
	}
	return strings.Join(notices, "; ")
}

// refreshDesktopNoProxyOwnerPubHeldLocked updates the live ignore-hosts using
// the marker that actually owns it. The caller must persist the returned marker
// when changed. A different live value is a user edit and is left untouched.
func (s *Service) refreshDesktopNoProxyOwnerPubHeldLocked(ctx context.Context, owner contract.DesktopProxyState, noProxy string) (contract.DesktopProxyState, bool, string) {
	adapter := s.desktopAdapterFor(nil)
	next, changed, userModified, err := adapter.UpdateNoProxy(ctx, owner, noProxy, func(ctx context.Context, marker contract.DesktopProxyState) error {
		_, saveErr := s.store.Mutate(ctx, func(st *contract.State) error {
			st.Desktop = marker
			return nil
		})
		return saveErr
	})
	switch {
	case err != nil:
		s.logger.Logf(levelWarning, "bypass.desktop_noproxy", "%v", err)
		return owner, false, "the desktop ignore-hosts could not be updated; run 'routelatch desktop proxy set' to refresh it"
	case userModified:
		return owner, false, "the desktop ignore-hosts was changed outside RouteLatch and was left untouched; the bypass still applies in the router"
	}
	return next, changed, ""
}

// refreshBypassEnvPubHeldLocked reconciles the managed environment only when it
// is wanted and a listener is open. Restore uses its own two-way helper because
// it may need to revert files that the pre-restore state had applied.
func (s *Service) refreshBypassEnvPubHeldLocked(ctx context.Context, snap contract.Snapshot) string {
	if s.proxyEnv == nil || !s.listenersOpen || !proxyEnvDesired(snap) {
		return ""
	}
	if notice, err := s.applyProxyEnvDesiredLocked(ctx, true, true, false, "bypass"); err != nil {
		s.logger.Logf(levelWarning, "bypass.env_noproxy", "%s", notice)
		return "the proxy environment could not be updated; run 'routelatch env on' to refresh it"
	} else {
		return notice
	}
}

// refreshProxyEnvAfterRestorePubHeldLocked reconciles the managed environment
// from the restored wish in both directions. A restore to off, stopped or
// auto-without-desktop reverts files that the pre-restore snapshot proves were
// applied, so a removed bypass entry cannot stay in an old NO_PROXY.
func (s *Service) refreshProxyEnvAfterRestorePubHeldLocked(ctx context.Context, before contract.Snapshot) string {
	if s.proxyEnv == nil {
		return ""
	}
	snap := s.Snapshot()
	desired := s.listenersOpen && proxyEnvDesired(snap)
	forceRevert := !desired && s.proxyEnvWasApplied(before)
	notice, err := s.applyProxyEnvDesiredLocked(ctx, desired, true, forceRevert, "restore")
	if err != nil {
		s.logger.Logf(levelWarning, "restore.env_noproxy", "%s", notice)
		return "the proxy environment could not be reconciled after restore; run 'routelatch env on' or 'routelatch env off'"
	}
	if !desired && !forceRevert && s.proxyEnvManagedFilesPresent(snap) {
		return "managed proxy environment files are present but this instance has no recorded apply; restore left them untouched; run 'routelatch env off' to remove them or 'routelatch env on' to re-apply"
	}
	return notice
}

// proxyEnvManagedFilesPresent is a warning aid only: it lets restore tell the
// user that files remain when ownership cannot be proven. It is never used to
// decide a revert.
func (s *Service) proxyEnvManagedFilesPresent(snap contract.Snapshot) bool {
	if s.proxyEnv == nil {
		return false
	}
	values, err := s.proxyEnvValues(snap)
	if err != nil {
		return false
	}
	inspection, err := s.proxyEnv.Inspect(values)
	return err == nil && inspection.Applied
}

// proxyEnvWasApplied reports whether this instance's pre-restore state recorded
// a successful apply. Generic managed-file inspection is deliberately not used:
// another instance with the same user/HOME may own those files, and the normal
// revert guard must not strip them. If the timestamp was lost, restore leaves
// the files alone and returns a notice instead of guessing ownership.
func (s *Service) proxyEnvWasApplied(snap contract.Snapshot) bool {
	return s.proxyEnv != nil && !snap.State.ProxyEnv.AppliedAt.IsZero()
}
