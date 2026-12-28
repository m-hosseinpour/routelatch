// Package xrayexec manages a separate, caller-supplied Xray executable as a
// RouteLatch sidecar. RouteLatch writes a fresh JSON config, starts the binary,
// and hands requests to one authenticated loopback SOCKS inbound per exit.
//
// No Xray code is linked into this package and the executable is never looked
// up on PATH. The generated document has no DNS, API, stats, policy or sniffing
// section: only the supplied outbounds, one loopback inbound per exit, and a
// routing table that fails closed to a blackhole. Logging is disabled so no
// destination or credential reaches a log (D21).
//
// One process serves every exit. A crash withdraws every handoff and removes
// its credential config instead of leaving some exits silently unavailable or a
// secret on disk; the caller must Sync again to recover, which is the documented
// fail-closed tradeoff. TUN bypass replacement stages a fresh config and
// promotes it only after readiness, while ownership-matched cleanup keeps an old
// runtime from deleting the replacement's canonical file. The child carries a
// parent-death signal so an abruptly killed RouteLatch does not leave it behind;
// the next service startup removes any config the killed parent could not clean.
package xrayexec
