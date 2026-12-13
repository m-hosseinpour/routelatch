# RouteLatch

RouteLatch is a local proxy client for Linux that sends only the destinations
you approve through a pool of proxy exits. It builds the official Xray core
into one static Go binary, so there is no separate Xray install. The normal
proxy modes need no TUN device and no root. An opt-in **TUN coverage layer**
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
and REALITY/Shadowsocks/VMess outbounds. `v1.26.0` is the current release: when
targeted or all-proxy still has usable exits but none has proven egress, it keeps
one persistent warning per episode (with one recovery notice), runs the existing
bounded guardian sweep on that condition without changing mode, rules, selection
or falling back direct, and asks for a cancelable confirmation before switching
to all-proxy; `status` and the tray show usable and healthy counts separately.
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
Coverage, Env proxy, Desktop proxy, Backup, Doctor and Autostart actions stay
usable during a pool check. `v1.15.0` added `pool sources`/`repoint`/
`remove-source` and the inert VMess raw/tcp host rule; `v1.14.0` added REALITY
for VLESS/Trojan and Shadowsocks/VMess outbounds through the pinned core
(SS/VMess were TCP-only in that batch; `v1.23.0` added their UDP path with the
same import limits).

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
- Health keeps three separate signals: a measured endpoint delay, a "reachable"
  view for an exit whose TCP/TLS endpoint answers, and `healthy` only after an
  egress proof. With a configured probe target the automatic cycle is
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
  `reason: pool_endpoint`, and exit health stays with `pool test` and the health
  alerts. `proposals clear --all` discards every proposal, including pending
  ones, without touching approved rules or routing.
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
  interactive menu, a tray control surface for the running app and documented
  exit codes.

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
  in this source revision needs Linux ≥5.7 with systemd and a one-time
  `sudo routelatch tun setup` that grants only the helper
  `CAP_NET_ADMIN`; the package still ships no unit, helper or maintainer script.
- Plain `routelatch run` (app/tray) needs a StatusNotifier tray host and
  permitted `pidfd_open`: Linux ≥5.3, not blocked by seccomp/EPERM. Otherwise
  use `routelatch run --headless` or the opt-in service.
- The optional desktop-proxy commands need a GNOME (`gsettings`) or KDE Plasma
  (`kwriteconfig6`/`kwriteconfig5`) session.

## Optional TUN coverage (post-v1 source revision)

TUN coverage is a layer over `targeted`, `all-proxy` and `all-direct`, not a
fifth mode. It gives programs that ignore the system proxy a path to the same
loopback listeners and the same approved-destination policy. It shipped opt-in
in the published v1.2.0 assets and stays off until the user installs and
enables it.

Prerequisites and scope:

- Linux ≥5.7 and systemd, with a working `/dev/net/tun`. The setup command is
  the only thing that runs as root and the only program that receives
  `CAP_NET_ADMIN`; the engine, tray and CLI never become root.
- One helper per machine. TUN captures **all host users'** traffic, including
  other logged-in users, so enabling it is a deliberate system-wide change.
  A per-user/per-app model is not part of this phase.
- Plain DNS (port 53) is sent **directly**, not through the pool. Non-DNS
  UDP/QUIC captured by TUN follows `udp_mode`: `on-block` (the default) sends it
  through the loopback engine and drops it when the pool/exit/payload path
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
  instead of falling back to direct. UDP follows `udp_mode` as above. A crash or
  restart of the TUN service itself opens a short fail-open window; a permanent
  kill-switch is not part of this phase. A status/tray warning shows the state.

One-time install and use:

```sh
sudo routelatch tun setup          # records the invoking uid; no root target
routelatch tun on                  # only while mode is not stopped
routelatch tun status
routelatch tun off                 # needs a running engine
```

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

If the engine is not running, `tun off` cannot reach the helper. The independent
recovery path is:

```sh
sudo routelatch tun uninstall
# or, without the CLI:
sudo systemctl stop routelatch-tun.socket
sudo systemctl stop routelatch-tun.service
```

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
an exclusive job (restart, quit-and-restore, TUN on/off) or while the engine
is loading, starting, unavailable or restarting, and a fixed reason explains
when the engine does not report `status.tun` or the configured mode is
unknown. In `stopped` mode the persisted preference can still be changed for
the next start. The interactive `routelatch menu` has `UDP status` and `UDP
mode` entries with the same three choices. Results appear as `UDP mode:
<mode>` in `Last action` and the notification, with `· 1 flow closed` / `· N
flows closed` and/or `· N pending closed` only when non-zero.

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
(`Env proxy: <mode> · applied` / `not applied`), three radio choices
`Follow desktop proxy`, `Always on` and `Off`, and a read-only managed-file view.
It never claims coverage for a process that was already running.

## Install

The current published release, `v1.26.0`, has 17 unsigned assets on the
[GitHub Release](https://github.com/m-hosseinpour/routelatch/releases/tag/v1.26.0):
four Linux tarballs (`amd64`, `arm64`, `riscv64`, `ppc64le`), four `.deb`
packages (Debian names `amd64`, `arm64`, `riscv64`, `ppc64el`), four RPM
`.spec` files, four binary RPMs (`routelatch-1.26.0-1.<arch>.rpm`) and a
`SHA256SUMS` file. `v0.1.1`–`v1.26.0` have the same 17-asset layout; the first
release, `v0.1.0`, published only the `amd64` and `arm64` tarballs plus
`SHA256SUMS`.

`v1.26.0` keeps the `v1.0.0` runtime model: plain `routelatch run` is the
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
in the notices. RouteLatch itself stays Apache-2.0; see [License](#license).

From D27 (2026-11-24), releases are built and published by the
`.github/workflows/release.yml` GitHub Actions workflow when an annotated `v*`
tag is pushed; no asset is built or uploaded from a maintainer's machine. It
verifies the pinned sing-box archives, runs the package checkers and publishes
only after every uploaded asset's name, size and SHA-256 digest matches the
build. `v1.0.1` is the first release produced this way; `v1.26.0` is the latest.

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
tar xzf routelatch-v1.26.0-linux-amd64.tar.gz
cd routelatch-v1.26.0-linux-amd64
install -Dm755 bin/routelatch "$HOME/.local/bin/routelatch"
ln -sf routelatch "$HOME/.local/bin/rlch"
```

The last command creates `rlch`, a short alias for `routelatch`. The
`v1.0.0`–`v1.26.0` tarballs and packages ship that link; older published assets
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
[packaging/README.md](packaging/README.md) for icon/menu cache notes.

Or install a package (all release packages are **unsigned**; the only
integrity check is the generated `SHA256SUMS`):

```sh
sudo apt install ./routelatch_1.25.0_amd64.deb
sudo rpm -i routelatch-1.25.0-1.x86_64.rpm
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
| Coverage | Coverage state, helper/interface status and fixed warnings, plus one `System-wide coverage (TUN)` checkbox: unchecked enables coverage, checked disables it. The toggle stays usable during jobs in other resource domains and is held only by its own transition or an exclusive restart/quit. |
| Proposals | Pending suggestions with Accept, Reject and Recheck; a hostname route also offers `Accept as domain suffix (<eTLD+1>)`, which approves the registrable domain (for example `shared.akamai.steamstatic.com` → `steamstatic.com`); `Show decided`, `Clear decided/expired`, and `Clear all proposals (including pending)` as separate single-click items. Clear-all never removes approved rules. |
| Approved rules | The approved list, newest first, with per-rule removal and details, 20 rows per page. Further pages are nested `Page n/m` submenus inside the page, not Previous/Next actions. Add a rule from the Terminal menu. |
| Direct bypass | The direct-route exception list, newest first, with one-click removal and details including whether NO_PROXY is eligible to carry the entry. Add an entry from the Terminal menu. |
| Pool | Counts, auto/pinned exit, groups `Healthy` / `Reachable · delay checked` / `Untested` / `Cooling` / `Unsupported`, each exit labelled with its measured delay, 20 rows per page with nested pages. Healthy and Reachable are ordered best delay first. Check all exits, refresh, re-rank, test selected/all usable/first 20, and remove. Imports stay in the Terminal menu. |
| Desktop proxy | Status and refresh, a `Desktop proxy (system settings)` checkbox (unchecked applies, checked restores), plus `Restore previous settings…` and `Clear without restoring…` (disable the system proxy). Clear works with or without a previous marker, while stopped, and when the proxy is already disabled; it keeps the restore point. Only GNOME (`gsettings`) and KDE Plasma (`kwriteconfig`) are supported. |
| Env proxy | Derived status (`Env proxy: <mode> · applied\|not applied`), three single-click radios `Follow desktop proxy` / `Always on` / `Off`, a Refresh status item, and the read-only managed-file view. The files carry no value and the submenu never claims coverage for an already-running process. |
| Diagnostics | Run doctor, doctor results, warnings, the log path, and the launcher proxy environment (the values `routelatch env` prints). |
| Data | Back up state now (the backup is written under the data directory). Restore and arbitrary paths stay in the CLI. |
| Settings | Start at login on/off via the XDG autostart entry, and a read-only config/path summary. |
| Advanced | Restart engine, and Terminal menu. |
| Last action | Short, sanitized result of the most recent action or job. |
| Quit | Plain quit when the desktop proxy is not applied (or is cleared). If it is applied, quit becomes the explicit restore-and-quit or keep-and-quit choice. Quit never restores the desktop proxy silently. |

Every action runs on the single click that selects it (D33). The only exception
is the D70 switch to all-proxy while `healthy` is zero: that first click arms a
cancelable `Confirm All proxy anyway` / `Cancel switch` pair in the Mode
submenu, Confirm sends the same request, and Cancel (or any other action)
clears it. Every other action has no `Confirm: …` / `Cancel` step and no
pending-action expiry, because the StatusNotifier host closes the menu on the
first click and a second step would force the user to reopen and navigate the
menu again. The explicit click is the user's decision; the menu uses clear
labels for consequences and reports the result in a notification and `Last
action`. A plain Quit is not offered
while the desktop proxy is applied (and not cleared) or unknown: the menu
shows the explicit restore-and-quit and keep-and-quit choices instead, and
reads `desktop.status` fresh before a plain-quit click. A running job does not
freeze the whole menu: each job holds only its own resource domain, jobs in
independent domains run together, and the menu shows every running job. Pool
record edits wait for a pool check, while Auto/Pin/Select exit stays usable
because it changes only the selection; proposal decisions wait for a recheck,
and every new mutation waits during a restart, a quit-and-restore or a TUN
transition.
Changing the mode, a rule, the UDP setting, the coverage toggle, the env or
desktop proxy, or starting a backup or doctor run while a pool check runs is
therefore possible, and a backup and a doctor run can run beside each other.
A second job in the same resource domain still waits for the first. Restart
and quit-with-restore are process jobs: they cannot start while any other job
runs, because that job's work would be invalidated. A manual pool probe resolves the current
policy version at dial time so the mode change does not invalidate the rest of
the scan, while the dial fence still rejects a removed exit or a route-changing
commit crossing that dial. The probe engine is shared, so a pool check and a
proposal recheck never run at the same time. Stop listening closes the probe
engine, so it
interrupts a running probe job and the job reports `Interrupted` (or a
`Pool test stopped early` result) instead of a completed check. Operations that need typed input (adding a rule, importing a
pool, diagnose, `config set`, restoring a backup) stay in the CLI;
`Terminal menu…` opens that menu in `konsole`, `gnome-terminal` or `xterm`, or
shows the exact manual command when none is installed.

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
tested for this surface; the acceptance run used Plasma 6 on X11. Starting at
login is offered only for the default data directory (a `--data-dir` session
shows why it is unavailable). Commands and lists that need a live engine are
disabled while the engine is unavailable or stopped. Dynamic labels are
sanitized and bounded, and notifications/logs carry counts, modes, short IDs
and paths, never destination hostnames, share URLs or credentials.

`Test all usable exits` runs one `pool test` batch over every usable exit in
stable pool order (a hysteria2 sidecar exit still needs an egress target); the
`Test first 20 usable` item asks the service for that smaller batch with
`--limit`. Both test forms are jobs in the pool domain and share the probe
engine. `Check all exits` is a job too: it walks the usable
pool in stable pool order with a cursor, shows progress in the job name, and
keeps other pool edits and the shared probe engine disabled until it finishes,
so a large pool can take several minutes. Auto/Pin/Select exit stays usable during the probe: it changes only the
selection in one atomic state commit, while probes target explicit exits. Mode,
rules, UDP, coverage, env/desktop, backup and proposal decisions stay usable
while it runs. The scan
order is the stored pool order; best-first applies only to the displayed
Healthy and Reachable groups. A hysteria2 exit is reached over QUIC/UDP
through the sidecar and has no honest TCP endpoint to test, so without a
configured egress target it is reported as unverified rather than checked or
cooled. The job result reads `Pool checked (T of N exits; K unverified: no
egress target)`; if no exit could be verified it reports a failure instead of
claiming a completed check. An exit
label shows the last measured TCP/TLS round trip (`· N ms`) or `· delay —`; the
`Reachable` group means its endpoint answered but egress is not proven. Nesting
one `Page n/m` menu per page keeps navigation inside the open menu but makes the
menu deeper as a list grows; the practical limit and the untested real D-Bus host
behaviour are recorded in [docs/contracts.md](docs/contracts.md) §7.3/R-31.
These pool, clear and nested-paging controls shipped in `v1.4.0`.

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
It groups commands into `Status`, `Mode & runtime`, `Pool`, `Approved rules`,
`Direct bypass`, `Proposals`, `Diagnostics`, `Data & config` and (on a desktop)
`Desktop`; every row still runs the same CLI command.

- **Type to filter.** The filter is active from the first keystroke, so there is
  no `/` to press: type `pool`, then Enter, to open the Pool group. Arrow keys
  move, Enter selects and Ctrl-C closes the menu. Without a running service the
  header says `not running — start the service or run --headless`.
- **Pick ids from the live lists.** Removing or converting a rule, removing a
  bypass entry, removing or selecting an exit, and accepting, rejecting or
  rechecking a proposal show the current records with the same ids
  (`rules.list`, `bypass.list`, `pool.list` and pending proposals from
  `proposals.list`); a manual id entry stays available when the service is not
  running.
- **VPS-friendly.** With no `DISPLAY`/`WAYLAND_DISPLAY` the tray start and the
  Desktop group are hidden, and `service status|install|uninstall` sit in
  `Mode & runtime`. `Run headless` blocks the menu until Ctrl-C by design.
- **Where is the log?** `routelatch config path` prints
  `log: .../routelatch.log` (also available under `Data & config` in the menu).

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

For a tarball install, `~/.local/bin` must be on `PATH`. Start it whichever way
fits the session:

```sh
routelatch run                 # desktop app/tray (detached, survives the terminal)
routelatch run --headless      # foreground, SSH, container or script
routelatch autostart enable    # opt-in login start for the default instance
routelatch service install     # opt-in systemd user service (server/VPS)
```

Autostart/service lifecycle, failure exits, uninstall and migration are
documented in [deploy/README.md](deploy/README.md); package contents and
upgrading from the old unit are described in
[packaging/README.md](packaging/README.md).

From source:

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
go build ./...
go test -count=1 ./...
```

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
   pinned core's surface: Shadowsocks plugins are rejected (no plugin runtime),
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
   routelatch rules add --kind domain_suffix githubusercontent.com
   routelatch rules list
   routelatch rules set-kind <rule-id> suffix   # exact domain -> domain suffix
   routelatch rules set-kind <rule-id> exact
   ```

   A rule has no port and covers all ports. An executable that resolves a name
   itself and connects to the IP is matched by IP, not by the domain rule.
   `rules list` shows the newest rule first, the same order as `state.json` and
   the tray. `rules set-kind` converts a `domain` rule to `domain_suffix` or
   back in place: it keeps the rule's id, note, origin and added time, refuses a
   conversion that would duplicate another rule, and closes connections that the
   new kind no longer matches. IP and CIDR rules keep their kind. The tray offers
   the same conversion as `Convert to domain suffix` / `Convert to exact domain`.
   A suffix rule may name a provider-controlled private Public Suffix
   List namespace such as `githubusercontent.com`, which covers every subdomain
   of that namespace. Many private PSL entries are shared registries
   (`github.io` user pages, `cloudfront.net` distributions, `s3.amazonaws.com`
   buckets), so a suffix rule there also approves independent customers' hosts.
   ICANN public suffixes such as `co.uk` remain rejected, so use the concrete
   service hostname there.

   To keep a destination **direct** instead — for example a domestic site or a
   bank that rejects a foreign exit — add it to the bypass list:

   ```sh
   routelatch bypass add example.ir
   routelatch bypass add --kind domain_suffix example.ir
   routelatch bypass add 203.0.113.8
   routelatch bypass add --kind cidr 198.51.100.0/24
   routelatch bypass list
   routelatch bypass remove <bypass-id>
   ```

   A bypass wins over an approved rule, so the same destination is direct in
   both `targeted` and `all-proxy`, and it is enforced by the router under TUN
   too. A domain bypass needs the hostname to be known (CONNECT/SOCKS, or TLS/QUIC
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
[docs/contracts.md](docs/contracts.md) §7.

Proposals stay in service memory and are never written to disk. `routelatch
proposals clear` removes only decided/expired entries after retention;
`routelatch proposals clear --all` removes every proposal, including pending
ones, and leaves approved rules and routing untouched.

## Modes and the fail-closed rule

| Mode | Behaviour |
| --- | --- |
| `targeted` (default) | Approved destinations use the pool; everything else is direct. |
| `all-proxy` | All public destinations use the pool. Loopback and private/LAN destinations stay direct so local services keep working. |
| `all-direct` | Nothing uses the pool; the listeners stay up. |
| `stopped` | Both traffic listeners close; only the management socket remains. Leave `stopped` by restarting the process. |

The fail-closed rule applies in `targeted` and `all-proxy`: if the pool cannot
serve an approved destination — empty pool, every exit cooling down, or a failed
dial — the request fails with an error. Pool failure does not turn into a direct
connection, and no hidden fallback listener exists.

## Security and privacy

- **Public exits are untrusted.** An exit can observe and modify traffic that
  passes through it and sees destination names and any plaintext HTTP. Do not
  send sensitive traffic through an exit you do not trust.
- **No HTTPS interception.** TLS verification stays on, no root CA is installed
  and no certificate is bypassed. An absolute-form `https://` request is refused
  as `unsupported` rather than proxied or decrypted.
- **Any local process can use the listeners.** They are loopback-only and
  unauthenticated by design. Another process or user on this machine can send
  traffic through your pool; this is not an access-control boundary.
- **Management is separate.** State changes go through a Unix stream socket with
  mode `0600` in a `0700` directory, protected by a same-uid `SO_PEERCRED`
  check. That protects against other users, not against root or another process
  running as you.
- **DNS is unchanged.** Direct destinations use your system resolver. A hostname
  sent through the pool is resolved at the exit (only the exit server's own name
  is resolved locally), so the exit and its resolver see that name.
- **No access log.** Destinations carried through the app are not written to the
  log, state, config, backups or a proposal history. What is stored is the
  approved list, pool records (including credentials), health summaries and
  configuration, in private `0600` files. Proposals live only in the running
  process's memory and disappear on restart.
- **Default egress-proof targets.** A new configuration enables
  `tls://cloudflare.com:443` and `tls://www.gstatic.com:443` so a pool check can
  prove real egress and mark an exit `healthy`. A probe completes a TLS
  handshake with the target name and system roots; it sends no HTTP request and
  no body, and the name is resolved at the exit, not locally. Each scanned or
  re-verified exit therefore contacts those two endpoints; the same targets feed
  the 15-minute rechecks and the fast promotion path. This is a documented, visible default,
  not a hidden third-party destination: `routelatch config set probes.targets ''`
  clears both (key and value are separate arguments; other `probes.*` keys take
  their value the same way), and an explicitly empty list stays empty. A change to
  a `probes.*` key is stored immediately, but the running prober keeps its startup
  value until the service or app is restarted.
- **Diagnostics propose, never apply.** Only eligible direct failures create
  proposals; the failed request is not replayed and no rule changes without your
  confirmation. An unapproved HTTPS hostname that accepts TCP but stays silent
  through the TLS handshake for 10 seconds is submitted for the same independent
  check without touching the running tunnel; when the probe reproduces the
  silence, a proposal is created, while certificate, TLS-alert, HTTP-status and
  EOF outcomes stay non-evidence. Diagnosis and proposals exist only in
  `targeted` mode: `all-proxy` and `all-direct` create no proposals and reject
  `diagnose`/`recheck` with `policy_denied`. A destination that exactly matches
  a pool exit's `server` address (hostname or IP, any port) is rejected with
  `reason: pool_endpoint`; a stale proposal for that destination cannot be
  accepted, and a suffix acceptance that would cover an exit server is refused
  while the exact acceptance stays available. Proposal acceptance therefore
  never targets pool infrastructure.

RouteLatch cannot make you anonymous, and it cannot protect traffic that never
reaches its listeners or log data produced by your OS, resolver, firewall or
other software.

## What it does not cover

- **No device-wide capture by default.** Only traffic sent to RouteLatch's
  listeners is affected unless you opt in to TUN coverage. A program reaches
  those listeners only if it uses the system proxy setting, was started by
  `routelatch exec`, or started after the managed proxy environment was applied;
  a program that ignores `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY` is not routed,
  and neither is one that was already running before the environment was
  written. The opt-in TUN helper (D29/R16) is available since v1.2.0 via
  `sudo routelatch tun setup`; v1.1.0 and earlier assets do not contain it.
- **UDP pilot is on by default (`on-block`) and accepted with limits.** `udp_mode`
  has three values and defaults to `on-block`: `on-block` serves non-DNS UDP through the
  engine and blocks or drops it when the pool, exit, pin or payload limit cannot
  carry it; `on-fallback` serves it the same way but falls back to direct with a
  fixed warning; `off` refuses SOCKS5 `UDP ASSOCIATE` with `0x07` and sends TUN
  UDP direct. In `on-block`/`on-fallback`, approved destinations follow the same
  policy as TCP, while local/LAN and DNS port 53 stay direct; `BIND` is always
  refused. Coverage is the SOCKS5 listener plus the optional TUN route, with
  VLESS (plain/XUDP, and Vision with the `xtls-rprx-vision-udp443` flow), Trojan,
  Shadowsocks (AEAD/SS2022 methods only, no plugins) and VMess (`alterId = 0`,
  allowed ciphers only) through the pinned core, SOCKS5 exit nodes through our
  own UDP ASSOCIATE adapter, and hysteria2 through the local sing-box sidecar's
  `mixed` inbound. UDP-aware applications can point
  at the SOCKS5 listener directly (or use `routelatch env socks on` to make
  `ALL_PROXY` do it); browsers do not use SOCKS5 for QUIC, so **browser QUIC is
  only covered by TUN**. VLESS and Trojan carry UDP over
  `raw`, `tls`, `ws` and `grpc` on IPv4 and IPv6 in the loopback matrix. Caps are
  1472 bytes on IPv4 / 1452 on IPv6 for the pool path, 64 queued datagrams per
  flow, 1024 TUN flows, 2048 global and 256 per-association engine flows, 512
  associations per peer, and a 120-second idle timeout; capped or oversized drops
  are counted (ordinary direct LAN/DNS paths are not capped). Honest limits: a
  real pool exit may block or rate-limit UDP; the 2026-11-30 10-exit sample
  carried no UDP (0/10), while the first 2026-12-06 R43-1 sample is invalid as
  provider evidence because its v1.21.2 build dropped pooled replies (fixed in
  `v1.23.0`). The second 2026-12-06 sample (R43-1b, `v1.23.0`) carried STUN, NTP
  and a QUIC H3 handshake through one Shadowsocks AEAD exit and NTP through one
  VMess exit over the SOCKS5 UDP path; those are the only real-exit UDP claims,
  and the TUN path, Trojan, VLESS, SS2022,
  SOCKS5 exits, IPv6 and a deployed hysteria2/QUIC provider remain unproven.
  A privileged UDP/443 bind is loopback runtime-proven in R43-5; a real exit is
  unproven. XHTTP is loopback-proven for
  flow-empty VLESS/Trojan over H2 TLS/REALITY/H3 (R43-3), a Vision flow over
  XHTTP stays a UDP capability gap, and real-exit XHTTP is unproven. H3 requires
  ALPN exactly `["h3"]` — a core/config rule, not product validation — so a
  multi-entry ALPN negotiates H2 and is not H3-proven; H3 uses Go TLS
  so `fp`/uTLS does not apply there; ECH/ESNI and unknown QUIC
  versions are matched by IP/CIDR only; per-app/per-UID routing is out of scope;
  a TUN service restart opens a short fail-open window; and there is no MITM, root
  CA or system DNS change. To turn the pilot off, set `udp_mode=off`. The published
  v1.8.0 assets include the pilot, its CLI/tray/menu controls and the private-PSL
  suffix rules.
- **No system DNS change** and no fake DNS.
- **No LAN listener and no authentication.** Sharing the proxy across a network
  is not supported.
- **No Windows, macOS, Android, 32-bit Linux or GUI** in v1; Linux is the only
  supported platform. TUN is the only system-wide capture path;
  TPROXY/nftables/cgroup capture, per-app/per-UID routing, ICMP proxying and
  non-TCP/UDP protocols are not supported, so "maximum coverage" means proven coverage on
  the supported Linux paths, not a claim for another platform or capture method.
  No apt/dnf
  repository or package signing; the published `.deb` and RPM files are
  unsigned.
- **No automatic system-wide "covers everything" mode.** `all-proxy` keeps the
  documented loopback/private exception; the opt-in TUN coverage layer
  (D29/R16, v1.2.0+) sits on top of the existing modes rather than adding a
  fifth mode. Plain DNS remains direct. Non-DNS UDP through TUN is proxied in
  `on-block`/`on-fallback` (direct in `on-fallback` when the engine is down) and
  direct in `off`; the loopback matrix proves VLESS/Trojan over `raw`, `tls`,
  `ws`, `grpc` and XHTTP (H2 TLS/REALITY/H3, R43-3), plus SOCKS5 and hysteria2
  sidecar UDP, but real public exits remain outside that evidence (R16-J-5
  carried 0/10). The pilot is
  accepted with these limits and published since v1.5.0, on by default with
  `udp_mode=off` as the rollback; v1.6.0 adds the CLI/tray/menu controls,
  v1.7.0 adds suffix rules for private PSL namespaces, and v1.8.0 adds the pool
  availability guard and durable alerts.
  DNS-through-pool remains separate design work (D30/R16-I-1) with its own
  independent switch and will not silently change the routing mode.

## Verified status

The current acceptance suite
([`internal/acceptance/`](internal/acceptance/README.md)) drives the shipped
binary as a real process against loopback-only fixture exits and peers. The
2026-11-30 run after R16-J-6 was green: `go test -count=1 ./...` (the acceptance
package took 118.459 s), `gofmt -l internal cmd`, `go build ./...`,
`go vet ./...`, and
`go test -count=1 -race ./internal/engine ./internal/frontend ./internal/control
./internal/tun`, plus the real-sidecar test when `dist/singbox` is present (it
skips cleanly
otherwise). NOTE means a gated or impossible check, not a pass; the
gated tests stay skipped unless a real desktop or authorized user-manager check
is enabled.

Packaging for v1.4.0 was built and published by the `Release` workflow run
`46147968895` from the annotated tag `v1.4.0` (object
`bc2a31965668f79c1a14e90a4813b24a875cec65`) on commit `14e8040`, whose pre-tag
CI run `46147534900` succeeded. The public release `v1.4.0` (`id 461570166`,
neither a draft nor a prerelease, published 2026-11-28T13:13:49Z) has
17 assets: four tarballs, four unsigned `.deb` files, four spec files, four
binary RPMs and `SHA256SUMS`. The tag-push CI run `46147969068` later failed in
a test-only process-wide fd-count check; the shipped artifacts, their checksums
and this release are unchanged, and the test-only fix `2b838da` is not part of
the released binaries. `scripts/check-package.sh` and
`scripts/check-artifact.sh` passed in the release pipeline at the revision,
including the check that the package contains **no systemd unit, autostart
entry or maintainer script**.
Only `amd64` was executed; `arm64`/`riscv64`/`ppc64le` were cross-built and are
runtime-untested.

The optional TUN helper was tested from the built binary only in a disposable
privileged Docker/systemd container with an isolated network namespace:
`tun setup` produced the root-owned units/config/tmpfiles entry and binary, the
socket was `0600` owned by the engine uid, a second setup was a no-op, a
container restart recreated `/run/routelatch-tun` from tmpfiles, `tun on` built
the dual-stack link and routes, `tun off` removed them, stopping the socket and
service without the engine removed coverage, an injected `systemctl enable`
failure rolled back the new files and disabled the socket, and `tun uninstall`
removed only the helper files. No host service, route, DNS, firewall or desktop
setting was changed. The R16-H acceptance at `7ff128c` passed 158/158 TUN
scenario checks and repeated `scripts/check-package.sh`/`check-artifact.sh`
(no unit, tmpfiles, helper, autostart or maintainer script in the package);
A17 is accepted with limits. A real KDE Plasma/X11 run verified the
helper-missing/off/error tray surface, while the active/starting/conflict/
incompatible/unknown states were rendered by an unchanged tray against a
fake status peer. Panel contrast was measured on that real Plasma 6.6.7/X11
BreezeDark panel (`#202326`): **PASS**, with a minimum core contrast of 4.21:1
across the helper-missing/off, error/desired-on and fake
off/error/active/starting/conflict states. A synthetic light-panel composite
(not a real light-theme run) is a caveat: the white mark is 1.14:1 on `#eff0f1`
and 1.03:1 on `#fcfcfc`, below 3:1, though the blue body and enclosed mark keep
the silhouette identifiable. No light-theme rendering, translucency, hover or
theme recolouring was tested, and no product change was made. TUN-active
enable/disable from the real tray, the active icon (green `46,160,67`),
`state=on/desired=true`, the `rl-tun0` dual-stack link with its half routes,
route/DNS restore and helper uninstall were verified on one Plasma/X11 host
(product run at `6f51554`, evidence commit `39c6c4f`); the menu actions were
D-Bus events, not physical pointer or panel clicks, no panel screenshot was
taken, and no public traffic was sent. Wayland/GNOME, Login/autostart
auto-enable and `arm64` runtime remain unverified, and this is not end-to-end
public coverage.

The R16-J-3 TUN UDP path was exercised in a disposable privileged container
(Ubuntu 26.04, Docker 29.10.1, kernel 7.0.0-44) with the real pinned TUN core,
engine and a loopback VLESS fixture exit; no host or public traffic was used.
Approved UDP and approved QUIC SNI reached the pool exit in about 2 ms. An
engine `SIGKILL` dropped UDP in `on-block` (blackhole route after 643.7 ms,
three blocked datagrams counted) and switched to direct in `on-fallback`
(976.0 ms); recovery restored proxied. First non-QUIC datagrams took a 0.722 ms
median and DNS/53 0.569 ms, and DNS stayed direct with the engine dead.
Details and limits are in `spike/tun/R16-J-3-UDP-TUN.md`; this is a local
fixture, not proof of destination delivery or a real-pool result (R-32/J-5).

The R16-J-6 A18 run executed all 20 acceptance rows: the loopback and
container-gated matrix, all-proxy routing, oversize payloads in both families,
TUN disable/enable with an active flow, D21 canary coverage, association and
flow caps, and a bounded many-source flood that released afterward. It found no
product defect and changed no product code. The real-pool sample remains
negative (10 exits, 30 synthetic datagrams, 0 carried), so A18 is accepted with
that documented limit, not as real-exit UDP coverage; details are in
`spike/tun/R16-J-6-A18-ACCEPTANCE.md` and
`spike/tun/evidence/r16j6-2026-11-30/`.

`v1.2.1` closes the R-28 status-visibility gap found after v1.2.0. For 60
seconds after an approved egress dial fails with kind `exit_unreachable`,
top-level `routelatch status` shows the fixed warning
`recent approved egress dial failed; traffic remains fail-closed with no direct fallback`;
the next successful approved pool dial clears it. Health, ranking, cooldown,
routing and persisted state do not change. `tun status` and the tray Coverage
menu stay coverage-only and do not show this warning. `handshake_rejected` and
`timeout` are excluded because a destination failure or stall can produce them,
so a genuine exit-dial timeout is indistinguishable from a destination stall and
is unrecorded. The warning is process-local (it does not survive a restart).
The off-link runtime check covered one break shape (`default → dummy0`) on
`amd64` headless, so no tray icon was observed.

Beyond the default suite, the Linux build was historically exercised on real
system components and gated loopback checks: the old packaged unit under a real
`systemd --user` manager (start/stop/restart, port collision, SIGKILL restart),
corrupt state under an isolated temporary unit, real KDE Plasma desktop-proxy
set/restore/conflict/crash recovery, a limited public-exit case across four
exits, WS/gRPC/XHTTP transports over TLS, a gated 30s single-tunnel WS/TLS
reuse check, a gated hysteria2 traffic check plus a separate
`RL_ACCEPT_HYSTERIA2_OBFS_TEST` cell (salamander and gecko), a rerun of both
hysteria2 cells against the `bin/sing-box` sidecar from the published v0.1.2
linux-amd64 tarball (byte-identical to the pinned official archive), an
`x86_64` RPM payload install-and-execute check, and automatic start-up after a
real reboot with state and desktop-proxy settings intact. The old unit
lifecycle/corrupt-state cells were retired with the packaged unit; the opt-in
`service install` path is covered by fake-manager unit tests, and a real
install/uninstall/rollback and linger remain unverified on this host. The
desktop-proxy test changes a real desktop setting and is opt-in.

Three different kinds of gap are kept separate:

- **Outside v1 by design, not untested:** ECH, mKCP, HTTPUpgrade and
  general mux are unsupported by the product; the UDP pilot only allows XUDP on
  its own UDP path. REALITY is supported for VLESS/Trojan outbounds over raw,
  gRPC and XHTTP (decision 2026-12-02), and Shadowsocks/VMess outbounds are
  supported through the pinned core (decision 2026-12-02), not gaps. Their
  deliberate limits: SS accepts only the pinned core's AEAD/SS2022 methods and
  rejects every plugin; VMess accepts only `alterId = 0` and the `auto`,
  `aes-128-gcm` or `chacha20-poly1305` ciphers, rejecting `security: none` and
  unknown ciphers instead of changing them silently. Their UDP path is enabled
  by the narrow 2026-12-06 D58 amendment (R43-2): Shadowsocks uses a separate
  per-packet UDP socket and VMess a UDP command on its stream (mux.cool/XUDP
  for non-53/443, plain UDP for 53/443; no public mux or `xudpConcurrency`).
  TCP import limits are unchanged; an SS/VMess server with UDP disabled normally
  yields an ambiguous timeout, so `on-block` drops it as `blocked_pool` without
  a capability-cache entry and `on-fallback` sends it direct with the fixed
  warning. Windows and GUI are
  later milestones that need a new decision; UDP is a post-v1 pilot
  (D42/D44/R16-J), implemented at the SOCKS/engine, TUN and transport/exit
  levels and accepted with limits in this source revision (A18/R16-J-6). TUN
  coverage was moved from "undefined later milestone" to the
  post-v1 R16 plan (D29) in 2026-11-26; its service, engine connection, CLI,
  tray surface and privileged setup are implemented in this source revision and
  shipped opt-in in v1.2.0 ([release 460485888](https://github.com/m-hosseinpour/routelatch/releases/tag/v1.2.0))
  and remains in the published releases (v1.5.1 id `463090665`, v1.6.0 id
  `463342326`, v1.7.0 id `463567620`, v1.8.0 id `463882232`).
  R16-H accepted A17 with the environmental limits listed above; DNS-through-
  pool remains later design work (D30/R16-I-1). The UDP pilot still lacks real
  public-exit evidence (J-5: 0/10) and a deployed hysteria2/QUIC run; the
  isolated loopback hysteria2/QUIC and privileged UDP/443 run is R43-5.
  Real-exit XHTTP, ECH-only identity and per-app routing remain limits (XHTTP
  loopback is proven in R43-3). The
  UDP pilot and its control surface are both in the published v1.8.0 artifacts.
- **Implemented but not yet exercised:** long hysteria2 sessions.
- **Deferred by user decision (2026-11-21), or not yet proven by us:**
  arm64/riscv64/ppc64le runtime execution (deferred; only amd64 is exercised, the
  others are cross-build only, so near-term product evolution stays on amd64), a
  real GNOME session (deferred, low priority; the desktop test ran on KDE), a
  real install plus running service under an RPM (the payload ran in a disposable
  container without systemd), and real public-exit scale (A04/A06 at scale plus
  the other items in the remaining evidence group), which is authorized as the
  next batch on an isolated instance but not executed yet. A01 clean-machine
  install was accepted on 2026-11-21 from user attestation: they removed the local
  build and installed the released v0.1.2 `.deb`, which worked. We did not run a
  clean-environment test ourselves.

The project is a working Linux v1, not a finished multi-platform product.

## Documentation

The design documents are written in Persian; the public entry points are in
English:

- [Requirements and decisions](docs/requirements.md)
- [Architecture and security design](docs/architecture.md)
- [Technical and security contracts](docs/contracts.md)
- [Research and evidence](docs/research.md)
- [Implementation plan and open work](docs/implementation-plan.md#open-work)
- [Acceptance suite notes](internal/acceptance/README.md)
- [Documentation index](docs/README.md)
- [Contributor guidance](CONTRIBUTING.md) and [security policy](SECURITY.md)
- [Repository rules for work in this tree](AGENTS.md)

## License

RouteLatch is licensed under the **Apache License, Version 2.0**. The full text
is in [`LICENSE`](LICENSE); project attribution is in [`NOTICE`](NOTICE). The
binary also includes third-party Go modules under MIT, BSD-2/3-Clause,
Apache-2.0, MPL-2.0 and LGPL-3.0 licenses. Exact versions, notices and license
texts are in [`THIRD-PARTY-NOTICES.md`](THIRD-PARTY-NOTICES.md); the audit
method and the MPL-2.0/LGPL-3.0 obligations are documented in
[docs/licensing.md](docs/licensing.md).

A release package may also include `bin/sing-box`, an unmodified, separately
shipped GPL-3.0-or-later executable (pinned v1.14.4) used as a second proxy
runtime. It is an independent program, not linked into RouteLatch; the full
GPL-3.0 text, the verbatim upstream `LICENSE` with its added naming clause and
the written source offer are in
[`THIRD-PARTY-NOTICES.md`](THIRD-PARTY-NOTICES.md), with the compliance
assessment (not legal advice) in [docs/licensing.md](docs/licensing.md). Shipping
it does not change RouteLatch's Apache-2.0 license.

RouteLatch is not an official Xray client and does not imply affiliation with
XTLS.
