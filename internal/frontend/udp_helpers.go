package frontend

import (
	"errors"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
)

// The frontend consumes the engine's UDP flow types directly but keeps the
// seam as an interface so tests can substitute a flow without a real exit.
type engineUDPFlow = engine.UDPFlow
type engineUDPFlowRequest = engine.UDPFlowRequest

const (
	// contractDirectSendDeadline bounds one direct Write. A UDP write does not
	// wait for a peer, so this only bounds a stuck local socket.
	contractDirectSendDeadline = time.Second
	// udpWarningWindow is the status visibility window for udp_blocked and
	// udp_direct_fallback (docs/contracts.md §11.2).
	udpWarningWindow = 60 * time.Second
)

// EngineSniffer returns the engine's QUIC sniffer through the frontend seam.
func EngineSniffer() UDPSniffer { return engineSniff{inner: engine.NewQUICSniffer()} }

type engineSniff struct{ inner *engine.QUICSniffer }

func (s engineSniff) Offer(datagram []byte) UDPSniffResult {
	r := s.inner.Offer(datagram)
	return UDPSniffResult{Domain: r.Domain, Done: r.Done}
}

func (s engineSniff) Deadline() time.Time { return s.inner.Deadline() }

func (s engineSniff) Finish() UDPSniffResult {
	r := s.inner.Finish()
	return UDPSniffResult{Domain: r.Domain, Done: r.Done}
}

// udpModeValue reads the current UDP mode. A zero or unknown value is treated
// as off so a wiring defect cannot turn the relay on; production always seeds
// on-block.
func (f *Frontend) udpModeValue() contract.UDPMode {
	if v, ok := f.udpMode.Load().(contract.UDPMode); ok && v.Valid() {
		return v
	}
	return contract.UDPModeOff
}

// acquireUDPFlow reserves one of the process-wide flow slots.
func (f *Frontend) acquireUDPFlow() bool {
	for {
		n := f.udpFlowCount.Load()
		if n >= contract.MaxUDPFlows {
			return false
		}
		if f.udpFlowCount.CompareAndSwap(n, n+1) {
			return true
		}
	}
}

func (f *Frontend) releaseUDPFlow() { f.udpFlowCount.Add(-1) }

// count records one engine-owned UDP counter. A nil sink (tests) is a no-op.
func (f *Frontend) count(counter contract.UDPCounter, n uint64) {
	if n == 0 || f.opts.UDPCounters == nil {
		return
	}
	f.opts.UDPCounters.Add(counter, n)
}

func (f *Frontend) warn(warning contract.UDPWarning) {
	if f.opts.ReportUDPWarning != nil {
		f.opts.ReportUDPWarning(warning)
	}
}

// countPoolRefusal counts the datagrams dropped by one refused pool attempt.
// The engine already counted the first datagram of a typed refusal (a failed
// open or a failed Send), so only the remaining queued datagrams are added
// here; an untyped selection/transport failure was not counted by the engine,
// so all of them are blocked_pool (§11.2).
func (f *Frontend) countPoolRefusal(err error, datagrams int) {
	if datagrams < 1 {
		datagrams = 1
	}
	var flowErr *engine.UDPFlowError
	if errors.As(err, &flowErr) && flowErr.Counter != "" {
		if datagrams > 1 {
			f.count(flowErr.Counter, uint64(datagrams-1))
		}
		return
	}
	f.count(contract.UDPCounterBlockedPool, uint64(datagrams))
}

// poolFlowFatal reports whether a failed pool Send closed the flow. Payload is
// the one documented non-fatal refusal (the flow can carry a smaller datagram).
func poolFlowFatal(err error) bool {
	var flowErr *engine.UDPFlowError
	if errors.As(err, &flowErr) && flowErr.Counter == contract.UDPCounterBlockedPayload {
		return false
	}
	return true
}

// pooledPayloadCap is the pool-path payload limit for one dial target. A domain
// has no known family, so the smaller IPv6 cap applies.
func pooledPayloadCap(target contract.Destination) int {
	if target.Kind == contract.DestIP && target.Addr.Unmap().Is4() {
		return contract.UDPPayloadIPv4
	}
	return contract.UDPPayloadIPv6
}

// udpSelfDestination reports a loopback destination that names one of our own
// listener or relay ports. The router only knows the configured listener ports;
// the dynamic relay ports are enforced here before any decision or dial.
func (f *Frontend) udpSelfDestination(dst contract.Destination) bool {
	if f.opts.SelfPorts == nil || !f.opts.SelfPorts.Contains(dst.Port) {
		return false
	}
	switch dst.Kind {
	case contract.DestIP:
		return dst.Addr.Unmap().IsLoopback()
	case contract.DestDomain:
		return dst.Host == "localhost" || strings.HasSuffix(dst.Host, ".localhost")
	}
	return false
}
