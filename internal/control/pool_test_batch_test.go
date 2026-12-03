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
// in stable pool order instead of the old fixed 20-exit cap.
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
	if limited.Truncated {
		t.Fatal("a caller-requested limit reported truncated")
	}
}

// TestPoolTestBudgetCutoffReturnsPartialRowsAndCommitsEvidence pins the fixed
// request-deadline interaction: the batch stops at its own budget, commits the
// measurements it already has with the still-valid request context, and
// returns the partial rows instead of losing them to a canceled mutation. The
// cutoff must be reported even when it lands on the final exit, and a probe cut
// by the batch budget must not be recorded as an exit timeout.
func TestPoolTestBudgetCutoffReturnsPartialRowsAndCommitsEvidence(t *testing.T) {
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
				if calls.Add(1) == 1 {
					client, server := net.Pipe()
					_ = server.Close()
					return client, nil
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			svc := newPoolScanServiceWithDial(t, tc.records, nil, nil, dial)

			data, err := svc.poolTestWithBudget(context.Background(), Request{Op: OpPoolTest}, time.Second)
			if err != nil {
				t.Fatalf("budget cutoff returned an error instead of partial rows: %v", err)
			}
			if !data.Truncated {
				t.Fatal("budget cutoff did not report truncated")
			}
			if len(data.Results) != 2 {
				t.Fatalf("budget cutoff rows = %+v, want the completed row and the canceled probe", data.Results)
			}
			if data.Results[0].Exit != "x-a" || data.Results[0].Outcome != contract.OutcomeSuccess {
				t.Fatalf("completed row = %+v, want x-a success", data.Results[0])
			}
			if data.Results[1].Exit != "x-b" || data.Results[1].Outcome != contract.OutcomeCanceled || data.Results[1].Failure != contract.Canceled {
				t.Fatalf("cutoff row = %+v, want x-b canceled without exit evidence", data.Results[1])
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
				t.Fatalf("x-b health = %+v, want no evidence from a batch-budget cutoff", h)
			}
		})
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
