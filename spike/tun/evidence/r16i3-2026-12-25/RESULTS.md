# R16-I-3D runtime-proof results — 2026-12-25

**Base product revision:** `784de43e6e8e9a593344bb0c014b4c8cc93dd0fa` (D landed on
top of production A..C `e1df806a753d79fed214269905a6e56a303b752a`; this fix
round changes only the local harness/fixture, gated DNS acceptance tests/docs,
evidence and plan progress — production code is unchanged).

## Environment and scope

- Disposable `rl-tun-spike:base` containers on an `--internal` bridge with
  `172.31.77.0/24` and `fd00:77::/64` IPv6 subnet; no public resolver, real exit,
  subscription or credential was used. Both containers' `/etc/resolv.conf`
  stayed loopback-only (`127.0.0.1`) and hash-identical before/after.
- **S10 follow-up fixtures:** `doh-follow` local HTTPS/HTTP-1.1+HTTP/2
  listeners on B `:8450` and `:8451` with a generated local CA leaf covering
  `IP:172.31.77.20`, `IP:fd00:77::20`, `resolver-v2.r16i3d.test`,
  `redirect-v2.r16i3d.test` and `override-v2.r16i3d.test`; a mapped SOCKS exit
  fixture on B `:1083` receiving the unresolved domain target (ATYP 3) and
  resolving it only through the fixture map; a local canary DNS resolver on
  A `127.0.0.1:53` (UDP+TCP) that records any local resolution attempt. The
  product container had no public DNS or real TUN host state; container
  `/etc/resolv.conf` was never edited.
- **Evidence files:** `matrix.tsv` (**812 PASS / 0 FAIL / 0 BLOCKED**),
  `probes.tsv`, `00-versions.txt`, `01-setup.txt`..`06-followup-status-doctor.txt`,
  gated test outputs `80-gated-internal-tun.txt`, `81-gated-acceptance.txt`,
  `82-tray-dns.txt`, full-suite `90-full-go-test.txt`, race `91-race-test.txt`,
  tool/guard checks `89-tool-checks.txt`, cleanup `99-final-cleanup.txt`.
- **Existing-harness changes for follow-up:** invalid hostname shapes replace
  the old "hostname resolver rejected" cell; persisted invalid resolver uses
  `https://localhost/dns-query` (a rejected single-label hostname URL, not a
  loopback literal); the legacy self-redirect fixture asserts
  `dns_resolver_redirect_invalid` instead of the old pool-unavailable
  downgrade; a persisted invalid server-name pair cell is present. Existing
  S0–S9 relay/TUN/lease/status/D21 cells were preserved and re-run.
- **Host-safety guard:** the gated shipped-binary acceptance DNS cells require
  `RL_ACCEPT_DNS_TEST=1` plus the container-only `RL_ACCEPT_DNS_ISOLATED=1`
  marker (set only by the harness `--network none --init --user 1000:1000`
  invocation), skip without them, and refuse if
  `/run/routelatch-tun/control.sock` or `/etc/routelatch/tun.json` exists.
  `89-tool-checks.txt` records the ordinary skip and the refusal with a
  simulated helper socket.

## Result summary

`matrix.tsv`: **812 PASS, 0 FAIL, 0 BLOCKED** (S10 adds 451 PASS).

| Group | PASS | Result |
| --- | --- | --- |
| S0–S7 regression | 333 | default off, phase-one direct, resolver validation, IPv6/paths, fail-closed matrix, live lifecycle, policy/D13, S7 D21/backup — unchanged PASS plus non-vacuous S7 file/log assertions |
| S8/S9 | 26 | `engine.external` exclusion and old-helper/lease skew — unchanged PASS |
| S10 follow-up runtime proof | 451 | PASS (below) |
| Standalone gated rows | 2 | shipped-binary DNS acceptance cells (R16-I-1F/R16-I-3D) and tray DNS offline unit — PASS |
| **Total** | **812** | 333 + 26 + 451 + 2 |

Gated rows embedded in the S5/S9 groups cover the internal/tun real-core relay
bind-failure seam and old-helper/lease unit seams; the raw gated outputs are
`80-gated-internal-tun.txt`, `81-gated-acceptance.txt` and
`82-tray-dns.txt`.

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
  parent-relative, OWS-trimmed `Location`, absolute-path, network-path and
  absolute-URL `Location` resolution covered; a 302 with a 2 MiB chunked body
  is bounded/discarded and followed over a fresh final hop with the fixture
  observing an incomplete body write (not drained); 300 is not followed and
  keeps `dns_pool_unavailable`.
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
  remains the only display. `diagnose` was run briefly in targeted mode and
  returned `ok=true` with an eligible direct probe proposal (not
  `policy_denied`), then mode was restored to all-proxy; log_level was set to
  `info` for S10, a failure while the override was active produced a non-empty
  `dns.upstream_failed` line without canaries, and the final log scan asserts
  non-empty `dns.upstream_failed` and `diagnose: kind=direct eligible=true`
  lines; state/lease/backup/helper-log/engine-log scan targets were asserted
  non-empty. S7 remains at `log_level=none` where the log file exists and is
  empty by design (its file/content emptiness is asserted; non-empty log
  redaction is covered in S10).
- **Dead pool:** stopping all local SOCKS exits yields SERVFAIL,
  `actual=unavailable`/`state=error`/`dns_pool_unavailable`, zero direct DNS and
  zero local canary hits; lease stays on-pool/pool; after restart + `dns off/on`
  the hostname resolver recovers; relay target stayed bound across all DNS-only
  swaps; lease token remains `on-pool`; PolicyVersion unchanged across
  resolver/server-name clears/sets and `dns off/on` (State restore and the
  explicit targeted/all-proxy diagnose-mode switches are separate mode/restore
  mutations, accounted for before the recovery check).
- **Explicit swap windows:** transition probes bound to `rl-tun0` ran across
  server-name clear, hostname-resolver change, and IP-override clear; every
  entered probe was answered via pool with zero direct DNS canary and zero
  `failed_closed`/bind-fail entries; no PolicyVersion bump.

## Checks executed

```sh
# R16-I-3D disposable loopback harness (new evidence; includes the
# container-only gated cells):
spike/tun/r16i3/run.sh
# -> 812 PASS / 0 FAIL / 0 BLOCKED; gated internal/tun, acceptance and tray cells pass.

# Full suite (exact test/overlay flags), isolated container --network none,
# uid 1000, --init, repo read-only, pinned overlay:
docker run --rm --init --user 1000:1000 --network none \
  -v "$WT:/repo:ro" -v <tmp>/full-build:/repo/.build \
  -v <tmp>/full-gocache:/gocache -v <tmp>/full-home:/home/test \
  -w /repo -e HOME=/home/test \
  -e PATH=/repo/.toolchain/go/bin:/usr/sbin:/usr/bin:/sbin:/bin \
  -e GOTOOLCHAIN=local -e GOMODCACHE=/repo/.toolchain/modcache \
  -e GOCACHE=/gocache -e CGO_ENABLED=0 \
  -e GOFLAGS="-modfile=/repo/.build/xray-core/overlay.mod -mod=readonly -trimpath -overlay=/repo/.build/xray-core/overlay.json" \
  rl-tun-spike:base go test -count=1 -p 1 -timeout=15m ./...
# -> all 34 tested packages ok (acceptance 139.719s; full output 90-full-go-test.txt).

# Race checks (isolated network-none container, uid 1000, --init, CGO_ENABLED=1):
go test -race -count=1 ./internal/contract ./internal/dnsforwarder ./internal/pool ./internal/control ./cmd/routelatch
RL_ACCEPT_DNS_TEST=1 RL_ACCEPT_DNS_ISOLATED=1 go test -race -count=1 -v -run \
  '^(TestR16I1FCLIStatusD21BackupAndMapping|TestR16I3DDNSFollowupCLIStatusD21Backup)$' \
  ./internal/acceptance
go test -race -count=1 -run '^$' ./spike/tun/r16i3/fixture
# -> changed-package units pass under race instrumentation; the gated acceptance
#    run instruments the acceptance test process while TestMain's product binary
#    is built by plain `go build` (not race-instrumented); the fixture package has
#    no tests, so its -race line is compile-only (`-run '^$'`). 91-race-test.txt.

# Tool/guard checks (89-tool-checks.txt): gofmt -l empty, bash -n run.sh OK,
# git diff --check clean, go vet changed packages exit 0; gated acceptance skips
# without RL_ACCEPT_DNS_ISOLATED=1 and refuses when a fixed helper artifact exists.
```

## Honest limits and notes

- **Full-suite environment:** because this workstation has a live host RouteLatch
  service/helper socket, the full suite and gated acceptance cells were run in
  an isolated `--network none` container as uid 1000 with `--init` (no host
  helper socket, no host network, no host DNS; xrayexec cleanup needs PID 1
  reaping). Earlier non-init/pre-init container runs showed only environment
  failures (root permission-bypass tests, missing PID-1 reaping, host-path
  overlay mismatch), not product failures; the final run is green.
- **Host incident disclosure and guard:** one early gated acceptance run from the
  D session was executed directly on the host before isolation was enforced and
  briefly configured the live host helper lease (on-pool) through its shared
  socket. It was restored immediately via the installed `/usr/bin/routelatch dns
  off`; host status is `dns direct/off`, TUN `on`, lease `desired=on`/
  `dns_mode=direct`, and host `rl-tun0` route count stayed 3/3. No host
  `/etc/resolv.conf`, host config or host network/desktop setting was edited;
  all evidence in this directory was produced with disposable containers/netns
  only. The D-owned gated acceptance
  cells now require the container-only marker and refuse host helper artifacts;
  this fix-round evidence was produced in isolated containers.
- **Exit-side resolution is simulated by a fixture map:** S10 proves the
  product sent an unresolved `DestDomain` (SOCKS ATYP 3) through the pool exit
  and performed zero local lookups; it does not claim to test a real exit's DNS
  resolver or any public resolver/real-exit probe (not authorized). Trust in
  the configured resolver/exit remains as specified.
- **Diagnose/log coverage limits:** the S10 `diagnose` cell proves a real
  successful diagnose/proposal and checks D21 canaries absent from its output;
  the redirect `Location` canary is not passed as a diagnose destination (the
  diagnose surface does not perform DoH redirects), and helper/lease runtime
  surfaces are covered by the container harness while tray is covered by the
  offline tray unit. The log scan is at `info` (the highest level with logging
  calls in the current control logger; `debug` adds no extra log statements);
  S7 at `none` only asserts the expected empty file/content.
- **Race scope:** `-race` unit/integration instrumentation covers the changed
  packages' tests and the acceptance test process; the shipped product binary
  in the gated acceptance cell is built without `-race`, and the fixture package
  is compile-checked only because it has no test files. No runtime race proof
  is claimed for the product binary or fixture process.
- **Applying-window observability:** runtime transition probes and in-flight
  resolver-change evidence show no direct fallback and no PolicyVersion bump;
  the short `state=applying` pause itself is asserted by control unit tests with
  the swap hook rather than sampled at CLI cadence (existing S3 slow-query
  cancellation still covers resolver-change cancellation at runtime).
- **No E/release/push/tag** was performed; independent review/testing is left to
  the orchestrator; `internal/trayui` and units A/B/C production files were not
  edited.
- No public resolver, real-exit probe, subscription or credential was used;
  host `rl-tun0` routes and host containers/networks/workdirs remained clean
  (`99-final-cleanup.txt`).
