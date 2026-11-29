package tun

import (
	"context"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/proxy/blackhole"
)

// UDPMetrics is a total-only snapshot of the UDP flows of one TUN inbound. It
// never contains a source, destination or domain (D21). The counters are
// process-global while an instance runs: this build assumes one embedded core
// per process (docs/contracts.md §11.8).
type UDPMetrics struct {
	// Flows is how many source-keyed flows are open now.
	Flows int
	// Flushed counts flows closed by FlushUDPFlows since this process started.
	Flushed uint64
	// Dropped counts datagrams discarded by the TUN-side caps (queue depth or
	// source-flow limit) since this process started.
	Dropped uint64
	// BlockedEngineDown counts UDP datagrams discarded by the blackhole
	// outbound. In the fixed RouteLatch document that outbound is only reached
	// by UDP whose route is blocked, so it is the blocked_engine_down total.
	BlockedEngineDown uint64
}

// sub-handler specifically for udp connections under main handler
type udpConnectionHandler struct {
	sync.RWMutex

	udpConns map[net.Destination]*udpConn

	// gen changes on every flush. A packet that looked up the old table and
	// reaches the write lock after a flush is dropped instead of opening a
	// flow that would keep using the old route.
	gen uint64
	// closed is set once shutdown flushed the table. A datagram still in
	// flight through the stack must not open a new flow and leak its
	// goroutine after the flush.
	closed bool

	handleConnection func(conn net.Conn, dest net.Destination)
	writePacket      func(data []byte, src net.Destination, dst net.Destination) error

	flushed atomic.Uint64
	dropped atomic.Uint64

	stop     chan struct{}
	stopOnce sync.Once
}

func newUdpConnectionHandler(handleConnection func(conn net.Conn, dest net.Destination), writePacket func(data []byte, src net.Destination, dst net.Destination) error) *udpConnectionHandler {
	handler := &udpConnectionHandler{
		udpConns:         make(map[net.Destination]*udpConn),
		handleConnection: handleConnection,
		writePacket:      writePacket,
		stop:             make(chan struct{}),
	}

	return handler
}

// startReaper closes flows that saw no packet for idle. The pinned stack
// accepted StackOptions.IdleTimeout but never read it; this honours it.
func (u *udpConnectionHandler) startReaper(ctx context.Context, idle time.Duration) {
	if idle <= 0 {
		return
	}
	interval := idle / 8
	if interval < 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	if interval > 5*time.Second {
		interval = 5 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-u.stop:
				return
			case now := <-ticker.C:
				u.closeIdle(now, idle)
			}
		}
	}()
}

func (u *udpConnectionHandler) closeIdle(now time.Time, idle time.Duration) {
	cutoff := now.Add(-idle).UnixNano()
	u.Lock()
	var idleConns []*udpConn
	for src, conn := range u.udpConns {
		if conn.lastSeen.Load() < cutoff {
			delete(u.udpConns, src)
			idleConns = append(idleConns, conn)
		}
	}
	u.Unlock()
	for _, conn := range idleConns {
		conn.queue.close()
	}
}

// flush closes every source-keyed flow and returns how many were closed. The
// map is swapped under the lock and the queues are closed outside it, so a
// concurrent connectionFinished cannot deadlock. Queued datagrams are released
// and never delivered. The caller owns any time bound.
func (u *udpConnectionHandler) flush() int {
	u.Lock()
	conns := u.udpConns
	u.udpConns = make(map[net.Destination]*udpConn, len(conns))
	u.gen++
	u.Unlock()
	for _, conn := range conns {
		conn.queue.close()
	}
	n := len(conns)
	u.flushed.Add(uint64(n))
	return n
}

// shutdown stops the idle reaper and flushes every flow; Stack.Close calls it.
// Marking the handler closed before the flush keeps a datagram that is still
// in flight from opening a new flow after the table was emptied.
func (u *udpConnectionHandler) shutdown() {
	u.stopOnce.Do(func() { close(u.stop) })
	u.Lock()
	u.closed = true
	u.Unlock()
	u.flush()
}

func (u *udpConnectionHandler) metrics() UDPMetrics {
	u.RLock()
	flows := len(u.udpConns)
	u.RUnlock()
	return UDPMetrics{
		Flows:             flows,
		Flushed:           u.flushed.Load(),
		Dropped:           u.dropped.Load(),
		BlockedEngineDown: blackhole.DroppedUDP(),
	}
}

// HandlePacket handles UDP packets coming from tun, to forward to the dispatcher
// this custom handler support FullCone NAT of returning packets, binding connection only by the source addr:port
func (u *udpConnectionHandler) HandlePacket(src net.Destination, dst net.Destination, data *buf.Buffer) {
	data.UDP = &dst

	u.RLock()
	if u.closed {
		u.RUnlock()
		data.Release()
		return
	}
	gen := u.gen
	conn, found := u.udpConns[src]
	if found {
		conn.lastSeen.Store(time.Now().UnixNano())
		if !conn.queue.push(data) {
			u.dropped.Add(1)
			errors.LogDebug(context.Background(), "drop udp with size ", data.Len(), " to ", dst.NetAddr(), " original ", conn.dst.NetAddr(), " > queue full")
			data.Release()
		}
		u.RUnlock()
		return
	}
	u.RUnlock()

	u.Lock()
	defer u.Unlock()

	// A flush swapped the table while this packet waited for the write lock:
	// it belonged to the old route and must not open a flow on the new one.
	// A shutdown also marks the handler closed so an in-flight datagram cannot
	// recreate a flow after the final flush.
	if u.closed || u.gen != gen {
		u.dropped.Add(1)
		data.Release()
		return
	}

	conn, found = u.udpConns[src]
	if !found {
		// Bound the source-keyed table: many-source-port floods drop here
		// instead of growing memory without limit.
		if len(u.udpConns) >= maxUDPFlows {
			u.dropped.Add(1)
			data.Release()
			return
		}
		conn = &udpConn{handler: u, queue: newPacketQueue(udpQueueLimit), src: src, dst: dst}
		conn.lastSeen.Store(time.Now().UnixNano())
		u.udpConns[src] = conn

		go u.handleConnection(conn, dst)
	}

	// queue the packet for the reader of the connection, or discard it
	if !conn.queue.push(data) {
		u.dropped.Add(1)
		errors.LogDebug(context.Background(), "drop udp with size ", data.Len(), " to ", dst.NetAddr(), " original ", conn.dst.NetAddr(), " > queue full 2")
		data.Release()
	}
}

func (u *udpConnectionHandler) connectionFinished(conn *udpConn) {
	u.Lock()
	// Close runs twice per flow; a newer conn may already own this src.
	if u.udpConns[conn.src] == conn {
		delete(u.udpConns, conn.src)
		conn.queue.close()
	}
	u.Unlock()
}

// udp connection abstraction
type udpConn struct {
	handler *udpConnectionHandler

	queue *packetQueue
	src   net.Destination
	dst   net.Destination
	// lastSeen is the UnixNano of the last datagram that arrived for the flow.
	lastSeen atomic.Int64
}

func (c *udpConn) ReadMultiBuffer() (buf.MultiBuffer, error) {
	b, ok := c.queue.pop()
	if !ok {
		return nil, io.EOF
	}
	return buf.MultiBuffer{b}, nil
}

// Read packets from the connection
func (c *udpConn) Read(p []byte) (int, error) {
	b, ok := c.queue.pop()
	if !ok {
		return 0, io.EOF
	}
	defer b.Release()
	n := copy(p, b.Bytes())
	if n != int(b.Len()) {
		return 0, io.ErrShortBuffer
	}
	return n, nil
}

func (c *udpConn) WriteMultiBuffer(mb buf.MultiBuffer) error {
	for i, b := range mb {
		dst := c.dst
		if b.UDP != nil {
			if b.UDP.Address.Family().IsDomain() {
				errors.LogError(context.Background(), "impossible domain packet ", b.UDP, " reply via original target ", dst)
			} else {
				dst = *b.UDP
			}
		}
		err := c.handler.writePacket(b.Bytes(), dst, c.src)
		if err != nil {
			buf.ReleaseMulti(mb[i:])
			return err
		}
		b.Release()
	}
	return nil
}

// Write returning packets back
func (c *udpConn) Write(p []byte) (int, error) {
	// sending packets back mean sending payload with source/destination reversed
	err := c.handler.writePacket(p, c.dst, c.src)
	if err != nil {
		return 0, err
	}

	return len(p), nil
}

func (c *udpConn) Close() error {
	c.handler.connectionFinished(c)

	return nil
}

func (c *udpConn) LocalAddr() net.Addr {
	return c.dst.RawNetAddr()
}

func (c *udpConn) RemoteAddr() net.Addr {
	return c.src.RawNetAddr()
}

func (c *udpConn) SetDeadline(t time.Time) error {
	return nil
}

func (c *udpConn) SetReadDeadline(t time.Time) error {
	return nil
}

func (c *udpConn) SetWriteDeadline(t time.Time) error {
	return nil
}

const (
	// udpQueueLimit bounds the packets waiting for one UDP flow. The pilot
	// contract (docs/contracts.md §11.8) fixes 64 datagrams per flow.
	udpQueueLimit = 64
	// maxUDPFlows bounds the source-keyed flow table; a flood of source ports
	// drops at this point instead of growing the map.
	maxUDPFlows = 1024
)

// packetQueue holds the packets waiting for one UDP flow. Unlike a buffered
// channel of the same bound it only allocates for packets actually queued, so
// the many idle flows kept until the idle timeout cost next to nothing.
type packetQueue struct {
	mu     sync.Mutex
	items  []*buf.Buffer
	limit  int
	notify chan struct{}
	closed bool
}

func newPacketQueue(limit int) *packetQueue {
	return &packetQueue{limit: limit, notify: make(chan struct{}, 1)}
}

// push queues b and reports whether it was accepted.
func (q *packetQueue) push(b *buf.Buffer) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || len(q.items) >= q.limit {
		return false
	}
	q.items = append(q.items, b)
	select {
	case q.notify <- struct{}{}:
	default:
	}
	return true
}

// pop blocks until a packet is queued or the queue is closed and drained.
func (q *packetQueue) pop() (*buf.Buffer, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			b := q.items[0]
			q.items[0] = nil
			q.items = q.items[1:]
			if len(q.items) == 0 {
				q.items = nil
			}
			q.mu.Unlock()
			return b, true
		}
		if q.closed {
			q.mu.Unlock()
			return nil, false
		}
		q.mu.Unlock()
		<-q.notify
	}
}

// close stops the flow and releases everything still queued: a flushed or
// expired flow never delivers the datagrams that were waiting for it.
func (q *packetQueue) close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	items := q.items
	q.items = nil
	close(q.notify)
	q.mu.Unlock()
	for _, b := range items {
		b.Release()
	}
}
