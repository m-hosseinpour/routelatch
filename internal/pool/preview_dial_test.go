package pool

import (
	"context"
	"net"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestPreviewDialPoolDoesNotPerformFirstSelection(t *testing.T) {
	now := t0()
	state := contract.State{
		Mode: contract.ModeTargeted, PolicyVersion: 4,
		Records: []contract.Record{record("x-a", 0, contract.RecordUnknown)},
	}
	d := NewDialer(func() (contract.Snapshot, bool) {
		return contract.Snapshot{State: state}, true
	}, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		client, server := net.Pipe()
		_ = server.Close()
		return client, contract.ProofAccepted, "tag", nil
	}, func() time.Time { return now })
	hooks := 0
	d.SetSelectionChangedHook(func() { hooks++ })
	res, err := d.PreviewDialPool(context.Background(), contract.PoolDialRequest{
		Destination:   contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443},
		PolicyVersion: 4,
	})
	if err != nil || res.Exit != "x-a" {
		t.Fatalf("preview from empty exit=%q err=%v, want x-a", res.Exit, err)
	}
	_ = res.Conn.Close()
	if got := d.Current(); got != "" {
		t.Fatalf("preview from empty performed the first automatic selection: current=%q", got)
	}
	d.selector.mu.Lock()
	switched := d.selector.switchedAt
	d.selector.mu.Unlock()
	if !switched.IsZero() || hooks != 0 {
		t.Fatalf("preview from empty set switchedAt=%s hooks=%d, want untouched", switched, hooks)
	}
}

// TestPreviewDialPoolIsReadOnly pins D85: the pool HTTP confirmation selects
// the same exit a normal dial would use, but never changes the automatic
// current exit, its switch time or the selection-changed hook.
func TestPreviewDialPoolIsReadOnly(t *testing.T) {
	now := t0()
	state := contract.State{
		Mode: contract.ModeTargeted, PolicyVersion: 9,
		Records: []contract.Record{
			record("x-a", 0, contract.RecordHealthy),
			record("x-b", 1, contract.RecordHealthy),
		},
		Health: []contract.ExitHealth{
			health("x-a", contract.HealthHealthy, 100, 5),
			health("x-b", contract.HealthHealthy, 110, 5),
		},
	}
	d := NewDialer(func() (contract.Snapshot, bool) {
		return contract.Snapshot{State: state}, true
	}, func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
		client, server := net.Pipe()
		_ = server.Close()
		return client, contract.ProofAccepted, "tag", nil
	}, func() time.Time { return now })
	hooks := 0
	d.SetSelectionChangedHook(func() { hooks++ })
	dst := contract.Destination{Kind: contract.DestDomain, Host: "blocked.example.com", Port: 443}

	res, err := d.DialPool(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Conn.Close()
	if res.Exit != "x-a" || d.Current() != "x-a" || hooks != 0 {
		t.Fatalf("initial selection exit=%s current=%s hooks=%d", res.Exit, d.Current(), hooks)
	}
	d.selector.mu.Lock()
	initialSwitch := d.selector.switchedAt
	d.selector.mu.Unlock()

	// Make x-b a clear winner after the dwell gate, so a normal dial would
	// switch and invoke the hook. The read-only confirmation must select and
	// dial x-b without committing any of that state.
	state.Health[0].EWMALatencyMS = 200
	state.Health[1].EWMALatencyMS = 50
	now = now.Add(contract.SwitchMinDwell + time.Minute)
	beforeHealth := append([]contract.ExitHealth(nil), state.Health...)

	res, err = d.PreviewDialPool(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Conn.Close()
	if res.Exit != "x-b" || res.Pinned {
		t.Fatalf("preview result=%+v, want automatic x-b", res)
	}
	if got := d.Current(); got != "x-a" {
		t.Fatalf("preview changed current exit to %q, want x-a", got)
	}
	d.selector.mu.Lock()
	afterSwitch := d.selector.switchedAt
	d.selector.mu.Unlock()
	if !afterSwitch.Equal(initialSwitch) {
		t.Fatalf("preview changed switch time %s -> %s", initialSwitch, afterSwitch)
	}
	if hooks != 0 {
		t.Fatalf("preview invoked the selection-changed hook %d time(s)", hooks)
	}
	for i := range beforeHealth {
		if state.Health[i] != beforeHealth[i] {
			t.Fatalf("preview changed health: %+v", state.Health)
		}
	}

	// The preview did not suppress the real automatic switch either.
	res, err = d.DialPool(context.Background(), contract.PoolDialRequest{
		Destination: dst, PolicyVersion: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Conn.Close()
	if res.Exit != "x-b" || d.Current() != "x-b" || hooks != 1 {
		t.Fatalf("normal dial exit=%s current=%s hooks=%d, want x-b/x-b/1", res.Exit, d.Current(), hooks)
	}
}
