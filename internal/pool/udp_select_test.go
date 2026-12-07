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

// TestPreviewUDPExitIsReadOnly pins D69: the failover preview uses the same
// selection and pin rules but never changes the shared automatic current exit,
// the manual pin, health or ranking.
func TestPreviewUDPExitIsReadOnly(t *testing.T) {
	now := t0()
	state := contract.State{
		Mode: contract.ModeTargeted, PolicyVersion: 9,
		Records: []contract.Record{record("x-a", 0, contract.RecordHealthy), record("x-b", 1, contract.RecordHealthy)},
		Health: []contract.ExitHealth{
			{Exit: "x-a", Status: contract.HealthHealthy, EWMALatencyMS: 40},
			{Exit: "x-b", Status: contract.HealthHealthy, EWMALatencyMS: 90},
		},
	}
	d := NewDialer(func() (contract.Snapshot, bool) {
		return contract.Snapshot{State: state}, true
	}, nil, func() time.Time { return now })
	dst := contract.Destination{Kind: contract.DestDomain, Host: "example.test", Port: 443}

	exit, err := d.SelectUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil || exit != "x-a" {
		t.Fatalf("initial exit=%q err=%v, want x-a", exit, err)
	}
	beforeHealth := append([]contract.ExitHealth(nil), state.Health...)
	next, err := d.PreviewUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	}, "x-a")
	if err != nil || next != "x-b" {
		t.Fatalf("preview exit=%q err=%v, want x-b", next, err)
	}
	if got := d.Current(); got != "x-a" {
		t.Fatalf("preview changed the automatic current exit to %q, want x-a", got)
	}
	if state.SelectedExit != "" {
		t.Fatalf("preview changed the manual pin to %q", state.SelectedExit)
	}
	if len(state.Health) != len(beforeHealth) {
		t.Fatalf("preview changed health: %+v", state.Health)
	}
	for i := range beforeHealth {
		if state.Health[i] != beforeHealth[i] {
			t.Fatalf("preview changed health: %+v", state.Health)
		}
	}

	// A manual pin ignores the exclusion and is returned unchanged, signalling
	// no retry to the caller.
	state.SelectedExit = "x-b"
	pinned, err := d.PreviewUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	}, "x-b")
	if err != nil || pinned != "x-b" {
		t.Fatalf("pinned preview exit=%q err=%v, want x-b", pinned, err)
	}
	if got := d.Current(); got != "x-a" {
		t.Fatalf("pinned preview changed the automatic current exit to %q", got)
	}

	// A stale policy version is refused without mutating selection.
	if _, err := d.PreviewUDPExit(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 8,
	}, "x-a"); err == nil {
		t.Fatalf("stale policy preview was accepted")
	}
	if got := d.Current(); got != "x-a" {
		t.Fatalf("stale preview changed the automatic current exit to %q", got)
	}
}
