package control

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"sync"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/dnsforwarder"
	"routelatch/internal/pool"
)

// This file owns the DNS-through-pool switch (docs/contracts.md §12). DNS is
// an independent user surface: it is not a routing Mode and not udp_mode. The
// persisted wish lives in Config.DNSViaPool/DNSResolver; the authoritative
// runtime view is status.dns and status.tun.dns mirrors its actual value.

type dnsRuntime struct {
	mu           sync.Mutex
	fwd          *dnsforwarder.Forwarder
	target       string
	token        uint64
	next         uint64
	applying     bool
	offUncertain bool
	lastFail     contract.DNSReason
}

var errDNSApplying = errors.New("dns path is being reconfigured")

// DNSStatusData is the `dns status` payload: the authoritative status.dns
// object and the fixed DNS warnings (top-level status.warnings in `status`).
// status.dns itself has no warnings field (docs/contracts.md §12.5).
type DNSStatusData struct {
	DNS      contract.DNSStatus `json:"dns"`
	Warnings []string           `json:"warnings"`
	Notice   string             `json:"notice,omitempty"`
}

func (s *Service) dnsStatusDataLocked(ctx context.Context) (DNSStatusData, error) {
	snap := s.Snapshot()
	tun := s.tunStatus(ctx, snap)
	st, warnings := s.evaluateDNSStatusLocked(snap, tun)
	if warnings == nil {
		warnings = []string{}
	}
	return DNSStatusData{DNS: st, Warnings: warnings}, nil
}

// dnsAndTunStatusLocked computes the authoritative status.dns first and then
// mirrors its actual path into status.tun.dns (D80 decision 10). Callers hold
// opMu.
func (s *Service) dnsAndTunStatusLocked(ctx context.Context, snap contract.Snapshot) (contract.TunStatus, contract.DNSStatus, []string) {
	tun := s.tunStatus(ctx, snap)
	st, warnings := s.evaluateDNSStatusLocked(snap, tun)
	tun.DNS = contract.TunDNSModeForActual(st.Actual)
	return tun, st, warnings
}

// evaluateDNSStatusLocked derives the pinned status.dns mapping and the fixed
// DNS warning set. It reads the runtime under dns.mu and never returns text
// from the resolver URL, a query, destination or exit.
func (s *Service) evaluateDNSStatusLocked(snap contract.Snapshot, tun contract.TunStatus) (contract.DNSStatus, []string) {
	st := contract.DNSStatus{
		Desired:  contract.DNSModeDirect,
		Actual:   contract.DNSActualDirect,
		State:    contract.DNSStateOff,
		Resolver: contract.DNSResolverStateForPair(snap.Config.DNSResolver, snap.Config.DNSResolverServerName),
		Since:    s.runtimeSince,
	}
	if snap.Config.DNSViaPool {
		st.Desired = contract.DNSModePool
	}
	rawTunDNS := contract.NormalizeTunDNSMode(tun.DNS)
	set := make(map[contract.DNSWarning]bool)
	addReason := func(w contract.DNSWarning) {
		if !w.Valid() {
			return
		}
		if st.LastError == "" {
			st.LastError = w
		}
		set[w] = true
	}
	addWarn := func(w contract.DNSWarning) {
		if !w.Valid() {
			return
		}
		set[w] = true
	}
	done := func() (contract.DNSStatus, []string) {
		st = contract.NormalizeDNSStatus(st)
		if len(set) == 0 {
			return st, nil
		}
		var out []string
		for _, w := range contract.DNSWarnings() {
			if set[w] {
				out = append(out, string(w))
			}
		}
		return st, out
	}
	if st.Desired == contract.DNSModeDirect {
		// A failed dns off keeps the forwarder/rule fail-closed instead of
		// claiming direct before the helper confirmed the swap.
		s.dns.mu.Lock()
		uncertain := s.dns.offUncertain
		s.dns.mu.Unlock()
		if uncertain {
			st.Actual = contract.DNSActualUnavailable
			st.State = contract.DNSStateError
			addReason(contract.DNSWarningPoolUnavailable)
			addWarn(contract.DNSWarningPoolModeMismatch)
			return done()
		}
		return contract.NormalizeDNSStatus(st), nil
	}

	// desired=pool. The pinned mapping applies before any runtime path check.
	stopped := s.stopped || snap.State.Mode == contract.ModeStopped
	if stopped {
		addWarn(contract.DNSWarningPoolRequiresTun)
		return done()
	}
	if s.externalEngineActive(snap) {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnsupported)
		return done()
	}
	if tun.State == contract.TunOff {
		// TUN is positively off: the wish is stored but no listener is active
		// and phase-one direct DNS remains in place.
		st.Actual = contract.DNSActualDirect
		st.State = contract.DNSStateOff
		addWarn(contract.DNSWarningPoolRequiresTun)
		return done()
	}
	if tun.State != contract.TunOn {
		// Unknown, unavailable, error or a transitional helper state cannot
		// prove that the pool rule is gone; never report it as direct.
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnavailable)
		addWarn(contract.DNSWarningPoolModeMismatch)
		return done()
	}

	// TUN is positively on with pool DNS desired.
	if !s.tunSupportsDNS(tun) {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnsupported)
		return done()
	}
	if st.Resolver != contract.DNSResolverConfigured {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		if st.Resolver == contract.DNSResolverInvalid {
			addReason(contract.DNSWarningResolverInvalid)
		} else {
			addReason(contract.DNSWarningResolverMissing)
		}
		return done()
	}

	// Pool and policy warnings are independent of a transient upstream failure.
	modeWarning := func() {
		switch snap.State.Mode {
		case contract.ModeTargeted:
			addWarn(contract.DNSWarningPoolUnapprovedVisible)
		case contract.ModeDirectAll:
			addWarn(contract.DNSWarningPoolAllDirect)
		}
	}

	s.dns.mu.Lock()
	fwd := s.dns.fwd
	target := s.dns.target
	applying := s.dns.applying
	lastFail := s.dns.lastFail
	s.dns.mu.Unlock()

	if applying {
		st.Actual = contract.DNSActualPool
		st.State = contract.DNSStateApplying
		modeWarning()
		return done()
	}
	if fwd == nil || target == "" {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnavailable)
		modeWarning()
		return done()
	}
	if lastFail != "" {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarning(lastFail))
		modeWarning()
		return done()
	}
	// A pool DNS path still needs a usable exit; absence fails closed.
	if s.poolView(snap.State, s.now().UTC()).Counts().Usable == 0 {
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnavailable)
		modeWarning()
		return done()
	}
	switch rawTunDNS {
	case contract.TunDNSDirect:
		// The helper reports a direct path while pool is desired: truthful
		// status plus the mismatch warning, never hidden as applied.
		st.Actual = contract.DNSActualDirect
		st.State = contract.DNSStateMismatch
		addReason(contract.DNSWarningPoolModeMismatch)
	case contract.TunDNSUnavailable:
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnavailable)
		addWarn(contract.DNSWarningPoolModeMismatch)
	case contract.TunDNSPool:
		st.Actual = contract.DNSActualPool
		st.State = contract.DNSStateApplied
	default:
		st.Actual = contract.DNSActualUnavailable
		st.State = contract.DNSStateError
		addReason(contract.DNSWarningPoolUnavailable)
	}
	modeWarning()
	return done()
}

func (s *Service) tunSupportsDNS(tun contract.TunStatus) bool {
	if !tun.DNSCapability.SupportsDNSThroughPool() {
		return false
	}
	if s.tun == nil {
		return false
	}
	_, ok := s.tun.(contract.TunDNSControl)
	return ok
}

func (s *Service) externalEngineActive(snap contract.Snapshot) bool {
	return snap.Config.EngineExternal || s.engineMode == engineModeExternal
}

// dnsStatusData returns the DNS view without acquiring opMu; it is used by
// tests and callbacks that already own the runtime lock.
func (s *Service) dnsStatusSnapshot() (contract.DNSStatus, bool, string) {
	snap := s.Snapshot()
	st, _ := s.evaluateDNSStatusLocked(snap, contract.TunStatus{State: contract.TunOff})
	applying, target, hasFwd, _ := s.dnsRuntimeSnapshot()
	return st, applying && hasFwd, target
}

func (s *Service) dnsRuntimeSnapshot() (applying bool, target string, hasFwd bool, lastFail contract.DNSReason) {
	s.dns.mu.Lock()
	defer s.dns.mu.Unlock()
	return s.dns.applying, s.dns.target, s.dns.fwd != nil, s.dns.lastFail
}

// ---------- operations ----------

func (s *Service) dnsStatusOp(ctx context.Context) (DNSStatusData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.dnsStatusDataLocked(ctx)
}

func (s *Service) dnsOnOp(ctx context.Context) (DNSStatusData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.dnsOnLocked(ctx); err != nil {
		return DNSStatusData{}, err
	}
	return s.dnsStatusDataLocked(ctx)
}

func (s *Service) dnsOffOp(ctx context.Context) (DNSStatusData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.dnsOffLocked(ctx); err != nil {
		return DNSStatusData{}, err
	}
	return s.dnsStatusDataLocked(ctx)
}

func dnsUnsupportedError() error {
	return &OpError{
		Kind:    contract.Unsupported,
		Message: "DNS through the pool is not supported by this TUN helper or engine",
		Detail:  map[string]any{"reason": string(contract.DNSWarningPoolUnsupported)},
	}
}

func dnsUsageError(message string) error {
	return usage(message)
}

func (s *Service) dnsOnLocked(ctx context.Context) error {
	snap := s.Snapshot()
	if s.externalEngineActive(snap) {
		return dnsUnsupportedError()
	}
	if _, _, err := contract.ValidateDNSResolverPair(snap.Config.DNSResolver, snap.Config.DNSResolverServerName); err != nil {
		return dnsUsageError("dns on needs a valid dns.resolver (https IP-literal or hostname DoH URL) and dns.resolver_server_name pair first")
	}
	// Validate helper capability before committing the pool wish. An
	// unreachable or legacy helper cannot safely carry a pool DNS wish; fail
	// closed instead of persisting it and later claiming direct/applied.
	if s.tun == nil {
		return dnsUnsupportedError()
	}
	tunSt, statusErr := s.tun.Status(ctx)
	if statusErr != nil {
		return dnsUnsupportedError()
	}
	if !tunSt.DNSCapability.SupportsDNSThroughPool() {
		return dnsUnsupportedError()
	}
	if _, ok := s.tun.(contract.TunDNSControl); !ok {
		return dnsUnsupportedError()
	}
	tunOn := !s.stopped && snap.State.Mode != contract.ModeStopped && tunSt.State == contract.TunOn
	liveApplied := false
	if tunOn && (snap.Config.DNSViaPool == false || !s.dnsRuntimeActive()) {
		if _, err := s.swapDNSRuntimeLocked(ctx, snap.Config.DNSResolver, snap.Config.DNSResolverServerName, func(target string) error {
			return s.configureTunDNSWithTargetLocked(ctx, snap, target)
		}); err != nil {
			return err
		}
		liveApplied = true
	}
	if !snap.Config.DNSViaPool {
		updated, err := s.persistDNSConfigLocked(ctx, func(cfg *contract.Config) error {
			cfg.DNSViaPool = true
			cfg.SchemaVersion = contract.SchemaVersionCurrent
			return nil
		})
		if err != nil {
			if liveApplied {
				// Roll the live path back to direct so the stored wish and the
				// actual path do not disagree after a failed commit.
				if restErr := s.configureTunDNSWithTargetModeLocked(ctx, snap, contract.DNSModeDirect, ""); restErr == nil {
					s.stopDNSRuntimeLocked()
				} else {
					s.logger.Logf(levelWarning, "dns.on_rollback_failed", "the live DNS path could not be restored after a failed config write")
				}
			}
			return tunPersistError("dns.on", err)
		}
		_ = updated
	}
	s.dns.mu.Lock()
	s.dns.offUncertain = false
	s.dns.mu.Unlock()
	return nil
}

func (s *Service) dnsOffLocked(ctx context.Context) error {
	snap := s.Snapshot()
	if snap.Config.DNSViaPool {
		updated, err := s.persistDNSConfigLocked(ctx, func(cfg *contract.Config) error {
			cfg.DNSViaPool = false
			cfg.SchemaVersion = contract.SchemaVersionCurrent
			return nil
		})
		if err != nil {
			return tunPersistError("dns.off", err)
		}
		snap = updated
	}
	markUncertain := func() {
		s.dns.mu.Lock()
		s.dns.offUncertain = true
		s.dns.mu.Unlock()
	}
	if s.tun == nil {
		s.stopDNSRuntimeLocked()
		return nil
	}
	st, err := s.tun.Status(ctx)
	if err != nil {
		if s.tunRuntimeMissing(err) {
			s.stopDNSRuntimeLocked()
			return nil
		}
		// The helper could not prove the direct swap; keep any pool path
		// fail-closed and report uncertainty instead of claiming direct.
		markUncertain()
		s.logger.Logf(levelWarning, "dns.off_swap_failed", "the TUN DNS path could not be confirmed direct; the DNS path stays fail-closed")
		return nil
	}
	switch st.State {
	case contract.TunOff:
		s.stopDNSRuntimeLocked()
		return nil
	case contract.TunOn:
		if st.DNSCapability.SupportsDNSThroughPool() {
			if ctrl, ok := s.tun.(contract.TunDNSControl); ok {
				if _, cerr := ctrl.ConfigureWithDNS(ctx, effectiveUDPMode(snap.Config.UDPMode),
					&contract.TunDNSSettings{Mode: contract.DNSModeDirect}); cerr != nil {
					// Do not break a possibly active pool path if the helper did
					// not confirm the direct swap. Keep the forwarder alive and
					// report uncertainty through status/log.
					markUncertain()
					s.logger.Logf(levelWarning, "dns.off_swap_failed", "the TUN DNS rule could not be switched to direct; the forwarder stays available")
					return nil
				}
				s.stopDNSRuntimeLocked()
				return nil
			}
		}
		if !s.dnsRuntimeActive() && !st.DNSCapability.SupportsDNSThroughPool() {
			// A legacy phase-one helper has no pool DNS rule to swap.
			s.stopDNSRuntimeLocked()
			return nil
		}
		markUncertain()
		s.logger.Logf(levelWarning, "dns.off_swap_failed", "the TUN helper could not confirm the direct DNS swap; the DNS path stays fail-closed")
		return nil
	default:
		// Unknown, unavailable, error or transitional: never claim direct.
		markUncertain()
		s.logger.Logf(levelWarning, "dns.off_swap_failed", "the TUN DNS path could not be confirmed direct; the DNS path stays fail-closed")
		return nil
	}
}

// dnsConfigUsageError maps a fixed resolver-pair validation failure to a usage
// error without ever echoing the resolver URL or server-name value.
func dnsConfigUsageError(err error) error {
	if errors.Is(err, contract.ErrDNSResolverServerNameInvalid) {
		return dnsUsageError("dns_resolver_server_name must be a DNS hostname used only with an IP-literal dns_resolver (clear it before changing dns.resolver to a hostname URL)")
	}
	return dnsUsageError("dns.resolver must be an https IP-literal or hostname DoH URL without query, fragment, userinfo or credential")
}

// setDNSResolver is the explicit apply/invalidation path for `config set
// dns.resolver` (docs/contracts.md §12.3.7, §12.9.3). It validates input as a
// complete resolver/server-name pair, keeps the rule/relay, cancels and closes
// the old upstream with state=applying and no direct window, and never bumps
// PolicyVersion or closes non-DNS connections.
func (s *Service) setDNSResolver(ctx context.Context, value string) (ConfigData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap := s.Snapshot()
	resolver, serverName, err := contract.ValidateDNSResolverUpdate(value, snap.Config.DNSResolverServerName)
	if err != nil {
		return ConfigData{}, dnsConfigUsageError(err)
	}
	canonical := resolver.String()
	if snap.Config.DNSResolver == canonical && snap.Config.DNSResolverServerName == serverName {
		return ConfigData{Path: SanitizeTerminal(s.paths.Config), Values: snap.Config}, nil
	}
	return s.applyDNSConfigPairLocked(ctx, snap, canonical, serverName,
		"dns_resolver applies to captured DNS through the pool; existing non-DNS connections are unchanged",
		func(cfg *contract.Config) error {
			cfg.DNSResolver = canonical
			cfg.DNSResolverServerName = serverName
			cfg.SchemaVersion = contract.SchemaVersionCurrent
			return nil
		})
}

// setDNSResolverServerName is the explicit apply/invalidation path for
// `config set dns.resolver_server_name` (docs/contracts.md §12.9.3). Empty
// input is always accepted and idempotent (clear); a non-empty override must
// be a canonical DNS hostname paired with a valid IP-literal resolver. It uses
// the same atomic swap/no-direct/no-PolicyVersion-bump path as resolver changes.
func (s *Service) setDNSResolverServerName(ctx context.Context, value string) (ConfigData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	snap := s.Snapshot()
	name, err := contract.ParseDNSResolverServerName(value)
	if err != nil {
		return ConfigData{}, dnsConfigUsageError(err)
	}
	if name != "" {
		if _, _, err := contract.ValidateDNSResolverPair(snap.Config.DNSResolver, name); err != nil {
			return ConfigData{}, dnsConfigUsageError(err)
		}
	}
	if snap.Config.DNSResolverServerName == name {
		return ConfigData{Path: SanitizeTerminal(s.paths.Config), Values: snap.Config}, nil
	}
	return s.applyDNSConfigPairLocked(ctx, snap, snap.Config.DNSResolver, name,
		"dns_resolver_server_name applies to captured DNS through the pool; existing non-DNS connections are unchanged",
		func(cfg *contract.Config) error {
			cfg.DNSResolverServerName = name
			cfg.SchemaVersion = contract.SchemaVersionCurrent
			return nil
		})
}

// applyDNSConfigPairLocked validates and applies one accepted DNS-only config
// change. The live path is swapped or invalidated with no direct window and
// without bumping PolicyVersion; a failed config write rolls the live swap back.
func (s *Service) applyDNSConfigPairLocked(ctx context.Context, snap contract.Snapshot, canonicalResolver, serverName, notice string, mutate func(*contract.Config) error) (ConfigData, error) {
	oldResolver := snap.Config.DNSResolver
	oldServerName := snap.Config.DNSResolverServerName
	liveApplied := false
	if snap.Config.DNSViaPool && !s.stopped && snap.State.Mode != contract.ModeStopped &&
		!s.externalEngineActive(snap) {
		if s.tun == nil {
			return ConfigData{}, dnsUnsupportedError()
		}
		st, serr := s.tun.Status(ctx)
		if serr != nil {
			// Never keep an active forwarder on the old configuration while the
			// stored config claims the new one. Fail closed if the helper
			// cannot be probed.
			s.stopDNSRuntimeLocked()
			return ConfigData{}, tunOpError("dns.configure", serr, true)
		}
		switch st.State {
		case contract.TunOn:
			if !st.DNSCapability.SupportsDNSThroughPool() {
				return ConfigData{}, dnsUnsupportedError()
			}
			if _, ok := s.tun.(contract.TunDNSControl); !ok {
				return ConfigData{}, dnsUnsupportedError()
			}
			if _, err := s.swapDNSRuntimeLocked(ctx, canonicalResolver, serverName, func(target string) error {
				return s.configureTunDNSWithTargetLocked(ctx, snap, target)
			}); err != nil {
				return ConfigData{}, err
			}
			liveApplied = true
		case contract.TunOff:
			// TUN is genuinely off: no live pool path may keep the old
			// configuration. Store the new wish for the next apply.
			if s.dnsRuntimeActive() {
				s.invalidateDNSUpstream()
				s.stopDNSRuntimeLocked()
			}
		default:
			// Unavailable/error/transitional helper: apply path is unknown, so
			// fail closed rather than persisting a new configuration behind an
			// old live forwarder.
			s.stopDNSRuntimeLocked()
			return ConfigData{}, &contract.Failure{
				Kind: contract.Internal, Path: contract.PathLocal, Op: "dns.configure",
				Message: "the TUN DNS path is unavailable; the DNS configuration change was not applied",
			}
		}
	}
	updated, err := s.persistDNSConfigLocked(ctx, mutate)
	if err != nil {
		if liveApplied {
			if _, rollErr := s.swapDNSRuntimeLocked(ctx, oldResolver, oldServerName, func(target string) error {
				return s.configureTunDNSWithTargetLocked(ctx, snap, target)
			}); rollErr != nil {
				s.logger.Logf(levelWarning, "dns.resolver_rollback_failed", "the live DNS configuration could not be restored after a failed config write")
			}
		}
		return ConfigData{}, err
	}
	return ConfigData{Path: SanitizeTerminal(s.paths.Config), Values: updated.Config, Notice: notice}, nil
}

func (s *Service) persistDNSConfigLocked(ctx context.Context, fn func(*contract.Config) error) (contract.Snapshot, error) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	snap, err := s.store.MutateConfig(ctx, fn)
	if err != nil {
		return contract.Snapshot{}, err
	}
	s.snap.Store(&snap)
	s.versions.clear()
	return snap, nil
}

// ---------- forwarder runtime ----------

func (s *Service) dnsRuntimeActive() bool {
	s.dns.mu.Lock()
	defer s.dns.mu.Unlock()
	return s.dns.fwd != nil && s.dns.target != ""
}

func (s *Service) dnsTarget() string {
	s.dns.mu.Lock()
	defer s.dns.mu.Unlock()
	return s.dns.target
}

func (s *Service) newDNSForwarder(resolverURL, serverName string) (*dnsforwarder.Forwarder, uint64, error) {
	s.dns.mu.Lock()
	s.dns.next++
	token := s.dns.next
	s.dns.mu.Unlock()
	opts := dnsforwarder.Options{
		ServerName: serverName,
		OnFailure: func(reason dnsforwarder.FailureReason) {
			s.onDNSFailure(token, reason)
		},
	}
	if _, _, err := contract.ValidateDNSResolverPair(resolverURL, serverName); err != nil {
		f, err := dnsforwarder.NewUnavailable(opts)
		return f, token, err
	}
	f, err := dnsforwarder.New(resolverURL, s.dnsForwardDial, opts)
	return f, token, err
}

func (s *Service) onDNSFailure(token uint64, reason dnsforwarder.FailureReason) {
	w := contract.DNSWarning(reason)
	if !w.Valid() {
		w = contract.DNSWarningPoolUnavailable
	}
	s.dns.mu.Lock()
	changed := s.dns.token == token && !s.dns.applying && s.dns.lastFail != w
	if changed {
		s.dns.lastFail = w
	}
	s.dns.mu.Unlock()
	if changed {
		s.logger.Logf(levelWarning, "dns.upstream_failed", "the captured DNS pool path failed closed (%s)", w)
	}
}

func (s *Service) dnsForwardDial(ctx context.Context, network, addr string) (net.Conn, error) {
	s.dns.mu.Lock()
	applying := s.dns.applying
	s.dns.mu.Unlock()
	if applying {
		return nil, errDNSApplying
	}
	if s.dnsDial != nil {
		return s.dnsDial(ctx, network, addr)
	}
	return s.poolDialDNS(ctx, addr)
}

// poolDialDNS is the DNS-egress exception dial: the validated resolver IP or
// canonical hostname is dialed through the current pool selector and current
// PolicyVersion, with the approved-destination filter bypassed but the policy
// fence intact. A hostname becomes DestDomain so only the exit resolves it.
func (s *Service) poolDialDNS(ctx context.Context, addr string) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "pool.dial", Message: "resolver address is not usable"}
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "pool.dial", Message: "resolver port is not usable"}
	}
	var dst contract.Destination
	if ip, perr := netip.ParseAddr(host); perr == nil && ip.IsValid() {
		dst = contract.Destination{Kind: contract.DestIP, Addr: ip.Unmap(), Port: uint16(port)}
	} else {
		canonical, herr := contract.ParseDNSResolverServerName(host)
		if herr != nil || canonical == "" || canonical != host {
			return nil, &contract.Failure{Kind: contract.InvalidDestination, Path: contract.PathLocal, Op: "pool.dial", Message: "resolver address is not an IP literal or canonical hostname"}
		}
		dst = contract.Destination{Kind: contract.DestDomain, Host: canonical, Port: uint16(port)}
	}
	dialer := s.pool
	if dialer == nil {
		return nil, &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.dial", Destination: dst, Message: "pool is not ready for DNS through the pool"}
	}
	pv := contract.PolicyVersion(0)
	if p := s.policy.Load(); p != nil {
		pv = p.PolicyVersion()
	}
	req := contract.PoolDialRequest{
		Destination:   dst,
		PolicyVersion: pv,
	}
	dd, ok := dialer.(interface {
		DialDNS(context.Context, contract.PoolDialRequest) (contract.PoolDialResult, error)
	})
	if !ok {
		return nil, &contract.Failure{Kind: contract.Internal, Path: contract.PathPool, Op: "pool.dial", Message: "the pool dialer does not implement the DNS-egress exception"}
	}
	res, err := dd.DialDNS(ctx, req)
	if err != nil {
		return nil, err
	}
	if res.Conn == nil {
		return nil, &contract.Failure{Kind: contract.Internal, Path: contract.PathPool, Op: "pool.dial", Message: "DNS pool dial returned no connection"}
	}
	return res.Conn, nil
}

func (s *Service) startDNSRuntimeLocked(ctx context.Context, resolverURL, serverName string) (string, error) {
	f, token, err := s.newDNSForwarder(resolverURL, serverName)
	if err != nil {
		return "", err
	}
	target, err := f.Start(context.Background())
	if err != nil {
		_ = f.Close()
		return "", err
	}
	targetText := target.String()
	s.dns.mu.Lock()
	s.dns.token = token
	s.dns.fwd = f
	s.dns.target = targetText
	s.dns.lastFail = ""
	s.dns.applying = false
	s.dns.offUncertain = false
	s.dns.mu.Unlock()
	return targetText, nil
}

func (s *Service) stopDNSRuntimeLocked() {
	s.dns.mu.Lock()
	f := s.dns.fwd
	s.dns.fwd = nil
	s.dns.target = ""
	s.dns.lastFail = ""
	s.dns.applying = false
	s.dns.offUncertain = false
	s.dns.token++
	s.dns.mu.Unlock()
	if f != nil {
		_ = f.Close()
	}
}

// swapDNSRuntimeLocked replaces the forwarder resolver/server-name (or starts
// the first one) while keeping the TUN pool rule/relay. Old in-flight queries
// are canceled and new dials during the swap fail closed (SERVFAIL) so no query
// uses the old configuration and no direct window opens. configure is called
// with the new loopback target before the old listener closes.
func (s *Service) swapDNSRuntimeLocked(ctx context.Context, resolverURL, serverName string, configure func(target string) error) (string, error) {
	s.dns.mu.Lock()
	old := s.dns.fwd
	s.dns.applying = true
	s.dns.mu.Unlock()
	if old != nil {
		old.Invalidate()
	}
	clearApplying := func() {
		s.dns.mu.Lock()
		s.dns.applying = false
		s.dns.mu.Unlock()
	}
	f, token, err := s.newDNSForwarder(resolverURL, serverName)
	if err != nil {
		clearApplying()
		return "", err
	}
	target, err := f.Start(context.Background())
	if err != nil {
		_ = f.Close()
		clearApplying()
		return "", &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "dns.forwarder", Message: "the DNS forwarder loopback listener could not start", Err: err}
	}
	if s.dnsSwapHook != nil {
		s.dnsSwapHook()
	}
	if configure != nil {
		if err := configure(target.String()); err != nil {
			_ = f.Close()
			clearApplying()
			return "", err
		}
	}
	if old != nil {
		_ = old.Close()
	}
	s.dns.mu.Lock()
	s.dns.token = token
	s.dns.fwd = f
	s.dns.target = target.String()
	s.dns.lastFail = ""
	s.dns.applying = false
	s.dns.offUncertain = false
	s.dns.mu.Unlock()
	return target.String(), nil
}

// invalidateDNSUpstream cancels in-flight DNS queries and closes the upstream
// connection pool without stopping the listener or changing PolicyVersion.
func (s *Service) invalidateDNSUpstream() {
	s.dns.mu.Lock()
	f := s.dns.fwd
	if f != nil {
		s.dns.lastFail = ""
	}
	s.dns.mu.Unlock()
	if f != nil {
		f.Invalidate()
	}
}

// dnsSelectionChanged compares only the state the DNS-egress selector and its
// usability fence depend on. Per-sample health metrics (EWMA, counters and
// timestamps) change on every recordUsage write without changing the selected
// exit or usable-exit set; comparing them would cancel in-flight DNS queries
// and clear upstream connections under ordinary traffic.
func dnsSelectionChanged(prev, next contract.State) bool {
	return dnsSelectionChangedAt(prev, next, time.Now().UTC())
}

func (s *Service) dnsSelectionChanged(prev, next contract.State) bool {
	return dnsSelectionChangedAt(prev, next, s.now().UTC())
}

func dnsSelectionChangedAt(prev, next contract.State, now time.Time) bool {
	if prev.PolicyVersion != next.PolicyVersion ||
		prev.Mode != next.Mode ||
		prev.SelectedExit != next.SelectedExit {
		return true
	}
	return !reflect.DeepEqual(dnsSelectionProjection(prev, now), dnsSelectionProjection(next, now))
}

type dnsSelectionView struct {
	// usable lists the currently selectable exits in stable order. For a
	// manual pin only the pinned exit's selectability matters; changing an
	// unrelated exit cannot change which exit DNS dials.
	usable        []contract.ExitID
	effectiveExit contract.ExitID
}

func dnsSelectionProjection(state contract.State, now time.Time) dnsSelectionView {
	p := pool.Build(state, now)
	var view dnsSelectionView
	if state.SelectedExit != "" {
		if rec, ok := p.Record(state.SelectedExit); ok &&
			rec.Status != contract.RecordInvalid &&
			rec.Status != contract.RecordUnsupported &&
			pool.Dialable(rec) {
			view.effectiveExit = state.SelectedExit
		}
		return view
	}
	var best contract.ExitID
	bestHealthy := false
	for _, rec := range p.Records() {
		id := contract.ExitID(rec.ID)
		if !p.Usable(id) {
			continue
		}
		view.usable = append(view.usable, id)
		healthy := rec.Status == contract.RecordHealthy
		if best == "" || (healthy && !bestHealthy) {
			best = id
			bestHealthy = healthy
		}
	}
	view.effectiveExit = best
	return view
}

// ---------- TUN control seam ----------

func (s *Service) tunDNSControl() (contract.TunDNSControl, bool) {
	if s.tun == nil {
		return nil, false
	}
	ctrl, ok := s.tun.(contract.TunDNSControl)
	return ctrl, ok
}

// tunDNSEnableSettingsLocked validates the helper capability and ensures the
// forwarder is running for pool DNS. It returns nil for a legacy helper with
// DNS off so old helpers keep phase-one TUN working (§12.8).
func (s *Service) tunDNSEnableSettingsLocked(ctx context.Context, tunSt contract.TunStatus, statusErr error) (*contract.TunDNSSettings, error) {
	snap := s.Snapshot()
	if !snap.Config.DNSViaPool {
		if statusErr == nil && tunSt.DNSCapability.SupportsDNSThroughPool() {
			return &contract.TunDNSSettings{Mode: contract.DNSModeDirect}, nil
		}
		return nil, nil
	}
	if statusErr == nil && !tunSt.DNSCapability.SupportsDNSThroughPool() {
		return nil, dnsUnsupportedError()
	}
	ctrl, ok := s.tunDNSControl()
	_ = ctrl
	if !ok {
		return nil, dnsUnsupportedError()
	}
	target := s.dnsTarget()
	if target == "" {
		var err error
		target, err = s.startDNSRuntimeLocked(ctx, snap.Config.DNSResolver, snap.Config.DNSResolverServerName)
		if err != nil {
			return nil, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "dns.forwarder", Message: "the DNS forwarder loopback listener could not start", Err: err}
		}
	}
	if _, ok := contract.NormalizeLoopbackTarget(target); !ok {
		return nil, &contract.Failure{Kind: contract.Internal, Path: contract.PathLocal, Op: "dns.forwarder", Message: "the DNS forwarder target is not loopback"}
	}
	return &contract.TunDNSSettings{Mode: contract.DNSModePool, Target: target}, nil
}

func (s *Service) enableTunLocked(ctx context.Context, settings *contract.TunDNSSettings) error {
	if settings == nil {
		return s.tun.Enable(ctx)
	}
	ctrl, ok := s.tun.(contract.TunDNSControl)
	if !ok {
		return dnsUnsupportedError()
	}
	if err := ctrl.EnableWithDNS(ctx, settings); err != nil {
		if settings.Mode == contract.DNSModePool {
			var te *contract.TunError
			if errors.As(err, &te) && te.Kind == contract.Unsupported && te.Reason == contract.TunReasonHelperUnavailable {
				return dnsUnsupportedError()
			}
		}
		return err
	}
	return nil
}

// configureTunDNSWithTargetLocked sends one live tun.configure with explicit
// pool DNS fields and the current UDP mode.
func (s *Service) configureTunDNSWithTargetLocked(ctx context.Context, snap contract.Snapshot, target string) error {
	return s.configureTunDNSWithTargetModeLocked(ctx, snap, contract.DNSModePool, target)
}

func (s *Service) configureTunDNSWithTargetModeLocked(ctx context.Context, snap contract.Snapshot, mode contract.DNSMode, target string) error {
	ctrl, ok := s.tunDNSControl()
	if !ok {
		return dnsUnsupportedError()
	}
	settings := &contract.TunDNSSettings{Mode: mode, Target: target}
	if !settings.Valid() {
		return dnsUnsupportedError()
	}
	if _, err := ctrl.ConfigureWithDNS(ctx, effectiveUDPMode(snap.Config.UDPMode), settings); err != nil {
		if mode == contract.DNSModePool {
			var te *contract.TunError
			if errors.As(err, &te) && te.Kind == contract.Unsupported && te.Reason == contract.TunReasonHelperUnavailable {
				return dnsUnsupportedError()
			}
		}
		return tunOpError("dns.configure", err, true)
	}
	return nil
}

// forceConfigureTunDNSLocked reconciles an adopted/running DNS-capable helper
// with the current wish and forwarder target (for example after startup adopt
// or tun enable while TUN was already on).
func (s *Service) forceConfigureTunDNSLocked(ctx context.Context) error {
	if s.tun == nil {
		return nil
	}
	st, err := s.tun.Status(ctx)
	if err != nil || st.State != contract.TunOn {
		return nil
	}
	if !st.DNSCapability.SupportsDNSThroughPool() {
		return nil
	}
	ctrl, ok := s.tunDNSControl()
	if !ok {
		return dnsUnsupportedError()
	}
	snap := s.Snapshot()
	dnsSettings := &contract.TunDNSSettings{Mode: contract.DNSModeDirect}
	if snap.Config.DNSViaPool {
		target := s.dnsTarget()
		if target == "" {
			return &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "dns.configure", Message: "the DNS forwarder is not running"}
		}
		dnsSettings = &contract.TunDNSSettings{Mode: contract.DNSModePool, Target: target}
	}
	if _, err := ctrl.ConfigureWithDNS(ctx, effectiveUDPMode(snap.Config.UDPMode), dnsSettings); err != nil {
		if dnsSettings.Mode == contract.DNSModePool {
			var te *contract.TunError
			if errors.As(err, &te) && te.Kind == contract.Unsupported && te.Reason == contract.TunReasonHelperUnavailable {
				return dnsUnsupportedError()
			}
		}
		return tunOpError("dns.configure", err, true)
	}
	return nil
}

// dnsDoctorFinding derives the doctor `dns` check from the same authoritative
// status.dns conditions and fixed warnings. It never names the resolver URL, a
// query, a domain or an exit.
func dnsDoctorFinding(snap contract.Snapshot, st contract.DNSStatus, warnings []string) Check {
	has := func(w contract.DNSWarning) bool {
		for _, raw := range warnings {
			if raw == string(w) {
				return true
			}
		}
		return false
	}
	const resolverFix = "routelatch config set dns.resolver https://<ip-or-hostname>[:port]/<path>"
	const statusFix = "routelatch dns status"
	switch {
	case snap.State.Mode == contract.ModeStopped:
		return Check{Name: "dns", Status: "ok", Detail: "service is stopped; no DNS path is captured"}
	case st.Desired == contract.DNSModeDirect:
		return Check{Name: "dns", Status: "ok", Detail: "DNS uses the direct phase-one path"}
	case has(contract.DNSWarningPoolUnsupported):
		return Check{Name: "dns", Status: "warn",
			Detail: "DNS through the pool is not supported by this TUN/engine configuration (" + string(contract.DNSWarningPoolUnsupported) + ")",
			Fix:    "turn off engine.external or reinstall the DNS-aware TUN helper with 'routelatch tun setup', then run 'routelatch dns on'"}
	case has(contract.DNSWarningResolverMissing):
		return Check{Name: "dns", Status: "warn", Detail: "dns_resolver is missing; captured pool DNS fails closed with SERVFAIL", Fix: resolverFix}
	case has(contract.DNSWarningResolverInvalid):
		return Check{Name: "dns", Status: "warn", Detail: "dns_resolver is invalid; captured pool DNS fails closed with SERVFAIL", Fix: resolverFix}
	case has(contract.DNSWarningPoolRequiresTun):
		return Check{Name: "dns", Status: "warn", Detail: "DNS through the pool is requested but TUN is off; DNS stays direct until TUN is on", Fix: "routelatch tun on"}
	case has(contract.DNSWarningPoolUnavailable):
		return Check{Name: "dns", Status: "warn", Detail: "DNS through the pool is unavailable (" + string(st.LastError) + "); captured queries fail closed", Fix: "check 'pool list' and 'dns status'"}
	case has(contract.DNSWarningResolverTLSInvalid):
		return Check{Name: "dns", Status: "warn", Detail: "the resolver TLS certificate or IP SAN was rejected; captured queries fail closed", Fix: resolverFix}
	case has(contract.DNSWarningResolverRedirectInvalid):
		return Check{Name: "dns", Status: "warn",
			Detail: "a DoH redirect response was invalid, looped or exceeded the limit (" + string(contract.DNSWarningResolverRedirectInvalid) + "); captured queries fail closed",
			Fix:    statusFix}
	case has(contract.DNSWarningPoolModeMismatch):
		return Check{Name: "dns", Status: "warn", Detail: "the TUN DNS path does not match the requested pool path", Fix: "run 'routelatch tun off' then 'routelatch tun on' or restart RouteLatch"}
	case has(contract.DNSWarningPoolUnapprovedVisible):
		return Check{Name: "dns", Status: "warn",
			Detail: "captured DNS uses the pool (DoH); targeted mode makes unapproved destination names visible to the resolver/exit",
			Fix:    "use all-proxy if all captured DNS names must stay inside the pool, or accept this documented targeted-mode exposure"}
	case has(contract.DNSWarningPoolAllDirect):
		return Check{Name: "dns", Status: "warn",
			Detail: "captured DNS uses the pool (DoH) while traffic is direct (all-direct)",
			Fix:    "switch to targeted or all-proxy if traffic should also use the pool"}
	case st.Actual == contract.DNSActualPool && st.State == contract.DNSStateApplied:
		return Check{Name: "dns", Status: "ok", Detail: "captured DNS uses the pool (DoH)", Fix: ""}
	default:
		return Check{Name: "dns", Status: "warn", Detail: "DNS through the pool is " + string(st.State), Fix: statusFix}
	}
}

// switching udp_mode. A helper without DNS capability receives no fields (old
// helper compatibility); if pool DNS is desired on such a helper the switch
// fails closed as unsupported instead of letting the helper assume direct.
func (s *Service) tunSettingsForUDPModeLocked(st contract.TunStatus, snap contract.Snapshot) (*contract.TunDNSSettings, bool, error) {
	if st.DNSCapability.SupportsDNSThroughPool() {
		if snap.Config.DNSViaPool {
			target := s.dnsTarget()
			if target == "" {
				return nil, false, &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "dns.configure", Message: "the DNS forwarder is not running"}
			}
			settings := &contract.TunDNSSettings{Mode: contract.DNSModePool, Target: target}
			needDNS := st.DNS != contract.TunDNSPool
			return settings, needDNS, nil
		}
		settings := &contract.TunDNSSettings{Mode: contract.DNSModeDirect}
		needDNS := st.DNS != contract.TunDNSDirect
		return settings, needDNS, nil
	}
	if snap.Config.DNSViaPool {
		return nil, false, dnsUnsupportedError()
	}
	return nil, false, nil
}
