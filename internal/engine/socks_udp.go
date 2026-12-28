package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"routelatch/internal/contract"
)

// SOCKS5 exit UDP path (docs/contracts.md §11.4, §11.5).
//
// A SOCKS5 exit needs its own UDP ASSOCIATE client: the pinned core hides the
// exit's reply and would also pick the relay socket for us. This adapter owns
// both halves of the association:
//
//   - a TCP control connection that runs the same greeting/auth exchange as the
//     CONNECT tunnel, sends CMD=0x03 with 0.0.0.0:0 and stays open for the
//     flow's lifetime (the relay closes when it does);
//   - one UDP socket used only for the framed datagrams, with the relay's
//     BND.ADDR/BND.PORT as the only accepted reply source.
//
// The relay may answer BND.ADDR as a wildcard (0.0.0.0/::); that address is not
// routable from here, so it is replaced by the address of the exit we actually
// connected to. Everything in this file is in-memory and destination-free in
// its errors and counters (D21).

// socksUDPAssociateRefusal is the exit's explicit refusal of the UDP
// association (a nonzero SOCKS5 reply code, including 0x07). It is the only
// signal that may create a capability cache entry (§11.4).
type socksUDPAssociateRefusal struct {
	code byte
}

func (r *socksUDPAssociateRefusal) Error() string {
	return "the exit refused the SOCKS5 UDP association"
}

// SOCKS5 reply codes that explicitly refuse the capability, as opposed to a
// transient network failure. Only these may create a cache entry (§11.4):
//
//	0x02 connection not allowed by ruleset (an explicit policy denial)
//	0x07 command not supported (the exit has no UDP ASSOCIATE)
//	0x08 address type not supported (the exit cannot accept the request ATYP)
//
// 0x01/0x03/0x04/0x05/0x06 are ambiguous or transient and stay per-datagram
// failures.
const (
	socksUDPRepNotAllowed       byte = 0x02
	socksUDPRepCmdNotSupported  byte = 0x07
	socksUDPRepATYPNotSupported byte = 0x08
)

func (r *socksUDPAssociateRefusal) capability() bool {
	switch r.code {
	case socksUDPRepNotAllowed, socksUDPRepCmdNotSupported, socksUDPRepATYPNotSupported:
		return true
	}
	return false
}

// openSOCKS5UDPFlow opens one UDP association through a SOCKS5 exit. The
// control socket is tracked before the handshake so Stop can close a silent
// exit instead of waiting for the pool dial bound, exactly like the CONNECT
// adapter.
func (e *Engine) openSOCKS5UDPFlow(ctx context.Context, spec *exitSpec, target contract.Destination, failover bool) (UDPFlow, error) {
	rec := spec.record
	return e.dialSocksUDPFlow(ctx, spec, target,
		net.JoinHostPort(rec.Server, strconv.Itoa(int(rec.Port))),
		rec.Credentials.UserID, rec.Credentials.Password, udpHandoffNone, failover)
}

// openSidecarUDPFlow reuses the same UDP ASSOCIATE client for the loopback
// mixed inbound the sing-box sidecar publishes for one hysteria2 exit
// (docs/contracts.md §11.5). The sidecar is RouteLatch's own process, so its
// absence or refusal is not proof that the hysteria2 exit cannot carry UDP:
// both map to blocked_capability without a capability-cache entry, and a
// restarted sidecar is usable again immediately.
func (e *Engine) openSidecarUDPFlow(ctx context.Context, spec *exitSpec, target contract.Destination, handoff contract.SidecarHandoff, failover bool) (UDPFlow, error) {
	return e.dialSocksUDPFlow(ctx, spec, target, handoff.Address, handoff.Username, handoff.Password, udpHandoffSidecar, failover)
}

// openExternalUDPFlow uses the same UDP ASSOCIATE client against one explicit
// exit's loopback SOCKS inbound inside the external Xray process. That process
// is RouteLatch-owned: its absence/refusal is transient and never a capability
// claim about the remote exit.
func (e *Engine) openExternalUDPFlow(ctx context.Context, spec *exitSpec, target contract.Destination, handoff contract.SidecarHandoff, failover bool) (UDPFlow, error) {
	return e.dialSocksUDPFlow(ctx, spec, target, handoff.Address, handoff.Username, handoff.Password, udpHandoffExternal, failover)
}

type udpHandoffKind string

const (
	udpHandoffNone     udpHandoffKind = ""
	udpHandoffSidecar  udpHandoffKind = "sidecar"
	udpHandoffExternal udpHandoffKind = "external"
)

func (k udpHandoffKind) label() string {
	switch k {
	case udpHandoffSidecar:
		return "the sing-box sidecar"
	case udpHandoffExternal:
		return "the external Xray engine"
	default:
		return "the exit"
	}
}

func (e *Engine) dialSocksUDPFlow(ctx context.Context, spec *exitSpec, target contract.Destination, address, user, password string, handoff udpHandoffKind, failover bool) (UDPFlow, error) {
	dialCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, contract.PoolDialDeadline)
		defer cancel()
	}
	deadline, _ := dialCtx.Deadline()

	var dialer net.Dialer
	if e.bypass != nil {
		dialer.Control = e.bypass
	}
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctxFailure(ctx, spec.exit.ID, target)
		}
		if handoff != udpHandoffNone {
			if dialCtx.Err() != nil {
				return nil, adapterFailure(dialCtx, spec.exit.ID, target,
					handoff.label()+" UDP control connection could not be established", err)
			}
			return nil, e.udpCapabilityUnavailable(spec.exit.ID, target,
				handoff.label()+" is unavailable")
		}
		return nil, adapterFailure(dialCtx, spec.exit.ID, target, "the exit address could not be reached", err)
	}

	flow := &socksUDPFlow{
		engine:   e,
		ctx:      ctx,
		exit:     spec.exit.ID,
		target:   target,
		control:  conn,
		cap:      udpPooledPayloadCap(target),
		failover: failover,
	}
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

	// Same boundary rule as the TCP adapter: the context timer may unblock a
	// silent handshake, but it must never put an immediate deadline on an
	// established association after the handshake flag is cleared.
	var deadlineMu sync.Mutex
	handshaking := true
	stop := context.AfterFunc(dialCtx, func() {
		deadlineMu.Lock()
		if handshaking {
			_ = conn.SetDeadline(time.Now())
		}
		deadlineMu.Unlock()
	})
	defer stop()
	if !deadline.IsZero() {
		_ = conn.SetDeadline(deadline)
	}

	bound, err := socksUDPAssociate(conn, spec.exit.ID, user, password, target)
	if err != nil {
		closedByUs := flow.wasClosed()
		_ = flow.Close()
		if closedByUs || ctx.Err() != nil {
			return nil, flow.canceled(nil)
		}
		if dialCtx.Err() != nil {
			return nil, adapterFailure(dialCtx, spec.exit.ID, target,
				"the exit SOCKS5 UDP association timed out", err)
		}
		var refusal *socksUDPAssociateRefusal
		if errors.As(err, &refusal) {
			if handoff != udpHandoffNone {
				return nil, e.udpCapabilityUnavailable(spec.exit.ID, target,
					handoff.label()+" refused to carry UDP")
			}
			if refusal.capability() {
				e.udpCapabilityCache().markIncapable(spec.exit.ID, target.Port)
				return nil, e.udpCapabilityBlocked(spec.exit.ID, target,
					"the exit refused to carry UDP for this port")
			}
			return nil, adapterFailure(dialCtx, spec.exit.ID, target,
				"the exit failed the SOCKS5 UDP association", err)
		}
		var failure *contract.Failure
		if errors.As(err, &failure) {
			return nil, failure
		}
		if handoff != udpHandoffNone {
			return nil, e.udpCapabilityUnavailable(spec.exit.ID, target,
				handoff.label()+" UDP association failed")
		}
		return nil, adapterFailure(dialCtx, spec.exit.ID, target, "the exit SOCKS5 UDP association failed", err)
	}

	relay, err := socksRelayAddress(dialCtx, bound, conn)
	if err != nil {
		_ = flow.Close()
		if ctx.Err() != nil {
			return nil, flow.canceled(nil)
		}
		return nil, handshakeRejected("the exit returned an unusable UDP relay address", spec.exit.ID, target, err)
	}
	udp, err := listenSocksRelay(dialCtx, relay, e.bypass)
	if err != nil {
		_ = flow.Close()
		if ctx.Err() != nil {
			return nil, flow.canceled(nil)
		}
		return nil, &contract.Failure{
			Kind:        contract.Internal,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Exit:        spec.exit.ID,
			Destination: target,
			Message:     "the UDP relay socket could not be created",
			Err:         err,
		}
	}

	deadlineMu.Lock()
	handshaking = false
	_ = conn.SetDeadline(time.Time{})
	deadlineMu.Unlock()
	stop()

	if !flow.attach(udp, relay) {
		_ = udp.Close()
		return nil, flow.canceled(nil)
	}
	flow.arm()
	if flow.wasClosed() || ctx.Err() != nil {
		_ = flow.Close()
		return nil, flow.canceled(nil)
	}
	return flow, nil
}

// socksUDPAssociate performs the greeting/auth exchange, one CMD=0x03 request
// and the BND reply parse. A nonzero reply code is returned as a typed refusal;
// every other protocol answer is a handshake rejection with no capability claim.
func socksUDPAssociate(conn net.Conn, exit contract.ExitID, user, password string, dst contract.Destination) (socksBound, error) {
	if err := socksNegotiate(conn, exit, dst, user, password); err != nil {
		return socksBound{}, err
	}
	// VER=5, CMD=UDP ASSOCIATE, RSV=0, ATYP=IPv4, DST.ADDR=0.0.0.0, DST.PORT=0.
	request := []byte{socksVersion5, socksCmdUDPAssociate, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if _, err := conn.Write(request); err != nil {
		return socksBound{}, err
	}
	reply, err := socksReadReply(conn)
	if err != nil {
		if errors.Is(err, errInvalidSocksVersion) {
			return socksBound{}, handshakeRejected("the exit answered with an invalid SOCKS5 reply", exit, dst, nil)
		}
		if errors.Is(err, errUnknownSocksATYP) {
			return socksBound{}, handshakeRejected("the exit replied with an unknown address type", exit, dst, nil)
		}
		return socksBound{}, err
	}
	if reply.code != socksRepSucceeded {
		return socksBound{}, &socksUDPAssociateRefusal{code: reply.code}
	}
	return reply.bound, nil
}

var errUnusableRelay = errors.New("unusable SOCKS5 UDP relay address")

// socksRelayAddress turns the BND reply into the address datagrams are sent to.
// A wildcard address is replaced by the exit address we actually reached; a
// domain BND is resolved locally because it names the relay, never the
// destination. Port 0 is not a reachable relay.
func socksRelayAddress(ctx context.Context, bound socksBound, control net.Conn) (*net.UDPAddr, error) {
	if bound.port == 0 {
		return nil, errUnusableRelay
	}
	if bound.atyp == 0x03 {
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", bound.host)
		if err != nil || len(ips) == 0 {
			return nil, errUnusableRelay
		}
		return &net.UDPAddr{IP: ips[0].AsSlice(), Port: int(bound.port)}, nil
	}
	ip := bound.ip
	if ip == nil || ip.IsUnspecified() {
		if tcp, ok := control.RemoteAddr().(*net.TCPAddr); ok {
			ip = tcp.IP
		}
	}
	if ip == nil || ip.IsUnspecified() {
		return nil, errUnusableRelay
	}
	return &net.UDPAddr{IP: ip, Port: int(bound.port)}, nil
}

// listenSocksRelay creates the datagram socket in the relay address family. A
// non-loopback relay is engine UDP egress, so an active TUN bypass binds the
// socket to the physical interface; a loopback relay (the sing-box sidecar's
// mixed inbound) is deliberately left unbound so it can reach loopback
// (docs/contracts.md §10.6, §11.4).
func listenSocksRelay(ctx context.Context, relay *net.UDPAddr, bypass egressControl) (*net.UDPConn, error) {
	network := "udp6"
	bind := &net.UDPAddr{IP: net.IPv6unspecified}
	if relay.IP.To4() != nil {
		network = "udp4"
		bind = &net.UDPAddr{IP: net.IPv4zero}
	}
	if bypass == nil || relay.IP.IsLoopback() {
		return net.ListenUDP(network, bind)
	}
	lc := net.ListenConfig{Control: bypass}
	packet, err := lc.ListenPacket(ctx, network, bind.String())
	if err != nil {
		return nil, err
	}
	udp, ok := packet.(*net.UDPConn)
	if !ok {
		_ = packet.Close()
		return nil, errors.New("the UDP relay socket is not a UDP connection")
	}
	return udp, nil
}

// socksUDPDatagram frames one payload for the relay: RSV=0, FRAG=0, the
// destination in ATYP form and the payload. A hostname stays a domain so the
// exit resolves it (D15).
func socksUDPDatagram(dst contract.Destination, payload []byte) ([]byte, error) {
	addr, err := socksAddress(dst)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 0, 3+len(addr)+2+len(payload))
	frame = append(frame, 0, 0, 0)
	frame = append(frame, addr...)
	frame = binary.BigEndian.AppendUint16(frame, dst.Port)
	return append(frame, payload...), nil
}

// socksUDPPayload skips the RSV/FRAG/ATYP header of a relay response and returns
// the payload. It reports malformed framing separately from a fragment marker.
func socksUDPPayload(frame []byte) ([]byte, bool, bool) {
	if len(frame) < 4 || frame[0] != 0 || frame[1] != 0 {
		return nil, false, false
	}
	frag := frame[2] != 0
	pos := 4
	switch frame[3] {
	case 0x01:
		pos += 4
	case 0x04:
		pos += 16
	case 0x03:
		if len(frame) < pos+1 {
			return nil, false, false
		}
		length := int(frame[pos])
		pos++
		if length == 0 {
			return nil, false, false
		}
		pos += length
	default:
		return nil, false, false
	}
	if len(frame) < pos+2 {
		return nil, false, false
	}
	pos += 2
	return frame[pos:], frag, true
}

func sameUDPAddr(a, b *net.UDPAddr) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Port == b.Port && a.IP.Equal(b.IP)
}

// socksUDPFlow owns the TCP association and the UDP datagram socket. Deadlines
// are real socket deadlines: unlike the pinned core's conn, this socket is
// ours, so a timed-out call is not left waiting on an uninterruptible read.
type socksUDPFlow struct {
	engine  *Engine
	ctx     context.Context
	exit    contract.ExitID
	target  contract.Destination
	control net.Conn
	cap     int
	// failover records whether this flow opted into the short avoid list and
	// gotDown the first reply, which distinguishes the first-reply timeout from
	// an idle close after a reply.
	failover bool
	gotDown  atomic.Bool

	mu        sync.Mutex
	closed    bool
	udp       *net.UDPConn
	relay     *net.UDPAddr
	stopWatch func() bool

	readMu  sync.Mutex
	readBuf []byte

	capableOnce sync.Once
	closeOnce   sync.Once
}

// socksUDPHeaderMax is the largest relay framing header: RSV(2)+FRAG(1)+
// ATYP(1)+domain length(1)+255+port(2). The read buffer only needs one payload
// cap plus this overhead instead of 64 KiB per flow (§11.8).
const socksUDPHeaderMax = 2 + 1 + 1 + 1 + 255 + 2

func (f *socksUDPFlow) wasClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func (f *socksUDPFlow) attach(udp *net.UDPConn, relay *net.UDPAddr) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	f.udp = udp
	f.relay = relay
	return true
}

func (f *socksUDPFlow) arm() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	f.stopWatch = context.AfterFunc(f.ctx, func() { _ = f.Close() })
}

func (f *socksUDPFlow) endpoints() (*net.UDPConn, *net.UDPAddr, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed || f.udp == nil || f.relay == nil {
		return nil, nil, false
	}
	return f.udp, f.relay, true
}

func (f *socksUDPFlow) Send(datagram []byte, deadline time.Time) error {
	udp, relay, ok := f.endpoints()
	if !ok {
		return f.canceled(nil)
	}
	if len(datagram) == 0 {
		return &UDPFlowError{Failure: &contract.Failure{
			Kind:        contract.Unsupported,
			Path:        contract.PathPool,
			Op:          "engine.udp",
			Exit:        f.exit,
			Destination: f.target,
			Message:     "an empty datagram cannot be carried by the UDP association",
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
	frame, err := socksUDPDatagram(f.target, datagram)
	if err != nil {
		var failure *contract.Failure
		if errors.As(err, &failure) {
			return wrapUDPFailure(failure)
		}
		return wrapUDPFailure(&contract.Failure{
			Kind:        contract.Internal,
			Path:        contract.PathLocal,
			Op:          "engine.udp",
			Exit:        f.exit,
			Destination: f.target,
			Message:     "the datagram could not be framed",
		})
	}
	if !deadline.IsZero() {
		if !time.Now().Before(deadline) {
			return f.deadlineFailure()
		}
		if err := udp.SetWriteDeadline(deadline); err != nil {
			return f.notedSendFailure(f.failed(err))
		}
	} else {
		_ = udp.SetWriteDeadline(time.Time{})
	}
	if _, err := udp.WriteToUDP(frame, relay); err != nil {
		return f.notedSendFailure(f.failed(err))
	}
	return nil
}

func (f *socksUDPFlow) Recv(buf []byte, deadline time.Time) (int, error) {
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
	udp, relay, ok := f.endpoints()
	if !ok {
		return 0, f.canceled(nil)
	}
	if !deadline.IsZero() {
		if !time.Now().Before(deadline) {
			return 0, f.deadlineFailure()
		}
		if err := udp.SetReadDeadline(deadline); err != nil {
			return 0, f.failed(err)
		}
	} else {
		_ = udp.SetReadDeadline(time.Time{})
	}

	f.readMu.Lock()
	defer f.readMu.Unlock()
	if f.readBuf == nil {
		f.readBuf = make([]byte, f.cap+socksUDPHeaderMax)
	}
	for {
		n, from, err := udp.ReadFromUDP(f.readBuf)
		if err != nil {
			return 0, f.failed(err)
		}
		// The relay is the only accepted source. A stray datagram is ignored
		// rather than trusted or reported as a destination outcome.
		if !sameUDPAddr(from, relay) {
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				return 0, f.deadlineFailure()
			}
			continue
		}
		payload, frag, ok := socksUDPPayload(f.readBuf[:n])
		if !ok {
			return 0, f.failed(errors.New("invalid SOCKS5 UDP datagram"))
		}
		if frag {
			// The pilot never reassembles; a fragment marker is dropped and
			// counted before its payload is considered (§11.4).
			f.engine.UDPCounters().Add(contract.UDPCounterBlockedFrag, 1)
			if !deadline.IsZero() && !time.Now().Before(deadline) {
				return 0, f.deadlineFailure()
			}
			continue
		}
		if len(payload) > len(buf) {
			payload = payload[:len(buf)]
		}
		// A relayed reply is passive positive evidence that this exit carries
		// UDP for the port; it never feeds TCP health, ranking or selection
		// (D21, D69). It also clears any short avoid hint for this exit+port.
		f.gotDown.Store(true)
		f.capableOnce.Do(func() {
			f.engine.udpCapabilityCache().markCapable(f.exit, f.target.Port)
		})
		f.engine.udpRecentFailureCache().clear(f.exit, f.target.Port)
		return copy(buf, payload), nil
	}
}

func (f *socksUDPFlow) Close() error {
	var closeErr error
	f.closeOnce.Do(func() {
		f.mu.Lock()
		f.closed = true
		stop := f.stopWatch
		udp := f.udp
		control := f.control
		f.mu.Unlock()
		if stop != nil {
			stop()
		}
		if udp != nil {
			_ = udp.Close()
		}
		if control != nil {
			closeErr = control.Close()
		}
		f.engine.untrack(f)
	})
	if closeErr != nil {
		return &contract.Failure{
			Kind:    contract.Internal,
			Path:    contract.PathLocal,
			Op:      "engine.udp",
			Message: "the UDP flow did not close cleanly",
			Err:     closeErr,
		}
	}
	return nil
}

// failed classifies a terminal socket error and releases the flow. The flow is
// closed because a socket in an unknown state must not invite another write.
func (f *socksUDPFlow) failed(cause error) error {
	classified := f.classify(cause)
	_ = f.Close()
	return classified
}

// notedSendFailure records a write-side failure for the short exit+port
// cooldown when this flow opted in. A send deadline is a local bound and is
// filtered by the engine; the capability cache stays untouched (no proof was
// observed).
func (f *socksUDPFlow) notedSendFailure(err error) error {
	f.engine.noteUDPFlowFailure(f.exit, f.target.Port, err, true, f.failover)
	return err
}

func (f *socksUDPFlow) classify(cause error) error {
	if f.wasClosed() {
		return f.canceled(cause)
	}
	if ctxErr := f.ctx.Err(); ctxErr != nil {
		return wrapUDPFailure(ctxFailure(f.ctx, f.exit, f.target))
	}
	var timeout interface{ Timeout() bool }
	if errors.As(cause, &timeout) && timeout.Timeout() {
		return f.deadlineFailure()
	}
	// Ambiguous: no capability entry, no counter, no destination text.
	return &UDPFlowError{Failure: &contract.Failure{
		Kind:        contract.DestinationUnconfirmed,
		Path:        contract.PathPool,
		Op:          "engine.udp",
		Exit:        f.exit,
		Destination: f.target,
		Message:     "the exit UDP relay did not confirm the datagram",
		Err:         cause,
	}}
}

func (f *socksUDPFlow) deadlineFailure() error {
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

func (f *socksUDPFlow) canceled(cause error) error {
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
