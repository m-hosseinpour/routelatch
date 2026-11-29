package engine

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"
	"time"

	corequic "github.com/xtls/xray-core/common/protocol/quic"
)

// The fixtures below build real QUIC Initials (version, DCID, Initial keys,
// header protection, AEAD) so the sniffer is tested against the wire format and
// not a private encoding. The pinned core's own quic sniffer parses the same
// bytes in the cross-checks, which independently validates the key schedule.

const testDCID = "rltest01"

type helloOptions struct {
	sni       string
	ech       bool
	sessionID []byte
}

func buildClientHello(t *testing.T, opts helloOptions) []byte {
	t.Helper()
	body := []byte{0x03, 0x03}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("random: %v", err)
	}
	body = append(body, random...)
	sessionID := opts.sessionID
	if sessionID == nil {
		sessionID = make([]byte, 32)
	}
	body = append(body, byte(len(sessionID)))
	body = append(body, sessionID...)
	body = append(body, 0x00, 0x06) // cipher suites length
	body = append(body, 0x13, 0x01, 0x13, 0x02, 0x13, 0x03)
	body = append(body, 0x01, 0x00) // compression: null

	var extensions []byte
	if opts.sni != "" || opts.ech {
		name := opts.sni
		if name == "" {
			name = "cover.invalid"
		}
		entry := append([]byte{0x00, byte(len(name) >> 8), byte(len(name))}, name...)
		list := append([]byte{byte(len(entry) >> 8), byte(len(entry))}, entry...)
		extensions = append(extensions, 0x00, 0x00, byte(len(list)>>8), byte(len(list)))
		extensions = append(extensions, list...)
	}
	// supported_versions (TLS 1.3)
	extensions = append(extensions, 0x00, 0x2b, 0x00, 0x03, 0x02, 0x03, 0x04)
	// key_share with a dummy group
	extensions = append(extensions, 0x00, 0x33, 0x00, 0x0a, 0x00, 0x08, 0x00, 0x1d, 0x00, 0x04, 0xaa, 0xbb, 0xcc, 0xdd)
	if opts.ech {
		// encrypted_client_hello: the visible SNI above is a cover name.
		ech := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07}
		extensions = append(extensions, 0xfe, 0x0d, byte(len(ech)>>8), byte(len(ech)))
		extensions = append(extensions, ech...)
	}
	body = append(body, byte(len(extensions)>>8), byte(len(extensions)))
	body = append(body, extensions...)

	handshake := append([]byte{0x01, 0x00, 0x00, 0x00}, body...)
	n := len(body)
	handshake[1], handshake[2], handshake[3] = byte(n>>16), byte(n>>8), byte(n)
	return handshake
}

func appendQUICVarint(dst []byte, v int) []byte {
	switch {
	case v < 64:
		return append(dst, byte(v))
	case v < 16384:
		return append(dst, byte(0x40|v>>8), byte(v))
	case v < 1<<30:
		return append(dst, byte(0x80|v>>24), byte(v>>16), byte(v>>8), byte(v))
	default:
		out := make([]byte, 8)
		binary.BigEndian.PutUint64(out, uint64(v))
		out[0] |= 0xc0
		return append(dst, out...)
	}
}

// buildInitialPacket returns one datagram holding one Initial packet with a
// single CRYPTO frame at offset. pad adds PADDING frames inside the packet.
func buildInitialPacket(t *testing.T, version uint32, offset int, crypto []byte, pad int) []byte {
	t.Helper()
	spec, ok := quicVersions[version]
	if !ok {
		t.Fatalf("no version spec for %#x", version)
	}
	dcid := []byte(testDCID)

	payload := appendQUICVarint(nil, 0x06)
	payload = appendQUICVarint(payload, offset)
	payload = appendQUICVarint(payload, len(crypto))
	payload = append(payload, crypto...)
	payload = append(payload, make([]byte, pad)...) // PADDING frames

	pn := []byte{0x00}
	length := len(pn) + len(payload) + 16 // 16-byte GCM tag

	prefix := []byte{0xc0 | spec.initialType<<4}
	var versionBytes [4]byte
	binary.BigEndian.PutUint32(versionBytes[:], version)
	prefix = append(prefix, versionBytes[:]...)
	prefix = append(prefix, byte(len(dcid)))
	prefix = append(prefix, dcid...)
	prefix = append(prefix, 0x00) // SCID length
	prefix = append(prefix, 0x00) // token length
	prefix = appendQUICVarint(prefix, length)

	key, iv, hp := quicInitialKeys(spec, dcid)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	nonce := append([]byte(nil), iv...)
	for i := range pn {
		nonce[len(nonce)-len(pn)+i] ^= pn[i]
	}
	aad := append(append([]byte(nil), prefix...), pn...)
	packet := append(prefix, pn...)
	packet = aead.Seal(packet, nonce, payload, aad)

	// Header protection (RFC 9001 §5.4).
	pnOffset := len(prefix)
	if len(packet) < pnOffset+4+16 {
		t.Fatalf("packet too short for header protection: %d bytes", len(packet))
	}
	hpBlock, err := aes.NewCipher(hp)
	if err != nil {
		t.Fatalf("hp cipher: %v", err)
	}
	mask := make([]byte, hpBlock.BlockSize())
	hpBlock.Encrypt(mask, packet[pnOffset+4:pnOffset+4+hpBlock.BlockSize()])
	packet[0] ^= mask[0] & 0x0f
	for i := range pn {
		packet[pnOffset+i] ^= mask[i+1]
	}
	return packet
}

// splitInitials splits the CRYPTO stream into datagrams of at most chunk bytes
// of CRYPTO data each, preserving offsets (the split-Initial case).
func splitInitials(t *testing.T, version uint32, stream []byte, parts int) [][]byte {
	t.Helper()
	if parts < 1 || parts > len(stream) {
		t.Fatalf("bad split %d for %d bytes", parts, len(stream))
	}
	size := (len(stream) + parts - 1) / parts
	var datagrams [][]byte
	for offset := 0; offset < len(stream); offset += size {
		end := offset + size
		if end > len(stream) {
			end = len(stream)
		}
		datagrams = append(datagrams, buildInitialPacket(t, version, offset, stream[offset:end], 32))
	}
	return datagrams
}

func sniffAll(t *testing.T, sniffer *QUICSniffer, datagrams [][]byte) SniffResult {
	t.Helper()
	var last SniffResult
	for _, dg := range datagrams {
		last = sniffer.Offer(dg)
		if last.Done {
			return last
		}
	}
	return last
}

// coreDomain runs the pinned core's sniffer over a copy of the same datagrams.
// SniffQUIC unprotects headers in place, so it must never see our buffers.
func coreDomain(datagrams ...[]byte) (string, error) {
	var all []byte
	for _, dg := range datagrams {
		all = append(all, dg...)
	}
	header, err := corequic.SniffQUIC(all)
	if err != nil {
		return "", err
	}
	return header.Domain(), nil
}

func TestQUICSnifferProvenDomains(t *testing.T) {
	cases := []struct {
		name    string
		version uint32
	}{
		{"v1", 0x1},
		{"v2", 0x6b3343cf},
		{"draft29", 0xff00001d},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stream := buildClientHello(t, helloOptions{sni: "Quic.Example.COM"})
			dg := buildInitialPacket(t, tc.version, 0, stream, 64)

			got := sniffAll(t, NewQUICSniffer(), [][]byte{dg})
			if !got.Done || got.Domain != "quic.example.com" {
				t.Fatalf("sniff = %+v, want quic.example.com", got)
			}
			if domain, err := coreDomain(dg); err != nil || domain != "Quic.Example.COM" {
				// The core returns the SNI verbatim; ours is the normalized
				// policy identity.
				t.Fatalf("core sniffer = %q, %v; fixture is not interoperable", domain, err)
			}
		})
	}
}

func TestQUICSnifferSplitClientHello(t *testing.T) {
	for _, parts := range []int{2, 3, 4} {
		t.Run("parts_"+strconv.Itoa(parts), func(t *testing.T) {
			stream := buildClientHello(t, helloOptions{sni: "split.example"})
			datagrams := splitInitials(t, 0x1, stream, parts)
			if len(datagrams) != parts {
				t.Fatalf("built %d datagrams, want %d", len(datagrams), parts)
			}

			sniffer := NewQUICSniffer()
			for i, dg := range datagrams {
				got := sniffer.Offer(dg)
				if i < len(datagrams)-1 {
					if got.Done {
						t.Fatalf("datagram %d decided early: %+v", i, got)
					}
					continue
				}
				if !got.Done || got.Domain != "split.example" {
					t.Fatalf("final sniff = %+v", got)
				}
			}
			if domain, err := coreDomain(datagrams...); err != nil || domain != "split.example" {
				t.Fatalf("core sniffer = %q, %v; fixture is not interoperable", domain, err)
			}
		})
	}
}

func TestQUICSnifferOutOfOrderCrypto(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "reorder.example"})
	datagrams := splitInitials(t, 0x1, stream, 2)
	sniffer := NewQUICSniffer()
	if got := sniffer.Offer(datagrams[1]); got.Done {
		t.Fatalf("second half decided early: %+v", got)
	}
	if got := sniffer.Offer(datagrams[0]); !got.Done || got.Domain != "reorder.example" {
		t.Fatalf("sniff after the missing half = %+v", got)
	}
}

func TestQUICSnifferECHIsIPOnly(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "cover.example", ech: true})
	dg := buildInitialPacket(t, 0x1, 0, stream, 64)

	got := sniffAll(t, NewQUICSniffer(), [][]byte{dg})
	if !got.Done || got.Domain != "" {
		t.Fatalf("sniff = %+v, want a decided IP-only identity for ECH", got)
	}
	// The pinned core returns the cover SNI because it never reads ECH. That
	// would be a policy identity substitution, which is exactly what this
	// guard prevents.
	if domain, err := coreDomain(dg); err != nil || domain != "cover.example" {
		t.Fatalf("core sniffer = %q, %v; the ECH fixture did not exercise the guard", domain, err)
	}
}

func TestQUICSnifferRejectsNonIdentities(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) [][]byte
	}{
		{
			name: "not quic",
			build: func(t *testing.T) [][]byte {
				return [][]byte{[]byte("\x12\x34\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x07example\x03com\x00\x00\x01\x00\x01")}
			},
		},
		{
			name: "unknown version",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "unknown.example"})
				dg := buildInitialPacket(t, 0x1, 0, stream, 64)
				// Rewrite the version field; the packet no longer decrypts, but
				// the unknown version is rejected before that matters.
				dg[1], dg[2], dg[3], dg[4] = 0x12, 0x34, 0x56, 0x78
				return [][]byte{dg}
			},
		},
		{
			name: "no sni",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{})
				return [][]byte{buildInitialPacket(t, 0x1, 0, stream, 64)}
			},
		},
		{
			name: "sni is an ip literal",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "203.0.113.9"})
				return [][]byte{buildInitialPacket(t, 0x1, 0, stream, 64)}
			},
		},
		{
			name: "sni trailing dot",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "trailing.example."})
				return [][]byte{buildInitialPacket(t, 0x1, 0, stream, 64)}
			},
		},
		{
			name: "sni bad label",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "-bad.example"})
				return [][]byte{buildInitialPacket(t, 0x1, 0, stream, 64)}
			},
		},
		{
			name: "sni non ascii",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "münchen.example"})
				return [][]byte{buildInitialPacket(t, 0x1, 0, stream, 64)}
			},
		},
		{
			name: "truncated initial",
			build: func(t *testing.T) [][]byte {
				stream := buildClientHello(t, helloOptions{sni: "truncated.example"})
				dg := buildInitialPacket(t, 0x1, 0, stream, 64)
				return [][]byte{dg[:len(dg)-10]}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sniffAll(t, NewQUICSniffer(), tc.build(t))
			if !got.Done || got.Domain != "" {
				t.Fatalf("sniff = %+v, want a decided IP-only identity", got)
			}
		})
	}
}

func TestQUICSnifferCoalescedZeroRTT(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "coalesced.example"})
	datagrams := splitInitials(t, 0x1, stream, 2)
	// A coalesced long-header 0-RTT packet after the first Initial half. Only
	// its Length field has to be skippable; the CRYPTO data arrives in the
	// second datagram.
	zeroRTT := []byte{0xd0 | 0x01}
	zeroRTT = append(zeroRTT, 0x00, 0x00, 0x00, 0x01) // v1
	zeroRTT = append(zeroRTT, byte(len(testDCID)))
	zeroRTT = append(zeroRTT, []byte(testDCID)...)
	zeroRTT = append(zeroRTT, 0x00) // SCID length
	zeroRTT = appendQUICVarint(zeroRTT, 8)
	zeroRTT = append(zeroRTT, make([]byte, 8)...)

	sniffer := NewQUICSniffer()
	if got := sniffer.Offer(append(append([]byte(nil), datagrams[0]...), zeroRTT...)); got.Done {
		t.Fatalf("first datagram decided early: %+v", got)
	}
	if got := sniffer.Offer(datagrams[1]); !got.Done || got.Domain != "coalesced.example" {
		t.Fatalf("sniff = %+v", got)
	}
}

func TestQUICSnifferDatagramBudget(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "budget.example"})
	// Five datagrams: the fifth is over the datagram cap even though it would
	// complete the ClientHello.
	datagrams := splitInitials(t, 0x1, stream, 4)
	last := datagrams[len(datagrams)-1]
	datagrams = append(datagrams, buildInitialPacket(t, 0x1, len(stream), last[:1], 32))
	got := sniffAll(t, NewQUICSniffer(), datagrams[:4])
	if !got.Done || got.Domain == "" {
		t.Fatalf("four-datagram split = %+v, want the domain", got)
	}

	big := splitInitials(t, 0x1, buildClientHello(t, helloOptions{sni: "five.example"}), 5)
	got = sniffAll(t, NewQUICSniffer(), big)
	if !got.Done || got.Domain != "" {
		t.Fatalf("five-datagram split = %+v, want IP-only", got)
	}
}

func TestQUICSnifferByteBudget(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "bytes.example"})
	// Pad every packet to about 2100 bytes; the fourth datagram would cross
	// the 8KiB budget.
	var datagrams [][]byte
	parts := 4
	size := (len(stream) + parts - 1) / parts
	for offset := 0; offset < len(stream); offset += size {
		end := min(offset+size, len(stream))
		datagrams = append(datagrams, buildInitialPacket(t, 0x1, offset, stream[offset:end], 2000))
	}
	var total int
	for _, dg := range datagrams {
		total += len(dg)
	}
	if total <= UDPSniffMaxBytes {
		t.Fatalf("fixture is only %d bytes, does not cross the budget", total)
	}
	got := sniffAll(t, NewQUICSniffer(), datagrams)
	if !got.Done || got.Domain != "" {
		t.Fatalf("sniff = %+v, want IP-only after the byte budget", got)
	}
}

func TestQUICSnifferDeadline(t *testing.T) {
	now := time.Unix(1000, 0)
	sniffer := NewQUICSniffer()
	sniffer.now = func() time.Time { return now }

	stream := buildClientHello(t, helloOptions{sni: "late.example"})
	datagrams := splitInitials(t, 0x1, stream, 2)
	if got := sniffer.Offer(datagrams[0]); got.Done {
		t.Fatalf("decided on the first half: %+v", got)
	}
	if want := now.Add(UDPSniffWindow); !sniffer.Deadline().Equal(want) {
		t.Fatalf("deadline = %v, want %v", sniffer.Deadline(), want)
	}
	now = now.Add(UDPSniffWindow + time.Millisecond)
	if got := sniffer.Offer(datagrams[1]); !got.Done || got.Domain != "" {
		t.Fatalf("late datagram = %+v, want IP-only", got)
	}
	if got := sniffer.Finish(); !got.Done || got.Domain != "" {
		t.Fatalf("finish = %+v", got)
	}
}

func TestQUICSnifferFinishKeepsProvenDomain(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "kept.example"})
	sniffer := NewQUICSniffer()
	if got := sniffer.Offer(buildInitialPacket(t, 0x1, 0, stream, 32)); got.Domain != "kept.example" {
		t.Fatalf("sniff = %+v", got)
	}
	if got := sniffer.Finish(); got.Domain != "kept.example" || !got.Done {
		t.Fatalf("finish = %+v", got)
	}
}

func TestQUICSnifferPaddedDatagram(t *testing.T) {
	stream := buildClientHello(t, helloOptions{sni: "pad.example"})
	dg := buildInitialPacket(t, 0x1, 0, stream, 32)
	dg = append(dg, make([]byte, 1200-len(dg))...) // datagram padding after the packet
	got := sniffAll(t, NewQUICSniffer(), [][]byte{dg})
	if !got.Done || got.Domain != "pad.example" {
		t.Fatalf("sniff = %+v", got)
	}
}

func TestSniffedHostValidation(t *testing.T) {
	for _, tc := range []struct {
		in    string
		want  string
		valid bool
	}{
		{"Example.COM", "example.com", true},
		{"a.b.c", "a.b.c", true},
		{"xn--mnchen-3ya.example", "xn--mnchen-3ya.example", true},
		{"", "", false},
		{"-a.example", "", false},
		{"a-.example", "", false},
		{"a..example", "", false},
		{".a.example", "", false},
		{"a.example.", "", false},
		{"127.0.0.1", "", false},
		{"999.1.1.1", "", false},
		{"host.123", "", false},
		{"[::1]", "", false},
		{"bad_host.example", "", false},
		{"a b.example", "", false},
		{strings.Repeat("a", 64) + ".example", "", false},
	} {
		got, ok := validSniffedHost(tc.in)
		if ok != tc.valid || got != tc.want {
			t.Fatalf("validSniffedHost(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.valid)
		}
	}
}
