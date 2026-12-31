# Release readiness: history, package, name and audit

Status: **no credential, private pool content or binary is in the repository's
history.** The current tree is clean of absolute personal paths.

The first public release, **v0.1.0**, is tagged on `main` and publishes two Linux
tarballs as assets on the GitHub Release. **v0.1.1** added four-architecture
tarballs, Debian packages and RPM packages. **v0.1.2** patched the desktop-proxy
`set` behaviour. **v0.1.3** patched import validation and derived status with
the same 17-asset layout. **v1.0.0** shipped the D26 app/tray runtime,
`autostart`, the opt-in `service` and unit-free packages; its evidence is in
"v1.0.0 release (historical)" below. **v1.0.1** was the first release built and
published by the CI pipeline. **v1.1.0** added the R15 tray control surface,
`status.resume_requires_restart` and the process-level restart lifecycle; its
evidence is in "v1.1.0 — tray control surface (2026-11-26)" below. **v1.2.0**
added opt-in TUN coverage (A17 = Accepted with limits); its evidence is in
"v1.2.0 — opt-in TUN coverage (2026-11-27)" below. **v1.2.1** is a patch that
adds the R-28 fail-closed status warning; its evidence is in "v1.2.1 — R-28
status warning (2026-11-27)" below. **v1.3.0** added single-click tray controls
(D33/A16) and the R18 supervisor signal/tray-quit fixes; its evidence is in
"v1.3.0 — single-click tray controls and CI stability (2026-11-28)" below.
**v1.4.0** added whole-pool checks with measured delay, newest-first rules, an
always-available desktop Clear and nested page menus, with the R19
independent-review corrections; its evidence is in "v1.4.0 — whole-pool checks,
real delay and an always-available clear (2026-11-28)" below. **v1.5.0** added
the UDP pilot accepted with limits in R16-J-6; the pilot is on by default
(`on-block`), so the release changed UDP behaviour and `udp_mode=off` restores
the previous one. **v1.5.1** is its patch for a fallback-flow mode-switch
race. **v1.6.0** added the UDP control surface from the CLI, tray and
interactive menu. **v1.7.0** added suffix rules for private Public Suffix List
namespaces. **v1.8.0** added the pool availability guard and durable alerts; its
evidence is in "v1.8.0 — pool availability guard and durable alerts
(2026-11-30)" below. **v1.9.0** added the managed proxy environment, the layered
tray status and the desktop menu entry (D49–D53, 2026-12-01); **v1.10.0**
adds the compatible CLI aliases and value prefixes (D54), **v1.10.1**
refreshes the tray artwork to a compact rounded-square route, and **v1.10.2**
uses the application icon itself in the tray. **v1.11.0** added the grouped
terminal/VPS menu (D55; its evidence is in the implementation plan's
terminal/VPS record), **v1.12.0** keeps unrelated tray actions usable while a
long job runs (D56), **v1.13.0** makes the
automatic health cycle egress-first and keeps promoting replacements without a
healthy cap (D57), **v1.13.1** fixes direct UDP media under TUN by keeping one
NAT mapping per association, **v1.14.0** adds REALITY for VLESS/Trojan
outbounds and Shadowsocks/VMess outbounds through the pinned core,
**v1.15.0** adds recoverable pool file sources and the inert VMess raw/tcp host
rule, and **v1.16.0** runs jobs in independent resource domains together so the
Coverage, Env proxy, Desktop proxy, Backup, Doctor and Autostart actions stay
usable during a pool check. **v1.17.0** proposes approval for an unapproved
HTTPS hostname whose direct TLS handshake stays silent after a successful TCP
connect (D61). **v1.18.0** extended the managed proxy environment to Git, npm,
pip and an optional APT/DNF5 root helper (D62). **v1.18.1** keeps
Auto/Pin/Select exit usable while a pool test or scan runs (D56 revision, R39).
**v1.19.0** tests every usable pool exit by default, adds `pool test --limit N`,
commits partial evidence at the internal probe budget, and exposes the matching
terminal/tray entries (D63, R40). **v1.20.0** adds the user-managed direct
`bypass` list (D64, R41). **v1.22.0** adds the opt-in
`routelatch env socks on|off` preference so `ALL_PROXY` can use the SOCKS5
listener with remote DNS while the HTTP proxy variables stay HTTP (D66, R43-6).
**v1.23.0** is a minor release that enables UDP for Shadowsocks and VMess exits
and fixes the frontend pool reply-relay regression introduced in `v1.13.1`; its
evidence is in "Shadowsocks/VMess UDP and pooled reply relay (v1.23.0,
2026-12-06)" below. **v1.24.0** is a minor release that carries flow-empty
VLESS/Trojan UDP over XHTTP on H2/TLS, REALITY/H2 and H3/QUIC; its evidence is in
"UDP over XHTTP (v1.24.0, 2026-12-07)" below. **v1.25.0** is a minor release
that adds the passive per-exit `udp_capability` display and the opt-in `udp
failover` preference; its evidence is in "Passive UDP capability and opt-in
failover (v1.25.0, 2026-12-07)" below. **v1.25.1** is a patch that fixes a
manual restart request race: a request observed after `ready` was published was
dropped as queued during restart, so the engine was never replaced; its evidence
is in "Manual restart request race (v1.25.1, 2026-12-07)" below. **v1.26.0**
is a minor release that warns and runs a bounded guardian sweep while
targeted/all-proxy has usable exits but no proven healthy exit, asks for a
cancelable all-proxy confirmation, and shows usable and healthy counts separately
(R27, D70); its evidence is in "Zero healthy exits: alert, guardian and
confirmation (v1.26.0, 2026-12-08)" below. **v1.26.1** renders the tray icon
natively at 22/44/88px, **v1.26.2** adds the exact device sizes for scaled
panels, and **v1.26.3** fixes the remaining small-size softness and alpha fringe
(D72); their evidence is in the tray-icon sections below. **v1.27.0** added the
opt-in external Xray engine, engine release checks and verified installs,
reversible MAC randomization, TLS fingerprint policy with opt-in ClientHello
fragmentation, and proposal redaction plus an opt-in UDP avoid list (D73–D77);
its evidence is in the 2026-12-14 batch section below. **v1.28.0** added passive
DNS display hints for proposal labels (D78), and **v1.28.1** made automatic
diagnostics skip IP-literal destinations (D79/A24); their evidence is in the
concise records below. **v1.29.0** added the
independent opt-in DNS-through-pool switch (D80/A25, R16-I-1) and the bounded
intermittent direct-timeout diagnostics work (D81/A26); its evidence and release
verification are in "DNS through the pool and D81/A26 (v1.29.0; R16-I-1,
D80/A25; D81/A26; released 2026-12-23)" below. **v1.30.0** added hostname
resolver URLs resolved only at the exit, the optional
`dns_resolver_server_name` override for IP-literal URLs and bounded redirect
following (D82/A27, R16-I-3); its evidence and release verification are in
"DNS-through-pool follow-up (v1.30.0; R16-I-3, D82/A27; released 2026-12-26)"
below. **v1.31.0** continued large-pool `pool test` runs with a stable cursor
and added terminal-menu/CLI `Check all exits` (D83/A28); its evidence and
release verification are in "Whole-pool test continuation and terminal Check
all exits (v1.31.0; D83/A28; released 2026-12-26)" below. **v2.0.0**
adopted the v2rayN-style `pool tcping`/`pool real-delay` names and added the
terminal-only target check (D84/A29); its evidence and release verification are
in "v2rayN-style pool tcping/real delay naming and terminal-only target
(v2.0.0; D84/A29; released 2026-12-26)" below. **v2.1.0** created route
proposals after direct HTTPS 403/451 responses when the read-only pool
confirmation is accessible (D85/A30); its evidence and release verification
are in "Direct HTTPS 403/451 proposals with pool confirmation (v2.1.0;
D85/A30; implemented 2026-12-26; released 2026-12-26)" below. **v2.2.0**
added pool-confirmed route proposals for direct TLS-stage transport failures
(timeout/EOF/reset/premature close after TCP connects) on eligible HTTPS
destinations (D86/A31); its evidence and release verification are in "Direct
TLS transport failures with pool confirmation (v2.2.0; D86/A31; implemented
2026-12-27; released 2026-12-27)" below. **v2.3.0** added ordinary desktop
notifications with action buttons for new diagnostic proposals, a fast
additive pending-proposal status signal and the D87 live-text exception; its
evidence and release verification are in "New-proposal desktop notifications
with action buttons (v2.3.0; D87/A32; implemented 2026-12-27; released
2026-12-27)" below. **v2.3.1** added the freedesktop `transient=true` hint
only to new-proposal notifications; its evidence and release verification are
in "Transient hint for new-proposal notifications (v2.3.1; D87/A32 follow-up;
implemented 2026-12-27; released 2026-12-27)" below. **v2.4.0** derived the
default suffix operand from the ICANN registrable domain (eTLD+1) for explicit
suffix rules, bypass entries, kind conversions and proposal acceptance, and
added the `--narrow` / `narrow_suffix` opt-out; its evidence and release
verification are in "Registrable-domain default for suffix rules (v2.4.0;
D88/R50; implemented 2026-12-27; released 2026-12-27)" below. **v3.0.0** removed
the embedded main routing engine and always used the managed external Xray
process for Xray-native exits with TCP, UDP, TUN and DNS-through-pool parity,
startup auto-install and bounded retry, staged TUN bypass replacement,
schema-3 migration, and removal of `engine.external`; its evidence and release
verification are in "Always-external Xray engine and embedded routing-engine
removal (v3.0.0; D89; implemented 2026-12-28; released 2026-12-28)" below.
**v3.0.1** generated the flat outbound settings schema required by Xray
26.12.22 for VLESS/Trojan/Shadowsocks/VMess and raised the external Xray
minimum version to 26.12.22; its evidence and release verification are in
"Xray 26.12.22 flat outbound schema and minimum version (v3.0.1; D90;
implemented 2026-12-28; released 2026-12-28)" below. **v3.0.2** gave manual
`diagnose`/`recheck` priority over background automatic diagnostics for the
same destination, removed spurious `state_locked` failures from automatic
probes, and preserved the manual cooldown semantics; its evidence and release
verification are in "Manual proposal recheck priority over automatic
diagnostics (v3.0.2; D81/A26 revision; implemented 2026-12-28; released
2026-12-28)" below. **v3.1.0** brought the complete RouteLatch task surface into
the tray with native kdialog/zenity dialogs, explicit corrective actions,
dead-row removal and fixed-argv pkexec helper install/remove (D91); its evidence
and release verification are in "Complete tray controls with native dialogs and
helpers (v3.1.0; D91; implemented 2026-12-29; released 2026-12-29)" below.
**v3.2.0** brought permanent rejection of route and unroute diagnostic
proposals with persisted suppression, a separate rejection list and un-reject
actions in the CLI, tray and notification, and validated state/backup fields
(D92); its evidence and release verification are in "Permanent proposal
rejections (v3.2.0; D92; implemented 2026-12-29; released 2026-12-29)" below.
**v3.3.0** is the current public release: it makes the D85/D86 fixed HTTP
probes follow bounded eligible redirect chains with fresh TLS, GET-only
requests and same-chain read-only pool confirmation, fixing proposals for
direct 403/451 or TLS-blocked failures behind a redirect (D93/A34); its
evidence and release verification are in "Bounded redirect following in
diagnostic HTTP probes (v3.3.0; D93/A34; implemented 2026-12-31; released
2026-12-31)" below.


## Bounded redirect following in diagnostic HTTP probes (v3.3.0; D93/A34; implemented 2026-12-31; released 2026-12-31)

Minor release `v3.3.0` from `v3.2.0` makes the D85/D86 fixed diagnostic HTTP
probes follow eligible HTTP redirects so redirect-hidden 403/451 and
TLS-blocked failures still become proposals. The direct_http and pool_http
stages follow 301/302/303/307/308 up to three redirects (four requests total)
with fresh TCP/TLS per hop, only HTTPS on port 443 and a public canonical
eligible hostname (not IP literals, localhost, single-label names, pool
endpoints, approved/bypassed or permanently rejected destinations, or
non-targeted modes). Each hop sends only GET with the Location path, fixed
diagnostic User-Agent, Accept: */* and Connection: close, with no
query/fragment/userinfo/cookie/auth/body or user request replay. Invalid,
ineligible, looped or over-limit chains stop as unconfirmed
destination_unconfirmed non-evidence with HTTPStatus 0 and no further request.
Pool confirmation follows the same chain through the same selected exit and
policy fence/PolicyVersion and is accessible only for a complete TLS chain
whose final status is not 403/451. A final direct 403/451 or tls_blocked still
needs pool confirmation, and the proposal/evidence destination remains the
original hostname, not a redirect target. First observation remains sufficient
and manual diagnose/recheck runs the same chain. Redirect Location, target URLs
and hops are never logged, persisted or stored in status/evidence/attempts
(D21); existing D85/D86 exclusions, pool health/selection guarantees,
queue/cooldown, cancellation/PolicyVersion fences, no-MITM and no-replay rules
are unchanged.

- **Implementation:** `internal/probes/{engine.go,http_redirect.go,measure.go}`,
  `internal/contract/probe.go` comments, `internal/diagnostics/{https.go,
  manager.go}` (`HTTPRedirectAllowed`, `diagnoseScope`), the service wiring
  helper in `internal/control/service.go`; new/updated tests in
  `internal/probes/http_redirect_test.go`,
  `internal/diagnostics/https_redirect_test.go` and
  `internal/control/https_redirect_test.go`; live docs
  `README.md`, `docs/{requirements,contracts,architecture,security,usage,
  implementation-plan}.md` and CLI help were updated.
- **Checks run (2026-12-31):** `gofmt -l cmd internal` empty and `git diff
  --check` clean; overlay `go vet ./...` clean; `CGO_ENABLED=1 go test -race
  -count=1 ./internal/probes ./internal/diagnostics ./internal/control
  ./cmd/routelatch` passed; full non-acceptance overlay suite passed all
  packages; isolated namespace acceptance with tmpfs over
  `/run/routelatch-tun` passed in `132.785s`. No live host
  service/TUN/desktop/network change was made.
- **Independent review (completed 2026-12-31):** read-only review returned
  `Ready` with no Blocking or Important findings. Non-blocking documentation,
  service-wiring test and redirect/TLS-blocked/canary coverage notes were
  addressed; a path-canonicalization suggestion remains a documented
  non-blocking limitation (equivalent percent-encoding can consume one extra
  hop within the four-request cap).
- **Independent behavioral testing (completed 2026-12-31):** returned `PASS
  with gaps`; real `probes.Engine` plus real `diagnostics.Manager` loopback TLS
  fixtures verified all redirect codes, three-hop/fourth-hop bounds, relative
  and cross-host chains, invalid/loop/header bounds, pool same-exit/version
  confirmation, automatic and manual diagnose/recheck evidence, cancellation,
  PolicyVersion changes and JSON leak checks; isolated acceptance passed
  (`295 PASS / 0 FAIL / 15 NOTE`). Gaps: no live public `labs.google.com` or
  public-exit request and no shipped-binary acceptance end-to-end D93 flow.
- **D60 — decision (2026-12-31):** no manual post-install or migration action
  is needed: there is no new config key, state/schema change, helper, unit,
  packaging or migration change, so the normal package/tarball upgrade and
  app/tray restart suffice. The annotated release note has no
  `Post-install / migration commands` section; the user-facing capability makes
  this a minor release.
- **Publication (completed 2026-12-31; published 2026-12-31T06:14:47Z):**
  commit `e829733fc1f276e617912ef4f762c9116fbfa873` carries annotated tag
  `v3.3.0` (tag object `972ae40f5a624e6bb5a4e77f6415f609883cef16`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52912077622` on `main` succeeded; CI tag run
  `52913163071` and Release workflow run `52913163324` succeeded. GitHub
  Release id `504987087`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.3.0, published
  `2026-12-31T06:14:47Z`) has 17 assets, neither draft nor prerelease. The
  stored tag message and release body match (GitHub adds a trailing blank
  line) and contain no `Post-install / migration commands` section. The
  downloaded amd64 tarball matched `SHA256SUMS`; its sha256 is
  `b0d7f80622dc8b65d6a01398b12f747c61833e5bb2cecd49b9b98586f325e79c`, and the
  extracted binary reported `RouteLatch v3.3.0`, commit
  `e829733fc1f276e617912ef4f762c9116fbfa873`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. The current public release is `v3.3.0`.

## Permanent proposal rejections (v3.2.0; D92; implemented 2026-12-29; released 2026-12-29)

Minor release `v3.2.0` from `v3.1.0` lets the user reject a diagnostic proposal
permanently from the CLI, tray menu and new-proposal notification, and never
suggests that destination or rule again until explicitly un-rejected. The
explicit `rejected_proposals` list in `state.json` and backups is the single
D21 destination-storage exception besides approved and bypass lists; route
entries use the port-independent stable destination ID and unroute entries use
the rule ID. Auto-pruning removes unroute rejections once the rule no longer
exists, and rule IDs are never reused. Automatic diagnostics refuses rejected
destinations before queueing or probing with `reason=permanently_rejected`;
manual `diagnose` still runs its probes but reports `eligible=false`,
`reason=permanently_rejected` and no proposal/evidence. The separate
`rejected_permanently` list keeps pool-endpoint redaction, `proposals un-reject`
and tray `Allow again` remove one entry, and clear operations never touch the
persisted list. Persisted entries are validated at startup, online restore and
offline restore for canonical destinations, matching stable IDs, nonzero ports
and absence of control characters or stray TLS/Prefix fields. Destination text
and derived IDs remain absent from logs, status and result notifications;
routing policy ownership, D09 gates and existing temporary rejection behavior
are unchanged.

- **Implementation:** `internal/contract/{probe,state}.go`,
  `internal/proposals/{rejections,proposals,unroute}.go`,
  `internal/diagnostics/{eligibility,https,manager}.go`,
  `internal/store/write.go`, `internal/control/{protocol,service,ops_props,
  ops_rules}.go`, `cmd/routelatch/{commands,execute,help,menu}.go` and
  `internal/trayui/{action,caller,controller,menu,types}.go`; new/updated tests
  cover proposals, diagnostics, store, control, CLI and trayui. Live docs
  `README.md`, `docs/{requirements,contracts,architecture,security,usage}.md`
  and `deploy/README.md` were updated.
- **Checks run (2026-12-29):** `gofmt -l cmd internal` empty and `git diff
  --check` clean; overlay `go vet ./...` clean; `CGO_ENABLED=1 go test -race
  -count=1 ./internal/proposals ./internal/diagnostics ./internal/store
  ./internal/control ./internal/trayui ./cmd/routelatch` passed; full
  non-acceptance overlay suite passed all other packages and the isolated
  `cmd/routelatch` rerun passed in `44.686s` (two unrelated load-sensitive
  app-mode readiness tests timed out only under parallel full-suite load);
  isolated namespace acceptance with tmpfs over `/run/routelatch-tun` passed in
  `133.321s` (`295 PASS / 0 FAIL / 15 NOTE / 0 BLOCKED`). No live host
  service/TUN/desktop/network change was made.
- **Independent review (completed 2026-12-29):** first read-only round returned
  `Not ready` with one Blocking finding (persisted rejection validation accepted
  non-canonical hosts/stray fields/control characters) and one test nit
  (misleading old-checksum test comment/assertion); both were fixed with
  canonical destination validation, control-character rejection, startup/restore
  test coverage and test cleanup/rename. Focused re-review returned `Ready`
  with no remaining findings and confirmed the offline restore and manual
  diagnose race paths.
- **Independent behavioral testing (completed 2026-12-29):** returned `PASS
  with gaps`; independent built-CLI tests with a live service and real loopback
  probes verified persistence/restart/restore (online and offline), automatic
  and manual suppression, unroute pruning, redaction, concurrent duplicate
  reject/un-reject, leak checks and tray/notification harness behavior. Gaps:
  real GUI/D-Bus, packaged headless supervisor, real HTTP-forwarder
  diagnosticDialer path and interactive CLI pickers were not exercised.
- **D60 — decision (2026-12-29):** no manual post-install or migration action
  is needed: the state addition is additive and omitted while empty, existing
  backups/checksums, helpers, units and packaging are unchanged, and the normal
  package/tarball upgrade and app/tray restart suffice. The annotated release
  note has no `Post-install / migration commands` section; the user-facing
  capability makes this a minor release.
- **Publication (completed 2026-12-29; published 2026-12-29T08:14:46Z):**
  commit `9600e776002ac2c4563e897f55f681bdd1c5c8cb` carries annotated tag
  `v3.2.0` (tag object `b9fdf94649ae583ca0146419a0d2642bfffdeec0`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52477094762` on `main` succeeded; Release workflow
  run `52478444069` succeeded; tag CI run `52478444368` succeeded on
  attempt 2 (attempt 1 hit the unrelated known
  `TestStalePoolEndpointProposalIsRedactedAndRecheckable` timestamp flake in
  `internal/control` and passed on rerun). GitHub Release id `502066457`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.2.0, published
  `2026-12-29T08:14:46Z`) has 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed notes (GitHub adds a
  trailing blank line) and contain no `Post-install / migration commands`
  section. The downloaded amd64 tarball matched `SHA256SUMS` (`sha256sum --check`
  reported `OK`; sha256 `db5f5ff92fee4253f2885badc64718607cecf17e21faa4fe1d9ecf8c4fe05dee`);
  the extracted binary reported `RouteLatch v3.2.0`, commit
  `9600e776002ac2c4563e897f55f681bdd1c5c8cb`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release was `v3.2.0` (now superseded by `v3.3.0`).

## Complete tray controls with native dialogs and helpers (v3.1.0; D91; implemented 2026-12-29; released 2026-12-29)

Minor release `v3.1.0` from `v3.0.2` makes the tray a complete control surface
for RouteLatch: rules/bypass adds with kind/coverage input, pool add/import and
source management, custom-target real delay, Diagnose, backup/restore with a
native file picker, DNS resolver/server-name, Env SOCKS and package-manager
helper, all configuration keys, engine install/update, and TUN/env helper
install/remove. Dialog input is handled by an allowlisted kdialog/zenity
adapter with explicit argv, no shell, no terminal fallback, 64 KiB stdout and
4 KiB stderr bounds; input/URL/credentials never enter dialog argv, labels,
logs, notifications, Last action or cached tray state; exit 1 with
non-whitespace stderr is a reported dialog failure rather than a silent cancel,
while plain cancel stays a no-op. Privileged helper jobs use
`pkexec --disable-internal-agent` with fixed argv and accept `PKEXEC_UID`
alongside `SUDO_UID` (SUDO_UID wins; invalid/root rejected); helper install
requires known running config while removal does not. Blocked actions with
fixable prerequisites expose explicit corrective actions, dead rows are removed
or conditional, informational rows stay non-clickable, and Diagnose is gated to
known targeted ready mode while sharing probe-job exclusivity and Stop-listening
interruption. Restore StartDir uses the exact canonical internal state path
(rejecting NUL/non-absolute) with display paths still sanitized, and
already-installed update no-ops no longer claim a new install or request an
unnecessary restart. The tray remains a thin client over the management socket
with D21, no-direct-fallback and app-owned routing preserved; CLI/Terminal menu
keep service-system management, arbitrary `exec` and desktop-entry management.

- **Implementation:** `internal/trayui/{action,menu,controller,prompt,dialog,
  types,sanitize,caller,doc}.go`, `internal/app/{tray.go,tray_dialog.go,
  tray_admin.go,supervisor.go}`, `internal/tun/setup/setup.go`,
  `internal/systemproxy/setup/setup.go`, CLI help and tests; live docs
  `README.md`, `docs/{requirements,contracts,architecture,security,usage}.md`,
  `deploy/README.md`, `docs/README.md` and `docs/r16-i-1-dns-through-pool.md`
  were updated.
- **Checks run (2026-12-29):** `gofmt -l cmd internal` empty and `git diff
  --check` clean; overlay `go vet` passed on changed packages; focused tests
  and race tests passed for `internal/trayui`, `internal/app`,
  `internal/control`, `cmd/routelatch`, `internal/tun/setup` and
  `internal/systemproxy/setup`; final `CGO_ENABLED=1 go test -race -count=1
  ./internal/trayui` passed in `15.062s`; full non-acceptance overlay suite
  passed for all 33 test packages (5 spike packages have no tests) and
  isolated namespace acceptance with tmpfs over `/run/routelatch-tun` passed in
  `129.281s` (`295 PASS / 0 FAIL / 15 NOTE / 0 BLOCKED`). No live host
  service/TUN/desktop/proxy change was made.
- **Independent review (completed 2026-12-29):** first read-only round returned
  `Not ready` with two Blocking findings (helper setup could silently drop the
  configured listener when config was unknown; zenity exit-1 startup failures
  were mapped to silent cancel) and six further Important/priority findings
  (Diagnose probe-job exclusivity/Stop interruption; already-installed update
  no-op falsely claiming install/restart; restore StartDir derived from
  sanitized display path; Diagnose enabled outside targeted mode; stale CLI
  help). All were fixed with tests. Focused re-review returned `Ready with
  findings`; remaining low/nit notes were addressed (env helper removal now
  gated during EngineLoading, narrow-suffix docs label aligned) or documented
  (shipped supervisor always supplies the exact `ROUTELATCH_STATE_PATH`, with
  safe config.path fallback outside it).
- **Independent behavioral testing (completed 2026-12-29):** returned `PASS`
  with no blocking defects; independent overlay tests verified menu coverage/
  dead/corrective rows, dialog failure/cancel/overflow/no-shell and pkexec
  argv/UID boundaries, Diagnose gate/exclusivity/Stop interruption, restore
  StartDir/NUL/no-leak behavior, helper config gates/operands, update no-op
  variants and CLI help; focused and race suites passed; full non-acceptance
  overlay suite passed; isolated acceptance passed in `133.035s` with 295 PASS/
  0 FAIL/15 NOTE/0 BLOCKED (final rerun `129.281s`).
- **D60 — decision (2026-12-29):** no manual post-install or migration action
  is needed: no state/config/schema/helper/unit topology migration is required;
  the normal package/tarball upgrade and app/tray restart suffice. Tray dialog
  actions need kdialog or zenity, and privileged helper actions need pkexec/
  polkit with administrator authorization. The annotated release note has no
  `Post-install / migration commands` section.
- **Publication (completed 2026-12-29; published 2026-12-29T03:51:45Z):**
  commit `7872b0ce0544861a9a6f77d098375db25c9f097c` carries annotated tag
  `v3.1.0` (tag object `2e6d01fa0b74763de0c525245de3716b3efb22a0`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52421936830` on `main` succeeded (attempt 3; attempts
  1 and 2 hit unrelated load-sensitive timing tests in `internal/engine` and
  `internal/control` and passed on rerun), tag CI run `52442895050` succeeded
  (attempt 2; first attempt hit the load-sensitive DNS swap test), and Release
  workflow run `52442895064` succeeded; GitHub Release id `501833802`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.1.0, published
  `2026-12-29T03:51:45Z`) has 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed notes and contain no
  `Post-install / migration commands` section. The downloaded amd64 tarball
  matched `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `14320839ffe830bae29893fbb45fd37e7e7b4428d00159c4d27324fcf8167276`); the
  extracted binary reported `RouteLatch v3.1.0`, commit
  `7872b0ce0544861a9a6f77d098375db25c9f097c`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v3.1.0` (now superseded by `v3.3.0`).

## Manual proposal recheck priority over automatic diagnostics (v3.0.2; D81/A26 revision; implemented 2026-12-28; released 2026-12-28)

Patch release `v3.0.2` from `v3.0.1` fixes manual proposal `recheck` and
`diagnose` being rejected or partially stopped with `state_locked` because
background automatic diagnostics for the same destination (D61/D81 failure
jobs and D85/D86 HTTP jobs) held the shared diagnostics cooldown/in-flight
state or probe-engine admission, while the automatic job later updated the
proposal. A manual command now removes queued automatic candidates for that
destination, cancels an in-flight automatic probe, waits for the shared worker
and probe gate to unwind, and is not blocked by an automatic probe cooldown.
Manual commands keep their existing configured manual cooldown (default 60
seconds) and automatic diagnostics for that destination stay out through that
window. Automatic failure-triggered destination probes and canceled destination
probes record no per-kind engine cooldown, recorded windows start at probe
start, and stale per-stage destination engine cooldowns are cleared before a
manual command. The separate D85/D86 HTTP key, D61/D81 queued-retry behavior,
and the D81 observation ledger are preserved; disable/policy change while a
manual command waits for automatic work to unwind is handled without exposing
the engine in-flight error. No state/config schema migration, new command or
configuration key is required, and D60 requires no post-install/migration
commands.

- **Implementation:** `internal/diagnostics/manager.go` adds manual-keyed
  cooldowns, manual waiting/reference counting, active-job tracking through
  worker cleanup, preemption/cancellation, and destination cooldown-clearing
  wiring; `internal/diagnostics/https.go` rejects D85/D86 automatic jobs during
  manual priority; `internal/probes/engine.go` scopes destination cooldown
  recording and clears per-kind destination stage cooldowns; tests were added
  in `internal/diagnostics/manual_priority_test.go` and
  `internal/probes/probes_test.go`. Live docs `README.md`,
  `docs/{requirements,contracts,architecture,security,usage}.md`,
  `internal/acceptance/README.md`, acceptance A05, and help for `proposals
  recheck`/`diagnose` were updated (D81/A26 revision).
- **Checks run (2026-12-28):** `gofmt -l cmd internal` empty and `git diff
  --check` clean; overlay `go vet ./...` and `CGO_ENABLED=0 go build ./...`
  passed; `CGO_ENABLED=1 go test -race -count=1
  ./internal/{diagnostics,probes,control,trayui,proposals}` passed; isolated
  namespace acceptance `./internal/acceptance/` passed in `133.065s`
  (`TestEndToEnd` passed in 66.80s in independent focused testing); full
  non-acceptance overlay tests passed for every package except one
  load-sensitive DNS swap timing check that passed immediately in isolation
  (`0.016s`), and `go test ./cmd/routelatch` passed in isolation (`28.009s`).
  An earlier parallel `TestAppModeRealEnginePortConflict` timeout was not
  reproduced in isolated/package runs. No live service, host TUN, public-exit
  network or physical tray action was changed or exercised.
- **Independent review (completed 2026-12-28):** first read-only round found
  two Important issues — `Disable` could release a waiting manual command
  before the worker unwound the engine gate, and manual cooldown could allow a
  later stage to hit a stale engine per-stage cooldown — plus non-blocking
  notes. Both were fixed (active-job tracking/broadcast, stale engine cooldown
  clearing, scoped engine release behavior, contract/comment/acceptance
  alignment, and test assertions). Focused re-review returned `Ready` with no
  Blocking or Important findings; the remaining timeout-observation wording is
  intentionally consistent with D81's independent observation rule.
- **Independent behavioral testing (completed 2026-12-28):** focused testing
  returned `Pass`: the previously failing real-engine `Disable` scenario now
  passes without `ErrProbeInFlight`/`state_locked`, race runs
  (`./internal/diagnostics ./internal/probes -count=5`) passed, queued and
  in-flight preemption, stale stage-cooldown clearing, D85/D86 coexist, and
  updated isolated acceptance A05 behavior (early conflict inside manual
  cooldown, then success inside the engine's old 60s window) passed. The
  independent run also observed `TestAppModeRealEnginePortConflict` timeout
  under concurrent load, not reproduced in the package isolated run; no
  repository files were modified by the tester.
- **D60 — decision (2026-12-28):** no manual post-install or migration action
  is needed for this patch: no schema/config migration, new key or helper change
  is required. The annotated release note has no `Post-install / migration
  commands` section.
- **Publication (completed 2026-12-28; published 2026-12-28T19:19:51Z):**
  commit `cdcdbe4fb4438c260c26768c9a9e6bf37d55a65e` carries annotated tag
  `v3.0.2` (tag object `045a6e2e8a89d78881bb60c2c5cc0e3109b32e4c`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52362437410` on `main`, tag CI run `52365711677` and
  Release workflow run `52365711834` succeeded; GitHub Release id `501354111`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.2, published
  `2026-12-28T19:19:51Z`) has 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed notes and contain no
  `Post-install / migration commands` section. The downloaded amd64 tarball
  matched `SHA256SUMS` (`sha256sum --check` reported `OK`); the extracted binary
  reported `RouteLatch v3.0.2`, commit
  `cdcdbe4fb4438c260c26768c9a9e6bf37d55a65e`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v3.0.2` (now superseded by `v3.3.0`).

## Xray 26.12.22 flat outbound schema and minimum version (v3.0.1; D90; implemented 2026-12-28; released 2026-12-28)

Patch release `v3.0.1` from `v3.0.0` fixes external Xray startup with Xray
26.12.22, which removed the nested `settings.vnext`/`settings.servers` outbound
shapes for VLESS, Trojan, Shadowsocks and VMess and requires flat protocol
`settings` (`address`/`port` and credentials/flow/security directly in
`settings`). RouteLatch now emits only the flat schema, refuses the removed
nested keys at its configuration boundary, and raises the external Xray
minimum version from `26.11.9` to `26.12.22`; older or incomparable binaries
are refused by the gate, manual install, startup auto-install, background
automatic install and status decision paths. Existing records and state/config
schema 3 are unchanged, so Xray-native exits that had been excluded as
`external_unavailable` recover after upgrade and restart without re-import.
The separate TUN helper, its pinned/patched Xray core (`26.11.9`), capabilities,
wire/lease contract, packaging and existing opt-in newer-release policy remain
unchanged; users with an external Xray older than `26.12.22` update it with the
conditional command in the release notes.

- **Implementation:** `internal/engine/config.go` emits flat VLESS/Trojan/
  Shadowsocks/VMess settings; `internal/xrayexec/config.go` rejects legacy
  `vnext`/`servers`; `internal/control/engine_external.go` sets the `26.12.22`
  gate minimum; `internal/update/policy.go` (`MinimumVersion`) and
  `internal/control/ops_update.go` (`autoInstallMinimumVersion`) enforce the
  floor for status and background auto-install; `internal/xrayfixture/` is a
  nested test-only module pinned to upstream Xray 26.12.22 (tag v26.12.22,
  commit cb0b20ee851d) for `internal/engine` and `internal/acceptance`;
  `.github/workflows/ci.yml` downloads its modules with `GOFLAGS=` cleared;
  `CONTRIBUTING.md` and `docs/usage.md` document that offline fixture download.
  Live docs `README.md`, `docs/{requirements,contracts,architecture,usage,security}.md`
  and `internal/acceptance/README.md`, plus `cmd/routelatch/help.go`, were
  updated (D90).
- **Checks run (2026-12-28):** `gofmt -l cmd internal` empty, `git diff
  --check` clean, overlay `go vet ./...` clean; full non-acceptance overlay
  `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m` passed on every package
  (`internal/engine` 100.232s); isolated acceptance with real upstream Xray
  26.12.22 fixture passed in 132.094s with 295 PASS, 0 FAIL and 15 NOTE;
  `CGO_ENABLED=1 go test -race -count=1` passed for
  `internal/{contract,store,update,xrayexec,engine,control}` and
  `cmd/routelatch` (`internal/engine` 196.838s); the fixture module built
  reproducibly offline with `GOFLAGS=`/`GOPROXY=off`; a generated configuration
  for the 165 live Xray-native records on the reporting workstation was accepted
  by Xray 26.12.22 `run -test` (`Configuration OK`) with the temporary private
  config removed securely; no live service/TUN/network change was made.
- **Independent review (completed 2026-12-28):** initial read-only round
  returned `Not ready` for a blocking gap where background `updates.auto_install`
  could install an Xray release below `26.12.22`, plus two non-blocking gaps
  (a cancellation test silently skipped above the old fixture version and
  fixture/offline documentation hardening). All three were fixed with policy
  `MinimumVersion`, control floor wiring, explicit below-floor tests and
  `GOFLAGS=`-clearing fixture handling. Focused re-review returned `Ready` with
  no new blocking issue; only a non-blocking observation that background
  auto-install skips a below-floor release silently while status reports the
  reason.
- **Independent behavioral testing (completed 2026-12-28):** `Pass for
  requested fix` with gaps. A fresh real Xray 26.12.22 fixture built offline
  verified flat configs for 27 synthetic records covering VLESS/Trojan/
  Shadowsocks/VMess variants (flow, REALITY, XHTTP, AEAD/SS2022, VMess ciphers),
  real TCP and UDP loopback flows for all four protocols, rejection of legacy
  nested config by the real binary, gate fail-closed rejection of 26.11.9 and
  26.12.21 (HTTP 502 pool unavailable, no direct fallback, records retained),
  CLI help/docs minimum wording, reproducible fixture build, unchanged TUN
  helper/core, and the auto-install floor tests on the final tree. Gaps: no
  full acceptance rerun by the independent tester, no live GitHub install,
  host TUN or public-exit flow.
- **D60 — decision (2026-12-28):** because the minimum external Xray version
  rose, instances using Xray-native exits with external Xray older than
  `26.12.22` need a manual update command. The annotated release note carries
  `## Post-install / migration commands` scoped to the same desktop user and
  state data directory (`$XDG_STATE_HOME/routelatch`/`~/.local/state/routelatch`
  or custom `--data-dir`): optional `routelatch update status`, required
  `routelatch update install xray`, then normal activation (`Advanced →
  Restart engine` for tray or `systemctl --user restart routelatch.service` for
  the opt-in user service). No TUN helper reinstall, state/config migration or
  command is needed when Xray is already `26.12.22` or newer.
- **Publication (completed 2026-12-28; published 2026-12-28T15:52:01Z):**
  commit `4eb64a698081996422bf005ecd737c53f2c0b21d` carries annotated tag
  `v3.0.1` (tag object `69707a199c9936f76583ef5edf920e4a9de86388`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52327221692` on `main`, tag CI run `52328744364` and
  Release workflow run `52328744324` succeeded; GitHub Release id `501101086`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.1, published
  `2026-12-28T15:52:01Z`) has 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed notes and include
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `adbeecfb445d4c29ad8718de6241f02c109a4da7fd3822ddc2d3a5d5e1b790e2`); the
  extracted binary reported `RouteLatch v3.0.1`, commit
  `4eb64a698081996422bf005ecd737c53f2c0b21d`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v3.0.1` (now superseded by `v3.3.0`).

## Always-external Xray engine and embedded routing-engine removal (v3.0.0; D89; implemented 2026-12-28; released 2026-12-28)

Major release `v3.0.0` from `v2.4.0` removes RouteLatch's embedded in-process
routing engine. VLESS, Trojan, Shadowsocks and VMess exits always run through
one separate managed `xray` process; SOCKS5 keeps RouteLatch's own adapter and
hysteria2 keeps the existing sing-box sidecar. The separate TUN helper with its
pinned/patched core, `CAP_NET_ADMIN` and root-owned binary is unchanged. The
external process must report calendar-coded `YY.MM.BUILD` at least `26.11.9`;
its executable comes from absolute `ROUTELATCH_XRAY_EXEC` or
`<state>/engines/xray/current/xray` (never PATH). TCP, UDP, TUN and
DNS-through-pool all use the external process with authenticated loopback SOCKS
handoffs; any external runtime/gate failure excludes the affected exits as
`external_unavailable` with no embedded or direct fallback. A missing mandatory
binary auto-installs at non-stopped startup through the existing verified
GitHub channel with a 45s bound; failed attempts fail closed and arm a bounded
in-memory retry (at most 5 failures including startup, 1/2/4/8 minute delays),
with no retry when the installer is unavailable, the install root is unwritable
or the TUN bypass cannot be established; background install never restarts the
engine. `tun on/off` stages a private replacement config, starts the new
process before stopping the old one, promotes the staged file to canonical
`external/xray.json` only after readiness, restores the previous active bypass
if a live re-enable replacement fails, and otherwise refuses with
`external_loop_risk`. An unexpected child exit removes its owned config; the
child receives Linux parent-death `SIGKILL`, and the next service startup
removes stale canonical/staging/temp config before constructing a runtime.
Config cleanup is content-hash ownership matched under a shared per-`ConfigDir`
lock so old cleanup cannot delete a replacement's canonical config. The
obsolete `engine.external` key is removed from config/CLI/tray/help;
`status.engine.mode` is always `external`; state/config schema is 3 with old
schema-2 `engine_external` values accepted in memory and dropped on the next
write; the existing opt-in newer-release policy (`updates.auto_install`) is
unchanged.

- **Implementation:** `internal/engine/{engine,external,udp,socks_udp}.go`
  move every Xray-native exit to the external runtime;
  `internal/control/{engine_external,engine_install,ops_tun,ops_update,ops_status,ops_dns,udp,service}.go`
  own the gate, startup auto-install/retry ledger, status, TUN bypass and DNS
  changes; `internal/xrayexec/{config,runtime}.go` generate/validate the
  private config with `sockopt.interface`, staged promotion, ownership cleanup,
  per-directory lock, parent-death signal and stale startup cleanup;
  `internal/contract/{state,tun}.go` and `internal/store/store.go` carry
  schema 3 and migration; CLI/tray/menu/help remove the old setting; the
  acceptance harness builds a separate upstream `xray` binary and documents
  isolated host-TUN operation. Live docs `README.md`,
  `docs/{requirements,contracts,architecture,usage,security}.md` and
  `internal/acceptance/README.md` were updated (D73/D74/D89).
- **Checks run (2026-12-28):** `gofmt -l cmd internal` empty, `git diff
  --check` clean, overlay `go vet ./...` clean; full overlay `CGO_ENABLED=0 go
  test -count=1 -p 1 -timeout=15m ./...` passed: 38 packages plus isolated
  acceptance `133.438s` with 295 PASS, 0 FAIL and 15 NOTE; acceptance ran in a
  `unshare -Urnm` namespace with tmpfs over `/run/routelatch-tun` and dropped
  DAC override capabilities so live host TUN remained untouched;
  `CGO_ENABLED=1 go test -race -count=1` passed for `internal/{contract,store,update,xrayexec,engine,frontend,control,trayui}`
  and `cmd/routelatch`; focused real-runtime tests cover shared-directory
  success/rollback, old-crash/promotion TOCTOU (`TestOldCrashCleanupCannotDeleteReplacementConfig`),
  unexpected exit, parent SIGKILL, stale cleanup and TUN re-enable restore.
- **Independent review (completed 2026-12-28):** first read-only round returned
  `Not ready` for external config lifecycle/TUN replacement flaws (old runtime
  cleanup/stop could delete or overwrite the active canonical config) and the
  SIGKILL orphan child/config issue; fixes added staged promotion,
  ownership-checked cleanup and parent-death/stale cleanup. A focused follow-up
  found a remaining read/hash/unlink TOCTOU between old crash cleanup and
  promotion; the per-`ConfigDir` lock and deterministic concurrency test fixed
  it. A fresh final review returned `Ready with findings`: only two
  non-blocking exported `xrayexec.Runtime` API edge notes unreachable through
  product service flows remained; it independently ran focused `-race` tests
  (the TOCTOU test 10x) successfully.
- **Independent behavioral testing (completed 2026-12-28):** first run passed
  requested flows with gaps but reproduced an orphan Xray child/config after
  SIGKILL; focused follow-up `PASS with gaps` verified with a fresh built
  binary and local upstream Xray in an isolated namespace: real TCP/UDP/migration
  flows, child death with SIGKILLed parent, stale config removed on normal and
  stopped startup, unexpected exit config removal, graceful stop cleanup,
  shared-directory replacement success/failure/old-stop/old-crash canonical
  preservation, and migration/`engine.external` refusal. Gaps reported: no
  public-exit traffic, physical host TUN transition, live GitHub startup
  auto-install or physical tray click was exercised; TUN replacement/race was
  covered by real-runtime unit tests and local loopback fixtures.
- **D60 — decision (2026-12-28):** the diff from `v2.4.0` changes no TUN
  helper, lease/wire, unit/packaging path or manual migration requirement; the
  schema-2→3 state/config migration is automatic in memory/on next write, and
  normal package/tarball replacement plus service/tray restart is the upgrade
  flow. The release note omits `## Post-install / migration commands`.
- **Publication (completed 2026-12-28; published 2026-12-28T03:30:18Z):**
  commit `ba099cd0256b5fa00d0c227ded26b305e2529b1f` carries annotated tag
  `v3.0.0` (tag object `4bec2c90bd5afa9997f79f0d6d28fcc56ee04511`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52215170182` on `main` succeeded; tag CI run
  `52216254183` succeeded; Release workflow run `52216254212` succeeded and
  published GitHub Release id `500305758`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.0, published
  `2026-12-28T03:30:18Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v3.0.0 notes and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `d5f279a56e80308986e6387c98fa16da9bc1c9a9e939ec545ce5a3bf61abf641`); the
  extracted binary reported `RouteLatch v3.0.0`, commit
  `ba099cd0256b5fa00d0c227ded26b305e2529b1f`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release was `v3.0.0` (now superseded by `v3.3.0`).

## Registrable-domain default for suffix rules (v2.4.0; D88/R50; implemented 2026-12-27; released 2026-12-27)

Minor release `v2.4.0` from `v2.3.1` makes explicit domain suffix rules default
to the registrable domain (eTLD+1) of the typed hostname instead of storing the
full subdomain. `rules add --kind domain_suffix`, `bypass add --kind
domain_suffix`, `rules set-kind ... suffix` and `proposals.accept` with
`rule_kind=domain_suffix` apply the same derivation. The derivation uses only
the ICANN section of the Public Suffix List, ignoring private-section boundaries:
`developers.googleapis.com` becomes `googleapis.com`, `user.github.io` becomes
`github.io`, `raw.githubusercontent.com` becomes `githubusercontent.com`, and
nested private entries such as `s3.amazonaws.com` become `amazonaws.com`.

The opt-out is an explicit `--narrow` flag on the three CLI commands and an
additive boolean `narrow_suffix` request field that keeps the normalized typed
hostname; the terminal menu offers Registrable domain (default) or Narrow, and
the tray `Convert to domain suffix` action uses the default eTLD+1. Existing
stored rules and bypass entries are not migrated. Outputs show only the stored
operand in the existing `normalized`/rule fields and emit no extra widening
notice. ICANN public suffixes remain rejected, and a private PSL host equal to
its own ICANN eTLD+1 (such as `githubusercontent.com`) stays itself.

- **Implementation:** `internal/routing/suffix.go` derives the ICANN-only
  eTLD+1 with the existing fallback; `internal/control/ops_rules.go`,
  `ops_bypass.go`, `protocol.go` and `service.go` share
  `normalizeSuffixPolicy` and carry additive `NarrowSuffix`;
  `cmd/routelatch/commands.go`, `menu.go` and `help.go` add `--narrow` and the
  terminal-menu coverage prompt. Focused control/routing/cmd tests and the
  acceptance scenario cover derivation, narrow, URL/case/trailing-dot input,
  duplicate reuse/refusal, nested private entries, unknown-TLD subdomains and
  proposal acceptance. Live docs in `README.md`, `requirements.md`
  (D34/D51/D88), `contracts.md`, `usage.md`, `architecture.md`, `security.md`
  and the implementation plan were updated.
- **Checks run (2026-12-27):** `gofmt -l cmd internal` empty, `git diff
  --check` clean, overlay `go vet ./...` clean; full overlay `CGO_ENABLED=0 go
  test -count=1 -p 1 -timeout=15m ./...` passed (acceptance 132.417s);
  `CGO_ENABLED=1 go test -race -count=1 ./internal/routing ./internal/control
  ./cmd/routelatch ./internal/trayui` passed. Independent behavioral testing
  passed against the real CLI/service with temporary data directories, raw
  `narrow_suffix` JSON requests, routing-policy checks and a pty-driven
  terminal menu on a built binary; the tray GUI was not physically clicked and
  no live public-exit traffic was run, reported as gaps.
- **Review (completed 2026-12-27):** independent read-only round 1 verdict
  `Not ready` solely for two live-documentation inconsistencies (contradictory
  D34 text and misleading nested-private-entry wording) plus non-blocking test
  and wording notes; fixed with wording updates and additional coverage tests.
  Follow-up verdict `Ready with findings` left one wording refinement
  (`equal to its ICANN eTLD+1`), which was applied; a fresh final check
  returned `Ready` with no material finding.
- **D60 — decision (2026-12-27):** the diff from `v2.3.1` changes no TUN
  helper, lease/wire, unit/packaging path, persisted state schema or config
  key, and needs no manual post-install step. The release note omits
  `## Post-install / migration commands`; existing stored rules stay
  untouched and normal package/tarball replacement plus service/tray restart
  are the upgrade flow.
- **Publication (completed 2026-12-27; published 2026-12-27T11:22:33Z):**
  commit `3e5b8b591d92424afddf7c5e3da22fda084af3eb` carries annotated tag
  `v2.4.0` (tag object `d358d9f07d2a292bd7e3062362a64fbcd9a1dd2e`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52098431332` on `main` succeeded after the unchanged
  DNS timing test `TestDNSServerNameChangeCancelsInflightQuery` timed out once
  on the first attempt and the failed job was rerun; tag CI run `52100044781`
  succeeded. Release workflow run `52100044740` succeeded and published GitHub
  Release id `499471496`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.4.0, published
  `2026-12-27T11:22:33Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.4.0 notes and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `f4eb8effe9d8f5d4cf0d7ced5d4eaa826b3559e9d1b4c9ebe1a65bcc39c4df70`); the
  extracted binary reported `RouteLatch v2.4.0`, commit
  `3e5b8b591d92424afddf7c5e3da22fda084af3eb`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v2.4.0` (now superseded by `v3.3.0`).

## Transient hint for new-proposal notifications (v2.3.1; D87/A32 follow-up; implemented 2026-12-27; released 2026-12-27)

Patch release `v2.3.1` from `v2.3.0` adds the freedesktop `transient=true`
D-Bus hint only to new-proposal desktop notifications, asking a compliant host
to discard them instead of keeping them in notification history. Ordinary
result/error notifications keep their `desktop-entry`-only hints and persistent
pool alerts keep `urgency=2`/`expire_timeout=0`. The hint is selected from the
notification's proposal role (`!Persistent && len(Actions) > 0`), so a
destination-bearing proposal notification still gets `transient=true` when the
tray action dispatcher is unavailable and buttons cannot attach. No config key,
state schema, persisted destination data, TUN helper, wire, lease or packaging
change; whether the host honors the hint remains outside RouteLatch control.

- **Implementation:** `internal/app/tray.go` passes an explicit `transient`
  boolean into `notifyWithActionsContext` and `notificationHints`;
  `NotifyContext` passes false, while the tray send path uses
  `proposalNotificationTransient(note)`. Checks: `TestNotificationHintsPersistentVersusNormal`
  covers normal/proposal/persistent hint sets and
  `TestProposalNotificationTransientSelection` covers proposal, result,
  persistent and dispatcher-unavailable selection. Live docs
  (README/requirements D87+A32/contracts §7.3/architecture/security/usage)
  state the exact scope and that the daemon may ignore the hint.
- **Checks run (2026-12-27):** `gofmt -l cmd internal` empty, `git diff
  --check` clean, overlay `go vet ./...` clean; full overlay `CGO_ENABLED=0 go
  test -count=1 -p 1 -timeout=15m ./...` passed (acceptance 133.357s);
  `CGO_ENABLED=1 go test -race -count=1` passed for the affected notification
  and tray lifecycle tests in `internal/app`. A disposable private
  `dbus-run-session` mock notification service verified the outgoing Notify
  payload: proposal notifications carried `transient=true` while result and
  persistent alert notifications did not; the temporary test file was removed.
  Verification was offline with fixtures and the mock; real installed Plasma
  notification history/click UI was not exercised.
- **Review (completed 2026-12-27):** independent read-only review found two
  Low items (missing wiring coverage for the derived transient choice, and the
  destination-bearing proposal path when the action dispatcher is unavailable);
  both were fixed with explicit hint selection/tests, documentation wording was
  aligned, and the focused follow-up verdict was `Ready` with no concrete
  findings remaining.
- **D60 — decision (2026-12-27):** the diff from `v2.3.0` changes no TUN
  helper, lease/wire, unit/packaging path, persisted state schema or config
  key, and needs no manual post-install step. The release note omits
  `## Post-install / migration commands`; normal package/tarball replacement
  and service/tray restart are the upgrade flow.
- **Publication (completed 2026-12-27; published 2026-12-27T07:55:35Z):**
  commit `f0897812fa883ab114120dcdfd235390ca03bcb6` carries annotated tag
  `v2.3.1` (tag object `96ab46395481dd7dbca5866a33e19aedd993ccf1`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52070945221` on `main` succeeded. Tag CI run
  `52076929704` initially failed only in an unchanged `internal/control` timing
  test (`TestDNSServerNameChangeCancelsInflightQuery`, UDP response timeout);
  the isolated test passed 10 local repetitions and the full local suite
  passed, and the failed job succeeded on rerun. Release workflow run
  `52076929790` succeeded and published GitHub Release id `499307966`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.3.1, published
  `2026-12-27T07:55:35Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.3.1 notes and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `80791b58770f985dbcf1668349cad2ac2edb7a6a3d9379d217f8f4b09bd3a2a3`); the
  extracted binary reported `RouteLatch v2.3.1`, commit
  `f0897812fa883ab114120dcdfd235390ca03bcb6`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v2.3.1` (now superseded by `v3.3.0`).

## New-proposal desktop notifications with action buttons (v2.3.0; D87/A32; implemented 2026-12-27; released 2026-12-27)

Minor release `v2.3.0` from `v2.2.0` adds ordinary, dismissible desktop
notifications for pending diagnostic proposals while the tray app runs. Each
pending proposal is announced once per tray process (including pending items
present at startup) with the live destination text (`New route proposal:
<destination>` / `New unroute proposal: <destination>`, or `pool exit (address
hidden)` when redacted) and buttons mirroring the enabled tray actions:
Accept, Accept as domain suffix only when offered, Reject, and Recheck for
route proposals. Notification button clicks use the same closed action/target
vocabulary and controller pending/availability/redaction checks as the menu;
stale, repeated, unknown or tampered clicks are rejected silently with no
rule/proposal, outcome notification or Last action change, including
refresh-window service rejections and recheck job failures classified by the
fixed stale-proposal messages.

- **Implementation:** `internal/proposals.PendingCount()` counts pending route
  and unroute suggestions in one locked snapshot for the additive
  `status.diagnostics.pending_proposals` field; the tray's 2-second status
  poll uses a change to pull `proposals.list` immediately while older payloads
  without the key keep the 15-second list cadence. `internal/trayui` builds
  the live proposal notification and action set, tracks announced IDs until
  they leave pending, and adds `Runner.ClickAction`. `internal/app` sends
  D-Bus actions with opaque numeric keys, binds mappings under the dispatcher
  lock before processing signals, matches ActionInvoked/NotificationClosed
  from `org.freedesktop.Notifications` only, keeps a FIFO proposal queue
  without a fixed drop threshold, discards it on Close and releases mappings
  on signal/Close. D87/D21 documents the live-text exception: RouteLatch never
  logs/persists destination text, does not retain actionable bodies for dedupe
  and keeps result/alert notifications destination-free; the desktop
  notification daemon receives the text and owns its own history.
- **Checks run (2026-12-27):** `gofmt -l cmd internal` empty, `git diff
  --check` clean, overlay `go vet ./...` clean; full overlay `CGO_ENABLED=0 go
  test -count=1 -p 1 -timeout=15m ./...` passed (acceptance 132.011s);
  `CGO_ENABLED=1 go test -race -count=1` passed for `internal/trayui`,
  `internal/control`, `internal/proposals`, and app notification/notifier
  tests; known `TestSessionBusHandshakeHonoursDeadline/tray_probe` environment
  flake passed on isolated rerun. A disposable private `dbus-run-session` mock
  notification service verified Notify with actions, ActionInvoked delivery,
  sender filtering and NotificationClosed cleanup; the temporary test file was
  removed. Verification was offline with fixtures and the mock; no physical
  Plasma desktop click, installed-service or public-exit run was exercised.
- **Review (completed 2026-12-27):** multiple independent read-only rounds
  found and verified fixes for pending-unroute counting, stale/unknown and
  refresh-window notification clicks, send/register signal races, fixed queue
  drops, shutdown queue draining, sender filtering, stale-vs-cooldown/
  in-flight error classification and package documentation; the final
  follow-up verdict was no remaining concrete findings.
- **D60 — decision (2026-12-27):** the diff from `v2.2.0` changes no TUN
  helper, lease token, wire, unit/packaging path, persisted state schema or
  config key, and needs no manual post-install step. The release note omits
  `## Post-install / migration commands`; normal package/tarball replacement
  and a service/tray restart are the upgrade flow.
- **Publication (completed 2026-12-27; published 2026-12-27T06:14:50Z):**
  commit `cc151ea3445b6f669af27e6494af1867494658f1` carries annotated tag
  `v2.3.0` (tag object `aceb7f75eb16a71633e995379b99500b759d5aa3`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52065868571` on `main` and tag CI run `52066539794`
  succeeded. Release workflow run `52066539772` succeeded and published GitHub
  Release id `499240984`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.3.0, published
  `2026-12-27T06:14:50Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.3.0 notes and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `2fc7517a41567993850f9b267689c04fd7eefe97e9ba9ec1e32ec17a087436df`); the
  extracted binary reported `RouteLatch v2.3.0`, commit
  `cc151ea3445b6f669af27e6494af1867494658f1`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release was `v2.3.0` (now superseded by `v3.3.0`).

## Direct TLS transport failures with pool confirmation (v2.2.0; D86/A31; implemented 2026-12-27; released 2026-12-27)

Minor release `v2.2.0` from `v2.1.0` adds route proposals for direct HTTPS
destinations whose TCP connect succeeds but verified TLS handshake ends in a
transport timeout, EOF, reset or premature close before any TLS alert,
certificate, protocol, version or malformed-record failure (for example
DNS-poisoned block IPs or SNI filtering). In targeted mode with diagnostics
enabled, the existing immediate direct HTTP observation job runs a verified
direct TLS handshake and reports `outcome=tls_blocked` (non-Eligible raw
candidate) for that transport interruption. A route proposal with evidence
`direct_tls_blocked` (`outcome=tls_blocked`, `probe_kind=direct_http`,
`http_status=0`) is created only after the read-only pool HTTP confirmation
using the same fixed minimal `GET /` through the current selection returns an
accessible HTTP status other than 403/451 (including 404). Pool 403/451 or any
pool/TLS/transport/timeout error creates no proposal, and the read-only
preview path leaves selection, switchedAt/hook, pin, health, ranking, pool
cooldown/cooling, DNS upstream, state, PolicyVersion and attribution none
unchanged. Manual `diagnose <host>:443` and `proposals recheck` for a TLS
transport close/reset/premature close run one read-only `pool_http`
confirmation, show `direct_tls` `tls_blocked`, record `direct_tls_blocked`
(`probe_kind=direct_tls`) on an accessible pool result, and return
`eligible=false`/`reason=pool_not_accessible` without evidence if it does not
pass. Manual TLS timeout keeps the existing D61 `direct_timeout` behavior;
automatic `direct_http` TLS timeout adds pool-confirmed evidence while the
separate D61 failure job and D81 `cleanAt` observation ledger remain intact.
Ordinary TLS alerts/certificate/protocol/version/malformed-record failures,
HTTP errors after TLS and D85 non-403/451 statuses remain non-evidence; the
Go `close_notify` warning reported as EOF is documented as an accepted
premature close. D85 403/451 behavior and exclusions (IP literals, pool
endpoints, approved/bypassed destinations, non-443 ports, non-targeted modes)
remain unchanged; cancellation, PolicyVersion fences, bounded diagnostic
queue/cooldown, D21 memory-only privacy and explicit proposal acceptance are
preserved. There is no manual post-install step, new config key, persisted
destination data, TUN helper, wire, lease, unit or package-layout change.

- **Implemented:** `internal/contract/probe.go`,
  `internal/probes/measure.go`, `internal/probes/http_probe_test.go`,
  `internal/diagnostics/{https,manager,probe,eligibility}.go`,
  `internal/diagnostics/https_test.go`,
  `internal/proposals/{proposals.go,proposals_test.go}`,
  `internal/control/{https_test.go,ops_props.go}`,
  `internal/frontend/frontend.go`, `cmd/routelatch/{help.go,menu_filter_test.go}`,
  live docs `docs/{requirements,contracts,architecture,security,usage,implementation-plan,release-readiness}.md`
  and `README.md`.
- **Checks run (2026-12-27, tested before commit; focused checks re-run after
  review fixes):** `gofmt -l cmd internal` empty; `git diff --check` clean;
  overlay `go vet ./...` clean; overlay `CGO_ENABLED=0 go test -count=1 -p 1
  -timeout=15m ./...` all packages ok (`internal/acceptance` 133.183s);
  `CGO_ENABLED=1 go test -race -count=1` green for `internal/probes`,
  `internal/diagnostics`, `internal/proposals`, `internal/control`,
  `cmd/routelatch`, `internal/frontend` and `internal/pool`; new focused tests
  passed with 20 repeats. Verification was offline with local TLS/HTTP
  fixtures and synthetic pools; no live browser Vimeo request, public exit,
  installed service or real network environment was exercised.
- **Review (completed 2026-12-27):** independent read-only review returned
  `Ready with findings` with three Low non-blocking documentation/help/
  `close_notify` items plus coverage observations; all were fixed, coverage
  tests were added (fatal TLS alert probe, D86 recheck pool refusal, automatic
  D86+D61 coexistence), and the follow-up review verdict was `Ready` with no
  remaining findings.
- **D60 — decision (2026-12-27):** the diff from `v2.1.0` changes no TUN
  helper, lease token, unit/packaging path, persisted state schema, config key
  or secret, and no manual post-install step is required. The v2.2.0 release
  body omits `## Post-install / migration commands`; normal package/tarball
  replacement and a service/tray restart are the established upgrade flow.
- **Publication (completed 2026-12-27; published 2026-12-26T21:49:02Z):**
  commit `003217009eafd759ce676b91a4d78add46df5ae4` carries annotated tag
  `v2.2.0` (tag object `e2c181c8791936a6c8908f935e1b9cdd8bb1ea84`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `52011843369` on `main` and tag CI run `52012620311`
  succeeded. Release workflow run `52012620366` succeeded and published GitHub
  Release id `498894110`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.2.0, published
  `2026-12-26T21:49:02Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.2.0 notes in full
  (including `RouteLatch v2.2.0`, highlights, limits and checks, modulo
  trailing newline normalization) and omit `## Post-install / migration
  commands`. The downloaded amd64 tarball matched the published `SHA256SUMS`
  (`sha256sum --check` reported `OK`; sha256
  `ca22fa8116797634f374e6106688bf7105202f5cdd610b1ac718675ae98f30f5`); the
  extracted binary reported `RouteLatch v2.2.0`, commit
  `003217009eafd759ce676b91a4d78add46df5ae4`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release was `v2.2.0` (now superseded by `v3.3.0`).

## Direct HTTPS 403/451 proposals with pool confirmation (v2.1.0; D85/A30; implemented 2026-12-26; released 2026-12-26)

Minor release `v2.1.0` from `v2.0.0` adds route proposals for direct HTTPS
destinations that return HTTP 403/451. In targeted mode with diagnostics
enabled, an unapproved ClassOther hostname:443 whose direct connection carries
a TLS ClientHello triggers a bounded diagnostic job. After verified TCP/TLS
with SNI and certificate verification, RouteLatch sends one fixed minimal
`GET /` probe (fixed User-Agent, `Connection: close`, no cookie/auth/query/
body/redirect/user header, status line only). Direct HTTP 403/451 is evidence
`direct_http_forbidden` with additive `http_status`; the first observation is
enough. The job then repeats the exact fixed request through the current pool
selection using the read-only `PreviewPoolDialer`, without changing selection,
switchedAt/hook, pin, health, ranking, pool cooldown/cooling, DNS upstream,
state or PolicyVersion and with attribution none. A proposal is created only
when the pool has complete verified TLS and any HTTP status other than
403/451 (including 404). Manual `diagnose <host>:443` and `proposals recheck`
run both HTTP stages after TCP/TLS; attempts carry additive `http_status`, and
direct 403/451 without accessible pool confirmation returns
`reason=pool_not_accessible` without evidence. IP literals, pool exit
endpoints, approved/bypass destinations, non-Other classes, non-443 ports and
non-targeted modes are excluded. Mode/rule/bypass/restore policy commits cancel
queued and in-flight diagnostic jobs including manual diagnose/recheck and
preview I/O is fenced by PolicyVersion; D61/D81 diagnostics, their `cleanAt`
ledger, and D21 memory-only privacy remain intact. There is no MITM, root CA,
user-request replay, new config key, persisted destination data, TUN helper,
wire, lease, unit or package-layout change.

- **Implemented:** `internal/contract/{probe,pool}.go`,
  `internal/probes/{measure,engine}.go`, `internal/pool/{dialer,health}.go`,
  `internal/diagnostics/{https,manager,probe,eligibility}.go`,
  `internal/control/{service,server,client,ops_rules,ops_bypass,ops_props}.go`,
  `internal/frontend/{https,frontend}.go`, `internal/proposals/proposals.go`,
  `cmd/routelatch/{execute,help}.go`, focused unit/CLI/canary/control/probe
  tests, and live docs `docs/{requirements,contracts,architecture,security,usage,implementation-plan,release-readiness}.md`
  plus `README.md`.
- **Checks run (2026-12-26, tested before commit; focused checks re-run after
  review fixes):** `gofmt -l cmd internal` empty; `git diff --check` clean;
  overlay `go vet ./...` clean; overlay `CGO_ENABLED=0 go test -count=1 -p 1
  -timeout=15m ./...` all packages ok (`internal/acceptance` 140.333s);
  `CGO_ENABLED=1 go test -race -count=1` green for `internal/diagnostics`,
  `internal/control`, `internal/probes`, `internal/frontend`,
  `internal/proposals`, `internal/pool` and `cmd/routelatch`; repeated focused
  cancellation/version/cooldown tests green. Verification was offline with
  local TLS/HTTP fixtures and synthetic pools; no live browser openrouter.ai
  request, public exit, installed service or real network environment was
  exercised.
- **Review (completed 2026-12-26):** multiple read-only independent rounds
  found and fixed blocking/important issues (read-only preview selector and
  policy fence, cancellation ordering across policy changes and manual jobs,
  D61/D81 key separation, HTTP parser interim cancellation, startup ordering,
  bounded cooldown maps, version/eligibility revalidation before recording).
  The final round returned `Ready with findings` with three Low non-blocking
  notes: the separate D85 automatic HTTP queue/cooldown key, existing manual
  probe-engine cooldown retention, and recheck help/contract wording; the
  wording finding (including accepted/expired recheck help) was fixed and
  tested with no remaining behavioral findings.
- **D60 — decision (2026-12-26):** the diff from `v2.0.0` changes no TUN
  helper, lease token, unit/packaging path, persisted state schema, config key
  or secret, and no manual post-install step is required. The v2.1.0 release
  body omits `## Post-install / migration commands`; normal package/tarball
  replacement and a service/tray restart are the established upgrade flow.
- **Publication (completed 2026-12-26):** commit
  `23dcdaf223f07045d463da9ae3d16c052f671a2a` carries annotated tag `v2.1.0`
  (tag object `95a17a2239a08da83aebd6dbdcc1dffab0d24d0b`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `51989057488` on `main` and tag CI run `51989916087`
  succeeded. Release workflow run `51989916056` succeeded and published GitHub
  Release id `498734893`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.1.0, published
  `2026-12-26T18:38:18Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.1.0 notes in full
  (including `RouteLatch v2.1.0`, highlights, limits and checks, modulo
  trailing newline normalization) and omit `## Post-install / migration
  commands`. The downloaded amd64 tarball matched the published `SHA256SUMS`
  (`sha256sum --check` reported `OK`; sha256
  `17235c39e2067363d1775b4fb9b929ac5c7a9f64d4d769288f7bba83d4504551`); the
  extracted binary reported `RouteLatch v2.1.0`, commit
  `23dcdaf223f07045d463da9ae3d16c052f671a2a`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v2.1.0` (now superseded by `v3.3.0`).

## v2rayN-style pool tcping/real delay naming and terminal-only target (v2.0.0; D84/A29; implemented 2026-12-26; released 2026-12-26)

Major release `v2.0.0` from
`v1.31.0` applies the user-approved v2rayN-style names and logic to the pool
surface without changing probe measurements or health rules. `routelatch pool
tcping` replaces `pool test` (same endpoint TCP/TLS handshake probe, no
destination traffic, hysteria2 skipped without a target); `routelatch pool
real-delay` replaces `pool check` (configured egress targets over the whole
dialable pool via `pool.scan` stable cursor, same skipped/canceled/empty
honesty). The old `pool test`/`pool check` commands and compatibility aliases
were removed by explicit user decision; management op names `pool.test`/`pool.scan`
and additive `cursor`/`next_cursor`/`offset`/`next` wire fields are unchanged.
A separate terminal-only target form `pool real-delay --target HOST:PORT
[--exit ID] [--limit N]` tests one egress target through usable exits; the
terminal menu adds `Test real delay with a target…` with a target prompt, while
the tray intentionally has no target input. The tray shows `Test real delay`,
`Test tcping`, `Test tcping selected exit` (when selected) and per-row `Test
tcping this exit`; `Test first 20 usable` and `PoolTestQuickExits` are removed
from menus (CLI `--limit` remains). Display and job wording follow D84
(`Reachable · tcping checked`, `· tcping —`, `TCPING` column, `pool tcping` /
`Tcping finished`, `pool real delay` / `Real delay finished`). There are no
routing, state, config, credential, security, probe-budget, health or cooldown
changes. The batch is a **major** release under the AGENTS version semantics
because the old public CLI command names were removed; no helper, wire or lease
change exists from `v1.31.0`, so by D60 the v2.0.0 release body omits
`## Post-install / migration commands` (normal package/tarball replacement and
service/tray restart remain the established upgrade flow).

- **Implemented:** `cmd/routelatch/{commands,execute,help,menu,pool_batch}.go`,
  `internal/control/{ops_pool,protocol,ops_status}.go`,
  `internal/contract/limits.go`, `internal/trayui/{action,menu,controller}.go`,
  unit/menu/tray/CLI/acceptance tests, and live docs
  `docs/{requirements,contracts,architecture,security,usage,release-readiness}.md`,
  `README.md` and `internal/acceptance/README.md`.
- **Checks run (2026-12-26, tested before commit; focused checks re-run after
  review fixes):** `gofmt`, `git diff --check`; overlay `go vet ./...`; overlay
  `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` all packages ok
  (`internal/acceptance` 133.047s); targeted tests for `internal/control`,
  `internal/trayui`, `cmd/routelatch` green. No real tray GUI or public exit was
  exercised; tests are offline/local fixtures.
- **Review/race (completed 2026-12-26):** independent read-only review round 1
  returned `Ready with findings` (error-envelope command mismatch for
  `pool real-delay --target`, stale terminal-target paragraph in
  `docs/contracts.md`, live-doc/comment consistency); all findings were fixed
  (including unit and in-process tests for the error-envelope path) and the
  focused re-review returned `Ready`. `CGO_ENABLED=1 go test -race -count=1
  ./internal/control ./internal/trayui ./cmd/routelatch` green.
- **Publication (completed 2026-12-26):** commit
  `9ff65d86b1c1a59e1c880d509f40edcb6aba135c` carries annotated tag `v2.0.0`
  (tag object `06eafa0345a90c2ffc2439c92c201d975399c01e`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `51927772076` on `main` and tag CI run `51928484186`
  succeeded. Release workflow run `51928484136` succeeded and published GitHub
  Release id `498253055`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v2.0.0, published
  `2026-12-26T09:40:21Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v2.0.0 notes in full
  (including `RouteLatch v2.0.0`, highlights, limits and checks) and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `7a9083f18068a9358bbd5a85e700639a775473abdba643903302d47972c0fd6c`); the
  extracted binary reported `RouteLatch v2.0.0`, commit
  `9ff65d86b1c1a59e1c880d509f40edcb6aba135c`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v2.0.0` (now superseded by `v2.1.0`).

## Whole-pool test continuation and terminal Check all exits (v1.31.0; D83/A28; implemented 2026-12-26; released 2026-12-26)

Minor release `v1.31.0` from
`v1.30.0` fixes `routelatch pool test` without `--exit` so a large pool is
tested to the end instead of stopping at the first management slice with
`truncated=true`. `pool.test` now returns additive `next_cursor` tokens using an
opaque stable `(Order, ID)` cursor, and the CLI and tray Test all / first-20
actions walk them until completion (or the requested `--limit`); the 8-minute
slice budget and 10-minute management deadline are retained, `truncated=true`
is reserved for a genuinely incomplete final result, and a probe cut by the
slice budget leaves no result row or health/cooling evidence with the cursor
before that exit. `pool.scan` gains additive `cursor`/`next_cursor` while
preserving legacy `offset`/`next`; new CLI/tray clients fall back to legacy
paging against an older running service. A scan pre-checks that the slice can
cover every probe for an exit (transport plus all configured egress targets),
still attempts every configured target after a transport-probe error, rolls
back partial rows/measurements of a mid-exit cut, fails clearly instead of
looping when configured targets exceed one slice, and fails honestly on
same-cursor/no-progress or final truncated results. The new CLI command
`routelatch pool check` and terminal-menu `Check all exits` row walk
`pool.scan` over the dialable pool with configured egress targets and report
hysteria2 sidecars without a target as skipped/unverified; a non-empty pool
that verifies no exit or has all-canceled results fails (exit 12 for canceled),
while an empty pool reports `Pool checked (0 exits)`. No routing policy, config,
state schema, TUN helper, lease, unit, package path or 17-asset layout changed.

- **Checks and review:** `gofmt` and `git diff --check` clean; focused tests and
  overlay `go build ./...` / `go vet ./...` green; full overlay suite green for
  all packages (acceptance 132.105s); `go test -race` green for
  `internal/control`, `internal/trayui` and `cmd/routelatch`. Four read-only
  independent review rounds; the final verdict is `Ready` after the three
  low-severity final findings were fixed and confirmed in a focused follow-up.
  All checks are offline/synthetic; no live host, public exit or tray GUI run
  was performed.
- **D60 — decision (2026-12-26):** the diff since `v1.30.0` changes no TUN
  helper, lease token, unit/packaging path, persisted state schema, secret or
  manual post-install step. The v1.31.0 release body omits
  `## Post-install / migration commands`; normal package/tarball replacement and
  a service/tray restart to pick up the new binary are the established upgrade
  flow, not a special mandatory migration command.
- **Publication (completed 2026-12-26):** commit
  `fba57c57fb7343b997cf67223f5d5c28d43fef8a` carries annotated tag `v1.31.0`
  (tag object `398b4fc0b424347db260b3217a1ffde06afa7ecd`, created with
  `--cleanup=verbatim`); `main` and the tag were pushed to both configured
  remotes. GitHub CI run `51913738843` on `main` and tag CI run `51914593116`
  succeeded. Release workflow run `51914593113` succeeded and published GitHub
  Release id `498155199`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.31.0, published
  `2026-12-26T07:28:15Z`) with 17 assets, neither draft nor prerelease. The
  stored tag message and release body match the reviewed v1.31.0 notes in full
  (including `RouteLatch v1.31.0`, highlights, limits and checks) and omit
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`; sha256
  `abc8e0bc03a97cb265948236a80cb37775a25cb7297d1d4831e1712e3134f55f`); the
  extracted binary reported `RouteLatch v1.31.0`, commit
  `fba57c57fb7343b997cf67223f5d5c28d43fef8a`, build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. At that release the current public release
  was `v1.31.0` (now superseded by `v2.0.0`).

**Released 2026-12-26 — DNS-through-pool follow-up (v1.30.0; R16-I-3, D82/A27;
implemented 2026-12-24/25):** the follow-up adds
hostname resolver URLs resolved only at the exit, the optional
`dns_resolver_server_name` override for IP-literal URLs and bounded redirect
following (at most three hops). A..D (`f56d3b0`, `41dfd8f`/`889052f`,
`e1df806`, and harness/evidence through `8540239`) are implemented,
independently reviewed with verdict `Ready` and independently tested `PASS`;
E documentation and release-readiness preparation is finalized in this docs
batch. All recorded/final runtime evidence in this batch is local/loopback and
gated containers only (`spike/tun/evidence/r16i3-2026-12-25/`; 812 PASS / 0
FAIL / 0 BLOCKED); one early host-gated acceptance run before isolation was
enforced briefly configured the live host helper lease on-pool and was restored
immediately via the installed `/usr/bin/routelatch dns off` (host status `dns
direct/off`, TUN `on`, lease `desired=on`/`dns_mode=direct`, no host
`/etc/resolv.conf`, config or network change; see `RESULTS.md` "Host incident
disclosure and guard"). D60 is decided: the diff since `v1.29.0` (`e2720f5`)
changes no helper, wire or lease contract, so release `v1.30.0` requires no
manual post-install step and its release body must omit
`## Post-install / migration commands`. All release gates completed on
2026-12-26 (push `main` and the annotated tag to both configured remotes, CI on
main/tag, Release workflow, 17 assets, checksum/tarball verification, full
release-body/version check including `RouteLatch v1.30.0` and expected commit,
and `--cleanup=verbatim`); at that time the current public release was
`v1.30.0` (superseded by `v2.0.0`). See
"DNS-through-pool follow-up (v1.30.0; R16-I-3, D82/A27; released 2026-12-26)"
below.

**v1.22.1** is a patch that hardens the offline
QUIC sniff (R43-7): version-aware v1/v2/draft29 packet types, coalesced and
split Initials, legacy ECH, and bounded handling of corrupt input; routing,
caps and no-persist behaviour are unchanged.
**v1.21.2** stopped diagnostics from proposing a pool exit's own server address
and refused stale or suffix acceptances that would cover an exit (D65, R44).
**v1.21.1** keeps IPv6 CIDR prefixes out of the managed `NO_PROXY` so httpx-based
programs can start.
**v1.21.0** derives the registrable domain (eTLD+1) when a hostname proposal is
accepted as a domain suffix, shows the operand in the tray item, and exposes it
as an additive `proposals list` hint (D34 revision, R42).
The sections
below record the review, checks and publication
gates. The v1.0.1 evidence is in "v1.0.1 — first CI-built release
(2026-11-25)". The v1.0.0, v0.1.3, v0.1.2, v0.1.1 and v0.1.0 sections,
the history scan, name check and dependency audit remain historical evidence;
they are not repeated here. The tags, pushes and releases were authorized by
the project owner (v1.2.0–v1.26.2 under the standing authorization recorded in
`AGENTS.md` on 2026-11-26).

**CI release pipeline (D27, 2026-11-24).** From `v1.0.1` on, GitHub Actions
builds all 17 assets and creates the public GitHub Release on an annotated `v*`
tag push; nothing is built or uploaded from a local machine. The workflow is
implemented in `.github/workflows/release.yml`, was exercised by complete
pre-merge dry-runs (see "CI release pipeline (R14 unit a)" below) and is merged
into `main` (head `0183e3f`, 2026-11-24). On 2026-11-25 the project owner
authorized the first CI-built release, **v1.0.1** (patch). Four tag pushes were
made. Attempts 1 and 2 failed in the plan gate with `tag v1.0.1 is not
annotated`; the cause was `actions/checkout` rewriting the local tag ref as a
lightweight ref, not a wrong `github.sha`, and the gate now force-fetches the
real tag object (see "v1.0.1 attempts"). Attempt 3 passed the gates, created a
draft, uploaded all 17 assets, then failed in the upload verification: GitHub's
`GET /releases/tags/{tag}` answers 404 for a **draft**, so the verification
never saw the release it had just built, and the cleanup had the same blind spot
and left a draft with 17 assets (id `457460945`). The publish path now addresses
the draft by its numeric release id, and the guard/cleanup list releases instead
of looking up by tag (see "Third v1.0.1 attempt"). The owner deleted that draft
with explicit authorization on 2026-11-25, and an authenticated listing then
showed no `v1.0.1` release or draft. After independent review of the fix, the
old tag was deleted locally and on both remotes and **v1.0.1** was recreated on
the fixed, CI-green commit; attempt 4 published the release (see the v1.0.1
section). The v1.0.1 and earlier release sections below remain evidence of the
local build/upload process used for `v0.1.0`–`v1.0.0`.

## Release notes: post-install and migration commands (D60, revised 2026-12-04)

The section is conditional on the release, not on the release process. Before
tagging, decide whether this release requires any manual action after install or
upgrade. If it does, the public release body (the annotated tag message, D27) must
contain a section headed exactly:

```text
## Post-install / migration commands
```

Write the section in English; the release body is public-facing. List only the
commands that are actually required, in execution order and copyable, and name the
mode, unit, user and data directory they apply to. Mark required and optional
steps. Cover only the affected items, chosen from:

- Package or tarball replacement, when a binary or unit path changed or that
  replacement is itself the manual step being described.
- Desktop app/tray restart, headless restart, autostart recreation.
- Opt-in user service: `service install --force` when the unit path or content
  changed, `daemon-reload`, restart, and the unit name.
- Hand-written system unit: unit name, `ExecStart`, `daemon-reload`, restart.
- TUN helper: `sudo routelatch tun setup`, helper restart or `tun off`/`tun on`,
  and whether the change is in the main binary or the root-owned helper copy.
- Proxy environment: `routelatch env ...`, and whether a restart is required.
- Custom `--data-dir` / multiple instances: which data directory and user the
  commands must target.
- Pool/source refresh: `pool refresh --all`, `pool repoint`, `pool sources`, and
  re-pinning an exit whose id changed.
- State/config migration, backup and rollback.
- Other changed paths or unit content.

Do not repeat generic install instructions for modes that need no action. If no
manual step is needed, omit the section entirely; it must not appear just to say
there is nothing to do. The `Release` workflow still checks only that the message is
non-empty; this remains a manual release gate.

Past release notes are historical and are not rewritten.

**Tag creation and headings (2026-12-02).** `git tag -a -F <file>` applies the
default `strip` cleanup, so lines that begin with `#` are removed from the
annotated tag message. The v1.17.0 tag lost its section headings this way; the
published body was corrected through the GitHub API. Create release tags with
`git tag -a --cleanup=verbatim -F <file>`, then read the stored message back with
`git for-each-ref --format='%(contents)'` and check that the exact heading is
present before pushing.

## DNS display hints for IP-literal proposals (v1.28.0, 2026-12-15)

Minor release `v1.28.0` from `v1.27.0` (D78/A23): passive observation of plain
DNS answers on the existing direct port-53 TUN path labels IP-literal proposals
with `domain (ip:port)` or `ip:port (IP only)`. Hints are in-memory,
short-lived, cleared on TUN disable/stop, never persisted/logged or exposed in
public status, and are display-only (accepting still creates the stored IP
rule; routing, policy and the DNS path are unchanged).

- **Limits:** only plain DNS through TUN is observed (not DoH/DoT, upstreams
  that bypass TUN, or failures before DNS/SNI); real TUN DNS traffic was not
  exercised in this batch. Verification used focused tests, patched-handler
  tests and the full offline suite.
- **Checks and review:** full suite `go test -count=1 -p 1 -timeout=15m ./...`
  green; `go build` and `go vet` green; focused `-race` on `internal/tun`;
  independent reviews closed `Ready` / `Ready with findings`.
- **Publication (completed 2026-12-15):** annotated tag `70ac44b0…` on commit
  `d80126d`; CI main run `49390948810`, CI tag run `49392169030` and Release
  workflow `49392169926` succeeded; public Release id `482303670` has 17 assets
  and is neither draft nor prerelease. The downloaded amd64 tarball passed its
  `SHA256SUMS` line and reported `RouteLatch v1.28.0` on `d80126d`; D60
  required no post-install section.

## Refuse automatic IP-literal proposals (v1.28.1, 2026-12-18)

Patch release `v1.28.1` from `v1.28.0` (D79/A24): automatic diagnostics refuse
every IP-literal destination (IPv4/IPv6, any port) with reason `ip_literal`
before queueing a probe, creating no probe, queue entry or proposal; the
pool-exit endpoint guard keeps precedence. Manual `diagnose ip:port` and
`proposals recheck` remain available, and D78 labels, Accept, retention, D21,
routing and config keys are unchanged.

- **Checks and review:** `gofmt` and `git diff --check` clean; overlay
  `go build`/`go vet` green; `-race` on `internal/diagnostics` and
  `internal/control`; full offline suite green (acceptance 136.971s);
  independent review `Ready with findings`, with both Important findings closed
  (`Ready`).
- **Publication (completed 2026-12-18):** annotated tag `16ce65d0…` on commit
  `808fed4`; CI main run `50370145032`, CI tag run `50371438334` and Release
  workflow `50371438490` succeeded; public Release id `488385049` has 17 assets
  and is neither draft nor prerelease. The downloaded amd64 tarball passed its
  `SHA256SUMS` line and reported `RouteLatch v1.28.1` on `808fed4`; D60
  required no post-install section.

## DNS-through-pool follow-up (v1.30.0; R16-I-3, D82/A27; implemented 2026-12-25; released 2026-12-26)

This batch is the user-approved DNS-through-pool follow-up (D82/A27; design in
`docs/r16-i-3-dns-followup.md`, contract in `docs/contracts.md §12.9`). It adds
ASCII hostname DoH resolver URLs resolved only by the selected exit as a
`DestDomain` through the existing DNS-egress exception (never local/system DNS),
an optional `dns_resolver_server_name` override for IP-literal resolver URLs,
and bounded manual redirect following (301/302/303/307/308; at most three hops,
four requests total, fresh connection/TLS and shared timeout per hop, canonical
path/loop detection, no retry/replay/cache/direct fallback). Preserved
invariants include default-off DNS, DoH-only transport, State-only backups,
D21 redaction, config schema 2, additive omitted-when-empty key, no
`PolicyVersion` bump for DNS-only changes and no system DNS or routing-rule
change. `dns_resolver_redirect_invalid` is the one new fixed warning/reason;
`config set`/`get`, Terminal menu and help cover the new key while the tray
stays unchanged.

- **Status:** R16-I-3A..D implemented, runtime-proven and independently
  reviewed with verdict `Ready`; independent tests passed for each unit.
  A contract/schema/validation/parser/canonical path `f56d3b0` (review `Ready`
  with cross-unit findings only; independent test `PASS`); B forwarder
  hostname/SNI/server-name, bounded redirects and `FailureRedirectInvalid`
  `41dfd8f` with fix `889052f` (review findings resolved including the
  body-drain major; independent review `Ready` and independent test `PASS`,
  including HTTP/2/HTTP/1 redirect behavior and bounded body); C pool/control/
  CLI/menu/help/D21 `e1df806` (review `Ready`, commit trailer nit amended;
  independent test `PASS`); D local/loopback harness, gated acceptance and
  evidence `784de43` → `ae916b0` → `a47b6cf` → `8540239` (final isolated
  container harness **812 PASS / 0 FAIL / 0 BLOCKED**; final independent review
  `Ready`; independent test `PASS`; host-safety guard container-only). E
  documentation and this readiness record are finalized in the docs commit;
  the finalized release commit `ae0aadc` carries annotated tag `v1.30.0` and
  all orchestrator release gates completed on 2026-12-26. At that release the
  current published release was `v1.30.0` (now superseded by `v2.0.0`).
- **Evidence and checks:** `spike/tun/evidence/r16i3-2026-12-25/RESULTS.md`,
  `matrix.tsv` (812 PASS / 0 FAIL / 0 BLOCKED; S10 adds 451 PASS), gated
  internal/tun and acceptance outputs, tray offline-unit output and
  `89-tool-checks.txt`; pinned-overlay full suite in an isolated `--network
  none` container 34 ok (5 no-test; acceptance 130.441s); `-race` on changed
  packages and gated acceptance process, overlay `go vet`, `gofmt`, `bash -n`
  and `git diff --check` clean; secret/private-path scan on changed files clean.
  The host-safety guard requires the container-only marker and refuses host
  helper artifacts; no host helper/network/`/etc/resolv.conf` setting was changed
  by the final evidence run. One early host-gated acceptance run before isolation
  was enforced briefly configured the live host helper lease on-pool and was
  restored immediately via the installed `/usr/bin/routelatch dns off` (host
  status `dns direct/off`, TUN `on`, lease `desired=on`/`dns_mode=direct`,
  `rl-tun0` routes 3/3; no host config/network/`/etc/resolv.conf` edit); all
  recorded/final evidence in the directory is container-isolated
  (`RESULTS.md`, "Host incident disclosure and guard").
- **Limits:** exit-side hostname resolution is proven via a local fixture map
  (SOCKS domain destination observed, zero local DNS canary hits); no public
  resolver or real-exit probe was run. `state=applying` pause is asserted by
  control unit tests while runtime probes prove no direct fallback; accepted
  `failed_closed` entries in swap transition windows are timing-dependent and
  contain no `bad`/direct entries. Local OWS `Location` wording was corrected to
  account for HTTP/2 header whitespace preservation plus the product trim in
  `internal/dnsforwarder/doh.go` (covered by the HTTP/2 E2E cell and unit test).
  Full suite/race ran in disposable isolated containers because this workstation
  has a live host helper socket; tray coverage is offline unit tests only; the
  race-instrumented product binary/fixture runtime scope is as stated in
  `RESULTS.md`. Historical research snapshots and D81/A26 records are unchanged.
- **D60 — decision (2026-12-26):** verified from `git diff --name-only
  e2720f5..HEAD` and `git diff --stat` since `v1.29.0` that no TUN helper,
  lease token, wire field, unit/packaging path or persisted state schema changed
  in this batch; the only persisted schema change is the additive Config key
  `dns_resolver_server_name` (Config is not in State backups and schema remains
  2). Therefore no manual post-install or migration action is required, and the
  annotated `v1.30.0` tag/release body must omit the
  `## Post-install / migration commands` section entirely; the `v1.29.0`
  `sudo routelatch tun setup` requirement is not repeated for this batch.
- **Publication (completed 2026-12-26):** `main` and the annotated tag
  `v1.30.0` were pushed to both configured remotes. The tagged commit is
  `ae0aadccf4772e48c1375232ea371dc887e17a08`, carrying annotated tag object
  `42bc9ba92f4e134824a2636b9e70245a2612419b` created with
  `--cleanup=verbatim`; the stored tag message and GitHub release body match
  the reviewed v1.30.0 notes in full (including `RouteLatch v1.30.0`, the
  highlights, limits and checks) and omit `## Post-install / migration
  commands`. GitHub CI run `51850931034` on `main` at that commit succeeded;
  the tag CI run `51851682953` also succeeded. The `Release` workflow run
  `51851682958` succeeded and published GitHub Release id `497754796`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.30.0, published
  `2026-12-25T21:46:55Z`) with 17 assets, neither draft nor prerelease. The
  downloaded amd64 tarball matched the published `SHA256SUMS`
  (`sha256sum --check` reported `OK`; sha256
  `672b8cf7424e02b0175dc95779ef9f02962a5f773c558641fa0c9edc436d9aeb`); the
  extracted binary reported `RouteLatch v1.30.0`, commit
  `ae0aadccf4772e48c1375232ea371dc887e17a08` and build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change. The release notes draft was reviewed and
  contained no secrets, private paths or private connection data; D60 required
  no post-install section and none was published.

## DNS through the pool and D81/A26 (v1.29.0; R16-I-1, D80/A25; D81/A26; released 2026-12-23)

R16-I-1 adds an independent opt-in `dns` switch (`routelatch dns status|on|off`,
plus `config set dns.resolver` and `config get`) that routes plain DNS captured by
TUN through a user-supplied IP-literal DoH resolver over the existing pool. A
small loopback relay in the TUN service hands captured port-53 UDP/TCP to an
engine forwarder; it is not a routing mode or `udp_mode` value, does not change
rules, bypass, exit selection, TCP/UDP routing or system DNS, and stays off by
default; direct DNS remains the default after this release, and the new switch
is opt-in. The tray
exposes only `DNS: Direct`/`DNS: Pool (DoH)`/`DNS: Pool unavailable` and one
single-click checkbox, never the resolver URL, query, domain, destination or exit.
The v1.29.0 batch also carries the reviewed D81/A26 intermittent direct-timeout
work (`1ad1665` implementation, `9b198ba` review fixes, record `818d673`),
merged with the DNS-through-pool branch at `6eaaf5c` with user approval before
release.

- **Status:** R16-I-1A..F implemented, independently reviewed and tested with
  verdict `Ready`; G docs finalized in `93fed5c`/`d9b469b`. The final independent
  review of `d9b469b`+`6eaaf5c` returned `Ready with findings` (no
  release-blocking findings; non-blocking minors closed in the final docs
  commit). D81/A26 was reviewed `Ready` on its branch and merged at `6eaaf5c`.
  The release record was finalized at commit `3060e15`, which is the tagged
  commit.
- **Commits:** A contract/schema/validation `82ca93f`, fix `cb516f2`; B loopback
  DoH forwarder `c88f3aa`, fix `e78399c`; D TUN relay/fixed redirect/live swap/
  lease compatibility `34f0565`, fix `a428586`; C DNS-egress exception and
  control lifecycle `7807153`, fixes `81aea48`/`c4ae9a5`; E CLI/Terminal/tray/help
  `0fa982b`, fix `7360855`; F local-fixture runtime proof and gated tests
  `aab549c`, harness fix `694f987`, evidence refresh `c4da76d`, supporting
  discriminating test `75e64de`; G docs `93fed5c`/`d9b469b`; D81/A26
  `1ad1665`/`9b198ba`, record `818d673`; merge `6eaaf5c`.
- **Evidence and checks:** G docs fix `d9b469b`; merge `6eaaf5c`.
  Independent final review at `d9b469b`+`6eaaf5c`: `Ready with findings`
  (non-blocking minors closed in this docs commit). Independent tester at
  `6eaaf5c`: overlay setup; `gofmt -l cmd internal` empty; `git diff --check`
  clean; `CGO_ENABLED=0 go build ./...` and `go vet ./...` exit 0; full
  `CGO_ENABLED=0 go test -count=1 -p 1 -timeout=15m ./...` with CI overlay
  GOFLAGS: run 1 33 ok/1 fail/5 no-test (flake
  `TestStalePoolEndpointProposalIsRedactedAndRecheckable` — `${expires_at}`
  fractional digits matched `8443`; isolated rerun PASS), run 2 33 ok/1 fail/
  5 no-test (known flake `TestSessionBusHandshakeHonoursDeadline/tray_probe`;
  isolated rerun PASS), run 3 34 ok/0 fail/5 no-test green;
  `CGO_ENABLED=1 go test -race -count=1 ./internal/diagnostics
  ./internal/control ./internal/proposals ./internal/probes` 4/4 ok. No
  host/network/DNS/live verification was performed (offline scope). Earlier
  local-fixture evidence: local-fixture/`--internal` container run with
  loopback-only `resolv.conf` and no public resolver or real-exit probe:
  `spike/tun/evidence/r16i3-2026-12-21/RESULTS.md`, `matrix.tsv` (340 PASS /
  0 FAIL / 0 BLOCKED, groups S0–S9) and `90-full-go-test.txt`; gated
  `internal/tun` (`RL_TUN_TEST=1 RL_TUN_ISOLATED_NETNS=1`),
  `internal/acceptance` (`RL_ACCEPT_DNS_TEST=1`) and tray offline-unit tests
  green.
- **Limits:** systemd-resolved, LAN resolvers and application/browser DoH are
  source-faithful simulations only (no real resolved daemon or system DNS
  change); the TUN service-down window (~1.2 s, D29/R-25) remains a documented
  limit, not fail-closed; the tray GUI was not launched (offline unit tests
  only); old-helper/old-lease compatibility was exercised through fixtures/seams;
  transition probes were bound to `rl-tun0`. D21 keeps resolver URL out of
  status/tray/logs/helper output (only explicit Config and `config get` show it),
  and existing pool `display_name` state/State backup behavior is unchanged.
- **Publication (completed 2026-12-23):** minor release `v1.29.0` covering
  both DNS-through-pool and D81/A26. The finalized release-record commit
  `3060e1579a63f6e34cc5878e49c0ea103002523b` carries annotated tag object
  `b37364a86b75889a35d11668ca0124433dc902f3`, pushed to both remotes. GitHub
  CI run `51423747090` on `main` at that commit succeeded; the `Release`
  workflow run `51425028593` succeeded and published GitHub Release id
  `495164993`
  (https://github.com/m-hosseinpour/routelatch/releases/tag/v1.29.0) with 17
  assets, neither draft nor prerelease. The release body includes
  `RouteLatch v1.29.0` and the exact D60 heading
  `## Post-install / migration commands`. The downloaded amd64 tarball matched
  the published `SHA256SUMS` (`sha256sum --check` reported `OK`); the extracted
  binary reported `RouteLatch v1.29.0`, commit
  `3060e1579a63f6e34cc5878e49c0ea103002523b` and build date
  `2023-11-14T22:13:20Z`. No secrets, private connection data, new remotes or
  publication-destination change.
- **D60 — required release-note section:** because the package/tarball upgrade
  does not replace the root-owned helper copy under `/usr/libexec/routelatch/`,
  the annotated tag message that becomes the public release body MUST include a
  section headed exactly `## Post-install / migration commands` (English,
  copyable, ordered, with optional steps marked). Keep it to the required action
  for existing TUN users; a custom `--data-dir` user still keeps passing that
  flag to regular commands while `tun setup` targets the shared helper/unit.
  Draft:

```text
## Post-install / migration commands

Existing TUN users must refresh the root-owned TUN helper after upgrading the
RouteLatch binary. The package or tarball upgrade does not replace the helper
copy under `/usr/libexec/routelatch/tun-service`:

    sudo routelatch tun setup

Run it as the same invoking user that originally ran setup (setup records that
uid) for the system TUN unit `routelatch-tun.service`/`routelatch-tun.socket`.
This command writes the root-owned system TUN unit/socket under `/etc/systemd/system`
(`routelatch-tun.service`/`routelatch-tun.socket`), `/etc/routelatch/tun.json`, the
`/etc/tmpfiles.d/routelatch-tun.conf` entry and the root-owned helper under
`/usr/libexec/routelatch/`; your user data directory (`~/.local/share/routelatch` by default, or the custom
`--data-dir <path>` you use for your RouteLatch commands) is not rewritten. If
you use a custom `--data-dir`, keep passing it to your `routelatch` commands
(e.g. `routelatch --data-dir <path> dns status`).

Optional, only if TUN coverage was active and you want it to pick up the new
helper immediately:

    routelatch tun off
    routelatch tun on
```

## Engine updates, external engine, MAC, TLS privacy and proposal redaction (2026-12-14 batch; released as v1.27.0)

This batch adds the opt-in external Xray process (D73), engine release checks and
verified installs (D74), reversible per-profile MAC randomization (D75), TLS
fingerprint policy and opt-in ClientHello fragmentation (D76), and proposal
redaction plus an opt-in UDP avoid list (D77). The implementation and the final
UI/menu and documentation alignment are complete; the batch was squashed into
commit `a09c500` and released as `v1.27.0`. The full suite is green four times,
and a real Xray install was verified.

**Completed before publishing.**

- `gofmt -l internal cmd` clean; `go build ./...` and `go vet ./...` were green
  on the UI batch; the final batch commit passes the full suite below.
- Full suite `go test -count=1 -p 1 -timeout=15m ./...` green four times
  (acceptance 134.659s, 134.528s, 135.455s and 134.100s).
- `-race` green on the changed packages (`engine`, `control`, `update`,
  `xrayexec`, `macrand`, `trayui`, `frontend`). One run under the full
  package load hit a flake in `internal/frontend`
  (`TestCommittedTunnelKeepsUploadIndependentOfClientReads`); that test then
  passed 5 standalone and 2 full-package runs, and this batch does not touch its
  TCP path.
- Live install: `update install xray` downloaded `26.11.9` from GitHub, verified
  the recorded digest/size, installed it under a temporary data directory, and
  `xray version` ran on the installed binary; status reported
  `installed=true`/`installed_version=26.11.9`. The temporary service and
  worktree were removed; no system binary was replaced.

**Release verification (completed).**

- CI main run `49200191614` and CI tag run `49200890651` are green on
  `a09c500`; the Release workflow `49200890606` completed successfully.
- Public Release `v1.27.0` (id `481043734`) has 17 assets and is neither a draft
  nor a prerelease.
- The downloaded amd64 tarball matched its `SHA256SUMS` line and reported
  `RouteLatch v1.27.0` on `a09c500`. D60 required no post-install section.
- The final UI/menu review findings were closed: the P2/P3 items (tray install
  completion ignoring the service notice, the managed install not being recalled
  after a restart, a partial check failure reported as clean, over-redaction of
  asset names, and the embedded-mode managed-install overlay) were fixed; the
  delta re-review returned **Ready** and its independent test passed. The
  contract drift finding is addressed in `docs/contracts.md`.
- Engine installs stay below the user state directory; no system binary is
  replaced by this batch.

**Update trust model.** The check reads only the official GitHub
`/releases/latest` endpoint for `XTLS/Xray-core` and `SagerNet/sing-box`, selects
the exact engine/platform asset, and verifies its recorded `digest` and size
before extraction. There is no upstream signature and no independent publisher
key, so trust is explicit TOFU through GitHub and its TLS: a compromise of that
account/host is outside RouteLatch's verification. `updates.check` is on by
default (at most one automatic check per 24h, ETag-aware); `updates.auto_install`
is off by default. Auto-install, when enabled, is fail-closed: sing-box only
within the same minor, Xray year/major jumps need confirmation, and failures
leave the previous binary untouched. Nothing restarts the engine automatically;
the UI must say that a restart is required. The install/check RPC budgets are
90s/15m server-side with a slightly larger client budget. A missing external
binary does not block an explicit install: the installer compares the latest
stable release against the embedded core (Xray) or the current version
(sing-box) and refuses a release older than that floor.

**External engine gating and no fallback.** `engine.external` is opt-in and only
usable with TUN off, `udp_mode=off`, and an absolute executable from
`ROUTELATCH_XRAY_EXEC` or `<state>/engines/xray/current/xray` (never `PATH`) that
is not older than the embedded core. Dial success is `ProofAccepted`, not
destination confirmation. A start/Sync/process failure marks affected
Xray-native exits temporarily `external_unavailable` in views without rewriting
state; it never falls back to the embedded core or direct, and UDP is refused
rather than downgraded. `tun.enable` and non-off UDP modes are refused while the
mode is configured/active. A configuration with `engine_external=true` must be
turned off before downgrading to a binary that predates the key; the old binary
would silently run the embedded core.

**MAC scope and permission.** MAC randomization is a system change, not
anonymity: it touches only the active Wi-Fi/Ethernet profile that carries the
default route, only its cloned-MAC property, and only after an explicit
interactive confirmation (or `--yes`). It requires NetworkManager
`settings.modify=yes`, never prompts/escalates, is refused while TUN is on, and
keeps a private `0600` journal under `<state>/mac`. `mac reset --force` discards
the journal without touching NetworkManager; a failed post-write step restores
the journaled value and reactivates the link. IP, DNS, hostname, association,
global defaults, scan randomization and unrelated profiles are unchanged.

**TLS fragment limits and DNS.** `privacy.tls_fragment` is off by default; when
on it only splits the first TCP writes of eligible TLS/REALITY outbounds
(`raw`/`tls`, `ws`, `grpc`, XHTTP unless its ALPN is exactly `["h3"]`). It does
not hide or encrypt SNI, does not add padding, does not cover QUIC/UDP, and does
not enable mux or TCP Fast Open. IPv6 remains covered under TUN, but ordinary DNS
is still the documented D15 leak and must not be described as fixed. The
fingerprint gate rejects `unsafe`/`hellogolang` for TLS and REALITY with
`unsupported_fingerprint` and unknown uTLS names with `invalid_fingerprint`; no
plain-Go-TLS fallback is introduced.

**Runtime gaps and remaining checks.** Before publishing, record that these are
still not live-proven: a real external Xray process (the verified install only
ran `xray version`), a real MAC apply/revert on NetworkManager, and UDP from a
real public exit. The public GitHub install ran against a temporary data
directory, not a user's normal state directory. Do not turn these into claims in
the release notes. D60 is not expected for this batch unless packaging, units or
data-directory migration actually change; if the final batch leaves the package,
unit and state layout untouched, the annotated tag must not carry a
`## Post-install / migration commands` section merely to say there is nothing to
do.

## Crisp tray icon at small physical sizes (v1.26.3, 2026-12-13)

Patch release `v1.26.3` from `v1.26.2` (D72): v1.26.2 already made the panel
draw a native 28px render for the logical 22px icon at 1.25×, and a fresh 1:1
crop proved the host no longer rescales it, but the icon still looked soft.

- **Diagnosis:** two causes remained. (1) `trayCanvas.finish()` wrote
  straight-alpha colours into `image.RGBA`; deedles' ARGB32 conversion divides
  by alpha once more, so every antialiased edge reached Plasma with the wrong
  colour (a pink/green halo around the rounded body). (2) At 22–33px the SVG
  route stroke (`12/128`) is only 2.1–3.1px and the badge ring 1–1.4px, so
  antialiasing left no solid core.
- **Scope:** renders are now stored alpha-premultiplied. Physical sizes 22, 28
  and 33px use an optical variant (route `15/128`, stops `12.5/128`, badge
  ring/bar 1.5× the 22px unit); 39px and above keep the exact SVG geometry.
  Logical size, colours, badge positions, tooltip, menu, routing behaviour and
  `packaging/routelatch.svg` are unchanged; rendered sets are still cached.
- **Artifact impact:** only the Go binary changes; no dependency, config/state
  schema, persisted data or the 17-asset layout changed.
- **Checks run (working tree, 2026-12-13):** `gofmt -l internal/app` clean;
  overlay `go build ./...` and `go vet ./...` green; full overlay suite
  `go test -count=1 -p 1 -timeout=15m ./...` green (30 packages ok;
  acceptance 135.3 s); `-race` on `internal/app` (122.6 s) and
  `internal/trayui` (8.8 s) green; new `TestTrayStatusIconOpticalSize` and
  `TestTrayStatusIconStoresPremultipliedAlpha`. Live check: a temporary
  overlay build on the live data dir served all eight `IconPixmap` sizes; the
  1:1 panel crop matched the native 28px render of the live state
  (ready/targeted, desktop off, TUN off) with RMSE 0.10 and max channel error
  1.5/255, with no coloured edge halo. The temporary unit was stopped, the
  installed app started again from its desktop entry and `tun on` restored.
- **Limits:** only one Plasma 6.6.7/X11 host at 1.25× was checked; other
  scales and hosts rely on the same exact-size rule. A host that reads only
  the first `IconPixmap` entry now gets the optical 22px render, which is the
  intended small-size artwork. Wayland/GNOME remain untested for this surface.
- **Review:** presentation-only rendering change; no authentication,
  persisted-data or incompatible-contract change. An independent read-only
  review returned **Ready**; its comment and test-strength suggestions were
  applied.
- **Publication gates:** met for `v1.26.3`. CI on `main` (run `49160844604`),
  CI on the tag (run `49161471473`) and `Release` (run `49161471465`) all
  succeeded; the annotated tag `v1.26.3` (object `6b221c8f…`) publishes public
  Release id `480796456` (not draft, not prerelease) with the 17 unchanged
  assets including `SHA256SUMS`. The publish job verified all 17 uploaded
  assets against the built name, size and sha256 digest, and CI confirmed that
  the built binary reports `RouteLatch v1.26.3`. The published `SHA256SUMS`
  downloaded locally and its amd64 line is `e6da329a…`; a fresh local download
  of the 42 MB tarball timed out against the asset CDN (network limit on
  2026-12-13), so the workflow's post-upload digest check stands in for a local
  `sha256sum -c`. Binary-only patch: no D60 post-install/migration command is
  needed.

## Exact-size tray renders on scaled panels (v1.26.2, 2026-12-09)

Patch release `v1.26.2` from `v1.26.1` (D71 follow-up): v1.26.1 delivered 22,
44 and 88px renders and the host read all three, but a 1.25× panel asks for a
28-physical-pixel icon. Qt picked the 44px entry and resampled it to 28, so the
icon still looked soft.

- **Diagnosis:** a 1:1 crop of the panel icon matched a 44→28 bilinear
  downscale (RMSE 3.54) far better than a native 28px render (RMSE 10.99) or a
  22→28 upscale (RMSE 13.03). The host was selecting the right kind of pixmap;
  the size step was simply missing.
- **Scope:** the StatusNotifierItem now carries 22, 28, 33, 39, 44, 55, 66 and
  88px renders, the physical sizes of the logical 22px panel icon at 1, 1.25,
  1.5, 1.75, 2, 2.5, 3 and 4×. Qt picks the smallest pixmap whose area covers
  the requested physical size, so the exact render is drawn 1:1 instead of
  resampling a much larger one. 22 stays first for a host that only reads the
  first entry. Colours, badges, tooltip, menu and routing behaviour are
  unchanged; rendered sets are cached, so tooltip-only changes do not re-render.
- **Artifact impact:** only the Go binary changes; no dependency, config/state
  schema, persisted data or the 17-asset layout changed.
- **Checks run (working tree, 2026-12-09):** `gofmt -l internal cmd` clean;
  overlay `go build ./...` and `go vet ./...` green; full overlay suite
  `go test -count=1 -p 1 -timeout=15m ./...` green (30 packages ok; acceptance
  136.0 s); `-race` on `internal/app` (127.4 s) and `internal/trayui` (13.7 s)
  green. One pixmap set renders in about 69 ms and is cached for icon-unchanged
  updates. Live D-Bus check: the temporary `v1.26.2-dev` build served
  `(22,22)`, `(28,28)`, `(33,33)`, `(39,39)`, `(44,44)`, `(55,55)`, `(66,66)`
  and `(88,88)`. The offline 16× comparison of the native 28px render against
  the previously captured 44→28 screen pixels shows tighter route and badge
  edges. A fresh panel capture after the change was blocked because the session
  was showing its lock screen; the selection is also settled by Qt's documented
  smallest-covering-area rule.
- **Limits:** a host that reads only the first `IconPixmap` entry keeps the 22px
  render; a panel whose logical icon size is not 22 gets the nearest step and
  may still resample slightly. The tray still needs a StatusNotifier host, and
  Wayland/GNOME remain untested for this surface.
- **Review:** presentation-only rendering change; no authentication,
  persisted-data or incompatible-contract change, so no independent review is
  required (same reasoning as v1.26.1).
- **Publication gates:** met for `v1.26.2`. CI on `main` (run `48181346904`),
  CI on the tag (run `48182709856`) and `Release` (run `48182709882`) all
  succeeded; the annotated tag `v1.26.2` (object `54af4d1a…`) publishes public
  Release id `474453380` (not draft, not prerelease) with the 17 unchanged
  assets including `SHA256SUMS`. The downloaded amd64 tarball matched its
  `SHA256SUMS` line and reports `RouteLatch v1.26.2` on commit `8794893`.
  Binary-only patch: no D60 post-install/migration command is needed.

## High-resolution tray icon (v1.26.1, 2026-12-08)

Patch release `v1.26.1` from `v1.26.0` (D71): the StatusNotifierItem carried one
22×22 pixmap, so a panel with a non-integer or HiDPI scale upscaled it and the
tray icon looked soft. A 1.25× Plasma panel was the reported case; its DBus
`IconPixmap` contained only `(22, 22)`.

- **Scope:** the same application artwork (`packaging/routelatch.svg`) is now
  rendered natively at 22, 44 and 88 px and all three pixmaps are sent,
  smallest first. The host picks the smallest pixmap that covers its scaled
  panel size and downsamples it. Badges are drawn as scaled geometry with
  anti-aliased edges instead of hand-tuned pixels; the logical 22px layout,
  colours, badge positions, tooltip/menu text and routing behaviour are
  unchanged. Rendered pixmaps are cached, so title/tooltip changes (live counts
  and open connections) do not re-render the artwork.
- **What changed for users:** a HiDPI or scaled panel shows a sharp tray icon
  instead of an enlarged 22px bitmap. A host that reads only the first pixmap
  gets the unchanged 22px render.
- **Artifact impact:** only the Go binary changes; no dependency, config/state
  schema, persisted data or the 17-asset layout changed. The desktop-entry SVG
  is unchanged.
- **Checks run (working tree, 2026-12-08):** `gofmt -l internal cmd` clean;
  overlay `go build ./...` and `go vet ./...` green; full overlay suite
  `go test -count=1 -p 1 -timeout=15m ./...` green (30 packages ok; acceptance
  138.1 s); `-race` on `internal/app` (121.4 s) and `internal/trayui` (8.7 s)
  green. `TestTrayStatusPixmapsCoverHighDPI` checks ascending 22/44/88 renders,
  the body/corner and scaled badge geometry, and that the largest render has
  anti-aliased edges; `TestDeedlesIconCacheIgnoresTooltipOnlyChanges` checks the
  render cache. Live check on the 1.25× Plasma/X11 panel: the v1.26.0 tray
  served one `(22, 22)` pixmap; the temporary overlay-pinned `v1.26.1-dev`
  build (same live data dir) served `(22, 22)`, `(44, 44)` and `(88, 88)`, and
  an 8× crop showed the smoother route and body corner with the same badges.
  TUN coverage was turned back on after the restart.
- **Limits:** older hosts that only read the first `IconPixmap` entry keep the
  22px render; the tray still needs a StatusNotifier host, and Wayland/GNOME
  remain untested for this surface. The live check used a temporary build; the
  permanent fix ships in the release.
- **Review:** presentation-only rendering change; no authentication,
  persisted-data or incompatible-contract change, so the earlier tray-icon
  patches' reasoning applies (no independent review required).
- **Publication gates:** met for `v1.26.1`. CI on `main` (run `48158523271`),
  CI on the tag (run `48159951313`) and `Release` (run `48159951535`) all
  succeeded; the annotated tag `v1.26.1` (object `b583ae5f…`) publishes public
  Release id `474334933` (not draft, not prerelease) with the 17 unchanged
  assets including `SHA256SUMS`. The downloaded amd64 tarball matched its
  `SHA256SUMS` line and reports `RouteLatch v1.26.1` on commit `545786c`.
  Binary-only patch: no D60 post-install/migration command is needed.

## Zero healthy exits: alert, guardian and confirmation (v1.26.0, 2026-12-08)

Minor release `v1.26.0` from `v1.25.1` (R27, D70): a pool can have usable exits
while none has proven egress. In targeted and all-proxy that means approved
traffic fails even though `usable` looks healthy. The release adds four pieces.
A persistent `urgency=2` alert fires once per `healthy == 0` episode in targeted
and all-proxy, with one recovery notification and no repeat when the reason
changes; it does not fire in all-direct or stopped. The existing D48 guardian
sweep also runs on `healthy == 0`: bounded, with the existing cadence, budget
and semaphore, and without changing mode, rules, selection, `PolicyVersion` or
falling back direct. Without an egress target the alert stays
`retrying=false` and normal rotation keeps its cadence. Switching to all-proxy
while `healthy == 0` asks for a cancelable confirmation in the interactive CLI
and the tray; JSON and non-interactive CLI calls get a notice and continue.
`status` gains additive `usable_count`, `healthy_count` and `alert.reason`
fields, and the tray and tooltip show usable and healthy separately. D48
zero-usable behaviour, D11/A03 fail-closed routing, D21 redaction,
health/cooldown/selection and the probe budget are unchanged.

- **Scope:** `internal/contract`, `internal/control` (guardian, status and
  service), `internal/trayui` (action, backend, controller, menu and types),
  `cmd/routelatch` (execute, commands, help and menu),
  `internal/acceptance/a21_zero_healthy_test.go`, and
  `docs/{requirements,contracts,architecture,implementation-plan}.md` plus
  `README.md`. No package path, 17-asset layout, unit, helper or persisted
  state/config schema changed; the status fields are additive.
- **Checks run:** `gofmt -l` clean on the changed files; `git diff --check`
  clean; overlay `go build ./...` and `go vet ./...` green; focused
  `go test -count=1` on `internal/control`, `internal/trayui`,
  `cmd/routelatch`, `internal/pool` and `internal/probes` green; acceptance A13
  recovery and A21 D70/D21 green; full overlay `go test -count=1 ./...` green;
  `-race` green on the changed packages. Main CI run `48054782760` succeeded.
  The first tag CI run `48056372838` failed only in the known D-Bus flake
  `TestSessionBusHandshakeHonoursDeadline/tray_registration` (0.20s); attempt 2
  of the same run succeeded.
- **Limits:** a real Plasma/KDE tray session and the interactive TTY
  confirmation prompt were not run; the evidence is source plus in-process
  tests, and acceptance exercises only the non-interactive/`--json` path. A
  targetless pool can keep the light alert until real traffic or a healthy
  target appears, the same honest D36/D57 limit. No real-exit/provider or TUN
  cell ran in this batch.
- **Publication:** annotated tag `v1.26.0` (object
  `637ff1904ba9d74dc797c0470ffb71120fe6cfc3`) on commit
  `c7be6e89e9482935e48179cc60b60abc7705068e`. Release run `48056372646`
  published public release id `473687605` (`2026-12-08T12:16:22Z`), neither
  draft nor prerelease, with 17 assets. The downloaded
  `routelatch-v1.26.0-linux-amd64.tar.gz` (`23e1951a…`) and
  `routelatch_1.26.0_amd64.deb` (`3bcaf336…`) both passed their `SHA256SUMS`
  lines, and the extracted binary reports `RouteLatch v1.26.0` at commit
  `c7be6e8`. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the change adds alerts, a guardian trigger, a confirmation
  and additive status fields without changing the install layout, units or
  persisted data.

## Manual restart request race (v1.25.1, 2026-12-07)

Patch release `v1.25.1` from `v1.25.0`: a manual restart request that arrived
once the supervisor had published `ready` was dropped as
`queued_during_restart`, so the old engine kept running and the restart never
happened. The restart queue is now drained before the `ready` record and event
are published: requests from the actual restart window are still ignored, and
requests observed after `ready` reach the loop. A regression test pins the
`ready` write open through `ownerWrite`, queues a second request inside that
window, and requires the next engine generation.

- **Scope:** `internal/app/supervisor.go` and `internal/app/restart_test.go`. No
  CLI, management, state/config, package path, unit, helper or 17-asset layout
  changed.
- **Checks run:** the tag commit's CI suite (main run `47910920171`, tag push
  run `47912224922`) was green, including the new regression test. The
  downloaded amd64 tarball passed its `SHA256SUMS` line and the extracted
  binary reports `RouteLatch v1.25.1` at commit `9f84cf5`.
- **Limits:** the evidence is the automated in-process suite; no live
  desktop/tray restart session is recorded for this patch.
- **Publication:** annotated tag `v1.25.1` (object
  `4a53062394e9f83340d0459e6e288b98fa712b82`) on commit
  `9f84cf54d47fd9f238a551ddf9bfcb91017931da`. Release run `47912224916`
  published public release id `472860930` (`2026-12-07T20:39:35Z`), neither
  draft nor prerelease, with 17 assets. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the patch changes only the supervisor's restart-queue
  ordering.

## Passive UDP capability and opt-in failover (v1.25.0, 2026-12-07)

Minor release `v1.25.0` from `v1.24.0` (R43-4, D69). `pool list` gains an
additive per-exit `udp_capability` field with three states: `capable` only when
passive positive evidence exists without negative evidence, `incapable` only
with negative evidence, and `unknown` for mixed, expired, absent or
engine-absent exits. The cache is in memory for 30 minutes and bounded; it
learns only from an already-existing explicit refusal or a positive reply. It
exposes no destination, port or domain and persists nothing. `capable` means a
reply was seen for that exit, not that a destination was delivered (R-32) and
not full coverage; a timeout still creates no entry.

The new opt-in `udp failover on|off` (default off, also
`config set udp_failover on|off`) performs exactly one pre-send retry through a
second exit, and only when the first exit returns an explicit
`UDPFlowError{Capability:true}` refusal. The retry keeps the same
`PolicyVersion`; it never fires on timeout, ambiguity, payload or sidecar
errors, after a send, or after `migrateDirect`; it never replays bytes; and it
does not break a manual pin (the pin returns the same exit and no retry is
made). The second selection is read-only — it does not touch `Selector.Current`,
health, ranking or persisted state — and all-fail keeps the existing
block/direct policy. `udp status` shows the setting and the destination-free
`failover_attempts`/`failover_success`/`failover_refused` counters plus a fixed
`udp_failover_used` warning. There is no active probe and no initial UDP-aware
exit preference; both remain separate decisions.

- **Scope:** `internal/contract`, `internal/engine`, `internal/pool`,
  `internal/frontend`, `internal/control`, `cmd/routelatch`, and
  `docs/{requirements,contracts,architecture,implementation-plan}.md` plus
  `README.md`. No package path, 17-asset layout, unit, helper or state/config
  schema changed; the new config field is additive and defaults off.
- **Checks run:** `gofmt -l internal cmd` clean; `git diff --check` clean;
  overlay `go build ./...` and `go vet ./...` green; focused contract/pool,
  engine (UDP capability and core reply), frontend (failover/guards), control
  (setting, pool field, warning) and `cmd/routelatch` tests green; full overlay
  `go test -count=1 ./...` green (acceptance 147.574s); `-race` on
  contract/pool/frontend/control/cmd/routelatch and engine green. After
  independent review the `blocked_capability` counter was corrected to count
  queued datagrams once per open rather than per attempt; the focused and
  race checks above were repeated and stayed green (acceptance 130.893s on the
  corrected run).
- **Limits:** every test is offline/loopback. No active UDP probe, real exit,
  TUN or NAT mapping was exercised, and `capable` is not destination-delivery
  proof. The tray has no failover item in this batch; the CLI/menu surface is
  the documented one.
- **Publication:** annotated tag `v1.25.0` (object
  `68cba41814dabfb191303c43c8152b6d54320a41`, created with `--cleanup=verbatim`)
  on commit `4c9c32d937465c437966e17e7189e4608da1134c`. Main CI push run
  `47777570091` and the tag push run `47778440988` succeeded. Release run
  `47778441036` published public release id `471989426`
  (`2026-12-07T08:22:10Z`), neither draft nor prerelease, with 17 assets. The
  downloaded `routelatch-v1.25.0-linux-amd64.tar.gz` (`5b30e7e8…`) and
  `routelatch_1.25.0_amd64.deb` (`e694dbbc…`) both passed their `SHA256SUMS`
  lines, and the extracted binary reports `RouteLatch v1.25.0` at commit
  `4c9c32d`. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the release adds a passive display field and an opt-in
  setting that defaults off, and does not change the install layout, units or
  persisted-data format.

## UDP over XHTTP (v1.24.0, 2026-12-07)

Minor release `v1.24.0` from `v1.23.0` (R43-3): the UDP static gap is removed for
flow-empty VLESS and Trojan records whose transport is XHTTP (splithttp), so
those exits now carry UDP over H2/TLS in packet-up, stream-up and stream-one
modes, over REALITY/H2 in stream-one and stream-up, and over H3/QUIC in all
three modes. H3 requires ALPN exactly `["h3"]`, which the pinned core and the
generated config enforce; RouteLatch validation does not, so an imported record
with a multi-entry ALPN negotiates H2 and is not H3-proven. The generated
outbound contains no `mux`, `xudpConcurrency`, `xudpProxyUDP443` or
`downloadSettings`. The loopback matrix proves IPv4/IPv6 and the payload caps
(1200/1400/1472 bytes on IPv4, 1452 on IPv6); over-cap datagrams are dropped as
`blocked_payload`. A VLESS Vision flow over XHTTP stays a UDP capability gap at
every destination port, including `xtls-rprx-vision-udp443`. Plain XHTTP without
TLS (HTTP/1.1), VMess XHTTP, HTTP CONNECT and public mux/XUDP configuration stay
out of scope.

- **Scope:** `internal/engine` (`udp.go`, the XHTTP and config-flow tests and
  `doc.go`), `internal/acceptance/r43_3_udp_test.go`, and
  `docs/{requirements,contracts,architecture,research,implementation-plan}.md`
  plus `README.md`. No package path, 17-asset layout, unit, helper or
  state/config schema changed; `config.go` needed no edit because
  `xhttpSettings` was already an allow-list.
- **Checks run:** `gofmt -l internal cmd` clean; `git diff --check` clean;
  overlay `go build ./...` and `go vet ./...` green; focused `go test -count=1`
  on engine/frontend/acceptance green (54.4s/6.6s/133.0s); full overlay
  `go test -count=1 ./...` green (acceptance 131.3s); `go test -race -count=1`
  on engine/frontend/acceptance green (98.0s/7.9s/172.0s).
- **Limits:** the runtime proof is loopback: the engine matrix plus the IPv4-only
  product acceptance cell at payload 1400. Every XHTTP, REALITY and H3 cell on a
  real exit or provider is unproven, as is real IPv6. H3 head-of-line behavior,
  MTU and latency were not benchmarked. XHTTP-specific `on-fallback` behaviour
  was not re-run and no new claim is made for it.
- **Publication:** annotated tag `v1.24.0` (object
  `5ee2bf951e63b98aa34dbab666b4a0957d45996d`, created with `--cleanup=verbatim`)
  on commit `484801a088f6ce991f1b7b1a387899a97e32bc0a`. Main CI push run
  `47708970339` and the tag push run `47709457914` succeeded. Release run
  `47709458054` published public release id `471591088`
  (`2026-12-06T22:28:40Z`), neither draft nor prerelease, with 17 assets. The
  downloaded `routelatch-v1.24.0-linux-amd64.tar.gz` (`2f2f025b…`) and
  `routelatch_1.24.0_amd64.deb` (`6a968d49…`) both passed their `SHA256SUMS`
  lines, and the extracted binary reports `RouteLatch v1.24.0` at commit
  `484801a`. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the change adds one outbound UDP transport and does not
  change the install layout, units or persisted data.

## Shadowsocks/VMess UDP and pooled reply relay (v1.23.0, 2026-12-06)

Minor release `v1.23.0` from `v1.22.1` (R43-2): the pinned core now carries UDP
for Shadowsocks and VMess exits, and the frontend relays pooled UDP replies
again. Shadowsocks sends each datagram over its own per-packet UDP socket to the
server's port; the AEAD methods (`aes-128-gcm`, `aes-256-gcm`,
`chacha20-poly1305`, `xchacha20-poly1305`) are runtime-proven on loopback over
IPv4/IPv6, while SS2022 shares that path but was not executed and stays
source-inferred. VMess uses XUDP over its existing stream for destinations other
than 53/443 and the plain UDP command for 53/443; the XUDP path is
runtime-proven and the plain command stays source-inferred because the loopback
matrix cannot bind those privileged destination ports. Payloads of
1200/1400/1472/1452 bytes pass within the existing caps and over-cap datagrams
are counted. An explicit refusal becomes tracked `blocked_capability` with a
cache entry; an ambiguous timeout or error is `DestinationUnconfirmed` and
creates no cache entry or counter, so TCP health/ranking/cooldown samples stay
unchanged. XHTTP and the Vision UDP/443 gap remain out of scope.

The release also fixes a defect introduced by `6c03aad` in `v1.13.1` and present
through `v1.21.2`: the frontend started its pool reply reader only for the
direct route, so a datagram sent through the SOCKS5 listener (or the TUN route)
got no reply from a pooled exit even when the exit carried it. The reader now
starts for the pool path too, with the shared-direct path still served by
`serveDirect`; `TestUDPPoolReplyRelayedToClient` and the acceptance cell cover
it. Because the v1.21.2 build used for the 2026-12-06 R43-1 sample contained
that defect, the sample's 0/10 STUN/NTP/QUIC result is no longer evidence that
providers block UDP; the earlier J-5 0/10 sample predates the defect and remains
separately valid. The later R43-1b sample on `v1.23.0` carried STUN, NTP and a
real QUIC H3 handshake through one Shadowsocks AEAD (`raw`, `aes-256-gcm`) exit
over the SOCKS5 UDP path, and NTP through one VMess (`raw+tls`) exit. TUN-path
real UDP, the other sampled or unsampled protocols and transports, IPv6, SS2022,
hysteria2 and SOCKS5 exits remain unproven.

- **Scope:** `internal/engine` (`udp.go` gap removal and tests),
  `internal/frontend` (reply reader and tests),
  `internal/acceptance/r43_2_udp_test.go`, `docs/{requirements,contracts,
  architecture,research,implementation-plan}.md`, `internal/engine/doc.go`,
  `spike/tun/R43-1-REAL-POOL.md` and `README.md`.
- **Checks run:** `gofmt -l internal cmd` clean; `git diff --check` clean;
  overlay `go build ./...` and `go vet ./...` green; focused
  `go test -count=1` on engine/frontend green (12.2s/6.8s); full overlay
  `go test -count=1 ./...` green including acceptance (141.2s); `go test -race
  -count=1` on engine/frontend/acceptance green (40.5s/7.9s/174.6s). After
  review the loopback matrix gained SS `chacha20-poly1305`/`xchacha20-poly1305`
  and VMess `aes-128-gcm` (runtime PASS), the D21 canary claim was narrowed to
  the levels actually tested, and the R43-1 provider-evidence text was
  withdrawn; the repeated focused/full/race runs were green. The first CI run on
  `72533a8` failed in the unrelated env status leak canary
  `TestEnvStatusNeverLeaksRestorePointValues`, whose bare `"8080"` matched a
  random test temp-directory path; `47df063` matched `":8080"` instead, and the
  main CI run on that commit was green.
- **Publication:** annotated tag `v1.23.0` (object
  `8b7bd48d5e351d4506295c0679f618c6b97ed649`, created with
  `--cleanup=verbatim`) on commit
  `47df0636b3f78beaca6cee52d4cb7480973589a8`. Main CI run `47685485911` was
  green on that commit; the tag push run `47686100324` was also green. Release
  run `47686100279` succeeded and published public release id `471441013`
  (`2026-12-06T18:42:42Z`), neither draft nor prerelease, with 17 assets. The
  downloaded `routelatch-v1.23.0-linux-amd64.tar.gz` passed its `SHA256SUMS`
  line (`9504f349…`) and the extracted binary reports `RouteLatch v1.23.0` at
  commit `47df063`. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the change adds an outbound UDP path and fixes the reply
  relay, without changing the install layout, units or persisted data.

## QUIC sniff hardening (v1.22.1, 2026-12-06)

Patch release `v1.22.1` from `v1.22.0` (R43-7): the sniff used for domain
decisions on UDP now parses long headers by version, so v2 Retry (type 0) is no
longer skipped as an Initial with a fake Length and v2 Handshake (type 3) is not
rejected as Retry; v1 and draft29 keep their type numbers. Coalesced
Initial+Initial and Initial+0-RTT datagrams, non-Initial packets with a Length,
and duplicate, overlapping or out-of-order CRYPTO fragments are reassembled
within the existing 4-datagram/8 KiB/10 ms cap. A large or post-quantum
ClientHello within that cap yields a domain; one that needs more than 8 KiB or
four datagrams stays IP/CIDR-only, as do the legacy ESNI/ECH `0xffce` marker and
unknown versions. Empty, zero-filled, truncated or corrupt input is bounded and
falls back to IP-only without panic, while a genuinely split Initial waits up to
the cap. Non-QUIC traffic keeps its immediate decision, and no domain is
persisted or logged; the routing, `udp_mode` and D21 boundaries did not change.

- **Scope:** `internal/engine` (`sniff.go` and its tests/fuzz seeds),
  `internal/frontend/udp_sniff_test.go`, `docs/contracts.md` (§11.3/§11.6),
  `README.md` and the implementation plan.
- **Checks run:** `gofmt` clean; `git diff --check` clean; overlay
  `go build ./...` and `go vet` on `internal/engine`/`internal/frontend` green;
  focused `go test -count=1` on both packages green; overlay full
  `go test -count=1 ./...` green (acceptance 132.5s); `-race` green on
  engine/frontend. Independent review returned "Ready with findings"; the
  corrected Initial/split texts, corrupt-input versus cap separation, D21
  assertion scope and nondeterministic wall-clock bound were fixed.
- **Publication:** annotated tag `v1.22.1` (object
  `4e3f246b114c52b9ef6bca2fb2dbe076fa17cf87`, created with
  `--cleanup=verbatim`) on commit
  `6b2a83688b68d68fd01515bf3bf4ef03f4b57800`. The main CI run `47671684537`
  failed on its first attempt in the unrelated flaky
  `TestManualRestartDoesNotConsumeAutomaticBudget`
  (`internal/app/restart_test.go:447`, "engine was not replaced", 8.28s). The
  diff does not touch supervisor/restart, the test passed 20/20 local runs
  (20.285s), and the re-run (attempt 2) was green, so the release gate accepted
  it. Release run `47672994826` succeeded and published public release id
  `471347687` (`2026-12-06T16:33:02Z`), neither draft nor prerelease, with 17
  assets. The downloaded `routelatch-v1.22.1-linux-amd64.tar.gz` passed its
  `SHA256SUMS` line and the extracted binary reports `RouteLatch v1.22.1` at
  commit `6b2a836`. No local build or upload was used.
- **D60:** the release body has no post-install/migration section and no manual
  action is needed; the patch changes only the offline QUIC sniff, not the
  install layout, units or runtime defaults.

## Opt-in SOCKS5 ALL_PROXY (v1.22.0, 2026-12-06)

Minor release `v1.22.0` from `v1.21.2`: `routelatch env socks on|off` adds an
opt-in, default-off preference (`proxy_env.socks`, additive with `omitempty`,
schema 2 unchanged; D66). While off, the rendered environment is byte-for-byte
unchanged and `ALL_PROXY`/`all_proxy` keep the HTTP listener. While on, only
those two variables become `socks5h://<SOCKS listener>`
(default `socks5h://127.0.0.1:8318`, remote DNS); `HTTP_PROXY`, `HTTPS_PROXY`,
`NO_PROXY` and their lowercase forms keep their previous values and order.
Toggling while the environment is applied rewrites the managed files, the
`Applied` restore-point map and `systemctl --user set-environment` atomically;
with the environment off it stores only the preference, and stop/shutdown
reverts the previous SOCKS value. `env status`, the bare `env` JSON and `exec`
report the additive `socks` field. Clients that do not understand `socks5h` can
set `ALL_PROXY=socks5://127.0.0.1:8318` manually. The SOCKS5 listener's UDP
ASSOCIATE is unchanged and browser QUIC still requires TUN; no routing, DNS,
TUN, management, secret or other default changed. The existing UDP ASSOCIATE
coverage (`internal/frontend/udp_test.go`, acceptance A12/A18) passed without a
new gap, so no new UDP test was added.

- **Scope:** `internal/platform` (targets and renderer), `internal/control`
  (`env.socks`, reconcile and status), `internal/contract` (additive state
  field), `cmd/routelatch` (CLI and help), focused tests, and
  `README.md`/`docs/{requirements,contracts,architecture,implementation-plan}.md`.
- **Checks run:** `gofmt -l` clean on the changed directories; `git diff --check`
  clean; overlay `go vet ./...` and `go build ./...` green; focused
  `go test -count=1` green on `internal/control`, `platform`, `store`,
  `contract` and `cmd/routelatch`; overlay full `go test -count=1 ./...` green
  (acceptance 130.089s); `-race` green on the same changed packages. No live
  network probe, install, TUN or real environment/desktop change was run; CLI
  mutations were exercised with fake runners in Go tests, not a temp HOME.
- **Publication:** annotated tag `v1.22.0` (object
  `feb280b911549570a94e655a6d2df39dddb340af`, created with
  `--cleanup=verbatim`) on commit
  `79332aa1c659743ac1b929e969e64a78b9f26e7d`. Main CI run `47643936696` was
  green on that commit before tagging. Release run `47644469869` succeeded and
  published public release id `471137517` (`2026-12-06T11:43:05Z`), neither
  draft nor prerelease, with 17 assets. The downloaded
  `routelatch-v1.22.0-linux-amd64.tar.gz` passed its `SHA256SUMS` line
  (`e079ff2e…`) and the extracted binary reports `RouteLatch v1.22.0` at commit
  `79332aa`. No local build or upload was used.
- **D60:** no section and no manual post-install or upgrade command is needed;
  `env socks` is opt-in, so an upgrade changes no runtime or proxy behaviour.

## Pool exit endpoint proposal guard (v1.21.2, 2026-12-04)

Patch release `v1.21.2` from `v1.21.1`: diagnostic route proposals are no
longer created for a destination that is exactly one of the imported pool
exits' `server` addresses. Such a proposal could not repair the exit (the
engine's exit dial is direct/bypass) and accepting it could route the endpoint
through the pool, including a possible self-loop or a subscription path that
depends on the pool it configures. The guard matches only `Record.Server`
(hostname case-insensitive, IP after unmapping, port-agnostic, no DNS
resolution); `SNI`, `Host` and `VerifyPeerCertByName` stay out because they can
be camouflage or shared names.

Automatic diagnosis skips the probe and reports the stable `pool_endpoint`
refusal in eligibility. Manual `diagnose` keeps its bounded attempts but
returns `eligible=false`, `reason=pool_endpoint` and no `proposal_id`. A stale
pending proposal for an endpoint cannot be accepted (`policy_denied`), and a
pending `domain_suffix` acceptance is refused when the derived registrable
operand would cover an exit server; exact acceptance of a normal proposal stays
available. Non-pending proposals keep their status error and invalid kinds keep
usage precedence. `proposals recheck` remains a manual probe of a stale proposal
but cannot lead to acceptance. Routing, pool health/cooldown, state, retention
and D21 are unchanged.

- **Scope:** `internal/pool` (endpoint matching and suffix coverage),
  `internal/diagnostics` (eligibility, manual result reason, repeated record
  guards), `internal/control` (production wiring, accept guard, diagnose
  reason), `cmd/routelatch` human/help output, focused tests, and
  `README.md`/`docs/{requirements,contracts,architecture,implementation-plan}.md`.
- **Checks run:** `gofmt` and `git diff --check` clean; overlay full
  `go test -count=1 ./...` green (acceptance 127.16s); `-race` on pool,
  diagnostics, control and `cmd/routelatch` green; `go vet` on those packages
  green.
- **Independent review:** three read-only rounds. Round 1 `Ready with findings`
  (suffix acceptance could widen over an exit); fixed. Round 2 `Ready with
  findings` (test/docs nits); fixed. Round 3 **`Ready`** with no material
  finding. Residual limits: the accept check is point-in-time if a pool import
  races it, and explicit `rules add`/`set-kind` remains user-authored routing
  outside `proposals.accept`; no live public exit, real import, tray or browser
  flow was exercised.
- **Publication:** annotated tag `v1.21.2` (object
  `0db746edd334bdbe1de6e5e2d5fa477b65ca6658`) on commit
  `28f8e944060f9a9e209774253438f63a12bb4678`, pushed to both remotes. Main CI
  run `47377374215` was green on that commit. Release run `47381561219`
  succeeded and published public release id `469462944`
  (`2026-12-04T17:04:25Z`), neither draft nor prerelease, with 17 assets. The
  downloaded amd64 tarball passed its `SHA256SUMS` line
  (`6c268ef1818925bfbfd3a66a344e675be6bee615e4b7783cdb9a0eca8e714f27`) and
  reports `RouteLatch v1.21.2` at commit `28f8e94`. No local build or upload
  was used, and no post-install/migration command is required (no D60 section).

## NO_PROXY client compatibility (v1.21.1, 2026-12-04)

Patch release `v1.21.1` from `v1.21.0`: the managed proxy environment no longer
writes IPv6 CIDR prefixes into `NO_PROXY`. A value with `fe80::/10` or
`fc00::/7` made httpx 0.27 through 0.29 raise
`httpx.InvalidURL: Invalid port: ':'` while constructing a client, before any
request was made; a Python service that reads the environment died at startup.
The failure was reproduced in fresh venvs on this workstation for httpx 0.27.2,
0.28.1 and 0.29.0 with every IPv6 CIDR entry, including a bypass entry; `::1`,
IPv6 single addresses, IPv4 CIDRs, hostnames, `requests` 2.34 and curl 8.18
were unaffected. Upstream has the bug open (`encode/httpx#3221`, PR `#3741`).

The fixed list now holds `localhost`, `127.0.0.1`, `.localhost`,
`127.0.0.0/8`, `::1`, `169.254.0.0/16`, `10.0.0.0/8`, `172.16.0.0/12`,
`192.168.0.0/16` and `100.64.0.0/10`. An IPv6 CIDR in the `bypass` list is
still accepted and enforced direct by the router, but it is not copied into
`NO_PROXY`, npm `noproxy` or the desktop ignore list; `bypass add` and the tray
Details say so. Routing, fail-closed behaviour and inherited-`NO_PROXY`
handling are unchanged: Local/LAN destinations were already direct through the
router, and only IPv6 local/LAN traffic now takes a loopback proxy hop. When
the service is stopped, a process started with the environment cannot reach
those IPv6 destinations directly (IPv4 local/LAN still bypasses), consistent
with the existing fail-closed stance.

- **Scope:** `internal/platform` (fixed list and `NoProxyEntries`),
  `internal/control` (add notice), `internal/trayui` (details label), focused
  tests, `README.md`, `docs/requirements.md` (D64 revision), `docs/contracts.md`,
  `docs/architecture.md`, `docs/research.md` and `cmd/routelatch/help.go`.
- **Checks run:** `gofmt` and `git diff --check` clean; overlay `go build ./...`
  and `go vet ./...` green; full overlay `go test -count=1 ./...` green (30/30
  packages, acceptance 131.6s); `-race` green on platform, control, trayui and
  `cmd/routelatch`.
- **Independent review:** one read-only round, `Ready with findings` with no
  code defect; the findings were the missing continuation record, imprecise
  "common clients" wording, a D64 revision date, two incomplete summaries and
  an absent research note. All were addressed before publication.
- **Limits:** only Python 3.14 with httpx 0.27.2/0.28.1/0.29.0 was exercised;
  other clients and patch versions were not tested, and no VPS service was
  restarted. The managed files are rewritten by the next RouteLatch start; a
  program started with the old environment keeps it until it restarts, so this
  release needs no special post-install command and its note carries no D60
  section.
- **Publication:** annotated tag `v1.21.1` (object
  `ec8a86e590a0ea7d54f9b760b7e0bfc6ab484752`) on commit
  `2357349e2ecd52f31fab28ddcf3f1ebcec496b64`, pushed to both remotes. Main CI
  run `47354204277` was green on that commit. Release run `47355329059`
  succeeded and published public release id `469288946`
  (`2026-12-04T14:42:26Z`), neither draft nor prerelease, with 17 assets. The
  downloaded amd64 tarball passed its `SHA256SUMS` line and reports
  `RouteLatch v1.21.1` at commit `2357349`. No local build or upload was used.

## R42 — registrable-domain suffix acceptance (v1.21.0, 2026-12-04)

Minor release `v1.21.0` from `v1.20.0`: the revised D34 makes the tray's
"Accept as domain suffix" action derive the proposal hostname's registrable
domain (eTLD+1) and create the suffix rule on that operand. Accepting
`shared.akamai.steamstatic.com:443` now creates `steamstatic.com`; plain
"Accept" still creates the exact hostname rule. Derivation uses the pinned
Public Suffix List. A private PSL tenant keeps its own boundary
(`user.github.io`, `raw.githubusercontent.com`), and a host that is itself a
private PSL entry such as `github.io` stays unchanged because it has no eTLD+1.

The derived operand is validated before the proposal is consumed, so a refused
request leaves the proposal pending; an expired or already-decided proposal
still reports its status error. The tray label shows the derived operand, and
`proposals list` gains an additive `suffix` field only for hostname route
proposals. The field and label are live views: no destination is written to
state, config, backups or logs, and notifications stay destination-free (D21).
IP/CIDR and unroute proposals still offer no suffix action. No routing policy,
pool format, state/config schema, TUN helper, service unit or environment file
changed.

- **Scope:** `internal/routing` (new `suffix.go`),
  `internal/control/ops_props.go`, `internal/trayui/types.go`/`menu.go`, focused
  tests, `docs/requirements.md` (D34), `docs/contracts.md`, `README.md` and the
  implementation plan. No package path, 17-asset layout, helper or unit content
  changed.
- **Checks run:** `gofmt` clean; overlay `go build ./...` and `go vet ./...`
  green; full overlay `go test -count=1 ./...` green (acceptance 138.226s);
  `-race` green on routing, control, trayui and `cmd/routelatch`. New tests
  cover eTLD+1 and private-PSL derivation, refusal before consumption with the
  proposal pending, decided-status precedence, reuse of an existing suffix rule
  for two endpoints under one registrable domain, the list hint, and the tray
  label with and without the hint.
- **Independent review:** three read-only rounds. Round 1 `Ready with findings`
  (two Important test gaps: the pre-Accept pending invariant and the
  existing-rule RuleID branch; minor documentation/test items). Round 2
  `Ready with findings` (status-error precedence for a non-pending proposal with
  an invalid derived operand); fixed by validating before consumption only for
  pending proposals. Round 3 **`Ready`** with no material finding. No rules,
  state or proposal status is mutated on a refused path.
- **Limits:** a real tray/D-Bus session was not run for this entry; the change
  is a label plus a service-side rule operand, and the service behavior is
  covered by tests. Mixed-version tray/service combinations are not a supported
  runtime mode; an empty `suffix` hint keeps the base label and action.
- **Publication:** annotated tag `v1.21.0` (object
  `a1949caf1a798aae929345152798de4cd6e140dd`) on commit
  `19b40ebd82d3d33d3b11e19424014204cf61c613`, pushed to both remotes. Main CI
  run `47233092295` was green on that commit (all six jobs). Release run
  `47233999383` succeeded and published public release id `468522104`
  (`2026-12-04T00:18:04Z`), neither draft nor prerelease, with 17 assets and a
  body containing the D60 `## Post-install / migration commands` heading. The
  downloaded amd64 tarball passed its `SHA256SUMS` line and reports
  `RouteLatch v1.21.0` at commit `19b40eb`. No local build or upload was used.

## R41 — direct bypass list (v1.20.0, 2026-12-04)

Minor release `v1.20.0` from `v1.19.0`: D64 adds a user-managed `bypass` list
for destinations that must always take the direct route. It supports exact
domains, domain suffixes, IPs and CIDRs, wins over an approved rule in
`targeted` and `all-proxy`, and is enforced by the same router under TUN. TCP
and UDP/QUIC are covered; a domain needs a known host identity, and raw UDP
without one matches IP/CIDR entries only. A bypass change advances
`PolicyVersion` and closes connections whose route no longer matches (D13).

NO_PROXY receives only entries whose semantics cannot widen: domain suffixes,
IPs and CIDRs. Exact domains stay router-enforced because clients treat every
NO_PROXY hostname as a suffix. The managed environment, npm `noproxy` and
desktop `ignore-hosts`/`NoProxyFor` are refreshed best-effort; a user-edited
desktop value is left untouched with a notice. Git/pip use the managed
environment and APT/DNF5 keep using the existing helper/router, so no root
helper field was added. The state field is additive; pre-D64 backups still
verify and restore, and no schema migration is needed. An empty list is omitted
on write (including after removing the last entry) so an older binary can still
verify a bypass-free backup; an explicit `"bypass":[]` in an existing state is
normalized to nil on read so routine mutations do not mistake it for a policy
change.

Restore reconciliation was hardened during review: the live desktop marker is
used instead of a backup marker from another machine, and the managed env is
reconciled in both directions. A forced revert requires this instance's
pre-restore `applied_at`; shared managed-file inspection is used only to warn
when files remain without proof of ownership, so one data directory cannot
remove another instance's environment.

- **Scope:** `internal/contract`, `routing`, `store`, `control` (new
  `ops_bypass.go`, budgets, restore), `platform` (`noproxy.go`, desktop/env),
  CLI, terminal menu, tray, acceptance A20, UDP frontend test and docs. No
  package path, 17-asset layout, TUN helper or service-unit content changed.
- **Checks run:** `gofmt` clean; overlay `go vet ./...` clean; full overlay
  `go test ./...` green (acceptance 131.161s); `-race` green on control,
  platform, store, contract, trayui and `cmd/routelatch`; A20 proves a bypass
  beats an approved rule in all-proxy with zero exit dials and returns to the
  pool after removal.
- **Independent review:** six read-only rounds. Round 1 `Not ready` (old
  backups failed checksum verification). Round 2 `Ready with findings` (restore
  desktop refresh used the backup marker). Round 3 `Ready with findings` (env
  restore was apply-only). Round 4 `Not ready` (forced revert could strip
  another instance's files). Round 5 `Ready`; the ownership fix and the
  lost-timestamp warning were verified. Round 6 `Not ready` (an explicit
  `"bypass":[]` state broke routine mutations through nil/empty comparison),
  then `Ready` after normalizing empty to nil and adding
  `TestLegacyEmptyBypassStateStillMutates`. Non-material limits: the
  lost-timestamp warning needs the whole files plus one rc block to show; an
  explicit `off` backup keeps the pre-existing "off always reverts" behavior;
  and a backup from the unpublished intermediate `omitzero` tree with a literal
  `"bypass":[]` is not a supported rollback artifact.
- **Limits:** TUN was not exercised as a separate runtime for this entry; TUN
  TCP/UDP hands traffic to the same router, and the TUN rules were not changed.
  Real GNOME/KDE, real UDP/QUIC destinations, the systemd user manager and the
  root APT/DNF5 helper were not re-run for this review.
- **Publication:** annotated tag `v1.20.0` (object
  `5bcc76315a2b0ece13251e591d2207cd7c8f644f`) on commit
  `1a27e99dd81aba5ef5e28e5c51cc640f2043d39a`. Main CI run `47216938867` was
  green on that commit; an earlier run on `66d6a9e` failed only on the trayui
  quit-callback test race, fixed by registering the callback before the trigger.
  Release run `47218053588` succeeded and published 17 assets; the release body
  contains the D60 `## Post-install / migration commands` heading. No local
  build or upload was used.

## R40 — every usable exit in pool test (v1.19.0, 2026-12-03)

Minor release `v1.19.0` from `v1.18.1`: D63 makes `pool test` test every usable
exit that a transport probe can measure instead of stopping at the first 20.
`--limit N` tests the first N usable exits in stable pool order and must be
positive; it cannot be combined with `--exit`. A hysteria2 sidecar exit still
needs an explicit egress target. The terminal menu runs the full test, and the
tray offers selected, all usable, and first-20 forms; `Check all exits` remains
the separate cursor-based `pool.scan` operation.

A full batch keeps the 10-minute management deadline but has an internal
8-minute probe budget like `pool.scan`. It stops before the request deadline,
commits completed measurements with a still-valid context, and returns partial
rows with `truncated=true`. A probe cut by that budget is returned as canceled
and contributes no health evidence, so a slow exit is not falsely cooled; this
also holds when the cutoff lands on the final exit.

- **Scope:** `internal/control/ops_pool.go` adds the batch budget and cutoff
  handling; `internal/contract/limits.go` adds `PoolTestBudget` and replaces the
  old `MaxPoolTestExits` with the tray-only `PoolTestQuickExits`; the CLI adds
  `--limit` and the truncated report; the tray adds `ActionPoolTestAll` and sends
  `limit=20` for the quick form. Tests cover default-all ordering, the quick
  limit, invalid combinations, human truncated output, both cutoff positions,
  and health evidence. D63, contracts §4.6/§7.3, README and the plan were
  updated. No state, config, routing, import, package path or 17-asset layout
  changed.
- **Checks run:** `gofmt -l cmd/routelatch internal/control internal/trayui
  internal/contract` clean; overlay `go vet ./...` and `go build ./...` exit 0;
  full overlay suite green (acceptance 128.554s); overlay
  `go test -race ./internal/control ./internal/trayui ./cmd/routelatch` green.
- **Independent review:** three read-only rounds. Round 1 was `Ready with
  findings`: the original full batch could hit the request deadline before
  committing partial evidence, so `PoolTestBudget` and `poolTestWithBudget` were
  added. Round 2 was `Not ready`: a cutoff on the final exit could report
  `truncated=false`, and a budget-cut probe could be recorded as an exit timeout
  and cool the exit; the post-measurement cutoff check and canceled/no-evidence
  row were added, with mid-batch and final-exit tests. Round 3 was `Ready` with
  no material findings. The reviewer did not reproduce a real 8-minute cutoff or
  add an egress-target cutoff test; the injected-budget tests cover the probe
  logic.
- **Publication gates:** CI on `main` for `352bcad` succeeded (run
  `47167755939`). The annotated tag `v1.19.0` (object
  `7295533e8aa88e843f1908f3a14baaad2c57451a`) points at `352bcad` and carries
  the required `## Post-install / migration commands` section. Release workflow
  run `47168740207` succeeded and published release id `468149735`
  (`2026-12-03T18:09:44Z`) with 17 assets, no draft and no prerelease.
  `SHA256SUMS` sha256 is
  `0b3c13b867a2c3f7b88c53f60ec84b28497b437da22ca004c1cd4d303e1e4ae9`;
  the amd64 tarball `3cdc3553…` was downloaded and verified against it, and its
  binary reports `v1.19.0` at commit `352bcad3…`. No local install was needed.
- **Limits:** a very large or slow pool can still return `truncated` at the
  internal budget; `--limit` is the explicit way to bound a batch. The
  terminal/tray label “all usable exits” still excludes a hysteria2 exit without
  an egress target, which is the established `pool.test` behavior.

## R39 — pool selection during probe jobs (v1.18.1, 2026-12-03)

Patch release `v1.18.1` from `v1.18.0`: R39 revises D56 so the tray's
`Auto select`, `Pin` and per-row `Select exit` stay usable while `Test selected
exit`, `Test first 20 usable` or `Check all exits` runs. A pool probe tests an
explicit exit and does not read the selection; `pool select` only changes the
selection and policy version in one atomic state commit and writes no record,
health sample or probe target. Pool refresh and other non-probe pool jobs still
own the record set and block selection; TUN, restart and quit-with-restore still
block every new mutation.

- **Scope:** `internal/trayui/controller.go` adds the probe-only selection
  exception; `internal/trayui/job_scope_test.go` covers all three probe jobs and
  the refresh counter-case. D35/D56, contracts §7.3, architecture, README and
  the plan were updated. No CLI, management op, state, config, routing, pool
  format, package path or 17-asset layout changed.
- **Checks run:** `gofmt -l internal cmd` clean; overlay `go vet ./...` clean;
  full overlay suite green (acceptance 134.393s); `-race ./internal/trayui`
  green. The new table test asserts menu enablement and exactly one
  `pool.select` request for selected, first-20 and check-all; the refresh job
  still rejects selection.
- **Independent review:** two read-only rounds. Round 1 was `Ready with
  findings` with three nits (probe-kind test coverage, a README summary
  contradiction and the stale architecture summary); all three were fixed and
  round 2 was `Ready` with no material findings. The reviewer did not run the
  full acceptance suite or a real D-Bus tray session; the service interleaving
  was checked with a throwaway harness, not a live Xray exit.
- **Publication gates:** CI on `main` for `f95f501` succeeded (run
  `47145258406`). The annotated tag `v1.18.1` (object
  `286df93ccb2ba7cecebe84f61c27894e33a86829`) points at `f95f501` and carries
  the required `## Post-install / migration commands` section. Release workflow
  run `47146637190` succeeded and published release id `468009783`
  (`2026-12-03T16:14:59Z`) with 17 assets, no draft and no prerelease.
  `SHA256SUMS` sha256 is `261ccab0807cada7dcd78fb825fd04f8e7226d6c9daec7d090e69b2c63dedeb7`;
  the amd64 tarball `5105cc5f…` was downloaded and verified against it, and its
  binary reports `v1.18.1` at commit `f95f501` with sha256 `79b94b58…`.
  The `.deb`/RPM/amd64 hashes are `cec99b03…` and `1be92b38…`. No local install
  was needed for this tray-only patch.

## R38 — managed Git/npm/pip and package-manager proxies (v1.18.0, 2026-12-03)

Minor release `v1.18.0` from `v1.17.0`: R38 implements D62, extending the
managed proxy environment (D49). Code and docs are on `main` as `c3b05da` plus
the review-fix commits `51e930b`, `65f6fef` and `072be8e`.

- **Scope:** Git gets a managed include file and a guarded `[include]` block;
  npm gets a guarded `~/.npmrc` block; pip gets a guarded block inside the
  existing `[global]` section (or one new section); an optional socket-activated
  root helper manages only the APT and DNF5 drop-ins. There is no state or
  config schema change.
- **What changed for users:** `env on`/`env auto` now also apply the three
  per-user tools and, when installed, the package-manager drop-ins; `env off`
  and clean stop/shutdown revert every layer. `env status` gains an additive
  `system` object and the tray shows the helper state. Git/npm/pip files are
  marker-guarded and revert removes only RouteLatch's block; an existing pip
  `proxy` is left untouched (or a conflicting RouteLatch block is removed), so
  configparser never sees a duplicate option. The optional helper is installed
  with `sudo routelatch env system setup [--proxy URL]`, fixes the loopback
  listener at setup time, checks the peer uid, writes only the two marked
  drop-ins, and is removed with `sudo routelatch env system uninstall`.
  `/etc/apt/apt.conf`, `/etc/dnf/dnf.conf`, pacman and zypper main files are
  never edited; DNF4/pacman/zypper keep their environment-based path.
- **Artifact impact:** none in the package paths or 17-asset layout. The root
  helper units/config/binary are created only by the explicit sudo command and
  are not shipped by the package. The `.deb`/RPM/tarball contents are unchanged.
- **Checks run:** `gofmt -l cmd internal` clean; `go build`/`go vet` with the
  project overlay clean; full overlay suite green at `072be8e` (acceptance
  129.3s, reviewer run; one unrelated `internal/app` session-bus flake was seen
  and passed on rerun in the implementation run). Focused tests cover
  pip-existing/repair/drift, helper-unavailable revert/status notices, setup
  mode repair, listener preservation and the CLI handoff. The independent
  reviewer also ran `systemd-analyze verify` against the generated units and
  confirmed `systemd-tmpfiles` accepts the runtime entry; pip 25.1.1 parsed the
  repaired configs.
- **Independent review:** first round `Not ready` (pip duplicate blocker and a
  silent helper-unavailable revert); fixes in `51e930b`. Second round `Not
  ready` for the `51e930b` CLI handoff (omitted `--proxy` reset a custom
  listener); fixed in `65f6fef`. Confirmation at `072be8e`: **Ready with
  findings**. The one remaining minor is that a real helper status error is
  replaced by the stale-drop-in warning when marked files are present; the
  warning is actionable and the error is not lost from the log path. This is
  documented, not a release blocker. Stop/shutdown log paths and the no-units
  setup-uninstall error notice are code-verified only.
- **Limits:** no real `sudo routelatch env system setup`, systemd activation,
  socket ownership/`SO_PEERCRED` via `Accept=yes`, sandbox/drop-in writes, live
  apt/dnf fetch or tray visual run was performed in this workspace. The helper
  path is unit/fake-manager and source-verified; the user-level Git/npm/pip path
  was exercised with temp files and pip/configparser. Files are per-user and
  shared between data directories, so the D49 multi-instance caveat remains.
  After upgrading the binary, rerun setup to refresh the copied helper; without
  `--proxy` it keeps the recorded listener.
- **Publication gates:** met for `v1.18.0`. CI on `main` (`81f5e28`, run
  `47128552720`) succeeded before tagging. The annotated tag `v1.18.0` (object
  `41b6d20c…`, commit `81f5e28`) triggered release run `47129524282`, which
  succeeded and published public Release id `467892588` at
  `2026-12-03T14:49:24Z` (not draft, not prerelease) with the unchanged 17
  assets and `SHA256SUMS` sha256
  `85b8116a471beea0f837738d7a2d2551b5901bc3ab3fb22604254cf6fee6e592`;
  the amd64 tarball is
  `f21d4fec91dca922f2ce1bb301011724ab54be020c388751556b5591d7999770`.
  The public release body contains the required `## Post-install / migration
  commands` section. The tag message was created with
  `git tag -a --cleanup=verbatim -F` so its headings survived.

## Silent direct TLS handshakes (v1.17.0, 2026-12-02)

Minor release `v1.17.0` from `v1.16.0`: D61 proposes approval for an unapproved
HTTPS hostname whose direct TCP connect succeeds but whose TLS handshake stays
silent. Such a stall previously produced no proposal because it was observed
after the dial; targeted mode only learned about direct refused/timeout/DNS dial
failures.

- **Trigger:** a direct domain:443 tunnel in `targeted` mode for a `ClassOther`
  destination. The frontend inspects the first three bytes of the stream (across
  split writes) for a TLS record and, if the destination sends nothing for
  `DirectTLSStallWindow` (10 s), submits a diagnostic candidate. It never sets a
  deadline, buffers payload, replays a request, closes or delays the user's
  tunnel.
- **Evidence:** the independent probe remains the only source. A TLS handshake
  timeout after a successful TCP connect is now `Eligible` (`timeout`,
  `ProbeKind=direct_tls`); a TLS alert/certificate/version failure, HTTP status,
  clean EOF and cancellation stay ineligible. Manual `diagnose` follows the same
  rule. IP literals and ports other than 443 remain outside the path.
- **Review:** round 1 `Not ready` (a real lifecycle race between the timer
  callback and a later diagnostics generation, plus a missing reporter→manager
  test); fixed in `0e9fd9f`; round 2 `Ready with findings` (nits); fixed in
  `babbedd`; round 3 `Ready with findings` with no blocking or material issue.
- **Checks (2026-12-02):** `gofmt -l internal cmd` clean; overlay `go vet ./...`
  clean; full overlay suite green (acceptance 131.527 s); `-race` on
  frontend/probes/diagnostics/control green. The automated tests cover the
  observer, the probe eligibility, the reporter→manager→proposal path and the
  mode/class gate. A live run on the installed v1.17.0 service is recorded below.
- **Remaining limits:** the watch is armed by the dial-time decision, so a
  tunnel opened in all-direct is not armed if the mode changes to targeted inside
  the window; QUIC/HTTP3 and DNS-under-TUN are outside this path; and the single
  `frontend.Options` wiring line is source-inspected rather than exercised by the
  reporter test.
- **Operational publication note:** the first annotated tag (`9e63df6b…` on
  `4f4a19e`) reached the Release plan gate while GitHub reported a partial
  system outage and its workflow-scoped CI index still omitted the green main
  run; the run failed and the queued rerun did not start. After recovery, the
  tag was moved to `abc9769`, whose main CI run `46952995330` was green, and
  pushed again. The Release plan then passed.
- **Publication gates:** annotated tag object
  `4120cce6db92fa51f47aba9e67a26e80f345fb6a` points at
  `abc97699495314d7b95d739a44139983ad4bc14e`; CI on `main` run `46952995330`,
  CI on the tag run `46955275655`, Release run `46955275650` all green. The
  public GitHub Release id `466807484` (published `2026-12-02T19:52:35Z`) has 17
  assets, is not a draft and is not a prerelease. `SHA256SUMS` asset sha256 is
  `c3c31df9…`; the amd64 tarball digest is `a22593ea…` and its extracted binary
  is `a4c5b913…` (reports v1.17.0 at `abc9769`). The D60 body was corrected via
  the API after the tag-cleanup loss described above.
- **Install on this machine (explicit user authorization, 2026-12-03):** the
  verified amd64 tarball was unpacked and the user ran
  `sudo install -m 0755 .../bin/routelatch /usr/bin/routelatch`; the installed
  binary is sha256 `a4c5b913…` (v1.17.0 at `abc9769`). `/usr/bin/sing-box` was
  already the same v1.14.4 sidecar as the tarball. The transient user unit
  `app-routelatch@4d4d38bf…service` was restarted with `systemctl --user` and
  served ready in about three seconds: mode `targeted` (policy 289), TUN `on`,
  pool 167/167/78, diagnostics enabled, no new warnings. Without any manual
  `diagnose`, a pending proposal for `schemastore.org:443` appeared with the new
  TLS-stage note (`direct TLS probe … did not complete within the probe
  deadline`), alongside an IP-literal `direct_refused` proposal; the first is
  left pending for the user's decision. This is the runtime evidence that the
  automatic trigger and the TLS-timeout eligibility work on the installed
  service; the earlier no-E2E limitation is now closed for this machine (the
  original `coderabbit.link`/`blacksmith.sh` destinations are already approved
  by user rules and therefore produce no proposal).

## Per-domain tray jobs (v1.16.0, 2026-12-02)

Minor release `v1.16.0` from `v1.15.0`: R36 revises D56 so a tray job holds only
its own resource domain. Jobs in independent domains run together, so the
Coverage toggle, Env proxy radios, Desktop proxy actions, Backup, Doctor and
Autostart stay usable during a pool check or another unrelated job.

- **Original defect:** the Coverage toggle is itself a TUN job, and the previous
  single-job-slot rule disabled every second job. "Check/Test all exits" therefore
  greyed out Coverage (and Env/Desktop/Backup/Doctor/Autostart) even though those
  actions do not touch the pool.
- **New matrix:** one job per resource domain; a running job disables only its own
  domain. The probe engine is shared, so a pool probe and a proposal recheck never
  overlap. Restart and quit-with-restore are process jobs: they need an empty job
  list and block every new mutation while they run. TUN enable/disable may start
  beside unrelated non-exclusive jobs, but while it runs every new mutation waits.
  The root shows one `Job: … running` row per job (`job` and `job.<action>`); the
  single-job `View.Job` remains the oldest job and `View.Jobs` lists all.
- **Honest limits:** the TUN transition holds the service `opMu` for its whole run
  and can stop/start the sidecar; a hysteria2 probe in flight can be canceled and
  is reported canceled/unverified, never checked. A failed status/list read still
  interrupts all non-restart jobs. `Last action` is one field, so the last job
  result wins; the bounded ordinary-notification slot may coalesce two completions.
- **Tests:** full `internal/trayui` matrix for each job, coverage starting beside a
  pool probe, the probe surviving the coverage transition, a second job rejected
  during TUN, restart/quit-with-restore rejected during a job, job-row promotion
  after the oldest job ends, and the existing Stop/recheck/restart tests.
- **Checks (working tree on top of `fe07309`, 2026-12-02):** `gofmt -l
  internal/trayui` clean; `git diff --check` clean; overlay `go vet ./...` clean;
  full overlay suite green (acceptance 137.848 s, 27 packages); `-race
  ./internal/trayui` green (15.248 s); `-count=5 ./internal/trayui` green.
- **Independent review:** round 1 `Ready with findings` (one Important test gap and
  four nits), fixes applied; round 2 `Ready with findings` (three documentation
  corrections), fixed; round 3 final verdict **`Ready`** with no remaining
  findings.
- **Publication (2026-12-02):** commit `e129cd3` is on `main` on both configured
  remotes; the CI push run `46888119786` is green. Annotated tag `v1.16.0` (tag
  object `5681b86c…`) points at `e129cd3`; CI tag run `46889127347` and the
  Release run `46889127337` are green. The public GitHub Release id `466337127`
  has 17 assets, no draft/prerelease, and its `SHA256SUMS` (sha256 `5205826d…`)
  matches every asset digest reported by the API; the amd64 tarball digest is
  `3c002c31…`. The service-side TUN+sidecar probe cancellation remains
  source-inspected; no live tray menu interaction was performed.
- **Install on this machine (explicit user authorization, 2026-12-02):** the
  published amd64 binary replaced `/usr/bin/routelatch` (sha256 `2f21f102…`,
  reports v1.16.0 at `e129cd3`); the v1.15.0 binary (`aae9f6b8…`) was checksummed
  and kept only for local rollback. The transient user app unit
  `app-routelatch@…` was restarted with `systemctl --user` and served ready in
  about two seconds. Before/after: mode `targeted`, policy version 277,
  listeners `127.0.0.1:8317`/`8318`, TUN `on`/`proxied`/`on-block`, automatic
  exit. The connection count reset (23→7) and the health snapshot drifted
  slightly (167/76/0 → 166/75/1, one cooling), consistent with the restart and
  normal probe timing; no unit, network, desktop or TUN setting was changed.

## Pool source recovery and VMess inert host (released v1.15.0, 2026-12-02)

Minor release `v1.15.0` from `v1.14.0`: R33/D59 adds source recovery commands, and
R34 narrows one VMess import rule. The batch commits are `52eeb53` (R33),
`a9c16ee` (R34), `f38e02d` (review fixes: docs and the purge budget), `23ad61f`
(final documentation precision fixes) and `e344f0e` (restored the
install/upgrade authorization qualifier).

- **New commands:** `pool sources` lists stored sources with their last error and
  record count but never their origin; `pool repoint <source-id> <path>` moves a
  `file`/`v2rayn` source to a replacement file while keeping its id, records and
  health, and validates the replacement before committing; `pool remove-source
  <source-id> [--purge-records]` refuses to orphan records unless the destructive
  flag is explicit, then removes the source, its unshared records, their health and
  their engine exits, and closes their live connections.
- **VMess inert host:** a non-empty `host`/`requestHost` is now accepted and
  dropped for VMess on `raw`/tcp with header type `none`, because the pinned core
  never reads it in that combination. `ws` keeps host/path, and `path` on `raw`,
  `host` on `gRPC`, every non-`none` header and Shadowsocks/SOCKS5/hysteria2 keep
  rejecting host. VLESS/Trojan already accepted host on `raw`; that behaviour is
  unchanged.
- **Nested header tightening:** `streamSettings.tcpSettings.header.type` other than
  `none` is now rejected for VMess with `vmess_header_unsupported` instead of being
  dropped silently.
- **Record ids:** an accepted VMess node gets the id/dedupe key of the node without
  the inert host, so it differs from the `unsupported` record stored before this
  change. The old record keeps its status until every source that contains it is
  refreshed (or the record/source is removed).
- **Purge limit:** `pool remove-source` has a 60 s server / 65 s client budget so
  one sidecar-backed `RemoveExit` (up to 15 s each) plus the close sweep fits. The
  state commit happens first; if several sidecar exits are purged at once or the
  sweep exceeds the remaining budget, the command can still exit `8` after the
  purge is committed. Re-running is not needed: `pool sources`/`pool list` show the
  result, and the next sweep closes any remaining connection.
- **Checks (working tree on top of `f38e02d`, 2026-12-02):** `gofmt -l internal cmd`
  clean; overlay `go vet ./internal/control` clean; the full overlay suite is green
  (acceptance 129.433 s, 27 packages); `-race` on `./internal/control` is green.
- **Publication (2026-12-02):** `main` at `e344f0e` was pushed to both configured
  remotes and the CI push run `46860745736` is green (all six jobs). Annotated tag
  `v1.15.0` (tag object `a7e2c10`) points at `e344f0e`; release run `46861758988`
  is green and the public GitHub Release carries 17 assets. `SHA256SUMS` verified
  the amd64 tarball (`d5819af…`), and its `bin/routelatch` checksum (`aae9f6b8…`)
  equals a local `scripts/build.sh` build of the tag in an isolated worktree with
  `VERSION=v1.15.0`, `COMMIT=e344f0e…` and `SOURCE_DATE_EPOCH=1700000000` (Go
  1.27.4), so the published binary is reproducible from the tag on this toolchain.
- **Install on this machine (explicit user authorization):** the published amd64
  binary replaced `/usr/bin/routelatch` (sha256 `aae9f6b8…`, reports v1.15.0 at
  `e344f0e`). The tray/daemon unit was restarted without changing mode, listeners,
  units, network or desktop settings; mode `targeted`, policy version 262,
  listeners `127.0.0.1:8317`/`8318` and TUN `on` with UDP `proxied`/`on-block` were
  identical before and after. The two documented default probe targets were
  stored with `config set probes.targets` before the restart.
- **Post-install refresh (2026-12-02):** `pool refresh --all` succeeded. The VMess
  record stored as `unsupported`/`transport_unsupported` re-imported under its new
  host-free id and later reached `healthy`; the 10 plaintext-VLESS records stay
  `engine_record_rejected`; REALITY and Shadowsocks records stay usable; sources
  `s-6134f5a86ecb` and `s-99c8d2dca8fb` still report the missing-file error and
  keep last-good data. Automatic egress checks run: in a bounded 4-minute window
  after the refresh healthy went 33→51 and cooling 12→5 (the pre-install snapshot
  was healthy 1/cooling 10), with `last_egress_success_at` advancing to the end of
  the window.

## REALITY, Shadowsocks and VMess outbounds (released v1.14.0, 2026-12-02)

Minor release `v1.14.0` from `v1.13.1`: R31 adds REALITY for VLESS/Trojan
outbounds, and R32/D58 adds Shadowsocks and VMess outbounds on the pinned Xray
core. The batch is `f782022`, `2693767`, `b236e94`, `0e2f315` (R31) and
`e14cd0f`, `38c6259`, `68662b0`, `fd8057a` (R32) on `main`.

- **Scope:** REALITY over `raw`, `gRPC` and `XHTTP`; `pbk`/`sid`/`spx` and
  `fp`/`sni` are mapped from links and v2rayN profiles, malformed keys,
  unsupported fingerprints, explicit ALPN, pin/verify and `allowInsecure` are
  rejected, and the REALITY fields join the record identity. Shadowsocks
  accepts SIP002 (base64 or SS2022 userinfo) and legacy base64 forms, only the
  pinned core's AEAD/SS2022 methods, and rejects every plugin; VMess accepts
  v2rayN base64 JSON, `alterId = 0`, and `auto`/`aes-128-gcm`/
  `chacha20-poly1305` only. A bad record is quarantined per record and cannot
  abort `Start`. The SS method and VMess cipher are typed record fields in the
  dedupe key only for their own protocol, so existing record keys do not
  change.
- **Review:** R31 passed two read-only rounds ending `Ready`; R32's first round
  was `Not ready` (SS2022 key validation; VMess pin/verify dropped), the fixes
  are in `38c6259`, and the third round ended `Ready` after the
  percent-encoded `plugin` nit was fixed.
- **Checks (working tree, 2026-12-02):** implementer `gofmt` clean, `go vet`
  clean with the pinned overlay, full overlay suite green (acceptance
  130.468 s), separate offline acceptance green (130.088 s), and `-race` on
  imports/engine/pool/probes green. Delivery repeated the overlay suite on
  `fd8057a`: 27 packages with tests passed, exit 0 (`GOTOOLCHAIN=local go test
  -modfile=.build/xray-core/overlay.mod -mod=readonly
  -overlay=.build/xray-core/overlay.json -count=1 ./...`). Plain `./...` still
  needs the overlay for the pre-existing `internal/tun` patches.
- **Limits:** REALITY runtime is proven on `raw` only; `gRPC`/`XHTTP` are
  verified at config load. SS2022 and VMess are proven through config load and
  `Start`; SS2022 has no real handshake yet, AEAD Shadowsocks and VMess have
  loopback acceptance cells, and no live third-party provider interop was
  tested. SS/VMess UDP is not enabled in this batch. Records stored earlier as
  `unsupported` keep that status until a source refresh reclassifies them.
- **Publication gates:** met for `v1.14.0`. CI on `main` run `46825783753`
  succeeded on `fd8057a`; the annotated tag `v1.14.0` (object
  `29c8abaf5f17a59fae7df08aa780409fdb2575b1`) points at `fd8057a`; tag CI
  `46826464029` and `Release` `46826464037` succeeded; the public release id
  `465916898` has 17 assets including `SHA256SUMS`, is not a draft and is not a
  prerelease. No dependency, packaging or state-schema change; no new remote or
  publication destination.

## TUN direct UDP media fix (release v1.13.1, 2026-12-02)

Patch release `v1.13.1` from `v1.13.0`: direct UDP under TUN now keeps one
endpoint-independent NAT mapping per UDP association and address family. The
user report was Jitsi audio not arriving in TUN mode, in `targeted` mode, on a
site that was not in the rules (so both its TCP and UDP were direct).

- **Scope:** before this change the direct path opened a connected UDP socket
  per destination. Each destination therefore received a different NAT mapping
  (endpoint-dependent/symmetric), while ICE/STUN expects the mapping STUN saw
  to remain valid for the peer. A peer-reflexive reply from a different source
  was dropped. The fix adds an optional `UDPDirectSession` /
  `UDPAssociationDialer`; each association lazily opens at most one unconnected
  socket per family (IPv4/IPv6) and all direct non-loopback IP flows send and
  receive through it. Replies from known flows use their policy head; replies
  from a new source are delivered with their real source while at least one
  live shared direct flow exists. Loopback and explicit-SOCKS domain targets
  keep the connected path. The pool path is unchanged and does not promise
  full-cone at the exit. The egress device bind is applied when the shared
  socket is created; the socket is closed with the association, cleared when
  its reader exits, and a socket created before TUN activation is not rebound
  (documented as an already-dialed-socket limitation, no bypass or loop).
- **Review:** round 1 verdict `Ready with findings`: one Important gate defect
  (a live pool flow or not-yet-admitted flow could be credited with a shared
  reply after the last shared direct flow closed), one test-coverage gap
  (`migrateDirect`→shared and the drop gate), one stale "full-cone not
  promised" sentence, one documented pre-TUN rebind limitation, and a dead
  cached session on reader exit. All five were resolved (gate restricted to a
  live `udpRouteDirectShared` flow; new admit/Send-migration/gate/reader-exit
  tests; pool-scoped wording; documented limitation; `dropDirectSession`). The
  same reviewer's final round returned **`Ready`** with no material finding.
  Residual limits: the frontend's IPv6 shared-flow selection is covered only by
  source symmetry plus the production `udp6` session test, and real NAT/ICE and
  the user's Jitsi session were not exercised in this environment.
- **Checks:** implementer `gofmt` clean; `go vet ./...` clean; `go test
  -count=1 ./...` green (acceptance 126.601s); `go test -race
  ./internal/frontend ./internal/control` green. Gated TUN matrix in a
  privileged disposable container (`RL_TUN_TEST=1`,
  `RL_TUN_ISOLATED_NETNS=1`): `TestTunEngineUDPMatrix` PASS (10.08s) including
  the new `on-block/direct-peer-reflexive` subtest (a reply from
  `198.51.104.2:9996`, an address the app never contacted, reached the app).
  Negative controls with temporary overlays: forcing the old direct path made
  the subtest fail with i/o timeout; the old delivery gate made the pool-header
  gate test fail; removing `dropDirectSession` made the reader-exit test fail.
- **Publication gates:** met for `v1.13.1`. CI on `main` run `46754536815`
  succeeded; the annotated tag `v1.13.1` (object
  `8e2f1e1a9ae12480edc1d92afbe7d1928b6ae586`) points at `6c03aad`; tag CI
  `46755634505` and `Release` `46755634283` succeeded; the public release id
  `465516181` has 17 assets including `SHA256SUMS`, is not a draft and is not a
  prerelease. Docs-only follow-ups after the tag do not change the released
  artifacts.

## Pool health maintenance and fast replacement (released v1.13.0, 2026-12-01)

Minor release `v1.13.0` from `v1.12.0`: the automatic health cycle is
egress-first when a probe target is configured (D57), committed as `0e42b8a`
plus the review fixes `1f18e67` and the review record `5df19be` on `main`.

- **Scope:** with a target, the ten-minute sweep is egress-only and does not
  probe fresh healthy exits; it re-verifies healthy exits after 15 minutes,
  promotes every non-healthy exit without a healthy cap, and a 30-second
  bounded path adds up to four egress probes whenever a non-healthy exit is
  available. Two consecutive non-attributable egress checks demote `healthy`
  to `unknown` (usable, never a cooldown); attributable failures still cool.
  Active cooldowns are left to the sweep/guardian, and an empty healthy set
  bypasses the 15-minute failed-check backoff. Without a target the previous
  transport-only cycle and passive healthy evidence are unchanged. Guardian
  recovery with a target is egress-first and uses the prober's startup target
  set, so a live config change cannot make it build rejected probes. Automatic
  selection is unchanged: usable `healthy` exits rank before `unknown`, then
  EWMA and user order, with the existing hysteresis; a manual pin bypasses
  ranking. New additive health fields are `last_egress_success_at` and
  `egress_check_failures`; the state schema is unchanged.
- **Review:** round 1 verdict `Ready with findings` found two Important issues
  (the fast path re-probed active-cooling exits every 60 seconds; guardian
  recovery used live targets the engine did not accept) and three nits. After
  the fixes, the same reviewer's confirmation round returned **`Ready`** with no
  material finding. Remaining nits are non-blocking: TLS/transport cancellation
  tests are source-verified only, the README sentence is less precise than the
  contract about the cooling/healthy-empty exception, and the 5-second fast-path
  timeout is the D57 choice and is not independently calibrated.
- **Checks:** implementer `gofmt`/`go vet` clean; `go test -count=1 ./...` green
  (acceptance 134.482s); `-race` on `pool`/`probes`/`control` green;
  `-count=3` on `probes`/`control` green. Reviewer repeated `gofmt`, `go vet`,
  the affected tests, `-race` and the full suite (acceptance 131.830s) green.
  No real-network/real-exit run was performed; probes were exercised against
  fakes and the existing local test peers.
- **Publication gates:** met for `v1.13.0`. CI on `main` run `46733884838`
  succeeded; the annotated tag `v1.13.0` (object
  `02c1bcd4fc028daf688fe87efdd27d1f04c7f56b`) points at `5df19be`; tag CI
  `46735072370` and `Release` `46735072126` succeeded; the public release id
  `465383476` has 17 assets including `SHA256SUMS`, is not a draft and is not a
  prerelease. Docs-only follow-ups after the tag do not change the released
  artifacts.

## Tray actions during long jobs (released v1.12.0, 2026-12-01)

Minor release `v1.12.0` from `v1.11.0`: the tray menu no longer disables
unrelated actions while a long job runs (D56), committed as `b4862cb` on
`main`.

- **Scope:** a running job now blocks only the single long-job slot and its own
  resource state: pool edits during a pool check, proposal decisions during a
  recheck. Desktop set/restore/clear and env set are jobs themselves, so the
  slot still keeps them until the current job ends. Mode, approved rules, UDP,
  proposal decisions on unrelated jobs and other short actions stay usable
  during pool checks, source refreshes, backups and doctor runs. Restart,
  quit-with-restore and TUN enable/disable stay exclusive because they own the
  engine or host-wide coverage. A manual pool probe resolves the current policy
  version at dial time, so a mode change in the middle of a scan does not turn
  the remaining probes into stale cancelations; the dial fence still rejects a
  removed exit or revalidates a dial crossing a route-changing commit. Stop
  listening interrupts a probe job, and a truncated `pool test` is reported as
  stopped early instead of finished.
- **What changed for users:** changing the mode (including Stop listening),
  editing rules, switching UDP or deciding proposals no longer waits for a
  multi-minute "Check all exits" or a backup to finish. A second long job still
  waits, and the running job's own state stays protected.
- **Artifact impact:** the Go binary carries the behaviour change; no
  dependency, config/state schema, protocol, packaging file or the 17-asset
  layout changed. Release notes come from the annotated tag message.
- **Checks run (working tree, 2026-12-01):** `gofmt -l internal cmd` clean;
  `go build ./...` and `go vet ./...` green with the pinned Xray overlay;
  `go test -count=1 ./...` green (acceptance 140.192 s; trayui 1.649 s;
  probes 0.959 s); `go test -race` on `internal/trayui`, `internal/probes` and
  `internal/control` green; `-count=5` on the same three packages green. The new
  control-level test drives the real `fencedPool`/`pool.Dialer`/probes engine,
  changes mode inside a scan page, and was confirmed to fail under the previous
  stale-version condition and pass with the fix. No live tray/desktop click run
  is recorded for this batch.
- **Independent review:** two read-only rounds. The first returned
  `Ready with findings` with two important items (Stop listening could silently
  abort a probe job while a truncated pool test claimed "finished"; the Env
  contract paragraph contradicted the slot rule) and several nits; all were
  fixed. The second round was `Ready with findings` with no Blocking or
  Important findings; the two remaining documentation nits were corrected
  before the commit.
- **Limits:** only one long job runs at a time, so a second job (doctor,
  backup, desktop/env set, another pool job) still waits for the current one.
  An all-canceled scan page may report `Failed: canceled` rather than
  `Interrupted` if it finishes before the stop handler cancels it; it never
  claims a completed check. The recheck mode gate (D37) is evaluated when the
  recheck starts.
- **Publication gates:** met for `v1.12.0`. CI on `main` (run `46709726547`),
  CI on the tag (run `46711978930`) and `Release` (run `46711978806`) all
  succeeded; the annotated tag `v1.12.0` (object `0b308dfd…`) publishes public
  Release id `465210133` (not draft, not prerelease) with the 17 assets
  including `SHA256SUMS`. No new remote or publication destination was added.

## Tray icon matches the application icon (released v1.10.2, 2026-12-01)

Patch release `v1.10.2` from `v1.10.1`: the tray now draws the same rounded
body and two-stop route as the application/desktop-entry icon, committed as
`5dd909d` on `main`.

- **Scope:** the 22px StatusNotifier icon is rendered from the
  `packaging/routelatch.svg` geometry (rounded body, S route, two stops) at 8x
  and box-filtered down for smooth edges. The body colour still carries the
  routing mode and lifecycle state; the lifecycle glyphs (dash, cross,
  restarting dots) were removed because the application mark is now constant.
  The route is not moved for the three fixed badges, so a desktop badge covers
  the upper route stop (approved 2026-12-01).
- **What changed for users:** the tray icon is the application icon in every
  state; state is colour-only on the icon (the tooltip, menu rows and
  notifications still name it). The v1.10.1 compact route and the state glyphs
  are gone.
- **Artifact impact:** the Go binary carries the new artwork; no packaging
  file, dependency, config/state schema, persisted data or the 17-asset layout
  changed. The desktop-entry SVG is unchanged.
- **Checks run (working tree, 2026-12-01):** `gofmt -l internal cmd` clean;
  `go build ./...`, `go vet ./...` and `go test -count=1 ./...` green with the
  pinned Xray overlay (27 packages with tests plus one without;
  `internal/acceptance` 134.5 s). `TestTrayStatusIconUsesAppIcon` verifies the
  anti-aliased rounded corner, the opaque body edge and both route stops in
  every state; the state/layer collision and badge-contrast tests stayed green.
  Visual inspection used 12x renders of ready (three modes), the badge
  combinations and the lifecycle colours; no live panel run is recorded for
  this batch.
- **Limits:** colour-only state on the icon is less accessible for colour-blind
  users; the tooltip/menu text remains the non-colour signal. The icon is 22px
  pixel output (one pixmap), so a HiDPI host may scale it; hollow-ring badges
  remain pixel-stepped. `desktop entry install` still does not install the
  per-user icon for package-less installs.
- **Publication gates:** met for `v1.10.2`. CI on `main` (run `46601858074`),
  CI on the tag (run `46602508136`) and `Release` (run `46602508127`) all
  succeeded; the annotated tag `v1.10.2` (object `71a25fb3…`) publishes public
  Release id `464445768` (not draft, not prerelease) with the unchanged 17
  assets including `SHA256SUMS`. No independent review was required for this
  presentation-only change; the exact-artwork choice and the badge overlap were
  approved by the project owner on 2026-12-01.

## Tray icon refresh (released v1.10.1, 2026-12-01)

Patch release `v1.10.1` from `v1.10.0`: the tray artwork now uses the same
rounded-square body and two-stop route mark as the application/desktop-entry
icon, committed as `a50f87a` on `main`.

- **Scope:** the 22px StatusNotifier body changed from a filled circle with a
  centre dot to a 22px rounded square (5px radius) matching
  `packaging/routelatch.svg`; the ready mark is a compact two-stop route. The
  route is confined to the lower-left/centre so the fixed pool (top-left),
  desktop-proxy (top-right) and TUN (bottom-right) badges never sit on it.
  Mode/lifecycle colours, badge colours and positions, tooltip/menu behaviour
  and all non-ready marks are unchanged; `restarting` moved one pixel left so
  the desktop badge no longer covers its right dot.
- **What changed for users:** the tray icon now matches the launcher icon's
  shape and route motif instead of a plain circle; no control, state, routing
  or notification behaviour changed.
- **Artifact impact:** the Go binary carries the new artwork; no packaging
  file, dependency, config/state schema, persisted data or the 17-asset layout
  changed. The desktop-entry SVG is unchanged.
- **Checks run (working tree, 2026-12-01):** `gofmt -l internal cmd` clean;
  `go build ./...`, `go vet ./...` and `go test -count=1 ./...` green with the
  pinned Xray overlay (27 packages with tests plus one without;
  `internal/acceptance` 128.4 s). The new
  `TestTrayStatusIconBodyAndReadyMark` asserts the rounded corners and that no
  white ready pixel lies under any badge; the existing state/layer collision
  and badge-contrast tests stayed green. Visual inspection used 12x renders of
  ready (three modes), starting/stopped/restarting/unavailable and the badge
  combinations; no live panel run is recorded for this batch.
- **Limits:** the icon remains 22px pixel art (one pixmap), so a HiDPI host may
  scale it; the existing hollow-ring badges remain pixel-stepped. This batch
  does not install the per-user desktop-entry icon for package-less installs;
  `desktop entry install` still writes the `.desktop` file only.
- **Publication gates:** met for `v1.10.1`. CI on `main` (run `46596043468`),
  CI on the tag (run `46597238761`) and `Release` (run `46597238729`) all
  succeeded; the annotated tag `v1.10.1` (object `b6adcf70…`) publishes public
  Release id `464412067` (not draft, not prerelease) with the unchanged 17
  assets including `SHA256SUMS`. No independent review was required for this
  presentation-only change; the visual result was approved by the project
  owner on 2026-12-01.

## R26 — compatible CLI aliases and value prefixes (released v1.10.0, 2026-12-01)

Minor release `v1.10.0` from `v1.9.0`: R26 implements D54, committed as
`98ef899` on `main`.

- **Scope:** `-v`/`--version` as top-level aliases of `version` with the same
  human and JSON output, no extra arguments (`usage`/`2`) and the same
  behaviour after global flags; input-only `st` → `status` and `diag` →
  `diagnose` aliases resolved before dispatch and help; and unique
  case-sensitive value prefixes for `mode` (`t`, `all-p`, `all-d`, `s`) and
  `udp mode` (`of`, `on-b`, `on-f`). An ambiguous prefix (`a`, `all-`, `o`,
  `on-`) is a usage error that lists the candidates.
- **What changed for users:** the three input forms now work, and `help st`,
  `help diag`, `help version`, `help mode` and `help udp mode` state the
  accepted forms. Help pages, human output and the JSON `command` field keep
  the canonical names; the CLI always sends the canonical mode value to the
  service, so envelopes and state do not change. `-v` and `--version` are
  recognized only at the command position, never as another command's flag.
- **Artifact impact:** none. No packaging file, dependency, config/state
  schema or persisted data changes; the 17-asset layout is unchanged.
- **Checks run (working tree, 2026-12-01):** `gofmt -l internal cmd` clean;
  `go build ./...`, `go vet ./...` and `go test -count=1 ./...` green (27
  packages with tests plus one without; `internal/acceptance` 127.2 s). New
  tests cover the version flags (human, `--json`, trailing argument, after
  global flags, not a flag of another command), both command aliases at
  dispatch and in help with canonical envelopes, every accepted prefix,
  exact-value precedence, ambiguous prefixes naming all candidates with exit
  `2`, unchanged unknown values, and canonical values reaching control.
- **Limits:** prefixes are a CLI input convenience only; `config set udp_mode`
  and the management surface still require exact values. The tests are
  in-process and offline. Independent review returned `Ready with findings`
  (three nits: empty value reporting, an operand-position alias test, and the
  `mode` row's exit column); all three were fixed. The first CI run on `main`
  failed the Test step on the untouched `internal/app`
  `TestManualRestartDoesNotConsumeAutomaticBudget` ("engine was not replaced"
  after 8 s); it passed on rerun and in 15 local runs, so it is recorded as a
  timing flake, not a regression of this batch.
- **Publication gates:** met for `v1.10.0`. Independent review with the three
  nits fixed, CI on `main` (`98ef899`, run `46587342003`, attempt 2), CI on the
  tag (run `46588719710`) and `Release` (run `46588719688`) all succeeded; the
  annotated tag `v1.10.0` (object `6c866311…`) publishes public Release id
  `464361197` (not draft, not prerelease) with the unchanged 17 assets including
  `SHA256SUMS`.

## v1.8.0 — pool availability guard and durable alerts (2026-11-30)

Minor release from `v1.7.0`: R22–R24 add a pool availability guard and durable
alerts, honest pool-check reporting, attempt-based rotation and complete CLI
help. While `targeted` or `all-proxy` has no usable exit, the app sweeps the
whole probeable pool immediately and then retries at most once every 60 seconds,
showing an amber tray badge and tooltip, a root menu row and one persistent
critical desktop notification (`urgency=2`, `expire_timeout=0`) until an exit is
available. A recovery sends a single notification and clears the attention. The
guard never runs in `all-direct` or `stopped` and changes no mode, rule,
`PolicyVersion`, listener, engine or live connection. `status.pool.active_exit`
and `pool.alert` are additive status fields. Rotation considers the time of the
last real attempt, so a canceled, unverifiable or unconfirmed probe no longer
pins a record at the head of the batch; hysteria2 is no longer TCP-probed, and a
check reports those sidecar exits as `pool.scan.skipped` (unverified, no egress
target) instead of writing health. `routelatch help <command> [<subcommand>]`
covers every command, and `proposals clear --all` removes every proposal,
including pending ones, without touching approved rules. Direct and all-direct
scan isolation gained acceptance coverage. There is no config, state-schema or
data-format change.

- **Upgrade limits:** the guard acts only where a pool is required, so
  `all-direct` and `stopped` are untouched, and an approved destination still
  fails closed instead of going direct when no exit is usable. The alert is
  presentation only and needs no restart. Sidecar exits without an egress target
  stay unverified rather than healthy, so a check can report fewer tested exits
  than the pool holds.
- **Local checks (overlay wrapper, user Go 1.27.4, `GOTOOLCHAIN=local`):**
  `gofmt` clean; `go build ./...`; `go vet ./...`; full
  `go test -count=1 ./...` green (wall 2:08.86, acceptance 127.2s); `-race` on
  control, probes, pool, trayui, app, frontend, routing and egress green
  (1:52.89); `git diff --check` clean.
- **Independent review:** the first pass returned `Ready with findings` (one
  Important finding plus nits), fixed in `b54e761`; the second pass returned
  `Ready with findings` (nits only), fixed in `0dbe35f`; the final verdict was
  `Ready` with one non-blocking test-fixture inconsistency (`fixturePool(3)`
  plus `scanSkipped=1` exceeds the pool total; no assertion depends on it).
- **Publication gates:** met. Annotated tag `v1.8.0` (tag object
  `b54e56e5316403ff79c6aaffe8b6f09eddf02f6a`) sits on `main` commit
  `0dbe35fafa492d4bc7173fef175f9362d2aac841`; CI on `main` for that commit (run
  `46500497264`) and `Release` (run `46501326257`) succeeded, and public Release
  id `463882232` (not draft, not prerelease) carries 17 assets including
  `SHA256SUMS`, with notes taken from the annotated tag.
- **Not runtime-tested:** a real D-Bus host honouring `urgency=2` and
  `expire_timeout=0`, real panel badge rendering, the real TUN helper, a real
  sing-box/QUIC hysteria2 exit and real public pool exits.

## R25 — proxy environment, layered tray icon, rule conversion and the desktop menu entry (released v1.9.0, 2026-12-01)

Minor release `v1.9.0` from `v1.8.0`: R25 implements D49–D53. It is one batch
with four implementation units and a documentation unit, committed as `53e825d`
(code) and `4a15628` (documentation) on `main`.

- **Scope:** a managed proxy environment for new processes (D49); a layered
  tray status icon (mode-coloured body plus three badges) with a 20-second
  desktop-proxy re-read (D50); consistent radio/checkbox menus and per-rule
  exact↔suffix conversion (D51); a desktop menu entry in packages and the
  tarball plus the `desktop entry install|status|remove` commands (D52); and
  the input-only `ls`/`rm` aliases (D53).
- **What changed for users:** new processes can inherit
  `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY` in both cases, with the same
  values as `routelatch env`, through `~/.config/environment.d/90-routelatch-proxy.conf`,
  `~/.config/routelatch/env.sh`, a guarded rc block and a best-effort
  `systemctl --user set-environment`. The three-state mode is `auto` (default,
  follows the desktop proxy), `on` and `off`; an explicit `on`/`off` is never
  overridden by a desktop transition, and the environment is reverted when the
  engine stops. A failed file write rolls the whole apply back, a symlinked
  whole file is refused instead of being destroyed by revert, and the previous
  user-manager values are held in a private `0600` restore point so revert
  restores them instead of blanking them. `routelatch rules set-kind <id> <exact|suffix>` and the tray
  Convert items switch one rule in place. `rules ls`, `pool ls` and
  `proposals ls` (plus `rules rm` and `pool rm`) are accepted aliases. Packages
  and the tarball now ship a desktop menu launcher (not an autostart entry) and
  its icon. The tray icon shows the routing mode as body colour, the pool alert
  top-left, the desktop proxy top-right and TUN bottom-right, and reports the
  same signals in fixed words in the tooltip. There is no config change; the
  state gains one additive, omitted-when-zero `proxy_env` field (the mode and
  the last applied time), so an older state file decodes to `auto` and an old
  backup keeps its checksum. The new layer reads the existing desktop-proxy
  marker and this persisted wish.
- **Artifact impact:** two new files in each architecture's tarball
  (`share/applications/routelatch.desktop` and
  `share/icons/hicolor/scalable/apps/routelatch.svg`) and the same two paths
  under `/usr/share/` in the `.deb` and RPM. The package count and the
  17-asset release layout are unchanged; `scripts/check-package.sh` accepts
  only those two `.desktop`/icon paths and still rejects any unit, autostart
  entry or other `.desktop` file.
- **Checks run (reported by the implementation units):** env —
  `gofmt`/`go build`/`go vet`/`go test` green and `-race` green on
  `internal/control` and `internal/platform`; the first run hit the
  already-documented `internal/app` session-bus flake and passed on rerun.
  After the independent-review fixes, `gofmt -l internal cmd`, `go build ./...`,
  `go vet ./...`, `go test -count=1 ./...` and `-race` on
  `internal/platform`, `internal/control`, `internal/app` and
  `cmd/routelatch` were green.
  Packaging — `bash -n`, `desktop-file-validate`, `xmllint`,
  `ARCHES=amd64 scripts/package.sh` and `scripts/check-package.sh` PASS, with a
  reproducible `SHA256SUMS`; that worker had no `rpmbuild` or `go`, so no binary
  RPM was built and existing stamped binaries were reused. Rules/aliases/desktop
  entry — `gofmt`/`go build`/`go vet`/`go test` green. Tray — `gofmt`/`go
  build`/`go vet`/`go test` green and `-race` green on `internal/trayui` and
  `internal/app`; one unrelated `internal/app` TempDir-cleanup flake was seen
  once and not reproduced.
- **Limits:** the environment was never applied to a real login or
  systemd session (only fake-HOME/runner tests), and no real end-to-end
  desktop-proxy→environment coupling was exercised on this machine. The tray
  runtime was not exercised against a live status-notifier host. The managed
  files belong to the user, not a data directory, so two independent instances
  share them, the last apply wins and one instance's stop reverts it for both.
  Independent review closed `Ready` after two fix rounds; publication completed.
- **Publication gates:** met for `v1.9.0`. Independent review (two fix rounds,
  final `Ready`), CI on `main` (`4a15628`, run `46542350651`), CI on the tag
  (run `46544599501`) and `Release` (run `46544599535`) all succeeded; the
  annotated tag `v1.9.0` (object `88e21b70…`) publishes public Release id
  `464114791` (not draft, not prerelease) with the unchanged 17 assets,
  including `SHA256SUMS`, and the two new desktop files inside every tarball,
  `.deb` and RPM.

## v1.7.0 — suffix rules for private PSL namespaces (2026-11-30)

Compatible contract extension from `v1.6.0`: `rules add --kind domain_suffix`
accepts a domain that is itself a private Public Suffix List entry, so one rule
covers `githubusercontent.com` and every subdomain under it. ICANN suffixes
(`com`, `co.uk`) stay rejected; many private entries are shared registries, so
the rule can also approve independent tenants' hosts. An exact rule still
matches only its host and now reports the subdomain hint; private-suffix apexes
are no longer dropped as destinations. D46 records the decision.

- **Local checks (overlay wrapper, user Go 1.27.4, `GOTOOLCHAIN=local`):**
  `gofmt -l` clean; `go build ./...`; `go vet ./...`; full
  `go test -count=1 ./...`; `-race` on routing, control and frontend, all green.
- **Independent review:** `Ready with findings` after the first round (the
  Important finding corrected the shared-registry breadth claim in D46, README
  and the notice); the second round had one wording Nit fixed with the
  reviewer's suggestion, and the final confirmation returned `Ready` with no
  open findings.
- **Publication gates:** met. Annotated tag `v1.7.0` (tag object
  `780e1c5bd4c8c6a2dcd3628b1d8bdd034df42a0c`) sits on `main` commit
  `04393db2ef7cb884128ddd008e0b8e694f93230c` and is pushed to both remotes; CI
  on `main` (run `46448456148`), the tag's CI run (`46449544912`) and `Release`
  (`46449544938`) succeeded, and public Release id `463567620` (not draft, not
  prerelease) carries 17 assets including `SHA256SUMS`.

## v1.6.0 — UDP control surface in the CLI, tray and menu (2026-11-30)

New user-facing capability: commit `16139f5` adds full control of the UDP pilot
from the tray, the CLI and the interactive menu. `routelatch udp status` reports
the configured mode, the TUN UDP route view only while coverage is confirmed on,
and the owner-scoped counters; `routelatch udp mode <on-block|on-fallback|off>`
applies the same live switch as `config set udp_mode` (TUN configure, relay
switch, close report, persist after success with rollback) and is idempotent when
the mode is current. The tray gains a root `UDP` submenu with a status line and
three single-click radios, and the interactive menu gains `UDP status` and
`UDP mode`. Invalid or missing mode values are usage errors (exit `2`) with
nothing applied or persisted; apply/persist failures keep the existing mapping
(`unsupported`/`7`, `internal`/`1`). Routing policy, TCP behaviour and the other
tray surfaces are unchanged; this is a compatible contract extension, so under
the `AGENTS.md` version semantics it is a **minor** release from `v1.5.1` to
**v1.6.0**.

- **Local checks (overlay wrapper, user Go 1.27.4, `GOTOOLCHAIN=local`):**
  `gofmt -l` clean; `go build ./...`; `go vet ./...`;
  `go test -count=1 ./internal/trayui ./cmd/routelatch ./internal/control
  ./internal/app`; and `go test -count=1 ./...`, all green.
- **Independent review:** `Ready with findings`; the findings (slow-management
  budget for `udp.mode`/`config set udp_mode`, the complete exit set, README
  current-release sync, and agreement/tray-refresh/grammar tests) were fixed and
  the confirmation round returned `Ready` with no material findings.
- **Publication gates:** met. Annotated tag `v1.6.0` (tag object
  `593e4906d8ede4715797939e81ca828136a636e4`) sits on `main` commit `96e0b9e` and is
  pushed to both remotes; CI on `main` (run `46416667716`), the tag's CI run
  (`46417522152`) and `Release` (`46417522301`) succeeded, and public Release id
  `463342326` (not draft, not prerelease) carries 17 assets including `SHA256SUMS`.

## v1.5.1 — fallback UDP flow closed on a conflicting mode switch (2026-11-30)

Patch release for a race found by CI after `v1.5.0` was published (run
`46353562176` on the docs-only commit `b2d774e`, job "Build, vet and test":
`TestUDPModeFallbackToBlockClosesFallbackFlows`, `switch closed = 0, want 1`).
Root cause is product, not the assertion: the `ApplyUDPMode` sweep matched only
flows that had already published their fallback class, so a flow paused between
the fallback decision and its commit was kept by the sweep and then published a
direct route under `on-block`, breaking the §11.4 D13 guarantee. The fix
(`7dcb4bb`) publishes the fallback class before the direct socket opens and gates
both commits on the current mode; two pause-hook regressions fail deterministically
before it. A second CI failure on `afed0bd` (run `46378429946`) was a test-fixture
race in `internal/tun` (an old-helper fake replied and closed without reading the
request, so the client write could hit EPIPE); the fixture now reads first
(`2ed6d52`, test-only, product unchanged). Checks: `gofmt` clean, `go build ./...`,
`go vet ./...`, `go test -count=1 ./...`, `-race` on frontend/conns/control, both
UDP tests `-count=200`, package `-shuffle=on -count=20`, the old-helper test
`-count=500`. Annotated tag `v1.5.1` (tag object
`e146494821c8dc793fc0ed0264f3c6f33d5f8f75`) sits on `main` commit `68e07dd` and is
pushed to both remotes; CI on `main` (run `46380801308`), the tag's CI run
(`46381539052`) and `Release` (`46381538683`) succeeded, and public Release id
`463090665` (not draft, not prerelease) carries 17 assets including `SHA256SUMS`.

## v1.5.0 — UDP pilot, default on-block (2026-11-30)

This batch is user-facing because it adds the `udp_mode` capability and changes
UDP behaviour by default, so
under the `AGENTS.md` version semantics it is a **minor** release from `v1.4.0`
to **v1.5.0**. Annotated tag `v1.5.0` (tag object
`8d6a0754bb5208c045b7189a37c541119aa0f37d`) sits on `main` commit `77e7c9d` and is
pushed to both remotes. CI on `main` at that commit (run `46351226769`) was green;
the tag's own CI run (`46351722189`) and `Release` run (`46351722192`) succeeded,
and the public Release id `462910089` (not draft, not prerelease) carries 17
assets including `SHA256SUMS`.

- **Scope and acceptance:** R16-J-6 ran the 20-row A18 matrix on product tree
  `be630ef` plus its own test-only changes, which were later committed unchanged as
  `ca4b174` (test/evidence only; no product code changed). All rows PASS with documented
  limits, so A18 is **Accepted with limits**; R16-J is complete. Evidence:
  `spike/tun/R16-J-6-A18-ACCEPTANCE.md` and
  `spike/tun/evidence/r16j6-2026-11-30/`. The independent review of this
  documentation/release batch ended `Ready with findings` with only precision nits,
  corrected before the tag.
- **Local checks (overlay wrapper, user Go 1.27.4, `GOTOOLCHAIN=local`):**
  `gofmt -l internal cmd` clean; `go build ./...`; `go vet ./...`;
  `go test -count=1 ./...` (acceptance 118.459 s); and
  `go test -count=1 -race ./internal/engine ./internal/frontend
  ./internal/control ./internal/tun`.
- **Known limits to keep in the notes:** the 10-exit real-pool sample carried
  0/30 datagrams (ambiguous two-second timeouts with no explicit refusal; the
  sample cannot tell a provider-wide block from a per-exit setting), so no
  real-exit UDP claim is made and more sampling needs a new D42 window; a real
  hysteria2/QUIC server and a real privileged UDP/443 bind are unproven; XHTTP
  is a documented gap; ECH/unknown QUIC Initials are IP/CIDR-only; no RSS
  sampler (bounded caps plus a goroutine check); tray D21 is
  structural/source-inspected; per-app/per-UID, DNS-through-pool and
  Windows/Android/GUI are out of scope.
- **Publication gates:** green CI on the tagged commit, reproducible artifacts
  with checksums, updated notes/notices, no secrets or private connection data,
  and no new remote or destination change. The patched MPL-2.0 Xray files are
  already covered by `THIRD-PARTY-NOTICES.md` and the written source offer
  (R16-J-3). All gates were met at tag time: the annotated tag carries the notes,
  CI on the tagged commit was green, the workflow produced reproducible assets
  with checksums, and no secret or new remote was added.

## v1.4.0 — whole-pool checks, real delay and an always-available clear (2026-11-28)

Tag `v1.4.0` is an annotated tag (tag object
`bc2a31965668f79c1a14e90a4813b24a875cec65`) on `main` commit `14e8040`, pushed
to both remotes. The release adds a job that checks the whole pool in cursor
pages, a real measured delay for every tested exit, TLS-handshake egress proof,
the "Accept as domain suffix" proposal action, newest-first rule storage with a
one-time schema upgrade behind the mandatory backup, diagnostics limited to
targeted mode, an always-selectable desktop Clear whose restore point is
persisted before the desktop write, and nested "Page n/m" menus. Routing
policy, the fail-closed path and the documented mode guarantees are unchanged;
rule matching is unaffected because the order never mattered.

`CI` push run `46147534900` on `14e8040` was green before the tag push (all six
jobs). `Release` run `46147968895` (tag push) succeeded. The public GitHub
Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.4.0> (release id
`461570166`, title `v1.4.0`, neither a draft nor a prerelease, published
2026-11-28T13:13:49Z). It carries exactly 17 assets: four
`routelatch-v1.4.0-linux-<arch>.tar.gz` tarballs, four
`routelatch_1.4.0_<debarch>.deb` packages, four `routelatch-<rpmarch>.spec`
files, four `routelatch-1.4.0-1.<rpmarch>.rpm` binary RPMs and `SHA256SUMS`.
Its body starts "RouteLatch v1.4.0 — whole-pool checks, real delay and an
always-available clear" (the annotated tag message).

The independent review first returned **Not ready** with one blocking finding
(`pool.scan` used a rerank trigger that all-direct rejects and then reported
false success) and two important findings (the Clear marker was persisted after
the desktop write; cleared+conflict was ignored in the quit/mode/restart
gating). The fixes and review nits are in `60aa7a1`; the follow-up verdict was
**Ready with nits**, the closing nits are in `14e8040`, and the reviewer then
confirmed **Ready**.

The tag-push `CI` run `46147969068` failed afterward in the `Build, vet and
test` job at `internal/engine` `TestStopClosesPendingSocksHandshake` with
`fds 3, baseline 3`. The test compared a process-wide `/proc/self/fd` count,
so sockets left by earlier tests that closed asynchronously broke the
expectation; the product was correct. The test-only fix `2b838da` asserts on
the tracked peer connection instead. CI on `main` for `2b838da` (run
`46149749355`) is green. The fix changes no product code or shipped artifact,
so no new tag or release was created and the published `v1.4.0` remains as
tagged.

Remaining verification: real GNOME/KDE Clear and deep nested menus on a real
D-Bus host, TLS egress through real public exits, and the residual crash window
between persisting the Clear marker and writing the desktop key (conflict
gating is safe, but mode fidelity on restore is not guaranteed). Only `amd64`
was runtime-exercised; the other three architectures were cross-built and
remain runtime-untested.

## v1.3.0 — single-click tray controls and CI stability (2026-11-28)

Tag `v1.3.0` is an annotated tag (tag object
`e0acb5f2b57d4dd4040065659e0ff07ca5ae6f85`) on `main` commit `dae857a`, pushed
to both remotes. The release removes the two-step tray confirmation (D33/A16)
so a menu action executes on the first click, and carries the R18 supervisor
fixes for early signals and the tray quit/exit race. Routing policy, the
approved list, the fail-closed path and the stored data format are unchanged.

`CI` push run `46085313237` on `dae857a` was green before the tag push (all six
jobs). `Release` run `46086807630` (tag push) succeeded. The public GitHub
Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.3.0> (release id
`461181047`, title `v1.3.0`, neither a draft nor a prerelease, published
2026-11-28T00:21:29Z). It carries exactly 17 assets: four
`routelatch-v1.3.0-linux-<arch>.tar.gz` tarballs, four
`routelatch_1.3.0_<debarch>.deb` packages, four `routelatch-<rpmarch>.spec`
files, four `routelatch-1.3.0-1.<rpmarch>.rpm` binary RPMs and `SHA256SUMS`.
Its body starts "RouteLatch v1.3.0 — single-click tray controls and CI
stability" (the annotated tag message).

The tag-push `CI` run `46086807593` failed afterward in
`TestLaunchSupervisorPIDFDOpenFailureUsesRawKill`: the immediate procfs scan
matched a live entry in the brief fork→exec window (or a cmdline read racing
that exec) that still showed the parent's argv, while the direct child had
already been reaped. The test-only fix `87cc759` makes the survivor check poll
for a live (non-zombie/non-dead) process for up to three seconds. It changes no
product code or shipped artifact, so no new tag or release was created and
v1.3.0 remained the current public release until `v1.4.0` superseded it.

Known limits carried from the R16-H acceptance record:
`spike/tun/H-ACCEPTANCE.md` and
`spike/tray/evidence/r15h-acceptance-2026-11-26.md`. TUN runtime was exercised
on `amd64` only. Wayland/GNOME, Login/autostart auto-enable and `arm64` runtime
remain unverified. Panel contrast, the R-28 off-link path and the real
TUN-active host tray/toggle were verified after the earlier releases and are
recorded in the sections below; this record does not claim new host or
non-amd64 runtime coverage.

## v1.2.0 — opt-in TUN coverage (2026-11-27)

Tag `v1.2.0` is an annotated tag (tag object
`cda1fe352a2b1144633415f8b3071b2dcf542382`) on `main` commit `a8ee4d3`, pushed
to both remotes. The release adds opt-in TUN coverage (D29/A17) on top of the
v1.1.0 tray control surface. Routing policy, the approved list and the
fail-closed path are unchanged; DNS remains direct and non-DNS UDP/QUIC remains
blocked (D30/D31/D32).

`CI` push run `45984462533` on `a8ee4d3` (attempt 2) was green before the tag
push. `Release` run `45985695347` (tag push) succeeded. The public GitHub
Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.2.0> (release id
`460485888`, title `v1.2.0`, neither a draft nor a prerelease). It carries
exactly 17 assets: four `routelatch-v1.2.0-linux-<arch>.tar.gz` tarballs, four
`routelatch_1.2.0_<debarch>.deb` packages, four `routelatch-<rpmarch>.spec`
files, four `routelatch-1.2.0-1.<rpmarch>.rpm` binary RPMs and `SHA256SUMS`.
Its body starts "RouteLatch v1.2.0 — opt-in TUN coverage" (the annotated tag
message).

The release carries the A14 licensing/source-offer/package evidence already
established for the CI pipeline (Apache-2.0 `LICENSE`, `NOTICE`,
`THIRD-PARTY-NOTICES.md`, the MPL-2.0/GPL source offer, and checksummed
tarball/`.deb`/spec/RPM assets). The v1.2.1 patch carries the same evidence.
This record does not claim a new security review.

Known limits carried from the R16-H acceptance record:
`spike/tun/H-ACCEPTANCE.md` and
`spike/tray/evidence/r15h-acceptance-2026-11-26.md`. TUN runtime was exercised
on `amd64` only. Wayland/GNOME, Login/autostart auto-enable and `arm64` runtime
remain unverified; the real TUN-active host tray/toggle was verified after the
release on one Plasma/X11 host (see below). Panel contrast was verified after
the release on BreezeDark with a light-theme limit (see the v1.2.1 record below).
The R-28 off-link path and the start-limit recovery were verified after the
release (see the v1.2.1 record).

## v1.2.1 — R-28 status warning (2026-11-27)

Tag `v1.2.1` is an annotated tag (tag object
`0361006377656a70af94b4fd40401fadc4c2a7ba`) on `main` commit `d90e17a`, pushed
to both remotes. The patch closes the R-28 status-visibility gap found after
v1.2.0. The fix itself is `cd1c848` + `2d4da2a` with verification evidence at
`d36361b`; the release commit `d90e17a` records the preparation and evidence.
Routing policy, the approved list and the fail-closed path are unchanged.

`CI` push run `46037851906` on `d90e17a` was green before the tag push.
`Release` run `46038540738` (tag push) succeeded. The public GitHub Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.2.1> (release id
`460876153`, title `v1.2.1`, neither a draft nor a prerelease, published
2026-11-27T17:10:11Z). It carries exactly 17 assets: four
`routelatch-v1.2.1-linux-<arch>.tar.gz` tarballs, four
`routelatch_1.2.1_<debarch>.deb` packages, four `routelatch-<rpmarch>.spec`
files, four `routelatch-1.2.1-1.<rpmarch>.rpm` binary RPMs and `SHA256SUMS`.
Its body starts "RouteLatch v1.2.1 — R-28 status warning" (the annotated tag
message).

The fix records an in-memory timestamp when an approved egress dial fails with
kind `exit_unreachable`, and top-level `status.warnings` then reports the fixed
sentence
`recent approved egress dial failed; traffic remains fail-closed with no direct fallback`
for 60 seconds. The first successful approved pool dial clears it. There is no
change to health, ranking, cooldown, routing or persistence, and
`tun status`/the tray remain coverage-only, so they do not show this warning.
`handshake_rejected` and `timeout` are deliberately excluded because a
destination-side failure or stall can produce them. A genuine exit-dial timeout
is indistinguishable from a destination stall and is therefore unrecorded.

The independent review passed after the signal was restricted to
`exit_unreachable`; the earlier broader class set was the review finding.
Focused tests cover the warning's appearance and 60 s TTL, clear-on-success,
the excluded destination/transport classes, no health or persisted-state
mutation, and the CLI text rendering
(`TestStatusReportsRecentApprovedEgressDialFailure`,
`TestSuccessfulApprovedDialClearsEgressFailure`,
`TestEgressFailureWarningExpires`,
`TestDestinationFailuresDoNotSetEgressWarning`,
`TestOverBroadTransportKindsDoNotSetEgressWarning`,
`TestEgressFailureDoesNotMutateHealth`,
`TestPrintStatusPrintsEgressWarning`). The pre-tag `CI` run on `d90e17a` covers
this revision.

Post-fix off-link runtime verification at `2d4da2a`: **36 PASS / 0 FAIL /
0 NOTRUN**. The warning appeared after the failed approved dial, was absent at
62.1 s, cleared on the first successful approved dial (429 ms), survived
`tun off/on` inside the TTL, and the approved path stayed fail-closed with no
direct fallback, no loop and no exit CONNECT. The H addendum rerun with the
host VPN off reported **14 PASS / 2 NOTRUN**; IPv6 DNS/53 and the package
checks passed, and start-limit recovery is a recorded PASS (deterministic
20/300 then `start-limit-hit`, recovered by `reset-failed` plus socket start).
Fail-open in-gap status visibility remains **NOT RUN**: status calls block or
time out inside the gap, and no false `on` was observed.

Limits: the warning is process-local and is not expected to survive a restart;
only `exit_unreachable` is recorded, so a genuine exit-dial timeout is
unrecorded; `tun status` and the tray Coverage menu remain coverage-only; the
verification used synthetic local fixtures, one break shape
(`default → dummy0`), one architecture (`amd64`) and a headless run, so no tray
icon was observed; there was one TTL observation only. Evidence:
`spike/tun/POST-RELEASE-VERIFICATION.md` and
`spike/tun/evidence/post-v1.2.0-verification-2026-11-27/`.

Post-release panel-contrast verification at product `3f124df` (evidence commit
`3616d11`, synthetic light-panel addendum `9f89518`): the real Plasma 6.6.7/X11
run (scale 1.25, BreezeDark with Papirus-Dark, panel `#202326`) is a **PASS**.
The minimum core contrast is 4.21:1 (blue engine body), the white inner mark is
15.79:1, the off ring 14.48:1 and the badges 4.68–6.25:1; the helper-missing/off,
error/desired-on and fake off/error/active/starting/conflict states were all at
least 3:1. A **synthetic** light-panel composite (not a real light-theme run) is
a caveat: the white mark/core measures 1.14:1 on `#eff0f1` and 1.03:1 on
`#fcfcfc`, below 3:1; the blue body is 3.28/3.65, the off ring 1.05/1.06, the
starting badge 2.21/2.46 and on/error 2.96/2.95 on `#eff0f1` (marginal). The
silhouette stays identifiable because the white mark and ring are enclosed by
the blue body (white-vs-blue 3.75:1, ring-vs-blue 3.44:1). No real Breeze-Light
rendering, translucency, hover or theme recolouring was tested, and there was no
product change. Evidence: `spike/tun/PANEL-CONTRAST.md` and
`spike/tun/evidence/panel-contrast-2026-11-27/`.

Post-release host TUN-active verification at product `6f51554` (evidence commit
`39c6c4f`): **PASS with limits** on one Plasma 6.6.7/X11 host. `tun setup`
installed the root-owned units/binary/config/tmpfiles, the socket was active
`0600` owned by uid 1000 and `tun status` reported `helper=installed`. The real
tray's `Enable…` plus confirmation produced `Coverage: on · desired on` with
`rl-tun0` (`198.18.0.1/15`, `fc00::1/64` and the v4/v6 half routes), a green
`46,160,67` badge, the `TUN on` tooltip and active `state=on/desired=true`; the
Wi-Fi default route and DNS hash stayed unchanged and the active window was
about one second. `Disable…` plus confirmation removed the link
(`state=off/desired=false`, off icon). IPv4/IPv6 routes, `ip rule` and the
`/etc/resolv.conf` sha256 returned byte-identical to the baseline. `tun
uninstall` plus `pkexec rmdir` removed the helper units/files/tmpfiles/socket,
the link and the now-empty `/etc/routelatch` and `/usr/libexec/routelatch`. The
live RouteLatch instance was untouched (new PIDs `2970371/2970384/2970399/2970416`
identical before and after; the old PIDs had restarted externally before any
host change). Limits: the menu actions were D-Bus events, not physical
pointer/panel clicks; no panel screenshot was taken in this run; one host and
one session; no public traffic was sent, so this is not end-to-end public
coverage. Wayland/GNOME, Login/autostart auto-enable and `arm64` runtime remain
unverified. Evidence: `spike/tun/H-TRAY-HOST.md` and
`spike/tun/evidence/h-tray-host-2026-11-27/`. This note changes no release ID or
asset.

Post-release CI note: the docs commit `bc7428e` failed in CI twice (attempts 1
and 2) in `internal/app` at `TestLaunchTrayUnavailable`
(`app.lock is still locked: resource temporarily unavailable`). `Launch` returns
on the supervisor `error` event, which `abortStartup` emits before
`closeStartupHandles` releases `app.lock`; the lock is released within
microseconds, not leaked. The test-only fix `902959f` waits for that observable
condition (`assertUnlockedEventually`, 10 ms polls, 5 s deadline, and a genuinely
held lock still fails); CI run `46069056473` on `902959f` is green. This is a
test-condition fix, not a product change, and it changes no release ID or asset.

## v1.1.0 — tray control surface (2026-11-26)

Tag `v1.1.0` is an annotated tag (tag object
`7abe9704f66cbcc78fe6340093e8a365324b9407`) on `main` commit
`532c1697da6140fdfd5258dc98da2c1f7927cc61` (`532c169`), pushed to both remotes.
The release adds the R15 tray control surface, the additive
`status.resume_requires_restart` field and the process-level restart lifecycle.
Routing, pool and fail-closed behaviour are unchanged.

`CI` push run `45796357850` on `532c169` was green before the tag push.
`Release` run `45800238447` (tag push) succeeded in every job (plan, build,
package, RPM, assemble and publish). The public GitHub Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.1.0> (release id
`459257636`, title `v1.1.0`, neither a draft nor a prerelease). It carries
exactly 17 assets: four `routelatch-v1.1.0-linux-<arch>.tar.gz` tarballs, four
`routelatch_1.1.0_<debarch>.deb` packages, four `routelatch-<rpmarch>.spec`
files, four `routelatch-1.1.0-1.<rpmarch>.rpm` binary RPMs and `SHA256SUMS`.
Its body starts "RouteLatch v1.1.0 — tray control surface" (the annotated tag
message). The release used the standing authorization recorded in `AGENTS.md`
and the implementation plan on 2026-11-26; no separate release request was
needed.

The release is bound to `532c169`. The later docs-only policy commit `271964d`
(current HEAD) failed in CI run `45797624302`: the `Test` step of the
"Build, vet and test" job failed while the local full suite was green; the
cause is not confirmed as a known flake.

Known limits carried from the R15-H acceptance record
(`spike/tray/evidence/r15h-acceptance-2026-11-26.md`): no screenshots in that
run; Wayland and GNOME were not tested; real desktop-proxy set/restore and the
autostart toggle were not run live; restore-and-quit/keep-and-quit, proposal
Accept/Recheck/Clear, pool remove/test and desktop set/restore were not clicked
live (unit/race coverage only); only the `amd64` artifact was executed, while
`arm64`, `riscv64` and `ppc64le` were cross-built and remain runtime-untested.

The sections below were originally a dated readiness snapshot (branch
`r8-release`, binary/version `110cce3`, based on `47ec19a`, with `main` then at
`c1e60ea`). Redaction rule used throughout: findings name the commit, path and
kind, never the matched value.

**No `v0.1.4` exists.** An annotated `v0.1.4` tag (tag object `8e224a7`) and its
public GitHub Release (id `453655267`, 15 of 17 assets uploaded) were created on
2026-11-21 for the documentation-and-evidence group-C batch (`1be8e9f`,
`79c0e53`) and withdrawn the same day at the project owner's request, because a
release that adds no user-facing value must not be published. The release was
deleted through the API (HTTP 204) and the tag was deleted locally and on both
remotes. `git tag -l v0.1.4` is empty, neither remote lists the tag, both `main`
heads point at `79c0e53`, and `v0.1.0`–`v0.1.3` are unchanged. That batch was
pushed only; **`v1.0.0` was the current release until `v1.0.1`, which
`v1.1.0` and then `v1.2.0` superseded.**

## v1.0.1 — first CI-built release (2026-11-25)

Tag `v1.0.1` is an annotated tag (tag object
`4462cc869110c0605eaa1a593fb8f82b05a04547`) on `main` commit
`d14da10d27e321e289e6bf5891142d76b71d649c` (`d14da10`). The old tag was deleted
locally and on both remotes after the earlier attempts, and this tag was created
on the fixed, CI-green commit and pushed. `git ls-remote` reports the same tag
object and peeled commit on forgejo and GitHub. The annotated message is the
released body.

`CI` push run `45517940277` on `d14da10` was green in all six jobs before the
tag push. `Release` run `45521099138` (tag push) succeeded in all five jobs; the
publish job `138895476159` created the draft, uploaded all 17 assets, verified
their name, size and digest by release id, and published. The public GitHub
Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.0.1> (release id
`457516096`, title `v1.0.1`, neither a draft nor a prerelease).

Verification through the public API without authentication: the release has
exactly 17 assets with the names `scripts/release-assets.sh` expects (four
`routelatch-v1.0.1-linux-<arch>.tar.gz`, four
`routelatch_1.0.1_<debarch>.deb`, four `routelatch-<rpmarch>.spec`, four
`routelatch-1.0.1-1.<rpmarch>.rpm` and `SHA256SUMS`) and no extras. For all 16
checksummed assets the API `sha256:` digest equals the line in the downloaded
`SHA256SUMS`; `sha256sum` of `SHA256SUMS` itself is
`3f683f7044c9bf2e4252b35235d4b105528115fa645f933a4eb87ed607dab7d8` (also its API
digest), and every API size is positive. The four specs, `SHA256SUMS` and the
arm64 `.deb` were downloaded completely and pass `sha256sum -c`; the larger
assets could not be fully downloaded through the available network path (the
release-asset host reset large transfers), so their byte-level check rests on
the CI `sha256sum -c`/digest gate and the API digest, not on a local full
download. The optional amd64 tarball binary check
(`bin/routelatch version`, `bin/sing-box version`) was skipped for the same
transfer limit. The release body equals the annotated tag message exactly (the
fixed notes path).

Limits carried from the attempt section: a failure between draft creation and id
resolution can leave an orphan draft for manual by-id cleanup; `check` assumes
`per_page=100` rather than following `Link`; the live failure-and-cleanup path
and `workflow_dispatch` remain unexercised; the binary RPMs use the runner's
`rpm` version; and the CI `Test` step showed intermittent failures earlier
(`45494443321`, `45496529871`), so the release gate used the green push run
`45517940277` rather than a retry. No local build or upload was used for this
release.

## v1.0.0 release (historical)

Tag `v1.0.0` is an annotated tag (tag object `e6515c47d47f28510b942d7e2fc7e662bc82cc3c`)
on `main` commit `782e243de01bb4753fc73ec0099553fb6b24c10b` (`782e243`). The
commit and tag were pushed to both `github` and `origin` (forgejo); both remotes
report the same tag object and peeled commit. The public GitHub Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v1.0.0> (release id
`456148592`); the repository is public and the release is neither a draft nor a
prerelease.

This is the D26 runtime release: plain `routelatch run` is the detached
app/tray, `run --headless` is the foreground engine, `autostart` is
default-instance-only, and `service install` is the opt-in systemd user unit.
The change is breaking relative to v0.1.3: the default `run` meaning changed and
packages no longer ship the old foreground unit, so the documented stop/remove
step for `/usr/lib/systemd/user/routelatch.service` is required before upgrade.
The `rlch` symlink remains.

The release publishes **17 unsigned assets**: four Linux tarballs, four `.deb`
files, four RPM specs, four binary RPMs (`routelatch-1.0.0-1.<arch>.rpm`) and
one `SHA256SUMS`. Evidence: the tarballs, `.deb` files and specs were built from
a clean `git archive 782e243` export in an isolated `DIST` with `VERSION=v1.0.0`,
`COMMIT=782e243`, `SOURCE_DATE_EPOCH=1700000000`, Go 1.27.4 and
`CGO_ENABLED=0`; `scripts/check-artifact.sh` passed for amd64 and
`scripts/check-package.sh` passed once over all four architectures. A second
packaging run produced a byte-identical `SHA256SUMS`
(`5b6964a1c4637ce861e25cea92ff2bb6d2eb991bb546809aa67044edf464aed7`; both
runs), and `sha256sum -c` passed 16/16. The pinned sing-box v1.14.4 archives
were re-verified against the digests pinned in `scripts/package.sh` before use;
`bin/sing-box` and `SINGBOX-INFO` are present only in amd64/arm64 packages.

The four binary RPMs were built from the v1.0.0 specs inside a disposable
`ubuntu:26.04` container with rpm 6.0.1 (nothing installed on the host, where
`rpmbuild`/`rpm` remain absent), using `rpmbuild --target <arch> -bb`. Each was
inspected for `Name=routelatch`, `Version=1.0.0`, `Release=1`, the expected
`Arch`, `License=Apache-2.0`, `Requires: ca-certificates`, `/usr/bin/routelatch`
and `/usr/bin/rlch`, no scriptlets/triggers and no systemd/autostart path. The
x86_64 RPM was installed with `rpm -i --nodeps` in the same container; its
`/usr/bin/routelatch version` reported `v1.0.0`/`782e243`, then it was removed.
Green GitHub Actions run `45293072576` on `782e243` (all six jobs, including
`rpm-packages`) is the CI gate. The upload had one operational retry: the amd64
tarball upload was cut off by a workstation restart; its partial `starter`
asset was deleted and the file was uploaded again. The final public API check
confirmed all 17 asset names, sizes and `sha256:` digests match the local files
exactly, with no extras, and that the annotated tag points at `782e243`.

Authoritative digests (also in the uploaded `SHA256SUMS`, whose own SHA-256 is
`5b6964a1c4637ce861e25cea92ff2bb6d2eb991bb546809aa67044edf464aed7`):

```
1fcb6c3d55be77662bb7ed32c5c1dd4341fc762cc7f1943e1f040edd363cd1ed  routelatch-1.0.0-1.aarch64.rpm
2026252dc1a1d838dece6fa677a8af32362abd5d7ba0d539cec66c37b8d7a9a2  routelatch-1.0.0-1.ppc64le.rpm
1d93076379df76c539e3c84bb85dc1cccdbe20b59f63ea49444d79f8c6c7d578  routelatch-1.0.0-1.riscv64.rpm
59f6aae7e8ca7f5407fc13693f5af3316656a39d2b5102fea86921cf9ceab6aa  routelatch-1.0.0-1.x86_64.rpm
24683e339d23346b9130c25f54ca22c1dd272d9309500bb86c99e8aff6f35f2f  routelatch-aarch64.spec
914a718919a0317881a0c7ee33cae78b3619663060917939906ddb3437bb455b  routelatch-ppc64le.spec
7a669aadfce4772aeea655ca8237ae4b05ecb33799b1bc4d9f93cd08b8da1dc6  routelatch-riscv64.spec
fc99e117cb2ed853a9292d052c408e69811d549aaeb74817ca308ba12d201e2e  routelatch-v1.0.0-linux-amd64.tar.gz
8c941d9834b148d47cc6462115c995ea4860125288a961f76a8761b84b2e11ec  routelatch-v1.0.0-linux-arm64.tar.gz
76f83b3516f0a7428558e395d610821a4b7d20a8948dd8aed47bbc97c6044620  routelatch-v1.0.0-linux-ppc64le.tar.gz
a88f1e4ec51004a6e9edbe5a240e9de5e7a4827833899e70fe68547b6bd341e7  routelatch-v1.0.0-linux-riscv64.tar.gz
a36e9b499e70ccae378d149a50d13057cb7bb136d4724710a0cd00cd96a9f6a8  routelatch-x86_64.spec
5fd9e9edc315ac765d72f2f2e5819bdf63f4a518f906b04270244fdccf66d614  routelatch_1.0.0_amd64.deb
a4142d6c40bd28af84524b9a51fad9674989e439a9765b1d0dbc80fc5bd5c51b  routelatch_1.0.0_arm64.deb
b416e4d3dbe11a15681736b84cd911712676eebb023f24270884ed279e8e3eb3  routelatch_1.0.0_ppc64el.deb
016ab50e670962468a655d0075a0814f719fb171e077a5922c09159a1f158f8f  routelatch_1.0.0_riscv64.deb
```

Limits: `amd64` is runtime-exercised; `arm64` is cross-built and
runtime-untested; `riscv64` and `ppc64le` are cross-build-only. Real
`service install`/uninstall/rollback/linger, the stale `/usr/lib` unit upgrade,
a tray Quit click, GNOME/SSH, pidfd `ENOSYS`/`EPERM`, non-amd64 runtime and the
default+`--data-dir` coexistence cell remain unverified. The sidecar is pinned
only for amd64/arm64. No clean-machine install, GPG signature or package
repository is claimed.

## CI release pipeline (R14 unit a, 2026-11-24)

`.github/workflows/release.yml` implements D27. An annotated `v*` tag push is
the production trigger; the dry-run path is a push to the permanent
`release-dryrun` branch. The workflow is now on the default branch (`main`), so
the `workflow_dispatch` input (`publish=false`) is available; it has not been
invoked, and the branch trigger is the path actually exercised.

Gates before any build: the ref must be an annotated `v*` tag, the tag must point
at the pushed commit, its message must be non-empty, the commit must be an
ancestor of `main`, and the `CI` workflow must have a successful push run on
`main` for that exact commit. `github.sha` is a commit on both branch and tag
pushes; the plan still peels it once, defensively, and uses that commit for the
tag comparison, the on-main check, the CI query and the `commit` output. Because
`actions/checkout` fetches a tag event's ref as `+<commit>:refs/tags/<tag>` — a
lightweight ref even when the pushed tag is annotated — the plan force-fetches
`+refs/tags/<tag>:refs/tags/<tag>` from `origin` before the annotated check, then
requires `git cat-file -t` on that ref to be `tag`, reads the message from that
exact object, peels it, and fails closed if the fetch or any check fails. The
workflow reads that CI conclusion instead of re-running the test suite; the build
and verification jobs below repeat the package, artifact and RPM checks. The
gates are not weakened for a dry run — they are not applicable to a branch run,
which never publishes.

Every build uses `VERSION` (the tag name, or `v0.0.0-dryrun` for a dry run),
`COMMIT`, `CGO_ENABLED=0` and `SOURCE_DATE_EPOCH=1700000000`. The package job runs
`scripts/build.sh`, `scripts/check-artifact.sh`, downloads the official sing-box
v1.14.4 amd64/arm64 archives and verifies them against the digests pinned in
`scripts/package.sh`, runs `scripts/package.sh` twice and requires identical
`SHA256SUMS`, runs `sha256sum -c` in `dist` and `dist/packages`, and runs
`RELEASE_BUILD=1 scripts/check-package.sh` (which also rejects a release package
whose `PACKAGE-NOTES` still says "local build"). The RPM job builds the four
binary RPMs from the generated specs and inspects name/version/release/arch/
license/`Requires`, the exact payload (with `sing-box` and `SINGBOX-INFO` on
amd64/arm64), the `rlch` symlink and the absence of scriptlets or units.
`scripts/release-assets.sh` joins the 12 package files and four RPMs, extends
`SHA256SUMS` to all 16 files and verifies the exact 17-file set.

The publish job is the only job with `contents: write`; it runs only for a tag
ref whose plan says `publish=true`. It re-verifies the assets, force-fetches the
real annotated tag object, and reads the release notes from that object rather
than from the checkout's lightweight tag ref. It then refuses if the tag already
carries a public release **or** any draft (the release listing, which includes
drafts), naming the existing release id and telling the operator to resolve a
leftover draft by hand; it never adopts or deletes a release it did not create.
Only after that guard passes does it create a **draft** and resolve its numeric
release id from the authenticated listing, because GitHub's
`GET /releases/tags/{tag}` answers 404 for a draft. It uploads all 17 assets,
polls `GET /releases/{id}` (bounded) until the release is this tag's draft and
every asset reports a size and `sha256:` digest, compares every uploaded name,
size and digest with the built files, and publishes the draft. A failure after
the draft id is resolved deletes that draft id only: a `draft-created` step
output gates the cleanup, and the cleanup re-reads the id and requires
`.draft == true` and the expected `.tag_name` immediately before deleting by id.
A guard error or an unreadable API state therefore cannot reach a delete. A
failure between `gh release create` and id resolution has no id to delete, so
that narrow window still leaves the draft for a manual by-id cleanup (the guard
then refuses a retry until it is gone).

Evidence:

- Green dry-run `45397329232` on commit `57e162c` (`release-dryrun`): the plan,
  package, RPM and assemble jobs succeeded, the publish job was skipped, and the
  releases API listed only the five existing releases before and after; no
  public release appeared. The unauthenticated releases listing cannot show
  drafts, so this run does not evidence the absence of a draft.
- Controlled failure `45399453678` on commit `37208c8`: a temporary step
  corrupted one built tarball before `check-package.sh`; the checker failed the
  job, the RPM/assemble/publish jobs were skipped, and the releases API again
  listed only the five existing releases, with no public release (same listing
  limitation for drafts).
- Final green dry-run of the first round `45400769014` on commit `2cdf05f` — the
  committed workflow without the injection, plus a step that lists the 17 names
  and 16 hashes: the same four jobs succeeded, publish was skipped, and no
  public release appeared. The workflow blob at that commit is
  `6be8e479777c78578dd1ec9687ae00d8698acffa`; a later documentation-only commit
  (`6b18145`, green run `45404439737`) ran the same blob.
- Green dry-run `45422318159` on commit `952276e` (guard/cleanup fix): the plan,
  package, RPM and assemble jobs succeeded — including the second packaging run
  with an identical `SHA256SUMS`, `sha256sum -c` in both directories, the four
  inspected RPMs and `scripts/release-assets.sh verify` over exactly the
  17-asset set. Publish was skipped and the releases/tags API still listed only
  the five existing releases and five tags. The workflow blob is
  `e723d83a83a9e86bf3c5c0d3e1ae7abf5fffd2c3`.
- Executable-bit fix `2c8fa1c` (mode `100644` → `100755` on
  `scripts/release-verify-upload.sh`, blob `79cd521` unchanged): Release
  `45427473470` and CI `45427473102` were green on that commit; publish was
  skipped and the workflow blob stayed
  `e723d83a83a9e86bf3c5c0d3e1ae7abf5fffd2c3`.
- Final green dry-run `45463989732` on commit `02e3226` (the
  verification-failure message now names missing or extra assets;
  `scripts/release-verify-upload.sh` blob `105ad6e`): the plan, package, RPM and
  assemble jobs succeeded over exactly the 17-asset set, publish was skipped,
  and CI `45463989826` was green. The workflow blob is still
  `e723d83a83a9e86bf3c5c0d3e1ae7abf5fffd2c3`, so every run since the
  guard/cleanup fix has exercised the same workflow; the commits after
  `02e3226` are documentation-only and change no workflow or script content.

The dry-runs proved: all 12 package artifacts and four RPMs were built and
inspected; `check-artifact.sh` and `check-package.sh` passed; the second
packaging run produced the same `SHA256SUMS`; `sha256sum -c` passed; both pinned
sing-box archive digests matched; and the exact 17-file set passed
`scripts/release-assets.sh verify`. The logs API needs repository
authentication, so this evidence is the public jobs API (job and step names with
their conclusions) plus the public releases API for the absence of a release.
`scripts/release-assets.sh` was also exercised locally on a synthetic
package/RPM set; its extra-file and corrupted-checksum negative cases failed as
intended.

Limits: the publish job has now run end to end on the `v1.0.1` tag: it created
the draft, uploaded all 17 assets, verified them by numeric id and published the
release (run `45521099138`; see "v1.0.1 — first CI-built release (2026-11-25)").
The failure paths were exercised only with stubbed `curl`/`gh` and a disposable
local git remote (see "Third v1.0.1 attempt"), not against the live API: a live
failure-and-cleanup cycle, the API's transient null `.digest` behaviour and a
live draft delete remain untested. Two known limits are accepted: a failure
between `gh release create` and resolving the draft id leaves a draft that needs
a manual by-id cleanup (and the guard refuses the next attempt until it is
gone); and `release-guard.sh check` stops at the first page shorter than 100,
which assumes the API honours `per_page=100` rather than following the `Link`
header (the create step uses `gh api --paginate`, which does). `workflow_dispatch`
has not been invoked: before merge it required the workflow file on the default
branch, and after merge it still requires an authenticated dispatch that this
session did not perform. A dry run does not exercise the CI-green or on-main
gates, which apply only to tags. The binary RPMs are built with the runner's
unpinned `rpm` package, so only the tarballs, `.deb` files and specs are
deterministic for the same inputs; the run records the RPM tool versions and
`SHA256SUMS` is the binding record of the published RPMs. The `release-dryrun`
branch trigger is permanent, so a push to that branch normally costs a full
build without publishing. A docs-only push whose head commit message carries
`[skip ci]` is skipped: the documentation commit `e85b9b7` produced no workflow
run, while the earlier documentation commit `f99aa71` without the marker
triggered Release
`45425595274` and CI `45425595160`.

## v1.0.1 attempts (2026-11-25): gate, draft and notes fixes

The first two attempts stopped in the plan gate before any build and published
nothing.

**Attempt 1.** The start commit `fb969fb` ("docs(plan): start first CI release
v1.0.1", no `[skip ci]`) was pushed to both remotes. GitHub Actions CI run
`45490941645` (`push`, `main`, `fb969fb`) completed green with all six jobs.
Annotated tag `v1.0.1` (tag object
`da6307e4d28fd0d09bbafae0888506c6858ea691`, tagger Mahdi Hosseinpour) was created
on `fb969fb` (peeled commit `fb969fb767f60e1894e7071ba808c5dd0ac87901`) and
pushed to both remotes. Release run `45492100825` failed in its first job, "Check
the release gates and resolve the version" (job `138792821952`), about six
seconds after it started. The package, RPM, assemble and publish jobs were all
skipped, no release or draft was created, and the public releases API then listed
`v1.0.0` (id `456148592`) as the newest release.

**Attempt 2.** After the first gate change (`4f282a4`), commit `5ebbf57` was
pushed to record the next CI retry after the flaky `Test` failures described
below. Tag `v1.0.1` was recreated (tag object
`3b9a86204fc2616897a8f40bdc96a36e35aee702`) on `5ebbf57` and pushed. Release run
`45502745805` failed in the same plan job (`138829983146`) with the authenticated
log line `release gate FAILED: tag v1.0.1 is not annotated` and `SHA:
5ebbf57...` (the commit). No release or draft was created; the public releases
then ended at `v1.0.0`.

**Cause (both attempts).** `actions/checkout@v4` with `fetch-depth: 0` first
fetches all branches and tags, then checks whether the tag ref resolves to
`github.sha`. `git rev-parse refs/tags/v1.0.1` returns the tag object for an
annotated tag, which differs from the commit, so checkout fetches again with the
targeted refspec `+<commit>:refs/tags/v1.0.1`. Git stores that as a lightweight
ref pointing at the commit; the `[tag update] ... -> v1.0.1` line in the log is
that forced update. `git cat-file -t refs/tags/v1.0.1` then returns `commit`, so
the annotated gate failed even though the pushed tag was annotated. The checkout
source states the behaviour: `getRefSpec` for a `refs/tags/*` ref with a commit
returns `+${commit}:${ref}` (actions/checkout v4.2.2, `src/ref-helper.ts`). The
`release-dryrun` branch path never runs the tag gate, which is why no dry-run
caught it.

The earlier diagnosis was wrong. This document previously said `github.sha` is
the tag object and that the line-78 `^{commit}`-versus-`$SHA` comparison failed;
the public check-run annotation named the step, not the failing comparison, and
it was read as the comparison. Attempt 2's authenticated log shows the real
error, and attempt 1's real failure was the same annotated check. The change in
`4f282a4` (peel `$SHA` once, use the commit everywhere) is harmless and remains
as a defensive guard, but it did not address the cause: `$SHA` is already the
commit on a tag push. The earlier local harness that "reproduced" the failure by
setting `$SHA` to the tag object tested a shape GitHub does not produce.

The failed first two attempts left the tag in place as evidence; its message
claimed a publication that did not happen, so the tag was later deleted and
recreated before the successful attempt (that fix did not create, delete or move
any tag). No release was edited or deleted, and nothing was built or uploaded
outside CI.

### Gate fix (2026-11-25)

In the tag branch of the plan gate, `.github/workflows/release.yml` now restores
the real tag object before any tag check:

```
git fetch --force --quiet origin "+refs/tags/$tag:refs/tags/$tag" ||
  fail "could not fetch tag $tag from origin"
```

It then requires `git cat-file -t refs/tags/$tag` to be `tag` — the failure names
the actual type — reads the message from that exact ref with `git for-each-ref
--format='%(contents)'`, peels the object to its commit, and compares that commit
with the defensively peeled `$SHA`. The peeled commit is still used for the
on-main check, the CI `head_sha` query, the `commit` output and `COMMIT`. The
`$SHA` peel, the `v*` pattern, the annotated and non-empty checks, the
tag↔commit check, the on-main and CI-green requirements, the dry-run and
`workflow_dispatch` behaviour, and every permission are unchanged; a failed
fetch, a missing ref or a non-tag ref now has its own fail-closed message. No
build or publish step changed, and the workflow was not restructured.

Local verification (2026-11-25, disposable `/tmp/opencode/rl-gate2`): the plan
`run:` block is extracted from the workflow with PyYAML and run against a bare
remote plus a clone in which `refs/tags/v1.0.1` is lightweight, the checkout
shape; `curl` is stubbed and its URL recorded. 14/14 cases behaved as required:

- annotated remote tag with the lightweight local ref: passed, restored the local
  ref to a tag object, produced `version=v1.0.1`, `publish=true`, `tag=v1.0.1`
  and the peeled commit, and queried CI with `head_sha=<peeled commit>`;
- the same case under the pre-fix gate failed with `release gate FAILED: tag
  v1.0.1 is not annotated`, reproducing the reported message; the same setup
  with an annotated local ref passed the old gate, which isolates the ref shape
  as the cause;
- a direct checkout simulation (all-history fetch, then `git fetch --no-tags
  origin +<commit>:refs/tags/v1.0.1`, then the gate's force-fetch) showed the ref
  type go `tag` → `commit` → `tag` with the correct peeled commit;
- rejected: lightweight remote tag (`is not annotated (refs/tags/v1.0.1 is a
  commit)`), empty message, whitespace-only message, tag moved to another commit
  (message names the tag object and both commits), tag commit off main, and no
  successful CI push run;
- a missing remote tag reported `could not fetch tag v1.0.1 from origin` and did
  not pass as annotated; a missing local tag ref was recreated by the explicit
  fetch and passed; `$SHA` set to a tag object still peeled to the commit;
- a non-`v*` tag was rejected; the dry-run branch produced
  `v0.0.0-dryrun`/`publish=false` with no CI query; `workflow_dispatch` on a
  branch with `publish=true` was rejected; on the tag with `publish=false`, the
  tag gates ran and publish stayed `false`.

`bash -n` on the extracted block and `yaml.safe_load` on the workflow passed.
This is local evidence only: no tag push has run the new gate at the time of that
test, and `v1.0.1` remained unpublished.

### CI Test retries and next step

The first CI run on the earlier gate change (`45494443321`, commit `4f282a4`)
passed five of six jobs but failed the `Test` step of "Build, vet and test"; the
step log needs repository authentication and is not available here. The diff from
the last green commit (`fb969fb`, CI `45490941645`) contains no Go files — only
the workflow and documents — so the failure is not attributable to that change.
The full suite passed locally on 2026-11-25 with the pinned Go 1.27.4
(`CGO_ENABLED=0 GOPROXY=off go test -count=1 ./...`: all 22 packages, including
`internal/acceptance` in 118s). Follow-up run `45496529871` (commit `0131688`)
failed the same `Test` step while the other five jobs stayed green, and a further
retry was recorded at `5ebbf57`; attempt 2's failure happened earlier, in the
annotated gate, so the CI-green gate was not evaluated. That gate still requires a
green push run on the eventual tag commit.

State after the gate fix (historical): tag `v1.0.1` (object `cce34dcb`) pointed
at `4121481` and had to be recreated on the fixed, CI-green commit after the
workflow fix was reviewed and merged; no public release existed and the public
releases ended at `v1.0.0`. Attempt 3 did create a draft, which the old cleanup
could not see and delete; see "Third v1.0.1 attempt" for its id and resolution.
The final tag was later recreated as object `4462cc86` on `d14da10` and released;
see "v1.0.1 — first CI-built release (2026-11-25)". `workflow_dispatch` has not
been invoked (it still needs an authenticated dispatch that this session did not
perform; the branch-triggered dry run is the path actually exercised). Residual
risk: the gates trust the remote tag at run time, so someone with write access who
moves the tag to another on-main, CI-green commit between the tag push and the
fetch would release that re-pointed tag; the tag↔commit check still binds the
release to the commit the tag names. A dry run exercises neither the tag gates nor
the publish job.

### Third v1.0.1 attempt (2026-11-25): draft created, then two blind spots

Commit `4121481` (the gate fix) was pushed and its CI push run was green — the
plan gate requires that — so tag `v1.0.1` was recreated (tag object
`cce34dcb02cf354f2574d42a02c10bb2d9020b85`) on `4121481` and pushed. Release run
`45510002182` passed the plan, package, RPM and assemble jobs; its publish job
`138857993885` created the draft, uploaded all 17 assets, then failed in the step
"Verify name, size and digest of every uploaded asset". Nothing was published.

**Cause 1 — drafts have no tag endpoint.** `scripts/release-verify-upload.sh`
polled `GET /repos/{repo}/releases/tags/v1.0.1`. GitHub documents that this
endpoint returns a release by tag name; for a **draft** it answers 404 (the draft
is not addressable by tag). The verification therefore failed on its first
request, far below its 12×5 s poll budget, even though the release and all 17
assets existed. The cleanup step (`delete-draft`) then made the same lookup, saw
404 and reported "nothing to delete", so the draft was left behind. This
corrects the earlier statement that no draft existed: attempt 3 left one, but
unauthenticated checks cannot see it. The project owner identified the leftover
draft as id `457460945` and deleted it with explicit authorization on
2026-11-25, outside this change (which neither inspects nor deletes it). An
authenticated listing then showed no `v1.0.1` release or draft before the tag
was recreated.

**Cause 2 — notes came from the commit.** The publish job read the release notes
from its own checkout with `git tag -l --format='%(contents)' "$TAG"`. As in the
plan gate (see above), `actions/checkout` stores a tag-push ref as a lightweight
ref pointing at the commit, so `%(contents)` returned the **commit** message. The
draft's body was therefore the commit message, not the annotated tag message
(observed on the leftover draft). The plan gate had validated the annotated
message, but the publish job re-read the wrong ref.

**Fix.** The create, verification and cleanup steps now address the draft by its
numeric release id; the upload and publish steps still take the tag
(`gh release upload`/`gh release edit`) and rely on gh's own resolution of the
draft by tag name:

- the create step lists releases with `gh api --paginate --slurp` (the
  authenticated listing includes drafts), retries a transient listing failure a
  bounded five times, requires exactly one draft with this `tag_name`, emits its
  `id`, and only then emits `created=true`; failure to resolve the id fails
  closed, and a draft left in that narrow window needs a manual by-id cleanup;
- `release-verify-upload.sh` takes `RELEASE_ID`, polls
  `GET /releases/{id}`, and requires `.tag_name == $TAG`, `.draft == true`, the
  exact 17-asset set, a size and a `sha256:` digest for every asset; 404/5xx and
  transport failures are retried inside the bounded budget and anything else
  fails closed. No tag-endpoint lookup remains;
- `release-guard.sh check` reads every page of `GET /releases` (drafts included)
  and refuses when any release carries the tag, naming its id and draft/public
  state; a listing error, non-array page or unreadable JSON fails closed. A
  leftover draft from an earlier run is now refused instead of missed;
- `release-guard.sh delete-draft` takes `RELEASE_ID`, re-reads
  `GET /releases/{id}`, requires `.draft == true` and `.tag_name == $TAG`, and
  only then issues `DELETE /releases/{id}` (204 expected). A public release,
  another tag, a 404 or any API error leaves it untouched; deletion by tag name
  is gone;
- the publish job's notes step force-fetches
  `+refs/tags/$TAG:refs/tags/$TAG`, requires `git cat-file -t` to be `tag`, reads
  `%(contents)` from that object, keeps the non-empty check, and logs the tag
  object the notes came from. The release is created from the same tag name and
  the plan job validated the same annotated message; a tag moved between plan and
  publish remains the pre-existing residual risk noted above.

No trigger, permission, plan gate or publish gate changed.

**Tests (2026-11-25, disposable `/tmp/opencode/rl-draft-id`).** A stubbed
`curl`/`gh` mimics the API: the tag endpoint 404s for a draft, the listing returns
it (including a second page after 100 releases), and deletes are allowed only by
id. 31/31 checks passed:

- verification by id passes with 17 matching assets and fails on a missing asset,
  an extra asset, a digest mismatch, a null digest after polling, a wrong tag, a
  public release, persistent 5xx, and retries a one-off 404 before passing;
- `check` refuses a draft found via the listing, refuses a public release, passes
  when the tag has no release, finds a draft on page 2, and fails closed on a 500;
- `delete-draft` requires an id and deletes only that draft; a public release, an
  unknown id, a 500 and a different tag are left untouched;
- the old scripts reproduce the incident: with a draft plus a 404 tag endpoint,
  old verification fails with "cannot read the draft release", old `check` wrongly
  says "no release exists", and old cleanup finds "nothing to delete";
- the create step emits `id=4242` and `created=true`, retries a transient
  listing failure, and fails closed without them when the listing cannot confirm
  the draft;
- against a local bare remote and a clone whose tag ref is lightweight (the
  checkout shape), the old notes step writes the commit message, the new one
  writes the annotated tag message from the tag object, an empty tag message and a
  lightweight remote tag are rejected.

`sh -n` on both scripts, `bash -n` on every extracted step, and
`yaml.safe_load` on the workflow passed. These are local, stubbed checks: the
real API's transient digest behaviour, a live listing page and a live draft
delete remain untested.

**Next step (historical).** The leftover draft was confirmed gone through an
authenticated listing, this fix was reviewed and merged, green CI ran on the new
tip, the annotated tag was recreated on that commit, and the release ran. The
result is recorded in "v1.0.1 — first CI-built release (2026-11-25)".

## v0.1.3 release (historical)

Tag `v0.1.3` is an annotated tag (tag object `6f226688c8e48ecbc7570383b6e86df259b7b58c`) on
`main` commit `a32b033daca0ed2e964ad4870f5511ff0bc0a2c7` (`a32b033`). The
commit and tag were pushed to both `github` and `origin` (forgejo); both remotes
report the same tag object and the same peeled commit. The public GitHub Release
is <https://github.com/m-hosseinpour/routelatch/releases/tag/v0.1.3>; the
repository is public and the release is neither a draft nor a prerelease. This
patch rejects a `hysteria2` exit that sets `obfs: gecko` without an
`obfs-password`, and derives stored records in that shape to
`unsupported`/`missing_obfs_password` instead of handing them to the pool or the
sidecar runtime. It adds no user-facing capability and changes no public
contract or stored-state format. The cycle also added gated acceptance cells for
long-duration transport reuse, hysteria2 obfs (including the negative cases),
corrupt state under a temporary `systemd --user` unit, the shipped-sidecar proof
against the published v0.1.2 tarball, and amd64 RPM payload execution.

The release publishes **17 unsigned assets** in the same layout as v0.1.1 and
v0.1.2: four Linux tarballs, four `.deb` files, four RPM specs, four binary RPMs
(`routelatch-0.1.3-1.<arch>.rpm`) and one `SHA256SUMS`.

Evidence: the tarballs, `.deb` files and specs were built from a clean
`git archive a32b033` export in an isolated `DIST` with `VERSION=v0.1.3`,
`COMMIT=a32b033`, `SOURCE_DATE_EPOCH=1700000000`, Go 1.27.4 and
`CGO_ENABLED=0`; `scripts/check-artifact.sh` passed for amd64 and
`scripts/check-package.sh` passed once over all four architectures. A second
packaging run produced a byte-identical `SHA256SUMS`
(`7658f5a07be21fc2bcbe27b5c24eb58e6b273900c4c75197a298cfb74e314588`; both
runs), and `sha256sum -c` passed for `dist/SHA256SUMS` and
`dist/packages/SHA256SUMS`. A separate packaging run without the sidecar inputs
also passed `scripts/check-package.sh`, and the shipped tarballs carry
`bin/sing-box` plus `SINGBOX-INFO` only on amd64/arm64. The pinned sing-box
v1.14.4 archives were verified against the digests pinned in
`scripts/package.sh` (amd64 `699a1b51…c24968`, arm64 `436441f7…3ec26`), and each
archive was extracted and compared byte for byte with the supplied binary
before use. The four binary RPMs were built from the v0.1.3 specs inside a
disposable `ubuntu:26.04` container with rpm 6.0.1 (nothing installed on the
host, where `rpmbuild`/`rpm` remain absent), using `rpmbuild --target <arch>
-bb`. Each was inspected for `Name`, `Version=0.1.3`, `Release=1`, the expected
`Arch`, `License=Apache-2.0`, `Requires: ca-certificates`, the exact file list
(14 files with the sidecar on x86_64/aarch64, 13 without it on
riscv64/ppc64le), no scriptlets, no triggers and no `/etc/systemd` entry; the
x86_64 RPM was installed with `rpm -i --nodeps` in the same container and its
`/usr/bin/routelatch version` reported `v0.1.3`/`a32b033`, with
`/usr/bin/sing-box version` reporting 1.14.4/`c005f353`, before removal. Green
GitHub Actions run `44883729124` on `a32b033` (all six jobs, including
`rpm-packages`) is the CI gate; its own artifacts carry the CI-only `0.0.0.ci`
stamp and were not shipped.

Three operational pitfalls were hit and corrected without weakening a gate. The
direct `go.dev` toolchain download from this network returned an HTML 404 page
instead of the archive, so Go 1.27.4 came from the aliyun mirror and its
SHA-256 matched the digest published at `go.dev/dl` (`7226736c…b24840`). A
first `rpmbuild` invocation pointed `_topdir` at `/work/rpmbuild` while the
disposable container mounts this directory at `/work`, which made `%setup`
report the existing source as missing; it was corrected to the mount root, and
no RPM from the failed invocation was used. The first asset upload attempt was
rejected with HTTP 422 because curl defaulted to
`Content-Type: application/x-www-form-urlencoded`; it created no assets. A
single proxied upload stream sustained only about 40 KB/s, so the remaining
assets were uploaded over direct connections four at a time; one 31.9 MB RPM
returned HTTP 408 ("Upload body timed out due to inactivity") and succeeded on
its second attempt, and a failed attempt left no asset behind.

The final public API check confirmed all 17 asset names, sizes and `sha256:`
digests match the local files exactly, with no extras, and that the annotated
tag points at `a32b033`.

Authoritative digests (also in the uploaded `SHA256SUMS`, whose own SHA-256 is
`936da687019ce3339fbb518d5a7e43e8c7b16810d7c06340d17619118d351df8`):

```
e75785a12553b79e7c5efb79c4c58afdbdbbc66c1a538520ab33a720d4ed5e86  routelatch-0.1.3-1.aarch64.rpm
901072a4353e9c2c0788efcaa65ab710951f0ab83f1cfcaaff73d4508199b34d  routelatch-0.1.3-1.ppc64le.rpm
fb26c4a34e7e8b4b0f335110cdb2d8182c48c20d6b17c7bd77db02fe1db16f39  routelatch-0.1.3-1.riscv64.rpm
29fd4487ab2563e43a53aa74b0875eaf0c550b8d6469ea57f999e12d1d09456c  routelatch-0.1.3-1.x86_64.rpm
58511d9357442d0e5fe8631a2a20b6f088d6ff04574e128f1d3b8b65543feb9f  routelatch-aarch64.spec
1d3cf6d905d78ae0ec4b56f91ed36d0b728aaa0ed546e249f92bf4288670c717  routelatch-ppc64le.spec
519c42e3fc5632cb7a232a1ba6f4bdda633bfd9af29a7a3550db3df02db3e3f8  routelatch-riscv64.spec
ba493b8d1279b0591b624042446e8128dcc5832759e3c2ad1abace404ebd3b83  routelatch-v0.1.3-linux-amd64.tar.gz
a67e41f9939fbadd7aeed8e86d1451d1a1bcab9d44ae0ded7188b706f7739189  routelatch-v0.1.3-linux-arm64.tar.gz
8cf955b6812fe990482492440002e5859c31b432d216df2868b6489800f98bca  routelatch-v0.1.3-linux-ppc64le.tar.gz
ffbe0015e1646a8ea36bcfaaf822b091599be147b9c7db4060c38f87d7ea8d7e  routelatch-v0.1.3-linux-riscv64.tar.gz
831fbf8b54c7f4eaf272c820bc44946ff6cc3e3af9d2900827b398a71a4376c8  routelatch-x86_64.spec
3bfee2b4942df60c35573723a7c3677ccc0bca10e28762dc98121ab9b6532196  routelatch_0.1.3_amd64.deb
e11787f25f5235b169d25d3ec85d87430b2040046e398d2a7eb78b7dcd9717ce  routelatch_0.1.3_arm64.deb
df9497c91df59515de3b7bb38817d2c8c3ef2a966c20925ae4c7ec7a0eac832f  routelatch_0.1.3_ppc64el.deb
e7c16ce5a713e4aa4ed37c42db55951bb4cdcb864b5c6b5e0d13b057ea331a68  routelatch_0.1.3_riscv64.deb
```

Limits: `amd64` is runtime-exercised; `arm64` is cross-built and
runtime-untested; `riscv64` and `ppc64le` are cross-build-only and
runtime-untested. No GNOME session was proven. Real-scale pool and public-exit
proofs remain deferred to the later group-C batch. The sidecar is pinned only
for amd64/arm64. No clean-machine install, GPG signature or package repository
is claimed.

## v0.1.2 release (historical)

Tag `v0.1.2` is an annotated tag (tag object `3d1c181a9d163f90f3074a7a32bb876fa630e4a4`) on
`main` commit `88d04b1a17058cd3680c9f7d3666662dc48a00d2` (`88d04b1`). The commit and
tag were pushed to both `github` and `origin` (forgejo). The public GitHub Release
is <https://github.com/m-hosseinpour/routelatch/releases/tag/v0.1.2>; the repository
is public and the release is neither a draft nor a prerelease. This patch fixes
`desktop proxy set` after a manual desktop-proxy edit: it re-applies, records only
the user-edited keys as new restore points, and leaves untouched keys with their
original values so `desktop proxy restore` still undoes the whole proxy.

The release publishes **17 unsigned assets** in the same layout as v0.1.1: four
Linux tarballs, four `.deb` files, four RPM specs, four binary RPMs
(`routelatch-0.1.2-1.<arch>.rpm`) and one `SHA256SUMS`.

Evidence: the tarballs, `.deb` files and specs were built in an isolated `DIST`
with `VERSION=v0.1.2`, `COMMIT=88d04b1`, `SOURCE_DATE_EPOCH=1700000000`,
Go 1.27.4 and `CGO_ENABLED=0`; `scripts/check-artifact.sh` and
`scripts/check-package.sh` passed, a second packaging run produced a byte-identical
`SHA256SUMS`, and `sha256sum -c` passed. The pinned sing-box v1.14.4 sidecar was
verified against the official archive digests and is included only for
amd64/arm64. The four binary RPMs were built from the v0.1.2 specs with an
**extracted, not installed** rpm 6.0.1 toolchain under `/tmp/opencode` and
inspected for `Name`, `Version=0.1.2`, `Release=1`, `Arch`, `License=Apache-2.0`,
`Requires: ca-certificates`, the exact file list and the absence of scriptlets.
Green GitHub Actions run `44736109624` on `88d04b1` (all six jobs, including
`rpm-packages`) is the CI gate; its own artifacts carry the CI-only `0.0.0.ci`
stamp and were not shipped. The first asset upload via Python's `urllib` timed out
before any asset was stored; the release was kept and all 17 assets were then
uploaded with streaming `curl` (the failed attempt created no partial asset set).
The final public API check confirmed all 17 asset names, sizes and `sha256:`
digests match the local files exactly, with no extras, and that the annotated tag
points at `88d04b1`.

Authoritative digests (also in the uploaded `SHA256SUMS`, whose own SHA-256 is
`83b51b5b4f4b4d963b259de26c292963fb22276237df32908bc16ab1ea503bf2`):

```
fedcfbe29e66366603f1548aa03234a3dc7797465429db1d8d8c45366cab44c6  routelatch-0.1.2-1.aarch64.rpm
b10d9075d462ffcf4092998869532dfeafb07c600c1628025c1f3b458e706ca8  routelatch-0.1.2-1.ppc64le.rpm
b9d9af54080f45bbed0caf38e08e5379bd680a0b30590d6e04a30205ef6daeb2  routelatch-0.1.2-1.riscv64.rpm
5ed731097096a91a8dddd5fcf831cdf94061f6efb2e4d864ebf4115bb47756a1  routelatch-0.1.2-1.x86_64.rpm
9d1ffeeedfb585752a06f5acadeb3e3d3dc78224379cda0cc6211d78f7384899  routelatch-aarch64.spec
c3cdc123c135085e4e80c32df6d1436c18bca248fe93621f264ab84b0a343d92  routelatch-ppc64le.spec
cb9fcb93af83aaa6d8f1a9f20939c8cf53e67b65dde930f60b81f11115bef380  routelatch-riscv64.spec
fd6158bb7bb8973a9350e8419f6826066c276673c539e28ad7388d24ecb5de6e  routelatch-v0.1.2-linux-amd64.tar.gz
e14119d5f69728ac8a89a2a0360bc89b3e71f5b570eb9d4c4842326379ffebb0  routelatch-v0.1.2-linux-arm64.tar.gz
40799f0a09118cc3e3b534dd82c43a2a3e73441b58558d3e965b750eaca5e108  routelatch-v0.1.2-linux-ppc64le.tar.gz
5cbd780ccc5454288bec4c94f22e4a2ae6feeb4f049a4ae6eb066b7885630bb7  routelatch-v0.1.2-linux-riscv64.tar.gz
79196d11b063f9a1c671aec8881eb378a430243549c4d589f55015e6fa5ae7a7  routelatch-x86_64.spec
aa5f7d16020fdf0de852d879d6dfdcdebca6c436f97e0216a4e2c9e5c1fa7b15  routelatch_0.1.2_amd64.deb
df524e16b3c2e1206681681dc977617686e02c72ff32b192991838e71ace4f1b  routelatch_0.1.2_arm64.deb
9217ec9f5ec5948598aee2a143ec9a7516ce4b838e12337750eb2f2f920e7f98  routelatch_0.1.2_ppc64el.deb
15a8c85e31e037f427622d0c2c5f5b0c3a3a84bf4fae7604a25fbe97ba0586af  routelatch_0.1.2_riscv64.deb
```

Limits: `arm64` is cross-built and runtime-untested; `riscv64` and `ppc64le` are
cross-build-only and runtime-untested. The sidecar is pinned only for
amd64/arm64. No clean-machine install, GPG signature or package repository is
claimed.

**Local RPM build and payload run (post-v0.1.2, 2026-11-21).** At commit
`42b9e4e`, an `x86_64` RPM `routelatch-0.1.2.8.g42b9e4e-1.x86_64.rpm` was built inside a
disposable `ubuntu:26.04` container with `rpmbuild` 6.0.1; RPM tooling was not
installed on the host, where `rpmbuild`/`rpm` remain absent. The package (14
files, no scriptlets, no service enablement) was inspected, its payload binary
executed (`routelatch version` → `v0.1.2-8-g42b9e4e`, `doctor` exit 0), and
`rpm -i --nodeps` succeeded inside the container. Not exercised: a real systemd
service start under an RPM install and every non-amd64 architecture; the package
is unsigned.

## v0.1.1 release (historical)

Tag `v0.1.1` is an annotated tag (tag object `28d1cf89`) on `main` commit
`2f6381430be9b39aeb736cd77566986a16354fa7` (`2f63814`). The commit and tag were
pushed to both `github` and `origin` (forgejo). The public GitHub Release is
<https://github.com/m-hosseinpour/routelatch/releases/tag/v0.1.1>; the repository
is public and the release is neither a draft nor a prerelease. The tag still
points at the intended commit.

The release publishes **17 unsigned assets**: four Linux tarballs
(`amd64`, `arm64`, `riscv64`, `ppc64le`), four `.deb` files (`amd64`, `arm64`,
`riscv64`, `ppc64el`), four RPM specs (`x86_64`, `aarch64`, `riscv64`, `ppc64le`),
four binary RPMs (`routelatch-0.1.1-1.<arch>.rpm`) and one `SHA256SUMS`.

Evidence: the tarballs, `.deb` files and specs were built in an isolated `DIST`
with `VERSION=v0.1.1`, `COMMIT=2f63814`, `SOURCE_DATE_EPOCH=1700000000`,
Go 1.27.4 and `CGO_ENABLED=0`; `scripts/check-artifact.sh` and
`scripts/check-package.sh` passed, and `sha256sum -c` passed for both dist and
package checksum files. The pinned sing-box v1.14.4 sidecar was verified against
the official archive digests and is included only for amd64/arm64. The four binary
RPMs were built from those v0.1.1 specs with an **extracted, not installed**
rpm 6.0.1 toolchain in `/tmp/opencode` (five Debian packages downloaded with
`apt-get download`, unpacked under `/tmp/opencode/rpm-tools`); each was inspected
for `Name`, `Version=0.1.1`, `Release=1`, `Arch`, `License=Apache-2.0`,
`Requires: ca-certificates`, the exact file list and the absence of scriptlets.
Green GitHub Actions run `44682457124` on `d443bd0` (all six jobs, including
`rpm-packages`) is the CI gate behind the specs; its artifacts carry the CI-only
stamp `0.0.0.ci`, so those validation RPMs were **not** shipped as release assets.

**Correction to the first upload.** The first upload of this release was
incomplete/wrong: it contained four `0.0.0.ci` validation RPMs, and a mid-upload
observation showed the riscv64 tarball and the `.deb` set as missing. The five
wrong assets (four CI RPMs and `SHA256SUMS`) were deleted from this release only;
the four v0.1.1 RPMs and a regenerated `SHA256SUMS` were uploaded in their place,
and the still-uploading tarballs/`.deb` files were allowed to finish. The final
public API check confirmed all 17 asset names, sizes and `sha256:` digests match
the local set exactly, with no extra assets; the release note was corrected to
remove the CI-version claim. No v0.1.0 tag, release or asset was touched.

Authoritative digests (also in the uploaded `SHA256SUMS`, whose own SHA-256 is
`812c6898f930c025d782b9b2df8f055d198f7aa499df82a3b7bf6e24626919f7`):

```
451744c7bd64ba3a3db4708e285855bdfbfbaa374a31cae0374e7adc3dbf29a2  routelatch-0.1.1-1.aarch64.rpm
a657bb49cb97d182721bc7f7033fba774861836915a139973e5857bfc13f16b7  routelatch-0.1.1-1.ppc64le.rpm
a8cb5c7ee679a9a5f68a728d4ed916e98340ed48b03001867a0f25b59ff2fb5c  routelatch-0.1.1-1.riscv64.rpm
a3af653cabc7a4725b350a23f9a26d628226ba9fca73e7b62e866d09f56b1750  routelatch-0.1.1-1.x86_64.rpm
7992590e8e5e5d96e75885f7cb2ee7798c6874630667ffe27854f01cae1ddead  routelatch-aarch64.spec
b83f8d278114240b46caf51daa74c2ca7caf55579225ddaabe21462168e79e8a  routelatch-ppc64le.spec
b4cabb155302da0297823e3404e2f8e9c6af0104c7d99d27f8e0375ee939e029  routelatch-riscv64.spec
dfda483bc24109991fe7a63edfc037289545c0d6e0a8d70ba586b6775306f48b  routelatch-v0.1.1-linux-amd64.tar.gz
8ee99120323c66f38a5a60f04515043e1a397806d8772cd2c51a4d3727dbbf7f  routelatch-v0.1.1-linux-arm64.tar.gz
d7c395eac912bbd549612e653ad0d73cc5fd24fd37bade8aa26a27e9ebaf1490  routelatch-v0.1.1-linux-ppc64le.tar.gz
936107cb18e9747de5858169faac2e5279a5f6922782231c0cd575186a0ef526  routelatch-v0.1.1-linux-riscv64.tar.gz
895745b76dff016646a592b0157ccc6166fe1c52bdcbc4c4877b9aafda88ebf2  routelatch-x86_64.spec
9576b1c27257c5fdc9328330dea323c595b9d8556e11c275a7f897adb70be657  routelatch_0.1.1_amd64.deb
bf54b4f8c8224107af127fb4c9535654aadecefbcee180eb6573f7a5602cb1ad  routelatch_0.1.1_arm64.deb
7965016798381240092940e504f36d1e2741c0018f46461384d130509a7830ce  routelatch_0.1.1_ppc64el.deb
e12643b109cef6ba51626dff3a6745fb7ff75a2e7259af7e372d03df54570d89  routelatch_0.1.1_riscv64.deb
```

Limits: `arm64` is cross-built and runtime-untested; `riscv64` and `ppc64le` are
cross-build-only and runtime-untested. The sidecar is pinned only for
amd64/arm64. No clean-machine install, GPG signature or package repository is
claimed.

## v0.1.0 release (historical)

The first release is tagged `v0.1.0` on `main`. Its two tarballs are attached to
the GitHub Release for that tag:

- `dist/packages/routelatch-v0.1.0-linux-amd64.tar.gz`
- `dist/packages/routelatch-v0.1.0-linux-arm64.tar.gz`

Both carry `bin/routelatch`, the systemd user unit, the license/notice files and
the separate `bin/sing-box` sidecar with `share/doc/routelatch/SINGBOX-INFO`
(pinned sing-box v1.14.4, GPL-3.0-or-later, used for hysteria2/sing-box exits).
RouteLatch itself remains Apache-2.0. The authoritative SHA-256 digests are in
`dist/packages/SHA256SUMS`, which is also attached to the Release; verify a
download with `sha256sum -c SHA256SUMS` from the directory holding the tarballs.

Scope: this release ships **only** the two Linux `.tar.gz` files. Distribution
packages (`.deb`, `.rpm`), Windows/macOS builds, 32-bit builds and additional CPU
architectures are **not** part of v0.1.0 — they are future work. A01 clean-machine
install, arm64 runtime execution and a real GNOME session are not claimed here.
A later, **unpublished** local `.deb` build is recorded in "R12 Phase 1" below;
it does not change the tag, its assets or this release's scope.

## R12 Phase 1: local Debian packages (historical snapshot; unpublished at the time)

Phase 1 adds a reproducible, locally verified Debian package to the same
packaging pipeline; it does **not** publish anything, sign anything or add an
apt repository. The agreed trust model is the v0.1.0 one: unsigned artifacts
with `SHA256SUMS` only. The v0.1.0 tag, GitHub Release and assets were not
touched.

`scripts/build.sh` now cross-builds `linux/amd64`, `arm64`, `riscv64` and
`ppc64le`. `scripts/package.sh` writes, for each architecture, the existing
tarball plus a Debian package, and records both in `dist/packages/SHA256SUMS`.
Debian package names use Debian architecture names, so the PowerPC build is
`routelatch_<debian-version>_ppc64el.deb` (Debian calls little-endian 64-bit
PowerPC `ppc64el`); tarballs keep the Go/CPU name `ppc64le`. The `.deb` payload
maps the tarball root to `/usr`: `/usr/bin/routelatch`,
`/usr/share/doc/routelatch/…`, the unchanged unit under
`/usr/share/routelatch/systemd/`, and a generated standard user unit at
`/usr/lib/systemd/user/routelatch.service` whose only change is
`ExecStart=/usr/bin/routelatch run`. Control metadata is `Package: routelatch`,
a Debian-normalised version (leading `v` stripped; a non-digit value gets a
`0.0.0+` prefix), the target Debian architecture, `Depends: ca-certificates`
and a description. This was the Phase 1 version rule; Phase 2 replaced it with the unified version below. There are no maintainer scripts, so installation does not
enable a service or change desktop/user settings. Debian Policy `copyright`
and `changelog.Debian.gz` files are deliberately deferred with the unpublished
local scope.

Evidence from the local build (`VERSION=v0.1.0-r12.1`, `COMMIT=a028469`,
`SOURCE_DATE_EPOCH=1700000000`, Go 1.27.4, `CGO_ENABLED=0`):

- all four binaries built and embedded version/commit/date; only the amd64
  binary was executed;
- `scripts/check-artifact.sh` passed for amd64;
- four tarballs and four `.deb` files were produced (`amd64`, `arm64`,
  `riscv64`, `ppc64el`); `scripts/check-package.sh` passed for every
  architecture: the exact `SHA256SUMS` member set, `sha256sum -c`, tarball
  layout, `dpkg-deb -f` metadata, a control archive containing only
  `control`/`md5sums`, the exact payload file set, `0755 root:root` binary and
  `0644` document modes, `/usr/bin/routelatch` bytes against the dist binary,
  unit checking, and Debian architecture validation against
  `dpkg-architecture`;
- negative checks confirmed the gate fails on a missing `SHA256SUMS` line, an
  injected maintainer script, an extra payload file and a wrong binary mode;
- running packaging twice over the same build produced byte-identical
  `SHA256SUMS` (tarball and `.deb`), so the `.deb` is reproducible for the same
  inputs;
- the amd64 `.deb` extracted with `dpkg-deb -x` and its `version` output matched
  `BUILD-INFO`;
- `go build ./...`, `go vet ./...` and `go test -count=1 ./...` all passed
  (17/17 packages).

Limits: `arm64` remains cross-built and runtime-untested; `riscv64` and
`ppc64le` are **cross-build-only and explicitly runtime-untested**. The
sing-box sidecar is pinned and shipped only for `amd64`/`arm64`; on
`riscv64`/`ppc64le` hysteria2 exits remain unavailable
(`sidecar_unavailable`) while Xray exits are unaffected. No clean-machine
install, real-hardware run, `.rpm`, GPG signature, package repository or
Windows `exe` is part of this phase. RPM is the documented next phase (see below).

## R12 Phase 2: RPM specs and CI-built binary RPMs (historical snapshot; unpublished at the time)

Snapshot of Phase 2 as it stood on 2026-11-19 (commit `6a7580f`). The limits in
this section describe that state; later local and CI RPM builds and the published
v0.1.1/v0.1.2 RPMs are recorded above and in the implementation plan.

Phase 2 keeps Phase 1's trust model unchanged: unsigned artifacts with
`SHA256SUMS` as the only anchor, no GPG signing, no apt/dnf repository, no
AppImage/Flatpak and no Windows executable. It adds one RPM spec per
architecture to the same packaging pipeline and **one unified version** for
both formats. `scripts/package.sh` normalises the `BUILD-INFO` version once in
`scripts/package.sh` (leading `v` stripped, every hyphen becomes a dot:
`v0.1.0-r12.1` -> `0.1.0.r12.1`) and uses that exact string as the `.deb`
`Version` and the spec `Version:`; `scripts/check-package.sh` applies the same
normalisation independently and CI asserts byte-for-byte equality. The local
`.deb` artifacts were regenerated from scratch in an isolated `DIST`; the
`v0.1.0` tag, its GitHub Release assets, `dist/singbox`, Git history and every
unrelated file were left untouched. No versioned package artifact is committed
to Git.

`scripts/package.sh` writes `routelatch-<rpm-arch>.spec` for `x86_64`
(amd64), `aarch64` (arm64), `riscv64` and `ppc64le`. Each spec pins the
matching tarball by SHA-256, sets `Version` to the unified value, `Release: 1`,
`BuildArch` to the RPM arch, `License: Apache-2.0`, `Requires: ca-certificates`
and `AutoReqProv: no`, and has an empty `%build`. Its `%install` puts
`/usr/bin/routelatch`, the standard bundle of documents under
`/usr/share/doc/routelatch/`, `LICENSE`/`NOTICE` under
`/usr/share/licenses/routelatch/` and the systemd user unit under
`/usr/lib/systemd/user/` with `ExecStart` rewritten to `/usr/bin/routelatch run`
(the same adaptation the `.deb` uses); the optional sing-box sidecar (amd64/arm64 only)
goes to `/usr/bin/sing-box`. There are no scriptlets, no service enable and no
desktop/user setting change.

Evidence from the local build (`VERSION=v0.1.0-r12.2`, `COMMIT=6a7580f`,
`SOURCE_DATE_EPOCH=1700000000`, Go 1.27.4, `CGO_ENABLED=0`, isolated `DIST`):

- all four binaries built with matching version/commit/date; only amd64 was
  executed (`scripts/check-artifact.sh` passed);
- four tarballs, four `.deb` files and four specs were produced;
  `scripts/check-package.sh` passed for every architecture, including the
  exact 12-member `SHA256SUMS` set, the spec metadata/source-digest/`%files`
  layout checks and all unchanged Phase 1 `.deb` checks;
- the sidecar path was exercised with the pinned v1.14.4 inputs present and
  absent; the spec includes sidecar entries only on amd64/arm64;
- negative checks confirmed the RPM gate fails on a wrong spec version, wrong
  `BuildArch`, injected `%post`, a wrong `Source0` digest, `LICENSE` in the doc
  directory, sidecar content on a non-sidecar arch and a missing spec line;
- two packaging runs over one build produced byte-identical `SHA256SUMS`
  (tarballs, `.deb` and specs);
- `go build ./...`, `go vet ./...` and `go test -count=1 ./...` passed
  (17/17 packages).

Limits: `rpmbuild`, `rpm` and `rpmspec` are **not installed on this host and
were not installed**; no real binary RPM was built or inspected here. The
`rpm-packages` CI job was added to install RPM tooling, build each RPM with
`rpmbuild --target <arch> -bb` from the generated spec and inspect it with
`rpm` (name, version, release, arch, license, requires, exact file list and no
scriptlets), but that job has not been executed in this environment. The
`arm64`/`riscv64`/`ppc64le` binaries remain cross-build-only and
runtime-untested, the sidecar is pinned only on amd64/arm64, and this phase does
not publish anything or claim a clean-machine install.
## 1. History scan

Method: every reachable object in every ref (`git rev-list --all --objects`),
recorded at `110cce3`: 43 commits over `main`, `r6-transports` and `r8-release`,
438 text blobs read in full, plus `git grep` over all revisions for scheme links,
tokens, keys, webhooks, home paths and private addresses. The scan separates
"present in the current tree" from "only in history".

| Class | Result |
| --- | --- |
| VLESS/Trojan/SS/VMess/Hysteria/TUIC/WireGuard links | 0 real links. Every match is a synthetic fixture in `internal/*_test.go`, `cmd/routelatch/cli_test.go` and `docs/contracts.md`; hosts are `example.com`, `example.net`, `127.0.0.1`, IDs are `1111…` and the test constant `b831381d-…`. No user pool node, domain or UUID appears. |
| Private pool / subscription content | 0. No subscription blob, pool file, copied state, `config.json` or `state.json` was ever committed. No long base64 blob decodes to a proxy payload. |
| Tokens and credentials | 0. No `ghp_`/`github_pat_`/`AKIA`/`sk-`/`xox*`, no bot token, no Discord/Slack/Telegram webhook, no `-----BEGIN … PRIVATE KEY-----`, no certificate. |
| Committed binaries or state | 0 binary blobs of any size; no state, log, database, backup or archive files in history. |
| Non-loopback IPs / private hosts | only documentation ranges (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`), `8.8.8.8`, routing-test samples and `100.64.0.0/10`; no `10/8` or `192.168/16` service address; the only `.local` name is the `spike.local` self-signed test certificate CN, not a service host. |
| Personal machine paths | **finding, fixed in the current tree**: four generated files embedded an absolute home-directory path (home + user + `workspace/routelatch/...`) in an fd map. No credential, but a local path must not ship. |

**Personal-path finding.** Introduced by `1494765` (T1 spike) in
`spike/xray/results/teardown-fast.txt`, `teardown-fast-both.txt`,
`teardown-fast-CLIENT.txt` and `teardown-fast-EXIT.txt`; two lines per file. Fixed
at `110cce3` by replacing the absolute prefix with a repository-relative path
(`spike/xray/results/...`); measured values are unchanged. The same eight strings
**remain in history only** (blobs of `1494765`) and can be removed only by a
history rewrite in a copy before the first push — see the decision below.

Scanning the current tree for absolute home-directory prefixes finds no real
path: the only match is the synthetic `HOME=` fixture in
`internal/platform/launcher_test.go`. No macOS or Windows user-profile path and
no root-home path is tracked.

**Identity exposure (not a secret).** Every commit has author `OpenCode` with
its noreply address and committer `Mahdi Hosseinpour` with the user's personal
address (from the repository's Git configuration); the trailer repeats that
address. This is deliberate attribution, but a public history publishes it.
Decision, not a defect.

## 2. Release package

The v0.1.0 tarballs are built from the tagged `main` commit with the final
packaging script, Go 1.27.4, `CGO_ENABLED=0`,
`-trimpath -buildvcs=false -ldflags "-s -w -X …"`:

- `dist/packages/routelatch-v0.1.0-linux-amd64.tar.gz`
- `dist/packages/routelatch-v0.1.0-linux-arm64.tar.gz`

Their authoritative SHA-256 digests are recorded in `dist/packages/SHA256SUMS`
and verified with `sha256sum -c`. The earlier pre-sidecar R8 snapshot
(`routelatch-110cce3-linux-amd64.tar.gz` / `-linux-arm64.tar.gz`, digests
`2aceb05f…` / `77b2aa8e…`) is historical and is not the shipped release.

Each package carries `bin/routelatch` and, in v0.1.0, `bin/sing-box` plus
`share/doc/routelatch/SINGBOX-INFO`,
`share/routelatch/systemd/routelatch.service`,
and under `share/doc/routelatch/`: `README.md`, `INSTALL.md`, `SERVICE.md`,
`LICENSE`, `NOTICE`, `THIRD-PARTY-NOTICES.md`, `docs/licensing.md`, `go.sum`,
`BUILD-INFO`, `PACKAGE-NOTES`. `dist/packages/SHA256SUMS` verifies with
`sha256sum -c`. The v0.1.0 tarballs include the sidecar, so their digests differ
from the historical pre-sidecar R8 values; the verification flow is unchanged.

Evidence, not assumption:

- version is observable in the artifact: the packaged binary prints
  `RouteLatch 110cce3` / `commit: 110cce3` /
  `build date: 2026-11-18T00:00:00Z`, matching `BUILD-INFO` and `--json version`;
- `scripts/build.sh --reproducible` rebuilt both architectures twice and reported
  identical checksums;
- packaging is umask-independent: `package.sh` pins `umask 022`, all tar
  directory entries are `drwxr-xr-x`, and runs under umask 002 and 022 produced
  identical tarball checksums;
- `scripts/check-artifact.sh dist/routelatch-linux-amd64` passed: static ELF, no
  `PT_INTERP`, stamp matches, empty-environment `run` answered `status` on loopback
  and exited 0 on SIGTERM;
- the new stamp guard fails closed: forcing `commit=deadbeef` in `BUILD-INFO`
  made `scripts/package.sh` stop with `package stamp check FAILED: binary reports
  version '110cce3', commit '110cce3', date '2026-11-18T00:00:00Z'; BUILD-INFO
  says '110cce3', 'deadbeef', …`.

**Changes made for this.** `scripts/package.sh` now ships `SERVICE.md` (the packaged
copy of `deploy/README.md` with a header mapping source-tree paths and references
to the package), because `INSTALL.md` pointed readers at a file that was not in
the package; it pins `umask 022` so directory modes and tarball bytes do not depend
on the builder; and it verifies the host-architecture binary's version, commit and
build date against `BUILD-INFO` before writing checksums. `packaging/README.md`
and `docs/licensing.md` were updated to match.

**MPL-2.0 source offer.** The package ships the written offer in `NOTICE`: exact
versions of `xtls/xray-core`, `xtls/reality` and `layeh.com/gopher-luar`, the
`go mod download <module>@<version>` commands and the upstream repositories, with
the `go.sum` hashes in `docs/licensing.md`. No source tarball is bundled; that
remains an optional alternative, recorded in `docs/licensing.md`.

### R11 sidecar binary: sing-box v1.14.4 (GPL-3.0, separate executable)

R11 adds a **second, separately shipped binary** to the release package:
`bin/sing-box`, the unmodified upstream `sing-box` v1.14.4 executable (tag
`v1.14.4`, commit `c005f35300ce76427dc285481ec5695f5b179cd2`), licensed
GPL-3.0-or-later with an added naming clause. `scripts/build.sh` does not build
it and it is **not linked into** `bin/routelatch`; RouteLatch stays Apache-2.0
and the 68-module audit is unchanged. The aggregate rationale, naming-clause
handling, written source offer and legal-risk disclaimer are in
`docs/licensing.md` and `THIRD-PARTY-NOTICES.md`.

With the sidecar included, each tarball additionally carries:

- `bin/sing-box` — the pinned, unmodified sidecar executable for that architecture;
- `share/doc/routelatch/SINGBOX-INFO` — pinned tag/commit, per-architecture
  SHA-256 and a pointer to the source offer;
- the GPL-3.0 notice section and written source offer in
  `THIRD-PARTY-NOTICES.md` (already shipped in every package).

`scripts/package.sh` pins tag `v1.14.4`, re-verifies each supplied binary against
`dist/singbox/SHA256SUMS` with `sha256sum -c` before copying it, and records the
hash in `SINGBOX-INFO`. It also pins the authoritative SHA-256 digests that GitHub
reports for the two official v1.14.4 release archives (that release has no
separate `SHA256SUMS` asset) and re-verifies an archive when it is supplied;
`REQUIRE_SINGBOX=1` makes the archives mandatory. `BUILD-INFO` stays the RouteLatch
build stamp and is not modified; the existing `dist/packages/SHA256SUMS` →
`sha256sum -c` flow is unchanged and now also covers the tarball containing the
sidecar.

**Manual step before a release build:** the operator must supply the verified
binaries, the official archives and the checksum file under `dist/singbox/`
(see `packaging/README.md` for the authoritative obtain-and-verify procedure and
the pinned archive digests). Without them, a routine build packages without the
sidecar and prints a notice; `REQUIRE_SINGBOX=1` makes any missing input a hard
error. This work does not download, install or publish anything. (Historical:
the `Release` workflow now performs these download-and-verify steps itself for
a tag push; the local procedure above still applies to a manual build.)

## 3. Name check (RouteLatch)

Evidence observed on 2026-11-18:

- `https://routelatch.com/` is a live commercial SaaS ("trade-show control
  tower", event logistics), registered 2026-08-27 per RDAP, actively marketed.
  Same name, unrelated field, no visible ™/® marking on the site.
- GitHub: `https://github.com/routelatch` is 404 and the user search returns 0;
  `https://github.com/search?q=routelatch&type=repositories` returns two 0-star
  repos (`orlandophillipss/routelatch`, LLM workflow routing;
  `G-Kondor/RouteLatch`, GPX navigation). The handle is free.
- `https://registry.npmjs.org/routelatch`, `https://pypi.org/pypi/routelatch/json`,
  `https://crates.io/api/v1/crates/routelatch`,
  `https://rubygems.org/api/v1/gems/routelatch.json` and
  `https://proxy.golang.org/github.com/routelatch/routelatch/@v/list` return
  404/no match; Docker Hub (`https://hub.docker.com/`) and `pkg.go.dev` were
  blocked (403), so Docker is unverified.
- Trademark registers (USPTO/Justia, TMview, UK IPO, WIPO) were all blocked by
  CAPTCHA/403 from this network. **No trademark clearance was performed.**

Recommendation: **keep the name with mitigation** — use a distinguishing tagline
("proxy routing for Linux"), avoid implying affiliation, and register a free
domain (`.org` verified unregistered; `.dev`/`.io` likely but unverified). Before a
public announcement, obtain a real clearance search in classes 9 and 42 from an
unblocked network. A rename is not required by the reachable evidence and must not
be done without authorization.

## 4. Dependency audit refresh

Re-ran the audit path at the current `go.mod`/`go.sum` (unchanged since `7792cac`,
`git diff` empty):

- `go list -deps` with `GOOS=linux`, `CGO_ENABLED=0`: **68 third-party modules**
  for both `amd64` and `arm64`;
- `go version -m` on both built binaries: **68 modules** each, same versions;
- `go.mod`: 73 requirements; the 5 unlinked (4 Windows-only, `kr/text`) are listed
  with reasons in `THIRD-PARTY-NOTICES.md`;
- the 68 `(module, version)` pairs in the notices table match `go list` exactly;
  6 embedded components are documented;
- `go mod verify` → `all modules verified`; `go test ./internal/licensing/` → ok.

No drift; no notices change was needed.

## 5. Checks run

`go build ./...` ok, `go vet ./...` ok, `go test -count=1 ./...` ok (all 16
packages; `internal/acceptance` 115.7 s, `internal/licensing` ok). The gated
systemd/desktop acceptance runs were not re-executed; they remain gated and were
last verified in R1/R2. Package and artifact checks are in §2. This paragraph is
the v0.1.0 snapshot; the R12 Phase 1 re-run is recorded above and passed 17/17
packages.

## Historical pre-push gates (resolved for v0.1.0)

These were the gates before the v0.1.0 push. v0.1.0 proceeds with the local path
leak accepted (a local path, no credential or pool data); packaging built from
the current `main`; the name kept as RouteLatch, with no trademark clearance
claimed; the committer email taken from the repository's Git configuration; and
the verified sing-box v1.14.4 sidecar supplied under `dist/singbox/`. The final
item remains a nice-to-have and is out of scope for v0.1.0. The original list is
kept below as the decision record.

1. **Decide the history path leak.** Accept it (the string is a local path and
   username, no credential and no pool data) or rewrite history in a fresh copy of
   the repository before the first push. Do not rewrite the shared branch.
2. **Merge `r8-release` into the release branch and rebuild.** `main` moved to
   `c1e60ea` (public README, CI, policies) while this branch was based on
   `47ec19a`; the inspected package therefore carries the pre-rewrite README. Build
   and package again after the merge, then re-check the tarball list and version.
3. **Confirm the name decision** and obtain real trademark clearance before
   announcing; Docker Hub remains unchecked.
4. **Decide on the committer email** in public history.
5. **Supply and verify the sing-box v1.14.4 binary** under `dist/singbox/` before
   building a release package, using the procedure in `packaging/README.md`;
   confirm the pinned checksum comes from the official release and that
   `REQUIRE_SINGBOX=1` packaging succeeds. No binary is included in this change.
6. Nice-to-have, outside this change: pin GitHub Actions to commit SHAs, and add
   this file to `docs/README.md` and the plan's status record.
