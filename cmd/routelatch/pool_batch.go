package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

type controlCall func(context.Context, control.Request) (contract.Envelope, error)

func decodeControlData(env contract.Envelope, dst any) error {
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "control.client", Message: "management response is not valid JSON"}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "control.client", Message: "management response has an unexpected shape"}
	}
	return nil
}

func (c *cli) callFailure(command string, err error) int {
	if errors.Is(err, control.ErrNotRunning) {
		return c.localFailure(command, &contract.Failure{
			Kind: contract.Stopped, Path: contract.PathLocal, Op: "cli",
			Message: "RouteLatch is not running (management socket is absent); start it with 'routelatch run'",
		})
	}
	return c.localFailure(command, err)
}

// collectPoolTest walks the service's resumable pool.test slices until the
// requested batch is complete. Page-local budget cutoffs are transparent: the
// final envelope reports truncated only when the command itself could not reach
// the end or requested count. command is the user-facing command name used in
// the envelope and no-progress message; the wire op stays pool.test.
func collectPoolTest(ctx context.Context, command string, req control.Request, call controlCall) (contract.Envelope, error) {
	requested := req.Limit
	remaining := requested
	cursor := ""
	results := make([]control.ProbeTestResult, 0)
	truncated := false
	stalls := 0
	for {
		if err := ctx.Err(); err != nil {
			return contract.Envelope{}, err
		}
		callReq := req
		callReq.Cursor = cursor
		if requested > 0 {
			callReq.Limit = remaining
		}
		env, err := call(ctx, callReq)
		if err != nil {
			return contract.Envelope{}, err
		}
		if !env.OK {
			env.Command = command
			return env, nil
		}
		var data control.PoolTestData
		if err := decodeControlData(env, &data); err != nil {
			return contract.Envelope{}, err
		}
		results = append(results, data.Results...)
		if requested > 0 {
			remaining = requested - len(results)
			if remaining <= 0 {
				truncated = false
				break
			}
		}
		if data.NextCursor == "" {
			truncated = data.Truncated
			break
		}
		if data.NextCursor != cursor {
			cursor = data.NextCursor
			stalls = 0
			truncated = false
			continue
		}
		if data.Truncated && len(data.Results) == 0 && stalls == 0 {
			stalls++
			continue
		}
		return contract.Envelope{}, &contract.Failure{
			Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.test",
			Message: fmt.Sprintf("%s made no progress after %d results", command, len(results)),
		}
	}
	return contract.Envelope{
		SchemaVersion: 1, OK: true, Command: command,
		Data: control.PoolTestData{Results: results, Truncated: truncated},
	}, nil
}

// collectPoolRealDelay walks pool.scan pages until no cursor remains, so a
// terminal "Test real delay" covers the whole dialable pool instead of one
// truncated management slice. It uses the stable next_cursor and falls back to
// the legacy offset/next fields when talking to an older service. The final
// result keeps the tray's honesty rules: an incomplete result, or one that
// verified no exit in a non-empty pool, fails instead of claiming success.
func collectPoolRealDelay(ctx context.Context, call controlCall) (contract.Envelope, error) {
	cursor := ""
	legacyMode := false
	legacyOffset := 0
	tested := 0
	skipped := 0
	total := 0
	results := make([]control.ProbeTestResult, 0)
	canceled := 0
	truncated := false
	stalls := 0
	for {
		if err := ctx.Err(); err != nil {
			return contract.Envelope{}, err
		}
		req := control.Request{Op: control.OpPoolScan, Limit: contract.PoolScanBatch}
		if legacyMode {
			req.Offset = legacyOffset
		} else {
			req.Cursor = cursor
		}
		env, err := call(ctx, req)
		if err != nil {
			return contract.Envelope{}, err
		}
		if !env.OK {
			env.Command = "pool real-delay"
			return env, nil
		}
		var data control.PoolScanData
		if err := decodeControlData(env, &data); err != nil {
			return contract.Envelope{}, err
		}
		total = data.Total
		tested += data.Tested
		skipped += data.Skipped
		results = append(results, data.Results...)
		for _, row := range data.Results {
			if row.Outcome == contract.OutcomeCanceled {
				canceled++
			}
		}
		if legacyMode {
			if data.Next < 0 {
				truncated = data.Truncated
				break
			}
			if data.Next > legacyOffset {
				legacyOffset = data.Next
				stalls = 0
				truncated = false
				continue
			}
			if data.Next == legacyOffset && data.Truncated && data.Tested == 0 && data.Skipped == 0 && len(data.Results) == 0 && stalls == 0 {
				stalls++
				continue
			}
			return contract.Envelope{}, &contract.Failure{
				Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
				Message: fmt.Sprintf("pool real-delay made no progress across %d exits", total),
			}
		}
		if data.NextCursor == "" {
			if data.Next >= 0 {
				legacyMode = true
				legacyOffset = data.Next
				if data.Next > 0 {
					stalls = 0
					truncated = false
					continue
				}
				if data.Truncated && data.Tested == 0 && data.Skipped == 0 && len(data.Results) == 0 && stalls == 0 {
					stalls++
					continue
				}
				return contract.Envelope{}, &contract.Failure{
					Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
					Message: fmt.Sprintf("pool real-delay made no progress across %d exits", total),
				}
			}
			truncated = data.Truncated
			break
		}
		if data.NextCursor != cursor {
			cursor = data.NextCursor
			stalls = 0
			truncated = false
			continue
		}
		if data.Truncated && data.Tested == 0 && data.Skipped == 0 && len(data.Results) == 0 && stalls == 0 {
			stalls++
			continue
		}
		return contract.Envelope{}, &contract.Failure{
			Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("pool real-delay made no progress across %d exits", total),
		}
	}
	if truncated {
		return contract.Envelope{}, &contract.Failure{
			Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("pool real-delay stopped before completing (%d of %d exits)", tested, total),
		}
	}
	if total > 0 && tested == 0 {
		if skipped > 0 {
			return contract.Envelope{}, &contract.Failure{
				Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
				Message: fmt.Sprintf("pool real-delay verified none of %d exits: %d need a configured egress target", total, skipped),
			}
		}
		return contract.Envelope{}, &contract.Failure{
			Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("pool real-delay stopped without testing any of %d exits", total),
		}
	}
	if len(results) > 0 && canceled == len(results) {
		return contract.Envelope{}, &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathPool, Op: "pool.scan",
			Message: fmt.Sprintf("all %d probe results of the real delay test were canceled", canceled),
		}
	}
	return contract.Envelope{
		SchemaVersion: 1, OK: true, Command: "pool real-delay",
		Data: control.PoolScanData{
			Tested: tested, Skipped: skipped, Total: total, Next: -1,
			Results: results, Truncated: truncated,
		},
	}, nil
}

func (c *cli) poolTCPingCommand(ctx context.Context, req control.Request) int {
	env, err := collectPoolTest(ctx, "pool tcping", req, c.client().Call)
	if err != nil {
		return c.callFailure("pool tcping", err)
	}
	return c.print(env)
}

func (c *cli) poolRealDelayTargetCommand(ctx context.Context, req control.Request) int {
	env, err := collectPoolTest(ctx, "pool real-delay", req, c.client().Call)
	if err != nil {
		return c.callFailure("pool real-delay", err)
	}
	return c.print(env)
}

func countValue(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	default:
		return 0
	}
}

func (c *cli) poolRealDelayCommand(ctx context.Context) int {
	env, err := collectPoolRealDelay(ctx, c.client().Call)
	if err != nil {
		return c.callFailure("pool real-delay", err)
	}
	return c.print(env)
}
