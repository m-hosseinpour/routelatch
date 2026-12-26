package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/probes"
	"routelatch/internal/store"
)

func scanRecord(id string, order int) contract.Record {
	return contract.Record{
		ID: contract.RecordID(id), DedupeKey: "sha256:" + id, Status: contract.RecordUnknown,
		Order: order, Protocol: contract.ProtocolSOCKS5, Server: "127.0.0.1", Port: 1080,
		Transport: contract.TransportRaw, Security: contract.SecurityNone,
	}
}

func newScanService(t *testing.T, records []contract.Record) (*Service, *store.Store, store.Paths) {
	t.Helper()
	return newScanServiceMode(t, records, contract.ModeTargeted, false)
}

func newScanServiceMode(t *testing.T, records []contract.Record, mode contract.Mode, tunEnabled bool) (*Service, *store.Store, store.Paths) {
	t.Helper()
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Records = records
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.Probes.Targets = []string{}
		cfg.TunEnabled = tunEnabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)
	byID := make(map[contract.ExitID]contract.Record, len(records))
	for _, rec := range records {
		byID[contract.ExitID(rec.ID)] = rec
	}
	engine := probes.NewEngine(probes.Options{
		Record:     func(id contract.ExitID) (contract.Record, bool) { rec, ok := byID[id]; return rec, ok },
		AllRecords: func() []contract.Record { return records },
		Mode:       func() contract.Mode { return mode },
		Clock:      time.Now,
		Dial: func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			_ = server.Close()
			return client, nil
		},
	})
	svc.prober = engine
	t.Cleanup(engine.Close)
	return svc, st, paths
}

func TestPoolScanRunsInEveryModeAndTunPreference(t *testing.T) {
	modes := []contract.Mode{contract.ModeTargeted, contract.ModeProxyAll, contract.ModeDirectAll}
	for _, mode := range modes {
		for _, tun := range []bool{false, true} {
			name := string(mode)
			if tun {
				name += "/tun-on"
			} else {
				name += "/tun-off"
			}
			t.Run(name, func(t *testing.T) {
				svc, st, _ := newScanServiceMode(t, []contract.Record{scanRecord("x-a", 0)}, mode, tun)
				data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
				if err != nil {
					t.Fatalf("pool.scan in %s: %v", mode, err)
				}
				if data.Tested != 1 || data.Total != 1 || data.Next != -1 || len(data.Results) != 1 {
					t.Fatalf("scan in %s = %+v, want one tested exit and completion", mode, data)
				}
				if data.Results[0].Outcome == contract.OutcomeCanceled {
					t.Fatalf("scan in %s reported a canceled probe: %+v", mode, data.Results[0])
				}
				after, err := st.Load(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if len(after.State.Health) != 1 {
					t.Fatalf("scan in %s wrote %d health rows, want one: the probe did not run", mode, len(after.State.Health))
				}
			})
		}
	}
}

func TestPoolScanCursorAndLimitPaging(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, _, _ := newScanService(t, records)
	ctx := context.Background()

	first, err := svc.Handle(ctx, Request{Op: OpPoolScan, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	page := first.(PoolScanData)
	if page.Tested != 2 || page.Total != 3 || page.Next != 2 || !page.Truncated || len(page.Results) != 2 {
		t.Fatalf("first page = %+v, want tested 2 total 3 next 2 truncated", page)
	}
	if page.Results[0].Exit != "x-a" || page.Results[1].Exit != "x-b" {
		t.Fatalf("first page order = %+v", page.Results)
	}

	second, err := svc.Handle(ctx, Request{Op: OpPoolScan, Offset: page.Next, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	last := second.(PoolScanData)
	if last.Tested != 1 || last.Total != 3 || last.Next != -1 || last.Truncated || len(last.Results) != 1 {
		t.Fatalf("second page = %+v, want tested 1 next -1 not truncated", last)
	}
	if last.Results[0].Exit != "x-c" {
		t.Fatalf("second page exit = %s, want x-c", last.Results[0].Exit)
	}

	// A cursor at or past the end is a completed scan, not an error.
	after, err := svc.Handle(ctx, Request{Op: OpPoolScan, Offset: 99})
	if err != nil {
		t.Fatal(err)
	}
	if done := after.(PoolScanData); done.Tested != 0 || done.Next != -1 || done.Truncated {
		t.Fatalf("past-end scan = %+v, want a completed empty page", done)
	}
}

// TestPoolScanCursorSurvivesRecordSetMutation proves the stable cursor is not
// a positional index into the dialable slice: removing the first record between
// pages must not skip the next remaining exit.
func TestPoolScanCursorSurvivesRecordSetMutation(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, st, _ := newScanService(t, records)

	first, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if first.Tested != 1 || first.Total != 3 || first.NextCursor == "" || len(first.Results) != 1 || first.Results[0].Exit != "x-a" {
		t.Fatalf("first scan page = %+v, want x-a and continuation cursor", first)
	}
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Records = state.Records[1:]
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&snap)

	second, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if second.Tested != 2 || second.Total != 2 || second.NextCursor != "" || second.Next != -1 ||
		len(second.Results) != 2 || second.Results[0].Exit != "x-b" || second.Results[1].Exit != "x-c" {
		t.Fatalf("second scan page after removing x-a = %+v, want x-b and x-c without skipping", second)
	}
}

// TestPoolScanTransportErrorStillAttemptsAllEgressTargets keeps the check
// honest: configured targets are attempted even when the endpoint transport
// probe failed, so the exit is not counted as fully checked with targets skipped.
func TestPoolScanTransportErrorStillAttemptsAllEgressTargets(t *testing.T) {
	records := []contract.Record{scanRecord("x-socks", 0)}
	targets := []string{"a.example.com:443", "b.example.com:443"}
	var seen []string
	svc := newPoolScanServiceWithDial(t, records, targets,
		func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			seen = append(seen, req.Destination.Host)
			return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
		},
		func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})

	data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
	if err != nil {
		t.Fatal(err)
	}
	if data.Tested != 1 || data.Total != 1 || data.Next != -1 || data.NextCursor != "" || len(data.Results) != 3 {
		t.Fatalf("scan = %+v, want one exit, three probe rows and completion", data)
	}
	if len(seen) != 2 || seen[0] != "a.example.com" || seen[1] != "b.example.com" {
		t.Fatalf("egress targets attempted = %v, want both configured targets", seen)
	}
}

// TestPoolScanStopsBeforeBoundaryExitWhenBudgetCannotCoverTargets keeps a
// budget cutoff from advancing past an exit whose configured targets were not
// all attempted; a fresh request resumes at that exit.
func TestPoolScanStopsBeforeBoundaryExitWhenBudgetCannotCoverTargets(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)}
	targets := []string{"a.example.com:443"}
	egressCalls := 0
	svc := newPoolScanServiceWithDial(t, records, targets,
		func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			egressCalls++
			if egressCalls == 1 {
				time.Sleep(1200 * time.Millisecond)
			}
			return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
		}, nil)

	reserve := (contract.ProbeTimeout+2*time.Second)*2 + time.Second
	page, err := svc.poolScanWithBudget(context.Background(), Request{Op: OpPoolScan}, reserve+time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if page.Tested != 1 || page.Total != 2 || page.NextCursor == "" || page.Next <= 0 || !page.Truncated {
		t.Fatalf("boundary page = %+v, want only x-a tested and a cursor at x-b", page)
	}
	if len(page.Results) != 2 {
		t.Fatalf("boundary page rows = %+v, want transport and egress for x-a only", page.Results)
	}
	if page.Results[0].Exit != "x-a" || page.Results[1].Exit != "x-a" {
		t.Fatalf("boundary rows = %+v, want no row from x-b", page.Results)
	}
	resumed, err := svc.poolScanWithBudget(context.Background(), Request{Op: OpPoolScan, Cursor: page.NextCursor}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Tested != 1 || resumed.Total != 2 || resumed.Next != -1 || resumed.NextCursor != "" || resumed.Truncated {
		t.Fatalf("resumed boundary scan = %+v, want x-b tested and completion", resumed)
	}
	if len(resumed.Results) != 2 || resumed.Results[0].Exit != "x-b" || resumed.Results[1].Exit != "x-b" {
		t.Fatalf("resumed rows = %+v, want transport and egress for x-b", resumed.Results)
	}
}

// TestPoolScanMidExitCancelRollsBackPartialRows keeps a mid-exit cancellation
// on the first target, the last target, or the transport probe itself from
// counting a partial exit or leaving rows/measurements for a resume to repeat.
func TestPoolScanMidExitCancelRollsBackPartialRows(t *testing.T) {
	record := scanRecord("x-socks", 0)
	cases := []struct {
		name      string
		targets   []string
		poolFn    func(context.Context, context.CancelFunc, contract.PoolDialRequest) (contract.PoolDialResult, error)
		dialFn    func(context.Context, context.CancelFunc) (net.Conn, error)
		wantCalls func(poolCalls, dialCalls int) bool
	}{
		{
			name:    "first-target-canceled",
			targets: []string{"a.example.com:443", "b.example.com:443"},
			poolFn: func(_ context.Context, cancel context.CancelFunc, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
				cancel()
				return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
			},
			wantCalls: func(poolCalls, _ int) bool { return poolCalls == 1 },
		},
		{
			name:    "last-target-canceled",
			targets: []string{"a.example.com:443"},
			poolFn: func(ctx context.Context, cancel context.CancelFunc, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
				cancel()
				return contract.PoolDialResult{}, ctx.Err()
			},
			wantCalls: func(poolCalls, _ int) bool { return poolCalls == 1 },
		},
		{
			name: "transport-probe-canceled",
			dialFn: func(ctx context.Context, cancel context.CancelFunc) (net.Conn, error) {
				cancel()
				return nil, ctx.Err()
			},
			wantCalls: func(poolCalls, dialCalls int) bool { return poolCalls == 0 && dialCalls == 1 },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			poolCalls, dialCalls := 0, 0
			var poolFn func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)
			if tc.poolFn != nil {
				poolFn = func(reqCtx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
					poolCalls++
					return tc.poolFn(reqCtx, cancel, req)
				}
			}
			var dialFn func(context.Context, string, string) (net.Conn, error)
			if tc.dialFn != nil {
				dialFn = func(reqCtx context.Context, network, address string) (net.Conn, error) {
					dialCalls++
					return tc.dialFn(reqCtx, cancel)
				}
			}
			svc := newPoolScanServiceWithDial(t, []contract.Record{record}, tc.targets, poolFn, dialFn)
			page, err := svc.poolScanWithBudget(ctx, Request{Op: OpPoolScan}, 3*time.Minute)
			if err == nil {
				t.Fatalf("canceled scan returned no error, data = %+v", page)
			}
			if page.Tested != 0 || len(page.Results) != 0 {
				t.Fatalf("canceled scan page = %+v, want rollback before x-socks completes", page)
			}
			if !tc.wantCalls(poolCalls, dialCalls) {
				t.Fatalf("calls pool=%d dial=%d do not match the canceled probe case", poolCalls, dialCalls)
			}
			after, loadErr := svc.store.Load(context.Background())
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			if len(after.State.Health) != 0 {
				t.Fatalf("canceled mid-exit scan persisted health: %+v", after.State.Health)
			}
		})
	}
}

// TestPoolScanRejectsTooManyConfiguredTargets fails clearly instead of looping
// forever when one exit's worst-case probe set cannot fit in a slice budget.
func TestPoolScanRejectsTooManyConfiguredTargets(t *testing.T) {
	targets := make([]string, 21)
	for i := range targets {
		targets[i] = fmt.Sprintf("target-%02d.example.com:443", i)
	}
	svc := newPoolScanService(t, []contract.Record{scanRecord("x-socks", 0)}, targets, nil)

	_, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage ||
		!strings.Contains(opErr.Message, "21 configured egress targets") {
		t.Fatalf("scan error = %v, want clear configuration usage error", err)
	}
}

// cutContext lets a scan test cancel the slice's probe context while keeping
// the caller context usable for the final state commit, so the rollback and
// cursor of a mid-probe budget cut can be checked on a committed page.
type cutContext struct {
	base context.Context
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func newCutContext() *cutContext {
	return &cutContext{base: context.Background(), done: make(chan struct{})}
}

func (c *cutContext) Deadline() (time.Time, bool) { return c.base.Deadline() }
func (c *cutContext) Done() <-chan struct{}       { return c.done }
func (c *cutContext) Value(key any) any           { return c.base.Value(key) }
func (c *cutContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
func (c *cutContext) cancel() {
	c.mu.Lock()
	c.err = context.Canceled
	c.mu.Unlock()
	close(c.done)
}
func (c *cutContext) resetErr() {
	c.mu.Lock()
	c.err = nil
	c.mu.Unlock()
}

// TestPoolScanMidProbeBudgetCutRollsBackPartialRowsCommitsEarlierEvidence
// keeps the caller context valid while the slice probe context is cut inside
// an exit: the earlier exit commits, the interrupted exit leaves no rows or
// health, and the returned cursor resumes at that exit.
func TestPoolScanMidProbeBudgetCutRollsBackPartialRowsCommitsEarlierEvidence(t *testing.T) {
	records := []contract.Record{scanSidecarRecord("x-a", 0), scanSidecarRecord("x-b", 1)}
	cutCtx := newCutContext()
	calls := 0
	poolFn := func(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
		calls++
		switch calls {
		case 1:
			return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
		case 2:
			cutCtx.cancel()
			<-ctx.Done()
			cutCtx.resetErr()
			return contract.PoolDialResult{}, ctx.Err()
		default:
			return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
		}
	}
	svc := newPoolScanService(t, records, []string{"a.example.com:443"}, poolFn)

	page, err := svc.poolScanWithBudget(cutCtx, Request{Op: OpPoolScan}, time.Hour)
	if err != nil {
		t.Fatalf("budget-cut scan returned error: %v", err)
	}
	if page.Tested != 1 || len(page.Results) != 1 || !page.Truncated || page.NextCursor == "" {
		t.Fatalf("budget-cut scan = %+v, want x-a committed, x-b pending, truncated", page)
	}
	if page.Results[0].Exit != "x-a" || page.Results[0].Outcome != contract.OutcomeSuccess {
		t.Fatalf("committed row = %+v, want x-a success", page.Results[0])
	}
	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byExit := map[contract.ExitID]contract.ExitHealth{}
	for _, h := range after.State.Health {
		byExit[h.Exit] = h
	}
	if h := byExit["x-a"]; h.LastEgressSuccessAt.IsZero() {
		t.Fatalf("x-a health = %+v, want the completed egress evidence committed", h)
	}
	if h, ok := byExit["x-b"]; ok {
		t.Fatalf("x-b health = %+v, want no evidence from the budget-cut exit", h)
	}

	resumed, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan, Cursor: page.NextCursor})
	if err != nil {
		t.Fatalf("resume from cursor %q: %v", page.NextCursor, err)
	}
	if resumed.Tested != 1 || len(resumed.Results) != 1 || resumed.Truncated || resumed.NextCursor != "" {
		t.Fatalf("resumed scan = %+v, want completed x-b", resumed)
	}
	if resumed.Results[0].Exit != "x-b" || resumed.Results[0].Outcome != contract.OutcomeSuccess {
		t.Fatalf("resumed row = %+v, want x-b success", resumed.Results[0])
	}
	after, err = svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byExit = map[contract.ExitID]contract.ExitHealth{}
	for _, h := range after.State.Health {
		byExit[h.Exit] = h
	}
	if h := byExit["x-b"]; h.LastEgressSuccessAt.IsZero() {
		t.Fatalf("x-b health = %+v, want the resumed egress evidence committed", h)
	}
}

func TestPoolScanAppliesHealthInOneMutation(t *testing.T) {
	now := time.Now().UTC()
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, st, _ := newScanService(t, records)
	// Seed a live cooldown that a successful endpoint probe must clear.
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Health = []contract.ExitHealth{{
			Exit: "x-a", Status: contract.HealthCooling,
			CooldownUntil: now.Add(time.Hour), LastFailureKind: contract.Timeout,
			ConsecutiveFailures: 2,
		}}
		state.Records[0].Status = contract.RecordCooling
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Refresh the snapshot after the seed so poolScan builds from it.
	seeded, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&seeded)

	data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if data.Tested != 2 || data.Next != 2 || !data.Truncated {
		t.Fatalf("scan = %+v, want two exits and a cursor", data)
	}

	after, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byExit := map[contract.ExitID]contract.ExitHealth{}
	for _, h := range after.State.Health {
		byExit[h.Exit] = h
	}
	if len(after.State.Health) != 2 {
		t.Fatalf("health rows = %d, want one per scanned exit (single mutation)", len(after.State.Health))
	}
	for _, exit := range []contract.ExitID{"x-a", "x-b"} {
		h, ok := byExit[exit]
		if !ok || h.TransportSuccessAt.IsZero() {
			t.Fatalf("health for %s = %+v, want endpoint evidence after the scan", exit, h)
		}
		if h.Status != contract.HealthUnknown || !h.CooldownUntil.IsZero() || h.ConsecutiveFailures != 0 {
			t.Fatalf("health for %s = %+v, want unknown with the cooldown cleared", exit, h)
		}
	}
	if _, ok := byExit["x-c"]; ok {
		t.Fatal("an unscanned exit gained health evidence")
	}
	for _, rec := range after.State.Records {
		if rec.Status != contract.RecordUnknown {
			t.Fatalf("record %s status = %s, want unknown (endpoint is not egress proof)", rec.ID, rec.Status)
		}
	}
}

func TestPoolScanBudgetCutoffReportsTruncationAndCursor(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, _, _ := newScanService(t, records)

	// A zero budget expires before the first probe, exactly like the real
	// budget expiring mid-scan: the caller gets a cursor instead of a hang.
	page, err := svc.poolScanWithBudget(context.Background(), Request{Op: OpPoolScan}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Tested != 0 || page.Total != 3 || page.Next != 0 || !page.Truncated {
		t.Fatalf("budget cutoff = %+v, want tested 0 total 3 next 0 truncated", page)
	}

	// The cursor resumes the scan from the same record.
	resumed, err := svc.poolScanWithBudget(context.Background(), Request{Op: OpPoolScan, Offset: page.Next}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Tested != 3 || resumed.Next != -1 || resumed.Truncated {
		t.Fatalf("resumed scan = %+v, want every exit and completion", resumed)
	}
}

func TestPoolScanAndDesktopClearAreRegisteredOps(t *testing.T) {
	cases := []struct {
		op      string
		command string
		timeout time.Duration
	}{
		{OpPoolScan, "pool real-delay", 10 * time.Minute},
		{OpDesktopClear, "desktop proxy clear", 30 * time.Second},
	}
	for _, tc := range cases {
		if got := CommandName(tc.op); got != tc.command {
			t.Errorf("CommandName(%s) = %q, want %q", tc.op, got, tc.command)
		}
		if got := requestTimeout(Request{Op: tc.op}); got != tc.timeout {
			t.Errorf("requestTimeout(%s) = %v, want %v", tc.op, got, tc.timeout)
		}
	}

	svc, _, _ := newScanService(t, []contract.Record{scanRecord("x-a", 0)})
	raw, err := svc.Handle(context.Background(), Request{Op: OpPoolScan})
	if err != nil {
		t.Fatalf("Handle(%s): %v", OpPoolScan, err)
	}
	if data, ok := raw.(PoolScanData); !ok || data.Total != 1 || data.Tested != 1 {
		t.Fatalf("Handle(%s) = %#v, want a completed one-exit scan", OpPoolScan, raw)
	}
}
