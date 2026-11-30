# R16-J-6 — A18 acceptance matrix and evidence

**Date:** 2026-11-30
**Repository/revision:** product tree `be630ef` (`main`) plus this unit's
test-only changes (`internal/frontend/udp_matrix_test.go`,
`internal/control/udp_d21_test.go`, `internal/tun/udp_matrix_integration_test.go`),
which were later committed unchanged as `ca4b174`. The product code under test is
identical in both revisions and no product code changed; nothing was committed or
released by this unit.
**Scope:** A18/`docs/contracts.md` §11.9 rows 1–20, with a disposable privileged
container for the TUN rows and offline loopback/TEST-NET fixtures for the rest. No
host route, DNS, firewall, interface, service or persisted RouteLatch data was
touched. J-5 already spent the authorized real-pool window; no real exit was dialed
here.
**Verdict:** every row has runtime or recorded evidence. **No product defect was
found inside the UDP pilot scope**, so no product code was changed. Two evidence
gaps remain explicit, not silently passed: no real exit has been observed carrying
UDP (J-5: 0/10), and tray D21 is structurally covered by its status source rather
than by a destination-carrying tray fixture.

## 1. Environment

| Item | Observed |
| --- | --- |
| Host | Ubuntu 26.04.1, kernel `7.0.0-44-generic`, Go `1.27.4 linux/amd64`, `GOTOOLCHAIN=local` |
| Core | pinned Xray `v1.260327.1-0.20261109052709-676eaf66f8f0` through `scripts/xray-overlay.sh` |
| Container | `rl-tun-spike:base` (Ubuntu 26.04.1, image `sha256:cbf0ea96…`), `--privileged --network bridge`, `CapEff 000001ffffffffff`, `/dev/net/tun` present, one own network namespace |
| TUN baseline | container default route `172.17.0.1 dev eth0` before/after; the fixture swaps it to its veth and restores it in cleanup |
| Build | `GOFLAGS="-modfile=.build/xray-core/overlay.mod -overlay=.build/xray-core/overlay.json"` for every command |
| Evidence commands | `go test -modfile=… -mod=readonly -overlay=…`; the TUN command additionally needs `RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1`, root, `CAP_NET_ADMIN`, `/dev/net/tun` and `ip` |

## 2. A18 row-by-row acceptance

Verdicts: **PASS** = the row's minimum check has runtime or recorded evidence;
**PASS with limit** = the documented pilot limit is part of the acceptance and is
named; **NOT RUN** = no evidence. No row is NOT RUN.

| # | Verdict | Concrete evidence |
| --- | --- | --- |
| 1 | PASS | `TestUDPAssociateDirectRelaysAndReplies` (ASSOCIATE accepted), J-3 gated `on-block/engine-down` (3 datagrams dropped, `blocked_engine_down=3`, `tun_udp_blocked`), J-3 `on-block/pool-ip` + `pool-quic-domain`, `TestUDPOnBlockPoolLimitDropsWithoutDirect`, `TestUDPHysteria2WithoutSidecarIsBlockedCapability`, `TestUDPPayloadLimitBlockAndFallback/on-block`; A12/A17 remain the TCP/HTTP acceptance records and the full suite still passes them. |
| 2 | PASS | J-3 `off/direct-and-0x07`, `off/latency`, `off` IPv6; `TestUDPAssociateOffRefusedWithoutRelay`; `TestUDPDirectWarnOnlyWithCoverage`; status shows `tun.udp=direct` and `udp_direct`; no pool/engine call in the off path. |
| 3 | PASS | J-3 `on-block/pool-ip`, `pool-quic-domain` (RFC 9001 Initial carried through the VLESS exit; sink SHA matched), `pool-ipv6`; `TestUDPPolicySniffedDomainKeepsIPDialTarget` (policy domain, dial target still the header IP); `TestUDPAllProxyRouteMatrix` local/LAN direct; `TestUDPRelayPortIsSelfAndCannotLoop`; J-3 DNS/53 and `TestUDPDNS53AlwaysDirect`. |
| 4 | PASS | `TestUDPOnFallbackPoolLimitGoesDirectOnce`, `TestUDPOnFallbackCapabilityGapGoesDirect`, `TestUDPPayloadLimitBlockAndFallback/on-fallback`, `TestUDPOnFallbackMigrationKeepsOneHandle`, `TestUDPOnFallbackRetainsECHReason`; TCP fail-closed is the existing A12/failover matrix, unchanged and green in the full suite. |
| 5 | PASS | `TestQUICSnifferECHIsIPOnly`, `TestQUICSnifferSplitClientHello`, `TestQUICSnifferOutOfOrderCrypto`, `TestQUICSnifferDatagramBudget`, `TestQUICSnifferByteBudget`, `TestQUICSnifferDeadline`, `TestQUICSnifferRejectsNonIdentities`; frontend `TestUDPECHIdentityReason` (`udp_ech_ip_only`), `TestUDPSplitInitialBuffersUntilDomain`, `TestUDPOnFallbackRetainsECHReason`; no outer/cover SNI is accepted by the sniffer. |
| 6 | PASS | New `TestUDPAllProxyRouteMatrix`: all-proxy on-block pool→engine; limitation→`blocked_pool` + `udp_blocked`; on-fallback pool→engine and limitation→one direct fallback; all-direct→direct; local/LAN→direct; stopped policy→no route. `TestUDPDNS53AlwaysDirect`; off is J-3; `TestStoppedAndAllDirectDoNotClaimUDPCoverage`. |
| 7 | PASS | `TestUDPOnBlockPoolLimitDropsWithoutDirect` (`blocked_pool`, no direct), `TestUDPOnFallbackPoolLimitGoesDirectOnce`, `TestUDPFlowUnknownExitIsPoolUnavailable`, `TestUDPFlowAmbiguousFailureDoesNotCache` (no capability/Healthy), `TestSocks5UDPRefusalCodesCacheOnlyExplicitRefusals`, `TestSelectUDPExitSharesSelectionAndFence` (manual pin returned unchanged); off path J-3; TCP fail-closed unchanged. |
| 8 | PASS with documented gaps | `TestUDPTransportMatrix`: VLESS and Trojan over raw/TLS/ws/gRPC on IPv4 and IPv6, 1200/1400/1472(v4)/1452(v6) carried; `TestUDPVisionUDP443Fixture`; `TestUDPFlowThroughPinnedCore`; all `TestSocks5UDPExit*`; `TestHysteria2UDPRealSidecarBinary` and the sidecar/refusal tests; `TestUDPStaticGapMatrix` keeps XHTTP and plain-Vision/443 as documented capability gaps; new `TestUDPOversizePayloadMatrix` covers 1473/1500 v4 and 1453/1500 v6 in both `on-block` (no route, `blocked_payload`) and `on-fallback` (one direct attempt, then drop). |
| 9 | PASS (applying window documented, not stopwatch-measured) | J-3 TUN matrix (modes, engine kill, same-source-port flow on switch/recovery, IPv6, service restart, Quit order in `TestTunEngineIntegration`); new gated `tun/disable-enable-active-flow` (active UDP flow, `tun off`, helper exit, `tun on`, fresh flow proxied); `TestConfigureFlushTimeoutUsesPinnedBound`, `TestConfigureFlushFailureRollsBackRoute`, `TestConfigureRollbackFailureLeavesMismatch`, `TestConcurrentStatusSeesApplyingAndKnownRoute`, `TestConfigureReportsApplyingThenApplied`, `TestUDPFlushBoundIsPinned`. |
| 10 | PASS | `TestUDPModeSwitchOffClosesAndRefuses`, `TestUDPModeFallbackToBlockClosesFallbackFlows`, `TestUDPAssociationCloseClosesFlows`, `TestUDPFlowSweepAndAssociationCloseReleaseFlows`, `TestUDPSweepKeepsFallbackFlowByReason`, `TestRouteKeepMatchesUDPFallbackReason`, `TestUDPFragDroppedAndCounted`, new `TestUDPSameSourceDistinctDestinationsAreSeparateFlows`; registry `CloseReport` tests; J-3 `flushed_flows` increase on every switch. |
| 11 | PASS with one source-inspected surface | New `TestUDPD21CanaryAcrossStateLogBackupStatus` (canary in the in-memory registry only; absent from status, snapshot/state, log and backup files); `TestUDPStatusAndStateDoNotExposeDestination`, `TestUDPWarningsUseFixedWindowAndNoDestination`, `TestStatusWarningsDoNotCarryUDPDestinations`, `TestUDPFlowCloseIsRedactedAndIdempotent`; helper/lease `TestStatusCarriesNoDestination`, `TestProbeLeaseAndStatusCarryNoDestination`; full `internal/trayui` suite passes and `statusFromData` copies only mode/count/enum fields (no destination field exists). Rows are capped/expiring: `TestUDPCapabilityCacheTTLSizeAndIsolation`, `TestUDPIdleExpiryClosesFlow`, `TestUDPFlowCapDropsInsteadOfGrowing`. |
| 12 | PASS | `TestUDPAssociationSourceBindingRejectsForgedDatagrams` (foreign source port rejected), `TestUDPAssociationPinsFirstWildcardSource` (first wildcard source pinned), `TestUDPAssociateRejectsForeignSourceAddress` (foreign source IP refused before a relay exists), new `TestUDPAssociationCapPerPeer` (512th+ association refused with no relay socket), `TestUDPPerAssociationFlowCapDrops`, `TestUDPGlobalFlowCapDrops`. |
| 13 | PASS (sample executed; negative result) | J-5 `spike/tun/R16-J-5-REAL-POOL.md`: 10 exits (8 Trojan/2 VLESS, all ws+tls), 30 synthetic STUN datagrams within D42 caps, **0 carried**, all ambiguous timeouts, no capability entry, no health/ranking/cooldown change; targeted direct control passed in 96.4 ms. No real-exit UDP coverage is claimed. |
| 14 | PASS | J-3 live `config set udp_mode` + status/TUN status fields/warnings; `TestConfigSetUDPModeValidInvalidAndPersists`, `TestConfigSetUDPModeRollsBackOnPersistFailure`, `TestConfigSetUDPModeConfiguresTunBeforePersist`, `TestConfigSetUDPModeOldRuntimeIsUnsupported`, `TestStatusUDPCountersOwnerAvailability`, `TestStatusShowsUDPModeRollbackMismatch`, `TestStatusUDPWarningsWindowAndStatics`, `TestStatusUDPDirectUnexpectedAndMismatch`, `TestStatusUDPEngineDownWindows`, `TestStatusUDPOnBlockEngineDownSurvivesRecovery`; helper/engine skew is the old-runtime/old-helper pair; zero destination is `TestTunStatusDataWarningsAreSafe`. |
| 15 | PASS with memory-note | Gated `TestUDPFlowCapDropsInsteadOfGrowing` (one peer, 1024 source ports, cap + `dropped_caps`), `TestUDPIdleTimeoutClosesFlow` (120 s overlay reaper), `TestUDPFlushClosesFlowsAndReleasesQueue`, `TestUDPInputAfterCloseCreatesNoFlow`; new `TestUDPManySourceFloodIsBoundedAndReleases` (288 destinations → 256-flow per-association cap, overflow counted, sweep releases all flows and returns to baseline goroutines); `udp_mode` switch and engine/service restart are J-3. No RSS sampler was added; bounded caps plus the goroutine check are the leak evidence. |
| 16 | PASS | `README.md` (UDP `on-block`/`on-fallback`/`off`, ECH/IP-only, 200 ms removal, 1472/1452 pool cap with uncapped direct LAN/DNS, per-exit limitation, engine-down fail-open in `on-fallback`, host-wide limit, explicit XUDP-only exception); `docs/contracts.md` §11. |
| 17 | PASS | New `TestUDPExplicitDomainHeaderUsesDomain` (pool: flow key/policy/dial all the header domain, no sniff; direct: same domain reaches the local direct dialer); `TestUDPPolicySniffedDomainKeepsIPDialTarget` (TUN: sniffed domain is policy only, dial target stays the header IP); `TestSocks5UDPExitDomainTargetAndSizes` (SOCKS5 exit domain framing). |
| 18 | PASS | `TestUDPOnFallbackMigrationKeepsOneHandle` (one handle, `Decision.Route=direct`, reason `udp_direct_fallback`, exit cleared, warning), `TestUDPOnFallbackPoolLimitGoesDirectOnce`, `TestUDPOnFallbackCapabilityGapGoesDirect`, `TestUDPOnFallbackRetainsECHReason` (ECH/IP-only keeps `udp_ech_ip_only`, zero `policy_fallbacks`, no fallback warning), `TestUDPSweepKeepsFallbackFlowByReason`; TCP remains fail-closed. |
| 19 | PASS | New `TestUDPOnFallbackDirectWriteFailureDropsAndCounts` (normal-size fallback direct write rejected → exactly one `blocked_direct_rejected`, flow closed, no proof, no retry); `TestUDPOnFallbackOversizeDropsOnce` (bounded oversize drop, no double count); `TestUDPFragDroppedAndCounted`; `TestUDPFlowAmbiguousFailureDoesNotCache` (no capability/Healthy); J-5 showed no TCP health/ranking change from silent UDP loss. |
| 20 | PASS | J-3: on-fallback engine kill→direct in 976 ms (<2 s), `engine_down{route=direct}`, `udp_last=direct`, window survives a helper restart, warning `udp_direct_engine_down` rebuilt from lease after recovery; on-block engine kill→`rl-block` in 614–644 ms, 3 drops, `blocked_engine_down`, `tun_udp_blocked`; `TestStatusUDPEngineDownWindows`, `TestStatusUDPOnBlockEngineDownIsBlockedNotDirect`, `TestStatusUDPOnBlockEngineDownSurvivesRecovery`; off is always direct (J-3). |

## 3. What was newly executed in this unit

- **Row 6:** `TestUDPAllProxyRouteMatrix` (all-proxy/all-direct/local/LAN/stopped at the frontend boundary).
- **Row 8:** `TestUDPOversizePayloadMatrix` for the previously unexecuted 1473/1500 v4 and 1453/1500 v6 cells.
- **Row 9:** gated `TestTunEngineUDPMatrix/tun/disable-enable-active-flow`, plus the existing rollback/applying unit tests re-run against the current code.
- **Row 10:** `TestUDPSameSourceDistinctDestinationsAreSeparateFlows`.
- **Row 11:** `TestUDPD21CanaryAcrossStateLogBackupStatus`; state/log/backup/status runtime, helper lease/status runtime, tray source/status tests.
- **Row 12:** `TestUDPAssociationCapPerPeer`.
- **Row 15:** `TestUDPManySourceFloodIsBoundedAndReleases` (bounded flood + goroutine release).
- **Row 17:** `TestUDPExplicitDomainHeaderUsesDomain`.
- **Row 18:** `TestUDPOnFallbackRetainsECHReason`.
- **Row 19:** `TestUDPOnFallbackDirectWriteFailureDropsAndCounts`.

Rows proved earlier and deliberately not re-proved: J-3 TUN route/engine-kill/flush
(rows 2, 3, 9, 10, 14, 20 and parts of 1/4), J-4 transport/exit/payload matrix
(row 8 and parts of 3/5/7/17/18), and J-5 real-pool sample (row 13). The relevant
tests were still re-run with the current tree (see §5).

## 4. Defects

None found. The new tests did not expose a product defect in the frontend, engine,
control, TUN/route or patch paths, so no product or patch hunk was changed. The
only code additions are the tests listed above and one gated subtest. A candidate
was checked while writing the D21 test: the status surface deliberately filters
`udp_direct_fallback` unless listeners are open and the mode is `on-fallback`;
that is the documented behaviour, so the test configures those conditions rather
than treating the filtered warning as a bug.

## 5. Checks

Run with the overlay build wrapper after the test additions:

- `gofmt -l internal cmd` — clean
- `go build ./...` — pass
- `go vet ./...` — pass
- `go test -count=1 ./...` — pass (acceptance 118.459 s; engine 11.866 s; frontend 4.514 s; control 1.560 s; tun 1.462 s)
- `go test -count=1 -race ./internal/engine ./internal/frontend ./internal/control ./internal/tun` — pass (31.958 s / 5.766 s / 4.333 s / 2.564 s)
- Gated TUN: `TestTunIntegration`, `TestTunEngineIntegration` and `TestTunEngineUDPMatrix` all pass in the disposable container (11.436 s); the new subtest passes in 0.42 s and the full matrix in 9.56 s.

## 6. Limits and not-run items

These are documented pilot limits, not silent passes:

- **Real-exit UDP carry:** not demonstrated. J-5's 10-exit sample carried 0/30 datagrams; re-sampling needs a new authorized D42 window and an exit known to enable UDP.
- **Real hysteria2/QUIC server, real UDP/443 source port, XHTTP, general h3:** not run; XHTTP is a documented capability gap, the others are outside the demonstrated matrix. The hysteria2 sidecar handoff (`mixed` inbound) was re-run with the real pinned binary.
- **Row 8 IPv6 1453/1500:** now runtime-covered by `TestUDPOversizePayloadMatrix`; the earlier "source-inferred only" note no longer applies to that cell.
- **Row 15 memory:** no RSS/allocation sampler; evidence is the bounded flow/queue table, counted drops, and post-sweep goroutine return to baseline.
- **Row 11 tray:** no destination field exists in the tray status type; the canary was exercised through status/state/log/backup and helper lease/status, and the full tray suite passed. This is the one surface whose D21 evidence is structural/source-inspected rather than a destination-carrying tray fixture.
- **TUN `applying` wall-clock:** the 500 ms bound is enforced by the pinned-bound/rollback tests and the gated configure completed without a timeout; no separate stopwatch sample was recorded for the applying window.

## 7. Evidence

- `spike/tun/evidence/r16j6-2026-11-30/00-environment.txt`
- `.../01-nonprivileged-checks.txt`
- `.../02-container-gated-tun-matrix.txt`
- `.../03-engine-udp-transport.txt`
- `.../04-frontend-udp-matrix.txt`
- `.../05-control-d21-status.txt`
- `.../06-tun-unit-status.txt`
- `.../07-tray-surface.txt`
- `.../08-acceptance-d21-a12.txt`
- `.../09-full-suite.txt`
- `.../10-race-suite.txt`

All transcripts are sanitized: repository paths are `<repo>`, the home prefix is
`<home>`, the host name is `<host>`, fixture namespace/link names are generic, and
MAC addresses are `<mac>`. No credential, server address, subscription link, private
destination or real exit appears in this record.
