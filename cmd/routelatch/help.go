package main

import (
	"fmt"
	"strings"
)

// helpField is one documented argument or flag: spec is the form printed on
// the page (for example "<host:port>" or "--socks HOST:PORT") and desc says
// what it means, including any default and whether the form is required.
type helpField struct {
	spec string
	desc string
}

// helpEntry is one help page. path is the command words without the program
// name ("pool add", "tun setup", "desktop proxy set"). Entries whose path
// contains a space are listed under their parent by splitting on the last
// word. global, when set, supplies the exact lines the root usage prints for a
// top-level command; otherwise the root usage derives one line from path and
// summary. Hidden commands have no entry at all.
type helpEntry struct {
	path    string
	summary string
	usage   []string
	args    []helpField
	flags   []helpField
	notes   []string
	global  []string
	// alias is the short subcommand spelling accepted at dispatch (D53). It is
	// printed as one line; aliases never get their own page.
	alias string
}

var helpEntries = []helpEntry{
	{
		path:    "run",
		summary: "start the detached app and tray (returns after readiness)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] run [--headless]"},
		global: []string{
			"run                       start the detached app and tray (returns after readiness)",
			"run --headless            start the engine in the foreground (terminal, SSH, service)",
		},
		flags: []helpField{
			{"--headless", "run the engine in the foreground without the app or tray (default: off)"},
		},
		notes: []string{
			"Without --headless, run starts the detached supervisor and tray and returns once the management socket reports ready. Ctrl-C while it is still starting tears the new process down.",
			"--headless is the foreground engine used by a terminal, SSH session or the systemd user service. The supervisor and tray entrypoints are internal and are not user commands.",
		},
	},
	{
		path:    "version",
		summary: "show build version, commit and date",
		usage:   []string{"routelatch [--json] version"},
		alias:   "-v, --version",
		notes: []string{
			"Takes no arguments or flags. Works without a service, socket or data directory; an unstamped build reports 'dev (unstamped build)'.",
			"-v and --version are accepted as top-level aliases of version; they take no arguments either.",
		},
	},
	{
		path:    "status",
		summary: "show mode, listeners, pool and connections",
		usage:   []string{"routelatch [--json] [--data-dir DIR] status"},
		alias:   "st",
		notes: []string{
			"Takes no arguments or flags. Prints mode, selected exit, readiness, listeners, pool counts, connection counts, the authoritative DNS view (status.dns) and fixed warnings from top-level status.warnings. It never prints the resolver URL. Exits 3 when RouteLatch is not running.",
		},
	},
	{
		path:    "mode",
		summary: "switch routing mode: targeted, all-proxy, all-direct or stopped",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mode <mode>"},
		args: []helpField{
			{"<mode>", "required: targeted, all-proxy, all-direct or stopped"},
		},
		notes: []string{
			"targeted sends only approved destinations through the pool and everything else direct; all-proxy sends everything except the documented local-network exception through the pool; all-direct is an explicit no-pool choice and keeps the listener available.",
			"Switching to all-proxy while no exit has proven connectivity prints a fixed notice on stderr. On an interactive terminal the command first asks a cancelable yes/no question; answering No sends no request and leaves the mode unchanged. With --json or a non-interactive stdin the notice is printed and the switch continues.",
			"Unique prefixes are accepted: t (targeted), all-p (all-proxy), all-d (all-direct), s (stopped). An ambiguous prefix is a usage error (exit 2) that lists the candidates.",
			"stopped closes the listeners and live connections; leaving stopped mode requires a restart. A mode change closes conflicting live and pending connections, including idle pooled and hijacked CONNECT channels.",
		},
	},
	{
		path:    "tun",
		summary: "system-wide TUN mode",
		usage: []string{
			"routelatch [--json] [--data-dir DIR] tun <command>",
			"sudo routelatch tun setup [--socks HOST:PORT] [--force]",
			"sudo routelatch tun uninstall",
		},
		global: []string{
			"tun status|on|off         system-wide TUN mode (needs 'sudo routelatch tun setup')",
			"tun setup|uninstall       install/remove the privileged TUN helper (sudo CLI or tray)",
		},
		notes: []string{
			"TUN is an overlay on targeted, all-proxy or all-direct. Plain DNS stays direct unless the independent DNS switch is on ('dns on'), and non-DNS UDP follows udp_mode (off, on-block or on-fallback).",
			"The privileged helper is installed once with 'sudo routelatch tun setup'; status, on and off talk to the running service.",
			"Run 'routelatch tun help' for this text.",
		},
	},
	{
		path:    "tun status",
		summary: "show system-wide TUN mode and its safe reason",
		usage:   []string{"routelatch [--json] [--data-dir DIR] tun status"},
		notes: []string{
			"Takes no arguments or flags. Reports the helper state, interface, DNS/UDP details and the last safe reason.",
		},
	},
	{
		path:    "tun on",
		summary: "enable system-wide TUN mode",
		usage:   []string{"routelatch [--json] [--data-dir DIR] tun on"},
		notes: []string{
			"Takes no arguments or flags. Only valid while mode is not stopped; the installed helper is required.",
		},
	},
	{
		path:    "tun off",
		summary: "disable TUN mode and clear the saved preference",
		usage:   []string{"routelatch [--json] [--data-dir DIR] tun off"},
		notes: []string{
			"Takes no arguments or flags.",
		},
	},
	{
		path:    "tun setup",
		summary: "install the privileged TUN helper (sudo; also from the tray TUN menu)",
		usage:   []string{"sudo routelatch tun setup [--socks HOST:PORT] [--force]"},
		flags: []helpField{
			{"--socks HOST:PORT", "engine loopback SOCKS listener (default: 127.0.0.1:8318)"},
			{"--force", "replace a unit/config/tmpfiles entry RouteLatch does not own, after stopping it (default: off)"},
		},
		notes: []string{
			"setup writes root-owned /etc/systemd/system/routelatch-tun.{service,socket}, /etc/routelatch/tun.json, /etc/tmpfiles.d/routelatch-tun.conf and a root-owned helper binary under /usr/libexec/routelatch/. The tmpfiles entry recreates /run/routelatch-tun after boot so the non-root engine can reach the 0600 control socket.",
			"It records the invoking user's uid from SUDO_UID or PKEXEC_UID and refuses to install for root. --socks must be a loopback IP literal. A foreign unit is only replaced with --force and only while it is inactive. A failed install restores the previous files.",
			"The tray TUN menu can also install or remove the helper through pkexec using the configured loopback SOCKS listener; setup and uninstall remain available here for sudo use.",
			"Run 'sudo routelatch tun uninstall' to remove only the files installed by setup.",
		},
	},
	{
		path:    "tun uninstall",
		summary: "remove only the helper installed by setup (sudo; also from the tray TUN menu)",
		usage:   []string{"sudo routelatch tun uninstall"},
		notes: []string{
			"Takes no arguments or flags. Stops and disables the socket before the service, then removes only files carrying the RouteLatch marker, the proven root-owned binary/config and the known runtime lease/socket. It never removes user state or unrelated settings.",
		},
	},
	{
		path:    "mac",
		summary: "per-profile Wi-Fi/Ethernet MAC randomization",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mac <command>"},
		global: []string{
			"mac status|apply|revert   per-profile MAC randomization (requires TUN off)",
			"mac reset --force         discard the pending MAC journal without changing NetworkManager",
		},
		notes: []string{
			"Only the active Wi-Fi or Ethernet profile behind the default route is changed; global NetworkManager defaults, other profiles and system settings are untouched.",
			"Apply and revert reconnect the link, so they are refused while TUN is on, starting or stopping. Reset only discards the pending journal and never contacts NetworkManager.",
			"Randomization hides only the link-layer address from observations after the connection activates; it is not anonymity.",
		},
	},
	{
		path:    "mac status",
		summary: "show the active profile's stored and live MAC state",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mac status"},
		notes: []string{
			"Takes no arguments or flags and always reports when the service is running. It prints the selected profile and device, the stored cloned-MAC value, the live and permanent addresses, and whether NetworkManager allows promptless modification.",
		},
	},
	{
		path:    "mac apply",
		summary: "apply stable or random clone-MAC mode to the active profile",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mac apply <stable|random> [--yes]"},
		args: []helpField{
			{"<stable|random>", "required: stable keeps one generated address per network; random generates one per activation"},
		},
		flags: []helpField{
			{"--yes", "confirm a destructive change on a non-interactive terminal (default: off)"},
		},
		notes: []string{
			"stable uses stable-ssid on Wi-Fi and stable on Ethernet; random generates a new address on every activation.",
			"The previous cloned-MAC value is journaled before anything is written. On an interactive terminal the command asks a cancelable yes/no question; with --json or a non-interactive stdin it refuses unless --yes is given.",
			"It is refused while TUN is on, starting or stopping, because reactivating the link would break TUN. Run 'tun off' first.",
		},
	},
	{
		path:    "mac revert",
		summary: "restore the journaled cloned-MAC value",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mac revert [--yes]"},
		flags: []helpField{
			{"--yes", "confirm a destructive change on a non-interactive terminal (default: off)"},
		},
		notes: []string{
			"Restores the exact value recorded before the last apply, including an unset value, and reactivates the profile only when it was active at apply time and NetworkManager still reports it active. With no journal it is a no-op.",
			"On an interactive terminal it asks a cancelable yes/no question; with --json or a non-interactive stdin it refuses unless --yes is given. It is refused while TUN is on, starting or stopping.",
		},
	},
	{
		path:    "mac reset",
		summary: "discard the pending MAC journal (explicit force)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] mac reset --force [--yes]"},
		flags: []helpField{
			{"--force", "required: acknowledge that the recorded previous MAC value is abandoned (default: off)"},
			{"--yes", "confirm the discard on a non-interactive terminal (default: off)"},
		},
		notes: []string{
			"Deletes the pending journal without contacting NetworkManager, so it also works offline and while TUN is on. The previous cloned-MAC value will no longer be restored automatically.",
			"--force is required even on an interactive terminal. With --json or a non-interactive stdin it also needs --yes.",
		},
	},
	{
		path:    "udp",
		summary: "UDP pilot preference and applied TUN UDP route",
		usage:   []string{"routelatch [--json] [--data-dir DIR] udp <command>"},
		global: []string{
			"udp status|mode <mode>    UDP pilot preference, applied TUN UDP route and counters",
			"udp failover <on|off>     opt-in pre-send retry on one other exit after a capability refusal",
		},
		notes: []string{
			"'udp mode' applies the same live switch as 'config set udp_mode': when TUN is on the route is configured first, then the relay, then the value is persisted. The response reports closed live/pending flows.",
			"'udp failover' changes only new flow admission; open flows, TCP health/selection and a manual pin are unchanged.",
		},
	},
	{
		path:    "udp status",
		summary: "show udp_mode, the applied TUN UDP route and counters",
		usage:   []string{"routelatch [--json] [--data-dir DIR] udp status"},
		notes: []string{
			"Takes no arguments or flags. Without confirmed TUN mode the route fields are absent and a state line explains why.",
		},
	},
	{
		path:    "udp mode",
		summary: "live-switch udp_mode",
		usage:   []string{"routelatch [--json] [--data-dir DIR] udp mode <mode>"},
		args: []helpField{
			{"<mode>", "required: off, on-block or on-fallback"},
		},
		notes: []string{
			"off disables UDP proxying; on-block proxies UDP while the pool allows it and blocks otherwise; on-fallback proxies UDP and falls back to direct when the pool cannot carry it.",
			"Unique prefixes are accepted: of (off), on-b (on-block), on-f (on-fallback). An ambiguous prefix is a usage error (exit 2) that lists the candidates.",
		},
	},
	{
		path:    "udp failover",
		summary: "opt in to one pre-send UDP exit retry after a capability refusal",
		usage:   []string{"routelatch [--json] [--data-dir DIR] udp failover <on|off>"},
		args: []helpField{
			{"<on|off>", "required: off (default) or on"},
		},
		notes: []string{
			"on retries at most one other exit, only before the first datagram is sent and only after an explicit exit capability refusal. Timeout/ambiguous/payload/sidecar failures, a sent datagram and a manual pin never trigger a retry.",
			"The retry uses a read-only selection: TCP health, ranking, the automatic current exit and the manual pin are unchanged. The default is off.",
			"Unique on/off prefixes are accepted. Toggling is live for new flows and closes nothing.",
		},
	},
	{
		path:    "dns",
		summary: "captured DNS through the pool (DoH, off by default)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] dns <command>"},
		global: []string{
			"dns status [--json]        show the DNS path, resolver state and fixed warnings",
			"dns on|off                 toggle captured DNS through the pool (off by default)",
		},
		notes: []string{
			"DNS is an independent switch, not a routing mode or udp_mode. When off (the default) captured plain DNS keeps the phase-one direct path and no DNS forwarder is used.",
			"When on, captured UDP/TCP DNS is resolved by the configured https DoH resolver through the pool with bounded fail-closed behavior; there is no direct fallback and no cache in this release. The resolver host is an IP literal or an ASCII DNS hostname (resolved only by the selected exit, never locally); the URL's canonical path applies RFC 3986 dot-segment removal and uppercase percent-escape hex with '/' or empty defaulting to /dns-query. Systems DNS is never changed.",
			"The resolver URL and optional dns_resolver_server_name override are explicit user config: change them with 'routelatch config set dns.resolver https://<ip-or-hostname>[:port]/<path>' and 'routelatch config set dns.resolver_server_name <hostname|''>' (empty string clears). The override is valid only with an IP-literal resolver and sets TLS verification/SNI and HTTP authority. Only 'routelatch config get' displays either value (config set omits both, including JSON). status, dns status, tray, logs and doctor never show the resolver URL, server name, a query, a domain, a destination or an exit.",
			"Valid DoH redirects (301/302/303/307/308) are followed at most three redirects (three hops, four requests) per query through the same pool path; missing, invalid, looping or excess redirects fail closed with dns_resolver_redirect_invalid.",
			"DNS through the pool needs the DNS-aware TUN helper and TUN on to capture queries; 'dns on' with TUN off or stopped stores the wish and reports state=off until TUN is on. The external Xray engine (TCP and UDP) is supported with TUN and DNS-through-pool.",
		},
	},
	{
		path:    "dns status",
		summary: "show the DNS path, resolver state and fixed warnings",
		usage:   []string{"routelatch [--json] [--data-dir DIR] dns status"},
		notes: []string{
			"Takes no arguments or flags besides the global --json. The JSON payload is {dns, warnings}: dns is the authoritative status.dns object and has no warnings field; DNS warnings appear only in top-level warnings (and status.warnings). desired is direct or pool; actual is direct, pool or unavailable; state is off, applied, applying, mismatch or error; resolver is configured, missing or invalid and is derived from the complete resolver and server-name pair (never either value); last_error uses only fixed identifiers.",
			"Pinned state mapping: desired=direct reports actual=direct, state=off. desired=pool with TUN off or mode stopped reports actual=direct, state=off with warning dns_pool_requires_tun. desired=pool with TUN on reports applying during a resolver or server-name swap, applied for a healthy pool path, mismatch on disagreement and error when unavailable; a persisted missing or invalid resolver pair with pool desired is unavailable/error. An unknown actual value is never shown as direct.",
			"status.tun.dns mirrors status.dns.actual as direct, pool or unavailable. Fixed warning identifiers: dns_pool_requires_tun, dns_pool_unavailable, dns_pool_unsupported, dns_resolver_missing, dns_resolver_invalid, dns_resolver_tls_invalid, dns_resolver_redirect_invalid, dns_pool_unapproved_visible, dns_pool_all_direct and dns_pool_mode_mismatch.",
		},
	},
	{
		path:    "dns on",
		summary: "route captured DNS through the pool (DoH)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] dns on"},
		notes: []string{
			"Takes no arguments or flags. Validates the configured dns_resolver and dns_resolver_server_name pair and TUN helper capability before committing. A missing or invalid resolver pair is an invalid/usage error (exit 2), not a silent direct result; an unsupported helper or failed capability check returns unsupported/dns_pool_unsupported (exit 7).",
			"With TUN off or mode stopped the wish is stored and DNS stays direct (state=off, warning dns_pool_requires_tun) until TUN is on. In targeted mode the resolver/exit may see unapproved destination names (dns_pool_unapproved_visible); in all-direct mode captured DNS uses the pool with dns_pool_all_direct and fails closed when no exit is usable.",
			"Set the resolver first with 'config set dns.resolver https://<ip-or-hostname>[:port]/<path>', optionally with 'config set dns.resolver_server_name <hostname>'; neither value appears in status, tray or this command's output and only 'config get' displays them.",
		},
	},
	{
		path:    "dns off",
		summary: "restore the phase-one direct DNS path",
		usage:   []string{"routelatch [--json] [--data-dir DIR] dns off"},
		notes: []string{
			"Takes no arguments or flags. Always succeeds as a command and restores direct DNS; the forwarder stops and captured DNS returns to the phase-one direct rule. If the helper cannot confirm the swap, status reports unavailable/error with a fixed warning instead of claiming direct.",
			"Removing dns_resolver or dns_resolver_server_name is optional and remains explicit config.",
		},
	},
	{
		path:    "rules",
		summary: "manage approved destinations",
		usage:   []string{"routelatch [--json] [--data-dir DIR] rules <command>"},
		global: []string{
			"rules list|add|set-kind|remove   manage approved destinations",
		},
		notes: []string{
			"Adding or removing an approved route is an explicit user action. Diagnostics only propose rules; they never change this list.",
		},
	},
	{
		path:    "rules list",
		summary: "list approved destinations",
		usage:   []string{"routelatch [--json] [--data-dir DIR] rules list"},
		alias:   "ls",
		notes: []string{
			"Takes no arguments or flags.",
		},
	},
	{
		path:    "rules add",
		summary: "approve one destination",
		usage:   []string{"routelatch [--json] [--data-dir DIR] rules add [--kind KIND] [--note NOTE] [--narrow] <hostname|ip|cidr>"},
		args: []helpField{
			{"<hostname|ip|cidr>", "required: the destination to approve"},
		},
		flags: []helpField{
			{"--kind KIND", "domain, domain_suffix, ip or cidr (default: auto-detect from the input)"},
			{"--note NOTE", "display note stored with the rule (default: empty)"},
			{"--narrow", "for domain_suffix, keep the typed host instead of deriving its registrable domain (eTLD+1) (default: off)"},
		},
		notes: []string{
			"domain matches one exact hostname; domain_suffix also matches subdomains. A domain_suffix rule is stored on the host's registrable domain (developers.googleapis.com becomes googleapis.com) unless --narrow is set. Adding a rule never weakens destination TLS or replays a request.",
		},
	},
	{
		path:    "rules set-kind",
		summary: "switch one rule between exact host and domain suffix",
		usage:   []string{"routelatch [--json] [--data-dir DIR] rules set-kind [--narrow] <rule-id> <exact|suffix>"},
		args: []helpField{
			{"<rule-id>", "required: the id shown by 'rules list'"},
			{"<exact|suffix>", "required: exact for one hostname, suffix for its subdomains too"},
		},
		flags: []helpField{
			{"--narrow", "when converting to suffix, keep the typed host instead of deriving its registrable domain (eTLD+1) (default: off)"},
		},
		notes: []string{
			"Only domain and domain_suffix rules can be converted; an IP or CIDR rule keeps its kind. The rule keeps its id, note, origin and added time, and the result is normalized and validated like a new rule. Converting to suffix derives the registrable domain (eTLD+1) unless --narrow is set.",
			"A conversion that would duplicate another rule is refused. Connections that the new kind no longer matches are closed.",
		},
	},
	{
		path:    "rules remove",
		summary: "remove one approved destination",
		usage:   []string{"routelatch [--json] [--data-dir DIR] rules remove <rule-id>"},
		args: []helpField{
			{"<rule-id>", "required: the id shown by 'rules list'"},
		},
		alias: "rm",
	},
	{
		path:    "bypass",
		summary: "manage destinations that always go direct",
		usage:   []string{"routelatch [--json] [--data-dir DIR] bypass <command>"},
		global:  []string{"bypass list|add|remove           keep destinations direct in every mode"},
		notes: []string{
			"A bypass entry is an explicit direct-route exception. It wins over an approved rule and applies in targeted and all-proxy, including traffic captured by TUN. It never reopens a stopped service.",
			"Domain suffixes, IPs and IPv4 CIDRs are also added to the managed NO_PROXY value. An exact domain is enforced by RouteLatch but is not copied to NO_PROXY, because clients treat a NO_PROXY hostname as a suffix; an IPv6 CIDR prefix is router-only because httpx 0.27-0.29 cannot construct a client on one.",
		},
	},
	{
		path:    "bypass list",
		summary: "list direct bypass entries",
		usage:   []string{"routelatch [--json] [--data-dir DIR] bypass list"},
		notes: []string{
			"Takes no arguments or flags.",
		},
	},
	{
		path:    "bypass add",
		summary: "keep one destination direct",
		usage:   []string{"routelatch [--json] [--data-dir DIR] bypass add [--kind KIND] [--note NOTE] [--narrow] <hostname|ip|cidr>"},
		args: []helpField{
			{"<hostname|ip|cidr>", "required: the destination to keep direct"},
		},
		flags: []helpField{
			{"--kind KIND", "domain, domain_suffix, ip or cidr (default: auto-detect from the input)"},
			{"--note NOTE", "display note stored with the entry (default: empty)"},
			{"--narrow", "for domain_suffix, keep the typed host instead of deriving its registrable domain (eTLD+1) (default: off)"},
		},
		notes: []string{
			"domain matches one exact hostname; domain_suffix also matches subdomains. A domain_suffix entry is stored on the host's registrable domain (developers.googleapis.com becomes googleapis.com) unless --narrow is set. A local, LAN or public-suffix operand is refused like an approved rule.",
			"TCP and UDP/QUIC follow the entry. A domain entry matches only a destination whose hostname is known; plain UDP without sniffable identity matches IP/CIDR entries only.",
			"Changing the list advances the policy version and closes connections whose route no longer matches.",
		},
	},
	{
		path:    "bypass remove",
		summary: "remove one direct bypass entry",
		usage:   []string{"routelatch [--json] [--data-dir DIR] bypass remove <bypass-id>"},
		args: []helpField{
			{"<bypass-id>", "required: the id shown by 'bypass list'"},
		},
	},
	{
		path:    "pool",
		summary: "manage the exit pool",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool <command>"},
		global: []string{
			"pool list|sources|add|remove|remove-source|repoint|refresh|tcping|real-delay|select|rerank",
			"                          manage the exit pool and its sources",
		},
	},
	{
		path:    "pool list",
		summary: "list pool records and counts",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool list [--limit N] [--offset N]"},
		alias:   "ls",
		flags: []helpField{
			{"--limit N", "page size (default: 100)"},
			{"--offset N", "page offset (default: 0)"},
		},
	},
	{
		path:    "pool sources",
		summary: "list import sources and their last error",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool sources"},
		notes: []string{
			"Takes no arguments or flags. Shows the source id, kind, label, record count and the persisted error from the last refresh. An origin, file path or subscription URL is never printed.",
		},
	},
	{
		path:    "pool repoint",
		summary: "move a file-backed source to a new file",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool repoint <source-id> <path>"},
		args: []helpField{
			{"<source-id>", "required: the source id shown by 'pool sources'"},
			{"<path>", "required: the replacement local file"},
		},
		notes: []string{
			"Only file and v2rayn sources can be repointed. The new file is validated with the same read and import rules as a refresh before anything is stored, so a missing, non-regular or unusable file leaves the source unchanged. The path is stored as an absolute path; another source of the same kind that already points at the same file is refused. The source id, order, records and health history are kept; run 'pool refresh --source <source-id>' afterwards to load the new file.",
		},
	},
	{
		path:    "pool remove-source",
		summary: "remove an import source, optionally with its records",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool remove-source <source-id> [--purge-records]"},
		args: []helpField{
			{"<source-id>", "required: the source id shown by 'pool sources'"},
		},
		flags: []helpField{
			{"--purge-records", "also remove records that no other source references (default: off)"},
		},
		notes: []string{
			"Without --purge-records the source is removed only when every record it owns is also owned by another source. If records would be orphaned the command reports how many and refuses; re-run with --purge-records to remove the source and those records and close their connections.",
		},
	},
	{
		path:    "pool add",
		summary: "add one exit from a share link or local file",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool add [--file] <link-or-path>"},
		args: []helpField{
			{"<link-or-path>", "required: one share link, or a file path with --file"},
		},
		flags: []helpField{
			{"--file", "treat the positional input as a local file (default: off)"},
		},
	},
	{
		path:    "pool remove",
		summary: "remove one pool record and close its connections",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool remove <record-id>"},
		args: []helpField{
			{"<record-id>", "required: the id shown by 'pool list'"},
		},
		alias: "rm",
	},
	{
		path:    "pool refresh",
		summary: "refresh subscription sources",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool refresh [--source ID] [--all] [--allow-empty]"},
		flags: []helpField{
			{"--source ID", "refresh only this source (default: every source)"},
			{"--all", "refresh every source (default: off; the same selection as omitting --source)"},
			{"--allow-empty", "accept a source that returns zero records (default: off)"},
		},
	},
	{
		path:    "pool real-delay",
		summary: "test real delay across dialable pool exits or one target",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool real-delay [--target HOST:PORT] [--exit ID] [--limit N]"},
		flags: []helpField{
			{"--target HOST:PORT", "egress target host:port, tcp://host:port or tls://host:port (default: configured probes.targets; without --target it tests the configured targets across the dialable pool; also available from the tray)"},
			{"--exit ID", "with --target: test only this exit (default: every usable exit)"},
			{"--limit N", "with --target: positive count: test only the first N usable exits in stable pool order (default: all; cannot be combined with --exit)"},
		},
		notes: []string{
			"Without --target, this walks the whole dialable pool in stable pool order with the configured egress targets (the same test as the tray Test real delay action), paging until every exit has been visited rather than stopping at one truncated management slice. It proves egress through the exit by a TLS handshake or first destination byte; it does not do endpoint tcping first.",
			"A hysteria2 sidecar exit without a configured egress target cannot be verified honestly and is reported as unverified, not tested or cooled. If no exit in a non-empty pool could be verified the command fails instead of claiming success; an empty pool reports zero tested exits. Management pages use a stable cursor so pool edits between pages do not skip or duplicate exits, and configured egress targets are attempted even after a transport probe error.",
			"With --target, it tests that one egress target through every usable exit (or the --exit/--limit selection). The tray has an equivalent 'Test real delay with a target…' action with a native dialog; the CLI form remains available.",
		},
	},
	{
		path:    "pool tcping",
		summary: "test TCP/TLS endpoint latency (tcping) of pool exits",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool tcping [--exit ID] [--limit N]"},
		flags: []helpField{
			{"--exit ID", "test only this exit (default: every usable exit)"},
			{"--limit N", "positive count: test only the first N usable exits in stable pool order (default: all; cannot be combined with --exit)"},
		},
		notes: []string{
			"Tcping measures the exit endpoint only: a TCP connect and, for TLS-shaped transports, a TLS handshake. It sends no destination traffic, so it cannot prove egress; use pool real-delay for proof through the exit.",
			"A hysteria2 exit is reached over QUIC/UDP through the sidecar and has no TCP endpoint; tcping skips it and real-delay can test it with an egress target.",
			"Management slices are bounded by the internal probe budget; the CLI resumes automatically from the returned cursor until every requested exit is tested, so a large pool is not left truncated.",
		},
	},
	{
		path:    "pool select",
		summary: "pin one exit or return to automatic ranking",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool select <exit-id|auto>"},
		args: []helpField{
			{"<exit-id|auto>", "required: an exit id from 'pool list', or auto to clear the pin"},
		},
	},
	{
		path:    "pool rerank",
		summary: "re-rank exits now",
		usage:   []string{"routelatch [--json] [--data-dir DIR] pool rerank"},
		notes: []string{
			"Takes no arguments or flags. A manual pin is reported as skipped and stays unchanged.",
		},
	},
	{
		path:    "import",
		summary: "import a share link, file, subscription or v2rayN export",
		usage:   []string{"routelatch [--json] [--data-dir DIR] import <kind> <input>"},
		args: []helpField{
			{"<kind>", "required: link, file, subscription or v2rayn"},
			{"<input>", "required: the link, file path or subscription URL"},
		},
		notes: []string{
			"Imported nodes join the pool only. They cannot change rules, modes, DNS, environment, management or system settings.",
		},
	},
	{
		path:    "diagnose",
		summary: "bounded direct diagnosis of one host:port",
		usage:   []string{"routelatch [--json] [--data-dir DIR] diagnose [--direct] [--pool] <host:port>"},
		alias:   "diag",
		args: []helpField{
			{"<host:port>", "required: the destination to diagnose"},
		},
		flags: []helpField{
			{"--direct", "direct probes (default: off); a direct HTTP 403/451 or a TLS-stage transport close still gets the pool confirmation probe; a TLS timeout keeps the existing D61 timeout path"},
			{"--pool", "pool-path diagnosis (outside v1; default: off)"},
		},
		notes: []string{
			"Diagnosis produces proposals, not active rules, and never replays the user's request. --pool is ignored when --direct is also given.",
			"A destination that is exactly a pool exit server is reported with reason pool_endpoint and never becomes a proposal; use pool tcping or pool real-delay for exit health.",
			"A destination permanently rejected by the user (proposals reject --permanent) is still probed but reported with reason permanently_rejected and creates no proposal; use proposals un-reject to allow it again.",
			"Manual diagnose takes priority over automatic diagnostics for the same destination: queued or in-flight automatic work for it is canceled or skipped, an automatic probe cooldown does not reject the manual diagnosis, and automatic work for that destination waits through the manual 60-second cooldown.",
			"For a hostname on port 443 in targeted mode, diagnose also sends one fixed minimal GET / (no cookie, auth, query, body, or user header). Followable 301/302/303/307/308 redirects to another eligible HTTPS hostname on port 443 are followed with fresh TLS up to three hops (at most four requests, GET-only, no query/fragment/userinfo); invalid, ineligible, looped or over-limit redirects leave the probe unconfirmed and are not evidence. A final direct HTTP 403/451, or a direct TLS handshake that ends in a transport EOF, reset or premature close after TCP connects (not a TLS alert/certificate error; a TLS timeout keeps the existing D61 direct_timeout path without a pool attempt), then gets one read-only pool HTTP confirmation through the currently selected pool exit following the same redirect chain; a proposal is created for the original hostname only when the pool chain ends in an accessible non-403/451 status. The transport-close attempt is direct_tls with outcome tls_blocked; the reason pool_not_accessible means the pool confirmation did not pass.",
		},
	},
	{
		path:    "proposals",
		summary: "inspect and decide diagnostic proposals",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals <command>"},
		global:  []string{"proposals list|accept|reject|un-reject|recheck|clear"},
		notes: []string{
			"Pending and decided proposals live in the running service's memory and are lost on restart. Permanent rejections are an explicit user list stored in state.json (and backups) so those destinations or rules are not suggested again; clear does not remove them.",
		},
	},
	{
		path:    "proposals list",
		summary: "list pending, decided and permanently rejected proposals",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals list"},
		alias:   "ls",
		notes: []string{
			"The JSON payload keeps the in-memory proposals under proposals and the persisted permanent rejections separately under rejected_permanently.",
		},
	},
	{
		path:    "proposals accept",
		summary: "accept one proposal as an approved rule",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals accept <proposal-id>"},
		args: []helpField{
			{"<proposal-id>", "required: the proposal id shown by 'proposals list'"},
		},
		notes: []string{
			"A pending proposal whose destination is a pool exit server, or whose suffix acceptance would cover one, is refused with policy_denied; exact acceptance of a normal proposal remains available.",
		},
	},
	{
		path:    "proposals reject",
		summary: "reject one proposal, optionally forever",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals reject [--note NOTE] [--permanent] <proposal-id>"},
		args: []helpField{
			{"<proposal-id>", "required: the proposal id shown by 'proposals list'"},
		},
		flags: []helpField{
			{"--note NOTE", "decision note (default: empty)"},
			{"--permanent", "persist a permanent rejection in state and suppress future suggestions for this destination or rule (default: off; without it the rejection is memory-only like before)"},
		},
		notes: []string{
			"A permanent route rejection is keyed by destination without its port; a permanent unroute rejection is keyed by the rule ID and is dropped automatically when that rule no longer exists. The pending proposal is removed from memory and its ID moves to rejected_permanently; diagnose reports reason permanently_rejected and creates no proposal. Use 'proposals un-reject' to reverse it.",
		},
	},
	{
		path:    "proposals un-reject",
		summary: "remove one permanent rejection",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals un-reject <proposal-id>"},
		args: []helpField{
			{"<proposal-id>", "required: the rejection id shown under rejected_permanently by 'proposals list'"},
		},
		notes: []string{
			"Only the explicit permanent rejection list is edited; future eligible failures may create a proposal again. Missing ids exit with not_found (5).",
		},
	},
	{
		path:    "proposals recheck",
		summary: "recheck one proposal",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals recheck <proposal-id>"},
		args: []helpField{
			{"<proposal-id>", "required: the proposal id shown by 'proposals list'"},
		},
		notes: []string{
			"A rejected proposal stays rejected when recheck appends fresh evidence; accepted or expired proposals are refused before any probe.",
			"Manual recheck takes priority over automatic diagnostics for the same destination: queued or in-flight automatic work for it is canceled or skipped, an automatic probe cooldown does not reject the manual recheck, and automatic work for that destination waits through the manual 60-second cooldown.",
			"For a hostname on port 443 in targeted mode, recheck also sends one fixed minimal GET / (no cookie, auth, query, body, or user header). Followable 301/302/303/307/308 redirects to another eligible HTTPS hostname on port 443 are followed with fresh TLS up to three hops (at most four requests, GET-only, no query/fragment/userinfo); invalid, ineligible, looped or over-limit redirects leave the probe unconfirmed and are not evidence. A final direct HTTP 403/451 attempt gives direct_http/pool_http with http_status; a direct TLS handshake that ends in a transport EOF, reset or premature close after TCP connects appears as direct_tls with outcome tls_blocked followed by pool_http (a TLS timeout keeps the existing D61 direct_timeout path without a pool attempt). Evidence is added for the original hostname only when the pool response, following the same redirect chain, is an accessible non-403/451 final status. The reason pool_not_accessible means the pool confirmation did not pass.",
		},
	},
	{
		path:    "proposals clear",
		summary: "clear decided and expired proposals, or all proposals with --all",
		usage:   []string{"routelatch [--json] [--data-dir DIR] proposals clear [--all]"},
		flags: []helpField{
			{"--all", "remove every proposal, including pending ones, without waiting for retention (default: off)"},
		},
		notes: []string{
			"Clear and clear --all only edit in-memory proposals; the permanent rejection list is kept until removed with 'proposals un-reject'.",
		},
	},
	{
		path:    "config",
		summary: "get, set or locate configuration",
		usage:   []string{"routelatch [--json] [--data-dir DIR] config <command>"},
		global:  []string{"config get|set|path"},
	},
	{
		path:    "config get",
		summary: "show the current configuration",
		usage:   []string{"routelatch [--json] [--data-dir DIR] config get"},
		notes: []string{
			"Takes no arguments or flags. This is the only command that displays the user-supplied dns_resolver URL and dns_resolver_server_name (when set), alongside dns_via_pool; status, dns status, tray and doctor never show either value.",
		},
	},
	{
		path:    "config set",
		summary: "change one configuration value",
		usage:   []string{"routelatch [--json] [--data-dir DIR] config set <key> <value...>"},
		args: []helpField{
			{"<key>", "required: http_listen, socks_listen, log_level, udp_mode, udp_failover, dns.resolver, dns.resolver_server_name, privacy.tls_fragment, updates.check, updates.auto_install, diagnostics.* or probes.*"},
			{"<value...>", "required: the value; remaining words are joined with spaces"},
		},
		notes: []string{
			"http_listen and socks_listen must be literal loopback host:port values (defaults 127.0.0.1:8317 and 127.0.0.1:8318). log_level is debug, info, warning, error or none (default info). udp_mode is off, on-block or on-fallback (default on-block). udp_failover is on or off (default off).",
			"The external Xray engine is always used for Xray-native exits (TCP and UDP, including under TUN and DNS-through-pool); there is no embedded routing engine and no engine.external setting. The absolute ROUTELATCH_XRAY_EXEC override or <state-dir>/engines/xray/current/xray (calendar-coded YY.MM.BUILD at least 26.12.22) is required; a missing binary is installed automatically at startup from the verified release channel, fail-closed when unavailable.",
			"updates.check controls automatic release checks (on by default, at most once per 24h) and updates.auto_install controls automatic verified patch installs (off by default; the engine is never restarted). privacy.tls_fragment on splits eligible TLS/REALITY TCP ClientHello writes and takes effect at the next engine start; the response warns that some TLS endpoints reject a fragmented ClientHello (for example Cloudflare-fronted exits), so all exit connections may time out and the pool may show no healthy exit until it is turned off and the engine restarted.",
			"dns.resolver is an https URL with an IP-literal host (IPv4 or bracketed IPv6) or an ASCII DNS hostname (lowercase canonical LDH labels, at least two labels, last label not all digits, no leading/trailing dot, no IDNA/Unicode), optional port 1-65535, and an optional path starting with '/' (empty or '/' defaults to /dns-query; the canonical path applies RFC 3986 dot-segment removal, uppercase percent-escape hex and preserved trailing slashes). Query strings (even empty), fragments, userinfo, credentials, backslashes and non-lowercase https are rejected. Loopback, link-local, unspecified, multicast, zoned and special-use resolver IPs are refused; resolver hostnames are resolved only by the selected exit, never locally or through system DNS. A valid DoH redirect (301/302/303/307/308) is followed at most three redirects (three hops, four requests) per query; missing, invalid, looping or excess redirects fail closed with dns_resolver_redirect_invalid. The validated change applies to captured DNS through the pool without bumping PolicyVersion; existing non-DNS connections stay open. dns_via_pool cannot be set directly: use 'dns on' or 'dns off'.",
			"dns.resolver_server_name is an optional ASCII DNS hostname (lowercase canonical, never an IP literal) valid only with an IP-literal dns.resolver (IP-literal-only override); it sets TLS certificate verification/SNI and HTTP Host/:authority while the TCP destination stays the resolver IP. Set it to '' (empty string) to clear (always accepted and idempotent); changing dns.resolver to a hostname URL while an override is stored is refused until the override is cleared. Changing either dns.resolver or dns.resolver_server_name cancels in-flight DNS queries and swaps upstream connections with no direct window and no PolicyVersion bump.",
			"diagnostics keys: enabled, queue_limit, max_concurrent, retention_days. probes keys: targets, timeout_ms, cooldown_base, cooldown_max. Some values persist but keep their startup value until a restart; the response says so.",
			"The response echoes the stored values; dns_resolver and dns_resolver_server_name are omitted from config set output (including JSON) and only 'config get' displays them.",
		},
	},
	{
		path:    "update",
		summary: "check, install or show engine releases",
		usage:   []string{"routelatch [--json] [--data-dir DIR] update <command>"},
		global:  []string{"update status|check|install <xray|sing-box>"},
	},
	{
		path:    "update status",
		summary: "show cached engine versions and update availability",
		usage:   []string{"routelatch [--json] [--data-dir DIR] update status"},
		notes: []string{
			"Takes no arguments or flags and never touches the network. It reports the automatic-check and auto-install preferences, the last check time and one row per engine (current, latest, installed path, error, confirmation and reason).",
		},
	},
	{
		path:    "update check",
		summary: "check GitHub for the latest stable engine releases",
		usage:   []string{"routelatch [--json] [--data-dir DIR] update check"},
		notes: []string{
			"Performs one explicit release check and prints the same status object. Checks leave directly, never through TUN or an environment proxy, and share a single-flight guard with the automatic check.",
		},
	},
	{
		path:    "update install",
		summary: "install the latest verified stable release for one engine",
		usage:   []string{"routelatch [--json] [--data-dir DIR] update install <xray|sing-box>"},
		args: []helpField{
			{"<xray|sing-box>", "required: the engine to install below <state-dir>/engines"},
		},
		notes: []string{
			"Refuses when the install root is not writable. The release asset is verified by size and SHA-256 before it replaces the current pointer. The running engine is never restarted; the command prints the installed version and path plus a restart-required notice.",
		},
	},
	{
		path:    "config path",
		summary: "show config, state, socket and log paths",
		usage:   []string{"routelatch [--json] [--data-dir DIR] config path"},
		notes: []string{
			"Takes no arguments or flags. Prints the config, state and socket paths plus the operational log at log/routelatch.log under the same data directory.",
		},
	},
	{
		path:    "doctor",
		summary: "permissions, listeners, pool and state checks",
		usage:   []string{"routelatch [--json] [--data-dir DIR] doctor"},
		notes: []string{
			"Takes no arguments or flags. Falls back to an offline check when the service is not running and never touches the network there. Corrupt state exits 10.",
		},
	},
	{
		path:    "autostart",
		summary: "start the app at desktop login (XDG autostart)",
		usage:   []string{"routelatch [--json] autostart <command>"},
		global: []string{
			"autostart enable|disable|status",
			"                          start the app at desktop login (XDG autostart)",
		},
		notes: []string{
			"Autostart manages the default desktop instance only; --data-dir is rejected so a custom instance is never silently replaced by the default one.",
		},
	},
	{
		path:    "autostart enable",
		summary: "write and enable the XDG login entry",
		usage:   []string{"routelatch [--json] autostart enable"},
	},
	{
		path:    "autostart disable",
		summary: "disable and remove the XDG login entry",
		usage:   []string{"routelatch [--json] autostart disable"},
	},
	{
		path:    "autostart status",
		summary: "show the XDG login entry state",
		usage:   []string{"routelatch [--json] autostart status"},
	},
	{
		path:    "service",
		summary: "opt-in systemd user service (run --headless)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] service <command>"},
		global: []string{
			"service install|uninstall|status",
			"                          opt-in systemd user service (run --headless)",
		},
	},
	{
		path:    "service install",
		summary: "install and enable the systemd user unit",
		usage:   []string{"routelatch [--json] [--data-dir DIR] service install [--force]"},
		flags: []helpField{
			{"--force", "replace an existing unit after the previous one is inactive (default: off)"},
		},
	},
	{
		path:    "service uninstall",
		summary: "stop and remove the systemd user unit",
		usage:   []string{"routelatch [--json] [--data-dir DIR] service uninstall"},
	},
	{
		path:    "service status",
		summary: "show the systemd user unit state",
		usage:   []string{"routelatch [--json] [--data-dir DIR] service status"},
	},
	{
		path:    "env",
		summary: "print the launcher proxy environment",
		usage: []string{
			"routelatch [--json] [--data-dir DIR] env [status|on|off|auto]",
			"routelatch [--json] [--data-dir DIR] env socks on|off",
			"routelatch [--json] [--data-dir DIR] env system setup|uninstall",
		},
		global: []string{
			"env                       print the launcher proxy environment",
			"env status|on|off|auto    managed system-wide proxy environment for new processes",
			"env socks on|off          render ALL_PROXY through the SOCKS5 listener (default off)",
			"env system setup|uninstall install/remove the privileged package-manager helper (sudo CLI or tray)",
		},
		notes: []string{
			"With no argument it prints HTTP_PROXY, HTTPS_PROXY, ALL_PROXY and NO_PROXY for one child; it exits 3 when RouteLatch is not running and is unchanged by the managed environment.",
			"The managed subcommands write ~/.config/environment.d/90-routelatch-proxy.conf, ~/.config/routelatch/env.sh and a guarded block in the user's existing shell rc files, ~/.gitconfig (through a managed include), ~/.npmrc and the user pip config. auto (the default) follows the desktop proxy, on and off are explicit and are not overridden by desktop changes.",
			"env socks on writes ALL_PROXY/all_proxy as socks5h://<SOCKS5 listener> (remote DNS) while HTTP_PROXY/HTTPS_PROXY stay HTTP; env socks off restores the default http://<HTTP listener>. It is a separate preference, not a fourth mode. Clients that do not understand socks5h can set ALL_PROXY to socks5://<SOCKS5 listener> manually; socks5://127.0.0.1:8318 is only the default listener. Browser QUIC is only covered with TUN.",
			"When the optional root helper is installed, the same apply writes the APT and DNF5 drop-ins and off removes them. Install it once with 'sudo routelatch env system setup'; the tray's Env menu can also install or remove it through pkexec using the configured HTTP listener.",
			"Only new processes read the variables. Already-running programs keep their environment; the desktop proxy covers applications that read system settings instead.",
		},
	},
	{
		path:    "env system",
		summary: "install or remove the privileged package-manager proxy helper",
		usage: []string{
			"sudo routelatch env system setup [--proxy URL]",
			"sudo routelatch env system uninstall",
		},
		notes: []string{
			"setup writes root-owned /etc/systemd/system/routelatch-proxy.socket, the per-request routelatch-proxy@.service, /etc/routelatch/proxy.json, /etc/tmpfiles.d/routelatch-proxy.conf and a helper binary under /usr/libexec/routelatch/. It records the invoking user's uid from SUDO_UID or PKEXEC_UID, refuses to install for root, and fixes the accepted proxy listener (default http://127.0.0.1:8317) in the root-owned config.",
			"The helper is socket-activated, runs as root in a strict systemd sandbox, accepts only one fixed request over a 0600 Unix socket and writes only /etc/apt/apt.conf.d/95-routelatch-proxy.conf and /etc/dnf/libdnf5.conf.d/95-routelatch-proxy.conf. It never edits /etc/dnf/dnf.conf, /etc/apt/apt.conf or another package manager's main file. A later request for a different listener is refused; rerun setup with --proxy after changing the HTTP listener.",
			"After setup, 'routelatch env on' and 'routelatch env auto' apply the package-manager proxy when a listener is running; 'env off' and a clean stop remove it. 'env system uninstall' stops the helper, removes its drop-ins and deletes only files carrying the RouteLatch marker.",
		},
	},
	{
		path:    "env system setup",
		summary: "install the privileged package-manager proxy helper (sudo; also from the tray Env menu)",
		usage:   []string{"sudo routelatch env system setup [--proxy URL]"},
		flags: []helpField{
			{"--proxy URL", "loopback HTTP listener fixed in the root-owned config (default: keep the recorded listener, or http://127.0.0.1:8317)"},
		},
		notes: []string{
			"Requires root and systemd. The invoking user's uid is read from SUDO_UID or PKEXEC_UID; setup refuses to install for root. A foreign unit, config or tmpfiles entry at the fixed paths is refused rather than overwritten. A failed install restores the previous files. The listener is fixed so a later same-uid process cannot point root package-manager traffic at a different loopback port.",
		},
	},
	{
		path:    "env system uninstall",
		summary: "remove the helper and its package-manager drop-ins (sudo; also from the tray Env menu)",
		usage:   []string{"sudo routelatch env system uninstall"},
		notes: []string{
			"Stops and disables the socket, reverts only managed package-manager drop-ins, then removes only files carrying the RouteLatch marker plus the proven helper binary/config. It never removes user state or unrelated settings.",
		},
	},
	{
		path:    "env status",
		summary: "show the managed system-wide proxy environment",
		usage:   []string{"routelatch [--json] [--data-dir DIR] env status"},
		notes: []string{
			"Takes no arguments or flags. Reports the mode, whether it follows the desktop proxy, the ALL_PROXY SOCKS5 preference, the derived applied state, the managed files and any drift.",
		},
	},
	{
		path:    "env socks",
		summary: "opt in to a SOCKS5 ALL_PROXY (default off)",
		usage:   []string{"routelatch [--json] [--data-dir DIR] env socks on|off"},
		args: []helpField{
			{"<on|off>", "required: on writes ALL_PROXY as socks5h://<SOCKS5 listener>; off restores the HTTP default"},
		},
		notes: []string{
			"Unique prefixes are accepted (on, of) and an ambiguous prefix is a usage error. HTTP_PROXY/HTTPS_PROXY and NO_PROXY keep their existing HTTP values in both states.",
			"on uses the configured SOCKS5 listener (127.0.0.1:8318 by default) with socks5h so destination names resolve at the exit. Clients without socks5h support can set ALL_PROXY=socks5://<SOCKS5 listener> manually; socks5://127.0.0.1:8318 is only the default listener. The SOCKS5 listener carries TCP and, with udp_mode on-block/on-fallback, UDP ASSOCIATE for UDP-aware applications; browser QUIC still needs TUN.",
			"Toggling while the managed environment is applied rewrites the managed files atomically and updates the systemd restore point; toggling while env is off only stores the preference. A stopped service never leaves a SOCKS ALL_PROXY pointing at a dead listener.",
		},
	},
	{
		path:    "env on",
		summary: "apply the proxy environment and keep it on",
		usage:   []string{"routelatch [--json] [--data-dir DIR] env on"},
		notes: []string{
			"Explicit on: desktop proxy transitions do not override it. Files are written only while a traffic listener is running; a stopped service applies them on the next start.",
		},
	},
	{
		path:    "env off",
		summary: "revert the managed proxy environment",
		usage:   []string{"routelatch [--json] [--data-dir DIR] env off"},
		notes: []string{
			"Explicit off: removes the two managed files (only when they carry the RouteLatch marker) and the guarded block from the existing rc files. Everything else is left untouched.",
		},
	},
	{
		path:    "env auto",
		summary: "follow the desktop proxy again",
		usage:   []string{"routelatch [--json] [--data-dir DIR] env auto"},
		notes: []string{
			"Auto is the default. The environment is applied while RouteLatch's desktop proxy is applied and reverted when it is restored or cleared.",
		},
	},
	{
		path:    "exec",
		summary: "run a command through the proxy",
		usage:   []string{"routelatch [--json] [--data-dir DIR] exec -- <command> [args...]"},
		args: []helpField{
			{"<command> [args...]", "required: the child command and its arguments"},
		},
		notes: []string{
			"A leading -- is accepted and stripped. The child inherits the launcher proxy environment while other proxy variables are replaced. With --json, stdout carries only the envelope and the child's output stays on stderr. Exits with the child's exit code.",
		},
	},
	{
		path:    "desktop",
		summary: "desktop proxy setting and application-menu entry",
		usage:   []string{"routelatch [--json] [--data-dir DIR] desktop <noun> <command>"},
		global: []string{
			"desktop proxy status|set|restore",
			"desktop entry install|status|remove",
			"                          desktop proxy setting and user application-menu entry",
		},
		notes: []string{
			"proxy manages the GNOME/KDE desktop proxy setting; entry manages the per-user application-menu launcher.",
		},
	},
	{
		path:    "desktop entry",
		summary: "manage the per-user application-menu entry",
		usage:   []string{"routelatch [--json] desktop entry <command>"},
		notes: []string{
			"The entry starts the app and its tray from the desktop menu. It is written to $XDG_DATA_HOME/applications/routelatch.desktop (falling back to ~/.local/share/applications) and is separate from the XDG autostart entry.",
		},
	},
	{
		path:    "desktop entry install",
		summary: "write the user application-menu entry",
		usage:   []string{"routelatch [--json] desktop entry install"},
		notes: []string{
			"Uses the absolute path of the running executable and is idempotent. A file without the RouteLatch marker is never overwritten.",
		},
	},
	{
		path:    "desktop entry status",
		summary: "show the user application-menu entry state",
		usage:   []string{"routelatch [--json] desktop entry status"},
		notes: []string{
			"Takes no arguments or flags. Reports the path, whether the file is present, whether RouteLatch manages it, and the executable path install would write.",
		},
	},
	{
		path:    "desktop entry remove",
		summary: "remove only the user application-menu entry RouteLatch owns",
		usage:   []string{"routelatch [--json] desktop entry remove"},
		notes: []string{
			"Takes no arguments or flags. A missing entry is a successful no-op; a file without the RouteLatch marker is left untouched.",
		},
	},
	{
		path:    "desktop proxy",
		summary: "manage the desktop proxy setting",
		usage:   []string{"routelatch [--json] [--data-dir DIR] desktop proxy <command>"},
	},
	{
		path:    "desktop proxy status",
		summary: "show the desktop proxy setting and conflicts",
		usage:   []string{"routelatch [--json] [--data-dir DIR] desktop proxy status"},
	},
	{
		path:    "desktop proxy set",
		summary: "point the desktop proxy at RouteLatch",
		usage:   []string{"routelatch [--json] [--data-dir DIR] desktop proxy set"},
	},
	{
		path:    "desktop proxy restore",
		summary: "restore the previous desktop proxy values",
		usage:   []string{"routelatch [--json] [--data-dir DIR] desktop proxy restore"},
		notes: []string{
			"Works against the running service, or offline under the single-writer lock when no service is running.",
		},
	},
	{
		path:    "backup",
		summary: "write a state backup",
		usage:   []string{"routelatch [--json] [--data-dir DIR] backup"},
		notes: []string{
			"Takes no arguments or flags. Uses the running service, or takes the offline single-writer lock when it is not running.",
		},
	},
	{
		path:    "restore",
		summary: "restore a state backup",
		usage:   []string{"routelatch [--json] [--data-dir DIR] restore <backup-path>"},
		args: []helpField{
			{"<backup-path>", "required: the path printed by 'backup'"},
		},
		notes: []string{
			"Restores through the running service, or offline when it is not running.",
		},
	},
	{
		path:    "menu",
		summary: "interactive command shell",
		usage:   []string{"routelatch [--json] [--data-dir DIR] menu"},
		notes: []string{
			"Takes no arguments or flags. Every menu action maps to the same CLI command; destructive actions ask for an explicit yes.",
			"Commands are grouped; the filter is active from the first keystroke, so typing narrows the list without a '/' prefix. Arrow keys move, Enter selects and Ctrl-C leaves. Rule, exit and proposal ids are picked from the live lists.",
			"The menu also opens without a running service: the header says how to start it, and doctor keeps its offline check. In a session with no display it hides the tray start and the desktop-proxy group.",
		},
	},
	{
		path:    "help",
		summary: "show global or per-command help",
		usage:   []string{"routelatch help [command [subcommand]]"},
		args: []helpField{
			{"[command [subcommand]]", "optional: print the page for this command; with no argument print the global usage"},
		},
		notes: []string{
			"Every command also accepts --help, -h or a trailing 'help'. Explicit help prints to stderr and exits 0.",
		},
	},
}

// lookupHelp returns the entry for an exact command path.
func lookupHelp(path string) (helpEntry, bool) {
	for _, entry := range helpEntries {
		if entry.path == path {
			return entry, true
		}
	}
	return helpEntry{}, false
}

// parentHelpPath drops the last word of a command path.
func parentHelpPath(path string) string {
	if i := strings.LastIndexByte(path, ' '); i >= 0 {
		return path[:i]
	}
	return ""
}

// isTopLevelHelp reports whether an entry is listed in the root usage.
func isTopLevelHelp(entry helpEntry) bool {
	return !strings.Contains(entry.path, " ")
}

// helpRequest recognizes an explicit help request without executing the
// command. It returns path "" for the global page. A help word only counts at a
// command-position boundary, so a flag value or operand named "help" is left
// to the command's own parser.
func helpRequest(args []string) (path string, ok bool) {
	if len(args) == 0 {
		return "", false
	}
	switch args[0] {
	case "help":
		words := args[1:]
		if len(words) == 0 {
			return "", true
		}
		joined := strings.Join(words, " ")
		if _, found := lookupHelp(joined); found {
			return joined, true
		}
		if _, isToken := helpToken(words[0]); isToken {
			return "", true
		}
		return "", false
	case "--help", "-h":
		return "", true
	}
	// exec passes everything after -- to the child, so only an explicit help
	// token immediately after the command may request the page.
	if args[0] == "exec" {
		if len(args) > 1 {
			if args[1] == "--" {
				return "", false
			}
			if _, isToken := helpToken(args[1]); isToken {
				return "exec", true
			}
		}
		return "", false
	}
	for i := 1; i < len(args); i++ {
		if args[i] == "--help" || args[i] == "-h" {
			if prefix, found := longestHelpPrefix(args[:i]); found {
				return prefix, true
			}
			continue
		}
		if args[i] == "help" {
			if prefix, found := exactHelpPrefix(args[:i]); found {
				return prefix, true
			}
		}
	}
	return "", false
}

func helpToken(word string) (string, bool) {
	switch word {
	case "help", "--help", "-h":
		return word, true
	}
	return "", false
}

// longestHelpPrefix returns the longest registered command path that is a
// prefix of words, so flags and operands may appear before --help.
func longestHelpPrefix(words []string) (string, bool) {
	best := ""
	for _, entry := range helpEntries {
		if !pathPrefix(entry.path, words) {
			continue
		}
		if len(entry.path) > len(best) {
			best = entry.path
		}
	}
	return best, best != ""
}

// exactHelpPrefix requires the words to name a registered page exactly.
func exactHelpPrefix(words []string) (string, bool) {
	path := strings.Join(words, " ")
	_, found := lookupHelp(path)
	return path, found
}

func pathPrefix(path string, words []string) bool {
	parts := strings.Split(path, " ")
	if len(parts) > len(words) {
		return false
	}
	for i, part := range parts {
		if words[i] != part {
			return false
		}
	}
	return true
}

// usage prints the root command list. It is derived from helpEntries so a new
// top-level command and the root usage cannot drift.
func (c *cli) usage() {
	var b strings.Builder
	b.WriteString("RouteLatch — local proxy with an explicit approved-destination list\n\n")
	b.WriteString("Usage: routelatch [--json] [--data-dir DIR] <command> [args]\n\n")
	for _, entry := range helpEntries {
		if !isTopLevelHelp(entry) {
			continue
		}
		if len(entry.global) > 0 {
			for _, line := range entry.global {
				fmt.Fprintf(&b, "  %s\n", line)
			}
			continue
		}
		fmt.Fprintf(&b, "  %-25s %s\n", entry.path, entry.summary)
	}
	b.WriteString("\nGlobal flags: --json (or -json) prints one Envelope; --data-dir DIR selects an instance.\n")
	b.WriteString("Aliases: -v/--version = version; st = status; diag = diagnose. mode and udp mode accept unique value prefixes.\n")
	b.WriteString("Every command accepts --json and prints one Envelope with schema_version 1.\n")
	b.WriteString("Run 'routelatch help <command>' or 'routelatch <command> --help' for details.\n")
	fmt.Fprint(c.stderr, b.String())
}

// printHelp prints one command page to stderr in plain English. path "" prints
// the root usage.
func (c *cli) printHelp(path string) {
	if path == "" {
		c.usage()
		return
	}
	entry, ok := lookupHelp(path)
	if !ok {
		c.usage()
		return
	}
	var b strings.Builder
	if len(entry.usage) > 0 {
		fmt.Fprintf(&b, "Usage: %s\n", entry.usage[0])
		for _, line := range entry.usage[1:] {
			fmt.Fprintf(&b, "       %s\n", line)
		}
	}
	fmt.Fprintf(&b, "\n%s\n", entry.summary)
	if parent := parentHelpPath(entry.path); parent != "" {
		fmt.Fprintf(&b, "\nInvoked as 'routelatch %s <command>' (see 'routelatch help %s').\n", parent, parent)
	}
	if entry.alias != "" {
		fmt.Fprintf(&b, "\nalias: %s\n", entry.alias)
	}
	if len(entry.args) > 0 {
		b.WriteString("\nArguments:\n")
		writeHelpFields(&b, entry.args)
	}
	if len(entry.flags) > 0 {
		b.WriteString("\nFlags:\n")
		writeHelpFields(&b, entry.flags)
	}
	children := helpChildren(entry.path)
	if len(children) > 0 {
		b.WriteString("\nCommands:\n")
		for _, child := range children {
			name := strings.TrimPrefix(child.path, entry.path+" ")
			fmt.Fprintf(&b, "  %-14s %s\n", name, child.summary)
		}
	}
	for _, note := range entry.notes {
		fmt.Fprintf(&b, "\n%s\n", note)
	}
	b.WriteString("\nGlobal flags: --json/-json and --data-dir DIR are accepted before a literal '--'.\n")
	fmt.Fprint(c.stderr, b.String())
}

func writeHelpFields(b *strings.Builder, fields []helpField) {
	for _, field := range fields {
		fmt.Fprintf(b, "  %-26s %s\n", field.spec, field.desc)
	}
}

// helpChildren returns the direct child pages of path in registry order.
func helpChildren(path string) []helpEntry {
	var children []helpEntry
	for _, entry := range helpEntries {
		if parentHelpPath(entry.path) == path {
			children = append(children, entry)
		}
	}
	return children
}

// helpUnknownMessage names the first unrecognized word and points at the help
// command, so a typo is actionable instead of a bare parse failure.
func helpUnknownMessage(command string, word string) string {
	return "unknown " + command + " subcommand: " + word + "; run 'routelatch help " + command + "'"
}
