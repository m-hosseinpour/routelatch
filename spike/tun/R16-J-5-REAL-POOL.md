# R16-J-5 — real-pool UDP sample (D42 boundary)

**Date:** 2026-11-30
**Repository/revision:** RouteLatch `41d172d` (`main`) plus this unit's evidence-only
additions. No product code was changed.
**Scope:** the small, real-pool UDP sample authorized by D42 and bounded by
`docs/contracts.md` §11.5 / §11.9 row 13. The sample used a read-only snapshot of
the user's paid subscription; no live service, listener, setting, host route, DNS
or firewall was modified.
**Verdict:** the sample ran entirely inside the D42 caps, but **no sampled exit
carried a datagram**. Ten real exits received 30 synthetic STUN datagrams; none
returned a response. The same client/listener carried a control datagram on the
product's direct path, and the J-4 local matrix already proved the UDP transports
against local fixtures, so the negative result is evidence of an exit/provider-side
UDP gap (or silent loss), not of a product-path failure. **Real-exit UDP coverage is
not demonstrated by this snapshot; A18 remains unaccepted.**

## 1. Environment and method

| Item | Observed |
| --- | --- |
| Go / core / sidecar | go1.27.4, pinned Xray `v26.11.9` via the overlay wrapper, sing-box 1.14.4 |
| Product build | dev build from `41d172d`, headless, own `--data-dir`, loopback `127.0.0.1:18617/18618`, TUN off, `udp_mode=on-block` |
| Live state | copied read-only into a mode-0600 data dir; the copy was deleted after aggregation |
| Policy | `all-proxy` + one manual exit pin at a time (the product's normal selection) |
| Data path | product SOCKS5 listener with UDP ASSOCIATE → frontend → router → pool → engine → exit. No private harness bypassed the product |
| Probe | 3 IPv4 public STUN binding requests per exit (3 distinct public endpoints; one on UDP/443), 2 s deadline each, sequential (concurrency 1 ≤ 2) |
| Exit count | 10 (E01..E10), distinct servers; protocol/transport mix below |

The exit index is the only identifier recorded. Addresses, hostnames, ports,
credentials, UUIDs, links, display names and source labels were never written to
this evidence.

## 2. Results

### Per exit

| exit | protocol | transport | security | datagrams | carried | RTT | classification |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E01 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E02 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E03 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E04 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E05 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E06 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E07 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E08 | trojan | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E09 | vless | ws | tls | 3 | no | — | ambiguous timeout / silent loss |
| E10 | vless | ws | tls | 3 | no | — | ambiguous timeout / silent loss |

### Per protocol

| protocol | exits | datagrams | carried | latency range |
| --- | --- | --- | --- | --- |
| trojan | 8 | 24 | 0 | none (all 2 s deadlines expired) |
| vless | 2 | 6 | 0 | none (all 2 s deadlines expired) |
| **total** | **10** | **30** | **0** | — |

The pool actually had 176 records / 154 usable; all usable records belonged to one
source. The usable transport was `ws+tls` for both protocols. The second source
had no usable exit: its only hysteria2 record was cooling, and its other records
were unsupported.

### Control (not an exit)

After the exit samples, targeted mode with no matching rule sent one datagram via
the same SOCKS5 listener to the contracted direct/unapproved path: **carried,
96.4 ms**, warning `udp_unapproved_direct`, counters unchanged. This isolates the
negative result to the exit path: the client, UDP ASSOCIATE relay, header parsing
and response path work.

## 3. Classifier and accounting

- Every sampled flow was accepted without a typed refusal. No `blocked_pool`,
  `blocked_capability`, `blocked_payload`, `blocked_direct_rejected` or
  `blocked_frag` counter changed, and no `udp_blocked` warning appeared. Under
  R-32 an accepted flow with no response is indistinguishable from ordinary UDP
  loss; it is not `blocked_capability`, not `exit_unreachable`, and not a policy
  fallback.
- The all-proxy samples produced no `udp_unapproved_direct` warning, so the router
  did take the pool path rather than a direct path.
- **No Healthy/ProofConfirmed claim:** `connections.proofs` stayed
  `accepted=0 confirmed=0`; pool counts stayed 1 healthy / 153 unknown / 3 cooling.
- **No TCP health/ranking/cooldown change from the UDP sample:** the isolated app
  ran its normal startup TCP probe rotation once at 02:44:04Z (100 rows), before
  the sample window 02:45:00Z–02:46:36Z. No health row was updated later, and the
  sampled exits kept `samples=0`. The rotation is a normal consequence of starting
  the product, not UDP usage evidence.
- **Capability cache:** no entry was created because no explicit refusal was
  observed. The cache is in-memory only and is not persisted.
- **on-fallback vs on-block:** the on-fallback branch was not exercised. With only
  silent timeouts there is no typed limitation to fall back on, so on-fallback
  would also keep the pool flow and time out rather than go direct. No silent
  fallback was observed.

## 4. What this does and does not show

Shown: the isolated product path (SOCKS UDP ASSOCIATE → frontend → router → pool →
selected real exit → engine transport) accepted and attempted the datagrams, the
control path carried a reply, and the accounting stayed clean.

Not shown: that any real exit carried UDP end-to-end, that the provider's servers
enable UDP relay, that hysteria2/QUIC, SOCKS5-exit, raw transports, xhttp, IPv6 or
real UDP/443 work. UDP/443 was attempted (third endpoint on every exit) and did not
carry. The pool has only one usable source, so this sample cannot distinguish a
provider-wide UDP block from a per-exit setting; no provider configuration was
read or changed.

## 5. Limits and not-sampled

- Cap reached at 10 exits; the remaining 144 usable exits were not sampled.
- The single hysteria2 record was cooling, so pinning it is refused by contract;
  real hysteria2/QUIC remains unsampled.
- SOCKS5 exits are absent from this pool snapshot.
- Raw transports exist only on unsupported/cooling records; xhttp is the documented
  gap and is unsupported/cooling here.
- IPv6 was not sampled (the sample used IPv4 public endpoints and the cap was
  spent); no IPv4→IPv6 switch was attempted.
- No `on-fallback` fallback event, no explicit SOCKS5 refusal, and no capability
  cache entry could be produced within the caps.

## 6. Defect status

No product defect was evidenced. The product accepted the flows and wrote the
datagrams without fabricating success; it did not claim `ProofConfirmed`, did not
change TCP health, and did not fall back silently. The negative result is
consistent with exits that do not relay UDP. Code was left unchanged; the only
changes in this unit are the evidence files under
`spike/tun/evidence/r16j5-2026-11-30/` and the plan/contract status notes.

A future sample that must prove real-exit carry needs an exit known to enable UDP
(and, for hysteria2, a non-cooling record), under a new authorized D42 window.
A18/J-6 must not treat this snapshot as real-exit UDP coverage.

## 7. Checks and cleanup

`gofmt -l` clean, `go build ./...`, `go vet ./...` and `go test -count=1 ./...`
all pass (overlay build; see `03-non-sample-checks.txt`). The isolated instance was
stopped, the copied state/config, scripts, mapping, targets and logs were deleted,
and no listener or process from this unit remains. The live service was not touched.
