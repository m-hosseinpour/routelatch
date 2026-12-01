package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

type guardianClock struct {
	mu  sync.Mutex
	now time.Time
}

func newGuardianClock(now time.Time) *guardianClock {
	return &guardianClock{now: now.UTC()}
}

func (c *guardianClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *guardianClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func guardianRecord(id string, order int) contract.Record {
	return contract.Record{
		ID: contract.RecordID(id), DedupeKey: "sha256:" + id, Status: contract.RecordUnknown,
		Order: order, Protocol: contract.ProtocolSOCKS5, Server: "127.0.0.1", Port: 1080,
		Transport: contract.TransportRaw, Security: contract.SecurityNone,
	}
}

func guardianCooling(id contract.ExitID, consecutive int, until time.Time) contract.ExitHealth {
	return contract.ExitHealth{
		Exit: id, Status: contract.HealthCooling, ConsecutiveFailures: consecutive,
		CooldownUntil: until, LastFailureKind: contract.ExitUnreachable,
	}
}

func newGuardianService(t *testing.T, clock *guardianClock, mode contract.Mode, records []contract.Record, health []contract.ExitHealth, targets []string) *Service {
	t.Helper()
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Mode = mode
		state.PolicyVersion++
		state.Records = records
		state.Health = health
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		if targets == nil {
			targets = []string{}
		}
		cfg.Probes.Targets = targets
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, Now: clock.Now, LogOutput: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func attachGuardianReranker(svc *Service, clock *guardianClock) *pool.Dialer {
	d := pool.NewDialer(
		func() (contract.Snapshot, bool) { v := svc.Snapshot(); return v, true },
		func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			return nil, contract.ProofUnknown, "", errors.New("reranker never dials")
		},
		clock.Now,
	)
	svc.reranker = d
	return d
}

func attachGuardianProber(t *testing.T, svc *Service, clock *guardianClock, targets []string, dial func(context.Context, string, string) (net.Conn, error), poolDial contract.PoolDialer) *probes.Engine {
	t.Helper()
	engine := probes.NewEngine(probes.Options{
		Pool: poolDial,
		Record: func(id contract.ExitID) (contract.Record, bool) {
			for _, rec := range svc.Snapshot().State.Records {
				if contract.ExitID(rec.ID) == id {
					return rec, true
				}
			}
			return contract.Record{}, false
		},
		AllRecords: func() []contract.Record { return svc.Snapshot().State.Records },
		Health: func(id contract.ExitID) (contract.ExitHealth, bool) {
			for _, h := range svc.Snapshot().State.Health {
				if h.Exit == id {
					return h, true
				}
			}
			return contract.ExitHealth{}, false
		},
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.Snapshot().State.PolicyVersion },
		Clock:         clock.Now,
		Targets:       targets,
		Dial:          dial,
		Timeout:       time.Second,
		FirstByte:     time.Second,
	})
	svc.prober = engine
	t.Cleanup(engine.Close)
	return engine
}

func dialClosedPipe(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

func TestGuardianZeroUsableRetriesEvery60SecondsAndRecovers(t *testing.T) {
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
	reranker := attachGuardianReranker(svc, clock)

	var dials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return nil, errors.New("endpoint refused")
		}
		return dialClosedPipe(ctx, network, address)
	}, nil)

	before := svc.Snapshot()
	ctx := context.Background()

	first := svc.guardianStep(ctx)
	if !first.Attempted || first.Probed != 1 || dials.Load() != 1 {
		t.Fatalf("first step = %+v dials=%d, want an immediate attempt", first, dials.Load())
	}
	if !first.Alert || first.Usable != 0 {
		t.Fatalf("first step = %+v, want alert with zero usable", first)
	}
	alert := svc.guardianState()
	if !alert.active() || !alert.retrying {
		t.Fatalf("alert = %+v, want active and retrying", alert)
	}
	if !alert.nextRetry.Equal(base.Add(guardianRetryInterval)) {
		t.Fatalf("next retry = %s, want %s", alert.nextRetry, base.Add(guardianRetryInterval))
	}

	// A tick before the retry interval must not probe again.
	clock.Advance(30 * time.Second)
	second := svc.guardianStep(ctx)
	if second.Attempted || dials.Load() != 1 {
		t.Fatalf("step at 30s = %+v dials=%d, want no attempt", second, dials.Load())
	}
	if !second.Alert {
		t.Fatalf("step at 30s = %+v, want the alert kept", second)
	}

	// At 60s the attempt is due and the transport success clears the cooldown.
	clock.Advance(30 * time.Second)
	third := svc.guardianStep(ctx)
	if !third.Attempted || dials.Load() != 2 {
		t.Fatalf("step at 60s = %+v dials=%d, want the second attempt", third, dials.Load())
	}
	if third.Usable != 1 || third.Alert || !third.Reranked {
		t.Fatalf("step at 60s = %+v, want usable=1 with rerank and no alert", third)
	}
	if alert := svc.guardianState(); alert.active() {
		t.Fatalf("alert survived recovery: %+v", alert)
	}
	if got := reranker.Current(); got != "x-a" {
		t.Fatalf("automatic exit = %q, want x-a", got)
	}

	after := svc.Snapshot()
	if after.State.PolicyVersion != before.State.PolicyVersion || after.State.Mode != before.State.Mode {
		t.Fatalf("guardian changed policy/mode: before=%d/%s after=%d/%s",
			before.State.PolicyVersion, before.State.Mode, after.State.PolicyVersion, after.State.Mode)
	}
	if svc.listenersOpen {
		t.Fatal("guardian opened a listener")
	}

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Pool.Usable != 1 || status.Pool.ActiveExit != "x-a" {
		t.Fatalf("status pool = %+v, want usable 1 and active exit x-a", status.Pool)
	}
	if status.Pool.Alert.Active || status.Pool.Alert.Retrying || status.Pool.Alert.Since != "" || status.Pool.Alert.NextRetryAt != "" {
		t.Fatalf("status alert after recovery = %+v, want inactive", status.Pool.Alert)
	}

	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Pool map[string]json.RawMessage `json:"pool"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded.Pool["active_exit"]; !ok {
		t.Fatalf("status JSON has no active_exit: %s", raw)
	}
	var alertJSON map[string]any
	if err := json.Unmarshal(decoded.Pool["alert"], &alertJSON); err != nil {
		t.Fatal(err)
	}
	if _, ok := alertJSON["since"]; ok {
		t.Fatalf("inactive alert emitted since: %s", decoded.Pool["alert"])
	}
	if _, ok := alertJSON["next_retry_at"]; ok {
		t.Fatalf("inactive alert emitted next_retry_at: %s", decoded.Pool["alert"])
	}
}

func TestGuardianAlertWithRetrySerializesSchedule(t *testing.T) {
	base := time.Date(2026, 11, 30, 13, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeProxyAll, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
	attachGuardianReranker(svc, clock)
	attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("endpoint refused")
	}, nil)

	svc.guardianStep(context.Background())
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Pool.Alert.Active || !status.Pool.Alert.Retrying {
		t.Fatalf("alert = %+v, want active and retrying", status.Pool.Alert)
	}
	if status.Pool.Alert.Since != base.Format(time.RFC3339) {
		t.Fatalf("since = %q, want %s", status.Pool.Alert.Since, base.Format(time.RFC3339))
	}
	if status.Pool.Alert.NextRetryAt != base.Add(guardianRetryInterval).Format(time.RFC3339) {
		t.Fatalf("next_retry_at = %q, want %s", status.Pool.Alert.NextRetryAt, base.Add(guardianRetryInterval).Format(time.RFC3339))
	}

	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Pool struct {
			Alert map[string]any `json:"alert"`
		} `json:"pool"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Pool.Alert["active"] != true || decoded.Pool.Alert["retrying"] != true {
		t.Fatalf("alert JSON = %v, want active/retrying true", decoded.Pool.Alert)
	}
	if _, ok := decoded.Pool.Alert["since"]; !ok {
		t.Fatalf("active alert omitted since: %s", raw)
	}
	if _, ok := decoded.Pool.Alert["next_retry_at"]; !ok {
		t.Fatalf("scheduled retry omitted next_retry_at: %s", raw)
	}
}

func TestGuardianEmptyPoolAlertsWithoutProbing(t *testing.T) {
	base := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	svc := newGuardianService(t, clock, contract.ModeTargeted, nil, nil, nil)
	attachGuardianReranker(svc, clock)
	var dials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return dialClosedPipe(ctx, network, address)
	}, nil)

	step := svc.guardianStep(context.Background())
	if step.Attempted || step.Probed != 0 || dials.Load() != 0 {
		t.Fatalf("empty pool step = %+v dials=%d, want no probe", step, dials.Load())
	}
	if !step.Alert {
		t.Fatalf("empty pool step = %+v, want alert", step)
	}
	alert := svc.guardianState()
	if !alert.active() || alert.retrying || !alert.nextRetry.IsZero() {
		t.Fatalf("empty pool alert = %+v, want active without a retry", alert)
	}
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Pool.Alert.Active || status.Pool.Alert.Retrying || status.Pool.Alert.NextRetryAt != "" {
		t.Fatalf("status alert = %+v, want active without a retry", status.Pool.Alert)
	}
	if status.Pool.Alert.Since != base.Format(time.RFC3339) {
		t.Fatalf("since = %q, want %s", status.Pool.Alert.Since, base.Format(time.RFC3339))
	}
}

func TestGuardianNeverActsOutsideTargetedAndProxyAll(t *testing.T) {
	base := time.Date(2026, 11, 30, 15, 0, 0, 0, time.UTC)

	t.Run("all-direct clears an existing alert", func(t *testing.T) {
		clock := newGuardianClock(base)
		records := []contract.Record{guardianRecord("x-a", 0), guardianRecord("x-b", 1)}
		health := []contract.ExitHealth{
			guardianCooling("x-a", 2, base.Add(15*time.Minute)),
			{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 10},
		}
		// x-b is healthy but the target mode starts targeted, so first build a
		// zero-usable alert with only the cooling record in play.
		svc := newGuardianService(t, clock, contract.ModeTargeted, records[:1], health[:1], nil)
		reranker := attachGuardianReranker(svc, clock)
		var dials atomic.Int64
		attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("endpoint refused")
		}, nil)

		if step := svc.guardianStep(context.Background()); !step.Alert || dials.Load() != 1 {
			t.Fatalf("targeted step = %+v dials=%d, want an alert and one attempt", step, dials.Load())
		}
		if _, err := svc.setMode(context.Background(), string(contract.ModeDirectAll)); err != nil {
			t.Fatal(err)
		}
		step := svc.guardianStep(context.Background())
		if step.Alert || step.Attempted || step.Reranked || dials.Load() != 1 {
			t.Fatalf("all-direct step = %+v dials=%d, want nothing", step, dials.Load())
		}
		if alert := svc.guardianState(); alert.active() {
			t.Fatalf("all-direct kept the alert: %+v", alert)
		}
		if got := reranker.Current(); got != "" {
			t.Fatalf("all-direct reranked to %q", got)
		}
	})

	t.Run("all-direct never reranks a usable pool", func(t *testing.T) {
		clock := newGuardianClock(base)
		health := []contract.ExitHealth{{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 10}}
		svc := newGuardianService(t, clock, contract.ModeDirectAll, []contract.Record{guardianRecord("x-b", 0)}, health, nil)
		reranker := attachGuardianReranker(svc, clock)
		var dials atomic.Int64
		attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return dialClosedPipe(ctx, network, address)
		}, nil)

		step := svc.guardianStep(context.Background())
		if step.Alert || step.Attempted || step.Reranked || dials.Load() != 0 {
			t.Fatalf("all-direct step = %+v dials=%d, want nothing", step, dials.Load())
		}
		if got := reranker.Current(); got != "" {
			t.Fatalf("all-direct reranked to %q", got)
		}
	})

	t.Run("stopped never alerts or probes", func(t *testing.T) {
		clock := newGuardianClock(base)
		cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
		svc := newGuardianService(t, clock, contract.ModeStopped, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
		reranker := attachGuardianReranker(svc, clock)
		var dials atomic.Int64
		attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return dialClosedPipe(ctx, network, address)
		}, nil)

		step := svc.guardianStep(context.Background())
		if step.Alert || step.Attempted || step.Reranked || dials.Load() != 0 {
			t.Fatalf("stopped step = %+v dials=%d, want nothing", step, dials.Load())
		}
		if alert := svc.guardianState(); alert.active() {
			t.Fatalf("stopped kept an alert: %+v", alert)
		}
		if got := reranker.Current(); got != "" {
			t.Fatalf("stopped reranked to %q", got)
		}
	})
}

func TestGuardianActiveExitFollowsSelection(t *testing.T) {
	base := time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	health := []contract.ExitHealth{
		{Exit: "x-a", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 10},
		{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 20},
	}
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0), guardianRecord("x-b", 1)}, health, nil)
	attachGuardianReranker(svc, clock)
	attachGuardianProber(t, svc, clock, nil, dialClosedPipe, nil)

	step := svc.guardianStep(context.Background())
	if !step.Reranked || step.Alert {
		t.Fatalf("step = %+v, want a rerank without an alert", step)
	}
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Pool.ActiveExit != "x-a" {
		t.Fatalf("active exit = %q, want the automatic x-a", status.Pool.ActiveExit)
	}

	if _, _, err := svc.mutateAndCommit(context.Background(), func(st *contract.State) error {
		st.SelectedExit = "x-b"
		st.PolicyVersion++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A rerank must not replace the manual pin.
	if step := svc.guardianStep(context.Background()); step.Alert {
		t.Fatalf("pinned step = %+v, want no alert", step)
	}
	status, err = svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Pool.ActiveExit != "x-b" || status.SelectedExit != "x-b" {
		t.Fatalf("pinned status = active %q selected %q, want x-b", status.Pool.ActiveExit, status.SelectedExit)
	}
}

// TestGuardianReranksOnlyOnRecoveryBootstrapOrStale keeps the periodic tick
// from re-running selection: it refreshes on the first automatic choice and
// when the automatic exit stops being usable, but not on a stable pool.
func TestGuardianReranksOnlyOnRecoveryBootstrapOrStale(t *testing.T) {
	base := time.Date(2026, 11, 30, 16, 30, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	health := []contract.ExitHealth{
		{Exit: "x-a", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 10},
		{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 20},
	}
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0), guardianRecord("x-b", 1)}, health, nil)
	reranker := attachGuardianReranker(svc, clock)
	attachGuardianProber(t, svc, clock, nil, dialClosedPipe, nil)
	ctx := context.Background()

	bootstrap := svc.guardianStep(ctx)
	if !bootstrap.Reranked || bootstrap.Alert || bootstrap.Usable != 2 {
		t.Fatalf("bootstrap step = %+v, want a rerank without an alert", bootstrap)
	}
	if got := reranker.Current(); got != "x-a" {
		t.Fatalf("bootstrap exit = %q, want x-a", got)
	}

	stable := svc.guardianStep(ctx)
	if stable.Reranked || stable.Alert {
		t.Fatalf("stable step = %+v, want no rerank and no alert", stable)
	}

	// The automatic current exit becomes cooling while another stays usable;
	// active_exit must not keep pointing at it.
	if _, _, err := svc.mutateAndCommit(ctx, func(st *contract.State) error {
		st.Health = []contract.ExitHealth{
			guardianCooling("x-a", 1, base.Add(15*time.Minute)),
			{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 20},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	stale := svc.guardianStep(ctx)
	if !stale.Reranked || stale.Alert || stale.Usable != 1 {
		t.Fatalf("stale-current step = %+v, want a rerank to the usable exit", stale)
	}
	if got := reranker.Current(); got != "x-b" {
		t.Fatalf("stale-current exit = %q, want x-b", got)
	}
	if again := svc.guardianStep(ctx); again.Reranked {
		t.Fatalf("stable step after refresh = %+v, want no rerank", again)
	}
}

// fakeEgressPool returns one downlink byte so an egress probe is a real
// success. It never dials the network.
type fakeEgressPool struct {
	calls atomic.Int64
}

func (f *fakeEgressPool) DialPool(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	f.calls.Add(1)
	client, server := net.Pipe()
	go func() {
		_ = server.SetWriteDeadline(time.Now().Add(time.Second))
		_, _ = server.Write([]byte("x"))
		_ = server.Close()
	}()
	return contract.PoolDialResult{Conn: client, Exit: req.Exit, Proof: contract.ProofConfirmed}, nil
}

func TestGuardianSidecarRecordsUseOnlyEgressTargets(t *testing.T) {
	base := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	sidecarRecord := contract.Record{
		ID: "x-hy", DedupeKey: "sha256:x-hy", Status: contract.RecordUnknown,
		Protocol: contract.ProtocolHysteria2, Server: "example.com", Port: 443,
		Security: contract.SecurityTLS,
	}
	cooling := guardianCooling("x-hy", 2, base.Add(15*time.Minute))

	t.Run("no target probes nothing", func(t *testing.T) {
		clock := newGuardianClock(base)
		svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{sidecarRecord}, []contract.ExitHealth{cooling}, nil)
		attachGuardianReranker(svc, clock)
		var dials atomic.Int64
		attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			return dialClosedPipe(ctx, network, address)
		}, nil)

		step := svc.guardianStep(context.Background())
		if step.Attempted || dials.Load() != 0 {
			t.Fatalf("sidecar without target step = %+v dials=%d, want no TCP probe", step, dials.Load())
		}
		alert := svc.guardianState()
		if !alert.active() || alert.retrying || !alert.nextRetry.IsZero() {
			t.Fatalf("sidecar without target alert = %+v, want the alert kept without a retry", alert)
		}
	})

	t.Run("configured target uses an egress probe", func(t *testing.T) {
		clock := newGuardianClock(base)
		target := "tcp://127.0.0.1:9"
		svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{sidecarRecord}, []contract.ExitHealth{cooling}, []string{target})
		attachGuardianReranker(svc, clock)
		fake := &fakeEgressPool{}
		var tcpDials atomic.Int64
		attachGuardianProber(t, svc, clock, []string{target}, func(ctx context.Context, network, address string) (net.Conn, error) {
			tcpDials.Add(1)
			return dialClosedPipe(ctx, network, address)
		}, fake)

		step := svc.guardianStep(context.Background())
		if !step.Attempted || tcpDials.Load() != 0 {
			t.Fatalf("sidecar egress step = %+v tcp_dials=%d, want an egress attempt only", step, tcpDials.Load())
		}
		if fake.calls.Load() != 1 {
			t.Fatalf("egress dials = %d, want 1", fake.calls.Load())
		}
		if step.Usable != 1 || step.Alert || !step.Reranked {
			t.Fatalf("sidecar egress step = %+v, want recovery to usable one", step)
		}
		if alert := svc.guardianState(); alert.active() {
			t.Fatalf("sidecar egress alert survived: %+v", alert)
		}
	})
}

// TestGuardianRecoveryWithTargetUsesEgressForPlainExit pins the recovery
// improvement: with a configured target, a plain exit is recovered through a
// real egress probe (which can restore healthy) instead of only an endpoint
// TCP connect.
func TestGuardianRecoveryWithTargetUsesEgressForPlainExit(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	target := "tcp://target.example.com:9"
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, []string{target})
	attachGuardianReranker(svc, clock)
	fake := &fakeEgressPool{}
	var tcpDials atomic.Int64
	attachGuardianProber(t, svc, clock, []string{target}, func(ctx context.Context, network, address string) (net.Conn, error) {
		tcpDials.Add(1)
		return dialClosedPipe(ctx, network, address)
	}, fake)

	step := svc.guardianStep(context.Background())
	if !step.Attempted || tcpDials.Load() != 0 || fake.calls.Load() != 1 {
		t.Fatalf("recovery step = %+v tcp=%d egress=%d, want egress only", step, tcpDials.Load(), fake.calls.Load())
	}
	if step.Usable != 1 || step.Alert || !step.Reranked {
		t.Fatalf("recovery step = %+v, want a usable, reranked pool", step)
	}
	counts := pool.Build(svc.Snapshot().State, clock.Now()).Counts()
	if counts.Healthy != 1 || counts.Cooling != 0 {
		t.Fatalf("recovered counts = %+v, want one healthy exit", counts)
	}
}

// TestGuardianRecoveryUsesProberTargetsNotLiveConfig pins the startup-target
// boundary: a live config change does not reach the running prober, so the
// guardian must use the prober's target set. Otherwise it builds egress probes
// the engine rejects and last-resort recovery silently no-ops until restart.
func TestGuardianRecoveryUsesProberTargetsNotLiveConfig(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, []string{"tcp://live.example.com:9"})
	attachGuardianReranker(svc, clock)
	fake := &fakeEgressPool{}
	var tcpDials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
		tcpDials.Add(1)
		return dialClosedPipe(ctx, network, address)
	}, fake)

	step := svc.guardianStep(context.Background())
	if !step.Attempted || tcpDials.Load() != 1 || fake.calls.Load() != 0 {
		t.Fatalf("recovery step = %+v tcp=%d egress=%d, want the prober's (empty) transport path",
			step, tcpDials.Load(), fake.calls.Load())
	}
	if step.Usable != 1 || step.Alert {
		t.Fatalf("recovery step = %+v, want the transport probe to restore usability", step)
	}
}

func waitGuardianAttempt(t *testing.T, attempts <-chan struct{}) {
	t.Helper()
	select {
	case <-attempts:
	case <-time.After(2 * time.Second):
		t.Fatal("guardian did not attempt recovery")
	}
}

func expectNoGuardianAttempt(t *testing.T, attempts <-chan struct{}, within time.Duration) {
	t.Helper()
	select {
	case <-attempts:
		t.Fatal("guardian attempted recovery too early")
	case <-time.After(within):
	}
}

func sendGuardianTick(t *testing.T, ticks chan time.Time, now time.Time) {
	t.Helper()
	select {
	case ticks <- now:
	case <-time.After(2 * time.Second):
		t.Fatal("probe loop did not accept a tick")
	}
}

// TestProbeLoopGuardianRunsBeforeFirstTick proves the startup step is not
// waiting for the first 30s tick and that the 60s retry cadence still applies.
func TestProbeLoopGuardianRunsBeforeFirstTick(t *testing.T) {
	base := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
	attachGuardianReranker(svc, clock)
	attempts := make(chan struct{}, 8)
	attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
		attempts <- struct{}{}
		return nil, errors.New("endpoint refused")
	}, nil)

	ticks := make(chan time.Time)
	svc.probeTicks = ticks
	svc.startProbeLoop()
	t.Cleanup(svc.stopProbeLoop)

	// No tick has been fed yet: only the startup step can have dialed.
	waitGuardianAttempt(t, attempts)
	if alert := svc.guardianState(); !alert.active() || !alert.retrying {
		t.Fatalf("startup alert = %+v, want active and retrying", alert)
	}

	// Several ticks inside the first 60s must not produce another attempt.
	sendGuardianTick(t, ticks, clock.Now())
	expectNoGuardianAttempt(t, attempts, 100*time.Millisecond)
	clock.Advance(59 * time.Second)
	sendGuardianTick(t, ticks, clock.Now())
	expectNoGuardianAttempt(t, attempts, 100*time.Millisecond)

	// The 60s boundary is due.
	clock.Advance(time.Second)
	sendGuardianTick(t, ticks, clock.Now())
	waitGuardianAttempt(t, attempts)
}

// TestProbeLoopReplenishesThinHealthySetWithEgress covers the fast path: when
// the periodic sweep is not due and no exit is fresh healthy, the loop runs a
// bounded egress batch immediately instead of waiting up to ten minutes.
func TestProbeLoopReplenishesThinHealthySetWithEgress(t *testing.T) {
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	target := "tcp://target.example.com:9"
	records := []contract.Record{guardianRecord("x-a", 0), guardianRecord("x-b", 1)}
	svc := newGuardianService(t, clock, contract.ModeTargeted, records, nil, []string{target})
	attachGuardianReranker(svc, clock)
	fake := &fakeEgressPool{}
	engine := attachGuardianProber(t, svc, clock, []string{target}, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("the fast path must use egress, not a TCP transport probe")
		return nil, nil
	}, fake)

	// Consume the periodic sweep gate before the loop starts, so the next tick
	// sees no due rotation and exercises replenish instead.
	if batch := engine.Rotate(base); len(batch) == 0 {
		t.Fatal("expected a periodic egress batch")
	}

	ticks := make(chan time.Time)
	svc.probeTicks = ticks
	svc.startProbeLoop()
	t.Cleanup(svc.stopProbeLoop)

	sendGuardianTick(t, ticks, clock.Now())
	deadline := time.Now().Add(2 * time.Second)
	for {
		snap := svc.Snapshot()
		counts := pool.Build(snap.State, clock.Now()).Counts()
		if counts.Healthy == len(records) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("replenish did not promote both exits: counts=%+v calls=%d", counts, fake.calls.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if fake.calls.Load() != int64(len(records)) {
		t.Fatalf("egress dials = %d, want one per candidate", fake.calls.Load())
	}
}

// TestProbeLoopGuardianStartupNoopOutsidePoolModes proves the startup step
// keeps the all-direct/stopped behavior: no probe, no rerank, no alert.
func TestProbeLoopGuardianStartupNoopOutsidePoolModes(t *testing.T) {
	base := time.Date(2026, 11, 30, 19, 0, 0, 0, time.UTC)

	t.Run("all-direct", func(t *testing.T) {
		clock := newGuardianClock(base)
		health := []contract.ExitHealth{{Exit: "x-b", Status: contract.HealthHealthy, Samples: 2, EWMALatencyMS: 10}}
		svc := newGuardianService(t, clock, contract.ModeDirectAll, []contract.Record{guardianRecord("x-b", 0)}, health, nil)
		reranker := attachGuardianReranker(svc, clock)
		attempts := make(chan struct{}, 8)
		attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
			attempts <- struct{}{}
			return dialClosedPipe(context.Background(), "tcp", "127.0.0.1:0")
		}, nil)

		ticks := make(chan time.Time)
		svc.probeTicks = ticks
		svc.startProbeLoop()
		sendGuardianTick(t, ticks, clock.Now())
		svc.stopProbeLoop()

		expectNoGuardianAttempt(t, attempts, 100*time.Millisecond)
		if alert := svc.guardianState(); alert.active() {
			t.Fatalf("all-direct startup alert = %+v, want inactive", alert)
		}
		if got := reranker.Current(); got != "" {
			t.Fatalf("all-direct startup reranked to %q", got)
		}
	})

	t.Run("stopped", func(t *testing.T) {
		clock := newGuardianClock(base)
		cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
		svc := newGuardianService(t, clock, contract.ModeStopped, []contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
		reranker := attachGuardianReranker(svc, clock)
		attempts := make(chan struct{}, 8)
		attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
			attempts <- struct{}{}
			return nil, errors.New("endpoint refused")
		}, nil)

		ticks := make(chan time.Time)
		svc.probeTicks = ticks
		svc.startProbeLoop()
		sendGuardianTick(t, ticks, clock.Now())
		svc.stopProbeLoop()

		expectNoGuardianAttempt(t, attempts, 100*time.Millisecond)
		if alert := svc.guardianState(); alert.active() {
			t.Fatalf("stopped startup alert = %+v, want inactive", alert)
		}
		if got := reranker.Current(); got != "" {
			t.Fatalf("stopped startup reranked to %q", got)
		}
	})
}
