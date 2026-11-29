package pool

import (
	"context"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestSelectUDPExitSharesSelectionAndFence(t *testing.T) {
	now := t0()
	state := contract.State{
		Mode: contract.ModeTargeted, PolicyVersion: 9,
		Records: []contract.Record{record("x-a", 0, contract.RecordHealthy), record("x-b", 1, contract.RecordHealthy)},
	}
	d := NewDialer(func() (contract.Snapshot, bool) {
		return contract.Snapshot{State: state}, true
	}, nil, func() time.Time { return now })
	dst := contract.Destination{Kind: contract.DestDomain, Host: "example.test", Port: 443}

	exit, err := d.SelectUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil || exit != "x-a" {
		t.Fatalf("exit=%q err=%v, want x-a", exit, err)
	}
	// A manual pin is returned unchanged even when cooling, exactly like the
	// TCP pool path.
	state.SelectedExit = "x-b"
	exit, err = d.SelectUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil || exit != "x-b" {
		t.Fatalf("pinned exit=%q err=%v, want x-b", exit, err)
	}
	// A stale policy version is refused, never silently re-selected.
	if _, err := d.SelectUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 8,
	}); err == nil {
		t.Fatalf("stale policy version was accepted")
	}
}
