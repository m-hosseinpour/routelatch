package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// TestPoolTestDefaultsToEveryUsableExitAndHonorsLimit pins the batch contract:
// no --limit tests every usable exit, while --limit N takes the first N exits
// in stable pool order and returns a cursor into the same stable record order.
func TestPoolTestDefaultsToEveryUsableExitAndHonorsLimit(t *testing.T) {
	records := make([]contract.Record, 25)
	for i := range records {
		// The ids sort opposite to the stored order, so an implementation that
		// sorts by id instead of by the stable pool order cannot pass.
		records[i] = scanRecord(fmt.Sprintf("x-%02d", len(records)-1-i), i)
	}
	svc, _, _ := newScanService(t, records)
	ctx := context.Background()

	all, err := svc.poolTest(ctx, Request{Op: OpPoolTest})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Results) != len(records) {
		t.Fatalf("default batch = %d results, want all %d usable exits", len(all.Results), len(records))
	}
	if all.Results[0].Exit != "x-24" || all.Results[len(all.Results)-1].Exit != "x-00" {
		t.Fatalf("default batch order = %s..%s, want the stable pool order",
			all.Results[0].Exit, all.Results[len(all.Results)-1].Exit)
	}
	if all.NextCursor != "" {
		t.Fatalf("completed default batch next_cursor = %q, want empty", all.NextCursor)
	}
	if all.Truncated {
		t.Fatal("a completed default batch reported truncated")
	}

	limited, err := svc.poolTest(ctx, Request{Op: OpPoolTest, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.Results) != 3 {
		t.Fatalf("--limit 3 batch = %d results, want 3", len(limited.Results))
	}
	for i, row := range limited.Results {
		if want := contract.ExitID(fmt.Sprintf("x-%02d", len(records)-1-i)); row.Exit != want {
			t.Fatalf("--limit row %d = %s, want %s", i, row.Exit, want)
		}
	}
	if limited.NextCursor == "" {
		t.Fatal("--limit 3 batch has no continuation cursor")
	}
	if limited.Truncated {
		t.Fatal("a caller-requested limit reported truncated")
	}
}

// TestPoolTestCursorCoversEveryExitOnce walks the stable record cursor across
// small pages and verifies every usable exit is tested exactly once with no
// caller-visible truncation.
func TestPoolTestCursorCoversEveryExitOnce(t *testing.T) {
	records := make([]contract.Record, 10)
	for i := range records {
		records[i] = scanRecord(fmt.Sprintf("x-%02d", len(records)-1-i), i)
	}
	svc, _, _ := newScanService(t, records)
	ctx := context.Background()

	var seen []contract.ExitID
	cursor := ""
	seenCursors := map[string]bool{"": true}
	for pageNo := 0; pageNo < 10; pageNo++ {
		page, err := svc.poolTest(ctx, Request{Op: OpPoolTest, Cursor: cursor, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		if page.Truncated {
			t.Fatalf("page %d at cursor %q unexpectedly truncated: %+v", pageNo, cursor, page)
		}
		for _, row := range page.Results {
			seen = append(seen, row.Exit)
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor || seenCursors[page.NextCursor] {
			t.Fatalf("page %d cursor did not advance: %q -> %q", pageNo, cursor, page.NextCursor)
		}
		seenCursors[page.NextCursor] = true
		cursor = page.NextCursor
	}
	if len(seen) != len(records) {
		t.Fatalf("cursor walk tested %d exits, want %d: %v", len(seen), len(records), seen)
	}
	for i, got := range seen {
		if want := contract.ExitID(fmt.Sprintf("x-%02d", len(records)-1-i)); got != want {
			t.Fatalf("result %d = %s, want %s", i, got, want)
		}
	}
}

// TestPoolTestBudgetCutoffReturnsCursorAndCommitsEvidence pins the fixed
// request-deadline interaction: the slice stops at its own budget, commits the
// measurements it already has with the still-valid request context, and points
// the cursor at the interrupted exit (not an earlier completed row). A probe cut
// by the slice budget must not be recorded as an exit timeout or cooling event;
// resuming from NextCursor tests that exit and the rest.
func TestPoolTestBudgetCutoffReturnsCursorAndCommitsEvidence(t *testing.T) {
	cases := []struct {
		name    string
		records []contract.Record
	}{
		{"mid-batch cutoff", []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}},
		{"final-exit cutoff", []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
				if calls.Add(1) == 2 {
					<-ctx.Done()
					return nil, ctx.Err()
				}
				client, server := net.Pipe()
				_ = server.Close()
				return client, nil
			}
			svc := newPoolScanServiceWithDial(t, tc.records, nil, nil, dial)

			data, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest}, 50*time.Millisecond)
			if err != nil {
				t.Fatalf("budget cutoff returned an error instead of partial rows: %v", err)
			}
			if !data.Truncated {
				t.Fatal("budget cutoff did not report truncated")
			}
			if data.NextCursor == "" || data.NextCursor == poolCursorStart {
				t.Fatalf("budget cutoff next_cursor = %q, want the interrupted exit position", data.NextCursor)
			}
			if len(data.Results) != 1 {
				t.Fatalf("budget cutoff rows = %+v, want only the completed x-a row", data.Results)
			}
			if data.Results[0].Exit != "x-a" || data.Results[0].Outcome != contract.OutcomeSuccess {
				t.Fatalf("completed row = %+v, want x-a success", data.Results[0])
			}

			after, err := svc.store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			byExit := map[contract.ExitID]contract.ExitHealth{}
			for _, h := range after.State.Health {
				byExit[h.Exit] = h
			}
			if h := byExit["x-a"]; h.TransportSuccessAt.IsZero() {
				t.Fatalf("x-a health = %+v, want the successful measurement committed", h)
			}
			if h, ok := byExit["x-b"]; ok {
				t.Fatalf("x-b health = %+v, want no evidence from a budget-cut probe", h)
			}

			resumed, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest, Cursor: data.NextCursor}, time.Minute)
			if err != nil {
				t.Fatalf("resume from cursor %q: %v", data.NextCursor, err)
			}
			if resumed.Truncated || resumed.NextCursor != "" {
				t.Fatalf("resumed batch = %+v, want completion with an empty next_cursor", resumed)
			}
			if len(resumed.Results) != len(tc.records)-1 {
				t.Fatalf("resumed rows = %d, want %d remaining exits", len(resumed.Results), len(tc.records)-1)
			}
			if resumed.Results[0].Exit != "x-b" {
				t.Fatalf("first resumed row = %s, want x-b", resumed.Results[0].Exit)
			}
			after, err = svc.store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			byExit = map[contract.ExitID]contract.ExitHealth{}
			for _, h := range after.State.Health {
				byExit[h.Exit] = h
			}
			if h := byExit["x-b"]; h.TransportSuccessAt.IsZero() {
				t.Fatalf("x-b health = %+v, want evidence after the resumed probe", h)
			}
		})
	}
}

// TestPoolTestLimitedBatchNotTruncatedAfterFinalProbe keeps a limited page
// that completed its requested exit from reporting a budget truncation just
// because the slice budget expired after the definitive probe result.
func TestPoolTestLimitedBatchNotTruncatedAfterFinalProbe(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)}
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		time.Sleep(100 * time.Millisecond)
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	svc := newPoolScanServiceWithDial(t, records, nil, nil, dial)

	data, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest, Limit: 1}, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("limited batch returned an error: %v", err)
	}
	if len(data.Results) != 1 || data.Results[0].Exit != "x-a" || data.Results[0].Outcome != contract.OutcomeSuccess {
		t.Fatalf("limited batch rows = %+v, want completed x-a", data.Results)
	}
	if data.Truncated {
		t.Fatalf("limited batch = %+v, want no truncation after the requested exit completed", data)
	}
	if data.NextCursor == "" {
		t.Fatal("limited batch has no continuation cursor for x-b")
	}
	resumed, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Cursor: data.NextCursor, Limit: 1})
	if err != nil {
		t.Fatalf("resume limited batch: %v", err)
	}
	if len(resumed.Results) != 1 || resumed.Results[0].Exit != "x-b" || resumed.Truncated || resumed.NextCursor != "" {
		t.Fatalf("resumed limited batch = %+v, want completed x-b", resumed)
	}
}

// TestPoolTestZeroBudgetReturnsSameCursorWithoutResults keeps a zero budget
// from advancing past an unprobed exit or reporting a fake canceled result.
func TestPoolTestZeroBudgetReturnsSameCursorWithoutResults(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)}
	svc, _, _ := newScanService(t, records)

	page, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != poolCursorStart || !page.Truncated || len(page.Results) != 0 {
		t.Fatalf("zero-budget page = %+v, want start cursor, truncated and no rows", page)
	}
	resumed, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest, Cursor: page.NextCursor}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.NextCursor != "" || resumed.Truncated || len(resumed.Results) != len(records) {
		t.Fatalf("resumed zero-budget page = %+v, want every exit and completion", resumed)
	}
}

// TestPoolTestCursorUsesStableRecordOrderWhenHealthChanges proves the cursor
// is not an index into the dynamically usable set: after x-a becomes cooling,
// resuming from NextCursor still tests x-b rather than skipping ahead to x-c.
func TestPoolTestCursorUsesStableRecordOrderWhenHealthChanges(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	var calls atomic.Int32
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("fixture dial refused")
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}
	svc := newPoolScanServiceWithDial(t, records, nil, nil, dial)

	first, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Results) != 1 || first.Results[0].Exit != "x-a" || first.NextCursor == "" {
		t.Fatalf("first page = %+v, want x-a and a continuation cursor", first)
	}
	second, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Cursor: first.NextCursor, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Results) != 1 || second.Results[0].Exit != "x-b" || second.NextCursor == "" {
		t.Fatalf("second page = %+v, want x-b after x-a health changed", second)
	}
	third, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Cursor: second.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Results) != 1 || third.Results[0].Exit != "x-c" || third.NextCursor != "" {
		t.Fatalf("third page = %+v, want only x-c and completion", third)
	}
}

// TestPoolTestCursorSurvivesRecordSetMutation keeps a multi-page test honest
// when another client removes the record before the cursor: resuming with the
// stable key still tests the next remaining exit instead of skipping over it.
func TestPoolTestCursorSurvivesRecordSetMutation(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, st, _ := newScanService(t, records)

	first, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if first.NextCursor == "" || len(first.Results) != 1 || first.Results[0].Exit != "x-a" {
		t.Fatalf("first page = %+v, want x-a and cursor", first)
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

	second, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Cursor: first.NextCursor, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Results) != 2 || second.Results[0].Exit != "x-b" || second.Results[1].Exit != "x-c" || second.NextCursor != "" {
		t.Fatalf("second page after removing x-a = %+v, want x-b and x-c without skipping", second)
	}
}

// TestPoolTestCursorSurvivesInsertBeforeCursor proves inserting a new record
// before the cursor does not shift positional indices into duplicate work.
func TestPoolTestCursorSurvivesInsertBeforeCursor(t *testing.T) {
	records := []contract.Record{scanRecord("x-b", 10), scanRecord("x-c", 20)}
	svc, st, _ := newScanService(t, records)

	first, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Results) != 1 || first.Results[0].Exit != "x-b" || first.NextCursor == "" {
		t.Fatalf("first page = %+v, want x-b and cursor", first)
	}
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Records = append(state.Records, scanRecord("x-a", 5))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&snap)

	second, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, Cursor: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Results) != 1 || second.Results[0].Exit != "x-c" || second.NextCursor != "" {
		t.Fatalf("second page after insert before cursor = %+v, want only x-c", second)
	}
}

func TestPoolTestRejectsInvalidLimitCombinations(t *testing.T) {
	svc, _, _ := newScanService(t, []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)})
	ctx := context.Background()

	cases := []Request{
		{Op: OpPoolTest, Limit: -1},
		{Op: OpPoolTest, ID: "x-a", Limit: 2},
	}
	for _, req := range cases {
		_, err := svc.poolTest(ctx, req)
		var opErr *OpError
		if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
			t.Fatalf("poolTest(%+v) = %v, want a usage failure", req, err)
		}
	}
}
