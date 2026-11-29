package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/frontend"
)

// udpTestSelector always reports the pool path unavailable, so an approved
// destination in on-fallback takes the documented direct fallback without any
// real egress.
type udpTestSelector struct{}

func (udpTestSelector) SelectUDPExit(context.Context, contract.PoolDialRequest) (contract.ExitID, error) {
	return "", errors.New("test pool path unavailable")
}

// udpLoopbackDirect keeps the direct fallback offline: it connects a UDP
// socket to the test echo server regardless of the policy destination.
type udpLoopbackDirect struct{ addr *net.UDPAddr }

func (d udpLoopbackDirect) DialUDP(context.Context, contract.Destination) (net.Conn, error) {
	return net.DialUDP("udp", nil, d.addr)
}

type udpTestCounterSink struct {
	mu     sync.Mutex
	values map[contract.UDPCounter]uint64
}

func (s *udpTestCounterSink) Add(counter contract.UDPCounter, n uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = make(map[contract.UDPCounter]uint64)
	}
	s.values[counter] += n
}

func (s *udpTestCounterSink) get(counter contract.UDPCounter) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.values[counter]
}

// echoUDP starts a loopback UDP echo server so a fallback flow stays open
// without any external traffic.
func echoUDP(t *testing.T) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 64<<10)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], src)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr)
}

// attachUDPFrontend wires a real frontend with the UDP relay enabled. The
// engine is only a non-nil marker: the selector always fails before a pooled
// flow is opened, so tests never run engine UDP code.
func attachUDPFrontend(t *testing.T, svc *Service) (string, *udpTestCounterSink) {
	t.Helper()
	sink := &udpTestCounterSink{}
	fe, err := frontend.New(frontend.Options{
		Router: routerView{s: svc}, Pool: &fakePool{}, Direct: &countingDirect{inner: newDirectDialer(nil, nil)},
		Registry:    svc.reg,
		UDPMode:     svc.currentUDPMode,
		UDPEngine:   &engine.Engine{},
		UDPSelector: udpTestSelector{},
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
	return svc.socksAddr, sink
}

// udpAssociate completes a SOCKS5 UDP ASSOCIATE and returns the control
// connection and the relay address. A refused association returns ok=false.
func udpAssociate(t *testing.T, socksAddr string) (net.Conn, *net.UDPAddr, bool) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", socksAddr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	_ = conn.SetDeadline(deadline)
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if head[1] != 0 {
		conn.Close()
		return nil, nil, false
	}
	addrLen := 4
	if head[3] == 0x04 {
		addrLen = 16
	}
	tail := make([]byte, addrLen+2)
	if _, err := io.ReadFull(conn, tail); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Time{})
	ip := net.IP(tail[:addrLen])
	port := int(tail[addrLen])<<8 | int(tail[addrLen+1])
	return conn, &net.UDPAddr{IP: ip, Port: port}, true
}

func udpFlowCount(svc *Service) int {
	n := 0
	for _, ci := range svc.reg.Snapshot() {
		if ci.Kind == contract.ConnSOCKS5UDP {
			n++
		}
	}
	return n
}

func waitUDPFlows(t *testing.T, svc *Service, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if udpFlowCount(svc) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("UDP flow count = %d, want %d", udpFlowCount(svc), want)
}

// TestConfigSetUDPModeValidInvalidAndPersists pins the CLI-facing contract:
// an unknown value is a usage error with nothing applied or stored, and a
// valid value is persisted, returned by config get and reported by status.
func TestConfigSetUDPModeValidInvalidAndPersists(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)

	if _, err := svc.configSet(ctx, "udp_mode", "direct"); err == nil {
		t.Fatal("config set udp_mode=direct succeeded")
	} else {
		var opErr *OpError
		if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
			t.Fatalf("invalid udp_mode error = %v, want a usage error", err)
		}
	}
	if got := svc.Snapshot().Config.UDPMode; got != contract.DefaultUDPMode {
		t.Fatalf("invalid set changed udp_mode to %q", got)
	}
	if _, err := os.Stat(paths.Config); err == nil {
		raw, _ := os.ReadFile(paths.Config)
		if strings.Contains(string(raw), "udp_mode") {
			t.Fatalf("invalid set persisted a udp_mode: %s", raw)
		}
	}

	data, err := svc.configSet(ctx, "udp_mode", "on-fallback")
	if err != nil {
		t.Fatal(err)
	}
	if data.Values.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("config set returned udp_mode=%q", data.Values.UDPMode)
	}
	if data.Notice == "" {
		t.Fatal("config set udp_mode gave no notice about the TUN route")
	}
	raw, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"udp_mode": "on-fallback"`) {
		t.Fatalf("config file lacks the persisted udp_mode: %s", raw)
	}
	get, err := svc.configGet()
	if err != nil {
		t.Fatal(err)
	}
	if get.Values.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("config get udp_mode=%q", get.Values.UDPMode)
	}
	rawGet, err := json.Marshal(get)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawGet), `"udp_mode":"on-fallback"`) {
		t.Fatalf("config get JSON lacks udp_mode: %s", rawGet)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("status udp_mode=%q", status.UDPMode)
	}
}

// TestConfigSetUDPModeRollsBackOnPersistFailure pins §11.2 guarantee 3 for the
// part this build owns: the live relay is applied first, and a failed config
// write restores the previous mode instead of leaving config and relay apart.
func TestConfigSetUDPModeRollsBackOnPersistFailure(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	socksAddr, _ := attachUDPFrontend(t, svc)

	controlConn, _, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("initial UDP association was refused in on-block mode")
	}
	defer controlConn.Close()

	configDir := filepath.Dir(paths.Config)
	if err := os.Chmod(configDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(configDir, 0o700) })

	if _, err := svc.configSet(ctx, "udp_mode", "off"); err == nil {
		t.Fatal("config set succeeded although the config write must fail")
	}
	if got := svc.Snapshot().Config.UDPMode; got != contract.DefaultUDPMode {
		t.Fatalf("failed persist changed udp_mode to %q", got)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.UDPMode != contract.DefaultUDPMode {
		t.Fatalf("status udp_mode=%q after rollback", status.UDPMode)
	}
	if svc.udpModeMismatch {
		t.Fatal("a successful rollback left the mismatch flag set")
	}
	// The relay must be back on on-block, so a new association is accepted.
	after, _, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("UDP association refused after the rollback; the relay stayed off")
	}
	after.Close()
}

// TestConfigSetUDPModeClosesFallbackFlowsLive proves the live switch reaches
// the relay through `config set udp_mode` and reports its closes in the op
// response like the mode/rule operations: an on-fallback flow is closed when
// the mode moves to on-block.
func TestConfigSetUDPModeClosesFallbackFlowsLive(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	socksAddr, sink := attachUDPFrontend(t, svc)

	if _, err := svc.addRule(ctx, Request{Op: OpRulesAdd, Input: "203.0.113.9", RuleKind: "ip"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.configSet(ctx, "udp_mode", "on-fallback"); err != nil {
		t.Fatal(err)
	}
	controlConn, relay, ok := udpAssociate(t, socksAddr)
	if !ok {
		t.Fatal("UDP association was refused in on-fallback mode")
	}
	defer controlConn.Close()

	client, err := net.DialUDP("udp", nil, relay)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	datagram := []byte{0, 0, 0, 1, 203, 0, 113, 9, 0x01, 0xbb}
	datagram = append(datagram, []byte("rl-udp-flow")...)
	if _, err := client.Write(datagram); err != nil {
		t.Fatal(err)
	}
	waitUDPFlows(t, svc, 1)
	if sink.get(contract.UDPCounterPolicyFallbacks) != 1 {
		t.Fatalf("policy_fallbacks = %d, want 1", sink.get(contract.UDPCounterPolicyFallbacks))
	}

	data, err := svc.configSet(ctx, "udp_mode", "on-block")
	if err != nil {
		t.Fatal(err)
	}
	if data.Closed == nil || data.Closed.Count != 1 {
		t.Fatalf("config set close report = %+v, want one closed flow", data.Closed)
	}
	waitUDPFlows(t, svc, 0)
}

// TestStatusUDPCountersOwnerAvailability pins the null-versus-zero rule: an
// unavailable owner is null, never a fabricated zero, and the TUN-owned
// counters have no owner until J-3.
func TestStatusUDPCountersOwnerAvailability(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status.UDPCounters) != len(contract.EngineUDPCounters())+len(contract.TunServiceUDPCounters()) {
		t.Fatalf("udp_counters has %d keys, want every documented counter", len(status.UDPCounters))
	}
	for _, id := range append(contract.EngineUDPCounters(), contract.TunServiceUDPCounters()...) {
		if status.UDPCounters[id] != nil {
			t.Fatalf("%s = %v without an owner, want null", id, *status.UDPCounters[id])
		}
	}

	eng := &engine.Engine{}
	eng.UDPCounters().Add(contract.UDPCounterBlockedPool, 3)
	svc.engine = eng
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := status.UDPCounters[contract.UDPCounterBlockedPool]; got == nil || *got != 3 {
		t.Fatalf("blocked_pool = %v, want 3", got)
	}
	if got := status.UDPCounters[contract.UDPCounterBlockedFrag]; got == nil || *got != 0 {
		t.Fatalf("blocked_frag = %v, want 0 from a live engine", got)
	}
	for _, id := range contract.TunServiceUDPCounters() {
		if status.UDPCounters[id] != nil {
			t.Fatalf("%s = %v without a TUN owner, want null", id, *status.UDPCounters[id])
		}
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"blocked_pool":3`) || !strings.Contains(string(raw), `"blocked_engine_down":null`) {
		t.Fatalf("udp_counters JSON shape is wrong: %s", raw)
	}

	svc.stopped = true
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range append(contract.EngineUDPCounters(), contract.TunServiceUDPCounters()...) {
		if status.UDPCounters[id] != nil {
			t.Fatalf("%s = %v while stopped, want null", id, *status.UDPCounters[id])
		}
	}
}

// TestStatusShowsUDPModeRollbackMismatch covers the failed-rollback branch: it
// must remain visible instead of a silent success, including while stopped.
func TestStatusShowsUDPModeRollbackMismatch(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)

	svc.udpModeMismatch = true
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !warningsContain(status.Warnings, udpModeMismatchWarning) {
		t.Fatalf("warnings=%v, want the rollback mismatch", status.Warnings)
	}
	svc.stopped = true
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !warningsContain(status.Warnings, udpModeMismatchWarning) {
		t.Fatalf("stopped warnings=%v, want the rollback mismatch to stay visible", status.Warnings)
	}
	svc.udpModeMismatch = false
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, udpModeMismatchWarning) {
		t.Fatalf("warnings=%v, want the mismatch cleared", status.Warnings)
	}
}

// TestStatusUDPWarningsWindowAndStatics covers the 60s window and the static
// warnings computable before J-3.
func TestStatusUDPWarningsWindowAndStatics(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	st, paths := newServiceStore(t)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })

	svc.noteUDPWarning(contract.UDPWarningBlocked)
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningBlocked)) {
		t.Fatalf("warnings=%v, want udp_blocked", status.Warnings)
	}
	now = now.Add(61 * time.Second)
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningBlocked)) {
		t.Fatalf("warnings=%v, want udp_blocked to expire after 60s", status.Warnings)
	}

	// A fallback warning recorded in on-block is not true for that mode.
	svc.noteUDPWarning(contract.UDPWarningDirectFallback)
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningDirectFallback)) {
		t.Fatalf("on-block status claimed a fallback: %v", status.Warnings)
	}

	// With the relay available, the two static identity warnings hold.
	svc.listenersOpen = true
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningECHIPOnly)) {
		t.Fatalf("warnings=%v, want udp_ech_ip_only", status.Warnings)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningUnapprovedDirect)) {
		t.Fatalf("warnings=%v, want udp_unapproved_direct in targeted mode", status.Warnings)
	}
	// Warnings that need the J-3 applied-route/lease view are not emitted yet.
	for _, future := range []contract.UDPWarning{
		contract.UDPWarningDirectUnexpected, contract.UDPWarningDirectEngineDown,
		contract.UDPWarningTunBlocked, contract.UDPWarningTunModeMismatch,
	} {
		if warningsContain(status.Warnings, string(future)) {
			t.Fatalf("status emitted %s before J-3: %v", future, status.Warnings)
		}
	}
}

// TestUDPDirectWarnOnlyWithCoverage pins udp_direct: it is true only for
// udp_mode=off while TUN coverage is actually on, and never in stopped mode.
func TestUDPDirectWarnOnlyWithCoverage(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled, IPv6: true,
	}}
	svc, _, _, _ := newTunService(t, rt)
	if _, err := svc.configSet(ctx, "udp_mode", "off"); err != nil {
		t.Fatal(err)
	}

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !warningsContain(status.Warnings, string(contract.UDPWarningDirect)) {
		t.Fatalf("warnings=%v, want udp_direct with TUN on and mode=off", status.Warnings)
	}

	rt.mu.Lock()
	rt.status.State = contract.TunOff
	rt.mu.Unlock()
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if warningsContain(status.Warnings, string(contract.UDPWarningDirect)) {
		t.Fatalf("warnings=%v, want no udp_direct without coverage", status.Warnings)
	}
}

// TestStoppedAndAllDirectDoNotClaimUDPCoverage pins requirement 4: a stopped
// service emits no UDP warning at all, and all-direct makes no UDP coverage
// claim.
func TestStoppedAndAllDirectDoNotClaimUDPCoverage(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled, IPv6: true,
	}}
	svc, _, _, _ := newTunService(t, rt)
	if _, err := svc.configSet(ctx, "udp_mode", "on-block"); err != nil {
		t.Fatal(err)
	}
	svc.noteUDPWarning(contract.UDPWarningBlocked)
	if _, err := svc.setMode(ctx, "all-direct"); err != nil {
		t.Fatal(err)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, claim := range []contract.UDPWarning{
		contract.UDPWarningDirect, contract.UDPWarningUnapprovedDirect, contract.UDPWarningBlocked,
	} {
		if warningsContain(status.Warnings, string(claim)) {
			t.Fatalf("all-direct status emitted %s: %v", claim, status.Warnings)
		}
	}

	if _, err := svc.setMode(ctx, "stopped"); err != nil {
		t.Fatal(err)
	}
	status, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, warning := range contract.UDPWarnings() {
		if warningsContain(status.Warnings, string(warning)) {
			t.Fatalf("stopped status emitted UDP warning %s: %v", warning, status.Warnings)
		}
	}
}

// TestStatusWarningsDoNotCarryUDPDestinations extends the D21 check to the new
// status fields and warning path.
func TestStatusWarningsDoNotCarryUDPDestinations(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	canary := "rl-udp-status-canary.invalid"
	if _, err := svc.reg.Register(contract.ConnSpec{
		ID: "udp-status-canary", Kind: contract.ConnSOCKS5UDP, Destination: dest(t, canary+":443"),
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Route: contract.RouteDirect,
			Reason: frontend.UDPDirectFallbackReason, PolicyVersion: 1,
		},
	}); err != nil {
		t.Fatal(err)
	}
	svc.noteUDPWarning(contract.UDPWarningDirectFallback)

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, err := json.Marshal(svc.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"status": string(statusJSON), "state": string(stateJSON)} {
		if strings.Contains(raw, canary) {
			t.Fatalf("%s exposed the UDP destination canary", name)
		}
	}
	for _, warning := range status.Warnings {
		if strings.Contains(warning, canary) {
			t.Fatalf("status warning exposed the UDP destination canary: %q", warning)
		}
	}
	logPath := filepath.Join(paths.LogDir, "routelatch.log")
	if raw, err := os.ReadFile(logPath); err == nil && strings.Contains(string(raw), canary) {
		t.Fatal("log file exposed the UDP destination canary")
	}
}
