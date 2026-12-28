package contract

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"time"
)

// TunState is the TUN layer's lifecycle state. It is independent of Mode:
// TUN is an overlay on targeted|all-proxy|all-direct, never a fifth mode
// (docs/contracts.md §10.1).
type TunState string

const (
	TunOff         TunState = "off"
	TunStarting    TunState = "starting"
	TunOn          TunState = "on"
	TunStopping    TunState = "stopping"
	TunStateError  TunState = "error"
	TunUnavailable TunState = "unavailable"
)

// TunHelper is what the engine can tell about the installed privileged helper.
type TunHelper string

const (
	TunHelperInstalled    TunHelper = "installed"
	TunHelperMissing      TunHelper = "missing"
	TunHelperIncompatible TunHelper = "incompatible"
)

// TunDNSMode is the real known DNS path reported by status.tun.dns: direct,
// pool or unavailable. It mirrors status.dns.actual (docs/contracts.md §12.5,
// D80 decision 10); an unknown or absent value is never normalized to direct.
type TunDNSMode string

const (
	TunDNSDirect      TunDNSMode = "direct"
	TunDNSPool        TunDNSMode = "pool"
	TunDNSUnavailable TunDNSMode = "unavailable"
)

// Valid reports whether m is one of the documented actual DNS paths.
func (m TunDNSMode) Valid() bool {
	switch m {
	case TunDNSDirect, TunDNSPool, TunDNSUnavailable:
		return true
	default:
		return false
	}
}

// ParseTunDNSMode resolves a runtime or status value. Unknown or empty input
// becomes unavailable, never direct: absence of proof is not a direct path.
func ParseTunDNSMode(raw string) (TunDNSMode, bool) {
	switch TunDNSMode(raw) {
	case TunDNSDirect:
		return TunDNSDirect, true
	case TunDNSPool:
		return TunDNSPool, true
	case TunDNSUnavailable:
		return TunDNSUnavailable, true
	default:
		return TunDNSUnavailable, false
	}
}

// TunDNSModeForActual mirrors status.dns.actual into status.tun.dns. Any
// unknown actual value becomes unavailable, never direct.
func TunDNSModeForActual(actual DNSActual) TunDNSMode {
	switch actual {
	case DNSActualDirect:
		return TunDNSDirect
	case DNSActualPool:
		return TunDNSPool
	default:
		return TunDNSUnavailable
	}
}

// NormalizeTunDNSMode pins a runtime value to direct|pool|unavailable.
func NormalizeTunDNSMode(mode TunDNSMode) TunDNSMode {
	if mode.Valid() {
		return mode
	}
	return TunDNSUnavailable
}

// TunUDPMode is the known non-DNS UDP path reported by status. It is always
// derived from the route the service actually installed, never from the
// configured udp_mode, and it is the real path even when that differs from the
// wish (docs/contracts.md §11.2).
type TunUDPMode string

const (
	TunUDPDirect  TunUDPMode = "direct"
	TunUDPProxied TunUDPMode = "proxied"
	TunUDPBlocked TunUDPMode = "blocked"
)

// TunUDPPathForRoute maps the raw service route onto the status path. Unknown
// is pathless and therefore blocked: absence of proof is never reported as a
// working path.
func TunUDPPathForRoute(route TunUDPRoute) TunUDPMode {
	switch route {
	case TunUDPRouteDirect:
		return TunUDPDirect
	case TunUDPRouteProxied:
		return TunUDPProxied
	default:
		return TunUDPBlocked
	}
}

// TunReason is a stable, destination-free reason safe to show in status and
// error details. It is not an ErrorKind: TUN operations reuse the frozen
// ErrorKind set and map these reasons into its detail (docs/contracts.md §10.3).
type TunReason string

const (
	TunReasonHelperUnavailable   TunReason = "tun_helper_unavailable"
	TunReasonPlatformUnsupported TunReason = "tun_platform_unsupported"
	TunReasonConflict            TunReason = "tun_conflict"
	TunReasonServiceUnavailable  TunReason = "tun_service_unavailable"
	// TunReasonSidecarLoopRisk is a safe reason for excluding a hysteria2 exit
	// when its sidecar cannot bind to the physical interface under TUN, and for
	// refusing coverage when the configured sidecar runtime cannot express that
	// binding at all (docs/contracts.md §10.6). It never implies coverage on.
	TunReasonSidecarLoopRisk TunReason = "sidecar_loop_risk"
	// TunReasonExternalLoopRisk is the matching reason for the external Xray
	// process: coverage stays off unless its outbounds can bind to the physical
	// interface and cannot loop through TUN.
	TunReasonExternalLoopRisk TunReason = "external_loop_risk"
)

// TunUDPRoute is the real UDP path the TUN service has applied, not the path
// the configured udp_mode wishes for. It is destination-free
// (docs/contracts.md §11.2, §11.4).
type TunUDPRoute string

const (
	TunUDPRouteDirect  TunUDPRoute = "direct"
	TunUDPRouteProxied TunUDPRoute = "proxied"
	TunUDPRouteBlocked TunUDPRoute = "blocked"
	// TunUDPRouteUnknown is the conservative value when no route is applied
	// (TUN off, helper unavailable). It always maps to status udp=blocked.
	TunUDPRouteUnknown TunUDPRoute = "unknown"
)

// TunUDPState says whether the applied UDP route matches the configured mode.
type TunUDPState string

const (
	TunUDPStateApplied  TunUDPState = "applied"
	TunUDPStateApplying TunUDPState = "applying"
	TunUDPStateMismatch TunUDPState = "mismatch"
)

// TunUDPLast is the last applied UDP route plus the total switch count since
// the first start recorded in the lease. The lease persists it across service
// restarts in the same boot (docs/contracts.md §11.2).
type TunUDPLast struct {
	Route    TunUDPRoute `json:"route"`
	Since    time.Time   `json:"since,omitzero"`
	Switches uint64      `json:"switches"`
}

// TunEngineDown is one recorded engine-down episode of the TUN UDP path. The
// route is the path the service used for the whole window (direct for
// on-fallback, blocked for on-block); Count is the cumulative episode count
// across every mode. It carries no destination (docs/contracts.md §11.2,
// §11.9 row 20).
type TunEngineDown struct {
	Since time.Time   `json:"since"`
	Until time.Time   `json:"until,omitzero"`
	Route TunUDPRoute `json:"route"`
	Count uint64      `json:"count"`
}

// Active reports whether the episode has not closed, so the path it describes
// is the one currently in use.
func (w TunEngineDown) Active() bool { return w.Until.IsZero() }

// TunUDPView is the TUN service's current UDP route state. It travels only on
// the private service socket and is stored in the lease; the management layer
// promotes it into the public status.tun fields (docs/contracts.md §11.2).
type TunUDPView struct {
	Mode         UDPMode        `json:"udp_mode"`
	Route        TunUDPRoute    `json:"udp_applied_route"`
	State        TunUDPState    `json:"udp_state"`
	Last         TunUDPLast     `json:"udp_last"`
	EngineDown   *TunEngineDown `json:"engine_down,omitempty"`
	FlushedFlows uint64         `json:"flushed_flows"`
	// BlockedEngineDown is the TUN-owned datagram drop total while the UDP
	// route is the engine-down blackhole. It is in-memory and resets with the
	// service (docs/contracts.md §11.2).
	BlockedEngineDown uint64 `json:"blocked_engine_down"`
	// DroppedCaps is the TUN-owned datagram drop total for the UDP caps
	// (per-flow queue depth and the source-flow limit). It makes a bounded
	// overflow visible instead of a silent drop (§11.8, §11.9 row 11).
	DroppedCaps uint64 `json:"dropped_caps"`
}

// TunUDPRouteForMode is the single mode-to-route mapping used by rule
// generation and status. Invalid modes resolve to blocked, never direct
// (docs/contracts.md §11.1).
func TunUDPRouteForMode(mode UDPMode) TunUDPRoute {
	switch mode {
	case UDPModeOff:
		return TunUDPRouteDirect
	case UDPModeOnBlock, UDPModeOnFallback:
		return TunUDPRouteProxied
	default:
		return TunUDPRouteBlocked
	}
}

// TunConfigurer is the optional live configure capability of a TUN runtime. A
// runtime that does not implement it (an older helper/client) must make
// `config set udp_mode` fail with unsupported instead of accepting a value the
// TUN route cannot honour (docs/contracts.md §11.2, R-38).
type TunConfigurer interface {
	Configure(ctx context.Context, mode UDPMode) (TunUDPView, error)
}

// TunHelperCapability identifies the control/lease contract a TUN helper
// advertises. A helper that predates DNS-through-pool omits it; absence is
// never proof of support and pool DNS must fail closed as
// dns_pool_unsupported instead of assuming a direct path (docs/contracts.md
// §12.3.9, §12.8).
type TunHelperCapability string

const (
	// TunHelperCapabilityNone is the zero value: a phase-one helper or an
	// unproven response without DNS-through-pool control/lease support.
	TunHelperCapabilityNone TunHelperCapability = ""
	// TunHelperCapabilityDNSV1 accepts validated loopback DNS mode/target on
	// enable/configure, keeps the fixed direct and relay outbounds, binds the
	// relay for the core lifetime, and persists the validated lease fields.
	TunHelperCapabilityDNSV1 TunHelperCapability = "dns-v1"
)

// SupportsDNSThroughPool reports whether the helper explicitly advertised the
// DNS-through-pool control/lease contract.
func (c TunHelperCapability) SupportsDNSThroughPool() bool {
	return c == TunHelperCapabilityDNSV1
}

// TunDNSSettings is the engine-supplied DNS-through-pool control input for
// tun.enable/tun.configure. It carries only a direct|pool mode and the engine
// forwarder's loopback "ip:port" target; it never carries a resolver URL,
// pool, exit or destination policy (docs/contracts.md §12.1, §12.3.2). A nil
// *TunDNSSettings in a DNS-aware call means "omit the DNS fields" for old
// helper phase-one compatibility (§12.8).
type TunDNSSettings struct {
	Mode   DNSMode `json:"dns_mode,omitempty"`
	Target string  `json:"dns_target,omitempty"`
}

// Valid reports whether s is a documented DNS control input: direct|pool mode,
// and a loopback target whenever one is present (required for pool).
func (s TunDNSSettings) Valid() bool {
	if !s.Mode.Valid() {
		return false
	}
	if s.Target == "" {
		return s.Mode == DNSModeDirect
	}
	normalized, ok := NormalizeLoopbackTarget(s.Target)
	return ok && normalized == s.Target
}

// TunDNSControl is the optional helper capability that accepts validated
// DNS-through-pool fields on enable and live configure. A runtime that does
// not implement it is a legacy phase-one helper: control must omit DNS fields
// for it and refuse to claim pool DNS with dns_pool_unsupported (§12.8).
type TunDNSControl interface {
	EnableWithDNS(ctx context.Context, dns *TunDNSSettings) error
	ConfigureWithDNS(ctx context.Context, mode UDPMode, dns *TunDNSSettings) (TunUDPView, error)
}

// NormalizeLoopbackTarget validates a loopback-only "ip:port" listener target
// (IPv4 127.0.0.0/8 or IPv6 ::1, port 1..65535) and returns the canonical
// form. It is shared by the TUN control/lease and engine forwarder/relay
// seams; a hostname, zone, non-loopback address, empty/missing port or
// IPv4-mapped form is rejected (docs/contracts.md §12.1–12.2).
func NormalizeLoopbackTarget(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	host, portText, err := net.SplitHostPort(raw)
	if err != nil {
		return "", false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.IsValid() || addr.Is4In6() || addr.Zone() != "" || !addr.IsLoopback() {
		return "", false
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return "", false
	}
	return net.JoinHostPort(addr.String(), strconv.FormatUint(port, 10)), true
}

// TunReasons returns the stable reasons allowed in TunStatus.LastError and in
// error.detail.reason. Warning identifiers have their own TunWarning type; a
// new reason must be added here in the same change (docs/contracts.md §10.2–10.3).
func TunReasons() []TunReason {
	return []TunReason{
		TunReasonHelperUnavailable,
		TunReasonPlatformUnsupported,
		TunReasonConflict,
		TunReasonServiceUnavailable,
		TunReasonSidecarLoopRisk,
		TunReasonExternalLoopRisk,
	}
}

// TunWarning values are the stable warning identifiers a TUN-aware status
// reports (docs/contracts.md §10.2). They carry no destination.
type TunWarning string

const (
	TunWarningDNSDirect           TunWarning = "tun_dns_direct"
	TunWarningUDPBlocked          TunWarning = "tun_udp_blocked"
	TunWarningHelperMissing       TunWarning = "tun_helper_missing"
	TunWarningServiceUnavailable  TunWarning = "tun_service_unavailable"
	TunWarningDomainUnavailable   TunWarning = "tun_domain_unavailable"
	TunWarningDesktopProxyOverlap TunWarning = "tun_desktop_proxy_overlap"
	TunWarningAllDirect           TunWarning = "tun_all_direct"
	TunWarningConflict            TunWarning = "tun_conflict"
)

// TunStatus is the additive `status.tun` object. Desired is the persisted user
// preference (Config.TunEnabled), not proof that TUN is active. The object
// contains no destination, domain, interface address or flow history (D21).
type TunStatus struct {
	Desired   bool       `json:"desired"`
	State     TunState   `json:"state"`
	Interface string     `json:"interface"`
	Since     time.Time  `json:"since,omitzero"`
	DNS       TunDNSMode `json:"dns"`
	// UDP is the real, known non-DNS path (direct|proxied|blocked). It is
	// blocked only when no raw route is known; it is never derived
	// optimistically from config (docs/contracts.md §11.2).
	UDP TunUDPMode `json:"udp"`
	// UDPMode is the configured preference (the wish), while UDPDesired is the
	// route that preference expects and UDPState says whether the known route
	// matches it.
	UDPMode         UDPMode     `json:"udp_mode"`
	UDPDesired      TunUDPRoute `json:"udp_desired"`
	UDPState        TunUDPState `json:"udp_state"`
	UDPAppliedRoute TunUDPRoute `json:"udp_applied_route"`
	// UDPLast is the last applied route and the total switch count since the
	// first start recorded in the lease (docs/contracts.md §11.2).
	UDPLast TunUDPLast `json:"udp_last"`
	// EngineDown is the most recent engine-down window (active or closed). It
	// is rebuilt from the lease so status keeps the recent window after an
	// engine or service restart.
	EngineDown *TunEngineDown `json:"engine_down,omitempty"`
	IPv6       bool           `json:"ipv6"`
	Helper     TunHelper      `json:"helper"`
	// LastError is one of the stable TunReason values. It is omitted when the
	// last operation left no error.
	LastError TunReason `json:"last_error,omitempty"`
	// Detail is a short, fixed explanation. It must never contain a
	// destination, domain, URL or credential.
	Detail string `json:"detail,omitempty"`
	// SocksAddress is the loopback SOCKS target the running service is
	// configured to hand captured TCP to. It is a loopback IP literal, never a
	// destination, and stays out of public status JSON (it travels only on the
	// private service socket) so D21's status surface is unchanged. The engine
	// uses it only to detect a stale target after the listener changes
	// (docs/contracts.md §10.6).
	SocksAddress string `json:"-"`
	// UDPView is the service's current route state carried on the private
	// socket during R16-J-3. It is not public status JSON; R16-J-4 promotes
	// these values into the documented status.tun fields (docs/contracts.md
	// §11.2).
	UDPView *TunUDPView `json:"-"`
	// DNSCapability is the helper's advertised DNS control/lease contract. It
	// travels only on the private service socket and is never public status
	// JSON; empty means a legacy helper or unproven support (§12.8).
	DNSCapability TunHelperCapability `json:"-"`
}

// TunError is a safe, typed failure returned by a TunRuntime. Kind stays inside
// the frozen ErrorKind set; Reason is one of the stable TunReason values.
// Message is ignored by the management layer, which uses fixed text per reason,
// so an implementation defect cannot leak a destination through an envelope.
type TunError struct {
	Kind    ErrorKind
	Reason  TunReason
	Message string
	Err     error
}

func (e *TunError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return string(e.Reason)
}

func (e *TunError) Unwrap() error { return e.Err }

// TunDNSHint is one short-lived, in-memory observed IP-to-domain hint. It is
// private to the TUN application surface and is never part of public status.
type TunDNSHint struct {
	Addr      string    `json:"addr"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expires_at"`
}

// TunDNSHintSource is the optional capability for reading passive DNS hints
// from a running TUN runtime over its private socket.
type TunDNSHintSource interface {
	DNSHints(context.Context) ([]TunDNSHint, error)
}

// TunRuntime is the narrow seam between the management service and the TUN
// helper. R16-C supplies the service/client and R16-D wires it into the engine;
// the management service keeps this data model and its operations usable
// without one. Implementations must be idempotent: Enable while on and Disable
// while off succeed without changing policy. Status may leave Desired zero; the
// service fills it from config.
type TunRuntime interface {
	Status(context.Context) (TunStatus, error)
	Enable(context.Context) error
	Disable(context.Context) error
}
