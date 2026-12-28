package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// staticSidecar is a minimal runtime for the UDP handoff tests. The real
// process is only started by TestHysteria2UDPRealSidecarBinary; here the
// handoff points at a loopback SOCKS5 peer or a closed port so the engine's
// dispatch and refusal mapping can be exercised offline.
type staticSidecar struct {
	handoff contract.SidecarHandoff
	ok      bool
}

func (s *staticSidecar) Sync(context.Context, []contract.SidecarExit) error { return nil }
func (s *staticSidecar) Handoff(string) (contract.SidecarHandoff, bool) {
	return s.handoff, s.ok
}
func (s *staticSidecar) Healthy() bool              { return s.ok }
func (s *staticSidecar) Stop(context.Context) error { return nil }

func startEngineWithSidecar(t *testing.T, sidecar contract.SidecarRuntime, rec contract.Record) *engine.Engine {
	t.Helper()
	e, err := engine.Start(engine.Options{External: newTestExternal(t),
		Exits:         []contract.Record{rec},
		PolicyVersion: 1,
		LogLevel:      "none",
		Sidecar:       sidecar,
	})
	if err != nil {
		t.Fatalf("start engine: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.Stop(ctx)
	})
	return e
}

func handoffAt(address string) contract.SidecarHandoff {
	return contract.SidecarHandoff{Address: address, Username: "u", Password: "p"}
}

// TestHysteria2UDPUsesSidecarHandoff routes a hysteria2 datagram flow through
// the sidecar's mixed inbound. The handoff is a local SOCKS5 peer that
// implements UDP ASSOCIATE, so this covers the dispatch decision and the reuse
// of the J-4b client without the real executable.
func TestHysteria2UDPUsesSidecarHandoff(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{requireAuth: true, user: "u", pass: "p"})
	sidecar := &staticSidecar{
		handoff: handoffAt(net.JoinHostPort("127.0.0.1", strconv.Itoa(int(p.port())))),
		ok:      true,
	}
	e := startEngineWithSidecar(t, sidecar, hysteria2Record("x-hy-udp"))

	flow := openSocksUDPFlow(t, e, "x-hy-udp", domainDestination("canary-udp.example", 9999))
	exchangeUDP(t, flow, []byte("hysteria2-udp"))

	req, ok := p.request()
	if !ok {
		t.Fatalf("the sidecar inbound saw no request")
	}
	if req.cmd != 0x03 || req.user != "u" || req.password != "p" {
		t.Fatalf("request = %+v, want an authenticated UDP ASSOCIATE", req)
	}
	target, ok := p.udpTarget()
	if !ok || target.atyp != 0x03 || target.host != "canary-udp.example" || target.port != 9999 {
		t.Fatalf("datagram header = %#x %s:%d, want domain canary-udp.example:9999", target.atyp, target.host, target.port)
	}
}

// TestHysteria2UDPRefusalMapsToBlockedCapability proves an explicit UDP
// ASSOCIATE refusal from the sidecar inbound becomes blocked_capability without
// creating a capability-cache entry: the hysteria2 exit itself was not proven
// incapable, and a restarted sidecar must be usable again.
func TestHysteria2UDPRefusalMapsToBlockedCapability(t *testing.T) {
	p := newSocksPeer(t, socksPeerConfig{replyCode: 0x07})
	sidecar := &staticSidecar{
		handoff: handoffAt(net.JoinHostPort("127.0.0.1", strconv.Itoa(int(p.port())))),
		ok:      true,
	}
	e := startEngineWithSidecar(t, sidecar, hysteria2Record("x-hy-refuse"))

	_, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
		Exit:          "x-hy-refuse",
		Target:        contract.DialTarget{Destination: domainDestination("canary-refuse.example", 443)},
		PolicyVersion: 1,
	})
	var flowErr *engine.UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not a *engine.UDPFlowError", err)
	}
	if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
		t.Fatalf("refusal = %+v, want blocked_capability without a cache claim", flowErr)
	}
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
		t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
	}
	if e.UDPIncapableForTest("x-hy-refuse", 443) {
		t.Fatalf("the sidecar's refusal was cached as an exit capability gap")
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
}

// TestHysteria2UDPSidecarDownMapsToBlockedCapability covers the two local
// failure shapes: a runtime that publishes no handoff after it became
// unhealthy, and a handoff whose process is gone (TCP connection refused).
func TestHysteria2UDPSidecarDownMapsToBlockedCapability(t *testing.T) {
	closed := freePort(t)
	for _, tc := range []struct {
		name    string
		sidecar *staticSidecar
	}{
		{name: "no handoff", sidecar: &staticSidecar{ok: false}},
		{name: "process gone", sidecar: &staticSidecar{handoff: handoffAt(net.JoinHostPort("127.0.0.1", strconv.Itoa(int(closed)))), ok: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := startEngineWithSidecar(t, tc.sidecar, hysteria2Record("x-hy-down"))
			_, err := e.OpenUDPFlow(context.Background(), engine.UDPFlowRequest{
				Exit:          "x-hy-down",
				Target:        contract.DialTarget{Destination: domainDestination("canary-down.example", 443)},
				PolicyVersion: 1,
			})
			var flowErr *engine.UDPFlowError
			if !errors.As(err, &flowErr) {
				t.Fatalf("error %v is not a *engine.UDPFlowError", err)
			}
			if flowErr.Counter != contract.UDPCounterBlockedCapability || flowErr.Capability {
				t.Fatalf("error = %+v, want a transient blocked_capability", flowErr)
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 0 {
				t.Fatalf("blocked_capability = %d, want 0 for a refused open", got)
			}
			if e.UDPIncapableForTest("x-hy-down", 443) {
				t.Fatalf("a sidecar outage was cached as an exit capability gap")
			}
		})
	}
}

// TestHysteria2UDPRealSidecarBinary exercises the pinned sing-box binary's
// mixed inbound with the engine's real sidecar UDP path. It is loopback-only
// and offline: the generated document routes to a direct outbound, so no
// hysteria2 server is needed. The test skips when dist/singbox is absent, which
// keeps the default suite green on a machine without the packaged binary.
func TestHysteria2UDPRealSidecarBinary(t *testing.T) {
	binary := sidecarBinaryForUDP(t)
	echo := udpEchoPeer(t)
	port := freePort(t)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))

	config := fmt.Sprintf(`{
  "log": {"disabled": true},
  "inbounds": [{
    "type": "mixed",
    "tag": "rl-in-test",
    "listen": "127.0.0.1",
    "listen_port": %d,
    "users": [{"username": "u", "password": "p"}],
    "set_system_proxy": false
  }],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "route": {"rules": [{"inbound": ["rl-in-test"], "action": "route", "outbound": "direct"}], "final": "direct"}
}`, port)
	path := filepath.Join(t.TempDir(), "sing-box.json")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatalf("write sidecar config: %v", err)
	}

	cmd := exec.Command(binary, "run", "-c", path)
	// Never record the sidecar's logs: they can name destinations (D21).
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sing-box: %v", err)
	}
	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-done:
			t.Fatalf("the sidecar exited before it was ready: %v", waitErr)
		default:
		}
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("the sidecar did not listen in time: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	sidecar := &staticSidecar{handoff: handoffAt(address), ok: true}
	e := startEngineWithSidecar(t, sidecar, hysteria2Record("x-hy-real"))
	flow := openSocksUDPFlow(t, e, "x-hy-real", ipDestination(uint16(echo.Port)))
	exchangeUDP(t, flow, []byte("pinned-sidecar-udp"))
}

func sidecarBinaryForUDP(t *testing.T) string {
	t.Helper()
	path := strings.TrimSpace(os.Getenv("RL_ACCEPT_SINGBOX_EXEC"))
	if path == "" {
		path = filepath.Join("..", "..", "dist", "singbox", "sing-box-linux-amd64")
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		t.Skipf("the pinned sing-box binary is not present at %s; skipping the real sidecar UDP test", path)
	}
	out, err := exec.Command(path, "version").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "1.14.4") {
		t.Skipf("sing-box at %s is not the pinned 1.14.4 (%v); skipping the real sidecar UDP test", path, err)
	}
	return path
}
