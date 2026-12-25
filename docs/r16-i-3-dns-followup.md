# R16-I-3 — DNS-through-pool follow-up design: hostname resolvers, server-name override and bounded redirects

**Date:** 2026-12-24 (implemented and verified 2026-12-25)
**Status:** Implemented and runtime-proven for R16-I-3A..D: A `f56d3b0`;
B `41dfd8f` with fix `889052f`; C `e1df806`; D
`784de43` → `ae916b0` → `a47b6cf` → `8540239`. Independent reviews of A..D
closed `Ready`, independent tests passed, and final harness evidence in
isolated containers is **812 PASS / 0 FAIL / 0 BLOCKED**
(`spike/tun/evidence/r16i3-2026-12-25/`). Runtime proof's recorded/final evidence used local/loopback
fixtures and disposable gated containers only (no public resolver or real-exit
probe; exit-side hostname resolution used a fixture map); one early host-gated
acceptance run before isolation was enforced briefly set the live host helper
lease on-pool and was restored immediately via `/usr/bin/routelatch dns off` to
direct/on (no host config, network or `/etc/resolv.conf` change; see
`spike/tun/evidence/r16i3-2026-12-25/RESULTS.md`). E documentation and
release-readiness preparation are finalized in this docs batch; minor release
`v1.30.0` was published on 2026-12-26 (commit `ae0aadc`, annotated tag
`42bc9ba9…`). The
historical R16-I-1 design and `contracts.md §12.1–§12.8` remain the record of
the released `v1.29.0` behaviour.
**Inputs:** D31/D80/D82, A25/A27, `docs/contracts.md §12`, `docs/architecture.md
§3/§9`, `docs/r16-i-1-dns-through-pool.md` (historical), `internal/contract/dns.go`,
`internal/pool`, `internal/control` and `internal/dnsforwarder`.
**Scope:** extend the existing opt-in DNS-through-pool path with (1) hostname DoH
resolver URLs resolved only through the pool/exit, (2) an optional TLS/HTTP
server-name override for IP-literal resolver URLs, and (3) bounded redirect
following. It changes no routing policy, approved/bypass lists, mode,
`udp_mode`, TUN capture/relay contract, lease/wire helper contract, system DNS or
cache policy.

## 1. Preserved invariants

- DNS-through-pool remains opt-in and off by default; there is no default
  resolver. TUN-captured plain DNS stays direct when the switch is off.
- Only DoH is supported: no DoT, DoQ, plain DNS or DNS-over-TCP through the pool.
  No FakeIP, no local/system resolver fallback and no systemd-resolved
  integration.
- The configured resolver and any redirect target are dialed through the same
  explicit DNS-egress exception and current pool selector/fence. A failed dial
  never falls back to direct, another resolver or another exit.
- Every query has one logical attempt. The only additional requests allowed are
  the bounded redirect hops in §5; there is no HTTP/2 replay, no error retry and
  no cache or stale answer.
- D21 is unchanged: no observed query, answer, target URL/Location, configured
  resolver hostname or server-name value is written to logs, state, state backup,
  status, tray, notifications, `diagnose`/`doctor`, helper output or diagnostics.
  Explicit resolver settings remain in Config and are displayed only by explicit
  `config get` (the exception for explicit user configuration).
- A DNS-only switch, resolver URL, hostname or server-name change does not bump
  `PolicyVersion`, does not close non-DNS connections and does not change mode,
  rules, bypass, selection or health/ranking.
- Backup/restore remains State-only. Config (including the new setting) is not
  in a backup and restore does not alter live Config.

## 2. Resolver URL and hostname grammar

The resolver URL remains an explicit HTTPS URL with an IP-literal or hostname
host:

```text
https://<ip-literal>[:port][/path]
https://<hostname>[:port][/path]
```

### 2.1 Common URL rules

- The scheme must be literal lowercase `https`; HTTPS is the only accepted
  scheme. Userinfo/credentials, query strings (including an empty `?`),
  fragments (including an empty `#`), backslashes, whitespace/control bytes and
  zones are rejected. The URL must not contain `?`, `#` or `\` anywhere.
- Port is optional and, when present, is a decimal integer in `1..65535`.
  Omitted port means 443. An explicit port is preserved in the canonical
  configured URL as in the current contract.
- Path validation and defaulting are unchanged from §12.2 except for the one
  canonical path rule below: the path must be empty or start with `/`, every
  `%` must begin a valid `%XX` escape, and no query or fragment is accepted.
  **Canonical path rule (normative, one rule for the configured URL and every
  redirect target, used both for the actual HTTP request target and for the
  loop-detection visited key):** start from the RFC 3986 escaped path (no
  percent-decoding); apply RFC 3986 §5.2.4 `remove_dot_segments` to literal
  `.`/`..` segments only, so percent-encoded dots/slashes (`%2e`, `%2f`, etc.)
  remain ordinary segment bytes and are never treated as dot segments or path
  separators; normalize the hex digits of each `%XX` escape to uppercase
  without decoding any escape or re-encoding any character; preserve trailing
  slashes (they are significant and are never added or removed beyond what
  `remove_dot_segments` produces, e.g. `/a/.` becomes `/a/`); after
  dot-segment removal, an empty path or exactly `/` becomes `/dns-query`,
  otherwise the result is used as-is. The forwarder sends this canonical path
  in the request target, and the visited key stores this exact canonical path;
  there is no second path normalization.
- Existing IP-literal rules are unchanged: IPv4 dotted-quad or bracketed IPv6,
  no zone, IPv4-mapped addresses unmapped before range checks, and the existing
  forbidden ranges rejected (loopback, link-local, unspecified, multicast,
  special-use/documentation policy from §12.2). RFC1918/ULA and documentation
  addresses remain accepted as before.
- Canonical persistence lowercases an accepted ASCII hostname; IP literals use
  their canonical textual form. The canonical URL stores the canonical path
  from §2.1 (including an explicit port when present) and never contains
  credentials, query or fragment. Previously stored config values are parsed
  with the same canonical path rule when used.

### 2.2 ASCII hostname grammar

A hostname resolver URL is accepted only when its host is a canonicalizable DNS
hostname under this exact grammar; no IDNA/Unicode mapping is performed:

- ASCII input only. Non-ASCII bytes, percent-encoded host bytes and Unicode
  lookalikes are rejected. An A-label such as `xn--...` is accepted only as an
  ordinary ASCII LDH label; its punycode meaning is not decoded or checked.
- The host is dot-separated labels with no leading dot, no trailing dot and no
  empty label (consecutive dots). At least two labels are required.
- Each label is 1–63 bytes; the whole host is at most 253 bytes. A label
  contains only ASCII letters `A-Z`/`a-z`, digits `0-9` and `-`, and must not
  start or end with `-`.
- The final label must not be all ASCII digits. Numeric shorthand and
  dotted-quad-looking hosts are therefore rejected as hostnames; IPv4 addresses
  must use the IP-literal form. `localhost` and single-label names are rejected.
- Accepted uppercase letters are canonicalized to lowercase for config, SNI,
  certificate verification, HTTP authority and the destination passed to the
  pool. No DNS resolution is attempted during validation.

Public-suffix or approved-destination checks are not applied to a resolver
hostname: it is user configuration, not a routing rule. The hostname must still
be resolved by the exit, not locally.

## 3. Hostname resolver through the pool/exit

- When the configured resolver host is a hostname, the engine dials it as a
  **domain destination** (`DestDomain`) through the explicit DNS-egress
  exception. `internal/pool` / `DialDNS` and the control path that builds the
  dial destination must accept both `DestIP` and a validated `DestDomain` under
  this exception; ordinary routing and the approved-destination filter are
  unchanged.
- The dial uses the current pool selector and policy fence, does not consult or
  mutate health/ranking/selection, and has no direct fallback or replay on
  failure. The exit resolves the resolver hostname. Neither the engine nor any
  local Go resolver/library may resolve it on the host.
- The hostname is preserved as the resolver identity through the pool dial. TLS
  certificate verification and SNI use the hostname, and HTTP `Host` /
  `:authority` use the hostname (with `:port` when the effective port is not
  443). The resolver URL path remains the request target path.
- The exit sees the resolver hostname (and, on the wire, the TLS SNI equal to
  that hostname) as the destination it resolves; the resolver sees the query and
  the exit. The configured resolver remains user-chosen trust. No local/system
  DNS lookup, `/etc/resolv.conf` or systemd-resolved change is introduced.
- Changing resolver, selected exit/selector or policy cancels in-flight DNS
  queries and closes upstream connections. A redirect hop does not retry a
  failed hop on another resolver or exit.

## 4. Optional server-name override for IP-literal URLs

New optional Config field:

```json
"dns_resolver_server_name": ""
```

CLI key: `dns.resolver_server_name`. The internal Go field name may be chosen by
the implementation, but the external JSON key and CLI key above are normative.
The value is omitted when empty (`omitempty`).

### 4.1 Validation and wire meaning

- The value is an optional DNS hostname, never an IP literal. Non-empty values
  use the same ASCII hostname grammar and lowercase canonicalization as §2.2
  and are at most 253 bytes. IP literals (v4 or bracketed/unbracketed v6) are
  rejected.
- The override is valid **only** when `dns_resolver` is a valid IP-literal URL.
  Setting a non-empty value while the resolver is missing, invalid, or uses a
  hostname URL is rejected with a fixed usage error that does not echo the value.
- When present with an IP-literal resolver, TLS certificate verification uses
  the configured server name and sends SNI equal to it, while the TCP destination
  remains the configured resolver IP reached through the pool. HTTP `Host` /
  `:authority` use the server name (plus `:port` for a non-443 port) instead of
  the IP. The resolver certificate must cover this server name; failure is the
  existing TLS failure path.
- When absent with an IP-literal resolver, behaviour is unchanged from §12:
  verify the IP SAN, send no SNI, and use the IP-literal authority.
- When the resolver URL uses a hostname, no override is accepted: hostname URL
  validation and TLS/HTTP authority already use that hostname.

### 4.2 Default, persistence, clearing and changes

- Default is absent/empty. Config schema remains `2`; the field is additive and
  old configs decode with it absent. A persisted invalid value is not rejected
  by the store, but combined resolver classification becomes `invalid` and the
  DNS path fails closed (SERVFAIL; pool/relay rule remains), never silently
  ignoring the override or reverting to IP-SAN/no-SNI.
- Explicit clearing is `routelatch config set dns.resolver_server_name ''` (or
  the equivalent explicit Terminal-menu clear). Clearing is always accepted and
  idempotent. With an IP-literal resolver it returns to the no-override
  behaviour; with a hostname resolver it is already absent.
- Setting or changing the override uses the explicit DNS apply/invalidation
  path: validate the combined configuration, cancel in-flight DNS queries,
  close old upstream connections, enter `state=applying` during the swap with no
  direct window, then use the new connection/TLS parameters. It does not bump
  `PolicyVersion` or close non-DNS connections.
- Changing `dns.resolver` to a hostname URL while a non-empty
  `dns_resolver_server_name` is stored is rejected (usage error, no change), so
  the user must clear the override first. Changing the IP-literal resolver URL
  keeps a valid stored override and applies it to the new IP; changing from a
  hostname URL to an IP-literal URL leaves the override absent. Every accepted
  change is validated as a whole and applied atomically.
- `config set` echoes neither `dns_resolver` nor `dns_resolver_server_name` in
  its response, including JSON. `config get` may display both explicit values.
  Status/tray/logs/state/backup/diagnostics/helper output never show either
  value. The server name is intentionally visible to the selected exit as SNI
  and to the resolver as HTTP authority; that is a network trust-boundary fact,
  not a local logging exception. D21 leak tests cover both values.

## 5. Bounded redirect handling

The forwarder follows redirects itself with a custom hop loop; it must not use
an automatic `http.Client` redirect policy.

### 5.1 Limits and methods

- Follow only HTTP `301`, `302`, `303`, `307` and `308`. At most **three
  followed redirects per query**, i.e. one initial request plus up to three
  redirect hops (at most four HTTP requests total). A fourth redirect response
  is a failure, not a followable request. Other 3xx statuses are not followed.
- Every hop is a `POST` with the same DNS query wire bytes (same rewritten
  client ID `0`), `Content-Type: application/dns-message`, `Accept:
  application/dns-message` and the same content length. Method and body are
  preserved across all redirect statuses; the body is rebuilt as a fresh
  one-shot reader for each hop (`GetBody=nil`, no shared consumed reader).
  Redirect response bodies are not parsed as DNS, are bounded/discarded and the
  connection is closed.
- All hops share the original query's single bounded timeout (the existing
  ~3–4 s query budget) and the same single logical attempt. No hop gets a fresh
  full timeout, and exceeding the deadline before or during a hop fails the
  query. There is no additional retry, no retry of a redirect error, no
  alternative resolver/exit and no cache.
- Each hop opens a fresh connection and performs a fresh TLS handshake/certificate
  verification through the same DNS-egress pool path; connections are never
  reused across hops, HTTP/2 connection coalescing is not used, and the client
  TLS session cache is nil so resumption does not skip a fresh verification.
  A failed hop (pool/exit, TLS, timeout or HTTP) fails the whole query with
  SERVFAIL; it never retries direct, another resolver/exit or a previous hop.

### 5.2 Location resolution and target validation

- A followed redirect response must contain exactly one non-empty `Location`
  header after standard HTTP optional-whitespace trimming. Missing, empty or
  multiple `Location` values fail closed. Control characters and invalid URL
  syntax fail.
- Relative `Location` values are resolved against the current canonical request
  URL according to RFC 3986 §5.2 (including absolute-path, network-path and
  dot-segment removal). The resulting absolute URL (also for an absolute
  `Location`) must pass the same validation as §2: literal `https` only, no
  userinfo/credentials, no query string (including empty `?`), no fragment
  (including empty `#`), no whitespace/control/backslash, optional port
  `1..65535` (default 443), and either an allowed IP literal under the existing
  §12.2 address rules or a hostname under §2.2. After validation, apply the
  single canonical path rule of §2.1 and use that exact canonical URL path as
  both the HTTP request target and the visited-key path; applying the rule
  after RFC 3986 resolution is idempotent. `http`, non-HTTPS schemes, IP
  literals in forbidden ranges, numeric hostname shorthand and invalid
  hostnames are rejected before any request is sent.
- Query strings and fragments are rejected on redirect targets too. There is no
  query/fragment support in the resolver contract, and accepting server-supplied
  query/fragment URLs would add ambiguous metadata/D21 surface without a product
  need.
- `dns.resolver_server_name` applies only to the configured IP-literal resolver
  origin (canonical scheme + IP + effective port). A relative/same-origin
  redirect that keeps that exact origin keeps the configured override, so a
  same-origin path redirect does not lose the configured TLS identity. It is
  never applied to a redirect with a different host/IP or port. A hostname redirect target uses
  its own hostname for SNI/certificate verification/HTTP authority; an
  IP-literal target, other than the unchanged original origin above, uses the
  existing IP-SAN/no-SNI/no-override behaviour. Each target still gets fresh
  verification and a fresh connection.
- A configured resolver can therefore redirect the query to another allowed
  target (including another hostname or IP), and the query will be sent there
  through the pool/exit. The resolver is trusted to choose that target; the
  product does not filter redirect targets by approved-destination policy or
  attempt to prevent this resolver-controlled disclosure. The exit sees the
  target hostname/IP and SNI used for the hop; the target receives the DNS
  query. No target URL/Location is logged or persisted (D21).

### 5.3 Loop detection and canonical visited set

Track canonical absolute URLs already visited, starting with the initial
configured resolver URL after §2.1 canonicalization. The canonical key uses
`https`, canonical lowercase hostname or canonical IP literal, effective port
(443 when omitted), and the single canonical path from §2.1 (dot-segment
normalization of the escaped path, uppercase percent-encoding hex digits,
significant trailing slash, and an empty/`/` result defaulted to
`/dns-query`), with no query/fragment. That same canonical path is the path sent
in the HTTP request for both the initial URL and every redirect target. Before
requesting a redirect target, if its canonical key is already in the visited
set, fail closed as a loop. A self redirect or `A → B → A` is rejected and no
additional request is sent. The visited set is bounded by the three-hop cap
and is per query only.

### 5.4 Failure classification and vocabulary

- A redirect response that is missing/multiple/empty in `Location`, has an
  invalid/non-HTTPS/forbidden target, contains query/fragment/userinfo, exceeds
  the redirect hop cap or forms a loop fails closed with SERVFAIL and the new
  fixed identifier `dns_resolver_redirect_invalid`. Add this one identifier to
  the fixed §12.5 warnings/last_error vocabulary; it is a fixed reason only and
  carries no URL, Location, query or target.
- A valid redirect target whose pool dial fails or times out uses the existing
  `dns_pool_unavailable` failure classification. A target certificate/IP-SAN/SNI
  verification failure uses existing `dns_resolver_tls_invalid`. Bad non-200
  status/media type, malformed/mismatched DNS answers and other upstream
  protocol failures keep the existing fixed mapping. No failure is retried,
  cached or turned into direct DNS.
- Invalid persisted resolver configuration (including an invalid override or a
  non-empty override with a hostname/missing/invalid resolver) remains
  `dns_resolver_invalid` with fail-closed status; it is not a redirect error.

## 6. Config, status, CLI/menu and compatibility impact

- `Config` adds `dns_resolver_server_name` (`omitempty`, schema stays `2`).
  `dns_resolver` now accepts either a valid IP-literal or a valid hostname URL
  under §2. Existing configs with no new field decode unchanged. Unknown fields
  in older schema-2 binaries remain ignored as before.
- Combined resolver classification used by `status.dns.resolver`
  (`configured|missing|invalid`) remains unchanged and is computed from the
  whole resolver pair:
  - `missing` only when resolver is empty and server name is empty;
  - `invalid` when the URL is invalid, the override is invalid, or a non-empty
    override is paired with a missing/invalid/hostname resolver;
  - `configured` for a valid IP-literal URL with absent/valid override, or a
    valid hostname URL with absent override.
  No new public status field or resolver URL/hostname/server-name value is added.
- `dns on` validates the combined resolver and server-name configuration before
  committing the wish. Persisted invalid combinations with `desired=pool` and
  active TUN keep the pool/relay rule and fail closed with
  `dns_resolver_invalid`/`actual=unavailable`/`state=error`; they never direct.
- CLI commands stay under the existing `config set`/`config get` surface:
  `config set dns.resolver <url>` and
  `config set dns.resolver_server_name <hostname|''>`. Both use explicit
  validated apply/invalidation paths; neither bypasses the public config
  mutation rules. Help text must describe hostname URLs, the override's
  IP-literal-only rule, explicit empty-string clearing, redirect limit and the
  fixed new reason. The Terminal menu exposes the resolver prompt and an
  equivalent server-name set/clear prompt; tray status/toggle remains unchanged
  and never displays or edits these values.
- `status.dns` field shape, `status.tun.dns` mirror, top-level warnings,
  `dns status` `{dns, warnings}` wrapper, tray rendering and exit codes remain as
  §12.5 except for allowing `dns_resolver_redirect_invalid` as a fixed reason.
  No cache is introduced and no `PolicyVersion` is bumped by these DNS-only
  changes.
- State, backup and helper contracts are unchanged. The TUN service still
  receives only loopback target and DNS mode; the lease token (`desired=on`,
  `on-pool`), helper capability and `tun.enable`/`tun.configure` fields are not
  changed. A root-owned helper upgrade/setup is not required by this design;
  implementation must verify that no helper/wire/lease change slipped in.
- Downgrade remains fail-closed only with the existing documented user step:
  a pre-follow-up binary ignores the new field/accepts old behavior according to
  its release, so users downgrading with pool DNS enabled must run `dns off`
  first. Existing stored IP-literal URLs without an override remain valid old
  config; hostname URLs or overrides are only meaningful to builds that support
  them. No migration or state schema change is needed.

## 7. Failure and trust addendum

| Condition | Behavior | Fixed status/reason | Direct/leak? |
| --- | --- | --- | --- |
| Hostname resolver URL, pool selector/fence has usable exit | Resolve hostname only at exit as domain destination; TLS/Host use hostname | `resolver=configured`; normal status | No local DNS; exit sees resolver hostname/SNI; resolver sees query |
| Hostname resolver, pool/exit dead or hostname dial fails | SERVFAIL after shared timeout; no alternate resolver/exit/direct | `dns_pool_unavailable` | No |
| IP resolver + valid override | Dial configured IP via pool; verify/SNI/Host use override | `resolver=configured`; no value exposed | Exit sees IP + SNI; resolver sees query |
| Override absent with IP resolver | Existing IP-SAN/no-SNI behavior unchanged | `resolver=configured` | No |
| Invalid persisted override or non-empty override with hostname/missing URL | Store loads; pool/relay stays; SERVFAIL; never ignore override or direct | `dns_resolver_invalid`; `actual=unavailable`/`state=error` on active TUN | No |
| Valid 301/302/303/307/308 with valid Location, within 3 redirects | Rebuild POST body; fresh connection/TLS per hop through pool; loop/visited and shared timeout apply | Normal success/failure mapping; no target in output | Resolver can direct query; target sees query; no local DNS/log |
| Redirect missing/invalid/non-HTTPS/forbidden target/query/fragment/userinfo/loop/cap exceeded | FAIL before request or at loop/cap; SERVFAIL; no retry | `dns_resolver_redirect_invalid` | No direct fallback |
| Redirect target dial/TLS failure | Whole query SERVFAIL; no retry another hop/exit | `dns_pool_unavailable` / `dns_resolver_tls_invalid` | No |
| Changed resolver/server-name during query | Cancel in-flight, close all upstream hop connections, apply new config, SERVFAIL during swap | `state=applying` during swap | No direct window |
| Old/new binary or helper skew | No helper/wire field changes in this design; existing §12.8 version-skew rules remain | existing `dns_pool_unsupported` where applicable | Existing documented downgrade rule |

## 8. Acceptance A27 and verification gates

A27 requires all existing A25 invariants plus the following observable results:

1. Valid hostname resolver URLs use ASCII LDH grammar (§2.2), default path and
   port rules, canonical path normalization (§2.1), canonical lowercase
   persistence, and reject Unicode/IDNA input, trailing dot, numeric final
   labels/single-label/forbidden characters, query, fragment, userinfo and
   invalid ports. IP-literal validation is unchanged except for the same §2.1
   canonical path rule.
2. Hostname resolvers are handed to the pool/control DNS-egress path as domain
   destinations under the same selector/fence/no-health/no-replay rules; the
   local dial path performs no local/system DNS lookup (verified with a local DNS
   canary/loopback fixture), while the exit resolves the hostname. TLS SNI,
   certificate verification and HTTP `Host`/`:authority` use the configured
   hostname; the exit-visible destination is documented.
3. `dns.resolver_server_name` is optional, IP-literal-only, DNS-hostname-only,
   lowercased/canonical, omitted from config-set echoes/status/tray/logs/state/
   backup/diagnostics/helper output, and displayed only by explicit `config get`.
   Absent IP behavior is unchanged; valid override sets SNI/cert/Host/authority
   while dialing the configured IP; invalid persisted pair fails closed
   (`dns_resolver_invalid`), including after manual config edits; empty-string
   clearing works; changing to a hostname URL while an override is present is
   rejected; changing an IP URL preserves a valid override; all DNS-only changes
   cancel/swap without direct window or `PolicyVersion` bump.
4. Redirect handling follows only 301/302/303/307/308, at most three redirects
   (four total requests), preserves POST/body per hop with fresh one-shot body
   readers, resolves relative Location against the current URL, validates every
   target under the same HTTPS/IP/hostname/path/no-query/no-fragment/no-userinfo
   rules, applies the single canonical path rule (§2.1) consistently to the
   actual request target and visited key for initial and redirect targets,
   detects canonical visited loops, applies the same-origin override rule
   in §5.2, opens fresh pooled connections with fresh TLS/certificate verification
   and no session resumption/coalescing, and shares the original query deadline
   with no retry, replay, cache or direct fallback. Invalid/loop/cap failures use
   `dns_resolver_redirect_invalid`; target dial/TLS failures use the existing
   fixed reasons.
5. Config/status/CLI/menu/help/schema/downgrade/D21 behavior matches §6 and §7.
   State backup remains State-only; config schema remains 2; no TUN helper, lease
   token, wire field or system DNS change is introduced.
6. Verification defaults to controlled local/loopback fixtures and gated tests:
   hostname resolution is proven with local fixture DNS/exit seams, not a public
   resolver; redirect and TLS tests use local HTTPS fixtures; no public resolver
   or real-exit probe is run unless separately authorized. Unit, integration,
   race, full-suite, redaction/secret scan and `git diff --check` evidence must be
   recorded in the implementation plan before release.

## 9. Delivery boundary

Implementation was planned and delivered as R16-I-3A..E in
`docs/implementation-plan.md`. The first gate — independent read-only review of
this specification — passed before code started. A..D are implemented and
verified with local/loopback and gated container evidence for all
recorded/final results (the early restored host run before isolation is
disclosed in the Status header and `RESULTS.md`); E finalizes the live
documentation and release-readiness record. The qualifying batch is minor
`v1.30.0` under the standing release authorization, subject to all release
gates; `v1.30.0` was published on 2026-12-26 as the current public release.
D60 was decided after verifying that no helper, wire or lease contract changed
since `v1.29.0`: the release note must not contain a
`## Post-install / migration commands` section and no manual post-install step
is required; do not assume the `v1.29.0` `sudo routelatch tun setup`
requirement applies.
