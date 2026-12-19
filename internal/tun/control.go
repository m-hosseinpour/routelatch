package tun

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"golang.org/x/sys/unix"

	"routelatch/internal/contract"
)

const (
	// A request is one small JSON line. Anything larger is not our protocol.
	maxControlRequest = 4096
	controlTimeout    = 35 * time.Second
	controlOpTimeout  = 30 * time.Second
)

// controlRequest is the whole input surface: one fixed command. There is no
// field for an interface, route, address or domain, so a client cannot ask the
// service to act outside the pinned configuration.
type controlRequest struct {
	Cmd string `json:"cmd"`
	// UDPMode is the one validated enum `configure` accepts. It is decoded as
	// a raw string so an invalid value is rejected instead of being silently
	// normalized by UDPMode.UnmarshalJSON. A request without it defaults to
	// on-block, never direct: an older engine that does not send a mode cannot
	// turn UDP into an unproxied path.
	UDPMode string `json:"udp_mode,omitempty"`
	// DNSMode and DNSTarget are the optional validated DNS-through-pool
	// control fields for enable/configure: direct|pool and a canonical loopback
	// "ip:port" forwarder target (required for pool). They are never a resolver
	// URL, pool, exit or destination. Omission is legacy phase-one only when
	// the helper/lease has no pool requirement (docs/contracts.md §12.3.9).
	DNSMode   *string `json:"dns_mode,omitempty"`
	DNSTarget *string `json:"dns_target,omitempty"`
}

func (r controlRequest) hasDNSFields() bool {
	return r.DNSMode != nil || r.DNSTarget != nil
}

func (r controlRequest) dnsSettings() (*contract.TunDNSSettings, error) {
	if !r.hasDNSFields() {
		return nil, nil
	}
	if r.DNSMode == nil {
		return nil, errInvalidDNS
	}
	mode, ok := contract.ParseDNSMode(*r.DNSMode)
	if !ok {
		return nil, errInvalidDNS
	}
	target := ""
	if r.DNSTarget != nil {
		target = *r.DNSTarget
	}
	dns := &contract.TunDNSSettings{Mode: mode, Target: target}
	if dns.Target != "" {
		normalized, ok := contract.NormalizeLoopbackTarget(dns.Target)
		if !ok || normalized != dns.Target {
			return nil, errInvalidDNS
		}
	}
	if !dns.Valid() {
		return nil, errInvalidDNS
	}
	return dns, nil
}

type controlResponse struct {
	OK     bool               `json:"ok"`
	Error  string             `json:"error,omitempty"`
	Reason contract.TunReason `json:"reason,omitempty"`
	Status contract.TunStatus `json:"status"`
	// SocksAddress is private to the service<->engine socket. It is the
	// loopback listener target, not a destination, and never reaches public
	// status (D21).
	SocksAddress string `json:"socks_address,omitempty"`
	// UDP is the service's current route state. It travels only on the
	// private 0600 socket; the engine promotes it into public status.
	UDP *contract.TunUDPView `json:"udp,omitempty"`
	// FlushedFlows mirrors the monotonic configure total for callers that read
	// the private response directly.
	FlushedFlows uint64 `json:"flushed_flows,omitempty"`
	// DNSHints carries passive DNS hints only on the private socket for the
	// dns_hints command. It is never part of public status.
	DNSHints []contract.TunDNSHint `json:"dns_hints,omitempty"`
	// DNSCapability is private to the service<->engine socket; an old helper
	// omits it and the engine treats absence as no pool-DNS support (§12.8).
	DNSCapability contract.TunHelperCapability `json:"dns_capability,omitempty"`
}

func (s *Service) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(controlTimeout))
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return
	}
	uid, err := peerUID(uc)
	if err != nil {
		s.log.Printf("control: peer credentials unavailable")
		return
	}
	if uid != s.cfg.AllowedUID {
		// The rejection is reported by code only; the peer uid is not a
		// destination and never reaches status.
		_ = json.NewEncoder(conn).Encode(controlResponse{OK: false, Error: "peer_uid_rejected", Status: s.currentStatus(), SocksAddress: s.cfg.SocksAddress, DNSCapability: contract.TunHelperCapabilityDNSV1})
		return
	}

	var req controlRequest
	dec := json.NewDecoder(io.LimitReader(conn, maxControlRequest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		_ = json.NewEncoder(conn).Encode(controlResponse{OK: false, Error: "bad_request", Status: s.currentStatus(), SocksAddress: s.cfg.SocksAddress, DNSCapability: contract.TunHelperCapabilityDNSV1})
		return
	}

	opCtx, cancel := context.WithTimeout(context.Background(), controlOpTimeout)
	defer cancel()

	var opErr error
	var dnsHints []contract.TunDNSHint
	switch req.Cmd {
	case "status":
		// Status takes only mu so a concurrent configure flush stays visible
		// as udp_state=applying.
		if req.hasDNSFields() {
			opErr = errInvalidDNS
		}
	case "dns_hints":
		if req.hasDNSFields() {
			opErr = errInvalidDNS
			break
		}
		dnsHints = s.dnsHints()
	case "configure":
		mode := contract.DefaultUDPMode
		if req.UDPMode != "" {
			var ok bool
			mode, ok = contract.ParseUDPMode(req.UDPMode)
			if !ok {
				opErr = errInvalidMode
				break
			}
		}
		dns, err := req.dnsSettings()
		if err != nil {
			opErr = err
			break
		}
		_, opErr = s.ConfigureWithDNS(opCtx, mode, dns)
	default:
		s.opMu.Lock()
		s.mu.Lock()
		switch req.Cmd {
		case "enable":
			dns, err := req.dnsSettings()
			if err != nil {
				opErr = err
				break
			}
			opErr = s.enableWithDNSLocked(opCtx, dns)
		case "disable":
			if req.hasDNSFields() {
				opErr = errInvalidDNS
				break
			}
			opErr = s.disableLocked(opCtx)
		default:
			opErr = errUnknownCommand
		}
		s.mu.Unlock()
		s.opMu.Unlock()
	}
	st := s.currentStatus()
	udp := st.UDPView
	var flushed uint64
	if udp != nil {
		flushed = udp.FlushedFlows
	}

	resp := controlResponse{OK: opErr == nil, Status: st, SocksAddress: s.cfg.SocksAddress, UDP: udp, FlushedFlows: flushed, DNSHints: dnsHints, DNSCapability: contract.TunHelperCapabilityDNSV1}
	if opErr != nil {
		if errors.Is(opErr, errUnknownCommand) {
			resp.Error = "unknown_command"
		} else if errors.Is(opErr, errInvalidMode) || errors.Is(opErr, errInvalidDNS) {
			resp.Error = "bad_request"
		} else {
			resp.Error, resp.Reason = serviceErrorCode(opErr)
		}
	}
	// An explicit disable always ends the process, even if the client
	// disconnected before the response. Otherwise a timed-out client would
	// leave a stopped service alive with a core already run, unable to enable
	// again without a process restart.
	_ = json.NewEncoder(conn).Encode(resp)
	if req.Cmd == "disable" && s.exitOnOff {
		s.requestExit(opErr)
	}
}

var (
	errUnknownCommand = errors.New("unknown TUN control command")
	errInvalidMode    = errors.New("invalid udp_mode")
	errInvalidDNS     = errors.New("invalid dns_mode or loopback dns_target")
)

func (s *Service) currentStatus() contract.TunStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func peerUID(conn *net.UnixConn) (int, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, err
	}
	var uid = -1
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if err != nil {
			credErr = err
			return
		}
		uid = int(cred.Uid)
	}); err != nil {
		return -1, err
	}
	return uid, credErr
}
