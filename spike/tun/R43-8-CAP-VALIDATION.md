# R43-8 — UDP caps and MTU under load (isolated netns)

**Date:** 2026-12-07
**Repository/revision:** product code `67cb4d4` (`main`; this unit amends the
R43-8 docs/spike evidence commit, pre-amend `6ce4277`, and changes no product or
patch code)
**Scope:** measure the documented caps — 1024 TUN flows, queue 64, idle 120 s,
payload 1472 B IPv4 / 1452 B IPv6 — under local load in a disposable
user+network namespace, exercise QUIC/PQ-like large datagrams, WebRTC-like
bursts, large UDP, IP-fragmented datagrams, `blocked_frag`, and bounded
high-churn/many-short-flow workloads, and record memory/goroutine and
performance baselines. Higher caps were built only as a measurement variant in
`/tmp`; no product code changed.
**Verdict: keep the defaults for the tested workloads.** No tested cell needs a
cap change. The caps are bounded, every drop in the controlled cells is counted,
no echo or queue read was truncated, the 64-entry fragment bound was exercised,
and the higher-cap variant shows linear memory cost with no functional gain for
the tested workloads. No additive config is proposed.

## 1. Environment

| Item | Observed |
| --- | --- |
| Host | Ubuntu 26.04.1, kernel `7.0.0-48-generic`, x86_64 |
| Isolation | `unshare -rn` (unprivileged user+network namespace). Inside: uid 0 in the new user namespace, `CAP_NET_ADMIN`, loopback present, no external route; `ip tuntap add` succeeded. Product runs used `unshare -rmn` with an empty directory bind-mounted over `/run/routelatch-tun`; the harness also refuses to start if the live helper socket is reachable (fail-closed). |
| TUN device | `/dev/net/tun` `crw-rw-rw-`; a probe TUN got MTU 1500 (`qlen 500`); the real-device smoke test created `rlcap0` with `10.88.0.1/24` and MTU 1500. |
| Build | product code `67cb4d4`, Go `1.27.4`, overlay `.build/xray-core/overlay.json` (sha256 `995d9468…`), alternate modfile `overlay.mod` (sha256 `23e754a0…`) |
| Product binary | `/tmp/opencode/r43-8/routelatch`, `RouteLatch r43-8`, commit `67cb4d4`, sha256 `3844b9d7…`; built from the unchanged product code with the overlay, not the published v1.25.0 binary |
| Pinned core | `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0` with the RouteLatch overlay |
| Traffic | loopback and TEST-NET/local fixtures only (`203.0.113.0/24`, `2001:db8::/32`, `10.77.0.0/24`, `10.88.0.0/24`). `1.1.1.1` appears only in synthetic TUN packet headers and is never dialed; the netns has no external route. No public network, no probes, no subscription/exit data. |
| Live service | not installed/restarted/enabled/stopped; no intentional TUN/DNS/route configuration was sent outside the namespace; a no-op `tun.disable` from the first unmasked run cannot be excluded because that helper exchange is unproven (see §7); no live data-dir access. |

## 2. Method

Two harnesses live in `spike/tun/capval/` (test-only, skipped unless
`RL_CAP_SPIKE=1`):

1. **Patched TUN stack** (`tun_caps_test.go`): builds the pinned core through
   `scripts/xray-overlay.sh` and drives the exact `proxy/tun` code with
   `Stack.Input` (the same entry as the real reader), plus one real
   `/dev/net/tun` smoke test. The handler either holds flows open or gates the
   first read, so the flow table and per-flow queue can be filled
   deterministically. Fragment sets use distinct IPv4 IDs and are compared by
   content, not only length; a high-churn cell creates and tears down 4096
   short flows in batches of 256.
2. **Product path** (`product_caps_test.go`): starts a built `routelatch run
   --headless` with a temp data dir and a local SOCKS5 UDP fixture as the exit
   (import `socks://127.0.0.1:<port>`, `pool select`, `mode all-proxy`,
   `udp_mode=on-block`). A real SOCKS5 UDP ASSOCIATE client sends framed
   datagrams; the exit echoes them unchanged, so the whole frontend → router →
   engine → SOCKS5 deadapter path runs without a public exit. The harness fails
   closed if `/run/routelatch-tun/control.sock` is reachable, so a missing mask
   cannot reach the installed helper.

The measurement-only variant changes two constants in a **copy** of
`proxy/tun/udp_fullcone.go` in `/tmp/opencode/r43-8/variant/`
(`maxUDPFlows 1024→4096`, `udpQueueLimit 64→256`) and is selected with a
separate overlay JSON. It is not in the repository and is not a proposal.

Commands are listed in `evidence/r43-8-2026-12-07/05-commands.txt`.

## 3. Measurements

### 3.1 TUN flow cap

| Cell | Flows | Overflow datagrams | Drops | Heap delta | RSS delta | Goroutines |
| --- | --- | --- | --- | --- | --- | --- |
| default 1024 | 1024 | 64 | **64** | +3.1 MiB | +6.9 MiB | 3 → 1027 |
| variant 4096 | 4096 | 64 | **64** | +12.4 MiB | +23.3 MiB | 3 → 4099 |

After `Close` + handler release, goroutines returned to baseline (2 vs 3) in
both cells. Cost is linear: ≈3 KiB heap and ≈6 KiB RSS per flow including the
per-flow handler goroutine; 4096 flows is not a free increase.

Short-flow churn (separate cell, default caps): 4096 distinct short flows,
created and torn down in batches of 256, delivered **4096/4096** with **0
drops**, returned to 0 flows, goroutines 4 → 4, in 38 ms (variant: 46 ms). This
is flow churn below the cap, not overflow.

### 3.2 Per-flow queue (TUN)

One flow, handler gated before the first read, payload 1400 B.

| Cell | Queue | Accepted | Overflow | Drops | Queued bytes | Delivery |
| --- | --- | --- | --- | --- | --- | --- |
| default | 64 | 64 | 100 | **100** | 89 600 B | exactly 64 reads, each 1400 B |
| variant | 256 | 256 | 100 | **100** | 358 400 B | exactly 256 reads, each 1400 B |

The queue allocates only for datagrams actually queued; the default bound costs
≈90 KiB per saturated flow. No overflow datagram was delivered and no queued
datagram was truncated.

### 3.3 Idle 120 s (TUN)

One flow, `IdleTimeout=120s`, reaper interval 15 s. The flow was still present at
110 s and was closed at **2m00.011s**. No early reaping, no flow left after the
bound.

### 3.4 Fragmented datagrams and the 64-entry reassembly bound (TUN)

Reassembly is keyed by `{src,dst,proto,IP id}`; UDP ports are not in the key, so
each incomplete packet needs a distinct IP ID. The harness now assigns IDs
explicitly and compares reassembled bytes, not only lengths:

- A 3000-byte UDP datagram split into three IPv4 fragments and delivered out of
  order (2, 0, 1) was reassembled and delivered with **content verified**.
- **Bound exercised:** 64 incomplete sets with 64 distinct IDs were held with
  0 extra flows, 0 counted flow drops, and goroutines unchanged (5 → 5). A 65th
  distinct ID evicted the oldest set: completing that oldest set was **not
  delivered** (the expected drop), while the newest retained set completed with
  content verified. So exactly 64 sets are retained and the 65th insertion
  evicts the oldest. Reassembly eviction has no dedicated product counter, so
  "counted" here is the harness's observed non-delivery; the flow-drop counter
  stayed 0.
- An overlapping (invalid) fragment set (offset 1472 over the existing 0–1480
  part) was dropped, and its remaining fragments could not complete it.
- A post-flood complete set with a **fresh unique ID** and distinct content
  reassembled and delivered 3000 bytes with content verified.
- Real `/dev/net/tun` smoke: the kernel fragmented and the patched stack
  reassembled a 3000-byte and a 9000-byte UDP datagram; both were read with
  their exact lengths (3000, 9000) on one flow.

### 3.5 Product payload caps and `blocked_frag`

Local SOCKS5 UDP exit, `on-block`, all-proxy, three runs (run numbers are the
three evidence files; each cell repeated identically):

| Datagram | Result |
| --- | --- |
| IPv4 1472 B | carried, echo exact |
| IPv4 1473 B | blocked, no echo |
| IPv6 1452 B | carried, echo exact |
| IPv6 1453 B | blocked, no echo |
| QUIC-like 1200 B | carried, echo exact |
| PQ-like 9000 B | blocked, no echo |
| large 60 000 B | blocked, no echo |
| SOCKS5 UDP `FRAG=1` | dropped, no echo |

`blocked_payload` delta was exactly **4** (1473/1453/9000/60000) and
`blocked_frag` delta exactly **1** in every run. No under-cap echo was
truncated (length and bytes compared).

### 3.6 Burst, WebRTC-like flows, high churn, per-association cap

| Cell | Runs | Result |
| --- | --- | --- |
| sequential latency (100 × 1200 B) | 3 | mean 64–179 µs, p50 61–139 µs, p95 89–373 µs, max 0.22–1.31 ms, 5.6–15.6 k pkt/s |
| windowed burst (2000 × 1200 B, 16 in flight) | 3 | **2000/2000 echoed**, 22.1–26.7 k pkt/s, 25.3–30.5 MiB/s, 0 truncations, 0 product drops |
| deliberate overflow (128 datagrams, no reader) | 3 | 78–126 echoed + **2–50 product drops** = 128 exactly (`unexplained=0`) |
| WebRTC-like (6 associations × 32 destinations × 4) | 3 | 768/768 echoed, 192 flows, 0 drops, open connections 3→195 |
| high churn (32 short associations × 8 destinations × 1) | 3 | **256/256 echoed**, 0 bad, 0 product drops, 159–285 ms |
| per-association cap (300 destinations, one association) | 3 | **44 drops** (300−256), exactly as documented |

The high-churn cell is bounded at 256 datagrams/flows and opens/closes each
association after its eight destinations; it is synthetic short-flow churn, not
a BitTorrent client.

### 3.7 Product memory/CPU baseline

Product RSS baseline 35.7–36.2 MiB; peak 62.6–66.6 MiB across the many-flow,
per-association cap and churn cells (451 flows open before the churn cell, plus
up to 256 short-lived churn flows), CPU 103–118 ticks (≈1.0–1.2 s) per run. The
process was stopped after each run; RSS is process-level, not a Go
heap/goroutine measurement. The TUN cells provide the goroutine baseline.

## 4. Decision

**Defaults stay for the tested workloads: 1024 TUN flows, queue 64, idle 120 s,
payload 1472/1452.** The data does not support raising any of them:

- 1024 flows already costs ≈3 MiB heap / ≈7 MiB RSS and 1024 handler goroutines;
  4096 flows costs ≈12 MiB / ≈23 MiB. The workload cells used 192–451
  concurrent flows, and 4096 short flows were churned through in 256-flow
  batches; the only cell that reached 1024 was the deliberate cap-filling cell.
- Queue 64 holds ≈90 KiB per saturated flow; 256 holds ≈350 KiB and did not
  change the drop accounting. The default already absorbs a 16-in-flight burst
  with zero loss.
- The idle reaper closed at 120 s (2m00.011s); a longer idle would only retain
  resources longer.
- The pooled payload cap is MTU-bound; 1472/1452 is the largest unfragmented
  IPv4/IPv6 UDP payload at MTU 1500. Larger datagrams were blocked and counted,
  and a real TUN path reassembled 9000 B only because the kernel fragmented it.
  Raising the pooled cap would fragment on real links and weaken the documented
  MTU guarantee.
- The reassembly table retained exactly 64 incomplete sets and evicted the
  oldest on the 65th in the bound cell; a larger bound would retain more
  attacker-controlled state for no measured benefit.

No additive config is proposed. If a future workload needs a higher bound, the
change requires a contract update and matching evidence (`docs/contracts.md`
§11.8); this task does not change product code or defaults.

## 5. Limits (not silently passed)

- **Local exit only.** The pool path used a local SOCKS5 UDP fixture; no public
  exit, real hysteria2/QUIC, or real UDP/443 was exercised. This does not affect
  the cap arithmetic, but it is not real-exit coverage (R43-1b/J-5 remain the
  real-exit status).
- **Torrent/high-churn is synthetic.** The new cell uses 4096 short in-process
  flows and 32 short product associations × 8 destinations; no real BitTorrent
  client, tracker swarm, peer churn or sustained multi-minute swarm was run. The
  decision therefore covers the synthetic churn shape, not real torrent
  behaviour.
- **TUN cap cells are in-process.** They drive the exact patched stack through
  `Stack.Input`, not the full installed TUN service. The real-device smoke
  covers kernel TUN creation, fragmentation and reassembly, but not a full
  product TUN enable/disable lifecycle.
- **Fragment eviction has no product counter.** The 64-entry bound was measured
  by behavior (65th unique set evicted the oldest; the oldest then failed to
  complete; a retained and a post-flood fresh set completed with content
  verified). The flow-drop counter is unrelated and stayed 0; there is no
  exposed reassembly-eviction counter to assert.
- **Product memory** is RSS-only; no Go heap or goroutine profile was exposed by
  the external process. The in-process TUN cells cover goroutine return.
- **Product idle** was not re-timed; the frontend constant is 120 s and the TUN
  reaper was measured at 120 s. Frontend idle expiry is covered by unit tests.
- **Unbounded client blast** can lose datagrams in kernel socket buffers outside
  the product; the controlled overflow cell was sized to fit the buffers and
  reconciled exactly. The earlier 2000-datagram no-reader blast was not used as
  accounting evidence for this reason.
- **First unmasked start.** The exact helper exchange of the first unmasked
  product start is unproven; see §7. No later cell could reach the helper.
- **No public network, no probes, no subscription data.**

## 6. Evidence

`spike/tun/evidence/r43-8-2026-12-07/`:

- `00-environment.txt` — kernel, namespace/TUN probe, revision, binary/overlay
  hashes, cap and fragment-bound sources, variant diff.
- `01-tun-caps-default.txt` — flow cap 1024, queue 64, fragment bound, churn,
  real TUN.
- `02-tun-idle-120s.txt` — idle cell.
- `03-tun-caps-variant-4096-256.txt` — measurement-only higher-cap variant.
- `04-product-caps-run1.txt`, `run2.txt`, `run3.txt` — product path, three runs.
- `05-commands.txt` — exact commands, including the fail-closed mask.
- `06-checks.txt` — diff/format/vet checks and cleanup verification.
- `07-live-state.txt` — helper/TUN/route/DNS before/after and the first-start
  caveat.

## 7. First unmasked start: observed side effect and unproven part

The first product test ran without a mount mask and its `status`/`udp status`
calls reached the installed helper control socket
(`/run/routelatch-tun/control.sock`). `routelatch-tun.service` was
socket-activated at 16:34:41 local time. **The exact pre-run helper state and
the exact command sequence of that first start were not retained, so "no
`tun.disable` was sent" is not proven.** What is known:

- The product test config omits `tun_enabled`, which decodes to false; with TUN
  not requested, `startNetwork` calls `reconcileUnwantedTun`, which sends
  `status` and sends `disable` only when the reported state is not `off`.
- The helper had just been socket-activated, and its retained state before and
  after the re-run is `off`, with no TUN link and no applied UDP route. The
  source path therefore implies a `status` only, but this remains
  source-inferred rather than measured.
- Measured: the helper PID/start (`165311`, 16:34:41) is unchanged, the helper
  state is off, `rl-tun0` is absent, and the host route table and resolver file
  are unchanged (`07-live-state.txt`). The socket activation itself is a real
  side effect.

All later evidence runs used `unshare -rmn` with an empty directory
bind-mounted over `/run/routelatch-tun`. Future runs are fail-closed: the
documented command checks `set -eu`, `mountpoint -q` and the absence of the
helper socket, and `startProduct` refuses to run if
`/run/routelatch-tun/control.sock` is reachable (verified: the guard aborts with
the socket present). The helper was left running as found; this unit did not
have sudo authorization to stop it.
