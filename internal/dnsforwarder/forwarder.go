package dnsforwarder

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"routelatch/internal/contract"
)

// Fixed, input-free errors. None of them embeds a resolver URL, query name,
// query bytes, destination, address or exit.
var (
	ErrDialRequired   = errors.New("dnsforwarder: dial function is required")
	ErrInvalidOptions = errors.New("dnsforwarder: invalid options")
	ErrAlreadyStarted = errors.New("dnsforwarder: already started")
	ErrListenFailed   = errors.New("dnsforwarder: loopback listener unavailable")
	ErrStartCanceled  = errors.New("dnsforwarder: start context canceled")
	ErrClosed         = errors.New("dnsforwarder: closed")
)

// FailureReason is a fixed upstream failure identifier. The values are the
// contract warning vocabulary (docs/contracts.md §12.5) so callers can publish
// them directly in status.dns.last_error/status.warnings without sanitizing
// free-form text.
type FailureReason string

const (
	// FailurePoolUnavailable covers unreachable resolver/exit, timeout,
	// non-200 status, wrong media type, malformed/mismatched answer and other
	// upstream or protocol failures.
	FailurePoolUnavailable FailureReason = FailureReason(contract.DNSWarningPoolUnavailable)
	// FailureResolverTLSInvalid covers certificate verification and IP SAN/
	// hostname verification failures detected before an exchange.
	FailureResolverTLSInvalid FailureReason = FailureReason(contract.DNSWarningResolverTLSInvalid)
	// FailureRedirectInvalid covers a redirect with a missing, empty, multiple
	// or invalid Location, an invalid or non-HTTPS target, a canonical visited
	// loop or exceeding the redirect hop cap.
	FailureRedirectInvalid FailureReason = FailureReason(contract.DNSWarningResolverRedirectInvalid)
)

// Valid reports whether r is one of the fixed forwarder failure identifiers.
func (r FailureReason) Valid() bool {
	return r == FailurePoolUnavailable || r == FailureResolverTLSInvalid || r == FailureRedirectInvalid
}

// DialFunc dials one TCP connection to the resolver through the caller's
// explicit DNS-egress exception (engine/pool). The address is the validated
// resolver host:port; the forwarder never falls back to a direct dial.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Default bounds and timeouts (docs/contracts.md §12.3).
const (
	DefaultQueryTimeout       = 3500 * time.Millisecond
	MinQueryTimeout           = 3 * time.Second
	MaxQueryTimeout           = 4 * time.Second
	DefaultTCPIdleTimeout     = 10 * time.Second
	DefaultMaxConcurrent      = 64
	DefaultMaxQueue           = 128
	DefaultRatePerSecond      = 200
	DefaultRateBurst          = 400
	DefaultMaxTCPConnections  = 128
	maxConfigurableConcurrent = 1024
	maxConfigurableQueue      = 65536
	maxConfigurableTCPConns   = 4096
)

// Options configures a Forwarder. The zero value selects defaults.
type Options struct {
	// QueryTimeout bounds one query from acceptance through final response,
	// including queue wait, dial, TLS handshake, HTTP exchange and body read.
	// Zero selects DefaultQueryTimeout. A non-zero value must be between
	// MinQueryTimeout (3s) and MaxQueryTimeout (4s).
	QueryTimeout time.Duration
	// TCPIdleTimeout bounds an idle TCP client connection. Zero selects
	// DefaultTCPIdleTimeout.
	TCPIdleTimeout time.Duration
	// MaxConcurrent bounds simultaneously executing upstream exchanges across
	// UDP and TCP clients. Zero selects DefaultMaxConcurrent.
	MaxConcurrent int
	// MaxQueue bounds queries waiting for a concurrency slot (and the UDP
	// dispatch queue). Zero selects DefaultMaxQueue.
	MaxQueue int
	// RatePerSecond and RateBurst configure the global query token bucket.
	// Zero values select DefaultRatePerSecond and DefaultRateBurst.
	RatePerSecond int
	RateBurst     int
	// MaxTCPConnections bounds simultaneously accepted loopback TCP clients.
	// Zero selects DefaultMaxTCPConnections.
	MaxTCPConnections int
	// OnFailure, when non-nil, is called synchronously with a fixed
	// FailureReason after an upstream failure. It must return promptly and
	// must not call Close on the forwarder.
	OnFailure func(FailureReason)
	// ServerName is the optional dns_resolver_server_name override for an
	// IP-literal resolver URL. It selects TLS certificate verification/SNI and
	// HTTP Host/:authority while the TCP dial still targets the resolver IP.
	// It is rejected with a fixed error for invalid values or a hostname/missing
	// resolver; it never appears in errors, status or logs.
	ServerName string
}

type options struct {
	queryTimeout      time.Duration
	tcpIdleTimeout    time.Duration
	maxConcurrent     int
	maxQueue          int
	ratePerSecond     int
	rateBurst         int
	maxTCPConnections int
}

// Forwarder is the loopback DNS-to-DoH forwarder. Create it with New, start
// it with Start, and stop it with Close. Invalidate cancels in-flight upstream
// work and closes active upstream connections without stopping the listener.
type Forwarder struct {
	resolver      contract.DNSResolver
	serverName    string
	dial          DialFunc
	unavailable   bool
	opts          options
	initialTarget *dohTarget
	onFailure     func(FailureReason)
	limiter       *rateLimiter

	lastFailure atomic.Value

	baseCtx    context.Context
	baseCancel context.CancelFunc
	closedFlag atomic.Bool
	closeOnce  sync.Once

	genMu     sync.Mutex
	genCtx    context.Context
	genCancel context.CancelFunc
	upstreams map[*upstreamConn]struct{}

	stateMu   sync.Mutex
	started   bool
	target    netip.AddrPort
	udpConn   *net.UDPConn
	tcpLn     *net.TCPListener
	watchStop chan struct{}

	// Test seams wrapping the real listener operations; nil uses them directly.
	wrapUDPRead   udpReadWrapper
	wrapTCPAccept tcpAcceptWrapper

	udpQueue chan udpJob
	sem      chan struct{}
	waiters  atomic.Int32

	tcpSlots    chan struct{}
	clientMu    sync.Mutex
	clientConns map[net.Conn]struct{}

	wg sync.WaitGroup
}

type udpJob struct {
	query  []byte
	info   queryInfo
	src    netip.AddrPort
	ctx    context.Context
	cancel context.CancelFunc
}

func normalizeOptions(opts Options) (options, error) {
	out := options{
		queryTimeout:      opts.QueryTimeout,
		tcpIdleTimeout:    opts.TCPIdleTimeout,
		maxConcurrent:     opts.MaxConcurrent,
		maxQueue:          opts.MaxQueue,
		ratePerSecond:     opts.RatePerSecond,
		rateBurst:         opts.RateBurst,
		maxTCPConnections: opts.MaxTCPConnections,
	}
	if out.queryTimeout == 0 {
		out.queryTimeout = DefaultQueryTimeout
	} else if out.queryTimeout < MinQueryTimeout || out.queryTimeout > MaxQueryTimeout {
		return options{}, ErrInvalidOptions
	}
	if out.tcpIdleTimeout == 0 {
		out.tcpIdleTimeout = DefaultTCPIdleTimeout
	} else if out.tcpIdleTimeout < 0 {
		return options{}, ErrInvalidOptions
	}
	if out.maxConcurrent == 0 {
		out.maxConcurrent = DefaultMaxConcurrent
	} else if out.maxConcurrent < 0 || out.maxConcurrent > maxConfigurableConcurrent {
		return options{}, ErrInvalidOptions
	}
	if out.maxQueue == 0 {
		out.maxQueue = DefaultMaxQueue
	} else if out.maxQueue < 0 || out.maxQueue > maxConfigurableQueue {
		return options{}, ErrInvalidOptions
	}
	if out.ratePerSecond == 0 {
		out.ratePerSecond = DefaultRatePerSecond
	} else if out.ratePerSecond < 0 {
		return options{}, ErrInvalidOptions
	}
	if out.rateBurst == 0 {
		out.rateBurst = DefaultRateBurst
	} else if out.rateBurst < 0 {
		return options{}, ErrInvalidOptions
	}
	if out.maxTCPConnections == 0 {
		out.maxTCPConnections = DefaultMaxTCPConnections
	} else if out.maxTCPConnections < 0 || out.maxTCPConnections > maxConfigurableTCPConns {
		return options{}, ErrInvalidOptions
	}
	return out, nil
}

// New validates the resolver URL/server-name pair, dial seam and options and
// constructs a Forwarder. It does not bind the listener yet. The resolver must
// satisfy contract.ValidateDNSResolverPair (https IP-literal or ASCII hostname
// URL with an optional IP-literal-only server-name override); errors never
// echo the rejected URL or server name.
func New(resolverURL string, dial DialFunc, opts Options) (*Forwarder, error) {
	resolver, serverName, err := contract.ValidateDNSResolverPair(resolverURL, opts.ServerName)
	if err != nil {
		return nil, err
	}
	if dial == nil {
		return nil, ErrDialRequired
	}
	cfg, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	initialTarget, err := newDoHTarget(resolver, serverName)
	if err != nil {
		return nil, err
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	genCtx, genCancel := context.WithCancel(baseCtx)
	f := &Forwarder{
		resolver:      resolver,
		serverName:    serverName,
		dial:          dial,
		opts:          cfg,
		initialTarget: initialTarget,
		onFailure:     opts.OnFailure,
		limiter:       newRateLimiter(cfg.ratePerSecond, cfg.rateBurst),
		baseCtx:       baseCtx,
		baseCancel:    baseCancel,
		genCtx:        genCtx,
		genCancel:     genCancel,
		upstreams:     make(map[*upstreamConn]struct{}),
		udpQueue:      make(chan udpJob, cfg.maxQueue),
		sem:           make(chan struct{}, cfg.maxConcurrent),
		tcpSlots:      make(chan struct{}, cfg.maxTCPConnections),
		clientConns:   make(map[net.Conn]struct{}),
	}
	return f, nil
}

// NewUnavailable constructs a fail-closed forwarder for the persisted
// missing/invalid-resolver case (docs/contracts.md §12.2, §12.6). It starts
// the same loopback UDP+TCP listener and caps, but every valid query receives
// SERVFAIL without dialing or running DoH, and OnFailure is not invoked (the
// caller already reports resolver_missing/resolver_invalid in status).
func NewUnavailable(opts Options) (*Forwarder, error) {
	cfg, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	genCtx, genCancel := context.WithCancel(baseCtx)
	return &Forwarder{
		unavailable: true,
		opts:        cfg,
		onFailure:   opts.OnFailure,
		limiter:     newRateLimiter(cfg.ratePerSecond, cfg.rateBurst),
		baseCtx:     baseCtx,
		baseCancel:  baseCancel,
		genCtx:      genCtx,
		genCancel:   genCancel,
		upstreams:   make(map[*upstreamConn]struct{}),
		udpQueue:    make(chan udpJob, cfg.maxQueue),
		sem:         make(chan struct{}, cfg.maxConcurrent),
		tcpSlots:    make(chan struct{}, cfg.maxTCPConnections),
		clientConns: make(map[net.Conn]struct{}),
	}, nil
}

// Start binds 127.0.0.1 UDP+TCP on the same ephemeral port and starts serving.
// The returned target is also available from Target. Canceling ctx stops the
// forwarder as if Close were called. Start may be called only once.
func (f *Forwarder) Start(ctx context.Context) (netip.AddrPort, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return netip.AddrPort{}, ErrStartCanceled
	}
	if f.closedFlag.Load() {
		return netip.AddrPort{}, ErrClosed
	}
	tcpLn, udpConn, target, err := listenLoopbackPair()
	if err != nil {
		return netip.AddrPort{}, ErrListenFailed
	}

	f.stateMu.Lock()
	if f.closedFlag.Load() {
		f.stateMu.Unlock()
		_ = tcpLn.Close()
		_ = udpConn.Close()
		return netip.AddrPort{}, ErrClosed
	}
	if f.started {
		f.stateMu.Unlock()
		_ = tcpLn.Close()
		_ = udpConn.Close()
		return netip.AddrPort{}, ErrAlreadyStarted
	}
	f.started = true
	f.tcpLn = tcpLn
	f.udpConn = udpConn
	f.target = target
	watchStop := make(chan struct{})
	f.watchStop = watchStop
	f.wg.Add(2 + f.opts.maxConcurrent)
	readUDP := udpReadFunc(udpConn.ReadFromUDPAddrPort)
	if f.wrapUDPRead != nil {
		readUDP = f.wrapUDPRead(readUDP)
	}
	acceptTCP := tcpAcceptFunc(func() (net.Conn, error) {
		return tcpLn.AcceptTCP()
	})
	if f.wrapTCPAccept != nil {
		acceptTCP = f.wrapTCPAccept(acceptTCP)
	}
	f.stateMu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
			_ = f.Close()
		case <-watchStop:
		}
	}()
	go f.udpReadLoop(readUDP)
	go f.tcpAcceptLoop(acceptTCP)
	for i := 0; i < f.opts.maxConcurrent; i++ {
		go f.udpWorker()
	}
	return target, nil
}

// Target returns the bound loopback UDP+TCP target. It is zero before a
// successful Start and remains the last bound target after Close.
func (f *Forwarder) Target() netip.AddrPort {
	f.stateMu.Lock()
	defer f.stateMu.Unlock()
	return f.target
}

// Invalidate cancels in-flight and queued queries (they fail closed with
// SERVFAIL when the listener is still open) and closes active upstream
// connections. New queries use the fresh post-invalidation generation and
// open fresh connections. It leaves the listener running. It is the seam for
// resolver, selected-exit, policy-selection and mode changes owned by control.
func (f *Forwarder) Invalidate() {
	if f.closedFlag.Load() {
		return
	}
	f.genMu.Lock()
	oldCancel := f.genCancel
	old := f.upstreams
	f.upstreams = make(map[*upstreamConn]struct{})
	f.genCtx, f.genCancel = context.WithCancel(f.baseCtx)
	if oldCancel != nil {
		oldCancel()
	}
	f.genMu.Unlock()
	for u := range old {
		u.close()
	}
}

// Close stops accepting UDP/TCP, cancels all in-flight and queued queries,
// closes active upstream connections and waits for handler goroutines. It is
// idempotent and returns nil.
func (f *Forwarder) Close() error {
	f.closeOnce.Do(func() {
		f.closedFlag.Store(true)
		f.baseCancel()

		f.genMu.Lock()
		if f.genCancel != nil {
			f.genCancel()
		}
		old := f.upstreams
		f.upstreams = make(map[*upstreamConn]struct{})
		f.genMu.Unlock()
		for u := range old {
			u.close()
		}

		f.stateMu.Lock()
		udpConn := f.udpConn
		tcpLn := f.tcpLn
		watchStop := f.watchStop
		f.watchStop = nil
		f.stateMu.Unlock()
		if watchStop != nil {
			close(watchStop)
		}
		if udpConn != nil {
			_ = udpConn.Close()
		}
		if tcpLn != nil {
			_ = tcpLn.Close()
		}

		f.clientMu.Lock()
		conns := make([]net.Conn, 0, len(f.clientConns))
		for c := range f.clientConns {
			conns = append(conns, c)
		}
		f.clientMu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}

		f.wg.Wait()
	})
	return nil
}

// LastFailure returns the most recent fixed upstream failure reason, or ""
// if none has been reported.
func (f *Forwarder) LastFailure() FailureReason {
	if v := f.lastFailure.Load(); v != nil {
		if r, ok := v.(FailureReason); ok {
			return r
		}
	}
	return ""
}

func (f *Forwarder) report(reason FailureReason) {
	if !reason.Valid() {
		reason = FailurePoolUnavailable
	}
	if v := f.lastFailure.Load(); v == nil || v.(FailureReason) != reason {
		f.lastFailure.Store(reason)
	}
	if f.onFailure != nil {
		f.onFailure(reason)
	}
}

func (f *Forwarder) newQueryContext(deadline time.Time) (context.Context, context.CancelFunc, bool) {
	if f.closedFlag.Load() || f.baseCtx.Err() != nil {
		return nil, nil, false
	}
	f.genMu.Lock()
	gen := f.genCtx
	f.genMu.Unlock()
	if gen == nil {
		return nil, nil, false
	}
	ctx, cancel := context.WithDeadline(gen, deadline)
	return ctx, cancel, true
}

func (f *Forwarder) acquire(ctx context.Context) (func(), bool) {
	select {
	case f.sem <- struct{}{}:
		return func() { <-f.sem }, true
	default:
	}
	n := f.waiters.Add(1)
	if int(n) > f.opts.maxQueue {
		f.waiters.Add(-1)
		return nil, false
	}
	defer f.waiters.Add(-1)
	select {
	case f.sem <- struct{}{}:
		return func() { <-f.sem }, true
	case <-ctx.Done():
		return nil, false
	}
}

// processValidQuery runs one already-validated query subject to the shared
// concurrency/queue caps. It returns nil only when the forwarder is closed;
// otherwise it always returns a wire response (never forwarding an unvalidated
// upstream answer).
func (f *Forwarder) processValidQuery(ctx context.Context, q queryInfo, msg []byte) []byte {
	release, ok := f.acquire(ctx)
	if !ok {
		if f.baseCtx.Err() != nil {
			return nil
		}
		return successOrFailResponse(q, rcodeServFail)
	}
	defer release()
	if ctx.Err() != nil {
		if f.baseCtx.Err() != nil {
			return nil
		}
		return successOrFailResponse(q, rcodeServFail)
	}
	if f.unavailable {
		return successOrFailResponse(q, rcodeServFail)
	}
	body, ok := f.dohExchange(ctx, msg)
	if !ok {
		return successOrFailResponse(q, rcodeServFail)
	}
	if !validateResponse(body, q) {
		f.report(FailurePoolUnavailable)
		return successOrFailResponse(q, rcodeServFail)
	}
	return restoreClientID(body, q.id)
}
