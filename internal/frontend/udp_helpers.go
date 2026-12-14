package frontend

import (
	"context"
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

// udpFailoverEnabled reads the live opt-in preference. A missing wiring means
// off, so a defect cannot turn on the retry (D69).
func (f *Frontend) udpFailoverEnabled() bool {
	return f.opts.UDPFailover != nil && f.opts.UDPFailover()
}

// udpCapabilityRefusal reports the pre-send error classes the opted-in failover
// may act on: an explicit engine capability refusal and the short recent-failure
// avoid hint of an already-sent flow. Both are decided before this flow's first
// datagram; timeout, payload and sidecar-unavailable failures stay
// non-retryable.
func udpCapabilityRefusal(err error) bool {
	var flowErr *engine.UDPFlowError
	return errors.As(err, &flowErr) && (flowErr.Capability || flowErr.Avoid)
}

// udpAvoidRefusal reports the soft avoid hint alone. It is not capability proof,
// so the caller may allow the same exit when no other candidate exists.
func udpAvoidRefusal(err error) bool {
	var flowErr *engine.UDPFlowError
	return errors.As(err, &flowErr) && flowErr.Avoid
}

// udpFailoverExit asks the read-only selector for one other exit. A missing
// optional selector, a selection error (including a stale policy version) or a
// manual pin that returns the same exit declines the retry.
func (f *Frontend) udpFailoverExit(ctx context.Context, req contract.PoolDialRequest, first contract.ExitID) (contract.ExitID, bool) {
	selector, ok := f.opts.UDPSelector.(UDPFailoverSelector)
	if !ok || first == "" {
		return "", false
	}
	next, err := selector.PreviewUDPExit(ctx, req, first)
	if err != nil || next == "" || next == first {
		return "", false
	}
	return next, true
}

func (f *Frontend) warn(warning contract.UDPWarning) {
	if f.opts.ReportUDPWarning != nil {
		f.opts.ReportUDPWarning(warning)
	}
}

// countPoolRefusal counts the datagrams dropped by one refused pool attempt.
// An open refusal never handed a datagram to the engine, so firstCounted is
// false there and all queued datagrams are added. A failed Send did hand one
// datagram to the engine, which counted a typed refusal, so firstCounted is
// true and only the remaining queued datagrams are added; an untyped
// selection/transport failure counts all of them as blocked_pool (§11.2).
func (f *Frontend) countPoolRefusal(err error, datagrams int, firstCounted bool) {
	if datagrams < 1 {
		datagrams = 1
	}
	var flowErr *engine.UDPFlowError
	if errors.As(err, &flowErr) && flowErr.Counter != "" {
		if firstCounted {
			datagrams--
		}
		if datagrams > 0 {
			f.count(flowErr.Counter, uint64(datagrams))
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
