package dnsforwarder

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

var (
	testCA     *x509.Certificate
	testCAKey  *ecdsa.PrivateKey
	testSerial atomic.Int64
)

func TestMain(m *testing.M) {
	ca, key, err := makeTestCA()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "routelatch-dnsforwarder-ca-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	certPath := filepath.Join(dir, "ca.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	if err := os.WriteFile(certPath, pemBytes, 0600); err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	emptyDir := filepath.Join(dir, "empty")
	if err := os.Mkdir(emptyDir, 0700); err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	// The forwarder always verifies against system roots (RootCAs nil). On
	// Unix, SSL_CERT_FILE/SSL_CERT_DIR select those system roots, so setting
	// them before any TLS call lets local fixtures use a local test CA while
	// production code keeps the unmodified system-root path.
	if err := os.Setenv("SSL_CERT_FILE", certPath); err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	if err := os.Setenv("SSL_CERT_DIR", emptyDir); err != nil {
		fmt.Fprintln(os.Stderr, "dnsforwarder test setup:", err)
		os.Exit(1)
	}
	testCA = ca
	testCAKey = key
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func makeTestCA() (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(testSerial.Add(1)),
		Subject:               pkix.Name{CommonName: "RouteLatch dnsforwarder test CA"},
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

func testLeafCert(t *testing.T, ips []net.IP, dnsNames []string) tls.Certificate {
	t.Helper()
	cert, err := makeLeafCert(testCA, testCAKey, ips, dnsNames)
	if err != nil {
		t.Fatalf("create leaf certificate: %v", err)
	}
	return cert
}

func testUntrustedLeafCert(t *testing.T, ips []net.IP, dnsNames []string) tls.Certificate {
	t.Helper()
	ca, key, err := makeTestCA()
	if err != nil {
		t.Fatalf("create untrusted CA: %v", err)
	}
	cert, err := makeLeafCert(ca, key, ips, dnsNames)
	if err != nil {
		t.Fatalf("create untrusted leaf certificate: %v", err)
	}
	return cert
}

func makeLeafCert(ca *x509.Certificate, caKey *ecdsa.PrivateKey, ips []net.IP, dnsNames []string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(testSerial.Add(1)),
		Subject:               pkix.Name{CommonName: "dnsforwarder-doh-fixture"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           ips,
		DNSNames:              dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
