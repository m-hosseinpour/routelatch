# R43-5 — isolated runtime proof: hysteria2/QUIC on privileged UDP/443 and IPv6

**Date:** 2026-12-07
**Repository/revision:** product code `2730a5c` (`HEAD`), built for this run with
the pinned Xray overlay; the published `v1.25.0` binary was not present at the
expected path, so `HEAD` was built with Go 1.27.4. No product or test code changed.
**Scope:** one isolated `unshare -rn` user+network namespace. The product ran with
its real SOCKS5 UDP listener and real sing-box sidecar against local hysteria2
servers bound to UDP/443, and against a local Xray VLESS Vision server on TCP/443
with a UDP/443 echo destination. No provider, subscription, public network or TUN
was used.
**Verdict:** **carried, byte-identically, for the isolated fixture.** A 1452-byte
UDP echo datagram traversed product SOCKS5 UDP → hysteria2 sidecar → local
hysteria2 server on privileged UDP/443 → local echo, on IPv4 and IPv6, with typed
QUIC evidence. The Vision `xtls-rprx-vision-udp443` path carried the same payload
to an actual UDP/443 destination through a local TCP/443 Vision server. Stopping
either server produced a timeout with no new echo; the unchanged echo log (one
successful datagram, none after the stop) is the no-fallback evidence, while the
pre-fix timeout label alone does not distinguish a control failure (see §3.2).
Real deployed exits/providers remain unproven.

## 1. Environment

| Item | Observed |
| --- | --- |
| Host | Ubuntu 26.04.1, kernel `7.0.0-48-generic`, x86_64 |
| Isolation | `unshare -rn` (unprivileged user+network namespace); inside it uid 0, `CAP_NET_BIND_SERVICE=yes`, `CAP_NET_ADMIN=yes`, `net.ipv4.ip_unprivileged_port_start=1024`, loopback up, no external route |
| Fixture addressing | loopback v4/v6 and TEST-NET v4/v6 only; a disposable `dummy0` carries the default route so sing-box has a default interface. Nothing outside the namespace is reachable |
| Product binary | `HEAD 2730a5c`, Go 1.27.4, overlay `.build/xray-core/overlay.json` sha256 `995d9468…`; product sha256 `d2353cf1…`, version string `RouteLatch dev (unstamped build)` |
| Pinned core | `github.com/xtls/xray-core v1.260327.1-0.20261109052709-676eaf66f8f0` with the RouteLatch overlay |
| hysteria2 server | pinned sing-box 1.14.4 (`1264361b…`), local self-signed CA/leaf; certificate SANs `localhost`, loopback v4/v6 |
| Vision fixture | `spike/tun/r43-5/vision-server` (`85c6776d…`), one VLESS Vision inbound on TCP/443 using the pinned core |
| Live service | inactive at the before-snapshot; not installed, restarted, enabled or stopped, and the live data directory was not read or written |

## 2. Method

The harness is `spike/tun/r43-5/run.sh` (test-only). It builds the product and the
Vision fixture from the checkout, copies the pinned `dist/singbox` binary, creates
a disposable local CA/leaf, snapshots host functional state read-only, runs
`spike/tun/r43-5/netns-run.sh` under `unshare -rn`, snapshots the host again, and
deletes the temporary directory. The evidence directory keeps only aggregate,
destination-free results.

1. **hysteria2.** Two local sing-box hysteria2 inbounds listened on loopback UDP
   port 443, one per family, with a `direct` outbound. UDP echo fixtures listened
   on TEST-NET v4/v6 port 9999. Two hysteria2 exits were imported from local
   sing-box outbound JSON into an isolated data directory, the product was started
   with `ROUTELATCH_SINGBOX_EXEC` and `SSL_CERT_FILE` pointing at the local CA,
   mode was set to `all-proxy`, `udp_mode` stayed `on-block`, and each exit was
   pinned in turn. The probe performed a real SOCKS5 UDP ASSOCIATE and sent a
   1452-byte deterministic payload to the exit's matching destination.
2. **QUIC observation.** An `AF_PACKET` observer on loopback started before the
   product and recorded only aggregate UDP/443 packet counts, lengths, QUIC
   long-header/Initial flags and versions by family. It records no addresses or
   payload bytes.
3. **hysteria2 negative control.** The IPv4 hysteria2 server was stopped, the same
   exit stayed pinned, and the same probe was repeated: no direct fallback may
   produce an echo.
4. **Vision `-udp443`.** A local Xray VLESS Vision server listened on TCP/443 and a
   UDP echo listened on TEST-NET v4 port 443. A VLESS record with
   `xtls-rprx-vision-udp443` and a pinned leaf was imported next to a plain Vision
   record, the `-udp443` record was pinned, and the probe sent 1452 bytes to
   destination port 443. A second observer captured TCP/443 and UDP/443. The
   server was then stopped and the probe repeated.

No TUN, live listener, public probe, provider link, subscription or real exit was
used. Diagnostics and active probes stayed empty/off; the only traffic was
loopback fixture traffic.

## 3. Results

### 3.1 hysteria2 / QUIC

| Cell | Probe result | Destination echo | UDP/443 observer |
| --- | --- | --- | --- |
| IPv4, pinned hysteria2 exit | `1452` sent, `1452` received, byte-identical (`~10 ms`) | exactly one datagram, `len=1452` | 40 packets (22 client→server, 18 server→client), max packet payload 1250 B |
| IPv6, pinned hysteria2 exit | `1452` sent, `1452` received, byte-identical (`~5 ms`) | exactly one datagram, `len=1452` | 74 packets (40 client→server, 34 server→client), max 1438 B |
| QUIC handshake window | — | — | 14 QUIC Initial, 22 long-header packets, version `00000001`; 44 IPv4 and 74 IPv6 packets overall |

The per-exit product capability display moved to `capable` only after the
corresponding returned datagram: the IPv4 row was `capable`/`unknown` before the
IPv6 run and both rows were `capable` afterwards. This is passive exit+port
evidence, not a destination-delivery proof.

The privileged bind was observed directly inside the namespace:

```
UNCONN  loopback-v4:443   users:(("sing-box",...))
UNCONN  loopback-v6:443   users:(("sing-box",...))
TCP     loopback-v4:443   users:(("vision-server",...))
```

`uid=0` inside the namespace, `CAP_NET_BIND_SERVICE=yes`, and
`net.ipv4.ip_unprivileged_port_start=1024` show that port 443 really required the
capability; the host user cannot bind it outside the namespace.

### 3.2 Controls

| Cell | Result |
| --- | --- |
| hysteria2 IPv4 server stopped, same pinned exit | `recv_timeout`, `received=0`; the echo log still contained only the earlier successful `1452` datagram, so no direct fallback datagram was produced |
| Vision TCP/443 server stopped, same pinned exit | `recv_timeout`, `received=0`; the echo log still contained only the earlier successful `1452` datagram |

The committed `04`/`06` evidence was produced by the probe before it separated
control/associate failures from a datagram receive timeout, so both files still
record `recv_timeout`. That label alone is **not** proof of the no-fallback
control: a control-connect or UDP ASSOCIATE timeout would have produced the same
label. The authoritative no-fallback evidence is the destination echo log: it
contains exactly one earlier successful `1452`-byte datagram and no new datagram
after the server was stopped. `probe.py` now emits stage-specific timeouts
`control_connect_timeout`, `greeting_timeout`, `associate_timeout`,
`relay_setup_timeout` and `datagram_timeout`; the committed evidence was not
re-run.

### 3.3 VLESS Vision `xtls-rprx-vision-udp443`

| Observation | Result |
| --- | --- |
| Probe to destination UDP/443 | `1452` sent, `1452` received, byte-identical (`~4 ms`) |
| Destination echo | exactly one datagram, `len=1452` |
| TCP/443 observer | 36 packets, 2 SYN, 10 payload packets, 7508 payload bytes, max TLS-record-sized payload 1981 B |
| UDP/443 observer | 4 packets (2 toward 443, 2 replies), max payload 1452 B |
| Product capability | `r43-5-vision-udp443` → `capable`; the plain Vision record stayed `unknown` (not exercised) |

The TCP/443 tunnel and the UDP/443 echo in the same probe window show that the
product both used the Vision exit and carried the datagram to a real privileged
destination port. The plain Vision record (without `-udp443`) was not run; the
documented capability gap for that record is unchanged.

## 4. Claims and limits

**Proven (isolated/loopback runtime only):**

- The product's SOCKS5 UDP ASSOCIATE path hands a datagram to the real sing-box
  sidecar and the sidecar's hysteria2 outbound reaches a real hysteria2 server
  implementation on privileged UDP/443.
- IPv4 and IPv6 loopback exits each carried a 1452-byte payload byte-identically.
- QUIC version 1 Initial/long-header packets were observed on loopback UDP/443.
- With the hysteria2 server stopped, the destination echo log stayed at one
  successful `1452`-byte datagram (no new datagram), which is the no-fallback
  evidence; the committed timeout label alone does not prove the control
  exchange succeeded (see §3.2).
- The VLESS Vision `xtls-rprx-vision-udp443` path carried a 1452-byte datagram to
  an actual UDP/443 destination through a TCP/443 Vision server with a privileged
  bind on both ports.
- The privileged bind is real inside the namespace (`uid 0`,
  `CAP_NET_BIND_SERVICE`, `ip_unprivileged_port_start=1024`).

**Not proven (remain unproven):**

- Any deployed/provider hysteria2 endpoint, public QUIC reachability, or real-exit
  UDP/QUIC cell. This fixture is loopback and local only.
- The TUN path to a real exit; no TUN was enabled.
- Public IPv6 or any IPv6 exit; only loopback IPv6 was exercised.
- Payloads above 1452, loss/latency behavior, long sessions, and provider-side
  filtering/rate limits.
- A Vision record without `-udp443`; its capability gap stays source/config
  defined, and the plain record was not probed.
- `udp_capability=capable` as a guarantee of destination delivery; it is a passive
  witness for one exit+port.

## 5. Isolation, secrecy and cleanup

- Host snapshots before/after (live service state, listener set, routes, resolver
  file, environment, TUN directory/links) hashed identically; see
  `evidence/r43-5-2026-12-07/09-host-before.txt`,
  `11-host-after.txt`, `12-host-diff.txt`.
- No live listener, TUN interface, route, DNS file, environment variable or live
  data directory was changed. The live service was inactive at both snapshots.
- The temporary work directory (state, generated sidecar config, certificates,
  keys, links, UUID, password, logs) was deleted; only aggregate evidence remains.
- No credential, share link, UUID, password, certificate, server host/IP/port or
  private destination appears in this document or the evidence directory.
- After the run: the host work directory was removed, no host process matched
  it, no listener on ports 443/8317/8318 (TCP+UDP) remained on the host, and
  `ip netns list` showed no named namespace. The in-namespace sweep covered UDP
  listeners on those ports and processes matching the work directory; the
  anonymous `unshare -rn` namespace is not enumerable via `ip netns`, so this is
  not a namespace-existence proof. Host-wide listener/route/TUN changes are
  covered by the unchanged `09`/`11` snapshot diff. See `10-cleanup.txt` and
  `13-cleanup-host.txt`.

## 6. Evidence

`spike/tun/evidence/r43-5-2026-12-07/`:

| File | Content |
| --- | --- |
| `00-environment.txt` | namespace uid/capabilities, privileged-port threshold, kernel |
| `01-binaries.txt` | build revision, Go/overlay hashes, binary hashes, sing-box version |
| `02-hysteria2-ipv4.json` | IPv4 probe, echo, UDP/443 observer, product status and capability |
| `03-hysteria2-ipv6.json` | IPv6 probe, echo, UDP/443 observer, product status and capability |
| `04-hysteria2-server-down.json` | server-down control; pre-fix timeout label plus unchanged echo count (label caveat recorded) |
| `05-vision-udp443.json` | Vision probe, TCP/443 + UDP/443 observer, capability |
| `06-vision-server-down.json` | Vision server-down control with the same label caveat |
| `07-binds.txt` | `ss` evidence for UDP/443 and TCP/443 privileged binds |
| `08-hysteria2-quic-observer.json` | aggregate QUIC Initial/long-header/version counts by family |
| `09-host-before.txt`, `11-host-after.txt`, `12-host-diff.txt` | read-only host state and unchanged diff |
| `10-cleanup.txt`, `13-cleanup-host.txt` | in-namespace UDP listener/process sweep and host cleanup, with explicit limits |

The harness is `spike/tun/r43-5/run.sh`; it requires Go 1.27.4 and the pinned
`dist/singbox` binary and writes only to a temp directory plus the evidence
directory. It does not install, restart or modify the live service.
