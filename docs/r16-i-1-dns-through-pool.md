# R16-I-1 — DNS-through-pool design and contract proposal

**Date:** 2026-12-07
**Status:** Design-only. Pending user decisions. Not approved, not implemented.
**Inputs:** `spike/tun/R16-I-DNS-RESEARCH.md`, D29/D30/D31, D42/D44/D58/D64/D67/D68,
`docs/contracts.md §10/§11.9`, `docs/architecture.md §3/§9`.
**Scope of this document:** a proposal and contract sketch. It changes no product code,
test, DNS setting, service, TUN state, firewall, or host network. No network probe was
run for this document. The research snapshot remains the evidence source.

## 1. Problem, goal, and coverage boundary

Today RouteLatch captures plain DNS (TCP/UDP port 53) inside TUN and sends it **direct**
through a `freedom` outbound bound to the physical interface. The system resolver is not
changed, and domain identity for routing comes from TLS/HTTP/QUIC sniffing, not from DNS.
An opt-in DNS-through-pool switch would make those captured queries use the pool instead.

**Goal:** add an independent, opt-in DNS path that resolves plain DNS captured by TUN
through a user-chosen resolver reached over the existing pool, while preserving:

- no system DNS change by default and no system-DNS rewrite in this capability;
- no MITM, no root-CA installation, no TLS verification downgrade;
- fail-closed behaviour with no silent direct fallback for the DNS path while TUN capture
  is up; the documented D29/R-25 TUN-service restart window is the one exception (§5.6);
- IPv4 and IPv6;
- D21: no query name, answer, destination, or exit name in logs, state, backups,
  status, tray labels, or notifications;
- clear separation from TUN capture and from the UDP/QUIC policy (`udp_mode`).

**“Maximum coverage” here means:** every plain DNS query that TUN can capture, over UDP
or TCP, IPv4 or IPv6, for applications that use the machine resolver, is resolved through
the chosen DoH resolver over the pool. It does **not** mean every lookup on the machine:
the capability cannot see a loopback stub resolver (`127.0.0.53`), an application’s own
DoH/DoT, a browser’s built-in resolver, or another host/VPN’s DNS.

**Out of scope for this milestone:**

- changing `/etc/resolv.conf`, `resolvectl`, `systemd-resolved`, `nsswitch.conf`, or the
  desktop proxy;
- per-app/per-UID capture or per-application resolver policy;
- Windows/macOS/Android, GUI, and non-TUN capture mechanisms (D68);
- DNS over QUIC (`quic://`), DoT without a pinned native client, and plain DNS-over-TCP
  through the pool as a privacy-oriented default;
- FakeIP/domain-preserving DNS synthesis (evaluated in §3 and deferred);
- captive-portal, split-horizon/private-zone, and browser-DoH coverage;
- any claim that the exit or resolver cannot see metadata, or that DNS-through-pool hides
  a destination from the exit.

## 2. Current behaviour and the architecture gap

The TUN service is fixed to the phase-one document: TCP goes to the loopback engine
SOCKS listener, TCP/UDP 53 goes to a `freedom` outbound bound to the physical interface,
non-DNS UDP follows `udp_mode`, and the final rule blocks (`contracts.md §10.5`). The
engine’s `targeted` policy treats the resolver as an ordinary destination: an unapproved
resolver IP would be sent **direct**, and in `all-direct` every resolver dial is direct.
Therefore a switch that merely points the existing TUN DNS rule at the pool would be
untruthful in `targeted` and impossible in `all-direct`.

The capability needs one explicit DNS-egress exception owned by the engine: a small DNS
forwarder that receives captured DNS from the TUN service over loopback and dials the
configured DoH resolver through the pool **without** passing through the normal
approved-destination filter. The TUN service continues to own no pool, exit, or
destination policy.

## 3. Options and tradeoffs

| Option | Resolution happens | Domain preservation | Fail-closed / leak | IPv6 | Resolver config | Compatibility | D21 | Attack surface | Reuses existing transport? |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **a. Keep DNS direct (status quo)** | Local system/direct resolver; TUN DNS rule is direct | Only via TLS/HTTP/QUIC sniff | No DNS-path failure; plaintext names visible to local resolver/network | Direct v4/v6; H addendum PASS | None | Exactly phase one | Existing behaviour | None new | Yes: `freedom` |
| **b. Proxy DNS over the existing SOCKS5 UDP path to a configured resolver** | Configured resolver, reached by UDP/53 through a pool UDP association | Only via sniff after the app connects to the returned IP | Can fail closed, but depends on `udp_mode`; DNS becomes coupled to UDP policy; exit sees plaintext query/answer | UDP path v4/v6 as implemented in R16-J | User-supplied resolver IP literal; no bootstrap | Requires UDP on; DNS/53 exception would be broken; `off` would make DNS direct | Exit sees query names and answers; resolver sees exit | UDP session/NAT/caps, plaintext DNS, local relay exposure | Yes: existing SOCKS5 UDP path |
| **c. DNS capture / FakeIP for domain preservation** | DNS responder in engine synthesises fake A/AAAA; upstream resolver may be direct or pool | Full for TCP (and UDP if mapped): fake IP maps to a name, so routing can use the domain even when sniff fails/ECH | Can fail closed, but a lost mapping breaks connections; direct/unapproved translation is complex | Fake IPv4/IPv6 prefixes and mappings; more failure modes | User resolver; mapping policy needed | Apps see fake IPs; IP-literal, split-DNS, bypass, and non-TUN paths need special handling | Mapping/cache must stay memory-only; larger live state | DNS synthesis, mapping exhaustion/spoofing, broad routing rewrite | No new proxy transport, but new DNS synthesis/mapping; Xray `fakedns` exists but product integration is new |
| **d. DoH over the existing TCP proxy path** | Configured DoH resolver; query is an HTTPS POST through the pool | Only via sniff; DNS-through-pool does not itself preserve the name in routing | Can fail closed; exit sees the resolver IP and TLS metadata, not the query; resolver sees query and exit IP | DoH over IPv4 or IPv6 resolver; A/AAAA pass through | User-supplied IP-literal DoH URL; TLS verification always on; no default | Works in any mode if the engine owns the egress exception; no UDP dependency | Query names not on the exit; resolver is the trust boundary | New loopback DNS listener + HTTP/2/TLS client; bounded parser/cache | Yes: existing pooled TCP dialer + standard HTTPS; no new proxy transport |
| **e. DoT over the pooled TCP path** | Configured DoT resolver on TCP/853 | Only via sniff | Can fail closed | TCP v4/v6 | IP-literal host; certificate validation | No native scheme in pinned Xray; a separate DoT client is needed | Exit sees resolver IP/SNI, not query | New DNS/TLS client and pinning policy | TCP transport reused, but the DNS client is new code; not recommended for the first switch |
| **f. Hybrid: (d) now, (c) later** | DoH through pool now; FakeIP considered only if domain-preserving routing is required | DoH + sniff now; full domain identity only with future FakeIP | Same as (d); FakeIP adds its own gates | Same as (d); FakeIP needs a separate design | Same as (d) | Same as (d); (c) remains a later milestone | Same as (d); (c) needs a new D21/caps review | (d) surface now; (c) not opened | Yes for (d) |

**Notes on option (b).** R16-J made SOCKS5 UDP possible, so this is technically reachable,
but it is the wrong first design: the exit would see every plaintext query, the switch
would inherit `udp_mode`/caps/session behaviour, and DNS/53 would stop being the explicit
direct exception without replacing it with a cleaner one. It is useful only as a
diagnostic comparison, not as the privacy-oriented product path.

**Notes on option (c).** FakeIP is the only option that preserves a domain for traffic
that has no sniffable name (including ECH), because the application connects to a fake IP
that the engine maps back to a name. It is also a large routing/DNS rewrite: fake ranges,
mapping lifetime, negative/stale answers, IPv4/IPv6, bypass and IP/CIDR rules, non-TUN
traffic, and failure when the mapping is lost. It is deferred, not rejected forever.

**Notes on option (e).** DoT would require a new TLS-DNS client because the pinned Xray
`nameserver.go` has no `tls://`/`dot` case; the current parser accepts the scheme but
misroutes it. A product DoT client is possible but adds a second DNS trust/validation
path. DoH already reuses the proven TCP/443 path and is the better first transport.

## 4. Recommendation

**Recommend option (d), with the engine-owned DNS forwarder, as the first opt-in switch.**
Keep option (a) as the default and as the exact behaviour when the switch is off or TUN is
off/stopped. Do not implement (b), (c), or (e) in this milestone.

Why:

1. DoH is the only transport already proven in the R16-I harness to keep query names off
   the exit while traversing an existing TCP exit, including IPv4 and IPv6 upstreams.
2. It reuses the existing pool TCP transport and the pinned engine; it does not add a
   proxy transport or a second routing policy.
3. It is independent of `udp_mode`: DNS/53 stays outside the UDP flow table and cannot be
   silently changed by `on-block`/`on-fallback`/`off`.
4. An engine-owned forwarder is the only way to make the switch truthful in `targeted`
   and `all-direct`; the resolver dial must bypass the approved-destination filter with
   an explicit, visible DNS-egress exception.
5. Fail-closed is simple to state and test: resolver/pool failure returns a DNS error, not
   a direct query. The research already observed zero direct queries with a dead exit.

**Proposed first-release policy:** all TUN-captured plain DNS queries go to the configured
DoH resolver when the switch is on, independent of mode. In `targeted`, this reveals names
of unapproved destinations to the resolver/exit; that consequence must be a visible
warning and documented, not silently hidden. If the user requires approved-only DNS, that
is option B in the research and a separate policy design; it couples DNS to the rule list.

**Decisions still required (not approved by this document):**

1. **Capture scope:** all TUN-captured DNS (recommended, independent switch) vs
   approved-domain-only vs mode-coupled.
2. **Resolver choice:** user-supplied IP-literal DoH URL, no built-in public default
   (recommended), vs a public default, vs a private resolver with a user-provided CA/pin.
3. **Opt-in surface:** `routelatch dns on|off|status` plus `config set dns.resolver`
   (recommended text CLI), whether a tray toggle is allowed, and whether `dns on` while
   TUN is off stores the desire or is rejected.
4. **Fallback policy:** fail closed with SERVFAIL and no direct query (recommended), vs a
   visible direct fallback, vs refusing the switch when the pool is currently unusable.
5. **`all-direct` + switch on:** allow with an explicit warning (recommended because D30
   says the switch is independent), vs refuse it, vs force the switch off.
6. **Per-app scope:** host-wide TUN capture only (recommended); per-app/per-UID remains
   out of scope.
7. **Apply mechanics:** live `tun.configure` route swap (recommended, reuses R16-J-3)
   vs require `tun off/on` and accept the measured TUN restart fail-open window.
8. **Engine DNS-egress exception:** approve the engine-owned forwarder that always uses
   the pool and bypasses the destination filter for the resolver (recommended and
   required for truthfulness), vs restrict DNS-through-pool to `all-proxy`.
9. **Local listener protection:** loopback traffic listener with a per-enable ephemeral
   port and source/rate caps (recommended, same local trust boundary as the SOCKS
   listener) vs a Unix-socket relay with peer-credential checks (stronger, more code).
10. **Status shape:** new top-level `status.dns` plus an extended `status.tun.dns` actual
    value (recommended), vs only the new object and a pinned legacy field.
11. **Cache:** bounded in-memory TTL cache, serve-stale off (recommended), vs no cache in
    the first release.
12. **PolicyVersion:** no `PolicyVersion` bump for the DNS switch/resolver change
    (recommended; close only DNS upstream/cache), vs treating it as a policy change and
    applying the full D13 sweep to all connections.

## 5. Proposed contract

### 5.1 Model and boundary

- DNS is a **separate switch**, not a `Mode` and not a variant of `udp_mode`. It changes
  only how TUN-captured plain DNS is resolved; it does not change destination rules,
  approved list, bypass, exit selection, or TCP/UDP routing.
- DNS/53 remains exempt from the UDP proxy in every `udp_mode`. The DNS path never opens a
  SOCKS5 UDP association.
- The TUN service owns capture and route selection only. It receives a validated loopback
  DNS target and a `direct|pool` mode from the engine; it never receives the resolver URL,
  pool, exit, or a destination policy.
- The engine owns resolver validation, DoH exchange, pool dial, fail-closed classification,
  and the in-memory cache. The resolver dial is the explicit DNS-egress exception: it does
  not consult the approved-destination filter, but it still uses the current pool selection
  and fails if no usable exit exists.
- The resolver URL is user config, never imported from a subscription; importers must
  continue to reject routing/DNS fields from nodes.
- The TUN service’s root-owned config (`/etc/routelatch/tun.json`) does not gain an
  arbitrary resolver field. Any new target is loopback-only and validated by the service.

### 5.2 Config, state, and schema

Additive `contract.Config` fields; the schema version stays at the current `2`
(`contract.SchemaVersionCurrent`, `contracts.md §4.5`, which stores approved rules
newest-first) and needs no bump: an older config without the keys decodes to the zero
value, and a schema-2 build that predates the capability ignores the unknown JSON fields:

```json
{
  "dns_via_pool": false,
  "dns_resolver": "https://203.0.113.10/dns-query"
}
```

- `dns_via_pool` is a wish, not proof of the active path; default `false`; emitted like
  `tun_enabled` (no `omitempty`) so a fresh config is explicit.
- `dns_resolver` is optional/`omitempty`; validation:
  - scheme exactly `https`; reject `http`, `tls`, `tcp`, `quic`, unknown schemes;
  - host is an IPv4 or bracketed IPv6 **literal**; reject hostname-only bootstrap until a
    separate pinned-mapping design exists;
  - optional port; no userinfo, no fragment, no query string; path is allowed;
  - TLS verification always on; no `allowInsecure`, no credential, no private CA install;
  - resolver IP must not be loopback/link-local/unspecified/multicast in the product
    config; the TUN service’s target is separately loopback-only.
- `state.json` gains no DNS query, cache, resolver URL, destination, or history. Desired
  is config; actual is runtime status. The cache is memory-only, bounded, and cleared on
  switch-off, mode `stopped`, TUN off, or resolver change.
- Old config/backup without the keys decodes to `false`/empty. Backup includes the user
  config as today; it does not include queries or cache. Restore preserves the switch and
  resolver setting.

### 5.3 Data path and lifecycle

1. When the switch is off, the TUN document is byte-for-byte phase one: TCP/UDP 53 →
   direct `freedom`; no DNS listener exists.
2. When the switch is on and TUN is active, the engine starts a loopback DNS forwarder
   (UDP and TCP) on an ephemeral port. The engine passes `dns_mode=pool` and the loopback
   target through a validated `tun.configure` request; the TUN service swaps the DNS rule
   to the forwarder (same route-swap/flush machinery as R16-J-3, not a full TUN restart).
3. The forwarder accepts only loopback sources, enforces query/response size and in-flight
   caps, and forwards DNS wire messages to the configured DoH resolver:
   - DoH POST, `Content-Type: application/dns-message`, `Accept: application/dns-message`;
   - TLS verification on; the certificate host is the resolver IP literal (IP SAN
     required; no SNI is sent for an IP literal);
   - no redirects; only HTTP 200 with the DNS media type;
   - engine rewrites the DNS ID to `0`, validates the question section and ID on the
     response, restores the client ID, and rejects mismatches (no cache poisoning);
   - bounded timeout (suggest 3–4 s), one explicit attempt per query, no automatic
     HTTP retry across connections, no cross-resolver retry, no serve-stale.
4. DNS answers return to the application with their real A/AAAA records. Routing still
   sees the IP; TLS/HTTP/QUIC sniffing recovers the domain as today. DNS-through-pool does
   not by itself preserve a domain for ECH or IP-only traffic.
5. On `dns off`, TUN off, mode `stopped`, or Quit: stop the forwarder, swap the TUN DNS
   rule back to direct (or remove the path), cancel in-flight queries, and clear the
   cache. No query is replayed on another resolver or exit.
6. On a resolver change while the switch stays on, the forwarder and the pool TUN DNS rule
   stay in place: cancel in-flight queries, close the old upstream, clear the cache, set
   `dns.state=applying`, and apply the new resolver path before forwarding new queries.
   Queries that arrive during the swap get SERVFAIL, never a direct query, and the TUN
   DNS rule is never swapped to direct in between; if the new path cannot be applied, the
   switch stays `error`/`unavailable` on the pool path rather than opening a direct window.
7. On engine crash while TUN remains: the forwarder is gone; captured DNS fails with a
   clear DNS error/status. It must not silently become direct. The TUN service may keep
   the pool rule (fail closed) or report `unavailable`; the engine-down path is a status
   warning, not a fallback.
8. On switch-on while TUN is off/stopped: persist the wish, report `dns.actual=direct`
   with `dns_pool_requires_tun`, start no listener, and do not touch system DNS. On the
   next successful TUN enable, apply the stored wish.

### 5.4 Mode, policy, and DNS-vs-IP interactions

- `targeted`: an approved destination still uses the pool; an unapproved destination is
  direct. With all-captured DNS, the resolver/exit may see the name of an unapproved
  destination before that direct connection; warn `dns_pool_unapproved_visible`. The
  resolver/exit may also return an IP tailored to its region, which can change which
  IP/CIDR rule or CDN edge an app reaches; the domain identity from sniffing remains the
  policy identity when available.
- `all-proxy`: DNS and traffic both use the pool.
- `all-direct`: DNS uses the pool while traffic is direct if the switch is on; warn
  `dns_pool_all_direct`. This combination still requires a usable pool exit; if none
  exists, DNS fails closed. The user can refuse this combination instead (open decision).
- `stopped`: TUN is off; no DNS capture and no DNS listener.
- `bypass` (D64) applies to destination traffic, not to the resolver dial. A bypassed
  destination still has its name resolved by the DNS switch; bypass does not create a
  direct DNS exception. If users need that, a later per-name DNS exception is a separate
  policy feature.
- Changing `dns_via_pool`/`dns_resolver` does not bump `PolicyVersion` under the
  recommended model: existing TCP/UDP connections are not closed, because their routing
  decision did not change. The DNS forwarder closes its own upstream connections and
  clears its cache so no query uses the old resolver/exit after the change. If approved-only
  DNS (option B) is chosen, rule changes do affect DNS scope and need a cache flush and a
  separate D13 decision.
- No imported node can set `dns_via_pool`, `dns_resolver`, or a DNS server field. The
  import sanitizer continues to drop routing/DNS fields.

### 5.5 CLI, tray, status, and warnings

Text operations stay in the CLI (D28); the tray is a thin status/toggle client.

Proposed CLI:

```text
routelatch dns status [--json]
routelatch dns on|off
routelatch config set dns.resolver https://<ip>[:port]/<path>
routelatch config get
```

- `dns on` validates the resolver and TUN/service capability before committing; missing
  or invalid resolver is an `invalid`/usage error, not a silent direct result.
- `dns off` always succeeds and restores phase-one direct DNS.
- `config get` may show the user-supplied resolver because it is explicit user config;
  status/tray never show the URL.
- Tray may show `DNS: Direct`, `DNS: Pool (DoH)`, or `DNS: Pool unavailable` and a
  checkbox; it must not show the resolver URL, a query, a domain, a destination, or an
  exit. Text resolver changes remain in `Terminal menu…`/CLI.

Proposed additive status object:

```json
{
  "dns": {
    "desired": "direct|pool",
    "actual": "direct|pool|unavailable",
    "state": "off|applied|applying|mismatch|error",
    "resolver": "configured|missing|invalid",
    "since": "2026-12-07T12:00:00Z",
    "last_error": "dns_pool_unavailable",
    "warnings": ["dns_pool_unavailable"]
  }
}
```

- `desired` is config; `actual` is the known path; `state` distinguishes a pending/mismatch
  switch from a false claim. `resolver` is a fixed enum, never the URL.
- `status.tun` keeps its existing fields. `status.tun.dns` is today a pinned value:
  `contracts.md §10.2` fixes it to `direct`, `normalizeTunStatus` forces it back
  (`internal/control/ops_tun.go:211-215`), and `tun_dns_direct` is emitted whenever
  `state=on` (`internal/control/ops_tun.go:964`). Reporting `direct|pool|unavailable`
  there is therefore **not** a compatible extension: it requires revising §10.2's pinned
  enum, the normalizer (pin the fixed new enum instead of `direct`), and `tun_dns_direct`
  (emit only when the actual path is direct) as part of this capability's contract change.
  Under the recommended option, `status.dns` is authoritative and `tun.dns` mirrors its
  actual value; keeping `tun.dns` pinned to `direct` with a deprecation note is the
  alternative if the user prefers not to touch the pinned field (decision 10 above).
- Proposed fixed warnings (no destination, no URL, no query):
  `dns_pool_requires_tun`, `dns_pool_unavailable`, `dns_pool_unsupported`,
  `dns_resolver_missing`, `dns_resolver_invalid`, `dns_resolver_tls_invalid`,
  `dns_pool_unapproved_visible`, `dns_pool_all_direct`, `dns_pool_mode_mismatch`.
- `last_error` uses only the fixed reasons above; free-form resolver text, IP addresses,
  qnames, and exit names are stripped. Status must not normalize an unknown actual value
  back to `direct` (the current phase-one normalizer would hide a failed switch).

### 5.6 Failure matrix

| Condition | Behaviour | Status/warning | Direct leak? |
| --- | --- | --- | --- |
| Switch off / TUN off / stopped | Phase-one direct DNS; no listener | `actual=direct`; `dns_pool_requires_tun` only if desired pool | No (explicit off) |
| Missing/invalid resolver, switch on | Queries fail with SERVFAIL; switch cannot be enabled via CLI | `dns_resolver_missing`/`dns_resolver_invalid`; `actual=unavailable` | No |
| Resolver unreachable / exit failure | SERVFAIL after bounded timeout; no alternate resolver | `dns_pool_unavailable`; `actual=unavailable` | No |
| Pool empty/dead | SERVFAIL; no direct query | `dns_pool_unavailable` | No |
| Query timeout | SERVFAIL; one bounded attempt only | `dns_pool_unavailable` | No |
| NXDOMAIN / NODATA | Pass through unchanged; normal negative answer | No failure warning | No |
| Malformed answer / ID or question mismatch | Reject, SERVFAIL, do not cache | `dns_pool_unavailable` (or fixed protocol reason) | No |
| TLS certificate invalid / wrong IP SAN | Reject before query exchange; SERVFAIL | `dns_resolver_tls_invalid` | No |
| IPv6-only resolver or AAAA | IPv6 DoH and AAAA pass; A may be NODATA as the resolver decides | No special warning | No |
| Exit lacks IPv6 | SERVFAIL for IPv6 resolver path; no fallback to another transport | `dns_pool_unavailable` | No |
| Cached answer valid | Return from memory until TTL; status may still show pool degraded | `dns_pool_unavailable` if upstream is failing | No (cache is a prior pool answer) |
| Expired cache / serve-stale | No stale answer; query the resolver or fail | `dns_pool_unavailable` | No |
| Mode switch | New queries use the new mode’s exit; DNS desire unchanged | `dns_pool_all_direct` for all-direct | No |
| Resolver change | Forwarder and pool TUN rule stay; close old upstream, clear cache, cancel in-flight; queries during the swap get SERVFAIL, never direct | `dns.state=applying` during swap | No |
| Engine crash/restart, TUN remains | Forwarder is gone or rebuilt; TUN DNS rule stays pool, so captured queries fail | `dns_pool_unavailable` | No |
| TUN service crash/restart (D29/R-25) | TUN and its routes are torn down and recreated; during the documented fail-open window (~1.2 s: 22 ms teardown + 1147 ms systemd restart, `contracts.md:3096` R-25) plain DNS is uncaptured and may go direct via the system resolver; the pool path is reapplied after restart | `dns_pool_unavailable`/`dns_pool_mode_mismatch` while down | Documented R-25 fail-open window: uncaptured plain DNS may go direct while the service is down |
| Service version skew | `dns on` returns `unsupported`; do not claim pool; never silently direct | `dns_pool_unsupported` | No (switch rejected) |
| Engine down, TUN remains | SERVFAIL; TUN DNS rule stays pool/fails closed | `dns_pool_unavailable` | No |
| `all-direct` + switch on | Pool DNS with warning, if the user allows it | `dns_pool_all_direct` | No |

### 5.7 Proposed acceptance criteria (working name `A-DNS`; not approved)

These are proposed under the working name `A-DNS` (not an assigned acceptance number); they do not modify `requirements.md` yet.

1. Default off: no new listener, no system DNS change, TCP/UDP 53 direct exactly as
   phase one; `/etc/resolv.conf` hash unchanged.
2. On + valid IP-literal DoH resolver: TUN-captured UDP and TCP DNS, A and AAAA, IPv4 and
   IPv6, resolve through the pool; the direct resolver sees zero canary queries; the exit
   sees a TLS connection to the resolver, not the query name.
3. Dead pool/exit: SERVFAIL or fixed DNS error, zero direct canary queries, no silent
   fallback; cached answers may serve only until TTL; no serve-stale.
4. NXDOMAIN/NODATA, malformed response, ID/question mismatch, and timeout are classified
   correctly and never poison the cache.
5. Invalid certificate/IP SAN fails closed; no plaintext DNS, DoT, or direct fallback.
6. `targeted`/`all-proxy`/`all-direct`/`stopped`: DNS switch independent of mode; stopped
   and TUN off close the path; all-direct warning is visible.
7. TUN off/on, mode switch, and resolver change reapply the path or fail closed (SERVFAIL
   during the swap) and never replay a query to another resolver/exit. An engine crash
   with TUN up stays fail-closed (SERVFAIL, TUN DNS rule unchanged). A TUN-service
   crash/restart is checked for reappliance after restart only: its documented D29/R-25
   fail-open window (~1.2 s, `contracts.md:3096`) lets uncaptured plain DNS go direct and
   is recorded as a known limit, not counted as a fail-closed pass.
8. D21 canary: no qname, answer, resolver URL, or exit in logs, state, backup, status,
   tray, or helper output; cache is memory-only and bounded.
9. D13: switch/resolver change closes DNS upstream and cancels in-flight queries; no old
   resolver/exit is used after the change; existing non-DNS connections are untouched
   under the recommended no-PolicyVersion-bump model.
10. Loopback listener: only loopback sources accepted; caps/rate limits enforced; no
    non-loopback recursion; errors contain no destination.
11. CLI/status shape: old config decodes `false`; JSON/text status, warnings, exit codes,
    backup/restore, and downgrade behaviour conform to the contract.
12. Real public resolver/exit sample is a separate gated step with explicit authorization;
    it is not part of this design document.

### 5.8 Migration, rollback, and compatibility

- **Migration:** additive config only; schema stays `2` (no bump); old files/backups
  ignore the new keys and decode `false`/empty. No state migration. Import sanitization
  is unchanged.
- **Rollback:** `routelatch dns off` swaps DNS back to direct, stops the forwarder, clears
  the cache, and leaves system DNS untouched. Removing `dns_resolver` is optional. A
  schema-2 build without the capability ignores the new keys and runs direct DNS.
- **Backup/restore:** the config file carries the switch and resolver as today; no cache
  or query history is included. Restoring an older backup restores direct DNS.
- **Downgrade:** a schema-2 build without this capability ignores the new keys (unknown
  fields dropped) and runs direct DNS. A build older than schema 2 rejects the whole
  config as written by a newer version (`contracts.md §4.5`: no downgrade), so crossing
  the schema-2 boundary fails closed rather than silently going direct. The new build
  must detect service capability before claiming pool; version skew is
  `dns_pool_unsupported`, not a silent direct path.
- **No root/system changes:** no unit, tmpfiles, firewall, `/etc/resolv.conf`, or root-CA
  change is added by this capability. The existing TUN helper contract only gains a
  validated loopback DNS target through `tun.configure`, if the live-switch option is
  chosen.

## 6. Evidence and limits

**Source-inspected from the pinned engine and this repository (prior research):**

- Pinned Xray supports remote DoH (`https://`) through the routing dispatcher and
  DNS-over-TCP (`tcp://`), but has no native `tls://`/DoT client; `tls://` is accepted by
  the parser and misrouted at runtime.
- The TUN service currently sends TCP/UDP 53 to a direct `freedom` outbound bound to the
  physical interface; the engine’s `targeted` router would send an unapproved resolver
  direct, which is why the engine-owned DNS-egress exception is required.
- The SOCKS frontend refuses UDP ASSOCIATE in `off` and the UDP path is governed by
  `udp_mode` (R16-J), so plain DNS over the UDP path would couple DNS to UDP policy.

**Runtime-proven in the 2026-11-27 research (local/disposable, not the product path):**

- DoH through a local SOCKS exit carried A/AAAA and IPv4/IPv6 upstreams; the exit saw a
  TLS ClientHello and the direct resolver saw zero canary queries.
- A dead exit produced a timeout with zero direct fallback and recovery after restart.
- `/etc/resolv.conf` was unchanged; the shipped `logLevel: none` configuration produced
  zero D21 canary matches.

**Not proven / explicitly open:**

- The product engine’s real `targeted` router with a live pool exit and the DNS-egress
  exception; the 2026-11-27 harness used a local SOCKS fixture.
- Public/private resolver certificates, IP SANs, ECS/retention, and reachability through
  real VLESS/Trojan/hysteria2/SS/VMess exits.
- Hostname-based resolver bootstrap; only IP-literal DoH was tested.
- Cache expiry, negative cache, stale handling, retry budgets, and latency at scale.
- systemd-resolved/`127.0.0.53`, captive portals, split-horizon zones, browser DoH, and
  applications with their own resolver.
- Status/CLI/tray changes, local-listener abuse resistance, and service version skew.
- D21 at debug log levels: stock Xray can log destinations/queries at info/debug; the
  shipped `none` level is the tested configuration, and any future debug path needs a
  separate redaction decision.

**This document adds no runtime evidence and no implementation claim.** The design is
source- and prior-evidence-based; implementation, tests, DNS/system changes, and any
public-resolver or real-exit probe require a separate approved milestone.
