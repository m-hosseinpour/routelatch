package control

import (
	"context"
	"net"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

// TestPoolScanEgressProbesSurviveAModeChange is the end-to-end companion to
// the probes unit test: the first egress probe runs under the page snapshot,
// the second exit's transport probe switches the mode (a policy commit) before
// that exit's egress probe starts, and the remaining egress probe must still
// run instead of being rejected with a stale policy version.
func TestPoolScanEgressProbesSurviveAModeChange(t *testing.T) {
	st, paths := newServiceStore(t)
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1)}
	ctx := context.Background()
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.Records = records
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	const target = "tcp://target.example.com:443"
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.Probes.Targets = []string{target}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)

	transportDials := 0
	var modeErr error
	transportDial := func(context.Context, string, string) (net.Conn, error) {
		transportDials++
		if transportDials == 2 {
			// The second exit's transport probe runs after the first egress
			// probe of the same page; switch the mode here so the next egress
			// probe needs the new policy version.
			_, modeErr = svc.setMode(ctx, string(contract.ModeDirectAll))
		}
		client, server := net.Pipe()
		_ = server.Close()
		return client, nil
	}

	inner := pool.NewDialer(
		func() (contract.Snapshot, bool) { return svc.Snapshot(), true },
		func(context.Context, contract.ExitID, contract.Destination) (net.Conn, contract.ProofClass, string, error) {
			client, server := net.Pipe()
			go func() {
				_, _ = server.Write([]byte("x"))
				_ = server.Close()
			}()
			return client, contract.ProofAccepted, "", nil
		},
		func() time.Time { return time.Now().UTC() },
	)
	prober := probes.NewEngine(probes.Options{
		Pool: &fencedPool{svc: svc, inner: inner},
		Record: func(id contract.ExitID) (contract.Record, bool) {
			for _, rec := range svc.Snapshot().State.Records {
				if contract.ExitID(rec.ID) == id {
					return rec, true
				}
			}
			return contract.Record{}, false
		},
		AllRecords:    func() []contract.Record { return svc.Snapshot().State.Records },
		Mode:          func() contract.Mode { return svc.Snapshot().State.Mode },
		PolicyVersion: func() contract.PolicyVersion { return svc.Snapshot().State.PolicyVersion },
		Clock:         func() time.Time { return time.Now().UTC() },
		Targets:       []string{target},
		Timeout:       time.Second,
		FirstByte:     time.Second,
		Dial:          transportDial,
	})
	svc.prober = prober
	t.Cleanup(prober.Close)

	page, err := svc.poolScanWithBudget(ctx, Request{Op: OpPoolScan, Limit: 2}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if page.Tested != 2 || page.Next != -1 {
		t.Fatalf("scan page = %+v, want two tested exits and completion", page)
	}
	if transportDials != 2 {
		t.Fatalf("transport dials = %d, want 2", transportDials)
	}
	if modeErr != nil {
		t.Fatalf("mode change inside the scan page: %v", modeErr)
	}
	egress := 0
	for _, row := range page.Results {
		if row.Kind != contract.ProbeEgress {
			continue
		}
		egress++
		if row.Outcome != contract.OutcomeSuccess {
			t.Fatalf("egress result after the mode change = %+v, want success", row)
		}
	}
	if egress != 2 {
		t.Fatalf("egress rows = %d, want one per exit", egress)
	}

	after, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range records {
		id := contract.ExitID(rec.ID)
		found := false
		for _, h := range after.State.Health {
			if h.Exit == id {
				found = true
				if h.Status != contract.HealthHealthy {
					t.Fatalf("health %s = %s, want healthy after the egress probe", id, h.Status)
				}
			}
		}
		if !found {
			t.Fatalf("no health row for %s after the scan page", id)
		}
	}
}
