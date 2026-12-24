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
// outside §12.2/§12.9.1. It never echoes the rejected URL, query string or text.
var ErrDNSResolverInvalid = errors.New("dns_resolver must be an https IP-literal or hostname DoH URL")

// ErrDNSResolverServerNameInvalid is the fixed validation error for an invalid
// optional server-name override or a non-empty override paired with a missing,
// invalid or hostname resolver. It never echoes the rejected value.
var ErrDNSResolverServerNameInvalid = errors.New("dns_resolver_server_name must be a DNS hostname used only with an IP-literal dns_resolver")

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

// DNSResolverStateFor classifies a persisted or configured resolver alone
// without exposing its text. Empty is missing; a value rejected by
// ParseDNSResolver is invalid; anything else is configured. Status derivation
// from a complete config pair uses DNSResolverStateForPair.
func DNSResolverStateFor(raw string) DNSResolverState {
	return DNSResolverStateForPair(raw, "")
}

// DNSResolverStateForPair classifies the complete resolver and optional
// server-name pair without exposing either value (docs/contracts.md §12.9.5).
// Missing is only an empty resolver with an empty server name; an invalid URL
// or override, or a non-empty override paired with a missing, invalid or
// hostname resolver, is invalid; a valid pair is configured.
func DNSResolverStateForPair(resolverURL, serverName string) DNSResolverState {
	if resolverURL == "" && serverName == "" {
		return DNSResolverMissing
	}
	if _, _, err := ValidateDNSResolverPair(resolverURL, serverName); err != nil {
		return DNSResolverInvalid
	}
	return DNSResolverConfigured
}

// DNSResolver is one parsed, validated, normalized DoH resolver endpoint
// (docs/contracts.md §12.2/§12.9.1): either a canonical IP literal or a
// lowercase ASCII DNS hostname, never both. It never carries userinfo, a query
// string, a fragment, a zone, a credential or a private-CA setting; TLS
// verification is always on for the caller's dialer.
type DNSResolver struct {
	// Addr is the normalized resolver IP. IPv4-mapped IPv6 is unmapped before
	// the forbidden-range rules are applied. It is invalid for a hostname.
	Addr netip.Addr `json:"-"`
	// Hostname is the canonical lowercase ASCII resolver hostname; empty for an
	// IP-literal resolver. Validation never resolves it locally.
	Hostname string `json:"-"`
	// Port is the explicit port or DefaultDNSResolverPort when omitted.
	Port uint16 `json:"-"`
	// PortExplicit records whether the URL carried a port, so String preserves
	// the user's explicit choice.
	PortExplicit bool `json:"-"`
	// Path is the canonical DoH POST path from CanonicalDNSResolverPath.
	Path string `json:"-"`
}

// Valid reports whether r is a normalized, allowed resolver endpoint.
func (r DNSResolver) Valid() bool {
	hasAddr := r.Addr.IsValid()
	hasHost := r.Hostname != ""
	if hasAddr == hasHost {
		return false
	}
	if hasAddr {
		if r.Addr.Is4In6() || r.Addr.Zone() != "" || !validDNSResolverAddr(r.Addr) {
			return false
		}
	} else {
		host, ok := parseDNSHostname(r.Hostname)
		if !ok || host != r.Hostname {
			return false
		}
	}
	if r.Port == 0 || (!r.PortExplicit && r.Port != DefaultDNSResolverPort) {
		return false
	}
	if !validDNSResolverPath(r.Path) {
		return false
	}
	if canonical, err := CanonicalDNSResolverPath(r.Path); err != nil || canonical != r.Path {
		return false
	}
	return true
}

// IsHostname reports whether the resolver host is a DNS hostname rather than
// an IP literal. It is used to choose DestDomain and TLS/authority behavior.
func (r DNSResolver) IsHostname() bool {
	return r.Hostname != ""
}

// HostPort returns the canonical dial address for the resolver (canonical IP
// literal or lowercase hostname and explicit or default port). It returns ""
// for an invalid value rather than substituting a port and masking the
// validation failure.
func (r DNSResolver) HostPort() string {
	if !r.Valid() {
		return ""
	}
	host := r.Hostname
	if host == "" {
		host = r.Addr.String()
	}
	return net.JoinHostPort(host, strconv.FormatUint(uint64(r.Port), 10))
}

// String reconstructs the normalized resolver URL. It returns "" for an
// invalid value and never includes a query, fragment, userinfo or credential.
func (r DNSResolver) String() string {
	if !r.Valid() {
		return ""
	}
	host := r.Hostname
	if host == "" {
		host = r.Addr.String()
		if r.Addr.Is6() {
			host = "[" + host + "]"
		}
	}
	port := ""
	if r.PortExplicit {
		port = ":" + strconv.FormatUint(uint64(r.Port), 10)
	}
	return "https://" + host + port + r.Path
}

// ParseDNSResolver validates and normalizes a DoH resolver URL according to
// §12.2/§12.9.1:
//
//   - scheme exactly https and a literal https:// prefix;
//   - IPv4 or bracketed IPv6 literal host, or an ASCII DNS hostname under the
//     §12.9.1 grammar, with no zone or percent-encoded host bytes;
//   - optional port 1..65535;
//   - no userinfo, query string (even empty), fragment (even empty), or
//     backslash; path must be empty or start "/", every % must start a valid
//     %XX escape, and the canonical §12.9.1 path rule is applied;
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
	hostname := ""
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
		if parsed, err := netip.ParseAddr(hostOnly); err == nil {
			if !parsed.Is4() || parsed.Zone() != "" {
				return DNSResolver{}, ErrDNSResolverInvalid
			}
			addr = parsed
		} else {
			canonical, ok := parseDNSHostname(hostOnly)
			if !ok {
				return DNSResolver{}, ErrDNSResolverInvalid
			}
			hostname = canonical
		}
	}
	if hostname == "" {
		addr = addr.Unmap()
		if addr.Zone() != "" || !validDNSResolverAddr(addr) {
			return DNSResolver{}, ErrDNSResolverInvalid
		}
	}
	path, err := CanonicalDNSResolverPath(u.EscapedPath())
	if err != nil {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	resolver := DNSResolver{Addr: addr, Hostname: hostname, Port: port, PortExplicit: portExplicit, Path: path}
	if !resolver.Valid() {
		return DNSResolver{}, ErrDNSResolverInvalid
	}
	return resolver, nil
}

// ValidateDNSResolver reports whether raw is a valid IP-literal or hostname
// DoH resolver URL without exposing parsed values. Errors are the fixed,
// input-free ErrDNSResolverInvalid.
func ValidateDNSResolver(raw string) error {
	_, err := ParseDNSResolver(raw)
	return err
}

// parseDNSHostname applies the exact §12.9.1 ASCII hostname grammar and
// returns the lowercase canonical form. It performs no IDNA/Unicode mapping,
// no DNS lookup and no public-suffix or numeric normalization.
func parseDNSHostname(raw string) (string, bool) {
	if raw == "" || len(raw) > 253 {
		return "", false
	}
	if strings.HasPrefix(raw, ".") || strings.HasSuffix(raw, ".") || strings.Contains(raw, "..") {
		return "", false
	}
	labels := strings.Split(raw, ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				return "", false
			}
		}
	}
	last := labels[len(labels)-1]
	allDigits := true
	for i := 0; i < len(last); i++ {
		if last[i] < '0' || last[i] > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return "", false
	}
	return strings.ToLower(raw), true
}

// ParseDNSResolverServerName validates and normalizes the optional
// dns_resolver_server_name override (docs/contracts.md §12.9.3). Empty is
// accepted as an explicit clear and returns "". Non-empty must be an ASCII
// DNS hostname under the same §12.9.1 grammar as a hostname resolver and is
// not an IP literal; it returns the lowercase canonical form. Errors are the
// fixed, input-free ErrDNSResolverServerNameInvalid.
func ParseDNSResolverServerName(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	canonical, ok := parseDNSHostname(raw)
	if !ok {
		return "", ErrDNSResolverServerNameInvalid
	}
	return canonical, nil
}

// ValidateDNSResolverServerName reports whether raw is an accepted optional
// server-name value without exposing it.
func ValidateDNSResolverServerName(raw string) error {
	_, err := ParseDNSResolverServerName(raw)
	return err
}

// ValidateDNSResolverPair validates a complete resolver URL and optional
// server-name override as one configuration pair. A non-empty override must
// be a valid hostname paired with a valid IP-literal resolver; it is rejected
// with ErrDNSResolverServerNameInvalid when the resolver is missing, invalid
// or a hostname. It returns the parsed resolver and canonical server name.
func ValidateDNSResolverPair(resolverURL, serverName string) (DNSResolver, string, error) {
	name, err := ParseDNSResolverServerName(serverName)
	if err != nil {
		return DNSResolver{}, "", err
	}
	resolver, err := ParseDNSResolver(resolverURL)
	if err != nil {
		if name != "" {
			return DNSResolver{}, "", ErrDNSResolverServerNameInvalid
		}
		return DNSResolver{}, "", err
	}
	if name != "" && resolver.IsHostname() {
		return DNSResolver{}, "", ErrDNSResolverServerNameInvalid
	}
	return resolver, name, nil
}

// ValidateDNSResolverUpdate validates a proposed resolver URL against the
// stored optional server-name override. Changing to a hostname URL while a
// non-empty override is stored is rejected with ErrDNSResolverServerNameInvalid;
// changing between IP-literal URLs keeps a valid override. It returns the
// parsed resolver and canonical server name to persist.
func ValidateDNSResolverUpdate(newResolverURL, storedServerName string) (DNSResolver, string, error) {
	name, err := ParseDNSResolverServerName(storedServerName)
	if err != nil {
		return DNSResolver{}, "", err
	}
	resolver, err := ParseDNSResolver(newResolverURL)
	if err != nil {
		return DNSResolver{}, "", err
	}
	if name != "" && resolver.IsHostname() {
		return DNSResolver{}, "", ErrDNSResolverServerNameInvalid
	}
	return resolver, name, nil
}

// CanonicalDNSResolverPath applies the single normative §12.9.1 canonical
// path rule to an escaped URL path. It works on the escaped path without
// percent-decoding: literal "." and ".." segments are removed per RFC 3986
// §5.2.4 (so %2e/%2f stay ordinary segment bytes), the hex digits of every
// %XX escape become uppercase without decoding or re-encoding, significant
// trailing slashes are preserved, and an empty or "/" result defaults to
// DefaultDNSResolverPath. It returns ErrDNSResolverInvalid for an invalid path
// and is idempotent on its own result.
func CanonicalDNSResolverPath(path string) (string, error) {
	if path == "" {
		return DefaultDNSResolverPath, nil
	}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#\\") {
		return "", ErrDNSResolverInvalid
	}
	for _, r := range path {
		if r <= 0x20 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrDNSResolverInvalid
		}
	}
	for i := 0; i < len(path); i++ {
		if path[i] != '%' {
			continue
		}
		if i+2 >= len(path) || !isHexDigit(path[i+1]) || !isHexDigit(path[i+2]) {
			return "", ErrDNSResolverInvalid
		}
		i += 2
	}
	normalized := uppercasePercentHex(path)
	removed := removeDotSegments(normalized)
	if removed == "" || removed == "/" {
		return DefaultDNSResolverPath, nil
	}
	if !validDNSResolverPath(removed) {
		return "", ErrDNSResolverInvalid
	}
	return removed, nil
}

func uppercasePercentHex(path string) string {
	var b strings.Builder
	b.Grow(len(path))
	for i := 0; i < len(path); i++ {
		if path[i] != '%' || i+2 >= len(path) {
			b.WriteByte(path[i])
			continue
		}
		b.WriteByte('%')
		b.WriteByte(upperHex(path[i+1]))
		b.WriteByte(upperHex(path[i+2]))
		i += 2
	}
	return b.String()
}

func upperHex(c byte) byte {
	if c >= 'a' && c <= 'f' {
		return c - 'a' + 'A'
	}
	return c
}

// removeDotSegments implements RFC 3986 §5.2.4 on a literal path. It only
// recognizes literal "." and ".." segments; percent-encoded dots/slashes are
// already ordinary bytes and are never decoded.
func removeDotSegments(input string) string {
	output := ""
	for input != "" {
		switch {
		case strings.HasPrefix(input, "../"):
			input = input[3:]
		case strings.HasPrefix(input, "./"):
			input = input[2:]
		case strings.HasPrefix(input, "/./"):
			input = "/" + input[3:]
		case input == "/.":
			input = "/"
		case strings.HasPrefix(input, "/../"):
			input = "/" + input[4:]
			output = removeLastPathSegment(output)
		case input == "/..":
			input = "/"
			output = removeLastPathSegment(output)
		case input == "." || input == "..":
			input = ""
		default:
			idx := 0
			if strings.HasPrefix(input, "/") {
				idx = 1
			}
			if next := strings.IndexByte(input[idx:], '/'); next >= 0 {
				idx += next
			} else {
				idx = len(input)
			}
			output += input[:idx]
			input = input[idx:]
		}
	}
	return output
}

func removeLastPathSegment(path string) string {
	if idx := strings.LastIndexByte(path, '/'); idx >= 0 {
		return path[:idx]
	}
	return ""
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
	DNSWarningPoolRequiresTun         DNSWarning = "dns_pool_requires_tun"
	DNSWarningPoolUnavailable         DNSWarning = "dns_pool_unavailable"
	DNSWarningPoolUnsupported         DNSWarning = "dns_pool_unsupported"
	DNSWarningResolverMissing         DNSWarning = "dns_resolver_missing"
	DNSWarningResolverInvalid         DNSWarning = "dns_resolver_invalid"
	DNSWarningResolverTLSInvalid      DNSWarning = "dns_resolver_tls_invalid"
	DNSWarningResolverRedirectInvalid DNSWarning = "dns_resolver_redirect_invalid"
	DNSWarningPoolUnapprovedVisible   DNSWarning = "dns_pool_unapproved_visible"
	DNSWarningPoolAllDirect           DNSWarning = "dns_pool_all_direct"
	DNSWarningPoolModeMismatch        DNSWarning = "dns_pool_mode_mismatch"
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
		DNSWarningResolverRedirectInvalid,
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
