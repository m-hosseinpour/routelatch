package dnsforwarder

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"routelatch/internal/contract"
)

type dohURL = url.URL

const dnsMediaType = "application/dns-message"

// newDoHClient builds the dedicated DoH transport. Proxy is explicitly nil
// (never ProxyFromEnvironment), TLS verification is always on with system
// roots and ServerName set to the IP-literal resolver (Go verifies the IP SAN
// and sends no SNI for an IP literal), and DialContext is the injected
// DNS-egress exception. Each query later opens a fresh connection through
// NewClientConn so no stock retry loop or connection reuse is involved.
func newDoHClient(resolver contract.DNSResolver, dial DialFunc, cfg options) (*http.Transport, *dohURL, error) {
	rawURL := "https://" + resolver.HostPort() + resolver.Path
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return nil, nil, contract.ErrDNSResolverInvalid
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	tr := &http.Transport{
		Proxy:       nil,
		DialContext: dial,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: resolver.Addr.String(),
		},
		ForceAttemptHTTP2:      true,
		Protocols:              protocols,
		TLSHandshakeTimeout:    cfg.queryTimeout,
		ResponseHeaderTimeout:  cfg.queryTimeout,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return tr, u, nil
}

func newDoHRequest(ctx context.Context, u *dohURL, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return nil, err
	}
	// One-shot body: no GetBody, so neither HTTP/1 nor HTTP/2 can replay it.
	req.GetBody = nil
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", dnsMediaType)
	req.Header.Set("Accept", dnsMediaType)
	return req, nil
}

type upstreamConn struct {
	cc   *http.ClientConn
	once sync.Once
}

func (u *upstreamConn) close() {
	u.once.Do(func() {
		if u.cc != nil {
			_ = u.cc.Close()
		}
	})
}

func (f *Forwarder) trackUpstream(u *upstreamConn, ctx context.Context) bool {
	if ctx.Err() != nil || f.closedFlag.Load() {
		return false
	}
	f.genMu.Lock()
	defer f.genMu.Unlock()
	if ctx.Err() != nil || f.closedFlag.Load() {
		return false
	}
	f.upstreams[u] = struct{}{}
	return true
}

func (f *Forwarder) untrackAndClose(u *upstreamConn) {
	f.genMu.Lock()
	delete(f.upstreams, u)
	f.genMu.Unlock()
	u.close()
}

func isDNSMediaType(value string) bool {
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, dnsMediaType)
}

// dohExchange performs the single bounded DoH POST attempt for one query.
// On failure it reports one fixed FailureReason unless the attempt was
// canceled by Invalidate/Close (which already fail closed with SERVFAIL).
func (f *Forwarder) dohExchange(ctx context.Context, query []byte) ([]byte, bool) {
	cc, err := f.transport.NewClientConn(ctx, "https", f.resolver.HostPort())
	if err != nil {
		f.reportExchangeError(ctx, err)
		return nil, false
	}
	u := &upstreamConn{cc: cc}
	if !f.trackUpstream(u, ctx) {
		u.close()
		return nil, false
	}
	defer f.untrackAndClose(u)

	upstreamQuery := rewriteIDZero(query)
	req, err := newDoHRequest(ctx, f.dohURL, upstreamQuery)
	if err != nil {
		f.report(FailurePoolUnavailable)
		return nil, false
	}
	resp, err := cc.RoundTrip(req)
	if err != nil {
		f.reportExchangeError(ctx, err)
		return nil, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK ||
		!isDNSMediaType(resp.Header.Get("Content-Type")) ||
		resp.ContentLength > MaxResponseSize {
		f.report(FailurePoolUnavailable)
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseSize+1))
	if err != nil {
		f.reportExchangeError(ctx, err)
		return nil, false
	}
	if len(body) > MaxResponseSize {
		f.report(FailurePoolUnavailable)
		return nil, false
	}
	return body, true
}

func (f *Forwarder) reportExchangeError(ctx context.Context, err error) {
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return
	}
	f.report(classifyFailure(err))
}

func classifyFailure(err error) FailureReason {
	if isTLSVerificationError(err) {
		return FailureResolverTLSInvalid
	}
	return FailurePoolUnavailable
}

func isTLSVerificationError(err error) bool {
	var certVerify *tls.CertificateVerificationError
	if errors.As(err, &certVerify) {
		return true
	}
	var hostname x509.HostnameError
	if errors.As(err, &hostname) {
		return true
	}
	var hostnamePtr *x509.HostnameError
	if errors.As(err, &hostnamePtr) {
		return true
	}
	var unknownAuthority x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthority) {
		return true
	}
	var unknownAuthorityPtr *x509.UnknownAuthorityError
	if errors.As(err, &unknownAuthorityPtr) {
		return true
	}
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return true
	}
	var invalidPtr *x509.CertificateInvalidError
	if errors.As(err, &invalidPtr) {
		return true
	}
	var roots x509.SystemRootsError
	if errors.As(err, &roots) {
		return true
	}
	var rootsPtr *x509.SystemRootsError
	if errors.As(err, &rootsPtr) {
		return true
	}
	var constraint x509.ConstraintViolationError
	if errors.As(err, &constraint) {
		return true
	}
	var constraintPtr *x509.ConstraintViolationError
	if errors.As(err, &constraintPtr) {
		return true
	}
	return false
}
