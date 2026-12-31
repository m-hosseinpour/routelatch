package probes

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
)

func rec(id string, transport contract.Transport, security contract.Security) contract.Record {
	return contract.Record{
		ID: contract.RecordID(id), Protocol: contract.ProtocolVLESS,
		Server: "127.0.0.1", Port: 443, Transport: transport, Security: security,
		Status: contract.RecordUnknown,
	}
}

type trackingConn struct {
	net.Conn
	writes int64
	reads  int64
}

func (c *trackingConn) Write(p []byte) (int, error) {
	atomic.AddInt64(&c.writes, 1)
	return c.Conn.Write(p)
}

func (c *trackingConn) Read(p []byte) (int, error) {
	atomic.AddInt64(&c.reads, 1)
	return c.Conn.Read(p)
}

type fakePool struct {
	fn func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)
}

func (f fakePool) DialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return f.fn(ctx, req)
}

func (f fakePool) PreviewDialPool(ctx context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
	return f.fn(ctx, req)
}

func baseOptions(records []contract.Record, dial func(context.Context, string, string) (net.Conn, error)) Options {
	byID := make(map[contract.ExitID]contract.Record, len(records))
	for _, r := range records {
		byID[contract.ExitID(r.ID)] = r
	}
	return Options{
		Record:     func(id contract.ExitID) (contract.Record, bool) { r, ok := byID[id]; return r, ok },
		AllRecords: func() []contract.Record { return records },
		Mode:       func() contract.Mode { return contract.ModeTargeted },
		Clock:      time.Now,
		Dial:       dial,
	}
}

func TestTransportProbeSkipsStoredGeckoWithoutObfsPassword(t *testing.T) {
	bad := rec("x-hy-bad", contract.TransportRaw, contract.SecurityTLS)
	bad.Protocol = contract.ProtocolHysteria2
	bad.Credentials = contract.Credentials{Password: "auth-secret"}
	bad.Hysteria2Obfs = "gecko" // no obfs password: undialable legacy record

	dialed := false
	e := NewEngine(baseOptions([]contract.Record{bad}, func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("a probe reached an undialable record")
	}))
	defer e.Close()

	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeTransport, Exit: "x-hy-bad", Trigger: contract.TriggerRotate,
	})
	if err != nil {
		t.Fatal(err)
	}
	if dialed {
		t.Fatal("an undialable hysteria2 record was probed")
	}
	if m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Unsupported {
		t.Fatalf("outcome=%s failure=%s, want rejected/unsupported", m.Result.Outcome, m.Result.Failure)
	}
}

func TestRealityRecordsAreProbeable(t *testing.T) {
	reality := rec("x-reality", contract.TransportRaw, contract.SecurityReality)
	if !Probeable(reality) || !TransportProbeable(reality) {
		t.Fatal("a REALITY record must stay probeable")
	}
	reality.Status = contract.RecordUnsupported
	if Probeable(reality) || TransportProbeable(reality) {
		t.Fatal("a quarantined REALITY record must not be probeable")
	}
}

func TestTransportProbeSuccessSendsNoData(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	tc := &trackingConn{Conn: client}
	e := NewEngine(baseOptions([]contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)},
		func(context.Context, string, string) (net.Conn, error) { return tc, nil }))
	defer e.Close()

	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeSuccess {
		t.Fatalf("outcome=%s failure=%s", m.Result.Outcome, m.Result.Failure)
	}
	if atomic.LoadInt64(&tc.writes) != 0 {
		t.Fatal("transport probe wrote application data")
	}
	if m.Result.Eligible {
		t.Fatal("transport probe must not be proposal-eligible")
	}
}

func TestTransportProbeFailureAttribution(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	dialErr := func(context.Context, string, string) (net.Conn, error) { return nil, syscall.ECONNREFUSED }
	e := NewEngine(baseOptions(records, dialErr))
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerRotate})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeRefused || m.Result.Failure != contract.ExitUnreachable || !m.Attributable {
		t.Fatalf("measurement=%+v", m)
	}
	if m.Result.Attribution != contract.ProbeAttributionExit {
		t.Fatalf("transport failure attribution = %q, want exit", m.Result.Attribution)
	}

	// The same failure while the machine's own network is down is not
	// attributable to the exit.
	opts := baseOptions(records, dialErr)
	opts.LocalControl = func(context.Context) error { return errors.New("network unreachable") }
	e2 := NewEngine(opts)
	defer e2.Close()
	m2, err := e2.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerRotate})
	if err != nil {
		t.Fatal(err)
	}
	if !m2.LocalOutage || m2.Attributable {
		t.Fatalf("local outage not separated: %+v", m2)
	}
	if m2.Result.Attribution != contract.ProbeAttributionLocalOutage {
		t.Fatalf("local outage attribution = %q, want local_outage", m2.Result.Attribution)
	}
}

func TestTransportTLSUsesVerificationAndPin(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportTLS, contract.SecurityTLS)}
	records[0].SNI = "exit.example.com"
	records[0].PinnedPeerCertSHA256 = strings.Repeat("ab", 32)
	var seen *tls.Config
	opts := baseOptions(records, func(context.Context, string, string) (net.Conn, error) {
		client, _ := net.Pipe()
		return client, nil
	})
	opts.TLSHandshake = func(_ context.Context, conn net.Conn, cfg *tls.Config) (net.Conn, error) {
		seen = cfg
		return conn, nil
	}
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerStartup})
	if err != nil || m.Result.Outcome != contract.OutcomeSuccess {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	// With a pin, Go's default chain check is replaced by the explicit pinned
	// verifier; verification is never skipped (VerifyConnection is mandatory).
	if seen == nil || !seen.InsecureSkipVerify || seen.ServerName != "exit.example.com" || seen.VerifyConnection == nil {
		t.Fatalf("tls config=%+v", seen)
	}
	plain := tlsConfigFor(rec("x-b", contract.TransportTLS, contract.SecurityTLS))
	if plain.InsecureSkipVerify || plain.VerifyConnection != nil {
		t.Fatal("a record without a pin must use standard verification")
	}
}

func TestPinnedCertificateVerification(t *testing.T) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)

	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "exit.example.com"},
		DNSNames:  []string{"exit.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(leafDER)

	// An unrelated CA is presented but did not sign the leaf; pinning it must
	// not authenticate the chain.
	otherKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	otherTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Other CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
	}
	otherDER, _ := x509.CreateCertificate(rand.Reader, otherTemplate, otherTemplate, &otherKey.PublicKey, otherKey)
	other, _ := x509.ParseCertificate(otherDER)

	leafHash := sha256.Sum256(leaf.Raw)
	caHash := sha256.Sum256(ca.Raw)
	otherHash := sha256.Sum256(other.Raw)
	cs := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf, other, ca}}

	if err := verifyPinned(cs, [][]byte{leafHash[:]}, nil, "exit.example.com"); err != nil {
		t.Fatalf("leaf pin: %v", err)
	}
	if err := verifyPinned(cs, [][]byte{caHash[:]}, nil, "exit.example.com"); err != nil {
		t.Fatalf("CA pin: %v", err)
	}
	if err := verifyPinned(cs, [][]byte{otherHash[:]}, nil, "exit.example.com"); err == nil {
		t.Fatal("an unrelated presented CA satisfied the pin")
	}
	if err := verifyPinned(cs, [][]byte{caHash[:]}, []string{"wrong.example.com"}, "exit.example.com"); err == nil {
		t.Fatal("name constraint was not enforced")
	}
}

func TestTransportTLSFailureCools(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportTLS, contract.SecurityTLS)}
	opts := baseOptions(records, func(context.Context, string, string) (net.Conn, error) {
		client, _ := net.Pipe()
		return client, nil
	})
	opts.TLSHandshake = func(context.Context, net.Conn, *tls.Config) (net.Conn, error) {
		return nil, errors.New("bad certificate")
	}
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerRotate})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSFailure || m.Result.Failure != contract.ExitUnreachable || !m.Attributable {
		t.Fatalf("m=%+v", m)
	}
}

func TestManualEgressProbeResolvesCurrentPolicyVersion(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	dst := contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443}
	newEngine := func(got *contract.PolicyVersion) *Engine {
		opts := baseOptions(records, nil)
		opts.PolicyVersion = func() contract.PolicyVersion { return 9 }
		opts.Targets = []string{"target.example.com:443"}
		opts.FirstByte = 50 * time.Millisecond
		opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
			*got = req.PolicyVersion
			client, server := net.Pipe()
			go func() { _, _ = server.Write([]byte("x")); server.Close() }()
			return contract.PoolDialResult{Conn: client, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		}}
		return NewEngine(opts)
	}

	// A manual scan started under version 3 must not pin the old version: a
	// mode change while it runs leaves the remaining probes valid.
	var seen contract.PolicyVersion
	e := newEngine(&seen)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerManual,
		Destination: dst, PolicyVersion: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeSuccess {
		t.Fatalf("manual probe = %+v, want success", m.Result)
	}
	if seen != 9 {
		t.Fatalf("manual probe used policy version %d, want the current 9", seen)
	}

	// Automatic rotation keeps its explicit fence version so a batch is not
	// silently re-based on a policy it was not built against.
	var rotation contract.PolicyVersion
	e2 := newEngine(&rotation)
	defer e2.Close()
	e2.opts.Pool = fakePool{fn: func(_ context.Context, req contract.PoolDialRequest) (contract.PoolDialResult, error) {
		rotation = req.PolicyVersion
		return contract.PoolDialResult{}, errors.New("exit unreachable")
	}}
	if _, err := e2.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerRotate,
		Destination: dst, PolicyVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if rotation != 3 {
		t.Fatalf("rotation probe used policy version %d, want the batch version 3", rotation)
	}
}

func TestEgressProbeFirstByte(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	dst := contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443}
	newEngine := func(fn func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)) *Engine {
		opts := baseOptions(records, nil)
		opts.Pool = fakePool{fn: fn}
		opts.FirstByte = 50 * time.Millisecond
		return NewEngine(opts)
	}
	req := contract.ProbeRequest{Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerManual, Destination: dst, PolicyVersion: 1}

	t.Run("bytes", func(t *testing.T) {
		client, server := net.Pipe()
		tc := &trackingConn{Conn: client}
		go func() { _, _ = server.Write([]byte("x")); server.Close() }()
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{Conn: tc, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		})
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeSuccess || m.Result.BytesDown != 1 || !m.Attributable {
			t.Fatalf("m=%+v", m)
		}
		if atomic.LoadInt64(&tc.writes) != 0 {
			t.Fatal("egress probe wrote user data")
		}
	})

	t.Run("eof", func(t *testing.T) {
		client, server := net.Pipe()
		server.Close()
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{Conn: client, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		})
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeUnconfirmed || m.Result.Failure != contract.DestinationUnconfirmed || m.Result.Eligible || m.Attributable {
			t.Fatalf("m=%+v", m)
		}
	})

	t.Run("first byte timeout", func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{Conn: client, Exit: "x-a", Proof: contract.ProofAccepted}, nil
		})
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeTimeout || m.Attributable || m.Phase != PhaseFirstByte {
			t.Fatalf("m=%+v", m)
		}
	})

	t.Run("wrong exit rejected", func(t *testing.T) {
		client, server := net.Pipe()
		defer server.Close()
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{Conn: client, Exit: "x-other", Proof: contract.ProofAccepted}, nil
		})
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Internal || m.Attributable {
			t.Fatalf("m=%+v", m)
		}
	})

	t.Run("pool transport failure", func(t *testing.T) {
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.ExitUnreachable, Message: "dead"}
		})
		defer e.Close()
		m, err := e.RunMeasurement(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		if m.Result.Failure != contract.ExitUnreachable || !m.Attributable {
			t.Fatalf("m=%+v", m)
		}
	})

	t.Run("destination unconfirmed", func(t *testing.T) {
		e := newEngine(func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
			return contract.PoolDialResult{}, &contract.Failure{Kind: contract.DestinationUnconfirmed, Message: "no ack"}
		})
		defer e.Close()
		m, _ := e.RunMeasurement(context.Background(), req)
		if m.Result.Outcome != contract.OutcomeUnconfirmed || m.Attributable {
			t.Fatalf("m=%+v", m)
		}
	})
}

// testTLSMaterial creates a test CA and a leaf certificate for dnsName, and
// returns the client trust pool plus the server TLS configuration.
func testTLSMaterial(t *testing.T, dnsName string) (*x509.CertPool, *tls.Config) {
	t.Helper()
	return testTLSMaterialNames(t, []string{dnsName})
}

func testTLSMaterialNames(t *testing.T, names []string) (*x509.CertPool, *tls.Config) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Egress CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]},
		DNSNames:  append([]string(nil), names...),
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return roots, &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
		MinVersion:   tls.VersionTLS12,
	}
}

// serveTLS accepts connections and completes a handshake until the listener is
// closed.
func serveTLS(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			if tc, ok := c.(*tls.Conn); ok {
				_ = tc.Handshake()
			}
		}(conn)
	}
}

func TestEgressTLSHandshakeMarksEgressSuccess(t *testing.T) {
	roots, serverCfg := testTLSMaterial(t, "target.example.com")
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go serveTLS(ln)

	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	opts := baseOptions(records, nil)
	opts.RootCAs = roots
	opts.FirstByte = 2 * time.Second
	opts.Pool = fakePool{fn: func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return contract.PoolDialResult{}, err
		}
		return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
	}}
	e := NewEngine(opts)
	defer e.Close()

	dst := contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443, TLS: true}
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerManual,
		Destination: dst, PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeSuccess || m.Result.BytesDown <= 0 || !m.Attributable {
		t.Fatalf("tls egress measurement=%+v, want success with downlink bytes", m)
	}
	if m.Result.Attribution != contract.ProbeAttributionExit || m.Phase != PhaseNone {
		t.Fatalf("attribution=%q phase=%q", m.Result.Attribution, m.Phase)
	}

	st := contract.State{}
	pool.ApplyProbe(&st, m.Result, time.Now())
	if len(st.Health) != 1 || st.Health[0].Status != contract.HealthHealthy {
		t.Fatalf("health=%+v, want healthy after a completed handshake", st.Health)
	}
}

func TestEgressTLSFailedHandshakeIsNotEgressSuccess(t *testing.T) {
	_, serverCfg := testTLSMaterial(t, "target.example.com")
	ln, err := tls.Listen("tcp", "127.0.0.1:0", serverCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go serveTLS(ln)

	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	opts := baseOptions(records, nil)
	// No test CA in the trust store: the certificate flight arrives but
	// verification fails, which proves reachability only.
	opts.FirstByte = 2 * time.Second
	opts.Pool = fakePool{fn: func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return contract.PoolDialResult{}, err
		}
		return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
	}}
	e := NewEngine(opts)
	defer e.Close()

	dst := contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443, TLS: true}
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerManual,
		Destination: dst, PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSFailure || m.Result.Failure != contract.TLSFailure || m.Attributable {
		t.Fatalf("tls egress measurement=%+v, want non-attributable tls_failure", m)
	}
	if m.Result.Attribution != contract.ProbeAttributionNone {
		t.Fatalf("attribution=%q, want none", m.Result.Attribution)
	}

	st := contract.State{}
	pool.ApplyProbe(&st, m.Result, time.Now())
	if len(st.Health) != 0 {
		t.Fatalf("health=%+v, a failed handshake must not promote or cool an exit", st.Health)
	}
}

func TestEgressTLSHandshakeTimeoutIsNotAttributable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	opts := baseOptions(records, nil)
	opts.FirstByte = 50 * time.Millisecond
	opts.Pool = fakePool{fn: func(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error) {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return contract.PoolDialResult{}, err
		}
		return contract.PoolDialResult{Conn: conn, Exit: "x-a", Proof: contract.ProofAccepted}, nil
	}}
	e := NewEngine(opts)
	defer e.Close()

	dst := contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443, TLS: true}
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Exit: "x-a", Trigger: contract.TriggerManual,
		Destination: dst, PolicyVersion: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTimeout || m.Attributable || m.Phase != PhaseHandshake {
		t.Fatalf("tls egress measurement=%+v, want a non-attributable handshake timeout", m)
	}
	select {
	case conn := <-accepted:
		_ = conn.Close()
	default:
	}
}

func TestEgressRequiresPoolAndTarget(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	opts := baseOptions(records, nil)
	e := NewEngine(opts)
	defer e.Close()
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Trigger: contract.TriggerManual, Exit: "x-a",
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "target.example.com", Port: 443}, PolicyVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Trigger: contract.TriggerRotate, Exit: "x-a",
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "other.example.com", Port: 443}, PolicyVersion: 1,
	}); err == nil {
		t.Fatal("automatic egress to an unconfigured target must be rejected")
	}
}

func TestDirectProbes(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) { return client, nil })
	e := NewEngine(opts)
	defer e.Close()

	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	})
	if err != nil || m.Result.Outcome != contract.OutcomeSuccess {
		t.Fatalf("direct tcp m=%+v err=%v", m, err)
	}
	if m.Result.Attribution != contract.ProbeAttributionNone {
		t.Fatalf("direct probe attribution = %q, want none", m.Result.Attribution)
	}
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTLS, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestIP, Host: "", Port: 443},
	}); err == nil {
		t.Fatal("direct TLS on an IP literal must be rejected")
	}
}

func TestDirectTLSSuccessAndFailure(t *testing.T) {
	var seen *tls.Config
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		client, _ := net.Pipe()
		return client, nil
	})
	opts.TLSHandshake = func(_ context.Context, conn net.Conn, cfg *tls.Config) (net.Conn, error) {
		seen = cfg
		return conn, nil
	}
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTLS, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	})
	if err != nil || m.Result.Outcome != contract.OutcomeSuccess {
		t.Fatalf("m=%+v err=%v", m, err)
	}
	if seen == nil || seen.InsecureSkipVerify || seen.ServerName != "example.com" {
		t.Fatalf("tls config=%+v", seen)
	}

	opts.TLSHandshake = func(context.Context, net.Conn, *tls.Config) (net.Conn, error) {
		return nil, errors.New("bad certificate")
	}
	e2 := NewEngine(opts)
	defer e2.Close()
	m, err = e2.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTLS, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeTLSFailure || m.Result.Failure != contract.TLSFailure || m.Result.Eligible {
		t.Fatalf("tls failure m=%+v", m)
	}
}

type probeTimeoutError struct{}

func (probeTimeoutError) Error() string   { return "i/o timeout" }
func (probeTimeoutError) Timeout() bool   { return true }
func (probeTimeoutError) Temporary() bool { return true }

func TestDirectTLSHandshakeOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		outcome  contract.ProbeOutcome
		failure  contract.ErrorKind
		eligible bool
	}{
		{"deadline", context.DeadlineExceeded, contract.OutcomeTimeout, contract.Timeout, true},
		{"net timeout", probeTimeoutError{}, contract.OutcomeTimeout, contract.Timeout, true},
		{"canceled", context.Canceled, contract.OutcomeCanceled, contract.Canceled, false},
		{"tls failure", errors.New("bad certificate"), contract.OutcomeTLSFailure, contract.TLSFailure, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
				client, _ := net.Pipe()
				return client, nil
			})
			opts.TLSHandshake = func(context.Context, net.Conn, *tls.Config) (net.Conn, error) {
				return nil, tc.err
			}
			e := NewEngine(opts)
			defer e.Close()
			m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
				Kind: contract.ProbeDirectTLS, Trigger: contract.TriggerFailure,
				Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.Result.Outcome != tc.outcome || m.Result.Failure != tc.failure || m.Result.Eligible != tc.eligible {
				t.Fatalf("m=%+v, want outcome=%s failure=%s eligible=%v", m, tc.outcome, tc.failure, tc.eligible)
			}
		})
	}
}

func TestDirectFailureEligibility(t *testing.T) {
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		return nil, syscall.ECONNREFUSED
	})
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerFailure,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Failure != contract.ConnectRefused || !m.Result.Eligible {
		t.Fatalf("m=%+v", m)
	}
	if m.Attributable {
		t.Fatal("direct failure must not cool a pool exit")
	}
}

func TestModePolicy(t *testing.T) {
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	mode := contract.ModeTargeted
	opts := baseOptions(records, func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		server.Close()
		return client, nil
	})
	opts.Mode = func() contract.Mode { return mode }
	opts.DiagnosticsEnabled = func() bool { return false }
	e := NewEngine(opts)
	defer e.Close()

	mode = contract.ModeDirectAll
	if err := e.Enqueue(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerStartup}); err == nil {
		t.Fatal("automatic probe must not run in all-direct")
	}
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerManual}); err != nil {
		t.Fatalf("manual probe in all-direct: %v", err)
	}
	mode = contract.ModeStopped
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerManual}); err == nil {
		t.Fatal("probe must not run while stopped")
	}
	mode = contract.ModeTargeted
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerFailure,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	}); err == nil {
		t.Fatal("failure-triggered probe must respect disabled diagnostics")
	}
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{
		Kind: contract.ProbeEgress, Trigger: contract.TriggerStartup,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	}); err == nil {
		t.Fatal("egress startup trigger is outside the table")
	}
}

func TestQueueCancellationAndDrop(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	blockingDial := func(context.Context, string, string) (net.Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	opts := baseOptions(nil, blockingDial)
	var sunk int32
	var sinkMu sync.Mutex
	opts.Sink = func(contract.ProbeResult) { sinkMu.Lock(); sunk++; sinkMu.Unlock() }
	opts.QueueLimit = 8
	e := NewEngine(opts)
	defer e.Close()

	running := make(chan struct{})
	go func() {
		_, _ = e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
		})
		close(running)
	}()
	<-started
	for i := 0; i < 3; i++ {
		if err := e.Enqueue(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
		}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := e.CancelQueued(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("canceled=%d err=%v", n, err)
	}
	close(release)
	<-running
	time.Sleep(20 * time.Millisecond)
	sinkMu.Lock()
	defer sinkMu.Unlock()
	if sunk != 0 {
		t.Fatalf("canceled probes were delivered: %d", sunk)
	}
}

func TestQueueFullDropsOldestDiagnostic(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	blockingDial := func(context.Context, string, string) (net.Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	opts := baseOptions(nil, blockingDial)
	opts.QueueLimit = 1
	e := NewEngine(opts)
	defer e.Close()
	running := make(chan struct{})
	go func() {
		_, _ = e.RunMeasurement(context.Background(), contract.ProbeRequest{
			Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
			Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
		})
		close(running)
	}()
	<-started
	req := contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	}
	if err := e.Enqueue(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if err := e.Enqueue(context.Background(), req); err != nil {
		t.Fatalf("a diagnostic should be dropped, not fail: %v", err)
	}
	if n, _ := e.CancelQueued(context.Background()); n != 1 {
		t.Fatalf("queued after drop=%d", n)
	}
	close(release)
	<-running
}

func TestRotationPolicy(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{
		rec("x-a", contract.TransportRaw, contract.SecurityNone),
		rec("x-b", contract.TransportRaw, contract.SecurityNone),
		rec("x-c", contract.TransportRaw, contract.SecurityNone),
	}
	mode := contract.ModeDirectAll
	opts := baseOptions(records, nil)
	opts.Mode = func() contract.Mode { return mode }
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	if batch := e.Rotate(now); batch != nil {
		t.Fatal("rotation in all-direct")
	}
	mode = contract.ModeTargeted
	batch := e.Rotate(now)
	if len(batch) != 3 {
		t.Fatalf("batch=%d", len(batch))
	}
	if batch := e.Rotate(now.Add(contract.HealthProbeInterval - time.Second)); batch != nil {
		t.Fatal("rotation before the interval")
	}
	batch = e.Rotate(now.Add(contract.HealthProbeInterval))
	if len(batch) != 3 || batch[0].Kind != contract.ProbeTransport {
		t.Fatalf("second batch=%+v", batch)
	}
	mode = contract.ModeStopped
	if batch := e.Rotate(now.Add(2 * contract.HealthProbeInterval)); batch != nil {
		t.Fatal("rotation while stopped")
	}
}

// TestRotationPrunesAttemptsWhenRotationIsSkipped covers manual pool test/scan
// churn in all-direct/stopped: those modes never rotate, but a long-lived
// process must not keep an attempt id for a record that left the pool.
func TestRotationPrunesAttemptsWhenRotationIsSkipped(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	for _, mode := range []contract.Mode{contract.ModeDirectAll, contract.ModeStopped} {
		t.Run(string(mode), func(t *testing.T) {
			mode := mode
			opts := baseOptions(records, nil)
			opts.Mode = func() contract.Mode { return mode }
			opts.Clock = func() time.Time { return now }
			e := NewEngine(opts)
			defer e.Close()

			for i := 0; i < 100; i++ {
				e.recordAttempt(contract.ExitID("x-gone-" + strconv.Itoa(i)))
				if batch := e.Rotate(now); batch != nil {
					t.Fatalf("rotation in %s = %+v, want none", mode, batch)
				}
			}
			e.mu.Lock()
			kept := len(e.attempts)
			e.mu.Unlock()
			if kept > len(records) {
				t.Fatalf("attempts map kept %d ids for %d records", kept, len(records))
			}
		})
	}
}

func TestProbeCooldownAndInflight(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		client, server := net.Pipe()
		server.Close()
		return client, nil
	})
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	req := contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	}
	done := make(chan struct{})
	go func() {
		_, _ = e.RunMeasurement(context.Background(), req)
		close(done)
	}()
	<-started
	if _, err := e.RunMeasurement(context.Background(), req); !errors.Is(err, ErrProbeInFlight) {
		t.Fatalf("second inflight probe: %v", err)
	}
	close(release)
	<-done
	if _, err := e.RunMeasurement(context.Background(), req); !errors.Is(err, ErrProbeCooldown) {
		t.Fatalf("cooldown: %v", err)
	}
	// D81: failure-triggered direct probes may run the bounded automatic retry
	// rounds immediately; the diagnostics manager bounds the job instead.
	retry := req
	retry.Trigger = contract.TriggerFailure
	if _, err := e.RunMeasurement(context.Background(), retry); err != nil {
		t.Fatalf("failure-triggered direct retry: %v", err)
	}
	if _, err := e.RunMeasurement(context.Background(), req); !errors.Is(err, ErrProbeCooldown) {
		t.Fatalf("manual cooldown after failure retry: %v", err)
	}
}

func TestAutomaticFailureProbeDoesNotBlockManualCooldown(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		server.Close()
		return client, nil
	})
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	req := contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
	}
	automatic := req
	automatic.Trigger = contract.TriggerFailure
	if _, err := e.RunMeasurement(context.Background(), automatic); err != nil {
		t.Fatalf("automatic failure probe: %v", err)
	}
	if _, err := e.RunMeasurement(context.Background(), req); err != nil {
		t.Fatalf("manual probe after automatic failure probe: %v", err)
	}
	if _, err := e.RunMeasurement(context.Background(), req); !errors.Is(err, ErrProbeCooldown) {
		t.Fatalf("second manual probe err=%v, want ErrProbeCooldown", err)
	}
}

func TestCanceledManualProbeLeavesNoCooldown(t *testing.T) {
	var calls int32
	started := make(chan struct{})
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	e := NewEngine(baseOptions(nil, dial))
	defer e.Close()
	req := contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "cancel.example", Port: 443},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_, _ = e.RunMeasurement(ctx, req)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("manual probe did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled manual probe did not return")
	}
	if _, err := e.RunMeasurement(context.Background(), req); err != nil {
		t.Fatalf("manual probe after cancel: %v", err)
	}
}

func TestManualCooldownUsesProbeStartTime(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int32
	dial := func(_ context.Context, _, _ string) (net.Conn, error) {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			<-release
		}
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	opts := baseOptions(nil, dial)
	opts.Clock = clock
	e := NewEngine(opts)
	defer e.Close()
	req := contract.ProbeRequest{
		Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual,
		Destination: contract.Destination{Kind: contract.DestDomain, Host: "slow-start.example", Port: 443},
	}
	done := make(chan struct{})
	go func() {
		_, _ = e.RunMeasurement(context.Background(), req)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("manual probe did not start")
	}
	mu.Lock()
	now = now.Add(contract.ProbeCooldownBase + time.Second)
	mu.Unlock()
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("slow manual probe did not return")
	}
	if _, err := e.RunMeasurement(context.Background(), req); err != nil {
		t.Fatalf("manual probe after start-based cooldown expired: %v", err)
	}
}

func TestClearDestinationCooldownAllowsNextManualProbe(t *testing.T) {
	opts := baseOptions(nil, func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		server.Close()
		return client, nil
	})
	e := NewEngine(opts)
	defer e.Close()
	dst := contract.Destination{Kind: contract.DestDomain, Host: "clear-cooldown.example", Port: 443}
	req := contract.ProbeRequest{Kind: contract.ProbeDirectTCP, Trigger: contract.TriggerManual, Destination: dst}
	if _, err := e.RunMeasurement(context.Background(), req); err != nil {
		t.Fatalf("first manual probe: %v", err)
	}
	if _, err := e.RunMeasurement(context.Background(), req); !errors.Is(err, ErrProbeCooldown) {
		t.Fatalf("probe before clear err=%v, want ErrProbeCooldown", err)
	}
	e.ClearDestinationCooldown(dst)
	if _, err := e.RunMeasurement(context.Background(), req); err != nil {
		t.Fatalf("manual probe after clear: %v", err)
	}
}

func TestRunRecordsRetention(t *testing.T) {
	client, server := net.Pipe()
	server.Close()
	opts := baseOptions([]contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)},
		func(context.Context, string, string) (net.Conn, error) { return client, nil })
	e := NewEngine(opts)
	defer e.Close()
	if _, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerManual}); err != nil {
		t.Fatal(err)
	}
	samples := e.Retention().Samples("x-a")
	if len(samples) != 1 || samples[0].Kind != contract.ProbeTransport || samples[0].Outcome != contract.OutcomeSuccess {
		t.Fatalf("samples=%+v", samples)
	}
}

func TestRotationIncludesConfiguredEgressTarget(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{rec("x-a", contract.TransportRaw, contract.SecurityNone)}
	opts := baseOptions(records, nil)
	opts.Targets = []string{"target.example.com:443"}
	opts.Clock = func() time.Time { return now }
	e := NewEngine(opts)
	defer e.Close()
	batch := e.Rotate(now)
	sawEgress := false
	for _, req := range batch {
		if req.Kind == contract.ProbeEgress && req.Destination.Host == "target.example.com" && req.Trigger == contract.TriggerRotate && req.Exit != "" {
			sawEgress = true
		}
	}
	if !sawEgress {
		t.Fatalf("no egress rotation: %+v", batch)
	}
}

func TestRetentionBounds(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	r := NewRetention(func() time.Time { return now })
	for i := 0; i < 250; i++ {
		r.Add(Sample{Exit: "x-a", At: now.Add(-time.Duration(249-i) * time.Second), Outcome: contract.OutcomeSuccess})
	}
	samples := r.Samples("x-a")
	if len(samples) != contract.HealthSamplesPerExit {
		t.Fatalf("samples=%d", len(samples))
	}
	if samples[len(samples)-1].At != now {
		t.Fatal("newest sample missing")
	}
	r.Add(Sample{Exit: "x-a", At: now.Add(-8 * 24 * time.Hour), Outcome: contract.OutcomeSuccess})
	if got := r.Samples("x-a"); len(got) != contract.HealthSamplesPerExit {
		t.Fatalf("expired sample not pruned: %d", len(got))
	}
	// A fresh old-only exit is pruned entirely.
	r.Add(Sample{Exit: "x-b", At: now.Add(-8 * 24 * time.Hour)})
	if got := r.Samples("x-b"); len(got) != 0 {
		t.Fatalf("old-only samples=%d", len(got))
	}
}

func TestUnsupportedRecordNeverDialed(t *testing.T) {
	record := rec("x-a", contract.TransportRaw, contract.SecurityNone)
	record.Status = contract.RecordUnsupported
	called := false
	opts := baseOptions([]contract.Record{record}, func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, io.EOF
	})
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-a", Trigger: contract.TriggerManual})
	if err != nil {
		t.Fatal(err)
	}
	if called || m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Unsupported {
		t.Fatalf("called=%t m=%+v", called, m)
	}
}

func TestMissingRecordIsRejected(t *testing.T) {
	opts := baseOptions(nil, nil)
	e := NewEngine(opts)
	defer e.Close()
	m, err := e.RunMeasurement(context.Background(), contract.ProbeRequest{Kind: contract.ProbeTransport, Exit: "x-missing", Trigger: contract.TriggerManual})
	if err != nil {
		t.Fatal(err)
	}
	if m.Result.Outcome != contract.OutcomeRejected || m.Result.Failure != contract.Unsupported {
		t.Fatalf("m=%+v", m)
	}
}

func TestProbeKeySeparatesEgressTargets(t *testing.T) {
	a := contract.ProbeRequest{Kind: contract.ProbeEgress, Exit: "x-a", Destination: contract.Destination{Kind: contract.DestDomain, Host: "a.example.com", Port: 443}}
	b := a
	b.Destination.Host = "b.example.com"
	if probeKey(a) == probeKey(b) {
		t.Fatal("two egress targets on one exit must not share an in-flight key")
	}
	if probeKey(a) == probeKey(contract.ProbeRequest{Kind: contract.ProbeEgress, Exit: "x-b", Destination: a.Destination}) {
		t.Fatal("two exits must not share an in-flight key")
	}
}

func TestParseTarget(t *testing.T) {
	for _, raw := range []string{"example.com:443", "203.0.113.8:443", "[2001:db8::1]:8443", "tcp://example.com:443"} {
		got, ok := ParseTarget(raw)
		if !ok {
			t.Fatalf("target %q rejected", raw)
		}
		if got.TLS {
			t.Fatalf("target %q unexpectedly uses TLS", raw)
		}
	}
	for _, raw := range []string{"tls://example.com:443", "TLS://203.0.113.8:8443", "tls://[2001:db8::1]:8443"} {
		got, ok := ParseTarget(raw)
		if !ok {
			t.Fatalf("tls target %q rejected", raw)
		}
		if !got.TLS {
			t.Fatalf("tls target %q lost its scheme", raw)
		}
	}
	for _, raw := range []string{
		"example.com", "example.com:0", "a b:443", ":443",
		"tls://example.com", "tls://example.com:0", "tls://:443", "tls://0.0.0.0:443",
		"https://example.com:443", "http://example.com:443", "quic://example.com:443", "://example.com:443",
	} {
		if _, ok := ParseTarget(raw); ok {
			t.Fatalf("target %q accepted", raw)
		}
	}
}

func rotationRecord(id string, order int) contract.Record {
	r := rec(id, contract.TransportRaw, contract.SecurityNone)
	r.Order = order
	return r
}

func transportExits(batch []contract.ProbeRequest) []contract.ExitID {
	out := make([]contract.ExitID, 0, len(batch))
	for _, req := range batch {
		if req.Kind == contract.ProbeTransport {
			out = append(out, req.Exit)
		}
	}
	return out
}

func TestRotationPrefersUnseenThenOldestLastChecked(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{
		rotationRecord("x-seen-old", 0),
		rotationRecord("x-seen-failed", 1),
		rotationRecord("x-unseen", 2),
		rotationRecord("x-seen-new", 3),
	}
	healthByExit := map[contract.ExitID]contract.ExitHealth{
		"x-seen-old":    {Exit: "x-seen-old", Status: contract.HealthUnknown, LastSuccessAt: now.Add(-2 * time.Hour)},
		"x-seen-failed": {Exit: "x-seen-failed", Status: contract.HealthCooling, LastFailureAt: now.Add(-3 * time.Hour)},
		"x-seen-new":    {Exit: "x-seen-new", Status: contract.HealthUnknown, LastSuccessAt: now.Add(-time.Hour)},
	}
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return now }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		h, ok := healthByExit[id]
		return h, ok
	}
	e := NewEngine(opts)
	defer e.Close()

	batch := e.Rotate(now)
	got := transportExits(batch)
	want := []contract.ExitID{"x-unseen", "x-seen-failed", "x-seen-old", "x-seen-new"}
	if len(got) != len(want) {
		t.Fatalf("rotation exits = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rotation exits = %v, want %v", got, want)
		}
	}
}

func TestRotationWithTargetIsEgressOnlyAndBounded(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	records := make([]contract.Record, 0, 200)
	for i := 0; i < 200; i++ {
		records = append(records, rotationRecord("x-"+strconv.Itoa(i), i))
	}
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return now }
	opts.Targets = []string{"tls://a.example.com:443", "tls://b.example.com:443"}
	e := NewEngine(opts)
	defer e.Close()

	batch := e.Rotate(now)
	if len(batch) != contract.HealthProbeBatch {
		t.Fatalf("batch = %d probes, want %d", len(batch), contract.HealthProbeBatch)
	}
	exits := map[contract.ExitID]bool{}
	egressTargets := map[string]bool{}
	for _, req := range batch {
		if req.Kind != contract.ProbeEgress {
			t.Fatalf("probe = %+v, want egress-only with a configured target", req)
		}
		if req.Trigger != contract.TriggerRotate || req.Exit == "" {
			t.Fatalf("egress probe = %+v, want rotate with an explicit exit", req)
		}
		if !req.Destination.TLS {
			t.Fatalf("egress probe = %+v, lost tls:// marker", req)
		}
		if exits[req.Exit] {
			t.Fatalf("exit %s received two probes in one batch", req.Exit)
		}
		exits[req.Exit] = true
		egressTargets[req.Destination.Host] = true
	}
	if !egressTargets["a.example.com"] || !egressTargets["b.example.com"] {
		t.Fatalf("configured egress targets were not rotated across the batch: %v", egressTargets)
	}
}

func TestRotationEgressUsesAllTargetsAndRotatesThem(t *testing.T) {
	now := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	records := make([]contract.Record, 0, 60)
	for i := 0; i < 60; i++ {
		records = append(records, rotationRecord("x-"+strconv.Itoa(i), i))
	}
	targets := make([]string, 0, 60)
	for i := 0; i < 60; i++ {
		targets = append(targets, "tls://t"+strconv.Itoa(i)+".example.com:443")
	}
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return now }
	opts.Targets = targets
	e := NewEngine(opts)
	defer e.Close()

	first := e.Rotate(now)
	egress := map[string]bool{}
	for _, req := range first {
		if req.Kind != contract.ProbeEgress {
			t.Fatalf("probe = %+v, want egress-only", req)
		}
		egress[req.Destination.Host] = true
	}
	if len(first) != len(records) {
		t.Fatalf("batch = %d, want every candidate (%d)", len(first), len(records))
	}
	if len(egress) != len(targets) {
		t.Fatalf("egress used %d of %d targets, want all of them once", len(egress), len(targets))
	}

	second := e.Rotate(now.Add(contract.HealthProbeInterval))
	if len(second) == 0 {
		t.Fatal("second cycle produced no egress probes")
	}
	if first[0].Exit != second[0].Exit {
		t.Fatalf("first candidate changed without new health evidence: %s -> %s", first[0].Exit, second[0].Exit)
	}
	if first[0].Destination.Host == second[0].Destination.Host {
		t.Fatalf("target rotation is stuck on %s", first[0].Destination.Host)
	}
}

func egressExits(batch []contract.ProbeRequest) []contract.ExitID {
	out := make([]contract.ExitID, 0, len(batch))
	for _, req := range batch {
		if req.Kind == contract.ProbeEgress {
			out = append(out, req.Exit)
		}
	}
	return out
}

// TestRotateSkipsFreshHealthyAndReverifiesStale pins the freshness split: a
// healthy exit with recent positive egress evidence is not re-probed, while a
// stale healthy exit and an unknown exit share one fair queue (zero evidence
// first, then oldest evidence).
func TestRotateSkipsFreshHealthyAndReverifiesStale(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{
		rotationRecord("x-fresh", 0),
		rotationRecord("x-stale", 1),
		rotationRecord("x-unknown", 2),
	}
	healthByExit := map[contract.ExitID]contract.ExitHealth{
		"x-fresh": {Exit: "x-fresh", Status: contract.HealthHealthy, LastEgressSuccessAt: now.Add(-5 * time.Minute)},
		"x-stale": {Exit: "x-stale", Status: contract.HealthHealthy, LastEgressSuccessAt: now.Add(-20 * time.Minute)},
	}
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return now }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		h, ok := healthByExit[id]
		return h, ok
	}
	opts.Targets = []string{"tls://target.example.com:443"}
	e := NewEngine(opts)
	defer e.Close()

	batch := e.Rotate(now)
	for _, req := range batch {
		if req.Kind != contract.ProbeEgress {
			t.Fatalf("probe = %+v, want egress-only", req)
		}
	}
	got := egressExits(batch)
	want := []contract.ExitID{"x-unknown", "x-stale"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("rotation exits = %v, want %v (fresh healthy skipped, oldest evidence first)", got, want)
	}
}

// TestEmptySweepDoesNotConsumeTheInterval pins new-record latency: when every
// healthy exit is fresh the sweep returns nothing and must not advance its
// clock, so a record that becomes non-healthy a minute later is seen on the
// next tick rather than after the full ten-minute interval.
func TestEmptySweepDoesNotConsumeTheInterval(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	record := rotationRecord("x-a", 0)
	healthByExit := map[contract.ExitID]contract.ExitHealth{
		"x-a": {Exit: "x-a", Status: contract.HealthHealthy, LastEgressSuccessAt: now},
	}
	opts := baseOptions([]contract.Record{record}, nil)
	opts.Clock = func() time.Time { return now }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		h, ok := healthByExit[id]
		return h, ok
	}
	opts.Targets = []string{"tcp://target.example.com:9"}
	e := NewEngine(opts)
	defer e.Close()

	if batch := e.Rotate(now); len(batch) != 0 {
		t.Fatalf("fresh healthy sweep = %+v, want none", batch)
	}
	healthByExit["x-a"] = contract.ExitHealth{Exit: "x-a", Status: contract.HealthUnknown}
	if batch := e.Rotate(now.Add(time.Minute)); len(batch) != 1 {
		t.Fatalf("sweep after an empty batch = %d probes, want the newly non-healthy exit", len(batch))
	}
}

// TestReplenishAddsEveryNonHealthyExitWithoutACap covers the fast path: any
// non-healthy probeable exit is promoted in a bounded egress batch, healthy
// exits stay healthy (no cap replaces them), a recent attempt is skipped until
// the base cooldown, and the path is gated by mode and a configured target.
func TestReplenishAddsEveryNonHealthyExitWithoutACap(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	records := make([]contract.Record, 0, 5)
	for i := 0; i < 5; i++ {
		records = append(records, rotationRecord("x-"+strconv.Itoa(i), i))
	}
	healthByExit := map[contract.ExitID]contract.ExitHealth{}
	clockNow := now
	newEngine := func(targets []string) *Engine {
		opts := baseOptions(records, nil)
		opts.Clock = func() time.Time { return clockNow }
		opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
			h, ok := healthByExit[id]
			return h, ok
		}
		opts.Targets = targets
		return NewEngine(opts)
	}

	e := newEngine([]string{"tcp://target.example.com:9"})
	defer e.Close()
	batch := e.Replenish(now)
	if len(batch) != contract.HealthUrgentBatch {
		t.Fatalf("replenish batch = %d, want %d", len(batch), contract.HealthUrgentBatch)
	}
	for _, req := range batch {
		if req.Kind != contract.ProbeEgress || req.Trigger != contract.TriggerRotate || req.Exit == "" {
			t.Fatalf("replenish request = %+v, want rotate egress with an exit", req)
		}
	}

	for i := 0; i < 3; i++ {
		id := contract.ExitID(records[i].ID)
		healthByExit[id] = contract.ExitHealth{
			Exit: id, Status: contract.HealthHealthy, LastEgressSuccessAt: now,
		}
	}
	if batch := e.Replenish(now); len(batch) != 2 {
		t.Fatalf("replenish with three healthy = %d probes, want the two remaining exits", len(batch))
	}
	for i := range records {
		id := contract.ExitID(records[i].ID)
		healthByExit[id] = contract.ExitHealth{
			Exit: id, Status: contract.HealthHealthy, LastEgressSuccessAt: now,
		}
	}
	if batch := e.Replenish(now); len(batch) != 0 {
		t.Fatalf("replenish with every exit healthy = %d probes, want none", len(batch))
	}
	delete(healthByExit, contract.ExitID(records[0].ID))
	e.recordAttempt(contract.ExitID(records[0].ID))
	if batch := e.Replenish(now); len(batch) != 0 {
		t.Fatalf("replenish retried a record inside the base cooldown: %d probes", len(batch))
	}
	clockNow = now.Add(contract.ProbeCooldownBase + time.Second)
	if batch := e.Replenish(clockNow); len(batch) != 1 {
		t.Fatalf("replenish after the base cooldown = %d probes, want the one non-healthy exit", len(batch))
	}

	// A record that already failed the demotion threshold is left to the slow
	// sweep for the recheck interval instead of being hammered every minute.
	repeated := contract.ExitID(records[0].ID)
	healthByExit[repeated] = contract.ExitHealth{
		Exit: repeated, Status: contract.HealthUnknown,
		EgressCheckFailures: contract.HealthVerificationFailures,
	}
	e.recordAttempt(repeated)
	clockNow = clockNow.Add(contract.ProbeCooldownBase + time.Second)
	if batch := e.Replenish(clockNow); len(batch) != 0 {
		t.Fatalf("replenish ignored the failed-check backoff: %d probes", len(batch))
	}
	clockNow = clockNow.Add(contract.HealthReverifyInterval)
	if batch := e.Replenish(clockNow); len(batch) != 1 {
		t.Fatalf("replenish after the failed-check backoff = %d probes, want one", len(batch))
	}

	noTarget := newEngine(nil)
	defer noTarget.Close()
	if batch := noTarget.Replenish(clockNow); len(batch) != 0 {
		t.Fatalf("replenish without an egress target = %d probes, want none", len(batch))
	}

	direct := newEngine([]string{"tcp://target.example.com:9"})
	defer direct.Close()
	direct.opts.Mode = func() contract.Mode { return contract.ModeDirectAll }
	if batch := direct.Replenish(clockNow); len(batch) != 0 {
		t.Fatalf("replenish in all-direct = %d probes, want none", len(batch))
	}
}

// TestReplenishSkipsCoolingAndRecoversWhenHealthyEmpty covers the fast-path
// guards: an active cooldown is owned by the sweep/guardian and is not re-probed
// every minute, while an empty healthy set deliberately bypasses the 15-minute
// failed-check backoff so recovery keeps the 60-second cadence.
func TestReplenishSkipsCoolingAndRecoversWhenHealthyEmpty(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	records := []contract.Record{rotationRecord("x-a", 0), rotationRecord("x-b", 1)}
	healthByExit := map[contract.ExitID]contract.ExitHealth{}
	clockNow := now
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return clockNow }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		h, ok := healthByExit[id]
		return h, ok
	}
	opts.Targets = []string{"tcp://target.example.com:9"}
	e := NewEngine(opts)
	defer e.Close()

	healthByExit["x-b"] = contract.ExitHealth{Exit: "x-b", Status: contract.HealthHealthy, LastEgressSuccessAt: now}
	healthByExit["x-a"] = contract.ExitHealth{
		Exit: "x-a", Status: contract.HealthCooling, ConsecutiveFailures: 2,
		CooldownUntil: now.Add(10 * time.Minute),
	}
	if batch := e.Replenish(now); len(batch) != 0 {
		t.Fatalf("replenish probed an actively cooling exit: %d requests", len(batch))
	}

	healthByExit["x-a"] = contract.ExitHealth{
		Exit: "x-a", Status: contract.HealthCooling, ConsecutiveFailures: 2,
		CooldownUntil: now.Add(-time.Second),
	}
	if batch := e.Replenish(now); len(batch) != 1 {
		t.Fatalf("replenish skipped an expired cooldown: %d requests, want 1", len(batch))
	}

	// Both exits are now demoted/unknown with the failed-check threshold and a
	// recent attempt. With healthy empty, the 15m backoff must not block the
	// 60s retry; with one healthy exit present, it must.
	healthByExit["x-a"] = contract.ExitHealth{Exit: "x-a", Status: contract.HealthUnknown, EgressCheckFailures: 2}
	healthByExit["x-b"] = contract.ExitHealth{Exit: "x-b", Status: contract.HealthUnknown, EgressCheckFailures: 2}
	e.recordAttempt("x-a")
	e.recordAttempt("x-b")
	clockNow = now.Add(contract.ProbeCooldownBase + time.Second)
	if batch := e.Replenish(clockNow); len(batch) != 2 {
		t.Fatalf("replenish with healthy empty = %d requests, want both retries", len(batch))
	}
	healthByExit["x-b"] = contract.ExitHealth{Exit: "x-b", Status: contract.HealthHealthy, LastEgressSuccessAt: clockNow}
	if batch := e.Replenish(clockNow); len(batch) != 0 {
		t.Fatalf("replenish ignored the failed-check backoff while healthy exists: %d requests", len(batch))
	}
}

func TestRotationDoesNotStarveUnseenRecords(t *testing.T) {
	start := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	const total = 150
	records := make([]contract.Record, 0, total)
	for i := 0; i < total; i++ {
		records = append(records, rotationRecord("x-"+strconv.Itoa(i), i))
	}
	healthByExit := map[contract.ExitID]contract.ExitHealth{}
	opts := baseOptions(records, nil)
	opts.Clock = func() time.Time { return start }
	opts.Health = func(id contract.ExitID) (contract.ExitHealth, bool) {
		h, ok := healthByExit[id]
		return h, ok
	}
	e := NewEngine(opts)
	defer e.Close()

	seen := map[contract.ExitID]bool{}
	cycle := func(at time.Time) []contract.ExitID {
		batch := transportExits(e.Rotate(at))
		for _, exit := range batch {
			seen[exit] = true
			healthByExit[exit] = contract.ExitHealth{
				Exit: exit, Status: contract.HealthUnknown, LastSuccessAt: at,
			}
		}
		return batch
	}

	first := cycle(start)
	if len(first) != contract.HealthProbeBatch {
		t.Fatalf("first cycle = %d exits, want %d", len(first), contract.HealthProbeBatch)
	}
	firstCycle := make(map[contract.ExitID]bool, len(first))
	for _, exit := range first {
		firstCycle[exit] = true
	}
	second := cycle(start.Add(contract.HealthProbeInterval))
	if len(second) != contract.HealthProbeBatch {
		t.Fatalf("second cycle = %d exits, want %d", len(second), contract.HealthProbeBatch)
	}
	// Cycle two spends its allowance on the 50 unseen exits plus the oldest
	// seen records, so every record is checked within two cycles.
	unseen := total - contract.HealthProbeBatch
	for i := 0; i < unseen; i++ {
		if firstCycle[second[i]] {
			t.Fatalf("cycle two entry %d (%s) was already checked in cycle one; unseen-first order was lost", i, second[i])
		}
	}
	for _, r := range records {
		if !seen[contract.ExitID(r.ID)] {
			t.Fatalf("exit %s was not checked in two cycles (starvation)", r.ID)
		}
	}
}
