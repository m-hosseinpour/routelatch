package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"

	"routelatch/internal/contract"
)

// Per-flow UDP egress (docs/contracts.md §11.4–11.8).
//
// The engine does not select an exit and does not decide routing: the caller
// names the exit the same pool/manual-pin selection picked for TCP, and the
// engine only opens, carries and classifies one UDP flow through it. A flow is
// one SOCKS UDP header destination (an IP for TUN, a domain for an explicit
// SOCKS client), never a sniffed domain: the sniffed domain is policy metadata
// (see sniff.go) while the dial target stays the client's datagram address so
// no second resolution happens (§1.7, §11.4).
//
// Everything here is in-memory: flows, the capability cache and the counters
// are process-local, carry no destination into logs or status and are gone on
// restart (D21, §11.2).

// UDPFlow is one datagram flow to one dial target through one exit.
//
// Send and Recv each carry a deadline; a zero deadline means "no deadline". The
// pinned core's conn implements SetDeadline as a no-op, so this wrapper enforces
// both bounds itself. An expired bound is flow-fatal: the flow is torn down
// before the call returns, because the length-prefixed UDP stream cannot resume
// after a partially written datagram, and a blocked read cannot be interrupted
// any other way. Close is idempotent and always unblocks a pending call.
type UDPFlow interface {
	// Send writes exactly one datagram with the pooled payload cap of the
	// dial target (contract.UDPPayloadIPv4 or contract.UDPPayloadIPv6).
	Send(datagram []byte, deadline time.Time) error
	// Recv reads exactly one datagram. buf should be at least
	// contract.UDPPayloadIPv4 bytes: the pinned core's UDP splitter silently
	// truncates a datagram that does not fit, and that cannot be detected here.
	Recv(buf []byte, deadline time.Time) (int, error)
	// Close releases the flow. No destination or domain is ever in its error.
	Close() error
}

// UDPFlowRequest is one UDP flow through one selected exit. Exit is required:
// the engine never picks or substitutes an exit, and an empty value is
// PoolUnavailable rather than a cue to use a default (docs/contracts.md §2.5).
type UDPFlowRequest struct {
	Exit          contract.ExitID
	Target        contract.DialTarget
	PolicyVersion contract.PolicyVersion
	// UDPFailover opts this flow into the short recent-failure avoid list
	// (D69). It defaults to false: without it a failed flow records nothing
	// and a new flow ignores any recorded hint, so the default behavior is
	// unchanged. Nothing here retries or replays a datagram.
	UDPFailover bool
}

// UDPFlowError is the engine's classified UDP flow failure. Failure carries the
// contract classification; Counter names the engine-owned counter this refusal
// belongs to and is empty for an ambiguous failure, which must never create a
// capability entry. Capability reports that the exit+port is proven unable to
// carry UDP (cached or just proven). Avoid reports the weaker, short-lived
// recent-failure cooldown recorded only under the opt-in udp_failover path: it
// is not capability proof and never changes the capability display, but a new
// opted-in flow may try one other exit before sending (D69). Error() is the
// Failure's redacted message, never a destination, domain or SNI.
type UDPFlowError struct {
	Failure    *contract.Failure
	Counter    contract.UDPCounter
	Capability bool
	Avoid      bool
}

// Error implements error. It never formats the wrapped cause, which routinely
// names the exit endpoint or a core destination (A09, D21).
func (e *UDPFlowError) Error() string {
	if e.Failure == nil {
		return "engine.udp: UDP flow failure"
	}
	return e.Failure.Error()
}

// Unwrap exposes the contract failure to errors.Is/errors.As.
func (e *UDPFlowError) Unwrap() error {
	if e.Failure == nil {
		return nil
	}
	return e.Failure
}

// UDPCounters is the engine's in-memory UDP counter set. Values are monotonic
// from process start, count datagrams except policy_fallbacks (flows), carry no
// destination and are never persisted (docs/contracts.md §11.2). Only the
// counters the engine owns are accepted; the TUN service owns its own two.
type UDPCounters struct {
	mu     sync.Mutex
	values map[contract.UDPCounter]uint64
}

func newUDPCounters() *UDPCounters {
	c := &UDPCounters{values: make(map[contract.UDPCounter]uint64, len(contract.EngineUDPCounters()))}
	for _, id := range contract.EngineUDPCounters() {
		c.values[id] = 0
	}
	return c
}

// Add increments one engine-owned counter. An unknown or TUN-owned identifier,
// or a zero increment, is ignored so this set never reports a counter it does
// not own.
func (c *UDPCounters) Add(counter contract.UDPCounter, n uint64) {
	if n == 0 || !engineOwnedUDPCounter(counter) {
		return
	}
	c.mu.Lock()
	if c.values == nil {
		c.values = make(map[contract.UDPCounter]uint64, len(contract.EngineUDPCounters()))
	}
	c.values[counter] += n
	c.mu.Unlock()
}

// Snapshot returns every engine-owned counter, including zeros, so a reader can
// report a stable, destination-free picture; contract.EngineUDPCounters gives
// the status order.
func (c *UDPCounters) Snapshot() map[contract.UDPCounter]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[contract.UDPCounter]uint64, len(c.values))
	for _, id := range contract.EngineUDPCounters() {
		out[id] = c.values[id]
	}
	return out
}

func engineOwnedUDPCounter(counter contract.UDPCounter) bool {
	for _, id := range contract.EngineUDPCounters() {
		if id == counter {
			return true
		}
	}
	return false
}

// UDPCounters returns the engine's counter set for status. It is created on
// first use so a zero-value Engine in a test cannot panic; the counters belong
// to the process, not to an engine restart (docs/contracts.md §11.2).
func (e *Engine) UDPCounters() *UDPCounters {
	e.udpMu.Lock()
	defer e.udpMu.Unlock()
	if e.udpCounters == nil {
		e.udpCounters = newUDPCounters()
	}
	return e.udpCounters
}

// udpSessionOpener is the seam around the core dial. Production uses
// dialCoreUDP; a test substitutes it to inject a specific stream failure
// without a real exit.
type udpSessionOpener func(ctx context.Context, spec *exitSpec, target contract.Destination) (*udpSession, error)

// udpSession is one opened UDP stream through the pinned core. tracker reports
// the core's transport errors, including explicit protocol/feature refusals;
// cancel ends the session context.
type udpSession struct {
	conn    net.Conn
	tracker *errorTracker
	cancel  context.CancelFunc
}

// OpenUDPFlow opens one UDP flow to req.Target through req.Exit.
//
// VLESS, Trojan, VMess and Shadowsocks go through the pinned core over
// transports whose framing preserves datagrams. SOCKS5 uses the adapter's own
// UDP ASSOCIATE client so this package can parse the exit's reply and keep the
// control connection for the flow's lifetime; hysteria2 reuses that client
// against the sing-box sidecar's loopback mixed inbound (§11.5). Every other
// combination is an explicit, documented capability gap handled as
// blocked_capability: HTTP has no UDP (D24/D42). A gap is never
// a silent direct path; the caller decides drop (on-block) or direct fallback
// (on-fallback). The caller must not send DNS/53 here: port policy belongs to
// the router (§11.7).
func (e *Engine) OpenUDPFlow(ctx context.Context, req UDPFlowRequest) (UDPFlow, error) {
	target := req.Target.Destination
	if err := validateDialDestination(target); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, ctxFailure(ctx, req.Exit, target)
	}
	if req.Exit == "" {
		return nil, poolUnavailable("no exit was selected", req.Exit, target)
	}

	e.mu.RLock()
	stopped := e.stopped
	inst := e.inst
	version := e.version
	spec, ok := e.exits[req.Exit]
	open := e.udpOpen
	sidecar := e.sidecar
	e.mu.RUnlock()

	if stopped || inst == nil {
		return nil, &contract.Failure{
			Kind:        contract.Stopped,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Destination: target,
			Message:     "engine is stopped",
		}
	}
	if !ok {
		return nil, poolUnavailable("exit is not configured", req.Exit, target)
	}
	if req.PolicyVersion < version {
		return nil, &contract.Failure{
			Kind:        contract.Canceled,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Exit:        req.Exit,
			Destination: target,
			Retryable:   true,
			Message:     "policy version is stale; route the destination again",
		}
	}
	// The external Xray engine carries TCP only in this version. Refusing the
	// flow here is a typed capability answer: it is never a direct datagram and
	// it never pretends the flow succeeded. It is checked before the protocol
	// gaps so the reason names the actual owner of the exit.
	if spec.external {
		return nil, e.udpCapabilityBlocked(spec.exit.ID, target,
			"the external Xray engine does not carry UDP in this version")
	}
	if reason := udpStaticGap(spec, target.Port); reason != "" {
		return nil, e.udpCapabilityBlocked(spec.exit.ID, target, reason)
	}
	if e.udpCapabilityCache().incapable(spec.exit.ID, target.Port) {
		return nil, e.udpCapabilityBlocked(spec.exit.ID, target,
			"the exit is known to refuse UDP for this port")
	}
	if req.UDPFailover && e.udpRecentFailureCache().recent(spec.exit.ID, target.Port) {
		return nil, e.udpRecentFailure(spec.exit.ID, target)
	}

	// A hysteria2 exit is carried by the sidecar's loopback mixed inbound. The
	// TCP path is unchanged; only the datagram path reuses the SOCKS5 UDP
	// adapter. A missing runtime or tag is not permission to dial direct or to
	// try another exit (docs/contracts.md §11.5).
	if spec.sidecar {
		if sidecar == nil {
			return nil, e.udpCapabilityUnavailable(spec.exit.ID, target,
				"the sing-box sidecar is unavailable")
		}
		handoff, ok := sidecar.Handoff(spec.exit.Tag)
		if !ok {
			return nil, e.udpCapabilityUnavailable(spec.exit.ID, target,
				"the sing-box sidecar has no handoff for this exit")
		}
		return e.openSidecarUDPFlow(ctx, spec, target, handoff, req.UDPFailover)
	}

	// A SOCKS5 exit is dialed and framed by this package, not the pinned core.
	// The test seam (udpOpen) still takes precedence so unit tests can supply a
	// core-shaped session without a real exit.
	if open == nil && spec.record.Protocol == contract.ProtocolSOCKS5 {
		return e.openSOCKS5UDPFlow(ctx, spec, target, req.UDPFailover)
	}
	if open == nil {
		open = func(ctx context.Context, spec *exitSpec, target contract.Destination) (*udpSession, error) {
			return e.dialCoreUDP(ctx, inst, spec, target)
		}
	}
	sess, err := open(ctx, spec, target)
	if err != nil {
		return nil, err
	}

	flow := &coreUDPFlow{
		sess:     sess,
		engine:   e,
		ctx:      ctx,
		exit:     spec.exit.ID,
		target:   target,
		cap:      udpPooledPayloadCap(target),
		failover: req.UDPFailover,
	}
	flow.stopWatch = context.AfterFunc(ctx, func() { _ = flow.Close() })
	if !e.track(flow) {
		_ = flow.Close()
		return nil, &contract.Failure{
			Kind:        contract.Canceled,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Exit:        spec.exit.ID,
			Destination: target,
			Message:     "the engine is stopping",
		}
	}
	// The watcher may have closed the flow between the context check above and
	// the track call; its Close could not untrack an unregistered flow.
	if flow.closed.Load() {
		e.untrack(flow)
		return nil, flow.canceled(nil)
	}
	e.noteWarm(spec)
	return flow, nil
}

// udpStaticGap reports a documented capability gap: a combination the pinned
// core cannot carry UDP over at this stage. It returns a fixed, destination-free
// reason, or "" when the core path may attempt the flow. Only an inherent
// protocol/transport limitation belongs here; a runtime refusal is classified
// from the core's own error instead.
func udpStaticGap(spec *exitSpec, port uint16) string {
	rec := spec.record
	switch rec.Protocol {
	case contract.ProtocolVLESS:
		// Vision over XHTTP was not part of the R43-3 matrix: the cells used a
		// flow-empty VLESS/Trojan record. Keep the combination a documented
		// capability gap for UDP until a cell proves it; import/config still
		// accepts the record for TCP (docs/contracts.md §11.5).
		if rec.Transport == contract.TransportXHTTP &&
			(rec.Flow == "xtls-rprx-vision" || rec.Flow == "xtls-rprx-vision-udp443") {
			return "Vision flow over XHTTP is unproven for UDP"
		}
		// The pinned core rejects UDP/443 for VLESS vision unless the record
		// carries the xtls-rprx-vision-udp443 flow (docs/contracts.md §11.5).
		if port == 443 && rec.Flow != "" && rec.Flow != "xtls-rprx-vision-udp443" {
			return "VLESS vision needs the udp443 flow to carry UDP/443"
		}
		// Plain VLESS UDP/443 goes out without XUDP; the core does not refuse
		// it, so it is not a static gap. R16-J-4 proved raw/tls/ws/grpc carry
		// UDP, and R43-3 proved flow-empty XHTTP over H2 TLS/REALITY/H3.
		return ""
	case contract.ProtocolTrojan:
		// Trojan packetizes datagrams on its TLS stream, so XHTTP carries them
		// like the other stream transports (R43-3).
		return ""
	case contract.ProtocolSOCKS5:
		// The adapter opens its own UDP ASSOCIATE, so the exit is not a static
		// gap; a runtime refusal is classified from its reply (§11.5).
		return ""
	case contract.ProtocolHysteria2:
		// The sidecar's mixed inbound answers UDP ASSOCIATE and relays the
		// datagram (proved against the pinned sing-box 1.14.4 binary); the
		// runtime refuses a flow when that sidecar is absent (§11.5).
		return ""
	case contract.ProtocolShadowsocks:
		// A Shadowsocks exit dials a separate UDP socket with per-datagram
		// AEAD; the server must bind UDP on the same port. A server with UDP
		// disabled normally yields an ambiguous timeout/ICMP, which is not a
		// static gap and never creates a capability entry (§11.5, D58 as
		// amended 2026-12-06).
		return ""
	case contract.ProtocolVMess:
		// VMess carries UDP as a UDP command on its stream: the pinned core
		// wraps non-53/443 flows in mux.cool/XUDP and sends 53/443 as a plain
		// UDP command. No public mux/xudpConcurrency block is involved. A
		// refusal is classified from the core's tracked error, not here
		// (§11.5, D58 as amended 2026-12-06).
		return ""
	case contract.ProtocolHTTP:
		return "HTTP CONNECT has no UDP"
	default:
		return "the exit protocol cannot carry UDP"
	}
}

func (e *Engine) udpCapabilityBlocked(exit contract.ExitID, target contract.Destination, message string) error {
	// A refused open never reaches a datagram, so it does not move the
	// datagram-unit blocked_capability counter here. The caller that owns the
	// queue counts the datagrams it actually drops, once for the final
	// decision; this keeps a pre-send retry from inflating the count (§11.2).
	return &UDPFlowError{
		Failure: &contract.Failure{
			Kind:        contract.Unsupported,
			Path:        contract.PathPool,
			Op:          "engine.udp",
			Exit:        exit,
			Destination: target,
			Message:     message,
		},
		Counter:    contract.UDPCounterBlockedCapability,
		Capability: true,
	}
}

// udpCapabilityUnavailable maps a transient local failure (the sidecar process
// is not running or its inbound refused the association) onto the same
// blocked_capability counter without claiming the exit itself is incapable: no
// capability-cache entry is created, so a restarted sidecar is usable again
// immediately (§11.4). The caller's mode still decides drop (on-block) or
// direct fallback (on-fallback); this function never routes anywhere.
func (e *Engine) udpCapabilityUnavailable(exit contract.ExitID, target contract.Destination, message string) error {
	return &UDPFlowError{
		Failure: &contract.Failure{
			Kind:        contract.Unsupported,
			Path:        contract.PathPool,
			Op:          "engine.udp",
			Exit:        exit,
			Destination: target,
			Message:     message,
		},
		Counter: contract.UDPCounterBlockedCapability,
	}
}

// dialCoreUDP opens the UDP-carrying conn the pinned core returns for a UDP
// destination. VLESS (XUDP) and Trojan packetize one Write as one datagram on
// that conn; ProofAccepted is the only honest class because the core has no
// destination acknowledgement (R-32, docs/contracts.md §2.1–2.3).
func (e *Engine) dialCoreUDP(ctx context.Context, inst *core.Instance, spec *exitSpec, target contract.Destination) (*udpSession, error) {
	dst, err := xrayUDPDestination(target)
	if err != nil {
		return nil, err
	}
	tracker := &errorTracker{}
	sessionCtx, cancel := context.WithCancel(ctx)
	sessionCtx = session.SetForcedOutboundTagToContext(sessionCtx, spec.exit.Tag)
	sessionCtx = session.TrackedConnectionError(sessionCtx, tracker)

	conn, dialErr := core.Dial(sessionCtx, inst, dst)
	if dialErr != nil {
		cancel()
		if ctx.Err() != nil {
			return nil, ctxFailure(ctx, spec.exit.ID, target)
		}
		return nil, exitUnreachable("the engine could not dispatch a UDP flow to the exit", spec.exit.ID, target, dialErr)
	}
	return &udpSession{conn: conn, tracker: tracker, cancel: cancel}, nil
}

// udpPooledPayloadCap is the pool-path payload limit for one dial target. A
// domain target has no known address family, so the smaller IPv6 cap applies
// rather than guessing a larger one.
func udpPooledPayloadCap(target contract.Destination) int {
	if target.Kind == contract.DestIP && target.Addr.Unmap().Is4() {
		return contract.UDPPayloadIPv4
	}
	return contract.UDPPayloadIPv6
}

// udpCapabilityRejection reports whether a tracked core error is an explicit
// protocol/feature refusal to carry UDP, as opposed to a timeout or an
// ambiguous transport failure. The list is deliberately narrow: a false
// capability entry would take a working exit out of the UDP path for the whole
// capability TTL. The text comes from the core and is never echoed.
func udpCapabilityRejection(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, marker := range []string{
		"rejected udp/443",
		"doesn't support udp",
		"does not support udp",
		"udp is not supported",
		"udp not supported",
	} {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// ---- capability cache ----

type udpCapabilityKey struct {
	exit contract.ExitID
	port uint16
}

// udpCapabilityEntry holds the live evidence for one exit+port. Both flags can
// be set when a reply and a later refusal contradict each other; the display
// then stays unknown while the negative flag keeps the open path conservative.
type udpCapabilityEntry struct {
	capable   bool
	incapable bool
	expires   time.Time
}

// udpCapabilityCache is the bounded, expiring, in-memory record of passive UDP
// capability evidence. It is keyed by exit+port, takes a positive entry only
// from an observed reply and a negative one only from a definitive
// protocol/feature rejection (never a timeout or an ambiguous failure), is never
// persisted and never feeds TCP health, ranking or cooldown (docs/contracts.md
// §11.4, §11.8; D69).
type udpCapabilityCache struct {
	mu      sync.Mutex
	now     func() time.Time // test seam; nil means time.Now
	entries map[udpCapabilityKey]udpCapabilityEntry
}

func newUDPCapabilityCache() *udpCapabilityCache {
	return &udpCapabilityCache{entries: make(map[udpCapabilityKey]udpCapabilityEntry)}
}

func (e *Engine) udpCapabilityCache() *udpCapabilityCache {
	e.udpMu.Lock()
	defer e.udpMu.Unlock()
	if e.udpCaps == nil {
		e.udpCaps = newUDPCapabilityCache()
	}
	return e.udpCaps
}

func (c *udpCapabilityCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// incapable reports a live negative entry. An expired entry is removed on the
// way.
func (c *udpCapabilityCache) incapable(exit contract.ExitID, port uint16) bool {
	key := udpCapabilityKey{exit: exit, port: port}
	now := c.clock()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		return false
	}
	if !now.Before(entry.expires) {
		delete(c.entries, key)
		return false
	}
	return entry.incapable
}

// markIncapable records one definitive rejection. A live positive entry for the
// same key is kept: the contradiction is displayed as unknown and the negative
// flag stays authoritative for opening. Expired entries are pruned first, then
// the earliest-expiring entry is evicted so the cache never exceeds
// contract.UDPCapabilityCacheEntries.
func (c *udpCapabilityCache) markIncapable(exit contract.ExitID, port uint16) {
	c.mark(exit, port, false)
}

// markCapable records one observed reply. It can never clear a live negative
// entry: a refusal stays authoritative for opening until its TTL expires.
func (c *udpCapabilityCache) markCapable(exit contract.ExitID, port uint16) {
	c.mark(exit, port, true)
}

func (c *udpCapabilityCache) mark(exit contract.ExitID, port uint16, capable bool) {
	now := c.clock()
	key := udpCapabilityKey{exit: exit, port: port}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, k)
		}
	}
	entry := c.entries[key]
	if _, ok := c.entries[key]; !ok && len(c.entries) >= contract.UDPCapabilityCacheEntries {
		var oldestKey udpCapabilityKey
		var oldest time.Time
		first := true
		for k, e := range c.entries {
			if first || e.expires.Before(oldest) {
				oldestKey, oldest, first = k, e.expires, false
			}
		}
		if !first {
			delete(c.entries, oldestKey)
		}
	}
	if capable {
		entry.capable = true
	} else {
		entry.incapable = true
	}
	entry.expires = now.Add(contract.UDPCapabilityCacheTTL)
	c.entries[key] = entry
}

// capability aggregates every live entry for one exit into the honest
// destination-free display state. Positive evidence alone is capable; negative
// evidence alone is incapable; both (including one contradictory key) or no
// evidence at all is unknown.
func (c *udpCapabilityCache) capability(exit contract.ExitID) contract.UDPCapability {
	now := c.clock()
	c.mu.Lock()
	defer c.mu.Unlock()
	capable, incapable := false, false
	for key, entry := range c.entries {
		if !now.Before(entry.expires) {
			delete(c.entries, key)
			continue
		}
		if key.exit != exit {
			continue
		}
		capable = capable || entry.capable
		incapable = incapable || entry.incapable
	}
	switch {
	case capable && !incapable:
		return contract.UDPCapabilityCapable
	case incapable && !capable:
		return contract.UDPCapabilityIncapable
	default:
		return contract.UDPCapabilityUnknown
	}
}

// entryCount is a test-only view of the bounded size.
func (c *udpCapabilityCache) entryCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// UDPCapability reports the honest, destination-free display state for one exit
// (D69). An exit the engine does not know is unknown. An unconditional static
// gap is negative evidence; a port-specific gap alone is not aggregated because
// it does not prove the other ports. Otherwise the in-memory passive cache
// decides capable/incapable/unknown. Nothing here dials, probes, persists or
// changes TCP health, ranking or selection.
func (e *Engine) UDPCapability(exit contract.ExitID) contract.UDPCapability {
	e.mu.RLock()
	spec, ok := e.exits[exit]
	e.mu.RUnlock()
	if !ok {
		return contract.UDPCapabilityUnknown
	}
	if udpStaticGap(spec, 0) != "" {
		return contract.UDPCapabilityIncapable
	}
	return e.udpCapabilityCache().capability(exit)
}

// ---- recent-failure cooldown ----

const (
	// udpRecentFailureTTL bounds how long a new flow avoids one exit+port that
	// just lost an already-sent flow. It is deliberately much shorter than a
	// capability entry: an ambiguous timeout is flow-level evidence, not proof
	// that the exit cannot carry UDP, so the exit becomes usable again soon.
	udpRecentFailureTTL = 15 * time.Second
	// udpRecentFailureEntries caps the in-memory cooldown map.
	udpRecentFailureEntries = 256
)

type udpRecentFailureKey struct {
	exit contract.ExitID
	port uint16
}

// udpRecentFailureCache is the short, in-memory avoid list for exit+port pairs
// whose already-sent flow failed under the opt-in udp_failover path. It is
// intentionally separate from udpCapabilityCache: a timeout or ambiguous failure
// must not become capability evidence, must not change the capability display,
// and must not touch TCP health, ranking, cooldown or selection (R-32, D69). No
// datagram is replayed; only a new opted-in flow's pre-send selection consults
// it.
type udpRecentFailureCache struct {
	mu      sync.Mutex
	now     func() time.Time // test seam; nil means time.Now
	entries map[udpRecentFailureKey]time.Time
}

func newUDPRecentFailureCache() *udpRecentFailureCache {
	return &udpRecentFailureCache{entries: make(map[udpRecentFailureKey]time.Time)}
}

func (e *Engine) udpRecentFailureCache() *udpRecentFailureCache {
	e.udpMu.Lock()
	defer e.udpMu.Unlock()
	if e.udpFails == nil {
		e.udpFails = newUDPRecentFailureCache()
	}
	return e.udpFails
}

// clockLocked reads the test seam; the caller holds c.mu so a test clock can
// never race a cache operation.
func (c *udpRecentFailureCache) clockLocked() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// setClock installs the test clock under the same lock every cache operation
// uses.
func (c *udpRecentFailureCache) setClock(now func() time.Time) {
	c.mu.Lock()
	c.now = now
	c.mu.Unlock()
}

// recent reports a live cooldown entry and prunes it on expiry.
func (c *udpRecentFailureCache) recent(exit contract.ExitID, port uint16) bool {
	key := udpRecentFailureKey{exit: exit, port: port}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clockLocked()
	until, ok := c.entries[key]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(c.entries, key)
		return false
	}
	return true
}

// mark records one flow-level failure. Expired entries are pruned first, then
// the earliest-expiring entry is evicted so the map stays bounded.
func (c *udpRecentFailureCache) mark(exit contract.ExitID, port uint16) {
	key := udpRecentFailureKey{exit: exit, port: port}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clockLocked()
	for k, until := range c.entries {
		if !now.Before(until) {
			delete(c.entries, k)
		}
	}
	if _, ok := c.entries[key]; !ok && len(c.entries) >= udpRecentFailureEntries {
		var oldestKey udpRecentFailureKey
		var oldest time.Time
		first := true
		for k, until := range c.entries {
			if first || until.Before(oldest) {
				oldestKey, oldest, first = k, until, false
			}
		}
		if !first {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = now.Add(udpRecentFailureTTL)
}

// clear removes a live entry. A reply on the same exit+port is positive
// evidence that the exit did carry UDP, so the weaker avoid hint must not
// outlive it.
func (c *udpRecentFailureCache) clear(exit contract.ExitID, port uint16) {
	c.mu.Lock()
	delete(c.entries, udpRecentFailureKey{exit: exit, port: port})
	c.mu.Unlock()
}

func (c *udpRecentFailureCache) entryCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// noteUDPFlowFailure records a genuinely exit-attributable flow failure for the
// exit+port so a later opted-in flow can prefer another exit. It is inert unless
// the flow was opened with UDPFailover, and it never feeds the capability cache.
// The rule is deliberately narrow: only an ExitUnreachable seen while sending,
// after a datagram was attempted, proves the exit's transport failed. A receive
// timeout (production Recv only ends on the frontend's idle-reaper deadline), an
// EOF, a local or malformed-frame error, a capability or payload refusal, and the
// ambiguous DestinationUnconfirmed class do not prove that the exit is at fault.
func (e *Engine) noteUDPFlowFailure(exit contract.ExitID, port uint16, err error, send, enabled bool) {
	if err == nil || !enabled || !send {
		return
	}
	if errors.Is(err, io.EOF) {
		return
	}
	var flowErr *UDPFlowError
	if !errors.As(err, &flowErr) || flowErr.Failure == nil {
		return
	}
	if flowErr.Capability || flowErr.Counter != "" {
		return
	}
	failure := flowErr.Failure
	if failure.Path != contract.PathPool || failure.Kind != contract.ExitUnreachable {
		return
	}
	e.udpRecentFailureCache().mark(exit, port)
}

// udpRecentFailure refuses a new opted-in flow for one exit+port that just lost
// a flow. Avoid (not Capability) keeps the displayed capability honest and lets
// the existing opt-in pre-send failover try one other exit without replaying any
// datagram. The caller may re-open the same exit with the avoid hint disabled
// when it is the only candidate; nothing here dials direct.
func (e *Engine) udpRecentFailure(exit contract.ExitID, target contract.Destination) error {
	return &UDPFlowError{
		Failure: &contract.Failure{
			Kind:        contract.Timeout,
			Path:        contract.PathPool,
			Op:          "engine.udp",
			Exit:        exit,
			Destination: target,
			Retryable:   true,
			Message:     "the exit recently failed a UDP flow for this port; it is briefly cooling down",
		},
		Avoid: true,
	}
}

// ---- core-backed flow ----

// coreUDPFlow wraps the pinned core's UDP-carrying conn. It owns the session
// context and the tracked-error channel, classifies failures with the same
// vocabulary as the TCP path and never lets a raw core error escape unredacted.
type coreUDPFlow struct {
	sess   *udpSession
	engine *Engine
	ctx    context.Context
	exit   contract.ExitID
	target contract.Destination
	cap    int
	// failover records whether this flow opted into the short avoid list, so
	// its own failures are recorded only on that path.
	failover bool

	closeOnce sync.Once
	closed    atomic.Bool
	gotDown   atomic.Bool
	stopWatch func() bool
}

type udpRead struct {
	n   int
	err error
}

// Send writes one datagram. A datagram larger than the pool-path payload cap is
// dropped with blocked_payload; a direct retry is the caller's on-fallback
// decision, not this unit's.
func (f *coreUDPFlow) Send(datagram []byte, deadline time.Time) error {
	if f.closed.Load() {
		return f.canceled(nil)
	}
	if len(datagram) == 0 {
		return &UDPFlowError{Failure: &contract.Failure{
			Kind:        contract.Unsupported,
			Path:        contract.PathPool,
			Op:          "engine.udp",
			Exit:        f.exit,
			Destination: f.target,
			Message:     "an empty datagram cannot be carried by the UDP stream",
		}}
	}
	if len(datagram) > f.cap {
		f.engine.UDPCounters().Add(contract.UDPCounterBlockedPayload, 1)
		return &UDPFlowError{
			Failure: &contract.Failure{
				Kind:        contract.Unsupported,
				Path:        contract.PathPool,
				Op:          "engine.udp",
				Exit:        f.exit,
				Destination: f.target,
				Message:     "the datagram exceeds the pooled UDP payload limit",
			},
			Counter: contract.UDPCounterBlockedPayload,
		}
	}
	_, err := f.run(func() (int, error) { return f.sess.conn.Write(datagram) }, deadline, false)
	f.engine.noteUDPFlowFailure(f.exit, f.target.Port, err, true, f.failover)
	return err
}

// Recv reads one datagram.
func (f *coreUDPFlow) Recv(buf []byte, deadline time.Time) (int, error) {
	if f.closed.Load() {
		return 0, f.canceled(nil)
	}
	if len(buf) < contract.UDPPayloadIPv4 {
		return 0, &UDPFlowError{Failure: &contract.Failure{
			Kind:        contract.Internal,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Exit:        f.exit,
			Destination: f.target,
			Message:     "the receive buffer is smaller than the UDP payload limit",
		}}
	}
	n, err := f.run(func() (int, error) { return f.sess.conn.Read(buf) }, deadline, true)
	return n, err
}

func (f *coreUDPFlow) Close() error {
	var err error
	f.closeOnce.Do(func() {
		f.closed.Store(true)
		if f.stopWatch != nil {
			f.stopWatch()
		}
		f.sess.cancel()
		closeErr := f.sess.conn.Close()
		f.engine.untrack(f)
		if closeErr != nil {
			err = &contract.Failure{
				Kind:    contract.Internal,
				Path:    contract.PathLocal,
				Op:      "engine.udp",
				Message: "the UDP flow did not close cleanly",
				Err:     closeErr,
			}
		}
	})
	return err
}

// run performs one read or write under an optional deadline. The deadline is
// enforced here because the pinned core's conn ignores SetDeadline; on expiry
// the flow is closed (see UDPFlow) and the wait is bounded by the documented
// local close bound instead of hanging on a stuck core.
func (f *coreUDPFlow) run(op func() (int, error), deadline time.Time, read bool) (int, error) {
	if deadline.IsZero() {
		n, err := op()
		if n > 0 {
			if read {
				f.noteDown()
			}
			return n, nil
		}
		if err == nil {
			return 0, nil
		}
		return 0, f.failed(err, read)
	}
	if !time.Now().Before(deadline) {
		return 0, f.deadlineFailure()
	}

	done := make(chan udpRead, 1)
	go func() {
		n, err := op()
		done <- udpRead{n: n, err: err}
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case result := <-done:
		if result.n > 0 {
			if read {
				f.noteDown()
			}
			return result.n, nil
		}
		if result.err == nil {
			return 0, nil
		}
		return 0, f.failed(result.err, read)
	case <-timer.C:
		_ = f.Close()
		select {
		case <-done:
		case <-time.After(contract.LocalCloseDeadline):
		}
		return 0, f.deadlineFailure()
	}
}

// noteDown records the first observed reply for this flow. A reply is passive
// positive evidence that the exit carried UDP for this port; it never changes a
// TCP health, ranking, cooldown or selection decision (D21, D69).
func (f *coreUDPFlow) noteDown() {
	if f.gotDown.CompareAndSwap(false, true) {
		f.engine.udpCapabilityCache().markCapable(f.exit, f.target.Port)
		f.engine.udpRecentFailureCache().clear(f.exit, f.target.Port)
	}
}

// failed classifies a terminal stream error and releases the flow. A failed
// read or write cannot be resumed on the same length-prefixed UDP stream, so a
// dead flow must not stay in the engine's tracked set or invite another write.
func (f *coreUDPFlow) failed(cause error, read bool) error {
	classified := f.classify(cause, read)
	_ = f.Close()
	return classified
}

// classify maps a stream error to the contract vocabulary. The order matches
// the TCP path: our own close wins, then the caller's context, then an
// attributable tracked error, then the ambiguous end that is never a
// destination conclusion.
func (f *coreUDPFlow) classify(cause error, read bool) error {
	if f.closed.Load() {
		return f.canceled(cause)
	}
	if ctxErr := f.ctx.Err(); ctxErr != nil {
		return wrapUDPFailure(ctxFailure(f.ctx, f.exit, f.target))
	}
	if f.sess.tracker != nil {
		if tracked := f.sess.tracker.first(); tracked != nil {
			return f.trackedFailure(tracked)
		}
		if !f.gotDown.Load() {
			// A protocol refusal can be submitted a moment after the stream
			// write fails; wait once, on an already failing flow, so a
			// definitive capability rejection is not mistaken for an ambiguous
			// failure.
			if tracked := f.sess.tracker.wait(trackedErrorGrace); tracked != nil {
				return f.trackedFailure(tracked)
			}
		}
	}
	if read && errors.Is(cause, io.EOF) {
		return io.EOF
	}
	return wrapUDPFailure(destinationUnconfirmed(f.exit, f.target, cause))
}

func (f *coreUDPFlow) trackedFailure(tracked error) error {
	if udpCapabilityRejection(tracked) {
		f.engine.udpCapabilityCache().markIncapable(f.exit, f.target.Port)
		f.engine.UDPCounters().Add(contract.UDPCounterBlockedCapability, 1)
		return &UDPFlowError{
			Failure: &contract.Failure{
				Kind:        contract.Unsupported,
				Path:        contract.PathPool,
				Op:          "engine.udp",
				Exit:        f.exit,
				Destination: f.target,
				Message:     "the exit refused to carry UDP for this port",
				Err:         tracked,
			},
			Counter:    contract.UDPCounterBlockedCapability,
			Capability: true,
		}
	}
	return wrapUDPFailure(exitUnreachable("the exit transport failed", f.exit, f.target, tracked))
}

func (f *coreUDPFlow) deadlineFailure() error {
	return &UDPFlowError{Failure: &contract.Failure{
		Kind:        contract.Timeout,
		Path:        contract.PathPool,
		Op:          "engine.udp",
		Exit:        f.exit,
		Destination: f.target,
		Retryable:   true,
		Message:     "the UDP flow deadline expired",
	}}
}

func (f *coreUDPFlow) canceled(cause error) error {
	return &UDPFlowError{Failure: &contract.Failure{
		Kind:        contract.Canceled,
		Path:        contract.PathLocal,
		Op:          "engine.udp",
		Exit:        f.exit,
		Destination: f.target,
		Message:     "the UDP flow was closed",
		Err:         cause,
	}}
}

func wrapUDPFailure(failure *contract.Failure) error {
	return &UDPFlowError{Failure: failure}
}
