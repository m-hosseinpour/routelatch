// Package dnsforwarder implements the engine-side DoH forwarder for the
// DNS-through-pool switch (docs/contracts.md §12, R16-I-1B).
//
// A Forwarder listens only on an ephemeral loopback UDP+TCP address for raw
// DNS messages, validates each query, and resolves valid queries with one DoH
// POST to the configured HTTPS resolver using a dedicated one-hop
// http.Transport. The resolver may be an IP literal dialed through the pool or
// a hostname passed to the pool/exit as a domain destination (never resolved
// locally); an optional server-name override applies only to an IP-literal
// resolver for TLS verification/SNI and HTTP authority. Up to three bounded
// HTTPS redirects (301/302/303/307/308) are followed over fresh connections
// sharing the query deadline, with every target validated and loops rejected.
// NewUnavailable provides the fail-closed listener variant for a persisted
// missing/invalid resolver. It never opens a direct DNS transport, never
// retries a failed hop on another connection or resolver, and keeps no cache:
// every query creates one fresh upstream connection per hop and returns
// SERVFAIL when that single bounded attempt fails.
//
// # Wire rules
//
// A UDP datagram shorter than the DNS header, larger than MaxQuerySize, or
// carrying QR=1 is silently dropped without a reply. A TCP frame shorter than
// the DNS header or larger than MaxQuerySize closes that TCP connection
// without a reply, and so does a TCP message carrying QR=1. A UDP or TCP
// message with a DNS header, within MaxQuerySize, with QR=0, that otherwise
// fails query validation receives a 12-byte FORMERR response (no question
// section); a malformed TCP query answered with FORMERR leaves the connection
// open for later frames. Valid queries
// must have opcode QUERY, exactly one question, fully parseable sections
// without trailing bytes, and at most one root OPT record in the additional
// section. The query wire is forwarded with only the ID rewritten to 0; every
// other byte, including any client EDNS0/ECS options, is preserved and no ECS
// is added.
//
// Upstream answers must have ID 0, QR=1, opcode QUERY, exactly one question
// matching the query on name (ASCII case-insensitive), type and class, and
// fully parseable sections without trailing bytes. Accepted answers are
// forwarded with only the client ID restored, preserving qtype, rcode,
// authority and additional data. Anything else yields SERVFAIL. NXDOMAIN and
// NODATA pass through unchanged.
//
// For UDP the response payload limit is the client's EDNS0 advertised size
// (values below 512 are treated as 512) capped at MaxUDPPayload (512 when the
// query has no OPT record). An answer
// larger than that limit is replaced by a minimal TC=1 response with the
// question section so the client can retry over TCP. TCP uses 2-byte framing,
// serialized writes, an idle timeout and the MaxQuerySize/MaxResponseSize
// limits.
//
// # Safety and privacy
//
// Listeners bind 127.0.0.1 only and additionally reject non-loopback sources.
// Concurrency, waiting queue, rate and TCP connection counts are bounded.
// The package emits no logs and every exported error and failure reason is a
// fixed identifier that never contains the resolver URL, query name, query
// bytes, destination or selected exit.
package dnsforwarder
