// Package engine is RouteLatch's adapter for Xray-native exits. It owns the
// exit table, per-exit proof classes and the handoff to the separate Xray
// process that carries every Xray-native outbound. SOCKS5 exits use this
// package's own thin adapter and hysteria2 exits use the sing-box sidecar; no
// routing engine runs inside RouteLatch.
//
// # Boundary
//
// The generated outbound documents contain only typed fields from a sanitized
// Record, never an imported link as configuration. The external process is
// given one authenticated loopback SOCKS inbound per exit and one explicit
// inbound-to-outbound rule, with a blackhole default outbound; RouteLatch keeps
// policy, selection, listeners, probes and fail-closed behavior. A missing or
// failed external runtime excludes Xray-native exits and never falls back to
// direct or an embedded routing engine.
//
// # Proof classes
//
// Xray-native exits travel through the external process and always return
// ProofAccepted: the loopback SOCKS reply proves only that the local app→process
// hop was accepted, not that the exit or destination was reached (§2.1–2.3).
// SOCKS5 exits are dialed by this package's own thin client, which parses the
// exit's reply: 0x00 is ProofConfirmed, 0x05 is DestinationRefused, and every
// other code is HandshakeRejected. A hostname is sent unresolved (ATYP=0x03).
// HTTP CONNECT exits are outside v1 and are refused, not implemented.
//
// # Failures
//
// Failures before dispatch — no exit selected, unknown or removed exit, stale
// policy version, unsupported record — are typed *contract.Failure values and
// never open a socket. Once a connection exists, its Read and Write surface the
// honest kind: our cancel (Canceled), a caller deadline (Timeout), a tracked
// transport error (ExitUnreachable), or a stream that ended before any
// downlink byte without attributable evidence (DestinationUnconfirmed). A clean
// end of stream after data is returned as io.EOF.
//
// # UDP flows
//
// OpenUDPFlow carries one datagram flow over the same exit selection the TCP
// path uses. VLESS, Trojan, VMess and Shadowsocks travel through the external
// Xray process over transports whose framing preserves datagrams; SOCKS5 exits
// use the adapter's own UDP ASSOCIATE client, and hysteria2 reuses that client
// against the sing-box sidecar's loopback mixed inbound. HTTP has no UDP and is
// reported as a documented capability gap, never a silent direct path
// (§11.5). QUICSniffer recovers an in-memory policy domain from a new flow's
// first QUIC datagrams with an ECH guard; it never logs, persists or returns a
// domain in an error (D21, §11.6). The UDP capability cache and counters are
// process-local and never affect TCP health, ranking or cooldown (§11.2,
// §11.8).
//
// # Lifecycle
//
// Stop closes the connections this package returned and stops the external
// runtime's handoffs. The external process owns any warm gRPC/XHTTP transports;
// WarmTransports reports none for it and nothing about them is catalogued as a
// RouteLatch connection. The service may replace that process for TUN interface
// binding, but only after the replacement is ready; a failed replacement keeps
// the previous safe runtime and fails the requested TUN transition closed.
//
// Two known limits, both documented rather than papered over:
//
//   - A native Xray exit path has no observable remote dial phase through the
//     loopback handoff: a deadline on the session context would become a tunnel
//     deadline, which §3.4 forbids. Only the SOCKS5 adapter, whose handshake
//     blocks, applies PoolDialDeadline.
//   - The generated external config disables Xray's access and error log sinks
//     so destination names cannot be recorded. Dial failures reach the caller
//     as typed Exit/kind values; the external process's stdout/stderr is also
//     discarded.
//
// Teardown order: the service should close the registry before calling Stop so
// client-facing copy loops observe Canceled; Stop itself also closes every
// connection the engine returned (and an exit socket still inside a SOCKS5
// handshake), then stops the external runtime.
package engine
