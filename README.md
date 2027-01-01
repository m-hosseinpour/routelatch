# RouteLatch

RouteLatch is a local proxy client for Linux that sends only the destinations
you approve through a pool of proxy exits. Xray-native exits run in a separate
managed Xray process that RouteLatch installs automatically from the verified
release channel when it is missing; the optional TUN helper keeps its own
pinned and patched Xray core. You import
share links (VLESS, Trojan, Shadowsocks, VMess, SOCKS5 or hysteria2), approve
destinations by domain, domain suffix, IP or CIDR, and pick a mode. The normal
proxy modes need no TUN device, no root and no system-wide proxy change; an
opt-in **TUN mode** extends the same policy to programs that ignore
the proxy settings. In the default `targeted` mode, approved destinations go
through the pool and everything else stays direct. If no exit can serve an
approved destination, the connection fails: RouteLatch never silently falls
back to direct for approved traffic.

## Status

`v3.3.0` is the current public release: 17 unsigned assets on the
[GitHub Release](https://github.com/m-hosseinpour/routelatch/releases/tag/v3.3.0)
(four Linux tarballs, four `.deb` packages, four RPM `.spec` files, four binary
RPMs and `SHA256SUMS`). This minor release makes the D85/D86 diagnostic HTTP
probes follow bounded eligible redirect chains, so direct 403/451 and
TLS-blocked failures behind a redirect (such as `labs.google.com` redirecting to
`labs.google`) still produce a pool-confirmed proposal for the original hostname
(D93/A34), without HTTPS interception, user-request replay or routing-policy
changes. The project is a
working Linux v1, not a finished multi-platform product. Only `amd64`
has been executed in testing; `arm64`,
`riscv64` and `ppc64le` are built but runtime-untested. TUN mode shipped
opt-in in `v1.2.0`; the UDP pilot has been on by default since `v1.5.0` and can
be rolled back with `udp_mode=off`. See
[verified status](docs/security.md#verified-status) for the evidence behind
that statement and [release history](docs/usage.md#release-history) for the
version-by-version detail.

## Features

- Loopback-only HTTP (`127.0.0.1:8317`) and SOCKS5 (`127.0.0.1:8318`)
  listeners, configurable but restricted to `127.0.0.1` or `::1`.
- One approved-destination list with exact domains, domain/subdomain rules, IPs
  and CIDRs, plus a direct `bypass` list for destinations that must never use
  the pool.
- Pool ranking with cooldowns and three separate health signals: measured
  tcping endpoint delay, an endpoint-answered "reachable" view, and `healthy`
  only after a proven real-delay egress check. The pool commands are
  `pool tcping` (endpoint TCP/TLS latency) and `pool real-delay` (configured
  egress targets, or one explicit `--target` from the CLI, terminal menu or the
  tray's `Test real delay with a target…` dialog). A bounded automatic sweep keeps retrying when no
  exit is usable, without changing mode, rules or live connections.
- Import from share links, link files, subscription URLs and v2rayN exports.
  Records that fail validation stay quarantined and are never dialed.
- Diagnostics that write **proposals** only; adding or removing a route needs
  your confirmation, and a failed request is never replayed. Rejecting a
  proposal **forever** (`proposals reject --permanent`, tray `Reject forever`,
  or the notification button) stores an explicit entry in `state.json` (and
  backups) so that destination or rule is not proposed again; automatic
  diagnostics refuses it with `permanently_rejected` before probing, manual
  `diagnose` reports its attempts without creating a proposal, `proposals list`
  shows a separate permanent-rejection list, and `proposals un-reject`/tray
  `Allow again` removes it. Clear operations never delete that explicit list
  (D92). Automatic proposals
  skip IP-literal destinations (`ip_literal`) because an address alone has no
  durable identity; an explicit `diagnose ip:port` can still create an IP
  proposal, which can show a passive TUN DNS display hint such as
  `example.com (203.0.113.5:443)` or `203.0.113.5:443 (IP only)`. Hints are
  ephemeral, never persisted, not evidence, and accepting still approves the IP.
  A direct HTTP 403/451 on an unapproved hostname:443 in `targeted` mode creates
  a route proposal only after the fixed minimal `GET /` probe (and its bounded
  redirect chain) through the current pool selection returns an accessible
  final non-403/451 status; the probe carries no cookie/auth/query/body or user
  request, and pool confirmation never changes selection, health or ranking
  (D85). A direct TLS handshake interrupted by a transport timeout, EOF, reset
  or premature close after TCP connects is similarly pool-confirmed before
  creating a `direct_tls_blocked` proposal (D86); TLS alerts,
  certificate/protocol/version errors and malformed records remain
  non-evidence. Both probes follow up to three eligible HTTPS:443 redirects
  with fresh TLS and GET-only, never query/fragment/userinfo; invalid,
  ineligible, looped or over-limit redirects are unconfirmed non-evidence, and
  the proposal destination stays the original hostname (D93).
- Optional GNOME/KDE desktop-proxy integration and a managed proxy environment
  for new processes (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY`, `NO_PROXY`, with
  Git/npm/pip layers and an optional APT/DNF5 helper).
- An opt-in **UDP pilot** (`udp_mode`, default `on-block`) for SOCKS5 UDP
  ASSOCIATE and TUN-captured non-DNS UDP, with documented per-protocol limits.
- An independent opt-in **DNS through the pool** switch (`dns on|off`) for
  TUN-captured plain DNS, using your own IP-literal or ASCII hostname DoH
  resolver over the same pool; it does not change modes, rules, UDP routing or
  system DNS. Hostname resolvers are resolved only at the exit, an optional
  `dns.resolver_server_name` overrides TLS/HTTP identity for IP-literal
  resolvers, and up to three bounded redirects are followed fail-closed.
- Tray desktop notifications for each new pending proposal with buttons for the
  same enabled actions (Accept, Accept as domain suffix when offered, Reject,
  Reject forever, Recheck); the live proposal destination is shown only in that transient
  notification and is never logged or persisted by RouteLatch (D87). The new-proposal notification carries the freedesktop `transient=true`
  hint so a compliant host discards it instead of keeping it in history; the
  host notification daemon still receives the text, may ignore the hint, and
  owns its own history.
- A CLI with `--json` output, a type-to-filter terminal menu, a tray control
  surface and documented exit codes. Offline `doctor`, `backup` and `restore`
  work without a running instance.
- The tray covers the app's runtime, data and config operations: add rules and
  bypass entries, add/import exits and manage sources, `Test real delay with a
  target…`, diagnose, backup/restore with a file picker, DNS resolver and
  server-name dialogs, env SOCKS/package-manager helper, TUN helper
  install/removal, updates and non-secret advanced settings. Text/file input
  uses native `kdialog`/`zenity` dialogs with fixed argv; privileged helper
  setup uses a system authorization dialog (`pkexec --disable-internal-agent`)
  rather than a terminal. Only service/`--headless` conversion, `service`
  management, arbitrary `exec`, and desktop-entry management stay in the CLI or
  Terminal menu; `Terminal menu…` remains as a fallback.
- A desktop menu entry in the packages and tarball, plus
  `routelatch desktop entry install|status|remove` for a user-only install.
- Opt-in TUN mode, installed once with `sudo routelatch tun setup` or from the
  tray TUN menu via a system authorization dialog.
- All Xray-native exits (TCP, UDP, TUN and DNS-through-pool) use a managed
  external Xray process, calendar-coded `26.12.22` or newer; there is no
  embedded routing-engine fallback or `engine.external` setting. A missing
  mandatory binary is auto-installed at startup from the verified release
  channel, with fail-closed Xray-native exits and bounded background retry when
  offline or invalid.
- Opt-in MAC randomization for the active Wi-Fi/Ethernet NetworkManager profile
  (layer 2 only).

The detailed behaviour of each feature is in the [usage guide](docs/usage.md).

## Requirements

- Linux on `x86_64` or `aarch64` for the supported runtime. Local packaging
  also cross-builds `riscv64` and `ppc64le`; those are runtime-untested.
- Go 1.27.4 (the version pinned in `go.mod`) only if you build from source.
  Set `GOTOOLCHAIN=local`.
- No root, TUN, firewall change or system-wide proxy setting is needed for the
  normal proxy modes. TLS verification uses the host CA bundle; RouteLatch does
  not install a root CA.
- The optional TUN layer needs Linux >=5.7 with systemd and a one-time helper
  install (`sudo routelatch tun setup` or the tray's `Install/repair TUN
  helper…` system-auth action). The tray needs a StatusNotifier host and
  permitted `pidfd_open` (Linux >=5.3); otherwise use `run --headless`. Native
  tray input/file dialogs need `kdialog` or `zenity` on `PATH`; tray helper
  setup needs `pkexec`/polkit and has no silent terminal fallback.
- The optional desktop-proxy commands need a GNOME or KDE Plasma session.

## Install

Verify a download before unpacking it. From the directory holding the file and
the release's `SHA256SUMS`:

```sh
sha256sum --check --ignore-missing SHA256SUMS
```

From a tarball:

```sh
tar xzf routelatch-v3.3.0-linux-amd64.tar.gz
cd routelatch-v3.3.0-linux-amd64
install -Dm755 bin/routelatch "$HOME/.local/bin/routelatch"
ln -sf routelatch "$HOME/.local/bin/rlch"
```

Or install a package (all release packages are **unsigned**; the only
integrity check is the generated `SHA256SUMS`):

```sh
sudo apt install ./routelatch_3.3.0_amd64.deb
sudo rpm -i routelatch-3.3.0-1.x86_64.rpm
```

Full installation paths, desktop menu and icon setup, source builds, package
layout and the upgrade from the old packaged unit are in
[Installing RouteLatch](docs/usage.md#install).

## Quick start

1. Start RouteLatch. On a desktop, plain `run` starts the app/tray and returns
   once it is ready; in a terminal, SSH session or container use the foreground
   engine:

   ```sh
   routelatch run              # desktop app + tray
   routelatch run --headless   # foreground terminal/SSH/container
   ```

2. Import one or more exits:

   ```sh
   routelatch import link 'vless://<uuid>@203.0.113.10:443?security=tls#name'
   routelatch import file ~/my-nodes.txt
   routelatch import subscription https://example.com/subscription
   ```

3. Approve the destinations that may use the pool, or keep a destination
   direct with the bypass list:

   ```sh
   routelatch rules add api.example.com
   routelatch rules add --kind domain_suffix example.com
   routelatch rules add --kind domain_suffix developers.googleapis.com  # stores googleapis.com
   routelatch bypass add example.ir
   routelatch rules list
   ```

   A `domain_suffix` rule is stored on the registrable domain (eTLD+1) by
   default; `--narrow` keeps the typed host (see
   [approved destinations](docs/usage.md#quick-start)).

4. Select a mode. `targeted` is the default, so this step is only needed after
   a change:

   ```sh
   routelatch mode targeted
   ```

5. Point programs at the proxy. For a single child process use
   `routelatch exec -- curl https://api.example.com/`; `routelatch env` prints
   the four proxy variables, and programs can also use HTTP proxy
   `http://127.0.0.1:8317` or SOCKS5 proxy `127.0.0.1:8318` directly. To give
   new processes the variables automatically, or to apply the optional desktop
   proxy, see the [usage guide](docs/usage.md#proxy-environment-for-apps) and
   [desktop proxy steps](docs/usage.md#quick-start).

On a desktop, the tray exposes the same operations: `Add rule`/`Add bypass`,
`Add exit`/`Import source` and `Sources`, `Test real delay with a target…`,
`Diagnose destination…`, `Restore backup…`, DNS resolver/server-name dialogs,
TUN/env helper install/removal via a system authorization dialog, and the
non-secret advanced settings. These need `kdialog` or `zenity` (and
`pkexec`/polkit for helper setup); conversely, switching the running app to a
service or `--headless`, managing the service, `exec` and desktop-entry
management stay in the CLI/`Terminal menu…`. The GNOME/Wayland GUI and a live
polkit prompt were not exercised in this implementation batch.

Check health and configuration with `routelatch status`, `routelatch doctor`,
`routelatch pool list` and `routelatch config get`. `routelatch help` prints
the full command list, and `routelatch help <command> [<subcommand>]` prints
that command's arguments, flags, defaults and behaviour.

## Modes and fail-closed behaviour

| Mode | Behaviour |
| --- | --- |
| `targeted` (default) | Approved destinations use the pool; everything else is direct. |
| `all-proxy` | All public destinations use the pool. Loopback and private/LAN destinations stay direct so local services keep working. |
| `all-direct` | Nothing uses the pool; the listeners stay up. |
| `stopped` | Both traffic listeners close; only the management socket remains. Leave `stopped` by restarting the process. |

Changing mode closes connections that no longer match the new policy,
including in-flight dials. In `targeted` and `all-proxy`, pool failure never
turns into a direct connection for approved traffic, and no hidden fallback
listener exists. The full rule is in
[Fail-closed behaviour](docs/security.md#fail-closed-behavior).

## TUN mode

TUN mode is an opt-in layer over `targeted`, `all-proxy` and `all-direct`,
not a fifth mode. It gives programs that ignore the system proxy a path to the
same loopback listeners and the same approved-destination policy. It shipped in
`v1.2.0` and stays off until you install and enable it. The setup command is
the only part that runs as root and the only program that receives
`CAP_NET_ADMIN`; the engine, tray and CLI never become root. TUN captures all
host users' traffic, so enabling it is a deliberate system-wide change. Plain
DNS (port 53) stays direct by default; the independent opt-in `dns` switch can
route it through the pool instead. Non-DNS UDP follows `udp_mode`. Passive
observation of those direct DNS replies can label IP proposals with a
display-only name (D78), never changing DNS routing; it applies only while the
`dns` switch is off. With the engine gone, TUN keeps its routes and TCP fails
closed instead of falling back to direct. Upgrading RouteLatch does not replace
the root-owned helper; re-run `sudo routelatch tun setup` (or the tray's
`Install/repair TUN helper…` action) after an upgrade so
the helper matches the new binary.

```sh
sudo routelatch tun setup          # one-time, records the invoking uid
routelatch tun on                  # only while mode is not stopped
routelatch tun status
routelatch tun off                 # needs a running engine
```

The tray's TUN menu exposes the same helper install/removal through
`Install/repair TUN helper…` / `Remove TUN helper…` using the system
authorization dialog (`pkexec`) with a fixed argv and the configured SOCKS
listener; both actions require known TUN off/error/unavailable status, installer
jobs also require a known configuration so the helper never fixes a default
listener silently, and neither action turns TUN off silently. A `--data-dir`/headless session can keep using the
CLI commands.

Prerequisites, the recovery path, unit limits and the full UDP/TUN interaction
are in [TUN mode](docs/usage.md#optional-tun-coverage-post-v1-source-revision).

## DNS through the pool

Plain DNS captured by TUN stays **direct** by default. An independent opt-in
`dns` switch can route it through the same pool using a DoH resolver you
supply (an IP-literal or ASCII DNS hostname `https` URL; there is no default
resolver). It is not a routing mode and does not change rules, bypass, exit
selection, `udp_mode` or system DNS. The `v1.30.0` release adds hostname
resolver URLs resolved only at the exit, the optional server-name override and
bounded redirects. The resolver is explicit
configuration: only `config get` displays the resolver URL or optional
`dns.resolver_server_name` override; `config set` omits both, and status, tray,
logs, diagnostics and helper output show neither. The tray's DNS menu can set
both values through native dialogs (empty server name clears it) without
showing them in labels, results, logs or notifications. The resolver sees each query
name. With an IP-literal resolver the exit sees only TLS to the resolver IP
(unless a server-name override sets SNI/Host); a hostname resolver is resolved
only by the exit, so the exit sees the resolver hostname/SNI and never resolves
it locally or through system DNS.

```sh
routelatch config set dns.resolver https://203.0.113.10/dns-query
routelatch config set dns.resolver_server_name resolver.example.com  # optional, IP-literal only; '' clears
routelatch dns on
routelatch dns status
routelatch dns off
```

When the pool or exit is dead, DNS fails closed rather than falling back to
direct; there is no cache and no retry on another resolver or exit. The
forwarder follows at most three HTTPS redirects (`301`, `302`, `303`, `307`,
`308`; up to four requests total) per query with a fresh pooled connection and
TLS handshake, the same query timeout and canonical-path loop detection; invalid,
looping or over-cap redirects fail closed with
`dns_resolver_redirect_invalid`. A resolver can redirect a query to another
allowed target, which is resolver-controlled disclosure. Backup covers State
only, so the resolver URL, override and switch live in Config and are not
included. Run `routelatch dns off` before downgrading to an older binary. If
upgrading an existing TUN install from before `v1.29.0`, re-run
`sudo routelatch tun setup` so the root-owned helper understands pool DNS;
`v1.30.0` changes no helper, lease or wire contract and needs no new setup
step. Coverage and limits are in
[DNS through the pool](docs/usage.md#dns-through-the-pool) and
[security](docs/security.md); details are in
[contracts.md §12.9](docs/contracts.md) and
[r16-i-3-dns-followup.md](docs/r16-i-3-dns-followup.md).

## Intermittent timeouts (D81)

An intermittent direct timeout (for example a page that fails with
`ERR_TIMED_OUT` in the browser while a single probe succeeds) is detected in
two steps:

1. The automatic diagnostic job repeats its bounded independent probe (TCP,
   then verified TLS on port 443) up to **3 rounds**, 1 second apart, and stops
   at the first reproduced evidence. Mode or rule changes, disabling
   diagnostics, and stopping cancel the remaining rounds. Automatic
   failure-triggered probes skip and do not record the per-destination probe
   cooldown, so they cannot block a manual `diagnose`/`recheck`; a manual
   command preempts/cancels automatic work for the same destination, keeps its
   own 60-second cooldown between manual commands, and blocks automatic
   diagnostics for that destination during that window.
2. Repeated eligible direct `timeout` triggers (dial timeouts and the 10-second
   TLS stall of D61) are counted in memory per destination: a burst is
   coalesced into one observation every **5 seconds**, and **2** separate
   observations within **10 minutes** become an `observed_direct_timeout`
   evidence once the last independent probe was clean. A probe plan is clean
   only when every probe in it succeeded (`tls_failure` is not clean); manual
   `diagnose`/`recheck` update or invalidate this clean state, and the 10-minute
   window is re-applied when evidence is recorded. That evidence carries no
   probe kind and its note says the independent probe did not reproduce the
   failure. The in-memory ledger is bounded (64 destinations) and is cleared
   when diagnostics are disabled or the service stops.

Nothing is written to state or logs, the failed request is never replayed, and
the proposal still needs your explicit confirmation before a rule is created.
Pool exit endpoints (`pool_endpoint`), automatic IP-literal destinations
(`ip_literal`), non-targeted modes, and CAPTCHA/rate-limit, certificate or other
HTTP statuses remain non-evidence. Direct HTTP 403/451 and direct TLS-stage
transport interruptions are handled by the pool-confirmed rules below; pool
confirmation never changes selection, health or ranking.

## Regional HTTPS blocks (D85/D86)

Because HTTPS status is inside the origin's TLS, RouteLatch does not decrypt it.
For an unapproved hostname on port 443 in `targeted` mode, it runs its own
fixed minimal `GET /` probe with verified TLS (no cookie, auth, query, body or
user request replay). Followable 301/302/303/307/308 redirects are followed to
another eligible public HTTPS hostname on port 443 with fresh TLS per hop,
GET-only, exactly one non-empty Location, never carrying query, fragment or
userinfo, at most three hops (four requests). Invalid, ineligible, looped or
over-limit redirects are unconfirmed and are not evidence (D93). The proposal
destination is always the original hostname, never a redirect target, and the
Location/URL/hops are never logged or stored.

1. A final direct HTTP **403 or 451** is the diagnostic signal; any other
   status, transport/TLS/timeout/canceled/EOF result or unfollowed redirect
   chain is not evidence. The first observation is enough.
2. The same fixed request and redirect chain is then sent through the currently
   selected pool exit. A proposal is created only when that chain ends in an
   HTTP response with a status other than 403/451 (even 404). Pool 403/451 or
   any pool/TLS/timeout error creates no proposal, and the confirmation uses a
   read-only selection path that leaves selection, health, ranking, cooldown
   and cooling unchanged.

A direct TLS handshake that successfully connects at TCP but is interrupted by
a transport timeout, EOF, reset or premature close (without a TLS alert,
certificate, protocol/version or malformed-record failure) is the D86
diagnostic signal: the direct probe reports `outcome: tls_blocked`, and the same
read-only pool HTTP confirmation (following the same bounded redirect chain) is
required before evidence `direct_tls_blocked` creates a proposal. Pool 403/451
or any pool/TLS/timeout/error creates no proposal; ordinary TLS alerts,
certificate errors and HTTP errors after TLS remain non-evidence. Existing D61
direct-timeout behavior is unchanged.

`diagnose <host>:443` and `proposals recheck` run the same stages and report
`http_status`; for a TLS transport close/reset/premature close they add one
read-only `pool_http` confirmation and report `tls_blocked`. `reason:
pool_not_accessible` means the pool confirmation did not pass. IP literals
(`ip_literal`), pool endpoints (`pool_endpoint`), approved/bypassed
destinations, non-443 ports and non-targeted modes are excluded. Probes stay in
the bounded diagnostic queue/cooldown; a manual `diagnose`/`recheck` cancels or
skips automatic diagnostic work for the same destination and is not blocked by
an automatic probe's cooldown, while its own 60-second cooldown still spaces
manual commands and keeps automatic work away for that window; disabling
diagnostics cancels automatic work, mode/rule/bypass changes cancel automatic
and in-flight diagnose/recheck work, and stopping the service cancels all
diagnostics. Nothing is persisted or
logged (D21). The probe is an extra request sent by RouteLatch to the visited
hostname (up to three additional GET-only requests when it redirects to
eligible HTTPS:443 destinations, and once more through the pool after a
direct 403/451 or TLS-stage transport interruption); accepting the proposal
still requires your explicit confirmation.

## Keeping engines updated

RouteLatch checks GitHub for newer Xray-core and sing-box releases. Checks are on
by default; installing an update is off by default.

```sh
routelatch update status
routelatch update check
routelatch update install sing-box
routelatch config set updates.check off
routelatch config set updates.auto_install on
```

`update install xray` installs the managed Xray binary that every Xray-native
exit uses (unless an absolute `ROUTELATCH_XRAY_EXEC` override wins). A missing
managed binary is also installed automatically once at startup from the same
verified release channel, with a 45-second bound, fail-closed Xray-native exits
and up to five total failed attempts with bounded background retries (1, 2, 4,
8 minutes); a background install never restarts the running engine. Automatic
installation of newer releases only installs a stable version the policy can
verify without confirmation (typically a sing-box patch or an Xray update in the
same calendar year); a larger jump needs the explicit command. Installs go only
under the user data directory. The downloaded asset is checked against the
GitHub release's SHA-256 digest and size, and the installed version is shown;
there is no upstream signature, so trust is in the GitHub account and TLS
(TOFU). An installed engine activates at the next engine start; RouteLatch never
restarts itself. The tray's Updates submenu offers fixed `Install/update xray`
and `Install/update sing-box` actions (usable even without a completed check),
offered update rows after a check, and `Restart engine to apply` only while a
restart is pending. Checks contact GitHub directly and never use the pool. See
[what update checks reveal](docs/security.md#what-update-checks-reveal) and
[Keeping engines updated](docs/usage.md#keeping-engines-updated).

## Privacy options

- TLS fingerprint values are validated against the supported Xray core's uTLS
  table; `unsafe` and `hellogolang` are rejected, and an empty value keeps the
  core's Chrome default.
- `privacy.tls_fragment` is opt-in. It splits the first TLS/REALITY writes on
  eligible TCP exits; it can help with simple plaintext ClientHello matching,
  costs latency, can itself be blocked, and does not hide SNI or cover QUIC/UDP.
  Some TLS endpoints reject a fragmented ClientHello (for example
  Cloudflare-fronted exits); enabling it warns that all exit connections may time
  out and the pool may show no healthy exit until it is turned off and the engine
  restarted.
- MAC randomization is opt-in per active Wi-Fi/Ethernet NetworkManager profile,
  needs permission to change NetworkManager settings, changes only layer 2 and
  briefly reconnects; see [MAC randomization](docs/usage.md#mac-randomization).
- IPv6 is covered under TUN mode; plain DNS stays direct unless you enable the
  opt-in DNS-through-pool switch, and a MAC address is not hidden at layer 3.

## Security and privacy

- **Public exits are untrusted.** An exit can observe and modify traffic that
  passes through it and sees destination names and any plaintext HTTP.
- **No HTTPS interception.** TLS verification stays on, no root CA is installed
  and no certificate is bypassed.
- **Listeners are local but unauthenticated.** Any process or user on the
  machine can send traffic through the pool; this is not an access-control
  boundary. Management uses a separate `0600` Unix socket with a same-uid
  check.
- **DNS routing is opt-in.** By default direct destinations use your system
  resolver and a hostname sent through the pool is resolved at the exit, so the
  exit and its resolver see that name. The opt-in `dns` switch routes
  TUN-captured plain DNS through a DoH resolver you configure over the pool; it
  never changes system DNS, and the resolver sees each query name while an
  IP-literal resolver shows the exit only TLS to the resolver IP (or SNI for a
  server-name override). Hostname resolvers are resolved only at the exit, so
  the exit also sees the resolver hostname/SNI; a configured resolver can
  redirect a query to another allowed target (resolver-controlled disclosure),
  with fresh pooled TLS per hop, bounded hops and no retry/cache/direct
  fallback.
- **No access log.** Destinations carried through the app are not written to
  the log, state, config, backups or proposal history. The sole exception is
  the explicit `rejected_proposals` list you create with **Reject forever**
  (D92, like the approved and bypass lists): it is stored in `state.json` and
  backups, shown only in the proposals list/menu, and never written to logs or
  status. The new-proposal
  desktop notification is transient and never written by RouteLatch; new-proposal
  notifications also send the `transient=true` hint, while the desktop
  notification daemon still receives the text, may ignore the hint, and keeps
  its own history.
- **Egress probes are visible.** A new configuration uses
  `tls://cloudflare.com:443` and `tls://www.gstatic.com:443` to prove pool
  egress; a probe sends no HTTP request or body, and
  `routelatch config set probes.targets ''` clears both.
- **Diagnostics propose, never apply,** and a failed request is never replayed.

RouteLatch cannot make you anonymous and cannot protect traffic that never
reaches its listeners. The trust model, default probe targets, uncovered
traffic, platform limits and verified evidence are in
[Security and privacy](docs/security.md).

## Documentation

The design documents are written in Persian; the public entry points are in
English:

- [Usage guide](docs/usage.md) — install, runtime model, tray/terminal menus,
  TUN, UDP, proxy environment, engine updates, external Xray, privacy, MAC
- [Security and privacy](docs/security.md) — trust boundaries, coverage limits,
  verified status
- [Requirements and decisions](docs/requirements.md)
- [Architecture and security design](docs/architecture.md)
- [Technical and security contracts](docs/contracts.md)
- [Research and evidence](docs/research.md)
- [Implementation plan and open work](docs/implementation-plan.md)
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
the written source offer are in [`THIRD-PARTY-NOTICES.md`](THIRD-PARTY-NOTICES.md),
with the compliance assessment (not legal advice) in
[docs/licensing.md](docs/licensing.md). Shipping it does not change
RouteLatch's Apache-2.0 license.

RouteLatch is not an official Xray client and does not imply affiliation with
XTLS.
