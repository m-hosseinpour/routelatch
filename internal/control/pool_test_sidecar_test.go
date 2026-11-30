package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestPoolTestDefaultListSkipsSidecarExits keeps `pool test` honest: without a
// target it only lists exits a TCP transport probe can speak for, so a
// hysteria2 exit is not reported as a false transport failure.
func TestPoolTestDefaultListSkipsSidecarExits(t *testing.T) {
	records := []contract.Record{scanSidecarRecord("x-hy", 0), scanRecord("x-socks", 1)}
	svc := newPoolScanService(t, records, nil, nil)

	data, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest})
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Results) != 1 {
		t.Fatalf("pool test results = %+v, want only the non-sidecar exit", data.Results)
	}
	row := data.Results[0]
	if row.Exit != "x-socks" || row.Kind != contract.ProbeTransport || row.Outcome != contract.OutcomeSuccess {
		t.Fatalf("row = %+v, want a successful socks5 transport probe", row)
	}
	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := healthOfState(after.State, "x-hy"); ok {
		t.Fatalf("skipped sidecar exit gained health: %+v", after.State.Health)
	}
}

// TestPoolTestExplicitSidecarWithoutTargetIsUsage checks that naming a
// hysteria2 exit explicitly without a target explains the egress requirement
// instead of returning a generic unsupported probe row.
func TestPoolTestExplicitSidecarWithoutTargetIsUsage(t *testing.T) {
	records := []contract.Record{scanSidecarRecord("x-hy", 0), scanRecord("x-socks", 1)}
	svc := newPoolScanService(t, records, nil, nil)

	data, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest, ID: "x-hy"})
	if err == nil {
		t.Fatalf("pool test --exit x-hy without a target returned %+v, want a usage failure", data)
	}
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage || opErr.Kind != contract.InvalidDestination {
		t.Fatalf("error = %v, want an invalid_destination usage failure", err)
	}
	if !strings.Contains(opErr.Message, "QUIC/UDP") || !strings.Contains(opErr.Message, "egress target") {
		t.Fatalf("message = %q, want it to explain the sidecar needs an egress target", opErr.Message)
	}
	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(after.State.Health) != 0 {
		t.Fatalf("rejected pool test wrote health: %+v", after.State.Health)
	}
}
