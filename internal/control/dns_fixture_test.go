package control

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
)

const controlTestResolverIP = "203.0.113.10"

var (
	controlTestCA     *x509.Certificate
	controlTestCAKey  *ecdsa.PrivateKey
	controlTestSerial atomic.Int64
)

func TestMain(m *testing.M) {
	ca, key, err := makeControlTestCA()
	if err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("/tmp", "routelatch-control-ca-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	certPath := filepath.Join(dir, "ca.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	if err := os.WriteFile(certPath, pemBytes, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	emptyDir := filepath.Join(dir, "empty")
	if err := os.Mkdir(emptyDir, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	if err := os.Setenv("SSL_CERT_FILE", certPath); err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	if err := os.Setenv("SSL_CERT_DIR", emptyDir); err != nil {
		fmt.Fprintln(os.Stderr, "control test setup:", err)
		os.Exit(1)
	}
	controlTestCA = ca
	controlTestCAKey = key
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func makeControlTestCA() (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(controlTestSerial.Add(1)),
		Subject:               pkix.Name{CommonName: "RouteLatch control test CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func controlTestLeafCert(t *testing.T, ips ...string) tls.Certificate {
	t.Helper()
	return controlTestLeafCertFor(t, ips, nil)
}

func controlTestLeafCertFor(t *testing.T, ips, dnsNames []string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var ipAddrs []net.IP
	for _, raw := range ips {
		addr := netip.MustParseAddr(raw)
		ipAddrs = append(ipAddrs, net.IP(addr.AsSlice()))
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(controlTestSerial.Add(1)),
		Subject:               pkix.Name{CommonName: "control-doh-fixture"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ipAddrs,
		DNSNames:              append([]string(nil), dnsNames...),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, controlTestCA, &key.PublicKey, controlTestCAKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type controlDoHRequest struct {
	Path    string
	Host    string
	Message dnsmessage.Message
}

type controlDoHFixture struct {
	addr        string
	mu          sync.Mutex
	reqs        []controlDoHRequest
	serverNames []string
	closed      atomic.Bool
}

func startControlDoHFixture(t *testing.T, handler func(dnsmessage.Message) (dnsmessage.Message, bool)) *controlDoHFixture {
	t.Helper()
	return startControlDoHFixtureWithCert(t, controlTestLeafCert(t, controlTestResolverIP), handler)
}

func startControlDoHFixtureWithCert(t *testing.T, cert tls.Certificate, handler func(dnsmessage.Message) (dnsmessage.Message, bool)) *controlDoHFixture {
	t.Helper()
	f := &controlDoHFixture{}
	f.startTLS(t, cert, f.dohHandler(handler))
	return f
}

// startControlDoHTLSFixture starts a local TLS HTTP server with the given
// certificate and raw handler; requests can still use dohHandler via the
// returned fixture when standard DoH validation/recording is wanted.
func startControlDoHTLSFixture(t *testing.T, cert tls.Certificate, handler http.Handler) *controlDoHFixture {
	t.Helper()
	f := &controlDoHFixture{}
	f.startTLS(t, cert, handler)
	return f
}

func (f *controlDoHFixture) dohHandler(handler func(dnsmessage.Message) (dnsmessage.Message, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/dns-message" ||
			r.Header.Get("Accept") != "application/dns-message" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 65535))
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		var msg dnsmessage.Message
		if err := msg.Unpack(body); err != nil || msg.ID != 0 {
			http.Error(w, "bad dns", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, controlDoHRequest{Path: r.URL.EscapedPath(), Host: r.Host, Message: msg})
		f.mu.Unlock()
		resp, ok := handler(msg)
		if !ok {
			http.Error(w, "fail", http.StatusBadGateway)
			return
		}
		resp.ID = 0
		resp.Response = true
		wire, err := resp.Pack()
		if err != nil {
			http.Error(w, "pack", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(wire)
	})
}

func (f *controlDoHFixture) startTLS(t *testing.T, cert tls.Certificate, handler http.Handler) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.addr = ln.Addr().String()
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	srv := &http.Server{
		Handler: handler,
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
				f.mu.Lock()
				f.serverNames = append(f.serverNames, hello.ServerName)
				f.mu.Unlock()
				return &cert, nil
			},
		},
		Protocols: protocols,
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() {
		f.closed.Store(true)
		_ = srv.Close()
		_ = ln.Close()
	})
}

func (f *controlDoHFixture) requests() []controlDoHRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]controlDoHRequest(nil), f.reqs...)
}

func (f *controlDoHFixture) tlsServerNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.serverNames...)
}

func controlDialTo(addr string) func(ctx context.Context, network, target string) (net.Conn, error) {
	return func(ctx context.Context, _ string, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
}

func controlAnswerA(ip [4]byte) func(dnsmessage.Message) (dnsmessage.Message, bool) {
	return func(req dnsmessage.Message) (dnsmessage.Message, bool) {
		resp := dnsmessage.Message{
			Header:    dnsmessage.Header{Response: true, RCode: dnsmessage.RCodeSuccess},
			Questions: req.Questions,
		}
		if len(req.Questions) == 1 && req.Questions[0].Type == dnsmessage.TypeA {
			resp.Answers = []dnsmessage.Resource{{
				Header: dnsmessage.ResourceHeader{
					Name: req.Questions[0].Name, Type: dnsmessage.TypeA,
					Class: dnsmessage.ClassINET, TTL: 60,
				},
				Body: &dnsmessage.AResource{A: ip},
			}}
		}
		return resp, true
	}
}

func controlBuildQuery(t *testing.T, id uint16, name string) []byte {
	t.Helper()
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	wire, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func controlQueryUDP(t *testing.T, target string, id uint16, name string) dnsmessage.Message {
	t.Helper()
	conn, err := net.DialTimeout("udp", target, 2*time.Second)
	if err != nil {
		t.Fatalf("dial forwarder %s: %v", target, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(controlBuildQuery(t, id, name)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65535)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read forwarder response: %v", err)
	}
	var resp dnsmessage.Message
	if err := resp.Unpack(buf[:n]); err != nil {
		t.Fatalf("unpack response: %v", err)
	}
	return resp
}

type dnsConfigureCall struct {
	Mode contract.UDPMode
	DNS  *contract.TunDNSSettings
}

type dnsTun struct {
	mu               sync.Mutex
	status           contract.TunStatus
	statusErr        error
	enableErr        error
	disableErr       error
	configureErr     error
	disableKeepState bool
	enables          int
	disables         int
	enableDNSFields  []*contract.TunDNSSettings
	configureCalls   []dnsConfigureCall
	legacy           bool
}

func newDNSTun(state contract.TunState) *dnsTun {
	t := &dnsTun{status: contract.TunStatus{
		State: state, Helper: contract.TunHelperInstalled,
		SocksAddress:  "127.0.0.1:8318",
		DNSCapability: contract.TunHelperCapabilityDNSV1,
	}}
	if state == contract.TunOff || state == contract.TunOn {
		t.status.DNS = contract.TunDNSDirect
	}
	return t
}

func (f *dnsTun) capStatus() contract.TunStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status
	if st.SocksAddress == "" {
		st.SocksAddress = "127.0.0.1:8318"
	}
	if st.Helper == "" {
		st.Helper = contract.TunHelperInstalled
	}
	if !f.legacy && st.DNSCapability == "" {
		st.DNSCapability = contract.TunHelperCapabilityDNSV1
	}
	return st
}

func (f *dnsTun) Status(context.Context) (contract.TunStatus, error) {
	f.mu.Lock()
	err := f.statusErr
	f.mu.Unlock()
	if err != nil {
		return contract.TunStatus{}, err
	}
	return f.capStatus(), nil
}

func (f *dnsTun) Enable(ctx context.Context) error {
	return f.EnableWithDNS(ctx, nil)
}

func (f *dnsTun) EnableWithDNS(_ context.Context, dns *contract.TunDNSSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.enables++
	if dns != nil && !dns.Valid() {
		return &contract.TunError{Kind: contract.Internal}
	}
	if dns == nil {
		f.enableDNSFields = append(f.enableDNSFields, nil)
	} else {
		copy := *dns
		f.enableDNSFields = append(f.enableDNSFields, &copy)
	}
	if f.enableErr != nil {
		return f.enableErr
	}
	if f.status.State == contract.TunOff || f.status.State == contract.TunUnavailable {
		f.status.State = contract.TunOn
	}
	if dns != nil && dns.Mode == contract.DNSModePool {
		f.status.DNS = contract.TunDNSPool
	} else {
		f.status.DNS = contract.TunDNSDirect
	}
	if f.status.UDPView == nil {
		f.status.UDPView = &contract.TunUDPView{
			Mode: contract.DefaultUDPMode, Route: contract.TunUDPRouteProxied,
			State: contract.TunUDPStateApplied,
		}
	}
	return nil
}

func (f *dnsTun) Disable(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disables++
	if f.disableErr != nil {
		return f.disableErr
	}
	if !f.disableKeepState {
		f.status.State = contract.TunOff
		f.status.DNS = contract.TunDNSDirect
		f.status.UDPView = nil
	}
	return nil
}

func (f *dnsTun) Configure(ctx context.Context, mode contract.UDPMode) (contract.TunUDPView, error) {
	return f.ConfigureWithDNS(ctx, mode, nil)
}

func (f *dnsTun) ConfigureWithDNS(_ context.Context, mode contract.UDPMode, dns *contract.TunDNSSettings) (contract.TunUDPView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if dns != nil && !dns.Valid() {
		return contract.TunUDPView{}, &contract.TunError{Kind: contract.Internal}
	}
	call := dnsConfigureCall{Mode: mode}
	var settings *contract.TunDNSSettings
	if dns != nil {
		copy := *dns
		settings = &copy
	}
	call.DNS = settings
	f.configureCalls = append(f.configureCalls, call)
	if f.configureErr != nil {
		return contract.TunUDPView{}, f.configureErr
	}
	if dns != nil {
		if dns.Mode == contract.DNSModePool {
			f.status.DNS = contract.TunDNSPool
		} else {
			f.status.DNS = contract.TunDNSDirect
		}
	}
	view := contract.TunUDPView{
		Mode:  mode,
		Route: contract.TunUDPRouteForMode(mode),
		State: contract.TunUDPStateApplied,
	}
	f.status.UDPView = &view
	return view, nil
}

func (f *dnsTun) counts() (enables, disables int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enables, f.disables
}

func (f *dnsTun) lastConfigure() (dnsConfigureCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.configureCalls) == 0 {
		return dnsConfigureCall{}, false
	}
	return f.configureCalls[len(f.configureCalls)-1], true
}

func (f *dnsTun) configureCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.configureCalls)
}

func dnsTestRecord(id string) contract.Record {
	return contract.Record{
		ID: contract.RecordID(id), DedupeKey: "sha256:" + id, Status: contract.RecordUnknown,
		Protocol: contract.ProtocolSOCKS5, Server: "203.0.113.20", Port: 1080,
		Transport: contract.TransportRaw, Security: contract.SecurityNone,
	}
}

func seedDNSState(t *testing.T, st interface {
	Mutate(context.Context, func(*contract.State) error) (contract.Snapshot, error)
	MutateConfig(context.Context, func(*contract.Config) error) (contract.Snapshot, error)
}, records []contract.Record, tunEnabled, dnsViaPool bool, resolver string, mode contract.Mode) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		if state.Mode != mode {
			state.Mode = mode
			state.PolicyVersion++
		}
		state.Records = records
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = tunEnabled
		cfg.DNSViaPool = dnsViaPool
		cfg.DNSResolver = resolver
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func slicesContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func netipMust(raw string) netip.Addr {
	return netip.MustParseAddr(raw)
}
