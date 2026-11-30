package control

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"

	"routelatch/internal/contract"
)

// TestPoolScanDoesNotDisturbLiveDirectTraffic runs repeated real `pool.scan`
// mutations against the same service that is serving direct HTTP CONNECT
// tunnels. It is the in-process companion to the acceptance test: the race
// detector observes the scan writer and the frontend's direct path together.
// The scan may write health only; it must not change mode, policy version or
// listeners, and live direct tunnels must keep echoing.
func TestPoolScanDoesNotDisturbLiveDirectTraffic(t *testing.T) {
	records := []contract.Record{scanRecord("x-a", 0), scanRecord("x-b", 1), scanRecord("x-c", 2)}
	svc, _, _ := newScanService(t, records)
	echoAddr, stopEcho := startEcho(t)
	defer stopEcho()
	attachFrontend(t, svc, &fakePool{}, &countingDirect{inner: newDirectDialer(nil, nil)})

	before := svc.Snapshot()
	version := before.State.PolicyVersion
	mode := before.State.Mode

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			if _, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan}); err != nil {
				t.Errorf("pool.scan during live direct traffic: %v", err)
				return
			}
		}
	}()

	for i := 0; i < 25; i++ {
		conn, br, resp := connectThrough(t, svc.httpAddr, echoAddr)
		if resp.StatusCode != 200 {
			_ = conn.Close()
			t.Fatalf("request %d: CONNECT status=%d", i, resp.StatusCode)
		}
		payload := fmt.Sprintf("scan-live-%d", i)
		if _, err := io.WriteString(conn, payload); err != nil {
			_ = conn.Close()
			t.Fatalf("request %d: write: %v", i, err)
		}
		buf := make([]byte, len(payload))
		if _, err := io.ReadFull(br, buf); err != nil {
			_ = conn.Close()
			t.Fatalf("request %d: read: %v", i, err)
		}
		if string(buf) != payload {
			_ = conn.Close()
			t.Fatalf("request %d: echo=%q, want %q", i, buf, payload)
		}
		_ = conn.Close()
	}
	cancel()
	wg.Wait()

	after := svc.Snapshot()
	if after.State.Mode != mode {
		t.Fatalf("scan changed mode: %s→%s", mode, after.State.Mode)
	}
	if after.State.PolicyVersion != version {
		t.Fatalf("scan changed policy version: %d→%d", version, after.State.PolicyVersion)
	}
	if !svc.listenersOpen {
		t.Fatal("scan closed the traffic listeners")
	}
	if len(after.State.Health) == 0 {
		t.Fatal("scan did not write any health evidence; the concurrency check would be vacuous")
	}
}
