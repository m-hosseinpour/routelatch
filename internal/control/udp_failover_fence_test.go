package control

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/frontend"
	"routelatch/internal/pool"
)

// failoverFenceService seeds one approved IP rule and two usable exits, then
// builds the real pool.Dialer behind the production policy fence.
func failoverFenceService(t *testing.T) (*Service, *pool.Dialer, *fencedPool) {
	t.Helper()
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Rules = []contract.Rule{{
			ID: "r-udp-fence", Kind: contract.RuleIP,
			Addr: netip.MustParseAddr("203.0.113.9"), Origin: contract.RuleOriginUser,
		}}
		state.Records = []contract.Record{
			{
				ID: "x-a", DedupeKey: "sha256:x-a", Protocol: contract.ProtocolVLESS,
				Server: "127.0.0.1", Port: 443, Transport: contract.TransportRaw,
				Security: contract.SecurityNone, Status: contract.RecordUnknown,
			},
			{
				ID: "x-b", DedupeKey: "sha256:x-b", Protocol: contract.ProtocolVLESS,
				Server: "127.0.0.1", Port: 443, Transport: contract.TransportRaw,
				Security: contract.SecurityNone, Status: contract.RecordUnknown, Order: 1,
			},
		}
		state.PolicyVersion++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)
	inner := pool.NewDialer(func() (contract.Snapshot, bool) {
		return svc.Snapshot(), true
	}, nil, svc.now)
	fenced := &fencedPool{svc: svc, inner: inner}
	svc.pool = fenced
	return svc, inner, fenced
}

func TestFencedPreviewUDPExitRejectsStaleAndCanceled(t *testing.T) {
	svc, inner, fenced := failoverFenceService(t)
	req := contract.PoolDialRequest{
		Destination: dest(t, "203.0.113.9:443"), PolicyVersion: svc.Snapshot().State.PolicyVersion,
	}
	first, err := fenced.SelectUDPExit(context.Background(), req)
	if err != nil || first != "x-a" {
		t.Fatalf("initial exit = %q, %v; want x-a", first, err)
	}
	next, err := fenced.PreviewUDPExit(context.Background(), req, first)
	if err != nil || next != "x-b" {
		t.Fatalf("preview exit = %q, %v; want x-b", next, err)
	}
	if got := inner.Current(); got != first {
		t.Fatalf("preview changed the shared current exit to %q", got)
	}

	stale := req
	stale.PolicyVersion--
	_, err = fenced.PreviewUDPExit(context.Background(), stale, first)
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.Canceled {
		t.Fatalf("stale preview error = %v, want a Canceled policy fence", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = fenced.PreviewUDPExit(canceled, req, first)
	if !errors.As(err, &failure) || failure.Kind != contract.Canceled {
		t.Fatalf("canceled preview error = %v, want Canceled", err)
	}
	if got := inner.Current(); got != first {
		t.Fatalf("a stale/canceled preview changed the shared current exit to %q", got)
	}
}

// blockingRefusalEngine reports every open as an explicit capability refusal
// and holds the first one until the test releases it.
type blockingRefusalEngine struct {
	mu      sync.Mutex
	opens   int
	entered chan struct{}
	release chan struct{}
}

func (e *blockingRefusalEngine) OpenUDPFlow(context.Context, engine.UDPFlowRequest) (engine.UDPFlow, error) {
	e.mu.Lock()
	e.opens++
	first := e.opens == 1
	e.mu.Unlock()
	if first {
		close(e.entered)
		<-e.release
	}
	return nil, &engine.UDPFlowError{
		Failure:    &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "no udp"},
		Counter:    contract.UDPCounterBlockedCapability,
		Capability: true,
	}
}

func (e *blockingRefusalEngine) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.opens
}

// TestUDPFailoverStaleFencedPreviewDoesNotRetry drives a real frontend flow
// whose policy version moves after the first open refusal. The real
// fencedPool.PreviewUDPExit must reject the stale preview, so the frontend
// makes no retry and counts the one blocked datagram exactly once.
func TestUDPFailoverStaleFencedPreviewDoesNotRetry(t *testing.T) {
	svc, inner, fenced := failoverFenceService(t)
	eng := &blockingRefusalEngine{entered: make(chan struct{}), release: make(chan struct{})}
	sink := &udpTestCounterSink{}
	fe, err := frontend.New(frontend.Options{
		Router: routerView{s: svc}, Pool: &fakePool{},
		Direct: &countingDirect{inner: newDirectDialer(nil, nil)}, Registry: svc.reg,
		UDPMode:     func() contract.UDPMode { return contract.UDPModeOnBlock },
		UDPFailover: func() bool { return true },
		UDPEngine:   eng, UDPSelector: fenced,
		UDPDirect:   udpLoopbackDirect{addr: echoUDP(t)},
		UDPCounters: sink,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fe.Start("127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fe.Stop(context.Background()) })
	svc.fe = fe
	svc.listenersOpen = true
	svc.httpAddr = fe.HTTPAddr().String()
	svc.socksAddr = fe.SOCKSAddr().String()

	controlConn, relay, ok := udpAssociate(t, svc.socksAddr)
	if !ok {
		t.Fatal("UDP association was refused")
	}
	defer controlConn.Close()
	client, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	datagram := append([]byte{0, 0, 0, 1, 203, 0, 113, 9, 0x01, 0xbb}, []byte("rl-udp-stale-fence")...)
	if _, err := client.Write(datagram); err != nil {
		t.Fatal(err)
	}
	select {
	case <-eng.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the first open refusal never started")
	}

	// Move the published policy past the version the flow was admitted under.
	if _, _, err := svc.mutateAndCommit(context.Background(), func(state *contract.State) error {
		state.PolicyVersion++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(eng.release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if sink.get(contract.UDPCounterBlockedCapability) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := eng.count(); got != 1 {
		t.Fatalf("stale fenced preview retried: opens = %d, want 1", got)
	}
	if got := sink.get(contract.UDPCounterFailoverAttempts); got != 0 {
		t.Fatalf("failover_attempts = %d, want 0 on a stale PolicyVersion", got)
	}
	if got := sink.get(contract.UDPCounterBlockedCapability); got != 1 {
		t.Fatalf("blocked_capability = %d, want 1", got)
	}
	if got := inner.Current(); got != "x-a" {
		t.Fatalf("the stale preview changed the shared current exit to %q", got)
	}
}
