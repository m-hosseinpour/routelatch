// Package update checks for and installs stable Xray-core and sing-box
// releases without importing either engine.
//
// Xray-core is embedded in RouteLatch, so its current version is supplied by
// the caller from xray-core's version API. sing-box is a separate executable,
// so its current version is supplied by the caller as well. The package only
// knows how to query the public GitHub release metadata, select the exact
// asset for a platform, verify it against the release's SHA-256 digest, extract
// the one expected executable, smoke-test it, and switch a private current
// pointer atomically.
//
// Security boundaries:
//   - The HTTP clients never use an environment proxy.
//   - Checks request the single /releases/latest object, are stable-only and
//     size/time capped, and classify rate limits. An unparseable tag is an
//     error, never a silent "no update".
//   - Installs only use the digest and size recorded on the selected release
//     asset and fail closed on any mismatch; the extracted binary's own version
//     output must match the release.
//   - Download and check redirects are accepted only on the exact GitHub
//     release-asset host allowlist (or an explicit loopback fixture host); a
//     caller-supplied redirect policy is preserved.
//   - Archive extraction accepts only the expected binary; unsafe paths,
//     links and unexpected executable members are rejected, and surfaced text
//     is stripped of control and bidi characters.
//   - The install root is caller supplied, must not be a system root path, must
//     be a real directory (no symlinked component) owned by the current user
//     and not world-writable, and is the only place temporary or installed
//     files are written. Symlinked or foreign version targets are rejected.
//   - On Linux the host libc is detected so sing-box selects its matching
//     glibc or musl archive; xray has no libc variants.
package update
