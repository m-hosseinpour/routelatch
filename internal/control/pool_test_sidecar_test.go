package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestPoolTestDefaultListSkipsSidecarExits keeps tcping (`pool.test` without target) honest: without a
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
		t.Fatalf("tcping results = %+v, want only the non-sidecar exit", data.Results)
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

// TestPoolTestOnlySidecarWithoutTargetNamesEgress keeps the failure honest: the
// pool is usable, it just has no TCP-testable exit, so the message asks for an
// egress target instead of claiming the pool has no usable exit.
func TestPoolTestOnlySidecarWithoutTargetNamesEgress(t *testing.T) {
	svc := newPoolScanService(t, []contract.Record{scanSidecarRecord("x-hy", 0)}, nil, nil)
	_, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest})
	if err == nil {
		t.Fatal("tcping of a sidecar-only pool returned success, want a clear failure")
	}
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage || opErr.Kind != contract.InvalidDestination {
		t.Fatalf("error = %v, want an invalid_destination usage failure", err)
	}
	if strings.Contains(opErr.Message, "no usable exit") {
		t.Fatalf("message = %q, want it to acknowledge the usable sidecar exits", opErr.Message)
	}
	if !strings.Contains(opErr.Message, "hysteria2") || !strings.Contains(opErr.Message, "egress target") ||
		!strings.Contains(opErr.Message, "pool real-delay --target <host:port>") {
		t.Fatalf("message = %q, want it to point at an egress target", opErr.Message)
	}
}

// TestPoolTestEmptyPoolKeepsNoUsableMessage keeps the original wording when the
// usable set really is empty.
func TestPoolTestEmptyPoolKeepsNoUsableMessage(t *testing.T) {
	svc := newPoolScanService(t, nil, nil, nil)
	_, err := svc.poolTest(context.Background(), Request{Op: OpPoolTest})
	if err == nil {
		t.Fatal("tcping of an empty pool returned success")
	}
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable || failure.Message != "no usable exit to test" {
		t.Fatalf("error = %v, want the true no-usable-exit message", err)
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
		t.Fatalf("tcping --exit x-hy without a target returned %+v, want a usage failure", data)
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
		t.Fatalf("rejected tcping wrote health: %+v", after.State.Health)
	}
}
