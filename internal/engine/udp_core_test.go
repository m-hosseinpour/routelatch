package engine_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// These tests exercise the real core path: an engine child process with the
// pinned core as the exit, a loopback UDP echo peer as the destination, and the
// engine under test dialing through the exit with a UDP destination. They are
// local and offline; no public exit is contacted.

func udpEchoPeer(t *testing.T) *net.UDPAddr {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("udp echo: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], addr)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr)
}

func udpFlowRequest(exit contract.ExitID, target contract.Destination) engine.UDPFlowRequest {
	return engine.UDPFlowRequest{
		Exit:          exit,
		Target:        contract.DialTarget{Destination: target},
		PolicyVersion: 1,
	}
}

func expectUDPFlowError(t *testing.T, err error, counter contract.UDPCounter) *engine.UDPFlowError {
	t.Helper()
	var flowErr *engine.UDPFlowError
	if !errors.As(err, &flowErr) {
		t.Fatalf("error %v is not an *engine.UDPFlowError", err)
	}
	if counter != "" && flowErr.Counter != counter {
		t.Fatalf("counter = %q, want %q", flowErr.Counter, counter)
	}
	return flowErr
}

func TestUDPFlowThroughPinnedCore(t *testing.T) {
	cases := []struct {
		name string
		spec exitSpec
		rec  func(exitPort uint16, secret string) contract.Record
	}{
		{
			name: "vless",
			spec: exitSpec{Protocol: "vless"},
			rec: func(exitPort uint16, secret string) contract.Record {
				return vlessRecord("x-vless-udp", "127.0.0.1", exitPort, secret, nil)
			},
		},
		{
			name: "trojan",
			spec: exitSpec{Protocol: "trojan"},
			rec: func(exitPort uint16, secret string) contract.Record {
				return trojanRecord("x-trojan-udp", "127.0.0.1", exitPort, secret, nil)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := udpEchoPeer(t)
			secret := randomUUID(t)
			tc.spec.Port = int(freePort(t))
			if tc.spec.Protocol == "vless" {
				tc.spec.UUID = secret
			} else {
				tc.spec.Password = secret
			}
			exit := startExit(t, tc.spec)
			rec := tc.rec(uint16(exit.port), secret)
			e := startEngine(t, 1, rec)

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			flow, err := e.OpenUDPFlow(ctx, udpFlowRequest(contract.ExitID(rec.ID), ipDestination(uint16(echo.Port))))
			if err != nil {
				t.Fatalf("open UDP flow: %v", err)
			}
			defer flow.Close()

			for _, size := range []int{1, 1200, contract.UDPPayloadIPv4} {
				payload := make([]byte, size)
				for i := range payload {
					payload[i] = byte(i*7 + size)
				}
				if err := flow.Send(payload, time.Now().Add(3*time.Second)); err != nil {
					t.Fatalf("send %d bytes: %v", size, err)
				}
				buf := make([]byte, contract.UDPPayloadIPv4)
				n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
				if err != nil {
					t.Fatalf("recv %d bytes: %v", size, err)
				}
				if n != size || string(buf[:n]) != string(payload) {
					t.Fatalf("echo n=%d, want %d bytes", n, size)
				}
			}

			// The payload cap is drop + counter, not a silent truncation.
			err = flow.Send(make([]byte, contract.UDPPayloadIPv4+1), time.Now().Add(time.Second))
			flowErr := expectUDPFlowError(t, err, contract.UDPCounterBlockedPayload)
			if flowErr.Failure.Kind != contract.Unsupported {
				t.Fatalf("over-cap kind = %q", flowErr.Failure.Kind)
			}
			if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedPayload]; got != 1 {
				t.Fatalf("blocked_payload = %d, want 1", got)
			}

			// The flow survived the dropped datagram.
			if err := flow.Send([]byte("still here"), time.Now().Add(3*time.Second)); err != nil {
				t.Fatalf("send after a dropped datagram: %v", err)
			}
			buf := make([]byte, contract.UDPPayloadIPv4)
			n, err := flow.Recv(buf, time.Now().Add(5*time.Second))
			if err != nil || string(buf[:n]) != "still here" {
				t.Fatalf("echo after a dropped datagram = %q, %v", buf[:n], err)
			}

			if err := flow.Close(); err != nil {
				t.Fatalf("close: %v", err)
			}
		})
	}
}

func TestUDPVisionOn443IsCapabilityGap(t *testing.T) {
	uuid := randomUUID(t)
	rec := vlessRecord("x-vision", "127.0.0.1", 443, uuid, func(r *contract.Record) {
		r.Flow = "xtls-rprx-vision"
	})
	e := startEngine(t, 1, rec)

	// A canary destination: no part of it may reach the error text (D21).
	target := domainDestination("canary-udp-443.example", 443)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := e.OpenUDPFlow(ctx, udpFlowRequest("x-vision", target))
	if err == nil {
		t.Fatalf("VLESS vision accepted UDP/443 without the udp443 flow")
	}
	flowErr := expectUDPFlowError(t, err, contract.UDPCounterBlockedCapability)
	if !flowErr.Capability {
		t.Fatalf("error is not marked as a definitive capability gap")
	}
	if flowErr.Failure.Kind != contract.Unsupported || flowErr.Failure.Path != contract.PathPool {
		t.Fatalf("kind/path = %q/%q", flowErr.Failure.Kind, flowErr.Failure.Path)
	}
	if strings.Contains(strings.ToLower(err.Error()), "canary") {
		t.Fatalf("error leaked the destination: %q", err.Error())
	}
	if got := e.UDPCounters().Snapshot()[contract.UDPCounterBlockedCapability]; got != 1 {
		t.Fatalf("blocked_capability = %d, want 1", got)
	}
}

func TestUDPFlowUnknownExitIsPoolUnavailable(t *testing.T) {
	e := startEngine(t, 1)
	_, err := e.OpenUDPFlow(context.Background(), udpFlowRequest("missing", ipDestination(9999)))
	if err == nil {
		t.Fatalf("an unknown exit was dialed")
	}
	if kin := failureKind(t, err); kin != contract.PoolUnavailable {
		t.Fatalf("kind = %q, want pool_unavailable", kin)
	}
}
