# RouteLatch usage guide

This guide covers installation, the runtime model, the tray and terminal
surfaces, TUN mode, the UDP pilot, the managed proxy environment, engine updates,
the managed external Xray engine, privacy options and MAC randomization. For the
security model and evidence limits, see [security.md](security.md); for a short
overview, see the [README](../README.md).

## Contents

- [Release history](#release-history)
- [How it works](#how-it-works)
- [Features](#features)
- [Requirements](#requirements)
- [Install](#install)
- [Quick start](#quick-start)
- [Keeping engines updated](#keeping-engines-updated)
- [Runtime model in this revision](#runtime-model-in-this-revision)
- [Tray control surface](#tray-control-surface)
- [Terminal menu](#terminal-menu-routelatch-menu)
- [Optional TUN coverage](#optional-tun-coverage-post-v1-source-revision)
- [DNS through the pool](#dns-through-the-pool)
- [UDP pilot controls](#udp-pilot-controls)
- [Xray engine](#xray-engine)
- [Proxy environment for apps](#proxy-environment-for-apps)
- [Privacy: TLS fingerprint and fragmentation](#privacy-tls-fingerprint-and-fragmentation)
- [MAC randomization](#mac-randomization)
- [Modes and the fail-closed rule](#modes-and-the-fail-closed-rule)

## Release history

RouteLatch is a local proxy client for Linux that sends only the destinations
you approve through a pool of proxy exits. Xray-native exits run in a separate
managed Xray process, which RouteLatch installs automatically from the verified
release channel when it is missing; the optional TUN helper keeps its own
pinned and patched Xray core. The normal proxy modes need no TUN device and no
root. An opt-in **TUN coverage layer**
(decision D29 / plan R16) shipped in the published v1.2.0 release; `v1.2.1`
added a fail-closed status warning, `v1.3.0` added single-click tray controls
and supervisor stability fixes, `v1.4.0` added whole-pool checks, measured
delay, newest-first rules, an always-available desktop Clear and nested paging,
`v1.5.0` added the **UDP pilot** (`udp_mode`), `v1.5.1` fixed its
fallback-switch race, `v1.6.0` added full UDP controls in the CLI, tray and
menu, `v1.7.0` added suffix rules for private Public Suffix List namespaces, and
`v1.8.0` added the pool availability guard: when no exit is usable it keeps
sweeping the probeable pool and retries at most once every 60 seconds, raises a
durable tray and desktop alert until one is back, reports unverifiable sidecar
exits in a pool check, probes hysteria2 only through its real QUIC/UDP endpoint,
and adds complete per-command help plus `proposals clear --all`. The pilot is
**on by default** (`on-block`), so upgrading from `v1.4.0` changes UDP
behaviour: set `udp_mode=off` to restore the previous direct/`0x07` behaviour.
Its limits are documented: provider-side filtering may still block UDP. The
2026-11-30 0/10 sample is valid negative evidence (pre-`6c03aad`); the first
2026-12-06 sample is not provider-block evidence because its v1.21.2 build
dropped pooled UDP replies before the client (fixed in `v1.23.0`). A second
2026-12-06 sample on `v1.23.0` carried STUN, NTP and a real QUIC H3 handshake
through one Shadowsocks AEAD (`raw`, `aes-256-gcm`) exit and NTP through one
VMess (`raw+tls`) exit; the other eight sampled exits (Trojan/VLESS
`ws+tls`, VLESS `raw+tls` Vision, a second Shadowsocks AEAD exit) returned no
STUN/NTP reply, and their QUIC attempts timed out except the Vision exit's
UDP/443 refusal by the documented gap. Real-exit UDP is therefore proven only
for those exact cases over the SOCKS5 UDP path; the TUN path, Trojan, VLESS,
SS2022, deployed hysteria2 exits, SOCKS5 exits and IPv6 remain unproven.
R43-5 (2026-12-07) then carried a 1452-byte UDP echo through the real product
and sidecar to a local hysteria2 server bound to UDP/443 on IPv4 and IPv6, and
through the local Vision `-udp443` path to a UDP/443 destination; those are
isolated loopback results, not a deployed provider or a real exit.
ECH or incomplete QUIC Initials are IP/CIDR-only. R43-3 removed only the UDP
static gap for flow-empty VLESS/Trojan XHTTP (H2 TLS, REALITY/H2 and H3/QUIC;
loopback proven, real exits unproven); a VLESS Vision flow over XHTTP stays a
UDP capability gap. H3 requires ALPN exactly `["h3"]` — the pinned core/config
enforces that, not RouteLatch validation — so an imported XHTTP record with a
multi-entry ALPN negotiates H2 and is not H3-proven. An imported XHTTP record
with `alpn=h3` already selected H3 for TCP too; this batch did not change that
path, and loopback acceptance exercised TCP and UDP through H3. General H3
outside XHTTP and VMess XHTTP remain out; public mux/XUDP configuration remains
out, while the UDP path uses the core's internal XUDP carrier where applicable.
The published `v1.8.0` assets include
one-rule coverage for private PSL namespaces such as `githubusercontent.com`;
`v1.6.0` added the `routelatch udp` command and tray/menu UDP controls. Later
releases added the managed proxy environment, tray/CLI and menu refinements,
pool-health maintenance, the direct-UDP media fix, recoverable pool file sources
and REALITY/Shadowsocks/VMess outbounds. `v1.26.0` added a warning and bounded
guardian sweep when targeted or all-proxy still has usable exits but none has
proven egress: it keeps one persistent warning per episode (with one recovery
notice), runs the sweep without changing mode, rules, selection or falling back
direct, and asks for a cancelable confirmation before switching to all-proxy;
`status` and the tray show usable and healthy counts separately. The
`v1.26.1`–`v1.26.3` patches refine tray icon rendering at small and scaled panel
sizes without changing routing or state. `v1.27.0` added the opt-in external
Xray engine with engine release checks and verified installs, reversible MAC
randomization, TLS fingerprint validation with opt-in ClientHello fragmentation,
and proposal redaction plus an opt-in UDP avoid list. `v1.28.0` added passive
DNS display hints for proposal labels from plain DNS answers observed on the
direct TUN port-53 path (in-memory, not persisted, not routing evidence; the
runtime proof covered only local fixtures). `v1.28.1` made automatic diagnostics
skip IP-literal destinations (`ip_literal`) before queueing a probe; manual
`diagnose ip:port` and `recheck` are unchanged. `v1.29.0` added the independent
opt-in `dns on|off` switch that carries TUN-captured plain DNS through a
user-supplied IP-literal DoH resolver over the existing pool (off by default;
DNS stays direct unless enabled, and mode, rules, `udp_mode` and system DNS are
unchanged), and added bounded detection and retry of intermittent direct
timeouts in diagnostics (D81/A26). Existing TUN users upgrading from a
pre-`v1.29.0` release must re-run `sudo routelatch tun setup` after upgrading
because the root-owned helper is not replaced by the package upgrade (D60).
`v1.30.0` added hostname resolver URLs resolved only at the exit, the optional
`dns_resolver_server_name` override and bounded redirects (D82/A27); see
[DNS through the pool](#dns-through-the-pool). `v1.31.0` added resumable cursor
pages for large-pool `pool test` runs and the terminal-menu/CLI `Check all
exits` (`pool check`) (D83/A28). `v2.0.0` renamed the public pool commands to
`pool tcping` and `pool real-delay` (the old `pool test`/`pool check` commands
were removed without aliases), added the terminal-only `pool real-delay
--target HOST:PORT` check, removed the first-20 menu option, and updated the
tray/terminal labels (D84/A29).
`v3.0.1` is the current patch release: it emits the flat outbound `settings`
schema required by Xray 26.12.22 for VLESS/Trojan/Shadowsocks/VMess and raises
the minimum external Xray version to `26.12.22` (D90); existing Xray-native
records recover after upgrade and restart without re-import (update an older
external Xray first if you have one). `v3.0.0` was the major release that
removes the embedded main routing engine: Xray-native exits (TCP, UDP, TUN and
DNS-through-pool) always use the managed external Xray process, a missing
mandatory binary is installed automatically at startup with bounded background
retry, TUN toggling regenerates that process with `sockopt.interface`, and the
obsolete `engine.external` setting is removed with a state/config schema 3
migration. None of these releases changes the TUN helper or lease contract, and
none needs a new helper setup step.
`v1.25.1` is the patch that fixed a manual restart request race: a request
observed after `ready` was published was dropped, so the engine was never
replaced. `v1.25.0` added the passive per-exit `udp_capability` display
(`capable`/`incapable`/
`unknown` from already-seen replies or explicit refusals, kept in memory for 30
minutes, exposing no destination, port or persistence; `capable` is not
destination-delivery proof) and the opt-in `udp failover on|off` (default off)
that retries once before sending only when an exit explicitly refuses UDP
capability, with no manual-pin failover and no retry on timeout or after a send.
There is no active probe and no initial UDP-aware exit preference. `v1.24.0`
carried UDP for flow-empty VLESS and Trojan exits over XHTTP (splithttp) on
H2/TLS (packet-up/stream-up/stream-one), REALITY/H2 (stream-one/stream-up) and
H3/QUIC (all three modes, ALPN exactly `["h3"]`); loopback proves IPv4/IPv6 and
the payload caps, while real exits remain unproven. A VLESS Vision flow over
XHTTP stays a UDP capability gap at every port. `v1.23.0` enabled UDP for
Shadowsocks (AEAD/SS2022 method set; its own per-packet UDP socket) and VMess
(`alterId = 0`; XUDP except destination ports 53/443, the plain UDP command
there), and fixed the pooled UDP reply relay that `v1.13.1` broke; a fresh sample
records the first scoped real-exit carry (one Shadowsocks AEAD exit:
STUN/NTP/QUIC; one VMess exit: NTP), while other protocols and exits remain
unproven. `v1.22.1` hardened the offline QUIC
sniff so v1/v2/draft29 packet types, coalesced and split Initials, large/pq
ClientHellos and legacy ECH are handled within the existing caps, while
ECH/unknown/corrupt input stays IP-only. `v1.22.0` added
`routelatch env socks on`, which optionally makes `ALL_PROXY` a `socks5h://`
SOCKS5 URL with remote DNS while `HTTP_PROXY`/`HTTPS_PROXY` stay HTTP; browser
QUIC still needs TUN. `v1.21.2` stopped diagnostics from proposing a pool
exit's own server address, so those endpoints do not crowd the proposal list
and a stale or suffix acceptance cannot create a rule over an exit. `v1.21.1`
keeps IPv6 CIDR prefixes out of `NO_PROXY`, so httpx-based programs start
instead of failing on an invalid port. `v1.21.0` derives the tray's registrable
domain (eTLD+1) from the proposal hostname and shows it in the label, so
`shared.akamai.steamstatic.com` produces a `steamstatic.com` rule. `v1.20.0`
adds the user-managed direct `bypass` list. `v1.19.0` tests every usable pool
exit by default, adds `pool test --limit N`, and keeps partial evidence at the
internal probe budget. `v1.18.1` kept the selected-exit
controls usable while a pool probe or scan runs; `v1.18.0` added the managed
Git/npm/pip and optional APT/DNF5 proxy layers; it keeps the v1.17.0 TLS-stall
proposal behaviour. `v1.16.0` runs tray jobs in
independent resource domains together, so the
TUN, Env proxy, Desktop proxy, Backup, Doctor and Autostart actions stay
usable during a pool check. `v1.15.0` added `pool sources`/`repoint`/
`remove-source` and the inert VMess raw/tcp host rule; `v1.14.0` added REALITY
for VLESS/Trojan and Shadowsocks/VMess outbounds through the pinned core
(SS/VMess were TCP-only in that batch; `v1.23.0` added their UDP path with the
same import limits).

## How it works

You import share links (VLESS, Trojan, Shadowsocks, VMess, SOCKS5 or
hysteria2), approve destinations by domain, domain suffix, IP or CIDR, and pick
a mode. In the default `targeted` mode, approved destinations go through the
pool and everything else stays
direct. If no exit can serve an approved destination, the connection fails:
RouteLatch never silently falls back to direct for approved traffic.

## Features

- Loopback-only HTTP (`127.0.0.1:8317`) and SOCKS5 (`127.0.0.1:8318`)
  listeners; the addresses are configurable but must stay on `127.0.0.1` or
  `::1`.
- One approved-destination list with exact domains, domain/subdomain rules, IPs
  and CIDRs.
- Pool ranking with cooldowns, plus an honest distinction between an exit that
  confirmed a destination and one that only accepted the request. HTTP CONNECT
  retries a tunnel that dies before the destination's first byte on a different
  automatic exit (bounded, never a direct fallback, never from a manual pin).
- Health keeps three separate signals: a measured **tcping** endpoint delay
  (TCP connect and, for TLS-shaped transports, TLS handshake), a "reachable"
  view for an exit whose TCP/TLS endpoint answers, and `healthy` only after a
  **real delay** egress proof through an exit to a configured target. With a configured probe target the automatic cycle is
  egress-only: it keeps promoting every non-healthy exit (there is no healthy
  cap), re-verifies healthy exits after 15 minutes, and never TCP-probes a
  hysteria2 exit whose real endpoint is QUIC/UDP through the sidecar. Without a
  target it keeps the endpoint-only transport cycle, so healthy can then come
  only from real use. Two consecutive non-attributable egress checks demote
  `healthy` to `unknown` (still usable, never a cooldown), and a 30-second fast
  path adds up to four egress probes whenever a non-healthy exit exists. When no
  exit is usable, the app keeps sweeping the probeable pool and retries at most
  once every 60 seconds instead of leaving the pool dead.
- A durable tray alert while `targeted` or `all-proxy` has no usable exit, or
  usable exits but none with proven connectivity: an amber icon badge, a root
  menu row, and one persistent desktop notification, followed by a single
  recovery notification when an exit is available again. The alert never
  changes mode, rules, listeners or live connections, and `all-direct`/`stopped`
  never raise it.
- Share-link, link-file, subscription-URL and v2rayN import. Records that fail
  validation stay quarantined with a reason and are never dialed.
- Diagnostics that write **proposals** only; adding or removing a route needs
  your confirmation, and a failed request is never replayed. Diagnosis and
  proposals run only in `targeted` mode. A destination that is exactly one of
  the pool's exit server addresses is never proposed: `diagnose` reports
  `reason: pool_endpoint`, and exit health stays with `pool tcping`,
  `pool real-delay` and the health alerts. Automatic diagnostics also never propose an IP-literal destination
  (IPv4 or IPv6, any port): the automatic path refuses it with
  `reason: ip_literal` before queueing a probe, while domain destinations still
  propose automatically. An explicit `diagnose ip:port` and `proposals recheck`
  remain available for addresses and can create IP proposals. A destination or
  rule you rejected forever is refused with `reason: permanently_rejected`
  before automatic probing and cannot be accepted into the pending list; manual
  `diagnose` reports its attempts with that reason without creating a proposal
  (D92), and `proposals un-reject <id>` / **Allow again** reverses the stored
  refusal.
  Intermittent timeouts that a single independent probe cannot reproduce are
  retried up to 3 rounds, 1 second apart; if every round succeeds, 2 separate
  observed timeout episodes within 10 minutes (bursts within 5 seconds count
  once) create a proposal with `observed_direct_timeout` evidence whose note
  says the independent probe did not reproduce the failure. A probe plan is
  clean only when every probe in it succeeded (`tls_failure` is not clean);
  manual `diagnose`/`recheck` update or invalidate this state too, and the
  window is re-applied when evidence is recorded. Observations are
  kept only in memory (at most 64 destinations) and are cleared when
  diagnostics is disabled or the service stops.
  Regional HTTP blocks are also proposed (D85): a direct TLS connection to an
  unapproved hostname on port 443 in `targeted` mode is checked by one fixed
  minimal `GET /` probe (verified TLS, no cookie/auth/query/body, no user
  request replay). Redirect responses 301/302/303/307/308 are followed to
  another eligible public HTTPS hostname on port 443 with fresh TLS and
  GET-only up to three hops (four requests), never carrying query, fragment,
  userinfo, cookie, auth or body; invalid, ineligible, looped or over-limit
  redirects are unconfirmed non-evidence (D93). A final direct HTTP **403 or
  451** is evidence only after the same fixed probe and redirect chain through
  the currently selected pool exit returns an accessible final HTTP status
  other than 403/451 (even 404); a pool 403/451 or any pool/TLS/transport/
  timeout error creates no proposal. The proposal destination is the original
  hostname, not the redirect target; Location/URL/hop paths are never logged or
  stored.
  The first observation is enough, and the pool probe uses a read-only
  selection path and never changes selection, health, ranking, cooldown or
  cooling. `diagnose <host>:443` and
  `proposals recheck` run these two stages as well and show additive
  `http_status`; `reason: pool_not_accessible` means the direct 403/451 was not
  confirmed by the pool. A manual `diagnose`/`recheck` cancels or skips
  automatic diagnostic work for the same destination and is not blocked by
  automatic probe cooldown; the manual 60-second cooldown still spaces manual
  commands and keeps automatic probes for that destination away until it
  elapses. Only hostname:443 in `targeted` mode is eligible;
  IP literals, pool endpoints, approved/bypassed destinations and other ports
  are excluded. Probes are bounded by the existing diagnostic queue and
  cooldown; disabling diagnostics cancels automatic work, mode/rule/bypass
  changes cancel automatic and in-flight diagnose/recheck work, and stopping
  the service cancels all diagnostics. Nothing is persisted or logged (D21),
  and accepting still requires your confirmation.
  TLS-stage filtering is also proposed (D86): when a direct TCP connect to an
  unapproved hostname:443 succeeds but the verified TLS handshake ends in a
  transport timeout, EOF, reset or premature close (not a TLS alert,
  certificate, protocol/version or malformed-record error), the direct probe
  reports `outcome: tls_blocked`. A route proposal with `direct_tls_blocked`
  evidence is created only after the same fixed minimal `GET /` probe and
  bounded redirect chain through the currently selected pool exit returns an
  accessible final non-403/451 status (even 404); pool 403/451 or any
  pool/TLS/transport/timeout error creates no proposal, and the read-only
  selector path leaves selection, health, ranking, cooldown and cooling
  unchanged. `diagnose <host>:443` and `proposals recheck`
  add the pool confirmation attempt for a TLS transport close/reset/premature
  close and show `tls_blocked`; `reason: pool_not_accessible` means it was not
  confirmed. Manual diagnose/recheck takes priority over automatic work for the
  same destination and is not blocked by its cooldown. Existing D61 timeout
  proposals and their behavior remain intact.
  The same exclusions (IP literals, pool endpoints, approved/bypassed
  destinations, non-443 ports, non-targeted modes), bounded queue/cooldown,
  cancellation rules and D21 privacy boundary apply; no user request is
  replayed and accepting still requires confirmation.
  `proposals clear --all` discards every in-memory proposal, including pending
  ones, without touching approved rules, routing, or the stored permanent
  rejection list. With TUN active, an
  IP-literal proposal from explicit diagnose/recheck can show a passive DNS
  display hint as `domain (ip:port)` (for example
  `example.com (203.0.113.5:443)`) or `ip:port (IP only)` when no name is known.
  Hints come only from plain DNS replies observed on the existing direct
  port-53 TUN path (not DoH/DoT, clients whose upstream bypasses TUN, or failures
  before DNS/SNI); they expire, are cleared when TUN stops, are never persisted
  or included in status/logs, are not diagnostic evidence, and do not change
  routing or acceptance — accepting still creates the stored IP rule. An
  existing IP proposal picks up a name at display time if the same IP is queried
  later.
- A direct **bypass** list for destinations that must never use the pool:
  exact domains, domain suffixes, IPs and CIDRs. A bypass wins over an approved
  rule and applies in `targeted` and `all-proxy`, including traffic captured by
  TUN; it works for TCP and UDP/QUIC (a domain needs a known host identity).
- Opt-in GNOME/KDE desktop-proxy integration with an ownership-aware restore,
  plus a Clear action that disables the system proxy without losing the restore
  point.
- Opt-in proxy environment for **new** processes: `HTTP_PROXY`, `HTTPS_PROXY`,
  `ALL_PROXY` and `NO_PROXY` (both cases) written to the user's systemd and
  shell environment, with `auto`/`on`/`off` and the same values as
  `routelatch env`. Already-running programs are not affected.
- A desktop menu entry in the packages and tarball, plus
  `routelatch desktop entry install|status|remove` for a user-only install.
- A CLI, `--json` output on every command, a grouped type-to-filter
  interactive menu, a tray control surface for the running app (with native
  input/file dialogs for rule/bypass/pool/diagnose/restore/DNS/config actions and
  system-auth helper setup) and documented exit codes. Only converting the
  running app to a service/`--headless`, `service install|uninstall|status`,
  arbitrary `exec`, and desktop-entry management remain CLI/Terminal-menu
  operations.
- Engine update checks, on by default, with verified installs under the user
  data directory; automatic installation is off by default.
- All Xray-native exits run through a managed external Xray process (TCP and
  UDP, including under TUN and DNS-through-pool). A missing mandatory Xray
  binary is installed automatically at startup from the verified release
  channel with bounded background retry; there is no embedded routing-engine
  fallback.
- Opt-in layer-2 MAC randomization for the active Wi-Fi/Ethernet profile.
- TLS fingerprint validation aligned with the supported Xray core, plus opt-in
  ClientHello fragmentation for eligible TCP exits.

Changing mode closes connections that no longer match the new policy,
including in-flight dials; the change is reported successful only after that
sweep finishes.

## Requirements

- Linux on `x86_64` or `aarch64` for the supported runtime. Local packaging
  also cross-builds `riscv64` and `ppc64le`; those two are built but
  runtime-untested. The `amd64` build is the only one executed during testing
  so far.
- Go 1.27.4 (the version pinned in `go.mod`) only if you build from source. Set
  `GOTOOLCHAIN=local`.
- No root, TUN, firewall change or system-wide proxy setting is needed for the
  normal proxy modes, including in v1.4.0. TLS verification uses the host CA
  bundle; RouteLatch does not install a root CA. The optional TUN coverage layer
  in this source revision needs Linux ≥5.7 with systemd and a one-time helper
  install (`sudo routelatch tun setup` or the tray's `Install/repair TUN
  helper…` system-auth action) that grants only the helper `CAP_NET_ADMIN`; the
  package still ships no unit, helper or maintainer script.
- Plain `routelatch run` (app/tray) needs a StatusNotifier tray host and
  permitted `pidfd_open`: Linux ≥5.3, not blocked by seccomp/EPERM. Otherwise
  use `routelatch run --headless` or the opt-in service.
- The optional desktop-proxy commands need a GNOME (`gsettings`) or KDE Plasma
  (`kwriteconfig6`/`kwriteconfig5`) session.
- The tray's native input/file dialogs require `kdialog` or `zenity` on `PATH`;
  tray helper install/removal requires `pkexec`/polkit. A missing dialog tool
  gives a clear unavailable error and no terminal fallback.

## Install

The current published release, `v3.0.1`, has 17 unsigned assets on the
[GitHub Release](https://github.com/m-hosseinpour/routelatch/releases/tag/v3.0.1):
four Linux tarballs (`amd64`, `arm64`, `riscv64`, `ppc64le`), four `.deb`
packages (Debian names `amd64`, `arm64`, `riscv64`, `ppc64el`), four RPM
`.spec` files, four binary RPMs (`routelatch-3.0.1-1.<arch>.rpm`) and a
`SHA256SUMS` file. `v0.1.1`–`v3.0.1` have the same 17-asset layout; the first
release, `v0.1.0`, published only the `amd64` and `arm64` tarballs plus
`SHA256SUMS`.

`v3.0.1` keeps the `v1.0.0` runtime model: plain `routelatch run` is the
detached app/tray, `run --headless` is the foreground engine, and packages
install no systemd unit, autostart entry or maintainer script (they do install
a desktop menu launcher, which only starts `routelatch run` when clicked). `v1.1.0` added
the tray control surface, the additive `status.resume_requires_restart` field
and the tray-driven engine restart; `v1.2.0` added opt-in TUN coverage; `v1.2.1`
added the R-28 fail-closed status warning; `v1.3.0` runs tray menu actions on
the first click and fixes early-signal and tray quit/exit races in the app
supervisor; `v1.4.0` adds whole-pool checks with measured delay, newest-first
rules, an always-available desktop Clear and nested page menus; `v1.5.0` adds
the **UDP pilot** (`on-block` by default, `udp_mode=off` as the rollback),
`v1.5.1` fixes its fallback-switch race, `v1.6.0` adds the CLI, tray and
menu controls for it, `v1.7.0` adds suffix rules for private PSL
namespaces, and `v1.8.0` adds the pool availability guard and durable alerts.
**Upgrade from
`v0.1.3` requires stopping and removing its old user unit** (`/usr/lib/systemd/user/routelatch.service`)
before installing; a leftover unit would either lose its main process or start
an app where a service is expected. The opt-in service unit is created only by
`routelatch service install`. A package contains
the binary and the license/notice documents; the opt-in service unit is created
only by `routelatch service install`. The `amd64` and `arm64` tarballs also
ship a second binary, `bin/sing-box`: the unmodified, GPL-3.0 `sing-box` v1.14.4
proxy runtime, distributed as a separate program and used for hysteria2/sing-box
exits. Its per-binary SHA-256 is in `SINGBOX-INFO` and a written source offer is
in the notices. RouteLatch itself stays Apache-2.0; see [License](../README.md#license).

From D27 (2026-11-24), releases are built and published by the
`.github/workflows/release.yml` GitHub Actions workflow when an annotated `v*`
tag is pushed; no asset is built or uploaded from a maintainer's machine. It
verifies the pinned sing-box archives, runs the package checkers and publishes
only after every uploaded asset's name, size and SHA-256 digest matches the
build. `v1.0.1` is the first release produced this way; `v3.0.1` is the latest.

Verify a download before unpacking it. From the directory holding the downloaded
file and the release's `SHA256SUMS`:

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

This prints `OK` for each file present in the directory whose digest matches,
skips missing files and exits non-zero if a present file fails. Do not install a
file whose check fails.

From a tarball:

```sh
tar xzf routelatch-v3.0.1-linux-amd64.tar.gz
cd routelatch-v3.0.1-linux-amd64
install -Dm755 bin/routelatch "$HOME/.local/bin/routelatch"
ln -sf routelatch "$HOME/.local/bin/rlch"
```

The last command creates `rlch`, a short alias for `routelatch`. The
`v1.0.0`–`v3.0.1` tarballs and packages ship that link; older published assets
predate it, and the manual `ln -s` works with an older binary too.

A tarball built from this revision also ships
`share/applications/routelatch.desktop`, a desktop menu entry that runs
`routelatch run` (it is not an autostart file), plus the icon it names under
`share/icons/hicolor/scalable/apps/`. The shipped `Exec` points at
`/usr/bin/routelatch`, so a `~/.local/bin` install rewrites it:

```sh
install -Dm644 share/applications/routelatch.desktop \
  "$HOME/.local/share/applications/routelatch.desktop"
sed -i "s|^Exec=.*|Exec=$HOME/.local/bin/routelatch run|" \
  "$HOME/.local/share/applications/routelatch.desktop"
install -Dm644 share/icons/hicolor/scalable/apps/routelatch.svg \
  "$HOME/.local/share/icons/hicolor/scalable/apps/routelatch.svg"
```

A build that provides `routelatch desktop entry install` writes the same
per-user entry with the absolute path of the current binary; the separate icon
step above still applies, because the command manages only the entry file.
`desktop entry status` reports the path and whether RouteLatch manages it, and
`desktop entry remove` deletes only that managed file. The entry starts
`routelatch run`, so on GNOME without a StatusNotifier extension, or in a
session with no tray host, it exits `7` with `tray_unavailable` and points at
`run --headless`; the entry installs nothing and starts nothing at login. See
[packaging/README.md](../packaging/README.md) for icon/menu cache notes.

Or install a package (all release packages are **unsigned**; the only
integrity check is the generated `SHA256SUMS`):

```sh
sudo apt install ./routelatch_3.0.1_amd64.deb
sudo rpm -i routelatch-3.0.1-1.x86_64.rpm
```

Packages install `/usr/bin/routelatch` and its documents under
`/usr/share/doc/routelatch/` (the RPM keeps `LICENSE` and `NOTICE` in
`/usr/share/licenses/routelatch/`). A package built from this revision also
installs `/usr/bin/rlch` as a symlink to the main binary, and a desktop menu
entry at `/usr/share/applications/routelatch.desktop` with its icon at
`/usr/share/icons/hicolor/scalable/apps/routelatch.svg`. The entry runs
`/usr/bin/routelatch run`; it is a launcher, not an autostart file. The package
ships no systemd unit, autostart entry or maintainer script; it does not start
or enable anything.


For a tarball install, `~/.local/bin` must be on `PATH`. Start it whichever way
fits the session:

```sh
routelatch run                 # desktop app/tray (detached, survives the terminal)
routelatch run --headless      # foreground, SSH, container or script
routelatch autostart enable    # opt-in login start for the default instance
routelatch service install     # opt-in systemd user service (server/VPS)
```

Autostart/service lifecycle, failure exits, uninstall and migration are
documented in [deploy/README.md](../deploy/README.md); package contents and
upgrading from the old unit are described in
[packaging/README.md](../packaging/README.md).

### From source

Build from a source checkout:

```sh
export GOTOOLCHAIN=local
./scripts/build.sh
```

`build.sh` first runs `scripts/xray-overlay.sh`, which copies the pinned
Xray-core module into the git-ignored `.build/xray-core/<version>/` tree and
generates `overlay.mod`/`overlay.sum`/`overlay.json`. That overlay applies the
small patched hunks kept under `patches/xray-core/<version>/` (TUN UDP flow
flush, caps/idle, UDP sniff skip, blackhole drop counter). A plain `go build`
fails on a compile guard by design instead of silently shipping the unpatched
core. For direct Go commands without `build.sh`, run the overlay script and use:

```sh
scripts/xray-overlay.sh .build/xray-core/overlay.json
export GOFLAGS="-modfile=.build/xray-core/overlay.mod -overlay=.build/xray-core/overlay.json"
(cd internal/xrayfixture && GOFLAGS= go mod download)
go build ./...
go test -count=1 ./...
```

The fixture download is needed once for `internal/engine` and
`internal/acceptance` to build the real external Xray 26.12.22 test binary
offline; clearing `GOFLAGS` for that nested module keeps the root TUN overlay
out of it.

This produces static `CGO_ENABLED=0` binaries, `SHA256SUMS` and `BUILD-INFO`
under `dist/` (gitignored):

```
dist/routelatch-linux-amd64
dist/routelatch-linux-arm64
dist/routelatch-linux-riscv64
dist/routelatch-linux-ppc64le
dist/SHA256SUMS
dist/BUILD-INFO
```

`VERSION`, `COMMIT` and `SOURCE_DATE_EPOCH` can be set for a named build;
`./scripts/build.sh --reproducible` checks that the same inputs give identical
bytes. `./scripts/package.sh` then writes reproducible tarballs, `.deb` files
and RPM `.spec` files under `dist/packages/`, and `./scripts/check-package.sh`
checks their checksums, layout and metadata (including the RPM specs' version,
architecture, license layout and absence of scriptlets).
`./scripts/check-artifact.sh` verifies the amd64 binary is statically linked and
starts with an empty environment. The arm64, riscv64 and ppc64le artifacts are
compiled and checksummed but cannot be executed on an amd64 host; riscv64 and
ppc64le are cross-build-only and runtime-untested, and the sidecar is pinned
only for amd64/arm64.

### Upgrading from the old packaged unit

Packages up to `v0.1.3` shipped a user unit whose `ExecStart` was the old
foreground `routelatch run`. Stop and remove it before upgrading; a leftover
unit would either lose its main process or start an app where a service is
expected.

```sh
systemctl --user disable --now routelatch.service
sudo rm -f /usr/lib/systemd/user/routelatch.service   # old package unit
rm -f "$HOME/.config/systemd/user/routelatch.service"
rm -f "$HOME/.config/systemd/user/default.target.wants/routelatch.service"
systemctl --user daemon-reload
# upgrade the package or replace the tarball binary, then choose one:
routelatch autostart enable    # or: routelatch service install
```

If the manager's config base differs from your shell's `$XDG_CONFIG_HOME`,
check `systemctl --user show-environment` and remove the unit/symlink there too.
An upgraded package no longer ships the `/usr/lib` unit, but a leftover user copy
would still name the old unit.

During the one-release migration window, a new engine against the **same data
directory** probes the old engine's legacy lock and refuses with exit `4` before
binding, **even if the old engine is in `stopped` mode without listeners**. An
old default engine plus a new `--data-dir` instance are independent and can
collide on ports, so stop the old instance explicitly. A custom
`XDG_RUNTIME_DIR` on an old default engine may be unguessable and invisible to
the probe; always stop the old unit explicitly. `rlch` is unchanged.

Only releases that need a manual post-install or migration step carry a
**Post-install / migration commands** section in their note; it lists just those
commands. A release with nothing to do manually has no such section.

Debian and RPM use one unified version string derived from `BUILD-INFO` in a
single step: a leading `v` is stripped and hyphens become dots
(`v0.1.2-8-g42b9e4e` → `0.1.2.8.g42b9e4e`). Both the `.deb` `Version` field and
the spec `Version:` field carry that exact value.

`package.sh` generates and checksums the specs, while a binary RPM needs
`rpmbuild`. CI builds and inspects all four binary RPMs with `rpmbuild`/`rpm`.
The published `v0.1.1`–`v1.0.0` RPMs were built separately from the same specs
with the same extracted rpm 6.0.1 toolchain. From `v1.0.1` the `Release` workflow
builds the published RPMs in CI with the release version, while the
`rpm-packages` job in the regular CI keeps its CI-only stamp and is not shipped.
The spec has no service-enable scriptlets and no `BuildArch`: the architecture
comes from `rpmbuild --target`. There is no dnf/yum repository and no GPG
signing. Windows/macOS builds, 32-bit builds and a package repository remain
future work.

## Quick start

Every command below is written as `routelatch`. A build from this revision also
installs `rlch` as a shorter name for the same program and options; use whichever
you prefer. `list` and `remove` accept the short aliases `ls` and `rm` in every
noun (`rules ls`, `rules rm <id>`, `pool ls`, `pool rm <id>`, `proposals ls`).
The aliases are input-only: help pages, the JSON envelope and messages keep the
canonical names, and no alias has a help page of its own.

`routelatch version` can also be spelled `-v` or `--version` at the command
position, and `status`/`diagnose` accept the top-level aliases `st`/`diag`.
`mode` and `udp mode` accept any unique prefix of their values (`t`, `all-p`,
`all-d`, `s`; `of`, `on-b`, `on-f`). An ambiguous prefix such as `a` or `on-` is
a usage error (exit `2`) that lists the candidates; the canonical value is what
reaches the service.

1. Start RouteLatch. On a desktop, plain `run` starts the app/tray, returns once
   it is ready and keeps running after the terminal closes; use the tray icon to
   Quit. In a terminal/SSH session use the foreground engine, where Ctrl-C stops
   it cleanly:

   ```sh
   routelatch run              # desktop app + tray
   routelatch run --headless   # foreground terminal/SSH/container
   ```

   It prints the two listener addresses. The CLI talks to the running process
   over a private Unix socket; most commands need it. `status` without a running
   instance exits 3 with a clear message, while `doctor`, `backup`, `restore` and
   `desktop proxy restore` also work offline. App mode exits `7` when no tray
   host is available or pidfd is blocked; switch to `--headless` then.

2. Import one or more exits:

   ```sh
   routelatch import link 'vless://<uuid>@203.0.113.10:443?security=tls#name'
   routelatch import link 'ss://<base64-userinfo>@203.0.113.10:8388#name'
   routelatch import link 'vmess://<base64-json>'
   routelatch import file ~/my-nodes.txt
   routelatch import subscription https://example.com/subscription
   routelatch import v2rayn ~/v2rayN-export.json
   ```

   Records that fail validation remain in the pool as `invalid` or
   `unsupported` and are never dialed. A link that only disables TLS
   verification is quarantined as `insecure_tls_removed`; certificate pinning is
   the supported alternative. Shadowsocks and VMess are accepted only within the
   supported Xray surface: Shadowsocks plugins are rejected (no plugin runtime),
   unknown SS methods and SS2022 keys of the wrong length are rejected, and
   VMess requires `alterId = 0` with a
   cipher in `auto`, `aes-128-gcm` or `chacha20-poly1305` (VMess `security:
   none` is rejected rather than silently changed).

   If a file-backed source stops working because its file was moved or
   deleted, `pool sources` shows the source id, record count and the last
   error. Point it at the replacement file without losing its identity,
   records or health history, then refresh it:

   ```sh
   routelatch pool sources
   routelatch pool repoint <source-id> ~/nodes.txt
   routelatch pool refresh --source <source-id>
   ```

   `pool repoint` validates the new file before changing anything, so a
   missing or unusable file leaves the source as it was. The path is stored
   absolutely so a later refresh from a service or another directory reads the
   same file, and a file already owned by another source of the same kind is
   refused. If the source is no longer wanted, `pool remove-source <source-id>` removes it only
   when every record it owns is also owned by another source. Otherwise it
   reports how many records would be orphaned and refuses; add
   `--purge-records` to remove the source and those records and close their
   connections.

3. Approve the destinations that may use the pool:

   ```sh
   routelatch rules add api.example.com
   routelatch rules add 203.0.113.8
   routelatch rules add --kind domain_suffix example.com
   routelatch rules add --kind domain_suffix developers.googleapis.com  # stores googleapis.com
   routelatch rules add --kind domain_suffix --narrow developers.googleapis.com
   routelatch rules add --kind domain_suffix githubusercontent.com
   routelatch rules list
   routelatch rules set-kind <rule-id> suffix   # exact domain -> domain suffix (eTLD+1)
   routelatch rules set-kind --narrow <rule-id> suffix  # keep the exact host operand
   routelatch rules set-kind <rule-id> exact
   ```

   A rule has no port and covers all ports. An executable that resolves a name
   itself and connects to the IP is matched by IP, not by the domain rule.
   `rules list` shows the newest rule first, the same order as `state.json` and
   the tray. `rules set-kind` converts a `domain` rule to `domain_suffix` or
   back in place: it keeps the rule's id, note, origin and added time, refuses a
   conversion that would duplicate another rule, and closes connections that the
   new kind no longer matches. IP and CIDR rules keep their kind. The tray offers
   the same conversion as `Convert to domain suffix` / `Convert to exact domain`;
   its conversion uses the default eTLD+1 operand. For an explicit
   `domain_suffix` rule, `rules add`/`bypass add`/`rules set-kind` store the
   registrable domain (eTLD+1) of the typed host by default: `developers.googleapis.com`
   becomes `googleapis.com` and `api.example.com` becomes `example.com`.
   The derivation uses the ICANN section of the Public Suffix List only, so
   private PSL entries are not treated as boundaries: `user.github.io` derives
   `github.io` and `raw.githubusercontent.com` derives `githubusercontent.com`.
   Use `--narrow` (or the terminal menu's Narrow choice) to keep the typed host
   operand, for example `developers.googleapis.com` for that one subtree only.
   A suffix rule may name a provider-controlled private Public Suffix List
   namespace such as `githubusercontent.com`, which covers every subdomain of
   that namespace. Many private PSL entries are shared registries (`github.io`
   user pages, `cloudfront.net` distributions, `s3.amazonaws.com` buckets), so a
   derived suffix rule there can also approve independent customers' hosts, and
   a nested private entry such as `s3.amazonaws.com` or `bucket.s3.amazonaws.com`
   derives `amazonaws.com`; use `--narrow` to keep a tenant-scoped suffix.
   ICANN public suffixes such as
   `co.uk` remain rejected, so use the concrete service hostname there.

   To keep a destination **direct** instead — for example a domestic site or a
   bank that rejects a foreign exit — add it to the bypass list:

   ```sh
   routelatch bypass add example.ir
   routelatch bypass add --kind domain_suffix example.ir
   routelatch bypass add --kind domain_suffix --narrow developers.googleapis.com
   routelatch bypass add 203.0.113.8
   routelatch bypass add --kind cidr 198.51.100.0/24
   routelatch bypass list
   routelatch bypass remove <bypass-id>
   ```

   A bypass wins over an approved rule, so the same destination is direct in
   both `targeted` and `all-proxy`, and it is enforced by the router under TUN
   too. A `domain_suffix` bypass entry is also stored on the host's registrable
   domain (eTLD+1) by default; `--narrow` keeps the typed host. A domain bypass needs the hostname to be known (CONNECT/SOCKS, or TLS/QUIC
   sniffing under TUN); plain UDP without a host identity matches IP/CIDR entries
   only. Changing the list closes connections whose route changed. Domain
   suffixes, IPs and IPv4 CIDRs are also added to the managed `NO_PROXY`; an
   exact domain and an IPv6 CIDR prefix are not (clients treat the former as a
   subdomain suffix and httpx 0.27–0.29 fails on the latter), but the proxy
   still routes both direct.

4. Select a mode. `targeted` is the default, so this step is only needed after a
   change:

   ```sh
   routelatch mode targeted
   ```

5. Point programs at the proxy. For a single child process:

   ```sh
   routelatch exec -- curl https://api.example.com/
   ```

   `routelatch env` prints the four proxy variables for manual wiring. Programs
   can also be configured with HTTP proxy `http://127.0.0.1:8317` and SOCKS5
   proxy `127.0.0.1:8318`. To give new processes the variables automatically,
   see [Proxy environment for apps](#proxy-environment-for-apps).

6. Optionally point the desktop proxy at the listeners:

   ```sh
   routelatch desktop proxy status
   routelatch desktop proxy set
   routelatch desktop proxy restore
   ```

   `set` and `restore` are explicit commands; starting or stopping the service
   never changes desktop or network settings. `status` reports `conflict` when
   a key was changed outside RouteLatch. You can run `set` again after such an
   edit: it re-applies RouteLatch's values and records the keys you changed by
   hand as their new restore point. Other keys keep their original restore
   values, so `restore` undoes the proxy completely and returns only the edited
   keys to what you had set by hand. A change of desktop environment or
   listener addresses still needs `restore` first. Disabling the proxy without
   losing those values is `Clear without restoring…` in the tray menu; it is not
   a CLI verb.

Check health and configuration with `routelatch status`, `routelatch doctor`,
`routelatch pool list` and `routelatch config get`. `routelatch help` prints the
full command list, and `routelatch help <command> [<subcommand>]` (or
`<command> --help`) prints that command's arguments, flags, defaults and
behaviour. The JSON envelope and exit codes are specified in
[contracts.md](contracts.md) §7.

Proposals stay in service memory and are never written to disk, except when you
reject one forever. `routelatch proposals reject --permanent [--note NOTE] <id>`
(or **Reject forever** in the tray menu/notification) removes the pending
proposal and stores one explicit entry in `state.json`'s `rejected_proposals`
list (and therefore in backups, which `restore` brings back). Route rejections
are keyed by the destination without its port and unroute rejections by the
rule ID; an unroute rejection whose rule no longer exists is dropped
automatically. A permanently rejected destination is never proposed again:
automatic diagnostics refuses it with `reason: permanently_rejected` before
probing, and manual `diagnose` still reports its probe attempts with that
reason but creates no proposal. `routelatch proposals list` shows these entries
separately under `rejected_permanently`; `routelatch proposals un-reject <id>`
(or **Rejected forever** → **Allow again** in the tray) removes one so future
eligible failures may suggest it again. `routelatch proposals clear` removes
only decided/expired memory entries, and `proposals clear --all` removes every
in-memory proposal including pending ones; neither touches the permanent
rejection list or approved rules and routing. The offline `proposals list`
error says the running service is needed to list/manage the stored list; it
never writes files.

While the tray app is running, each pending proposal (including pending items
present on first load) also raises one ordinary, dismissible desktop
notification with the live destination text (`New route proposal: …` or
`New unroute proposal: …`) and buttons for the same actions that are enabled in
its tray submenu: **Accept**, **Reject**, **Reject forever** and **Recheck** for
route proposals, plus **Accept as domain suffix** only when offered; a redacted
pool-exit route hides the address and its unacceptable actions, while a redacted
unroute still offers **Accept**. Clicking a button sends the same management request as the
menu entry and revalidates that the proposal is still pending and allowed;
stale or repeated clicks create no rule, proposal or outcome notification. The tray notices new proposals on its
2-second status poll through the additive `status.diagnostics.pending_proposals`
count and refreshes the proposal list immediately instead of waiting for the
15-second list cadence. The new-proposal notification also carries the freedesktop
`transient=true` hint so a compliant daemon discards it instead of keeping it
in history; result notifications and persistent pool alerts do not. The
desktop notification daemon still receives the destination-bearing text,
may ignore the hint, and keeps whatever history/logging its own settings
allow; RouteLatch itself never logs, persists, or stores that text after the
notification is dismissed or times out, and releases the button mapping on
click/close. Result notifications, pool alerts, `Last action`, state, backups
and logs remain destination-free (D21/D87).

## Keeping engines updated

RouteLatch can check GitHub for newer Xray-core and sing-box releases and install
the matching asset for this engine and platform. Checking is on by default;
installation is off by default.

```sh
routelatch update status
routelatch update check
routelatch update install xray
routelatch update install sing-box
routelatch config set updates.check off
routelatch config set updates.auto_install on
```

`status` shows the current and available versions plus the check/install
preferences, and never contacts the network. `check` queries GitHub now; the
service also checks automatically at most once per 24 hours while checks are
enabled. Only stable releases are considered, and the asset name must match the
engine and platform exactly.

Xray-native exits always use a separate managed Xray binary at
`<state-dir>/engines/xray/current/xray`, unless the absolute
`ROUTELATCH_XRAY_EXEC` override takes precedence. `update install xray` installs
that binary explicitly, and a missing managed binary is installed automatically
during startup using the same verified release channel: one attempt bounded to
45 seconds, then a fail-closed startup for Xray-native exits and up to five
failed attempts in total (including startup) with bounded background retries at
1, 2, 4 and 8 minutes. The installer reports in `status` and the Updates row;
after an offline or failed install attempt the retry keeps trying without
restarting a running engine, and a successful background install tells you to
restart RouteLatch. A missing installer or an unwritable install root fails
closed too but schedules no retry because it needs manual correction.
The sing-box sidecar is the other separately installed engine. With
`updates.auto_install on`, the automatic policy for *newer* releases installs a
stable release it can verify without confirmation (typically a sing-box patch
or an Xray update in the same calendar year); a larger jump needs an explicit
`update install`. In the tray, the `Updates` submenu has fixed
`Install/update xray` and `Install/update sing-box` actions (so an absent or
outdated engine can be installed without waiting for an offered update row),
plus offered update rows after a completed check; `Restart engine to apply`
appears only while a change is pending the next engine start.

Verification and limits:

- The asset must match the digest and size GitHub records for the release
  asset, and the installed binary must report the expected version.
- There is no upstream signature or publisher key. Trust is TOFU: you rely on the
  GitHub account and TLS, not on a signature you can verify independently.
- Installs live under the user data directory. Each version has its own directory
  and becomes `current` through an atomic pointer switch that keeps the previous
  binary for rollback. A failed check, digest/size mismatch, extraction or smoke
  test leaves the installed binary untouched.
- No engine is restarted automatically. An install (including the automatic
  missing-binary retry) is reported as a notice and activates at the next engine
  start; use the restart action (tray `Restart engine to apply` when a change is
  pending, or **Advanced → Restart engine**, or stop and start the process) when
  you want it now.
- If the external Xray executable is absent, offline, wrong-version or fails its
  check, Xray-native destinations stay fail-closed with no direct or embedded
  fallback. Direct/SOCKS5 traffic still uses its normal path; `status.engine`
  shows `mode=external` with the gate/runtime reason and `doctor` shows the fix.
- Checks go directly to GitHub and never through the pool, TUN or an environment
  proxy. `updates.check off` stops the automatic checks; an explicit
  `routelatch update check` still works. What GitHub sees is listed in
  [security.md](security.md#what-update-checks-reveal).

## Runtime model in this revision

- **`routelatch run`** starts the app with a tray icon. It detaches, returns
  after real readiness (`status.ready`, plus open listeners unless the saved
  mode is `stopped`), and keeps running after you close the terminal. Quit from
  the tray icon stops it.
- **`routelatch run --headless`** is the foreground engine: no tray, blocks in
  the terminal, Ctrl-C stops it cleanly. Use it for SSH, containers, scripts and
  systemd.
- **`routelatch autostart enable|disable|status`** manages an XDG autostart
  entry for the default instance. All three verbs reject `--data-dir` with exit
  `2`; for a custom data directory use
  `routelatch service install --data-dir <dir>`.
- **`routelatch service install|uninstall|status`** is the opt-in systemd
  **user** unit for a server/VPS. It writes and enables
  `<manager-config-base>/systemd/user/routelatch.service`, whose command is
  `<absolute> [--data-dir <abs>] run --headless`. Without `--data-dir` the
  manager's XDG config/state bases are pinned in the unit. It does not use sudo;
  when lingering is off it prints the `sudo loginctl enable-linger <user>` step.
- **`routelatch autostart` and `routelatch service install` are mutually
  exclusive** for one user. Each setup command refuses while the other managed
  setup exists, and `status` reports the conflict. Pick one.

App mode needs a StatusNotifier tray host and permitted `pidfd_open`: **Linux
≥5.3**, not blocked by seccomp/EPERM (R-21). GNOME without an extension and
SSH/no-display sessions have no tray host. A refused `pidfd_open` exits `7` with
reason `pidfd_unavailable` before anything is spawned. A missing tray host exits
`7` with reason `tray_unavailable`: the preflight rejects it before any engine or
tray child starts, and if a spawned tray child reports it anyway, startup aborts
and stops whatever it already started. Either way no engine or listener is left
behind. `run --headless` and the opt-in service do not need either capability.

### Tray control surface

The tray is a thin client over the same local management socket as the CLI. It
does not open a listener, read or write state files, manage systemd, or contain
routing/pool policy of its own. The menu is in English in this release.

| Menu | What it does |
| --- | --- |
| Status line | Mode, usable exits, healthy exits and open connections; `Stopped`, `Restarting` and `Engine unavailable; retrying…` are explicit states. With no usable exit in `targeted`/`all-proxy` it shows `… · no usable exit · retrying`, or `… · nothing to check` when the pool has nothing probeable. With usable exits but no proven exit it shows `… · no healthy exit · N usable · retrying` (or `… · nothing to check`). |
| Pool alert | A persistent amber icon badge and root row `No usable exit — checking the pool every 60s` (or `No usable exit — add or import an exit, or configure a probe target` when nothing is probeable). When the pool is usable but no exit has proven connectivity it uses the lighter `No healthy exit — …` text instead. One desktop notification stays until dismissed and a reason change inside the same episode does not repeat it. When an exit becomes healthy, one ordinary "Pool recovered" notification is sent and the badge clears. Not shown in `all-direct` or `stopped`. |
| Mode | Switch between targeted, all-proxy and all-direct; `Stop listening` closes the traffic listeners. In stopped mode, `Restart engine to resume` replaces the engine process first. Switching to all-proxy while no exit has proven connectivity first shows a cancelable Confirm/Cancel pair; routing is unchanged until Confirm. |
| UDP | `UDP: <mode>` status line, with `· route direct\|proxied\|blocked` only while TUN is confirmed on, plus three single-click radios: `Off — no UDP proxy`, `On — block pool limits (on-block)` and `On — direct fallback (on-fallback)`. Uses the same live switch as `config set udp_mode` and reports closed flows. |
| TUN | `TUN: <state> · desired <on\|off>`, helper/interface status and fixed warnings, plus one `TUN mode (system-wide)` checkbox: unchecked enables TUN, checked disables it. `Install/repair TUN helper…` and `Remove TUN helper…` run through a system authorization dialog (`pkexec --disable-internal-agent` with a fixed argv; configured SOCKS listener only) and are enabled only when TUN status is known and `off`/`error`/`unavailable` (including a stopped engine); the installer also requires the running configuration to be known so it never fixes a default listener silently (removal does not need config). They are disabled with a reason while TUN is on/transitional, the status is unknown, or installer config is unavailable. Labels and reasons never tell you to run sudo in a terminal. The toggle stays usable during jobs in other resource domains and is held only by its own transition or an exclusive restart/quit. |
| DNS | `DNS: Direct`, `DNS: Pool (DoH)` or `DNS: Pool unavailable` status line, `Set DNS resolver…` and `Set resolver server name…` (empty clears the override) native input dialogs, and one `DNS through the pool (DoH)` checkbox that sends the same `dns on`/`dns off` request. The dialog values go only to `config set` and never appear in labels, results, logs, notifications or `Last action`; the menu never shows the resolver URL, server name, a query, domain, destination or exit. A missing/invalid resolver reason points at `Set DNS resolver` in the DNS menu. |
| Proposals | Pending suggestions with Accept, Reject, `Reject forever`, and Recheck; a hostname route also offers `Accept as domain suffix (<eTLD+1>)`, which approves the registrable domain (for example `shared.akamai.steamstatic.com` → `steamstatic.com`); IP-literal proposals (from explicit `diagnose`/`recheck`; automatic IP-literal proposals are refused with `ip_literal`) show `domain (ip:port)` when a live passive TUN DNS hint exists or `ip:port (IP only)` otherwise (sanitized; display-only, never persisted, redacted pool-exit addresses stay hidden); `Show decided`, `Rejected forever` with per-entry `Allow again`, `Clear decided/expired`, and `Clear all proposals (including pending)` as separate single-click items. Reject forever stores an explicit rejection in state (D92); Clear-all never removes approved rules or permanent rejections, and the permanent list keeps its own redaction. Each new pending proposal also raises one ordinary desktop notification with the live destination and buttons for its enabled actions (including `Reject forever`); RouteLatch never logs or persists that notification text and releases button mappings on click/close (D87). |
| Approved rules | The approved list, newest first, with per-rule removal and details, 20 rows per page. Further pages are nested `Page n/m` submenus inside the page, not Previous/Next actions. `Add rule` opens a five-kind submenu (Exact hostname, Host and subdomains with the default registrable eTLD+1, Narrow suffix (typed host and subdomains), IP address, CIDR range); each opens a native input dialog and starts a generic-result job. Domain rules offer `Convert to domain suffix` (default eTLD+1), `Convert to domain suffix (narrow)` and `Convert to exact domain`; IP/CIDR rules have no dead convert row. |
| Direct bypass | The direct-route exception list, newest first, with one-click removal and details including whether NO_PROXY is eligible to carry the entry. `Add bypass` offers the same five native-dialog kinds as `Add rule` (exact hostname, host and subdomains, narrow suffix, IP address, CIDR range) and reports a generic result without echoing the operand. |
| Pool | Counts, `Auto select` and a `Pinned` radio only when an exit is actually pinned (no dead `Pinned: none` row), groups `Healthy` / `Reachable · tcping checked` / `Untested` / `Cooling` / `Unsupported`, each exit labelled with its tcping delay, 20 rows per page with nested pages. Healthy and Reachable are ordered best delay first. `Test real delay` uses configured targets; `Test real delay with a target…` asks for one target in a native dialog and walks `pool.test` (egress) with the stable cursor; `Test tcping selected exit` / `Test tcping` and per-row tests stay available, and there is still no 20-exit quick item. `Add exit` (`From share link…` / `From file…`) and `Import source` (`Share link…` / `Local file…` / `Subscription URL…` / `v2rayN export…`) open dialogs/file pickers and run generic-result jobs. `Sources (N)` is loaded from `pool.sources`; each source shows only short id, kind, record count and ok/error (errors redacted, never origin/path/URL) and offers `Refresh this source`, `Repoint to file…` for file/v2rayN sources, `Remove source (keep shared exits)` and `Remove source and delete its exits…`. |
| Desktop proxy | Status and refresh, a `Desktop proxy (system settings)` checkbox (unchecked applies, checked restores), plus `Restore previous settings…` and `Clear without restoring…` (disable the system proxy). Clear works with or without a previous marker, while stopped, and when the proxy is already disabled; it keeps the restore point. Only GNOME (`gsettings`) and KDE Plasma (`kwriteconfig`) are supported. |
| Env proxy | Derived status (`Env proxy: <mode> · applied\|not applied`), the system package-manager helper status, `Install/repair package-manager proxy helper…` / `Remove package-manager proxy helper…` (system authorization dialog, fixed argv with `http://` plus the configured HTTP listener; installer requires known configuration, removal does not), three single-click radios `Follow desktop proxy` / `Always on` / `Off`, a `SOCKS ALL_PROXY (socks5h)` checkbox (`env.socks` on/off), a Refresh status item, and the read-only managed-file view. Status refreshes after helper install/removal. The files carry no value and the submenu never claims coverage for an already-running process. |
| Diagnostics | Run doctor, `Diagnose destination…` (native input dialog; generic result without the destination), doctor results, warnings, the log path, and the launcher proxy environment (the values `routelatch env` prints). |
| Data | Back up state now (the backup is written under the data directory). `Restore backup…` opens a native file picker starting in the `backup` directory next to the state path with a `state-*.json` filter; it runs the process-exclusive restore job with a generic result and refreshes all layers after success. |
| Updates | A root `Update available · <engines>` indication after a completed check, a status row per engine (`xray · 26.3.27 → 26.3.28`, `sing-box · up to date`, `sing-box · optional, not installed`, checking or error), `Check for updates now`, one-click `Install xray update` / `Install sing-box update` only when a completed check offers one, fixed `Install/update xray` and `Install/update sing-box` actions for installing or updating either engine without a completed check, and `Restart engine to apply` only while a restart is pending. The install action also works for an engine that is not installed yet; nothing restarts the engine automatically. |
| Privacy | `Show MAC status`, `Randomize MAC (stable per network)`, `Randomize MAC (random each connect)`, `Restore previous MAC` and `Forget MAC change record` sit directly under Privacy, followed by a preview row and, when blocked, a fixed reason. Apply/revert are disabled while TUN is on (or transitional); when TUN on is the blocker, an explicit `Turn off TUN to change MAC` corrective action is also shown (it never turns TUN off silently). `Forget MAC change record` is not gated because it does not touch NetworkManager. |
| Settings | `Start at login: On/Off` plus the checkboxes `Check for updates`, `Install updates automatically`, `TLS fragmentation (stealth)` and `UDP failover`; an `Advanced configuration` submenu for the non-secret config keys: HTTP/SOCKS listener dialogs (apply at next engine start), `Log level` radios, `Diagnostics` (enabled checkbox, queue limit, max concurrent, retention days) and `Probes` (targets with empty clearing, timeout, cooldown base/max); a read-only engine mode/availability/version row (always `external`), the engine gate/runtime reason, and the read-only config/path summary. Values come from the config, but the DNS resolver and resolver server name are deliberately never stored or displayed in the tray. `Applies at the next engine start` and `Restart engine to apply` appear only while a restart is pending (listener/log-level/TLS-fragment/probe changes or an install that needs a restart). |
| Advanced | Restart engine, and `Terminal menu…` as the CLI fallback for operations kept outside the tray (`--headless`/service conversion, `service install\|uninstall\|status`, arbitrary `exec`, desktop-entry management). |
| Last action | Short, sanitized result of the most recent action or job. |
| Quit | Plain quit when the desktop proxy is not applied (or is cleared). If it is applied, quit becomes the explicit restore-and-quit or keep-and-quit choice. Quit never restores the desktop proxy silently. |

Every action runs on the single click that selects it (D33), including the
Settings checkboxes, update check/install/restart and the Privacy MAC rows; the
only tray Confirm/Cancel step is the D70 case below. The terminal menu and CLI keep
their own destructive confirmations (`mac apply`/`revert` ask unless `--yes`,
`mac reset` asks for confirmation, and `proposals clear --all` confirms). The
D70 switch to all-proxy while `healthy` is zero works like this: the
first click arms a cancelable `Confirm All proxy anyway` / `Cancel switch` pair
in the Mode submenu, Confirm sends the same request, and Cancel (or any other
action) clears it. Every other action has no pending-action expiry, because the
StatusNotifier host closes the menu on the first click and a second step would
force the user to reopen and navigate the menu again. The explicit click is the
user's decision; the menu uses clear labels for consequences and reports the
result in a notification and `Last action`. A plain Quit is not offered
while the desktop proxy is applied (and not cleared) or unknown: the menu
shows the explicit restore-and-quit and keep-and-quit choices instead, and
reads `desktop.status` fresh before a plain-quit click. A running job does not
freeze the whole menu: each job holds only its own resource domain, jobs in
independent domains run together, and the menu shows every running job. Pool
record edits wait for a pool real delay test, while Auto/Pin/Select exit stays usable
because it changes only the selection; proposal decisions wait for a recheck,
and every new mutation waits during a restart, a quit-and-restore or a TUN
transition.
Changing the mode, a rule, the UDP setting, the TUN toggle, the env or
desktop proxy, or starting a backup or doctor run while a pool real delay test runs is
therefore possible, and a backup and a doctor run can run beside each other.
A second job in the same resource domain still waits for the first. Restart,
quit-with-restore and MAC apply/revert are process jobs: they cannot start while
any other job runs, because that job's work would be invalidated (a MAC
apply/revert would also reactivate the link). A manual pool probe resolves the current
policy version at dial time so the mode change does not invalidate the rest of
the scan, while the dial fence still rejects a removed exit or a route-changing
commit crossing that dial. The probe engine is shared, so a pool real delay test and a
proposal recheck never run at the same time. Stop listening closes the probe
engine, so it
interrupts a running probe job and the job reports `Interrupted` (or a
`Tcping stopped early` result) instead of a completed test.

Operations that need typed text or a file no longer stay in the CLI: the tray
uses a fixed native-dialog boundary (`kdialog` or `zenity`, explicit argv, no
shell, bounded 64 KiB stdout, cancel as a silent no-op, and a clear unavailable
error with no terminal fallback when neither tool exists). The answer is sent
only to the management request after the service validates it; it is never put
in dialog argv, a label, a log, a notification or `Last action`. A missing tool
gives a clear error; cancel changes nothing. Privileged helper install/removal
uses `pkexec --disable-internal-agent <absolute current executable>` with a
fixed subcommand and the configured SOCKS/HTTP listener; a system authorization
prompt replaces any terminal/sudo instruction, and cancel/unavailable/failure
outcomes are reported without helper output. Only converting the running app to
a service or `--headless`, `service install|uninstall|status`, arbitrary
`exec`, and desktop-entry management remain CLI/`Terminal menu` operations.
`Terminal menu…` remains under Advanced as the fallback and opens the CLI menu in
`konsole`, `gnome-terminal` or `xterm`, or shows the exact manual command when
none is installed. Native dialogs require `kdialog` or `zenity` on `PATH`, and
tray helper setup requires `pkexec`/polkit; the actual GNOME/Wayland GUI and a
live polkit prompt have not been exercised in this implementation batch.

#### Status icon

The tray icon carries four independent signals — the mode-coloured body and
three badges — so a healthy engine, an active overlay and a broken pool are not
confused:

| Layer | Meaning |
| --- | --- |
| Body colour | Routing mode while the engine is ready: blue `targeted`, purple `all-proxy`, grey `all-direct`. The inner mark is the lifecycle: grey `starting`/`loading`, amber `stopped`, cyan `restarting`, red `unavailable`. The transient colours are deliberately distinct from the ready-mode colours. |
| Top-left badge | Amber `!` while the pool has no usable exit or no exit with proven connectivity. It is separate from the engine artwork because the engine itself may be healthy. |
| Top-right badge | Desktop proxy: filled for applied, a hollow ring for off, orange `!` for a conflict or a failed read, and no badge when the state is unknown or the desktop is unsupported. A thin dark halo behind the badge keeps every state legible on every body colour, including all-direct grey. |
| Bottom-right badge | TUN coverage: filled green for on, orange `!` for an error, a blue mark while starting/stopping, a hollow ring for off, and no badge when the engine does not report TUN. |

The StatusNotifierItem carries the artwork at 22, 28, 33, 39, 44, 55, 66 and
88 pixels. These are the physical sizes of the logical 22px panel icon at 1x,
1.25x, 1.5x, 1.75x, 2x, 2.5x, 3x and 4x, so a HiDPI or scaled panel picks an
exact render instead of resampling a larger bitmap; 22 stays first for a host
that only reads the first pixmap. At 22-33px the route and badge marks are drawn
slightly bolder than the SVG so they keep a solid core instead of dissolving
into antialiasing; from 39px up the artwork is the application icon exactly.

The tooltip repeats the same facts as fixed words, for example
`Targeted · 3 usable · 2 healthy · 2 open · TUN off · desktop on · env off`; it never
contains a destination hostname or a file path. The desktop-proxy read is
refreshed every 20 seconds, separately from the 2-second status poll and the
15-second list poll, so a manual or third-party change appears in the icon and
menu without restarting anything. A failed read shows the conflict badge and
does not mark the engine unavailable.

Limits: the tray needs a StatusNotifier host, so GNOME without an extension and
SSH/no-display sessions still use `--headless`. Linux Wayland and GNOME were not
tested for this surface; the acceptance run used Plasma 6 on X11. Native input
and file dialogs need `kdialog` or `zenity` on `PATH`; without them the action
reports that the dialog could not be started and does not fall back to a
terminal. Tray helper install/removal needs `pkexec`/polkit; a live polkit
prompt and the GNOME/Wayland GUI were not exercised in this implementation
batch. Starting at login is offered only for the default data directory (a
`--data-dir` session shows why it is unavailable). Commands and lists that need a
live engine are disabled while the engine is unavailable or stopped (except
operations explicitly allowed while stopped, such as restore, config, helper and
update actions). Dynamic labels are
sanitized and bounded, and result notifications, pool alerts and logs carry
counts, modes, short IDs and paths, never destination hostnames, share URLs or
credentials; the one exception is the live new-proposal notification, which
shows the destination without logging or persisting it, adds the `transient=true`
hint for new-proposal notifications, and leaves whether the host honors
that hint and the notification daemon's own history outside RouteLatch control
(D87).

`Test tcping` walks resumable `pool.test` slices over every usable exit in
stable pool order using the stable cursor until no `next_cursor` remains, so an
internal probe budget never strands a large pool with `truncated=true`. It
measures the exit endpoint only (TCP connect and, for TLS-shaped transports, a
TLS handshake) and never sends destination traffic; a hysteria2 sidecar has no
TCP endpoint and is skipped, so a target-based `Test real delay` is needed for
it. `Test tcping selected exit` (and each row's `Test tcping this exit`) targets
one explicit exit. The tray has no 20-exit quick item; `--limit N` remains a
CLI-only option of `pool tcping`/`pool real-delay --target`.

`Test real delay` is a job too: it walks the dialable pool in stable pool order
with a stable cursor, shows progress in the job name (`pool real delay x/y`),
probes all configured egress targets (a TLS handshake or first destination byte,
even after a transport-probe error), and keeps other pool edits and the shared
probe engine disabled until it finishes, so a large pool can take several
minutes. Auto/Pin/Select exit stays usable during the probe: it changes only the
selection in one atomic state commit, while probes target explicit exits. Mode,
rules, UDP, TUN, env/desktop, backup and proposal decisions stay usable while it
runs. The scan order is the stored pool order; best-first applies only to the
displayed Healthy and Reachable groups. A hysteria2 exit is reached over
QUIC/UDP through the sidecar and has no honest TCP endpoint to test, so without
a configured egress target it is reported as unverified rather than tested or
cooled. The job result reads `Real delay finished (T of N exits; K unverified:
no egress target)`; if no exit in a non-empty pool could be verified it reports a
failure instead of claiming a completed test, while an empty pool reports
`Real delay finished (0 exits)`. A custom target is available from the tray's
`Test real delay with a target…` native dialog (it asks for one target and
walks `pool.test` egress results with the stable cursor and a generic result),
from the terminal-menu row of the same name, or in the CLI:
`routelatch pool real-delay --target HOST:PORT [--exit ID] [--limit N]`. The
tray never stores or displays that target in a label, result or log. An exit
label shows the last measured tcping round trip (`· N ms`)
or `· tcping —`; the `Reachable · tcping checked` group means its endpoint
answered but egress is not proven. Nesting one `Page n/m` menu per page keeps
navigation inside the open menu but makes the menu deeper as a list grows; the
practical limit and the untested real D-Bus host behaviour are recorded in
[contracts.md](contracts.md) §7.3/R-31. These pool, clear and nested-paging
controls shipped in `v1.4.0`.

When `targeted` or `all-proxy` loses every usable exit, the app records the
moment, immediately starts a sweep over the whole probeable pool, and then
retries at most once every 60 seconds (cooling exits first, a rotating start, a
30-second attempt, and a per-probe timeout of at most 5 seconds; a configured
probe target makes recovery egress-first). It stops as soon as one exit is
usable again and refreshes the automatic choice through the existing hysteresis.
The same guardian also runs when exits are usable but none has proven
connectivity: the light alert appears immediately (the first sweep waits for the
regular tick after startup), it keeps trying until an exit is healthy or the
bounded attempt ends, and it never changes the selection on that transition.
Without a configured probe target that proof is impossible, so the alert stays
honest with no promised retry and normal rotation keeps its slower cadence. It
never changes the mode, rules, policy version, listeners, running engine or live
connections, and never runs in `all-direct` or `stopped`. The status reports
this as additive `pool.active_exit`, `pool.alert` (with `reason`) and
`pool.usable_count`/`pool.healthy_count`. The durable notification asks the
desktop to keep it until dismissed; ordinary job results use a separate slot and
cannot replace it. Choosing `stopped` or `all-direct` clears the alert without a
recovery message.

Switching to `all-proxy` while `healthy` is zero is a deliberate extra step. The
CLI prints a fixed notice and asks on an interactive terminal (a `No` sends no
request; JSON or a non-interactive stdin only prints the notice and continues).
The tray's first click opens a cancelable Confirm/Cancel row instead of changing
the mode. Neither path blocks the choice permanently or falls back to direct.

### Terminal menu (`routelatch menu`)

`routelatch menu` is the keyboard-first surface for a terminal or SSH session.
It groups commands into `Status`, `Mode & runtime`, `Updates`, `Privacy`,
`Pool`, `Approved rules`, `Direct bypass`, `Proposals`, `Diagnostics`,
`Settings`, `Data & config` and (on a desktop) `Desktop`; every row still runs
the same CLI command. With the tray's native-dialog surface, it remains the
fallback and the surface for operations kept outside the tray: converting the
running app to a service/`--headless`, `service install|uninstall|status`,
arbitrary `exec`, and desktop-entry management. The `Updates` group keeps fixed
install rows for xray and sing-box, so an absent engine can be installed from
there even when no update row is offered, and the `Privacy` group has the same
MAC rows as the tray. Destructive rows still ask for the CLI confirmation
described above.

- **Type to filter.** The filter is active from the first keystroke, so there is
  no `/` to press: type `pool`, then Enter, to open the Pool group. Arrow keys
  move, Enter selects and Ctrl-C closes the menu. Without a running service the
  header says `not running — start the service or run --headless`.
- **Pick ids from the live lists.** Removing or converting a rule, removing a
  bypass entry, removing or selecting an exit, and accepting, rejecting or
  rechecking a proposal show the current records with the same ids
  (`rules.list`, `bypass.list`, `pool.list`, pending proposals and
  `rejected_permanently` from `proposals.list`); a manual id entry stays available when the service is not
  running.
- **VPS-friendly.** With no `DISPLAY`/`WAYLAND_DISPLAY` the tray start and the
  Desktop group are hidden, and `service status|install|uninstall` sit in
  `Mode & runtime`. `Run headless` blocks the menu until Ctrl-C by design.
- **Pool tcping and real delay.** The Pool group has `Test tcping` (the
  `routelatch pool tcping` command: endpoint TCP/TLS latency over every usable
  exit, with `--exit`/`--limit N` supported in the CLI), `Test real delay` (the
  `routelatch pool real-delay` command: configured egress targets over the whole
  dialable pool via the same stable cursor walk as the tray) and the separate
  `Test real delay with a target…` row, which prompts for one `HOST:PORT` target
  and maps to `routelatch pool real-delay --target`. The tray now offers the
  same target input through a native dialog, while the terminal row remains for
  SSH/no-dialog sessions. None reports a page-local probe-budget cutoff as a
  finished-with-truncation result. In a non-empty pool a real-delay test that
  verifies no exit fails instead of claiming success; an empty pool reports zero
  tested exits. `Test first 20 usable` was removed from the menus; `--limit`
  stays available in the CLI.
- **Where is the log?** `routelatch config path` prints
  `log: .../routelatch.log` (also available under `Data & config` in the menu).


## Optional TUN coverage (post-v1 source revision)

TUN coverage is a layer over `targeted`, `all-proxy` and `all-direct`, not a
fifth mode. It gives programs that ignore the system proxy a path to the same
loopback listeners and the same approved-destination policy. It shipped opt-in
in the published v1.2.0 assets and stays off until the user installs and
enables it.

Prerequisites and scope:

- Linux ≥5.7 and systemd, with a working `/dev/net/tun`. The setup command is
  the only thing that runs as root and the only program that receives
  `CAP_NET_ADMIN`; the engine, tray and CLI never become root. Run it with
  `sudo routelatch tun setup` from a terminal or with `Install/repair TUN
  helper…` in the tray's TUN menu (system authorization via `pkexec`/polkit; the
  configured SOCKS listener is passed in a fixed argv and no terminal is
  opened). Both managers accept the invoking uid from `SUDO_UID` or
  `PKEXEC_UID` (and refuse invalid/root ids).
- One helper per machine. TUN captures **all host users'** traffic, including
  other logged-in users, so enabling it is a deliberate system-wide change.
  A per-user/per-app model is not part of this phase.
- The managed external Xray process must keep its own outbound connections
  outside TUN. `tun on` regenerates its config with `streamSettings.sockopt.interface`
  set to the physical default interface and replaces the process only after the
  new one is ready; `tun off` removes that binding after coverage is confirmed
  off. If the new process cannot bind or start, TUN stays off fail-closed with
  reason `external_loop_risk` and the previous safe runtime is preserved.
- Plain DNS (port 53) is sent **directly** by default, not through the pool.
  The independent opt-in `dns` switch can route captured plain DNS through the
  pool instead; see [DNS through the pool](#dns-through-the-pool). While that
  switch is off, those direct DNS replies are observed passively to keep
  short-lived display-only name hints for IP proposals (`domain (ip:port)` or
  `ip:port (IP only)`, see [Proposals](#features)); automatic diagnostics do
  not create IP-literal proposals (D79), so these hints apply to explicit
  `diagnose`/`recheck` proposals. Hints are in TUN service memory only, cleared
  when TUN stops, never persisted or logged, and are not evidence or a DNS
  routing change. DoH/DoT, the pool DNS path when enabled, and clients whose
  upstream bypasses TUN produce no hints.
  Non-DNS
  UDP/QUIC captured by TUN follows `udp_mode`: `on-block` (the default) sends it
  through the managed external Xray engine and drops it when the pool/exit/payload path
  cannot carry it; `on-fallback` does the same but falls back to direct with a
  warning; `off` sends it direct from the start and refuses SOCKS `UDP
  ASSOCIATE` with `0x07`. If the engine dies, `on-block` drops and counts the
  datagrams, `on-fallback` switches the TUN route to direct, and `off` is
  already direct. Without TUN coverage, a default install now reports the fixed
  `tun_udp_blocked`/`tun_udp_mode_mismatch` warnings because no UDP route is
  applied; that is honest status, not a failure. ECH, QUIC flows without a
  recoverable Initial, and other protocols without a visible TLS/HTTP name can
  only be matched by IP/CIDR rules; for a served UDP flow, only a complete
  ECH/ESNI-free QUIC Initial within the 4-datagram/8KiB sniff budget supplies a
  domain.
  Direct UDP (targeted-mode unapproved destinations, `all-direct`,
  `on-fallback`, and `off`) keeps one NAT mapping per application source
  socket, so STUN/ICE peers can reach the port STUN reported; this is what
  WebRTC/Jitsi media needs. UDP sent through a pool exit is one flow per
  destination and cannot promise the exit's own full-cone mapping. System DNS
  is not changed.
- With the engine gone, TUN and its routes stay and TCP connections fail closed
  instead of falling back to direct or an embedded engine. UDP follows `udp_mode` as above. A crash or
  restart of the TUN service itself opens a short fail-open window; a permanent
  kill-switch is not part of this phase. A status/tray warning shows the state.

One-time install and use:

```sh
sudo routelatch tun setup          # terminal option; records the invoking uid
routelatch tun on                  # only while mode is not stopped
routelatch tun status
routelatch tun off                 # needs a running engine
```

The tray's TUN menu exposes the same one-time install as `Install/repair TUN
helper…` (and `Remove TUN helper…`); these actions run only while TUN status is
known and off/error/unavailable (including a stopped engine) — and installer
jobs also require the running configuration to be known — use a system
authorization dialog instead of a terminal, and are disabled with a reason
otherwise (removal does not need config). The TUN labels/reasons do not tell you to run sudo in a terminal.
`tun setup` writes root-owned units, `/etc/routelatch/tun.json`, a tmpfiles
entry that recreates `/run/routelatch-tun` after boot, and a root-owned copy of
this binary under `/usr/libexec/routelatch/`. It is idempotent, waits for the
0600 control socket to be owned by the invoking uid, and restores the previous
files if any step fails. Pass `--socks 127.0.0.1:PORT` if the engine's SOCKS
listener is not the default `127.0.0.1:8318`. An existing RouteLatch-owned unit
is the ownership proof for its root-owned config and binary, so an upgrade
changes those without `--force`. Without an owned unit, a differing config or
binary needs `--force`, which only replaces a differing **root-owned, inactive**
unit/config/tmpfiles entry that RouteLatch did not create; it never replaces a
symlink, a non-root-owned file or an active foreign unit, and setup never runs a
user-writable binary with `CAP_NET_ADMIN`.

Upgrading the RouteLatch binary or package does not replace the root-owned
helper copy under `/usr/libexec/routelatch/tun-service`. After upgrading,
re-run `sudo routelatch tun setup` (or `Install/repair TUN helper…` in the tray)
so the helper matches the new binary (then restart or toggle TUN if coverage
was on). When a release changes the helper,
its note lists this command under the exact heading
`## Post-install / migration commands`; for the DNS-through-pool batch below,
existing TUN users must run it as the same invoking user that originally ran
setup (the helper and system unit are shared; the user data directory is not
modified).

If the engine is not running, `tun off` cannot reach the helper. The independent
recovery path is:

```sh
sudo routelatch tun uninstall
# or, without the CLI:
sudo systemctl stop routelatch-tun.socket
sudo systemctl stop routelatch-tun.service
```

The tray TUN menu's `Remove TUN helper…` action runs the same privileged
uninstall through the system authorization dialog when TUN status is known.

Stop the socket first so it cannot reactivate the service from its restart
lease. `tun uninstall` disables the socket before the service and removes only
the files and runtime lease/socket it owns; it never deletes rules, pool data,
config, state or backups.

The helper unit allows 20 starts per five minutes
(`StartLimitIntervalSec=300`, `StartLimitBurst=20`, `StartLimitAction=none`).
That covers an initial enable, manual restarts, a crash restart and a quick
toggle without hitting the limit, while a persistent crash loop still stops
after 20 attempts instead of restarting forever. If the limit is ever reached,
both `routelatch-tun.socket` and `routelatch-tun.service` show `failed` and
`tun on`/saved-desire auto-enable reports the helper unavailable; coverage stays
off and does not fall back to direct. Clear the counter and restart the socket:

```sh
sudo systemctl reset-failed routelatch-tun.socket routelatch-tun.service
sudo systemctl start routelatch-tun.socket
```

A later `tun on` or auto-enable can then use the helper again.

## DNS through the pool

Plain DNS captured by TUN stays **direct** by default. The independent
`dns` switch can route it through the same pool instead, using a DoH resolver
you supply. It is not a routing mode and not a `udp_mode` value: rules, bypass,
exit selection, TCP/UDP routing and the system DNS configuration do not change.

```sh
routelatch config set dns.resolver https://203.0.113.10/dns-query
routelatch dns on
routelatch dns status
routelatch dns off
```

`config set dns.resolver` and `dns on` validate a strict URL: `https` with an
**IP-literal** or **ASCII DNS hostname** host (IPv4, bracketed IPv6, or an
ASCII LDH hostname), optional port and optional path. Hostname URLs use
lowercase canonical labels (`a-z`, `0-9`, `-`; no leading/trailing `-`, at
least two labels, no leading/trailing dot or empty label, final label not all
digits, each label at most 63 bytes and the host at most 253 bytes) with no
IDNA/Unicode mapping, userinfo, query, fragment, backslash, whitespace or zone.
Port is optional `1..65535` (default 443); a path must be empty or start with
`/`, and empty or `/` means `/dns-query`. The configured URL and every
redirect target use one canonical path rule: RFC 3986 dot-segment removal on
the escaped path without percent-decoding (`%2e`/`%2f` remain ordinary bytes),
uppercase percent-encoding hex digits, significant trailing slashes preserved,
and an empty or `/` result defaulting to `/dns-query`. Loopback, link-local,
unspecified (`0.0.0.0/8`, `::`), multicast, zoned and special-use IPv4/IPv6
resolver addresses are refused after IPv4-mapped addresses are unmapped. There
is **no default resolver**.

A valid resolver hostname is resolved **only by the selected exit** as a
domain destination through the same explicit DNS-egress exception, pool
selector/fence and fail-closed rules; the local engine and OS resolver never
resolve it, and no local/system DNS configuration changes. TLS SNI/certificate
verification and HTTP `Host`/`:authority` use the hostname (with `:port` when
the port is not 443), so the exit sees the resolver hostname and SNI and the
resolver sees the query and exit.

The resolver URL and optional `dns.resolver_server_name` override are explicit
user configuration: only `config get` displays them (and `config set` omits
both, including from JSON echoes); `status`, `dns status`, the tray, logs,
state, backups, `diagnose`, `doctor` and helper output never show either
value, a query, a domain, a destination or an exit. The tray's DNS submenu now
offers `Set DNS resolver…` and `Set resolver server name…` through native input
dialogs (empty server name clears the override), and the Terminal menu has the
same `DNS status`, `DNS through the pool (on/off)`, `Set DNS resolver (DoH URL)`
and `Set DNS resolver server name (optional)` prompts. Dialog input goes only to
the `config set` request and is never shown in labels, results, logs,
notifications or `Last action`; a missing/invalid resolver reason points at the
DNS menu action. The DNS values are deliberately not stored or displayed in the
tray's Settings/advanced view.

### Server-name override for IP-literal resolvers

`routelatch config set dns.resolver_server_name <hostname>` sets an optional
TLS/HTTP server-name override (CLI key `dns.resolver_server_name`, additive
Config key `dns_resolver_server_name` omitted when empty, schema remains `2`).
It must be a DNS hostname using the same grammar, never an IP literal, and is
valid only when `dns.resolver` is a valid IP-literal URL. With a valid override
the pooled TCP destination remains the configured resolver IP, while TLS
certificate verification and SNI use the server name and HTTP `Host`/
`:authority` use it (plus `:port` for non-443 ports). Absent with an
IP-literal resolver keeps the previous IP-SAN/no-SNI behavior. It is rejected
with a hostname resolver, a missing or invalid resolver, or an invalid value;
`routelatch config set dns.resolver_server_name ''` clears it explicitly and
idempotently. Changing `dns.resolver` to a hostname URL while an override is
stored is rejected (clear it first); changing between IP-literal URLs keeps a
valid override; changing from a hostname URL to an IP-literal URL leaves it
absent. Invalid persisted combinations fail closed with
`dns_resolver_invalid` instead of ignoring the override. The server name is
intentionally visible to the selected exit as SNI and to the resolver as HTTP
authority; that network trust-boundary fact is not a local logging exception.

### Bounded redirects

When the resolver answers with `301`, `302`, `303`, `307` or `308`, the
forwarder follows at most **three redirects per query** (one initial request
plus up to three hops, four HTTP requests total) with its own hop loop, not an
automatic `http.Client` policy. Every hop is a `POST` with the same DNS query
wire bytes (rebuilt as a fresh one-shot body), a fresh connection and fresh
TLS handshake/certificate verification through the same pool path (no cross-hop
reuse, TLS session resumption or HTTP/2 coalescing), and the same single
bounded query timeout (3–4 s) with no retry, HTTP/2 replay, cache, serve-stale
or direct fallback. A redirect response body is not parsed as DNS, is bounded
and discarded, and the connection is closed.

A followed redirect must carry a single non-empty `Location` header after
standard optional-whitespace trimming. Relative targets resolve against the
current canonical request URL per RFC 3986 §5.2, and every target must pass the
same HTTPS-only validation (allowed IP literal or valid ASCII hostname, path
rules; query strings, fragments, credentials, backslashes and whitespace/control
rejected). The canonical path rule above applies identically to the actual
request target and the visiting-key path; a canonical visited set rejects self
and loop redirects before another request is sent. Missing, empty or multiple
`Location`, an invalid/non-HTTPS/forbidden target, a loop or an exceeded hop cap
fails closed with SERVFAIL and the fixed reason `dns_resolver_redirect_invalid`;
a valid target's dial or timeout failure uses `dns_pool_unavailable` and its
TLS/SAN failure uses `dns_resolver_tls_invalid`. The server-name override
applies only to the original IP-literal origin and same-origin redirects, never
to another host/IP/port. A configured resolver can therefore redirect a query
to another allowed target through the pool/exit; this is resolver-controlled
disclosure by the user-chosen resolver, the product does not apply
approved-destination filtering to redirect targets, and no target URL or
`Location` is logged, persisted or shown in status (D21).

Both resolver keys use the explicit DNS apply/invalidation path: changing or
clearing them validates the complete resolver pair, cancels in-flight DNS
queries, closes old upstream connections (including redirect hops), uses
`dns.state=applying` during the swap with no direct window, and does not bump
`PolicyVersion` or close non-DNS connections. Config schema remains `2`;
backup/restore remains State-only. Downgrading with pool DNS enabled still
requires `dns off` first. No TUN helper, lease or wire contract change is part
of this follow-up, so no new helper setup step is required for it (the
`v1.29.0` helper requirement was delivered with that release). All
recorded/final verification is local/loopback fixtures and gated container tests
only; one early host-gated acceptance run before isolation was enforced briefly
set the live host helper lease on-pool and was restored immediately with `dns
off` to direct/on (host config, network and `/etc/resolv.conf` unchanged; see
`spike/tun/evidence/r16i3-2026-12-25/RESULTS.md`). Public resolver or real-exit
probes need separate explicit authorization.

When `dns on` is active while TUN is on, the TUN service sends captured port-53
UDP/TCP (IPv4 and IPv6) to a loopback relay; the engine forwards each query with
one DoH request to your resolver through the pool, using the same pool selector
as traffic. The resolver sees the query name; with an IP-literal resolver the
exit sees TLS to the resolver IP (and SNI for an override), while with a
hostname resolver the exit resolves the hostname and sees the resolver
hostname/SNI (see [security.md](security.md)). A redirect can send the query to
another allowed target, which then sees the query. The query path
is independent of `targeted`, `all-proxy`, `all-direct` and `udp_mode`;

- in `targeted` mode the resolver/exit can see unapproved destination names, so
  `status.warnings` shows `dns_pool_unapproved_visible`;
- `all-direct` with the switch on is allowed with `dns_pool_all_direct` and
  needs a usable exit; with none, DNS fails closed;
- `stopped` has no TUN capture and no DNS listener.

Requirements and state:

- It needs the DNS-aware TUN helper (re-run `sudo routelatch tun setup` after
  upgrading an existing TUN install) and TUN on. `dns on` with TUN off or
  `stopped` stores the wish, reports `actual=direct`/`state=off` with
  `dns_pool_requires_tun`, and creates no listener until `tun on` succeeds.
- The always-external Xray engine is supported with DNS-through-pool; there is
  no `engine.external` switch to disable it. A helper/engine version skew that
  cannot carry the DNS fields still fails closed with
  `unsupported`/`dns_pool_unsupported` (or `actual=unavailable`/`state=error`
  for a persisted pool wish).
- `dns status` (and `status.dns`) reports `desired` (`direct|pool`), `actual`
  (`direct|pool|unavailable`), `state` (`off|applied|applying|mismatch|error`),
  `resolver` (`configured|missing|invalid`), `since` and a fixed `last_error`.
  `status.tun.dns` mirrors the real path as `direct|pool|unavailable`; an
  unknown value is never shown as direct. Warnings are fixed identifiers in
  top-level `status.warnings` (and in `dns status`'s `{dns, warnings}` wrapper):
  `dns_pool_requires_tun`, `dns_pool_unavailable`, `dns_pool_unsupported`,
  `dns_resolver_missing`, `dns_resolver_invalid`, `dns_resolver_tls_invalid`,
  `dns_resolver_redirect_invalid`, `dns_pool_unapproved_visible`,
  `dns_pool_all_direct` and
  `dns_pool_mode_mismatch`. `status.dns` has no `warnings` field. The
  `resolver` enum is derived from the whole resolver and server-name pair:
  `missing` only when both are empty, `invalid` when the URL or override is
  invalid or a non-empty override is paired with a missing/invalid/hostname
  resolver, and `configured` otherwise.

Failure behavior and caching:

- **Fail closed, never direct.** If the pool or exit is dead, the forwarder
  returns SERVFAIL after a bounded timeout (3–4 s) while it is alive. If the
  engine crashes or the forwarder is gone, queries time out or receive a
  connection failure instead — the TUN relay deliberately does not synthesize
  SERVFAIL — and the pool rule stays installed. A persisted missing or invalid
  resolver or invalid resolver/server-name pair with `dns on` leaves the pool
  rule in place and fails closed.
- **No cache in this release.** Every query goes to the resolver; there is no
  stored or stale answer. **One logical attempt per query:** no automatic retry
  on another resolver or exit and no HTTP/2 replay; a valid redirect may use up
  to three additional hops under the same shared timeout. A failed connection
  just means the next query can open a fresh one. Changing the resolver,
  server-name override, mode, selection or selected exit cancels in-flight DNS
  queries and invalidates upstream connections (including redirect hops), giving
  SERVFAIL during the swap; non-DNS connections stay open and `PolicyVersion`
  does not change for a DNS-only switch, resolver or server-name change.
- Only DoH is supported (no DoT, DoQ, plain-DNS/TCP through the pool, or FakeIP).
  Client EDNS is honored up to `min(client, 1232)`; a larger answer returns a
  minimal TC=1 reply so the client retries over TCP. Wire options are
  preserved, ECS is never added, and client-supplied ECS is forwarded as-is.
  NXDOMAIN/NODATA, refused TLS certificates or mismatched IP SANs, bad
  status/media-type, invalid redirects and malformed/mismatched answers never
  poison state: certificate/SAN failures and bad answers fail closed and are
  never forwarded; valid bounded redirects are followed as described above.

Backup, downgrade and helper upgrade:

- **Backup covers State only.** `dns_via_pool`, `dns_resolver` and
  `dns_resolver_server_name` live in the user Config, so
  `routelatch backup`/`restore` do not include them and restore leaves the live
  Config untouched. Keep your resolver URL, server-name override and switch
  setting in mind when restoring.
- **Downgrade with `dns off` first.** A schema-2 binary that predates this
  feature ignores the new keys and runs direct DNS, so downgrading while
  `dns_via_pool=true` is not fail-closed. Run `routelatch dns off` before
  swapping to an older binary. A mismatch between the binary and the root-owned
  TUN helper is also fail-closed, not silent direct: an older helper rejects
  the new DNS fields, which the engine reports as `dns_pool_unsupported`, and a
  pool-requiring TUN lease is not adopted by an older helper (it only accepts
  the phase-one `desired=on|off` token). Matching the helper to the current
  binary again needs `sudo routelatch tun setup`.
- The root-owned helper copy is not replaced by an upgrade. Existing TUN users
  upgrading from a pre-`v1.29.0` release must re-run `sudo routelatch tun setup`
  as the same invoking user before enabling pool DNS (the user data directory is
  not changed); the `v1.29.0` release note listed that command under the exact
  heading `## Post-install / migration commands` (D60). `v1.30.0` changes no TUN
  helper, lease or wire contract, so it requires no new helper setup step and its
  release note omits that D60 section.

Honest coverage limits (D15/D29 unchanged, no systemd-resolved integration):

- Only queries that actually enter TUN are covered. On a typical desktop using
  `systemd-resolved` (`127.0.0.53`), the source-faithful simulation of resolved
  v261's per-link pinning shows IPv4 UDP queries bypassing TUN directly, IPv6 UDP
  queries being recaptured into TUN/DoH, and TCP failing with a reset; a real
  resolved daemon was not run.
- A resolver on the directly connected subnet also bypasses TUN, and an
  application's or browser's own DoH/DoT, captive portals and split-horizon DNS
  stay outside this switch.
- `/etc/resolv.conf`, `resolvectl`, `systemd-resolved`, `nsswitch.conf` and the
  desktop proxy are never changed by this feature.
- A TUN-service crash or restart keeps the documented ~1.2 s service-down
  window (R-25) where uncaptured DNS can go direct; after restart/adopt the
  pool rule is restored and stays fail-closed until the engine is ready. That
  window is a recorded limit, not fail-closed.
- D21 holds throughout: no query name, answer, resolver URL or hostname,
  server-name override, redirect target/Location (outside explicit Config and
  `config get`), destination or selected exit appears in logs, state, backups,
  status, tray, relay, `diagnose`, `doctor` or helper output. Observing plain
  DNS for proposal hints (D78) applies only while the switch is off.

Verification of this release used only local fixtures and loopback containers;
no public resolver or real-exit UDP/DNS probe was run (§12/R-41). The R16-I-3
follow-up's recorded/final evidence likewise used only local/loopback fixtures
and gated disposable containers (`spike/tun/evidence/r16i3-2026-12-25/`; 812
PASS / 0 FAIL / 0 BLOCKED); one early host-gated acceptance run before
isolation was enforced briefly set the live host helper lease on-pool and was
restored immediately with `dns off` to direct/on (no host config/network/
`/etc/resolv.conf` change; see `RESULTS.md` "Host incident disclosure and
guard"). Exit-side hostname resolution used a local fixture map, not a public
resolver or real exit, and `state=applying` was asserted by control unit tests
while runtime transition probes showed no direct fallback.

## UDP pilot controls

The UDP pilot has its own status and live-mode surface, available with or
without TUN coverage:

```sh
routelatch udp status
routelatch udp mode on-block      # default: proxy, block/drop pool limits
routelatch udp mode on-fallback   # proxy, fall back to direct with a warning
routelatch udp mode off           # no UDP proxy
```

`udp status` prints the configured mode, the UDP counters and the fixed
warnings. The applied TUN route view (`udp_desired`, `udp_state`,
`udp_applied_route`, `udp_last`, `engine_down`) is included only while TUN
coverage is confirmed on; otherwise the command reports `tun: <state>` instead
of inventing a route. `udp mode` changes the same live switch as
`config set udp_mode`: when TUN is on it reconfigures the TUN UDP route first,
then the relay, and persists the value only after success (with rollback on
failure); the reply reports the flows and pending connections closed by the
switch. Re-selecting the current mode is allowed and closes nothing. A missing
or invalid mode exits `2` and applies/persists nothing.

`udp_mode=off` is the rollback to the pre-pilot behaviour: there is no UDP
proxy, SOCKS `UDP ASSOCIATE` is refused with `0x07`, and TUN sends non-DNS UDP
direct. `on-block` (the default) never falls back to direct, while
`on-fallback` does so with a fixed warning.

### UDP capability and opt-in failover

`pool list` includes an additive `udp_capability` value per exit. It is passive
evidence only: `capable` means a datagram reply was observed for that exit
(without conflicting negative evidence), `incapable` means an explicit exit
refusal or an unconditional static gap, and `unknown` covers mixed, expired or
absent evidence — including when no engine is running. The value never carries
a port, destination or domain, is kept in memory only (30-minute TTL, bounded
cache) and never changes TCP health, ranking, cooldown or selection.

An opt-in, pre-send failover retries at most one other exit when the selected
exit explicitly refuses UDP capability:

```sh
routelatch udp failover on|off   # default off; same as config set udp_failover
```

The retry happens only before the first datagram is sent. It never fires after a
send, on a timeout, ambiguous failure, oversized payload, unavailable sidecar,
or for a manual pin, and it never replays bytes. The second selection is
read-only: TCP health, ranking, the automatic current exit and the pin stay
unchanged. If the retry also fails, the normal `on-block`/`on-fallback` policy
applies. Blocked-datagram counters count only the datagrams finally dropped in
`on-block`: a successful retry adds none and an all-fail pre-send flow with one
datagram adds exactly one, regardless of how many open attempts it made. In
`on-fallback` a failed pre-send attempt falls back to direct with no blocked
datagram; a failed pool send can still be counted as a pool refusal and then
succeed via direct. `udp status` reports the
setting plus destination-free `failover_attempts`, `failover_success` and
`failover_refused` counters and the fixed `udp_failover_used` warning. Toggling
is live and closes no flow.

There is no active UDP probe and no initial UDP-aware exit preference in this
batch: passive evidence is per exit and port, and selecting a different exit
from it would change the shared TCP selection. Both need a separate decision.

### UDP coverage matrix

The labels mean the same thing throughout the documentation:
`runtime-proven` is a returned datagram for that exact combination in an
existing evidence record, `source-inferred` is only source/document support
without executing the combination, and `unproven` has no execution evidence at
all (including deliberate gaps). The matrix covers local/loopback runtime
separately from real exits. The 2026-11-30 sample carried 0/10 (valid,
pre-`6c03aad`); the first 2026-12-06 R43-1 sample is invalid as provider-block
evidence because its v1.21.2 build dropped pooled UDP replies before the client
(the relay is fixed in `v1.23.0`). The second 2026-12-06 sample (R43-1b,
`v1.23.0`) carried STUN, NTP and a real QUIC H3 handshake through one
Shadowsocks AEAD exit and NTP through one VMess exit; every other sampled exit
returned no STUN/NTP reply and its QUIC attempt timed out (the Vision exit's
UDP/443 attempt was refused by the documented gap), so only those cells are
`runtime-proven`.

| Protocol | Transport | Local/loopback status | Real-exit status |
| --- | --- | --- | --- |
| VLESS (plain/XUDP) | `raw`, `tls`, `ws`, `gRPC` (each alone, IPv4/IPv6) | runtime-proven | unproven |
| VLESS | `ws+TLS` / `gRPC+TLS` combinations | unproven | unproven |
| VLESS (flow-empty) | `XHTTP` (H2 TLS: packet-up/stream-up/stream-one; REALITY/H2: stream-one/stream-up; H3/QUIC: all three) | runtime-proven | unproven |
| VLESS Vision | `XHTTP` (any Vision flow) | unproven (static UDP gap) | unproven |
| VLESS Vision | `xtls-rprx-vision-udp443` over TLS | runtime-proven | unproven |
| VLESS Vision | actual privileged UDP/443 port | runtime-proven (isolated loopback, R43-5) | unproven |
| VLESS Vision (no flow) | `tls`/443 | unproven | unproven |
| Trojan | `raw`, `tls`, `ws`, `gRPC` (each alone, IPv4/IPv6) | runtime-proven | unproven |
| Trojan | `ws+TLS` / `gRPC+TLS` combinations | unproven | unproven |
| Trojan | `XHTTP` (H2 TLS: packet-up/stream-up/stream-one; REALITY/H2: stream-one/stream-up; H3/QUIC: all three) | runtime-proven | unproven |
| hysteria2 | sidecar `mixed` inbound to direct loopback (SOCKS5 UDP) | runtime-proven (R43-5: product → sidecar → local server on UDP/443) | unproven |
| hysteria2 | QUIC server (local loopback; deployed real) | runtime-proven (R43-5: privileged UDP/443, IPv4/IPv6, 1452 B) | unproven |
| SOCKS5 exit | UDP ASSOCIATE loopback relay (IPv4/IPv6/domain) | runtime-proven | unproven |
| Shadowsocks (AEAD) | separate per-packet UDP socket (`aes-128-gcm`, `aes-256-gcm`, `chacha20-poly1305`, `xchacha20-poly1305`) | runtime-proven | runtime-proven (one exit, `raw`/none, `aes-256-gcm`: STUN, NTP and QUIC H3; other methods/exits unproven) |
| Shadowsocks (SS2022) | separate per-packet UDP socket | source-inferred | unproven |
| VMess | mux.cool/XUDP UDP command (destination port other than 53/443) | runtime-proven | runtime-proven (one exit, `raw+tls`, NTP/123 only; STUN/QUIC timed out) |
| VMess | plain UDP command (destination port 53 or 443) | source-inferred | unproven (443 attempted via E10's QUIC and timed out; 53 not sampled) |
| HTTP CONNECT | — (no UDP) | — | — |

Vision `xtls-rprx-vision-udp443` is runtime-proven for flow acceptance/XUDP
over TLS; R43-5 exercised an actual privileged UDP/443 destination and bind on
loopback (TCP/443 Vision server plus a UDP/443 echo) with a 1452-byte datagram.
The real-exit status remains `unproven`, and a Vision record without the flow
was not exercised in R43-5.

XHTTP is runtime-proven for flow-empty VLESS and Trojan records on IPv4/IPv6 over H2 TLS
(packet-up, stream-up and stream-one), REALITY over H2 (stream-one/stream-up),
and H3/QUIC with ALPN exactly `["h3"]` (all three modes), up to the same payload
caps. The generated config contains no mux, xudpConcurrency, xudpProxyUDP443 or
downloadSettings. Plain XHTTP without TLS (HTTP/1.1) was not sampled and stays
source-inferred. A VLESS Vision flow over XHTTP remains a UDP capability gap:
import/config accepts it for TCP, but no cell exercised its UDP path, so it
stays `blocked_capability` at every destination port, including the `udp443`
variant. The exact `["h3"]` match is enforced by the pinned core and generated
config, not by RouteLatch validation; an imported multi-entry ALPN such as
`["h3","h2"]` negotiates H2 and is not H3-proven. H3 uses Go TLS, so an `fp`/uTLS
fingerprint does not apply there; certificate pinning still does. H3
head-of-line behavior, MTU and latency were not measured. These cells are
loopback-only and do not claim any real exit.

Shadowsocks AEAD (`aes-128-gcm`, `aes-256-gcm`, `chacha20-poly1305`,
`xchacha20-poly1305`) and VMess (`auto`, `aes-128-gcm`,
`chacha20-poly1305`) are runtime-proven on IPv4/IPv6 through the pinned core for
ordinary destination ports up to the payload cap, and over-cap datagrams are
counted. The VMess plain-UDP command used for destination ports 53/443 is
source-inferred: the loopback matrix cannot bind those privileged destination
ports. SS2022 shares the same UDP socket path but was not executed in R43-2, so
it stays `source-inferred`. Their TCP success is not UDP evidence and their TCP
import limits are unchanged. R43-1b upgrades only the exact Shadowsocks AEAD
and VMess real-exit cells above, over the SOCKS5 UDP path; no other real-exit
cell (including the TUN path) is upgraded. IPv6 from
a real exit was not sampled (neither R43-1 nor R43-1b had a usable IPv6 record)
and remains `unproven`; the single hysteria2 record was cooling in both samples
and there was no SOCKS5 exit. The first 2026-12-06 R43-1 exit timeouts are
invalid as provider-block evidence: the tested v1.21.2 build contained
`6c03aad`, whose frontend omitted the pool reply reader and dropped replies
before the client. J-5's 2026-11-30 0/10 predates that defect and remains a
separate negative observation; the reply-relay defect is fixed in `v1.23.0`,
and the R43-1b sample exercises that fixed path.

The tray adds a root `UDP` submenu: a status line `UDP: <mode>` (plus `· route
direct|proxied|blocked` only while TUN is confirmed on) and three single-click
radios, `Off — no UDP proxy`, `On — block pool limits (on-block)` and `On —
direct fallback (on-fallback)`. The radio follows the configured mode. The
choices stay clickable while an unrelated job runs; they are disabled during
an exclusive job (restart, quit-and-restore, TUN on/off, MAC apply/revert) or while the engine
is loading, starting, unavailable or restarting, and a fixed reason explains
when the engine does not report `status.tun` or the configured mode is
unknown. In `stopped` mode the persisted preference can still be changed for
the next start. The interactive `routelatch menu` has `UDP status` and `UDP
mode` entries with the same three choices. Results appear as `UDP mode:
<mode>` in `Last action` and the notification, with `· 1 flow closed` / `· N
flows closed` and/or `· N pending closed` only when non-zero.

## Xray engine

The main routing engine is external and always used for Xray-native exits
(VLESS, Trojan, Shadowsocks and VMess). RouteLatch keeps the listeners,
approved rules, bypass list, mode, exit selection, health probes, UDP and
DNS-through-pool handling and fail-closed policy; only the Xray outbound hop
runs in one separate managed `xray` process. SOCKS5 exits use the built-in
adapter and hysteria2 uses the sing-box sidecar. There is no embedded routing
engine and no `engine.external` setting: `routelatch config set engine.external`
is rejected as an unknown config key.

The executable is resolved only from:

- an absolute `ROUTELATCH_XRAY_EXEC` override (highest priority), or
- `<state-dir>/engines/xray/current/xray`, installed by
  `routelatch update install xray` or automatically at startup when missing.

Relative paths and `PATH` lookup are refused. The binary must report a calendar
`YY.MM.BUILD` version at least `26.12.22`; an incomparable or older version is
refused. Xray 26.12.22 removed the old nested `vnext`/`servers` outbound shape,
so RouteLatch emits flat outbound settings for VLESS, Trojan, Shadowsocks and
VMess and does not support older Xray releases for the external engine (the
separate TUN helper keeps its pinned/patched core unchanged). If the managed binary is missing, a non-stopped startup attempts one verified
install from the existing GitHub release channel (digest, size, extraction and smoke
test) with a 45-second bound. Success is used for that start; an offline or
failed install attempt keeps Xray-native exits fail-closed and arms a bounded
background retry (up to five failed attempts including startup, at 1, 2, 4 and
8 minutes). A missing installer or unwritable install root is also fail-closed
but schedules no retry until you fix it; if TUN is configured but its physical
bypass cannot be established, the startup install is skipped without scheduling
a retry until the TUN condition is fixed and RouteLatch restarts. A background install never restarts the
running engine; restart RouteLatch to use it.

In this model, all of the following work through the external process:

- TCP and the three `udp_mode` modes (`off`, `on-block`, `on-fallback`) use the
  same authenticated loopback SOCKS handoff per exit; UDP is never silently sent
  direct or downgraded.
- TUN coverage works with the external process. Toggling TUN regenerates the
  config and briefly replaces the process with `sockopt.interface` set/cleared;
  the replacement stages its private config and promotes it only after the new
  process is ready, so a failed bind/restart is fail-closed
  (`external_loop_risk`) and leaves the previous safe runtime and its canonical
  config intact.
- DNS-through-pool works under TUN as an independent switch; the external
  process does not add DNS, routing or policy fields to its generated config.

`routelatch status` shows `status.engine.mode=external`, availability, health,
version and a gate/runtime reason; `doctor` shows the executable path or the
unmet requirement and its fix. A failed process start, sync or handoff excludes
the affected exits with `external_unavailable` and never falls back to direct or
an embedded core. The exits stay loaded and are retried after the next engine
start; no re-import is needed. Background-install errors also appear in the
Updates status row and point at `routelatch update install xray`.

The generated config lives in the private `0700` directory
`<state-dir>/external/` as `xray.json` mode `0600`; it contains node credentials
and is removed when the process stops, a start/Sync fails, or the process exits
unexpectedly. An abrupt service kill cannot run cleanup, so the external child
dies with its parent via the Linux parent-death signal and the next service
start removes any stale config before constructing a fresh runtime. It is never
logged, included in backup/status, or treated as an ordinary state file. Old schema-2
configs with `engine_external` (the legacy boolean, or an old `on`/`off` value)
are accepted in memory and the key is dropped on the next config write under
schema 3; no manual migration step is required. Do not downgrade a schema-3 data directory to an older RouteLatch
build: older builds refuse the newer schema fail-closed.

A successful local handoff proves only that RouteLatch reached the external
process and authenticated to its loopback SOCKS inbound; it does not prove that
the destination or the exit works. See
[External engine trust boundary](security.md#external-engine-trust-boundary).

## Proxy environment for apps

RouteLatch can also write the standard proxy variables into the user's
environment, so a new program uses the pool without `routelatch exec` and
without changing the desktop proxy setting. The values are the ones
`routelatch env` prints for `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` and
`NO_PROXY`, written in both upper and lower case and built by the same code.
`HTTP_PROXY`/`HTTPS_PROXY` use the loopback HTTP listener and `NO_PROXY` is the
fixed loopback/private list plus the bypass entries it can express safely (domain
suffixes, IPs and IPv4 CIDRs; exact domains and IPv6 CIDR prefixes stay
router-enforced), so the values contain no secret. IPv6 prefixes stay out of
`NO_PROXY` because httpx 0.27–0.29 abort client construction on any IPv6 CIDR
entry; the router still sends IPv6 local/LAN destinations direct.

```sh
routelatch env status     # mode, applied state, managed files and drift
routelatch env on         # apply and keep it on
routelatch env auto       # follow the desktop proxy (default)
routelatch env off        # revert everything RouteLatch wrote
routelatch env socks on   # optional: ALL_PROXY through the SOCKS5 listener
sudo routelatch env system setup  # optional: also configure APT/DNF5 (one-time)
```

`routelatch env` with no subcommand is unchanged: it still prints the four
variables for one child process.

By default `ALL_PROXY`/`all_proxy` use the HTTP listener
(`http://127.0.0.1:8317`). `routelatch env socks on` switches only those two
values to the SOCKS5 listener as a remote-DNS URL
`socks5h://127.0.0.1:8318`; `HTTP_PROXY`/`HTTPS_PROXY` stay HTTP and `NO_PROXY`
is unchanged. The preference is off by default and persists in state, so it is
applied again on the next start. Toggling it while the managed environment is
applied rewrites the managed files and the systemd restore point; toggling
while the environment is off only stores the preference, and stopping RouteLatch
never leaves a SOCKS value pointing at a dead listener. Clients that do not
understand `socks5h` can set `ALL_PROXY=socks5://127.0.0.1:8318` manually. The
SOCKS5 listener carries TCP and, with `udp_mode=on-block`/`on-fallback`, UDP
ASSOCIATE for UDP-aware applications; **browser QUIC is only covered with TUN**.

The mode is one three-state switch:

| Mode | Behaviour |
| --- | --- |
| `auto` (default) | Applies while RouteLatch's desktop proxy is applied and not cleared, and reverts when it is restored or cleared. |
| `on` | Applies whenever a traffic listener is running. |
| `off` | Removes the managed files, restores any user-manager values that existed before RouteLatch applied, and clears the rest. |

A saved `on` or `off` is explicit: a later desktop-proxy transition never
overrides it, and `auto` is the only mode that follows the desktop. In every
mode the files are written only while a traffic listener is running, so a
stopped engine does not point new processes at a closed port.

The managed state is two base files, guarded user-tool blocks, an optional
root-helper layer and a best-effort call:

- `~/.config/environment.d/90-routelatch-proxy.conf` — read by the user's
  systemd manager when the session starts, so user units started afterwards
  see the values.
- `~/.config/routelatch/env.sh` — sourced by new shells.
- A marker-delimited block in the user's existing `.zshrc`, `.bashrc`,
  `.bash_profile` and `.profile` that sources `env.sh`. Missing rc files are
  not created; `.profile` is created only as the fallback when none of the four
  exists.
- `~/.config/routelatch/gitconfig` plus a guarded `[include]` block in
  `~/.gitconfig` for Git's `http.proxy`/`https.proxy`; `~/.npmrc` with
  `proxy`, `https-proxy` and `noproxy`; and a `proxy` block inside the existing
  `[global]` section of `~/.config/pip/pip.conf`. These files are optional:
  an existing foreign file is never overwritten, and a missing tool cannot make
  the base environment look unapplied.
- `systemctl --user set-environment` — makes the values available to user units
  started after the call. Before the first set, the previous values of any of
  these eight names and the exact values this instance wrote are saved in a
  private `0600` restore point under the instance state directory, so a revert
  restores the old values instead of blanking them. A value you change by hand
  while the feature is active is left untouched on revert and only reported by
  name. A missing `systemctl` or user bus is reported as a notice, not a routing
  failure; the files still serve new login shells.
- If you opt in to the root helper with `sudo routelatch env system setup`, the
  same apply also writes `/etc/apt/apt.conf.d/95-routelatch-proxy.conf` for APT
  and `/etc/dnf/libdnf5.conf.d/95-routelatch-proxy.conf` for DNF5. The helper is
  socket-activated and only accepts the loopback HTTP listener fixed at setup
  time (default `http://127.0.0.1:8317`; pass `--proxy` if you changed the HTTP
  listener). It never edits `/etc/apt/apt.conf`, `/etc/dnf/dnf.conf`, pacman or
  zypper configuration. DNF4, pacman and zypper use the environment variables
  (or their own documented settings) instead. The helper is not installed by a
  package. After upgrading the RouteLatch binary, rerun
  `sudo routelatch env system setup` (idempotent) so the copied helper binary
  and units are refreshed; without `--proxy` it keeps the listener recorded by
  the earlier setup.

Only **new processes** read these variables. An already-running program keeps
the environment it was started with, and RouteLatch cannot change it. Use
`routelatch exec` for a single new child; applications that read the system
setting are covered by the desktop proxy instead. Changing the desktop proxy or
the mode does not touch a running process either.

RouteLatch writes only files that carry its marker and replaces each managed
file atomically. A write failure undoes everything that call already wrote, so
the files are never left half-applied. A symlinked whole file (`env.sh` or the
`environment.d` drop-in) is refused at preflight, because revert removes that
file rather than its target; rc files may stay symlinked because only the
guarded block is edited there. A path without the marker is never overwritten:
`env status` reports it, the saved mode still changes, and no file is written
until the path is moved or removed. `env off` removes the base files and guarded
blocks, restores the saved user-manager values, leaves the rest of each file
byte-identical, removes the Git/npm/pip blocks, and asks the installed helper to
remove its APT/DNF5 drop-ins. It removes every proxy setting the feature wrote.
If a tool config file did not exist, apply creates it; after off an empty
`.gitconfig`/`.npmrc` or a `[global]`-only pip config may remain, but it contains
no proxy setting. On a clean stop or shutdown, the engine reverts the
environment that its own state recorded applying, so new processes are never
pointed at a dead listener; the next start applies the saved mode again. A crash
cannot run that revert, so the files can outlive the process; restarting the app
or service applies the current values again. `routelatch env off` needs the
service running: without a service, the bare `env` command is a management
operation and exits `3`. If the helper itself should be removed, run
`sudo routelatch env system uninstall` while the service is running or after
`env off`; it also removes the helper's drop-ins.

After upgrading to a build with this feature, the first start uses the default
`auto` mode: if a desktop-proxy marker is already applied, RouteLatch writes the
managed environment files and rc block without asking for a new confirmation.

The managed files belong to the user's home, not to a data directory. Two
independent engines with different `--data-dir` values therefore share one set
of files: the last instance to apply wins, a stop by that instance reverts it
for both, and the other instance shows drift in `env status`. The restore point
also lives in each instance's data directory, so a second instance can capture
the first instance's listener values as its "previous" environment; reverting
from that second instance may therefore need a new apply or restart to reach
the intended values. Run the proxy environment from one instance only.

The tray has an `Env proxy` submenu with the derived status
(`Env proxy: <mode> · applied` / `not applied`), the system package-manager
helper row and `Install/repair package-manager proxy helper…` /
`Remove package-manager proxy helper…` actions (system authorization dialog;
fixed argv passes the configured HTTP listener as an `http://` URL; the
installer requires known configuration, removal does not), three radio choices
`Follow desktop proxy`, `Always on` and `Off`, a `SOCKS ALL_PROXY (socks5h)`
checkbox (`env.socks` on/off), a refresh item and a read-only managed-file view.
After helper install or removal, the helper status refreshes. The submenu never
claims coverage for a process that was already running; the tray helper setup
requires `pkexec`/polkit and has not been live-tested with a real polkit prompt
in this batch.

## Privacy: TLS fingerprint and fragmentation

- **TLS fingerprint.** An imported `fp` on a TLS or REALITY record is checked
  against the supported Xray core's uTLS table. An empty value keeps the core's Chrome
  default. `unsafe` and `hellogolang` are the two presets that turn uTLS off, so
  the record is quarantined with a stable reason and never dialed. There is no
  fallback to plain Go TLS for a rejected profile.
- **ClientHello fragmentation.** `privacy.tls_fragment` is opt-in and off by
  default:

  ```sh
  routelatch config set privacy.tls_fragment on
  ```

  It splits the first TLS/REALITY writes (the ClientHello) on eligible TCP exits:
  TLS or REALITY over `raw`, `tls`, `ws` or `gRPC`, plus non-H3 XHTTP. It does
  not apply to H3/QUIC or plaintext transports, hides or encrypts no SNI, adds no
  padding, and does not cover UDP. It can help against simple plaintext
  ClientHello matching, but it costs latency, can itself be blocked, and is not a
  fingerprinting guarantee. Some TLS endpoints reject a fragmented ClientHello
  (for example Cloudflare-fronted exits); enabling the switch prints a warning
  that all exit connections may then time out and the pool may show no healthy
  exit, so turn it off and restart the engine if exits stop connecting. The
  change applies at the next engine start.
- **Deliberately off.** Public mux and TCP Fast Open stay off; both work against
  stealth rather than for it.
- **What is not covered.** IPv6 is covered under TUN mode. Plain DNS (port 53)
  still goes outside the tunnel (D15). A MAC address is not hidden at layer 3;
  see [MAC randomization](#mac-randomization).

## MAC randomization

MAC randomization is an opt-in wrapper over NetworkManager for the one active
Wi-Fi or Ethernet profile that carries the default route. It changes only that
profile's `cloned-mac-address`; it is not an anonymity feature.

```sh
routelatch mac status
routelatch mac apply stable
routelatch mac apply random
routelatch mac revert
routelatch mac reset
```

- `stable` uses `stable-ssid` on Wi-Fi and `stable` on Ethernet, so the address is
  stable per network. `random` generates a new address for each connection.
- `status` previews the active profile, its cloned-MAC value and the live address.
  `apply` writes the value, records the exact previous value (including unset) in
  a private journal under the data directory, and reactivates the profile, so
  expect a brief reconnect.
- `revert` restores the journaled value. A failure after the write is rolled back
  to that value and the profile is reactivated. `reset` force-discards the journal
  after an explicit confirmation; use it only when the saved state cannot be
  restored through NetworkManager.
- It needs NetworkManager permission to modify settings (`settings.modify=yes`);
  RouteLatch never prompts for or escalates privileges. It refuses while TUN is
  on; the tray shows an explicit `Turn off TUN to change MAC` corrective action
  when TUN is the blocker and never turns TUN off silently. Global defaults,
  scan randomization and unrelated profiles are untouched.
- Only the layer-2 address changes. IP address, DNS, hostname, 802.1X/association
  identity and anything above layer 2 are not protected; captive portals or
  MAC-based access control may re-authenticate or reject the connection. It is
  not anonymity.
- In the tray the MAC rows sit directly under **Privacy** (status, stable/random
  apply, revert, reset); apply/revert are disabled while TUN is on/transitional
  and `Forget MAC change record` is not TUN-gated. The terminal menu has the
  same entries under `Privacy`.

## Modes and the fail-closed rule

| Mode | Behaviour |
| --- | --- |
| `targeted` (default) | Approved destinations use the pool; everything else is direct. |
| `all-proxy` | All public destinations use the pool. Loopback and private/LAN destinations stay direct so local services keep working. |
| `all-direct` | Nothing uses the pool; the listeners stay up. |
| `stopped` | Both traffic listeners close; only the management socket remains. Leave `stopped` by restarting the process. |


The fail-closed rule applies in `targeted` and `all-proxy`: if the pool
cannot serve an approved destination, the request fails with an error; pool
failure never turns into a direct connection and no hidden fallback listener
exists. The full rule and its security consequences are in
[security.md](security.md#fail-closed-behavior).
