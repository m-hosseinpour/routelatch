package frontend

import (
	"context"
	"errors"
	"net"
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
	closed   chan struct{}
	once     sync.Once
}

func newTestUDPFlow(payload int) *testUDPFlow {
	return &testUDPFlow{payload: payload, closed: make(chan struct{})}
}

func (f *testUDPFlow) Send(datagram []byte, _ time.Time) error {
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

func (f *testUDPFlow) Recv(_ []byte, _ time.Time) (int, error) {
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

// failureUDPFlow is unused; engine.UDPFlowError is the real typed refusal.

// testUDPSelector returns a fixed exit or error.
type testUDPSelector struct {
	mu   sync.Mutex
	exit contract.ExitID
	err  error
	reqs []contract.PoolDialRequest
}

func (s *testUDPSelector) SelectUDPExit(_ context.Context, req contract.PoolDialRequest) (contract.ExitID, error) {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	exit, err := s.exit, s.err
	s.mu.Unlock()
	return exit, err
}

func (s *testUDPSelector) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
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
