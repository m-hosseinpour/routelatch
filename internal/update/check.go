package update

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBaseURL is the GitHub REST API base.
const DefaultBaseURL = "https://api.github.com"

// Status is the typed result of checking one engine. Err is set for transport,
// classification or comparison failures; the remaining fields are best effort.
type Status struct {
	Engine          Engine    `json:"engine"`
	Current         string    `json:"current_version"`
	Latest          string    `json:"latest_version"`
	UpdateAvailable bool      `json:"update_available"`
	CheckedAt       time.Time `json:"checked_at"`
	NotModified     bool      `json:"not_modified"`
	Asset           Asset     `json:"asset,omitempty"`
	Release         Release   `json:"release,omitempty"`
	Err             error     `json:"-"`
}

// OK reports whether the check completed without an error.
func (s Status) OK() bool {
	return s.Err == nil
}

// CheckerConfig configures release checks. Zero values select production
// defaults. HTTPClient is for tests or a caller-managed transport; nil builds a
// direct client that ignores environment proxies.
type CheckerConfig struct {
	BaseURL           string
	HTTPClient        *http.Client
	Now               func() time.Time
	Platform          Platform
	AllowedAssetHosts []string
	// DialContext overrides the direct dialer for a caller that must keep its
	// own dials outside TUN. The default is an ordinary direct dial; proxy
	// environment variables are never used either way.
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)
}

// Checker queries the latest stable GitHub release per engine and caches the
// release JSON by ETag.
type Checker struct {
	baseURL    string
	client     *http.Client
	now        func() time.Time
	platform   Platform
	assetHosts map[string]struct{}

	mu    sync.Mutex
	cache map[Engine]releaseCache
}

type releaseCache struct {
	etag    string
	release Release
}

// NewChecker validates cfg and returns a checker. A custom HTTPClient is used
// as supplied; the caller then owns its proxy and redirect policy.
func NewChecker(cfg CheckerConfig) (*Checker, error) {
	base := cfg.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: invalid GitHub base URL %q", ErrInvalidInput, cfg.BaseURL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return nil, fmt.Errorf("%w: base URL must be https (loopback http is allowed for tests)", ErrInvalidInput)
	}
	platform := cfg.Platform
	if platform.GOOS == "" && platform.GOARCH == "" {
		platform = HostPlatform()
	}
	if err := platform.validate(); err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	hosts := cfg.AllowedAssetHosts
	if hosts == nil {
		hosts = DefaultAssetHosts
	}
	allowed, err := newAssetHosts(hosts)
	if err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Transport: directTransportWith(cfg.DialContext, DefaultCheckTimeout), Timeout: DefaultCheckTimeout}
	} else {
		copied := *client
		if copied.Transport == nil {
			copied.Transport = directTransportWith(cfg.DialContext, DefaultCheckTimeout)
		}
		client = &copied
	}
	checker := &Checker{
		baseURL:    base,
		client:     client,
		now:        now,
		platform:   platform,
		assetHosts: allowed,
		cache:      make(map[Engine]releaseCache),
	}
	client.CheckRedirect = chainRedirectPolicy(client.CheckRedirect, checker.checkRedirect)
	return checker, nil
}

// Check returns the stable release status for engine compared with current.
// current must be the version the caller actually runs (xray-core's version API
// value, or the sing-box binary's version) and may include a leading "v".
func (c *Checker) Check(ctx context.Context, engine Engine, current string) Status {
	now := c.now().UTC()
	status := Status{Engine: engine, Current: current, CheckedAt: now}
	if !engine.Valid() {
		status.Err = fmt.Errorf("%w: unknown engine %q", ErrInvalidInput, engine)
		return status
	}
	if strings.TrimSpace(current) == "" {
		status.Err = fmt.Errorf("%w: current version is required", ErrInvalidInput)
		return status
	}
	if _, err := normalizeVersion(engine, current); err != nil {
		status.Err = fmt.Errorf("current version: %w", err)
		return status
	}

	ctx, cancel := context.WithTimeout(ctx, DefaultCheckTimeout)
	defer cancel()
	release, notModified, err := c.latestStable(ctx, engine)
	if err != nil {
		status.Err = err
		return status
	}
	status.NotModified = notModified
	status.Release = release
	status.Latest = release.Version

	asset, err := SelectAsset(release, platformForEngine(c.platform, engine))
	if err != nil {
		status.Err = err
		return status
	}
	status.Asset = asset

	cmp, err := CompareVersions(engine, current, release.Version)
	if err != nil {
		status.Err = err
		return status
	}
	status.UpdateAvailable = cmp < 0
	return status
}

// CheckAll checks both engines in a stable order.
func (c *Checker) CheckAll(ctx context.Context, current map[Engine]string) []Status {
	engines := []Engine{EngineXray, EngineSingBox}
	out := make([]Status, 0, len(engines))
	for _, engine := range engines {
		out = append(out, c.Check(ctx, engine, current[engine]))
	}
	return out
}

func (c *Checker) latestStable(ctx context.Context, engine Engine) (Release, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	cached, hasCache := c.cache[engine]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.latestReleaseURL(engine), nil)
	if err != nil {
		return Release{}, false, fmt.Errorf("build release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "RouteLatch-update/1")
	if hasCache && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Release{}, false, fmt.Errorf("release check failed: %w", ctx.Err())
		}
		return Release{}, false, fmt.Errorf("release check failed: %w", unwrapURLError(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxReleaseJSONBytes+1))
	if err != nil {
		return Release{}, false, fmt.Errorf("read release response: %w", err)
	}
	if len(body) > MaxReleaseJSONBytes {
		return Release{}, false, fmt.Errorf("%w: release JSON exceeds %d bytes", ErrResponseTooLarge, MaxReleaseJSONBytes)
	}
	if resp.StatusCode == http.StatusNotModified {
		if !hasCache {
			return Release{}, false, errors.New("release check returned 304 without a cached response")
		}
		return cached.release, true, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Release{}, false, classifyHTTPError(resp, body, c.now())
	}

	var release Release
	if err := json.Unmarshal(body, &release); err != nil {
		return Release{}, false, fmt.Errorf("decode release response: %w", err)
	}
	stable, err := stableRelease(engine, release)
	if err != nil {
		return Release{}, false, err
	}
	cache := releaseCache{etag: resp.Header.Get("ETag"), release: stable}
	c.cache[engine] = cache
	return stable, false, nil
}

func (c *Checker) checkRedirect(req *http.Request, via []*http.Request) error {
	if err := redirectHopLimit(req, via); err != nil {
		return err
	}
	return validateAllowedURL(req.URL, c.assetHosts)
}

func (c *Checker) latestReleaseURL(engine Engine) string {
	owner, repo, _ := engine.repository()
	return fmt.Sprintf("%s/repos/%s/%s/releases/latest", c.baseURL, owner, repo)
}

// stableRelease validates the single release returned by /releases/latest.
// GitHub already excludes drafts and prereleases there, but the flags and tag
// are rechecked locally so a provider change cannot feed install a prerelease.
func stableRelease(engine Engine, release Release) (Release, error) {
	if !release.Stable() {
		return Release{}, fmt.Errorf("%w: %s is a draft or prerelease", ErrNoStableRelease, sanitizeText(release.Tag))
	}
	version, err := normalizeVersion(engine, release.Tag)
	if err != nil {
		return Release{}, fmt.Errorf("release tag: %w", err)
	}
	if isPrereleaseVersion(engine, version) {
		return Release{}, fmt.Errorf("%w: %s is a prerelease", ErrNoStableRelease, sanitizeText(release.Tag))
	}
	release.Engine = engine
	release.Version = version
	return release, nil
}

func classifyHTTPError(resp *http.Response, body []byte, now time.Time) error {
	message := strings.ToLower(string(body))
	remaining := resp.Header.Get("X-RateLimit-Remaining")
	rateLimited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden &&
			(remaining == "0" || strings.Contains(message, "rate limit")))
	if !rateLimited {
		return &HTTPStatusError{StatusCode: resp.StatusCode, URL: sanitizeOrigin(resp.Request.URL), Status: sanitizeText(resp.Status)}
	}
	rateErr := &RateLimitError{StatusCode: resp.StatusCode}
	if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
		if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil {
			rateErr.Reset = time.Unix(seconds, 0).UTC()
		}
	}
	if retry := resp.Header.Get("Retry-After"); retry != "" {
		if seconds, err := strconv.Atoi(retry); err == nil && seconds >= 0 {
			rateErr.RetryAfter = time.Duration(seconds) * time.Second
		} else if at, err := http.ParseTime(retry); err == nil {
			if d := at.Sub(now); d > 0 {
				rateErr.RetryAfter = d
			}
		}
	}
	return rateErr
}

// directTransport never inherits HTTP(S)_PROXY/ALL_PROXY and pins a modern TLS
// floor. headerTimeout bounds the wait for response headers.
func directTransport(headerTimeout time.Duration) *http.Transport {
	return directTransportWith(nil, headerTimeout)
}

func directTransportWith(dial func(ctx context.Context, network, address string) (net.Conn, error), headerTimeout time.Duration) *http.Transport {
	if dial == nil {
		dial = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dial,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: headerTimeout,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
