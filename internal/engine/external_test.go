package engine_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// fakeExternal is a local stand-in for the separate Xray process. It shares the
// authenticated loopback SOCKS5 peer the sidecar tests already exercise, so the
// real engine dial path runs without a live Xray binary.
type fakeExternal struct {
	mu        sync.Mutex
	peer      *fakeSidecar
	exits     []engine.ExternalExit
	tags      map[string]string
	healthy   bool
	stopped   bool
	syncErr   error
	stopErr   error
	stopCalls int
	noHandoff map[string]bool
	syncs     int
	// publishAfterStop lets a race test model a process that a concurrent Sync
	// started after Stop withdrew the engine's runtime; the engine must stop it
	// again. It is set before the racing Sync starts.
	publishAfterStop bool
	// syncHook runs at the very start of Sync (before the fake's lock is taken)
	// so a test can hold a regeneration in flight against a concurrent Stop.
	syncHook func()
}

func newFakeExternal(t *testing.T) *fakeExternal {
	t.Helper()
	return &fakeExternal{peer: newFakeSidecar(t), noHandoff: map[string]bool{}}
}

func (f *fakeExternal) Sync(ctx context.Context, exits []engine.ExternalExit) error {
	if f.syncHook != nil {
		f.syncHook()
	}
	f.mu.Lock()
	f.syncs++
	f.exits = append([]engine.ExternalExit(nil), exits...)
	f.tags = make(map[string]string, len(exits))
	peerExits := make([]contract.SidecarExit, 0, len(exits))
	for _, exit := range exits {
		f.tags[exit.ID] = exit.Tag
		peerExits = append(peerExits, contract.SidecarExit{Tag: exit.Tag})
	}
	syncErr := f.syncErr
	f.healthy = syncErr == nil && (!f.stopped || f.publishAfterStop)
	f.mu.Unlock()
	if syncErr != nil {
		return syncErr
	}
	// The shared peer publishes the listener handoff for every exit tag.
	return f.peer.Sync(ctx, peerExits)
}

func (f *fakeExternal) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	f.mu.Lock()
	tag, ok := f.tags[id]
	healthy := f.healthy
	skip := f.noHandoff[id]
	f.mu.Unlock()
	if !ok || !healthy || skip {
		return contract.SidecarHandoff{}, false
	}
	return f.peer.Handoff(tag)
}

func (f *fakeExternal) Healthy() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.healthy
}

func (f *fakeExternal) Stop(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalls++
	f.stopped = true
	f.healthy = false
	f.tags = nil
	return f.stopErr
}

func (f *fakeExternal) synced() []engine.ExternalExit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]engine.ExternalExit(nil), f.exits...)
}

func (f *fakeExternal) setSyncErr(err error) {
	f.mu.Lock()
	f.syncErr = err
	f.mu.Unlock()
}

func (f *fakeExternal) stopCount() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped
}

func startExternalEngine(t *testing.T, external engine.ExternalRuntime, records ...contract.Record) *engine.Engine {
	t.Helper()
	e, err := engine.Start(engine.Options{
		Exits: records, PolicyVersion: 1, LogLevel: "none", External: external,
	})
	if err != nil {
		t.Fatalf("start external engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.Stop(ctx)
	})
	return e
}

func externalTrojanRecord(id string) contract.Record {
	return trojanRecord(id, "127.0.0.1", 443, "secret", nil)
}

// TestExternalStartPublishesHandoffsWithoutEmbeddedFallback pins the mode
// boundary: every Xray-native outbound moves to the separate process, no
// embedded handler or document entry is left behind, and the published handoff
// is what Dial uses.
func TestExternalStartPublishesHandoffsWithoutEmbeddedFallback(t *testing.T) {
	external := newFakeExternal(t)
	first := externalTrojanRecord("x-first")
	second := externalTrojanRecord("x-second")

	e := startExternalEngine(t, external, first, second)
	if excluded := e.Excluded(); len(excluded) != 0 {
		t.Fatalf("excluded = %+v, want none", excluded)
	}
	synced := external.synced()
	if len(synced) != 2 {
		t.Fatalf("synced exits = %+v, want two", synced)
	}
	for _, exit := range synced {
		if exit.ID == "" || exit.Tag == "" || len(exit.Outbound) == 0 {
			t.Fatalf("external exit %+v is incomplete", exit)
		}
		var outbound map[string]any
		if err := json.Unmarshal(exit.Outbound, &outbound); err != nil {
			t.Fatalf("outbound is not JSON: %v", err)
		}
		if outbound["tag"] != exit.Tag || outbound["protocol"] != "trojan" {
			t.Fatalf("outbound = %s, want tag %q and protocol trojan", exit.Outbound, exit.Tag)
		}
		settings, ok := outbound["settings"].(map[string]any)
		if !ok || settings["address"] == "" || settings["port"] == nil || settings["password"] == nil {
			t.Fatalf("outbound settings are not flat: %s", exit.Outbound)
		}
		if _, nested := settings["servers"]; nested {
			t.Fatalf("outbound kept removed nested settings: %s", exit.Outbound)
		}
	}

	raw := e.ConfigForTest()
	for _, rec := range []contract.Record{first, second} {
		tag, ok := e.TagFor(contract.ExitID(rec.ID))
		if !ok || tag == "" {
			t.Fatalf("tag for %s = %q, %v", rec.ID, tag, ok)
		}
		if !bytes.Contains(raw, []byte(tag)) {
			t.Fatalf("diagnostic document is missing external tag %q", tag)
		}
	}

	domain := domainDestination("example.com", 443)
	res, err := e.Dial(context.Background(), dialRequest(contract.ExitID(first.ID), domain, 1))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer res.Conn.Close()
	if res.Proof != contract.ProofAccepted {
		t.Fatalf("proof = %q, want accepted (the local hop is not the exit's confirmation)", res.Proof)
	}
	if res.Exit != contract.ExitID(first.ID) || res.Tag != tagForExternal(t, e, first) {
		t.Fatalf("dial result = %+v", res)
	}
	atyp, host := external.peer.destination()
	if atyp != 3 || host != "example.com" {
		t.Fatalf("destination went as atyp=%d host=%q, want unresolved domain", atyp, host)
	}
}

func tagForExternal(t *testing.T, e *engine.Engine, rec contract.Record) string {
	t.Helper()
	tag, ok := e.TagFor(contract.ExitID(rec.ID))
	if !ok {
		t.Fatalf("exit %s has no tag", rec.ID)
	}
	return tag
}

// TestExternalDialDoesNotTrackWarmTransports proves that an external gRPC exit
// never reports an in-process warm transport: the external process owns it.
func TestExternalDialDoesNotTrackWarmTransports(t *testing.T) {
	external := newFakeExternal(t)
	rec := trojanRecord("x-grpc", "127.0.0.1", 443, "secret", func(r *contract.Record) {
		r.Transport = contract.TransportGRPC
		r.GRPCService = "svc"
	})
	e := startExternalEngine(t, external, rec)
	res, err := e.Dial(context.Background(), dialRequest(contract.ExitID(rec.ID), domainDestination("example.com", 443), 1))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer res.Conn.Close()
	if warm := e.WarmTransports(); len(warm) != 0 {
		t.Fatalf("warm transports = %+v, want none for an external exit", warm)
	}
}

// TestExternalUDPMissingHandoffIsTransientCapability proves a missing external
// handoff is a transient capability answer: it never dials direct, never
// claims success and never creates an ambiguous capability entry.
func TestExternalUDPMissingHandoffIsTransientCapability(t *testing.T) {
	external := newFakeExternal(t)
	rec := externalTrojanRecord("x-udp")
	e := startExternalEngine(t, external, rec)
	external.mu.Lock()
	external.noHandoff[string(rec.ID)] = true
	external.mu.Unlock()

	target := contract.DialTarget{Destination: ipDestination(5353)}
	_, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit: contract.ExitID(rec.ID), Target: target, PolicyVersion: 1,
	})
	if err == nil {
		t.Fatal("external UDP flow succeeded without a handoff")
	}
	var flowErr *engine.UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not a *engine.UDPFlowError", err)
	}
	if flowErr.Failure.Kind != contract.Unsupported {
		t.Fatalf("kind = %q, want unsupported", flowErr.Failure.Kind)
	}
	if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
		t.Fatalf("counter/capability = %q/%v, want transient blocked_capability", flowErr.Counter, flowErr.Capability)
	}
	if strings.Contains(flowErr.Error(), "5353") {
		t.Fatalf("refusal names the destination: %q", flowErr.Error())
	}
	if e.UDPIncapableForTest(contract.ExitID(rec.ID), 5353) {
		t.Fatal("a missing external handoff created a capability entry")
	}
}

// TestExternalSyncFailureFailsClosed proves a failed Sync excludes every
// external exit with a stable reason and that a dial is PoolUnavailable, not a
// core dispatch.
func TestExternalSyncFailureFailsClosed(t *testing.T) {
	external := newFakeExternal(t)
	external.setSyncErr(errors.New("start refused"))
	rec := externalTrojanRecord("x-refused")

	e := startExternalEngine(t, external, rec)
	if e.HasExit(contract.ExitID(rec.ID)) {
		t.Fatal("exit survived a failed external Sync")
	}
	excluded := e.Excluded()
	if len(excluded) != 1 || excluded[0].ID != contract.ExitID(rec.ID) ||
		excluded[0].Reason != engine.ReasonExternalUnavailable {
		t.Fatalf("excluded = %+v, want one external_unavailable record", excluded)
	}
	_, err := e.Dial(context.Background(), dialRequest(contract.ExitID(rec.ID), domainDestination("example.com", 443), 1))
	if err == nil {
		t.Fatal("dial through an excluded external exit succeeded")
	}
	if kind := failureKind(t, err); kind != contract.PoolUnavailable {
		t.Fatalf("dial kind = %q, want pool_unavailable", kind)
	}
}

// TestExternalMissingHandoffExcludesOneExit proves a per-exit handoff gap only
// removes that exit.
func TestExternalMissingHandoffExcludesOneExit(t *testing.T) {
	external := newFakeExternal(t)
	published := externalTrojanRecord("x-published")
	missing := externalTrojanRecord("x-missing")
	external.mu.Lock()
	external.noHandoff[string(missing.ID)] = true
	external.mu.Unlock()

	e := startExternalEngine(t, external, published, missing)
	if !e.HasExit(contract.ExitID(published.ID)) {
		t.Fatal("published exit was removed")
	}
	if e.HasExit(contract.ExitID(missing.ID)) {
		t.Fatal("exit without a handoff stayed dialable")
	}
	excluded := e.Excluded()
	if len(excluded) != 1 || excluded[0].ID != contract.ExitID(missing.ID) ||
		excluded[0].Reason != engine.ReasonExternalUnavailable {
		t.Fatalf("excluded = %+v, want only %s", excluded, missing.ID)
	}
}

// TestExternalAddRemoveRegenerates proves AddExit publishes a new handoff and
// RemoveExit regenerates without it, and that a failed regeneration withdraws
// the handoffs and returns an error.
func TestExternalAddRemoveRegenerates(t *testing.T) {
	external := newFakeExternal(t)
	first := externalTrojanRecord("x-one")
	e := startExternalEngine(t, external, first)

	second := externalTrojanRecord("x-two")
	if _, err := e.AddExit(second); err != nil {
		t.Fatalf("add second: %v", err)
	}
	synced := external.synced()
	if len(synced) != 2 {
		t.Fatalf("synced after add = %+v, want two", synced)
	}
	if res, err := e.Dial(context.Background(), dialRequest(contract.ExitID(second.ID), domainDestination("example.com", 443), 1)); err != nil {
		t.Fatalf("dial added exit: %v", err)
	} else {
		_ = res.Conn.Close()
	}

	if known, err := e.RemoveExit(contract.ExitID(first.ID)); !known || err != nil {
		t.Fatalf("remove did not report an existing exit: known=%v err=%v", known, err)
	}
	synced = external.synced()
	if len(synced) != 1 || synced[0].ID != string(second.ID) {
		t.Fatalf("synced after remove = %+v, want only %s", synced, second.ID)
	}

	external.setSyncErr(errors.New("regeneration refused"))
	third := externalTrojanRecord("x-three")
	if _, err := e.AddExit(third); err == nil {
		t.Fatal("AddExit succeeded while regeneration failed")
	} else if !engine.IsExternalUnavailable(err) {
		t.Fatalf("AddExit error = %v, want the transient external marker", err)
	}
	if e.HasExit(contract.ExitID(third.ID)) {
		t.Fatal("failed AddExit left the exit registered")
	}
	// The failed regeneration withdrew every handoff: the remaining exit must
	// fail closed rather than be dialed through a stale endpoint.
	if _, err := e.Dial(context.Background(), dialRequest(contract.ExitID(second.ID), domainDestination("example.com", 443), 1)); err == nil {
		t.Fatal("dial succeeded after a failed regeneration")
	}
}

// TestExternalStopStopsProcess proves Stop stops the external runtime.
func TestExternalStopStopsProcess(t *testing.T) {
	external := newFakeExternal(t)
	e, err := engine.Start(engine.Options{
		Exits: []contract.Record{externalTrojanRecord("x-stop")}, PolicyVersion: 1,
		LogLevel: "none", External: external,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := e.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !external.stopCount() {
		t.Fatal("Stop did not stop the external runtime")
	}
}

// TestExternalStopAttemptsEveryRuntime pins the Stop order: a sidecar failure
// must not skip the external process, and both errors are reported.
func TestExternalStopAttemptsEveryRuntime(t *testing.T) {
	sidecar := newFakeSidecar(t)
	external := newFakeExternal(t)
	sidecar.stopErr = errors.New("sidecar stop failed")
	external.stopErr = errors.New("external stop failed")

	e, err := engine.Start(engine.Options{
		Exits:         []contract.Record{hysteria2Record("x-hy-stop"), externalTrojanRecord("x-stop")},
		PolicyVersion: 1, LogLevel: "none", Sidecar: sidecar, External: external,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	err = e.Stop(context.Background())
	if err == nil {
		t.Fatal("Stop hid both runtime errors")
	}
	if !strings.Contains(err.Error(), "sidecar stop failed") ||
		!strings.Contains(err.Error(), "external stop failed") {
		t.Fatalf("Stop error = %v, want both runtime errors", err)
	}
	sidecar.mu.Lock()
	sidecarStops := sidecar.stopCalls
	sidecar.mu.Unlock()
	external.mu.Lock()
	externalStops := external.stopCalls
	external.mu.Unlock()
	if sidecarStops == 0 || externalStops == 0 {
		t.Fatalf("stop calls: sidecar=%d external=%d, want both attempted", sidecarStops, externalStops)
	}
}

// TestExternalAddExitMissingHandoffRollsBack proves a Sync that publishes no
// handoff for the new exit removes only that record and never leaves it
// half-registered.
func TestExternalAddExitMissingHandoffRollsBack(t *testing.T) {
	external := newFakeExternal(t)
	first := externalTrojanRecord("x-first")
	e := startExternalEngine(t, external, first)

	second := externalTrojanRecord("x-second")
	external.mu.Lock()
	external.noHandoff[string(second.ID)] = true
	external.mu.Unlock()

	_, err := e.AddExit(second)
	if err == nil {
		t.Fatal("AddExit succeeded without a handoff for the new exit")
	}
	if !engine.IsExternalUnavailable(err) {
		t.Fatalf("AddExit error = %v, want the transient external marker", err)
	}
	if e.HasExit(contract.ExitID(second.ID)) {
		t.Fatal("the new exit stayed registered without a handoff")
	}
	if !e.HasExit(contract.ExitID(first.ID)) {
		t.Fatal("the existing exit was removed by the failed add")
	}
	if res, err := e.Dial(context.Background(), dialRequest(contract.ExitID(first.ID), domainDestination("example.com", 443), 1)); err != nil {
		t.Fatalf("dial existing exit after rollback: %v", err)
	} else {
		_ = res.Conn.Close()
	}
}

// TestExternalStopDuringRegeneration proves an AddExit that loses a race with
// Stop stops the process its regeneration published and returns Stopped.
func TestExternalStopDuringRegeneration(t *testing.T) {
	external := newFakeExternal(t)
	first := externalTrojanRecord("x-first")
	e, err := engine.Start(engine.Options{
		Exits: []contract.Record{first}, PolicyVersion: 1, LogLevel: "none", External: external,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	external.mu.Lock()
	external.publishAfterStop = true
	external.syncHook = func() {
		close(started)
		<-release
	}
	external.mu.Unlock()

	added := make(chan error, 1)
	go func() {
		_, err := e.AddExit(externalTrojanRecord("x-second"))
		added <- err
	}()
	<-started
	if err := e.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	close(release)
	err = <-added
	if kind := failureKind(t, err); kind != contract.Stopped {
		t.Fatalf("AddExit after Stop = %v (kind %q), want stopped", err, kind)
	}
	external.mu.Lock()
	stops := external.stopCalls
	external.mu.Unlock()
	if stops < 2 {
		t.Fatalf("external Stop calls = %d, want the racing regeneration stopped too", stops)
	}
}

// TestExternalRemoveExitFailureReportsRemainingUnavailable proves a failed
// regeneration during RemoveExit is returned and the remaining external exits
// are reported unavailable instead of silently undialable.
func TestExternalRemoveExitFailureReportsRemainingUnavailable(t *testing.T) {
	external := newFakeExternal(t)
	first := externalTrojanRecord("x-first")
	second := externalTrojanRecord("x-second")
	e := startExternalEngine(t, external, first, second)

	external.setSyncErr(errors.New("regeneration refused"))
	known, err := e.RemoveExit(contract.ExitID(first.ID))
	if !known || err == nil {
		t.Fatalf("RemoveExit = %v, %v, want a known exit and the Sync error", known, err)
	}
	if !engine.IsExternalUnavailable(err) {
		t.Fatalf("RemoveExit error = %v, want the transient external marker", err)
	}
	if e.HasExit(contract.ExitID(first.ID)) {
		t.Fatal("the removed exit stayed registered")
	}
	if e.HasExit(contract.ExitID(second.ID)) {
		t.Fatal("the remaining exit stayed registered after a failed regeneration")
	}
	found := false
	for _, ex := range e.Excluded() {
		if ex.ID == contract.ExitID(second.ID) && ex.Reason == engine.ReasonExternalUnavailable {
			found = true
		}
	}
	if !found {
		t.Fatalf("excluded = %+v, want %s reported external_unavailable", e.Excluded(), second.ID)
	}
	if _, err := e.Dial(context.Background(), dialRequest(contract.ExitID(second.ID), domainDestination("example.com", 443), 1)); err == nil {
		t.Fatal("dial succeeded after a failed RemoveExit regeneration")
	}
}
