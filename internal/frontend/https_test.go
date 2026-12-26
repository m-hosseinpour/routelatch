package frontend

import (
	"context"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestDirectHTTPSWatchFiresOnTLSRecord(t *testing.T) {
	reports := make(chan contract.Destination, 2)
	up := &stallConn{}
	w := newDirectHTTPSWatch(up, tlsStallDestination(), func(dst contract.Destination) {
		reports <- dst
	})
	// The record prefix may be split across writes; the watch fires after the
	// third byte without waiting for the stall window.
	if _, err := w.Write(tlsClientHello[:2]); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-reports:
		t.Fatalf("reported before the TLS prefix completed: %+v", got)
	default:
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
		t.Fatal("an HTTPS destination was not reported on TLS record start")
	}
	select {
	case got := <-reports:
		t.Fatalf("duplicate report %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	up.mu.Lock()
	defer up.mu.Unlock()
	if len(up.writes) != 2 {
		t.Fatalf("writes = %d, want both passed through", len(up.writes))
	}
}

func TestDirectHTTPSWatchIgnoresNonTLS(t *testing.T) {
	var reports atomic.Int32
	w := newDirectHTTPSWatch(&stallConn{}, tlsStallDestination(), func(contract.Destination) {
		reports.Add(1)
	})
	if _, err := w.Write([]byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if reports.Load() != 0 {
		t.Fatal("a non-TLS first write fired the direct HTTPS watch")
	}
}

func TestDirectHTTPSWatchWiring(t *testing.T) {
	direct := &testDirect{fn: func(context.Context, contract.Destination) (net.Conn, error) {
		return &stallConn{}, nil
	}}
	var stallReports, httpsReports atomic.Int32
	f, err := New(Options{
		Router: &testRouter{}, Pool: &testPool{}, Direct: direct, Registry: &testRegistry{},
		ReportDirectTLSStall: func(contract.Destination) { stallReports.Add(1) },
		ReportDirectHTTPS:    func(contract.Destination) { httpsReports.Add(1) },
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
	if _, err := conn.Write(tlsClientHello); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for httpsReports.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if httpsReports.Load() != 1 {
		t.Fatalf("HTTPS reports = %d, want 1", httpsReports.Load())
	}
	if stallReports.Load() != 0 {
		t.Fatalf("stall reports = %d before the stall window, want 0", stallReports.Load())
	}
	// Both observers must remain armed on the same connection: force the
	// production stall watch's callback and verify the HTTPS observer still
	// reports exactly once.
	outer, ok := conn.(*directHTTPSWatch)
	if !ok {
		t.Fatalf("direct connection wrapper = %T, want *directHTTPSWatch", conn)
	}
	stall, ok := outer.Conn.(*directTLSStallWatch)
	if !ok {
		t.Fatalf("inner direct connection wrapper = %T, want *directTLSStallWatch", outer.Conn)
	}
	stall.fire()
	deadline = time.Now().Add(time.Second)
	for stallReports.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if stallReports.Load() != 1 || httpsReports.Load() != 1 {
		t.Fatalf("reports stall=%d https=%d, want one of each", stallReports.Load(), httpsReports.Load())
	}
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
		c, _, _, _, ferr := f.dial(context.Background(), tc.dec, tc.dst, nil)
		if ferr != nil {
			t.Fatalf("%s: %v", tc.name, ferr)
		}
		if _, ok := c.(*directHTTPSWatch); ok {
			t.Fatalf("%s was wrapped for the HTTPS observer", tc.name)
		}
		_ = c.Close()
	}
	if httpsReports.Load() != 1 {
		t.Fatalf("an ineligible wrapper reported: %d", httpsReports.Load())
	}
}
