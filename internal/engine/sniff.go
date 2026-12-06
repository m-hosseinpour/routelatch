package engine

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"net/netip"
	"strings"
	"time"
)

// QUIC identity sniffing (docs/contracts.md §11.4, §11.6).
//
// The engine, not the TUN service, recovers a policy domain from the first
// datagrams of a new UDP flow: the TUN path forwards every datagram with the IP
// from the SOCKS UDP header, so the domain can only come from the payload. The
// pinned core's quic sniffer is unsuitable for the ECH guard because it returns
// as soon as it finds an SNI, before it can see an Encrypted ClientHello
// extension (0xfe0d, or legacy ESNI 0xffce) that turns that SNI into a cover
// name. This file parses the client's QUIC Initial itself (RFC 9000/9001; v1,
// v2 and draft29, the same versions the pinned core understands) and scans the
// complete ClientHello for ECH before accepting an SNI.
//
// The result is in-memory policy metadata only: this file never logs, persists,
// returns or embeds a domain in an error (D21). A flow that is not provably QUIC
// with a complete, ECH-free ClientHello stays IP-only; the caller must never
// substitute an outer SNI.

const (
	// UDPSniffMaxDatagrams, UDPSniffMaxBytes and UDPSniffWindow are the sniff
	// budget from §11.6: at most four datagrams, 8KiB, or 10ms from the first
	// datagram of the flow. Exhausting the budget means IP-only: no guess and
	// no longer wait.
	UDPSniffMaxDatagrams = 4
	UDPSniffMaxBytes     = 8 << 10
	UDPSniffWindow       = 10 * time.Millisecond
)

// SniffResult is one datagram-driven sniff decision. It carries no error text
// and no destination other than the proven domain.
type SniffResult struct {
	// Domain is the proven policy domain in lowercase A-label form. It is
	// empty when the identity is IP-only (not QUIC, ECH, unknown version,
	// incomplete Initial within the budget, or no valid SNI).
	Domain string
	// Done reports that the identity will not change: either Domain is set or
	// the flow is IP-only. When Done is false the caller holds the datagrams
	// and offers the next one within Deadline.
	Done bool
}

// QUICSniffer buffers the CRYPTO stream of one new UDP flow's QUIC ClientHello.
// One sniffer belongs to one flow, is owned by that flow's ingress goroutine
// (it is not safe for concurrent use) and is never shared or persisted. The
// caller keeps the datagrams it offers (it must forward them once the sniffer is
// done); this object stores only the decrypted CRYPTO bytes, bounded by the
// budget.
type QUICSniffer struct {
	// now is a test seam; nil means time.Now.
	now func() time.Time

	deadline  time.Time
	datagrams int
	bytes     int
	crypto    quicCryptoStream
	// initialSeen records that this flow already delivered a decrypted
	// Initial, so a later non-Initial or padded datagram may still be part of
	// the split ClientHello and is worth waiting for within the budget.
	initialSeen bool
	done        bool
	domain      string
}

// NewQUICSniffer returns a sniffer for one new UDP flow. The sniff window opens
// with the first datagram offered, not at construction.
func NewQUICSniffer() *QUICSniffer { return &QUICSniffer{} }

// Deadline is the instant the sniff window closes. It is zero before the first
// datagram. At that instant the caller stops waiting and calls Finish, which
// returns IP-only unless a domain was already proven.
func (s *QUICSniffer) Deadline() time.Time { return s.deadline }

// Offer adds one datagram of the flow and reports the identity so far. The
// result is final when Done is set. A datagram that would exceed the budget is
// not parsed: the flow becomes IP-only.
func (s *QUICSniffer) Offer(datagram []byte) SniffResult {
	if s.done {
		return SniffResult{Domain: s.domain, Done: true}
	}
	now := s.clock()
	if s.datagrams == 0 {
		s.deadline = now.Add(UDPSniffWindow)
	} else if !now.Before(s.deadline) {
		return s.finish("")
	}
	if s.datagrams >= UDPSniffMaxDatagrams || len(datagram) > UDPSniffMaxBytes-s.bytes {
		return s.finish("")
	}
	s.datagrams++
	s.bytes += len(datagram)

	domain, needMore := s.parseDatagram(datagram)
	if domain != "" {
		return s.finish(domain)
	}
	if !needMore || s.datagrams >= UDPSniffMaxDatagrams || s.bytes >= UDPSniffMaxBytes {
		return s.finish("")
	}
	return SniffResult{}
}

// Finish closes the window and returns the identity. A domain already proven is
// kept; anything else is IP-only.
func (s *QUICSniffer) Finish() SniffResult {
	if s.done {
		return SniffResult{Domain: s.domain, Done: true}
	}
	return s.finish("")
}

func (s *QUICSniffer) finish(domain string) SniffResult {
	s.done = true
	s.domain = domain
	return SniffResult{Domain: domain, Done: true}
}

func (s *QUICSniffer) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// parseDatagram parses the QUIC packets of one datagram and reports either a
// proven domain or that more CRYPTO data may still complete the ClientHello.
// A malformed packet, an unknown version, a datagram with no Initial and no
// earlier Initial for this flow, or a ClientHello that is complete but unusable
// is IP-only (needMore false).
func (s *QUICSniffer) parseDatagram(p []byte) (domain string, needMore bool) {
	if len(p) == 0 {
		return "", false
	}
	rest := p
	first := true
	sawInitial := false
	for len(rest) > 0 {
		// Some stacks pad the datagram with zero bytes after the last packet.
		// A valid short-header packet always has the fixed bit set, so a zero
		// byte cannot start one. Zero padding is only valid after a packet.
		for len(rest) > 0 && rest[0] == 0 {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			if first {
				return "", false // no packet at all, not a split Initial
			}
			break
		}
		if len(rest) < 5 || rest[0]&0x80 == 0 {
			// Short header: never the first packet of a client flight, and
			// unparseable without the connection ID length.
			if first {
				return "", false
			}
			return "", true
		}
		if rest[0]&0x40 == 0 {
			// Long header without the fixed bit is not a QUIC packet.
			return "", false
		}

		version := binary.BigEndian.Uint32(rest[1:5])
		spec, ok := quicVersions[version]
		if !ok {
			// Unknown or version-negotiation packet: never guess.
			return "", false
		}

		pos := 5
		if pos >= len(rest) {
			return "", false
		}
		dcidLen := int(rest[pos])
		pos++
		if dcidLen < 1 || dcidLen > 20 || pos+dcidLen > len(rest) {
			return "", false
		}
		dcid := rest[pos : pos+dcidLen]
		pos += dcidLen
		if pos >= len(rest) {
			return "", false
		}
		scidLen := int(rest[pos])
		pos++
		if scidLen > 20 || pos+scidLen > len(rest) {
			return "", false
		}
		pos += scidLen

		packetType := (rest[0] >> 4) & 0x03
		kind, ok := spec.kind(packetType)
		if !ok || kind == quicPacketRetry {
			// Retry carries no Length field and is never sent by a client.
			return "", false
		}
		isInitial := kind == quicPacketInitial
		if isInitial {
			sawInitial = true
			s.initialSeen = true
			tokenLen, n, ok := readQUICVarint(rest[pos:])
			if !ok || tokenLen > uint64(len(rest)-pos-n) {
				return "", false
			}
			pos += n + int(tokenLen)
		}
		length, n, ok := readQUICVarint(rest[pos:])
		if !ok {
			return "", false
		}
		pos += n
		if length > uint64(len(rest)-pos) {
			// UDP datagrams are atomic, so a short packet is truncated, not
			// split across datagrams.
			return "", false
		}
		packetEnd := pos + int(length)
		if !isInitial {
			// Coalesced 0-RTT/Handshake packets carry no CRYPTO we need here;
			// skip them by their Length and keep scanning Initials.
			rest = rest[packetEnd:]
			first = false
			continue
		}
		plaintext, ok := decryptQUICInitial(spec, dcid, rest[:packetEnd], pos)
		if !ok {
			return "", false
		}
		if !s.crypto.consumeFrames(plaintext) {
			return "", false
		}
		if domain, state := scanClientHello(s.crypto.prefix()); state != clientHelloIncomplete {
			if state == clientHelloDomain {
				return domain, false
			}
			return "", false
		}
		rest = rest[packetEnd:]
		first = false
	}
	if !sawInitial && !s.initialSeen {
		// The datagram carried no Initial (and this flow has not seen one):
		// there is no CRYPTO stream to wait for.
		return "", false
	}
	return "", true
}

// ---- QUIC Initial decryption (RFC 9001 §5) ----

// quicPacketKind is the long-header packet type for one version. The four
// type bits are not stable across versions: v2 rotates the mapping so
// Initial=1 (v1 0-RTT), 0-RTT=2, Handshake=3 (v1 Retry) and Retry=0 (v1
// Initial). Parsing by a fixed v1 assumption would misread every v2 type and
// cannot distinguish a v2 Retry from an Initial-shaped packet.
type quicPacketKind int

const (
	quicPacketInitial quicPacketKind = iota
	quicPacketZeroRTT
	quicPacketHandshake
	quicPacketRetry
)

type quicVersionSpec struct {
	initialType   byte
	zeroRTTType   byte
	handshakeType byte
	retryType     byte
	salt          []byte
	labelPrefix   string
}

func (spec quicVersionSpec) kind(packetType byte) (quicPacketKind, bool) {
	switch packetType {
	case spec.initialType:
		return quicPacketInitial, true
	case spec.zeroRTTType:
		return quicPacketZeroRTT, true
	case spec.handshakeType:
		return quicPacketHandshake, true
	case spec.retryType:
		return quicPacketRetry, true
	default:
		return 0, false
	}
}

var quicVersions = map[uint32]quicVersionSpec{
	0x1: { // RFC 9001 v1
		initialType:   0b00,
		zeroRTTType:   0b01,
		handshakeType: 0b10,
		retryType:     0b11,
		salt:          []byte{0x38, 0x76, 0x2c, 0xf7, 0xf5, 0x59, 0x34, 0xb3, 0x4d, 0x17, 0x9a, 0xe6, 0xa4, 0xc8, 0x0c, 0xad, 0xcc, 0xbb, 0x7f, 0x0a},
		labelPrefix:   "quic",
	},
	0x6b3343cf: { // RFC 9369 v2; Initial=1, 0-RTT=2, Handshake=3, Retry=0
		initialType:   0b01,
		zeroRTTType:   0b10,
		handshakeType: 0b11,
		retryType:     0b00,
		salt:          []byte{0x0d, 0xed, 0xe3, 0xde, 0xf7, 0x00, 0xa6, 0xdb, 0x81, 0x93, 0x81, 0xbe, 0x6e, 0x26, 0x9d, 0xcb, 0xf9, 0xbd, 0x2e, 0xd9},
		labelPrefix:   "quicv2",
	},
	0xff00001d: { // draft-29, still deployed
		initialType:   0b00,
		zeroRTTType:   0b01,
		handshakeType: 0b10,
		retryType:     0b11,
		salt:          []byte{0xaf, 0xbf, 0xec, 0x28, 0x99, 0x93, 0xd2, 0x4c, 0x9e, 0x97, 0x86, 0xf1, 0x9c, 0x61, 0x11, 0xe0, 0x43, 0x90, 0xa8, 0x99},
		labelPrefix:   "quic",
	},
}

// decryptQUICInitial removes header protection and opens one Initial. pnOffset
// is the offset of the packet number; the packet ends at len(packet).
func decryptQUICInitial(spec quicVersionSpec, dcid, packet []byte, pnOffset int) ([]byte, bool) {
	// The header-protection sample starts four bytes after the packet number
	// and is 16 bytes long.
	if pnOffset+4+16 > len(packet) {
		return nil, false
	}
	key, iv, hp := quicInitialKeys(spec, dcid)
	block, err := aes.NewCipher(hp)
	if err != nil {
		return nil, false
	}
	mask := make([]byte, block.BlockSize())
	block.Encrypt(mask, packet[pnOffset+4:pnOffset+4+block.BlockSize()])

	firstByte := packet[0] ^ (mask[0] & 0x0f)
	pnLen := int(firstByte&0x03) + 1
	if pnOffset+pnLen > len(packet) {
		return nil, false
	}
	pn := make([]byte, pnLen)
	for i := range pn {
		pn[i] = packet[pnOffset+i] ^ mask[i+1]
	}

	header := make([]byte, pnOffset+pnLen)
	copy(header, packet[:pnOffset+pnLen])
	header[0] = firstByte
	copy(header[pnOffset:], pn)

	block, err = aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false
	}
	nonce := make([]byte, len(iv))
	copy(nonce, iv)
	for i := range pn {
		nonce[len(nonce)-len(pn)+i] ^= pn[i]
	}
	plaintext, err := aead.Open(nil, nonce, packet[pnOffset+pnLen:], header)
	if err != nil {
		return nil, false
	}
	return plaintext, true
}

func quicInitialKeys(spec quicVersionSpec, dcid []byte) (key, iv, hp []byte) {
	initialSecret := hkdfExtractSHA256(spec.salt, dcid)
	clientSecret := hkdfExpandLabelSHA256(initialSecret, "client in", sha256.Size)
	key = hkdfExpandLabelSHA256(clientSecret, spec.labelPrefix+" key", 16)
	iv = hkdfExpandLabelSHA256(clientSecret, spec.labelPrefix+" iv", 12)
	hp = hkdfExpandLabelSHA256(clientSecret, spec.labelPrefix+" hp", 16)
	return key, iv, hp
}

// hkdfExtractSHA256 is HKDF-Extract with HMAC-SHA256 (RFC 5869). It is written
// here, not imported, so the sniff path stays inside the pinned dependency set.
func hkdfExtractSHA256(salt, ikm []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

// hkdfExpandLabelSHA256 is HKDF-Expand-Label from TLS 1.3 (RFC 8446 §7.1) for
// the output lengths QUIC needs (12 and 16 bytes, one HMAC block).
func hkdfExpandLabelSHA256(secret []byte, label string, length int) []byte {
	full := "tls13 " + label
	info := make([]byte, 0, 2+1+len(full)+1)
	info = binary.BigEndian.AppendUint16(info, uint16(length))
	info = append(info, byte(len(full)))
	info = append(info, full...)
	info = append(info, 0)

	out := make([]byte, 0, length)
	var previous []byte
	for counter := byte(1); len(out) < length; counter++ {
		mac := hmac.New(sha256.New, secret)
		mac.Write(previous)
		mac.Write(info)
		mac.Write([]byte{counter})
		previous = mac.Sum(nil)
		out = append(out, previous...)
	}
	return out[:length]
}

func readQUICVarint(p []byte) (value uint64, n int, ok bool) {
	if len(p) == 0 {
		return 0, 0, false
	}
	switch p[0] >> 6 {
	case 0:
		return uint64(p[0] & 0x3f), 1, true
	case 1:
		if len(p) < 2 {
			return 0, 0, false
		}
		return uint64(binary.BigEndian.Uint16(p)) & 0x3fff, 2, true
	case 2:
		if len(p) < 4 {
			return 0, 0, false
		}
		return uint64(binary.BigEndian.Uint32(p)) & 0x3fffffff, 4, true
	default:
		if len(p) < 8 {
			return 0, 0, false
		}
		return binary.BigEndian.Uint64(p) & 0x3fffffffffffffff, 8, true
	}
}

// quicCryptoStream reassembles the CRYPTO stream of the client's Initials,
// including a ClientHello split across several packets or datagrams. Only the
// contiguous prefix from offset zero can be parsed; a frame beyond the sniff
// byte budget is rejected instead of allocating attacker-chosen memory.
type quicCryptoStream struct {
	data   []byte
	filled []bool
	have   int
}

func (c *quicCryptoStream) prefix() []byte { return c.data[:c.have] }

func (c *quicCryptoStream) add(offset int, payload []byte) bool {
	end := offset + len(payload)
	if offset < 0 || end > UDPSniffMaxBytes {
		return false
	}
	if end > len(c.data) {
		grow := end - len(c.data)
		c.data = append(c.data, make([]byte, grow)...)
		c.filled = append(c.filled, make([]bool, grow)...)
	}
	copy(c.data[offset:], payload)
	for i := offset; i < end; i++ {
		c.filled[i] = true
	}
	for c.have < len(c.filled) && c.filled[c.have] {
		c.have++
	}
	return true
}

// consumeFrames reads the frames permitted in an Initial packet. PADDING, PING
// and ACK carry no identity; CRYPTO feeds the ClientHello. Anything else is a
// malformed Initial for our purposes.
func (c *quicCryptoStream) consumeFrames(payload []byte) bool {
	r := &quicFrames{p: payload}
	for len(r.p) > 0 {
		frameType, ok := r.varint()
		if !ok {
			return false
		}
		switch frameType {
		case 0x00, 0x01: // PADDING, PING
		case 0x02, 0x03: // ACK, ACK with ECN
			// Largest Acknowledged, ACK Delay, ACK Range Count, First Range.
			for i := 0; i < 4; i++ {
				if _, ok := r.varint(); !ok {
					return false
				}
			}
			rangeCount, ok := r.varint()
			if !ok || rangeCount > uint64(len(r.p)) {
				return false
			}
			for i := uint64(0); i < rangeCount*2; i++ {
				if _, ok := r.varint(); !ok {
					return false
				}
			}
			if frameType == 0x03 {
				for i := 0; i < 3; i++ { // ECT0, ECT1, ECT-CE
					if _, ok := r.varint(); !ok {
						return false
					}
				}
			}
		case 0x06: // CRYPTO
			offset, ok := r.varint()
			if !ok {
				return false
			}
			length, ok := r.varint()
			if !ok || offset > UDPSniffMaxBytes || length > uint64(len(r.p)) {
				return false
			}
			data, ok := r.take(int(length))
			if !ok || !c.add(int(offset), data) {
				return false
			}
		case 0x1c: // CONNECTION_CLOSE (only this type is permitted in an Initial)
			for i := 0; i < 2; i++ { // Error Code, Frame Type
				if _, ok := r.varint(); !ok {
					return false
				}
			}
			length, ok := r.varint()
			if !ok || length > uint64(len(r.p)) {
				return false
			}
			if _, ok := r.take(int(length)); !ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// quicFrames is a cursor over one decrypted Initial payload.
type quicFrames struct{ p []byte }

func (r *quicFrames) varint() (uint64, bool) {
	value, n, ok := readQUICVarint(r.p)
	if !ok {
		return 0, false
	}
	r.p = r.p[n:]
	return value, true
}

func (r *quicFrames) take(n int) ([]byte, bool) {
	if n < 0 || n > len(r.p) {
		return nil, false
	}
	b := r.p[:n]
	r.p = r.p[n:]
	return b, true
}

// ---- ClientHello scan ----

type clientHelloState int

const (
	clientHelloIncomplete clientHelloState = iota
	clientHelloDomain
	clientHelloIPOnly
)

// scanClientHello reads the first handshake message of the CRYPTO stream. It
// returns a domain only for a complete ClientHello with exactly one valid
// host_name and no encrypted_client_hello (0xfe0d) or legacy ESNI/ECH (0xffce)
// extension.
func scanClientHello(data []byte) (string, clientHelloState) {
	if len(data) < 4 {
		return "", clientHelloIncomplete
	}
	if data[0] != 0x01 {
		return "", clientHelloIPOnly // the first flight must start with a ClientHello
	}
	length := int(data[1])<<16 | int(data[2])<<8 | int(data[3])
	if length > UDPSniffMaxBytes-4 {
		// The handshake header also consumes the sniff byte budget, so this
		// body can never complete.
		return "", clientHelloIPOnly
	}
	if len(data) < 4+length {
		return "", clientHelloIncomplete
	}
	body := data[4 : 4+length]

	if len(body) < 2 || body[0] != 3 { // legacy_version major 3
		return "", clientHelloIPOnly
	}
	body = body[2:]
	if len(body) < 32 { // random
		return "", clientHelloIPOnly
	}
	body = body[32:]
	if len(body) < 1 {
		return "", clientHelloIPOnly
	}
	sessionIDLen := int(body[0])
	body = body[1:]
	if sessionIDLen > 32 || len(body) < sessionIDLen {
		return "", clientHelloIPOnly
	}
	body = body[sessionIDLen:]
	if len(body) < 2 {
		return "", clientHelloIPOnly
	}
	cipherSuitesLen := int(body[0])<<8 | int(body[1])
	body = body[2:]
	if cipherSuitesLen < 2 || cipherSuitesLen%2 != 0 || len(body) < cipherSuitesLen {
		return "", clientHelloIPOnly
	}
	body = body[cipherSuitesLen:]
	if len(body) < 1 {
		return "", clientHelloIPOnly
	}
	compressionLen := int(body[0])
	body = body[1:]
	if compressionLen < 1 || len(body) < compressionLen {
		return "", clientHelloIPOnly
	}
	body = body[compressionLen:]
	if len(body) < 2 {
		return "", clientHelloIPOnly
	}
	extensionsLen := int(body[0])<<8 | int(body[1])
	body = body[2:]
	if extensionsLen != len(body) {
		return "", clientHelloIPOnly
	}

	var name string
	haveName := false
	extensions := body
	for len(extensions) > 0 {
		if len(extensions) < 4 {
			return "", clientHelloIPOnly
		}
		extensionType := uint16(extensions[0])<<8 | uint16(extensions[1])
		extensionLen := int(extensions[2])<<8 | int(extensions[3])
		extensions = extensions[4:]
		if extensionLen > len(extensions) {
			return "", clientHelloIPOnly
		}
		value := extensions[:extensionLen]
		switch extensionType {
		case 0xfe0d, 0xffce: // encrypted_client_hello (RFC 9849), legacy ESNI/ECH
			// The visible SNI is a cover name. Never use it as identity.
			return "", clientHelloIPOnly
		case 0x0000: // server_name
			if haveName {
				return "", clientHelloIPOnly
			}
			parsed, ok := clientHelloServerName(value)
			if !ok {
				return "", clientHelloIPOnly
			}
			name = parsed
			haveName = true
		}
		extensions = extensions[extensionLen:]
	}
	if !haveName {
		return "", clientHelloIPOnly
	}
	host, ok := validSniffedHost(name)
	if !ok {
		return "", clientHelloIPOnly
	}
	return host, clientHelloDomain
}

// clientHelloServerName returns the single host_name from an SNI extension.
func clientHelloServerName(data []byte) (string, bool) {
	if len(data) < 2 {
		return "", false
	}
	listLen := int(data[0])<<8 | int(data[1])
	if listLen != len(data)-2 || listLen < 3 {
		return "", false
	}
	list := data[2:]
	name := ""
	for len(list) > 0 {
		if len(list) < 3 {
			return "", false
		}
		nameType := list[0]
		nameLen := int(list[1])<<8 | int(list[2])
		list = list[3:]
		if nameLen > len(list) {
			return "", false
		}
		if nameType == 0 {
			if name != "" {
				return "", false // more than one host_name
			}
			name = string(list[:nameLen])
		}
		list = list[nameLen:]
	}
	if name == "" {
		return "", false
	}
	return name, true
}

// validSniffedHost accepts only an ASCII DNS hostname. A non-ASCII name, an IP
// literal, an all-numeric top label (the old-style numeric host the routing
// normalizer rejects), a control character or a trailing dot is not a policy
// identity.
func validSniffedHost(name string) (string, bool) {
	if len(name) == 0 || len(name) > 253 || strings.HasSuffix(name, ".") {
		return "", false
	}
	if addr, err := netip.ParseAddr(name); err == nil && addr.IsValid() {
		return "", false
	}
	host := strings.ToLower(name)
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return "", false
		}
	}
	numericTop := true
	for i := 0; i < len(labels[len(labels)-1]); i++ {
		if c := labels[len(labels)-1][i]; c < '0' || c > '9' {
			numericTop = false
			break
		}
	}
	if numericTop {
		return "", false
	}
	return host, true
}
