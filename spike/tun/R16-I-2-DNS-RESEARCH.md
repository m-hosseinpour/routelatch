# R16-I-2 — DNS-through-pool comprehensive research (2026-12-18; audit-corrected 2026-12-19)

**Date:** 2026-12-18 (revised 2026-12-19 after an independent audit)
**Repository baseline:** RouteLatch `808fed4`; the relevant TUN/engine/contract code is
unchanged from `ec4c041` (the later commit changes proposals/diagnostics and docs).
**Inputs:** `spike/tun/R16-I-DNS-RESEARCH.md` (2026-11-27), D15/D29/D30/D31/D42/D44/D68/D78,
`docs/r16-i-1-dns-through-pool.md`, `docs/contracts.md §10/§11.9`, and the pinned core
`github.com/xtls/xray-core@v1.260327.1-0.20261109052709-676eaf66f8f0`.
**Scope:** research only. No product code, product test, service, host DNS, host firewall,
host route, host TUN, or host network was changed. All runtime probes ran in disposable
Docker containers on an `--internal` IPv4/IPv6 bridge with local fixtures, no external
gateway, and container `/etc/resolv.conf` pointed at loopback with no listener so pre-TUN
system lookups cannot reach host DNS; containers, network and temporary workdir were removed
afterwards. A pre-existing live host `rl-tun0` was left untouched
(`evidence/r16i2-2026-12-19/99-final-cleanup.txt`). The 2026-12-18 evidence was superseded
after audit found its bridge was not internal; the corrected run is dated 2026-12-19.
**Verdict:** **Ready for decision.** TUN-captured DNS to a loopback forwarder and DoH over
the existing pool TCP path, fail-closed behavior, response validation, truncation/TCP
fallback, proxy-env isolation and resolver-hostname bootstrapping are runtime-proven with
local fixtures using a static-redirect prototype; the product TUN-service relay and live
`tun.configure` swap remain implementation work. DoT is feasible
with a custom TLS-DNS client; DoQ and plaintext DNS-over-TCP/53 through the pool remain
unsuitable for the first release. Single-attempt DoH transport needs an explicit
single-connection API, not stock HTTP/2 `Transport.RoundTrip` (see §1.2 and §3 decision 16).
The remaining work is a user-approved contract and implementation plan, plus decisions that
the earlier proposal did not surface. The significant one is systemd-resolved coverage
(requires a D15/D29 decision): source-faithful simulation shows IPv4 UDP per-link queries
bypassing TUN directly, while IPv6 UDP was recaptured and TCP failed, so systemd-resolved
is not uniformly covered. Resolver-hostname mode (a D31 revision if selected), the UDP
response cap, and ECS policy are also added to the decision list.

**Evidence directory:** `spike/tun/evidence/r16i2-2026-12-19/`
**Reproducer:** `RL_R16I2_RUN_ID=<id> bash spike/tun/r16i2/run.sh`
(fixture sources: `spike/tun/r16i2/fixture/main.go`, `spike/tun/r16i2/forwarder/main.go`,
`spike/tun/r16i2/probe.py`; SOCKS fixture reused from `spike/tun/r16i/socks_peek.py`).

## 0. What was executed, what was read, and limits

| Kind | Evidence |
| --- | --- |
| Runtime, disposable containers | Two `ubuntu:26.04` containers on a Docker `--internal` IPv4/IPv6 bridge (`172.31.77.0/24`, `fd00:77::/64`) with no external gateway. Client A ran the pinned Xray TUN core, a loopback DNS forwarder (prototype), the probe client and a decoy HTTP proxy. Peer B ran local DoH (HTTP/2 over TLS), a GOAWAY-before-response DoH fixture, wrong-cert DoH, DoT, SOCKS5 exit, and a logging direct DNS resolver. Container `/etc/resolv.conf` was replaced with loopback/no-listener for both containers; no Docker embedded DNS or host resolver was used. No public resolver, public exit, private subscription, credential or host service was used. |
| Runtime pin | Xray `26.11.9` built directly from the project-pinned module `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0` (commit `676eaf66f8f0`; binary sha256 `97997397…6a996` recorded in `00-versions.txt`), Go `1.27.4`, Ubuntu `26.04.1`, kernel `7.3.0-15-generic`, iproute2 `6.19.0`; base image digest recorded in `00-versions.txt`. |
| Source-inspected | Pinned Xray TUN/freedom/DNS/DoH/proxyman outbound RPC code; RouteLatch TUN/engine/control/contract/egress code; Go 1.27 `net/http` (including HTTP/2 retry and single-connection `ClientConn`) and `crypto/tls`; systemd-resolved `v261` source (commit `de9dbc37…`, excerpts in `systemd-v261-source-excerpts.txt`) for per-link DNS socket pinning; RFC 8484/2308/7871. |
| Not executed | Real public DoH resolver/exit (including certificate/IP-SAN/ECS/retention behavior); real VLESS/Trojan/VMess/Shadowsocks/hysteria2 exits carrying DoH (domain delivery was source-inspected and runtime-proven only with a local SOCKS5 exit); the product TUN-service relay and `tun.configure` DNS swap (prototype used a static freedom redirect outbound); actual systemd-resolved daemon runtime (source inspection plus a socket-level simulation, not a daemon run); DoQ; public IPv6 exit; model/UI status; cache behavior (prototype deliberately has no cache). These are explicit gaps, not silent passes. |

No public network was contacted for DNS queries. The host's pre-existing live TUN was only
checked for presence/unchanged state by the harness and was not modified; all test
TUN/route/socket state was inside the container namespaces.

## 1. Runtime findings

### 1.1 Existing pinned core can route captured DNS to a loopback forwarder

`proxy/freedom/freedom.go:302-312` applies the `redirect` setting to both TCP and UDP
(`DestinationOverride`), and `proxy/tun/handler.go:130-158` binds Xray's own outbound dials
to the physical interface **except loopback addresses**. Therefore the TUN core's fixed
document can contain both:

- `rl-dns-direct` (`freedom`, no redirect) for the phase-one direct path, and
- `rl-dns-pool` (`freedom`, `settings.redirect = 127.0.0.1:<port>`) for the pool path,

and the existing first rule (`tcp,udp` port 53) can be atomically switched between them
through the routing API already used by `internal/tun/core.go:178-201`
(`AddRule(..., shouldAppend=false)`). Evidence `03-doh-pool.txt`: TUN-captured UDP and TCP
queries to IPv4 and IPv6 DNS destinations reached the loopback forwarder, and the forwarder
resolved them through the local SOCKS5 exit to the local DoH server. No direct resolver
query was observed (`direct_hits=0`); the exit saw a TLS ClientHello to the resolver IP
(not the query name); `/etc/resolv.conf` hash stayed unchanged
(`c33c13…f88c`). The Xray auto-interface controller did not break the loopback redirect.

**Important correction to the 2026-12-07 proposal:** a `freedom` outbound's `redirect`
target is fixed in the core document at enable time. The current TUN helper builds a fresh
core per enable and does not mutate outbounds live (only the routing table is replaceable).
Pinned Xray does expose outbound mutation (`core.AddOutboundHandler` and
Add/Remove/AlterOutbound RPCs), but using remove/re-add to swap a redirect target would add
in-flight connection teardown and ordering complexity beyond a routing-table swap; the
current helper does not use that path. The engine forwarder's ephemeral listener port
therefore cannot be placed directly in the existing fixed outbound if the switch or engine
may restart while TUN stays up. The recommended shape is a small **TUN-service-owned
loopback relay** on a fixed address for that core's lifetime; `tun.configure` updates the
relay's forwarding target to the engine forwarder's current loopback listener, and
switches the DNS rule between direct and pool. The relay carries raw DNS messages only, has
no policy/resolver knowledge, and never logs query data. This is a concrete implementation
requirement discovered by this research (§5).

### 1.2 DoH over the pool: HTTP/2, TLS/IP-SAN, IPv4/IPv6

With a Go HTTP client whose `DialContext` goes through the exit and whose dedicated
`http.Transport` has `Proxy: nil`, `ForceAttemptHTTP2: true`, a pinned TLS config
(`MinVersion` TLS 1.2, `ServerName` set to the resolver host) and `CheckRedirect` returning
`http.ErrUseLastResponse`:

- POST `/dns-query` with `Content-Type`/`Accept: application/dns-message` negotiated
  **HTTP/2.0 over TLS 1.3** (`03-doh-pool.txt`); the request DNS ID was `0`.
- A and AAAA answers through an IPv4 resolver and through an IPv6 resolver
  (`[fd00:77::20]`) both succeeded; the exit observed target IPv4/IPv6 and only TLS
  traffic; the resolver saw the exit's source address (`172.31.77.20` or `fd00:77::20`),
  not the client's address (`04-doh-ipv6-upstream.txt`).
- For an IP-literal URL, TLS verified an **IP SAN** and the client sent **no SNI**
  (`sni=""` in the server log). A wrong-SAN certificate signed by the trusted test CA
  failed closed: the query returned SERVFAIL, the server recorded **0 HTTP queries**, and
  the direct resolver recorded 0 queries (`08-tls-negative.txt`).
- No cookies, credentials, URL userinfo or redirect were used. The fixture returned 302,
  wrong media type, HTTP 500 and a slow response: each produced SERVFAIL and no second
  request/redirect follow (`07-behavior-matrix.txt`; the fixture log shows one request for
  `redir` and one for `slow`).
- A dead exit caused SERVFAIL with zero direct resolver queries; after restarting the exit
  the next query succeeded (`09-dead-pool.txt`).
- **Automatic HTTP/2 retry pitfall and fix:** stock `http.Transport.RoundTrip` negotiates
  HTTP/2 here because `ForceAttemptHTTP2` is set. In Go 1.27 (and x/net/http2 v0.62), the
  HTTP/2 transport retries certain pre-response errors (`errClientConnUnusable`,
  `errClientConnGotGoAway`, `REFUSED_STREAM`) up to seven times using `Request.GetBody`;
  it does **not** consult HTTP/1's `Request.isReplayable`, so using `bytes.NewReader`
  populated `GetBody` and could replay a POST and redial through the pool. The prototype
  now uses `http.Transport.NewClientConn(ctx, "https", addr)` and calls
  `ClientConn.RoundTrip(req)` directly on one explicitly managed connection, with a
  one-shot body (`GetBody=nil`), `Proxy:nil`, explicit TLS/dial and no redirects; a failure
  closes the connection and the next query starts a fresh connection. The `doh-goaway`
  fixture sends GOAWAY before answering: the query returned SERVFAIL, the fixture saw
  **one** connection (`goaway_connections=1`), and the direct resolver saw zero
  (`07b-doh-goaway.txt`). An implementation must keep this single-attempt property tested;
  the HTTP/1 `isReplayable` argument alone is not sufficient for an HTTP/2 DoH client.

### 1.3 Response handling: validation, IDs, EDNS/truncation, concurrency

The prototype forwarder rewrote the client DNS ID to 0 for the upstream DoH request,
validated HTTP status/media type/body length and DNS ID/question/QR/section structure on the
response, restored the client ID, and returned SERVFAIL on any failure:

- NXDOMAIN and NODATA passed through unchanged; the TC bit passed through
  (`07-behavior-matrix.txt`).
- A 6000-byte TXT response over UDP with EDNS payload 4096 was truncated to a TC response
  (`response_bytes` 43) and the client's TCP retry received the full 6085-byte answer;
  a ~1865-byte UDP response above the 1500-byte TUN MTU was delivered intact in this
  container (`medium` row), and the TCP path carried the 6085-byte answer (`large` row).
- Same client ID `4242` from two concurrent UDP queries to different names received the
  correct per-query answers (the DoH server log saw qid 0 for both; the SOCKS exit only sees
  TLS/ClientHello; the forwarder restored each client ID); this proves HTTP correlation
  replaces DNS-ID demux and avoids collisions.
- Wrong response ID and wrong response question were rejected with SERVFAIL, and a
  "bad first, good second" server produced SERVFAIL on the first query and the valid
  answer on the second (`badonce` rows). The response parser also has malformed-message
  checks, but the harness did not add a separate malformed-response fixture; that path is
  source-inspected rather than runtime-proven. Failure reasons in the forwarder log are
  fixed tokens and contain no names or destinations.
- **Pitfall found during research:** reading the EDNS0 OPT record with
  `golang.org/x/net/dns/dnsmessage.Parser` requires advancing through the answer and
  authority sections before `AdditionalHeader()`; otherwise the OPT class (UDP payload
  size) is missed and every response is truncated to 512 bytes. This was reproduced
  (`medium` initially returned TC with 4096 EDNS) and fixed. An implementation must have a
  test pinning EDNS payload-size parsing.
- Malformed/short client query: the prototype attempts FORMERR on parse failures and
  creates a FORMERR response with a zero ID when fewer than two bytes are available; the
  harness's 2-byte probe only sent the datagram and did not assert a reply. The product
  contract must state the exact FORMERR/drop rule, ID handling, and message cap; do not
  treat this as runtime-proven.

### 1.4 `HTTP_PROXY`/`HTTPS_PROXY` isolation is mandatory

The container environment set `HTTP_PROXY`, `HTTPS_PROXY`, and `ALL_PROXY` to a decoy local
proxy. With the dedicated transport (`Proxy: nil`), queries succeeded and neither decoy
was contacted (`a_decoy_hits_after_safe=0`, `b_decoy_hits_after_safe=0`). With the same
transport but `Proxy: http.ProxyFromEnvironment` (the default for `http.DefaultTransport`),
the query failed and the **exit-side** decoy received `CONNECT 172.31.77.20:8443` because
the custom dialer sent the proxy destination through the pool (`10-proxy-env.txt`). A naive
implementation that uses `http.DefaultClient`/`DefaultTransport` can therefore divert DoH
through RouteLatch's own env-managed proxy (or an exit-side loopback service), breaking the
explicit resolver path and potentially looping. DoH must always use a dedicated transport
with `Proxy: nil`, explicit `DialContext`, explicit TLS verification, explicit redirect
policy, and no retry headers.

Go 1.27 source confirms `http.DefaultTransport.Proxy = ProxyFromEnvironment`
(`net/http/transport.go:48`) and `CheckRedirect` defaults to 10 redirects
(`net/http/client.go:65-79`). HTTP/1's `Request.isReplayable` (`net/http/request.go:1561-1575`)
does not make a POST replayable without an idempotency header, but that check is not used by
the HTTP/2 transport's retry loop; see §1.2 for the observed/fixed HTTP/2 replay issue.
The product must not add `Idempotency-Key`, must use a single-attempt connection API as
tested above, and must keep one attempt per query.

### 1.5 Resolver hostname bootstrap through the exit works without local DNS

With DoH URL `https://r16i-doh.test:8443/dns-query`, the local container's pre-TUN
`getent hosts r16i-doh.test` failed and `/etc/hosts` had no entry. The forwarder sent the
hostname as SOCKS5 `ATYP=3` to the exit; the exit resolved it and connected to the local
DoH server with SNI `r16i-doh.test`; the DNS answer succeeded and no direct resolver query
was made (`05-hostname-bootstrap.txt`). Source inspection shows RouteLatch's SOCKS5 adapter
sends hostnames as ATYP 0x03 (`internal/engine/socks.go:316-328`), the Xray-native
outbounds carry domain destinations to the exit, and the hysteria2 sidecar handoff also
uses a SOCKS5 ATYP 0x03 path (`internal/engine/socks.go:50-86`). This makes
**exit-side resolution** a viable alternative to IP-only URLs without any local bootstrap,
but per-exit/protocol runtime verification of a real DoH hostname is still pending. IP
literal URLs remain the stricter, zero-bootstrap default.

### 1.6 DoT prototype (not recommended as the first transport)

A small TLS-DNS client (TLS through the exit, `ServerName` set to the IP literal, ALPN
`dot`, 2-byte DNS framing, ID rewrite/validation) successfully resolved A/AAAA through the
local DoT server; the server logged TLS 1.3, ALPN `dot`, no SNI for the IP literal, and
zero direct DNS hits (`06-dot-pool.txt`). The prototype did not assert the negotiated ALPN
client-side and used only the trusted test CA, so TLS/ALPN hardening remains future work.
DoT is technically feasible, but the pinned Xray
core has no native DoT client (`app/dns/nameserver.go` has no `tls://`/`dot` case; source
also confirmed by the earlier research) and it would require a second TLS/DNS parser and
connection policy. Recommended: keep DoH/443 as the first transport; evaluate DoT later
only if a user has a resolver/network that requires port 853. Plain DNS-over-TCP through
the pool leaks query names to the exit (old research evidence; source unchanged) and is
not a privacy default. DoQ requires UDP/QUIC, is local-only in pinned Xray
(`quic+local`), and is out of this milestone.

### 1.7 Coverage boundaries are material (systemd-resolved, LAN resolver, app DoH)

The capture point only sees DNS packets that the kernel routes into the TUN interface.
Runtime evidence with a live pool switch:

- A normal UDP/TCP query to an off-subnet resolver (`203.0.113.53` routed through the
  default TUN half-routes) was captured and went to DoH (`captured` row).
- **systemd-resolved source pin:** systemd `v261` (tag commit
  `de9dbc37ad4aa637e200ac02a0545095997055df`; host package `261.3-0ubuntu3`; source
  excerpts in `systemd-v261-source-excerpts.txt`). In
  `src/resolve/resolved-dns-scope.c` `dns_scope_socket()` sets `IP_UNICAST_IF` /
  `IPV6_UNICAST_IF` (`socket_set_unicast_if()`, network-byte-order ifindex) for non-local
  servers on a link, then temporarily binds `SO_BINDTOIFINDEX` around `connect()` and
  immediately calls `socket_bind_to_ifindex(fd, 0)` (which drops the binding with
  `SO_BINDTODEVICE NULL/0`) for the normal `ret_socket_address == NULL` path. The
  harness's `probe.py` now implements that exact option sequence (`--unicast-if` +
  `--bind-ifindex`, unbind after connect) rather than treating `SO_BINDTODEVICE` retained
  as exact.
- **Source-faithful simulation results:** IPv4 UDP with the resolved sequence reached the
  direct resolver and **bypassed TUN** (`resolved-sim`; direct log hit, no DoH). IPv6 UDP
  with the same sequence was **captured by TUN and answered via DoH**
  (`resolved-v6` appears in the DoH log, not the direct resolver log). TCP with the same
  sequence did not reach the direct resolver: the probe got a connection reset and the
  fixture's dnsmasq TCP handling stalled (the harness runs this last); it did not produce
  a direct hit. Thus systemd-resolved per-link behavior is not uniform in this environment:
  IPv4 UDP is a confirmed direct bypass, IPv6 UDP is recaptured, and TCP fails. This is
  source plus socket-simulation evidence, not a live systemd-resolved daemon run; either
  way, the proposed TUN rule does not uniformly cover resolved per-link DNS.
- A resolver on the **connected LAN subnet** (`172.31.77.20`) bypassed TUN without any
  socket pin because the connected `/24` route is more specific than the TUN half-routes
  (`landns` row; direct resolver hit). This is the normal router-as-DNS case on systems not
  using resolved.
- Daemons whose upstream queries follow the routing table are covered, but
  systemd-resolved per-link DNS is not uniformly covered; this was not re-tested as a
  product flow.
- Apps using their own DoH/DoT, browsers with built-in resolvers, captive portals and
  split-horizon/private zones are outside this capability; changing `/etc/resolv.conf`,
  `nsswitch.conf` or resolved is forbidden by D15/D29 and not done here.
- `/etc/resolv.conf` hash was unchanged in every scenario; the `tun` document's
  `autoSystemDnsToGateway` remains false. D21 canary scan of container A's product-like
  surfaces (`/work/a-logs`, `/etc/resolv.conf`, `/run`) found **0 matches**
  (`12-d21-and-resolv.txt`); the fixture logs on peer B contain test names only.

**Consequence for "maximum coverage":** on a systemd-resolved desktop the proposed
D15/D31-compliant switch does not uniformly cover resolved's per-link DNS: IPv4 UDP
bypasses TUN directly, IPv6 UDP was recaptured, and TCP failed in the source-faithful
simulation. Closing that gap requires a separate D15/D29 decision; options are analyzed in
§4.1. The 2026-12-07 proposal's coverage statement was honest in listing the stub as out of
scope, but this research makes clear resolved desktops may see direct bypass or broken
paths, so the user must decide whether the baseline milestone is still wanted as a
measured, opt-in TUN-capture feature.

### 1.8 Fail-closed and lifecycle gaps revealed by the prototype

- Dead exit → forwarder returned SERVFAIL on UDP/TCP; direct resolver saw zero queries;
  recovery worked after restarting the exit (`09-dead-pool.txt`).
- Dead forwarder with the TUN pool rule still installed (engine-crash analogue): UDP
  queries timed out (~2 s), TCP got no valid response; direct resolver saw zero queries.
  This is fail-closed but not a synthesized SERVFAIL. A product that wants an explicit DNS
  error in the engine-crash window either accepts timeout/connection failure plus a status
  warning (simplest, no DNS parsing in the TUN service) or has the TUN-service relay
  synthesize SERVFAIL after a bounded wait (extra DNS parsing/security surface). The
  proposal's "clear DNS error" should be refined to state which behavior is expected for
  each failure class.
- Existing TUN-service restart/adopt code (`internal/tun/service.go` `adopt`,
  `internal/tun/lease.go`) rebuilds the core from the lease's UDP mode. If a lease does not
  persist the DNS route/desired state, a TUN-service restart can start the core with the
  direct DNS rule until the engine re-applies, creating an unbounded direct-DNS window
  beyond the documented R-25 ~1.2 s link gap. The DNS mode and TUN-service relay target
  (loopback only) must be part of the lease/startup state and initial core build: when the
  lease says pool, the new core must start on the pool/fail-closed rule even if the engine
  forwarder target is not currently reachable. Likewise, `tun enable` needs the desired DNS
  mode/target in the enable request (not only a later `tun.configure`), otherwise turning
  `dns on` while TUN is off and then `tun on` creates an initial direct-DNS window. This is
  a required contract change to the proposal's apply mechanics.
- The TUN-service dead-route builder (`buildXrayRoutingFor(mode, dead)`) must keep the DNS
  rule on pool during an engine-down window; it must not regenerate DNS as direct as a side
  effect of the UDP dead-route swap.
- Resolver changes must keep the TUN pool rule and relay in place, cancel in-flight
  queries, close old upstream connections and serve SERVFAIL during the swap; no
  direct-DNS intermediate state.
- Selected exit changes/removal: the forwarder must tie its upstream connection(s) to the
  exit selected at query/dial time and invalidate them when the selected exit, policy
  version/usable set, or resolver changes. A long-lived HTTP/2 connection pinned to an old
  exit would otherwise keep using an exit the user no longer selected. The control layer
  must expose a resolver dial exception that bypasses the approved-destination filter and
  still uses the pool selector (pin/ranking/health), without mutating health/ranking/cooldown
  or replaying a query to another exit/resolver.

## 2. Design implications and recommended architecture

### 2.1 Engine/control-owned DNS forwarder (custom, not Xray `app/dns`)

Use a new internal package (e.g. `internal/dnsforwarder`) owned by the control/engine
process, not by the TUN helper and not by the pinned core's DNS app:

- Pinned Xray `app/dns` is an A/AAAA lookup client for the core's own routing/resolution
  (`QueryIP`, IP cache, EDNS padding, optional client IP/ECS, info-level query-name logs).
  It is not a general wire-format DNS forwarder: it does not preserve arbitrary qtypes,
  DNSSEC/OPT options, NXDOMAIN/NODATA authority data or client response semantics, and its
  logging/model would work against D21. Reusing it would narrow coverage and weaken the
  contract.
- The forwarder binds loopback UDP and TCP on the same ephemeral port, accepts only
  loopback sources, caps message size (65535 per RFC 8484), concurrency, rate and queue
  depth, and forwards raw DNS messages to the configured resolver:
  - DoH POST `/dns-query`, `Content-Type`/`Accept: application/dns-message`, HTTP/2
    (HTTP/1.1 tolerated only if the resolver negotiates it), TLS verification always on,
    `ServerName` = resolver host, no credentials/cookies/userinfo/query/fragment, no
    redirects (`ErrUseLastResponse`), strict 200 (or documented 2xx) plus media-type check,
    response body ≤ 65535, one attempt per query, no automatic retry/replay, no
    cross-resolver retry, no direct fallback.
  - **Single-attempt connection management:** use Go 1.27's
    `http.Transport.NewClientConn(ctx, "https", addr)` + `ClientConn.RoundTrip(req)` (or an
    equivalent no-retry implementation) rather than `http.Transport.RoundTrip` with HTTP/2
    enabled, because the latter's HTTP/2 retry loop can replay a POST. The dedicated
    `http.Transport` must have `Proxy: nil`, custom `DialContext` calling the pool
    resolver-dial exception with the literal IP or unresolved hostname (never local DNS),
    TLS verification, and no redirect-following; request bodies must be one-shot
    (`GetBody=nil`) with explicit `ContentLength`; explicit timeouts/contexts; the
    connection(s) are bound to the selected exit/resolver and invalidated on change; close
    connections on resolver/switch/exit changes; cancel in-flight queries on
    switch-off/stop/quit. A single connection failure returns SERVFAIL for that query; a
    later query may create a new connection.
  - DNS ID rewrite to 0, response validation (ID 0, QR, one matching question
    case-insensitively on name/type/class, full message parseable), restore client ID;
    synthesize SERVFAIL only when a valid client question exists and upstream fails; never
    cache malformed/mismatched/TC/SERVFAIL responses.
  - TCP inbound: 2-byte length framing, bounded message size, multiple messages per
    connection/pipelining with serialized writes, idle timeouts, half-close handling.
  - UDP inbound: honor EDNS0 UDP payload size (default 512) with a product cap; when the
    upstream response exceeds the limit, return a minimal truncated response with TC set
    and let the client retry TCP (runtime-proven). A 1232-byte safe cap (or min(client
    EDNS, configured cap)) avoids IP fragmentation on real links; the container proved
    an 1865-byte UDP response above a 1500 MTU still worked, but clamping is the safer
    product choice and must be pinned by tests.
  - No cache in the first release is the lower-risk recommendation (see §3, decision 11).
  - Logs/status contain only fixed reason tokens/counters; never qname, answer, resolver
    URL/IP, exit name/IP, or query history. Memory-only; no state/backup/lease query data.

The resolver-dial exception should live on the control/pool boundary (e.g. a dedicated
`DialResolver` method on the same selector/fence used by `DialPool`), bypassing only the
destination policy/approved filter, not exit selection/pin/health/policy fence semantics.
The engine itself (`engine.Dial`) keeps requiring an explicit exit; selection stays owned by
the pool package.

### 2.2 TUN-service relay and fixed redirect outbound

Because the current TUN helper fixes the outbound document per enable and has no in-place
outbound `redirect` edit (routing rules are replaceable live; Xray's Add/RemoveOutbound RPCs
exist but are not used by this helper and would add in-flight teardown/ordering scope):

1. When the TUN service creates a core, it also creates a loopback relay (UDP+TCP on an
   ephemeral loopback port) owned by the TUN service. The fixed Xray document always
   includes `rl-tun-dns-direct` (`freedom`) and `rl-tun-dns-relay` (`freedom` with
   `redirect` to that relay address). The relay has no resolver/policy knowledge, logs no
   query data, validates only loopback traffic, and enforces size/concurrency caps. It is
   the stable target that keeps `tun.configure` live swaps possible.
2. `tun enable` and `tun configure` accept validated optional DNS fields: mode (`direct`
   or `pool`) and a loopback relay target (engine forwarder host:port; validated loopback
   IP literal + nonzero port, never an arbitrary destination). Reject unknown/malformed
   fields; keep `DisallowUnknownFields`. The TUN service never receives the resolver URL,
   pool, exit, or destination policy. The relay forwards raw DNS UDP datagrams and TCP
   streams to that target; when target is missing/dead or mode is direct it drops/refuses
   rather than sending direct.
3. The fixed routing builder takes both `udpMode` and `dnsMode`; DNS/53 rule is always
   first and stays outside the UDP policy, selecting `rl-tun-dns-direct` or
   `rl-tun-dns-relay`. The dead-engine variant preserves the DNS mode (never switches to
   direct as a side effect). `ReplaceUDPRoute`/`ReplaceUDPDeadRoute` and the new DNS apply
   use one atomic rule-table replacement so a packet never observes a half-built table.
4. Lease records DNS mode and loopback target (loopback-only, no public status). On
   service restart/adopt, if the lease says pool, the new core starts with the pool rule
   and relay; a dead/stale target fails closed until the engine reconfigures. On fresh boot
   or `tun off`, lease behavior follows existing explicit-off semantics.
5. `tun.configure` can switch DNS mode and update the relay target without restarting the
   core. TUN service status exposes the applied DNS route/state via the private service
   socket; public `status.tun.dns` must stop being pinned to `direct` (see §3).

This adds a TUN-service loopback listener and raw relay code; the threat boundary is the
same local unauthenticated loopback model as the existing SOCKS/HTTP listeners, with
caps/rate limits and no destination/policy parsing. A Unix-socket option for the
engine-forwarder hop is stronger against other local processes but cannot be the Xray
redirect target (Xray freedom has no Unix-socket redirect); a first release can use
loopback IP literal for both hops with ephemeral ports and strict loopback validation, and
revisit a Unix socket for the relay→forwarder hop if desired (the TUN relay still needs a
loopback TCP/UDP listener for Xray). The proposal's decision 9 should record this tradeoff.

### 2.3 Config, resolver validation, CLI/status and compatibility

- Additive `contract.Config` fields `dns_via_pool` (bool, default false, emitted like
  `tun_enabled`) and `dns_resolver` (string, `omitempty`). Schema stays `2`; old files decode
  false/empty; backup/restore includes config only, never queries/cache. Import sanitizer
  already rejects root `dns`/`routing`/etc. (source `internal/imports/sanitize.go`), and no
  imported node may set these fields. **D21 scope:** D21 forbids persisted observed
  traffic/query names/answers/destinations; the resolver URL is explicit user config (like
  the user's approved/bypass lists), so it is stored in config and preserved in config
  backups, but never appears in status, tray, queries, logs, state, or lease. This is an
  explicit config exception, not a claim that the resolver URL is a traffic destination.
- Resolver URL validation: scheme exactly `https`; host is an IPv4 or bracketed IPv6
  literal **or** (if decision 2 opens it) a DNS hostname; optional port 1–65535, path
  allowed (must start `/`), no query/fragment/userinfo/credential; reject loopback,
  link-local, unspecified, multicast, IPv6 zone and malformed zones in product config;
  TLS verification always on, system roots only, no `InsecureSkipVerify`, no private CA
  install in the first release. Hostname mode connects via exit-side resolution and uses
  the hostname for TLS SNI/certificate verification; it must never call the local system
  resolver. Reject hostname mode if any supported exit protocol cannot carry unresolved
  domains (source says SOCKS5 adapter/sidecar/Xray-native preserve domains; runtime matrix
  still required). **D31 boundary:** D31 names a user-supplied **IP-literal DoH** resolver;
  the recommended baseline remains within D31, while allowing a hostname resolver is an
  explicit D31 revision if selected (decision 2).
- CLI: `routelatch dns status|on|off` plus `routelatch config set dns.resolver <url>`
  (and `config get` shows the explicit resolver; `dns status`/tray never shows the URL).
  `dns on` validates resolver and TUN helper capability before committing; missing/invalid
  resolver is a usage/invalid error, not a silent direct result. `dns off` always succeeds
  and restores phase-one direct DNS. Text operations stay in CLI (D28). Apply ordering:
  enable → start forwarder/verify → atomically configure TUN pool; failure leaves the
  previous path truthful with mismatch/error status, never a claimed pool. When TUN is off,
  store the wish, start no listener, report `actual=direct` and
  `dns_pool_requires_tun`; next `tun on` builds the core with the desired pool rule.
- Resolver change while on: validate first; keep TUN pool rule; swap upstream atomically
  with state `applying` (SERVFAIL during swap), cancel in-flight, close old connections,
  never a direct intermediate. Switch-off/TUN off/mode stopped/Quit: stop/cancel forwarder,
  swap rule direct (or remove path), clear in-memory state; if TUN disable cannot be
  confirmed, keep the forwarder alive and report uncertainty rather than breaking a still
  active pool path.
- Status: add authoritative top-level `status.dns` object:
  `desired` (direct|pool), `actual` (direct|pool|unavailable),
  `state` (off|applied|applying|mismatch|error), `resolver`
  (configured|missing|invalid), `since`, `last_error` (fixed token), `warnings` (fixed
  tokens). Revise `status.tun.dns` from the pinned `direct`-only enum to mirror
  `direct|pool|unavailable` (update `contracts.md §10.2`, `internal/control/ops_tun.go`
  normalizer and `tun_dns_direct` emission, tray/status types/tests, `doctor` wording and
  help). Do not normalize unknown actual values back to `direct`; unknown/mismatch must be
  visible. Proposed fixed warnings: `dns_pool_requires_tun`, `dns_pool_unavailable`,
  `dns_pool_unsupported`, `dns_resolver_missing`, `dns_resolver_invalid`,
  `dns_resolver_tls_invalid`, `dns_pool_unapproved_visible`, `dns_pool_all_direct`,
  `dns_pool_mode_mismatch`. Tray may show `DNS: Direct`, `DNS: Pool (DoH)`,
  `DNS: Pool unavailable` and a checkbox; never resolver URL/query/domain/exit. Text
  resolver changes stay in Terminal menu/CLI; one-click tray behavior stays consistent with
  D33/D28.
- Version skew: new engine + old TUN helper must detect lack of DNS configure support and
  return `dns_pool_unsupported` (never claim pool or silently use direct); old engine + new
  helper with a pool lease must fail closed rather than retarget/direct (document rollback
  steps: `tun off` or upgrade). `engine_external` requires TUN off, so the DNS switch has no
  capture path there; report `dns_pool_requires_tun`/unsupported rather than claiming pool.

### 2.4 Policy scope and mode interactions

- Recommended first-release policy: when the switch is on, **all plain DNS packets
  captured by TUN** go to the configured DoH resolver through the pool, independent of
  mode/`udp_mode`. In `targeted`, this reveals names of unapproved destinations to the
  resolver/exit and may change which CDN/IP is returned; warn
  `dns_pool_unapproved_visible`. `all-proxy` naturally matches. `all-direct` with switch on
  is technically valid (DNS pool while traffic direct) — allow only with the explicit
  warning `dns_pool_all_direct` (or refuse; user decision) and fail closed with SERVFAIL if
  no usable pool exit. `bypass` destinations are not a DNS exception; if users need that,
  it is a separate per-name policy feature. No approved-only policy in the first release
  (would couple DNS to rules, require policy-driven cache/refresh, and still exposes
  approved names to the exit).
- Exit selection uses the current pool selection (manual pin or auto ranking/health) and
  fails if no usable exit; one query = one resolver attempt, no cross-exit replay or
  fallback, no health/ranking/cooldown mutation from DNS queries. Do not bump
  `PolicyVersion` for DNS switch/resolver changes (existing non-DNS connections untouched);
  invalidate the forwarder's upstream connection/cache when selection/policy/resolver
  changes. A mode/rule change must not silently replay a query to another exit; final
  behavior for in-flight queries is cancel with SERVFAIL or finish on the same exit while
  future queries use the new selection.
- Policy options not chosen: approved-only split, mode-coupled DNS, FakeIP/domain
  synthesis (deferred until a separate design; it is the only option that preserves a
  domain for ECH/IP-only traffic but requires fake ranges, mapping lifetime, bypass/IP-rule
  interactions and a larger D21/caps review), browser/DoH interception (would be MITM;
  forbidden), system DNS rewrite (D15; see §4.1).

### 2.5 Cache, ECS and query transformations

Recommend **no forwarder cache in the first release**. The upstream resolver and the
client/application already cache where applicable; HTTP/2 connection reuse keeps the
incremental cost low in the local fixture (first query ~43–56 ms including exit/TLS/HTTP2
setup; later queries on the same connection were 1–43 ms; not an internet latency claim).
No cache gives a simpler, exact fail-closed story: a dead pool fails immediately with
SERVFAIL, with no stale answer window and no cache-flush/D13 complexity. Every cache adds
correctness obligations that this research did not runtime-test:

- cache key must include canonical qname/qtype/qclass, DO/CD bits and any EDNS options
  that affect answers; ID is rewritten per exchange;
- TTL decrement, HTTP `Age` subtraction (RFC 8484 §5.1), max TTL/negative TTL bounds,
  RFC 2308 NXDOMAIN/NODATA caching rules with SOA MINIMUM, no cache for TC/SERVFAIL/
  malformed/mismatched responses, bounded entries/memory/eviction, clear on switch-off/
  resolver change/TUN off/stopped/Quit and consider selected-exit changes;
- cache must be memory-only and absent from state/backup/lease (D21).

If the user wants cache as an optimization, make it a separate decision/acceptance slice
with those tests. For EDNS Client Subnet (RFC 7871), the first release should preserve the
client wire query (except ID) and document that any ECS option supplied by a client is
forwarded; the product must not add ECS/client-IP options (unlike Xray's own DNS client
`clientIP` feature). Stripping client-supplied ECS is a possible privacy enhancement but
requires a tested wire rewrite; keep it out of the first release unless explicitly
required.

## 3. Decisions requested (updated from the 2026-12-07 proposal)

The 12 open decisions from the 2026-12-07 proposal are updated by this research, and four
new decisions (13–16) were added to `docs/r16-i-1-dns-through-pool.md`; none is approved by
this document. Recommended choice in bold; "new" marks a decision not present in the
earlier proposal.

| # | Decision | Recommendation and research basis |
| --- | --- | --- |
| 1 | Capture scope: all TUN-captured queries vs approved-only vs mode-coupled | **All captured queries**, independent switch, with `dns_pool_unapproved_visible` warning in targeted. Approved-only still leaks names to the exit and couples DNS to rules. If the user's main environment uses systemd-resolved, note decision 13 before approving this scope. |
| 2 | Resolver identity/bootstrap | **IP-literal DoH URL, no built-in default** as the safe first release and baseline within D31; optionally also allow **DNS hostname via exit-side resolution** (never local DNS) if the user wants named resolvers now — **requires an explicit D31 revision if selected**. Hostname mode needs per-protocol acceptance (SOCKS5 fixture proved; source says domains stay unresolved for SOCKS5/sidecar/Xray-native). No hostname-with-local-DNS fallback. |
| 3 | Opt-in surface | **`routelatch dns on|off|status` + `config set dns.resolver`; tray thin status + one-click toggle; text resolver edits in CLI/Terminal menu.** `dns on` without TUN stores the wish with warning; no listener. |
| 4 | Fallback policy | **Fail closed with SERVFAIL while the forwarder is alive; engine-crash/forwarder-dead leaves the TUN pool rule in place (timeout/connection failure, status warning); never direct.** One attempt/query, no cross-resolver/exit retry, no serve-stale. |
| 5 | `all-direct` + switch on | **Allow with explicit `dns_pool_all_direct` warning**, requires usable pool; fail closed if none. |
| 6 | Per-app scope | **Host-wide TUN capture only**; per-app/per-UID is out of scope (D68). |
| 7 | Apply mechanics | **Enable/config live DNS mode via a TUN-service loopback relay + atomic rule swap; include DNS mode/target in `tun enable` and persist in lease so restarts/`tun on` start fail-closed without a direct window.** Earlier "point `tun.configure` at the forwarder directly" is not implementable with the current fixed-document helper because freedom redirect is static; we do not choose outbound remove/re-add here. |
| 8 | Engine DNS-egress exception | **Approve engine/control-owned resolver dial exception using the current pool selector, bypassing only the approved-destination filter; no health mutation, no replay.** Required for truthful `targeted`/`all-direct`. |
| 9 | Local listener protection | **Loopback UDP+TCP ephemeral forwarder and TUN-service loopback relay, loopback-only validation, size/concurrency/rate caps, ephemeral ports, no logging/query parsing in relay; optional Unix-socket relay→forwarder hop later.** Stronger Unix-only design cannot be the Xray redirect target. |
| 10 | Status shape | **New `status.dns` authoritative object; revise `status.tun.dns` enum/normalizer/tray/doctor to mirror actual `direct|pool|unavailable`; fixed warnings only; never URL/query/exit.** |
| 11 | Cache | **No forwarder cache in the first release** (SERVFAIL fail-closed, lower risk); revisit bounded TTL cache with RFC 8484/2308 + EDNS/ECS tests if latency requires it. |
| 12 | PolicyVersion | **No PolicyVersion bump for DNS switch/resolver config**; close/cancel only DNS upstream/in-flight queries, invalidate upstream connections on selection/exit changes; existing non-DNS connections untouched. |
| 13 | **New:** systemd-resolved/desktop coverage | **Keep D15/D29 unchanged for this milestone** (report honest limitation; source-faithful simulation showed IPv4 UDP direct bypass, IPv6 UDP recapture and TCP failure for per-link DNS on this environment), **or** authorize a separate D15/D29 revision to integrate with resolved (e.g. per-link `~.` route to a TUN DNS address with preflight/revert, split-DNS preserved, needs systemd/DBus/polkit tests and crash-recovery design). Do not silently change system DNS. |
| 14 | **New:** resolver hostname mode and DoT/DoQ | **DoH only first; IP literal default (D31); hostname via exit only with per-exit acceptance and a D31 revision if selected (or defer); DoT later; DoQ/plain DNS/TCP not in the first release.** |
| 15 | **New:** UDP response cap and ECS | **Honor client EDNS up to a safe cap (e.g. min(client, 1232)) and return TC on overflow; preserve query wire options, add no ECS, document client-supplied ECS forwarding.** |
| 16 | **New:** single-attempt DoH transport | **Use a no-retry single-connection API (Go 1.27 `http.Transport.NewClientConn` + `ClientConn.RoundTrip` with `Proxy:nil`, custom dial, one-shot body) or an equivalent verified mechanism; test GOAWAY/REFUSED_STREAM failure injection; do not rely on HTTP/1 `isReplayable` or stock HTTP/2 `Transport.RoundTrip`.** |

## 4. Options evaluated beyond the baseline D15/D31 boundary

### 4.1 systemd-resolved integration (needs D15/D29 decision)

- **Keep direct / status quo:** no system DNS change. In source-faithful simulation on
  this environment, resolved per-link IPv4 UDP bypassed TUN directly, IPv6 UDP was
  recaptured and TCP failed; apps using the stub are therefore not uniformly covered. This
  is source plus socket-simulation evidence, not a live resolved daemon. Honest but weak
  real-world coverage.
- **Integrate with resolved while TUN is active:** use the same mechanism pinned Xray
  implements for `autoSystemDnsToGateway` (`proxy/tun/tun_linux.go`):
  `resolvectl dns rl-tun0 <TUN gateway/next address>` + `resolvectl domain rl-tun0 ~.` +
  `default-route true` (preflight verifies the TUN DNS path and routes). Apps keep querying
  127.0.0.53; resolved routes default queries to the TUN interface's DNS address where the
  TUN DNS rule sends them to the pool forwarder; per-link route-only domains (split DNS)
  can remain on their links; revert on disable. This changes system resolver configuration
  while active, needs systemd-resolved/Polkit permissions, a safe crash-recovery story
  (link removal/kill leaves resolved per-link config removed, but must be tested),
  captive-portal compatibility and explicit opt-in. It would give the strongest coverage
  for normal desktop apps, at the cost of revising D15/D29 and adding root/user-service
  interactions. Xray's code has preflight and rollback logic but RouteLatch has not tested
  it; this is a separate milestone/decision.
- **Capture only global scope:** no code change can make per-link pinned DNS enter TUN;
  changing routes for LAN DNS or editing `/etc/resolv.conf` breaks split DNS / local
  resolver behavior and violates the current boundary.

### 4.2 Other transports/coverage

- DoH GET: RFC 8484 requires servers to support GET and POST; POST avoids putting the
  query in URLs/logs and is the test path. No need for GET in the first release.
- DoT: feasible with custom client (runtime prototype), adds a second TLS parser and
  connection policy; defer.
- DoQ: requires UDP/QUIC, pinned Xray only has `quic+local` (no dispatcher), and D31
  excluded it; defer/reject.
- Plain DNS-over-TCP/53 through the exit: runtime evidence from 2026-11-27 shows the exit
  sees plaintext qname; reject as privacy default (diagnostic only if ever needed).
- UDP/53 through SOCKS UDP: couples DNS to `udp_mode` and exit UDP capability, leaks
  plaintext to exit, breaks the DNS/53 direct exception; reject.
- FakeIP/DNS synthesis: only way to preserve domain identity for ECH/IP-only traffic
  beyond sniffing, but requires fake IPv4/IPv6 ranges, mapping lifetime, bypass/IP/CIDR
  rule interactions, non-TUN paths, D21/caps review; defer (not reject forever).
- Failover across exits/resolver: not implemented; one bound attempt preserves
  no-query-replay and privacy semantics. `udp_failover` must not turn into DNS replay.

## 5. Implementation map and test plan (for a later approved milestone)

**Contract and data model**
- `internal/contract/state.go`: additive `DNSViaPool`, `DNSResolver` on `Config`; schema 2;
  decode/backup/restore tests.
- `internal/contract/tun.go`: DNS mode/route types, status/warning tokens, optional
  `TunDNSView` private state, capability versioning; revise `TunDNSMode`/`TunStatus` and
  normalizer contract in `docs/contracts.md §10.2/§10.5`.
- `internal/contract`/control resolver parser/validator; fixed reason taxonomy; no
  resolver URL/IP in public status; D21 tests.

**TUN service**
- `internal/tun/xrayconfig.go`: fixed direct+redirect DNS outbounds, routing builder taking
  UDP and DNS modes, dead-route preserving DNS mode; tests for every UDP mode × DNS mode ×
  dead/alive.
- `internal/tun/control.go`: `enable`/`configure` DNS fields, loopback-only target
  validation, capability advertisement/rejection, `DisallowUnknownFields`; test invalid
  fields/version skew.
- New loopback relay (UDP+TCP) in TUN service; caps/limits/no-log; tests with local
  fixtures and dead target.
- `internal/tun/route.go`/`core.go`: atomic DNS+UDP apply, rollback/error states; existing
  `UDPFlushBound`/UDP semantics unchanged.
- `internal/tun/lease.go`/`service.go`: persist DNS mode/loopback target, adopt/restart
  fail-closed, core initial build; tests for service restart while pool desired and engine
  absent/alive.
- `internal/control/ops_tun.go`/`ops_status.go`/`service.go`: start/stop forwarder, status
  normalization (no hiding failures), warnings, doctor/help/tray text; `tun_dns_direct` only
  when actual direct; reconciling `dns_pool_requires_tun`/`dns_pool_unsupported`.

**Engine/control DNS forwarder**
- New `internal/dnsforwarder` (or similar) with injected resolver-dial callback; tests for
  resolver validation, single-attempt transport (Go 1.27 `Transport.NewClientConn` +
  `ClientConn.RoundTrip`, Proxy nil, no redirect, media/status/size, TLS/IP SAN/no SNI/SNI,
  GOAWAY/REFUSED_STREAM failure injection showing one attempt), ID rewrite/restore,
  question validation, EDNS cap/TC, TCP framing, concurrency/caps/timeout, no cache,
  fixed-token logs.
- Pool/control: resolver dial exception with policy fence/selection/pin, no health
  mutation, no cross-exit replay; selected-exit/resolver invalidation; mode/rule change
  behavior; D13 cancellation tests.
- Lifecycle wiring: `dns on/off/status`, config set/get, apply ordering, failure rollback,
  TUN off/stopped/Quit, engine crash/adopt, resolver change applying/SERVFAIL, external
  engine/TUN interaction; D21 canary across logs/state/backup/status/tray/lease.
- CLI/help/menu/tray/status tests; config schema decode/upgrade/downgrade tests; import
  sanitizer tests remain.

**Runtime acceptance (separate gated work after implementation)**
1. Local container checklist mirroring this harness: direct control; pool DoH A/AAAA
   UDP/TCP IPv4/IPv6 destinations and upstreams; DoH hostname only if approved; dead exit/
   forwarder/TUN-service restart/engine crash; resolver change; mode changes; selected-exit
   change; invalid SAN; ECS none; D21 scan; `/etc/resolv.conf` hash unchanged.
2. Local fixture exits for each supported transport/protocol (VLESS/Trojan/VMess/SS/
   SOCKS5/hysteria2 where feasible) carrying DoH and hostname tunnels; local fake DoH
   server logs only resolver IP/TLS metadata.
3. Real public resolver and real pool exit sample only with explicit user authorization
   (small fixed query set/canaries, no private credentials in reports); verify public
   resolver IP-SAN certificates, ECS/retention expectations, IPv6 exit reachability, and
   whether exits allow TCP/443 to the resolver.
4. Real systemd-resolved host test only if decision 13 opens system DNS integration;
   otherwise document unsupported desktop coverage explicitly.

## 6. Source locators

**RouteLatch (baseline `808fed4`)**
- `internal/tun/xrayconfig.go:1-170` — fixed document, `buildXrayRoutingFor`, DNS/53
  direct freedom rule, `autoOutboundsInterface=auto`, `autoSystemDnsToGateway=false`,
  `log none`; no DNS app.
- `internal/tun/control.go:1-150` — private control request/response, peer UID check,
  `DisallowUnknownFields`, `configure`/`enable`/`dns_hints`.
- `internal/tun/core.go:129-201` — atomic router replace via
  `AddRule(..., shouldAppend=false)`; fresh core per enable; `ReplaceUDPDeadRoute`.
- `internal/tun/route.go:80-280` — live configure/flush/rollback guarantees.
- `internal/tun/service.go:260-560` — enable/disable core lifecycle, `adopt` rebuild from
  lease, no in-process core restart (R-4).
- `internal/tun/lease.go:1-180` — persisted lease fields and restart semantics.
- `internal/control/ops_tun.go:25-230, 780-1010` — status normalization pins
  `DNS=direct`, `tunWarnings` always emits `tun_dns_direct` when on, enable/tun sync
  ordering, helper failure classification.
- `internal/control/ops_status.go:90-120, 180-210, 480-530, 609-815` — status/config/doctor
  surfaces; `config set` keys/notices.
- `internal/control/service.go:520-710, 1249-1388` — engine/pool wiring, `fencedPool`,
  policy fence/revalidation, listener/TUN startup ordering; `egress` bypass.
- `internal/pool/dialer.go:60-130`, `internal/pool/select_exit.go:1-100` — one-exit
  selection/dial, no automatic failover; selector shared.
- `internal/engine/dial.go:100-180`, `internal/engine/socks.go:45-190, 316-328` — explicit
  exit dial/forced tag; SOCKS5 domain ATYP 0x03 unresolved; sidecar handoff.
- `internal/engine/config.go`, `internal/singbox/config.go:1-80` — generated core/sidecar
  docs have no DNS/routing; `internal/egress/egress.go:1-120` binds engine non-loopback
  dials to physical interface while TUN active.
- `internal/contract/state.go:17-90`, `internal/contract/tun.go:30-290`,
  `internal/contract/router.go`, `internal/contract/pool.go:98-160` — additive config,
  pinned DNS/status/warning types, router/pool contracts.
- `internal/tun/setup/setup.go:640-710` — helper runs as invoking UID (not root), only
  `CAP_NET_ADMIN`, socket `0600`/UID check.
- `internal/imports/sanitize.go:80-95` — root `dns`/`routing`/`api`/`env` etc. dropped on
  import.
- `spike/tun/R16-I-DNS-RESEARCH.md`, `spike/tun/evidence/r16i-2026-11-27/` — prior
  transport/fail-closed research; `docs/r16-i-1-dns-through-pool.md` revised design.

**Pinned Xray (`v1.260327.1-0.20261109052709-676eaf66f8f0`)**
- `proxy/tun/handler.go:130-158` — auto outbound interface controller skips loopback;
  `proxy/freedom/freedom.go:302-312` — `DestinationOverride` applies to TCP and UDP;
  `proxy/tun/README.md` — loopback stays unbound; `autoSystemDnsToGateway` notes.
- `infra/conf/freedom.go:20-30, 160-190` — `redirect` setting builds `DestinationOverride`.
- `core/xray.go:126`, `app/proxyman/command/command.go:165-190` — outbound Add/Remove/Alter
  RPCs exist; the current TUN helper does not use them, and the research chooses route-table
  swap through a TUN relay rather than live outbound replacement.
- `proxy/tun/tun_linux.go:100-220` — `ConfigureSystemDNS`/preflight/rollback via
  `resolvectl` (source for the beyond-D15 option).
- `app/dns/nameserver.go:48-80`, `app/dns/nameserver_doh.go:40-110, 130-140, 220-240`,
  `app/dns/dnscommon.go:187+`, `app/dns/cache_controller.go` — DoH/DNS schemes, query-name
  info logs, IP-only response/cache model, no general wire forwarder.
- `app/dns/nameserver_tcp.go`, `app/dns/nameserver_quic.go` — TCP remote vs `quic+local`
  only; no DoT scheme.

**Go 1.27.4**
- `src/net/http/transport.go:48, 503-530, 844-895` — default proxy from env; HTTP/1 retry
  rules; `src/net/http/request.go:1561-1575` — HTTP/1 `isReplayable` (not used by HTTP/2
  retry); `src/net/http/client.go:65-79` — default redirect policy.
- `src/net/http/internal/http2/transport.go:416-445, 501-544` — HTTP/2 `RoundTripOpt`
  retries up to 7 times and `shouldRetryRequest` replays via `GetBody` for
  unusable/GOAWAY/REFUSED_STREAM errors; `x/net/http2` v0.62
  `transport_common.go:336-390` has the same behavior.
- `src/net/http/clientconn.go:113-219` (NewClientConn), `:254-271` — single connection
  `ClientConn.RoundTrip` delegates directly to the connection without the transport's retry
  loop; prototype uses this for one-attempt DoH.
- `src/crypto/tls/handshake_client.go:46, 78, 415, 1305-1320` — ServerName verification and
  SNI omission for IP literals.

**Standards**
- RFC 8484 (DoH): §4.1 ID 0 SHOULD, POST/GET; §4.2.1 any valid DNS RCODE on 2xx, non-2xx
  error semantics; §5.1 cache/Age interaction; §5.2 HTTP/2; §6 max message 65535 and
  EDNS UDP-size ignored by DoH server; §8 privacy/cookies/correlation; §10 bootstrap
  strategies and OCSP/DNS deadlock warning.
- RFC 7871 (ECS): privacy note/default off; forwarding resolver source-prefix rules.
- RFC 2308 (negative caching): NXDOMAIN/NODATA cache keys and SOA MINIMUM TTL.
- RFC 7858/9250 (DoT/DoQ) and RFC 6891 (EDNS0) as referenced by earlier research.

**systemd-resolved (`v261`, tag commit `de9dbc37ad4aa637e200ac02a0545095997055df`)**
- `src/resolve/resolved-dns-scope.c:486-498` — `dns_scope_socket()` sets interface binding
  (`IP_UNICAST_IF`/`IPV6_UNICAST_IF`) for per-link DNS servers (`ifindex` set, non-local
  destination; local-host exception).
- `src/resolve/resolved-dns-scope.c:528-556` — for non-TFO path temporarily calls
  `socket_bind_to_ifindex(fd, ifindex)` around `connect()`, then unbinds with
  `socket_bind_to_ifindex(fd, 0)`.
- `src/basic/socket-util.c:1416-1424` — `socket_bind_to_ifindex()` uses `SO_BINDTOIFINDEX`
  for positive ifindex and `SO_BINDTODEVICE NULL/0` to drop binding.
- `src/basic/socket-util.c:1520-1540` — `socket_set_unicast_if()` uses network byte order
  `htobe32(ifindex)` for both IPv4/IPv6.
- Source URLs/tag/commit/excerpts: `evidence/r16i2-2026-12-19/systemd-v261-source-excerpts.txt`.
- Simulation `spike/tun/r16i2/probe.py --unicast-if/--bind-ifindex` implements the source
  sequence (including unbind after connect); result in `11-coverage-boundaries.txt`.
  Exact simulation showed IPv4 UDP direct bypass, IPv6 UDP recaptured via DoH, and TCP reset;
  no live systemd-resolved daemon was run.

## 7. Evidence index (`spike/tun/evidence/r16i2-2026-12-19/`)

| File | Contents |
| --- | --- |
| `00-versions.txt` | Host/container kernel, OS, Xray version + pinned module build provenance + binary sha256, local image digest, iproute2 versions. |
| `01-setup.txt` | Docker `--internal` network inspection; peer fixtures: SOCKS5, DoH 8443, wrong-cert DoH 8444, GOAWAY DoH 8445, DoT 853, direct dnsmasq 203.0.113.53/2001:db8::53/172.31.77.20, decoy B; container routes/resolv. |
| `02-client-setup.txt` | Client routes, loopback-only resolv.conf baseline hash, routes, test CA install, decoy A listener. |
| `02-direct-control.txt` | Phase-one direct UDP/TCP A/AAAA v4/v6, direct resolver hits, no forwarder listener, no DoH queries. |
| `03-doh-pool.txt` | DoH via SOCKS exit: UDP/TCP, A/AAAA, IPv4/IPv6 DNS destinations, HTTP/2/TLS, exit TLS-only, direct hits 0, resolv hash unchanged. |
| `04-doh-ipv6-upstream.txt` | IPv6 resolver upstream, SOCKS ATYP 4, direct hits 0. |
| `05-hostname-bootstrap.txt` | Hostname unresolved locally before TUN with loopback-only resolv.conf; exit ATYP 3 resolution, SNI present, DoH success, direct hits 0. |
| `06-dot-pool.txt` | DoT prototype ALPN `dot`, TLS 1.3, A/AAAA, direct hits 0 (prototype did not assert client ALPN). |
| `07-behavior-matrix.txt` | NXDOMAIN/NODATA, TC, large/medium EDNS truncation+TCP retry, wrong ID/question, badonce, redirect, media type, HTTP 500, timeout, short query, same-ID concurrency, DoH requests, direct hits 0 (including medium). |
| `07b-doh-goaway.txt` | HTTP/2 GOAWAY-before-response failure injection: SERVFAIL, `goaway_connections=1`, direct_hits=0. |
| `08-tls-negative.txt` | Wrong IP SAN: SERVFAIL, 0 HTTP queries, 0 direct. |
| `09-dead-pool.txt` | Dead exit SERVFAIL/direct 0/recovery; dead forwarder timeout/TCP failure/direct 0; same-port recovery. |
| `10-proxy-env.txt` | Safe `Proxy:nil` ignores env (decoys 0); env-proxy transport dials exit-side decoy CONNECT and fails. |
| `11-coverage-boundaries.txt` | Ordinary capture → DoH; source-faithful resolved-style IPv4 UDP direct bypass; IPv6 UDP captured via DoH; TCP reset (no direct hit); connected-subnet LAN resolver direct bypass; container routes/resolv hash unchanged. |
| `12-d21-and-resolv.txt` | D21 canary matches 0 on product-like A surfaces; fixed-token forwarder log; resolv hash/baseline. |
| `13-repro.txt` | Fixture positions and generated TUN configs. |
| `14-forwarder-log.txt`, `15-forwarder-badtls-log.txt` | Full fixed-token forwarder logs. |
| `systemd-v261-source-excerpts.txt` | Pinned systemd v261 commit/URLs and relevant source excerpts for per-link DNS pinning. |
| `99-final-cleanup.txt` | Host live TUN pre-existing/unchanged; zero test containers/networks/workdirs left. |

## 8. Closing limits

This session changed no product behavior. The main uncertainties that remain for an
implementation decision are product choices, not transport feasibility: whether to cover
systemd-resolved (requires revising D15/D29; exact simulation shows mixed bypass/failure),
whether resolver hostnames are allowed via exit-side resolution (a D31 revision if
selected), whether a forwarder cache is worth its TTL/EDNS/negative-cache complexity, and
whether the first release accepts the documented capture boundary. Real public resolver/exit
behavior and actual resolved daemon runtime remain gated tests, as do the product TUN relay
and live DNS `tun.configure` path. DoT client-side ALPN enforcement and broader TLS tests
also remain future work.
