package update

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func newAssetHosts(hosts []string) (map[string]struct{}, error) {
	allowed := make(map[string]struct{}, len(hosts))
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" || strings.ContainsAny(host, "*/\\") {
			return nil, fmt.Errorf("%w: invalid asset host %q", ErrInvalidInput, sanitizeText(host))
		}
		allowed[host] = struct{}{}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("%w: asset host allowlist is empty", ErrInvalidInput)
	}
	return allowed, nil
}

func validateAllowedURL(u *url.URL, allowed map[string]struct{}) error {
	if u == nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: asset URL must be an absolute URL without credentials", ErrInvalidInput)
	}
	loopback := isLoopbackHost(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return fmt.Errorf("%w: asset URL must use https", ErrInvalidInput)
	}
	if _, ok := allowed[strings.ToLower(u.Hostname())]; !ok {
		return fmt.Errorf("%w: asset host %q is not allowed", ErrInvalidInput, sanitizeText(u.Hostname()))
	}
	return nil
}

func redirectHopLimit(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("redirect chain exceeded %d hops", maxRedirects)
	}
	return nil
}

// chainRedirectPolicy keeps a caller-supplied CheckRedirect and applies the
// package's own checks after it, so a caller's stricter policy is preserved.
func chainRedirectPolicy(previous, enforce func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	if previous == nil {
		return enforce
	}
	return func(req *http.Request, via []*http.Request) error {
		if err := previous(req, via); err != nil {
			return err
		}
		return enforce(req, via)
	}
}

// unwrapURLError drops net/http's wrapper, which repeats the full request URL
// (including redirect targets and their signed query) in its message.
func unwrapURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err
	}
	return err
}

func sanitizeOrigin(u *url.URL) string {
	if u == nil {
		return ""
	}
	return sanitizeText(u.Scheme + "://" + u.Host)
}
