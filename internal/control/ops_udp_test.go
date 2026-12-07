package control

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/frontend"
)

var udpOpTestTime = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

// TestUDPStatusOpWithoutCoverageOmitsRouteView pins the honest shape: without
// confirmed TUN coverage the five route fields are absent, not a desired route
// or a stale lease presented as applied.
func TestUDPStatusOpWithoutCoverageOmitsRouteView(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		rt   contract.TunRuntime
	}{
		{"off", nil},
		{"unavailable", &fakeTun{status: contract.TunStatus{
			State: contract.TunUnavailable, Helper: contract.TunHelperMissing,
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _, _ := newTunService(t, tc.rt)
			data, err := svc.udpStatusOp(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if data.UDPMode != contract.DefaultUDPMode {
				t.Fatalf("udp_mode=%q, want the default wish", data.UDPMode)
			}
			if data.UDPDesired != nil || data.UDPState != nil || data.UDPAppliedRoute != nil ||
				data.UDPLast != nil || data.EngineDown != nil {
				t.Fatalf("route view present without coverage: %+v", data)
			}
			if data.Warnings == nil {
				t.Fatal("warnings must be an empty list, not nil")
			}
			for _, id := range append(contract.EngineUDPCounters(), contract.TunServiceUDPCounters()...) {
				if data.UDPCounters[id] != nil {
					t.Fatalf("%s=%v without an owner, want null", id, *data.UDPCounters[id])
				}
			}
			raw, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, absent := range []string{"udp_desired", "udp_state", "udp_applied_route", "udp_last", "engine_down"} {
				if strings.Contains(string(raw), `"`+absent+`"`) {
					t.Fatalf("JSON contains %s without coverage: %s", absent, raw)
				}
			}
			if !strings.Contains(string(raw), `"tun_state":"`+string(data.TunState)+`"`) {
				t.Fatalf("JSON lacks the TUN state: %s", raw)
			}
		})
	}
}

// TestUDPStatusOpReportsAppliedView pins that confirmed coverage exposes the
// same derived fields status reports, including the engine-down window.
func TestUDPStatusOpReportsAppliedView(t *testing.T) {
	ctx := context.Background()
	down := &contract.TunEngineDown{
		Since: udpOpTestTime, Route: contract.TunUDPRouteBlocked, Count: 2,
	}
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled,
		UDPView: &contract.TunUDPView{
			Mode: contract.UDPModeOnBlock, Route: contract.TunUDPRouteProxied,
			State: contract.TunUDPStateApplied,
			Last:  contract.TunUDPLast{Route: contract.TunUDPRouteProxied, Since: udpOpTestTime, Switches: 3},
			// TUN-owned counters are zero-valued but owned; they must be a real
			// zero, not null.
			EngineDown: down,
		},
	}}
	svc, _, _, _ := newTunService(t, rt)
	if _, err := svc.setTunDesiredLocked(ctx, true); err != nil {
		t.Fatal(err)
	}
	data, err := svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.TunState != contract.TunOn {
		t.Fatalf("tun_state=%q, want on", data.TunState)
	}
	if data.UDPDesired == nil || *data.UDPDesired != contract.TunUDPRouteProxied ||
		data.UDPState == nil || *data.UDPState != contract.TunUDPStateApplied ||
		data.UDPAppliedRoute == nil || *data.UDPAppliedRoute != contract.TunUDPRouteProxied {
		t.Fatalf("route view = %+v", data)
	}
	if data.UDPLast == nil || data.UDPLast.Switches != 3 {
		t.Fatalf("udp_last = %+v", data.UDPLast)
	}
	if data.EngineDown == nil || data.EngineDown.Count != 2 {
		t.Fatalf("engine_down = %+v", data.EngineDown)
	}
	if got := data.UDPCounters[contract.UDPCounterBlockedEngineDown]; got == nil || *got != 0 {
		t.Fatalf("blocked_engine_down=%v, want an owned zero", got)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"udp_desired":"proxied"`) ||
		!strings.Contains(string(raw), `"udp_applied_route":"proxied"`) {
		t.Fatalf("JSON route view is wrong: %s", raw)
	}
}

// TestUDPStatusOpAgreesWithStatus pins that the dedicated view is a projection
// of the same status snapshot: mode, TUN state, route-view fields, counters and
// the UDP warning suffix must match `status` (docs/contracts.md §7.1, §11.2).
func TestUDPStatusOpAgreesWithStatus(t *testing.T) {
	ctx := context.Background()
	down := &contract.TunEngineDown{
		Since: udpOpTestTime, Route: contract.TunUDPRouteDirect, Count: 1,
	}
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled,
		UDPView: &contract.TunUDPView{
			Mode: contract.UDPModeOnFallback, Route: contract.TunUDPRouteDirect,
			State:      contract.TunUDPStateApplied,
			Last:       contract.TunUDPLast{Route: contract.TunUDPRouteDirect, Since: udpOpTestTime, Switches: 2},
			EngineDown: down,
		},
	}}
	svc, _, _, _ := newTunService(t, rt)
	if _, err := svc.setTunDesiredLocked(ctx, true); err != nil {
		t.Fatal(err)
	}
	st, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	udp, err := svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.Tun == nil {
		t.Fatal("status has no tun object")
	}
	if udp.UDPMode != st.UDPMode || udp.TunState != st.Tun.State {
		t.Fatalf("udp status mode/tun = %q/%q, status = %q/%q", udp.UDPMode, udp.TunState, st.UDPMode, st.Tun.State)
	}
	if udp.UDPDesired == nil || *udp.UDPDesired != st.Tun.UDPDesired ||
		udp.UDPState == nil || *udp.UDPState != st.Tun.UDPState ||
		udp.UDPAppliedRoute == nil || *udp.UDPAppliedRoute != st.Tun.UDPAppliedRoute {
		t.Fatalf("udp route view = %+v, status tun = %+v", udp, st.Tun)
	}
	if udp.UDPLast == nil || *udp.UDPLast != st.Tun.UDPLast {
		t.Fatalf("udp_last = %+v, status = %+v", udp.UDPLast, st.Tun.UDPLast)
	}
	if udp.EngineDown == nil || st.Tun.EngineDown == nil || *udp.EngineDown != *st.Tun.EngineDown {
		t.Fatalf("engine_down = %+v, status = %+v", udp.EngineDown, st.Tun.EngineDown)
	}
	for id, want := range st.UDPCounters {
		got, ok := udp.UDPCounters[id]
		if !ok || (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatalf("counter %s = %v, status = %v", id, got, want)
		}
	}
	if len(udp.Warnings) > len(st.Warnings) {
		t.Fatalf("udp warnings %v are not a suffix of status warnings %v", udp.Warnings, st.Warnings)
	}
	tail := st.Warnings[len(st.Warnings)-len(udp.Warnings):]
	for i := range udp.Warnings {
		if udp.Warnings[i] != tail[i] {
			t.Fatalf("udp warnings %v, want the status suffix %v", udp.Warnings, tail)
		}
	}
}

// TestUDPStatusOpCounterOwnership pins the null-versus-zero rule on the
// dedicated op: engine counters are null without an engine, then a live engine
// reports a real zero; TUN counters stay null until a route view exists.
func TestUDPStatusOpCounterOwnership(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)

	data, err := svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range contract.EngineUDPCounters() {
		if data.UDPCounters[id] != nil {
			t.Fatalf("%s=%v without an engine, want null", id, *data.UDPCounters[id])
		}
	}

	svc.engine = &engine.Engine{}
	svc.engine.UDPCounters().Add(contract.UDPCounterBlockedPool, 4)
	data, err = svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := data.UDPCounters[contract.UDPCounterBlockedPool]; got == nil || *got != 4 {
		t.Fatalf("blocked_pool=%v, want 4", got)
	}
	if got := data.UDPCounters[contract.UDPCounterBlockedFrag]; got == nil || *got != 0 {
		t.Fatalf("blocked_frag=%v, want an owned zero", got)
	}
	for _, id := range contract.TunServiceUDPCounters() {
		if data.UDPCounters[id] != nil {
			t.Fatalf("%s=%v without a TUN route view, want null", id, *data.UDPCounters[id])
		}
	}
}

// TestUDPModeOpRejectsUnknownValue pins usage/exit-2 with nothing applied or
// persisted.
func TestUDPModeOpRejectsUnknownValue(t *testing.T) {
	ctx := context.Background()
	svc, _, paths, _ := newTunService(t, nil)

	for _, raw := range []string{"direct", "", "ON-BLOCK"} {
		_, err := svc.udpModeOp(ctx, raw)
		env := errorEnvelope(t, OpUDPMode, err)
		if env.Error.Kind != contract.InvalidDestination || ExitCodeForEnvelope(env) != contract.ExitUsage {
			t.Fatalf("udp mode %q error=%+v exit=%d, want invalid_destination/2", raw, env.Error, ExitCodeForEnvelope(env))
		}
	}
	if got := svc.Snapshot().Config.UDPMode; got != contract.DefaultUDPMode {
		t.Fatalf("rejected value changed udp_mode to %q", got)
	}
	if raw, err := os.ReadFile(paths.Config); err == nil && strings.Contains(string(raw), "udp_mode") {
		t.Fatalf("rejected value persisted a udp_mode: %s", raw)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpUDPMode}); err == nil {
		t.Fatal("udp mode with no value succeeded")
	} else if env := EnvelopeFor(CommandName(OpUDPMode), nil, err); ExitCodeForEnvelope(env) != contract.ExitUsage {
		t.Fatalf("missing mode exit=%d, want 2", ExitCodeForEnvelope(env))
	}
}

// TestUDPModeOpConfiguresTunBeforePersist pins §11.2 guarantee 3 through the
// dedicated op: with TUN on, tun.configure runs before the saved value changes.
func TestUDPModeOpConfiguresTunBeforePersist(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOn, Helper: contract.TunHelperInstalled}}
	svc, st, _, _ := newTunService(t, rt)
	var seen contract.UDPMode
	rt.onConfigure = func(contract.UDPMode) {
		snap, err := st.Load(ctx)
		if err != nil {
			t.Errorf("load during configure: %v", err)
			return
		}
		seen = snap.Config.UDPMode
	}

	data, err := svc.udpModeOp(ctx, "off")
	if err != nil {
		t.Fatalf("udp mode: %v", err)
	}
	if got := rt.configured(); len(got) != 1 || got[0] != contract.UDPModeOff {
		t.Fatalf("configure calls=%v, want [off]", got)
	}
	if seen != contract.DefaultUDPMode {
		t.Fatalf("configure saw persisted udp_mode=%q; it must run before the write", seen)
	}
	if data.UDPMode != contract.UDPModeOff {
		t.Fatalf("udp mode returned %q", data.UDPMode)
	}
	snap, err := st.Load(ctx)
	if err != nil || snap.Config.UDPMode != contract.UDPModeOff {
		t.Fatalf("persisted udp_mode=%q err=%v", snap.Config.UDPMode, err)
	}
}

// TestUDPModeOpIdempotent pins that setting the current mode succeeds and
// closes nothing, including an unchanged on-fallback flow.
func TestUDPModeOpIdempotent(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	socksAddr, _ := attachUDPFrontend(t, svc)

	if _, err := svc.addRule(ctx, Request{Op: OpRulesAdd, Input: "203.0.113.9", RuleKind: "ip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.udpModeOp(ctx, "on-fallback"); err != nil {
		t.Fatal(err)
	}
	controlConn, relay, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("UDP association refused in on-fallback mode")
	}
	defer controlConn.Close()
	client, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	datagram := append([]byte{0, 0, 0, 1, 203, 0, 113, 9, 0x01, 0xbb}, []byte("rl-udp-idem")...)
	if _, err := client.Write(datagram); err != nil {
		t.Fatal(err)
	}
	waitUDPFlows(t, svc, 1)

	data, err := svc.udpModeOp(ctx, "on-fallback")
	if err != nil {
		t.Fatalf("idempotent set: %v", err)
	}
	if data.Closed.Count != 0 || data.Closed.Pending != 0 {
		t.Fatalf("idempotent set closed=%+v, want none", data.Closed)
	}
	if data.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("udp_mode=%q, want on-fallback", data.UDPMode)
	}
	waitUDPFlows(t, svc, 1)
}

// TestUDPModeOpReportsClosedFlows pins that the op surfaces the live relay's
// CloseReport: on-fallback -> on-block closes the direct fallback flow.
func TestUDPModeOpReportsClosedFlows(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	socksAddr, _ := attachUDPFrontend(t, svc)

	if _, err := svc.addRule(ctx, Request{Op: OpRulesAdd, Input: "203.0.113.9", RuleKind: "ip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.udpModeOp(ctx, "on-fallback"); err != nil {
		t.Fatal(err)
	}
	controlConn, relay, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("UDP association refused in on-fallback mode")
	}
	defer controlConn.Close()
	client, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	datagram := append([]byte{0, 0, 0, 1, 203, 0, 113, 9, 0x01, 0xbb}, []byte("rl-udp-close")...)
	if _, err := client.Write(datagram); err != nil {
		t.Fatal(err)
	}
	waitUDPFlows(t, svc, 1)

	data, err := svc.udpModeOp(ctx, "on-block")
	if err != nil {
		t.Fatal(err)
	}
	if data.Closed.Count != 1 {
		t.Fatalf("close report=%+v, want one closed fallback flow", data.Closed)
	}
	waitUDPFlows(t, svc, 0)
}

// TestUDPModeOpRollsBackOnPersistFailure pins the documented rollback through
// the op: the live relay is restored and the saved value is unchanged.
func TestUDPModeOpRollsBackOnPersistFailure(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	socksAddr, _ := attachUDPFrontend(t, svc)
	controlConn, _, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("initial UDP association was refused in on-block mode")
	}
	defer controlConn.Close()

	// A directory at the config path fails the write deterministically, including
	// for root; a non-writable parent directory does not deny root. The service
	// still has the config it loaded before this replacement.
	if err := os.Remove(paths.Config); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths.Config, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.udpModeOp(ctx, "off"); err == nil {
		t.Fatal("udp mode succeeded although the config write must fail")
	}
	if got := svc.Snapshot().Config.UDPMode; got != contract.DefaultUDPMode {
		t.Fatalf("failed persist changed udp_mode to %q", got)
	}
	if svc.udpModeMismatch {
		t.Fatal("a successful rollback left the mismatch flag set")
	}
	after, _, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("UDP association refused after the rollback; the relay stayed off")
	}
	after.Close()
}

// TestUDPStatusOpDoesNotExposeDestinations extends D21 to the new op surface.
func TestUDPStatusOpDoesNotExposeDestinations(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	canary := "rl-udp-op-canary.invalid"
	if _, err := svc.reg.Register(contract.ConnSpec{
		ID: "udp-op-canary", Kind: contract.ConnSOCKS5UDP, Destination: dest(t, canary+":443"),
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Route: contract.RouteDirect,
			Reason: frontend.UDPDirectFallbackReason, PolicyVersion: 1,
		},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), canary) {
		t.Fatalf("udp status exposed the destination canary: %s", raw)
	}
}

// TestUDPFailoverStatusAndConfig pins D69's opt-in setting: default off, live
// status/config agreement, canonical on/off validation, and no fabricated
// engine counters when the engine is unavailable.
func TestUDPFailoverStatusAndConfig(t *testing.T) {
	svc, st, _, ctx := newTunService(t, nil)
	data, err := svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.UDPFailover {
		t.Fatal("default udp_failover is on, want off")
	}
	if _, err := svc.udpFailoverOp(ctx, "on"); err != nil {
		t.Fatal(err)
	}
	svc.noteUDPWarning(contract.UDPWarningFailoverUsed)
	if snap, _ := st.Load(ctx); !snap.Config.UDPFailover {
		t.Fatal("udp failover on was not persisted")
	}
	data, err = svc.udpStatusOp(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !data.UDPFailover {
		t.Fatal("udp status did not report the live setting")
	}
	found := false
	for _, w := range data.Warnings {
		if w == string(contract.UDPWarningFailoverUsed) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %v, want udp_failover_used", data.Warnings)
	}
	for _, id := range []contract.UDPCounter{
		contract.UDPCounterFailoverAttempts,
		contract.UDPCounterFailoverSuccess,
		contract.UDPCounterFailoverRefused,
	} {
		if data.UDPCounters[id] != nil {
			t.Fatalf("%s=%v without an engine, want null", id, *data.UDPCounters[id])
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"udp_failover":true`) {
		t.Fatalf("JSON lacks the setting: %s", raw)
	}
	for _, bad := range []string{"true", "on-", "yes"} {
		if _, err := svc.udpFailoverOp(ctx, bad); err == nil {
			t.Fatalf("udp failover %q was accepted", bad)
		}
	}
	if _, err := svc.udpFailoverOp(ctx, "off"); err != nil {
		t.Fatal(err)
	}
	if snap, _ := st.Load(ctx); snap.Config.UDPFailover {
		t.Fatal("udp failover off was not persisted")
	}
}

// TestPoolListUDPCapabilityIsAdditiveAndDestinationFree pins the additive
// pool-list field: without an engine it is unknown, never a fabricated
// capable/incapable value, and it carries no port or destination.
func TestPoolListUDPCapabilityIsAdditiveAndDestinationFree(t *testing.T) {
	svc, st, _, ctx := newTunService(t, nil)
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.Records = append(state.Records, contract.Record{
			ID: "x-cap", DedupeKey: "sha256:" + strings.Repeat("0", 64),
			Protocol: contract.ProtocolVLESS, Server: "example.com", Port: 443,
			Transport: contract.TransportRaw, Security: contract.SecurityTLS,
			Status: contract.RecordUnknown,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&snap)
	data, err := svc.listPool(ctx, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Records) != 1 {
		t.Fatalf("pool rows = %+v, want one", data.Records)
	}
	if data.Records[0].UDPCapability != contract.UDPCapabilityUnknown {
		t.Fatalf("udp_capability = %q, want unknown without an engine", data.Records[0].UDPCapability)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"udp_capability":"unknown"`) {
		t.Fatalf("pool JSON lacks udp_capability: %s", raw)
	}
}
