package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func envelopeOK(command string, data any) (contract.Envelope, error) {
	return contract.Envelope{SchemaVersion: 1, OK: true, Command: command, Data: data}, nil
}

func TestCollectPoolTestResumesAcrossBudgetCutoffs(t *testing.T) {
	var calls []control.Request
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls = append(calls, req)
		switch req.Cursor {
		case "":
			return envelopeOK("pool tcping", control.PoolTestData{
				Results: []control.ProbeTestResult{
					{Exit: "x-a", Outcome: contract.OutcomeSuccess},
					{Exit: "x-b", Outcome: contract.OutcomeSuccess},
				},
				NextCursor: "c1", Truncated: true,
			})
		case "c1":
			return envelopeOK("pool tcping", control.PoolTestData{
				Results: []control.ProbeTestResult{{Exit: "x-c", Outcome: contract.OutcomeSuccess}},
			})
		default:
			t.Fatalf("unexpected cursor %q", req.Cursor)
			return contract.Envelope{}, nil
		}
	}
	env, err := collectPoolTest(context.Background(), "pool tcping", control.Request{Op: control.OpPoolTest}, stub)
	if err != nil {
		t.Fatal(err)
	}
	if !env.OK || env.Command != "pool tcping" {
		t.Fatalf("envelope = %+v", env)
	}
	data, ok := env.Data.(control.PoolTestData)
	if !ok {
		t.Fatalf("data = %T, want PoolTestData", env.Data)
	}
	if len(data.Results) != 3 || data.Truncated || data.NextCursor != "" {
		t.Fatalf("aggregated data = %+v, want all three rows and completion", data)
	}
	if len(calls) != 2 || calls[0].Cursor != "" || calls[1].Cursor != "c1" {
		t.Fatalf("requests = %+v, want empty then c1 cursor", calls)
	}
}

func TestCollectPoolTestHonorsLimitAcrossPages(t *testing.T) {
	var calls []control.Request
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls = append(calls, req)
		switch req.Cursor {
		case "":
			if req.Limit != 3 {
				t.Fatalf("first call limit = %d, want 3", req.Limit)
			}
			return envelopeOK("pool tcping", control.PoolTestData{
				Results: []control.ProbeTestResult{
					{Exit: "x-a", Outcome: contract.OutcomeSuccess},
					{Exit: "x-b", Outcome: contract.OutcomeSuccess},
				},
				NextCursor: "c1", Truncated: true,
			})
		case "c1":
			if req.Limit != 1 {
				t.Fatalf("second call limit = %d, want remaining 1", req.Limit)
			}
			return envelopeOK("pool tcping", control.PoolTestData{
				Results:    []control.ProbeTestResult{{Exit: "x-c", Outcome: contract.OutcomeSuccess}},
				NextCursor: "c2",
			})
		default:
			t.Fatalf("unexpected cursor %q", req.Cursor)
			return contract.Envelope{}, nil
		}
	}
	env, err := collectPoolTest(context.Background(), "pool tcping", control.Request{Op: control.OpPoolTest, Limit: 3}, stub)
	if err != nil {
		t.Fatal(err)
	}
	if !env.OK {
		t.Fatalf("envelope = %+v", env)
	}
	data := env.Data.(control.PoolTestData)
	if len(data.Results) != 3 || data.Truncated || data.NextCursor != "" {
		t.Fatalf("aggregated limited data = %+v, want exactly three rows and no truncation", data)
	}
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
}

func TestCollectPoolTestKeepsGenuineFinalTruncation(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return envelopeOK("pool tcping", control.PoolTestData{
			Results:   []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeCanceled}},
			Truncated: true,
		})
	}
	env, err := collectPoolTest(context.Background(), "pool tcping", control.Request{Op: control.OpPoolTest}, stub)
	if err != nil {
		t.Fatal(err)
	}
	data := env.Data.(control.PoolTestData)
	if !data.Truncated {
		t.Fatalf("data = %+v, want genuine truncation preserved", data)
	}
}

// TestCollectPoolTestFailsOnSameCursorWithoutTruncation keeps a stalled
// continuation from being accepted as a finished test just because the
// response omits truncated.
func TestCollectPoolTestFailsOnSameCursorWithoutTruncation(t *testing.T) {
	calls := 0
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls++
		if calls == 1 {
			return envelopeOK("pool tcping", control.PoolTestData{
				Results:    []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeSuccess}},
				NextCursor: "c1",
			})
		}
		if req.Cursor != "c1" {
			t.Fatalf("second call cursor = %q, want c1", req.Cursor)
		}
		return envelopeOK("pool tcping", control.PoolTestData{NextCursor: "c1"})
	}
	_, err := collectPoolTest(context.Background(), "pool tcping", control.Request{Op: control.OpPoolTest}, stub)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable ||
		!strings.Contains(failure.Message, "made no progress") {
		t.Fatalf("error = %v, want a no-progress failure", err)
	}
	if calls != 2 {
		t.Fatalf("pool.test calls = %d, want 2", calls)
	}
}

func TestCollectPoolCheckWalksCursorToCompletion(t *testing.T) {
	var calls []control.Request
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls = append(calls, req)
		switch req.Cursor {
		case "":
			return envelopeOK("pool real-delay", control.PoolScanData{
				Tested: 2, Skipped: 1, Total: 4, Next: 3, NextCursor: "c1", Truncated: true,
				Results: []control.ProbeTestResult{
					{Exit: "x-a", Outcome: contract.OutcomeSuccess},
					{Exit: "x-b", Outcome: contract.OutcomeCanceled},
				},
			})
		case "c1":
			return envelopeOK("pool real-delay", control.PoolScanData{
				Tested: 1, Total: 4, Next: -1,
				Results: []control.ProbeTestResult{{Exit: "x-d", Outcome: contract.OutcomeSuccess}},
			})
		default:
			t.Fatalf("unexpected cursor %q", req.Cursor)
			return contract.Envelope{}, nil
		}
	}
	env, err := collectPoolRealDelay(context.Background(), stub)
	if err != nil {
		t.Fatal(err)
	}
	if !env.OK || env.Command != "pool real-delay" {
		t.Fatalf("envelope = %+v", env)
	}
	data, ok := env.Data.(control.PoolScanData)
	if !ok {
		t.Fatalf("data = %T, want PoolScanData", env.Data)
	}
	if data.Tested != 3 || data.Skipped != 1 || data.Total != 4 || data.NextCursor != "" || data.Truncated {
		t.Fatalf("aggregated scan = %+v, want complete non-truncated check", data)
	}
	if len(data.Results) != 3 {
		t.Fatalf("results = %+v, want three rows", data.Results)
	}
	if len(calls) != 2 || calls[0].Cursor != "" || calls[1].Cursor != "c1" ||
		calls[0].Op != control.OpPoolScan || calls[0].Limit != contract.PoolScanBatch {
		t.Fatalf("requests = %+v", calls)
	}
}

// TestCollectPoolCheckFallsBackToLegacyCursor keeps a new CLI working against
// an older running service that ignores Cursor and returns only legacy Next.
func TestCollectPoolCheckFallsBackToLegacyCursor(t *testing.T) {
	var calls []control.Request
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls = append(calls, req)
		if len(calls) == 1 {
			return envelopeOK("pool real-delay", control.PoolScanData{
				Tested: 2, Skipped: 1, Total: 4, Next: 3, Truncated: true,
				Results: []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeSuccess}},
			})
		}
		if req.Offset != 3 || req.Cursor != "" {
			t.Fatalf("legacy continuation request = %+v, want offset 3 without cursor", req)
		}
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 1, Total: 4, Next: -1,
			Results: []control.ProbeTestResult{{Exit: "x-d", Outcome: contract.OutcomeSuccess}},
		})
	}
	env, err := collectPoolRealDelay(context.Background(), stub)
	if err != nil {
		t.Fatal(err)
	}
	data := env.Data.(control.PoolScanData)
	if !env.OK || len(calls) != 2 || data.Tested != 3 || data.Skipped != 1 || data.Total != 4 || data.Truncated {
		t.Fatalf("envelope = %+v, calls = %d; want legacy walk completion", env, len(calls))
	}
}

func TestCollectPoolCheckFailsOnFinalTruncatedResult(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 1, Total: 2, Next: -1, Truncated: true,
			Results: []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeSuccess}},
		})
	}
	_, err := collectPoolRealDelay(context.Background(), stub)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable ||
		!strings.Contains(failure.Message, "stopped before completing") {
		t.Fatalf("error = %v, want incomplete-check failure", err)
	}
}

func TestCollectPoolCheckRetriesOneNoProgressBudgetPage(t *testing.T) {
	var calls []control.Request
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls = append(calls, req)
		if len(calls) == 1 {
			return envelopeOK("pool real-delay", control.PoolScanData{
				Tested: 0, Total: 1, Next: 0, NextCursor: "start", Truncated: true,
			})
		}
		if req.Cursor != "start" {
			t.Fatalf("retry cursor = %q, want start", req.Cursor)
		}
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 1, Total: 1, Next: -1,
			Results: []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeSuccess}},
		})
	}
	env, err := collectPoolRealDelay(context.Background(), stub)
	if err != nil {
		t.Fatal(err)
	}
	if !env.OK || len(calls) != 2 {
		t.Fatalf("envelope = %+v, calls = %d; want success after one retry", env, len(calls))
	}
}

func TestCollectPoolCheckFailsWhenNoExitVerified(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 0, Skipped: 2, Total: 2, Next: -1,
		})
	}
	_, err := collectPoolRealDelay(context.Background(), stub)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable ||
		!strings.Contains(failure.Message, "verified none") {
		t.Fatalf("error = %v, want honest unverified failure", err)
	}
}

func TestCollectPoolCheckEmptyPoolSucceeds(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 0, Total: 0, Next: -1,
		})
	}
	env, err := collectPoolRealDelay(context.Background(), stub)
	if err != nil {
		t.Fatal(err)
	}
	data := env.Data.(control.PoolScanData)
	if !env.OK || data.Total != 0 || data.Tested != 0 {
		t.Fatalf("envelope = %+v, want empty-pool success", env)
	}
}

func TestCollectPoolCheckFailsWhenEveryRowCanceled(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return envelopeOK("pool real-delay", control.PoolScanData{
			Tested: 1, Total: 1, Next: -1,
			Results: []control.ProbeTestResult{{Exit: "x-a", Outcome: contract.OutcomeCanceled}},
		})
	}
	_, err := collectPoolRealDelay(context.Background(), stub)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.Canceled {
		t.Fatalf("error = %v, want canceled failure", err)
	}
	code := control.ExitCodeForEnvelope(control.EnvelopeFor("pool real-delay", nil, err))
	if code != contract.ExitCanceled {
		t.Fatalf("all-canceled envelope exit = %d, want %d", code, contract.ExitCanceled)
	}
}

func TestCollectPoolRealDelayTargetUsesRealDelayCommandName(t *testing.T) {
	calls := 0
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		calls++
		if req.Op != control.OpPoolTest || req.Input != "tls://example.com:443" {
			t.Fatalf("request = %+v, want one real-delay target probe", req)
		}
		return envelopeOK("ignored", control.PoolTestData{
			Results: []control.ProbeTestResult{{Exit: "x-a", Kind: contract.ProbeEgress, Outcome: contract.OutcomeSuccess}},
		})
	}
	env, err := collectPoolTest(context.Background(), "pool real-delay", control.Request{
		Op: control.OpPoolTest, Input: "tls://example.com:443",
	}, stub)
	if err != nil {
		t.Fatal(err)
	}
	if !env.OK || env.Command != "pool real-delay" || calls != 1 {
		t.Fatalf("envelope = %+v, calls = %d", env, calls)
	}
}

func TestCollectPoolRealDelayTargetRewritesErrorCommand(t *testing.T) {
	stub := func(ctx context.Context, req control.Request) (contract.Envelope, error) {
		return contract.Envelope{
			SchemaVersion: 1, OK: false, Command: "pool tcping",
			Error: &contract.ErrorBody{Kind: contract.Stopped, Path: contract.PathLocal, Message: "the probe engine is not running"},
		}, nil
	}
	env, err := collectPoolTest(context.Background(), "pool real-delay", control.Request{
		Op: control.OpPoolTest, Input: "tls://example.com:443",
	}, stub)
	if err != nil {
		t.Fatal(err)
	}
	if env.OK || env.Command != "pool real-delay" || env.Error == nil {
		t.Fatalf("error envelope = %+v, want command pool real-delay with the server error preserved", env)
	}
}
