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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"routelatch/internal/contract"
)

const (
	dnsMediaType = "application/dns-message"
	// maxDoHRedirects is the number of followed redirect hops per query. One
	// initial request plus this many redirect requests is the hard cap of four.
	maxDoHRedirects = 3
	// redirectBodyLimit bounds how much of a redirect response body is
	// discarded before the connection is closed.
	redirectBodyLimit = 64 << 10
)

// dohTarget is one validated, canonical DoH request destination. The base URL
// keeps the canonical resolver origin/path (never the server-name override),
// while authority/TLS use the effective hostname or override.
type dohTarget struct {
	resolver      contract.DNSResolver
	baseURL       *url.URL
	dialAddr      string
	authority     string
	tlsServerName string
	key           string
}

// newDoHTarget validates a parsed resolver endpoint and optional server-name
// override into a request target. override is non-empty only for an IP-literal
// resolver (initially or on a same-origin redirect) and is never applied to a
// hostname target.
func newDoHTarget(resolver contract.DNSResolver, override string) (*dohTarget, error) {
	if !resolver.Valid() {
		return nil, contract.ErrDNSResolverInvalid
	}
	if resolver.IsHostname() {
		if override != "" {
			return nil, contract.ErrDNSResolverServerNameInvalid
		}
	} else if override != "" {
		canonical, err := contract.ParseDNSResolverServerName(override)
		if err != nil || canonical != override {
			return nil, contract.ErrDNSResolverServerNameInvalid
		}
	}
	baseURL, err := url.Parse(resolver.String())
	if err != nil || baseURL.Scheme != "https" || baseURL.Host == "" || baseURL.User != nil ||
		baseURL.RawQuery != "" || baseURL.ForceQuery || baseURL.Fragment != "" || baseURL.RawFragment != "" ||
		baseURL.EscapedPath() != resolver.Path {
		return nil, contract.ErrDNSResolverInvalid
	}
	var authorityHost, tlsServerName string
	if resolver.IsHostname() {
		authorityHost = resolver.Hostname
		tlsServerName = resolver.Hostname
	} else if override != "" {
		authorityHost = override
		tlsServerName = override
	} else {
		authorityHost = resolver.Addr.String()
		if resolver.Addr.Is6() {
			authorityHost = "[" + authorityHost + "]"
		}
		tlsServerName = resolver.Addr.String()
	}
	authority := authorityHost
	if resolver.Port != contract.DefaultDNSResolverPort {
		authority += ":" + strconv.FormatUint(uint64(resolver.Port), 10)
	}
	return &dohTarget{
		resolver:      resolver,
		baseURL:       baseURL,
		dialAddr:      resolver.HostPort(),
		authority:     authority,
		tlsServerName: tlsServerName,
		key:           "https://" + resolver.HostPort() + resolver.Path,
	}, nil
}

// newDoHTransport builds a one-hop transport: fresh TLS verification with no
// session cache and no connection reuse/coalescing across hops. Proxy is
// explicitly nil (never ProxyFromEnvironment) and DialContext is the injected
// DNS-egress exception.
func newDoHTransport(dial DialFunc, timeout time.Duration, serverName string) *http.Transport {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	return &http.Transport{
		Proxy:       nil,
		DialContext: dial,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			ServerName:         serverName,
			ClientSessionCache: nil,
		},
		ForceAttemptHTTP2:      true,
		Protocols:              protocols,
		TLSHandshakeTimeout:    timeout,
		ResponseHeaderTimeout:  timeout,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 << 10,
	}
}

func newDoHRequest(ctx context.Context, target *dohTarget, body []byte) (*http.Request, error) {
	u := *target.baseURL
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		return nil, err
	}
	// One-shot body: no GetBody, so neither HTTP/1 nor HTTP/2 can replay it.
	req.GetBody = nil
	req.ContentLength = int64(len(body))
	req.Host = target.authority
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

func isFollowableRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently,
		http.StatusFound,
		http.StatusSeeOther,
		http.StatusTemporaryRedirect,
		http.StatusPermanentRedirect:
		return true
	default:
		return false
	}
}

func validLocationText(raw string) bool {
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return !strings.ContainsAny(raw, "?#\\")
}

// resolveRedirectTarget validates the single trimmed Location value and
// resolves it against the current canonical request URL per RFC 3986 §5.2. It
// applies the same contract parser/canonical path to every target.
func (f *Forwarder) resolveRedirectTarget(current *dohTarget, locations []string) (*dohTarget, bool) {
	if len(locations) != 1 {
		return nil, false
	}
	raw := strings.Trim(locations[0], " \t")
	if raw == "" || !validLocationText(raw) {
		return nil, false
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	// net/url lowercases schemes; keep the contract's literal lowercase https
	// requirement on the reference before resolving it.
	if ref.Scheme != "" && !strings.HasPrefix(raw, "https://") {
		return nil, false
	}
	resolved := current.baseURL.ResolveReference(ref)
	resolver, err := contract.ParseDNSResolver(resolved.String())
	if err != nil {
		return nil, false
	}
	override := ""
	if f.serverName != "" && !f.resolver.IsHostname() && !resolver.IsHostname() &&
		resolver.Addr == f.resolver.Addr && resolver.Port == f.resolver.Port {
		override = f.serverName
	}
	target, err := newDoHTarget(resolver, override)
	if err != nil {
		return nil, false
	}
	return target, true
}

type hopResponse struct {
	body     []byte
	redirect bool
	location []string
}

type hopOutcome int

const (
	hopCompleted hopOutcome = iota
	hopCanceled
	hopFailed
)

func hopError(ctx context.Context, err error) (hopResponse, FailureReason, hopOutcome) {
	if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return hopResponse{}, "", hopCanceled
	}
	return hopResponse{}, classifyFailure(err), hopFailed
}

// dohHop performs one fresh-connection DoH POST. It validates the final
// response body or returns the redirect Location values for the caller's hop
// loop. The connection and per-hop transport are always closed before return.
func (f *Forwarder) dohHop(ctx context.Context, target *dohTarget, upstreamQuery []byte) (hopResponse, FailureReason, hopOutcome) {
	tr := newDoHTransport(f.dial, f.opts.queryTimeout, target.tlsServerName)
	cc, err := tr.NewClientConn(ctx, "https", target.dialAddr)
	if err != nil {
		tr.CloseIdleConnections()
		return hopError(ctx, err)
	}
	u := &upstreamConn{cc: cc}
	if !f.trackUpstream(u, ctx) {
		u.close()
		tr.CloseIdleConnections()
		return hopResponse{}, "", hopCanceled
	}
	defer func() {
		f.untrackAndClose(u)
		tr.CloseIdleConnections()
	}()

	req, err := newDoHRequest(ctx, target, upstreamQuery)
	if err != nil {
		return hopResponse{}, FailurePoolUnavailable, hopFailed
	}
	resp, err := cc.RoundTrip(req)
	if err != nil {
		return hopError(ctx, err)
	}
	defer resp.Body.Close()

	if isFollowableRedirect(resp.StatusCode) {
		locations := append([]string(nil), resp.Header.Values("Location")...)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, redirectBodyLimit))
		// Close the one-shot connection before the deferred Body.Close so the
		// HTTP/1 client cannot drain unread redirect body bytes in an attempt
		// to reuse the connection.
		u.close()
		return hopResponse{redirect: true, location: locations}, "", hopCompleted
	}
	if resp.StatusCode != http.StatusOK ||
		!isDNSMediaType(resp.Header.Get("Content-Type")) ||
		resp.ContentLength > MaxResponseSize {
		return hopResponse{}, FailurePoolUnavailable, hopFailed
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseSize+1))
	if err != nil {
		return hopError(ctx, err)
	}
	if len(body) > MaxResponseSize {
		return hopResponse{}, FailurePoolUnavailable, hopFailed
	}
	return hopResponse{body: body}, "", hopCompleted
}

// dohExchange performs one logical DoH query attempt with a manual bounded
// redirect hop loop. All hops share the query context/deadline and each opens
// a fresh connection/TLS handshake. Failure reasons are fixed identifiers and
// never include a URL, Location, hostname, server name or query.
func (f *Forwarder) dohExchange(ctx context.Context, query []byte) ([]byte, bool) {
	upstreamQuery := rewriteIDZero(query)
	target := f.initialTarget
	if target == nil {
		f.report(FailurePoolUnavailable)
		return nil, false
	}
	visited := map[string]struct{}{target.key: {}}
	redirects := 0
	for {
		if ctx.Err() != nil {
			if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, false
			}
			f.report(FailurePoolUnavailable)
			return nil, false
		}
		resp, reason, outcome := f.dohHop(ctx, target, upstreamQuery)
		switch outcome {
		case hopCanceled:
			return nil, false
		case hopFailed:
			f.report(reason)
			return nil, false
		}
		if !resp.redirect {
			return resp.body, true
		}
		if redirects >= maxDoHRedirects {
			f.report(FailureRedirectInvalid)
			return nil, false
		}
		next, ok := f.resolveRedirectTarget(target, resp.location)
		if !ok {
			f.report(FailureRedirectInvalid)
			return nil, false
		}
		if _, seen := visited[next.key]; seen {
			f.report(FailureRedirectInvalid)
			return nil, false
		}
		visited[next.key] = struct{}{}
		redirects++
		target = next
	}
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
