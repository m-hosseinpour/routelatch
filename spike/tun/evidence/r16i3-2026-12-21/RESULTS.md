# R16-I-1F runtime-proof results — 2026-12-21

**Revision (harness/evidence fix commit):** `694f9877496bd2ee7205dd636f95e98b6bda9851`
(product code unmodified; only R16-I-1F test/harness/evidence files changed).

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

`matrix.tsv`: **340 PASS, 0 FAIL, 0 BLOCKED**.

| Group | Cells | Result |
| --- | --- | --- |
| S0 default off / no DNS listener / resolv hash | status/off/no-forwarder/resolv + socket inspection of product UDP/TCP listeners (only HTTP/SOCKS TCP, zero UDP; `03-s0-listeners.txt`) | PASS |
| S1 phase-one direct DNS with TUN on, inert relay | UDP/TCP direct, relay drop/no-log, loopback listeners limited to HTTP/SOCKS TCP + the bound inert relay UDP/TCP pair, lease, resolv | PASS |
| S2 resolver validation, `dns on` before `tun on`, pooled path | IPv4 literal DoH, concurrent `rl-tun0`-bound query started before `tun on` entered TUN and used the pool with zero direct canary across the transition window (13 attempts, 11 entered, 2 bind-fail closed), UDP/TCP A/AAAA v4+v6 destination, no direct canary, exit TLS-only/no qname, empty SNI, decoy proxy 0 hits, no PolicyVersion bump, lease on-pool | PASS |
| S3 IPv6 literal resolver, default/custom path, resolver/exit change | IPv6 resolver, `/`→`/dns-query`, custom path, in-flight cancel/no replay with discriminating probe (SERVFAIL in 216ms, fixture `doh_slow_aborted` at 212ms with `context canceled`, old resolver exactly 1 query, 0 at new resolver, 0 direct; `05-slow-swap.txt`), exit switch invalidates upstream, no direct | PASS |
| S4 fail-closed matrix | persisted missing/invalid resolver (S5), NXDOMAIN/NODATA, malformed/wrong ID/wrong question, redirect/status/media-type, timeout, wrong IP SAN cert, GOAWAY/REFUSED_STREAM fixture HEADERS attempt counting (1 connection, 1 request attempt, 0 replay, SERVFAIL; `04-request-attempts.txt`), EDNS min(client,1232)/TC/TCP retry, no cache (failed-then-success + duplicate success = 2 upstream hits), dead exit, empty pool, IPv4-only exit with IPv6 resolver — zero direct canary in all rows | PASS |
| S5 live lifecycle | live `dns off/on` (`tun.configure` swap preserving UDP state, relay stays bound inert), TUN off/on, engine crash (no relay SERVFAIL, timeout, lease intact), persisted missing/invalid resolver SERVFAIL+unavailable/error+warning, helper restart/adopt rebinds relay+stale engine target fail-closed then recovers, concurrent `rl-tun0`-bound query started before adopt stayed fail-closed/entered TUN and used pool once ready with zero direct canary (11 attempts, 8 entered, 7 fail-closed, 1 pooled) | PASS |
| S6 policy/D13 | targeted/all-proxy/all-direct/stopped, all-direct no-exit fail-closed, `udp_mode` off/on-block/on-fallback independent + zero SOCKS UDP ASSOCIATE, warning placement top-level only, non-DNS TCP connection preserved across resolver change, DNS-only no PolicyVersion bump, stopped has no UDP/TCP DNS listener | PASS |
| S7 D21 + State-only backup/restore | query name/answer/resolver URL/exit name absent from log/state/status/dns/tun/doctor/diagnose/helper log/relay lease; resolver URL only in explicit `config get`/config file; log file empty at `logLevel:none`; backup excludes DNS config and restore leaves Config untouched | PASS |
| S8 engine.external | `dns on` refused `unsupported`/`dns_pool_unsupported`; persisted desired=pool → unavailable/error/`dns_pool_unsupported`; no TUN/listener UDP/TCP; resolv unchanged | PASS |
| S9 old helper/lease skew | old-helper fixture rejects `desired=on-pool` lease (no coverage); new engine+old helper DNS off phase-one enable omits DNS fields; persisted pool wish → unavailable/error/`dns_pool_unsupported`, no DNS fields sent | PASS |
| Gated tests / unit seams | shipped-binary acceptance cell (including desired=pool with mode stopped), gated real-core relay-bind-failure test, old-helper/lease skew unit tests, tray DNS offline unit coverage | PASS |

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

`gofmt -l` on the new/changed Go files returned empty; `bash -n` on `run.sh`
and `git diff --check` returned 0 (`89-tool-checks.txt`). The full
`go test -count=1 -p 1 -timeout=15m ./...` run passed in one clean run
(`90-full-go-test.txt`).

## Honest limits and coverage notes

- **systemd-resolved / LAN / app-DoH coverage** remains source-simulation only;
  no resolved daemon was run and `/etc/resolv.conf`, resolvectl, host firewall
  and host DNS were not changed. The documented per-link limitations (IPv4 UDP
  bypass, IPv6 UDP recapture, TCP failure), connected-subnet LAN bypass and
  app/browser DoH staying outside capture are limits, not PASS cells here.
- **R-25/D29 service-down window (~1.2 s):** the documented uncaptured direct
  window during TUN-service teardown/restart is recorded as an explicit limit,
  not counted as a fail-closed PASS; post-adopt fail-closed behavior was proven,
  including a concurrent `rl-tun0`-bound query through adopt.
- **Tray GUI** was not launched in this headless container; its DNS status
  line/toggle/D21 behavior is covered by the offline trayui unit tests and
  status/`dns status` payload checks.
- **Old helper** is a source-faithful protocol/lease fixture (historical helper
  binary was not rebuilt) plus unit seam tests; relay bind failure is injected
  at the documented `RelayFactory` seam with the real pinned core factory and
  system network in the gated test, because an ephemeral loopback bind cannot
  be forced externally without disturbing the container port space.
- **Transition-window probes** are bound to `rl-tun0` so attempts before the
  link exists fail closed at bind and attempts after the link appears enter
  TUN; they are not a claim about traffic sent before coverage exists at all.
  The non-loopback core outbound socket seen in phase-one is not a DNS listener;
  the loopback listener check distinguishes the inert relay pair from a serving
  forwarder.
- **D21 exit-name nuance:** DNS-selected exit/query/answer/resolver URL never
  appeared in log/status/dns status/tun status/doctor/diagnose/lease/relay or
  helper output. Imported pool records retain their `display_name` in
  `state.json`/State backups per the existing pool schema (§4.3/§5.1), which
  is pre-existing configuration data, not an observed DNS-selected exit.
- No public resolver, real-exit probe, private credential or host DNS/service
  change was performed.
