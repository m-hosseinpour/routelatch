package dnsforwarder

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"
)

func listenLoopbackPair() (*net.TCPListener, *net.UDPConn, netip.AddrPort, error) {
	ip := net.IPv4(127, 0, 0, 1)
	var lastErr error
	for attempt := 0; attempt < 32; attempt++ {
		tcpLn, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: ip, Port: 0})
		if err != nil {
			return nil, nil, netip.AddrPort{}, err
		}
		port := tcpLn.Addr().(*net.TCPAddr).Port
		udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: port})
		if err == nil {
			addr := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(port))
			return tcpLn, udpConn, addr, nil
		}
		lastErr = err
		_ = tcpLn.Close()
	}
	return nil, nil, netip.AddrPort{}, lastErr
}

func isLoopbackAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func isLoopbackNetAddr(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	switch a := addr.(type) {
	case *net.TCPAddr:
		ip, ok := netip.AddrFromSlice(a.IP)
		return ok && isLoopbackAddr(ip)
	case *net.UDPAddr:
		ip, ok := netip.AddrFromSlice(a.IP)
		return ok && isLoopbackAddr(ip)
	}
	ap, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return false
	}
	return isLoopbackAddr(ap.Addr())
}

func (f *Forwarder) writeUDP(addr netip.AddrPort, resp []byte) {
	if len(resp) == 0 {
		return
	}
	f.stateMu.Lock()
	conn := f.udpConn
	f.stateMu.Unlock()
	if conn == nil {
		return
	}
	_, _ = conn.WriteToUDPAddrPort(resp, addr)
}

const (
	loopMinBackoff = 5 * time.Millisecond
	loopMaxBackoff = time.Second
)

type udpReadFunc func([]byte) (int, netip.AddrPort, error)
type udpReadWrapper func(udpReadFunc) udpReadFunc
type tcpAcceptFunc func() (net.Conn, error)
type tcpAcceptWrapper func(tcpAcceptFunc) tcpAcceptFunc

func (f *Forwarder) loopStopping(err error) bool {
	return f.baseCtx.Err() != nil || f.closedFlag.Load() || errors.Is(err, net.ErrClosed)
}

func (f *Forwarder) waitLoopRetry(delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-f.baseCtx.Done():
		return false
	case <-timer.C:
		return !f.closedFlag.Load()
	}
}

func nextLoopBackoff(delay time.Duration) time.Duration {
	delay *= 2
	if delay > loopMaxBackoff {
		return loopMaxBackoff
	}
	return delay
}

func (f *Forwarder) udpReadLoop(read udpReadFunc) {
	defer f.wg.Done()
	buf := make([]byte, MaxQuerySize+1)
	backoff := loopMinBackoff
	for {
		n, addr, err := read(buf)
		if err != nil {
			if f.loopStopping(err) {
				return
			}
			if !f.waitLoopRetry(backoff) {
				return
			}
			backoff = nextLoopBackoff(backoff)
			continue
		}
		backoff = loopMinBackoff
		if n <= 0 || n > MaxQuerySize {
			continue
		}
		if !isLoopbackAddr(addr.Addr()) {
			continue
		}
		msg := make([]byte, n)
		copy(msg, buf[:n])

		q, class := classifyQuery(msg)
		if class == queryDrop {
			continue
		}
		if !f.limiter.allow(time.Now()) {
			if class == queryValid {
				f.writeUDP(addr, successOrFailResponse(q, rcodeServFail))
			}
			continue
		}
		switch class {
		case queryMalformed:
			f.writeUDP(addr, formErrResponse(msg))
		case queryValid:
			deadline := time.Now().Add(f.opts.queryTimeout)
			ctx, cancel, ok := f.newQueryContext(deadline)
			if !ok {
				continue
			}
			job := udpJob{query: msg, info: q, src: addr, ctx: ctx, cancel: cancel}
			select {
			case f.udpQueue <- job:
			default:
				cancel()
				f.writeUDP(addr, successOrFailResponse(q, rcodeServFail))
			}
		}
	}
}

func (f *Forwarder) udpWorker() {
	defer f.wg.Done()
	for {
		select {
		case <-f.baseCtx.Done():
			return
		case job := <-f.udpQueue:
			if f.baseCtx.Err() != nil {
				job.cancel()
				return
			}
			f.handleUDPJob(job)
		}
	}
}

func (f *Forwarder) handleUDPJob(job udpJob) {
	defer job.cancel()
	resp := f.processValidQuery(job.ctx, job.info, job.query)
	if resp == nil {
		return
	}
	if len(resp) > job.info.udpPayload {
		resp = truncatedResponse(job.info)
	}
	f.writeUDP(job.src, resp)
}

func (f *Forwarder) tcpAcceptLoop(accept tcpAcceptFunc) {
	defer f.wg.Done()
	backoff := loopMinBackoff
	for {
		conn, err := accept()
		if err != nil {
			if f.loopStopping(err) {
				return
			}
			if !f.waitLoopRetry(backoff) {
				return
			}
			backoff = nextLoopBackoff(backoff)
			continue
		}
		backoff = loopMinBackoff
		if conn == nil {
			continue
		}
		if !isLoopbackNetAddr(conn.RemoteAddr()) {
			_ = conn.Close()
			continue
		}
		select {
		case f.tcpSlots <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		if !f.trackClientConn(conn) {
			<-f.tcpSlots
			_ = conn.Close()
			continue
		}
		f.wg.Add(1)
		go func() {
			defer f.wg.Done()
			defer f.untrackClientConn(conn)
			defer func() { <-f.tcpSlots }()
			defer conn.Close()
			f.handleTCP(conn)
		}()
	}
}

func (f *Forwarder) trackClientConn(conn net.Conn) bool {
	f.clientMu.Lock()
	defer f.clientMu.Unlock()
	if f.closedFlag.Load() {
		return false
	}
	f.clientConns[conn] = struct{}{}
	return true
}

func (f *Forwarder) untrackClientConn(conn net.Conn) {
	f.clientMu.Lock()
	delete(f.clientConns, conn)
	f.clientMu.Unlock()
}

func (f *Forwarder) handleTCP(conn net.Conn) {
	idle := f.opts.tcpIdleTimeout
	for {
		if f.baseCtx.Err() != nil || f.closedFlag.Load() {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(idle))
		var lengthBuf [2]byte
		if _, err := io.ReadFull(conn, lengthBuf[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(lengthBuf[:]))
		if n < dnsHeaderLen || n > MaxQuerySize {
			// Short/oversized frames are dropped by closing the connection.
			return
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(conn, msg); err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Time{})

		q, class := classifyQuery(msg)
		if class == queryDrop {
			return
		}
		if !f.limiter.allow(time.Now()) {
			if class == queryMalformed {
				return
			}
			resp := successOrFailResponse(q, rcodeServFail)
			if err := writeTCPFrame(conn, resp, idle); err != nil {
				return
			}
			continue
		}

		var resp []byte
		switch class {
		case queryMalformed:
			resp = formErrResponse(msg)
		case queryValid:
			deadline := time.Now().Add(f.opts.queryTimeout)
			ctx, cancel, ok := f.newQueryContext(deadline)
			if !ok {
				return
			}
			resp = f.processValidQuery(ctx, q, msg)
			cancel()
			if resp == nil {
				return
			}
		}
		if err := writeTCPFrame(conn, resp, idle); err != nil {
			return
		}
	}
}

// writeTCPFrame writes one 2-byte length-prefixed response. handleTCP is the
// only writer for a connection, so writes are serialized by construction.
func writeTCPFrame(conn net.Conn, msg []byte, timeout time.Duration) error {
	if len(msg) > MaxResponseSize {
		return ErrClosed
	}
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(msg)))
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	if err := writeAll(conn, length[:]); err != nil {
		return err
	}
	if err := writeAll(conn, msg); err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Time{})
	return nil
}

func writeAll(conn net.Conn, b []byte) error {
	for len(b) > 0 {
		n, err := conn.Write(b)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrUnexpectedEOF
		}
		b = b[n:]
	}
	return nil
}

type rateLimiter struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

func newRateLimiter(rate, burst int) *rateLimiter {
	return &rateLimiter{
		rate:   float64(rate),
		burst:  float64(burst),
		tokens: float64(burst),
		last:   time.Now(),
	}
}

func (l *rateLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
		l.tokens += elapsed * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
	}
	if l.tokens >= 1 {
		l.tokens--
		return true
	}
	return false
}
