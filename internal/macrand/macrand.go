// Package macrand owns RouteLatch's per-profile NetworkManager MAC
// randomization layer.
//
// It is deliberately a thin, reversible wrapper around nmcli. Every write is
// scoped to one cloned-MAC property of one discovered Wi-Fi or Ethernet
// connection profile; global NetworkManager defaults, scan randomization,
// IPv6, DHCP, stable-id, other profiles and system settings are never touched.
// Randomization is not anonymity: it hides only the link-layer address from
// observations that happen after the connection is activated. It does not hide
// the DHCP hostname, IPv6 addresses, traffic timing, accounts, or anything a
// network learns above layer 2, and future connections get a fresh address
// only when the chosen mode generates one.
//
// The zero value of Client is not usable; use NewClient. Path, Timeout and
// PermanentHWAddr are injectable so tests run offline.
package macrand

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultTimeout bounds every individual nmcli invocation.
	DefaultTimeout = 10 * time.Second

	// journalDirName is the private directory created under the caller's data
	// directory. The journal never lives outside it.
	journalDirName = "macrand"
	journalName    = "journal.json"

	maxOutputBytes = 64 << 10
	maxErrorBytes  = 2 << 10
)

// Kind is the physical connection kind this package supports.
type Kind string

const (
	KindWiFi     Kind = "wifi"
	KindEthernet Kind = "ethernet"
)

// Mode selects how NetworkManager generates the cloned MAC address.
type Mode string

const (
	// ModeStable keeps one generated address per network: stable-ssid on
	// Wi-Fi and stable on Ethernet.
	ModeStable Mode = "stable"
	// ModeRandom generates a different address on every activation.
	ModeRandom Mode = "random"
)

// Valid reports whether m is one of the supported modes.
func (m Mode) Valid() bool { return m == ModeStable || m == ModeRandom }

// Errors returned by this package. Callers match them with errors.Is; the
// operation that failed is available through *StepError.
var (
	ErrUnsupported    = errors.New("macrand: connection type does not support MAC randomization")
	ErrUnmanaged      = errors.New("macrand: connection device is not managed by NetworkManager")
	ErrPermission     = errors.New("macrand: NetworkManager does not grant promptless profile modification")
	ErrNoTarget       = errors.New("macrand: no active Wi-Fi or Ethernet connection found")
	ErrAmbiguous      = errors.New("macrand: more than one active physical connection could carry the default route")
	ErrPending        = errors.New("macrand: a previous MAC change is pending reconciliation")
	ErrConflict       = errors.New("macrand: the profile changed outside RouteLatch")
	ErrProfileMissing = errors.New("macrand: the journaled profile no longer exists")
	ErrTimeout        = errors.New("macrand: nmcli did not finish before the timeout")
	ErrJournal        = errors.New("macrand: the MAC journal is unreadable or unsafe")
	ErrBusy           = errors.New("macrand: another MAC operation is already running")
	ErrInvalidInput   = errors.New("macrand: invalid input")
)

// Steps identify the operation that failed in a *StepError.
const (
	StepDiscover = "discover"
	StepStatus   = "status"
	StepPerm     = "permission"
	StepLock     = "lock"
	StepJournal  = "journal"
	StepModify   = "modify"
	StepActivate = "activate"
	StepVerify   = "verify"
	StepRollback = "rollback"
)

// StepError reports the exact step that failed. RollbackErr, when non-nil,
// means the automatic restore also failed and the profile may still carry the
// new value; the journal remains for Reconcile to finish.
type StepError struct {
	Step        string
	Err         error
	RollbackErr error
}

func (e *StepError) Error() string {
	if e.RollbackErr != nil {
		return fmt.Sprintf("macrand: %s failed: %v (rollback also failed: %v)", e.Step, e.Err, e.RollbackErr)
	}
	return fmt.Sprintf("macrand: %s failed: %v", e.Step, e.Err)
}

func (e *StepError) Unwrap() error { return e.Err }

// Target is the physical connection resolved from the active default route.
type Target struct {
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Type   string `json:"type"` // NetworkManager setting name, for example 802-11-wireless
	Device string `json:"device"`
	Kind   Kind   `json:"kind"`
}

// Property returns the nmcli property that controls this profile's cloned MAC.
func (t Target) Property() string {
	switch t.Kind {
	case KindWiFi:
		return "802-11-wireless.cloned-mac-address"
	case KindEthernet:
		return "802-3-ethernet.cloned-mac-address"
	default:
		return ""
	}
}

// Status is the truthful, read-only view of the selected profile and device.
type Status struct {
	Target Target `json:"target"`

	// ProfileClonedMAC is the exact stored profile value. An empty string
	// means the property is unset, so NetworkManager defaults apply.
	ProfileClonedMAC string `json:"profile_cloned_mac"`
	// ProfileRandomizes is true when the profile itself asks for random,
	// stable or stable-ssid generation.
	ProfileRandomizes bool `json:"profile_randomizes"`
	// SystemRandomizes is an observation: the profile is unset and the live
	// address is locally administered and differs from the permanent address,
	// so a system default or an earlier activation already randomizes it.
	// nmcli exposes no direct global-default query.
	SystemRandomizes bool `json:"system_randomizes"`

	LiveMAC      string `json:"live_mac"`
	PermanentMAC string `json:"permanent_mac"`

	// ModifyPermission and OwnModifyPermission carry the raw nmcli values
	// (yes, no, auth or unknown). CanModify requires "yes": this package never
	// triggers an authorization prompt and never escalates.
	ModifyPermission    string `json:"modify_permission"`
	OwnModifyPermission string `json:"own_modify_permission"`
	CanModify           bool   `json:"can_modify"`
}

// Result is returned by Apply, Revert and Reconcile. Status is a fresh read
// taken after the operation; it is nil when no active physical target could be
// resolved afterwards, which is not an error for a restore that intentionally
// leaves an inactive profile alone.
type Result struct {
	Status         *Status `json:"status"`
	Changed        bool    `json:"changed"`
	AlreadyApplied bool    `json:"already_applied,omitempty"`
	RolledBack     bool    `json:"rolled_back,omitempty"`
	Recovered      bool    `json:"recovered,omitempty"`
	// LiveVerified is set by Apply, Revert and Reconcile when the live address
	// was confirmed to change or to match the restored value. False means the
	// check could not be made (the profile was not active, or the previous
	// value is generated and not observable), not that the operation failed.
	LiveVerified bool `json:"live_verified,omitempty"`
}

// Client talks to nmcli through a fixed argv, never a shell.
type Client struct {
	// Path is the nmcli executable. Empty means "nmcli" from PATH.
	Path string
	// Timeout bounds each call. Zero means DefaultTimeout.
	Timeout time.Duration
	// PermanentHWAddr optionally replaces the read-only permanent hardware
	// address lookup. Tests inject it; production leaves it nil.
	PermanentHWAddr func(ctx context.Context, device string, kind Kind, dbusPath string) string
	// RouteGet optionally replaces the routing-table probe that resolves the
	// device carrying the default route. It runs "ip route get <public
	// address>" by default, which only performs a lookup and sends no packet.
	// Tests inject it; production leaves it nil.
	RouteGet func(ctx context.Context) (string, error)
}

// NewClient returns the production client.
func NewClient() *Client {
	return &Client{Path: "nmcli", Timeout: DefaultTimeout}
}

// Status reports the active physical connection behind the default route, its
// stored and live addresses, whether randomization is already in effect, and
// whether this process may write the profile without an authorization prompt.
// It never changes state.
func (c *Client) Status(ctx context.Context) (Status, error) {
	return c.status(ctx)
}

func (c *Client) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultTimeout
}

func (c *Client) exe() string {
	if c.Path != "" {
		return c.Path
	}
	return "nmcli"
}

// run executes nmcli with an explicit argv slice. Output is sanitized and
// bounded before it reaches parsers or error text.
func (c *Client) run(ctx context.Context, args ...string) (string, error) {
	return c.runCommand(ctx, c.exe(), args...)
}

// runCommand is the shared bounded, sanitized external command runner. name and
// args are never assembled into a shell command.
func (c *Client) runCommand(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = sanitizedEnv()
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{b: &stderr, limit: maxErrorBytes}
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%w after %s", ErrTimeout, c.timeout())
		}
		detail := strings.TrimSpace(sanitize(stderr.String()))
		if detail == "" {
			detail = err.Error()
		}
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(sanitizeArgs(args), " "), detail)
	}
	return sanitize(string(out)), nil
}

func (c *Client) get(ctx context.Context, property string, args ...string) (string, error) {
	full := append([]string{"-g", property}, args...)
	out, err := c.run(ctx, full...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(unescapeTerse(out)), nil
}

// discover resolves the active physical connection that carries the default
// route. VPNs, bridges, TUNs and other software devices are ignored; an active
// physical connection whose type this package cannot handle is reported as
// unsupported rather than silently skipped.
//
// With more than one managed candidate, the routing table decides: `ip route
// get` names the device that would carry traffic to a public address without
// sending a packet. The gateway heuristic below is only a fallback for hosts
// where that probe is unavailable. A dual-NIC host with one default route is
// therefore never reported as ambiguous.
func (c *Client) discover(ctx context.Context) (Target, error) {
	out, err := c.run(ctx, "-t", "-f", "UUID,NAME,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return Target{}, err
	}
	candidates, err := parseActive(out)
	if err != nil {
		return Target{}, err
	}
	if len(candidates) == 0 {
		return Target{}, ErrNoTarget
	}

	managed := make([]Target, 0, len(candidates))
	for _, t := range candidates {
		state, err := c.get(ctx, "GENERAL.NM-MANAGED", "device", "show", t.Device)
		if err != nil {
			return Target{}, err
		}
		switch strings.ToLower(strings.TrimSpace(state)) {
		case "yes", "1", "true", "enabled":
			managed = append(managed, t)
		case "no", "0", "false", "disabled":
			continue
		default:
			// Unknown management state is not safe to change.
			return Target{}, fmt.Errorf("%w: device %q reports NM-MANAGED=%q", ErrUnmanaged, t.Device, state)
		}
	}
	if len(managed) == 0 {
		return Target{}, ErrUnmanaged
	}
	if len(managed) == 1 {
		return managed[0], nil
	}

	if dev := c.defaultRouteDevice(ctx); dev != "" {
		for _, t := range managed {
			if t.Device == dev {
				return t, nil
			}
		}
	}

	withGateway := make([]Target, 0, len(managed))
	for _, t := range managed {
		out, err := c.get(ctx, "IP4.GATEWAY,IP6.GATEWAY", "device", "show", t.Device)
		if err != nil {
			return Target{}, err
		}
		if hasGateway(out) {
			withGateway = append(withGateway, t)
		}
	}
	if len(withGateway) == 1 {
		return withGateway[0], nil
	}
	return Target{}, ErrAmbiguous
}

// defaultRouteProbe is a public address used only for a local route lookup.
const defaultRouteProbe = "1.1.1.1"

// defaultRouteDevice returns the device the kernel would use for the default
// route, or "" when the probe is unavailable. The probe is read-only and sends
// no traffic; an unreadable probe falls back to the gateway heuristic instead
// of failing selection.
func (c *Client) defaultRouteDevice(ctx context.Context) string {
	var out string
	var err error
	if c.RouteGet != nil {
		out, err = c.RouteGet(ctx)
	} else {
		out, err = c.runCommand(ctx, "ip", "route", "get", defaultRouteProbe)
	}
	if err != nil {
		return ""
	}
	return routeDevice(out)
}

// routeDevice extracts the "dev <name>" token from ip-route output.
func routeDevice(out string) string {
	fields := strings.Fields(out)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "dev" && validDevice(fields[i+1]) {
			return fields[i+1]
		}
	}
	return ""
}

func hasGateway(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		v := strings.TrimSpace(line)
		if v == "" || v == "0.0.0.0" || v == "::" {
			continue
		}
		return true
	}
	return false
}

func parseActive(out string) ([]Target, error) {
	var targets []Target
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := splitTerse(line)
		if len(fields) != 4 {
			return nil, fmt.Errorf("%w: unexpected active connection line", ErrInvalidInput)
		}
		uuid, name, typ, device := fields[0], fields[1], fields[2], fields[3]
		if isVirtualType(typ) {
			continue
		}
		if !validUUID(uuid) || !validDevice(device) {
			return nil, fmt.Errorf("%w: unsafe connection identity", ErrInvalidInput)
		}
		if name == "" || len(name) > 256 {
			return nil, fmt.Errorf("%w: unsafe connection name", ErrInvalidInput)
		}
		kind, _ := kindForType(typ)
		targets = append(targets, Target{UUID: uuid, Name: name, Type: typ, Device: device, Kind: kind})
	}
	return targets, nil
}

// isVirtualType hides profiles that ride on top of a physical device (or are
// not link-layer connections at all). The physical profile behind a VPN is
// reported separately by NetworkManager.
func isVirtualType(typ string) bool {
	switch strings.ToLower(typ) {
	case "vpn", "bridge", "bridge-slave", "tun", "tap", "loopback", "wireguard",
		"dummy", "veth", "macvlan", "ipvlan", "ipvtap", "macsec", "vxlan",
		"ip-tunnel", "ipip", "sit", "gre", "gretap", "ip6gre", "ip6gretap",
		"ip6tnl", "erspan", "ip6erspan", "vti", "vti6", "xfrm", "vlan", "bond",
		"bond-slave", "team", "team-slave", "ovs-bridge", "ovs-interface",
		"ovs-port", "ovs-patch", "vrf", "hsr", "6lowpan", "lowpan", "wpan":
		return true
	default:
		return false
	}
}

func kindForType(typ string) (Kind, bool) {
	switch strings.ToLower(typ) {
	case "wifi", "802-11-wireless":
		return KindWiFi, true
	case "ethernet", "802-3-ethernet":
		return KindEthernet, true
	default:
		return "", false
	}
}

// status reads the discovered profile, its live address, the permanent address
// and the permission set. It never writes.
func (c *Client) status(ctx context.Context) (Status, error) {
	target, err := c.discover(ctx)
	if err != nil {
		return Status{}, err
	}
	if target.Kind == "" {
		return Status{}, fmt.Errorf("%w: %s", ErrUnsupported, target.Type)
	}
	prop := target.Property()

	profile, err := c.readProfile(ctx, target.UUID, prop)
	if err != nil {
		return Status{}, err
	}
	live, err := c.get(ctx, "GENERAL.HWADDR", "device", "show", target.Device)
	if err != nil {
		return Status{}, err
	}
	live = normalizeMAC(live)

	permOut, err := c.run(ctx, "general", "permissions")
	if err != nil {
		return Status{}, err
	}
	perms := parsePermissions(permOut)

	permanent := c.permanentMAC(ctx, target)

	st := Status{
		Target:              target,
		ProfileClonedMAC:    profile,
		ProfileRandomizes:   profileRandomizes(profile),
		LiveMAC:             live,
		PermanentMAC:        permanent,
		ModifyPermission:    perms.modifySystem,
		OwnModifyPermission: perms.modifyOwn,
		CanModify:           perms.modifySystem == "yes",
	}
	st.SystemRandomizes = profile == "" && live != "" && isLocallyAdministered(live) &&
		(permanent == "" || !strings.EqualFold(live, permanent))
	return st, nil
}

func (c *Client) permanentMAC(ctx context.Context, target Target) string {
	if c.PermanentHWAddr != nil {
		return normalizeMAC(c.PermanentHWAddr(ctx, target.Device, target.Kind, ""))
	}
	path, err := c.get(ctx, "GENERAL.DBUS-PATH", "device", "show", target.Device)
	if err != nil || path == "" {
		return ""
	}
	return systemPermanentHWAddr(ctx, target.Device, target.Kind, path)
}

func profileRandomizes(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "random", "stable", "stable-ssid":
		return true
	default:
		return false
	}
}

type permissions struct {
	modifySystem string
	modifyOwn    string
}

func parsePermissions(out string) permissions {
	p := permissions{modifySystem: "unknown", modifyOwn: "unknown"}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value := strings.ToLower(fields[len(fields)-1])
		switch fields[0] {
		case "org.freedesktop.NetworkManager.settings.modify.system":
			p.modifySystem = value
		case "org.freedesktop.NetworkManager.settings.modify.own":
			p.modifyOwn = value
		}
	}
	return p
}

// setProfile writes exactly one property. value is checked against the closed
// allowlist first; an empty value is the reset-to-default token.
func (c *Client) setProfile(ctx context.Context, uuid, property, value string) error {
	if !validClonedMACValue(value) {
		return fmt.Errorf("%w: refusing to write %q to %s", ErrInvalidInput, value, property)
	}
	if property != "802-11-wireless.cloned-mac-address" && property != "802-3-ethernet.cloned-mac-address" {
		return fmt.Errorf("%w: refusing unknown property %q", ErrInvalidInput, property)
	}
	_, err := c.run(ctx, "connection", "modify", uuid, property, value)
	return err
}

// validClonedMACValue is the complete set of values this package may hand to
// nmcli. Names and arguments never reach argv otherwise.
func validClonedMACValue(v string) bool {
	if v != strings.TrimSpace(v) {
		return false
	}
	switch strings.ToLower(v) {
	case "", "preserve", "permanent", "ignore", "random", "stable", "stable-ssid":
		return true
	}
	return normalizeMAC(v) != ""
}

// validAppliedMACValue is the stricter set journaled as this package's own
// applied value: a randomization mode or an explicit address.
func validAppliedMACValue(v string) bool {
	switch strings.ToLower(v) {
	case "random", "stable", "stable-ssid":
		return true
	}
	return normalizeMAC(v) != ""
}

func (c *Client) reactivate(ctx context.Context, uuid string) error {
	_, err := c.run(ctx, "connection", "up", uuid)
	return err
}

// connectionActive reports whether NetworkManager still has the profile active.
// An unreadable active list is an error: treating it as inactive would let a
// restore claim success while the device may still carry the applied clone.
func (c *Client) connectionActive(ctx context.Context, uuid string) (bool, error) {
	out, err := c.run(ctx, "-t", "-f", "UUID,NAME,TYPE,DEVICE", "connection", "show", "--active")
	if err != nil {
		return false, fmt.Errorf("read active connections: %w", err)
	}
	for _, line := range strings.Split(out, "\n") {
		fields := splitTerse(line)
		if len(fields) > 0 && strings.EqualFold(fields[0], uuid) {
			return true, nil
		}
	}
	return false, nil
}

// readProfile re-reads one profile property.
func (c *Client) readProfile(ctx context.Context, uuid, property string) (string, error) {
	value, err := c.get(ctx, property, "connection", "show", uuid)
	if err != nil {
		return "", missingProfileError(uuid, err)
	}
	return value, nil
}

// missingProfileError turns nmcli's "no such connection profile" into a typed
// error that names the only explicit way out of a journal for a profile that no
// longer exists. Other read errors are returned unchanged.
func missingProfileError(uuid string, err error) error {
	detail := strings.ToLower(err.Error())
	if !strings.Contains(detail, "no such connection") && !strings.Contains(detail, "unknown connection") {
		return err
	}
	return fmt.Errorf("%w: profile %s no longer exists; run DiscardJournal with force=true to acknowledge and discard the stale journal: %v",
		ErrProfileMissing, uuid, err)
}

var (
	uuidPattern   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	devicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,14}$`)
	macPattern    = regexp.MustCompile(`^([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}$`)
)

func validUUID(s string) bool { return uuidPattern.MatchString(s) }

func validDevice(s string) bool {
	if s == "." || s == ".." {
		return false
	}
	return devicePattern.MatchString(s)
}

func normalizeMAC(s string) string {
	s = strings.TrimSpace(s)
	if !macPattern.MatchString(s) {
		return ""
	}
	return strings.ToUpper(s)
}

func isLocallyAdministered(mac string) bool {
	b, ok := firstMACByte(mac)
	return ok && b&0x02 != 0
}

func firstMACByte(mac string) (byte, bool) {
	if !macPattern.MatchString(mac) {
		return 0, false
	}
	var b byte
	for _, r := range mac[:2] {
		b <<= 4
		switch {
		case r >= '0' && r <= '9':
			b |= byte(r - '0')
		case r >= 'a' && r <= 'f':
			b |= byte(r-'a') + 10
		case r >= 'A' && r <= 'F':
			b |= byte(r-'A') + 10
		}
	}
	return b, true
}

// splitTerse splits one nmcli terse line. Backslash escapes the next byte, so
// a colon or backslash inside a name stays data.
func splitTerse(line string) []string {
	var fields []string
	var b strings.Builder
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		switch ch {
		case '\\':
			escaped = true
		case ':':
			fields = append(fields, b.String())
			b.Reset()
		default:
			b.WriteByte(ch)
		}
	}
	fields = append(fields, b.String())
	return fields
}

// unescapeTerse handles the escaping nmcli applies to -g output.
func unescapeTerse(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		b.WriteByte(ch)
	}
	if escaped {
		b.WriteByte('\\')
	}
	return b.String()
}

func sanitize(s string) string {
	if len(s) > maxOutputBytes {
		s = s[:maxOutputBytes]
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			continue
		case r < 0x20 || r == 0x7f:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sanitizeArgs keeps error text free of terminal control sequences.
func sanitizeArgs(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = sanitize(a)
	}
	return out
}

// sanitizedEnv pins the locale so permission tokens stay parseable, replacing
// any inherited locale instead of relying on duplicate-variable precedence.
func sanitizedEnv() []string {
	env := os.Environ()
	out := env[:0]
	for _, entry := range env {
		switch {
		case strings.HasPrefix(entry, "LC_ALL="),
			strings.HasPrefix(entry, "LANG="),
			strings.HasPrefix(entry, "LANGUAGE="):
			continue
		}
		out = append(out, entry)
	}
	return append(out, "LC_ALL=C", "LANG=C")
}

type limitedWriter struct {
	b     *strings.Builder
	limit int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.b.Len()
	if remaining <= 0 {
		return len(p), nil
	}
	if len(p) > remaining {
		p = p[:remaining]
	}
	w.b.Write(p)
	return len(p), nil
}
