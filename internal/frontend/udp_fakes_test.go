package frontend

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// testUDPEngine records OpenUDPFlow requests and returns a configurable flow.
type testUDPEngine struct {
	mu       sync.Mutex
	opens    []engineUDPFlowRequest
	flows    []*testUDPFlow
	fn       func(engineUDPFlowRequest) (engineUDPFlow, error)
	payload  int
	counters UDPCounterSink
}

func (e *testUDPEngine) OpenUDPFlow(_ context.Context, req engineUDPFlowRequest) (engineUDPFlow, error) {
	e.mu.Lock()
	e.opens = append(e.opens, req)
	fn := e.fn
	hub := e.payload
	counters := e.counters
	e.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	fl := newTestUDPFlow(hub)
	fl.counters = counters
	e.mu.Lock()
	e.flows = append(e.flows, fl)
	e.mu.Unlock()
	return fl, nil
}

func (e *testUDPEngine) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.opens)
}

func (e *testUDPEngine) requests() []engineUDPFlowRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]engineUDPFlowRequest(nil), e.opens...)
}

func (e *testUDPEngine) sent() [][]byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out [][]byte
	for _, fl := range e.flows {
		out = append(out, fl.datagrams()...)
	}
	return out
}

type testUDPFlow struct {
	mu       sync.Mutex
	sent     [][]byte
	payload  int
	counters UDPCounterSink
	sendErr  error
	recv     chan []byte
	closed   chan struct{}
	once     sync.Once
}

func newTestUDPFlow(payload int) *testUDPFlow {
	return &testUDPFlow{payload: payload, closed: make(chan struct{})}
}

func (f *testUDPFlow) Send(datagram []byte, _ time.Time) error {
	if f.sendErr != nil {
		return f.sendErr
	}
	if f.payload > 0 && len(datagram) > f.payload {
		// Mirror the production engine: an over-cap pool datagram is counted
		// once when the engine refuses it.
		if f.counters != nil {
			f.counters.Add(contract.UDPCounterBlockedPayload, 1)
		}
		return &engine.UDPFlowError{
			Failure: &contract.Failure{Kind: contract.Unsupported, Path: contract.PathPool, Message: "payload"},
			Counter: contract.UDPCounterBlockedPayload,
		}
	}
	f.mu.Lock()
	f.sent = append(f.sent, append([]byte(nil), datagram...))
	f.mu.Unlock()
	return nil
}

func (f *testUDPFlow) Recv(buf []byte, _ time.Time) (int, error) {
	if f.recv != nil {
		select {
		case p := <-f.recv:
			n := copy(buf, p)
			return n, nil
		case <-f.closed:
			return 0, errors.New("closed")
		}
	}
	<-f.closed
	return 0, errors.New("closed")
}

func (f *testUDPFlow) Close() error {
	f.once.Do(func() { close(f.closed) })
	return nil
}

func (f *testUDPFlow) datagrams() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.sent...)
}

// echoUDPFlow is a loopback engine flow for failover tests: Send writes to a
// local UDP echo peer and Recv returns its reply, so a client response proves
// the final route carried exactly one datagram.
type echoUDPFlow struct {
	conn   *net.UDPConn
	mu     sync.Mutex
	sends  int
	closed chan struct{}
	once   sync.Once
}

func newEchoUDPFlow(addr *net.UDPAddr) (*echoUDPFlow, error) {
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return nil, err
	}
	return &echoUDPFlow{conn: conn, closed: make(chan struct{})}, nil
}

func (f *echoUDPFlow) Send(datagram []byte, deadline time.Time) error {
	_ = f.conn.SetWriteDeadline(deadline)
	_, err := f.conn.Write(datagram)
	if err == nil {
		f.mu.Lock()
		f.sends++
		f.mu.Unlock()
	}
	return err
}

func (f *echoUDPFlow) Recv(buf []byte, deadline time.Time) (int, error) {
	_ = f.conn.SetReadDeadline(deadline)
	return f.conn.Read(buf)
}

func (f *echoUDPFlow) Close() error {
	f.once.Do(func() {
		close(f.closed)
		_ = f.conn.Close()
	})
	return nil
}

func (f *echoUDPFlow) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sends
}

// failureUDPFlow is unused; engine.UDPFlowError is the real typed refusal.

// testUDPSelector returns a fixed exit or error.
type testUDPSelector struct {
	mu          sync.Mutex
	exit        contract.ExitID
	err         error
	previewExit contract.ExitID
	previewErr  error
	reqs        []contract.PoolDialRequest
	previews    []contract.PoolDialRequest
	excludes    []contract.ExitID
}

func (s *testUDPSelector) SelectUDPExit(_ context.Context, req contract.PoolDialRequest) (contract.ExitID, error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	exit, err := s.exit, s.err
	s.mu.Unlock()
	return exit, err
}

func (s *testUDPSelector) PreviewUDPExit(_ context.Context, req contract.PoolDialRequest, exclude contract.ExitID) (contract.ExitID, error) {
	s.mu.Lock()
	s.previews = append(s.previews, req)
	s.excludes = append(s.excludes, exclude)
	exit, err := s.previewExit, s.previewErr
	s.mu.Unlock()
	return exit, err
}

func (s *testUDPSelector) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

func (s *testUDPSelector) previewCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.previews)
}

func (s *testUDPSelector) previewExcluded() []contract.ExitID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]contract.ExitID(nil), s.excludes...)
}

// testUDPDirect returns a connected UDP socket to a test server, recording the
// requested destination so the policy/dial split can be asserted.
type testUDPDirect struct {
	mu       sync.Mutex
	calls    []contract.Destination
	server   *net.UDPConn
	err      error
	writeErr error
	conns    []net.Conn
	// entered receives once per DialUDP call when non-nil, then the call waits
	// for hold to close. A test uses the pair to stop a route setup inside the
	// window between a flow's route decision and its route commit.
	entered chan<- struct{}
	hold    <-chan struct{}
}

func (d *testUDPDirect) DialUDP(ctx context.Context, dst contract.Destination) (net.Conn, error) {
	d.mu.Lock()
	d.calls = append(d.calls, dst)
	server, err, writeErr := d.server, d.err, d.writeErr
	entered, hold := d.entered, d.hold
	d.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if hold != nil {
		<-hold
	}
	if err != nil {
		return nil, err
	}
	if server == nil {
		return nil, errors.New("no test UDP server")
	}
	var nd net.Dialer
	conn, derr := nd.DialContext(ctx, "udp", server.LocalAddr().String())
	if derr != nil {
		return nil, derr
	}
	d.mu.Lock()
	d.conns = append(d.conns, conn)
	d.mu.Unlock()
	if writeErr != nil {
		return &writeFailConn{Conn: conn, err: writeErr}, nil
	}
	return conn, nil
}

// writeFailConn fails every Write like an oversized direct datagram; reads
// still reach the real test socket.
type writeFailConn struct {
	net.Conn
	err error
}

func (c *writeFailConn) Write([]byte) (int, error) { return 0, c.err }

func (d *testUDPDirect) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.calls)
}

func (d *testUDPDirect) destinations() []contract.Destination {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]contract.Destination(nil), d.calls...)
}

// testUDPAssocDialer is the full-cone direct dialer used by the shared-session
// tests. It records connected fallback dials and opens real unconnected IPv4
// sockets so the frontend's reader can deliver replies from any source.
type testUDPAssocDialer struct {
	mu       sync.Mutex
	dials    []contract.Destination
	sessions []*testUDPAssocSession
	err      error
}

func (d *testUDPAssocDialer) DialUDP(_ context.Context, dst contract.Destination) (net.Conn, error) {
	d.mu.Lock()
	d.dials = append(d.dials, dst)
	err := d.err
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return nil, errors.New("connected direct path is not used by this test")
}

func (d *testUDPAssocDialer) OpenUDPAssociation(_ context.Context, ipv6 bool) (UDPDirectSession, error) {
	if ipv6 {
		return nil, errors.New("IPv6 is not used by this test")
	}
	d.mu.Lock()
	err := d.err
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	conn, lerr := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if lerr != nil {
		return nil, lerr
	}
	session := &testUDPAssocSession{conn: conn}
	d.mu.Lock()
	d.sessions = append(d.sessions, session)
	d.mu.Unlock()
	return session, nil
}

func (d *testUDPAssocDialer) sessionList() []*testUDPAssocSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*testUDPAssocSession(nil), d.sessions...)
}

func (d *testUDPAssocDialer) connectedDials() []contract.Destination {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]contract.Destination(nil), d.dials...)
}

type testUDPAssocSession struct {
	conn *net.UDPConn
}

func (s *testUDPAssocSession) Send(dst contract.Destination, payload []byte, deadline time.Time) error {
	if dst.Kind != contract.DestIP {
		return errors.New("test association needs an IP destination")
	}
	_ = s.conn.SetWriteDeadline(deadline)
	_, err := s.conn.WriteToUDP(payload, net.UDPAddrFromAddrPort(
		netip.AddrPortFrom(dst.Addr, dst.Port)))
	return err
}

func (s *testUDPAssocSession) Receive(buf []byte, deadline time.Time) (int, contract.Destination, error) {
	if !deadline.IsZero() {
		_ = s.conn.SetReadDeadline(deadline)
	}
	n, addr, err := s.conn.ReadFromUDP(buf)
	if err != nil {
		return 0, contract.Destination{}, err
	}
	ip, ok := netip.AddrFromSlice(addr.IP)
	if !ok {
		return 0, contract.Destination{}, errors.New("invalid reply source")
	}
	return n, contract.Destination{Kind: contract.DestIP, Addr: ip.Unmap(), Port: uint16(addr.Port)}, nil
}

func (s *testUDPAssocSession) Close() error { return s.conn.Close() }

func (s *testUDPAssocSession) port() int {
	return s.conn.LocalAddr().(*net.UDPAddr).Port
}

type testUDPCounters struct {
	mu     sync.Mutex
	values map[contract.UDPCounter]uint64
}

func (c *testUDPCounters) Add(counter contract.UDPCounter, n uint64) {
	c.mu.Lock()
	c.values[counter] += n
	c.mu.Unlock()
}

func (c *testUDPCounters) get(counter contract.UDPCounter) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.values[counter]
}

// testSniffer returns a scripted QUIC identity.
type testSniffer struct {
	domain    string
	deferDone int
	deadline  time.Duration
	offers    int
}

func (s *testSniffer) Offer([]byte) UDPSniffResult {
	s.offers++
	if s.offers > s.deferDone {
		return UDPSniffResult{Domain: s.domain, Done: true}
	}
	return UDPSniffResult{}
}

func (s *testSniffer) Deadline() time.Time {
	wait := s.deadline
	if wait == 0 {
		wait = 10 * time.Millisecond
	}
	return time.Now().Add(wait)
}

func (s *testSniffer) Finish() UDPSniffResult {
	return UDPSniffResult{Domain: s.domain, Done: true}
}
