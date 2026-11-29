package tun

import (
	"context"
	"encoding/binary"
	"io"
	"testing"
	"time"

	"github.com/xtls/xray-core/common/net"
	coretun "github.com/xtls/xray-core/proxy/tun"
)

// fakeTun satisfies the pinned Tun interface; these tests never start the read
// loop, they hand packets to Stack.Input directly.
type fakeTun struct{}

func (fakeTun) Start() error                        { return nil }
func (fakeTun) Close() error                        { return nil }
func (fakeTun) Name() (string, error)               { return "rl-test", nil }
func (fakeTun) Index() (int, error)                 { return 0, nil }
func (fakeTun) ReadPacket(b []byte) ([]byte, error) { return nil, io.EOF }
func (fakeTun) WritePacket(header, payload []byte) error {
	return nil
}

// captureHandler keeps the flow open: returning without closing conn is what
// the unpatched stack would do until the process ended.
type captureHandler struct {
	conns chan net.Conn
}

func (h *captureHandler) HandleConnection(conn net.Conn, destination net.Destination) {
	h.conns <- conn
}

func newPatchTestStack(t *testing.T, idle time.Duration) (coretun.Stack, <-chan net.Conn) {
	t.Helper()
	h := &captureHandler{conns: make(chan net.Conn, 2048)}
	stack, err := coretun.NewStack(context.Background(), coretun.StackOptions{
		Tun:         fakeTun{},
		MTU:         1500,
		IdleTimeout: idle,
	}, h)
	if err != nil {
		t.Fatalf("new stack: %v", err)
	}
	t.Cleanup(func() { _ = stack.Close() })
	return stack, h.conns
}

func udpPacket(srcPort, dstPort uint16, payload []byte) []byte {
	packet := make([]byte, 28+len(payload))
	packet[0] = 0x45
	binary.BigEndian.PutUint16(packet[2:], uint16(len(packet)))
	packet[8] = 64
	packet[9] = 17 // UDP
	copy(packet[12:16], []byte{10, 0, 0, 2})
	copy(packet[16:20], []byte{1, 1, 1, 1})
	binary.BigEndian.PutUint16(packet[20:], srcPort)
	binary.BigEndian.PutUint16(packet[22:], dstPort)
	binary.BigEndian.PutUint16(packet[24:], uint16(8+len(payload)))
	copy(packet[28:], payload)
	return packet
}

func waitFlowCount(t *testing.T, stack coretun.Stack, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := stack.UDPMetrics().Flows; got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("flows=%d, want %d", stack.UDPMetrics().Flows, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestUDPFlushClosesFlowsAndReleasesQueue(t *testing.T) {
	stack, conns := newPatchTestStack(t, time.Minute)
	stack.Input(udpPacket(40000, 443, []byte("first")))
	stack.Input(udpPacket(40000, 443, []byte("queued")))

	var conn net.Conn
	select {
	case conn = <-conns:
	case <-time.After(2 * time.Second):
		t.Fatal("the stack did not hand over the UDP flow")
	}
	if got := stack.UDPMetrics().Flows; got != 1 {
		t.Fatalf("flows=%d, want 1", got)
	}

	if n := stack.FlushUDPFlows(); n != 1 {
		t.Fatalf("flushed=%d, want 1", n)
	}
	metrics := stack.UDPMetrics()
	if metrics.Flows != 0 || metrics.Flushed != 1 {
		t.Fatalf("metrics after flush=%+v", metrics)
	}

	// The queued datagram was released, not delivered: the closed flow reads EOF.
	if _, err := conn.Read(make([]byte, 16)); err != io.EOF {
		t.Fatalf("read after flush: %v, want EOF", err)
	}
	if n := stack.FlushUDPFlows(); n != 0 {
		t.Fatalf("second flush=%d, want 0", n)
	}
}

func TestUDPIdleTimeoutClosesFlow(t *testing.T) {
	stack, _ := newPatchTestStack(t, 150*time.Millisecond)
	stack.Input(udpPacket(40001, 443, []byte("idle")))
	waitFlowCount(t, stack, 1)
	// The pinned stack never read IdleTimeout; the overlay reaps at ~150ms.
	waitFlowCount(t, stack, 0)
}

func TestUDPInputAfterCloseCreatesNoFlow(t *testing.T) {
	stack, _ := newPatchTestStack(t, time.Minute)
	if err := stack.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// A datagram that is still in flight during Handler.Close must not open a
	// source-keyed flow after shutdown() flushed the table: that flow would
	// never be closed and its goroutine would live until process exit.
	stack.Input(udpPacket(40002, 443, []byte("after close")))
	if got := stack.UDPMetrics().Flows; got != 0 {
		t.Fatalf("flows after close = %d, want 0", got)
	}
}

func TestUDPFlowCapDropsInsteadOfGrowing(t *testing.T) {
	stack, _ := newPatchTestStack(t, time.Minute)
	for i := 0; i < 1024; i++ {
		stack.Input(udpPacket(uint16(20000+i), 443, []byte("x")))
	}
	if got := stack.UDPMetrics().Flows; got != 1024 {
		t.Fatalf("flows=%d, want the 1024 cap", got)
	}
	stack.Input(udpPacket(50000, 443, []byte("overflow")))
	metrics := stack.UDPMetrics()
	if metrics.Flows != 1024 {
		t.Fatalf("flows grew past the cap: %d", metrics.Flows)
	}
	if metrics.Dropped == 0 {
		t.Fatal("the overflow datagram was not counted as dropped")
	}
}
