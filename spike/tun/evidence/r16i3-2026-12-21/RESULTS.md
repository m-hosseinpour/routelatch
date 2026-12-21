# R16-I-1F runtime-proof results — 2026-12-21

**Revision:** `736085512193f89d337ae7e5b129703ca32ad479` (product code unmodified; only new
test/fixture/harness/evidence files added by unit R16-I-1F).

## Environment and scope

- Host kernel Linux 7.3.0-15-generic, amd64; Docker client/server 29.10.1.
- Disposable `rl-tun-spike:base` containers on an `--internal` bridge with
  `172.31.77.0/24` and `fd00:77::/64`; container `/etc/resolv.conf` is loopback
  only (`127.0.0.1`) with no listener. Container A ran the shipped product
  binary (engine/control + installed-shape TUN helper under uid 1000 with
  `CAP_NET_ADMIN`), container B ran local SOCKS5 exits, DoH fixtures (valid,
  wrong IP SAN, GOAWAY, REFUSED_STREAM, second valid), direct-DNS dnsmasq and
  TCP echo. No public resolver, real exit, subscription or credential was used.
- Pinned build: `scripts/xray-overlay.sh` + overlay `go build` from module
  `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0`; product
  and fixture SHA-256 and `go version -m` are in `00-versions.txt`.
- Host `rl-tun0` and live services were pre-existing and untouched:
  preexisting=1, route count before/after 3/3, host containers/networks/workdirs
  after cleanup = 0/0/0 (`99-final-cleanup.txt`).

## Result summary

`matrix.tsv`: **326 PASS, 0 FAIL, 0 BLOCKED**.

| Group | Cells | Result |
| --- | --- | --- |
| S0 default off / no DNS listener / resolv hash | status/off/no-forwarder/resolv | PASS |
| S1 phase-one direct DNS with TUN on, inert relay | UDP/TCP direct, relay drop/no-log, lease, resolv | PASS |
| S2 resolver validation, `dns on` before `tun on`, pooled path | IPv4 literal DoH, UDP/TCP A/AAAA v4+v6 destination, no direct canary, exit TLS-only/no qname, empty SNI, decoy proxy 0 hits, no PolicyVersion bump, lease on-pool | PASS |
| S3 IPv6 literal resolver, default/custom path, resolver/exit change | IPv6 resolver, `/`→`/dns-query`, custom path, in-flight cancel/no replay, exit switch invalidates upstream, no direct | PASS |
| S4 fail-closed matrix | persisted missing/invalid resolver (S5), NXDOMAIN/NODATA, malformed/wrong ID/wrong question, redirect/status/media-type, timeout, wrong IP SAN cert, GOAWAY/REFUSED_STREAM single attempt+reset/no replay, EDNS min(client,1232)/TC/TCP retry, no cache, dead exit, empty pool, IPv4-only exit with IPv6 resolver — zero direct canary in all rows | PASS |
| S5 live lifecycle | live `dns off/on` (`tun.configure` swap preserving UDP state, relay stays bound inert), TUN off/on, engine crash (no relay SERVFAIL, timeout, lease intact), persisted missing/invalid resolver SERVFAIL+unavailable/error+warning, helper restart/adopt rebinds relay+stale engine target fail-closed then recovers | PASS |
| S6 policy/D13 | targeted/all-proxy/all-direct/stopped, all-direct no-exit fail-closed, `udp_mode` off/on-block/on-fallback independent + zero SOCKS UDP ASSOCIATE, warning placement top-level only, non-DNS TCP connection preserved across resolver change, DNS-only no PolicyVersion bump | PASS |
| S7 D21 + State-only backup/restore | query name/answer/resolver URL/exit name absent from log/state/status/dns/tun/doctor/diagnose/helper log/relay lease; resolver URL only in explicit `config get`/config file; log file empty at `logLevel:none`; backup excludes DNS config and restore leaves Config untouched | PASS |
| S8 engine.external | `dns on` refused `unsupported`/`dns_pool_unsupported`; persisted desired=pool → unavailable/error/`dns_pool_unsupported`; no TUN/listener; resolv unchanged | PASS |
| S9 old helper/lease skew | old-helper fixture rejects `desired=on-pool` lease (no coverage); new engine+old helper DNS off phase-one enable omits DNS fields; persisted pool wish → unavailable/error/`dns_pool_unsupported`, no DNS fields sent | PASS |
| Gated tests / unit seams | shipped-binary acceptance cell, gated real-core relay-bind-failure test, old-helper/lease skew unit tests, tray DNS offline unit coverage | PASS |

## Commands executed

```sh
spike/tun/r16i3/run.sh
# evidence: spike/tun/evidence/r16i3-2026-12-21/ ; output: matrix.tsv, probes.tsv, logs

PATH=$PWD/.toolchain/go/bin:$PATH scripts/xray-overlay.sh "$PWD/.build/xray-core/overlay.json"
GOFLAGS="-modfile=$PWD/.build/xray-core/overlay.mod -overlay=$PWD/.build/xray-core/overlay.json" \
  CGO_ENABLED=0 go build ./...
GOFLAGS="-modfile=$PWD/.build/xray-core/overlay.mod -overlay=$PWD/.build/xray-core/overlay.json" \
  CGO_ENABLED=0 go vet ./...
GOFLAGS="-modfile=$PWD/.build/xray-core/overlay.mod -overlay=$PWD/.build/xray-core/overlay.json" \
  CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...

# Gated Go tests run inside the harness:
# - RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1, privileged disposable container,
#   TestR16I1FRelayBindFailureAbortsEnableAndAdoptWithRealCore + skew seam tests
#   (80-gated-internal-tun.txt)
# - RL_ACCEPT_DNS_TEST=1, disposable network-none container,
#   TestR16I1FCLIStatusD21BackupAndMapping (81-gated-acceptance.txt)
# - TestDNSMenu* ./internal/trayui (82-tray-dns.txt)
```

`gofmt -l` on the new Go files returned empty; `git diff --check` returned 0.
The first full `go test` pass hit a pre-existing timing flake in
`internal/app` (`TestSessionBusHandshakeHonoursDeadline/tray_registration`
returned session-bus `EOF` instead of `context.DeadlineExceeded`); the isolated
test and the full suite rerun both passed with no code changes related to that
test.

## Honest limits and coverage notes

- **systemd-resolved / LAN / app-DoH coverage** remains source-simulation only;
  no resolved daemon was run and `/etc/resolv.conf`, resolvectl, host firewall
  and host DNS were not changed. The documented per-link limitations (IPv4 UDP
  bypass, IPv6 UDP recapture, TCP failure), connected-subnet LAN bypass and
  app/browser DoH staying outside capture are limits, not PASS cells here.
- **R-25/D29 service-down window (~1.2 s):** the documented uncaptured direct
  window during TUN-service teardown/restart is recorded as an explicit limit,
  not counted as a fail-closed PASS; post-adopt fail-closed behavior was proven.
- **Tray GUI** was not launched in this headless container; its DNS status
  line/toggle/D21 behavior is covered by the offline trayui unit tests and
  status/`dns status` payload checks.
- **Old helper** is a source-faithful protocol/lease fixture (historical helper
  binary was not rebuilt) plus unit seam tests; relay bind failure is injected
  at the documented `RelayFactory` seam with the real pinned core factory and
  system network in the gated test, because an ephemeral loopback bind cannot
  be forced externally without disturbing the container port space.
- **D21 exit-name nuance:** DNS-selected exit/query/answer/resolver URL never
  appeared in log/status/dns status/tun status/doctor/diagnose/lease/relay or
  helper output. Imported pool records retain their `display_name` in
  `state.json`/State backups per the existing pool schema (§4.3/§5.1), which
  is pre-existing configuration data, not an observed DNS-selected exit.
- No public resolver, real-exit probe, private credential or host DNS/service
  change was performed.
