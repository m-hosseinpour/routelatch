# R16-J-3 — TUN UDP route, engine-down switching and flow flush

**Date:** 2026-11-30
**Repository/revision:** RouteLatch `0a01255` (`main`), plus this unit's uncommitted
working-tree changes (two test files added, one test file and `internal/control/udp.go`
edited). Nothing was committed, pushed, tagged or released by this unit.
**Scope:** R16-J-3 verification only. All privileged work ran inside a disposable
Docker container with its own network namespace. No host DNS, route, firewall,
interface, service, TUN or routelatch data was touched; no `sudo` ran on the host.
**Verdict:** the J-3 TUN data path and status contract are **runtime-verified** for the
local fixture matrix below. The transport/pool breadth (SOCKS5, hysteria2, Vision-443,
TLS/WS/gRPC, real exits) is still R16-J-4/J-5 and remains unverified. A real status bug
was found and fixed inside scope (§6).

Everything below is **runtime-observed** in one container with local synthetic fixtures.
No public destination, resolver, pool, credential or real exit was used. A proxied
datagram reaching the "B" sink proves the payload traversed TUN → engine → policy →
VLESS exit; it does **not** prove end-to-end destination delivery on the internet
(R-32).

## 1. Environment (evidence `00-versions.txt`, `01-container-and-gated-run.txt`)

| Item | Observed |
| --- | --- |
| Docker | client/server `29.10.1` |
| Image | `rl-tun-spike:base` = Ubuntu 26.04.1 LTS, id `sha256:cbf0ea96…` (kernel host `7.0.0-44-generic`) |
| Go | `go1.27.4 linux/amd64`, `GOTOOLCHAIN=local`, patched core via `scripts/xray-overlay.sh` |
| Container | `--privileged --network bridge`, `CapEff 000001ffffffffff`, `/dev/net/tun` present, single own netns (id `4026533796`), links `lo`/`eth0` only |
| Baseline route | `default via 172.17.0.1 dev eth0` before and after the run (the fixture swaps it and restores it) |
| Repo/module cache | mounted read-only at the same absolute paths; `GOCACHE` in a writable temp dir |

Reproduce with the repository tests (gate unchanged: `RL_TUN_TEST=1`,
`RL_TUN_ISOLATED_NETNS=1`, root, `CAP_NET_ADMIN`, `/dev/net/tun`, `ip`, no `rl-tun0`):

```sh
go test -modfile=.build/xray-core/overlay.mod -mod=readonly \
  -overlay=.build/xray-core/overlay.json -count=1 -v ./internal/tun
```

The gated tests skip themselves without the gates, so `go test ./...` on a host is
unaffected.

## 2. Fixture and why it can observe the two paths

A private peer namespace holds every fixture address. Two child processes of the test
binary live there: a VLESS exit (pinned core, raw transport, private `10.77.1.2`) and a
UDP sink. The exit's freedom outbound `redirect`s every datagram to
`198.51.102.2:9999`, so the sink address identifies the path:

- **A** = direct: `198.51.100.2:9999` (plus `:53` and `198.51.104.2:8443`);
- **B** = proxied: `198.51.102.2:9999` (only the exit can reach it).

The TUN core and the engine bind their own egress to the interface that owns the
default route (R16-A §10.5–10.6), so the test moves the *container's* default route to
the fixture veth and restores it in cleanup. This is the same constraint R16-A recorded;
without it the direct freedom outbound would leave via the container's Docker bridge.

The engine runs in its own process with a management socket, so "engine kill" is a real
`SIGKILL` while the separate TUN service keeps coverage. Policy: `targeted`,
`198.51.100.2/32` and `2001:db8:51:100::2/128` approved by IP, and
`approved.invalid` approved by domain (exercised with a real RFC 9001 QUIC Initial).

## 3. Results (evidence `01-container-and-gated-run.txt`)

### on-block (default)

| Check | Observed |
| --- | --- |
| Approved IP through TUN → engine → pool → VLESS exit | sink B received the datagram ~2 ms after send; sink A did not |
| Approved QUIC SNI `approved.invalid` | engine sniffed the Initial from the payload, policy approved the domain, sink B received the same bytes (sha256 matched); the IP-only/direct sink A did not |
| Approved IPv6 target `2001:db8:51:100::2` | sink B received it (exit redirect is IPv4) |
| Engine kill → `rl-block` route | **643.7 ms** after `SIGKILL` (repeat runs: 597.8 ms and 623.8 ms); path never reported or observed as direct |
| Dropped datagrams while the engine is dead | 3 sent from the same source port; **none** reached A or B; `blocked_engine_down=3` |
| First status after the engine restarts | `tun.udp=blocked`, `udp_state=applied`, warnings `[tun_dns_direct, tun_udp_blocked, udp_unapproved_direct, udp_ech_ip_only]`; never `direct` |
| Recovery | route back to `proxied`, `engine_down{route=blocked,count=1,until}` closed, `tun_udp_blocked` still reported for the 60 s window (see §6), no `udp_direct_unexpected` |
| Same-source-port flow | after recovery the same socket reaches B again (a new flow); the blocked window's flow did not resume |

### off

| Check | Observed |
| --- | --- |
| `tun.udp` / warning | `direct`, `udp_direct`; no `udp_direct_unexpected`, `tun_udp_blocked` or `udp_direct_engine_down` |
| SOCKS UDP ASSOCIATE | reply code **`0x07`** without a relay |
| Same-source-port flow across `on-block→off` | reaches sink A directly, not B; `flushed_flows` grew on the switch (burst kept a flow open; final total 18 by the later switch) |
| First non-QUIC datagram (new flow each sample) | 1.093 ms, 0.747, 0.676, 0.722, 0.609 → **median 0.722 ms** (< 10 ms gate; repeat medians 0.534 ms and 0.705 ms) |
| First DNS/53 datagram (new flow each sample) | 0.760, 0.746, 0.569, 0.544, 0.494 → **median 0.569 ms** (< 10 ms gate; repeat medians 0.676 ms and 0.555 ms) |
| IPv6 direct | sink A6 received it |
| DNS/53 under on-block + engine dead | sink A:53 received it, B did not; `/etc/resolv.conf` sha256 unchanged at start and end |

### on-fallback

| Check | Observed |
| --- | --- |
| Engine kill → direct route | **976.0 ms** (repeat runs: 973.3 ms and 994.3 ms) — under the 2 s target |
| Engine-down datagram | same source port reaches sink A (direct), B does not; `engine_down{route=direct}` active, `udp_last.route=direct` |
| Recovery | proxied restored; warning `udp_direct_engine_down` visible after restart; `udp_direct_unexpected` absent |
| Window survives a TUN-service restart | `SIGKILL` TUN service with the engine dead, restart it: route still `direct`, active `engine_down{route=direct,count=3}`, datagram still reaches A; `blocked_engine_down` reset to 0 with the new service process (documented in-memory owner reset) |
| After the engine returns | proxied route, `engine_down.count=3` and `udp_direct_engine_down` rebuilt from the lease, final datagram reaches B |

Observed route state (test log): `ip route get 198.51.100.2 → 198.51.100.2 dev rl-tun0
src 198.18.0.1`; `ip -6 route get 2001:db8:51:100::2 → dev rl-tun0 src fc00::1`. The link
was removed and rebuilt on the service restart; the test re-adds the fixture routes and
verifies `dev rl-tun0` before its post-restart assertions.

The fixed routing table itself is code-generated (`buildXrayRoutingFor`): DNS/53 →
`rl-tun-dns`; other TCP → `rl-tun-socks`; non-DNS UDP → `rl-tun-socks` (on-*) or
`rl-tun-udp-direct` (off), replaced by `rl-block`/direct for on-block/on-fallback
engine-down; final → `rl-block`.

## 4. Repeatability

`-count=2` on the full matrix in one container: both runs PASS (18.866 s total,
`02-repeatability.txt`). The three gated tests together (`TestTunEngineIntegration`,
`TestTunIntegration`, `TestTunEngineUDPMatrix`) PASS in 11.706 s; the two older tests
keep their HTTP Host and TLS/IPv6 SNI sniff assertions, so the TCP `http,tls` sniff
behaviour has no regression in this run.

## 5. Contract coverage

Runtime-verified here: `contracts.md §11.9` row **2** (off), row **9** (TUN modes,
engine kill, flush, IPv6, service restart), row **10** (TUN-side flow flush and
`flushed_flows`), row **14** (live `config set udp_mode`, status fields, warnings and
counters), row **20** (on-fallback direct window, `udp_last`/`engine_down` persistence,
on-block blocked window), and the row-3 approved-IP/QUIC-domain-through-TUN part.

Not verified here (still open): rows 1/4/18 per-flow pool-limit fallback and
`blocked_pool`/`blocked_capability`/`blocked_payload`; row 5 ECH/split Initial over TUN;
row 7 dead-pool cases; row 8 transport matrix and payload sizes; row 13 real pool; rows
15/17; `tun off/on` with an active UDP flow; the fail-open window while UDP traffic is
in flight (H measured the window without UDP); the `applying` ≤ 500 ms bound was not
asserted as a measurement (the configure flushes completed well inside it); TCP
fail-closed during engine-down is existing behaviour covered by other suites, not
re-measured here.

## 6. Fix found by the run (in scope)

`internal/control/udp.go` only emitted `tun_udp_blocked` while the *current* route was
blocked. After an on-block engine-down episode the probe recovers to `proxied` quickly,
so the first status after the engine restart lost the warning although the drop was
real and the lease still held `engine_down{route=blocked}`. §11.2/§11.9 row 20 require
it to be rebuilt from the lease record for the 60 s window. The predicate now also
accepts a closed blocked window inside that window (and stays silent for `off`), with a
regression test `TestStatusUDPOnBlockEngineDownSurvivesRecovery` in
`internal/control/tun_udp_status_test.go`.

Tests added: `internal/tun/udp_matrix_integration_test.go` (fixture, engine child,
matrix) and `internal/tun/quic_fixture_test.go` (wire-format QUIC Initial). Both are
gated by the existing `RL_TUN_TEST`/`RL_TUN_ISOLATED_NETNS` contract and skip on a host.

## 7. Evidence

- `spike/tun/evidence/r16j3-2026-11-30/00-versions.txt`
- `.../01-container-and-gated-run.txt`
- `.../02-repeatability.txt`
- `.../03-nonprivileged-checks.txt`

Non-privileged checks after the edits: `gofmt -l` clean; `go build ./...`, `go vet
./...` green; `go test -count=1 ./internal/tun ./internal/control ./internal/app
./cmd/routelatch` green (1.419 s / 1.131 s / 19.253 s / 2.329 s); `go test -count=1
./internal/acceptance` green (118.309 s). The container and the temp work dir were
deleted afterwards.
