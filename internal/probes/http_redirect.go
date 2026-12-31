package probes

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"

	"routelatch/internal/contract"
	"routelatch/internal/routing"
)

const (
	// maxHTTPProbeRedirects bounds the D85/D86 redirect chain the same way D82
	// bounds DoH redirects: one initial request plus at most three hops.
	maxHTTPProbeRedirects = 3
	maxHTTPProbePathBytes = 2048
	maxHTTPProbeHeaders   = 64
	maxHTTPProbeHeaderSum = 8192
)

func isHTTPRedirectStatus(code int) bool {
	switch code {
	case 301, 302, 303, 307, 308:
		return true
	default:
		return false
	}
}

// readHTTPLocationHeaders reads a final redirect response's header block and
// keeps only the Location values. Every other header is discarded in place.
func readHTTPLocationHeaders(br *bufio.Reader) ([]string, error) {
	var locations []string
	bytes := 0
	for lines := 0; lines < maxHTTPProbeHeaders; lines++ {
		line, err := br.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				return nil, fmt.Errorf("%w: HTTP response header line is oversized", errInvalidHTTPResponse)
			}
			return nil, err
		}
		bytes += len(line)
		if bytes > maxHTTPProbeHeaderSum {
			return nil, fmt.Errorf("%w: HTTP response headers are oversized", errInvalidHTTPResponse)
		}
		if len(line) == 1 && line[0] == '\n' ||
			len(line) == 2 && line[0] == '\r' && line[1] == '\n' {
			return locations, nil
		}
		text := strings.TrimRight(string(line), "\r\n")
		if text == "" || text[0] == ' ' || text[0] == '\t' {
			return nil, fmt.Errorf("%w: invalid HTTP response header", errInvalidHTTPResponse)
		}
		name, value, ok := strings.Cut(text, ":")
		if !ok || !validHTTPHeaderName(name) {
			return nil, fmt.Errorf("%w: invalid HTTP response header", errInvalidHTTPResponse)
		}
		if strings.EqualFold(name, "Location") {
			locations = append(locations, value)
		}
	}
	return nil, fmt.Errorf("%w: too many HTTP response headers", errInvalidHTTPResponse)
}

func validHTTPHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c <= 0x20 || c >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", rune(c)) {
			return false
		}
	}
	return true
}

// validProbeLocationText mirrors the D82 Location text screening: only visible
// non-space text without query, fragment or backslash is considered.
func validProbeLocationText(raw string) bool {
	if raw == "" {
		return false
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return !strings.ContainsAny(raw, "?#\\")
}

func validProbeRequestPath(path string) bool {
	if !strings.HasPrefix(path, "/") || len(path) > maxHTTPProbePathBytes {
		return false
	}
	for _, r := range path {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) || r == '\\' {
			return false
		}
	}
	return true
}

func httpProbeVisitKey(dst contract.Destination, path string) string {
	return "https://" + dst.Host + path
}

// nextHTTPRedirect validates one redirect response and resolves the next
// destination/path. It requires exactly one Location, HTTPS on port 443, a
// normalized public hostname, no userinfo/query/fragment, an eligible target
// (the callback re-applies D85/D86 policy), and no loop or fourth hop. The URL
// and Location never leave this function.
func (e *Engine) nextHTTPRedirect(ctx context.Context, current contract.Destination, currentPath string, locations []string, redirects int, visited map[string]struct{}) (contract.Destination, string, bool) {
	if redirects >= maxHTTPProbeRedirects || len(locations) != 1 {
		return contract.Destination{}, "", false
	}
	raw := strings.Trim(locations[0], " \t")
	if !validProbeLocationText(raw) {
		return contract.Destination{}, "", false
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return contract.Destination{}, "", false
	}
	// Keep the literal lowercase https prefix requirement before resolving a
	// potentially relative reference; scheme-relative references inherit https.
	if ref.Scheme != "" && !strings.HasPrefix(raw, "https://") {
		return contract.Destination{}, "", false
	}
	base, err := url.Parse("https://" + current.Host + currentPath)
	if err != nil {
		return contract.Destination{}, "", false
	}
	resolved := base.ResolveReference(ref)
	if resolved.Scheme != "https" || resolved.Opaque != "" || resolved.User != nil ||
		resolved.Host == "" || resolved.RawQuery != "" || resolved.ForceQuery ||
		resolved.Fragment != "" || resolved.RawFragment != "" {
		return contract.Destination{}, "", false
	}
	if port := resolved.Port(); port != "" && port != "443" {
		return contract.Destination{}, "", false
	}
	host := resolved.Hostname()
	if host == "" {
		return contract.Destination{}, "", false
	}
	normalized, err := routing.NormalizeDestination(host + ":443")
	if err != nil || normalized.Kind != contract.DestDomain || normalized.Port != 443 || normalized.Host == "" ||
		!strings.Contains(normalized.Host, ".") || normalized.Host == "localhost" ||
		strings.HasSuffix(normalized.Host, ".localhost") {
		return contract.Destination{}, "", false
	}
	path := resolved.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !validProbeRequestPath(path) {
		return contract.Destination{}, "", false
	}
	if e.opts.HTTPRedirectAllowed == nil || !e.opts.HTTPRedirectAllowed(ctx, normalized) {
		return contract.Destination{}, "", false
	}
	if _, seen := visited[httpProbeVisitKey(normalized, path)]; seen {
		return contract.Destination{}, "", false
	}
	return normalized, path, true
}
