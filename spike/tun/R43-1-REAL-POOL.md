# R43-1 — real-pool UDP sample with three probe classes

**Date:** 2026-12-06
**Repository/revision:** RouteLatch `af029e1` (code equals v1.21.2, `28f8e94`);
this unit adds evidence and documentation only. No product code changed.
**Binary:** `/usr/bin/routelatch` v1.21.2 (commit `28f8e94`).
**Authorization:** user, 2026-12-06 — R43-1 full run under the documented caps,
with a bounded D42 amendment approving the probe set (STUN binding, one QUIC
Initial/real handshake to a public H3 endpoint, one UDP echo/echo-like) and the
isolated read-only use of the stored public pool. The original amendment said
**at most 3 datagrams per exit**. A QUIC handshake emits several datagrams, so
after the run the user accepted that deviation retroactively (2026-12-06): the
cap is now **at most 3 probe attempts per exit**, and a QUIC handshake may emit
multiple datagrams (8 observed for E09; the other handshakes' datagram counts
were not recorded). The standing `docs/contracts.md §11.5` sample rule of "at
most 3 synthetic datagrams" is unchanged; this was a scoped, one-off
authorized exception, not a new general cap.
**Verdict:** under the amended cap (3 probe attempts per exit) the run did not
exceed the attempt budget. Ten real exits received one TCP control and 30 UDP
probe classes (10 STUN, 10 NTP echo-like, 10 QUIC H3). TCP carried on all ten.
**No exit carried a STUN or NTP datagram**, and nine QUIC attempts timed out;
the tenth (VLESS Vision) was refused by the product's documented Vision/443
static gap. The direct controls carried the same STUN and NTP datagrams. This
sample evidences exit/provider-side UDP block or silent loss on these exits;
it does not evidence a product-path defect. Provider/exit-side block or a
silent core UDP send failure remains possible: the direct control uses the
frontend direct socket, so a silent engine/core UDP send failure is not
excluded. **Real-exit UDP coverage remains unproven; no cell is upgraded.**
**(Superseded — see the 2026-12-06 post-review note below.)**

> **Superseded (2026-12-06, post-review).** This sample ran on the v1.21.2
> build (`28f8e94`), which contains `6c03aad`. That build's frontend started
> the pool reply reader only for the direct route, so pooled UDP replies were
> dropped before they reached the client. The 0/10 STUN/NTP/QUIC result is
> therefore **invalid as evidence of a provider/exit UDP block**, and it does
> not show the absence of a product-path defect. The raw observations below are
> preserved unchanged. J-5 (2026-11-30, pre-`6c03aad`) remains a separate valid
> negative sample; real-exit UDP remains unproven and no exit cell is
> `runtime-proven`. The reply-relay defect is fixed in the R43-2 batch.

## 1. Material deviation from the brief

The brief said the live instance was inactive and must stay inactive. It was
already active before this unit started: supervisor pid 4458, headless pid
4489 and tray pid 4821; loopback listeners 8317/8318 open; `rl-tun0` UP with
TUN `state=on` (since 10:19:58 +03:30), `udp_mode=on-block`; live status 166
records / 70 healthy / 89 unknown / 7 cooling (usable 159), not the brief's
77/88/1 snapshot. The live state file was being written by the live instance.

This unit did not start, stop, restart, reconfigure or write the live
instance or its data. It used read-only live queries, a read-only copy of
config/state and its own data directory. The deviation is recorded rather
than hidden: the requested "live service still inactive" check was impossible
because the premise was false; the equivalent and stronger check used here is
**live state unchanged**.

## 2. Isolation

- Own data dir (mode 0700, files 0600) under `/tmp/opencode`, own
  `config.json`, `state.json`, log, run dir and socket; loopback
  127.0.0.1:18317/18318; TUN disabled in the copy; `udp_mode=on-block`;
  `probes.targets` emptied; no supervisor and no tray.
- A second instance with `tun_enabled=false` normally reconciles an unwanted
  TUN. The product's peer guard instead logged
  `tun.peer_coverage: TUN coverage belongs to another live listener; it was
  left running` and activated its own `tun.bypass` on the physical interface.
- Empirical check: a TCP exit dial from the isolated engine had a source
  address on the physical interface, not the TUN's `198.18.0.1`. That shows
  the one TCP probe did not use the live TUN; no source-address capture was
  taken for the direct UDP controls, so the same is not proven for them.
- Before/after: route-table, ip-rule, proxy-env hashes and `/etc/resolv.conf`
  mtime unchanged; live pids, listeners, TUN state and TUN `since` unchanged.
  Only the live `state.json` mtime advanced, from the live instance's own
  activity. These are values recorded while the run was active; an independent
  post-run re-check is `evidence/r43-1-2026-12-06/04-postrun-state-check-2026-12-06.txt`
  (captured after the run, not during it).

## 3. Method and exit selection

- Mode `all-proxy`, one manual `pool select` pin at a time, no `on-fallback`.
- Each exit: one TCP CONNECT control, then one STUN binding request, one NTP
  echo-like request and one QUIC H3 handshake attempt through the product's
  loopback SOCKS5 UDP ASSOCIATE path, 2 s deadline, sequential (concurrency 1
  ≤ 2).
- Direct control: explicit `all-direct` mode through the same listener with
  the same datagrams.
- 10 exits, distinct servers, IPv4: 7 Trojan `ws+tls`, 2 VLESS `ws+tls`, 1
  VLESS `raw+tls` (Vision flow). No usable IPv6 literal record existed; the
  single hysteria2 record was cooling (no non-cooling hysteria2 sample); there
  was no SOCKS5 exit. Shadowsocks/VMess were skipped (R43-2 not done); XHTTP
  was skipped (documented gap and only cooling/unsupported records).

## 4. Results

| exit | protocol | transport | security | TCP | STUN | NTP echo-like | QUIC |
| --- | --- | --- | --- | --- | --- | --- | --- |
| E01 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E02 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E03 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E04 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E05 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E06 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E07 | vless | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E08 | vless | ws | tls | carried | ambiguous | ambiguous | ambiguous |
| E09 | vless | raw | tls | carried | ambiguous | ambiguous | refused¹ |
| E10 | trojan | ws | tls | carried | ambiguous | ambiguous | ambiguous |

¹ E09 is a VLESS Vision record without the `xtls-rprx-vision-udp443`
permission. The product refused only its UDP/443 attempt with the documented
static gap (`blocked_capability`, 8 datagram counts). This is the deviation
covered by the 2026-12-06 amendment: 8 datagrams from one handshake attempt
exceed the original 3-datagram cap but are one attempt under the amended
3-attempt cap. It is a product capability gap, not an exit refusal and not a
defect. Its STUN/NTP attempts were accepted and timed out like the other
exits.

Aggregates: 10/10 TCP carried (0.4–11.1 ms); 0/10 STUN carried; 0/10 NTP
carried; 0/10 QUIC carried (1 refused by the static gap, 9 ambiguous). UDP
attempts: 30 classes, 0 carried.

## 5. Direct control and probe validity

- STUN carried 32.6 ms; NTP carried 32.7 ms on the explicit direct path.
- A public plain UDP echo endpoint on port 8080 did not reply even direct; no
  private/LAN/DNS/53/user-VPS endpoint was substituted, so public NTP on UDP
  /123 served as the documented echo-like responder.
- The public H3 direct control was ambiguous: UDP/443 did not carry on this
  host's direct path (two public STUN endpoints on 443 also timed out, while
  3478 and 123 carried). A loopback QUIC handshake (throwaway quic-go client
  and server, ALPN `h3`) carried at 5.8 ms, so the probe constructs a valid
  Initial and completes a real handshake. The QUIC exit timeouts are therefore
  path/endpoint results and are not attributable to the provider by
  themselves; the STUN/NTP classes are the strong evidence.
- The same client, association, framing and reply path carried the same
  datagrams directly, so the nine exit timeouts are not explained by a
  malformed client or a broken relay reply path. This does not isolate the
  timeouts to the provider/exit: the direct control uses the frontend direct
  socket, so a silent engine/core UDP send failure is not excluded.
  **Superseded (2026-12-06):** this control exercised the direct route only;
  on this build the pool route never started its reply reader, so it does not
  rule out a broken pool reply path.

## 6. Accounting and classification

- No `blocked_*` counter changed for the nine non-Vision exits; no
  `udp_blocked` warning, no `udp_direct_fallback`, no `PolicyFallback`. The
  flows were accepted and then timed out (ambiguous silent loss under R-32).
- `blocked_capability` is 8, all from E09's Vision/443 static gap.
- `connections.proofs` stayed accepted=0 confirmed=0; no UDP-driven
  Healthy/ProofConfirmed; no TCP health/ranking/cooldown change from UDP.
- **No product-path defect is evidenced by this sample.** The product did not
  fabricate success, did not fall back silently, and used a typed counter for
  its documented gap. A silent core UDP send failure is not excluded by the
  controls (see §5). No separate defect task is opened on this sample.
  **Superseded (2026-12-06):** this conclusion is withdrawn. The tested
  v1.21.2 build contains `6c03aad`, whose frontend started the pool reply
  reader only for the direct route; pool replies were dropped before the
  client. A product relay defect is therefore present in this run, and the
  0/10 cannot be attributed to providers/exits. The defect is fixed in the
  R43-2 batch.

## 7. Proven and unproven

**Proven:** the isolated product path (SOCKS UDP ASSOCIATE → frontend → router
→ pool → pinned real exit → engine transport) accepts and attempts UDP on real
Trojan/VLESS exits; TCP works through every sampled exit; the direct UDP path
and the probe harness work; the product enforces the documented Vision/443
static gap. The run used an isolated data dir, loopback ports and socket, and no
live-state mutation is attributable to it; the one TCP probe's source address
was checked (physical interface, not the TUN), but no source-address capture was
taken for the direct UDP controls.

**Unproven:** that any real exit carries UDP end-to-end (0/10); a non-cooling
hysteria2/real-QUIC exit; a real SOCKS5 exit; IPv6 from a real exit; real
UDP/443 (the direct control did not carry); raw Reality (the records were
cooling); XHTTP (documented gap); Shadowsocks/VMess (R43-2 not done). The
provider-wide vs per-exit distinction still cannot be made with one usable
source. A future sample needs an exit known to enable UDP relay (and a
non-cooling hysteria2 record for that class) under a new authorized D42
window.

## 8. Checks, evidence and cleanup

- Docs-only batch: `git diff --check` clean; no Go tests (no product code
  changed).
- Evidence: `spike/tun/evidence/r43-1-2026-12-06/` —
  `00-environment-and-isolation.txt`, `01-per-exit-transcript.txt`,
  `02-accounting-and-classification.txt`,
  `03-direct-control-and-cleanup.txt`,
  `04-postrun-state-check-2026-12-06.txt` (post-run, not during-run).
- Cleanup: isolated process stopped; no listener on 18317/18318 and no
  isolated process remained; the copied state/config/log/sidecar and the
  throwaway harness, mapping and raw results were deleted. The live instance
  and its data were not modified.
- Secrecy: the evidence contains only exit indexes, protocol/transport/
  security, probe class, outcome, latency and counters. No credential, user
  id, share link, UUID, password, node hostname/IP/port, source label or
  private destination is recorded.
