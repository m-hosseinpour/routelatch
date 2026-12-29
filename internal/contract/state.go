package contract

import (
	"context"
	"time"
)

// SchemaVersion is the on-disk format version. It is independent of the
// application version and only moves with a migration (docs/contracts.md §4.5).
type SchemaVersion int

// SchemaVersionCurrent is the only version this build writes. Version 2 stores
// approved rules newest first; the store reverses a version-1 list once at load
// (docs/contracts.md §4.5). Version 3 removes the obsolete engine_external
// preference: Xray-native exits always use the external Xray process, and an
// older config.key with engine_external true/false is accepted and dropped on
// the next write (docs/contracts.md §4.2).
const SchemaVersionCurrent SchemaVersion = 3

// Config is the read-mostly configuration file (config.json). Changing a
// listener address requires a service restart; the service never rebinds a
// traffic listener in place.
type Config struct {
	SchemaVersion SchemaVersion     `json:"schema_version"`
	HTTPListen    string            `json:"http_listen"`
	SOCKSListen   string            `json:"socks_listen"`
	LogLevel      string            `json:"log_level"`
	Diagnostics   DiagnosticsConfig `json:"diagnostics"`
	Probes        ProbeConfig       `json:"probes"`
	// TunEnabled is the persisted user preference for the TUN overlay (R16).
	// It is additive in schema version 1: an older config without the key
	// decodes to false. Version 2 only changes the stored rule order, so the
	// key stays additive and always emitted, like the other scalar config
	// fields; it is a wish, not proof that TUN is on
	// (docs/contracts.md §10.2).
	TunEnabled bool `json:"tun_enabled"`
	// UDPMode is the persisted UDP proxy preference (D44). It is additive:
	// schema_version does not change, an older config without the key resolves
	// to DefaultUDPMode, and the field is always emitted. It is a wish, not
	// proof that the TUN service applied the matching UDP route
	// (docs/contracts.md §11.1–11.2).
	UDPMode UDPMode `json:"udp_mode"`
	// UDPFailover opts in to one pre-send retry on another exit after an
	// explicit capability refusal (D69). It is additive and omitted when false;
	// schema_version does not change. It never changes TCP selection, health,
	// ranking or a manual pin (docs/contracts.md §11.2).
	UDPFailover bool `json:"udp_failover,omitempty"`
	// DNSViaPool is the persisted DNS-through-pool wish (D80). It is additive:
	// an older config without the key decodes to false and schema_version does
	// not change. The field is always emitted, like tun_enabled; it is a wish,
	// not proof that captured DNS uses the pool (docs/contracts.md §12.2).
	DNSViaPool bool `json:"dns_via_pool"`
	// DNSResolver is the optional user-supplied IP-literal or hostname DoH
	// resolver URL. It is additive and omitted when empty; schema_version does
	// not change. The store loads it verbatim and never rejects a persisted
	// missing or invalid value; config set and dns on validate at their
	// boundaries. This explicit user config is the only stored resolver location
	// and never appears in status, state, backup, logs, diagnostics or queries
	// (docs/contracts.md §12.2/§12.9.1).
	DNSResolver string `json:"dns_resolver,omitempty"`
	// DNSResolverServerName is the optional ASCII DNS hostname override for
	// TLS verification, SNI and HTTP Host/authority when DNSResolver is an
	// IP-literal URL. It is additive, omitted when empty and schema_version
	// stays 2. Like DNSResolver it is stored verbatim and only validated at
	// config set/dns on boundaries; a persisted invalid pair fails closed as
	// dns_resolver_invalid. It is explicit user config displayed only by
	// config get and never appears in status, state, backup, logs or
	// diagnostics (docs/contracts.md §12.9.3, D21).
	DNSResolverServerName string `json:"dns_resolver_server_name,omitempty"`
	// Updates holds the opt-in release-check preference. It is additive: an
	// older config without the key decodes to the DefaultConfig value (check
	// on, auto-install off), and schema_version does not change.
	Updates UpdatesConfig `json:"updates"`
	// TLSFragment splits eligible TLS/REALITY ClientHello writes. It is opt-in,
	// additive and omitted while false, so an older config decodes to false and
	// schema_version does not change. It shapes only TLS/REALITY TCP streams.
	TLSFragment bool `json:"privacy_tls_fragment,omitempty"`
}

// UpdatesConfig is the release-check preference. A nil Check means the
// documented default (automatic checks on); AutoInstall defaults to false.
type UpdatesConfig struct {
	Check       *bool `json:"check"`
	AutoInstall bool  `json:"auto_install"`
}

// CheckEnabled resolves a nil Check to the default: automatic checks on.
func (u UpdatesConfig) CheckEnabled() bool {
	return u.Check == nil || *u.Check
}

// DiagnosticsConfig is user-controlled automatic diagnosis (D09). Enabled
// false stops new proposals and cancels the queue; manual diagnosis and pool
// health remain separate commands.
type DiagnosticsConfig struct {
	Enabled       bool `json:"enabled"`
	QueueLimit    int  `json:"queue_limit"`
	MaxConcurrent int  `json:"max_concurrent"`
	RetentionDays int  `json:"retention_days"`
}

// ProbeConfig holds the explicit targets a health probe may use. RouteLatch
// never invents a third-party target (docs/contracts.md §6.1); the store seeds
// two documented defaults that the user can remove by passing an empty value
// to `config set probes.targets`. An explicitly empty list means "transport
// and passive signals only".
type ProbeConfig struct {
	// Targets are egress-proof targets. "host:port" or "tcp://host:port"
	// reads the first downlink byte; "tls://host:port" completes a TLS
	// handshake with SNI set to host. The hostname is sent unresolved.
	Targets      []string `json:"targets"`
	TimeoutMS    int      `json:"timeout_ms"`
	CooldownBase int      `json:"cooldown_base"` // seconds; doubled per consecutive transport failure
	CooldownMax  int      `json:"cooldown_max"`  // seconds
}

// State is the mutable file (state.json). It is written only through
// Store.Mutate and read only through Store.Load. It contains no destination
// history, proposals or evidence (D21); the only destination list besides the
// explicit Rules and Bypass lists is RejectedProposals (D92).
type State struct {
	SchemaVersion SchemaVersion `json:"schema_version"`
	PolicyVersion PolicyVersion `json:"policy_version"`
	Mode          Mode          `json:"mode"`
	// SelectedExit pins one exit for new pool dials. Empty means automatic
	// ranking; a pinned exit that fails is an error, never a silent switch.
	SelectedExit ExitID `json:"selected_exit,omitempty"`
	// Rules are approved destinations in newest-first order: a newly approved
	// rule is at index 0. The order is part of the stored contract; routing
	// matching ignores it (docs/contracts.md §4.3, §7.3).
	Rules []Rule `json:"rules"`
	// Bypass holds user-confirmed destinations that always take the direct
	// route, even in all-proxy and even when an approved rule also matches.
	// Entries use the same kinds and newest-first order as Rules. The field is
	// additive: an older state without it decodes to an empty list (D64).
	Bypass []Rule `json:"bypass,omitempty"`
	// RejectedProposals is the explicit user list of permanently refused
	// proposals (D92). It is additive and omitted while empty, so older states
	// and backups keep their checksum. Route entries suppress new suggestions
	// for that destination; unroute entries suppress suggestions for that rule.
	RejectedProposals []RejectedProposal `json:"rejected_proposals,omitempty"`
	Sources           []Source           `json:"sources"`
	Records           []Record           `json:"records"`
	Health            []ExitHealth       `json:"health"`
	Desktop           DesktopProxyState  `json:"desktop"`
	// ProxyEnv is the system-wide proxy environment preference and the last
	// time RouteLatch applied it (D49). It is additive: an older state file
	// without the key decodes to the zero value, which resolves to auto, and
	// the field is omitted while zero so an old backup keeps its checksum. It
	// is a wish, not proof that the files are present; applied-ness is derived
	// from the managed files so an external edit shows as drift.
	ProxyEnv  ProxyEnvState `json:"proxy_env,omitzero"`
	UpdatedAt time.Time     `json:"updated_at"`
}

// ProxyEnvMode is the three-state managed proxy environment preference. It is
// independent of the routing Mode and of udp_mode: it only decides whether the
// standard proxy variables are written for new processes.
type ProxyEnvMode string

const (
	// ProxyEnvAuto follows the desktop proxy: applied while RouteLatch's
	// desktop proxy is applied, reverted when it is restored or cleared. It is
	// the default.
	ProxyEnvAuto ProxyEnvMode = "auto"
	// ProxyEnvOn always applies the environment while a traffic listener runs,
	// regardless of desktop transitions.
	ProxyEnvOn ProxyEnvMode = "on"
	// ProxyEnvOff never applies the environment and reverts managed files.
	ProxyEnvOff ProxyEnvMode = "off"

	// DefaultProxyEnvMode is the safe default: an absent or invalid value
	// resolves to auto, never to on.
	DefaultProxyEnvMode = ProxyEnvAuto
)

// ProxyEnvModes returns the accepted values in documentation order.
func ProxyEnvModes() []ProxyEnvMode {
	return []ProxyEnvMode{ProxyEnvAuto, ProxyEnvOn, ProxyEnvOff}
}

// Valid reports whether m is one of the three documented values.
func (m ProxyEnvMode) Valid() bool {
	switch m {
	case ProxyEnvAuto, ProxyEnvOn, ProxyEnvOff:
		return true
	default:
		return false
	}
}

// EffectiveProxyEnvMode turns an empty or invalid persisted value into auto so
// no caller can accidentally read it as on.
func (m ProxyEnvMode) Effective() ProxyEnvMode {
	if m.Valid() {
		return m
	}
	return DefaultProxyEnvMode
}

// ParseProxyEnvMode resolves a CLI value. The second result is false for empty
// or unknown input; the returned mode is then auto.
func ParseProxyEnvMode(raw string) (ProxyEnvMode, bool) {
	mode := ProxyEnvMode(raw)
	if mode.Valid() {
		return mode, true
	}
	return DefaultProxyEnvMode, false
}

// ProxyEnvState is the persisted preference. AppliedAt is the last successful
// apply; it is cleared on revert. Values are never persisted: they are rebuilt
// from the configured loopback listeners.
type ProxyEnvState struct {
	Mode ProxyEnvMode `json:"mode,omitempty"`
	// SOCKS is the D66 opt-in that renders ALL_PROXY/all_proxy as the SOCKS5
	// listener (socks5h, remote DNS) while HTTP(S)_PROXY stay HTTP. It is
	// additive and off by default, so an older state decodes to false and
	// renders exactly the previous values.
	SOCKS     bool      `json:"socks,omitempty"`
	AppliedAt time.Time `json:"applied_at,omitzero"`
}

// DesktopProxyState is the ownership marker for the optional desktop proxy
// setting (D19). Each key records both the value RouteLatch applied and the
// value it replaced, so restore can revert only the keys that still hold our
// value and leave the user's later edits alone.
type DesktopProxyState struct {
	Applied     bool         `json:"applied"`
	Environment string       `json:"environment,omitempty"` // "gnome" | "kde"
	AppliedAt   time.Time    `json:"applied_at,omitzero"`
	InstanceID  string       `json:"instance_id,omitempty"`
	Keys        []DesktopKey `json:"keys,omitempty"`
	// Cleared means RouteLatch disabled the system proxy after taking
	// ownership. Keys are retained so a later restore can still return the
	// user's original values (docs/contracts.md §4.8).
	Cleared bool `json:"cleared,omitempty"`
}

// DesktopKey is one setting RouteLatch wrote.
type DesktopKey struct {
	Name     string `json:"name"`     // e.g. "org.gnome.system.proxy mode"
	Applied  string `json:"applied"`  // what we wrote
	Previous string `json:"previous"` // what was there before
}

// Snapshot is one consistent view of both files.
type Snapshot struct {
	Config Config `json:"config"`
	State  State  `json:"state"`
}

// BackupRef names one backup accepted by Restore.
type BackupRef struct {
	Path          string        `json:"path"`
	SchemaVersion SchemaVersion `json:"schema_version"`
	CreatedAt     time.Time     `json:"created_at"`
	Checksum      string        `json:"checksum"` // "sha256:<hex>" over the backup payload
}

// Store is the only component allowed to read or replace the persisted files.
//
// Invariants:
//   - There is one writer. Mutate and MutateConfig take the repository lock for
//     the whole read-modify-write and fail with Kind StateLocked rather than
//     waiting forever. A CLI process uses them only when the service is not
//     running (offline mode); otherwise it sends the mutation to the management
//     socket.
//   - Each call either commits the whole change to the file it owns or leaves
//     that file unchanged. It writes a same-directory temp file with mode 0600,
//     fsyncs the file, renames it over the target, and fsyncs the directory
//     before returning. Config and state are separate files and are not
//     promised to change atomically together.
//   - Any mutation that changes Mode, Rules or SelectedExit must leave
//     PolicyVersion strictly greater than before; Mutate rejects a callback
//     that does not. A listener change in MutateConfig takes effect only on the
//     next service start.
//   - Load migrates an older schema forward (backup first) and refuses a newer
//     schema with Kind StateCorrupt. It never rewrites a file it could not
//     parse.
//   - Backup writes one envelope: {schema_version, created_at, checksum, state}
//     and Restore validates the checksum, schema and that the path stays inside
//     the backup directory before replacing the live file. A failed restore
//     changes nothing.
//   - No method logs or returns a credential, subscription URL, or the contents
//     of a share link.
type Store interface {
	Load(ctx context.Context) (Snapshot, error)
	Mutate(ctx context.Context, fn func(*State) error) (Snapshot, error)
	MutateConfig(ctx context.Context, fn func(*Config) error) (Snapshot, error)
	Backup(ctx context.Context) (BackupRef, error)
	Restore(ctx context.Context, ref BackupRef) (Snapshot, error)
}
