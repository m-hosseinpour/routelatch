package dnsforwarder

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func TestListenerLoopsSurviveTransientErrors(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 40})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	f, err := New("https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	if err != nil {
		t.Fatal(err)
	}
	const injected = 3
	var udpErrs, tcpErrs atomic.Int32
	f.wrapUDPRead = func(next udpReadFunc) udpReadFunc {
		return func(buf []byte) (int, netip.AddrPort, error) {
			if udpErrs.Add(1) <= injected {
				return 0, netip.AddrPort{}, errors.New("transient udp read error")
			}
			return next(buf)
		}
	}
	f.wrapTCPAccept = func(next tcpAcceptFunc) tcpAcceptFunc {
		return func() (net.Conn, error) {
			if tcpErrs.Add(1) <= injected {
				return nil, errors.New("transient tcp accept error")
			}
			return next()
		}
	}
	target, err := f.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	udpResp := mustUDPExchange(t, target, queryA(t, 0x9001, "udp-transient.example.test."))
	if _, _, _, rcode := responseHeader(t, udpResp); rcode != 0 {
		t.Fatalf("UDP response after transient errors RCODE = %d, want 0", rcode)
	}
	tcpResp := mustTCPRoundTrip(t, target, queryA(t, 0x9002, "tcp-transient.example.test."))
	if _, _, _, rcode := responseHeader(t, tcpResp); rcode != 0 {
		t.Fatalf("TCP response after transient errors RCODE = %d, want 0", rcode)
	}
	if udpErrs.Load() <= injected || tcpErrs.Load() <= injected {
		t.Fatalf("injected error counts udp=%d tcp=%d, want > %d", udpErrs.Load(), tcpErrs.Load(), injected)
	}
	if log.count() != 2 {
		t.Fatalf("upstream requests = %d, want 2", log.count())
	}
}

func TestListenerLoopsCloseStopsRetryBackoff(t *testing.T) {
	f, err := NewUnavailable(Options{QueryTimeout: MinQueryTimeout})
	if err != nil {
		t.Fatal(err)
	}
	udpStarted := make(chan struct{})
	tcpStarted := make(chan struct{})
	var udpOnce, tcpOnce sync.Once
	f.wrapUDPRead = func(next udpReadFunc) udpReadFunc {
		return func(buf []byte) (int, netip.AddrPort, error) {
			udpOnce.Do(func() { close(udpStarted) })
			return 0, netip.AddrPort{}, errors.New("persistent udp read error")
		}
	}
	f.wrapTCPAccept = func(next tcpAcceptFunc) tcpAcceptFunc {
		return func() (net.Conn, error) {
			tcpOnce.Do(func() { close(tcpStarted) })
			return nil, errors.New("persistent tcp accept error")
		}
	}
	if _, err := f.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []chan struct{}{udpStarted, tcpStarted} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("listener loop did not report its transient error")
		}
	}
	closed := make(chan struct{})
	go func() {
		_ = f.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatalf("Close did not interrupt listener retry backoff")
	}
}

type fakeTCPConn struct {
	remote    net.Addr
	closedCh  chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool

	mu      sync.Mutex
	pending []byte
	written []byte
}

// newFakeTCPConn returns a connection whose Read delivers one length-prefixed
// DNS query frame. A live handler that failed to reject the source would read
// the query and write a response, so the frame makes the rejection observable.
func newFakeTCPConn(remote net.Addr, query []byte) *fakeTCPConn {
	frame := make([]byte, 2+len(query))
	binary.BigEndian.PutUint16(frame[:2], uint16(len(query)))
	copy(frame[2:], query)
	return &fakeTCPConn{remote: remote, closedCh: make(chan struct{}), pending: frame}
}

func (c *fakeTCPConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) == 0 {
		return 0, io.EOF
	}
	n := copy(b, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
func (c *fakeTCPConn) Write(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.written = append(c.written, b...)
	return len(b), nil
}
func (c *fakeTCPConn) writtenBytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.written...)
}
func (c *fakeTCPConn) Close() error {
	c.closeOnce.Do(func() {
		c.closed.Store(true)
		close(c.closedCh)
	})
	return nil
}
func (c *fakeTCPConn) LocalAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 53}
}
func (c *fakeTCPConn) RemoteAddr() net.Addr             { return c.remote }
func (c *fakeTCPConn) SetDeadline(time.Time) error      { return nil }
func (c *fakeTCPConn) SetReadDeadline(time.Time) error  { return nil }
func (c *fakeTCPConn) SetWriteDeadline(time.Time) error { return nil }

func TestNonLoopbackSourceRejectedByLiveLoops(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 41})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}

	injectedQuery := queryA(t, 0x9101, "nonloopback-source.example.test.")
	nonLoopback := netip.MustParseAddrPort("203.0.113.50:40000")
	fake := newFakeTCPConn(&net.TCPAddr{IP: net.IPv4(203, 0, 113, 50), Port: 40000}, injectedQuery)
	var injectUDP atomic.Bool
	var injectTCP atomic.Bool
	f, err := New("https://"+testResolverV4+"/dns-query", rec.Dial, Options{QueryTimeout: MinQueryTimeout})
	if err != nil {
		t.Fatal(err)
	}
	f.wrapUDPRead = func(next udpReadFunc) udpReadFunc {
		return func(buf []byte) (int, netip.AddrPort, error) {
			if injectUDP.CompareAndSwap(false, true) {
				copy(buf, injectedQuery)
				return len(injectedQuery), nonLoopback, nil
			}
			return next(buf)
		}
	}
	f.wrapTCPAccept = func(next tcpAcceptFunc) tcpAcceptFunc {
		return func() (net.Conn, error) {
			if injectTCP.CompareAndSwap(false, true) {
				return fake, nil
			}
			return next()
		}
	}
	target, err := f.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })

	select {
	case <-fake.closedCh:
	case <-time.After(2 * time.Second):
		t.Fatalf("non-loopback TCP source connection was not closed")
	}
	if written := fake.writtenBytes(); len(written) != 0 {
		t.Fatalf("non-loopback TCP source received %d bytes of response", len(written))
	}

	udpResp := mustUDPExchange(t, target, queryA(t, 0x9102, "loopback-udp.example.test."))
	if id, _, _, rcode := responseHeader(t, udpResp); id != 0x9102 || rcode != 0 {
		t.Fatalf("loopback UDP response id=%d rcode=%d", id, rcode)
	}
	tcpResp := mustTCPRoundTrip(t, target, queryA(t, 0x9103, "loopback-tcp.example.test."))
	if id, _, _, rcode := responseHeader(t, tcpResp); id != 0x9103 || rcode != 0 {
		t.Fatalf("loopback TCP response id=%d rcode=%d", id, rcode)
	}
	if log.count() != 2 {
		t.Fatalf("upstream requests = %d, want 2 (non-loopback sources rejected)", log.count())
	}
}

func TestMaxTCPConnectionsCap(t *testing.T) {
	cert := testLeafCert(t, certIPs(testResolverV4), nil)
	log := &requestLog{}
	handler := standardDoHHandler(t, log, func(req dnsmessage.Message, body []byte) ([]byte, error) {
		return responseFor(req, dnsmessage.RCodeSuccess,
			[]dnsmessage.Resource{aAnswer(req.Questions[0].Name, [4]byte{192, 0, 2, 42})}, nil, nil)
	})
	fixture := startDoHFixture(t, "tcp4", "127.0.0.1:0", cert, true, false, handler)
	rec := &dialRecorder{fn: dialToTarget(fixture.addr)}
	_, target := startTestForwarder(t, "https://"+testResolverV4+"/dns-query", rec.Dial, Options{
		QueryTimeout:      MinQueryTimeout,
		TCPIdleTimeout:    5 * time.Second,
		MaxTCPConnections: 1,
	})

	first := dialTCPForwarder(t, target)
	defer first.Close()
	if err := writeTCPMessage(first, queryA(t, 0x9201, "slot-holder.example.test.")); err != nil {
		t.Fatal(err)
	}
	resp, err := readTCPMessage(first, 2*time.Second)
	if err != nil {
		t.Fatalf("read first TCP response: %v", err)
	}
	if id, _, _, rcode := responseHeader(t, resp); id != 0x9201 || rcode != 0 {
		t.Fatalf("first TCP response id=%d rcode=%d", id, rcode)
	}

	second := dialTCPForwarder(t, target)
	defer second.Close()
	_ = second.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	var one [1]byte
	if _, err := second.Read(one[:]); err == nil {
		t.Fatalf("second TCP connection above cap returned data")
	} else {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("second TCP connection above cap stayed open: %v", err)
		}
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		third := dialTCPForwarder(t, target)
		err := writeTCPMessage(third, queryA(t, 0x9202, "slot-reuse.example.test."))
		if err == nil {
			resp, err = readTCPMessage(third, 500*time.Millisecond)
		}
		_ = third.Close()
		if err == nil {
			if id, _, _, rcode := responseHeader(t, resp); id != 0x9202 || rcode != 0 {
				t.Fatalf("reused TCP slot response id=%d rcode=%d", id, rcode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("TCP slot was not released after closing the first connection: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if log.count() != 2 {
		t.Fatalf("upstream requests = %d, want 2", log.count())
	}
}
