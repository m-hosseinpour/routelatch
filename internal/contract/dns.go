package contract

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// DNS-through-pool contract vocabulary (D80, docs/contracts.md §12). It is
// independent of the routing Mode and of udp_mode; the persisted wish lives in
// Config, the real path in status.dns, and status.tun.dns mirrors it.
const (
	// DefaultDNSResolverPath is the DoH POST path used when the configured
	// resolver path is empty or "/".
	DefaultDNSResolverPath = "/dns-query"
	// DefaultDNSResolverPort is the DoH port used when the URL omits one.
	DefaultDNSResolverPort uint16 = 443
)

// ErrDNSResolverInvalid is the fixed validation error for a resolver URL
// outside §12.2. It never echoes the rejected URL, query string or text.
var ErrDNSResolverInvalid = errors.New("dns_resolver must be an https IP-literal DoH URL")

// DNSMode is the desired DNS path (status.dns.desired and the TUN control
// dns_mode input): direct|pool. It is not a Mode and not a udp_mode value.
type DNSMode string

const (
	DNSModeDirect DNSMode = "direct"
	DNSModePool   DNSMode = "pool"
)

// DNSModes returns the accepted values in documentation order.
func DNSModes() []DNSMode {
	return []DNSMode{DNSModeDirect, DNSModePool}
}

// Valid reports whether m is one of the documented desired values.
func (m DNSMode) Valid() bool {
	switch m {
	case DNSModeDirect, DNSModePool:
		return true
	default:
		return false
	}
}

// ParseDNSMode resolves a control or status value. The second result is false
// for empty or unknown input; the returned mode is then direct so an invalid
// value can never claim a pool path.
func ParseDNSMode(raw string) (DNSMode, bool) {
	switch DNSMode(raw) {
	case DNSModePool:
		return DNSModePool, true
	case DNSModeDirect:
		return DNSModeDirect, true
	default:
		return DNSModeDirect, false
	}
}

// DNSActual is the real known DNS path reported by status.dns.actual and
// mirrored into status.tun.dns: direct|pool|unavailable. Unknown is never
// normalized to direct (docs/contracts.md §12.5, D80 decision 10).
type DNSActual string

const (
	DNSActualDirect      DNSActual = "direct"
	DNSActualPool        DNSActual = "pool"
	DNSActualUnavailable DNSActual = "unavailable"
)

// DNSActuals returns the accepted actual values in documentation order.
func DNSActuals() []DNSActual {
	return []DNSActual{DNSActualDirect, DNSActualPool, DNSActualUnavailable}
}

// Valid reports whether a is one of the documented actual values.
func (a DNSActual) Valid() bool {
	switch a {
	case DNSActualDirect, DNSActualPool, DNSActualUnavailable:
		return true
	default:
		return false
	}
}

// NormalizeDNSActual pins an actual path to the fixed vocabulary. An unknown
// value becomes unavailable, never direct, so a status normalizer cannot hide
// a failed switch as a working direct path.
func NormalizeDNSActual(a DNSActual) DNSActual {
	if a.Valid() {
		return a
	}
	return DNSActualUnavailable
}

// DNSState says whether the configured DNS wish matches the known path:
// off|applied|applying|mismatch|error.
type DNSState string

const (
	DNSStateOff      DNSState = "off"
	DNSStateApplied  DNSState = "applied"
	DNSStateApplying DNSState = "applying"
	DNSStateMismatch DNSState = "mismatch"
	DNSStateError    DNSState = "error"
)

// DNSStates returns the accepted state values in documentation order.
func DNSStates() []DNSState {
	return []DNSState{DNSStateOff, DNSStateApplied, DNSStateApplying, DNSStateMismatch, DNSStateError}
}

// Valid reports whether s is one of the documented state values.
func (s DNSState) Valid() bool {
	switch s {
	case DNSStateOff, DNSStateApplied, DNSStateApplying, DNSStateMismatch, DNSStateError:
		return true
	default:
		return false
	}
}

// DNSResolverState is the fixed classification of the configured resolver:
// configured|missing|invalid. It is never the resolver URL.
type DNSResolverState string

const (
	DNSResolverConfigured DNSResolverState = "configured"
	DNSResolverMissing    DNSResolverState = "missing"
	DNSResolverInvalid    DNSResolverState = "invalid"
)

// DNSResolverStates returns the accepted classification values in order.
func DNSResolverStates() []DNSResolverState {
	return []DNSResolverState{DNSResolverConfigured, DNSResolverMissing, DNSResolverInvalid}
}

// Valid reports whether s is one of the documented resolver states.
func (s DNSResolverState) Valid() bool {
	switch s {
	case DNSResolverConfigured, DNSResolverMissing, DNSResolverInvalid:
		return true
	default:
		return false
	}
}

// DNSResolverStateFor classifies a persisted or configured resolver without
// exposing its text. Empty is missing; a value rejected by ParseDNSResolver is
// invalid; anything else is configured.
func DNSResolverStateFor(raw string) DNSResolverState {
	if raw == "" {
		return DNSResolverMissing
	}
	if _, err := ParseDNSResolver(raw); err != nil {
		return DNSResolverInvalid
	}
	return DNSResolverConfigured
}

// DNSResolver is one parsed, validated, normalized IP-literal DoH resolver
// endpoint (docs/contracts.md §12.2). It never carries userinfo, a query
// string, a fragment, a hostname, a zone, a credential or a private-CA
// setting; TLS verification is always on for the caller's dialer.
type DNSResolver struct {
	// Addr is the normalized resolver IP. IPv4-mapped IPv6 is unmapped before
	// the forbidden-range rules are applied.
	Addr netip.Addr `json:"-"`
	// Port is the explicit port or DefaultDNSResolverPort when omitted.
	Port uint16 `json:"-"`
	// PortExplicit records whether the URL carried a port, so String preserves
	// the user's explicit choice.
	PortExplicit bool `json:"-"`
	// Path is the DoH POST path, defaulted to DefaultDNSResolverPath for an
	// empty or "/" path.
	Path string `json:"-"`
}

// Valid reports whether r is a normalized, allowed resolver endpoint.
func (r DNSResolver) Valid() bool {
	if !r.Addr.IsValid() || r.Addr.Zone() != "" || !validDNSResolverAddr(r.Addr) {
		return false
	}
	if r.Port == 0 || (!r.PortExplicit && r.Port != DefaultDNSResolverPort) {
		return false
	}
	if !validDNSResolverPath(r.Path) {
		return false
	}
	return true
}

// HostPort returns the canonical dial address for the resolver (IP literal and
// explicit or default port). It returns "" for an invalid value rather than
// substituting a port and masking the validation failure.
func (r DNSResolver) HostPort() string {
	if !r.Valid() {
		return ""
	}
	return net.JoinHostPort(r.Addr.String(), strconv.FormatUint(uint64(r.Port), 10))
}

// String reconstructs the normalized resolver URL. It returns "" for an
// invalid value and never includes a query, fragment, userinfo or credential.
func (r DNSResolver) String() string {
	if !r.Valid() {
		return ""
	}
	host := r.Addr.String()
	if r.Addr.Is6() {
		host = "[" + host + "]"
	}
	port := ""
	if r.PortExplicit {
		port = ":" + strconv.FormatUint(uint64(r.Port), 10)
	}
	return "https://" + host + port + r.Path
}

// ParseDNSResolver validates and normalizes an IP-literal DoH resolver URL
// according to §12.2:
//
//   - scheme exactly https and a literal https:// prefix;
//   - IPv4 or bracketed IPv6 literal host only (no hostname, no zone);
//   - optional port 1..65535;
//   - no userinfo, query string (even empty), fragment (even empty), or
//     backslash; path must start "/" and empty or "/" defaults to /dns-query;
//   - the address is unmapped/normalized before forbidden-range rules reject
//     loopback, link-local, unspecified (0.0.0.0/8 and ::), multicast and
//     reserved ranges.
//
// Every failure returns ErrDNSResolverInvalid (wrapped) without echoing the
// input, so a rejected credential or query cannot leak through an error.
func ParseDNSResolver(raw string) (DNSResolver, error) {
	if raw == "" {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	if !strings.HasPrefix(raw, "https://") {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
	}
	if strings.ContainsAny(raw, "?#\\") {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	u, err := url.Parse(raw)
	if err != nil {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	if u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Host == "" {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	host := u.Host
	var addr netip.Addr
	port := DefaultDNSResolverPort
	portExplicit := false
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end <= 1 {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		literal := host[1:end]
		rest := host[end+1:]
		if strings.Contains(literal, "%") || strings.ContainsAny(rest, "[]@%") {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		parsed, err := netip.ParseAddr(literal)
		if err != nil || !parsed.Is6() || parsed.Zone() != "" {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		addr = parsed
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return DNSResolver{}, ErrDNSResolverInvalid
			}
			port, portExplicit, err = parseDNSResolverPort(rest[1:])
			if err != nil {
				return DNSResolver{}, ErrDNSResolverInvalid
			}
		}
	} else {
		if strings.ContainsAny(host, "[]@%") || strings.Count(host, ":") > 1 {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		hostOnly := host
		if idx := strings.IndexByte(host, ':'); idx >= 0 {
			hostOnly = host[:idx]
			port, portExplicit, err = parseDNSResolverPort(host[idx+1:])
			if err != nil {
				return DNSResolver{}, ErrDNSResolverInvalid
			}
		}
		if hostOnly == "" {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		parsed, err := netip.ParseAddr(hostOnly)
		if err != nil || !parsed.Is4() || parsed.Zone() != "" {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
		addr = parsed
	}
	addr = addr.Unmap()
	if addr.Zone() != "" || !validDNSResolverAddr(addr) {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	path := u.EscapedPath()
	if path == "" || path == "/" {
		path = DefaultDNSResolverPath
	} else if !strings.HasPrefix(path, "/") {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	resolver := DNSResolver{Addr: addr, Port: port, PortExplicit: portExplicit, Path: path}
	if !resolver.Valid() {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	return resolver, nil
}

// ValidateDNSResolver reports whether raw is a valid IP-literal DoH resolver
// URL without exposing parsed values. Errors are the fixed, input-free
// ErrDNSResolverInvalid.
func ValidateDNSResolver(raw string) error {
	_, err := ParseDNSResolver(raw)
	return err
}

func parseDNSResolverPort(text string) (uint16, bool, error) {
	if text == "" {
		return 0, false, ErrDNSResolverInvalid
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0, false, ErrDNSResolverInvalid
		}
	}
	n, err := strconv.ParseUint(text, 10, 16)
	if err != nil || n == 0 {
		return 0, false, ErrDNSResolverInvalid
	}
	return uint16(n), true, nil
}

// dnsResolverSpecialUseIPv6 are non-global IANA special-purpose IPv6 ranges
// that netip.Addr.IsGlobalUnicast still reports as unicast. Documentation
// ranges (2001:db8::/32, 3fff::/20) and private ULA space remain accepted.
var dnsResolverSpecialUseIPv6 = []netip.Prefix{
	netip.MustParsePrefix("::/96"),          // IPv4-compatible (deprecated)
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 local-use prefix
	netip.MustParsePrefix("100::/64"),       // discard-only
	netip.MustParsePrefix("2001::/23"),      // IETF protocol assignments
	netip.MustParsePrefix("2002::/16"),      // 6to4 (deprecated)
	netip.MustParsePrefix("5f00::/16"),      // SRv6 SIDs
	netip.MustParsePrefix("fec0::/10"),      // site-local (deprecated)
}

func validDNSResolverAddr(addr netip.Addr) bool {
	if !addr.IsValid() || addr.Is4In6() || addr.Zone() != "" {
		return false
	}
	if addr.Is4() {
		b := addr.As4()
		switch {
		case b[0] == 0: // 0.0.0.0/8 unspecified
			return false
		case b[0] == 127: // loopback 127.0.0.0/8
			return false
		case b[0] == 169 && b[1] == 254: // link-local 169.254.0.0/16
			return false
		case b[0] >= 224: // multicast 224.0.0.0/4 and reserved 240.0.0.0/4
			return false
		}
		return true
	}
	if addr.IsUnspecified() || addr.IsLoopback() || addr.IsMulticast() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() {
		return false
	}
	if !addr.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range dnsResolverSpecialUseIPv6 {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func validDNSResolverPath(path string) bool {
	if path == "" || path == "/" || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#\\") {
		return false
	}
	for _, r := range path {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	for i := 0; i < len(path); i++ {
		if path[i] != '%' {
			continue
		}
		if i+2 >= len(path) || !isHexDigit(path[i+1]) || !isHexDigit(path[i+2]) {
			return false
		}
		i += 2
	}
	return true
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// DNSWarning is the fixed warning identifier vocabulary for DNS-through-pool
// (docs/contracts.md §12.5). Warnings are published only in top-level
// status.warnings; status.dns has no warnings field. Every value is a fixed
// identifier with no destination, URL, query or exit.
type DNSWarning string

const (
	DNSWarningPoolRequiresTun       DNSWarning = "dns_pool_requires_tun"
	DNSWarningPoolUnavailable       DNSWarning = "dns_pool_unavailable"
	DNSWarningPoolUnsupported       DNSWarning = "dns_pool_unsupported"
	DNSWarningResolverMissing       DNSWarning = "dns_resolver_missing"
	DNSWarningResolverInvalid       DNSWarning = "dns_resolver_invalid"
	DNSWarningResolverTLSInvalid    DNSWarning = "dns_resolver_tls_invalid"
	DNSWarningPoolUnapprovedVisible DNSWarning = "dns_pool_unapproved_visible"
	DNSWarningPoolAllDirect         DNSWarning = "dns_pool_all_direct"
	DNSWarningPoolModeMismatch      DNSWarning = "dns_pool_mode_mismatch"
)

// DNSReason is the fixed status.dns.last_error vocabulary; it is the same
// fixed identifier set as DNSWarning so no free-form text can enter status.
type DNSReason = DNSWarning

// DNSWarnings returns every documented DNS-through-pool warning identifier in
// documentation order.
func DNSWarnings() []DNSWarning {
	return []DNSWarning{
		DNSWarningPoolRequiresTun,
		DNSWarningPoolUnavailable,
		DNSWarningPoolUnsupported,
		DNSWarningResolverMissing,
		DNSWarningResolverInvalid,
		DNSWarningResolverTLSInvalid,
		DNSWarningPoolUnapprovedVisible,
		DNSWarningPoolAllDirect,
		DNSWarningPoolModeMismatch,
	}
}

// DNSReasons returns the allowed status.dns.last_error identifiers.
func DNSReasons() []DNSReason {
	return DNSWarnings()
}

// Valid reports whether w is one of the fixed DNS warning identifiers.
func (w DNSWarning) Valid() bool {
	for _, known := range DNSWarnings() {
		if w == known {
			return true
		}
	}
	return false
}

// SanitizeDNSWarning keeps only a fixed DNS identifier; any unknown value,
// including free text, a URL, query or destination, is dropped to "".
func SanitizeDNSWarning(w DNSWarning) DNSWarning {
	if w.Valid() {
		return w
	}
	return ""
}

// DNSStatus is the additive authoritative status.dns object (docs/contracts.md
// §12.5). It has no URL, query, destination, exit or warnings field; DNS
// warnings live only in top-level status.warnings. Resolver is a fixed enum
// classification, never the configured URL.
type DNSStatus struct {
	Desired   DNSMode          `json:"desired"`
	Actual    DNSActual        `json:"actual"`
	State     DNSState         `json:"state"`
	Resolver  DNSResolverState `json:"resolver"`
	Since     time.Time        `json:"since,omitzero"`
	LastError DNSReason        `json:"last_error,omitempty"`
}

// NormalizeDNSStatus pins status.dns to the fixed contract vocabulary so a
// defect cannot publish a URL, query, destination or free-form error through
// it. An unknown actual becomes unavailable, never direct.
func NormalizeDNSStatus(st DNSStatus) DNSStatus {
	if !st.Desired.Valid() {
		st.Desired = DNSModeDirect
	}
	st.Actual = NormalizeDNSActual(st.Actual)
	if !st.State.Valid() {
		st.State = DNSStateError
	}
	if !st.Resolver.Valid() {
		st.Resolver = DNSResolverMissing
	}
	st.LastError = SanitizeDNSWarning(st.LastError)
	return st
}

// Normalized returns NormalizeDNSStatus(st).
func (st DNSStatus) Normalized() DNSStatus {
	return NormalizeDNSStatus(st)
}
