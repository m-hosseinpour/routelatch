package frontend

import (
	"context"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// stallConn is a direct upstream fake: it returns queued read bytes and records
// what the frontend wrote. Deadlines are accepted and ignored.
type stallConn struct {
	mu          sync.Mutex
	readData    []byte
	readErr     error
	writes      [][]byte
	closed      bool
	closeWrites int
	closeReads  int
}

func (c *stallConn) Read(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.readData) == 0 {
		if c.readErr != nil {
			return 0, c.readErr
		}
		return 0, io.EOF
	}
	n := copy(p, c.readData)
	c.readData = c.readData[n:]
	return n, nil
}

func (c *stallConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.writes = append(c.writes, append([]byte(nil), p...))
	return len(p), nil
}

func (c *stallConn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return nil
}

func (c *stallConn) CloseWrite() error {
	c.mu.Lock()
	c.closeWrites++
	c.mu.Unlock()
	return nil
}

func (c *stallConn) CloseRead() error {
	c.mu.Lock()
	c.closeReads++
	c.mu.Unlock()
	return nil
}

func (c *stallConn) LocalAddr() net.Addr              { return &net.TCPAddr{} }
func (c *stallConn) RemoteAddr() net.Addr             { return &net.TCPAddr{} }
func (c *stallConn) SetDeadline(time.Time) error      { return nil }
func (c *stallConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stallConn) SetWriteDeadline(time.Time) error { return nil }

var tlsClientHello = []byte{0x16, 0x03, 0x01, 0x02, 0x00, 0x01, 0xfc, 0x03, 0x03}

func tlsStallDestination() contract.Destination {
	return contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443}
}

func TestDirectTLSStallReportsAfterWindow(t *testing.T) {
	reports := make(chan contract.Destination, 2)
	up := &stallConn{}
	w := newDirectTLSStallWatch(up, tlsStallDestination(), func(dst contract.Destination) {
		reports <- dst
	}, 20*time.Millisecond)

	// The record prefix may be split across writes; the watch assembles it.
	if _, err := w.Write(tlsClientHello[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(tlsClientHello[2:]); err != nil {
		t.Fatal(err)
	}
	select {
	case dst := <-reports:
		if dst != tlsStallDestination() {
			t.Fatalf("reported destination = %+v", dst)
		}
	case <-time.After(time.Second):
		t.Fatal("a silent TLS destination was not reported")
	}
	select {
	case got := <-reports:
		t.Fatalf("duplicate report %+v", got)
	case <-time.After(60 * time.Millisecond):
	}
}

func TestDirectTLSStallIgnoresNonTLSFirstWrite(t *testing.T) {
	var reports atomic.Int32
	w := newDirectTLSStallWatch(&stallConn{}, tlsStallDestination(), func(contract.Destination) {
		reports.Add(1)
	}, 20*time.Millisecond)

	if _, err := w.Write([]byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(80 * time.Millisecond)
	if reports.Load() != 0 {
		t.Fatal("a non-TLS first write armed the stall watch")
	}
}

func TestDirectTLSStallDoesNotReportBeforeWindow(t *testing.T) {
	reports := make(chan struct{}, 1)
	w := newDirectTLSStallWatch(&stallConn{}, tlsStallDestination(), func(contract.Destination) {
		reports <- struct{}{}
	}, 500*time.Millisecond)

	if _, err := w.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reports:
		t.Fatal("the stall watch reported before its window elapsed")
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case <-reports:
	case <-time.After(2 * time.Second):
		t.Fatal("the stall watch never reported after its window")
	}
}

func TestDirectTLSStallCancelsOnFirstDestinationByte(t *testing.T) {
	var reports atomic.Int32
	up := &stallConn{readData: []byte("server hello")}
	w := newDirectTLSStallWatch(up, tlsStallDestination(), func(contract.Destination) {
		reports.Add(1)
	}, 30*time.Millisecond)

	if _, err := w.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	if _, err := w.Read(buf); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if reports.Load() != 0 {
		t.Fatal("a destination byte did not cancel the stall watch")
	}
}

func TestDirectTLSStallCancelsOnClose(t *testing.T) {
	var reports atomic.Int32
	up := &stallConn{}
	w := newDirectTLSStallWatch(up, tlsStallDestination(), func(contract.Destination) {
		reports.Add(1)
	}, 30*time.Millisecond)

	if _, err := w.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if reports.Load() != 0 {
		t.Fatal("a closed tunnel reported a stall")
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if !up.closed {
		t.Fatal("Close did not reach the upstream connection")
	}
}

func TestDirectTLSStallKeepsHalfClose(t *testing.T) {
	up := &stallConn{}
	w := newDirectTLSStallWatch(up, tlsStallDestination(), nil, time.Second)
	if err := w.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if err := w.CloseRead(); err != nil {
		t.Fatal(err)
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if up.closeWrites != 1 || up.closeReads != 1 {
		t.Fatalf("half-close writes=%d reads=%d", up.closeWrites, up.closeReads)
	}
}

func TestDialWrapsOnlyEligibleDirectDestinations(t *testing.T) {
	direct := &testDirect{fn: func(context.Context, contract.Destination) (net.Conn, error) {
		return &stallConn{}, nil
	}}
	var reported atomic.Int32
	f, err := New(Options{
		Router: &testRouter{}, Pool: &testPool{}, Direct: direct, Registry: &testRegistry{},
		ReportDirectTLSStall: func(contract.Destination) { reported.Add(1) },
		Now:                  time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	dec := contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassOther, Route: contract.RouteDirect, PolicyVersion: 1}

	conn, _, _, _, ferr := f.dial(context.Background(), dec, tlsStallDestination(), nil)
	if ferr != nil {
		t.Fatal(ferr)
	}
	if _, ok := conn.(*directTLSStallWatch); !ok {
		t.Fatalf("direct HTTPS hostname was not observed: %T", conn)
	}
	if _, err := conn.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	// The production window is 10s; this test only asserts the wiring, so the
	// wrapper type above is the observable contract.
	_ = conn.Close()

	for _, tc := range []struct {
		name string
		dec  contract.Decision
		dst  contract.Destination
	}{
		{"non-443 port", dec, contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 8443}},
		{"ip literal", dec, contract.Destination{Kind: contract.DestIP, Addr: netip.MustParseAddr("192.0.2.10"), Port: 443}},
		{"all-direct mode", contract.Decision{Mode: contract.ModeDirectAll, Class: contract.ClassOther, Route: contract.RouteDirect, PolicyVersion: 1}, tlsStallDestination()},
		{"local class", contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassLocal, Route: contract.RouteDirect, PolicyVersion: 1}, tlsStallDestination()},
	} {
		conn, _, _, _, ferr := f.dial(context.Background(), tc.dec, tc.dst, nil)
		if ferr != nil {
			t.Fatalf("%s: %v", tc.name, ferr)
		}
		if _, ok := conn.(*directTLSStallWatch); ok {
			t.Fatalf("%s was observed: %+v", tc.name, tc.dst)
		}
		_ = conn.Close()
	}
	if reported.Load() != 0 {
		t.Fatal("an eligible wrapper reported before its window")
	}
}

func TestDialWithoutObserverReturnsPlainDirectConn(t *testing.T) {
	direct := &testDirect{fn: func(context.Context, contract.Destination) (net.Conn, error) {
		return &stallConn{}, nil
	}}
	f, err := New(Options{Router: &testRouter{}, Pool: &testPool{}, Direct: direct, Registry: &testRegistry{}, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	dec := contract.Decision{Mode: contract.ModeTargeted, Class: contract.ClassOther, Route: contract.RouteDirect, PolicyVersion: 1}
	conn, _, _, _, ferr := f.dial(context.Background(), dec, tlsStallDestination(), nil)
	if ferr != nil {
		t.Fatal(ferr)
	}
	if _, ok := conn.(*directTLSStallWatch); ok {
		t.Fatal("a frontend without the observer wrapped the direct connection")
	}
	_ = conn.Close()
}
