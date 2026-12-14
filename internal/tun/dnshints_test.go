package tun

import (
	"context"
	"encoding/binary"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"routelatch/internal/contract"
)

type hintClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *hintClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *hintClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func dnsHintResponse(t *testing.T, qname string, answers ...dnsmessage.Resource) []byte {
	t.Helper()
	name, err := dnsmessage.NewName(qname)
	if err != nil {
		t.Fatalf("question name %q: %v", qname, err)
	}
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{ID: 1, Response: true, RCode: dnsmessage.RCodeSuccess},
		Questions: []dnsmessage.Question{{
			Name:  name,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
		}},
		Answers: answers,
	}
	raw, err := msg.Pack()
	if err != nil {
		t.Fatalf("pack response: %v", err)
	}
	return raw
}

func dnsHintAResource(t *testing.T, name, addr string, ttl uint32) dnsmessage.Resource {
	t.Helper()
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.Is4() {
		t.Fatalf("A addr %q: %v", addr, err)
	}
	parsed, err := dnsmessage.NewName(name)
	if err != nil {
		t.Fatalf("answer name %q: %v", name, err)
	}
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  parsed,
			Type:  dnsmessage.TypeA,
			Class: dnsmessage.ClassINET,
			TTL:   ttl,
		},
		Body: &dnsmessage.AResource{A: ip.As4()},
	}
}

func dnsHintAAAAResource(t *testing.T, name, addr string, ttl uint32) dnsmessage.Resource {
	t.Helper()
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.Is6() {
		t.Fatalf("AAAA addr %q: %v", addr, err)
	}
	parsed, err := dnsmessage.NewName(name)
	if err != nil {
		t.Fatalf("answer name %q: %v", name, err)
	}
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  parsed,
			Type:  dnsmessage.TypeAAAA,
			Class: dnsmessage.ClassINET,
			TTL:   ttl,
		},
		Body: &dnsmessage.AAAAResource{AAAA: ip.As16()},
	}
}

func dnsHintCNAMEResource(t *testing.T, name, target string, ttl uint32) dnsmessage.Resource {
	t.Helper()
	parsed, err := dnsmessage.NewName(name)
	if err != nil {
		t.Fatalf("answer name %q: %v", name, err)
	}
	parsedTarget, err := dnsmessage.NewName(target)
	if err != nil {
		t.Fatalf("cname target %q: %v", target, err)
	}
	return dnsmessage.Resource{
		Header: dnsmessage.ResourceHeader{
			Name:  parsed,
			Type:  dnsmessage.TypeCNAME,
			Class: dnsmessage.ClassINET,
			TTL:   ttl,
		},
		Body: &dnsmessage.CNAMEResource{CNAME: parsedTarget},
	}
}

func hintByName(hints []contract.TunDNSHint, addr string) (contract.TunDNSHint, bool) {
	for _, hint := range hints {
		if hint.Addr == addr {
			return hint, true
		}
	}
	return contract.TunDNSHint{}, false
}

func TestDNSHintsObserveUDPAAndAAAA(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	clock := &hintClock{now: now}
	hints := newDNSHints(clock.Now)
	packet := dnsHintResponse(t, "Example.COM.",
		dnsHintAResource(t, "example.com.", "192.0.2.1", 300),
		dnsHintAResource(t, "example.com.", "192.0.2.2", 7200),
		dnsHintAAAAResource(t, "EXAMPLE.com.", "2001:db8::1", 0),
		dnsHintCNAMEResource(t, "example.com.", "alias.example.com.", 300),
	)
	hints.ObserveDNS("udp", 7, packet)

	got := hints.Snapshot()
	if len(got) != 3 {
		t.Fatalf("hints=%+v, want 3", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Addr > got[i].Addr {
			t.Fatalf("snapshot is not sorted: %+v", got)
		}
	}
	a, ok := hintByName(got, "192.0.2.1")
	if !ok || a.Name != "example.com" || !a.ExpiresAt.Equal(now.Add(300*time.Second)) {
		t.Fatalf("A hint=%+v ok=%v", a, ok)
	}
	capped, ok := hintByName(got, "192.0.2.2")
	if !ok || capped.Name != "example.com" || !capped.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("capped hint=%+v ok=%v", capped, ok)
	}
	aaaa, ok := hintByName(got, "2001:db8::1")
	if !ok || aaaa.Name != "example.com" || !aaaa.ExpiresAt.Equal(now.Add(60*time.Second)) {
		t.Fatalf("AAAA hint=%+v ok=%v", aaaa, ok)
	}

	// A later response for the same IP replaces the name and expiry.
	hints.ObserveDNS("udp", 7, dnsHintResponse(t, "new.example.",
		dnsHintAResource(t, "new.example.", "192.0.2.1", 120)))
	got = hints.Snapshot()
	updated, ok := hintByName(got, "192.0.2.1")
	if !ok || updated.Name != "new.example" || !updated.ExpiresAt.Equal(now.Add(120*time.Second)) {
		t.Fatalf("latest name did not win: %+v ok=%v", updated, ok)
	}
}

func TestDNSHintsSkipsNonResponse(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })

	query := dnsHintAResource(t, "example.com.", "192.0.2.1", 300)
	name := dnsmessage.MustNewName("example.com.")
	msg := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: 2, Response: false},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
		Answers:   []dnsmessage.Resource{query},
	}
	raw, err := msg.Pack()
	if err != nil {
		t.Fatal(err)
	}
	hints.ObserveDNS("udp", 1, raw)
	if got := hints.Snapshot(); len(got) != 0 {
		t.Fatalf("non-response produced hints: %+v", got)
	}
}

func TestDNSHintsCNAMEChainUDP(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	packet := dnsHintResponse(t, "alias.example.",
		dnsHintCNAMEResource(t, "alias.example.", "target.example.", 300),
		dnsHintAResource(t, "target.example.", "192.0.2.9", 300),
		dnsHintAAAAResource(t, "target.example.", "2001:db8::9", 300),
	)
	hints.ObserveDNS("udp", 1, packet)
	got := hints.Snapshot()
	if len(got) != 2 {
		t.Fatalf("CNAME chain hints=%+v, want 2", got)
	}
	a, ok := hintByName(got, "192.0.2.9")
	if !ok || a.Name != "alias.example" {
		t.Fatalf("CNAME A hint=%+v ok=%v", a, ok)
	}
	aaaa, ok := hintByName(got, "2001:db8::9")
	if !ok || aaaa.Name != "alias.example" {
		t.Fatalf("CNAME AAAA hint=%+v ok=%v", aaaa, ok)
	}
}

func TestDNSHintsCNAMEChainTCP(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	msg := dnsHintResponse(t, "alias.example.",
		dnsHintCNAMEResource(t, "alias.example.", "target.example.", 300),
		dnsHintAResource(t, "target.example.", "192.0.2.9", 300),
		dnsHintAAAAResource(t, "target.example.", "2001:db8::9", 300),
	)
	framed := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(framed[:2], uint16(len(msg)))
	copy(framed[2:], msg)
	split := len(framed) / 2
	hints.ObserveDNS("tcp", 11, framed[:split])
	hints.ObserveDNS("tcp", 11, framed[split:])
	got := hints.Snapshot()
	if len(got) != 2 {
		t.Fatalf("CNAME chain TCP hints=%+v, want 2", got)
	}
	a, ok := hintByName(got, "192.0.2.9")
	if !ok || a.Name != "alias.example" {
		t.Fatalf("CNAME TCP A hint=%+v ok=%v", a, ok)
	}
	aaaa, ok := hintByName(got, "2001:db8::9")
	if !ok || aaaa.Name != "alias.example" {
		t.Fatalf("CNAME TCP AAAA hint=%+v ok=%v", aaaa, ok)
	}
}

func TestDNSHintsCNAMEChainTTLMinimum(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	packet := dnsHintResponse(t, "Alias.Example.",
		dnsHintCNAMEResource(t, "alias.example.", "mid.example.", 300),
		dnsHintCNAMEResource(t, "MID.example.", "target.example.", 120),
		dnsHintAResource(t, "TARGET.example.", "192.0.2.9", 600),
		dnsHintAAAAResource(t, "target.example.", "2001:db8::9", 90),
	)
	hints.ObserveDNS("udp", 1, packet)
	got := hints.Snapshot()
	if len(got) != 2 {
		t.Fatalf("CNAME chain TTL hints=%+v, want 2", got)
	}
	a, ok := hintByName(got, "192.0.2.9")
	if !ok || a.Name != "alias.example" || !a.ExpiresAt.Equal(now.Add(120*time.Second)) {
		t.Fatalf("CNAME chain A TTL=%+v ok=%v", a, ok)
	}
	aaaa, ok := hintByName(got, "2001:db8::9")
	if !ok || aaaa.Name != "alias.example" || !aaaa.ExpiresAt.Equal(now.Add(90*time.Second)) {
		t.Fatalf("CNAME chain AAAA TTL=%+v ok=%v", aaaa, ok)
	}
}

func TestDNSHintsIgnoresUnrelatedMismatchedAndNonINET(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	nonINETA := dnsHintAResource(t, "alias.example.", "192.0.2.92", 300)
	nonINETA.Header.Class = dnsmessage.ClassCHAOS
	nonINETCNAME := dnsHintCNAMEResource(t, "alias.example.", "evil-target.example.", 300)
	nonINETCNAME.Header.Class = dnsmessage.ClassCHAOS
	packet := dnsHintResponse(t, "alias.example.",
		dnsHintCNAMEResource(t, "alias.example.", "target.example.", 300),
		dnsHintAResource(t, "target.example.", "192.0.2.9", 300),
		dnsHintAResource(t, "unrelated.example.", "192.0.2.91", 300),
		dnsHintAResource(t, "mismatch.example.", "192.0.2.95", 300),
		nonINETA,
		nonINETCNAME,
		dnsHintAResource(t, "evil-target.example.", "192.0.2.93", 300),
		dnsHintCNAMEResource(t, "other.example.", "wrong-target.example.", 300),
		dnsHintAResource(t, "wrong-target.example.", "192.0.2.94", 300),
	)
	hints.ObserveDNS("udp", 1, packet)
	got := hints.Snapshot()
	if len(got) != 1 {
		t.Fatalf("filtered hints=%+v, want only the chain A", got)
	}
	if _, ok := hintByName(got, "192.0.2.9"); !ok {
		t.Fatalf("valid CNAME chain hint missing: %+v", got)
	}
}

func TestDNSHintsTTLFloorAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	clock := &hintClock{now: now}
	hints := newDNSHints(clock.Now)
	hints.ObserveDNS("udp", 1, dnsHintResponse(t, "short.example.",
		dnsHintAResource(t, "short.example.", "192.0.2.1", 0)))
	hints.ObserveDNS("udp", 1, dnsHintResponse(t, "long.example.",
		dnsHintAResource(t, "long.example.", "192.0.2.2", 999999)))

	clock.Advance(59 * time.Second)
	if got := hints.Snapshot(); len(got) != 2 {
		t.Fatalf("hints before expiry=%+v", got)
	}
	clock.Advance(2 * time.Second)
	got := hints.Snapshot()
	if _, ok := hintByName(got, "192.0.2.1"); ok {
		t.Fatalf("TTL 0 hint lived past the 60s floor: %+v", got)
	}
	if _, ok := hintByName(got, "192.0.2.2"); !ok {
		t.Fatalf("long TTL hint expired too early: %+v", got)
	}
	if len(hints.entries) != 1 {
		t.Fatalf("expired hint remained in the map: %d", len(hints.entries))
	}
	clock.Advance(time.Hour)
	if got := hints.Snapshot(); len(got) != 0 {
		t.Fatalf("long TTL hint lived past the 1h cap: %+v", got)
	}
}

func TestDNSHintsTCPSplitCoalescedAndClose(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	first := dnsHintResponse(t, "one.example.",
		dnsHintAResource(t, "one.example.", "192.0.2.10", 300))
	second := dnsHintResponse(t, "two.example.",
		dnsHintAResource(t, "two.example.", "192.0.2.20", 300))
	frame := func(msg []byte) []byte {
		out := make([]byte, 2+len(msg))
		binary.BigEndian.PutUint16(out[:2], uint16(len(msg)))
		copy(out[2:], msg)
		return out
	}
	combined := append(frame(first), frame(second)...)

	// Split the first frame across calls, then coalesce the rest of it with a
	// complete second frame.
	hints.ObserveDNS("tcp", 1, combined[:3])
	if got := hints.Snapshot(); len(got) != 0 {
		t.Fatalf("partial frame produced hints: %+v", got)
	}
	hints.ObserveDNS("tcp", 1, combined[3:len(frame(first))+5])
	got := hints.Snapshot()
	if len(got) != 1 {
		t.Fatalf("first split frame hints=%+v", got)
	}
	hints.ObserveDNS("tcp", 1, combined[len(frame(first))+5:])
	got = hints.Snapshot()
	if len(got) != 2 {
		t.Fatalf("coalesced frame hints=%+v", got)
	}
	if _, ok := hintByName(got, "192.0.2.20"); !ok {
		t.Fatalf("second coalesced frame missing: %+v", got)
	}
	if len(hints.tcp) != 0 {
		t.Fatalf("completed TCP flow left framing state: %d", len(hints.tcp))
	}

	// An unfinished flow is discarded on CloseDNSFlow.
	hints.ObserveDNS("tcp", 9, frame(first)[:4])
	if len(hints.tcp) != 1 {
		t.Fatalf("partial flow state=%d, want 1", len(hints.tcp))
	}
	hints.CloseDNSFlow(9)
	if len(hints.tcp) != 0 {
		t.Fatalf("CloseDNSFlow left framing state: %d", len(hints.tcp))
	}
}

func TestDNSHintsTCPBounds(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })

	for flow := uint64(1); flow <= dnsHintsMaxTCPFlows+1; flow++ {
		hints.ObserveDNS("tcp", flow, []byte{0, 10, 1})
	}
	if len(hints.tcp) != dnsHintsMaxTCPFlows {
		t.Fatalf("TCP flows=%d, want cap %d", len(hints.tcp), dnsHintsMaxTCPFlows)
	}
	hints.CloseDNSFlow(1)
	hints.ObserveDNS("tcp", dnsHintsMaxTCPFlows+1, []byte{0, 10, 1})
	if len(hints.tcp) != dnsHintsMaxTCPFlows {
		t.Fatalf("TCP flow slot was not reusable: %d", len(hints.tcp))
	}

	// Exceeding the 65,537-byte maximum frame buffer drops and clears the flow.
	hints2 := newDNSHints(func() time.Time { return now })
	hints2.ObserveDNS("tcp", 5, make([]byte, dnsHintsMaxTCPBuffer+1))
	if len(hints2.tcp) != 0 {
		t.Fatalf("overflowed flow was retained: %d bytes", len(hints2.tcp))
	}
	msg := dnsHintResponse(t, "after.example.",
		dnsHintAResource(t, "after.example.", "192.0.2.30", 300))
	framed := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(framed[:2], uint16(len(msg)))
	copy(framed[2:], msg)
	hints2.ObserveDNS("tcp", 5, framed)
	if _, ok := hintByName(hints2.Snapshot(), "192.0.2.30"); !ok {
		t.Fatal("flow did not recover after overflow clear")
	}

	// The maximum 65535-byte DNS message plus its 2-byte prefix is accepted.
	base := dnsHintResponse(t, "max.example.",
		dnsHintAResource(t, "max.example.", "192.0.2.31", 300))
	maxMsg := make([]byte, dnsHintsMaxTCPMessage)
	copy(maxMsg, base)
	maxFrame := make([]byte, 2+len(maxMsg))
	binary.BigEndian.PutUint16(maxFrame[:2], dnsHintsMaxTCPMessage)
	copy(maxFrame[2:], maxMsg)
	hints3 := newDNSHints(func() time.Time { return now })
	hints3.ObserveDNS("tcp", 6, maxFrame)
	if _, ok := hintByName(hints3.Snapshot(), "192.0.2.31"); !ok {
		t.Fatal("maximum-size DNS TCP frame was discarded")
	}
}

func TestDNSHintsNameValidationAndReverseSkip(t *testing.T) {
	valid := map[string]string{
		"Example.COM.":   "example.com",
		"a-b.c0.example": "a-b.c0.example",
		"-bad.example":   "-bad.example",
	}
	for raw, want := range valid {
		got, ok := normalizeDNSHintName(raw)
		if !ok || got != want {
			t.Fatalf("%q -> %q ok=%v, want %q", raw, got, ok, want)
		}
	}
	invalid := []string{
		"example.com..",
		".",
		"has space.example",
		"control\x00.example",
		"newline\n.example",
		"bidi\u202e.example",
		"https://example.com",
		"user@example.com",
		"quote\"example.com",
		"1.0.0.127.in-addr.arpa.",
		"x.ip6.arpa.",
		strings.Repeat("a", 254),
	}
	for _, raw := range invalid {
		if got, ok := normalizeDNSHintName(raw); ok {
			t.Fatalf("%q accepted as %q", raw, got)
		}
	}

	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	for _, qname := range []string{"1.0.0.127.in-addr.arpa.", "x.ip6.arpa."} {
		packet := dnsHintResponse(t, qname, dnsHintAResource(t, qname, "192.0.2.40", 300))
		hints.ObserveDNS("udp", 1, packet)
	}
	if got := hints.Snapshot(); len(got) != 0 {
		t.Fatalf("reverse arpa name produced hints: %+v", got)
	}
	packet := dnsHintResponse(t, "in-addr.arpa.example.",
		dnsHintAResource(t, "in-addr.arpa.example.", "192.0.2.41", 300))
	hints.ObserveDNS("udp", 1, packet)
	if _, ok := hintByName(hints.Snapshot(), "192.0.2.41"); !ok {
		t.Fatal("ordinary name ending in arpa.example was skipped")
	}
}

func TestDNSHintsBoundsEvictionAndReset(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	clock := &hintClock{now: now}
	hints := newDNSHints(clock.Now)

	for i := 0; i < dnsHintsMaxEntries; i++ {
		addr := netip.AddrFrom4([4]byte{192, 0, 2, byte(i + 1)}).String()
		ttl := uint32(300)
		if i == 0 {
			ttl = 60
		}
		packet := dnsHintResponse(t, "bounded.example.",
			dnsHintAResource(t, "bounded.example.", addr, ttl))
		hints.ObserveDNS("udp", uint64(i), packet)
	}
	if got := hints.Snapshot(); len(got) != dnsHintsMaxEntries {
		t.Fatalf("entries=%d, want %d", len(got), dnsHintsMaxEntries)
	}
	newest := "192.0.2.200"
	packet := dnsHintResponse(t, "fresh.example.",
		dnsHintAResource(t, "fresh.example.", newest, 300))
	hints.ObserveDNS("udp", 999, packet)
	got := hints.Snapshot()
	if len(got) != dnsHintsMaxEntries {
		t.Fatalf("entries after eviction=%d, want %d", len(got), dnsHintsMaxEntries)
	}
	if _, ok := hintByName(got, "192.0.2.1"); ok {
		t.Fatal("earliest-expiring hint was not evicted")
	}
	if _, ok := hintByName(got, newest); !ok {
		t.Fatal("new hint was not retained")
	}

	// Existing keys update in place and do not trigger eviction.
	hints.ObserveDNS("udp", 1000, dnsHintResponse(t, "renamed.example.",
		dnsHintAResource(t, "renamed.example.", newest, 300)))
	if len(hints.Snapshot()) != dnsHintsMaxEntries {
		t.Fatal("updating an existing IP changed the entry count")
	}

	hints.ObserveDNS("tcp", 77, []byte{0, 8, 1, 2})
	hints.Reset()
	if len(hints.Snapshot()) != 0 || len(hints.entries) != 0 || len(hints.tcp) != 0 {
		t.Fatalf("Reset left state: entries=%d tcp=%d", len(hints.entries), len(hints.tcp))
	}
}

func TestXrayCoreDNSHintsStopResets(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	core := &xrayCore{dns: newDNSHints(func() time.Time { return now })}
	core.dns.ObserveDNS("udp", 1, dnsHintResponse(t, "core.example.",
		dnsHintAResource(t, "core.example.", "192.0.2.50", 300)))
	if got := core.DNSHints(); len(got) != 1 || got[0].Name != "core.example" {
		t.Fatalf("core hints=%+v", got)
	}
	if err := core.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if got := core.DNSHints(); len(got) != 0 {
		t.Fatalf("Stop left hints: %+v", got)
	}
}

func TestDNSHintsConcurrentAccess(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	udp := dnsHintResponse(t, "race.example.",
		dnsHintAResource(t, "race.example.", "192.0.2.60", 300))
	msg := dnsHintResponse(t, "tcp.example.",
		dnsHintAResource(t, "tcp.example.", "192.0.2.61", 300))
	framed := make([]byte, 2+len(msg))
	binary.BigEndian.PutUint16(framed[:2], uint16(len(msg)))
	copy(framed[2:], msg)

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				switch i % 5 {
				case 0:
					hints.ObserveDNS("udp", uint64(worker), udp)
				case 1:
					hints.ObserveDNS("tcp", uint64(worker), framed)
				case 2:
					_ = hints.Snapshot()
				case 3:
					hints.CloseDNSFlow(uint64(worker))
				case 4:
					if worker == 0 {
						hints.Reset()
					} else {
						hints.ObserveDNS("tcp", uint64(worker), framed[:3])
					}
				}
			}
		}(worker)
	}
	wg.Wait()
	if got := hints.Snapshot(); len(got) > dnsHintsMaxEntries {
		t.Fatalf("snapshot exceeded cap: %d", len(got))
	}
}

func TestDNSHintsSnapshotDoesNotAliasInternalState(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	hints := newDNSHints(func() time.Time { return now })
	hints.ObserveDNS("udp", 1, dnsHintResponse(t, "alias.example.",
		dnsHintAResource(t, "alias.example.", "192.0.2.70", 300)))
	got := hints.Snapshot()
	got[0].Name = "mutated.example"
	again := hints.Snapshot()
	if !reflect.DeepEqual(again[0].Name, "alias.example") {
		t.Fatalf("snapshot mutation changed internal state: %+v", again)
	}
}
