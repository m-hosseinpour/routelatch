package tun

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"routelatch/internal/contract"
)

// The TUN service owns a tiny raw-DNS loopback relay for the lifetime of each
// core. It gives the fixed core document one stable loopback redirect target
// for both UDP and TCP while `tun.configure` swaps only routing rules. The
// relay has no resolver, pool or policy knowledge: it validates loopback
// sources, enforces fixed caps and forwards raw DNS messages to the engine's
// validated loopback forwarder target. When the DNS mode is direct, or the
// target is missing/dead, it drops/refuses without parsing, forwarding or
// logging query data (docs/contracts.md §12.1, §12.3, §12.6).
const (
	defaultRelayBindHost = "127.0.0.1"
	maxRelayUDPSize      = 4096
	maxRelayTCPMessage   = 65535
	maxRelayConcurrent   = 64
	defaultRelayRate     = 500
	defaultRelayBurst    = 1000
	defaultRelayDial     = 500 * time.Millisecond
	defaultRelayResponse = 6 * time.Second
	defaultRelayTCPIdle  = 10 * time.Second
)

// DNSRelay is the relay handle the service keeps for one running core. Target
// is the fresh loopback "ip:port" recorded in the lease; Update switches
// between inert direct mode and pool forwarding without rebinding the sockets;
// Healthy reports whether the current pool target has not failed.
type DNSRelay interface {
	Target() string
	Update(mode contract.DNSMode, forwarderTarget string, healthy bool)
	Healthy() bool
	Close() error
}

// DNSRelayFactory binds one relay. Tests inject a failing or fake factory.
type DNSRelayFactory func() (DNSRelay, error)

type relayOptions struct {
	bindHost       string
	maxUDPPayload  int
	maxTCPMessage  int
	maxConcurrent  int
	ratePerSecond  float64
	rateBurst      int
	dialTimeout    time.Duration
	responseWindow time.Duration
	tcpIdle        time.Duration
	// dial is an optional test seam; production leaves it nil and dials
	// through net.Dialer with dialTimeout.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
}

func defaultRelayOptions() relayOptions {
	return relayOptions{
		bindHost:       defaultRelayBindHost,
		maxUDPPayload:  maxRelayUDPSize,
		maxTCPMessage:  maxRelayTCPMessage,
		maxConcurrent:  maxRelayConcurrent,
		ratePerSecond:  defaultRelayRate,
		rateBurst:      defaultRelayBurst,
		dialTimeout:    defaultRelayDial,
		responseWindow: defaultRelayResponse,
		tcpIdle:        defaultRelayTCPIdle,
	}
}

func listenDNSRelay() (DNSRelay, error) {
	return newDNSRelay(defaultRelayOptions())
}

type relayRateLimiter struct {
	mu      sync.Mutex
	tokens  float64
	burst   float64
	rate    float64
	last    time.Time
	enabled bool
}

func newRelayRateLimiter(rate float64, burst int) *relayRateLimiter {
	if rate <= 0 {
		return &relayRateLimiter{}
	}
	if burst <= 0 {
		burst = 1
	}
	return &relayRateLimiter{
		tokens:  float64(burst),
		burst:   float64(burst),
		rate:    rate,
		last:    time.Now(),
		enabled: true,
	}
}

func (l *relayRateLimiter) allow(now time.Time) bool {
	if l == nil || !l.enabled {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens += elapsed * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

type dnsRelay struct {
	udp net.PacketConn
	tcp net.Listener
	// target is the canonical loopback "ip:port" bound for this relay.
	target string

	opts relayOptions
	sem  chan struct{}
	rate *relayRateLimiter

	mu       sync.Mutex
	closed   bool
	mode     contract.DNSMode
	fwd      string
	gen      uint64
	stateCtx context.Context
	cancel   context.CancelFunc
	active   map[net.Conn]struct{}
	upstream map[net.Conn]struct{}

	healthy atomic.Bool
	done    chan struct{}
}

func newDNSRelay(opts relayOptions) (*dnsRelay, error) {
	if opts.bindHost == "" {
		opts.bindHost = defaultRelayBindHost
	}
	if opts.maxUDPPayload <= 0 {
		opts.maxUDPPayload = maxRelayUDPSize
	}
	if opts.maxTCPMessage <= 0 {
		opts.maxTCPMessage = maxRelayTCPMessage
	}
	if opts.maxConcurrent <= 0 {
		opts.maxConcurrent = maxRelayConcurrent
	}
	if opts.dialTimeout <= 0 {
		opts.dialTimeout = defaultRelayDial
	}
	if opts.responseWindow <= 0 {
		opts.responseWindow = defaultRelayResponse
	}
	if opts.tcpIdle <= 0 {
		opts.tcpIdle = defaultRelayTCPIdle
	}

	var tcp net.Listener
	var udp net.PacketConn
	var err error
	for attempt := 0; attempt < 8; attempt++ {
		tcp, err = net.Listen("tcp4", net.JoinHostPort(opts.bindHost, "0"))
		if err != nil {
			return nil, err
		}
		port := tcp.Addr().(*net.TCPAddr).Port
		udp, err = net.ListenPacket("udp4", net.JoinHostPort(opts.bindHost, itoa(port)))
		if err == nil {
			break
		}
		_ = tcp.Close()
		tcp, udp = nil, nil
	}
	if tcp == nil || udp == nil {
		if err == nil {
			err = errors.New("the DNS relay could not bind a shared UDP/TCP loopback port")
		}
		return nil, err
	}
	target := tcp.Addr().String()
	normalized, ok := contract.NormalizeLoopbackTarget(target)
	if !ok {
		_ = tcp.Close()
		_ = udp.Close()
		return nil, errors.New("the DNS relay bound a non-loopback address")
	}
	r := &dnsRelay{
		udp:      udp,
		tcp:      tcp,
		target:   normalized,
		opts:     opts,
		sem:      make(chan struct{}, opts.maxConcurrent),
		rate:     newRelayRateLimiter(opts.ratePerSecond, opts.rateBurst),
		mode:     contract.DNSModeDirect,
		active:   make(map[net.Conn]struct{}),
		upstream: make(map[net.Conn]struct{}),
		done:     make(chan struct{}),
	}
	r.stateCtx, r.cancel = context.WithCancel(context.Background())
	go r.serveUDP()
	go r.serveTCP()
	return r, nil
}

func itoa(n int) string {
	// strconv is avoided here only to keep the relay's imports minimal; the
	// value is a TCP port from the kernel and always positive.
	var buf [20]byte
	i := len(buf)
	if n == 0 {
		return "0"
	}
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func (r *dnsRelay) Target() string { return r.target }

func (r *dnsRelay) Healthy() bool { return r.healthy.Load() }

// Update switches the relay between inert direct mode and pool forwarding to a
// validated loopback target. A missing/invalid target is treated as inert, so
// the relay can only drop/refuse, never send direct. Any in-flight upstream
// operation is cancelled and active TCP sessions are closed.
func (r *dnsRelay) Update(mode contract.DNSMode, forwarderTarget string, healthy bool) {
	active := false
	target := ""
	if mode == contract.DNSModePool && forwarderTarget != "" {
		if normalized, ok := contract.NormalizeLoopbackTarget(forwarderTarget); ok && normalized == forwarderTarget {
			active = true
			target = normalized
		}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	changed := r.mode != mode || r.fwd != target
	if changed {
		r.mode = mode
		r.fwd = target
		r.gen++
		r.cancel()
		r.stateCtx, r.cancel = context.WithCancel(context.Background())
		for conn := range r.active {
			_ = conn.Close()
			delete(r.active, conn)
		}
		for conn := range r.upstream {
			_ = conn.Close()
			delete(r.upstream, conn)
		}
	}
	// A direct/invalid state is always unhealthy (it is not a pool path); a
	// fresh pool configuration starts with the caller's confidence.
	r.healthy.Store(active && healthy)
	r.mu.Unlock()
}

func (r *dnsRelay) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.mode = contract.DNSModeDirect
	r.fwd = ""
	r.gen++
	r.cancel()
	for conn := range r.active {
		_ = conn.Close()
		delete(r.active, conn)
	}
	for conn := range r.upstream {
		_ = conn.Close()
		delete(r.upstream, conn)
	}
	r.mu.Unlock()

	tcpErr := r.tcp.Close()
	udpErr := r.udp.Close()
	close(r.done)
	if tcpErr != nil {
		return tcpErr
	}
	return udpErr
}

// snapshot returns the current pool configuration or active=false when the
// relay must stay inert.
func (r *dnsRelay) snapshot() (ctx context.Context, target string, gen uint64, active bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.mode != contract.DNSModePool || r.fwd == "" {
		return nil, "", 0, false
	}
	return r.stateCtx, r.fwd, r.gen, true
}

func (r *dnsRelay) currentLocked(gen uint64, target string) bool {
	return !r.closed && r.mode == contract.DNSModePool && r.fwd == target && r.gen == gen
}

func (r *dnsRelay) stillCurrent(gen uint64, target string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.currentLocked(gen, target)
}

var errRelayStale = errors.New("the DNS relay generation changed")

func (r *dnsRelay) dialUpstream(ctx context.Context, network, target string) (net.Conn, error) {
	if r.opts.dial != nil {
		return r.opts.dial(ctx, network, target)
	}
	dialer := net.Dialer{Timeout: r.opts.dialTimeout}
	return dialer.DialContext(ctx, network, target)
}

// registerUpstream adds an established upstream connection to the current
// generation under the relay lock. A generation change either closes a
// registered connection or makes registration fail, so a stale goroutine can
// never write to an old target.
func (r *dnsRelay) registerUpstream(conn net.Conn, gen uint64, target string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.currentLocked(gen, target) {
		return false
	}
	r.upstream[conn] = struct{}{}
	return true
}

func (r *dnsRelay) unregisterUpstream(conn net.Conn) {
	r.mu.Lock()
	delete(r.upstream, conn)
	r.mu.Unlock()
}

// writeUpstream serializes generation validation with the actual write. An
// Update or Close that changes the generation waits for an in-progress write
// and then closes the connection, so no old-generation bytes are sent after
// the switch returns.
func (r *dnsRelay) writeUpstream(conn net.Conn, data []byte, gen uint64, target string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.currentLocked(gen, target) {
		return errRelayStale
	}
	_, err := conn.Write(data)
	return err
}

func (r *dnsRelay) writeUDPClient(data []byte, client *net.UDPAddr, gen uint64, target string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.currentLocked(gen, target) {
		return errRelayStale
	}
	_, err := r.udp.WriteTo(data, client)
	return err
}

func (r *dnsRelay) writeTCPClient(conn net.Conn, frame []byte, gen uint64, target string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.currentLocked(gen, target) {
		return errRelayStale
	}
	_, err := conn.Write(frame)
	return err
}

func (r *dnsRelay) markHealthy(gen uint64, target string, ok bool) {
	if !r.stillCurrent(gen, target) {
		return
	}
	r.healthy.Store(ok)
}

func (r *dnsRelay) acquire() (release func(), ok bool) {
	select {
	case r.sem <- struct{}{}:
		return func() { <-r.sem }, true
	default:
		return nil, false
	}
}

func relayLoopbackAddr(addr net.Addr) bool {
	switch a := addr.(type) {
	case *net.UDPAddr:
		return a != nil && a.IP != nil && a.IP.IsLoopback()
	case *net.TCPAddr:
		return a != nil && a.IP != nil && a.IP.IsLoopback()
	default:
		return false
	}
}

func (r *dnsRelay) serveUDP() {
	buf := make([]byte, r.opts.maxUDPPayload+1)
	for {
		n, remote, err := r.udp.ReadFrom(buf)
		if err != nil {
			return
		}
		// Inert path: drop without parsing, forwarding or logging.
		if n <= 0 || n > r.opts.maxUDPPayload || !relayLoopbackAddr(remote) {
			continue
		}
		ctx, target, gen, active := r.snapshot()
		if !active {
			continue
		}
		if !r.rate.allow(time.Now()) {
			continue
		}
		release, ok := r.acquire()
		if !ok {
			continue
		}
		payload := append([]byte(nil), buf[:n]...)
		dst := cloneUDPAddr(remote)
		go func() {
			defer release()
			r.forwardUDP(ctx, target, gen, payload, dst)
		}()
	}
}

func cloneUDPAddr(addr net.Addr) *net.UDPAddr {
	if a, ok := addr.(*net.UDPAddr); ok {
		ip := append(net.IP(nil), a.IP...)
		return &net.UDPAddr{IP: ip, Port: a.Port, Zone: a.Zone}
	}
	return nil
}

func (r *dnsRelay) forwardUDP(ctx context.Context, target string, gen uint64, payload []byte, client *net.UDPAddr) {
	if client == nil || ctx.Err() != nil {
		return
	}
	conn, err := r.dialUpstream(ctx, "udp", target)
	if err != nil {
		if ctx.Err() == nil {
			r.markHealthy(gen, target, false)
		}
		return
	}
	if !r.registerUpstream(conn, gen, target) {
		_ = conn.Close()
		return
	}
	defer func() {
		r.unregisterUpstream(conn)
		_ = conn.Close()
	}()
	deadline := time.Now().Add(r.opts.responseWindow)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	if err := r.writeUpstream(conn, payload, gen, target); err != nil {
		if !errors.Is(err, errRelayStale) && ctx.Err() == nil {
			r.markHealthy(gen, target, false)
		}
		return
	}
	resp := make([]byte, r.opts.maxUDPPayload+1)
	n, err := conn.Read(resp)
	if err != nil {
		if ctx.Err() == nil {
			r.markHealthy(gen, target, false)
		}
		return
	}
	if n <= 0 || n > r.opts.maxUDPPayload || !r.stillCurrent(gen, target) {
		return
	}
	if err := r.writeUDPClient(resp[:n], client, gen, target); err != nil {
		return
	}
	r.markHealthy(gen, target, true)
}

func (r *dnsRelay) serveTCP() {
	for {
		conn, err := r.tcp.Accept()
		if err != nil {
			return
		}
		if !relayLoopbackAddr(conn.RemoteAddr()) {
			_ = conn.Close()
			continue
		}
		ctx, target, gen, active := r.snapshot()
		if !active {
			_ = conn.Close()
			continue
		}
		if !r.rate.allow(time.Now()) {
			_ = conn.Close()
			continue
		}
		release, ok := r.acquire()
		if !ok {
			_ = conn.Close()
			continue
		}
		r.mu.Lock()
		if r.closed || r.mode != contract.DNSModePool || r.fwd != target || r.gen != gen {
			r.mu.Unlock()
			_ = conn.Close()
			release()
			continue
		}
		r.active[conn] = struct{}{}
		r.mu.Unlock()
		go func() {
			defer release()
			defer func() {
				r.mu.Lock()
				delete(r.active, conn)
				r.mu.Unlock()
				_ = conn.Close()
			}()
			r.forwardTCP(ctx, target, gen, conn)
		}()
	}
}

func (r *dnsRelay) forwardTCP(ctx context.Context, target string, gen uint64, client net.Conn) {
	upstream, err := r.dialUpstream(ctx, "tcp", target)
	if err != nil {
		if ctx.Err() == nil {
			r.markHealthy(gen, target, false)
		}
		return
	}
	if !r.registerUpstream(upstream, gen, target) {
		_ = upstream.Close()
		return
	}
	defer func() {
		r.unregisterUpstream(upstream)
		_ = upstream.Close()
	}()

	request := make([]byte, r.opts.maxTCPMessage)
	frame := make([]byte, 2+r.opts.maxTCPMessage)
	for {
		_ = client.SetReadDeadline(time.Now().Add(r.opts.tcpIdle))
		var length [2]byte
		if _, err := io.ReadFull(client, length[:]); err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && ctx.Err() == nil && r.stillCurrent(gen, target) {
				r.markHealthy(gen, target, false)
			}
			return
		}
		size := int(binary.BigEndian.Uint16(length[:]))
		if size == 0 || size > r.opts.maxTCPMessage {
			return
		}
		if !r.rate.allow(time.Now()) || !r.stillCurrent(gen, target) || ctx.Err() != nil {
			return
		}
		if _, err := io.ReadFull(client, request[:size]); err != nil {
			return
		}
		if !r.stillCurrent(gen, target) || ctx.Err() != nil {
			return
		}
		_ = upstream.SetDeadline(time.Now().Add(r.opts.responseWindow))
		binary.BigEndian.PutUint16(frame[:2], uint16(size))
		copy(frame[2:2+size], request[:size])
		if err := r.writeUpstream(upstream, frame[:2+size], gen, target); err != nil {
			if !errors.Is(err, errRelayStale) && ctx.Err() == nil {
				r.markHealthy(gen, target, false)
			}
			return
		}
		if _, err := io.ReadFull(upstream, length[:]); err != nil {
			if ctx.Err() == nil {
				r.markHealthy(gen, target, false)
			}
			return
		}
		respSize := int(binary.BigEndian.Uint16(length[:]))
		if respSize == 0 || respSize > r.opts.maxTCPMessage {
			r.markHealthy(gen, target, false)
			return
		}
		if _, err := io.ReadFull(upstream, frame[2:2+respSize]); err != nil {
			if ctx.Err() == nil {
				r.markHealthy(gen, target, false)
			}
			return
		}
		if ctx.Err() != nil || !r.stillCurrent(gen, target) {
			return
		}
		binary.BigEndian.PutUint16(frame[:2], uint16(respSize))
		_ = client.SetWriteDeadline(time.Now().Add(r.opts.responseWindow))
		if err := r.writeTCPClient(client, frame[:2+respSize], gen, target); err != nil {
			return
		}
		r.markHealthy(gen, target, true)
	}
}
