package probes

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
)

// TestRotationCycleProbesEveryRecordWithoutStarvation pins the fairness
// contract of the periodic cycle: a record that is probed but produces no
// applicable evidence (canceled, non-attributable transport failure, or an
// unconfirmed egress stream) must not sit at the head of every batch and
// starve the rest of a pool larger than one batch.
func TestRotationCycleProbesEveryRecordWithoutStarvation(t *testing.T) {
	const (
		total  = 250
		cycles = 4
		base   = 20000
	)
	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	records := make([]contract.Record, total)
	for i := range records {
		r := rotationRecord(fmt.Sprintf("x-%03d", i), i)
		r.Server = "127.0.0.1"
		r.Port = uint16(base + i)
		records[i] = r
	}
	state := contract.State{Records: append([]contract.Record(nil), records...)}
	now := start

	opts := baseOptions(records, func(ctx context.Context, _, address string) (net.Conn, error) {
		_ = ctx
		_, portRaw, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		port, err := strconv.Atoi(portRaw)
		if err != nil {
			return nil, err
		}
		switch idx := port - base; {
		case idx < 100:
			// A name failure is not attributable to the exit: no health write.
			return nil, &net.DNSError{Err: "no such host", Name: "exit.invalid", IsNotFound: true}
		case idx < 150:
			// A canceled probe is no evidence either.
			return nil, context.Canceled
		default:
			return &stubConn{}, nil
		}
	})
	opts.Clock = func() time.Time { return now }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		for _, h := range state.Health {
			if h.Exit == id {
				return h, true
			}
		}
		return contract.ExitHealth{}, false
	}
	opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
		// An immediately closed stream is unconfirmed, never evidence.
		return contract.PoolDialResult{Conn: &stubConn{}, Exit: req.Exit}, nil
	}}
	opts.Targets = []string{"a.example.com:443", "b.example.com:443"}
	opts.HealthConcurrent = 2
	opts.RotationInterval = contract.HealthProbeInterval
	opts.RotationBudget = contract.HealthCycleBudget
	e := NewEngine(opts)
	defer e.Close()

	probed := make(map[contract.ExitID]map[int]bool, total)
	for cycle := 0; cycle < cycles; cycle++ {
		at := start.Add(time.Duration(cycle) * contract.HealthProbeInterval)
		now = at
		reqs := e.Rotate(at)
		if len(reqs) == 0 {
			t.Fatalf("cycle %d produced no requests", cycle)
		}
		result := e.RunBatch(context.Background(), reqs)
		if result.Started != len(reqs) {
			t.Fatalf("cycle %d started %d of %d requests", cycle, result.Started, len(reqs))
		}
		for _, req := range reqs {
			if probed[req.Exit] == nil {
				probed[req.Exit] = map[int]bool{}
			}
			probed[req.Exit][cycle] = true
		}
		for _, m := range result.Measurements {
			pool.ApplyProbe(&state, m.Result, at)
		}
	}

	for _, rec := range records {
		id := contract.ExitID(rec.ID)
		seen := len(probed[id])
		if seen == 0 {
			t.Fatalf("record %s was never probed in %d cycles", id, cycles)
		}
		if seen > 2 {
			t.Fatalf("record %s was probed in %d of %d cycles without producing evidence: it holds the batch head", id, seen, cycles)
		}
	}
}

// sidecarRecord is a dialable hysteria2 record: v1 reaches it only through the
// sing-box sidecar over QUIC/UDP, never through a TCP transport probe.
func sidecarRecord(id string, order int) contract.Record {
	r := rotationRecord(id, order)
	r.Protocol = contract.ProtocolHysteria2
	r.Server = "hy.example.com"
	r.Port = 443
	r.Security = contract.SecurityTLS
	r.Credentials = contract.Credentials{Password: "auth-secret"}
	return r
}

func healthOf(st contract.State, exit contract.ExitID) (contract.ExitHealth, bool) {
	for _, h := range st.Health {
		if h.Exit == exit {
			return h, true
		}
	}
	return contract.ExitHealth{}, false
}

// TestSidecarRotationEventuallyProbesEverySidecarExit covers the egress-only
// path: a pool of sidecar records has no transport slots, so the reserved
// egress slots must rotate across all of them instead of repeating the head.
func TestSidecarRotationEventuallyProbesEverySidecarExit(t *testing.T) {
	const total = 8
	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	records := make([]contract.Record, total)
	for i := range records {
		records[i] = sidecarRecord(fmt.Sprintf("x-hy-%d", i), i)
	}
	now := start
	opts := baseOptions(records, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("a sidecar record was dialed over TCP")
		return nil, nil
	})
	opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
		return contract.PoolDialResult{Conn: &stubConn{}, Exit: req.Exit}, nil
	}}
	opts.Targets = []string{"a.example.com:443"}
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()

	probed := map[contract.ExitID]bool{}
	for cycle := 0; cycle < total; cycle++ {
		now = start.Add(time.Duration(cycle) * contract.HealthProbeInterval)
		batch := e.Rotate(now)
		for _, req := range batch {
			if req.Kind == contract.ProbeTransport {
				t.Fatalf("cycle %d scheduled a transport probe for a sidecar exit", cycle)
			}
			probed[req.Exit] = true
		}
		e.RunBatch(context.Background(), batch)
	}
	for _, rec := range records {
		if !probed[contract.ExitID(rec.ID)] {
			t.Fatalf("sidecar exit %s never received an egress probe in %d cycles", rec.ID, total)
		}
	}
}

// TestSidecarTransportProbeIsRejectedWithoutCooling reproduces the hysteria2
// false cooling: its TCP port is closed, but the egress path through the pool
// succeeds. A transport probe must not claim the exit is unreachable.
func TestSidecarTransportProbeIsRejectedWithoutCooling(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	hy := sidecarRecord("x-hy", 0)
	var dials atomic.Int64
	e := NewEngine(Options{
		Record: func(id contract.ExitID) (contract.Record, bool) { return hy, id == "x-hy" },
		AllRecords: func() []contract.Record {
			return []contract.Record{hy}
		},
		Mode:  func() contract.Mode { return contract.ModeTargeted },
		Clock: func() time.Time { return now },
		Dial: func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		},
	})
	defer e.Close()

	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeTransport, Exit: "x-hy", Trigger: contract.TriggerRotate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Unsupported {
		t.Fatalf("sidecar transport probe = %s/%s attribution=%q dials=%d, want rejected/unsupported with no TCP dial",
			m.Result.Outcome, m.Result.Failure, m.Result.Attribution, dials.Load())
	}
	if dials.Load() != 0 {
		t.Fatalf("transport probe opened %d TCP connections for a hysteria2 exit", dials.Load())
	}
	if m.Result.Attribution == contract.ProbeAttributionExit {
		t.Fatalf("sidecar transport probe carried exit attribution: %+v", m.Result)
	}

	state := contract.State{Records: []contract.Record{hy}}
	pool.ApplyProbe(&state, m.Result, now)
	if _, ok := healthOf(state, "x-hy"); ok {
		h, _ := healthOf(state, "x-hy")
		t.Fatalf("sidecar transport probe wrote health %+v, want no evidence", h)
	}
	if state.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("sidecar record status = %s after transport probe, want unknown (never cooling)", state.Records[0].Status)
	}
	if !pool.Build(state, now).Usable("x-hy") {
		t.Fatal("a hysteria2 exit became unusable after a TCP transport probe")
	}
}

// TestSidecarRotationUsesEgressOnlyAndNonSidecarStillCools covers the rotation
// split: both records get egress probes and no TCP transport probe, a healthy
// hysteria2 exit stays usable, and a plain VLESS exit whose egress dial is
// unreachable still cools through the attributable failure.
func TestSidecarRotationUsesEgressOnlyAndNonSidecarStillCools(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	hy := sidecarRecord("x-hy", 0)
	vless := rotationRecord("x-vless", 1)
	vless.Server = "vless.example.com"
	vless.Port = 8443
	records := []contract.Record{hy, vless}

	opts := baseOptions(records, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("rotation dialed TCP while an egress target is configured")
		return nil, nil
	})
	var egress atomic.Int64
	opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
		egress.Add(1)
		if req.Exit == "x-vless" {
			return contract.PoolDialResult{}, &contract.Failure{
				Kind: contract.ExitUnreachable, Message: "the exit transport failed",
			}
		}
		return contract.PoolDialResult{Conn: &stubConn{data: []byte{1}}, Exit: req.Exit}, nil
	}}
	opts.Targets = []string{"a.example.com:443"}
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()

	batch := e.Rotate(now)
	foundEgress := false
	for _, req := range batch {
		if req.Kind != contract.ProbeEgress {
			t.Fatalf("rotation with a target scheduled non-egress probe %+v", req)
		}
		if req.Exit == "x-hy" {
			foundEgress = true
		}
	}
	if !foundEgress {
		t.Fatalf("rotation did not give the hysteria2 exit an egress probe: %+v", batch)
	}

	state := contract.State{Records: append([]contract.Record(nil), records...)}
	result := e.RunBatch(context.Background(), batch)
	if result.Started != len(batch) {
		t.Fatalf("started %d of %d requests", result.Started, len(batch))
	}
	for _, m := range result.Measurements {
		pool.ApplyProbe(&state, m.Result, now)
	}
	hyHealth, ok := healthOf(state, "x-hy")
	if !ok || hyHealth.Status != contract.HealthHealthy {
		t.Fatalf("hysteria2 health = %+v (present %t), want healthy from the egress probe", hyHealth, ok)
	}
	vlHealth, ok := healthOf(state, "x-vless")
	if !ok || vlHealth.Status != contract.HealthCooling {
		t.Fatalf("VLESS health = %+v (present %t), want cooling from the refused TCP transport", vlHealth, ok)
	}
	counts := pool.Build(state, now).Counts()
	if counts.Healthy != 1 || counts.Cooling != 1 || counts.Unknown != 0 || counts.Usable != 1 {
		t.Fatalf("counts = %+v, want one healthy sidecar and one cooling exit", counts)
	}
	if egress.Load() == 0 {
		t.Fatal("no egress dial reached the pool")
	}
}
