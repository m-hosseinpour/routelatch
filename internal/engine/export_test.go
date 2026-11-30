package engine

import "routelatch/internal/contract"

// ConfigForTest exposes the generated core document to the external test
// package without widening the production API.
func (e *Engine) ConfigForTest() []byte { return e.rawConfig }

// UDPIncapableForTest reports the in-memory capability entry for an exit+port so
// the external test package can prove that only an explicit refusal creates one.
func (e *Engine) UDPIncapableForTest(exit contract.ExitID, port uint16) bool {
	return e.udpCapabilityCache().incapable(exit, port)
}
