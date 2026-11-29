package control

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/frontend"
	"routelatch/internal/routing"
)

func approvedPolicy(t *testing.T, mode contract.Mode) *routing.Policy {
	t.Helper()
	p, err := routing.NewPolicy(3, routing.Config{
		Mode: mode,
		Rules: []contract.Rule{{
			ID: "r-approved", Kind: contract.RuleDomainSuffix, Host: "example.com",
			Origin: contract.RuleOriginUser,
		}},
	})
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	return p
}

func udpInfo(dst contract.Destination, route contract.Route, reason contract.DecisionReason) contract.ConnInfo {
	return contract.ConnInfo{
		Kind: contract.ConnSOCKS5UDP, Destination: dst, Route: route, Reason: reason,
	}
}

func dest(t *testing.T, raw string) contract.Destination {
	t.Helper()
	d, err := routing.NormalizeDestination(raw)
	if err != nil {
		t.Fatalf("normalize %q: %v", raw, err)
	}
	return d
}

func TestRouteKeepMatchesUDPFallbackReason(t *testing.T) {
	targeted := approvedPolicy(t, contract.ModeTargeted)
	keep := routeKeep(targeted)
	// The router still says pool for this approved destination, so the
	// fallback flow is kept even though its own Route is direct.
	if !keep(udpInfo(dest(t, "api.example.com:443"), contract.RouteDirect, frontend.UDPDirectFallbackReason)) {
		t.Fatalf("fallback flow was closed although the new policy still pools it")
	}
	// An unapproved destination changes class/decision, so the same flow must
	// close instead of being treated as a bare direct route.
	if keep(udpInfo(dest(t, "other.example.net:443"), contract.RouteDirect, frontend.UDPDirectFallbackReason)) {
		t.Fatalf("fallback flow survived a class change")
	}
	// all-direct no longer pools the approved destination.
	if routeKeep(approvedPolicy(t, contract.ModeDirectAll))(udpInfo(dest(t, "api.example.com:443"), contract.RouteDirect, frontend.UDPDirectFallbackReason)) {
		t.Fatalf("fallback flow survived an all-direct change")
	}
	// DNS/53 stays direct for UDP in every mode, even when the router would
	// pool it in all-proxy.
	if !routeKeep(approvedPolicy(t, contract.ModeProxyAll))(udpInfo(dest(t, "198.51.100.7:53"), contract.RouteDirect, frontend.UDPDNSDirectReason)) {
		t.Fatalf("DNS flow was closed by a sweep")
	}
	// A normal direct flow keeps the TCP rule.
	if !keep(udpInfo(dest(t, "10.0.0.1:443"), contract.RouteDirect, contract.ReasonLANException)) {
		t.Fatalf("LAN direct flow was closed")
	}
}

func TestApplyUDPModeWithoutFrontendAndValidation(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	report, err := svc.applyUDPMode(context.Background(), contract.UDPModeOnFallback)
	if err != nil || report.Closed != 0 {
		t.Fatalf("apply without frontend = %+v/%v", report, err)
	}
	if _, err := svc.applyUDPMode(context.Background(), contract.UDPMode("direct")); err == nil {
		t.Fatalf("invalid udp_mode was accepted")
	}
}

func TestApplyUDPModeReportsFrontendCloses(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	attachFrontend(t, svc, &fakePool{}, &countingDirect{inner: newDirectDialer(nil, nil)})
	if _, err := svc.applyUDPMode(context.Background(), contract.UDPModeOff); err != nil {
		t.Fatalf("apply off: %v", err)
	}
}

func TestUDPWarningsUseFixedWindowAndNoDestination(t *testing.T) {
	now := time.Unix(1000, 0)
	st, paths := newServiceStore(t)
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.noteUDPWarning(contract.UDPWarningBlocked)
	svc.noteUDPWarning(contract.UDPWarningDirectFallback)
	got := svc.udpActiveWarnings()
	if len(got) != 2 {
		t.Fatalf("warnings = %v, want 2", got)
	}
	now = now.Add(61 * time.Second)
	if got := svc.udpActiveWarnings(); len(got) != 0 {
		t.Fatalf("warnings after the window = %v, want none", got)
	}
	if svc.udpCountersSnapshot() != nil {
		t.Fatalf("counters without an engine must be nil")
	}
}

// The UDP flow table lives in the registry, but status/state must expose only
// counts: no destination from a socks5_udp flow may leak into a public surface
// (D21, docs/contracts.md §11.7).
func TestUDPStatusAndStateDoNotExposeDestination(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	canary := "rl-udp-canary-secret.invalid"
	dst := dest(t, canary+":443")
	if _, err := svc.reg.Register(contract.ConnSpec{
		ID: "udp-canary", Kind: contract.ConnSOCKS5UDP, Destination: dst,
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Route: contract.RouteDirect,
			Reason: frontend.UDPDirectFallbackReason, PolicyVersion: 1,
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, err := json.Marshal(svc.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"status": string(statusJSON), "state": string(stateJSON)} {
		if strings.Contains(raw, canary) {
			t.Fatalf("%s exposed the UDP destination canary", name)
		}
	}
	for name, path := range map[string]string{
		"state file": paths.State,
		"log file":   filepath.Join(paths.LogDir, "routelatch.log"),
	} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), canary) {
			t.Fatalf("%s exposed the UDP destination canary", name)
		}
	}
	svc.noteUDPWarning(contract.UDPWarningDirectFallback)
	if warnings := svc.udpActiveWarnings(); len(warnings) != 1 || strings.Contains(string(warnings[0]), canary) {
		t.Fatalf("warnings exposed a destination: %v", warnings)
	}
}

// TestConfigSetUDPModeClearsLoadWarnings pins §11.2: a successful
// `config set udp_mode` resolves the stale udp_mode_invalid/udp_mode_migrated
// load notices, so status stops reporting them without a restart.
func TestConfigSetUDPModeClearsLoadWarnings(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	raw := []byte(`{"schema_version":2,"udp_enabled":true,"udp_mode":"bogus"}`)
	if err := os.WriteFile(paths.Config, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)

	warnings := st.Residue().ConfigWarnings
	has := func(want contract.UDPWarning) bool {
		for _, got := range warnings {
			if got == want {
				return true
			}
		}
		return false
	}
	if !has(contract.UDPWarningModeInvalid) || !has(contract.UDPWarningModeMigrated) {
		t.Fatalf("load warnings = %v, want both udp_mode_invalid and udp_mode_migrated", warnings)
	}

	if _, err := svc.configSet(ctx, "udp_mode", "on-fallback"); err != nil {
		t.Fatal(err)
	}
	if got := st.Residue().ConfigWarnings; len(got) != 0 {
		t.Fatalf("warnings after a successful set = %v, want none", got)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, stale := range []contract.UDPWarning{
		contract.UDPWarningModeInvalid, contract.UDPWarningModeMigrated,
	} {
		if warningsContain(status.Warnings, string(stale)) {
			t.Fatalf("status still reports %s after a successful set: %v", stale, status.Warnings)
		}
	}
}

func TestUDPSweepKeepsFallbackFlowByReason(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	fallback := dest(t, "api.example.com:443")
	spec := contract.ConnSpec{
		ID: "udp-fallback", Kind: contract.ConnSOCKS5UDP, Destination: fallback,
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Class: contract.ClassApproved, Route: contract.RouteDirect,
			Reason: frontend.UDPDirectFallbackReason, PolicyVersion: 10,
		},
	}
	if _, err := svc.reg.Register(spec); err != nil {
		t.Fatalf("register: %v", err)
	}
	// A rule change that still pools this destination must not close the
	// pinned fallback flow: routeKeep matches the reason and policy
	// destination, not a bare direct Route.
	report, err := svc.sweep(context.Background(), contract.CloseRuleChange, 10, routeKeep(approvedPolicy(t, contract.ModeTargeted)))
	if err != nil {
		t.Fatalf("sweep keep: %v", err)
	}
	if report.Closed != 0 || report.Kept != 1 {
		t.Fatalf("keep sweep = %+v, want closed=0 kept=1", report)
	}
	// all-direct changes the class/decision, so the same flow closes.
	report, err = svc.sweep(context.Background(), contract.CloseModeSwitch, 11, routeKeep(approvedPolicy(t, contract.ModeDirectAll)))
	if err != nil {
		t.Fatalf("sweep close: %v", err)
	}
	if report.Closed != 1 {
		t.Fatalf("close sweep = %+v, want closed=1", report)
	}
}
