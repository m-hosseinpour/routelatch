# R16-I-3D runtime-proof results — 2026-12-25

**Base product revision:** `e1df806a753d79fed214269905a6e56a303b752a` (units A..C
landed; production code unchanged by D — this change adds only the local
harness/fixture, gated tests, evidence and plan progress record).

## Environment and scope

- Disposable `rl-tun-spike:base` containers on an `--internal` bridge with
  `172.31.77.0/24` and `fd00:77::/64` IPv6 subnet; no public resolver, real exit,
  subscription or credential was used. Both containers' `/etc/resolv.conf`
  stayed loopback-only (`127.0.0.1`) and hash-identical before/after.
- **S10 follow-up fixtures (new):** `doh-follow` local HTTPS/HTTP-1.1+HTTP/2
  listeners on B `:8450` and `:8451` with a generated local CA leaf covering
  `IP:172.31.77.20`, `IP:fd00:77::20`, `resolver-v2.r16i3d.test`,
  `redirect-v2.r16i3d.test` and `override-v2.r16i3d.test`; a mapped SOCKS exit
  fixture on B `:1083` receiving the unresolved domain target (ATYP 3) and
  resolving it only through the fixture map; a local canary DNS resolver on
  A `127.0.0.1:53` (UDP+TCP) that records any local resolution attempt. The
  product container had no public DNS or real TUN host state; container
  `/etc/resolv.conf` was never edited.
- **Evidence files:** `matrix.tsv` (783 PASS / 0 FAIL / 0 BLOCKED), `probes.tsv`,
  `00-versions.txt`, `01-setup.txt`..`06-followup-status-doctor.txt`, gated test
  outputs `80-gated-internal-tun.txt`, `81-gated-acceptance.txt`,
  `82-tray-dns.txt`, full-suite `90-full-go-test.txt`, race `91-race-test.txt`,
  tool checks `89-tool-checks.txt`, cleanup `99-final-cleanup.txt`.
- Existing harness cells were updated only where the follow-up contract changed
  them: invalid hostname shapes replace the old "hostname resolver rejected"
  cell; persisted invalid resolver uses a still-invalid loopback literal; the
  legacy self-redirect fixture now asserts `dns_resolver_redirect_invalid`
  instead of the old pool-unavailable downgrade; a persisted invalid
  server-name pair cell was added. Existing S0–S9 relay/TUN/lease/status/D21
  cells were preserved and re-run.

## Result summary

`matrix.tsv`: **783 PASS, 0 FAIL, 0 BLOCKED** (S10 adds 427 PASS).

| Group | PASS | Result |
| --- | --- | --- |
| S0-S7 regression | 325 | default off, phase-one direct, resolver validation, IPv6/paths, fail-closed matrix, live lifecycle, policy/D13, D21/backup — unchanged PASS |
| S8/S9 | 26 | `engine.external` exclusion and old-helper/lease skew — unchanged PASS |
| S10 follow-up runtime proof | 427 | PASS (below) |
| Gated tests / seams | 5 | gated real-core relay-bind failure, old-helper/lease unit seams, shipped-binary acceptance cells (R16-I-1F updated + R16-I-3D), tray DNS unit — PASS |

### S10 coverage (local/loopback only)

- **Hostname resolver only at exit:** `https://Resolver-V2...` canonicalizes to
  lowercase; product request uses hostname Host/`:authority` + SNI; exit SOCKS
  fixture observes `resolver-v2.r16i3d.test:8450` as ATYP 3 (domain) and maps
  it on the exit side; local canary DNS receives **0 hits**; both `/etc/resolv.conf`
  hashes unchanged.
- **Server-name override:** IP resolver + canonical override sets SNI/cert/Host on
  the configured IP dial; absent override keeps IP authority/empty SNI; same-
  origin path redirect keeps override; different port/hostname redirect drops it
  (target uses IP/no-SNI or its own hostname SNI/Host); non-DNS echo connection
  survives the DNS-only server-name change; config-set echoes hide both values;
  override rejected with hostname/missing resolver; hostname resolver rejected
  while override stored; State-only backup carries neither key/value and restore
  leaves Config untouched.
- **Bounded redirects:** all 301/302/303/307/308 followed as POST with same
  one-shot body hash, Content-Type/Accept, Host/`:authority`, fresh connection
  and fresh TLS handshake per hop; 3 redirects (4 requests) succeeds; 4th
  redirect fails `dns_resolver_redirect_invalid` after exactly 4 requests; relative,
  parent-relative, absolute-path, network-path and absolute-URL `Location`
  resolution covered; 300 is not followed and keeps `dns_pool_unavailable`.
- **Canonical path and visited loop:** omitted/root path -> `/dns-query`;
  `/a/../b/./c%2e%2f%2F/` -> `/b/c%2E%2F%2F/` (dot removal, literal `%2e`,
  uppercase hex); `/x/%2e%2e/y/` preserved; `/a/.` -> `/a/`; redirect target
  actual target equals its canonical path; canonical-equivalent loops, hex-case
  loop, default-path loop, A->B->A loop reject before the next request; trailing
  `/dns-query` vs `/dns-query/` are distinct and not a loop.
- **Shared timeout and failure mapping:** redirect first hop 2.2 s then second
  hop held to the shared ~3.5 s deadline; query SERVFAILs within measured
  ~3–4.8 s, fixture logs abort of hop 2, no retry/third request; target HTTP 500
  -> `dns_pool_unavailable`; target certificate/SAN failure ->
  `dns_resolver_tls_invalid` with no HTTP request to target; missing/multiple/
  empty Location, non-HTTPS/uppercase scheme, query/fragment/userinfo, forbidden
  IP/port/numeric/bad hostname, backslash all `dns_resolver_redirect_invalid`
  with exactly one initial request and no downgrade to `dns_pool_unavailable`.
- **Status/doctor/D21:** `dns_resolver_redirect_invalid` reaches
  `status.dns.last_error`, top-level `status.warnings`, `dns status` wrapper
  (no inner warnings), and `doctor`; resolver URL/hostname, override, redirect
  target/Location canaries absent from status/dns status/tun status/doctor/
  diagnose/log/state/lease/helper/engine logs and State backup; `config get`
  remains the only display.
- **Dead pool:** stopping all local SOCKS exits yields SERVFAIL,
  `actual=unavailable`/`state=error`/`dns_pool_unavailable`, zero direct DNS and
  zero local canary hits; lease stays on-pool/pool; after restart + `dns off/on`
  the hostname resolver recovers; relay target stayed bound across all DNS-only
  swaps; lease token remains `on-pool`; PolicyVersion unchanged across
  resolver/server-name clears/sets and `dns off/on` (State restore itself may
  bump PolicyVersion, noted separately).
- **Explicit swap windows:** transition probes bound to `rl-tun0` ran across
  server-name clear, hostname-resolver change, and IP-override clear; every
  entered probe was answered via pool with zero direct DNS canary and zero
  `failed_closed`/bind-fail entries; no PolicyVersion bump.

## Checks executed

```sh
# R16-I-3D disposable loopback harness (new evidence):
spike/tun/r16i3/run.sh
# -> 783 PASS / 0 FAIL / 0 BLOCKED; gated internal/tun, acceptance and tray cells pass.

# Full suite (exact test/overlay flags), isolated container --network none,
# uid 1000, --init, repo read-only, pinned overlay:
docker run --rm --init --user 1000:1000 --network none \
  -v "$PWD:/repo:ro" -v <tmp>/full-build:/repo/.build \
  -v <tmp>/full-gocache4:/gocache -v <tmp>/full-home4:/home/test \
  -w /repo -e HOME=/home/test \
  -e PATH=/repo/.toolchain/go/bin:/usr/sbin:/usr/bin:/sbin:/bin \
  -e GOTOOLCHAIN=local -e GOMODCACHE=/repo/.toolchain/modcache \
  -e GOCACHE=/gocache -e CGO_ENABLED=0 \
  -e GOFLAGS="-modfile=/repo/.build/xray-core/overlay.mod -mod=readonly -trimpath -overlay=/repo/.build/xray-core/overlay.json" \
  rl-tun-spike:base go test -count=1 -p 1 -timeout=15m ./...
# -> all 34 tested packages ok (acceptance 128.110s; full output 90-full-go-test.txt).

# Race on changed packages (isolated network-none container, gated acceptance cells):
RL_ACCEPT_DNS_TEST=1 go test -race -count=1 -v -run \
  '^(TestR16I1FCLIStatusD21BackupAndMapping|TestR16I3DDNSFollowupCLIStatusD21Backup)$' \
  ./internal/acceptance
go test -race -count=1 -run '^$' ./spike/tun/r16i3/fixture
# -> PASS; 91-race-test.txt.

# Tool checks (89-tool-checks.txt): gofmt -l empty, bash -n run.sh OK,
# git diff --check clean, go vet changed packages exit 0.
```

## Honest limits and notes

- **Full-suite environment:** because this workstation has a live host RouteLatch
  service/helper socket, the full suite and gated acceptance cells were run in
  an isolated `--network none` container as uid 1000 with `--init` (no host
  helper socket, no host network, no host DNS; xrayexec cleanup needs PID 1
  reaping). Earlier non-init/pre-init container runs showed only environment
  failures (root permission-bypass tests, missing PID-1 reaping, host-path
  overlay mismatch), not product failures; the final run is green.
- **Host incident disclosure:** one early gated acceptance run was executed
  directly on the host before isolation was enforced and briefly configured the
  live host helper lease (on-pool) through its shared socket. It was restored
  immediately via the installed `/usr/bin/routelatch dns off`; host status is
  `dns direct/off`, TUN `on`, lease `desired=on`/`dns_mode=direct`, and host
  `rl-tun0` route count stayed 3/3. No host `/etc/resolv.conf`, host config or
  host network/desktop setting was edited; all later proofs used disposable
  containers/netns only.
- **Exit-side resolution is simulated by a fixture map:** S10 proves the
  product sent an unresolved `DestDomain` (SOCKS ATYP 3) through the pool exit
  and performed zero local lookups; it does not claim to test a real exit's DNS
  resolver or any public resolver/real-exit probe (not authorized). Trust in
  the configured resolver/exit remains as specified.
- **Applying-window observability:** runtime transition probes and in-flight
  resolver-change evidence show no direct fallback and no PolicyVersion bump;
  the short `state=applying` pause itself is asserted by control unit tests with
  the swap hook rather than sampled at CLI cadence (existing S3 slow-query
  cancellation still covers resolver-change cancellation at runtime).
- **No E/release/push/tag** was performed; independent review/testing is left to
  the orchestrator; `internal/trayui` and units A/B/C files were not edited.
- No public resolver, real-exit probe, subscription or credential was used;
  host `rl-tun0` routes and host containers/networks/workdirs remained clean
  (`99-final-cleanup.txt`).
