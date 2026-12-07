package pool

import (
	"context"

	"routelatch/internal/contract"
)

// SelectUDPExit applies the same exit selection, manual pin and policy fence as
// DialPool without dialing. The UDP data path uses it because one SOCKS UDP
// flow needs an explicit exit ID for engine.OpenUDPFlow while the pool dialer
// itself only returns a TCP conn (docs/contracts.md §11.4).
//
// It shares the dialer's Selector, so UDP never gets a separate ranking or
// hysteresis state. A stale policy version is Canceled and a manual pin that is
// not usable is PoolUnavailable, exactly like DialPool; the caller decides
// between a drop (on-block) and the documented direct fallback (on-fallback).
func (d *Dialer) SelectUDPExit(ctx context.Context, req contract.PoolDialRequest) (contract.ExitID, error) {
	return d.udpExit(ctx, req, "", false)
}

// PreviewUDPExit makes the same selection as SelectUDPExit while removing one
// already-tried exit, without changing the shared automatic selection, its
// switch time, the manual pin, health or ranking (D69). It is the read-only path
// for the opt-in UDP pre-send failover. A manual pin ignores exclude, so the
// caller sees the same exit and must not retry it.
func (d *Dialer) PreviewUDPExit(ctx context.Context, req contract.PoolDialRequest, exclude contract.ExitID) (contract.ExitID, error) {
	return d.udpExit(ctx, req, exclude, true)
}

func (d *Dialer) udpExit(ctx context.Context, req contract.PoolDialRequest, exclude contract.ExitID, preview bool) (contract.ExitID, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return "", &contract.Failure{
				Kind: contract.Canceled, Path: contract.PathLocal, Op: "pool.select_udp",
				Destination: req.Destination, Message: "exit selection was canceled", Err: err,
			}
		}
	}
	if d.snapshot == nil {
		return "", internalFailure("pool dialer is not configured")
	}
	if req.Destination.Kind == contract.DestCIDR || req.Destination.Port == 0 {
		return "", &contract.Failure{
			Kind: contract.InvalidDestination, Path: contract.PathLocal,
			Op: "pool.select_udp", Message: "destination is not dialable", Destination: req.Destination,
		}
	}
	snap, ok := d.snapshot()
	if !ok {
		return "", selectFailure("pool state is not available")
	}
	if req.PolicyVersion != snap.State.PolicyVersion {
		return "", &contract.Failure{
			Kind: contract.Canceled, Path: contract.PathLocal, Op: "pool.select_udp",
			Retryable: true, Message: "connection was admitted under a stale policy version",
			Destination: req.Destination,
		}
	}
	var (
		rec  contract.Record
		fail *contract.Failure
	)
	excludes := append([]contract.ExitID(nil), req.Exclude...)
	if exclude != "" {
		excludes = append(excludes, exclude)
	}
	if preview {
		rec, fail = d.selector.PreviewForExcluding(snap.State, req.Exit, excludes, d.now())
	} else {
		rec, fail = d.selector.SelectForExcluding(snap.State, req.Exit, excludes, d.now())
	}
	if fail != nil {
		fail.Destination = req.Destination
		return "", fail
	}
	return contract.ExitID(rec.ID), nil
}
