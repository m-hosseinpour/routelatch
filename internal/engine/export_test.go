package engine

import (
	"syscall"

	"routelatch/internal/contract"
)

// ConfigForTest exposes the generated core document to the external test
// package without widening the production API.
func (e *Engine) ConfigForTest() []byte { return e.rawConfig }

// HelperXrayExecutable returns the upstream Xray binary built for this test run
// so external test callers can exercise the separate-process engine.
func HelperXrayExecutable() string { return helperXrayBin }

// UDPIncapableForTest reports the in-memory capability entry for an exit+port so
// the external test package can prove that only an explicit refusal creates one.
func (e *Engine) UDPIncapableForTest(exit contract.ExitID, port uint16) bool {
	return e.udpCapabilityCache().incapable(exit, port)
}

// UDPCapabilityForTest reports the passive per-exit display state so a test can
// prove a reply, not a dial, produces positive evidence.
func (e *Engine) UDPCapabilityForTest(exit contract.ExitID) contract.UDPCapability {
	return e.UDPCapability(exit)
}

// SetBypassForTest installs a fake TUN bypass control so the external test
// package can prove the engine's own sockets carry it without privileges.
func (e *Engine) SetBypassForTest(fn func(network, address string, c syscall.RawConn) error) {
	e.bypass = fn
}

// SOCKS5UDPReadBufferLenForTest reports the lazily allocated relay read buffer
// length so a test can pin the per-flow memory bound.
func SOCKS5UDPReadBufferLenForTest(flow UDPFlow) int {
	f, ok := flow.(*socksUDPFlow)
	if !ok {
		return -1
	}
	f.readMu.Lock()
	defer f.readMu.Unlock()
	return len(f.readBuf)
}

// SOCKS5UDPHeaderMaxForTest exposes the framing overhead used above.
func SOCKS5UDPHeaderMaxForTest() int { return socksUDPHeaderMax }
