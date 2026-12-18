# R16-I-1 — DNS-through-pool design and contract proposal

**Date:** 2026-12-07 (revised 2026-12-18; audit-corrected 2026-12-19)
**Status:** Design-only. Pending user decisions. Not approved, not implemented.
**Inputs:** `spike/tun/R16-I-DNS-RESEARCH.md` (2026-11-27 historical input),
`spike/tun/R16-I-2-DNS-RESEARCH.md` (2026-12-18, revised 2026-12-19 after audit),
D29/D30/D31, D42/D44/D58/D64/D67/D68,
`docs/contracts.md §10/§11.9`, `docs/architecture.md §3/§9`.
**Scope of this document:** a proposal and contract sketch. It changes no product code,
test, DNS setting, service, TUN state, firewall, or host network. The corrected runtime
evidence in `spike/tun/evidence/r16i2-2026-12-19/` was produced only in disposable local
containers on an `--internal` network; the document itself adds no probes or implementation
claim.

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
- D21: no observed query name, answer, destination, or exit name in logs, state, backups,
  status, tray labels, or notifications. The resolver URL is explicit user config (like the
  user's approved/bypass lists), not observed traffic: it is stored/preserved in config
  backups but never shown in status/tray/logs/state/lease;
- clear separation from TUN capture and from the UDP/QUIC policy (`udp_mode`).

**“Maximum coverage” here means:** every plain DNS query that TUN can capture, over UDP
or TCP, IPv4 or IPv6, for applications that use the machine resolver, is resolved through
the chosen DoH resolver over the pool. It does **not** mean every lookup on the machine:
the capability cannot see an application’s own DoH/DoT, a browser’s built-in resolver, or
another host/VPN’s DNS. More importantly for desktop coverage, systemd-resolved’s
per-link upstream sockets are pinned to the physical link (`IP_UNICAST_IF` /
`IPV6_UNICAST_IF` plus temporary `SO_BINDTOIFINDEX` around connect, source `v261`);
covering a typical `127.0.0.53` desktop requires a separate system-resolver integration
decision (decision 13). The corrected source-faithful simulation on Linux 7.3/Xray TUN
showed IPv4 UDP per-link queries bypassing TUN directly, IPv6 UDP recaptured by TUN/DoH,
and TCP failing with a connection reset (no live resolved daemon was run), while
connected-subnet LAN resolvers also bypass the TUN half-routes. The baseline D15/D31 switch
must state this limitation honestly rather than imply host-wide coverage.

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
misroutes it. The corrected 2026-12-19 run nevertheless ran a small TLS-DNS prototype through
the local exit: ALPN `dot`, TLS 1.3, A/AAAA and zero direct queries worked. This proves
technical feasibility, not product fit; DoT still adds a second DNS/TLS trust and
connection path and remains deferred behind DoH/443. Plain TUN-captured TCP/53 already
exists as the direct path, but carrying plain DNS-over-TCP through the exit exposes query
names to the exit and is not a privacy default.

**Notes on other options.** DNS-over-QUIC (DoQ) is not available through the pinned core
(`quic` is local-only) and remains out of scope. FakeIP/domain synthesis remains deferred
pending a separate policy, mapping-lifetime, bypass/CIDR and D21 review. systemd-resolved
integration is analyzed in `spike/tun/R16-I-2-DNS-RESEARCH.md §4.1`; it requires a
D15/D29 revision and is recorded as decision 13 rather than silently included.

## 4. Recommendation

**Recommend option (d), with the engine-owned DNS forwarder, as the first opt-in switch.**
Keep option (a) as the default and as the exact behaviour when the switch is off or TUN is
off/stopped. Do not implement (b), (c), or (e) in this milestone.

Why:

1. DoH is the only transport proven in both the 2026-11-27 and corrected 2026-12-19 harnesses to
   keep query names off the exit while traversing an existing TCP exit, including IPv4
   and IPv6 upstreams, HTTP/2, TLS/IP-SAN validation, response validation and fail-closed
   behavior. DoT is technically feasible (prototype) but deferred.
2. It reuses the existing pool TCP transport and the pinned engine; it does not add a
   proxy transport or a second routing policy.
3. It is independent of `udp_mode`: DNS/53 stays outside the UDP flow table and cannot be
   silently changed by `on-block`/`on-fallback`/`off`.
4. An engine-owned forwarder is the only way to make the switch truthful in `targeted`
   and `all-direct`; the resolver dial must bypass the approved-destination filter with
   an explicit, visible DNS-egress exception.
5. Fail-closed is simple to state and test: resolver/pool failure returns a DNS error, not
   a direct query; the harness observed zero direct queries with a dead exit, dead
   forwarder, invalid SAN and rejected upstream responses.
6. **Implementation constraint found in research:** the current TUN helper fixes an
   outbound’s `redirect` target in the document per enable and only routing rules are
   replaced live (Xray’s outbound Add/Remove RPCs exist but are not used and would add
   in-flight teardown/order scope). The TUN service must own a small loopback relay with a
   fixed redirect outbound for the core’s lifetime and accept a validated engine-forwarder
   loopback target per configure/enable call; the relay target/state must persist in the
   TUN lease so a service restart while pool DNS is desired starts fail-closed instead of
   briefly using direct DNS.
7. **Single-attempt DoH transport:** stock HTTP/2 `Transport.RoundTrip` can retry a POST on
   GOAWAY/REFUSED_STREAM/unusable connections even without `Idempotency-Key`; the prototype
   uses Go 1.27 `Transport.NewClientConn` + `ClientConn.RoundTrip` with `Proxy:nil`,
   one-shot body and a GOAWAY failure test. The product must use an equivalent no-retry
   mechanism (decision 16), not rely on HTTP/1 `isReplayable`.

**Proposed first-release policy:** all TUN-captured plain DNS queries go to the configured
DoH resolver when the switch is on, independent of mode. In `targeted`, this reveals names
of unapproved destinations to the resolver/exit; that consequence must be a visible
warning and documented, not silently hidden. If the user requires approved-only DNS, that
is option B in the research and a separate policy design; it couples DNS to the rule list.
**Coverage caveat:** if the user’s desktop uses systemd-resolved with per-link upstreams,
source-faithful simulation showed IPv4 UDP bypassing TUN directly, IPv6 UDP recaptured by
TUN/DoH, and TCP failing; decision 13 must be answered before approving the scope.

**Decisions still required (not approved by this document; revised 2026-12-19):**

1. **Capture scope:** all TUN-captured DNS (recommended, independent switch) vs
   approved-domain-only vs mode-coupled.
2. **Resolver choice/bootstrap:** user-supplied IP-literal DoH URL, no built-in public
   default (recommended, stays within D31): compare only-IP-literal (safest) vs also
   allowing a DNS hostname resolved by the exit (never local DNS; the corrected 2026-12-19
   harness proved the local-SOCKS path, per-exit acceptance remains pending). Hostname mode
   **requires an explicit D31 revision if selected**. A private resolver with a
   user-provided CA/pin is a separate trust extension, not in the first release.
3. **Opt-in surface:** `routelatch dns on|off|status` plus `config set dns.resolver`
   (recommended text CLI), whether a tray toggle is allowed, and whether `dns on` while
   TUN is off stores the desire (recommended, with warning) or is rejected.
4. **Fallback policy:** fail closed with SERVFAIL while the forwarder is alive and never a
   direct query (recommended), vs a visible direct fallback, vs refusing the switch when
   the pool is currently unusable. If the forwarder dies with TUN still up, the TUN pool
   rule stays in place (queries time out or get connection failure; status warning), or the
   TUN relay may synthesize SERVFAIL after a bounded wait; decide which behavior is
   promised for the engine-crash window.
5. **`all-direct` + switch on:** allow with an explicit warning (recommended because D30
   says the switch is independent), vs refuse it, vs force the switch off.
6. **Per-app scope:** host-wide TUN capture only (recommended); per-app/per-UID remains
   out of scope.
7. **Apply mechanics:** live `tun.configure` mode/target swap through the TUN-service
   relay (recommended, reuses R16-J-3 atomic routing) and persist mode/target in the lease
   so `tun enable`/TUN-service restart starts fail-closed; vs require `tun off/on` and
   accept the measured TUN restart fail-open window. Directly pointing the outbound at an
   engine ephemeral port is not viable with the current fixed-document helper without
   outbound mutation; Xray does expose Add/RemoveOutbound RPCs, but this design does not
   choose that larger lifecycle path.
8. **Engine DNS-egress exception:** approve the engine-owned forwarder that always uses
   the pool and bypasses the destination filter for the resolver (recommended and
   required for truthfulness), vs restrict DNS-through-pool to `all-proxy`.
9. **Local listener protection:** loopback UDP+TCP forwarder with a per-enable ephemeral
   port and source/size/concurrency/rate caps, plus a TUN-service loopback relay with the
   same restrictions and no query-data logging (recommended; same local trust boundary as
   the SOCKS listener). A Unix-socket relay→forwarder hop is stronger but cannot be the
   Xray redirect target; revisit later if desired.
10. **Status shape:** new top-level `status.dns` plus an extended `status.tun.dns` actual
    value (recommended), vs only the new object and a pinned legacy field. `status.tun.dns`
    must expose `direct|pool|unavailable` and no normalizer may hide a mismatch as direct.
11. **Cache:** **no forwarder cache in the first release (recommended)** because the
    fail-closed story is simpler and the client/upstream resolver already cache; vs a
    bounded in-memory TTL cache with RFC 8484/2308/EDNS/ECS tests, TTL decrement, HTTP Age
    handling, negative TTL, bounded eviction and flush on switch/resolver/exit changes
    (memory-only, never persisted). The earlier proposal recommended a bounded cache; the
    new research narrows the recommendation to no cache initially.
12. **PolicyVersion:** no `PolicyVersion` bump for the DNS switch/resolver change
    (recommended; close/cancel only DNS upstream and in-flight queries; invalidate
    upstream connections on resolver/selection/exit changes), vs treating it as a policy
    change and applying the full D13 sweep to all connections.
13. **New — systemd-resolved/desktop coverage:** keep D15/D29 unchanged for this
    milestone and document the limitation (recommended baseline), or authorize a separate
    D15/D29 revision to integrate with systemd-resolved (e.g. TUN DNS address plus `~.`
    routing domain, preflight/revert, split-DNS preservation, systemd/DBus/polkit tests
    and crash-recovery design). Do not silently change system DNS; without decision 13,
    the feature must not claim meaningful coverage on a resolved per-link desktop.
14. **New — hostname mode and other transports:** DoH-only first; IP-literal default;
    allow hostname-via-exit only if per-exit acceptance is done (or defer); DoT later;
    DoQ/plain TCP/plain UDP through the pool not in the first release; FakeIP deferred
    pending a separate design.
15. **New — EDNS/UDP response cap and ECS:** honor client EDNS payload size up to a safe
    product cap (e.g. `min(client, 1232)`) and return TC on overflow (recommended), while
    preserving the query wire options, adding no ECS, and documenting that client-supplied
    ECS is forwarded unless a future tested rewrite strips it. (The 1865-byte UDP
    response above the 1500 MTU worked in the container, but clamping is safer.)
16. **New — single-attempt DoH transport:** use a no-retry single-connection API (Go 1.27
    `http.Transport.NewClientConn` + `ClientConn.RoundTrip`, `Proxy:nil`, custom dial,
    one-shot body) or equivalent verified mechanism, with GOAWAY/REFUSED_STREAM
    failure-injection tests; do not rely on HTTP/1 `isReplayable` or stock HTTP/2
    `Transport.RoundTrip` (recommended).

## 5. Proposed contract

### 5.1 Model and boundary

- DNS is a **separate switch**, not a `Mode` and not a variant of `udp_mode`. It changes
  only how TUN-captured plain DNS is resolved; it does not change destination rules,
  approved list, bypass, exit selection, or TCP/UDP routing.
- DNS/53 remains exempt from the UDP proxy in every `udp_mode`. The DNS path never opens a
  SOCKS5 UDP association.
- The TUN service owns capture, route selection, and a tiny loopback raw DNS relay. It
  receives a validated loopback DNS target and a `direct|pool` mode from the engine; it
  never receives the resolver URL, pool, exit, or a destination policy. The relay exists
  because the current helper’s fixed core document gives the `freedom` `redirect` target
  for the core’s lifetime and only routing rules are replaced live, so `tun.configure`
  does not repoint an outbound directly at the engine’s ephemeral listener (Xray’s
  outbound mutation RPCs are not used).
- The engine owns resolver validation, DoH exchange, pool dial, fail-closed classification,
  and (if approved later) the in-memory cache. The resolver dial is the explicit
  DNS-egress exception: it does not consult the approved-destination filter, but it still
  uses the current pool selection and fails if no usable exit exists. The pool layer owns
  selection/fence semantics; one query never replays across exits or resolvers.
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
  - host is an IPv4 or bracketed IPv6 **literal**, or a DNS hostname only if decision 2
    explicitly opens exit-side hostname bootstrap (never local system DNS) and a D31
    revision is made; absent that decision/revision reject hostname-only URLs (the
    default IP-literal baseline stays within D31);
  - optional port 1–65535; no userinfo, no fragment, no query string; path is allowed and
    must start `/`;
  - TLS verification always on, system roots only; no `allowInsecure`, no credential, no
    private CA installation in the first release (a scoped, visible, revocable private-CA
    or pin extension is a separate decision);
  - resolver IP must not be loopback/link-local/unspecified/multicast/zoned in the
    product config; the TUN service’s target is separately loopback-only. If hostname mode
    is approved, reject unresolved local lookups and require every supported exit protocol
    to carry the domain unresolved.
- **D21 config exception:** the resolver URL is explicit user config (like the approved/
  bypass lists) and is stored in config and preserved in config backups; it is not
  observed traffic, query data, or history. It never appears in status, tray, logs,
  state, lease, diagnostics, or query metadata.
- `state.json` gains no DNS query, cache, resolver URL, destination, or history. Desired
  is config; actual is runtime status. With the recommended **no cache** in the first
  release, every query goes to the resolver and fail-closed is immediate. If a cache is
  approved later, it must be memory-only, bounded, keyed by canonical qname/qtype/qclass
  and DNSSEC/EDNS-affecting bits, respect TTL/RFC 8484 Age/RFC 2308 negative TTL, never
  store TC/SERVFAIL/malformed/mismatched responses, and clear on switch-off, `stopped`,
  TUN off, resolver change, and (conservatively) selected-exit change.
- Old config/backup without the keys decodes to `false`/empty. Backup includes the user
  config as today; it does not include queries or cache. Restore preserves the switch and
  resolver setting.

### 5.3 Data path and lifecycle

1. When the switch is off, the TUN document is phase one: TCP/UDP 53 → direct `freedom`;
   no DNS forwarder/relay listener exists. The core document always contains fixed
   `rl-tun-dns-direct` and `rl-tun-dns-relay` (`freedom` with static `redirect` to the
   TUN-service relay address), so a live switch never needs an outbound edit or core
   restart.
2. When the switch is on and TUN is active, the TUN service owns a loopback raw-DNS relay
   (UDP and TCP on an ephemeral port) bound for the core’s lifetime. The engine starts its
   loopback UDP+TCP forwarder on an ephemeral port and passes the validated loopback target
   and `dns_mode=pool` through `tun.enable`/`tun.configure`. The TUN service atomically
   replaces the routing table so port 53 uses `rl-tun-dns-relay` (preserving the UDP table
   and dead-route behavior in the same swap). The relay forwards raw DNS messages only:
   loopback-only sources, size/concurrency/rate caps, no resolver/policy knowledge, and no
   query-data logging. If its target is missing/dead or mode is direct it drops/refuses;
   it never sends direct. A relay is required because the current fixed-document helper
   has no in-place outbound `redirect` edit through the routing API (outbound mutation
   RPCs are not used).
3. The engine forwarder accepts only loopback sources, enforces query/response size,
   concurrency, queue and rate caps, and forwards DNS wire messages to the configured DoH
   resolver:
   - DoH POST `/dns-query`, HTTP/2 (HTTP/1.1 tolerated only if negotiated), `Content-Type`
     and `Accept: application/dns-message`; no cookies, credentials, URL userinfo, query
     or fragment;
   - a dedicated `http.Transport` with **`Proxy: nil`** (never
     `ProxyFromEnvironment`/default client) and an explicit `DialContext` through the
     engine’s resolver-dial exception; use Go 1.27 `Transport.NewClientConn` +
     `ClientConn.RoundTrip` (or an equivalent verified no-retry mechanism) with a one-shot
     body (`GetBody=nil`), because stock HTTP/2 `Transport.RoundTrip` retries
     GOAWAY/REFUSED_STREAM/unusable-connection failures even for POST; explicit timeouts
     and connection(s) bound to the selected exit/resolver, invalidated when either
     changes;
   - TLS verification always on with `ServerName` set to the resolver host; an IP-literal
     resolver verifies **IP SAN** and sends no SNI; hostname mode (if approved) verifies
     the DNS SAN and sends SNI, with resolution only at the exit (never local DNS);
   - no redirects (no `Client` redirect policy; `CheckRedirect` returns
     `http.ErrUseLastResponse` if a client is used); only HTTP 200 with the DNS media type;
     no `Idempotency-Key`, one logical attempt per query, no automatic HTTP/2 retry across
     connections, no cross-resolver/cross-exit retry, no serve-stale; a failed single
     connection returns SERVFAIL and a later query may create a fresh connection;
   - engine rewrites the DNS ID to `0`, validates the complete response (ID 0, QR,
     parseable sections, exactly one matching question on name/type/class), restores the
     client ID, and synthesizes SERVFAIL for a valid client question on failure; never
     caches or forwards malformed/mismatched responses.
   - bounded timeout (suggest 3–4 s); on resolver/selected-exit/policy-selection change
     cancel in-flight queries and close upstream connections.
4. DNS wire semantics: preserved arbitrary qtypes/rcodes/authority/additional data; TCP
   uses 2-byte framing with bounded message size, idle timeouts and serialized writes;
   UDP honors client EDNS0 payload size up to the product cap (suggest 1232), returning a
   minimal TC response when the upstream answer exceeds it so the client can retry TCP;
   malformed/short queries follow a documented FORMERR/drop rule with caps. The query wire
   is otherwise preserved; no ECS is added, and the document notes that client-supplied ECS
   is forwarded unless a later tested rewrite strips it. No forwarder cache is recommended
   in the first release (decision 11).
5. DNS answers return to the application with their real A/AAAA records. Routing still
   sees the IP; TLS/HTTP/QUIC sniffing recovers the domain as today. DNS-through-pool does
   not by itself preserve a domain for ECH or IP-only traffic; FakeIP remains a separate
   deferred design.
6. On `dns off`, TUN off, mode `stopped`, or Quit: stop the forwarder/relay listeners, swap
   the TUN DNS rule back to direct (or remove the path), cancel in-flight queries, close
   upstream connections, and clear any cache. No query is replayed on another resolver or
   exit. If TUN disable cannot be confirmed, keep the forwarder alive and report
   uncertainty rather than breaking a still-active pool path.
7. On a resolver change while the switch stays on, the TUN pool rule and relay stay in
   place: cancel in-flight queries, close the old upstream, clear any cache, set
   `dns.state=applying`, and apply the new resolver path before forwarding new queries.
   Queries during the swap get SERVFAIL, never a direct query; failure leaves
   `error`/`unavailable` on the pool path rather than opening a direct window. A
   resolver/selected-exit change invalidates the upstream connection pool even without a
   PolicyVersion bump.
8. On engine crash while TUN remains: the lease keeps the pool DNS rule/relay target
   installed; captured queries fail closed (timeout/connection failure; optionally the
   relay synthesizes SERVFAIL after a bounded wait if decision 4 chooses that). It must
   never become direct. Status reports `dns_pool_unavailable`/`actual=unavailable` while
   the TUN rule remains fail-closed. `tun.configure` and the dead-route builder must
   preserve the DNS mode when updating UDP dead routes.
9. On TUN-service restart/adopt, the lease persists the desired/applied DNS mode and a
   loopback-only relay target so the new core starts with the pool rule and relay rather
   than phase-one direct DNS while waiting for the engine. The initial forwarder target may
   be stale/dead and therefore fails closed until the engine reconfigures it. `tun enable`
   carries the desired DNS mode/target on first build so turning `dns on` while TUN is off
   and then `tun on` has no initial direct window. On D29/R-25 service-down teardown,
   uncaptured DNS can still use the system resolver during the documented ~1.2 s fail-open
   gap; that is an explicit limit, not counted as fail-closed.
10. On switch-on while TUN is off/stopped: persist the wish, report `dns.actual=direct`
    with `dns_pool_requires_tun`, start no listener, and do not touch system DNS. On the
    next successful TUN enable, apply the stored wish. A mode change (`targeted`/
    `all-proxy`/`all-direct`) leaves DNS desire unchanged; DNS selection uses the pool
    selector current at query/dial time and never bumps PolicyVersion for a DNS-only change
    under the recommended model.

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
  decision did not change. The DNS forwarder cancels its in-flight queries and closes its
  upstream connections (and clears any future cache) so no query uses the old
  resolver/exit after the change; selected-exit changes invalidate the upstream pool too.
  If approved-only DNS (option B) is chosen, rule changes do affect DNS scope and need a
  cache flush and a separate D13 decision.
- **Capture coverage is limited to packets routed into TUN.** Ordinary queries to an
  off-subnet resolver are captured (runtime-proven), but source-faithful simulation of
  systemd-resolved per-link pinning showed IPv4 UDP bypassing TUN directly, IPv6 UDP
  recaptured by TUN/DoH, and TCP failing (source `v261` plus socket simulation, not a live
  daemon); connected-subnet LAN resolvers bypass the TUN half-routes, and browser/
  application DoH/DoT, captive portals and split-horizon zones are outside this capability.
  Unapproved destinations’ names are visible to the resolver/exit in targeted mode;
  `bypass` does not exempt DNS. Decision 13 governs any system-resolver integration.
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
| Malformed answer / ID or question mismatch | Reject, SERVFAIL, never cache/forward | `dns_pool_unavailable` (or fixed protocol reason) | No |
| TLS certificate invalid / wrong IP SAN | Reject before query exchange; SERVFAIL | `dns_resolver_tls_invalid` | No |
| IPv6-only resolver or AAAA | IPv6 DoH and AAAA pass; A may be NODATA as the resolver decides | No special warning | No |
| Exit lacks IPv6 | SERVFAIL for IPv6 resolver path; no fallback to another transport | `dns_pool_unavailable` | No |
| No cache (recommended first release) | Every query asks the resolver; no stale/prior-answer window; a failed pool fails closed | `dns_pool_unavailable` if upstream fails | No |
| Cache valid/expired (only if later approved) | Return memory answer until TTL, no serve-stale; fresh query or fail after expiry; clear on switch/resolver/selection changes | `dns_pool_unavailable` if upstream fails | No (cache is a prior pool answer) |
| Mode switch | New queries use the new mode’s exit; DNS desire and pool DNS rule unchanged | `dns_pool_all_direct` for all-direct | No |
| Resolver change | Forwarder and pool TUN rule stay; close old upstream, clear any cache, cancel in-flight; queries during the swap get SERVFAIL, never direct | `dns.state=applying` during swap | No |
| Engine crash/restart, TUN remains | Forwarder is gone or rebuilt; TUN pool rule stays, captured queries time out/fail (or relay SERVFAIL if chosen); never direct | `dns_pool_unavailable` | No |
| TUN service crash/restart (D29/R-25) | TUN and its routes are torn down/recreated; during the documented ~1.2 s service-down window (22 ms teardown + 1147 ms systemd restart, `contracts.md:3096` R-25) plain DNS is uncaptured and may go direct via the system resolver; after restart the lease starts the core on the pool rule and relay rather than direct | `dns_pool_unavailable`/`dns_pool_mode_mismatch` while down | Documented R-25 fail-open window while the service is down; after adopt, fail-closed until engine target is ready |
| Service version skew | New engine with old TUN helper returns `unsupported`; never claim pool or silently direct. Old engine cannot operate the new DNS path; switch off before rollback | `dns_pool_unsupported` | No direct path while new engine enforces pool; downgrade requires explicit `dns off` |
| `all-direct` + switch on | Pool DNS with warning, if the user allows it; requires usable pool | `dns_pool_all_direct`; `dns_pool_unavailable` if none | No |
| systemd-resolved per-link DNS / LAN resolver / app DoH | Source-faithful simulation: IPv4 UDP bypasses TUN directly, IPv6 UDP is recaptured via DoH, TCP fails; LAN resolver bypasses; app/browser DoH outside; no system DNS change | Coverage warning/documentation; decision 13 for any system-resolver integration | Yes for the IPv4 UDP/LAN bypass cases (outside the DNS switch; must be documented honestly) |

### 5.7 Proposed acceptance criteria (working name `A-DNS`; not approved)

These are proposed under the working name `A-DNS` (not an assigned acceptance number); they do not modify `requirements.md` yet.

1. Default off: no new listener, no system DNS change, TCP/UDP 53 direct exactly as
   phase one; `/etc/resolv.conf` hash unchanged.
2. On + valid IP-literal DoH resolver: TUN-captured UDP and TCP DNS, A and AAAA, IPv4 and
   IPv6, resolve through the pool; the direct resolver sees zero canary queries; the exit
   sees a TLS connection to the resolver, not the query name.
3. Dead pool/exit: SERVFAIL or fixed fail-closed error, zero direct canary queries, no
   silent fallback; with no cache (recommended) no stale/prior-answer window; if cache is
   later approved it may serve only until TTL with no serve-stale.
4. NXDOMAIN/NODATA, malformed/mismatched response, ID/question mismatch, redirects, bad
   media type/status, timeout and EDNS truncation/TCP retry are classified correctly and
   never poison state/cache; malformed-query handling is pinned by tests.
5. Invalid certificate/IP SAN fails closed; no plaintext DNS, DoT, or direct fallback;
   `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` from the environment do not divert the
   dedicated DoH transport (a decoy proxy must see zero hits); a GOAWAY/REFUSED_STREAM
   failure-injection test shows one attempt/connection and SERVFAIL, with no automatic
   HTTP/2 replay.
6. `targeted`/`all-proxy`/`all-direct`/`stopped`: DNS switch independent of mode; stopped
   and TUN off close the path; all-direct warning is visible.
7. TUN off/on, mode switch, and resolver change reapply the path or fail closed (SERVFAIL
   during the swap) and never replay a query to another resolver/exit. The TUN-service
   relay and fixed redirect outbound are exercised; `tun enable` and lease adoption while
   pool DNS is desired start on the pool/fail-closed rule with no initial direct window. An
   engine crash with TUN up stays fail-closed; a dead TUN-service target fails closed. A
   TUN-service service-down window (~1.2 s, D29/R-25) is recorded as a known limit, not a
   fail-closed pass, while post-restart adoption must not introduce another direct window.
8. D21 canary: no qname, answer, resolver URL, or exit in logs, state, backup, status,
   tray, relay or helper output; no cache is persisted (memory-only if later approved).
9. D13: switch/resolver change closes DNS upstream and cancels in-flight queries; no old
   resolver/exit is used after the change; existing non-DNS connections are untouched
   under the recommended no-PolicyVersion-bump model.
10. Loopback listeners: only loopback sources accepted; size/concurrency/queue/rate caps
    enforced; no non-loopback recursion; relay has no query-data logging; errors contain no
    destination.
11. CLI/status shape: old config decodes `false`; JSON/text status, warnings, exit codes,
    backup/restore, and downgrade behaviour conform to the contract; `status.tun.dns` shows
    `direct|pool|unavailable` and never hides an unknown state as direct.
12. If hostname mode is approved, exit-side resolution works for every supported exit
    protocol without local DNS; otherwise an IP-literal URL is the only accepted form and
    hostname URLs fail validation. ECS is not added; client-supplied EDNS/ECS and the UDP
    response cap behave as pinned.
13. Coverage acceptance honestly records the source-faithful systemd-resolved per-link
    simulation (IPv4 UDP direct bypass, IPv6 UDP recapture, TCP failure), LAN resolver
    bypass, and browser/application DoH outside capture under D15/D31; decision 13 must be
    settled before claiming desktop coverage.
14. Real public resolver/exit sample is a separate gated step with explicit authorization;
    it is not part of this design document.

### 5.8 Migration, rollback, and compatibility

- **Migration:** additive config only; schema stays `2` (no bump); old files/backups
  ignore the new keys and decode `false`/empty. No state migration. TUN lease gains
  validated DNS mode and loopback target fields with a capability/version check. Import
  sanitization is unchanged.
- **Rollback:** `routelatch dns off` swaps DNS back to direct, stops the forwarder/relay,
  clears any cache, and leaves system DNS untouched. Removing `dns_resolver` is optional.
- **Backup/restore:** the config file carries the switch and resolver as today; no cache
  or query history is included. Restoring an older backup restores direct DNS only after
  the normal TUN configure ordering; the lease does not carry query data.
- **Downgrade:** a schema-2 build without the capability ignores the new keys (unknown
  fields dropped) and runs direct DNS, so downgrade is **not** fail-closed while
  `dns_via_pool=true`. Users must `dns off` (or downgrade only after verifying no pool
  wish) before replacing the binary. A build older than schema 2 rejects the whole config
  as written by a newer version (`contracts.md §4.5`), which fails closed rather than
  silently going direct. The new engine must detect TUN-helper capability before claiming
  pool; version skew is `dns_pool_unsupported`, not a silent direct path. A new helper
  adopting a pool-DNS lease must fail closed if the engine cannot configure it; an old
  helper must not silently reinterpret a pool lease as direct.
- **No root/system changes:** no unit, tmpfiles, firewall, `/etc/resolv.conf`, or root-CA
  change is added by this capability. The TUN helper contract gains a validated loopback
  DNS mode/target (and lease fields) through `tun.enable`/`tun.configure`; the relay is an
  unprivileged loopback listener owned by the existing TUN service UID.

## 6. Evidence and limits

**Source-inspected (pinned engine, repository, Go, systemd-resolved):**

- Pinned Xray supports remote DoH (`https://`) through the routing dispatcher and
  DNS-over-TCP (`tcp://`), but has no native `tls://`/DoT client; `tls://` is accepted by
  the parser and misrouted at runtime. Its `app/dns` is an A/AAAA lookup client, not a
  general wire-format forwarder; its info logs can include query names, so it is not
  reused. `quic` is local-only.
- `freedom` applies `settings.redirect` (`DestinationOverride`) to TCP and UDP, while
  Xray’s TUN `autoOutboundsInterface` skips loopback destinations; outbound settings are
  fixed in the current helper’s document after core creation, whereas routing rules are
  replaceable live. Xray does expose outbound Add/Remove/Alter RPCs, but the current helper
  does not use them; the design uses the smaller TUN-owned relay.
- The TUN service currently sends TCP/UDP 53 to a direct `freedom` outbound bound to the
  physical interface; the engine’s `targeted` router would send an unapproved resolver
  direct, which is why the engine-owned DNS-egress exception is required.
- Go `net/http` uses `ProxyFromEnvironment` on `DefaultTransport`, follows redirects by
  default, and its HTTP/1 `isReplayable` does not cover the separate HTTP/2 retry loop:
  stock HTTP/2 `Transport.RoundTrip` retries GOAWAY/REFUSED_STREAM/unusable-client
  errors up to seven times using `GetBody`. The prototype uses Go 1.27
  `Transport.NewClientConn` + `ClientConn.RoundTrip` on one connection (no retry loop) with
  a one-shot body; TLS verifies IP SAN and omits SNI for IP literals.
- The SOCKS frontend refuses UDP ASSOCIATE in `off` and the UDP path is governed by
  `udp_mode` (R16-J), so plain DNS over the UDP path would couple DNS to UDP policy.
- systemd-resolved `v261` source (commit `de9dbc37…`, excerpts in evidence) pins per-link
  DNS sockets with `IP_UNICAST_IF`/`IPV6_UNICAST_IF` (network byte order, both families),
  temporarily binds `SO_BINDTOIFINDEX` around `connect()`, and unbinds via `SO_BINDTODEVICE
  NULL/0` for the normal non-TFO path; global-scope servers follow the routing table. This
  was checked against source and a source-faithful socket simulation, not a live daemon.

**Runtime-proven in the 2026-11-27 and corrected 2026-12-19 research (local/disposable,
not the product path):**

- The 2026-11-27 harness proved DoH through a local SOCKS exit with A/AAAA and IPv4/IPv6
  upstreams, exit seeing a TLS ClientHello, zero direct canary queries, dead-exit timeout
  with recovery, unchanged `/etc/resolv.conf`, and zero D21 canary matches at
  `logLevel: none`.
- The corrected 2026-12-19 harness (`spike/tun/R16-I-2-DNS-RESEARCH.md`, evidence
  `spike/tun/evidence/r16i2-2026-12-19/`) proved with local fixtures on an `--internal`
  bridge with loopback-only container resolv and a freshly built pinned Xray module: TUN-
  captured UDP/TCP DNS IPv4/IPv6 to a loopback forwarder and DoH over the pool; HTTP/2 over
  TLS 1.3; single-attempt GOAWAY injection (one connection, SERVFAIL, zero direct);
  IP-SAN/no-SNI verification and wrong-SAN fail-closed with zero HTTP queries; A/AAAA and
  NXDOMAIN/NODATA pass-through; EDNS large/medium truncation and TCP retry; same-ID
  concurrency; redirect/bad-media-type/HTTP-500/timeout rejection; dead exit and dead
  forwarder fail-closed with zero direct queries; hostname bootstrap resolved only at the
  exit; DoT prototype with ALPN `dot`; `Proxy:nil` isolation versus an env-proxy decoy hit
  in the unsafe transport; and source-faithful systemd pinning (IPv4 UDP direct bypass,
  IPv6 UDP recaptured via DoH, TCP reset) plus connected-subnet LAN resolver bypass of TUN.
  D21 canary scan of product-like container A surfaces was 0; `/etc/resolv.conf` hash
  stayed unchanged from its loopback-only baseline.
- The 2026-12-19 harness reused only local SOCKS5/DoH/DoT/direct-DNS fixtures in disposable
  containers on the internal bridge; no public resolver, public exit, private credential,
  host service or host network was used. A pre-existing live host `rl-tun0` was left
  untouched; containers, network and temporary workdir were removed.

**Not proven / explicitly open:**

- The product engine’s real `targeted` router with a live pool exit and the DNS-egress
  exception, the TUN-service relay/live `tun.configure` swap, and lease-adopt behavior;
  both harnesses used fixtures and a static redirect prototype.
- Public/private resolver certificates, IP-SAN/ECS/retention behavior, and reachability
  through real VLESS/Trojan/hysteria2/SS/VMess exits. Hostname mode was proven only with
  the local SOCKS exit; per-exit/protocol acceptance is pending if decision 2 opens it.
- A live systemd-resolved daemon, captive portals, split-horizon/private zones, browser
  DoH/DoT, and applications with their own resolver; resolved coverage is pinned source
  plus source-faithful socket-simulation evidence only (mixed bypass/recapture/failure).
- Single-attempt behavior beyond the GOAWAY fixture (REFUSED_STREAM, TCP/TLS failures),
  DoT client-side ALPN assertion/trust breadth, cache behavior (deliberately none in the
  prototype), real latency at scale, actual product listener abuse resistance, and service
  version skew/rollback.
- Real public-resolver or real-exit samples require explicit authorization and a separate
  gated step.

**This document adds no implementation claim.** Product code, tests, DNS/system changes
and any public-resolver or real-exit probe require a separate approved milestone and the
user decisions above.
