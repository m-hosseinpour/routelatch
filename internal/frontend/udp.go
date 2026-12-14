package frontend

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"time"

	socks5 "github.com/things-go/go-socks5"
	"github.com/things-go/go-socks5/statute"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/routing"
)

// SOCKS5 UDP data path (docs/contracts.md §11.4, §11.7, §11.8).
//
// The library's default associate handler is never used: it opens a real socket
// and logs client and destination addresses. This relay is controlled instead.
// It binds one relay socket per association to concrete loopback, binds the
// association to the TCP peer, pins the first observed source port for a
// wildcard request, drops FRAG != 0, normalizes every header destination,
// decides with the current policy version and registers each flow as
// socks5_udp. Nothing here logs, persists or exposes a destination (D21).

const (
	// UDPDirectFallbackReason marks a flow that the router sent to the pool but
	// the pool/exit/pin/payload path could not carry in on-fallback mode. The
	// flow stays direct for its lifetime (D43/D44, §11.4). It is a Decision
	// reason stored in memory and in the private registry only.
	UDPDirectFallbackReason contract.DecisionReason = "udp_direct_fallback"
	// UDPUnapprovedDirectReason marks a targeted flow whose identity is IP-only
	// or unapproved, so the matrix sends it direct. It is distinct from the
	// fallback reason so status/reasons never claim a pool failure happened.
	UDPUnapprovedDirectReason contract.DecisionReason = "udp_unapproved_direct"
	// UDPECHIPOnlyReason marks a flow that stayed IP-only because a QUIC
	// Initial was incomplete or ECH-protected. The outer SNI is never used.
	UDPECHIPOnlyReason contract.DecisionReason = "udp_ech_ip_only"
	// UDPDNSDirectReason marks the documented always-direct port 53 path.
	UDPDNSDirectReason contract.DecisionReason = "udp_dns_direct"
)

// UDPSniffResult is one datagram-driven policy identity. A non-empty Domain is
// a complete, ECH-free QUIC ClientHello SNI; anything else stays IP-only.
type UDPSniffResult struct {
	Domain string
	Done   bool
}

// UDPSniffer is the narrow seam over the engine's QUIC sniffer. One sniffer
// belongs to one flow and is used only by that flow's goroutine.
type UDPSniffer interface {
	Offer(datagram []byte) UDPSniffResult
	Deadline() time.Time
	Finish() UDPSniffResult
}

// UDPEngine opens one UDP flow through one explicitly selected exit.
type UDPEngine interface {
	OpenUDPFlow(ctx context.Context, req engineUDPFlowRequest) (engineUDPFlow, error)
}

// UDPSelector applies the TCP pool/manual-pin selection to a UDP flow.
type UDPSelector interface {
	SelectUDPExit(ctx context.Context, req contract.PoolDialRequest) (contract.ExitID, error)
}

// UDPFailoverSelector is the optional read-only selection path for the opt-in
// pre-send failover (D69). A selector that does not implement it disables the
// retry instead of falling back to the mutating selection path.
type UDPFailoverSelector interface {
	PreviewUDPExit(ctx context.Context, req contract.PoolDialRequest, exclude contract.ExitID) (contract.ExitID, error)
}

// UDPDirectDialer opens one direct, connected UDP socket. The production
// implementation resolves locally (D15) and binds through the egress
// controller so TUN mode stays outside the tunnel (§10.6).
//
// The connected path is still used for loopback and for explicit SOCKS
// clients that sent a domain header, but an IP destination on the TUN path
// uses UDPAssociationDialer when the dialer supports it (see below).
type UDPDirectDialer interface {
	DialUDP(ctx context.Context, dst contract.Destination) (net.Conn, error)
}

// UDPDirectSession is one unconnected direct UDP socket shared by every direct
// flow of a SOCKS association. One association corresponds to one source
// socket of the TUN client, so sharing the socket preserves endpoint-
// independent NAT mapping: STUN sees the same public port that the peer and
// the JVB later use (docs/contracts.md §11.4). A per-destination connected
// socket would allocate a new mapping per destination and break ICE.
//
// Send takes a resolved IP destination; Receive reports the source so the
// association can route the datagram to the matching flow, or forward it to
// the pinned client when the peer address is new (a peer-reflexive ICE
// candidate). Session owns no policy, registry entry or persisted state.
type UDPDirectSession interface {
	Send(dst contract.Destination, payload []byte, deadline time.Time) error
	Receive(buf []byte, deadline time.Time) (int, contract.Destination, error)
	Close() error
}

// UDPAssociationDialer is the optional full-cone direct path. A dialer that
// does not implement it keeps the connected per-flow behavior, which is
// correct for loopback and domain headers but not for ICE.
type UDPAssociationDialer interface {
	OpenUDPAssociation(ctx context.Context, ipv6 bool) (UDPDirectSession, error)
}

// UDPCounterSink accepts the engine-owned UDP counters the frontend classifies.
// The engine's own UDPCounters implements it.
type UDPCounterSink interface {
	Add(counter contract.UDPCounter, n uint64)
}

// SelfPorts is the shared set of RouteLatch's own loopback ports. It holds the
// two traffic listener ports and every live SOCKS UDP relay port. The UDP path
// consults it before deciding, and the direct UDP dialer consults it after a
// local resolve, so neither can loop into a relay or listener (§11.4).
type SelfPorts struct {
	mu    sync.RWMutex
	ports map[uint16]struct{}
}

// NewSelfPorts returns a set seeded with ports.
func NewSelfPorts(ports []uint16) *SelfPorts {
	s := &SelfPorts{ports: make(map[uint16]struct{}, len(ports))}
	for _, port := range ports {
		s.Add(port)
	}
	return s
}

// Add records port and reports whether it was new.
func (s *SelfPorts) Add(port uint16) bool {
	if s == nil || port == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ports == nil {
		s.ports = make(map[uint16]struct{})
	}
	if _, ok := s.ports[port]; ok {
		return false
	}
	s.ports[port] = struct{}{}
	return true
}

// Remove forgets port. It is used when a relay socket closes.
func (s *SelfPorts) Remove(port uint16) {
	if s == nil || port == 0 {
		return
	}
	s.mu.Lock()
	delete(s.ports, port)
	s.mu.Unlock()
}

// Contains reports whether port is one of our ports.
func (s *SelfPorts) Contains(port uint16) bool {
	if s == nil || port == 0 {
		return false
	}
	s.mu.RLock()
	_, ok := s.ports[port]
	s.mu.RUnlock()
	return ok
}

// UDPRelayPorts returns the live relay ports (tests and doctor use it).
func (s *SelfPorts) UDPRelayPorts() []uint16 {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	out := make([]uint16, 0, len(s.ports))
	for port := range s.ports {
		out = append(out, port)
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// udpAssociation is one accepted SOCKS5 UDP ASSOCIATE control connection.
type udpAssociation struct {
	f      *Frontend
	id     contract.UDPAssociationID
	ctx    context.Context
	cancel context.CancelFunc
	relay  *net.UDPConn

	peerIP       netip.Addr
	explicitPort uint16

	mu            sync.Mutex
	pinnedPort    uint16
	clientAddr    *net.UDPAddr
	flows         map[contract.UDPFlowKey]*udpFlow
	closed        bool
	relayPort     uint16
	selfPortAdded bool

	// directMu guards the lazily opened full-cone sessions. There is at most
	// one per address family: a process has one NAT mapping per source socket
	// and family, so every direct IP flow of this association shares it.
	directMu sync.Mutex
	direct   [2]UDPDirectSession
}

// associate is the WithAssociateHandle callback. It answers 0x07 in off mode
// and before any socket exists, then relays until the TCP control connection
// closes.
func (s *socksConn) associate(_ context.Context, writer io.Writer, req *socks5.Request) error {
	f := s.f
	if !f.udpRelayAvailable() {
		return socks5.SendReply(writer, statute.RepCommandNotSupported, nil)
	}
	tcpPeer, ok := req.RemoteAddr.(*net.TCPAddr)
	if !ok || tcpPeer.IP == nil {
		return socks5.SendReply(writer, statute.RepServerFailure, nil)
	}
	peerIP, ok := netip.AddrFromSlice(tcpPeer.IP)
	if !ok {
		return socks5.SendReply(writer, statute.RepServerFailure, nil)
	}
	peerIP = peerIP.Unmap()

	var explicitPort uint16
	if src := req.RawDestAddr; src != nil {
		if src.FQDN != "" {
			// A UDP association source must be an IP literal; a domain here
			// would require a lookup that we never perform.
			return socks5.SendReply(writer, statute.RepAddrTypeNotSupported, nil)
		}
		if src.IP != nil {
			ip, ok := netip.AddrFromSlice(src.IP)
			if !ok {
				return socks5.SendReply(writer, statute.RepAddrTypeNotSupported, nil)
			}
			ip = ip.Unmap()
			if !ip.IsUnspecified() && ip != peerIP {
				// The association belongs to the TCP peer; it cannot announce a
				// different source address (§11.4).
				return socks5.SendReply(writer, statute.RepServerFailure, nil)
			}
		}
		if src.Port < 0 || src.Port > 65535 {
			return socks5.SendReply(writer, statute.RepServerFailure, nil)
		}
		explicitPort = uint16(src.Port)
	}

	bindIP := net.IPv4(127, 0, 0, 1)
	if local, ok := req.LocalAddr.(*net.TCPAddr); ok && local.IP != nil {
		if ip, ok := netip.AddrFromSlice(local.IP); ok && ip.Unmap().Is6() {
			bindIP = net.IPv6loopback
		}
	}
	relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: bindIP})
	if err != nil {
		return socks5.SendReply(writer, statute.RepServerFailure, nil)
	}
	relayAddr, ok := relay.LocalAddr().(*net.UDPAddr)
	if !ok || relayAddr.IP == nil || !relayAddr.IP.IsLoopback() || relayAddr.Port == 0 {
		_ = relay.Close()
		return socks5.SendReply(writer, statute.RepServerFailure, nil)
	}
	if !f.addUDPAssociation(peerIP, explicitPort, relay, uint16(relayAddr.Port)) {
		_ = relay.Close()
		return socks5.SendReply(writer, statute.RepServerFailure, nil)
	}

	if err := socks5.SendReply(writer, statute.RepSuccess, relayAddr); err != nil {
		f.removeUDPAssociationByRelay(uint16(relayAddr.Port))
		_ = relay.Close()
		return err
	}
	assoc := f.lookupUDPAssociation(uint16(relayAddr.Port))
	if assoc == nil {
		_ = relay.Close()
		return nil
	}
	// The library closes the TCP control connection when this handler returns.
	// Reading it is the only portable "association closed" signal; anything a
	// client sends there is discarded, not interpreted.
	go func() {
		_, _ = io.Copy(io.Discard, req.Reader)
		assoc.close()
	}()
	assoc.serve()
	return nil
}

func (f *Frontend) udpRelayAvailable() bool {
	if f.udpModeValue() == contract.UDPModeOff {
		return false
	}
	return f.opts.UDPEngine != nil && f.opts.UDPDirect != nil && f.opts.UDPSelector != nil
}

// addUDPAssociation registers one association if the per-peer cap allows and
// the UDP path is still on. It is one atomic step against a mode switch.
func (f *Frontend) addUDPAssociation(peer netip.Addr, explicitPort uint16, relay *net.UDPConn, relayPort uint16) bool {
	f.udpMu.Lock()
	defer f.udpMu.Unlock()
	if f.udpModeValue() == contract.UDPModeOff {
		return false
	}
	key := peer.String()
	if f.udpPeers[key] >= contract.MaxUDPAssociationsPerPeer {
		return false
	}
	if f.udpAssocs == nil {
		f.udpAssocs = make(map[uint16]*udpAssociation)
	}
	ctx, cancel := context.WithCancel(f.baseCtx)
	assoc := &udpAssociation{
		f: f, id: contract.UDPAssociationID(f.udpNextAssoc.Add(1)),
		ctx: ctx, cancel: cancel, relay: relay, peerIP: peer,
		explicitPort: explicitPort, flows: make(map[contract.UDPFlowKey]*udpFlow),
		relayPort: relayPort,
	}
	f.udpAssocs[relayPort] = assoc
	f.udpPeers[key]++
	if f.opts.SelfPorts != nil {
		assoc.selfPortAdded = f.opts.SelfPorts.Add(relayPort)
	}
	return true
}

func (f *Frontend) lookupUDPAssociation(relayPort uint16) *udpAssociation {
	f.udpMu.Lock()
	defer f.udpMu.Unlock()
	return f.udpAssocs[relayPort]
}

// removeUDPAssociationByRelay drops an association whose reply failed before
// serve began.
func (f *Frontend) removeUDPAssociationByRelay(relayPort uint16) {
	f.udpMu.Lock()
	assoc := f.udpAssocs[relayPort]
	delete(f.udpAssocs, relayPort)
	key := ""
	if assoc != nil {
		key = assoc.peerIP.String()
		if f.udpPeers[key] <= 1 {
			delete(f.udpPeers, key)
		} else {
			f.udpPeers[key]--
		}
	}
	f.udpMu.Unlock()
	if assoc != nil && assoc.selfPortAdded && f.opts.SelfPorts != nil {
		f.opts.SelfPorts.Remove(relayPort)
	}
}

func (f *Frontend) detachUDPAssociation(assoc *udpAssociation) {
	f.udpMu.Lock()
	if f.udpAssocs[assoc.relayPort] == assoc {
		delete(f.udpAssocs, assoc.relayPort)
	}
	key := assoc.peerIP.String()
	if f.udpPeers[key] <= 1 {
		delete(f.udpPeers, key)
	} else {
		f.udpPeers[key]--
	}
	f.udpMu.Unlock()
	if assoc.selfPortAdded && f.opts.SelfPorts != nil {
		f.opts.SelfPorts.Remove(assoc.relayPort)
	}
}

// closeUDPAll closes every association, used by Stop and by a switch to off.
func (f *Frontend) closeUDPAll() int {
	f.udpMu.Lock()
	list := make([]*udpAssociation, 0, len(f.udpAssocs))
	for _, assoc := range f.udpAssocs {
		list = append(list, assoc)
	}
	f.udpMu.Unlock()
	total := 0
	for _, assoc := range list {
		total += assoc.close()
	}
	return total
}

// ApplyUDPMode applies a live udp_mode switch to the already accepted relay.
// off closes every association and refuses new ASSOCIATE requests;
// on-fallback -> on-block closes the flows that had fallen back to direct,
// because their class/decision is no longer allowed. It returns a CloseReport
// whose counts are flow/association closes and the flows still open.
func (f *Frontend) ApplyUDPMode(ctx context.Context, next contract.UDPMode) (contract.CloseReport, error) {
	if !next.Valid() {
		return contract.CloseReport{}, errors.New("frontend: invalid udp mode")
	}
	if err := ctx.Err(); err != nil {
		return contract.CloseReport{}, err
	}
	f.udpMu.Lock()
	prev := f.udpModeValue()
	f.udpMode.Store(next)
	var associations []*udpAssociation
	switch {
	case next == contract.UDPModeOff:
		for _, assoc := range f.udpAssocs {
			associations = append(associations, assoc)
		}
	case prev == contract.UDPModeOnFallback && next == contract.UDPModeOnBlock:
		for _, assoc := range f.udpAssocs {
			associations = append(associations, assoc)
		}
	}
	f.udpMu.Unlock()

	report := contract.CloseReport{Cause: contract.CloseModeSwitch}
	for _, assoc := range associations {
		if next == contract.UDPModeOff {
			report.Closed += assoc.close()
			continue
		}
		report.Closed += assoc.closeFallbackFlows()
	}
	report.Kept = int(f.udpFlowCount.Load())
	return report, nil
}

// closeFallbackFlows closes only the flows pinned to direct by on-fallback.
func (a *udpAssociation) closeFallbackFlows() int {
	a.mu.Lock()
	list := make([]*udpFlow, 0, len(a.flows))
	for _, fl := range a.flows {
		if fl.isFallback() {
			list = append(list, fl)
		}
	}
	a.mu.Unlock()
	for _, fl := range list {
		fl.close()
	}
	return len(list)
}

// acceptSource enforces the peer/source binding and pins the first source port
// of a wildcard association (§11.4).
func (a *udpAssociation) acceptSource(src *net.UDPAddr) bool {
	if src == nil {
		return false
	}
	ip, ok := netip.AddrFromSlice(src.IP)
	if !ok || ip.Unmap() != a.peerIP {
		return false
	}
	port := uint16(src.Port)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return false
	}
	if a.explicitPort != 0 && port != a.explicitPort {
		return false
	}
	if a.pinnedPort == 0 {
		a.pinnedPort = port
		a.clientAddr = &net.UDPAddr{IP: append(net.IP(nil), src.IP...), Port: src.Port}
		return true
	}
	return port == a.pinnedPort
}

func (a *udpAssociation) client() *net.UDPAddr {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.clientAddr == nil {
		return nil
	}
	return &net.UDPAddr{IP: append(net.IP(nil), a.clientAddr.IP...), Port: a.clientAddr.Port}
}

// directSessionFor returns the association's shared direct session for dst,
// opening it on first use. It reports false when the connected per-flow path
// must be kept: a loopback destination (the egress bind must not apply), a
// domain header (the SOCKS exchange keeps its domain), or a dialer without the
// full-cone extension.
func (a *udpAssociation) directSessionFor(ctx context.Context, dst contract.Destination) (UDPDirectSession, bool, error) {
	dialer, ok := a.f.opts.UDPDirect.(UDPAssociationDialer)
	if !ok || dst.Kind != contract.DestIP || dst.Addr.IsLoopback() {
		return nil, false, nil
	}
	ipv6 := dst.Addr.Is6()
	index := 0
	if ipv6 {
		index = 1
	}

	a.directMu.Lock()
	defer a.directMu.Unlock()
	if a.direct[index] != nil {
		return a.direct[index], true, nil
	}
	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return nil, false, errors.New("udp association is closed")
	}
	session, err := dialer.OpenUDPAssociation(ctx, ipv6)
	if err != nil {
		return nil, false, err
	}
	if session == nil {
		return nil, false, errors.New("direct UDP association returned no session")
	}
	// A close that raced the open must not leave a reader and socket behind.
	a.mu.Lock()
	closed = a.closed
	a.mu.Unlock()
	if closed {
		_ = session.Close()
		return nil, false, errors.New("udp association is closed")
	}
	a.direct[index] = session
	go a.serveDirect(session)
	return session, true, nil
}

// serveDirect reads replies from the shared socket. Every datagram is routed
// back to the client with its real source as the SOCKS header. A reply from a
// known flow uses that flow's policy head (a domain for an explicit SOCKS
// client); an unknown source is a peer-reflexive ICE candidate and is still
// delivered, which is what makes the shared socket a full-cone mapping.
func (a *udpAssociation) serveDirect(session UDPDirectSession) {
	defer a.dropDirectSession(session)
	buf := make([]byte, 64<<10)
	for {
		n, src, err := session.Receive(buf, time.Time{})
		if err != nil {
			return
		}
		if n <= 0 {
			continue
		}
		a.deliverDirect(src, buf[:n])
	}
}

// dropDirectSession clears a session whose reader stopped so a later flow of
// the same association opens a fresh socket instead of reusing a dead one.
// closeDirectSessions already removed and closed it on association close; the
// slot check makes the two owners idempotent.
func (a *udpAssociation) dropDirectSession(session UDPDirectSession) {
	a.directMu.Lock()
	removed := false
	for i, candidate := range a.direct {
		if candidate == session {
			a.direct[i] = nil
			removed = true
		}
	}
	a.directMu.Unlock()
	if removed {
		_ = session.Close()
	}
}

func (a *udpAssociation) deliverDirect(src contract.Destination, payload []byte) {
	a.mu.Lock()
	closed := a.closed
	fl := a.flows[contract.UDPFlowKey{Association: a.id, Header: src}]
	if fl != nil {
		fl.mu.Lock()
		// A datagram on the shared mapping belongs to a shared direct flow.
		// A pool flow or a flow that has not committed its route must not
		// bypass the "some shared direct flow is still live" gate below.
		keep := !fl.closed && fl.route == udpRouteDirectShared
		fl.mu.Unlock()
		if !keep {
			fl = nil
		}
	}
	liveShared := false
	if fl == nil && !closed {
		// A peer-reflexive source is not a flow, but it is only meaningful
		// while this association still carries a live shared direct flow. A
		// sweep that closed every such flow must not keep delivering replies
		// on the old mapping.
		for _, candidate := range a.flows {
			candidate.mu.Lock()
			live := !candidate.closed && candidate.route == udpRouteDirectShared
			candidate.mu.Unlock()
			if live {
				liveShared = true
				break
			}
		}
	}
	a.mu.Unlock()
	if closed || (fl == nil && !liveShared) {
		return
	}
	header := src
	if fl != nil {
		fl.touch()
		header = fl.head
	}
	a.reply(header, payload)
}

// closeDirectSessions closes the shared sockets of this association. It is
// called after the association is marked closed; the readers exit on Close.
func (a *udpAssociation) closeDirectSessions() {
	a.directMu.Lock()
	sessions := a.direct
	a.direct = [2]UDPDirectSession{}
	a.directMu.Unlock()
	for _, session := range sessions {
		if session != nil {
			_ = session.Close()
		}
	}
}

// serve reads client datagrams until the relay closes.
func (a *udpAssociation) serve() {
	buf := make([]byte, 64<<10)
	for {
		n, src, err := a.relay.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n <= 0 || !a.acceptSource(src) {
			continue
		}
		if n < 4 || buf[0] != 0 || buf[1] != 0 {
			continue
		}
		if buf[2] != 0 {
			// The pilot never reassembles; any fragment marker is dropped and
			// counted before the address is even considered (§11.4).
			a.f.count(contract.UDPCounterBlockedFrag, 1)
			continue
		}
		header, payload, _, ok := parseSOCKS5UDPDatagram(buf[:n])
		if !ok {
			continue
		}
		a.dispatch(header, payload)
	}
}

// dispatch finds or creates the flow for one normalized header destination and
// queues the datagram. It never blocks the association's read loop.
func (a *udpAssociation) dispatch(header contract.Destination, payload []byte) {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return
	}
	key := contract.UDPFlowKey{Association: a.id, Header: header}
	fl := a.flows[key]
	if fl == nil {
		if len(a.flows) >= contract.MaxUDPFlowsPerAssociation || !a.f.acquireUDPFlow() {
			a.mu.Unlock()
			a.f.count(contract.UDPCounterBlockedPool, 1)
			return
		}
		fl = newUDPFlow(a, key, header)
		a.flows[key] = fl
		go fl.run()
	}
	a.mu.Unlock()
	fl.enqueue(payload)
}

func (a *udpAssociation) removeFlow(key contract.UDPFlowKey, fl *udpFlow) {
	a.mu.Lock()
	if a.flows[key] == fl {
		delete(a.flows, key)
	}
	a.mu.Unlock()
}

func (a *udpAssociation) close() int {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return 0
	}
	a.closed = true
	flows := make([]*udpFlow, 0, len(a.flows))
	for _, fl := range a.flows {
		flows = append(flows, fl)
	}
	a.mu.Unlock()

	a.cancel()
	_ = a.relay.Close()
	a.closeDirectSessions()
	for _, fl := range flows {
		fl.close()
	}
	a.f.detachUDPAssociation(a)
	return len(flows)
}

// reply writes one SOCKS5 UDP response datagram to the pinned client source.
// For a known flow the header is that flow's policy head (the dial destination
// the client sent to, or its domain for an explicit SOCKS client); a
// peer-reflexive reply carries its real source address. A sniffed policy domain
// is never used as a header.
func (a *udpAssociation) reply(header contract.Destination, payload []byte) {
	client := a.client()
	if client == nil {
		return
	}
	datagram, ok := encodeSOCKS5UDPDatagram(header, payload)
	if !ok {
		return
	}
	_ = a.relay.SetWriteDeadline(time.Now().Add(contract.LocalCloseDeadline))
	_, _ = a.relay.WriteToUDP(datagram, client)
}

// parseSOCKS5UDPDatagram validates RSV/FRAG/ATYP and returns the normalized
// header destination plus payload. A malformed datagram is dropped.
func parseSOCKS5UDPDatagram(p []byte) (contract.Destination, []byte, bool, bool) {
	if len(p) < 4 || p[0] != 0 || p[1] != 0 {
		return contract.Destination{}, nil, false, false
	}
	frag := p[2] != 0
	atyp := p[3]
	pos := 4
	var host string
	switch atyp {
	case 0x01:
		if len(p) < pos+4+2 {
			return contract.Destination{}, nil, false, false
		}
		addr, ok := netip.AddrFromSlice(p[pos : pos+4])
		if !ok {
			return contract.Destination{}, nil, false, false
		}
		host = addr.Unmap().String()
		pos += 4
	case 0x04:
		if len(p) < pos+16+2 {
			return contract.Destination{}, nil, false, false
		}
		addr, ok := netip.AddrFromSlice(p[pos : pos+16])
		if !ok {
			return contract.Destination{}, nil, false, false
		}
		host = addr.Unmap().String()
		pos += 16
	case 0x03:
		if len(p) < pos+1 {
			return contract.Destination{}, nil, false, false
		}
		l := int(p[pos])
		pos++
		if l == 0 || len(p) < pos+l+2 {
			return contract.Destination{}, nil, false, false
		}
		host = string(p[pos : pos+l])
		pos += l
	default:
		return contract.Destination{}, nil, false, false
	}
	port := binary.BigEndian.Uint16(p[pos : pos+2])
	pos += 2
	if port == 0 {
		return contract.Destination{}, nil, false, false
	}
	// routing.NormalizeDestination is the single normalizer (§1.2); it never
	// resolves and never echoes the input in a failure.
	dst, err := routing.NormalizeDestination(net.JoinHostPort(host, strconv.Itoa(int(port))))
	if err != nil || dst.Port != port || dst.Kind == contract.DestCIDR {
		return contract.Destination{}, nil, false, false
	}
	return dst, p[pos:], frag, true
}

// encodeSOCKS5UDPDatagram builds a SOCKS5 UDP response header for dst.
func encodeSOCKS5UDPDatagram(dst contract.Destination, payload []byte) ([]byte, bool) {
	var addr []byte
	switch dst.Kind {
	case contract.DestDomain:
		if len(dst.Host) == 0 || len(dst.Host) > 255 {
			return nil, false
		}
		addr = append(addr, 0x03, byte(len(dst.Host)))
		addr = append(addr, dst.Host...)
	case contract.DestIP:
		ip := dst.Addr.Unmap()
		if ip.Is4() {
			b := ip.As4()
			addr = append(addr, 0x01)
			addr = append(addr, b[:]...)
		} else if ip.Is6() {
			b := ip.As16()
			addr = append(addr, 0x04)
			addr = append(addr, b[:]...)
		} else {
			return nil, false
		}
	default:
		return nil, false
	}
	out := make([]byte, 0, 3+len(addr)+2+len(payload))
	out = append(out, 0, 0, 0)
	out = append(out, addr...)
	out = binary.BigEndian.AppendUint16(out, dst.Port)
	out = append(out, payload...)
	return out, true
}

// ---- per-flow relay ----

type udpRoute uint8

const (
	udpRouteNone udpRoute = iota
	udpRoutePool
	udpRouteDirect
	// udpRouteDirectShared is a direct IP flow carried by the association's
	// shared unconnected socket. It exists so the route owner can be cleared
	// on close/mode switch without closing a socket other flows still use.
	udpRouteDirectShared
)

// isDirect reports whether route is one of the two direct variants.
func (r udpRoute) isDirect() bool {
	return r == udpRouteDirect || r == udpRouteDirectShared
}

type udpFlow struct {
	a    *udpAssociation
	f    *Frontend
	key  contract.UDPFlowKey
	head contract.Destination // normalized SOCKS header destination = dial target

	ctx    context.Context
	cancel context.CancelFunc
	in     chan []byte

	// decision is written by the flow goroutine only; mu protects the fields a
	// close or a mode switch reads concurrently. close is the single owner of
	// the live-route invariant: it sets closed and route=none with the route
	// handles nil, all under mu, so a datagram that races an external close is
	// dropped instead of reaching a half-cleared route.
	mu       sync.Mutex
	decision contract.Decision
	fallback bool
	closed   bool

	policyDst  contract.Destination
	route      udpRoute
	handle     contract.ConnHandle
	engineFlow engineUDPFlow
	eb         net.Conn
	ds         UDPDirectSession
	gen        uint64
	stopWatch  func() bool
	failCh     chan uint64
	activity   chan struct{}

	closeOnce sync.Once
}

func newUDPFlow(a *udpAssociation, key contract.UDPFlowKey, head contract.Destination) *udpFlow {
	ctx, cancel := context.WithCancel(a.ctx)
	return &udpFlow{
		a: a, f: a.f, key: key, head: head,
		ctx: ctx, cancel: cancel, in: make(chan []byte, contract.UDPFlowQueueDepth),
		failCh: make(chan uint64, 1), activity: make(chan struct{}, 1),
	}
}

func (fl *udpFlow) enqueue(payload []byte) {
	buf := make([]byte, len(payload))
	copy(buf, payload)
	select {
	case fl.in <- buf:
	default:
		// Queue overflow drops the datagram and is counted without a
		// destination. The flow's route decides which documented pool/direct
		// counter names the drop. A flow already closed by a sweep or the
		// association counts only the close (CloseReport), not a datagram.
		fl.mu.Lock()
		route, closed := fl.route, fl.closed
		fl.mu.Unlock()
		if closed {
			return
		}
		switch {
		case route.isDirect():
			fl.f.count(contract.UDPCounterBlockedDirectRejected, 1)
		default:
			fl.f.count(contract.UDPCounterBlockedPool, 1)
		}
	}
}

func (fl *udpFlow) isFallback() bool {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	return fl.fallback
}

// markFallback publishes the direct-fallback class before the direct socket is
// opened. A mode sweep matches flows by that class (isFallback), so marking it
// first lets on-fallback -> on-block close a flow while its route setup is
// still in flight instead of missing it and letting the route commit afterwards
// (docs/contracts.md §11.4, D13).
func (fl *udpFlow) markFallback() {
	fl.mu.Lock()
	fl.fallback = true
	fl.mu.Unlock()
}

// udpRoutePermitted reports whether mode still allows a committed route. A
// direct route that exists only because of an on-fallback pool failure is not
// permitted once the mode changes; off permits nothing.
func udpRoutePermitted(mode contract.UDPMode, route udpRoute, fallback bool) bool {
	switch mode {
	case contract.UDPModeOnFallback:
		return route == udpRoutePool || route.isDirect()
	case contract.UDPModeOnBlock:
		return route == udpRoutePool || (route.isDirect() && !fallback)
	}
	return false
}

func (fl *udpFlow) run() {
	defer fl.close()
	policyDst, pending, ipOnly, ok := fl.sniff()
	if !ok {
		return
	}
	if !fl.admit(policyDst, pending, ipOnly) {
		return
	}
	for _, datagram := range pending {
		if !fl.send(datagram) {
			return
		}
	}
	idle := time.NewTimer(fl.f.udpIdle)
	defer idle.Stop()
	for {
		select {
		case <-fl.ctx.Done():
			return
		case datagram := <-fl.in:
			if !fl.send(datagram) {
				return
			}
		case <-fl.activity:
			if !idle.Stop() {
				select {
				case <-idle.C:
				default:
				}
			}
			idle.Reset(fl.f.udpIdle)
		case gen := <-fl.failCh:
			fl.mu.Lock()
			current := fl.gen
			fl.mu.Unlock()
			if gen != current {
				continue
			}
			// A downstream read failure cannot recover the datagrams already
			// lost, so it ends the flow; only pool setup/egress limitations use
			// the on-fallback direct path.
			return
		case <-idle.C:
			return
		}
	}
}

func (fl *udpFlow) touch() {
	select {
	case fl.activity <- struct{}{}:
	default:
	}
}

// sniff buffers the first datagrams of an IP-header flow until the engine's
// QUIC sniffer proves a domain or the 4-datagram/8KiB/10ms budget expires. An
// explicit domain header is already an identity and is not sniffed. The final
// bool reports an IP-only identity: a sniff was attempted but ECH, an unknown
// version or an incomplete/split Initial left no provable domain, so the outer
// SNI is never used (docs/contracts.md §11.6).
func (fl *udpFlow) sniff() (contract.Destination, [][]byte, bool, bool) {
	var first []byte
	select {
	case first = <-fl.in:
	case <-fl.ctx.Done():
		return contract.Destination{}, nil, false, false
	}
	if fl.head.Kind == contract.DestDomain || fl.f.opts.NewSniffer == nil {
		return fl.head, [][]byte{first}, false, true
	}
	sn := fl.f.opts.NewSniffer()
	if sn == nil {
		return fl.head, [][]byte{first}, false, true
	}
	pending := [][]byte{first}
	res := sn.Offer(first)
	for !res.Done {
		wait := time.Until(sn.Deadline())
		if wait <= 0 {
			res = sn.Finish()
			break
		}
		timer := time.NewTimer(wait)
		select {
		case d := <-fl.in:
			pending = append(pending, d)
			res = sn.Offer(d)
		case <-timer.C:
			res = sn.Finish()
		case <-fl.ctx.Done():
			timer.Stop()
			return contract.Destination{}, nil, false, false
		}
		timer.Stop()
	}
	if res.Domain == "" {
		return fl.head, pending, true, true
	}
	authority := net.JoinHostPort(res.Domain, strconv.Itoa(int(fl.head.Port)))
	policy, err := routing.NormalizeDestination(authority)
	if err != nil || policy.Kind != contract.DestDomain {
		return fl.head, pending, true, true
	}
	return policy, pending, false, true
}

// admit decides the policy destination, opens exactly one route and registers
// the flow. The only second-exit attempt is the opt-in pre-send failover on an
// explicit capability refusal or the short avoid hint; after a datagram is sent
// there is no failover. An avoid hint with no alternative reopens the same exit
// before any send, so a single-exit pool keeps UDP without replaying bytes.
func (fl *udpFlow) admit(policyDst contract.Destination, pending [][]byte, echIPOnly bool) bool {
	if fl.ctx.Err() != nil {
		// A mode switch, a sweep or Stop canceled the flow while it was being
		// admitted; this is not a policy refusal and must not warn or count.
		return false
	}
	mode := fl.f.udpModeValue()
	if mode == contract.UDPModeOff {
		return false
	}
	if fl.f.udpSelfDestination(policyDst) {
		return false
	}
	dec, ferr := fl.f.decide(fl.ctx, policyDst)
	if ferr != nil {
		return false
	}
	if dec.Route == contract.RouteRefuse {
		return false
	}
	if policyDst.Port == 53 {
		// DNS/53 is always direct, before the engine and in every mode; it is
		// never pooled even in all-proxy (§11.1, §11.7).
		dec.Route = contract.RouteDirect
		dec.Reason = UDPDNSDirectReason
	}

	// A payload above the pooled cap is a pool-path limitation. on-block drops
	// the oversized datagrams and counts blocked_payload; on-fallback moves the
	// whole flow to direct and pins it there, which is a visible policy
	// fallback (one flow count + warning) and not a blocked payload when the
	// direct attempt accepts the datagram. blocked_payload is only counted when
	// the direct attempt itself rejects that datagram (send).
	if dec.Route == contract.RoutePool {
		kept := make([][]byte, 0, len(pending))
		oversized := 0
		for _, datagram := range pending {
			if len(datagram) > pooledPayloadCap(fl.head) {
				oversized++
				continue
			}
			kept = append(kept, datagram)
		}
		if oversized > 0 && fl.ctx.Err() != nil {
			// A mode switch, a sweep or Stop canceled the flow after admit
			// started; the oversize drop is not a policy refusal and must not
			// warn or count.
			return false
		}
		if oversized > 0 && mode == contract.UDPModeOnFallback {
			// The direct path is bounded by its own MTU; try the same
			// datagrams there instead of dropping them.
			dec.Route = contract.RouteDirect
			dec.Reason = UDPDirectFallbackReason
			fl.markFallback()
			fl.f.count(contract.UDPCounterPolicyFallbacks, 1)
			fl.f.warn(contract.UDPWarningDirectFallback)
		} else if oversized > 0 {
			fl.f.count(contract.UDPCounterBlockedPayload, uint64(oversized))
			fl.f.warn(contract.UDPWarningBlocked)
			pending = kept
			if len(pending) == 0 {
				return false
			}
		}
	}

	if dec.Route == contract.RouteDirect && dec.Reason == contract.ReasonUnapproved {
		if echIPOnly {
			// The identity could not be proven (ECH/unknown version/incomplete
			// Initial); the flow is IP/CIDR-only and direct in targeted mode.
			dec.Reason = UDPECHIPOnlyReason
		} else {
			dec.Reason = UDPUnapprovedDirectReason
		}
	}
	fl.setPolicyDst(policyDst)

	var (
		route      udpRoute
		handle     contract.ConnHandle
		engineFlow engineUDPFlow
		eb         net.Conn
		ds         UDPDirectSession
		exit       contract.ExitID
		err        error
	)

	switch dec.Route {
	case contract.RoutePool:
		poolReq := contract.PoolDialRequest{
			Destination: policyDst, RuleID: dec.RuleID, PolicyVersion: dec.PolicyVersion,
		}
		selected, selErr := fl.f.opts.UDPSelector.SelectUDPExit(fl.ctx, poolReq)
		err = selErr
		if selErr == nil {
			failover := fl.f.udpFailoverEnabled()
			engineFlow, err = fl.f.opts.UDPEngine.OpenUDPFlow(fl.ctx, engineUDPFlowRequest{
				Exit: selected, Target: contract.DialTarget{Destination: fl.head},
				PolicyVersion: dec.PolicyVersion, UDPFailover: failover,
			})
			if err == nil {
				exit, route = selected, udpRoutePool
			} else if failover && udpCapabilityRefusal(err) {
				// The first datagram has not been sent: admit opens the route
				// before run() sends pending. Retry at most one other exit only
				// for an explicit capability refusal or the short avoid hint
				// (D69). The read-only preview never changes TCP selection, the
				// pin or health, and a manual pin returns the same exit so no
				// retry happens.
				avoid := udpAvoidRefusal(err)
				retried, retryCarried, softCarried := false, false, false
				if retryExit, ok := fl.f.udpFailoverExit(fl.ctx, poolReq, selected); ok {
					retried = true
					retryFlow, retryErr := fl.f.opts.UDPEngine.OpenUDPFlow(fl.ctx, engineUDPFlowRequest{
						Exit: retryExit, Target: contract.DialTarget{Destination: fl.head},
						PolicyVersion: dec.PolicyVersion, UDPFailover: true,
					})
					if retryErr == nil {
						engineFlow, exit, route, err = retryFlow, retryExit, udpRoutePool, nil
						retryCarried = true
					} else {
						// The retry's refusal is the final pool failure unless the
						// soft reopen below rescues the original exit; the caller's
						// on-block/on-fallback policy decides next.
						err = retryErr
					}
				}
				if route != udpRoutePool && avoid {
					// The avoid hint is soft: when it is the only candidate (or
					// every candidate is cooling down), allow the preferred exit
					// rather than losing UDP for the window. No datagram was sent
					// or replayed, and this is still the pool path, never direct.
					softFlow, softErr := fl.f.opts.UDPEngine.OpenUDPFlow(fl.ctx, engineUDPFlowRequest{
						Exit: selected, Target: contract.DialTarget{Destination: fl.head},
						PolicyVersion: dec.PolicyVersion,
					})
					if softErr == nil {
						engineFlow, exit, route, err = softFlow, selected, udpRoutePool, nil
						softCarried = true
					} else {
						err = softErr
					}
				}
				// Telemetry describes an actual failover: a different exit must
				// carry the flow. A soft reopen of the preferred exit after a
				// refused retry is not a failover and must stay uncounted.
				if retryCarried {
					fl.f.count(contract.UDPCounterFailoverAttempts, 1)
					fl.f.count(contract.UDPCounterFailoverSuccess, 1)
					fl.f.warn(contract.UDPWarningFailoverUsed)
				} else if retried && !softCarried {
					fl.f.count(contract.UDPCounterFailoverAttempts, 1)
					fl.f.count(contract.UDPCounterFailoverRefused, 1)
				}
			}
		}
		if route != udpRoutePool {
			if fl.ctx.Err() != nil {
				return false
			}
			if mode == contract.UDPModeOnFallback {
				dec.Route = contract.RouteDirect
				dec.Reason = UDPDirectFallbackReason
				// The fallback class must be visible before the dial so a
				// concurrent sweep closes this flow mid-admit instead of
				// keeping a route the new mode forbids.
				fl.markFallback()
				route, eb, ds, err = fl.openDirect(fl.ctx)
				if err != nil {
					if fl.ctx.Err() == nil {
						fl.f.count(contract.UDPCounterBlockedDirectRejected, uint64(len(pending)))
					}
					return false
				}
				fl.f.count(contract.UDPCounterPolicyFallbacks, 1)
				fl.f.warn(contract.UDPWarningDirectFallback)
			} else {
				fl.f.countPoolRefusal(err, len(pending), false)
				fl.f.warn(contract.UDPWarningBlocked)
				return false
			}
		}
	case contract.RouteDirect:
		route, eb, ds, err = fl.openDirect(fl.ctx)
		if err != nil {
			if fl.ctx.Err() == nil {
				fl.f.count(contract.UDPCounterBlockedDirectRejected, uint64(len(pending)))
			}
			return false
		}
	default:
		return false
	}

	handle, ferr = fl.f.register(contract.ConnSOCKS5UDP, policyDst, dec, nil)
	if ferr != nil {
		if engineFlow != nil {
			_ = engineFlow.Close()
		}
		if eb != nil {
			_ = eb.Close()
		}
		return false
	}
	if exit != "" {
		handle.SetExit(exit)
	}

	fl.mu.Lock()
	if fl.closed || !udpRoutePermitted(fl.f.udpModeValue(), route, dec.Reason == UDPDirectFallbackReason) {
		// An external close or a conflicting udp_mode change won the race
		// while the route was being opened. close() already ran its once (or
		// the caller's deferred close will); release what this admit opened
		// instead of attaching a route the current mode forbids.
		fl.mu.Unlock()
		if engineFlow != nil {
			_ = engineFlow.Close()
		}
		if eb != nil {
			_ = eb.Close()
		}
		fl.f.untrackHandle(handle)
		_ = handle.Close()
		return false
	}
	fl.decision = dec
	fl.fallback = dec.Reason == UDPDirectFallbackReason
	fl.route = route
	fl.handle = handle
	fl.engineFlow = engineFlow
	fl.eb = eb
	fl.ds = ds
	fl.gen++
	gen := fl.gen
	fl.mu.Unlock()
	fl.watch(handle)
	if route == udpRoutePool || route == udpRouteDirect {
		fl.startReader(gen)
	}
	return true
}

// openDirect opens one direct route for this flow. A non-loopback IP target
// uses the association's shared full-cone session when the dialer supports it;
// a domain header or loopback target keeps the connected per-flow socket.
func (fl *udpFlow) openDirect(ctx context.Context) (udpRoute, net.Conn, UDPDirectSession, error) {
	if session, shared, err := fl.a.directSessionFor(ctx, fl.head); err != nil {
		return udpRouteNone, nil, nil, err
	} else if shared {
		return udpRouteDirectShared, nil, session, nil
	}
	conn, err := fl.f.opts.UDPDirect.DialUDP(ctx, fl.head)
	if err != nil {
		return udpRouteNone, nil, nil, err
	}
	return udpRouteDirect, conn, nil, nil
}

// send writes one datagram on the current route. It returns false when the
// flow is finished.
//
// A datagram can be queued before an external close (control-conn close, D13
// sweep, ApplyUDPMode, Stop) and the run select can pick it over ctx.Done. The
// route handles are cleared together with route under mu, so such a datagram is
// dropped here instead of dereferencing a nil flow/socket.
func (fl *udpFlow) send(datagram []byte) bool {
	return fl.sendWith(datagram, false)
}

// sendWith carries one datagram; counted reports that the pool attempt already
// counted this datagram (the engine counted a typed refusal) before migrating
// direct, so the fallback attempt must not count the same datagram again.
func (fl *udpFlow) sendWith(datagram []byte, counted bool) bool {
	fl.mu.Lock()
	closed, route := fl.closed, fl.route
	engineFlow, conn, session := fl.engineFlow, fl.eb, fl.ds
	fallback := fl.fallback
	fl.mu.Unlock()
	if closed || route == udpRouteNone {
		return false
	}
	if (route == udpRoutePool && engineFlow == nil) ||
		(route == udpRouteDirect && conn == nil) ||
		(route == udpRouteDirectShared && session == nil) {
		return false
	}
	fl.touch()

	switch route {
	case udpRoutePool:
		err := engineFlow.Send(datagram, time.Now().Add(contractDirectSendDeadline))
		if err == nil {
			return true
		}
		if fl.ctx.Err() != nil {
			return false
		}
		if fl.f.udpModeValue() == contract.UDPModeOnFallback {
			already := counted
			var flowErr *engine.UDPFlowError
			if errors.As(err, &flowErr) && flowErr.Counter != "" {
				// A typed refusal was counted by the engine for this datagram;
				// the fallback attempt is the same datagram.
				already = true
			}
			if migrateErr := fl.migrateDirect(); migrateErr != nil {
				return false
			}
			return fl.sendWith(datagram, already)
		}
		fl.f.countPoolRefusal(err, 1, true)
		fl.f.warn(contract.UDPWarningBlocked)
		return !poolFlowFatal(err)
	case udpRouteDirect, udpRouteDirectShared:
		if fallback && len(datagram) > pooledPayloadCap(fl.head) {
			// §11.8 bounds the on-fallback oversize attempt by the direct
			// path's MTU. It is dropped here (the socket would reject it on a
			// 1500-byte path); the pool attempt already counted it when it
			// came from that route.
			if !counted && fl.ctx.Err() == nil {
				fl.f.count(contract.UDPCounterBlockedPayload, 1)
			}
			return false
		}
		var err error
		if route == udpRouteDirectShared {
			err = session.Send(fl.head, datagram, time.Now().Add(contractDirectSendDeadline))
		} else {
			if derr := conn.SetWriteDeadline(time.Now().Add(contractDirectSendDeadline)); derr != nil {
				return false
			}
			_, err = conn.Write(datagram)
		}
		if err != nil {
			if fl.ctx.Err() == nil && !counted {
				fl.f.count(contract.UDPCounterBlockedDirectRejected, 1)
			}
			return false
		}
		return true
	default:
		return false
	}
}

// migrateDirect closes the pooled route and continues the same flow directly.
// It is used only in on-fallback; on-block never calls it.
//
// The flow keeps its single registry ConnHandle for its whole life: the route
// change updates that handle's decision/reason/exit instead of registering a
// second might-be-stale entry, so a concurrent sweep can never count the old
// handle as Closed for a flow that continues and the triggering datagram is
// not stranded by a rejected re-registration (docs/contracts.md §11.4).
func (fl *udpFlow) migrateDirect() error {
	fl.mu.Lock()
	if fl.closed {
		fl.mu.Unlock()
		return errors.New("udp flow is closed")
	}
	if fl.route.isDirect() {
		fl.mu.Unlock()
		return nil
	}
	if fl.route != udpRoutePool || fl.f.udpModeValue() != contract.UDPModeOnFallback {
		fl.mu.Unlock()
		return errors.New("udp flow cannot fall back")
	}
	oldFlow := fl.engineFlow
	stopWatch := fl.stopWatch
	// Publish the fallback class before the direct dial: a concurrent
	// on-fallback -> on-block sweep must close this flow mid-migration rather
	// than skip it because the handle still names the pool route.
	fl.fallback = true
	fl.mu.Unlock()

	if stopWatch != nil {
		stopWatch()
	}
	route, conn, session, err := fl.openDirect(fl.ctx)
	if err != nil {
		if fl.ctx.Err() == nil {
			fl.f.count(contract.UDPCounterBlockedDirectRejected, 1)
		}
		return err
	}

	fl.mu.Lock()
	if fl.closed || fl.ctx.Err() != nil || !udpRoutePermitted(fl.f.udpModeValue(), route, true) {
		// An external close or a mode switch won the race while the direct
		// socket was dialed. Do not resurrect the flow on a route the current
		// mode forbids: close the new socket and let the close stand.
		fl.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		return errors.New("udp flow closed or switched during fallback")
	}
	dec := fl.decision
	dec.Route = contract.RouteDirect
	dec.Reason = UDPDirectFallbackReason
	fl.route = route
	fl.eb = conn
	fl.ds = session
	fl.engineFlow = nil
	fl.decision = dec
	fl.fallback = true
	fl.gen++
	gen := fl.gen
	handle := fl.handle
	fl.mu.Unlock()

	if oldFlow != nil {
		_ = oldFlow.Close()
	}
	if handle != nil {
		handle.SetDecision(dec)
		handle.SetExit("")
	}
	fl.watch(handle)
	if route == udpRouteDirect {
		fl.startReader(gen)
	}
	fl.f.count(contract.UDPCounterPolicyFallbacks, 1)
	fl.f.warn(contract.UDPWarningDirectFallback)
	return nil
}

// decisionDestination returns the policy destination recorded for the flow.
func (fl *udpFlow) decisionDestination() contract.Destination {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	return fl.policyDst
}

// policyDst is stored on the flow at admission so the flow keeps the policy
// destination that admitted it (D21, §11.4).
func (fl *udpFlow) setPolicyDst(dst contract.Destination) {
	fl.mu.Lock()
	fl.policyDst = dst
	fl.mu.Unlock()
}

func (fl *udpFlow) watch(handle contract.ConnHandle) {
	if handle == nil {
		return
	}
	stop := context.AfterFunc(handle.Context(), fl.cancel)
	fl.mu.Lock()
	fl.stopWatch = stop
	fl.mu.Unlock()
}

func (fl *udpFlow) startReader(gen uint64) {
	fl.mu.Lock()
	route, flow, conn := fl.route, fl.engineFlow, fl.eb
	fl.mu.Unlock()
	go func() {
		buf := make([]byte, 64<<10)
		for {
			var (
				n   int
				err error
			)
			switch route {
			case udpRoutePool:
				if flow == nil {
					return
				}
				n, err = flow.Recv(buf, time.Now().Add(fl.f.udpIdle))
			case udpRouteDirect:
				if conn == nil {
					return
				}
				if derr := conn.SetReadDeadline(time.Now().Add(fl.f.udpIdle)); derr != nil {
					return
				}
				n, err = conn.Read(buf)
			default:
				return
			}
			if n > 0 {
				fl.a.reply(fl.head, buf[:n])
				fl.touch()
			}
			if err != nil {
				if fl.ctx.Err() != nil {
					return
				}
				select {
				case fl.failCh <- gen:
				default:
				}
				return
			}
		}
	}()
}

// close releases the route, the engine flow, the registry handle and the flow's
// slot in the global cap. It is idempotent and safe from any goroutine.
func (fl *udpFlow) close() {
	fl.closeOnce.Do(func() {
		fl.cancel()
		fl.mu.Lock()
		stop := fl.stopWatch
		handle, flow, conn := fl.handle, fl.engineFlow, fl.eb
		fl.closed = true
		fl.route = udpRouteNone
		fl.handle, fl.engineFlow, fl.eb, fl.ds = nil, nil, nil, nil
		fl.mu.Unlock()
		if stop != nil {
			stop()
		}
		if flow != nil {
			_ = flow.Close()
		}
		if conn != nil {
			_ = conn.Close()
		}
		if handle != nil {
			fl.f.untrackHandle(handle)
			_ = handle.Close()
		}
		fl.a.removeFlow(fl.key, fl)
		fl.f.releaseUDPFlow()
	})
}
