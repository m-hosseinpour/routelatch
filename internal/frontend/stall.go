package frontend

import (
	"net"
	"sync"
	"time"

	"routelatch/internal/contract"
)

// directTLSStallWatch observes one direct upstream connection without changing
// it. When the client's first write is a TLS record and the destination stays
// silent for the whole window, it reports the destination once as a diagnostic
// candidate (docs/contracts.md §2.2, §3.5, D61).
//
// The watch is not a tunnel deadline: it never closes the connection, never
// sets a read/write deadline and never buffers application payload. It keeps
// only the 3-byte TLS record signature it needs to classify the stream. The
// user's stalled tunnel keeps running and the independent probe alone decides
// whether the silence becomes evidence.
type directTLSStallWatch struct {
	net.Conn
	dst    contract.Destination
	report func(contract.Destination)
	window time.Duration

	mu        sync.Mutex
	inspected bool
	done      bool
	timer     *time.Timer
	prefix    [3]byte
	prefixLen int
}

// newDirectTLSStallWatch wraps conn for one direct destination. window is
// explicit so tests do not wait the production bound.
func newDirectTLSStallWatch(conn net.Conn, dst contract.Destination, report func(contract.Destination), window time.Duration) *directTLSStallWatch {
	return &directTLSStallWatch{Conn: conn, dst: dst, report: report, window: window}
}

func (w *directTLSStallWatch) Write(p []byte) (int, error) {
	n, err := w.Conn.Write(p)
	if n > 0 {
		w.observe(p[:n])
	}
	return n, err
}

// observe arms the window only for the first bytes, and only when the stream
// starts with a TLS handshake record. The first byte from the destination, or
// a close, disarms it; a later write cannot arm a stale watch. A first write
// that is shorter than the record prefix is completed by the next write.
func (w *directTLSStallWatch) observe(p []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.inspected || w.done {
		return
	}
	for w.prefixLen < len(w.prefix) && len(p) > 0 {
		w.prefix[w.prefixLen] = p[0]
		w.prefixLen++
		p = p[1:]
	}
	if w.prefixLen < len(w.prefix) {
		return
	}
	w.inspected = true
	if w.prefix[0] != 0x16 || w.prefix[1] != 0x03 {
		return
	}
	w.timer = time.AfterFunc(w.window, w.fire)
}

func (w *directTLSStallWatch) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	// Any completed read is destination activity: data, EOF or an error all
	// end the silent period this watch is meant to detect.
	if n > 0 || err != nil {
		w.finish()
	}
	return n, err
}

func (w *directTLSStallWatch) fire() {
	w.mu.Lock()
	if w.done {
		w.mu.Unlock()
		return
	}
	w.done = true
	w.timer = nil
	report, dst := w.report, w.dst
	w.mu.Unlock()
	if report != nil {
		report(dst)
	}
}

func (w *directTLSStallWatch) finish() {
	w.mu.Lock()
	w.done = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
}

func (w *directTLSStallWatch) Close() error {
	w.finish()
	return w.Conn.Close()
}

// CloseWrite/CloseRead keep TCP half-close visible through the wrapper.
func (w *directTLSStallWatch) CloseWrite() error {
	if cw, ok := w.Conn.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (w *directTLSStallWatch) CloseRead() error {
	if cr, ok := w.Conn.(interface{ CloseRead() error }); ok {
		return cr.CloseRead()
	}
	return nil
}

// directTLSStallEligible limits the observation to the one destination shape
// and decision the bounded TLS probe supports: an unapproved HTTPS hostname in
// targeted mode. IP literals, other ports and all-direct/all-proxy decisions
// have no TLS-stage evidence path, so arming them would only start a probe that
// cannot produce a proposal.
func directTLSStallEligible(dec contract.Decision, dst contract.Destination) bool {
	return dec.Mode == contract.ModeTargeted && dec.Class == contract.ClassOther &&
		dst.Kind == contract.DestDomain && dst.Port == 443
}
