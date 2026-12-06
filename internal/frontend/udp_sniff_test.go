package frontend

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// These fixtures build real QUIC v1 Initials (Initial keys, header protection,
// AEAD) so the frontend sniff path runs the engine parser, not a scripted
// stand-in. The wire format matches internal/engine/sniff_test.go; this copy
// exists only because test helpers cannot cross package boundaries.

const udpSniffFixtureDCID = "rlsniff1"

var udpSniffFixtureSalt = []byte{0x38, 0x76, 0x2c, 0xf7, 0xf5, 0x59, 0x34, 0xb3, 0x4d, 0x17, 0x9a, 0xe6, 0xa4, 0xc8, 0x0c, 0xad, 0xcc, 0xbb, 0x7f, 0x0a}

func udpSniffVarint(dst []byte, v int) []byte {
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

func udpSniffHKDFExtract(salt, ikm []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

func udpSniffHKDFExpandLabel(secret []byte, label string, length int) []byte {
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

func udpSniffClientHello(t *testing.T, sni string, ech bool, padding int) []byte {
	t.Helper()
	body := []byte{0x03, 0x03}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("random: %v", err)
	}
	body = append(body, random...)
	body = append(body, 32)
	body = append(body, make([]byte, 32)...)
	body = append(body, 0x00, 0x06, 0x13, 0x01, 0x13, 0x02, 0x13, 0x03)
	body = append(body, 0x01, 0x00)

	entry := append([]byte{0x00, byte(len(sni) >> 8), byte(len(sni))}, sni...)
	list := append([]byte{byte(len(entry) >> 8), byte(len(entry))}, entry...)
	extensions := append([]byte{0x00, 0x00, byte(len(list) >> 8), byte(len(list))}, list...)
	extensions = append(extensions, 0x00, 0x2b, 0x00, 0x03, 0x02, 0x03, 0x04)
	extensions = append(extensions, 0x00, 0x33, 0x00, 0x0a, 0x00, 0x08, 0x00, 0x1d, 0x00, 0x04, 0xaa, 0xbb, 0xcc, 0xdd)
	if ech {
		value := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07}
		extensions = append(extensions, 0xfe, 0x0d, byte(len(value)>>8), byte(len(value)))
		extensions = append(extensions, value...)
	}
	if padding > 0 {
		extensions = append(extensions, 0x00, 0x15, byte(padding>>8), byte(padding))
		extensions = append(extensions, make([]byte, padding)...)
	}
	body = append(body, byte(len(extensions)>>8), byte(len(extensions)))
	body = append(body, extensions...)

	handshake := append([]byte{0x01, 0x00, 0x00, 0x00}, body...)
	n := len(body)
	handshake[1], handshake[2], handshake[3] = byte(n>>16), byte(n>>8), byte(n)
	return handshake
}

func udpSniffInitial(t *testing.T, offset int, crypto []byte, pad int) []byte {
	t.Helper()
	dcid := []byte(udpSniffFixtureDCID)
	payload := udpSniffVarint(nil, 0x06)
	payload = udpSniffVarint(payload, offset)
	payload = udpSniffVarint(payload, len(crypto))
	payload = append(payload, crypto...)
	payload = append(payload, make([]byte, pad)...)

	pn := []byte{0x00}
	length := len(pn) + len(payload) + 16

	prefix := []byte{0xc0} // v1 Initial: type bits 00
	var version [4]byte
	binary.BigEndian.PutUint32(version[:], 0x1)
	prefix = append(prefix, version[:]...)
	prefix = append(prefix, byte(len(dcid)))
	prefix = append(prefix, dcid...)
	prefix = append(prefix, 0x00, 0x00) // SCID length, token length
	prefix = udpSniffVarint(prefix, length)

	initialSecret := udpSniffHKDFExtract(udpSniffFixtureSalt, dcid)
	clientSecret := udpSniffHKDFExpandLabel(initialSecret, "client in", sha256.Size)
	key := udpSniffHKDFExpandLabel(clientSecret, "quic key", 16)
	iv := udpSniffHKDFExpandLabel(clientSecret, "quic iv", 12)
	hp := udpSniffHKDFExpandLabel(clientSecret, "quic hp", 16)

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

	pnOffset := len(prefix)
	hpBlock, err := aes.NewCipher(hp)
	if err != nil {
		t.Fatalf("hp cipher: %v", err)
	}
	mask := make([]byte, hpBlock.BlockSize())
	hpBlock.Encrypt(mask, packet[pnOffset+4:pnOffset+4+hpBlock.BlockSize()])
	packet[0] ^= mask[0] & 0x0f
	packet[pnOffset] ^= mask[1]
	return packet
}

func udpSniffZeroRTT(t *testing.T) []byte {
	t.Helper()
	dcid := []byte(udpSniffFixtureDCID)
	p := []byte{0xd1} // v1 long header, type 01 (0-RTT), 1-byte packet number
	p = append(p, 0x00, 0x00, 0x00, 0x01)
	p = append(p, byte(len(dcid)))
	p = append(p, dcid...)
	p = append(p, 0x00)
	p = udpSniffVarint(p, 8)
	return append(p, make([]byte, 8)...)
}

func TestUDPRealSnifferSplitCoalescedInitialSniffsDomain(t *testing.T) {
	domain := "rl-quic-split-canary.invalid"
	var decided contract.Destination
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.router.fn = func(dst contract.Destination) (contract.Decision, error) {
			decided = dst
			return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RoutePool,
				Reason: contract.ReasonApprovedRule, RuleID: "quic-rule", PolicyVersion: 1}, nil
		}
		s.udpSniff = EngineSniffer
	})

	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
	header := mustDestination(t, "203.0.113.77:443")
	stream := udpSniffClientHello(t, domain, false, 0)
	half := len(stream) / 2
	first := append(udpSniffInitial(t, 0, stream[:half], 16), udpSniffZeroRTT(t)...)
	sendUDPDatagram(t, client, relay, header, first)
	sendUDPDatagram(t, client, relay, header, udpSniffInitial(t, half, stream[half:], 16))

	waitFor(t, 2*time.Second, func() bool { return s.udpEngine.count() == 1 }, "engine open after split")
	if decided.Kind != contract.DestDomain || decided.Host != domain || decided.Port != 443 {
		t.Fatalf("policy destination = %+v, want domain %s:443", decided, domain)
	}
	req := s.udpEngine.requests()[0]
	if req.Target.Destination != header {
		t.Fatalf("dial target = %+v, want the header IP %+v", req.Target.Destination, header)
	}
	if s.udpDirect.count() != 0 {
		t.Fatalf("approved split-Initial flow used direct: %d", s.udpDirect.count())
	}

	// D21 local canary: the sniffed domain is policy metadata held only in
	// this in-memory registry, and the fixed warning identifiers carry no
	// destination. This does not build the public status/state/log/backup
	// payloads; the authoritative sweep for those surfaces is the control
	// package's TestUDPD21CanaryAcrossStateLogBackupStatus.
	specs := s.registry.allSpecs()
	if len(specs) != 1 || specs[0].Destination.Host != domain {
		t.Fatalf("the sniffed domain is not in the in-memory registry: %+v", specs)
	}
	if raw := fmt.Sprint(s.warnings()); strings.Contains(raw, domain) {
		t.Fatalf("UDP warning surface exposed the sniffed domain: %s", raw)
	}
}

func TestUDPRealSnifferECHAndOversizeStayIPOnly(t *testing.T) {
	cases := []struct {
		name string
		data []byte
	}{
		{
			name: "ech",
			data: func() []byte {
				stream := udpSniffClientHello(t, "cover.invalid", true, 0)
				return udpSniffInitial(t, 0, stream, 32)
			}(),
		},
		{
			name: "clienthello_over_8kib",
			data: func() []byte {
				// Only the first 1200 bytes travel; the declared handshake
				// length alone exceeds the 8KiB CRYPTO budget.
				stream := udpSniffClientHello(t, "oversize.invalid", false, 9000)
				return udpSniffInitial(t, 0, stream[:1200], 16)
			}(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			echo := startUDPEcho(t)
			s := newStack(t, func(s *testStack) {
				s.udpMode = contract.UDPModeOnBlock
				s.udpDirect.server = echo
				s.router.fn = func(contract.Destination) (contract.Decision, error) {
					return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RouteDirect,
						Reason: contract.ReasonUnapproved, PolicyVersion: 1}, nil
				}
				s.udpSniff = EngineSniffer
			})
			client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
			_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))
			header := mustDestination(t, "203.0.113.78:443")
			sendUDPDatagram(t, client, relay, header, tc.data)
			if _, got := readUDPReply(t, client, 3*time.Second); len(got) == 0 {
				t.Fatal("IP-only flow did not reach the direct echo")
			}
			waitFor(t, 2*time.Second, func() bool { return len(s.registry.Snapshot()) == 1 }, "flow registered")
			specs := s.registry.allSpecs()
			if specs[0].Decision.Reason != UDPECHIPOnlyReason {
				t.Fatalf("reason = %s, want %s", specs[0].Decision.Reason, UDPECHIPOnlyReason)
			}
			if specs[0].Destination != header {
				t.Fatalf("identity = %+v, want the header IP %+v", specs[0].Destination, header)
			}
			if s.udpEngine.count() != 0 {
				t.Fatalf("IP-only flow reached the pool: %d", s.udpEngine.count())
			}
		})
	}
}

func TestUDPRealSnifferNonQUICDoesNotWait(t *testing.T) {
	echo := startUDPEcho(t)
	s := newStack(t, func(s *testStack) {
		s.udpMode = contract.UDPModeOnBlock
		s.udpDirect.server = echo
		s.router.fn = func(contract.Destination) (contract.Decision, error) {
			return contract.Decision{Mode: contract.ModeTargeted, Route: contract.RouteDirect,
				Reason: contract.ReasonUnapproved, PolicyVersion: 1}, nil
		}
		s.udpSniff = EngineSniffer
	})
	client := newUDPClient(t, net.IPv4(127, 0, 0, 1))
	_, relay := udpAssociate(t, s, net.IPv4(127, 0, 0, 1), clientPort(client))

	// A real parser must decide a non-QUIC payload on the first datagram. The
	// deterministic Offer(...).Done check below is the real no-wait proof;
	// the wall clock here is only a generous sanity bound that still catches a
	// regression to the old ~200ms window. Three fresh flows take the minimum
	// so one scheduler hiccup does not fail the check.
	best := time.Hour
	for i := 0; i < 3; i++ {
		header := mustDestination(t, net.JoinHostPort("203.0.113.79", strconv.Itoa(9100+i)))
		start := time.Now()
		sendUDPDatagram(t, client, relay, header, []byte{0x00, 0x01, 0x00, 0x08, 's', 't', 'u', 'n', 0, 0, 0, 0})
		if _, got := readUDPReply(t, client, 3*time.Second); len(got) == 0 {
			t.Fatalf("non-QUIC datagram %d did not reach direct", i)
		}
		if elapsed := time.Since(start); elapsed < best {
			best = elapsed
		}
	}
	if best >= 100*time.Millisecond {
		t.Fatalf("first non-QUIC datagram took %v, want well under a sniff window", best)
	}
	if offers := EngineSniffer().Offer([]byte{0x00, 0x01, 0x02}); !offers.Done {
		t.Fatalf("non-QUIC Offer = %+v, want an immediate decision", offers)
	}
}
