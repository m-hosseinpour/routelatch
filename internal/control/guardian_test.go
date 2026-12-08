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
	// Transport success restores usability but cannot make the exit healthy
	// (D36), so D70 keeps the lighter alert active with a new reason.
	clock.Advance(30 * time.Second)
	third := svc.guardianStep(ctx)
	if !third.Attempted || dials.Load() != 2 {
		t.Fatalf("step at 60s = %+v dials=%d, want the second attempt", third, dials.Load())
	}
	if third.Usable != 1 || third.Healthy != 0 || !third.Alert || !third.Reranked ||
		third.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("step at 60s = %+v, want usable=1, no healthy, alert and rerank", third)
	}
	if alert := svc.guardianState(); !alert.active() {
		t.Fatalf("light alert = %+v, want an active no-healthy episode", alert)
	}
	if got := reranker.Current(); got != "x-a" {
		t.Fatalf("automatic exit = %q, want x-a", got)
	}

	// A real egress proof is the only thing that ends the D70 episode.
	if _, _, err := svc.mutateAndCommit(ctx, func(st *contract.State) error {
		st.Health = []contract.ExitHealth{{Exit: "x-a", Status: contract.HealthHealthy, Samples: 1, EWMALatencyMS: 5}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	recovered := svc.guardianStep(ctx)
	if recovered.Alert || recovered.Healthy != 1 || recovered.Reason != "" {
		t.Fatalf("healthy recovery step = %+v, want no alert", recovered)
	}
	if alert := svc.guardianState(); alert.active() {
		t.Fatalf("alert survived healthy recovery: %+v", alert)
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
	if status.Pool.Usable != 1 || status.Pool.Healthy != 1 || status.Pool.ActiveExit != "x-a" {
		t.Fatalf("status pool = %+v, want usable 1, healthy 1 and active exit x-a", status.Pool)
	}
	if status.Pool.Alert.Active || status.Pool.Alert.Retrying || status.Pool.Alert.Since != "" || status.Pool.Alert.NextRetryAt != "" ||
		status.Pool.Alert.Reason != "" {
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
	if step.Usable != 1 || !step.Alert || step.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("recovery step = %+v, want usability and the D70 no-healthy alert", step)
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

// TestGuardianNoHealthyTriggersBoundedSweepWithoutSelection covers D70/B: a
// usable pool with zero proven exits gets the same bounded guardian sweep, and
// that sweep never rewrites the selection or the policy version.
func TestGuardianNoHealthyTriggersBoundedSweepWithoutSelection(t *testing.T) {
	base := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	target := "tcp://target.example.com:9"
	records := []contract.Record{guardianRecord("x-a", 0), guardianRecord("x-b", 1)}
	svc := newGuardianService(t, clock, contract.ModeTargeted, records, nil, []string{target})
	reranker := attachGuardianReranker(svc, clock)
	fake := &fakeEgressPool{}
	attachGuardianProber(t, svc, clock, []string{target}, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("a configured target must use egress, not a TCP transport probe")
		return nil, nil
	}, fake)

	before := svc.Snapshot()
	step := svc.guardianStep(context.Background())
	if !step.Attempted || step.Probed != len(records) {
		t.Fatalf("no-healthy step = %+v, want one bounded sweep", step)
	}
	if step.Usable != 2 || step.Healthy != 2 || step.Alert || step.Reranked {
		t.Fatalf("no-healthy step = %+v, want a healthy pool without a rerank", step)
	}
	if calls := fake.calls.Load(); calls != int64(len(records)) {
		t.Fatalf("egress dials = %d, want %d", calls, len(records))
	}
	if got := reranker.Current(); got != "" {
		t.Fatalf("D70 sweep selected %q without a manual decision", got)
	}
	after := svc.Snapshot()
	if after.State.PolicyVersion != before.State.PolicyVersion || after.State.Mode != before.State.Mode {
		t.Fatalf("D70 sweep changed policy/mode: before=%d/%s after=%d/%s",
			before.State.PolicyVersion, before.State.Mode, after.State.PolicyVersion, after.State.Mode)
	}
}

// TestGuardianNoHealthyAlertIsOneStableEpisode covers D70/A: with a usable but
// unprobeable exit the alert is active, carries the fixed no-healthy reason,
// promises no retry it cannot make, and does not restart its episode on a tick.
func TestGuardianNoHealthyAlertIsOneStableEpisode(t *testing.T) {
	base := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	sidecar := contract.Record{
		ID: "x-hy", DedupeKey: "sha256:x-hy", Status: contract.RecordUnknown,
		Protocol: contract.ProtocolHysteria2, Server: "example.com", Port: 443,
		Security: contract.SecurityTLS,
	}
	for _, tc := range []struct {
		mode  contract.Mode
		alert bool
	}{
		{contract.ModeTargeted, true},
		{contract.ModeProxyAll, true},
		{contract.ModeDirectAll, false},
		{contract.ModeStopped, false},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			clock := newGuardianClock(base)
			svc := newGuardianService(t, clock, tc.mode, []contract.Record{sidecar}, nil, nil)
			attachGuardianReranker(svc, clock)
			attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("an unprobeable sidecar without a target must not dial")
				return nil, nil
			}, nil)

			step := svc.guardianStep(context.Background())
			if tc.alert && (step.Usable != 1 || step.Healthy != 0) {
				t.Fatalf("step = %+v, want usable 1 healthy 0", step)
			}
			if step.Alert != tc.alert {
				t.Fatalf("step = %+v, alert=%t want %t", step, step.Alert, tc.alert)
			}
			if tc.alert {
				if step.Attempted || step.Reason != contract.PoolAlertNoHealthy {
					t.Fatalf("step = %+v, want no attempt and the no-healthy reason", step)
				}
				status, err := svc.status(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if !status.Pool.Alert.Active || status.Pool.Alert.Reason != contract.PoolAlertNoHealthy ||
					status.Pool.Alert.Retrying || status.Pool.Alert.NextRetryAt != "" {
					t.Fatalf("status alert = %+v, want active no-healthy without retry", status.Pool.Alert)
				}
				if status.Pool.Alert.Since != base.Format(time.RFC3339) {
					t.Fatalf("since = %q, want %s", status.Pool.Alert.Since, base.Format(time.RFC3339))
				}
				if status.Pool.UsableCount != 1 || status.Pool.HealthyCount != 0 {
					t.Fatalf("additive counts = %d/%d, want 1/0", status.Pool.UsableCount, status.Pool.HealthyCount)
				}
				clock.Advance(30 * time.Second)
				again := svc.guardianStep(context.Background())
				if !again.Alert || again.Reason != contract.PoolAlertNoHealthy || again.Attempted {
					t.Fatalf("second step = %+v, want the same episode without an attempt", again)
				}
				if alert := svc.guardianState(); alert.since != base {
					t.Fatalf("episode since = %s, want stable %s", alert.since, base)
				}
			} else if alert := svc.guardianState(); alert.active() {
				t.Fatalf("%s kept an alert: %+v", tc.mode, alert)
			}
		})
	}
}

// TestGuardianStartupNoHealthyArmsWithoutProbe pins the startup boundary: the
// D70 alert is visible immediately, but its sweep waits for the regular tick so
// a restart does not rewrite committed health before it serves a request.
func TestGuardianStartupNoHealthyArmsWithoutProbe(t *testing.T) {
	base := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	target := "tcp://target.example.com:9"
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0)}, nil, []string{target})
	fake := &fakeEgressPool{}
	attachGuardianProber(t, svc, clock, []string{target}, dialClosedPipe, fake)

	startup := svc.guardianStepStartup(context.Background())
	if !startup.Alert || !startup.Retrying || startup.Attempted || startup.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("startup step = %+v, want an armed retry without an attempt", startup)
	}
	if fake.calls.Load() != 0 {
		t.Fatalf("startup dialed %d times, want none", fake.calls.Load())
	}
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Pool.Alert.NextRetryAt == "" {
		t.Fatalf("startup alert omitted the scheduled retry: %+v", status.Pool.Alert)
	}
	next := svc.guardianStep(context.Background())
	if !next.Attempted || next.Healthy != 1 || next.Alert {
		t.Fatalf("first attempt = %+v, want the bounded sweep to recover", next)
	}
}

// TestGuardianNoHealthyWithoutTargetDoesNotPromiseRetry covers the honest
// boundary: a TCP transport probe cannot create healthy proof, so the light
// alert keeps the "configure a probe target" text, promises no retry and does
// not replace normal rotation with a 60-second sweep.
func TestGuardianNoHealthyWithoutTargetDoesNotPromiseRetry(t *testing.T) {
	base := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0)}, nil, nil)
	var dials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return dialClosedPipe(context.Background(), "tcp", "127.0.0.1:0")
	}, nil)

	step := svc.guardianStep(context.Background())
	if !step.Alert || step.Retrying || step.Attempted || step.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("step = %+v, want an alert without a promised retry", step)
	}
	if dials.Load() != 0 {
		t.Fatalf("guardian dialed %d times without an egress target", dials.Load())
	}
	status, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Pool.Alert.Retrying || status.Pool.Alert.NextRetryAt != "" {
		t.Fatalf("status alert = %+v, want no retry without a target", status.Pool.Alert)
	}
}

// TestGuardianTargetlessRecoveryDoesNotPromiseRetry covers the recovery path
// for a targetless pool: a transport probe can restore usability after a
// zero-usable attempt, but it cannot produce the egress proof the light alert
// waits for, so the episode must not claim a 60-second sweep.
func TestGuardianTargetlessRecoveryDoesNotPromiseRetry(t *testing.T) {
	base := time.Date(2026, 12, 8, 4, 30, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
	attachGuardianReranker(svc, clock)

	var dials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(ctx context.Context, network, address string) (net.Conn, error) {
		if dials.Add(1) == 1 {
			return nil, errors.New("endpoint refused")
		}
		return dialClosedPipe(ctx, network, address)
	}, nil)
	ctx := context.Background()

	first := svc.guardianStep(ctx)
	if first.Usable != 0 || !first.Alert || !first.Retrying {
		t.Fatalf("first step = %+v, want a zero-usable retrying alert", first)
	}
	clock.Advance(guardianRetryInterval)
	second := svc.guardianStep(ctx)
	if !second.Attempted || second.Usable != 1 || second.Healthy != 0 ||
		!second.Alert || second.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("second step = %+v, want one transport recovery to usable without healthy", second)
	}
	if second.Retrying {
		t.Fatalf("second step = %+v, promised a retry a targetless pool cannot make", second)
	}
	alert := svc.guardianState()
	if !alert.active() || alert.retrying || !alert.nextRetry.IsZero() {
		t.Fatalf("alert = %+v, want active with no retry after targetless recovery", alert)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Pool.Alert.Active || status.Pool.Alert.Reason != contract.PoolAlertNoHealthy ||
		status.Pool.Alert.Retrying || status.Pool.Alert.NextRetryAt != "" {
		t.Fatalf("status alert = %+v, want active no-healthy with no retry", status.Pool.Alert)
	}
}

// TestGuardianManualRecoveryBetweenTicksReranksOnce covers the D48 selection
// refresh when a manual pool test/diagnose restores usability between ticks
// while healthy stays zero and no target exists. The episode and its alert stay
// unchanged; the documented refresh runs once, not on every later tick.
func TestGuardianManualRecoveryBetweenTicksReranksOnce(t *testing.T) {
	base := time.Date(2026, 12, 8, 4, 45, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	cooling := guardianCooling("x-a", 2, base.Add(15*time.Minute))
	svc := newGuardianService(t, clock, contract.ModeTargeted,
		[]contract.Record{guardianRecord("x-a", 0)}, []contract.ExitHealth{cooling}, nil)
	reranker := attachGuardianReranker(svc, clock)

	var dials atomic.Int64
	attachGuardianProber(t, svc, clock, nil, func(context.Context, string, string) (net.Conn, error) {
		dials.Add(1)
		return nil, errors.New("endpoint refused")
	}, nil)
	ctx := context.Background()

	first := svc.guardianStep(ctx)
	if first.Usable != 0 || !first.Alert || !svc.guardianState().zeroUsable {
		t.Fatalf("first step = %+v, want the zero-usable episode to remember its condition", first)
	}
	if got := reranker.Current(); got != "" {
		t.Fatalf("zero-usable pool selected %q without a recovery", got)
	}
	before := dials.Load()

	// A manual pool test/diagnose between ticks restores usability without an
	// egress proof (healthy remains zero).
	if _, _, err := svc.mutateAndCommit(ctx, func(st *contract.State) error {
		st.Health = []contract.ExitHealth{{Exit: "x-a", Status: contract.HealthUnknown}}
		st.Records[0].Status = contract.RecordUnknown
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(30 * time.Second)
	step := svc.guardianStep(ctx)
	if !step.Alert || step.Reason != contract.PoolAlertNoHealthy ||
		step.Usable != 1 || step.Healthy != 0 || step.Attempted {
		t.Fatalf("manual-recovery step = %+v, want the unchanged no-healthy alert", step)
	}
	if !step.Reranked || step.Retrying {
		t.Fatalf("manual-recovery step = %+v, want one D48 rerank without a retry", step)
	}
	if got := reranker.Current(); got != "x-a" {
		t.Fatalf("manual recovery selected %q, want x-a", got)
	}
	if got := dials.Load(); got != before {
		t.Fatalf("manual-recovery tick dialed %d extra times", got-before)
	}
	alert := svc.guardianState()
	if !alert.active() || alert.since != base {
		t.Fatalf("alert = %+v, want the same episode since %s", alert, base)
	}

	clock.Advance(30 * time.Second)
	again := svc.guardianStep(ctx)
	if again.Reranked || !again.Alert || again.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("later step = %+v, want the same alert without a second rerank", again)
	}
	if got := reranker.Current(); got != "x-a" {
		t.Fatalf("later tick changed selection to %q", got)
	}
}

// TestGuardianLightEpisodeSurvivesReasonChangeAndModeClear pins the one-episode
// rule in both directions: no-healthy to no-usable keeps the same since, and
// leaving an alerting mode clears the light episode without a recovery claim.
func TestGuardianLightEpisodeSurvivesReasonChangeAndModeClear(t *testing.T) {
	base := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)
	clock := newGuardianClock(base)
	sidecar := contract.Record{
		ID: "x-hy", DedupeKey: "sha256:x-hy", Status: contract.RecordUnknown,
		Protocol: contract.ProtocolHysteria2, Server: "example.com", Port: 443,
		Security: contract.SecurityTLS,
	}
	svc := newGuardianService(t, clock, contract.ModeTargeted, []contract.Record{sidecar}, nil, nil)
	attachGuardianProber(t, svc, clock, nil, dialClosedPipe, nil)

	if step := svc.guardianStep(context.Background()); !step.Alert || step.Reason != contract.PoolAlertNoHealthy {
		t.Fatalf("first step = %+v, want a no-healthy alert", step)
	}
	clock.Advance(30 * time.Second)
	if _, _, err := svc.mutateAndCommit(context.Background(), func(st *contract.State) error {
		st.Health = []contract.ExitHealth{guardianCooling("x-hy", 2, base.Add(15*time.Minute))}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	step := svc.guardianStep(context.Background())
	if !step.Alert || step.Reason != contract.PoolAlertNoUsable || step.Usable != 0 {
		t.Fatalf("reason-change step = %+v, want the stronger no-usable reason", step)
	}
	if alert := svc.guardianState(); alert.since != base {
		t.Fatalf("episode since = %s, want %s", alert.since, base)
	}
	if _, err := svc.setMode(context.Background(), string(contract.ModeDirectAll)); err != nil {
		t.Fatal(err)
	}
	cleared := svc.guardianStep(context.Background())
	if cleared.Alert || cleared.Attempted {
		t.Fatalf("all-direct step = %+v, want no alert or probe", cleared)
	}
	if alert := svc.guardianState(); alert.active() {
		t.Fatalf("all-direct kept the light episode: %+v", alert)
	}
}
