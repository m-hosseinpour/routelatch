package frontend

import (
	"net"
	"sync"

	"routelatch/internal/contract"
)

// directHTTPSWatch reports one direct HTTPS destination as soon as the client
// starts a TLS record. The D85 HTTP probe is independent and never changes
// the tunnel: it does not delay, close, buffer or inspect application bytes.
// Only the first three bytes of the client stream classify the connection as
// TLS; a non-TLS first write disarms the watch.
type directHTTPSWatch struct {
	net.Conn
	dst    contract.Destination
	report func(contract.Destination)

	mu        sync.Mutex
	inspected bool
	done      bool
	prefix    [3]byte
	prefixLen int
}

func newDirectHTTPSWatch(conn net.Conn, dst contract.Destination, report func(contract.Destination)) *directHTTPSWatch {
	return &directHTTPSWatch{Conn: conn, dst: dst, report: report}
}

func (w *directHTTPSWatch) Write(p []byte) (int, error) {
	n, err := w.Conn.Write(p)
	if n > 0 {
		w.observe(p[:n])
	}
	return n, err
}

func (w *directHTTPSWatch) observe(p []byte) {
	w.mu.Lock()
	if w.inspected || w.done {
		w.mu.Unlock()
		return
	}
	for w.prefixLen < len(w.prefix) && len(p) > 0 {
		w.prefix[w.prefixLen] = p[0]
		w.prefixLen++
		p = p[1:]
	}
	if w.prefixLen < len(w.prefix) {
		w.mu.Unlock()
		return
	}
	w.inspected = true
	if w.prefix[0] != 0x16 || w.prefix[1] != 0x03 {
		w.done = true
		w.mu.Unlock()
		return
	}
	w.done = true
	report, dst := w.report, w.dst
	w.mu.Unlock()
	if report != nil {
		report(dst)
	}
}

func (w *directHTTPSWatch) finish() {
	w.mu.Lock()
	w.done = true
	w.mu.Unlock()
}

func (w *directHTTPSWatch) Close() error {
	w.finish()
	return w.Conn.Close()
}

func (w *directHTTPSWatch) CloseWrite() error {
	if cw, ok := w.Conn.(closeWriter); ok {
		return cw.CloseWrite()
	}
	return nil
}

func (w *directHTTPSWatch) CloseRead() error {
	if cr, ok := w.Conn.(interface{ CloseRead() error }); ok {
		return cr.CloseRead()
	}
	return nil
}
