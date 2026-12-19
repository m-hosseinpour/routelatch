package dnsforwarder

import (
	"encoding/binary"
	"errors"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	dnsHeaderLen = 12

	// MaxQuerySize bounds one client DNS query message in bytes, on both UDP
	// and TCP (the TCP length prefix includes only the message itself).
	MaxQuerySize = 4096
	// MaxResponseSize bounds one upstream DNS response message in bytes.
	MaxResponseSize = 65535
	// MaxUDPPayload is the largest UDP answer payload the forwarder will send,
	// regardless of a larger client EDNS0 advertisement (docs/contracts.md §12.3.4).
	MaxUDPPayload = 1232

	defaultUDPPayload = 512
	rcodeFormErr      = 1
	rcodeServFail     = 2

	// canonicalRootName is parseWireName's canonical form of the root name.
	canonicalRootName = "\x00"
)

var (
	errWireShort     = errors.New("dns wire message is too short")
	errWireMalformed = errors.New("dns wire message is malformed")
)

type queryClass int

const (
	queryDrop queryClass = iota
	queryMalformed
	queryValid
)

type wireQuestion struct {
	name  string
	typ   uint16
	class uint16
}

type wireInfo struct {
	id          uint16
	flags       uint16
	qd          uint16
	an          uint16
	ns          uint16
	ar          uint16
	questions   []wireQuestion
	questionEnd int
	optCount    int
	optOwner    string
	optClass    uint16
}

type queryInfo struct {
	id           uint16
	flags        uint16
	name         string
	qtype        uint16
	qclass       uint16
	questionWire []byte
	udpPayload   int
}

// parseWire validates the complete DNS message structure, including exact
// consumption of every header-declared section and no trailing bytes. It also
// returns the parsed questions and OPT summary needed by callers.
func parseWire(msg []byte) (wireInfo, error) {
	var info wireInfo
	if len(msg) < dnsHeaderLen {
		return info, errWireShort
	}
	info.id = binary.BigEndian.Uint16(msg[0:2])
	info.flags = binary.BigEndian.Uint16(msg[2:4])
	info.qd = binary.BigEndian.Uint16(msg[4:6])
	info.an = binary.BigEndian.Uint16(msg[6:8])
	info.ns = binary.BigEndian.Uint16(msg[8:10])
	info.ar = binary.BigEndian.Uint16(msg[10:12])

	off := dnsHeaderLen
	for i := 0; i < int(info.qd); i++ {
		name, next, err := parseWireName(msg, off)
		if err != nil {
			return wireInfo{}, err
		}
		off = next
		if off+4 > len(msg) {
			return wireInfo{}, errWireMalformed
		}
		q := wireQuestion{
			name:  name,
			typ:   binary.BigEndian.Uint16(msg[off : off+2]),
			class: binary.BigEndian.Uint16(msg[off+2 : off+4]),
		}
		off += 4
		if i == 0 {
			info.questionEnd = off
		}
		info.questions = append(info.questions, q)
	}

	for section, count := range [3]uint16{info.an, info.ns, info.ar} {
		for i := 0; i < int(count); i++ {
			name, next, err := parseWireName(msg, off)
			if err != nil {
				return wireInfo{}, err
			}
			off = next
			if off+10 > len(msg) {
				return wireInfo{}, errWireMalformed
			}
			typ := binary.BigEndian.Uint16(msg[off : off+2])
			class := binary.BigEndian.Uint16(msg[off+2 : off+4])
			off += 10
			rdlen := int(binary.BigEndian.Uint16(msg[off-2 : off]))
			if off+rdlen > len(msg) {
				return wireInfo{}, errWireMalformed
			}
			off += rdlen
			if section == 2 && typ == uint16(dnsmessage.TypeOPT) {
				info.optCount++
				info.optOwner = name
				info.optClass = class
			}
		}
	}
	if off != len(msg) {
		return wireInfo{}, errWireMalformed
	}
	return info, nil
}

// parseWireName parses one possibly compressed DNS name and returns its
// canonical uncompressed form: length-prefixed labels lowercased in ASCII,
// terminated by a zero length octet. This makes equality comparison exact
// even for labels containing arbitrary bytes.
func parseWireName(msg []byte, start int) (string, int, error) {
	if start < 0 || start >= len(msg) {
		return "", 0, errWireMalformed
	}
	var canonical []byte
	off := start
	end := -1
	total := 0
	jumps := 0
	for {
		if off >= len(msg) {
			return "", 0, errWireMalformed
		}
		l := int(msg[off])
		if l == 0 {
			if end < 0 {
				end = off + 1
			}
			total++
			if total > 255 {
				return "", 0, errWireMalformed
			}
			canonical = append(canonical, 0)
			return string(canonical), end, nil
		}
		if l&0xc0 == 0xc0 {
			if off+1 >= len(msg) {
				return "", 0, errWireMalformed
			}
			ptr := int(binary.BigEndian.Uint16(msg[off:off+2]) & 0x3fff)
			if end < 0 {
				end = off + 2
			}
			if ptr < dnsHeaderLen || ptr >= off {
				return "", 0, errWireMalformed
			}
			jumps++
			if jumps > 127 {
				return "", 0, errWireMalformed
			}
			off = ptr
			continue
		}
		if l&0xc0 != 0 || l > 63 {
			return "", 0, errWireMalformed
		}
		off++
		if off+l > len(msg) {
			return "", 0, errWireMalformed
		}
		total += l + 1
		if total > 255 {
			return "", 0, errWireMalformed
		}
		canonical = append(canonical, byte(l))
		for _, b := range msg[off : off+l] {
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			canonical = append(canonical, b)
		}
		off += l
	}
}

func validateWithDNSMessage(msg []byte, info wireInfo) error {
	var p dnsmessage.Parser
	if _, err := p.Start(msg); err != nil {
		return errWireMalformed
	}
	// Parser sections advance only when a section returns ErrSectionDone, so
	// drain each consecutive section rather than calling it an exact count.
	for {
		_, err := p.Question()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return errWireMalformed
		}
	}
	for {
		_, err := p.Answer()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return errWireMalformed
		}
	}
	for {
		_, err := p.Authority()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return errWireMalformed
		}
	}
	for {
		_, err := p.Additional()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			break
		}
		if err != nil {
			return errWireMalformed
		}
	}
	return nil
}

// classifyQuery validates a client query and extracts the fields needed for
// forwarding and synthesized errors.
func classifyQuery(msg []byte) (queryInfo, queryClass) {
	if len(msg) < dnsHeaderLen {
		return queryInfo{}, queryDrop
	}
	if len(msg) > MaxQuerySize {
		return queryInfo{}, queryDrop
	}
	if binary.BigEndian.Uint16(msg[2:4])&0x8000 != 0 {
		return queryInfo{}, queryDrop
	}
	info, err := parseWire(msg)
	if err != nil {
		return queryInfo{}, queryMalformed
	}
	// Only a standard query with exactly one question is accepted.
	if opcode := (info.flags >> 11) & 0xf; opcode != 0 {
		return queryInfo{}, queryMalformed
	}
	if info.qd != 1 || len(info.questions) != 1 {
		return queryInfo{}, queryMalformed
	}
	if info.optCount > 1 || (info.optCount == 1 && info.optOwner != canonicalRootName) {
		return queryInfo{}, queryMalformed
	}
	if validateWithDNSMessage(msg, info) != nil {
		return queryInfo{}, queryMalformed
	}
	q := info.questions[0]
	udpPayload := defaultUDPPayload
	if info.optCount == 1 {
		if info.optClass > MaxUDPPayload {
			udpPayload = MaxUDPPayload
		} else if info.optClass == 0 {
			udpPayload = defaultUDPPayload
		} else {
			udpPayload = int(info.optClass)
		}
	}
	questionWire := make([]byte, info.questionEnd-dnsHeaderLen)
	copy(questionWire, msg[dnsHeaderLen:info.questionEnd])
	return queryInfo{
		id:           info.id,
		flags:        info.flags,
		name:         q.name,
		qtype:        q.typ,
		qclass:       q.class,
		questionWire: questionWire,
		udpPayload:   udpPayload,
	}, queryValid
}

func validateResponse(msg []byte, q queryInfo) bool {
	if len(msg) < dnsHeaderLen || len(msg) > MaxResponseSize {
		return false
	}
	info, err := parseWire(msg)
	if err != nil {
		return false
	}
	if info.id != 0 {
		return false
	}
	if info.flags&0x8000 == 0 {
		return false
	}
	if opcode := (info.flags >> 11) & 0xf; opcode != 0 {
		return false
	}
	if info.qd != 1 || len(info.questions) != 1 {
		return false
	}
	if info.optCount > 1 || (info.optCount == 1 && info.optOwner != canonicalRootName) {
		return false
	}
	respQ := info.questions[0]
	if respQ.name != q.name || respQ.typ != q.qtype || respQ.class != q.qclass {
		return false
	}
	if validateWithDNSMessage(msg, info) != nil {
		return false
	}
	return true
}

func buildResponse(id, queryFlags uint16, rcode uint16, tc bool, questionWire []byte) []byte {
	flags := uint16(0x8000) | (queryFlags & 0x7800) | (queryFlags & 0x0100)
	if tc {
		flags |= 0x0200
	}
	flags |= rcode & 0x000f
	out := make([]byte, dnsHeaderLen+len(questionWire))
	binary.BigEndian.PutUint16(out[0:2], id)
	binary.BigEndian.PutUint16(out[2:4], flags)
	if len(questionWire) > 0 {
		binary.BigEndian.PutUint16(out[4:6], 1)
		copy(out[dnsHeaderLen:], questionWire)
	}
	return out
}

func successOrFailResponse(q queryInfo, rcode uint16) []byte {
	return buildResponse(q.id, q.flags, rcode, false, q.questionWire)
}

func formErrResponse(msg []byte) []byte {
	var id, flags uint16
	if len(msg) >= 4 {
		id = binary.BigEndian.Uint16(msg[0:2])
		flags = binary.BigEndian.Uint16(msg[2:4])
	}
	return buildResponse(id, flags&0x7900, rcodeFormErr, false, nil)
}

func truncatedResponse(q queryInfo) []byte {
	return buildResponse(q.id, q.flags, 0, true, q.questionWire)
}

func restoreClientID(msg []byte, id uint16) []byte {
	out := make([]byte, len(msg))
	copy(out, msg)
	if len(out) >= 2 {
		binary.BigEndian.PutUint16(out[0:2], id)
	}
	return out
}

func rewriteIDZero(msg []byte) []byte {
	out := make([]byte, len(msg))
	copy(out, msg)
	if len(out) >= 2 {
		binary.BigEndian.PutUint16(out[0:2], 0)
	}
	return out
}
