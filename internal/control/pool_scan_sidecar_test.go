package control

import (
	"context"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

// scanSidecarRecord is a dialable hysteria2 exit: the pool reaches it through
// the sing-box sidecar, so a TCP transport probe proves nothing about it.
func scanSidecarRecord(id string, order int) contract.Record {
	r := scanRecord(id, order)
	r.Protocol = contract.ProtocolHysteria2
	r.Server = "hy.example.com"
	r.Port = 443
	r.Security = contract.SecurityTLS
	r.Credentials = contract.Credentials{Password: "auth-secret"}
	return r
}

// scanProbeConn is one first-byte read without a kernel socket.
type scanProbeConn struct {
	data []byte
}

func (c *scanProbeConn) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.data)
	c.data = c.data[n:]
	return n, nil
}

func (c *scanProbeConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *scanProbeConn) Close() error                     { return nil }
func (c *scanProbeConn) LocalAddr() net.Addr              { return scanProbeAddr{} }
func (c *scanProbeConn) RemoteAddr() net.Addr             { return scanProbeAddr{} }
func (c *scanProbeConn) SetDeadline(time.Time) error      { return nil }
func (c *scanProbeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *scanProbeConn) SetWriteDeadline(time.Time) error { return nil }

type scanProbeAddr struct{}

func (scanProbeAddr) Network() string { return "tcp" }
func (scanProbeAddr) String() string  { return "scan" }

type scanPoolDialer func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)

func (f scanPoolDialer) DialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return f(ctx, req)
}

func newPoolScanService(t *testing.T, records []contract.Record, targets []string,
	poolFn func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)) *Service {
	t.Helper()
	return newPoolScanServiceWithDial(t, records, targets, poolFn, nil)
}

func newPoolScanServiceWithDial(t *testing.T, records []contract.Record, targets []string,
	poolFn func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error),
	dialFn func(context.Context, string, string) (net.Conn, error)) *Service {
	t.Helper()
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(context.Background(), func(state *contract.State) error {
		state.Records = records
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.Probes.Targets = targets
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)
	byID := make(map[contract.ExitID]contract.Record, len(records))
	for _, rec := range records {
		byID[contract.ExitID(rec.ID)] = rec
	}
	var dialer contract.PoolDialer
	if poolFn != nil {
		dialer = scanPoolDialer(poolFn)
	}
	if dialFn == nil {
		dialFn = func(context.Context, string, string) (net.Conn, error) {
			client, server := net.Pipe()
			_ = server.Close()
			return client, nil
		}
	}
	engine := probes.NewEngine(probes.Options{
		Pool:       dialer,
		Record:     func(id contract.ExitID) (contract.Record, bool) { rec, ok := byID[id]; return rec, ok },
		AllRecords: func() []contract.Record { return records },
		Mode:       func() contract.Mode { return contract.ModeTargeted },
		Clock:      time.Now,
		Dial:       dialFn,
	})
	svc.prober = engine
	t.Cleanup(engine.Close)
	return svc
}

// TestPoolScanSkipsSidecarWithoutEgressTarget is the scan honesty case: a
// hysteria2 exit with no configured egress target cannot be verified, so the
// scan must not run a TCP transport probe, must not cool it, and must not count
// it as checked.
func TestPoolScanSkipsSidecarWithoutEgressTarget(t *testing.T) {
	records := []contract.Record{scanSidecarRecord("x-hy", 0), scanRecord("x-socks", 1)}
	svc := newPoolScanService(t, records, nil, nil)

	data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
	if err != nil {
		t.Fatal(err)
	}
	if data.Tested != 1 || data.Skipped != 1 || data.Total != 2 || data.Next != -1 {
		t.Fatalf("scan = %+v, want 1 tested, 1 skipped, 2 total, complete", data)
	}
	if len(data.Results) != 1 || data.Results[0].Exit != "x-socks" || data.Results[0].Kind != contract.ProbeTransport {
		t.Fatalf("rows = %+v, want only the socks5 transport row", data.Results)
	}

	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := healthOfState(after.State, "x-hy"); ok {
		t.Fatalf("skipped sidecar exit gained health: %+v", after.State.Health)
	}
	if h, ok := healthOfState(after.State, "x-socks"); !ok || h.TransportSuccessAt.IsZero() {
		t.Fatalf("socks5 health = %+v (present %t), want transport evidence", h, ok)
	}
	for _, rec := range after.State.Records {
		if rec.Status != contract.RecordUnknown {
			t.Fatalf("record %s status = %s, want unknown", rec.ID, rec.Status)
		}
	}
	counts := pool.Build(after.State, time.Now()).Counts()
	if counts.Unknown != 2 || counts.Cooling != 0 || counts.Healthy != 0 {
		t.Fatalf("counts = %+v, want two unknown and nothing cooling", counts)
	}
}

// TestPoolScanSidecarUsesEgressOnly verifies that a configured egress target
// lets the scan verify a hysteria2 exit without a TCP transport probe, while a
// non-sidecar exit keeps its transport row.
func TestPoolScanSidecarUsesEgressOnly(t *testing.T) {
	records := []contract.Record{scanSidecarRecord("x-hy", 0), scanRecord("x-socks", 1)}
	var egress []contract.ExitID
	svc := newPoolScanService(t, records, []string{"a.example.com:443"},
		func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			egress = append(egress, req.Exit)
			return contract.PoolDialResult{Conn: &scanProbeConn{data: []byte{1}}, Exit: req.Exit}, nil
		})

	data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
	if err != nil {
		t.Fatal(err)
	}
	if data.Tested != 2 || data.Skipped != 0 || data.Total != 2 || data.Next != -1 {
		t.Fatalf("scan = %+v, want both exits checked and complete", data)
	}
	kinds := map[contract.ExitID]map[contract.ProbeKind]bool{}
	for _, row := range data.Results {
		if kinds[row.Exit] == nil {
			kinds[row.Exit] = map[contract.ProbeKind]bool{}
		}
		kinds[row.Exit][row.Kind] = true
	}
	if kinds["x-hy"][contract.ProbeTransport] {
		t.Fatalf("sidecar exit has a transport row: %+v", data.Results)
	}
	if !kinds["x-hy"][contract.ProbeEgress] {
		t.Fatalf("sidecar exit has no egress row: %+v", data.Results)
	}
	if !kinds["x-socks"][contract.ProbeTransport] || !kinds["x-socks"][contract.ProbeEgress] {
		t.Fatalf("socks5 rows = %+v, want transport and egress", data.Results)
	}
	found := false
	for _, exit := range egress {
		if exit == "x-hy" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no egress probe reached the sidecar exit: %v", egress)
	}

	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	hy, ok := healthOfState(after.State, "x-hy")
	if !ok || hy.Status != contract.HealthHealthy {
		t.Fatalf("sidecar health = %+v (present %t), want healthy egress evidence", hy, ok)
	}
	socks, ok := healthOfState(after.State, "x-socks")
	if !ok || socks.Status != contract.HealthHealthy || socks.TransportSuccessAt.IsZero() {
		t.Fatalf("socks5 health = %+v (present %t), want healthy egress plus transport evidence", socks, ok)
	}
	counts := pool.Build(after.State, time.Now()).Counts()
	if counts.Healthy != 2 || counts.Unknown != 0 || counts.Cooling != 0 || counts.Usable != 2 {
		t.Fatalf("counts = %+v, want two healthy exits and nothing cooling", counts)
	}
}

// TestPoolScanRefusedTCPStillCoolsNonSidecar keeps the enforcement for a
// protocol whose real transport endpoint is the TCP port: scan must still cool
// it on an attributable transport failure.
func TestPoolScanRefusedTCPStillCoolsNonSidecar(t *testing.T) {
	records := []contract.Record{scanRecord("x-socks", 0)}
	svc := newPoolScanServiceWithDial(t, records, nil, nil,
		func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})

	data, err := svc.poolScan(context.Background(), Request{Op: OpPoolScan})
	if err != nil {
		t.Fatal(err)
	}
	if data.Tested != 1 || data.Skipped != 0 || data.Next != -1 || len(data.Results) != 1 {
		t.Fatalf("scan = %+v, want one checked exit", data)
	}
	if data.Results[0].Failure != contract.ExitUnreachable {
		t.Fatalf("row = %+v, want an attributable exit_unreachable", data.Results[0])
	}

	after, err := svc.store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	h, ok := healthOfState(after.State, "x-socks")
	if !ok || h.Status != contract.HealthCooling || h.ConsecutiveFailures != 1 {
		t.Fatalf("socks5 health = %+v (present %t), want cooling after a refused TCP transport", h, ok)
	}
	counts := pool.Build(after.State, time.Now()).Counts()
	if counts.Cooling != 1 || counts.Unknown != 0 || counts.Usable != 0 {
		t.Fatalf("counts = %+v, want one cooling, unusable exit", counts)
	}
}

func healthOfState(st contract.State, exit contract.ExitID) (contract.ExitHealth, bool) {
	for _, h := range st.Health {
		if h.Exit == exit {
			return h, true
		}
	}
	return contract.ExitHealth{}, false
}
