package control

import (
	"context"
	"net"
	"net/netip"
	"strconv"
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
	return conn, nil
}

// ---- service hooks for R16-J-4 (config/status) ----

// udpWarningWindow is the status visibility window; a warning is not a
// destination and is never persisted (docs/contracts.md §11.2).
const udpWarningWindow = 60 * time.Second

// currentUDPMode returns the effective persisted preference. An unknown value
// is on-block, never off (default safety, §11.2).
func (s *Service) currentUDPMode() contract.UDPMode {
	mode := s.Snapshot().Config.UDPMode
	if !mode.Valid() {
		return contract.DefaultUDPMode
	}
	return mode
}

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

// udpCountersSnapshot returns the engine-owned counters for status. A missing
// engine (no network path) is nil, never a fabricated zero (docs/contracts.md
// §11.2).
func (s *Service) udpCountersSnapshot() map[contract.UDPCounter]uint64 {
	if s.engine == nil || s.stopped {
		return nil
	}
	return s.engine.UDPCounters().Snapshot()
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
