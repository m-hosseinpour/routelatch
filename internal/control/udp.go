package control

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"syscall"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/egress"
	"routelatch/internal/frontend"
)

// directUDPDialer is the production direct UDP path: the same egress bind as
// TCP (loopback exempt) and the same self-port refusal after a local resolve
// (docs/contracts.md §10.6, §11.4). It resolves hostnames locally because it is
// the machine's own egress (D15).
type directUDPDialer struct {
	selfPorts *frontend.SelfPorts
	bypass    *egress.Controller
}

func newDirectUDPDialer(selfPorts *frontend.SelfPorts, bypass *egress.Controller) *directUDPDialer {
	return &directUDPDialer{selfPorts: selfPorts, bypass: bypass}
}

func (d *directUDPDialer) DialUDP(ctx context.Context, dst contract.Destination) (net.Conn, error) {
	address := net.JoinHostPort(hostOf(dst), strconv.Itoa(int(dst.Port)))
	dialer := net.Dialer{Timeout: contract.DirectDialDeadline}
	dialer.Control = func(network, address string, c syscall.RawConn) error {
		if d.bypass != nil {
			if err := d.bypass.Control(network, address, c); err != nil {
				return err
			}
		}
		host, portText, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err == nil && ip.IsLoopback() {
			if port, err := strconv.Atoi(portText); err == nil && d.selfPorts.Contains(uint16(port)) {
				return &contract.Failure{
					Kind: contract.PolicyDenied, Path: contract.PathLocal, Op: "direct.udp",
					Destination: dst, Message: "destination resolves to a RouteLatch listener; refusing the proxy loop",
				}
			}
		}
		return nil
	}
	conn, err := dialer.DialContext(ctx, "udp", address)
	if err != nil {
		return nil, directFailure(err, dst)
	}
	if conn == nil {
		return nil, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathDirect, Op: "direct.udp",
			Destination: dst, Message: "direct UDP dial returned no connection",
		}
	}
	// The direct path itself has no undocumented payload cap: a LAN/jumbo path
	// or a large EDNS0 query must stay deliverable. The §11.8 MTU bound applies
	// only to the on-fallback oversize attempt, which the frontend enforces.
	return conn, nil
}

// OpenUDPAssociation opens the unconnected socket a TUN association uses for
// every direct IP flow of one source socket. One socket per (association,
// family) keeps the NAT mapping endpoint-independent, which STUN/ICE need
// (docs/contracts.md §11.4). The egress bind is applied at creation because
// the destination is not known yet; the frontend only selects this path for
// non-loopback IP targets.
func (d *directUDPDialer) OpenUDPAssociation(ctx context.Context, ipv6 bool) (frontend.UDPDirectSession, error) {
	network, address := "udp4", "0.0.0.0:0"
	if ipv6 {
		network, address = "udp6", "[::]:0"
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		if d.bypass != nil {
			return d.bypass.Bind(c)
		}
		return nil
	}}
	packet, err := lc.ListenPacket(ctx, network, address)
	if err != nil {
		return nil, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathDirect, Op: "direct.udp",
			Message: "the direct UDP association socket could not be opened",
		}
	}
	conn, ok := packet.(*net.UDPConn)
	if !ok {
		_ = packet.Close()
		return nil, &contract.Failure{
			Kind: contract.Internal, Path: contract.PathDirect, Op: "direct.udp",
			Message: "the direct UDP association is not a UDP socket",
		}
	}
	return &directUDPSession{conn: conn}, nil
}

// directUDPSession carries the shared full-cone socket. Writes are serialized
// so concurrent flows cannot interleave their write deadlines.
type directUDPSession struct {
	mu   sync.Mutex
	conn *net.UDPConn
}

func (s *directUDPSession) Send(dst contract.Destination, payload []byte, deadline time.Time) error {
	if dst.Kind != contract.DestIP || !dst.Addr.IsValid() {
		return errors.New("direct UDP association needs an IP destination")
	}
	addr := net.UDPAddrFromAddrPort(netip.AddrPortFrom(dst.Addr.Unmap(), dst.Port))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err := s.conn.WriteToUDP(payload, addr)
	return err
}

func (s *directUDPSession) Receive(buf []byte, deadline time.Time) (int, contract.Destination, error) {
	if !deadline.IsZero() {
		_ = s.conn.SetReadDeadline(deadline)
	}
	n, addr, err := s.conn.ReadFromUDP(buf)
	if err != nil {
		return 0, contract.Destination{}, err
	}
	ip, ok := netip.AddrFromSlice(addr.IP)
	if !ok || addr.Port <= 0 || addr.Port > 65535 {
		return 0, contract.Destination{}, errors.New("direct UDP association reply has an invalid source")
	}
	return n, contract.Destination{
		Kind: contract.DestIP, Addr: ip.Unmap(), Port: uint16(addr.Port),
	}, nil
}

func (s *directUDPSession) Close() error { return s.conn.Close() }

// ---- service hooks for R16-J-4 (config/status) ----

// udpWarningWindow is the status visibility window; a warning is not a
// destination and is never persisted (docs/contracts.md §11.2).
const udpWarningWindow = 60 * time.Second

// engineDownDirectRecent reports whether a lease-backed engine-down window
// makes the direct route the documented on-fallback path. An open window is
// direct for its whole life; a closed one stays visible for the 60s warning
// window after until, so the first status after an engine restart still shows
// it (docs/contracts.md §11.2, §11.9 row 20).
func engineDownDirectRecent(window *contract.TunEngineDown, now time.Time, mode contract.UDPMode) bool {
	if window == nil || window.Route != contract.TunUDPRouteDirect || mode != contract.UDPModeOnFallback {
		return false
	}
	if window.Active() {
		return true
	}
	return now.Sub(window.Until) <= udpWarningWindow
}

// effectiveUDPMode resolves a persisted preference to an accepted value. An
// unknown value is on-block, never off (default safety, §11.2).
func effectiveUDPMode(mode contract.UDPMode) contract.UDPMode {
	if !mode.Valid() {
		return contract.DefaultUDPMode
	}
	return mode
}

// currentUDPMode returns the effective persisted preference.
func (s *Service) currentUDPMode() contract.UDPMode {
	return effectiveUDPMode(s.Snapshot().Config.UDPMode)
}

// currentUDPFailover returns the live opt-in pre-send failover preference. It
// is read on each admission, so a toggle applies without closing flows and
// without any TUN/policy action (D69).
func (s *Service) currentUDPFailover() bool {
	return s.Snapshot().Config.UDPFailover
}

// udpModeMismatchWarning is the fixed status text for a failed rollback. It
// names no destination or route and is cleared by the next successful switch.
const udpModeMismatchWarning = "udp_mode rollback failed; the live UDP mode differs from the saved preference until the next successful set or restart"

// noteUDPWarning records a fixed warning identifier for the 60s status window.
func (s *Service) noteUDPWarning(warning contract.UDPWarning) {
	if warning == "" {
		return
	}
	s.udpWarnMu.Lock()
	if s.udpWarnAt == nil {
		s.udpWarnAt = make(map[contract.UDPWarning]time.Time)
	}
	s.udpWarnAt[warning] = s.now()
	s.udpWarnMu.Unlock()
}

// udpActiveWarnings returns the warnings still inside the 60s window, in the
// contract's stable order.
func (s *Service) udpActiveWarnings() []contract.UDPWarning {
	now := s.now()
	var out []contract.UDPWarning
	s.udpWarnMu.Lock()
	for _, warning := range contract.UDPWarnings() {
		at, ok := s.udpWarnAt[warning]
		if ok && now.Sub(at) <= udpWarningWindow {
			out = append(out, warning)
		}
	}
	s.udpWarnMu.Unlock()
	return out
}

// udpCapabilityDisplay returns the per-exit passive capability view. Without a
// live engine there is no evidence, so it reports unknown instead of a
// fabricated capable/incapable value (docs/contracts.md §11.2, D69).
func (s *Service) udpCapabilityDisplay(exit contract.ExitID) contract.UDPCapability {
	if s.engine == nil || s.stopped {
		return contract.UDPCapabilityUnknown
	}
	return s.engine.UDPCapability(exit)
}

// udpCountersSnapshot returns the engine-owned counters for status. A missing
// engine (no network path) is nil, never a fabricated zero (docs/contracts.md
// §11.2).
func (s *Service) udpCountersSnapshot() map[contract.UDPCounter]uint64 {
	if s.engine == nil || s.stopped {
		return nil
	}
	return s.engine.UDPCounters().Snapshot()
}

// udpCountersStatus merges every documented counter for the additive
// status.udp_counters object. A counter whose owner is unavailable is a nil
// pointer (JSON null), not a zero: engine counters need a live engine, and the
// TUN-owned counters need a reachable service route view. A reachable service
// reports a real, possibly zero, monotonic value (docs/contracts.md §11.2).
func (s *Service) udpCountersStatus(tun *contract.TunStatus) map[contract.UDPCounter]*uint64 {
	engine := s.udpCountersSnapshot()
	out := make(map[contract.UDPCounter]*uint64, len(contract.EngineUDPCounters())+len(contract.TunServiceUDPCounters()))
	for _, id := range contract.EngineUDPCounters() {
		out[id] = nil
		if engine != nil {
			if value, ok := engine[id]; ok {
				copy := value
				out[id] = &copy
			}
		}
	}
	for _, id := range contract.TunServiceUDPCounters() {
		out[id] = nil
	}
	if tun != nil && tun.UDPView != nil {
		blocked := tun.UDPView.BlockedEngineDown
		flushed := tun.UDPView.FlushedFlows
		dropped := tun.UDPView.DroppedCaps
		out[contract.UDPCounterBlockedEngineDown] = &blocked
		out[contract.UDPCounterFlushedFlows] = &flushed
		out[contract.UDPCounterDroppedCaps] = &dropped
	}
	return out
}

// udpStatusWarnings returns the fixed, destination-free UDP warnings that hold
// for this status. Dynamic data-path warnings are kept for the documented 60s
// window; static ones are computed from the mode, the routing mode and the
// reported TUN state. A stopped service reports none, and warnings that need
// the applied TUN route/lease view (tun_udp_*, udp_direct_unexpected,
// udp_direct_engine_down) are deliberately left to R16-J-3
// (docs/contracts.md §11.2).
func (s *Service) udpStatusWarnings(snap contract.Snapshot, tun *contract.TunStatus, listenersOpen, stopped bool) []string {
	if stopped {
		// A stopped service reports no UDP warning about coverage. A failed
		// rollback is different: it is a persisted config/live mismatch and
		// must stay visible so it is not presented as success (§11.2).
		if s.udpModeMismatch {
			return []string{udpModeMismatchWarning}
		}
		return nil
	}
	mode := effectiveUDPMode(snap.Config.UDPMode)
	active := mode != contract.UDPModeOff && listenersOpen
	set := make(map[contract.UDPWarning]bool, len(contract.UDPWarnings()))
	pooledPath := snap.State.Mode == contract.ModeTargeted || snap.State.Mode == contract.ModeProxyAll
	for _, warning := range s.udpActiveWarnings() {
		switch warning {
		case contract.UDPWarningBlocked:
			// A blocked flow is a current on-block statement; the 60s
			// window still applies, but a later mode no longer makes it true.
			if mode == contract.UDPModeOnBlock && pooledPath {
				set[warning] = true
			}
		case contract.UDPWarningDirectFallback:
			if mode == contract.UDPModeOnFallback && pooledPath {
				set[warning] = true
			}
		default:
			set[warning] = true
		}
	}
	for _, warning := range s.store.Residue().ConfigWarnings {
		switch warning {
		case contract.UDPWarningModeInvalid, contract.UDPWarningModeMigrated:
			set[warning] = true
		}
	}
	now := s.now()
	if mode == contract.UDPModeOff && tun != nil && tun.State == contract.TunOn {
		// Coverage is active but the UDP proxy is off, so non-DNS UDP goes
		// direct. This is the documented explicit exception (D44).
		set[contract.UDPWarningDirect] = true
	}
	if tun != nil {
		switch tun.State {
		case contract.TunOn:
			// These statements are about the route the service actually applied,
			// not about the configured mode. The engine-down windows are read from
			// the lease-backed status, so they survive an engine or service
			// restart (docs/contracts.md §11.2).
			if tun.UDPState == contract.TunUDPStateMismatch {
				set[contract.UDPWarningTunModeMismatch] = true
			}
			// The blocked path is a statement about the route the service applied
			// and, for the documented 60s window, about the blocked engine-down
			// episode it just left. On-block recovers to proxied as soon as the
			// probe succeeds; the drop is still real and must be visible in the
			// first status after an engine restart, rebuilt from the lease record
			// (docs/contracts.md §11.2, §11.9 row 20).
			blockedWindow := mode == contract.UDPModeOnBlock && tun.EngineDown != nil &&
				tun.EngineDown.Route == contract.TunUDPRouteBlocked &&
				(tun.EngineDown.Active() || now.Sub(tun.EngineDown.Until) <= udpWarningWindow)
			if tun.UDP == contract.TunUDPBlocked || tun.UDPAppliedRoute == contract.TunUDPRouteUnknown || blockedWindow {
				set[contract.UDPWarningTunBlocked] = true
			}
			if tun.UDP == contract.TunUDPDirect && mode != contract.UDPModeOff &&
				!engineDownDirectRecent(tun.EngineDown, now, mode) {
				set[contract.UDPWarningDirectUnexpected] = true
			}
			if mode == contract.UDPModeOnFallback && engineDownDirectRecent(tun.EngineDown, now, mode) {
				set[contract.UDPWarningDirectEngineDown] = true
			}
		case contract.TunOff, contract.TunUnavailable, contract.TunStateError:
			// No route is applied without coverage. The honest status is
			// blocked/unknown with a mismatch against the desired route, and
			// both warnings must say so; a stopped service never reaches here
			// (docs/contracts.md §11.2).
			set[contract.UDPWarningTunBlocked] = true
			if tun.UDPState == contract.TunUDPStateMismatch {
				set[contract.UDPWarningTunModeMismatch] = true
			}
		}
	}
	if active {
		// The proxy relay is available: QUIC/ECH identities that cannot be
		// proven are IP/CIDR-only, and in targeted mode unapproved destinations
		// go direct (§11.3).
		set[contract.UDPWarningECHIPOnly] = true
		if snap.State.Mode == contract.ModeTargeted {
			set[contract.UDPWarningUnapprovedDirect] = true
		}
	}
	var out []string
	for _, warning := range contract.UDPWarnings() {
		if set[warning] {
			out = append(out, string(warning))
		}
	}
	if s.udpModeMismatch {
		out = append(out, udpModeMismatchWarning)
	}
	for i := range out {
		out[i] = SanitizeTerminal(out[i])
	}
	return out
}

// isUDPModeRequest reports the two management surfaces that share
// applyUDPModeSetting: both can run a 30s TUN configure before persisting.
func isUDPModeRequest(req Request) bool {
	return req.Op == OpUDPMode || (req.Op == OpConfigSet && req.Key == "udp_mode")
}

// isDNSRequest reports the DNS operations that can run a 30s TUN configure
// (dns on/off and the validated resolver apply path).
func isDNSRequest(req Request) bool {
	switch req.Op {
	case OpDNSOn, OpDNSOff:
		return true
	case OpUDPMode:
		return true
	case OpConfigSet:
		return req.Key == "dns.resolver" || req.Key == "dns.resolver_server_name" || req.Key == "udp_mode"
	}
	return false
}

// applyUDPMode applies one live udp_mode switch to the accepted relay. U4 calls
// it from config set after the value is persisted (and, from J-3, after the TUN
// route swap/flush); it closes associations on off and closes on-fallback
// flows when the switch to on-block changes their class/decision.
func (s *Service) applyUDPMode(ctx context.Context, next contract.UDPMode) (contract.CloseReport, error) {
	if !next.Valid() {
		return contract.CloseReport{}, &contract.Failure{
			Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "control.udp_mode",
			Message: "udp_mode must be off, on-block or on-fallback",
		}
	}
	s.udpSwitchMu.Lock()
	defer s.udpSwitchMu.Unlock()
	if s.fe == nil {
		return contract.CloseReport{}, nil
	}
	return s.fe.ApplyUDPMode(ctx, next)
}

// udpModeNotice keeps a live config set honest: both the relay and, when TUN is
// on, the fixed TUN UDP route have been switched.
const udpModeNotice = "udp_mode is applied to the running UDP relay and, when TUN is on, to the TUN UDP route"

// udpModeChange is the shared outcome of one validated udp_mode switch, so the
// `config set udp_mode` and `udp mode` surfaces report the same evidence from
// one implementation.
type udpModeChange struct {
	Values contract.Config
	Report contract.CloseReport
}

// setUDPMode validates, applies and persists one udp_mode change for the
// `config set udp_mode` path. The shared applyUDPModeSetting does the work.
func (s *Service) setUDPMode(ctx context.Context, raw string) (ConfigData, error) {
	next, ok := contract.ParseUDPMode(raw)
	if !ok {
		// Nothing is applied or persisted for an unknown value.
		return ConfigData{}, usage("udp_mode must be off, on-block or on-fallback")
	}
	applied, err := s.applyUDPModeSetting(ctx, next)
	if err != nil {
		return ConfigData{}, err
	}
	return ConfigData{
		Path: SanitizeTerminal(s.paths.Config), Values: applied.Values, Notice: udpModeNotice,
		Closed: &CloseData{Count: applied.Report.Closed, Pending: applied.Report.PendingCancel},
	}, nil
}

// applyUDPModeSetting validates, applies and persists one udp_mode change. The
// order is the documented guarantee 3 (docs/contracts.md §11.2): the active TUN
// route is configured first, then the relay, then the config is persisted. Any
// failure keeps the previous config value and rolls the live route back; a
// failed rollback stays visible instead of reporting success.
func (s *Service) applyUDPModeSetting(ctx context.Context, next contract.UDPMode) (udpModeChange, error) {
	if !next.Valid() {
		return udpModeChange{}, usage("udp_mode must be off, on-block or on-fallback")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	// The reciprocal of the TUN guard: the external Xray process is TCP-only, so
	// a non-off live switch would send approved UDP around the pool through the
	// direct path. It covers both the persisted mode and a running external
	// engine (a live switch to embedded only happens at the next start), and it
	// runs before any route or relay change so a refusal changes nothing.
	if next != contract.UDPModeOff {
		cfg := s.Snapshot().Config
		if cfg.EngineExternal || s.engineMode == engineModeExternal {
			return udpModeChange{}, &contract.Failure{
				Kind: contract.Unsupported, Path: contract.PathLocal, Op: "control.udp_mode",
				Message: "engine.external requires udp_mode=off; turn engine.external off and restart before enabling UDP",
			}
		}
	}
	prev := effectiveUDPMode(s.Snapshot().Config.UDPMode)
	configured, err := s.configureTunUDPMode(ctx, next, false)
	if err != nil {
		// The config value is untouched, so a restarted engine cannot disagree
		// with a route the helper rejected (R-38).
		return udpModeChange{}, err
	}
	report, err := s.applyUDPMode(ctx, next)
	if err != nil {
		if configured && !s.rollbackTunUDPMode(ctx, prev) {
			s.udpModeMismatch = true
		}
		return udpModeChange{}, err
	}
	s.pubMu.Lock()
	snap, err := s.store.MutateConfig(ctx, func(cfg *contract.Config) error {
		return applyConfigValue(cfg, "udp_mode", string(next))
	})
	if err != nil {
		s.pubMu.Unlock()
		tunRestored := true
		if configured {
			tunRestored = s.rollbackTunUDPMode(ctx, prev)
		}
		if _, rollbackErr := s.applyUDPMode(ctx, prev); rollbackErr != nil || !tunRestored {
			s.udpModeMismatch = true
			s.logger.Logf(levelError, "udp.mode.rollback_failed",
				"the live udp_mode could not be restored after the config write failed")
			return udpModeChange{}, err
		}
		s.udpModeMismatch = false
		return udpModeChange{}, err
	}
	s.snap.Store(&snap)
	s.versions.clear()
	s.pubMu.Unlock()
	s.udpModeMismatch = false
	// The persisted value is valid and a write drops a pre-release udp_enabled
	// key, so the load notices those states produced no longer hold (§11.2).
	s.store.ClearConfigWarnings(contract.UDPWarningModeInvalid, contract.UDPWarningModeMigrated)
	return udpModeChange{Values: snap.Config, Report: report}, nil
}

// configureTunUDPMode sends tun.configure when coverage is positively on. A
// helper that is off, missing or unreachable is skipped: the value is persisted
// for the next enable and no applied route is claimed. configured reports
// whether a route was actually switched so a later persist failure can roll it
// back (docs/contracts.md §11.2 guarantee 3).
func (s *Service) configureTunUDPMode(ctx context.Context, mode contract.UDPMode, force bool) (bool, error) {
	if s.tun == nil {
		return false, nil
	}
	st, err := s.tun.Status(ctx)
	if err != nil || st.State != contract.TunOn {
		return false, nil
	}
	snap := s.Snapshot()
	settings, dnsReq, err := s.tunSettingsForUDPModeLocked(st, snap)
	if err != nil {
		return false, err
	}
	if !force && st.UDPView != nil && st.UDPView.Mode == mode && st.UDPView.State == contract.TunUDPStateApplied && !dnsReq {
		return false, nil
	}
	if settings != nil {
		ctrl, ok := s.tun.(contract.TunDNSControl)
		if !ok {
			return false, dnsUnsupportedError()
		}
		if _, err := ctrl.ConfigureWithDNS(ctx, mode, settings); err != nil {
			if settings.Mode == contract.DNSModePool {
				var te *contract.TunError
				if errors.As(err, &te) && te.Kind == contract.Unsupported && te.Reason == contract.TunReasonHelperUnavailable {
					return false, dnsUnsupportedError()
				}
			}
			return false, tunOpError("config.set", err, true)
		}
		return true, nil
	}
	cfg, ok := s.tun.(contract.TunConfigurer)
	if !ok {
		return false, tunUnsupported(contract.TunReasonHelperUnavailable)
	}
	if _, err := cfg.Configure(ctx, mode); err != nil {
		return false, tunOpError("config.set", err, true)
	}
	return true, nil
}

// rollbackTunUDPMode restores the previous fixed route after a failed config
// write or relay switch. It reports whether the helper confirmed the rollback;
// a false result keeps udpModeMismatch set so status does not claim success.
func (s *Service) rollbackTunUDPMode(ctx context.Context, prev contract.UDPMode) bool {
	if s.tun == nil {
		return true
	}
	st, err := s.tun.Status(ctx)
	if err == nil && st.State == contract.TunOn {
		snap := s.Snapshot()
		settings, _, serr := s.tunSettingsForUDPModeLocked(st, snap)
		if settings != nil && serr == nil {
			ctrl, ok := s.tun.(contract.TunDNSControl)
			if !ok {
				return false
			}
			if _, err := ctrl.ConfigureWithDNS(ctx, prev, settings); err != nil {
				s.logger.Logf(levelError, "udp.tun_rollback_failed",
					"the TUN UDP route could not be restored after a failed udp_mode set")
				return false
			}
			return true
		}
	}
	cfg, ok := s.tun.(contract.TunConfigurer)
	if !ok {
		return false
	}
	if _, err := cfg.Configure(ctx, prev); err != nil {
		s.logger.Logf(levelError, "udp.tun_rollback_failed",
			"the TUN UDP route could not be restored after a failed udp_mode set")
		return false
	}
	return true
}
