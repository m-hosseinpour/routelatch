// Package capval is the R43-8 measurement harness. It is not product code and
// is skipped unless RL_CAP_SPIKE=1. The TUN tests compile the pinned core
// through scripts/xray-overlay.sh and drive the exact patched stack (flow cap,
// per-flow queue, idle reaper, fragment reassembly). The product tests drive a
// built RouteLatch binary and a local SOCKS5 UDP fixture inside the disposable
// network namespace.
package capval

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	corenet "github.com/xtls/xray-core/common/net"
	coretun "github.com/xtls/xray-core/proxy/tun"
)

// setDontFragment clears the DF bit so the kernel fragments the large UDP
// datagram at the 1500-byte TUN MTU instead of returning EMSGSIZE.
func setDontFragment(t *testing.T, l *net.UDPConn) {
	t.Helper()
	raw, err := l.SyscallConn()
	if err != nil {
		t.Fatalf("syscall conn: %v", err)
	}
	var serr error
	if err := raw.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU_DISCOVER, syscall.IP_PMTUDISC_DONT)
	}); err != nil {
		t.Fatalf("control: %v", err)
	}
	if serr != nil {
		t.Fatalf("set IP_MTU_DISCOVER: %v", serr)
	}
}

func skipUnlessSpike(t *testing.T) {
	t.Helper()
	if os.Getenv("RL_CAP_SPIKE") != "1" {
		t.Skip("R43-8 spike harness; set RL_CAP_SPIKE=1")
	}
}

func envInt(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// fakeTun satisfies the pinned Tun interface; the tests hand packets over with
// Stack.Input, the same entry the real reader uses.
type fakeTun struct{}

func (fakeTun) Start() error                        { return nil }
func (fakeTun) Close() error                        { return nil }
func (fakeTun) Name() (string, error)               { return "rl-cap-test", nil }
func (fakeTun) Index() (int, error)                 { return 0, nil }
func (fakeTun) ReadPacket(b []byte) ([]byte, error) { return nil, io.EOF }
func (fakeTun) WritePacket(header, payload []byte) error {
	return nil
}

type memSample struct {
	HeapAlloc uint64
	Goroutine int
	RSSkB     int
}

func snapshot() memSample {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return memSample{HeapAlloc: m.HeapAlloc, Goroutine: runtime.NumGoroutine(), RSSkB: readRSSkB()}
}

func kibDelta(after, before uint64) int64 {
	if after >= before {
		return int64((after - before) / 1024)
	}
	return -int64((before - after) / 1024)
}

func readRSSkB() int {
	raw, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range splitLines(string(raw)) {
		if len(line) > 6 && line[:6] == "VmRSS:" {
			fields := fields(line)
			if len(fields) >= 2 {
				n, _ := strconv.Atoi(fields[1])
				return n
			}
		}
	}
	return 0
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func fields(s string) []string {
	var out []string
	in := false
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' || s[i] == '\t' {
			if in {
				out = append(out, s[start:i])
				in = false
			}
			continue
		}
		if !in {
			in, start = true, i
		}
	}
	if in {
		out = append(out, s[start:])
	}
	return out
}

func fakeStack(t *testing.T, idle time.Duration, h coretun.ConnectionHandler) coretun.Stack {
	t.Helper()
	st, err := coretun.NewStack(context.Background(), coretun.StackOptions{
		Tun:         fakeTun{},
		MTU:         1500,
		IdleTimeout: idle,
	}, h)
	if err != nil {
		t.Fatalf("new stack: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func waitFlows(t *testing.T, st coretun.Stack, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if got := st.UDPMetrics().Flows; got == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("flows=%d, want %d", st.UDPMetrics().Flows, want)
}

// umax is a small helper so a packet's length fits the UDP header field.
func u16(v int) uint16 { return uint16(v) }

// udpPacket builds an IPv4 UDP packet with a valid IP header and, when
// wantChecksum is set, a valid UDP checksum.
func udpPacket(src, dst [4]byte, srcPort, dstPort int, payload []byte, wantChecksum bool) []byte {
	udp := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udp[0:], u16(srcPort))
	binary.BigEndian.PutUint16(udp[2:], u16(dstPort))
	binary.BigEndian.PutUint16(udp[4:], u16(len(udp)))
	copy(udp[8:], payload)
	if wantChecksum {
		c := udpChecksum(src, dst, udp)
		if c == 0 {
			c = 0xffff
		}
		binary.BigEndian.PutUint16(udp[6:], c)
	}
	ip := make([]byte, 20+len(udp))
	ip[0] = 0x45
	binary.BigEndian.PutUint16(ip[2:], u16(len(ip)))
	binary.BigEndian.PutUint16(ip[4:], 0x1234)
	ip[8] = 64
	ip[9] = 17
	copy(ip[12:16], src[:])
	copy(ip[16:20], dst[:])
	binary.BigEndian.PutUint16(ip[10:], checksum(ip[:20], 0))
	copy(ip[20:], udp)
	return ip
}

// fragmentsFor builds IPv4 fragments of one UDP packet (UDP header + payload).
// id is the IPv4 identification: the reassembler keys incomplete sets by
// {src,dst,proto,id}, so distinct packets need distinct IDs to be counted as
// distinct sets.
func fragmentsFor(src, dst [4]byte, srcPort, dstPort int, payload []byte, chunk int, id uint16) [][]byte {
	udp := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(udp[0:], u16(srcPort))
	binary.BigEndian.PutUint16(udp[2:], u16(dstPort))
	binary.BigEndian.PutUint16(udp[4:], u16(len(udp)))
	copy(udp[8:], payload)
	c := udpChecksum(src, dst, udp)
	if c == 0 {
		c = 0xffff
	}
	binary.BigEndian.PutUint16(udp[6:], c)

	var out [][]byte
	for off := 0; off < len(udp); off += chunk {
		end := off + chunk
		if end > len(udp) {
			end = len(udp)
		}
		more := end < len(udp)
		ip := make([]byte, 20+(end-off))
		ip[0] = 0x45
		binary.BigEndian.PutUint16(ip[2:], u16(len(ip)))
		binary.BigEndian.PutUint16(ip[4:], id)
		flags := u16(off / 8)
		if more {
			flags |= 0x2000
		}
		binary.BigEndian.PutUint16(ip[6:], flags)
		ip[8] = 64
		ip[9] = 17
		copy(ip[12:16], src[:])
		copy(ip[16:20], dst[:])
		binary.BigEndian.PutUint16(ip[10:], checksum(ip[:20], 0))
		copy(ip[20:], udp[off:end])
		out = append(out, ip)
	}
	return out
}

func checksum(b []byte, initial uint64) uint16 {
	s := initial
	for len(b) >= 2 {
		s += uint64(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) == 1 {
		s += uint64(b[0]) << 8
	}
	for s>>16 != 0 {
		s = s>>16 + s&0xffff
	}
	return ^uint16(s)
}

func udpChecksum(src, dst [4]byte, udp []byte) uint16 {
	pseudo := make([]byte, 12)
	copy(pseudo[0:4], src[:])
	copy(pseudo[4:8], dst[:])
	pseudo[9] = 17
	binary.BigEndian.PutUint16(pseudo[10:], u16(len(udp)))
	s := uint64(0)
	for _, part := range [][]byte{pseudo, udp} {
		b := part
		for len(b) >= 2 {
			s += uint64(binary.BigEndian.Uint16(b))
			b = b[2:]
		}
		if len(b) == 1 {
			s += uint64(b[0]) << 8
		}
	}
	for s>>16 != 0 {
		s = s>>16 + s&0xffff
	}
	return ^uint16(s)
}

// captureHandler keeps every flow open (the production handler serves the conn)
// and records what each flow reads.
type captureHandler struct {
	conns chan net.Conn
	done  chan struct{}
	got   chan uint64 // received byte counts, one per flow

	once sync.Once
}

func newCaptureHandler(cap int) *captureHandler {
	return &captureHandler{conns: make(chan net.Conn, cap), done: make(chan struct{}), got: make(chan uint64, cap)}
}

func (h *captureHandler) HandleConnection(conn net.Conn, dst corenet.Destination) {
	defer conn.Close()
	select {
	case h.conns <- conn:
	default:
	}
	<-h.done
}

func (h *captureHandler) stop() { h.once.Do(func() { close(h.done) }) }

// readGateHandler holds every flow before its first read so the per-flow queue
// can be filled deterministically. When data is non-nil it also forwards a copy
// of each read payload so tests can compare content, not only length.
type readGateHandler struct {
	conns chan net.Conn
	gate  chan struct{}
	done  chan struct{}
	got   chan uint64
	data  chan []byte
}

func (h *readGateHandler) HandleConnection(conn net.Conn, dst corenet.Destination) {
	defer conn.Close()
	h.conns <- conn
	<-h.gate
	buf := make([]byte, 65535)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			select {
			case h.got <- uint64(n):
			default:
			}
			if h.data != nil {
				select {
				case h.data <- append([]byte(nil), buf[:n]...):
				default:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func TestTUNFlowCap(t *testing.T) {
	skipUnlessSpike(t)
	maxFlows := envInt("RL_CAP_MAX_FLOWS", 1024)
	over := 64

	h := newCaptureHandler(maxFlows + over)
	st := fakeStack(t, time.Minute, h)
	base := snapshot()
	src, dst := [4]byte{10, 77, 0, 2}, [4]byte{1, 1, 1, 1}
	start := time.Now()
	for i := 0; i < maxFlows; i++ {
		st.Input(udpPacket(src, dst, 20000+i, 9999, []byte("x"), false))
	}
	waitFlows(t, st, maxFlows, 10*time.Second)
	atCap := snapshot()
	for i := 0; i < over; i++ {
		st.Input(udpPacket(src, dst, 30000+i, 9999, []byte("x"), false))
	}
	metrics := st.UDPMetrics()
	if metrics.Flows != maxFlows {
		t.Fatalf("flows grew past the cap: %d", metrics.Flows)
	}
	if int(metrics.Dropped) != over {
		t.Fatalf("dropped=%d, want %d (every overflow datagram counted)", metrics.Dropped, over)
	}
	elapsed := time.Since(start)
	t.Logf("flow_cap=%d over=%d flows=%d dropped=%d elapsed=%s heap_delta=%d KiB rss_delta=%d KiB goroutines=%d->%d",
		maxFlows, over, metrics.Flows, metrics.Dropped, elapsed,
		kibDelta(atCap.HeapAlloc, base.HeapAlloc), atCap.RSSkB-base.RSSkB, base.Goroutine, atCap.Goroutine)

	h.stop()
	_ = st.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > base.Goroutine+2 {
		time.Sleep(20 * time.Millisecond)
	}
	t.Logf("after_close goroutines=%d baseline=%d", runtime.NumGoroutine(), base.Goroutine)
}

func TestTUNQueueDepth(t *testing.T) {
	skipUnlessSpike(t)
	queue := envInt("RL_CAP_QUEUE", 64)
	overflow := 100
	const payload = 1400

	h := &readGateHandler{conns: make(chan net.Conn, 1), gate: make(chan struct{}), done: make(chan struct{}), got: make(chan uint64, queue+16)}
	st := fakeStack(t, time.Minute, h)
	base := snapshot()
	src, dst := [4]byte{10, 77, 0, 3}, [4]byte{1, 1, 1, 1}
	st.Input(udpPacket(src, dst, 40000, 9999, make([]byte, payload), false))
	select {
	case <-h.conns:
	case <-time.After(2 * time.Second):
		t.Fatal("flow did not reach the handler")
	}
	// The first datagram is queued; fill the rest of the queue exactly.
	for i := 0; i < queue-1; i++ {
		st.Input(udpPacket(src, dst, 40000, 9999, make([]byte, payload), false))
	}
	for i := 0; i < overflow; i++ {
		st.Input(udpPacket(src, dst, 40000, 9999, make([]byte, payload), false))
	}
	filled := snapshot()
	metrics := st.UDPMetrics()
	if int(metrics.Dropped) != overflow {
		t.Fatalf("dropped=%d, want %d", metrics.Dropped, overflow)
	}
	// packetQueue allocates only for queued packets, so the payload bytes held
	// are queue*payload; HeapAlloc is reported raw because a GC cycle between
	// the two samples makes its delta noisy.
	t.Logf("queue=%d overflow=%d dropped=%d queued_bytes=%d heap_before_kb=%d heap_filled_kb=%d rss_delta=%d KiB",
		queue, overflow, metrics.Dropped, queue*payload, base.HeapAlloc/1024, filled.HeapAlloc/1024, filled.RSSkB-base.RSSkB)
	close(h.gate)
	received := 0
	for received < queue {
		select {
		case n := <-h.got:
			if n != payload {
				t.Fatalf("read %d bytes, want %d (no truncation)", n, payload)
			}
			received++
		case <-time.After(3 * time.Second):
			t.Fatalf("received %d/%d queued datagrams", received, queue)
		}
	}
	select {
	case n := <-h.got:
		t.Fatalf("an overflow datagram was delivered (%d bytes)", n)
	case <-time.After(100 * time.Millisecond):
	}
	_ = st.Close()
}

// churnHandler serves exactly one datagram per flow and then closes it, so each
// datagram creates and tears down one short-lived flow. It reports the read
// length for delivery accounting.
type churnHandler struct {
	done chan int
}

func (h *churnHandler) HandleConnection(conn net.Conn, dst corenet.Destination) {
	defer conn.Close()
	buf := make([]byte, 2048)
	n, err := conn.Read(buf)
	if err == nil {
		select {
		case h.done <- n:
		default:
		}
	}
}

// TestTUNHighChurn drives many short UDP flows (distinct source and destination
// ports) through the real patched stack in bounded batches. It checks that flow
// creation and teardown do not leak entries, drop datagrams, or grow goroutines.
func TestTUNHighChurn(t *testing.T) {
	skipUnlessSpike(t)
	total := envInt("RL_CAP_CHURN", 4096)
	batch := envInt("RL_CAP_CHURN_BATCH", 256)
	if batch < 1 || batch > 768 {
		batch = 256 // stay below the 1024-flow cap so this is churn, not overflow
	}
	payload := []byte("churn")
	h := &churnHandler{done: make(chan int, batch)}
	st := fakeStack(t, time.Minute, h)
	base := snapshot()
	src, dst := [4]byte{10, 77, 0, 6}, [4]byte{1, 1, 1, 1}
	start := time.Now()
	for sent := 0; sent < total; {
		n := batch
		if total-sent < n {
			n = total - sent
		}
		for i := 0; i < n; i++ {
			idx := sent + i
			st.Input(udpPacket(src, dst, 20000+idx%40000, 10000+idx%40000, payload, false))
		}
		for i := 0; i < n; i++ {
			select {
			case got := <-h.done:
				if got != len(payload) {
					t.Fatalf("churn read %d bytes, want %d", got, len(payload))
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("churn batch at %d/%d delivered %d/%d", sent, total, i, n)
			}
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) && st.UDPMetrics().Flows > 0 {
			time.Sleep(time.Millisecond)
		}
		if got := st.UDPMetrics().Flows; got != 0 {
			t.Fatalf("batch at %d left %d flows", sent, got)
		}
		sent += n
	}
	elapsed := time.Since(start)
	metrics := st.UDPMetrics()
	if metrics.Dropped != 0 {
		t.Fatalf("high churn dropped %d datagrams", metrics.Dropped)
	}
	after := snapshot()
	t.Logf("high_churn flows_total=%d batch=%d delivered=%d dropped=%d flows_after=%d elapsed=%s heap_delta=%d KiB rss_delta=%d KiB goroutines=%d->%d",
		total, batch, total, metrics.Dropped, metrics.Flows, elapsed.Round(time.Millisecond),
		kibDelta(after.HeapAlloc, base.HeapAlloc), after.RSSkB-base.RSSkB, base.Goroutine, after.Goroutine)
	_ = st.Close()
}

func TestTUNIdleTimeout(t *testing.T) {
	skipUnlessSpike(t)
	if os.Getenv("RL_CAP_RUN_IDLE") != "1" {
		t.Skip("set RL_CAP_RUN_IDLE=1 for the 120s idle cell")
	}
	h := newCaptureHandler(4)
	st := fakeStack(t, 120*time.Second, h)
	src, dst := [4]byte{10, 77, 0, 4}, [4]byte{1, 1, 1, 1}
	st.Input(udpPacket(src, dst, 41000, 9999, []byte("idle"), false))
	waitFlows(t, st, 1, 2*time.Second)
	start := time.Now()
	time.Sleep(110 * time.Second)
	if got := st.UDPMetrics().Flows; got != 1 {
		t.Fatalf("flow reaped early: flows=%d at 110s", got)
	}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		if st.UDPMetrics().Flows == 0 {
			t.Logf("idle_120s closed after %s (reaper interval 15s)", time.Since(start).Round(time.Millisecond))
			_ = st.Close()
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("flow still open after %s", time.Since(start))
}

// patterned builds deterministic payload bytes so a reassembled datagram can be
// compared by content, not only by length.
func patterned(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(int(seed) + i*37)
	}
	return b
}

// expectPayload takes the next delivered datagram and verifies its exact bytes.
func expectPayload(t *testing.T, h *readGateHandler, want []byte, what string, timeout time.Duration) {
	t.Helper()
	select {
	case got := <-h.data:
		if len(got) != len(want) {
			t.Fatalf("%s: delivered %d bytes, want %d", what, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: byte %d differs (content corrupted)", what, i)
			}
		}
		t.Logf("%s delivered=%d bytes content=verified", what, len(got))
	case <-time.After(timeout):
		t.Fatalf("%s: no datagram delivered", what)
	}
}

// expectNoPayload asserts that nothing is delivered in the window.
func expectNoPayload(t *testing.T, h *readGateHandler, what string, window time.Duration) {
	t.Helper()
	select {
	case got := <-h.data:
		t.Fatalf("%s: unexpectedly delivered %d bytes", what, len(got))
	case <-time.After(window):
		t.Logf("%s: dropped (not delivered)", what)
	}
}

func TestTUNFragmentReassembly(t *testing.T) {
	skipUnlessSpike(t)
	h := &readGateHandler{conns: make(chan net.Conn, 16), gate: make(chan struct{}), done: make(chan struct{}), got: make(chan uint64, 64), data: make(chan []byte, 64)}
	close(h.gate)
	st := fakeStack(t, time.Minute, h)
	src, dst := [4]byte{10, 77, 0, 5}, [4]byte{1, 1, 1, 1}
	const chunk = 1480
	payload := patterned(3000, 1)
	frags := fragmentsFor(src, dst, 42000, 9999, payload, chunk, 0x0101)
	if len(frags) != 3 {
		t.Fatalf("fragments=%d, want 3", len(frags))
	}
	// Out-of-order arrival must still reassemble into one datagram.
	for _, i := range []int{2, 0, 1} {
		st.Input(frags[i])
	}
	expectPayload(t, h, payload, "out-of-order", 2*time.Second)
	waitFlows(t, st, 1, 2*time.Second)

	// The reassembler holds at most fragmentsMost (64) incomplete packets,
	// keyed by {src,dst,proto,id}. Fill the bound with 64 distinct IDs.
	const sets = 64
	base := snapshot()
	floodPayload := patterned(3000, 2)
	for i := 0; i < sets; i++ {
		f := fragmentsFor(src, dst, 43000+i, 9999, floodPayload, chunk, uint16(0x1000+i))
		st.Input(f[0]) // only the first fragment
	}
	afterFlood := snapshot()
	if got := st.UDPMetrics().Flows; got != 1 {
		t.Fatalf("incomplete fragments created %d extra flows", got-1)
	}
	if got := st.UDPMetrics().Dropped; got != 0 {
		t.Fatalf("incomplete fragments were counted as flow drops: %d", got)
	}
	t.Logf("fragment_bound sets=%d flows=%d dropped=0 evicted=0 heap_before_kb=%d heap_after_kb=%d rss_delta=%d KiB goroutines=%d->%d",
		sets, st.UDPMetrics().Flows, base.HeapAlloc/1024, afterFlood.HeapAlloc/1024,
		afterFlood.RSSkB-base.RSSkB, base.Goroutine, afterFlood.Goroutine)

	// A 65th unique ID must make room by evicting the oldest set, not by
	// growing the table. The oldest can then no longer complete.
	const newestID = 0x1000 + sets - 1
	st.Input(fragmentsFor(src, dst, 44000, 9999, floodPayload, chunk, 0x2000)[0])
	oldest := fragmentsFor(src, dst, 43000, 9999, floodPayload, chunk, 0x1000)
	for _, f := range oldest[1:] {
		st.Input(f)
	}
	expectNoPayload(t, h, "evicted oldest set", 300*time.Millisecond)
	if got := st.UDPMetrics().Flows; got != 1 {
		t.Fatalf("the evicted set completed anyway: flows=%d", got)
	}

	// A set that is still in the table completes and its content matches.
	newest := fragmentsFor(src, dst, 43000+sets-1, 9999, floodPayload, chunk, newestID)
	for _, f := range newest[1:] {
		st.Input(f)
	}
	expectPayload(t, h, floodPayload, "oldest set after eviction / newest retained set", 2*time.Second)
	waitFlows(t, st, 2, 2*time.Second)
	t.Logf("fragment_bound evicted=1 retained_completed=1 flows=%d", st.UDPMetrics().Flows)

	// A partially overlapping fragment (offset 1472 into the existing 0..1480
	// part) is invalid: the reassembler drops the whole set, and the remaining
	// fragments cannot complete it.
	bad := fragmentsFor(src, dst, 45000, 9999, payload, chunk, 0x3000)
	over := append([]byte(nil), bad[1]...)
	flags := binary.BigEndian.Uint16(over[6:8])
	binary.BigEndian.PutUint16(over[6:8], flags&0xe000|1472/8)
	over[10], over[11] = 0, 0
	binary.BigEndian.PutUint16(over[10:], checksum(over[:20], 0))
	st.Input(bad[0])
	st.Input(over)
	for _, f := range bad[1:] {
		st.Input(f)
	}
	expectNoPayload(t, h, "overlapping fragment set", 300*time.Millisecond)

	// A complete set after the flood uses a fresh unique ID and distinct
	// content, and must reassemble exactly.
	fresh := patterned(3000, 9)
	for _, f := range fragmentsFor(src, dst, 46000, 9999, fresh, chunk, 0x4000) {
		st.Input(f)
	}
	expectPayload(t, h, fresh, "post-flood fresh set", 2*time.Second)
	_ = st.Close()
}

// TestTUNRealDeviceSmoke creates a real /dev/net/tun device, assigns a subnet,
// and sends a fragmented 3000-byte and a 9000-byte UDP datagram through the
// kernel path into the patched stack. It needs CAP_NET_ADMIN in a user+network
// namespace (unshare -rn) and is skipped when the device cannot be created.
func TestTUNRealDeviceSmoke(t *testing.T) {
	skipUnlessSpike(t)
	cfg := &coretun.Config{
		Name: "rlcap0", MTU: 1500,
		Gateway:                []string{"10.88.0.1/24"},
		AutoSystemRoutingTable: []string{"10.88.0.0/24"},
	}
	tun, err := coretun.NewTun(cfg)
	if err != nil {
		t.Skipf("real TUN unavailable (run under unshare -rn): %v", err)
	}
	h := &readGateHandler{conns: make(chan net.Conn, 8), gate: make(chan struct{}), done: make(chan struct{}), got: make(chan uint64, 64)}
	st, err := coretun.NewStack(context.Background(), coretun.StackOptions{Tun: tun, MTU: 1500, IdleTimeout: time.Minute}, h)
	if err != nil {
		t.Fatalf("new stack: %v", err)
	}
	if err := st.Start(); err != nil {
		t.Fatalf("stack start: %v", err)
	}
	if err := tun.Start(); err != nil {
		t.Fatalf("tun start: %v", err)
	}
	t.Cleanup(func() { _ = st.Close(); _ = tun.Close() })
	close(h.gate)

	l, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("10.88.0.1")})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()
	setDontFragment(t, l)
	dst := &net.UDPAddr{IP: net.ParseIP("10.88.0.2"), Port: 9999}
	for _, size := range []int{3000, 9000} {
		payload := make([]byte, size)
		for i := range payload {
			payload[i] = byte(i)
		}
		if _, err := l.WriteToUDP(payload, dst); err != nil {
			t.Fatalf("write %d: %v", size, err)
		}
		select {
		case n := <-h.got:
			if n != uint64(size) {
				t.Fatalf("real TUN delivered %d bytes, want %d", n, size)
			}
			t.Logf("real_tun_fragmented_datagram=%d delivered=%d", size, n)
		case <-time.After(3 * time.Second):
			t.Fatalf("real TUN did not deliver %d bytes", size)
		}
	}
	if got := st.UDPMetrics().Flows; got != 1 {
		t.Fatalf("real TUN flows=%d, want 1", got)
	}
	_ = st.Close()
	_ = tun.Close()
}
