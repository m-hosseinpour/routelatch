# RouteLatch security and privacy

This document states the trust boundaries, the fail-closed rule, the traffic
RouteLatch does not cover, and the verified status of the current build. Usage
and installation are in [usage.md](usage.md); the short overview is in the
[README](../README.md).

## Fail-closed behavior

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
- **DNS is unchanged by default.** Direct destinations use your system
  resolver. A hostname sent through the pool is resolved at the exit (only the
  exit server's own name is resolved locally), so the exit and its resolver see
  that name. The opt-in **DNS-through-pool** switch is the one explicit
  exception for DNS: captured plain DNS queries go to a DoH resolver you
  configure, through the pool; see
  [DNS through the pool](usage.md#dns-through-the-pool). It never changes the
  system resolver, installs a root CA or intercepts TLS.
- **No access log.** Destinations carried through the app are not written to the
  log, state, config, backups or a proposal history. The one explicit persisted
  exception is the user-created **permanent rejection list** (`rejected_proposals`,
  D92): `Reject forever` stores the destination or rule in `state.json` and
  backups like the approved/bypass lists so it is not proposed again; it is
  shown only in the proposals list/menu (with pool-endpoint redaction intact)
  and never written to logs or status, and `clear`/`clear --all` leave it alone
  until `proposals un-reject` / **Allow again** removes it or an unroute
  rejection is pruned because its rule no longer exists. The one live display
  exception is the new-proposal desktop notification (D87): its destination
  text is only sent to the desktop notification daemon and kept in tray memory
  while shown; RouteLatch never logs or persists it and releases its button
  mapping on click/close. Only these new-proposal notifications also
  send the freedesktop `transient=true` hint so a compliant daemon discards
  them rather than keeping them in history; result and persistent pool-alert
  notifications keep their existing hints. The notification daemon still
  receives the text, may ignore the hint, and owns its own history/logging. The same redaction applies
  to `diagnose`/`doctor` output and helper diagnostics output: they expose fixed
  identifiers, not destinations, resolver URLs or query data. Tray native-dialog
  responses and helper listener operands (`--socks`, `--proxy`) are never written
  to labels, logs, notifications or `Last action`; dialog input goes only to the
  validated management request and helper operands only to the fixed `pkexec`
  argv. Privileged helpers run without a terminal or raw output reaching the
  tray. What is stored is the
  approved list, bypass list, explicit permanent rejection list, pool records
  (including credentials), health summaries and configuration, in private `0600`
  files. The running external Xray process also
  needs its generated config at `<state-dir>/external/xray.json` (mode `0600`
  in a `0700` directory); it carries node credentials and loopback handoff
  secrets, exists while that process runs, and is removed on stop, failed
  start/Sync, unexpected process exit and at the next service startup after an
  abrupt parent death (the external child also dies with its parent through the
  Linux parent-death signal). It is never logged, included in status or stored
  in backup.
  Proposals live only in the running process's memory and disappear on restart.
- **Suffix rules widen to the registrable domain by default (D88).** A
  `domain_suffix` rule or bypass entry added for `developers.googleapis.com`
  stores `googleapis.com` so its sibling subdomains are covered too. The
  derivation uses only the ICANN Public Suffix List section, so private PSL
  entries are not boundaries: `user.github.io` derives `github.io` (covering
  every GitHub Pages tenant), `raw.githubusercontent.com` derives
  `githubusercontent.com`, and a nested private entry such as `s3.amazonaws.com`
  or `bucket.s3.amazonaws.com` derives `amazonaws.com`. `--narrow` keeps the
  typed host; proposal acceptance
  with `rule_kind=domain_suffix` uses the same default, while exact acceptance
  keeps the proposal hostname. The derived operand is validated like any other
  rule and is the operand shown in `normalized`/`proposals list`.
- **Default egress-proof targets.** A new configuration enables
  `tls://cloudflare.com:443` and `tls://www.gstatic.com:443` so a real delay test can
  prove egress and mark an exit `healthy`. A probe completes a TLS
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
  silence, a proposal is created, while certificate, TLS-alert, other HTTP
  statuses and
  EOF outcomes stay non-evidence. For intermittent timeouts the independent
  probe does not reproduce (D81), the automatic job retries up to three probe
  rounds one second apart; when every round stays clean, two separate observed
  timeouts for the same destination within ten minutes (each burst coalesced to
  five seconds) create a proposal whose evidence is explicitly
  `observed_direct_timeout` (no probe kind, outcome timeout) and notes that the
  independent probe did not reproduce the failure. A probe plan is clean only
  when every probe in it succeeded (`tls_failure` is not clean and invalidates
  earlier clean state); manual `diagnose`/`recheck` update or invalidate that
  state too, and the rolling window is re-applied when evidence is recorded.
  A manual `diagnose`/`recheck` takes priority over automatic diagnostic work
  for the same destination: queued/in-flight automatic probes for it are
  canceled, its automatic cooldown does not reject the manual probe, and
  automatic probes for that destination wait through the manual cooldown.
  For a direct HTTP **403 or 451** on an unapproved hostname:443 in `targeted`
  mode (D85), a separate fixed minimal `GET /` probe is sent with verified TLS
  and no cookie, auth, query, body or user request replay. Redirect responses
  301/302/303/307/308 are followed only for another eligible public HTTPS
  hostname on port 443, with fresh TLS per hop, GET-only, exactly one non-empty
  Location, never userinfo/query/fragment, and at most three hops (four
  requests); invalid, ineligible, looped or over-limit redirects are
  unconfirmed non-evidence (D93). A final direct 403/451 is evidence only after
  the same fixed request and redirect chain repeated through the current pool
  selection ends in an accessible HTTP status other than 403/451 (even 404).
  A pool 403/451 or any pool/TLS/transport/timeout error is not evidence, and
  the confirmation probe uses a read-only selector path that leaves selection,
  health, ranking, cooldown and cooling untouched. The probe's Location, hop
  URLs and paths are never logged, persisted or returned in status/evidence.
  If a direct TLS handshake after a successful TCP connect ends in a
  transport timeout, EOF, reset or premature close without a TLS alert,
  certificate, protocol, version or malformed-record error (D86), it is a
  `tls_blocked` candidate rather than evidence; a proposal with
  `direct_tls_blocked` evidence is created only when the same read-only pool
  HTTP confirmation (following the same bounded D93 redirect chain) returns an
  accessible non-403/451 final status (even 404). The proposal destination is
  always the original hostname, never a redirect target. A
  pool 403/451 or any pool/TLS/transport/timeout error is not evidence, and
  this probe also leaves selection, health, ranking, cooldown and cooling
  untouched. Ordinary `tls_failure` (alert/certificate/protocol/version/record),
  other HTTP statuses, CAPTCHA, rate-limit and HTTP errors after TLS stay
  non-evidence. `diagnose <host>:443` and `proposals recheck` run the D86 pool
  confirmation for a TLS transport close/reset/premature-close and report
  `reason: pool_not_accessible` when it does not pass; the existing D61 manual
  timeout behavior stays unchanged. Nothing is persisted, logged or written to
  status/backup.
  Diagnose and proposals exist only in
  `targeted` mode: `all-proxy` and `all-direct` create no proposals and reject
  `diagnose`/`recheck` with `policy_denied`. A destination that exactly matches
  a pool exit's `server` address (hostname or IP, any port) is rejected with
  `reason: pool_endpoint`; a stale proposal for that destination cannot be
  accepted, and a suffix acceptance that would cover an exit server is refused
  while the exact acceptance stays available. Proposal acceptance therefore
  never targets pool infrastructure. Automatic diagnosis also refuses IP-literal
  destinations (IPv4 or IPv6, any port) with `reason: ip_literal` before any
  probe or proposal, because an address alone has no durable destination
  identity; an explicit `diagnose ip:port` and `proposals recheck` remain
  available for addresses and can still create IP proposals. A destination or
  rule the user rejected forever (D92) is refused with
  `reason: permanently_rejected`: automatic diagnostics queues no probe and
  records nothing, while manual `diagnose` reports attempts without a proposal;
  the stored explicit list is never copied into logs or status.
- **DNS through the pool (opt-in, D80/D82).** Off by default; while off, plain
  DNS stays direct and the system resolver is untouched. When on, plain DNS
  queries captured by TUN are sent to a DoH resolver you configure (an
  IP-literal or ASCII DNS hostname `https` URL, no built-in default) through
  the pool. `v1.30.0` adds hostname resolver URLs, the optional server-name
  override and bounded redirects. Trust boundary: the configured resolver sees every
  captured query name and answer, as any resolver would. With an IP-literal resolver (and no
  override) the exit carries only an ordinary TLS connection to the resolver IP
  and does not learn the query name. With a hostname resolver, the hostname is
  resolved only by the exit as a domain destination — never by the local engine,
  OS resolver or system DNS — and TLS SNI/certificate verification and HTTP
  `Host`/`:authority` use that hostname, so the exit sees the resolver hostname
  and SNI while the resolver sees the query and exit. With an IP-literal
  resolver and a valid `dns_resolver_server_name` override, the pooled dial
  still reaches the configured IP, while SNI/certificate verification and HTTP
  `Host`/`:authority` use the override name (the resolver certificate must
  cover it); absent with an IP-literal resolver, IP-SAN/no-SNI behavior is
  unchanged, and invalid persisted pairs fail closed with
  `dns_resolver_invalid`. The resolver dial uses the current pool selector
  through one explicit DNS-egress exception, changes no health, ranking or
  selection, and is never replayed to another resolver or exit. No MITM, root
  CA, TLS-verification downgrade or system DNS change: `/etc/resolv.conf`,
  `systemd-resolved`, `resolvectl`, `nsswitch.conf` and the desktop proxy are
  left alone. The DNS path fails closed with no direct fallback and no residual
  cache; the only recorded fail-open window is the documented TUN-service
  teardown/restart (~1.2 s, D29/R-25).

  The forwarder follows at most three redirects (`301`, `302`, `303`, `307`,
  `308`; one initial request plus up to three hops, four requests total) per
  query with its own hop loop. Each hop is a POST with the same DNS query wire
  bytes (a fresh one-shot body), a fresh pooled connection and fresh
  TLS/certificate verification under the single shared query timeout, with no
  retry, HTTP/2 replay, cache or direct fallback. Redirect response bodies are
  bounded and discarded; a single non-empty `Location` is required, relative
  targets resolve per RFC 3986 §5.2, every target passes the same HTTPS-only
  IP/hostname/path validation (query, fragment, credentials, backslash and
  whitespace/control rejected), and one canonical path rule (RFC 3986
  dot-segment removal on the escaped path, uppercase percent-escape hex,
  significant trailing slash, empty/`/` → `/dns-query`) applies both to the
  request target and the visited-key path, with self/loop detection. A
  missing/empty/multiple `Location`, invalid/non-HTTPS/forbidden/looping target
  or exceeded cap fails closed with SERVFAIL and the fixed reason
  `dns_resolver_redirect_invalid`; target dial/timeout failures use
  `dns_pool_unavailable` and TLS/SAN failures use `dns_resolver_tls_invalid`.
  A configured resolver can therefore redirect a query to another allowed
  target; this is resolver-controlled disclosure by the user-chosen resolver,
  not an approved-destination policy check or a product filter, and the exit
  sees the target host/IP and SNI while the target receives the query. The
  server-name override applies only to the original IP-literal origin and
  same-origin redirects, never to another host/IP/port. No redirect target URL
  or `Location` is logged, persisted or shown.

  The resolver URL and optional `dns.resolver_server_name` override are explicit
  config: stored only in Config (State backups do not include Config) and
  displayed only by `config get`; `config set` echoes neither (including JSON);
  status, `dns status`, tray, logs, state, backups, `diagnose`, `doctor`,
  diagnostics and helper output carry fixed identifiers, never either value, a
  redirect target/Location, a query, domain, destination or exit. Coverage is
  limited to queries that enter TUN: `systemd-resolved` per-link pinning
  (source-faithful simulation: IPv4 UDP bypasses direct, IPv6 UDP is recaptured,
  TCP fails), resolvers on the connected subnet, application or browser
  DoH/DoT, captive portals and split-horizon DNS are outside it. D15 and D29
  are unchanged and there is no systemd-resolved integration. Re-run
  `sudo routelatch tun setup` after upgrading an existing TUN install; the
  `v1.29.0` release note lists it under the exact heading
  `## Post-install / migration commands` (D60). The R16-I-3 follow-up changes
  no TUN helper, lease or wire contract (verified against `v1.29.0`), so it has
  no post-install or migration step and its release note must omit that section
  (D60). All recorded/final verification of the follow-up used local/loopback
  fixtures and gated disposable containers; one early host-gated acceptance run
  before isolation was enforced briefly set the live host helper lease on-pool
  and was restored immediately with `dns off` to direct/on (no host config,
  network or `/etc/resolv.conf` change; see `RESULTS.md` "Host incident
  disclosure and guard"). Public resolver or real-exit probes require separate
  authorization. See [contracts.md §12.9](contracts.md) and
  [r16-i-3-dns-followup.md](r16-i-3-dns-followup.md).


RouteLatch cannot make you anonymous, and it cannot protect traffic that never
reaches its listeners or log data produced by your OS, resolver, firewall or
other software.

## What update checks reveal

An engine check requests
`https://api.github.com/repos/XTLS/Xray-core/releases/latest` and
`https://api.github.com/repos/SagerNet/sing-box/releases/latest` directly, with
the fixed user agent `RouteLatch-update/1`. GitHub therefore sees your source
address, the request time, and which of the two engine repositories was queried.
Automatic checks run at most once per 24 hours. An unchanged check reuses an ETag
but still contacts GitHub. The request carries no approved destinations, pool
records, credentials, rules or traffic, and it never passes through the pool or
TUN. An install also downloads the engine/platform asset from GitHub's
release-asset host, revealing that asset choice and size to the network and
GitHub.

Automatic checking is on by default and can be disabled with
`routelatch config set updates.check off`; an explicit `routelatch update check`
still makes one request. Automatic installation of newer releases is off by
default (`updates.auto_install`). Installs write only below the user data
directory. The asset must match the SHA-256 digest and size recorded on the
GitHub release, and the installed binary must report the expected version. There
is no upstream signature or publisher key, so the trust anchor is the GitHub
account and the TLS connection to it (TOFU), not an independent signature. A
successful install proves that the bytes match what GitHub served, not that the
release is trustworthy.

Because the Xray engine is the always-external engine for Xray-native exits, a
missing managed binary triggers one automatic startup release check and download
even when
`updates.check` is off; an absolute `ROUTELATCH_XRAY_EXEC` override or an
already-installed binary avoids that request. Failed offline/invalid install attempts
retry at most four more times in the background (1, 2, 4 and 8 minutes) and
reveal the same release-check/download metadata to GitHub; a missing installer
or unwritable install root fails closed without scheduling a retry. The retry
never restarts the engine and never disables the fail-closed block for
Xray-native exits.

## External engine trust boundary

The main routing engine is external and always used (D89): RouteLatch moves
every Xray-native outbound hop (TCP, UDP, TUN and DNS-through-pool) into one
separate `xray` process that runs as your user. RouteLatch keeps the HTTP/SOCKS
listeners, routing policy, approved and bypass lists, mode, exit selection,
probes, UDP/DNS handling and fail-closed behavior; it gives the process one
authenticated loopback SOCKS inbound per exit and an explicit
inbound-to-outbound rule, with a blackhole default outbound. The process receives
the exit configuration, including credentials, in
`<state-dir>/external/xray.json` (private `0700` directory, `0600` file; removed
on stop, failed start/Sync or unexpected exit, and stale files are removed at
the next service startup after an abrupt kill; the child receives a Linux
parent-death SIGKILL) and can observe the traffic it carries, just as any
proxy engine can. It runs with your account's access and is not sandboxed beyond
that; treat the binary you install as trusted code. Its version must be a
calendar `YY.MM.BUILD` at least `26.12.22` (required by Xray's flat outbound
settings schema; older releases are refused by the gate); that is an age check,
not a signature or publisher check. A local SOCKS handoff proves only that the process accepted
the connection and authenticated its loopback inbound, not that the exit or
destination worked.

Any start, sync or handoff failure excludes the affected exits as
`external_unavailable` and does not fall back to an embedded routing engine or to
direct. Missing/failed/offline auto-install keeps those exits fail-closed and
retries in bounded background; it never starts a second engine automatically.
The executable path comes from `ROUTELATCH_XRAY_EXEC` (absolute) or the user
data directory; `PATH` is never searched. While TUN is active the external
config adds `sockopt.interface` on every outbound; replacing that process with a
new physical binding must succeed before TUN coverage is enabled, otherwise TUN
stays off with `external_loop_risk`.

## MAC randomization is layer-2 only

MAC randomization changes `cloned-mac-address` on the one active Wi-Fi/Ethernet
NetworkManager profile that carries the default route. It does not change the IP
address, DNS, hostname, DHCP options, 802.1X identity or association
credentials, and it protects nothing above layer 2. It is not anonymity: the new
address can still be linked to the same network use, and MAC-based access control
or a captive portal may reject or re-authenticate the connection. The exact
previous value is saved in a private `0700` journal under the data directory.
Apply and revert need NetworkManager `settings.modify` permission and never
prompt for or escalate privileges, and apply is refused while TUN is on. A brief
reconnect is expected. Global defaults, scan randomization and unrelated profiles
are untouched. TUN is layer 3 and carries no Ethernet header, so this feature
does not hide a MAC from anything observing the physical link, and it is not a
substitute for TUN or traffic encryption.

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
  policy as TCP, while local/LAN stays direct and DNS port 53 stays direct when
  the `dns` switch is off (the default; with `dns on` under TUN it follows the
  independent DNS-through-pool path below); `BIND` is always refused. This path
  uses the SOCKS5 listener plus the optional TUN route, with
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
- **No system DNS change** and no fake DNS. The system resolver is never
  modified. By default plain DNS (port 53) goes direct, so resolver queries are
  visible to your resolver and network; only the explicit opt-in
  `routelatch dns on` sends TUN-captured plain DNS through the pool to your
  configured DoH resolver, and it leaves `/etc/resolv.conf` and
  `systemd-resolved` untouched.
- **TLS fragmentation is not concealment.** It changes only the first TCP writes
  on eligible TLS/REALITY exits. It hides no SNI, adds no padding, does not cover
  QUIC/UDP, and can cost latency or be blocked by endpoints that reject a
  fragmented ClientHello (for example Cloudflare-fronted exits). Enabling it
  warns that all exit connections may time out and the pool may show no healthy
  exit; it is not a fingerprinting guarantee and makes no claim about remote
  fingerprinting.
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
  fifth mode. Plain DNS stays direct by default; with the opt-in `dns on`
  switch active under TUN it goes through the configured DoH resolver via the
  pool (see above for the systemd-resolved/LAN/app-DoH limits). Non-DNS UDP
  through TUN is proxied in `on-block`/`on-fallback` (direct in `on-fallback`
  when the engine is down) and direct in `off`; the loopback matrix proves
  VLESS/Trojan over `raw`, `tls`,
  `ws`, `grpc` and XHTTP (H2 TLS/REALITY/H3, R43-3), plus SOCKS5 and hysteria2
  sidecar UDP, but real public exits remain outside that evidence (R16-J-5
  carried 0/10). The pilot is
  accepted with these limits and published since v1.5.0, on by default with
  `udp_mode=off` as the rollback; v1.6.0 adds the CLI/tray/menu controls,
  v1.7.0 adds suffix rules for private PSL namespaces, and v1.8.0 adds the pool
  availability guard and durable alerts.
  DNS-through-pool (D80/R16-I-1) is an independent opt-in switch that never
  changes the routing mode; it is off by default and documented in
  [DNS through the pool](usage.md#dns-through-the-pool).

## Verified status

The current acceptance suite
([`internal/acceptance/`](../internal/acceptance/README.md)) drives the shipped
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
routing and persisted state do not change. `tun status` and the tray TUN menu
stay TUN-only and do not show this warning. `handshake_rejected` and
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
  R16-H accepted A17 with the environmental limits listed above. DNS-through-pool
  (D80/R16-I-1) is implemented in this source revision as an off-by-default
  switch and verified only with local fixtures and loopback containers
  (340 PASS, 0 FAIL, 0 BLOCKED; evidence
  `spike/tun/evidence/r16i3-2026-12-21/`); no public resolver or real exit was
  used, `systemd-resolved`/LAN/app-DoH coverage is documented as source-level
  limits, and the ~1.2 s TUN-service restart window is recorded as a limit, not
  fail-closed. The R16-I-3 follow-up (D82/A27) was runtime-proven with
  local/loopback fixtures and disposable gated containers (812 PASS / 0 FAIL /
  0 BLOCKED; evidence `spike/tun/evidence/r16i3-2026-12-25/`) and the pinned
  overlay full suite passed on 34 tested packages (5 no-test); all recorded/final
  evidence is container-isolated, while one early host-gated acceptance run
  before isolation was enforced briefly set the live host helper lease on-pool
  and was restored immediately via `dns off` to direct/on (no host config,
  network or `/etc/resolv.conf` change; see `RESULTS.md` "Host incident
  disclosure and guard"). Exit-side hostname resolution used a local fixture map
  (no public resolver or real-exit probe), redirect/TLS behavior used local HTTPS
  fixtures, and `state=applying` was unit-asserted while runtime transition
  probes showed no direct fallback; `failed_closed` entries in swap windows are
  accepted fail-closed and timing-dependent. The UDP pilot still lacks real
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

### Evidence for engine updates, external mode, TLS and MAC

The engine-update, external-engine, TLS-fragment and MAC features in this source
revision are documented and source-checked; they are not part of the live evidence
above.

- **Config/source-verified:** the defaults `updates.check=on`,
  `updates.auto_install=off` and `privacy.tls_fragment=off`; `config set`
  validation and refusal messages; the removed `engine.external` key and schema-3
  config migration; the always-external gate, minimum version, TUN
  `sockopt.interface` replacement/rollback and `external_loop_risk` fail-closed
  path; startup auto-install with 45-second cutoff and bounded retry ledger; the
  generated config adding the ClientHello split only to eligible TCP outbounds;
  rejection of `unsafe`/`hellogolang` fingerprints; MAC profile selection,
  journal, revert and failure rollback.
- **Fixture/unit-test and acceptance coverage, not a public exit flow:** the tree
  has fixture release servers for asset selection, digest/size rejection and the
  atomic switch; an injected fake runtime for external-engine lifecycle plus real
  upstream Xray binary loopback acceptance cells for TCP/UDP/TUN feeds; a fake
  `nmcli` for MAC; and generated-config tests for fragment eligibility. The
  acceptance suite builds the shipped binary and a separate upstream Xray
  26.12.22 binary from the pinned `internal/xrayfixture` module offline and
  drives TCP/UDP loopback exits through the external process.
- **Not runtime-tested:** no live public GitHub install or update was recorded in
  this source revision, no live public-exit run was recorded for external Xray,
  no live MAC apply against a real NetworkManager profile, and the effect of
  ClientHello fragmentation was not measured on a real path. Install/check paths
  are covered with local fixtures, not a public release; public-network behavior
  remains described from source and contract tests.

The project is a working Linux v1, not a finished multi-platform product.
