# Deploy: app/tray, autostart and opt-in user service

This page describes the runtime model from R13 onward (`docs/contracts.md`
§7.5, requirements D26). The package **ships no systemd unit, autostart entry
or maintainer script**. These explicit choices replace the old packaged unit:

| You want | Command | Result |
| --- | --- | --- |
| Desktop app with a tray icon | `routelatch run` | Detached app/tray; the command returns after readiness and survives closing the terminal |
| Foreground engine for a terminal, SSH, container or script | `routelatch run --headless` | Blocks in the foreground without a tray; Ctrl-C stops it cleanly |
| Start at login on a desktop | `routelatch autostart enable` | Writes an XDG autostart entry for the default instance |
| Server/VPS supervision by systemd | `routelatch service install` | Writes and enables an opt-in **systemd user unit** in the manager's config base |

`routelatch autostart` and `routelatch service install` are mutually exclusive
for one user; each setup command refuses while the other managed setup exists,
and `status` reports the conflict. Choose one. Only one engine may own a data
directory (the hard invariant); different `--data-dir` values are independent
instances and can collide on ports.

## Requirements and boundary

Plain `routelatch run` (app mode) needs a permitted `pidfd_open`: **Linux ≥5.3**
with pidfd not blocked by seccomp/EPERM (R-21). If pidfd is unavailable, `run`
exits `7` with reason `pidfd_unavailable` and starts no process. App mode also
needs a StatusNotifier tray host; GNOME without an extension and SSH/headless
sessions do not provide one, so they exit `7` with reason `tray_unavailable`.

`run --headless` does not need pidfd or a tray. It is the supported alternative
in those environments, and it is the only mode a service or unit may run. Plain
`run` deliberately detaches and is not suitable inside a systemd unit: systemd
would see its main process exit immediately.

No normal proxy mode needs root, TUN, a firewall change or a system-wide proxy
setting. Listeners remain loopback-only under the documented policy. The
post-v1 TUN coverage layer (D29/R16) is opt-in, uses a separate privileged
helper installed by `sudo routelatch tun setup` (or from the tray TUN menu
through a system authorization dialog), and is not part of the v1.1.0 and
earlier assets; the package still ships no unit, helper or maintainer script.
The tray's native input/file dialogs need `kdialog` or `zenity` on `PATH`;
helper install/removal needs `pkexec`/polkit. A missing dialog tool reports an
unavailable error with no silent terminal fallback, and the actual GNOME/Wayland
GUI or a live polkit prompt has not been exercised in this implementation batch.

## Optional TUN coverage helper

TUN coverage is a system-wide layer over the existing modes, implemented in this
source revision and shipped opt-in since v1.2.0 (it is absent from the v1.1.0
and earlier assets). It needs Linux ≥5.7, systemd and `/dev/net/tun`. The
privileged helper is the only root component and
receives only `CAP_NET_ADMIN`; the engine, tray and CLI stay non-root.

```sh
sudo routelatch tun setup       # idempotent; writes root-owned files
routelatch tun on               # mode must not be stopped
routelatch tun status
routelatch tun off              # needs the running engine
sudo routelatch tun uninstall   # independent of the engine
```

`setup` writes `/etc/systemd/system/routelatch-tun.{service,socket}`,
`/etc/routelatch/tun.json`, `/etc/tmpfiles.d/routelatch-tun.conf` and a
root-owned copy of the binary under `/usr/libexec/routelatch/`. The tmpfiles
entry recreates `/run/routelatch-tun` with the invoking uid after boot; the
socket is `0600` and the service waits for it before setup reports success.
`--socks 127.0.0.1:PORT` changes the loopback target if the engine does not use
the default `127.0.0.1:8318`. The same install/removal can be triggered from the
tray TUN menu (`Install/repair TUN helper…` / `Remove TUN helper…`) through a
system authorization dialog (`pkexec --disable-internal-agent` with a fixed
argv; the configured SOCKS address is passed as `--socks`); tray helper actions
are enabled only when TUN status is known and off/error/unavailable, and the
installer also needs the running configuration to be known. Both
privileged setup managers accept `PKEXEC_UID` as well as `SUDO_UID` (the latter
first) and reject invalid/root ids. Setup restores the previous files if a later step
fails. An existing RouteLatch-owned unit owns its root-owned config and binary,
so a `--socks` change or a new binary is updated without `--force`; without an
owned unit those differing files need `--force`. A foreign symlink, non-root-
owned file or active foreign unit is never replaced; `--force` only adopts a
differing root-owned, inactive unit/config/tmpfiles entry.

All host users' traffic is captured while coverage is on. Plain DNS remains
direct, non-DNS UDP/QUIC is blocked, and ECH/QUIC or other traffic without a
visible TLS/HTTP name can only match IP/CIDR rules. The system DNS setting is not
changed. A service crash or restart leaves a short fail-open window; a permanent
kill-switch is not part of this phase. If the engine is gone, `tun off` cannot
run; stop the socket before the service so it cannot reactivate from the restart
lease:

```sh
sudo systemctl stop routelatch-tun.socket
sudo systemctl stop routelatch-tun.service
```

`tun uninstall` does this ordering for you and removes only the files and
runtime lease/socket it owns. It never deletes rules, pool data, config, state or
backups.

The helper unit allows 20 starts per five minutes
(`StartLimitIntervalSec=300`, `StartLimitBurst=20`, `StartLimitAction=none`), so
the normal setup/restart/SIGKILL/toggle sequence and quick manual toggles do not
exhaust it; a crash loop still stops after 20 attempts. If the limit is reached,
both units report `failed`, `tun on` and auto-enable report the helper
unavailable, and coverage stays off (no direct fallback). Recover with:

```sh
sudo systemctl reset-failed routelatch-tun.socket routelatch-tun.service
sudo systemctl start routelatch-tun.socket
```

## Desktop app and foreground mode

```sh
# detached app + tray; returns once status.ready is true and the tray registered
routelatch run

# foreground engine, no tray; suitable for SSH and services
routelatch run --headless
```

The app's log path is printed by `routelatch run` and is also in `status`/the
`--json` envelope. Quit from the tray icon stops the supervisor and its engine
child. The tray menu exposes the app's runtime, data and config operations:
status, mode changes (including Stop listening and Restart engine), proposals
(including permanent reject with `Reject forever` and the `Rejected forever`
list with `Allow again`),
approved rules and bypass (including add/convert with native dialogs), pool
(including add/import, sources, tcping/real delay and a real-delay target
dialog), desktop proxy, env proxy (SOCKS checkbox and package-manager helper),
TUN (including helper install/removal via system authorization), DNS
resolver/server-name dialogs, diagnostics (including a destination dialog),
backup/restore (native file picker), updates (including fixed install/update
rows), privacy/MAC with an explicit TUN-off corrective action, non-secret
advanced settings, and `Terminal menu…`. Every tray action runs on its single
explicit click (no second confirmation; D33). Text/file input uses fixed
`kdialog`/`zenity` dialogs; privileged helper setup uses `pkexec` with a fixed
argv, no terminal or shell, and no helper output in the tray. Only
service/`--headless` conversion, `service install|uninstall|status`, arbitrary
`exec`, and desktop-entry management are kept in the CLI/`Terminal menu…`
(fallback). Native dialogs require `kdialog`/`zenity`; helper setup requires
`pkexec`/polkit; the GNOME/Wayland GUI and a live polkit prompt were not
exercised in this implementation batch. See "Tray control surface" in
`README.md` for the action map and limits. In foreground mode Ctrl-C (SIGINT)
or SIGTERM stops the engine.

## Login autostart (desktop only)

```sh
routelatch autostart enable
routelatch autostart status
routelatch autostart disable
```

`enable` writes `$XDG_CONFIG_HOME/autostart/routelatch.desktop` (fallback
`~/.config/autostart/routelatch.desktop`) with `Exec="<absolute>" run`,
`Terminal=false`, `NoDisplay=true` and an ownership marker. It is idempotent,
does not start the app now, does not stop a running app, and refuses to
overwrite a foreign file (exit `6`). It probes the tray host and pidfd before
writing or claiming the entry is already enabled (exit `7` with
`tray_unavailable` or `pidfd_unavailable`).

Autostart manages the **default instance only**. All three verbs reject
`--data-dir` with exit `2`; for a custom data directory use
`routelatch service install --data-dir <dir>` instead.

## Opt-in systemd user service

```sh
routelatch service install
routelatch service status
routelatch service uninstall
```

`install` resolves the unit path from the user manager's own configuration base
(`systemctl --user show-environment`, falling back to `~/.config` only when the
manager confirms that base), writes `<manager-config-base>/systemd/user/routelatch.service`,
runs `systemctl --user daemon-reload` and `enable --now`, and reports success
only after the same data directory answers `status.ready=true` with its required
listeners open. The unit is data only: `Type=simple`,
`ExecStart=<absolute> [--data-dir <abs>] run --headless`,
`Restart=on-failure`, `RestartSec=2s`,
`RestartPreventExitStatus=1 4 6 7 9 10`, `KillSignal=SIGTERM`,
`KillMode=mixed`, `TimeoutStopSec=20s`, `WantedBy=default.target`. It has no
`User=`/`Group=`, no proxy-environment lines of its own (the opt-in `env`
feature manages the user environment separately) and no hardening that would
hide the user's config/state or direct egress.

- `install` is idempotent. It does not rewrite a matching unit; it refuses a
  differing unit without `--force` (exit `6`).
- `install --force` updates an owned unit, or adopts a regular, user-owned,
  **inactive** markerless unit (for example a hand-written one) and enables the
  service. An active markerless unit is treated as another running engine and
  refused (exit `6`).
- `--data-dir <abs>` makes the unit serve that absolute instance and omits the
  XDG `Environment=` pinning. Without `--data-dir`, the manager config/state
  bases are pinned so shell environment differences cannot move the socket.
- A failure after writing rolls the unit back to its previous content and
  enabled/active state. A readiness timeout exits `8`; documented child exits
  map to `1`, `4→6`, `6`, `7`, `9` and `10`.
- When lingering is off, `install` prints only
  `sudo loginctl enable-linger <user>`. It never runs sudo and refuses to run
  for another user through `SUDO_USER`/`PKEXEC_UID` (exit `9`).
- `uninstall` checks ownership first and only stops, disables and removes a unit
  carrying the RouteLatch marker. It leaves config, state and linger untouched.

Check it with:

```sh
systemctl --user status routelatch.service
journalctl --user -u routelatch.service
routelatch service status
```

After a package upgrade, restart the unit: the package has no maintainer script.
If the upgrade needs other manual steps, the release notes' **Post-install /
migration commands** section lists them.

### If startup fails

`Type=simple` makes systemd report the start job as done when the process is
exec'd, so the install command also waits for real readiness. Check a failed
unit with `systemctl --user status routelatch.service` or
`systemctl --user is-failed routelatch.service`.

| Exit | Meaning |
| --- | --- |
| 1 | internal error; terminal, not retried |
| 4 | another instance (including an old R12 engine) owns the data directory |
| 6 | a traffic listener could not bind (port collision) or a lock/integrity conflict; no traffic is redirected and no fallback port exists |
| 7 | unsupported configuration, such as a non-loopback listener or no systemd user manager |
| 8 | service readiness timed out; install rolled back |
| 9 | the command was run for another user through sudo/pkexec |
| 10 | corrupt state or state written by a newer version |

Exits `1`, `4`, `6`, `7`, `9` and `10` are in `RestartPreventExitStatus`, so a
systemd restart does not loop on them. Fix the cause (stop the foreign listener,
free the port, repair or restore the state), then
`systemctl --user reset-failed routelatch.service` and start again.

## Proxy environment for new processes

`routelatch env status|on|off|auto` manages the standard proxy variables for
new processes (D49/D62). The engine writes
`~/.config/environment.d/90-routelatch-proxy.conf`,
`~/.config/routelatch/env.sh`, guarded blocks for the shell rc files, Git, npm
and pip, and calls `systemctl --user set-environment` as a best effort. The
exact files, values and modes are in "Proxy environment for apps" in
`README.md`.

For APT/DNF5 there is an optional root helper. Install it once with
`sudo routelatch env system setup` (default listener
`http://127.0.0.1:8317`; pass `--proxy` if you changed the HTTP listen address),
or with the tray's `Install/repair package-manager proxy helper…` action (system
authorization dialog; fixed argv passes the configured HTTP listener as an `http://` URL; the installer requires the running configuration to be known);
it is not installed by the package. It writes only the two fixed drop-ins and is
removed with `sudo routelatch env system uninstall` or `Remove package-manager
proxy helper…` in the tray. Rerun setup after upgrading
the RouteLatch binary so the copied helper and units are refreshed; without
`--proxy` it keeps the listener recorded by the earlier setup. DNF4, pacman and
zypper keep their own environment-based path.

- **With the opt-in service or autostart:** on a clean stop or shutdown the
  engine reverts the environment, so a new login does not inherit a proxy that
  points at a dead listener; the next start applies the saved mode again. A
  crash cannot run that revert, so the files can outlive the process;
  restarting the app or service applies the current values again. `routelatch
  env off` needs the service running, because the bare `env` command is a
  management operation and exits `3` when no service is available. Keep `auto`
  when the environment should follow the desktop proxy. `on` keeps it applied
  whenever the service has open listeners, which is the useful choice on a VPS
  without a desktop session.
- **When it takes effect:** `environment.d` is read when the user's systemd
  manager starts (a new login), and a shell block only by a new terminal. The
  `systemctl --user set-environment` call covers user units started after it,
  but not an already-running unit, terminal or application. Restart the
  affected unit or open a new terminal; an already-running program keeps its
  environment. Only the desktop proxy can cover applications that read system
  settings.
- **On a VPS with no desktop proxy:** `auto` has nothing to follow and stays
  off, so choose `routelatch env on`. `env status` shows the files and any
  drift. `routelatch env off` restores the values that existed before RouteLatch
  applied, removes everything RouteLatch wrote (a value changed by hand in the
  meantime is kept and only reported by name), and belongs in the uninstall
  steps below while the service is still running.

The files belong to the user, not to a data directory: two independent
instances share them and the last one to apply wins.

## Uninstall

Restore the optional desktop proxy **before** removing the binary. This restore
is offline: it needs the ownership snapshot in the RouteLatch state directory,
not a running service.

```sh
routelatch desktop proxy restore
routelatch env off              # only if the proxy environment was applied
sudo routelatch env system uninstall  # only if the package-manager helper was installed
routelatch service uninstall    # only if you installed the opt-in service
routelatch autostart disable    # only if you enabled login autostart
rm -f "$HOME/.local/bin/rlch"
rm "$HOME/.local/bin/routelatch"
```

For a package install, remove it with the package manager after disabling the
service/autostart. The config and state directories are not removed by these
commands; deleting them would discard the user's rules and the desktop
ownership record.

## Migrating from the old packaged unit

Releases up to `v0.1.3` shipped a systemd user unit whose
`ExecStart` was `routelatch run` (the old foreground command). In this revision
plain `run` is the detached app/tray, so **stop and remove the old unit before
upgrading**. Do not leave it enabled: it would either fail to keep a service
process or start an app that a service should own.

1. Stop and disable the old unit:
   ```sh
   systemctl --user disable --now routelatch.service
   ```
2. Remove the old unit files and their enablement symlink. The manager's config
   base may differ from your shell's `$XDG_CONFIG_HOME`; check it with
   `systemctl --user show-environment | grep XDG_CONFIG_HOME`.
   ```sh
   # old package unit (root-owned); a package upgrade removes it too
   sudo rm -f /usr/lib/systemd/user/routelatch.service
   # old tarball/manual unit and its wants symlink
   rm -f "$HOME/.config/systemd/user/routelatch.service"
   rm -f "$HOME/.config/systemd/user/default.target.wants/routelatch.service"
   # if the manager base differs, remove that copy and symlink as well
   systemctl --user daemon-reload
   ```
3. Upgrade the package or replace the tarball binary, keeping `rlch` as the
   same relative symlink (the short command is unchanged).
4. Choose one setup:
   ```sh
   routelatch autostart enable    # desktop login
   # or
   routelatch service install     # server/VPS, opt-in user unit
   ```

If the old unit is forgotten, the migration window makes the failure explicit
rather than starting a second engine:

- **Same data directory:** the old engine holds the legacy lock for that
  instance (its `<StateDir>/state.lock` and the R12 runtime layouts). A new
  engine probes and refuses that lock with exit `4` before binding anything,
  **even when the old engine is in `stopped` mode with no listener**.
- **Different data directory (for example old default engine + new
  `--data-dir`):** the two instances are independent by design and may collide
  on ports. Migration must stop and disable the old instance explicitly; the
  new locks are deliberately not global.
- **Custom `XDG_RUNTIME_DIR`:** an old default engine started with an
  unpredictable custom runtime may be invisible to the migration probe. Stop
  the old unit explicitly; that step is always required, not optional.

This legacy-lock accommodation exists for one release only. After it is
removed, an old engine must have been stopped; the explicit `disable --now`
above is the supported migration.

## Crash recovery

A crash can leave a GNOME/KDE desktop setting pointing at a dead listener. Do
not edit the setting by hand if it can be avoided:

```sh
routelatch desktop proxy restore
```

This command uses the recorded previous value and only reverts keys that still
hold the value RouteLatch wrote. Keys the user changed in the meantime are left
alone. If the tool (`gsettings`, `kwriteconfig6/5`) is not installed, the
command reports that and leaves the ownership record in place for a later retry.

## What was verified

The package and unit layout are checked offline: `scripts/check-package.sh`
rejects any unit, autostart entry, systemd path or maintainer script in the
tarball, `.deb` and RPM spec. The `service`/`autostart` behavior, unit content,
ownership, idempotence, adoption with `--force`, rollback and conflict handling
are covered by fake-manager unit tests that never touch a real systemd manager
(`go test ./cmd/routelatch ./internal/service`).

A read-only check against the real user manager is opt-in; it only reads status
and does not write, start, stop or reload anything:

```sh
ROUTELATCH_SYSTEMD_SERVICE_STATUS=1 go test -count=1 -v -run TestRealUserManagerServiceStatus ./cmd/routelatch/
```

A real `service install`/uninstall/rollback run, real linger, and real
autostart at login remain unverified on this host (its live unit must not be
touched) and are tracked for R13-F/release acceptance. The old packaged-unit
lifecycle test was retired together with the packaged unit.
