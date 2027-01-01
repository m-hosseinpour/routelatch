package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/huh"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// clearAllConfirm is the interactive confirmation for `proposals clear --all`.
// It must state that pending proposals are included (D47).
const clearAllConfirm = "Clear ALL proposals, including pending ones? Approved rules are not removed."

// Menu groups. The top-level menu shows one row per group (plus Status and
// Quit); the group screen lists only its own commands. Grouping is presentation
// only: every item still maps to the same CLI command.
const (
	menuGroupRuntime   = "Mode & runtime"
	menuGroupUpdates   = "Updates"
	menuGroupPrivacy   = "Privacy"
	menuGroupPool      = "Pool"
	menuGroupRules     = "Approved rules"
	menuGroupBypass    = "Direct bypass"
	menuGroupProposals = "Proposals"
	menuGroupDiagnose  = "Diagnostics"
	menuGroupSettings  = "Settings"
	menuGroupData      = "Data & config"
	menuGroupDesktop   = "Desktop"
)

// menuManualChoice is the value of the "type an id" row in a live-list picker.
// It starts with NUL so it cannot collide with a real rule, exit or proposal id.
const menuManualChoice = "\x00manual"

// menuBackChoice is the Back row's value. It must not be the empty string: a
// Select whose bound value starts empty would match that row in Options(), put
// the cursor on the last line, and scroll the whole list out of view.
const menuBackChoice = "\x00back"

// menuChoice is one line of the simple menu. It only names a command; the menu
// has no routing, pool or state logic of its own (docs/contracts.md §7.3).
// Group is empty for a direct top-level item (Status) and for Quit.
type menuChoice struct {
	Group string
	Key   string
	Label string
}

func menuChoices() []menuChoice {
	return []menuChoice{
		{"", "status", "Status"},
		{menuGroupRuntime, "mode", "Change mode"},
		{menuGroupRuntime, "tun", "TUN mode (system-wide)"},
		{menuGroupRuntime, "tun.setup", "Install the TUN helper (sudo)"},
		{menuGroupRuntime, "tun.uninstall", "Remove the TUN helper (sudo)"},
		{menuGroupRuntime, "udp.status", "UDP status"},
		{menuGroupRuntime, "udp.mode", "UDP mode"},
		{menuGroupRuntime, "dns.status", "DNS status"},
		{menuGroupRuntime, "dns.toggle", "DNS through the pool (on/off)"},
		{menuGroupRuntime, "dns.resolver", "Set DNS resolver (DoH URL)"},
		{menuGroupRuntime, "dns.resolver_server_name", "Set DNS resolver server name (optional)"},
		{menuGroupRuntime, "run.headless", "Start headless (blocks this menu; Ctrl-C stops)"},
		{menuGroupRuntime, "run", "Start app with tray (desktop)"},
		{menuGroupRuntime, "service.status", "Service status (systemd user unit)"},
		{menuGroupRuntime, "service.install", "Install the systemd user service (VPS)"},
		{menuGroupRuntime, "service.uninstall", "Uninstall the systemd user service"},
		{menuGroupRuntime, "autostart.status", "Start at login: status"},
		{menuGroupRuntime, "autostart.enable", "Start at login: enable"},
		{menuGroupRuntime, "autostart.disable", "Start at login: disable"},
		{menuGroupUpdates, "update.status", "Engine update status"},
		{menuGroupUpdates, "update.check", "Check for updates now"},
		{menuGroupUpdates, "update.install.xray", "Install xray update"},
		{menuGroupUpdates, "update.install.singbox", "Install sing-box update"},
		{menuGroupUpdates, "update.restart", "Restart engine to apply"},
		{menuGroupUpdates, "engine.status", "Engine mode, version and gate reason"},
		{menuGroupPrivacy, "mac.status", "MAC status"},
		{menuGroupPrivacy, "mac.apply.stable", "Randomize MAC (stable per network)"},
		{menuGroupPrivacy, "mac.apply.random", "Randomize MAC (random each connect)"},
		{menuGroupPrivacy, "mac.revert", "Restore previous MAC"},
		{menuGroupPrivacy, "mac.reset", "Forget MAC change record"},
		{menuGroupPool, "pool.list", "List exits"},
		{menuGroupPool, "pool.sources", "List import sources"},
		{menuGroupPool, "pool.add", "Add an exit (link or file)"},
		{menuGroupPool, "import", "Import a source"},
		{menuGroupPool, "pool.repoint", "Move a file source to a new file"},
		{menuGroupPool, "pool.remove-source", "Remove an import source"},
		{menuGroupPool, "pool.refresh", "Refresh the pool"},
		{menuGroupPool, "pool.tcping", "Test tcping"},
		{menuGroupPool, "pool.realdelay", "Test real delay"},
		{menuGroupPool, "pool.realdelay.target", "Test real delay with a target…"},
		{menuGroupPool, "pool.select", "Select an exit"},
		{menuGroupPool, "pool.rerank", "Re-rank exits now"},
		{menuGroupPool, "pool.remove", "Remove an exit"},
		{menuGroupRules, "rules.list", "List approved destinations"},
		{menuGroupRules, "rules.add", "Add an approved destination"},
		{menuGroupRules, "rules.set-kind", "Convert a rule kind"},
		{menuGroupRules, "rules.remove", "Remove an approved destination"},
		{menuGroupBypass, "bypass.list", "List direct bypass entries"},
		{menuGroupBypass, "bypass.add", "Add a direct bypass entry"},
		{menuGroupBypass, "bypass.remove", "Remove a direct bypass entry"},
		{menuGroupProposals, "proposals.list", "List proposals"},
		{menuGroupProposals, "proposals.accept", "Accept a proposal"},
		{menuGroupProposals, "proposals.reject", "Reject a proposal"},
		{menuGroupProposals, "proposals.reject_permanent", "Reject a proposal forever"},
		{menuGroupProposals, "proposals.unreject", "Allow a rejected proposal again"},
		{menuGroupProposals, "proposals.recheck", "Recheck a proposal"},
		{menuGroupProposals, "proposals.clear", "Clear decided proposals"},
		{menuGroupProposals, "proposals.clear_all", "Clear all proposals"},
		{menuGroupDiagnose, "doctor", "Health check"},
		{menuGroupDiagnose, "diagnose", "Diagnose a destination"},
		{menuGroupDiagnose, "env.status", "Proxy environment status"},
		{menuGroupDiagnose, "env.mode", "Change proxy environment mode"},
		{menuGroupDiagnose, "env.socks", "SOCKS ALL_PROXY (on/off)"},
		{menuGroupDiagnose, "env.system.setup", "Install the package-manager proxy helper (sudo)"},
		{menuGroupDiagnose, "env.system.uninstall", "Remove the package-manager proxy helper (sudo)"},
		{menuGroupDiagnose, "env", "Show launcher environment"},
		{menuGroupDiagnose, "exec", "Run an application through the proxy"},
		{menuGroupSettings, "settings.updates.check", "Check for updates"},
		{menuGroupSettings, "settings.updates.auto_install", "Install updates automatically"},
		{menuGroupSettings, "settings.privacy.tls_fragment", "TLS fragmentation (stealth)"},
		{menuGroupSettings, "settings.udp.failover", "UDP failover"},
		{menuGroupData, "config.get", "Show configuration"},
		{menuGroupData, "config.set", "Change a configuration value"},
		{menuGroupData, "config.path", "Show data paths"},
		{menuGroupData, "backup", "Back up state"},
		{menuGroupData, "restore", "Restore a backup"},
		{menuGroupDesktop, "desktop.status", "Desktop proxy status"},
		{menuGroupDesktop, "desktop.set", "Apply desktop proxy"},
		{menuGroupDesktop, "desktop.restore", "Restore desktop proxy"},
		{menuGroupDesktop, "desktop.entry.install", "Install the application-menu entry"},
		{menuGroupDesktop, "desktop.entry.status", "Application-menu entry status"},
		{menuGroupDesktop, "desktop.entry.remove", "Remove the application-menu entry"},
		{"", "quit", "Quit"},
	}
}

// menuLabel sanitizes any dynamic text before it reaches a huh title or option.
// huh renders strings unchanged, so this is the terminal boundary.
func menuLabel(raw string) string {
	return control.SanitizeTerminal(raw)
}

// menuCommand maps a static menu key to the exact CLI arguments it executes.
// Interactive prompts supply the dynamic operands.
func menuCommand(key, operand, kind, extra string) ([]string, bool) {
	switch key {
	case "run":
		return []string{"run"}, true
	case "run.headless":
		return []string{"run", "--headless"}, true
	case "status":
		return []string{"status"}, true
	case "mode":
		return []string{"mode", operand}, true
	case "tun":
		return []string{"tun", operand}, true
	case "tun.setup":
		return []string{"tun", "setup"}, true
	case "tun.uninstall":
		return []string{"tun", "uninstall"}, true
	case "udp.status":
		return []string{"udp", "status"}, true
	case "udp.mode":
		return []string{"udp", "mode", operand}, true
	case "dns.status":
		return []string{"dns", "status"}, true
	case "dns.toggle":
		return []string{"dns", operand}, true
	case "dns.resolver":
		return []string{"config", "set", "dns.resolver", operand}, true
	case "dns.resolver_server_name":
		return []string{"config", "set", "dns.resolver_server_name", operand}, true
	case "autostart.status":
		return []string{"autostart", "status"}, true
	case "autostart.enable":
		return []string{"autostart", "enable"}, true
	case "autostart.disable":
		return []string{"autostart", "disable"}, true
	case "update.status":
		return []string{"update", "status"}, true
	case "update.check":
		return []string{"update", "check"}, true
	case "update.install.xray":
		return []string{"update", "install", "xray"}, true
	case "update.install.singbox":
		return []string{"update", "install", "sing-box"}, true
	case "engine.status":
		return []string{"status"}, true
	case "mac.status":
		return []string{"mac", "status"}, true
	case "mac.apply.stable":
		return []string{"mac", "apply", "stable", "--yes"}, true
	case "mac.apply.random":
		return []string{"mac", "apply", "random", "--yes"}, true
	case "mac.revert":
		return []string{"mac", "revert", "--yes"}, true
	case "mac.reset":
		return []string{"mac", "reset", "--force", "--yes"}, true
	case "settings.updates.check":
		return []string{"config", "set", "updates.check", operand}, true
	case "settings.updates.auto_install":
		return []string{"config", "set", "updates.auto_install", operand}, true
	case "settings.privacy.tls_fragment":
		return []string{"config", "set", "privacy.tls_fragment", operand}, true
	case "settings.udp.failover":
		return []string{"config", "set", "udp_failover", operand}, true
	case "rules.list":
		return []string{"rules", "list"}, true
	case "rules.add":
		args := []string{"rules", "add", "--kind", kind}
		if extra == "narrow" {
			args = append(args, "--narrow")
		}
		return append(args, operand), true
	case "rules.set-kind":
		args := []string{"rules", "set-kind"}
		if extra == "narrow" {
			args = append(args, "--narrow")
		}
		return append(args, operand, kind), true
	case "rules.remove":
		return []string{"rules", "remove", operand}, true
	case "bypass.list":
		return []string{"bypass", "list"}, true
	case "bypass.add":
		args := []string{"bypass", "add", "--kind", kind}
		if extra == "narrow" {
			args = append(args, "--narrow")
		}
		return append(args, operand), true
	case "bypass.remove":
		return []string{"bypass", "remove", operand}, true
	case "pool.list":
		return []string{"pool", "list"}, true
	case "pool.sources":
		return []string{"pool", "sources"}, true
	case "pool.add":
		return []string{"pool", "add", operand}, true
	case "pool.remove":
		return []string{"pool", "remove", operand}, true
	// pool repoint and remove-source carry a second operand here: the
	// replacement path and the purge marker respectively.
	case "pool.repoint":
		return []string{"pool", "repoint", operand, kind}, true
	case "pool.remove-source":
		args := []string{"pool", "remove-source"}
		if kind == "purge" {
			args = append(args, "--purge-records")
		}
		return append(args, operand), true
	case "pool.refresh":
		return []string{"pool", "refresh", "--all"}, true
	case "pool.tcping":
		return []string{"pool", "tcping"}, true
	case "pool.realdelay":
		return []string{"pool", "real-delay"}, true
	case "pool.realdelay.target":
		return []string{"pool", "real-delay", "--target", operand}, true
	case "pool.select":
		return []string{"pool", "select", operand}, true
	case "pool.rerank":
		return []string{"pool", "rerank"}, true
	case "import":
		return []string{"import", kind, operand}, true
	case "diagnose":
		return []string{"diagnose", operand}, true
	case "proposals.list":
		return []string{"proposals", "list"}, true
	case "proposals.accept":
		return []string{"proposals", "accept", operand}, true
	case "proposals.reject":
		return []string{"proposals", "reject", operand}, true
	case "proposals.reject_permanent":
		return []string{"proposals", "reject", "--permanent", operand}, true
	case "proposals.unreject":
		return []string{"proposals", "un-reject", operand}, true
	case "proposals.recheck":
		return []string{"proposals", "recheck", operand}, true
	case "proposals.clear":
		return []string{"proposals", "clear"}, true
	case "proposals.clear_all":
		return []string{"proposals", "clear", "--all"}, true
	case "config.get":
		return []string{"config", "get"}, true
	case "config.path":
		return []string{"config", "path"}, true
	case "config.set":
		return []string{"config", "set", operand, kind}, true
	case "doctor":
		return []string{"doctor"}, true
	case "env":
		return []string{"env"}, true
	case "env.status":
		return []string{"env", "status"}, true
	case "env.mode":
		return []string{"env", operand}, true
	case "env.socks":
		return []string{"env", "socks", operand}, true
	case "env.system.setup":
		return []string{"env", "system", "setup"}, true
	case "env.system.uninstall":
		return []string{"env", "system", "uninstall"}, true
	case "exec":
		return []string{"exec", "--", operand}, true
	case "desktop.status":
		return []string{"desktop", "proxy", "status"}, true
	case "desktop.set":
		return []string{"desktop", "proxy", "set"}, true
	case "desktop.restore":
		return []string{"desktop", "proxy", "restore"}, true
	case "desktop.entry.install":
		return []string{"desktop", "entry", "install"}, true
	case "desktop.entry.status":
		return []string{"desktop", "entry", "status"}, true
	case "desktop.entry.remove":
		return []string{"desktop", "entry", "remove"}, true
	case "service.status":
		return []string{"service", "status"}, true
	case "service.install":
		return []string{"service", "install"}, true
	case "service.uninstall":
		return []string{"service", "uninstall"}, true
	case "backup":
		return []string{"backup"}, true
	case "restore":
		return []string{"restore", operand}, true
	case "quit":
		return nil, false
	default:
		return nil, false
	}
}

// menuGroups returns the group order used by the top-level menu. A group first
// appears where its first item appears in menuChoices.
func menuGroups() []string {
	seen := make(map[string]bool)
	var groups []string
	for _, choice := range menuChoices() {
		if choice.Group == "" || seen[choice.Group] {
			continue
		}
		seen[choice.Group] = true
		groups = append(groups, choice.Group)
	}
	return groups
}

// menuGroupChoices returns the visible items of one group.
func menuGroupChoices(group string) []menuChoice {
	var choices []menuChoice
	for _, choice := range menuChoices() {
		if choice.Group == group && menuChoiceVisible(choice) {
			choices = append(choices, choice)
		}
	}
	return choices
}

// menuHeadless reports a session with no desktop to point at. The tray start and
// the desktop-proxy items are noise (and the tray start fails with exit 7) on a
// VPS or a plain SSH session, so the menu hides them there.
func menuHeadless() bool {
	return os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == ""
}

func menuChoiceVisible(choice menuChoice) bool {
	if !menuHeadless() {
		return true
	}
	if choice.Group == menuGroupDesktop {
		return false
	}
	return choice.Key != "run"
}

// menuFilterHint is shown in the description because the filter is active from
// the first keystroke; the select's title is replaced by the filter input.
const menuFilterHint = "type to filter · backspace clears · ↑/↓ move · Enter select"

// menuFilterKeyMap hides huh's "/ filter" hint: filtering is always on, so the
// hint would invite a literal "/" into the filter and empty the list.
func menuFilterKeyMap() *huh.KeyMap {
	km := huh.NewDefaultKeyMap()
	km.Select.Filter.SetEnabled(false)
	return km
}

// runFilteredSelect renders one select with its filter already focused. The
// title is repeated in the description because huh renders the filter input in
// place of the title; the key hints live there too.
func (c *cli) runFilteredSelect(ctx context.Context, title, detail string, options []huh.Option[string], value *string) error {
	if len(options) == 0 {
		return errors.New("menu: no options")
	}
	var selected string
	err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title(menuLabel(title)).
			Description(menuSelectDescription(title, detail)).
			Options(options...).
			Value(&selected).
			Filtering(true),
	)).WithKeyMap(menuFilterKeyMap()).RunWithContext(ctx)
	if err != nil {
		return err
	}
	if value != nil {
		*value = selected
	}
	return nil
}

// menuSelectDescription keeps the action name and the key hints visible while
// huh replaces the title with the filter input. Each dynamic part goes through
// the terminal sanitizer separately; the fixed hint is appended afterwards so a
// long status cannot truncate it at the 120-rune bound.
func menuSelectDescription(title, detail string) string {
	description := menuLabel(title)
	if detail != "" {
		description += " · " + menuLabel(detail)
	}
	return description + " · " + menuFilterHint
}

func (c *cli) menu(ctx context.Context) int {
	for {
		status := c.menuStatus(ctx)
		top, ok := c.menuTop(ctx, status)
		if !ok || top == "quit" {
			return 0
		}
		if top == "status" {
			_ = c.dispatch(ctx, []string{"status"})
			continue
		}
		for {
			status = c.menuStatus(ctx)
			key, ok := c.menuGroup(ctx, top, status)
			if !ok {
				return 0
			}
			if key == menuBackChoice {
				break
			}
			args, ok := c.menuArgs(ctx, key)
			if !ok {
				continue
			}
			_ = c.dispatch(ctx, args)
		}
	}
}

// menuTop renders the top-level select. Filtering starts enabled so typing
// narrows the list without a "/" prefix; Enter selects the highlighted row.
func (c *cli) menuTop(ctx context.Context, status string) (string, bool) {
	options := []huh.Option[string]{
		huh.NewOption(menuLabel("Status"), "status"),
	}
	for _, group := range menuGroups() {
		items := menuGroupChoices(group)
		if len(items) == 0 {
			continue
		}
		options = append(options, huh.NewOption(menuLabel(fmt.Sprintf("%s (%d)", group, len(items))), group))
	}
	options = append(options, huh.NewOption(menuLabel("Quit"), "quit"))

	// Start on the first row so an empty bound value cannot match a later row;
	// Select.Options sets the viewport offset from the current selection.
	var selected string
	err := c.runFilteredSelect(ctx, "RouteLatch", status, options, &selected)
	if err != nil {
		return "", false
	}
	return selected, true
}

// menuGroup renders one group's commands plus a Back row.
func (c *cli) menuGroup(ctx context.Context, group, status string) (string, bool) {
	items := menuGroupChoices(group)
	options := make([]huh.Option[string], 0, len(items)+1)
	for _, choice := range items {
		options = append(options, huh.NewOption(menuLabel(choice.Label), choice.Key))
	}
	options = append(options, huh.NewOption(menuLabel("← Back"), menuBackChoice))

	// The first item is the initial cursor row; Back is last and is never the
	// empty value (see menuBackChoice).
	var selected string
	err := c.runFilteredSelect(ctx, group, status, options, &selected)
	if err != nil {
		return "", false
	}
	return selected, true
}

// menuStatus is the one-line header above the menu. It is read-only and never
// blocks startup: an absent service or a slow socket degrades to a clear line
// instead of failing the menu.
func (c *cli) menuStatus(ctx context.Context) string {
	if c.paths.Socket == "" {
		return "not running"
	}
	client := &control.Client{Path: c.paths.Socket, Timeout: 2 * time.Second}
	env, err := client.Call(ctx, control.Request{Op: control.OpStatus})
	if err != nil {
		if errors.Is(err, control.ErrNotRunning) {
			return "not running — start the service or run --headless"
		}
		return "status unavailable"
	}
	if !env.OK {
		return "status unavailable"
	}
	data, _ := env.Data.(map[string]any)
	return menuStatusLine(data)
}

// menuStatusLine formats the documented status payload for the menu header.
// Dynamic text is sanitized; the function has no state of its own. The caller
// supplies the "RouteLatch" title, so the line starts with the mode.
func menuStatusLine(data map[string]any) string {
	if data == nil {
		return "status unavailable"
	}
	var parts []string
	if mode, ok := data["mode"].(string); ok && mode != "" {
		parts = append(parts, menuLabel(mode))
	}
	switch data["ready"] {
	case true:
		parts = append(parts, "ready")
	case false:
		parts = append(parts, "not ready")
	}
	if open, ok := data["listeners_open"].(bool); ok && !open {
		parts = append(parts, "listeners closed")
	}
	if p, ok := data["pool"].(map[string]any); ok {
		summary := fmt.Sprintf("pool %v/%v usable", p["usable"], p["total"])
		if healthy, ok := p["healthy"]; ok {
			summary += fmt.Sprintf(" · %v healthy", healthy)
		}
		parts = append(parts, summary)
		if alert, ok := p["alert"].(map[string]any); ok && alert["active"] == true {
			if alert["reason"] == string(contract.PoolAlertNoHealthy) {
				parts = append(parts, "no healthy exit")
			} else {
				parts = append(parts, "no usable exit")
			}
		}
	}
	if cn, ok := data["connections"].(map[string]any); ok {
		parts = append(parts, fmt.Sprintf("%v conns", cn["open"]))
	}
	// TUN off is the default, so only a non-off layer is worth a header token.
	if tun, ok := data["tun"].(map[string]any); ok {
		if state, _ := tun["state"].(string); state != "" && state != "off" {
			parts = append(parts, "TUN "+menuLabel(state))
		}
	}
	if len(parts) == 0 {
		return "status unavailable"
	}
	return strings.Join(parts, " · ")
}

// menuArgs asks for the operands one command needs, then returns exactly the
// CLI arguments. Destructive actions require an explicit yes (default no).
func (c *cli) menuArgs(ctx context.Context, key string) ([]string, bool) {
	switch key {
	case "mode":
		var mode string
		if err := c.selectPrompt(ctx, "Routing mode", []huh.Option[string]{
			huh.NewOption("Targeted (approved destinations use the pool)", "targeted"),
			huh.NewOption("All proxy (local/LAN direct)", "all-proxy"),
			huh.NewOption("All direct (no pool)", "all-direct"),
			huh.NewOption("Stopped (closes listeners; restart needed)", "stopped"),
		}, &mode); err != nil {
			return nil, false
		}
		if mode == "stopped" && !c.confirm(ctx, "Stop listening? Every connection is closed and leaving stopped mode needs a restart.") {
			return nil, false
		}
		return menuCommand(key, mode, "", "")
	case "tun":
		// D28: coverage control is a thin alias for the same CLI ops. The
		// privileged helper is its own row, because the menu cannot elevate:
		// it runs the CLI command and the root guard refuses safely unless the
		// menu was started as root.
		var action string
		if err := c.selectPrompt(ctx, "TUN mode", []huh.Option[string]{
			huh.NewOption("Status", "status"),
			huh.NewOption("Turn on (system-wide)", "on"),
			huh.NewOption("Turn off", "off"),
			huh.NewOption("Help and helper installation", "help"),
		}, &action); err != nil {
			return nil, false
		}
		return menuCommand(key, action, "", "")
	case "tun.setup":
		if !c.confirm(ctx, "Install the privileged TUN helper? It needs root: use 'sudo routelatch tun setup' when this menu cannot elevate.") {
			return nil, false
		}
	case "tun.uninstall":
		if !c.confirm(ctx, "Remove the privileged TUN helper? TUN mode cannot work afterwards. It needs root: use 'sudo routelatch tun uninstall'.") {
			return nil, false
		}
	case "udp.mode":
		var mode string
		if err := c.selectPrompt(ctx, "UDP proxy mode", udpModeMenuOptions(), &mode); err != nil {
			return nil, false
		}
		return menuCommand(key, mode, "", "")
	case "dns.toggle":
		// D28: DNS control is a thin alias for the same CLI/control ops.
		// Textual resolver editing stays here in the terminal menu and CLI.
		var action string
		if err := c.selectPrompt(ctx, "DNS through the pool", []huh.Option[string]{
			huh.NewOption("Off — captured DNS stays direct", "off"),
			huh.NewOption("On — captured DNS through the pool (DoH)", "on"),
		}, &action); err != nil {
			return nil, false
		}
		return menuCommand(key, action, "", "")
	case "dns.resolver":
		resolver, ok := c.promptDNSResolver(ctx)
		if !ok {
			return nil, false
		}
		return menuCommand(key, resolver, "", "")
	case "dns.resolver_server_name":
		serverName, ok := c.promptDNSResolverServerName(ctx)
		if !ok {
			return nil, false
		}
		return menuCommand(key, serverName, "", "")
	case "env.mode":
		var mode string
		if err := c.selectPrompt(ctx, "Proxy environment mode", []huh.Option[string]{
			huh.NewOption("Auto — follow the desktop proxy", "auto"),
			huh.NewOption("On — apply to new processes", "on"),
			huh.NewOption("Off — revert", "off"),
		}, &mode); err != nil {
			return nil, false
		}
		return menuCommand(key, mode, "", "")
	case "env.socks":
		var value string
		if err := c.selectPrompt(ctx, "ALL_PROXY rendering", []huh.Option[string]{
			huh.NewOption("On — socks5h:// through the SOCKS5 listener", "on"),
			huh.NewOption("Off — http:// through the HTTP listener (default)", "off"),
		}, &value); err != nil {
			return nil, false
		}
		return menuCommand(key, value, "", "")
	case "env.system.setup":
		if !c.confirm(ctx, "Install the privileged package-manager proxy helper? It needs root: use 'sudo routelatch env system setup' when this menu cannot elevate.") {
			return nil, false
		}
	case "env.system.uninstall":
		if !c.confirm(ctx, "Remove the package-manager proxy helper and its drop-ins? It needs root: use 'sudo routelatch env system uninstall'.") {
			return nil, false
		}
	case "rules.add":
		var host string
		if err := c.input(ctx, "Hostname, IP or CIDR", &host); err != nil || strings.TrimSpace(host) == "" {
			return nil, false
		}
		var kind string
		if err := c.selectPrompt(ctx, "Rule kind", []huh.Option[string]{
			huh.NewOption("Exact hostname", "domain"),
			huh.NewOption("Hostname and subdomains", "domain_suffix"),
			huh.NewOption("IP address", "ip"),
			huh.NewOption("CIDR range", "cidr"),
		}, &kind); err != nil {
			return nil, false
		}
		extra := ""
		if kind == "domain_suffix" {
			var ok bool
			extra, ok = c.suffixCoverageChoice(ctx, "Suffix coverage")
			if !ok {
				return nil, false
			}
		}
		return menuCommand(key, host, kind, extra)
	case "rules.remove":
		id, ok := c.pickRuleID(ctx, "Remove which rule?", false)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Remove rule "+menuLabel(id)+"? Direct connections to it close.") {
			return nil, false
		}
		return menuCommand(key, id, "", "")
	case "bypass.add":
		var host string
		if err := c.input(ctx, "Hostname, IP or CIDR to keep direct", &host); err != nil || strings.TrimSpace(host) == "" {
			return nil, false
		}
		var kind string
		if err := c.selectPrompt(ctx, "Bypass kind", []huh.Option[string]{
			huh.NewOption("Exact hostname", "domain"),
			huh.NewOption("Hostname and subdomains", "domain_suffix"),
			huh.NewOption("IP address", "ip"),
			huh.NewOption("CIDR range", "cidr"),
		}, &kind); err != nil {
			return nil, false
		}
		extra := ""
		if kind == "domain_suffix" {
			var ok bool
			extra, ok = c.suffixCoverageChoice(ctx, "Suffix coverage")
			if !ok {
				return nil, false
			}
		}
		return menuCommand(key, host, kind, extra)
	case "bypass.remove":
		id, ok := c.pickBypassID(ctx, "Remove which bypass entry?")
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Remove bypass "+menuLabel(id)+"? Connections whose route changes close and the destination follows the normal mode/policy again.") {
			return nil, false
		}
		return menuCommand(key, id, "", "")
	case "rules.set-kind":
		id, ok := c.pickRuleID(ctx, "Convert which rule?", true)
		if !ok {
			return nil, false
		}
		var kind string
		if err := c.selectPrompt(ctx, "New rule kind", []huh.Option[string]{
			huh.NewOption("Exact hostname", "exact"),
			huh.NewOption("Hostname and subdomains", "suffix"),
		}, &kind); err != nil {
			return nil, false
		}
		extra := ""
		if kind == "suffix" {
			var ok bool
			extra, ok = c.suffixCoverageChoice(ctx, "Suffix coverage")
			if !ok {
				return nil, false
			}
		}
		if !c.confirm(ctx, "Convert rule "+menuLabel(id)+"? Connections that no longer match close.") {
			return nil, false
		}
		return menuCommand(key, id, kind, extra)
	case "pool.add":
		var input string
		if err := c.input(ctx, "Share link or file path", &input); err != nil || input == "" {
			return nil, false
		}
		return menuCommand(key, input, "", "")
	case "pool.remove":
		id, ok := c.pickPoolID(ctx, "Remove which exit?", false)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Remove exit "+menuLabel(id)+"? Its live connections close.") {
			return nil, false
		}
		return menuCommand(key, id, "", "")
	case "pool.realdelay.target":
		var target string
		if err := c.input(ctx, "Target host:port, tcp://host:port or tls://host:port", &target); err != nil || strings.TrimSpace(target) == "" {
			return nil, false
		}
		return menuCommand(key, strings.TrimSpace(target), "", "")
	case "pool.remove-source":
		id, ok := c.pickSourceID(ctx, "Remove which import source?", false)
		if !ok {
			return nil, false
		}
		var mode string
		if err := c.selectPrompt(ctx, "Records of the removed source", []huh.Option[string]{
			huh.NewOption("Keep records (refuse if they would be orphaned)", "keep"),
			huh.NewOption("Purge records no other source owns (connections close)", "purge"),
		}, &mode); err != nil {
			return nil, false
		}
		warning := "Remove source " + menuLabel(id) + "? Records another source owns are kept."
		if mode == "purge" {
			warning = "Remove source " + menuLabel(id) + " and purge records no other source owns? Their connections close."
		}
		if !c.confirm(ctx, warning) {
			return nil, false
		}
		return menuCommand(key, id, mode, "")
	case "pool.repoint":
		id, ok := c.pickSourceID(ctx, "Repoint which file source?", true)
		if !ok {
			return nil, false
		}
		var path string
		if err := c.input(ctx, "Replacement file path", &path); err != nil || strings.TrimSpace(path) == "" {
			return nil, false
		}
		if !c.confirm(ctx, "Point source "+menuLabel(id)+" at "+menuLabel(path)+"? Run 'pool refresh' afterwards to load the new file.") {
			return nil, false
		}
		return menuCommand(key, id, path, "")
	case "pool.select":
		id, ok := c.pickPoolID(ctx, "Select which exit?", true)
		if !ok {
			return nil, false
		}
		target := "automatic ranking"
		if id != "auto" {
			target = "exit " + menuLabel(id)
		}
		if !c.confirm(ctx, "Select "+target+"? Conflicting live connections close.") {
			return nil, false
		}
		return menuCommand(key, id, "", "")
	case "import":
		var kind string
		if err := c.selectPrompt(ctx, "Import kind", []huh.Option[string]{
			huh.NewOption("One share link", "link"),
			huh.NewOption("Local file", "file"),
			huh.NewOption("Subscription URL", "subscription"),
			huh.NewOption("v2rayN export", "v2rayn"),
		}, &kind); err != nil {
			return nil, false
		}
		var input string
		if err := c.input(ctx, "Link, file path or URL", &input); err != nil || input == "" {
			return nil, false
		}
		return menuCommand(key, input, kind, "")
	case "diagnose":
		var input string
		if err := c.input(ctx, "Destination host:port", &input); err != nil || input == "" {
			return nil, false
		}
		return menuCommand(key, input, "", "")
	case "proposals.accept":
		// A redacted pool-endpoint route proposal cannot be accepted (D65), so
		// it is not offered here; a redacted unroute suggestion stays
		// acceptable because it only removes a rule. Reject and recheck still
		// list every redacted proposal.
		choice, ok := c.pickProposalID(ctx, "Accept which proposal?", true, false)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, proposalAcceptConfirm(choice.Kind, menuLabel(choice.ID))) {
			return nil, false
		}
		return menuCommand(key, choice.ID, "", "")
	case "proposals.reject":
		choice, ok := c.pickProposalID(ctx, "Reject which proposal?", true, true)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Reject proposal "+menuLabel(choice.ID)+"? It does not change approved rules.") {
			return nil, false
		}
		return menuCommand(key, choice.ID, "", "")
	case "proposals.reject_permanent":
		choice, ok := c.pickProposalID(ctx, "Reject which proposal forever?", true, true)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Reject proposal "+menuLabel(choice.ID)+" forever? It will be stored and not suggested again; approved rules are unchanged.") {
			return nil, false
		}
		return menuCommand(key, choice.ID, "", "")
	case "proposals.unreject":
		id, ok := c.pickRejectedProposalID(ctx, "Allow which permanently rejected proposal?")
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Allow proposal "+menuLabel(id)+" again? Future eligible failures may suggest it.") {
			return nil, false
		}
		return menuCommand(key, id, "", "")
	case "proposals.recheck":
		choice, ok := c.pickProposalID(ctx, "Recheck which proposal?", false, true)
		if !ok {
			return nil, false
		}
		if !c.confirm(ctx, "Recheck proposal "+menuLabel(choice.ID)+"? This runs bounded probes.") {
			return nil, false
		}
		return menuCommand(key, choice.ID, "", "")
	case "proposals.clear":
		if !c.confirm(ctx, "Clear decided and expired proposals?") {
			return nil, false
		}
		return menuCommand(key, "", "", "")
	case "proposals.clear_all":
		if !c.confirm(ctx, clearAllConfirm) {
			return nil, false
		}
		return menuCommand(key, "", "", "")
	case "config.set":
		var keyName, value string
		if err := c.input(ctx, "Config key", &keyName); err != nil || keyName == "" {
			return nil, false
		}
		if err := c.input(ctx, "Value", &value); err != nil {
			return nil, false
		}
		return menuCommand(key, keyName, value, "")
	case "desktop.set":
		if !c.confirm(ctx, "Point this desktop's proxy at RouteLatch?") {
			return nil, false
		}
	case "desktop.restore":
		if !c.confirm(ctx, "Restore the previous desktop proxy values?") {
			return nil, false
		}
	case "desktop.entry.install":
		if !c.confirm(ctx, "Write the RouteLatch application-menu entry for this user?") {
			return nil, false
		}
	case "desktop.entry.remove":
		if !c.confirm(ctx, "Remove the RouteLatch application-menu entry? A file RouteLatch does not own is left untouched.") {
			return nil, false
		}
	case "autostart.enable":
		if !c.confirm(ctx, "Write and enable the XDG login entry for this user?") {
			return nil, false
		}
	case "autostart.disable":
		if !c.confirm(ctx, "Disable and remove the RouteLatch XDG login entry?") {
			return nil, false
		}
	case "update.install.xray":
		if !c.confirm(ctx, "Install the latest xray update? The running engine is not restarted; the new binary applies at the next engine start.") {
			return nil, false
		}
	case "update.install.singbox":
		if !c.confirm(ctx, "Install the latest sing-box update? The running engine is not restarted; the new binary applies at the next engine start.") {
			return nil, false
		}
	case "update.restart":
		fmt.Fprintln(c.stdout, "Restart RouteLatch to apply the change: use the tray's Restart engine action, or restart the service/process that runs RouteLatch.")
		return nil, false
	case "mac.apply.stable":
		if !c.confirm(ctx, "Apply the stable MAC mode to the active connection? The link reconnects and live connections drop.") {
			return nil, false
		}
	case "mac.apply.random":
		if !c.confirm(ctx, "Apply the random MAC mode to the active connection? The link reconnects and live connections drop.") {
			return nil, false
		}
	case "mac.revert":
		if !c.confirm(ctx, "Restore the journaled cloned-MAC value? The link reconnects and live connections drop.") {
			return nil, false
		}
	case "mac.reset":
		if !c.confirm(ctx, "Discard the pending MAC journal? The recorded previous address is abandoned and will not be restored.") {
			return nil, false
		}
	case "settings.updates.check":
		data, ok := c.menuConfig(ctx)
		if !ok {
			return nil, false
		}
		return c.toggleConfig(ctx, "updates.check", "automatic update checks", data.Values.Updates.CheckEnabled())
	case "settings.updates.auto_install":
		data, ok := c.menuConfig(ctx)
		if !ok {
			return nil, false
		}
		return c.toggleConfig(ctx, "updates.auto_install", "automatic update installs", data.Values.Updates.AutoInstall)
	case "settings.privacy.tls_fragment":
		data, ok := c.menuConfig(ctx)
		if !ok {
			return nil, false
		}
		if !data.Values.TLSFragment {
			if !c.confirm(ctx, "Enable TLS ClientHello fragmentation? "+control.TLSFragmentWarning) {
				return nil, false
			}
			return menuCommand("config.set", "privacy.tls_fragment", "on", "")
		}
		return c.toggleConfig(ctx, "privacy.tls_fragment", "TLS ClientHello fragmentation", data.Values.TLSFragment)
	case "settings.udp.failover":
		data, ok := c.menuConfig(ctx)
		if !ok {
			return nil, false
		}
		return c.toggleConfig(ctx, "udp_failover", "UDP failover", data.Values.UDPFailover)
	case "service.install":
		if !c.confirm(ctx, "Install and start the systemd user service for this user?") {
			return nil, false
		}
	case "service.uninstall":
		if !c.confirm(ctx, "Uninstall the RouteLatch systemd user service?") {
			return nil, false
		}
	case "exec":
		var commandLine string
		if err := c.input(ctx, "Command and arguments", &commandLine); err != nil || strings.TrimSpace(commandLine) == "" {
			return nil, false
		}
		fields := strings.Fields(commandLine)
		if len(fields) == 0 {
			return nil, false
		}
		return append([]string{"exec", "--"}, fields...), true
	case "restore":
		var path string
		if err := c.input(ctx, "Backup path", &path); err != nil || path == "" {
			return nil, false
		}
		if !c.confirm(ctx, "Restore state from "+menuLabel(path)+"? Current state is backed up first.") {
			return nil, false
		}
		return menuCommand(key, path, "", "")
	}
	return menuCommand(key, "", "", "")
}

// pickRuleID lists live rules so the user can select instead of typing an id.
// The list is read-only; the actual mutation still goes through the CLI command
// and its own validation. domainOnly keeps rules set-kind to convertible rule
// kinds. Any failure or an empty list falls back to the old text input.
func (c *cli) pickRuleID(ctx context.Context, title string, domainOnly bool) (string, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpRulesList})
	if err != nil || !env.OK {
		return c.inputID(ctx, title)
	}
	data, _ := env.Data.(map[string]any)
	rules, _ := data["rules"].([]any)
	options := rulePickOptions(rules, domainOnly)
	if len(options) == 0 {
		if domainOnly {
			fmt.Fprintln(c.stderr, "no domain rules to convert")
			return "", false
		}
		return c.inputID(ctx, title)
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	detail := ""
	if domainOnly {
		detail = "domain rules only"
	}
	selected, ok := c.pickFiltered(ctx, title, detail, options)
	if !ok {
		return "", false
	}
	if selected == menuManualChoice {
		return c.inputID(ctx, title)
	}
	return selected, true
}

// pickBypassID lists live bypass entries so removal does not require typing an
// id. Any failure or an empty list falls back to the old text input.
func (c *cli) pickBypassID(ctx context.Context, title string) (string, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpBypassList})
	if err != nil || !env.OK {
		return c.inputID(ctx, title)
	}
	data, _ := env.Data.(map[string]any)
	entries, _ := data["bypass"].([]any)
	options := rulePickOptions(entries, false)
	if len(options) == 0 {
		return c.inputID(ctx, title)
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	selected, ok := c.pickFiltered(ctx, title, "", options)
	if !ok {
		return "", false
	}
	if selected == menuManualChoice {
		return c.inputID(ctx, title)
	}
	return selected, true
}

// pickPoolID lists live pool rows for remove/select. Labels mirror the tray
// (name · protocol · status · tcping · reason) and add the record id so two
// exits with the same name can be told apart.
func (c *cli) pickPoolID(ctx context.Context, title string, allowAuto bool) (string, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpPoolList, Limit: 500})
	if err != nil || !env.OK {
		return c.inputID(ctx, title)
	}
	data, _ := env.Data.(map[string]any)
	records, _ := data["records"].([]any)
	current := ""
	currentKnown := false
	if allowAuto {
		if statusEnv, statusErr := c.client().Call(ctx, control.Request{Op: control.OpStatus}); statusErr == nil && statusEnv.OK {
			if statusData, ok := statusEnv.Data.(map[string]any); ok {
				if raw, present := statusData["selected_exit"]; present {
					currentKnown = true
					current, _ = raw.(string)
				}
			}
		}
	}
	options := poolPickOptions(records, allowAuto, current, currentKnown)
	if len(options) == 0 {
		return c.inputID(ctx, title)
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	selected, ok := c.pickFiltered(ctx, title, "", options)
	if !ok {
		return "", false
	}
	if selected == menuManualChoice {
		return c.inputID(ctx, title)
	}
	return selected, true
}

// pickSourceID lists live import sources so remove-source and repoint do not
// require typing an id. fileOnly keeps repoint to the file-backed kinds the
// command accepts. Any failure or an empty list falls back to the old text
// input.
func (c *cli) pickSourceID(ctx context.Context, title string, fileOnly bool) (string, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpPoolSources})
	if err != nil || !env.OK {
		return c.inputID(ctx, title)
	}
	data, _ := env.Data.(map[string]any)
	sources, _ := data["sources"].([]any)
	options := sourcePickOptions(sources, fileOnly)
	if len(options) == 0 {
		if fileOnly {
			fmt.Fprintln(c.stderr, "no file sources to repoint")
			return "", false
		}
		return c.inputID(ctx, title)
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	detail := ""
	if fileOnly {
		detail = "file sources only"
	}
	selected, ok := c.pickFiltered(ctx, title, detail, options)
	if !ok {
		return "", false
	}
	if selected == menuManualChoice {
		return c.inputID(ctx, title)
	}
	return selected, true
}

// sourcePickOptions builds the live-source rows. Labels carry the id, kind,
// record count and the persisted last error; pool sources never reports the
// origin, file path or subscription URL.
func sourcePickOptions(sources []any, fileOnly bool) []huh.Option[string] {
	options := make([]huh.Option[string], 0, len(sources))
	for _, item := range sources {
		source, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind := fmt.Sprint(source["kind"])
		if fileOnly && kind != string(contract.SourceFile) && kind != string(contract.SourceV2rayN) {
			continue
		}
		label := fmt.Sprintf("%v · %v · %v records", source["id"], kind, source["records"])
		if lastError, _ := source["error"].(string); lastError != "" {
			label += " · " + lastError
		}
		options = append(options, huh.NewOption(menuLabel(label), fmt.Sprint(source["id"])))
	}
	return options
}

// proposalChoice is one pending proposal selected from the live list. Kind is
// "route" or "unroute" when known; a manually typed id is looked up in the same
// list so the confirmation wording still matches the real action.
type proposalChoice struct {
	ID   string
	Kind string
}

// pickProposalID lists pending proposals. allowUnroute is false for recheck,
// which the service refuses for an unroute proposal (it has no probe evidence).
// allowRedacted is false for accept, which is refused for a redacted
// pool-endpoint route proposal (D65); a redacted unroute suggestion stays
// acceptable because accepting it only removes a rule. Reject and recheck still
// list every redacted proposal.
func (c *cli) pickProposalID(ctx context.Context, title string, allowUnroute, allowRedacted bool) (proposalChoice, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpProposalsList})
	if err != nil || !env.OK {
		id, ok := c.inputID(ctx, title)
		return proposalChoice{ID: id}, ok
	}
	data, _ := env.Data.(map[string]any)
	list, _ := data["proposals"].([]any)
	options, pending := proposalPickOptions(list, allowUnroute, allowRedacted)
	if pending == 0 {
		fmt.Fprintln(c.stderr, proposalEmptyMessage(allowUnroute))
		return proposalChoice{}, false
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	selected, ok := c.pickFiltered(ctx, title, "", options)
	if !ok {
		return proposalChoice{}, false
	}
	if selected == menuManualChoice {
		id, ok := c.inputID(ctx, title)
		if !ok {
			return proposalChoice{}, false
		}
		kind := proposalKind(list, id)
		if !allowUnroute && !proposalRecheckAllowed(kind) {
			fmt.Fprintln(c.stderr, "an unroute proposal has no probe evidence to recheck")
			return proposalChoice{}, false
		}
		if !allowRedacted {
			if reason := proposalManualAcceptRefusal(list, id); reason != "" {
				fmt.Fprintln(c.stderr, reason)
				return proposalChoice{}, false
			}
		}
		return proposalChoice{ID: id, Kind: kind}, true
	}
	return proposalChoice{ID: selected, Kind: proposalKind(list, selected)}, true
}

// pickRejectedProposalID lists the persisted permanent rejections for the
// un-reject action. It mirrors pickProposalID's manual-id fallback.
func (c *cli) pickRejectedProposalID(ctx context.Context, title string) (string, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpProposalsList})
	if err != nil || !env.OK {
		return c.inputID(ctx, title)
	}
	data, _ := env.Data.(map[string]any)
	list, _ := data["rejected_permanently"].([]any)
	options := make([]huh.Option[string], 0, len(list)+1)
	for _, item := range list {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		label := fmt.Sprintf("%v · %v · %v", p["id"], p["kind"], proposalDestinationLabel(p))
		options = append(options, huh.NewOption(menuLabel(label), fmt.Sprint(p["id"])))
	}
	if len(options) == 0 {
		fmt.Fprintln(c.stderr, "no permanently rejected proposals")
		return "", false
	}
	options = append(options, huh.NewOption(menuLabel("Type an id manually…"), menuManualChoice))
	selected, ok := c.pickFiltered(ctx, title, "", options)
	if !ok {
		return "", false
	}
	if selected == menuManualChoice {
		return c.inputID(ctx, title)
	}
	return selected, true
}

// proposalAcceptAllowed keeps a redacted destination un-acceptable for a route
// proposal, while a redacted unroute suggestion stays acceptable because it
// only removes an approved rule (D65).
func proposalAcceptAllowed(kind string, redacted bool) bool {
	return !redacted || kind == "unroute"
}

// proposalEmptyMessage keeps the accept picker's empty-list text ("no pending
// proposals") identical before and after a proposal is accepted. Only recheck,
// which also requires probe evidence, uses the narrower wording.
func proposalEmptyMessage(allowUnroute bool) string {
	if allowUnroute {
		return "no pending proposals"
	}
	return "no pending route proposals to recheck"
}

// proposalManualAcceptRefusal returns the refusal for a manually typed id, or
// "" when accept may proceed. It applies the same redaction rule as the live
// picker so typing an id cannot bypass the withheld Accept action.
func proposalManualAcceptRefusal(list []any, id string) string {
	if proposalAcceptAllowed(proposalKind(list, id), proposalRedacted(list, id)) {
		return ""
	}
	return "this proposal's destination is a hidden pool exit and cannot be accepted"
}

// proposalRedacted reports whether one live proposal hides a pool-endpoint
// destination. A missing field is false, so older services keep working.
func proposalRedacted(list []any, id string) bool {
	for _, item := range list {
		p, ok := item.(map[string]any)
		if !ok || fmt.Sprint(p["id"]) != id {
			continue
		}
		redacted, _ := p["destination_redacted"].(bool)
		return redacted
	}
	return false
}

// proposalKind returns the kind of one proposal id, or "" when the id is not in
// the live list (a manual id).
func proposalKind(list []any, id string) string {
	for _, item := range list {
		p, ok := item.(map[string]any)
		if !ok || fmt.Sprint(p["id"]) != id {
			continue
		}
		kind, _ := p["kind"].(string)
		return kind
	}
	return ""
}

// proposalRecheckAllowed reports whether a proposal kind has probe evidence.
// An unroute proposal only names a rule to remove, so recheck refuses it.
func proposalRecheckAllowed(kind string) bool {
	return kind != "unroute"
}

// proposalAcceptConfirm words the accept confirmation by proposal kind: an
// unroute proposal removes a rule, it never adds a destination.
func proposalAcceptConfirm(kind, id string) string {
	switch kind {
	case "unroute":
		return "Accept proposal " + id + "? It removes an approved rule and closes its connections."
	case "route":
		return "Accept proposal " + id + "? It adds one approved destination."
	default:
		return "Accept proposal " + id + "? It adds or removes one approved destination, as the proposal shows."
	}
}

// menuConfig reads the live config values so a settings row toggles the real
// current state. A missing service is an explicit failure, not an invented
// default.
func (c *cli) menuConfig(ctx context.Context) (control.ConfigData, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpConfigGet})
	if err != nil || !env.OK {
		fmt.Fprintln(c.stderr, "configuration unavailable; start the service or run --headless")
		return control.ConfigData{}, false
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		fmt.Fprintln(c.stderr, "configuration unavailable")
		return control.ConfigData{}, false
	}
	var data control.ConfigData
	if err := json.Unmarshal(raw, &data); err != nil {
		fmt.Fprintln(c.stderr, "configuration unavailable")
		return control.ConfigData{}, false
	}
	return data, true
}

// toggleConfig confirms the change (default No), then maps the opposite value
// to the exact config.set command.
func (c *cli) toggleConfig(ctx context.Context, key, label string, on bool) ([]string, bool) {
	if on {
		if !c.confirm(ctx, "Disable "+label+"?") {
			return nil, false
		}
		return menuCommand("config.set", key, "off", "")
	}
	if !c.confirm(ctx, "Enable "+label+"?") {
		return nil, false
	}
	return menuCommand("config.set", key, "on", "")
}

// suffixCoverageChoice asks whether a domain_suffix operand uses the host's
// registrable domain (the D88 default) or a narrow operand as typed. It returns
// the menuCommand extra marker, empty for the registrable domain.
func (c *cli) suffixCoverageChoice(ctx context.Context, title string) (string, bool) {
	var coverage string
	if err := c.selectPrompt(ctx, title, []huh.Option[string]{
		huh.NewOption("Registrable domain (covers its subdomains)", "registrable"),
		huh.NewOption("Narrow (this host and its subdomains)", "narrow"),
	}, &coverage); err != nil {
		return "", false
	}
	if coverage == "narrow" {
		return "narrow", true
	}
	return "", true
}

func (c *cli) inputID(ctx context.Context, title string) (string, bool) {
	var id string
	if err := c.input(ctx, title, &id); err != nil || id == "" {
		return "", false
	}
	return id, true
}

// pickFiltered is a select whose filter is active from the first keystroke, so
// the user does not have to press "/" before typing. The title is shown in the
// description because the filter input replaces the title while active.
func (c *cli) pickFiltered(ctx context.Context, title, detail string, options []huh.Option[string]) (string, bool) {
	var selected string
	if err := c.runFilteredSelect(ctx, title, detail, options, &selected); err != nil {
		return "", false
	}
	return selected, true
}

// rulePickOptions builds the live-rule rows. Values are raw ids; only labels
// pass through the terminal sanitizer.
func rulePickOptions(rules []any, domainOnly bool) []huh.Option[string] {
	options := make([]huh.Option[string], 0, len(rules))
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind := fmt.Sprint(rule["kind"])
		if domainOnly && kind != "domain" && kind != "domain_suffix" {
			continue
		}
		label := fmt.Sprintf("%v · %v · %v", rule["id"], kind, ruleOperandFromJSON(rule))
		if note, _ := rule["note"].(string); note != "" {
			label += " · " + note
		}
		options = append(options, huh.NewOption(menuLabel(label), fmt.Sprint(rule["id"])))
	}
	return options
}

// poolPickOptions builds the live-exit rows; Auto is first when the command
// accepts it. current (the manual pin, empty for automatic) is marked only when
// currentKnown is true, so a missing status field cannot claim a choice.
func poolPickOptions(records []any, allowAuto bool, current string, currentKnown bool) []huh.Option[string] {
	options := make([]huh.Option[string], 0, len(records)+1)
	if allowAuto {
		label := "Auto — best ranked exit"
		if currentKnown && current == "" {
			label += " · current"
		}
		options = append(options, huh.NewOption(menuLabel(label), "auto"))
	}
	for _, item := range records {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		label := poolMenuLabel(row)
		if currentKnown && current != "" && fmt.Sprint(row["id"]) == current {
			label += " · current pin"
		}
		options = append(options, huh.NewOption(menuLabel(label), fmt.Sprint(row["id"])))
	}
	return options
}

// proposalPickOptions keeps only pending proposals. allowUnroute is false for
// recheck, which has no probe evidence for an unroute proposal; allowRedacted
// is false for accept, where a redacted route proposal is refused while a
// redacted unroute suggestion stays acceptable (D65). It returns the pending
// count so the caller can say "none" clearly.
func proposalPickOptions(list []any, allowUnroute, allowRedacted bool) ([]huh.Option[string], int) {
	options := make([]huh.Option[string], 0, len(list))
	pending := 0
	for _, item := range list {
		p, ok := item.(map[string]any)
		if !ok || p["status"] != "pending" {
			continue
		}
		kind, _ := p["kind"].(string)
		if kind == "unroute" && !allowUnroute {
			continue
		}
		redacted, _ := p["destination_redacted"].(bool)
		if redacted && !allowRedacted && !proposalAcceptAllowed(kind, redacted) {
			continue
		}
		pending++
		label := fmt.Sprintf("%v · %v · %v", p["id"], p["kind"], proposalDestinationLabel(p))
		options = append(options, huh.NewOption(menuLabel(label), fmt.Sprint(p["id"])))
	}
	return options, pending
}

// poolMenuLabel mirrors the tray's label so the two surfaces cannot drift.
func poolMenuLabel(row map[string]any) string {
	name, _ := row["display_name"].(string)
	if name == "" {
		name = fmt.Sprintf("exit %v", row["id"])
	}
	label := fmt.Sprintf("%s · %v · %v · %v", name, row["protocol"], row["status"], row["id"])
	if delay := poolDelayMS(row); delay > 0 {
		label += fmt.Sprintf(" · %d ms", delay)
	} else {
		label += " · tcping —"
	}
	if reason, _ := row["status_reason"].(string); reason != "" {
		label += " · " + reason
	}
	return label
}

// poolDelayMS is the tray's tcping-delay rule: the last successful endpoint
// round trip, falling back to egress EWMA only for a healthy record.
func poolDelayMS(row map[string]any) int64 {
	health, _ := row["health"].(map[string]any)
	if health == nil {
		return 0
	}
	if v, ok := health["transport_latency_ms"].(float64); ok && v > 0 {
		return int64(v)
	}
	if row["status"] == "healthy" {
		if v, ok := health["ewma_latency_ms"].(float64); ok {
			return int64(v)
		}
	}
	return 0
}

// destinationText renders a Destination object for a menu label or table row.
// The JSON shape exposes host, addr, prefix, port and tls; no other field is
// used, and the result stays inside the terminal sanitizer.
func destinationText(raw any) string {
	dest, ok := raw.(map[string]any)
	if !ok {
		return ""
	}
	text := fmt.Sprint(ruleOperandFromJSON(dest))
	if text == "" {
		return ""
	}
	if port, ok := dest["port"].(float64); ok && port > 0 {
		text = net.JoinHostPort(text, strconv.Itoa(int(port)))
	}
	if tls, _ := dest["tls"].(bool); tls {
		text = "tls://" + text
	}
	return menuLabel(text)
}

// proposalDestinationLabel is the single CLI composition of a proposal
// destination, shared by the table and the interactive picker.
func proposalDestinationLabel(p map[string]any) string {
	if redacted, _ := p["destination_redacted"].(bool); redacted {
		return control.PoolExitDestinationLabel
	}
	dest := destinationText(p["destination"])
	if dest == "" {
		return ""
	}
	if hint, _ := p["destination_hint"].(string); hint != "" {
		return menuLabel(hint + " (" + dest + ")")
	}
	if ipOnly, _ := p["destination_ip_only"].(bool); ipOnly {
		return dest + " (IP only)"
	}
	return dest
}

// udpModeMenuOptions is the interactive prompt's three-option list. It mirrors
// the tray labels and the CLI values, so the prompt and the command mapping
// cannot drift.
func udpModeMenuOptions() []huh.Option[string] {
	return []huh.Option[string]{
		huh.NewOption("Off — no UDP proxy", "off"),
		huh.NewOption("On — block pool limits (on-block)", "on-block"),
		huh.NewOption("On — direct fallback (on-fallback)", "on-fallback"),
	}
}

func (c *cli) input(ctx context.Context, title string, value *string) error {
	return c.inputValidated(ctx, title, value, nil)
}

// inputValidated is input with an optional prompt validator. huh keeps the
// user in the field and shows the fixed message until the value passes; the
// caller still owns any authoritative check (the service validates again).
func (c *cli) inputValidated(ctx context.Context, title string, value *string, validate func(string) error) error {
	if c.inputFn != nil {
		return c.inputFn(ctx, title, value)
	}
	field := huh.NewInput().Title(menuLabel(title)).Value(value)
	if validate != nil {
		field = field.Validate(validate)
	}
	return huh.NewForm(huh.NewGroup(field)).RunWithContext(ctx)
}

// promptDNSResolver validates the resolver URL at the terminal prompt so a
// malformed value never reaches the command. The fixed error never echoes the
// entered text; contract.ParseDNSResolver remains the authoritative check.
func (c *cli) promptDNSResolver(ctx context.Context) (string, bool) {
	var resolver string
	if err := c.inputValidated(ctx, "DoH resolver URL (https://<ip-or-hostname>[:port]/<path>)", &resolver, validateDNSResolverInput); err != nil {
		return "", false
	}
	resolver = strings.TrimSpace(resolver)
	parsed, err := contract.ParseDNSResolver(resolver)
	if err != nil {
		fmt.Fprintln(c.stderr, "error:", validateDNSResolverInput(resolver))
		return "", false
	}
	return parsed.String(), true
}

// validateDNSResolverInput mirrors contract.ParseDNSResolver for the prompt.
// It returns a fixed message without the URL, query or other entered text.
func validateDNSResolverInput(raw string) error {
	if _, err := contract.ParseDNSResolver(strings.TrimSpace(raw)); err != nil {
		return errors.New("enter an https:// URL with an IP-literal or hostname host, optional port and a path such as /dns-query")
	}
	return nil
}

// promptDNSResolverServerName validates the optional server-name override
// (or an empty input to clear) without echoing the entered value.
func (c *cli) promptDNSResolverServerName(ctx context.Context) (string, bool) {
	var serverName string
	if err := c.inputValidated(ctx, "DoH resolver server name (hostname for IP-literal resolver; empty clears)", &serverName, validateDNSResolverServerNameInput); err != nil {
		return "", false
	}
	serverName = strings.TrimSpace(serverName)
	if serverName == "" {
		return "", true
	}
	canonical, err := contract.ParseDNSResolverServerName(serverName)
	if err != nil {
		fmt.Fprintln(c.stderr, "error:", validateDNSResolverServerNameInput(serverName))
		return "", false
	}
	return canonical, true
}

// validateDNSResolverServerNameInput mirrors contract.ParseDNSResolverServerName
// for the prompt. Empty is accepted as an explicit clear; errors never echo the
// entered text.
func validateDNSResolverServerNameInput(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if _, err := contract.ParseDNSResolverServerName(raw); err != nil {
		return errors.New("enter a DNS hostname (not an IP literal) used only with an IP-literal dns.resolver, or leave empty to clear")
	}
	return nil
}

func (c *cli) selectPrompt(ctx context.Context, title string, options []huh.Option[string], value *string) error {
	return c.runFilteredSelect(ctx, title, "", options, value)
}

func (c *cli) confirm(ctx context.Context, title string) bool {
	if c.confirmFn != nil {
		return c.confirmFn(ctx, title)
	}
	yes := false
	err := huh.NewForm(huh.NewGroup(
		huh.NewConfirm().Title(menuLabel(title)).Affirmative("Yes").Negative("No").Value(&yes),
	)).RunWithContext(ctx)
	return err == nil && yes
}

// canPrompt reports whether an interactive yes/no question is safe. JSON output
// and a non-terminal stdin are deliberately non-interactive: the caller still
// prints the fixed notice and proceeds, so no script waits on a prompt.
func (c *cli) canPrompt() bool {
	if c.jsonOut {
		return false
	}
	if c.confirmFn != nil {
		return true
	}
	if c.interactive != nil {
		return c.interactive()
	}
	info, err := os.Stdin.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
