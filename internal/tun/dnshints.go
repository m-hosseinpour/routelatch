package tun

import (
	"encoding/binary"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
)

const (
	dnsHintsMaxEntries    = 128
	dnsHintsMaxTCPFlows   = 32
	dnsHintsMaxTCPMessage = 65535
	dnsHintsMaxTCPBuffer  = dnsHintsMaxTCPMessage + 2
	dnsHintMinTTL         = 60 * time.Second
	dnsHintMaxTTL         = time.Hour
)

type dnsHintEntry struct {
	name      string
	expiresAt time.Time
}

type dnsHintAdd struct {
	addr      string
	name      string
	expiresAt time.Time
}

// dnsHints is the bounded, short-lived, in-memory passive DNS hint map. It
// never persists or logs names.
type dnsHints struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]dnsHintEntry
	tcp     map[uint64][]byte
}

func newDNSHints(now func() time.Time) *dnsHints {
	if now == nil {
		now = time.Now
	}
	return &dnsHints{
		now:     now,
		entries: make(map[string]dnsHintEntry),
		tcp:     make(map[uint64][]byte),
	}
}

// ObserveDNS observes response-direction bytes for one DNS flow.
func (h *dnsHints) ObserveDNS(network string, flow uint64, data []byte) {
	if h == nil || len(data) == 0 {
		return
	}
	now := h.now()
	switch network {
	case "udp":
		adds := parseDNSHintMessage(data, now)
		if len(adds) > 0 {
			h.mu.Lock()
			for _, add := range adds {
				h.recordLocked(add, now)
			}
			h.mu.Unlock()
		}
	case "tcp":
		h.observeTCP(flow, data, now)
	}
}

// CloseDNSFlow drops any partial TCP frame state for the flow.
func (h *dnsHints) CloseDNSFlow(flow uint64) {
	if h == nil {
		return
	}
	h.mu.Lock()
	delete(h.tcp, flow)
	h.mu.Unlock()
}

// Reset clears every hint and partial TCP frame.
func (h *dnsHints) Reset() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.entries = make(map[string]dnsHintEntry)
	h.tcp = make(map[uint64][]byte)
	h.mu.Unlock()
}

// Snapshot returns unexpired hints sorted by address and bounded to the cap.
func (h *dnsHints) Snapshot() []contract.TunDNSHint {
	if h == nil {
		return nil
	}
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]contract.TunDNSHint, 0, len(h.entries))
	for addr, entry := range h.entries {
		if !now.Before(entry.expiresAt) {
			delete(h.entries, addr)
			continue
		}
		out = append(out, contract.TunDNSHint{
			Addr:      addr,
			Name:      entry.name,
			ExpiresAt: entry.expiresAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Addr != out[j].Addr {
			return out[i].Addr < out[j].Addr
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > dnsHintsMaxEntries {
		out = out[:dnsHintsMaxEntries]
	}
	return out
}

func (h *dnsHints) observeTCP(flow uint64, data []byte, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()

	buf, exists := h.tcp[flow]
	if !exists && len(h.tcp) >= dnsHintsMaxTCPFlows {
		return
	}
	if len(buf)+len(data) > dnsHintsMaxTCPBuffer {
		delete(h.tcp, flow)
		return
	}
	buf = append(buf, data...)
	for len(buf) >= 2 {
		size := int(binary.BigEndian.Uint16(buf[:2]))
		if size == 0 {
			delete(h.tcp, flow)
			return
		}
		if len(buf) < 2+size {
			break
		}
		message := buf[2 : 2+size]
		for _, add := range parseDNSHintMessage(message, now) {
			h.recordLocked(add, now)
		}
		buf = buf[2+size:]
	}
	if len(buf) == 0 {
		delete(h.tcp, flow)
	} else {
		h.tcp[flow] = buf
	}
}

func (h *dnsHints) recordLocked(add dnsHintAdd, now time.Time) {
	for addr, entry := range h.entries {
		if !now.Before(entry.expiresAt) {
			delete(h.entries, addr)
		}
	}
	if _, exists := h.entries[add.addr]; !exists && len(h.entries) >= dnsHintsMaxEntries {
		var victim string
		var earliest time.Time
		first := true
		for addr, entry := range h.entries {
			if first || entry.expiresAt.Before(earliest) || (entry.expiresAt.Equal(earliest) && addr < victim) {
				victim = addr
				earliest = entry.expiresAt
				first = false
			}
		}
		if victim != "" {
			delete(h.entries, victim)
		}
	}
	h.entries[add.addr] = dnsHintEntry{name: add.name, expiresAt: add.expiresAt}
}

func parseDNSHintMessage(data []byte, now time.Time) []dnsHintAdd {
	var msg dnsmessage.Message
	if err := msg.Unpack(data); err != nil {
		return nil
	}
	if !msg.Header.Response || len(msg.Questions) == 0 {
		return nil
	}
	question := msg.Questions[0]
	name, ok := normalizeDNSHintName(question.Name.String())
	if !ok {
		return nil
	}
	chainTTLs := dnsHintChainTTLs(question.Name, msg.Answers)
	var adds []dnsHintAdd
	for _, answer := range msg.Answers {
		if answer.Header.Class != dnsmessage.ClassINET {
			continue
		}
		var addr string
		switch body := answer.Body.(type) {
		case *dnsmessage.AResource:
			addr = netip.AddrFrom4(body.A).String()
		case *dnsmessage.AAAAResource:
			addr = netip.AddrFrom16(body.AAAA).String()
		default:
			continue
		}
		chainTTL, ok := chainTTLs[dnsHintNameKey(answer.Header.Name)]
		if !ok {
			continue
		}
		ttl := answer.Header.TTL
		if chainTTL < ttl {
			ttl = chainTTL
		}
		if ttl < uint32(dnsHintMinTTL/time.Second) {
			ttl = uint32(dnsHintMinTTL / time.Second)
		}
		if ttl > uint32(dnsHintMaxTTL/time.Second) {
			ttl = uint32(dnsHintMaxTTL / time.Second)
		}
		adds = append(adds, dnsHintAdd{
			addr:      addr,
			name:      name,
			expiresAt: now.Add(time.Duration(ttl) * time.Second),
		})
	}
	return adds
}

func dnsHintChainTTLs(question dnsmessage.Name, answers []dnsmessage.Resource) map[string]uint32 {
	type cnameEdge struct {
		target string
		ttl    uint32
	}
	edges := make(map[string][]cnameEdge)
	for _, answer := range answers {
		if answer.Header.Class != dnsmessage.ClassINET {
			continue
		}
		body, ok := answer.Body.(*dnsmessage.CNAMEResource)
		if !ok {
			continue
		}
		owner := dnsHintNameKey(answer.Header.Name)
		edges[owner] = append(edges[owner], cnameEdge{
			target: dnsHintNameKey(body.CNAME),
			ttl:    answer.Header.TTL,
		})
	}
	const noChainTTL = ^uint32(0)
	reachable := map[string]uint32{dnsHintNameKey(question): noChainTTL}
	queue := []string{dnsHintNameKey(question)}
	for len(queue) > 0 {
		owner := queue[0]
		queue = queue[1:]
		ownerTTL := reachable[owner]
		for _, edge := range edges[owner] {
			if _, seen := reachable[edge.target]; seen {
				continue
			}
			ttl := ownerTTL
			if edge.ttl < ttl {
				ttl = edge.ttl
			}
			reachable[edge.target] = ttl
			queue = append(queue, edge.target)
		}
	}
	return reachable
}

func dnsHintNameKey(name dnsmessage.Name) string {
	return strings.ToLower(name.String())
}

func normalizeDNSHintName(raw string) (string, bool) {
	name := strings.TrimSuffix(strings.ToLower(raw), ".")
	if name == "" || len(name) > 253 {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			continue
		}
		return "", false
	}
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return "", false
	}
	if name == "in-addr.arpa" || name == "ip6.arpa" ||
		strings.HasSuffix(name, ".in-addr.arpa") || strings.HasSuffix(name, ".ip6.arpa") {
		return "", false
	}
	return name, true
}
