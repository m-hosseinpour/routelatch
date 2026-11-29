package tun

// A real QUIC Initial fixture for the gated UDP matrix. The bytes are built
// with the RFC 9001 key schedule (version, DCID, Initial keys, header
// protection, AEAD) so the engine's sniffer sees a wire-format ClientHello and
// not a private encoding. This mirrors the fixture in internal/engine's sniff
// test; it is test-only and copies no product code.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"testing"
)

const matrixQUICDCID = "rlmatrix"

type matrixQUICVersion struct {
	initialType byte
	salt        []byte
	labelPrefix string
}

var matrixQUICVersions = map[uint32]matrixQUICVersion{
	0x1: {
		initialType: 0b00,
		salt:        []byte{0x38, 0x76, 0x2c, 0xf7, 0xf5, 0x59, 0x34, 0xb3, 0x4d, 0x17, 0x9a, 0xe6, 0xa4, 0xc8, 0x0c, 0xad, 0xcc, 0xbb, 0x7f, 0x0a},
		labelPrefix: "quic",
	},
}

func matrixClientHello(t *testing.T, sni string) []byte {
	t.Helper()
	body := []byte{0x03, 0x03}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		t.Fatalf("random: %v", err)
	}
	body = append(body, random...)
	sessionID := make([]byte, 32)
	body = append(body, byte(len(sessionID)))
	body = append(body, sessionID...)
	body = append(body, 0x00, 0x06)
	body = append(body, 0x13, 0x01, 0x13, 0x02, 0x13, 0x03)
	body = append(body, 0x01, 0x00) // compression: null

	var extensions []byte
	name := sni
	entry := append([]byte{0x00, byte(len(name) >> 8), byte(len(name))}, name...)
	list := append([]byte{byte(len(entry) >> 8), byte(len(entry))}, entry...)
	extensions = append(extensions, 0x00, 0x00, byte(len(list)>>8), byte(len(list)))
	extensions = append(extensions, list...)
	extensions = append(extensions, 0x00, 0x2b, 0x00, 0x03, 0x02, 0x03, 0x04)
	extensions = append(extensions, 0x00, 0x33, 0x00, 0x0a, 0x00, 0x08, 0x00, 0x1d, 0x00, 0x04, 0xaa, 0xbb, 0xcc, 0xdd)
	body = append(body, byte(len(extensions)>>8), byte(len(extensions)))
	body = append(body, extensions...)

	handshake := append([]byte{0x01, 0x00, 0x00, 0x00}, body...)
	n := len(body)
	handshake[1], handshake[2], handshake[3] = byte(n>>16), byte(n>>8), byte(n)
	return handshake
}

func matrixQUICVarint(dst []byte, v int) []byte {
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

// matrixQUICInitial returns one datagram with a single complete Initial whose
// CRYPTO frame carries the ClientHello for sni.
func matrixQUICInitial(t *testing.T, sni string) []byte {
	t.Helper()
	spec := matrixQUICVersions[0x1]
	dcid := []byte(matrixQUICDCID)
	crypto := matrixClientHello(t, sni)

	payload := matrixQUICVarint(nil, 0x06)
	payload = matrixQUICVarint(payload, 0)
	payload = matrixQUICVarint(payload, len(crypto))
	payload = append(payload, crypto...)
	payload = append(payload, make([]byte, 64)...) // PADDING

	pn := []byte{0x00}
	length := len(pn) + len(payload) + 16

	prefix := []byte{0xc0 | spec.initialType<<4}
	var versionBytes [4]byte
	binary.BigEndian.PutUint32(versionBytes[:], 0x1)
	prefix = append(prefix, versionBytes[:]...)
	prefix = append(prefix, byte(len(dcid)))
	prefix = append(prefix, dcid...)
	prefix = append(prefix, 0x00) // SCID length
	prefix = append(prefix, 0x00) // token length
	prefix = matrixQUICVarint(prefix, length)

	key, iv, hp := matrixQUICKeys(spec, dcid)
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

func matrixQUICKeys(spec matrixQUICVersion, dcid []byte) (key, iv, hp []byte) {
	initialSecret := matrixHKDFExtract(spec.salt, dcid)
	clientSecret := matrixHKDFExpandLabel(initialSecret, "client in", sha256.Size)
	key = matrixHKDFExpandLabel(clientSecret, spec.labelPrefix+" key", 16)
	iv = matrixHKDFExpandLabel(clientSecret, spec.labelPrefix+" iv", 12)
	hp = matrixHKDFExpandLabel(clientSecret, spec.labelPrefix+" hp", 16)
	return key, iv, hp
}

func matrixHKDFExtract(salt, ikm []byte) []byte {
	mac := hmac.New(sha256.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

func matrixHKDFExpandLabel(secret []byte, label string, length int) []byte {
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
