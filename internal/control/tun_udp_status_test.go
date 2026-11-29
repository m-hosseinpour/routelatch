package control

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func tunOnWithUDPMode(mode contract.UDPMode, view contract.TunUDPView) *fakeTun {
	view.Mode = mode
	return &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Desired: true, Helper: contract.TunHelperInstalled, IPv6: true,
		UDPView: &view,
	}}
}

// TestTunStatusDataContractShape pins the `tun.status` payload: {tun, warnings,
// udp_counters}, the additive route fields, and owner-scoped counters that are
// real zeros when the TUN service answers.
func TestTunStatusDataContractShape(t *testing.T) {
	rt := tunOnWithUDPMode(contract.UDPModeOnBlock, contract.TunUDPView{
		Route: contract.TunUDPRouteProxied,
		State: contract.TunUDPStateApplied,
		Last: contract.TunUDPLast{
			Route: contract.TunUDPRouteProxied,
			Since: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), Switches: 2,
		},
		FlushedFlows: 4, DroppedCaps: 2,
	})
	svc, _, _, ctx := newTunService(t, rt)
	data, err := svc.tunStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 3 || decoded["tun"] == nil || decoded["warnings"] == nil || decoded["udp_counters"] == nil {
		t.Fatalf("tun.status JSON shape = %s", raw)
	}
	tun, _ := decoded["tun"].(map[string]any)
	for _, field := range []string{
		"udp", "udp_mode", "udp_desired", "udp_state", "udp_applied_route", "udp_last",
	} {
		if _, ok := tun[field]; !ok {
			t.Fatalf("tun.status missing %q: %s", field, raw)
		}
	}
	if tun["udp"] != "proxied" || tun["udp_desired"] != "proxied" || tun["udp_state"] != "applied" ||
		tun["udp_applied_route"] != "proxied" || tun["udp_mode"] != "on-block" {
		t.Fatalf("tun.status UDP fields = %+v", tun)
	}
	counters, _ := decoded["udp_counters"].(map[string]any)
	for _, id := range contract.TunServiceUDPCounters() {
		value, present := counters[string(id)]
		if !present || value == nil {
			t.Fatalf("%s = %v, want a real value from a reachable TUN service", id, value)
		}
	}
	if counters["flushed_flows"] != float64(4) || counters["blocked_engine_down"] != float64(0) ||
		counters["dropped_caps"] != float64(2) {
		t.Fatalf("TUN counters = %v", counters)
	}

	// No runtime: the TUN-owned owner is unavailable, so its counters are null.
	nullSvc, _, _, nullCtx := newTunService(t, nil)
	nullData, err := nullSvc.tunStatusOp(nullCtx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range contract.TunServiceUDPCounters() {
		if nullData.UDPCounters[id] != nil {
			t.Fatalf("%s = %v without a TUN service, want null", id, *nullData.UDPCounters[id])
		}
	}
}

// TestStatusUDPDirectUnexpectedAndMismatch covers a stale/rolled-back direct
// route with a non-off mode: status is truthful and emits both warnings.
func TestStatusUDPDirectUnexpectedAndMismatch(t *testing.T) {
	rt := tunOnWithUDPMode(contract.UDPModeOnBlock, contract.TunUDPView{
		Route: contract.TunUDPRouteDirect,
		State: contract.TunUDPStateApplied,
		Last:  contract.TunUDPLast{Route: contract.TunUDPRouteDirect, Switches: 1},
	})
	svc, _, _, ctx := newTunService(t, rt)
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun.UDP != contract.TunUDPDirect || status.Tun.UDPAppliedRoute != contract.TunUDPRouteDirect {
		t.Fatalf("tun UDP = %v/%v, want the known direct route", status.Tun.UDP, status.Tun.UDPAppliedRoute)
	}
	if status.Tun.UDPState != contract.TunUDPStateMismatch {
		t.Fatalf("udp_state = %v, want mismatch", status.Tun.UDPState)
	}
	for _, warning := range []contract.UDPWarning{
		contract.UDPWarningDirectUnexpected, contract.UDPWarningTunModeMismatch,
	} {
		if !warningsContain(status.Warnings, string(warning)) {
			t.Fatalf("warnings = %v, want %s", status.Warnings, warning)
		}
	}
}

// TestStatusUDPEngineDownWindows pins the lease-backed direct/blocked windows
// and their 60s visibility: the first status after an engine restart still
// reports the direct window, then it expires.
func TestStatusUDPEngineDownWindows(t *testing.T) {
	now := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	closed := contract.TunEngineDown{
		Since: now.Add(-30 * time.Second), Until: now.Add(-10 * time.Second),
		Route: contract.TunUDPRouteDirect, Count: 1,
	}
	rt := tunOnWithUDPMode(contract.UDPModeOnFallback, contract.TunUDPView{
		Route: contract.TunUDPRouteProxied, State: contract.TunUDPStateApplied,
		Last:       contract.TunUDPLast{Route: contract.TunUDPRouteProxied, Switches: 2},
		EngineDown: &closed,
	})
	svc, st, _, ctx := newTunService(t, rt)
	svc.now = func() time.Time { return now }
	snap, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		cfg.UDPMode = contract.UDPModeOnFallback
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&snap)

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun.UDP != contract.TunUDPProxied || status.Tun.UDPState != contract.TunUDPStateApplied {
		t.Fatalf("closed engine-down window status = %v/%v", status.Tun.UDP, status.Tun.UDPState)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningDirectEngineDown)) {
		t.Fatalf("warnings = %v, want udp_direct_engine_down after the window", status.Warnings)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningDirectUnexpected)) {
		t.Fatalf("engine-down window was reported as an unexpected direct route: %v", status.Warnings)
	}

	svc.now = func() time.Time { return now.Add(61 * time.Second) }
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningDirectEngineDown)) {
		t.Fatalf("warnings = %v, want the window to expire after 60s", status.Warnings)
	}
}

// TestStatusUDPOnBlockEngineDownSurvivesRecovery pins the lease-backed blocked
// window: after the engine restarts and the probe recovers to proxied, the
// drop is still visible as tun_udp_blocked for the documented 60s, then it
// expires. The current route is proxied, so status never claims blocked.
func TestStatusUDPOnBlockEngineDownSurvivesRecovery(t *testing.T) {
	now := time.Date(2026, 11, 29, 11, 30, 0, 0, time.UTC)
	closed := contract.TunEngineDown{
		Since: now.Add(-20 * time.Second), Until: now.Add(-5 * time.Second),
		Route: contract.TunUDPRouteBlocked, Count: 1,
	}
	rt := tunOnWithUDPMode(contract.UDPModeOnBlock, contract.TunUDPView{
		Route: contract.TunUDPRouteProxied, State: contract.TunUDPStateApplied,
		Last:       contract.TunUDPLast{Route: contract.TunUDPRouteProxied, Switches: 2},
		EngineDown: &closed, BlockedEngineDown: 3,
	})
	svc, _, _, ctx := newTunService(t, rt)
	svc.now = func() time.Time { return now }
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun.UDP != contract.TunUDPProxied {
		t.Fatalf("tun UDP after recovery = %v, want proxied", status.Tun.UDP)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningTunBlocked)) {
		t.Fatalf("warnings = %v, want tun_udp_blocked from the closed lease window", status.Warnings)
	}

	svc.now = func() time.Time { return now.Add(61 * time.Second) }
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningTunBlocked)) {
		t.Fatalf("warnings = %v, want the blocked window to expire after 60s", status.Warnings)
	}
}

// TestStatusUDPOnBlockEngineDownIsBlockedNotDirect pins the chosen reading of
// the two contract clauses: on-block never switches to direct; the rule is
// rl-block, the path is reported blocked and the drop warning is truthful.
func TestStatusUDPOnBlockEngineDownIsBlockedNotDirect(t *testing.T) {
	active := contract.TunEngineDown{
		Since: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		Route: contract.TunUDPRouteBlocked, Count: 1,
	}
	rt := tunOnWithUDPMode(contract.UDPModeOnBlock, contract.TunUDPView{
		Route: contract.TunUDPRouteBlocked, State: contract.TunUDPStateApplied,
		Last:       contract.TunUDPLast{Route: contract.TunUDPRouteBlocked, Switches: 1},
		EngineDown: &active, BlockedEngineDown: 3,
	})
	svc, _, _, ctx := newTunService(t, rt)
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun.UDP != contract.TunUDPBlocked || status.Tun.UDPState != contract.TunUDPStateApplied {
		t.Fatalf("on-block engine-down status = %v/%v", status.Tun.UDP, status.Tun.UDPState)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningTunBlocked)) {
		t.Fatalf("warnings = %v, want tun_udp_blocked", status.Warnings)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningDirectUnexpected)) ||
		warningsContain(status.Warnings, string(contract.UDPWarningDirectEngineDown)) {
		t.Fatalf("on-block engine-down claimed a direct path: %v", status.Warnings)
	}
	if got := status.UDPCounters[contract.UDPCounterBlockedEngineDown]; got == nil || *got != 3 {
		t.Fatalf("blocked_engine_down = %v, want 3", got)
	}
}

// TestStatusTunOffUnavailableErrorReportsBlockedMismatch pins the honest TUN
// UDP state when no route is applied: blocked/unknown, mismatch against the
// desired route, and both documented warnings (§11.2). A stopped service is
// covered separately and emits none.
func TestStatusTunOffUnavailableErrorReportsBlockedMismatch(t *testing.T) {
	cases := []struct {
		name string
		st   contract.TunStatus
	}{
		{"off", contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}},
		{"unavailable", contract.TunStatus{
			State: contract.TunUnavailable, Helper: contract.TunHelperMissing,
			LastError: contract.TunReasonServiceUnavailable,
		}},
		{"error", contract.TunStatus{
			State: contract.TunStateError, Helper: contract.TunHelperInstalled,
			LastError: contract.TunReasonServiceUnavailable,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := &fakeTun{status: tc.st}
			svc, _, _, ctx := newTunService(t, rt)
			status, err := svc.status(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if status.Tun.UDP != contract.TunUDPBlocked ||
				status.Tun.UDPAppliedRoute != contract.TunUDPRouteUnknown ||
				status.Tun.UDPState != contract.TunUDPStateMismatch {
				t.Fatalf("tun UDP = %v/%v/%v, want blocked/unknown/mismatch",
					status.Tun.UDP, status.Tun.UDPAppliedRoute, status.Tun.UDPState)
			}
			for _, want := range []contract.UDPWarning{
				contract.UDPWarningTunBlocked, contract.UDPWarningTunModeMismatch,
			} {
				if !warningsContain(status.Warnings, string(want)) {
					t.Fatalf("warnings = %v, want %s", status.Warnings, want)
				}
			}
		})
	}
}

// TestTunStatusDataWarningsAreSafe pins that the tun.status warning list is
// destination-free and uses only documented identifiers.
func TestTunStatusDataWarningsAreSafe(t *testing.T) {
	rt := tunOnWithUDPMode(contract.UDPModeOnBlock, contract.TunUDPView{
		Route: contract.TunUDPRouteBlocked, State: contract.TunUDPStateMismatch,
	})
	svc, _, _, ctx := newTunService(t, rt)
	data, err := svc.tunStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range data.Warnings {
		if !strings.HasPrefix(w, "tun_") && !strings.HasPrefix(w, "udp_") {
			t.Fatalf("undocumented warning %q in %v", w, data.Warnings)
		}
		if strings.ContainsAny(w, "/:") {
			t.Fatalf("warning %q looks like free text or a destination", w)
		}
	}
}
