package engine

import (
	"testing"
	"time"
)

// The seeds run under ordinary `go test`; the fuzz targets are here so corrupt
// and truncated input can be explored without a long campaign. Every parser is
// bounded by the sniff budget before it allocates or loops.

func quicFuzzSeeds(f *testing.F) {
	stream := buildClientHello(f, helloOptions{sni: "fuzz.example"})
	f.Add(buildInitialPacket(f, 0x1, 0, stream, 16))
	half := len(stream) / 2
	coalesced := append(
		buildInitialPacket(f, 0x1, 0, stream[:half], 16),
		buildInitialPacket(f, 0x1, half, stream[half:], 16)...,
	)
	f.Add(coalesced)
	f.Add(make([]byte, 64))
	f.Add([]byte{0xc0, 0x00, 0x00, 0x00, 0x01, 0xff})
}

func FuzzQUICSnifferDatagram(f *testing.F) {
	quicFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, datagram []byte) {
		if len(datagram) > 2*UDPSniffMaxBytes {
			return
		}
		sniffer := NewQUICSniffer()
		sniffer.now = func() time.Time { return time.Unix(0, 0) }
		_ = sniffer.Offer(datagram)
		_ = sniffer.Finish()
	})
}

func FuzzQUICSnifferSplitDatagram(f *testing.F) {
	quicFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, datagram []byte) {
		if len(datagram) < 2 || len(datagram) > 2*UDPSniffMaxBytes {
			return
		}
		mid := len(datagram) / 2
		sniffer := NewQUICSniffer()
		sniffer.now = func() time.Time { return time.Unix(0, 0) }
		_ = sniffer.Offer(datagram[:mid])
		_ = sniffer.Offer(datagram[mid:])
		_ = sniffer.Finish()
	})
}

func FuzzQUICCryptoFrames(f *testing.F) {
	stream := buildClientHello(f, helloOptions{sni: "frames.example"})
	payload := appendQUICVarint(nil, 0x06)
	payload = appendQUICVarint(payload, 0)
	payload = appendQUICVarint(payload, len(stream))
	payload = append(payload, stream...)
	f.Add(payload)
	f.Add([]byte{0x00, 0x01})
	f.Add([]byte{0x06, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, payload []byte) {
		var stream quicCryptoStream
		_ = stream.consumeFrames(payload)
	})
}

func FuzzScanClientHello(f *testing.F) {
	f.Add(buildClientHello(f, helloOptions{sni: "hello.example"}))
	f.Add(buildClientHello(f, helloOptions{sni: "cover.example", ech: true}))
	f.Add(buildClientHello(f, helloOptions{sni: "cover.example", esni: true}))
	f.Add([]byte{0x01, 0x00, 0x00})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = scanClientHello(data)
	})
}
