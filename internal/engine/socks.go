package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"routelatch/internal/contract"
)

// SOCKS5 adapter.
//
// A SOCKS5 exit is dialed by this package, not by the pinned core, because the
// core exposes no positive destination event and its SOCKS client hides the
// reply (docs/contracts.md §2.1). Our client is deliberately thin:
//
//   - it offers no-auth, plus username/password only when the record carries
//     credentials, and nothing else;
//   - it sends a hostname as ATYP=0x03, i.e. unresolved, so the exit's resolver
//     handles it (D15). This is asserted by a fake-peer test;
//   - it parses the reply itself: 0x00 is ProofConfirmed, 0x05 is
//     DestinationRefused (the exit reported a refused destination), and every
//     other reply code is a typed HandshakeRejected instead of a dial success.
//     The raw code is kept in Err for logs, never in the message;
//   - it honors the caller's context, and applies contract.PoolDialDeadline
//     when the caller supplied no deadline, because this handshake really does
//     block (unlike the core path).

const (
	socksVersion5        byte = 0x05
	socksAuthNone        byte = 0x00
	socksAuthPass        byte = 0x02
	socksCmdConnect      byte = 0x01
	socksCmdUDPAssociate byte = 0x03

	socksRepSucceeded    byte = 0x00
	socksRepRefused      byte = 0x05
	socksRepNoAcceptable byte = 0xff
)

func (e *Engine) dialSOCKS5(ctx context.Context, spec *exitSpec, dst contract.Destination) (DialResult, error) {
	rec := spec.record
	return e.dialSocksEndpoint(ctx, spec, dst,
		net.JoinHostPort(rec.Server, strconv.Itoa(int(rec.Port))),
		rec.Credentials.UserID, rec.Credentials.Password, contract.ProofConfirmed)
}

// dialSidecar hands the request to one explicit exit inside the separate
// sing-box process through its authenticated loopback SOCKS5 inbound. The
// endpoint and credentials are the runtime's, not the record's, and a domain
// destination still goes out as ATYP 0x03 so the exit resolves it.
func (e *Engine) dialSidecar(ctx context.Context, spec *exitSpec, dst contract.Destination, handoff contract.SidecarHandoff) (DialResult, error) {
	return e.dialSocksEndpoint(ctx, spec, dst, handoff.Address, handoff.Username, handoff.Password, contract.ProofConfirmed)
}

// dialExternal hands the request to one explicit exit inside the separate
// Xray process through its authenticated loopback SOCKS5 inbound. The handoff
// credentials are the runtime's, never the record's, and a domain destination
// still goes out as ATYP 0x03 so the exit resolves it.
//
// The proof class is ProofAccepted: the SOCKS5 reply is only our local hop to
// the separate process, not the exit's confirmation that it reached the
// destination. The process's own protocol reply is not observable to us, so
// claiming ProofConfirmed would overstate what was proven. No warm-transport
// entry is recorded either: the external process owns those transports and
// there is no in-process transport to report.
func (e *Engine) dialExternal(ctx context.Context, spec *exitSpec, dst contract.Destination, handoff contract.SidecarHandoff) (DialResult, error) {
	return e.dialSocksEndpoint(ctx, spec, dst, handoff.Address, handoff.Username, handoff.Password, contract.ProofAccepted)
}

// dialSocksEndpoint owns the common SOCKS5 handshake for a route-latch adapter
// exit and a sidecar handoff. The caller supplies the proof class: a SOCKS5
// exit and the sing-box sidecar return ProofConfirmed because we parse the
// reply ourselves, while the external Xray process returns ProofAccepted
// because its reply only proves the local hop (docs/contracts.md §2.1–2.3).
func (e *Engine) dialSocksEndpoint(ctx context.Context, spec *exitSpec, dst contract.Destination, address, user, password string, proof contract.ProofClass) (DialResult, error) {
	dialCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, contract.PoolDialDeadline)
		defer cancel()
	}
	deadline, _ := dialCtx.Deadline()

	// The exit dial is engine egress: under TUN coverage it must leave through
	// the physical interface instead of looping back into the tunnel. A
	// loopback endpoint (the sing-box sidecar's mixed inbound) stays reachable
	// unbound; hostnames are left to the controller, which sees the resolved
	// address (docs/contracts.md §10.6, §11.4).
	var dialer net.Dialer
	if e.bypass != nil && !socksLoopbackTarget(address) {
		dialer.Control = e.bypass
	}
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	if err != nil {
		return DialResult{}, adapterFailure(dialCtx, spec.exit.ID, dst, "the exit address could not be reached", err)
	}

	// The timer hook unblocks a handshake read or write that is waiting on a
	// silent peer. deadlineMu makes "the handshake is over" and the hook
	// mutually exclusive, so a timer that fires exactly at the boundary cannot
	// put an immediate deadline on an established tunnel (finding F1's edge).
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

	// The exit socket is tracked before the handshake, so Stop closes a dial
	// that is still waiting for a silent exit instead of leaving it to the
	// caller's deadline.
	ac := &adapterConn{Conn: conn, engine: e, ctx: ctx, exit: spec.exit.ID, dest: dst}
	if !e.trackAdapter(ac) {
		_ = ac.Close()
		return DialResult{}, &contract.Failure{
			Kind:        contract.Canceled,
			Path:        contract.PathLocal,
			Op:          "engine.dial",
			Exit:        spec.exit.ID,
			Destination: dst,
			Message:     "the engine is stopping",
		}
	}

	if err := socksHandshake(conn, spec.exit.ID, user, password, dst); err != nil {
		closedByUs := ac.wasClosed()
		_ = ac.Close()
		if closedByUs {
			return DialResult{}, &contract.Failure{
				Kind:        contract.Canceled,
				Path:        contract.PathLocal,
				Op:          "engine.dial",
				Exit:        spec.exit.ID,
				Destination: dst,
				Message:     "the engine is stopping",
			}
		}
		var failure *contract.Failure
		if errors.As(err, &failure) {
			return DialResult{}, failure
		}
		return DialResult{}, adapterFailure(dialCtx, spec.exit.ID, dst, "the exit SOCKS5 handshake failed", err)
	}

	// The handshake succeeded; from here the connection is a plain tunnel with
	// no deadline of ours. Under deadlineMu the hook either already ran (our
	// clear wins) or will see handshaking=false, so an established tunnel can
	// never inherit the dial bound.
	deadlineMu.Lock()
	handshaking = false
	_ = conn.SetDeadline(time.Time{})
	deadlineMu.Unlock()
	stop()
	accepted := time.Now()
	ac.arm()

	return DialResult{
		Conn:       ac,
		Exit:       spec.exit.ID,
		Tag:        spec.exit.Tag,
		Proof:      proof,
		AcceptedAt: accepted,
	}, nil
}

// socksLoopbackTarget reports whether a literal exit address is loopback. Only
// the sidecar handoff is expected to be; a hostname returns false so the TUN
// bypass controller decides after resolution.
func socksLoopbackTarget(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// socksHandshake runs greeting, optional authentication and one CONNECT. It
// returns a *contract.Failure for every protocol-level answer and a plain error
// only for transport problems the caller should classify.
func socksHandshake(conn net.Conn, exit contract.ExitID, user, password string, dst contract.Destination) error {
	if err := socksNegotiate(conn, exit, dst, user, password); err != nil {
		return err
	}

	request, err := socksConnectRequest(dst)
	if err != nil {
		return err
	}
	if _, err := conn.Write(request); err != nil {
		return err
	}

	reply, err := socksReadReply(conn)
	if err != nil {
		if errors.Is(err, errInvalidSocksVersion) {
			return handshakeRejected("the exit answered with an invalid SOCKS5 reply", exit, dst, nil)
		}
		if errors.Is(err, errUnknownSocksATYP) {
			return handshakeRejected("the exit replied with an unknown address type", exit, dst, nil)
		}
		return err
	}

	switch reply.code {
	case socksRepSucceeded:
		return nil
	case socksRepRefused:
		// The exit reported the destination connection as refused. This is a
		// destination outcome backed by the exit's own reply, not a rejection
		// of our request, and the proof class stays Confirmed.
		return destinationRefused("the exit reported the destination as refused", exit, dst, fmt.Errorf("socks5 reply %#x", reply.code))
	default:
		return handshakeRejected("the exit rejected the SOCKS5 request", exit, dst, fmt.Errorf("socks5 reply %#x", reply.code))
	}
}

// socksNegotiate performs the greeting and, when the exit selects it, the
// username/password exchange. Both the CONNECT tunnel and the UDP association
// use it, so the offered method set stays identical on both paths.
func socksNegotiate(conn net.Conn, exit contract.ExitID, dst contract.Destination, user, password string) error {
	methods := []byte{socksAuthNone}
	if user != "" {
		methods = append(methods, socksAuthPass)
	}
	greeting := append([]byte{socksVersion5, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply[0] != socksVersion5 {
		return handshakeRejected("the exit is not a SOCKS5 proxy", exit, dst, nil)
	}
	switch reply[1] {
	case socksAuthNone:
		return nil
	case socksAuthPass:
		if user == "" {
			return handshakeRejected("the exit requires SOCKS5 authentication", exit, dst, nil)
		}
		return socksAuthenticate(conn, exit, dst, user, password)
	case socksRepNoAcceptable:
		return handshakeRejected("the exit rejected every SOCKS5 authentication method", exit, dst, nil)
	default:
		return handshakeRejected("the exit selected an unsupported authentication method", exit, dst, fmt.Errorf("method %#x", reply[1]))
	}
}

func socksAuthenticate(conn net.Conn, exit contract.ExitID, dst contract.Destination, user, password string) error {
	if len(user) > 255 || len(password) > 255 {
		return errors.New("socks5 credentials are too long")
	}
	buf := make([]byte, 0, 3+len(user)+len(password))
	buf = append(buf, 0x01, byte(len(user)))
	buf = append(buf, user...)
	buf = append(buf, byte(len(password)))
	buf = append(buf, password...)
	if _, err := conn.Write(buf); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return err
	}
	if reply[0] != 0x01 {
		return handshakeRejected("the exit answered with an invalid SOCKS5 authentication reply", exit, dst, nil)
	}
	if reply[1] != 0x00 {
		return &contract.Failure{
			Kind:        contract.HandshakeRejected,
			Path:        contract.PathPool,
			Op:          "engine.socks5",
			Exit:        exit,
			Destination: dst,
			Message:     "the exit rejected the SOCKS5 credentials",
		}
	}
	return nil
}

// socksConnectRequest encodes one CONNECT request. A hostname is never resolved
// here: it goes out as a domain address (ATYP 0x03) and the exit resolves it.
func socksConnectRequest(dst contract.Destination) ([]byte, error) {
	buf := []byte{socksVersion5, socksCmdConnect, 0x00}
	addr, err := socksAddress(dst)
	if err != nil {
		return nil, err
	}
	buf = append(buf, addr...)
	var port [2]byte
	binary.BigEndian.PutUint16(port[:], dst.Port)
	return append(buf, port[:]...), nil
}

// socksAddress encodes one ATYP address (without the port). A hostname stays a
// domain so only the exit resolves it (D15, docs/contracts.md §1.7).
func socksAddress(dst contract.Destination) ([]byte, error) {
	switch dst.Kind {
	case contract.DestDomain:
		if len(dst.Host) == 0 || len(dst.Host) > 255 {
			return nil, &contract.Failure{
				Kind:        contract.InvalidDestination,
				Path:        contract.PathLocal,
				Op:          "engine.socks5",
				Destination: dst,
				Message:     "destination host is not usable",
			}
		}
		buf := make([]byte, 0, 2+len(dst.Host))
		buf = append(buf, 0x03, byte(len(dst.Host)))
		return append(buf, dst.Host...), nil
	case contract.DestIP:
		if dst.Addr.Is4() {
			addr := dst.Addr.As4()
			return append([]byte{0x01}, addr[:]...), nil
		}
		addr := dst.Addr.As16()
		return append([]byte{0x04}, addr[:]...), nil
	default:
		return nil, &contract.Failure{
			Kind:        contract.InvalidDestination,
			Path:        contract.PathLocal,
			Op:          "engine.socks5",
			Destination: dst,
			Message:     "destination kind is not dialable",
		}
	}
}

var (
	errUnknownSocksATYP    = errors.New("unknown SOCKS5 address type")
	errInvalidSocksVersion = errors.New("invalid SOCKS5 version")
)

// socksBound is the BND.ADDR/BND.PORT of a SOCKS5 reply.
type socksBound struct {
	atyp byte
	ip   net.IP // ATYP 0x01/0x04
	host string // ATYP 0x03
	port uint16
}

// socksReply is a parsed SOCKS5 reply header.
type socksReply struct {
	code  byte
	bound socksBound
}

// socksReadReply reads one SOCKS5 reply including its bound address. Both
// adapters parse the reply themselves; the CONNECT path only keeps the code.
func socksReadReply(conn net.Conn) (socksReply, error) {
	var head [4]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return socksReply{}, err
	}
	if head[0] != socksVersion5 {
		return socksReply{}, errInvalidSocksVersion
	}
	bound := socksBound{atyp: head[3]}
	switch head[3] {
	case 0x01: // IPv4
		var addr [4]byte
		if _, err := io.ReadFull(conn, addr[:]); err != nil {
			return socksReply{}, err
		}
		bound.ip = append(net.IP(nil), addr[:]...)
	case 0x04: // IPv6
		var addr [16]byte
		if _, err := io.ReadFull(conn, addr[:]); err != nil {
			return socksReply{}, err
		}
		bound.ip = append(net.IP(nil), addr[:]...)
	case 0x03: // domain
		var length [1]byte
		if _, err := io.ReadFull(conn, length[:]); err != nil {
			return socksReply{}, err
		}
		name := make([]byte, length[0])
		if _, err := io.ReadFull(conn, name); err != nil {
			return socksReply{}, err
		}
		bound.host = string(name)
	default:
		return socksReply{}, fmt.Errorf("%w %#x", errUnknownSocksATYP, head[3])
	}
	var port [2]byte
	if _, err := io.ReadFull(conn, port[:]); err != nil {
		return socksReply{}, err
	}
	bound.port = binary.BigEndian.Uint16(port[:])
	return socksReply{code: head[1], bound: bound}, nil
}

// adapterFailure names why the adapter could not reach or complete a handshake
// with the exit. It is never a destination conclusion.
func adapterFailure(dialCtx context.Context, exit contract.ExitID, dst contract.Destination, message string, cause error) error {
	if err := dialCtx.Err(); err != nil {
		f := ctxFailure(dialCtx, exit, dst)
		f.Op = "engine.socks5"
		f.Message = "the pool dial deadline expired"
		if !errors.Is(err, context.DeadlineExceeded) {
			f.Message = "the operation was canceled"
		}
		f.Err = errors.Join(cause, err)
		return f
	}
	// The socket deadline can fire a moment before the context timer, and a
	// connect that hits the OS timeout arrives with no context error at all.
	// Both are the deadline expiring, not an unreachable exit.
	var timeout interface{ Timeout() bool }
	if errors.As(cause, &timeout) && timeout.Timeout() {
		return &contract.Failure{
			Kind:        contract.Timeout,
			Path:        contract.PathPool,
			Op:          "engine.socks5",
			Exit:        exit,
			Destination: dst,
			Retryable:   true,
			Message:     "the pool dial deadline expired",
			Err:         cause,
		}
	}
	return exitUnreachable(message, exit, dst, cause)
}

// adapterConn is the tunnel to a SOCKS5 exit. The engine owns it so Stop closes
// it even if the caller forgets, and its Read/Write surface the same typed
// kinds as a core-path connection: a SOCKS stream has no destination
// acknowledgement after the initial reply, so any later end is unconfirmed
// unless it is a clean EOF after downlink data.
type adapterConn struct {
	net.Conn
	engine *Engine
	ctx    context.Context
	exit   contract.ExitID
	dest   contract.Destination

	mu        sync.Mutex
	closed    bool
	gotDown   bool
	stopWatch func() bool

	once sync.Once
}

// arm closes the tunnel when the session context ends, but only after the
// handshake; the dial context is canceled as soon as Dial returns.
func (c *adapterConn) arm() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.stopWatch = context.AfterFunc(c.ctx, func() { _ = c.Close() })
}

func (c *adapterConn) wasClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *adapterConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.mu.Lock()
		c.gotDown = true
		c.mu.Unlock()
	}
	if err == nil || n > 0 {
		return n, err
	}
	return 0, c.classify(err, true)
}

func (c *adapterConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if err == nil {
		return n, nil
	}
	return n, c.classify(err, false)
}

func (c *adapterConn) Close() error {
	var err error
	c.once.Do(func() {
		c.mu.Lock()
		c.closed = true
		stopWatch := c.stopWatch
		c.mu.Unlock()
		if stopWatch != nil {
			stopWatch()
		}
		err = c.Conn.Close()
		c.engine.untrackAdapter(c)
	})
	return err
}

// CloseWrite forwards a client half-close to the exit so the destination sees
// EOF and can finish its reply. The frontend requires a pool conn to expose
// CloseWrite when the transport supports half-close (frontend.Options); the
// exit socket is a *net.TCPConn in production, so this is the normal path.
// It is best effort: net.Conn does not promise CloseWrite, and the core-backed
// poolConn has no such API in the pinned core, so the frontend's documented
// fallback (the connection ends when the client, the registry or an error
// closes it) applies there.
func (c *adapterConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (c *adapterConn) classify(err error, read bool) error {
	c.mu.Lock()
	closed, gotDown := c.closed, c.gotDown
	c.mu.Unlock()
	// A session context deadline/cancel is the cause even if the armed watcher
	// already closed the socket; explicit Close without context end stays
	// Canceled below.
	if c.ctx.Err() != nil {
		return ctxFailure(c.ctx, c.exit, c.dest)
	}
	if closed {
		return &contract.Failure{
			Kind:        contract.Canceled,
			Path:        contract.PathPool,
			Op:          "engine.session",
			Exit:        c.exit,
			Destination: c.dest,
			Message:     "the connection was closed",
			Err:         err,
		}
	}
	if read && gotDown && errors.Is(err, io.EOF) {
		return io.EOF
	}
	return destinationUnconfirmed(c.exit, c.dest, err)
}
