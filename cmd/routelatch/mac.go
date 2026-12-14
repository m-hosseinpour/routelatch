package main

import (
	"context"
	"fmt"
	"strings"

	"routelatch/internal/control"
)

// macCmd is the user-facing MAC randomization surface. Every mutating action
// asks on an interactive terminal and requires --yes on a non-interactive one;
// status is read-only and never prompts.
func (c *cli) macCmd(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("mac", usageErr("mac needs status, apply, revert or reset; run 'routelatch help mac'"))
	}
	verb := args[0]
	switch verb {
	case "status":
		if hasHelp(args[1:]) {
			c.printHelp("mac status")
			return 0
		}
		if len(args) != 1 {
			return c.localFailure("mac status", usageErr("mac status takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpMACStatus})
	case "apply":
		yes, positional, ok := macArgs(args[1:], false)
		if !ok || len(positional) != 1 {
			return c.localFailure("mac apply", usageErr("mac apply needs stable or random"))
		}
		mode := positional[0]
		if mode != "stable" && mode != "random" {
			return c.localFailure("mac apply", usageErr("mac apply needs stable or random"))
		}
		if code := c.macConfirm(ctx, "mac apply", fmt.Sprintf(
			"Apply %s MAC mode to the active connection? The link reconnects and live connections drop.", mode), yes); code >= 0 {
			return code
		}
		return c.call(ctx, control.Request{Op: control.OpMACApply, MACMode: mode})
	case "revert":
		yes, positional, ok := macArgs(args[1:], false)
		if !ok || len(positional) != 0 {
			return c.localFailure("mac revert", usageErr("mac revert takes no arguments"))
		}
		if code := c.macConfirm(ctx, "mac revert",
			"Restore the journaled cloned-MAC value? The link reconnects and live connections drop.", yes); code >= 0 {
			return code
		}
		return c.call(ctx, control.Request{Op: control.OpMACRevert})
	case "reset":
		yes, positional, ok := macArgs(args[1:], true)
		if !ok || len(positional) != 0 {
			return c.localFailure("mac reset", usageErr("mac reset takes no arguments; use --force to discard the journal"))
		}
		if !macHasFlag(args[1:], "--force") {
			return c.localFailure("mac reset", usageErr("mac reset requires explicit --force: the journal is the only record of the previous cloned MAC"))
		}
		if code := c.macConfirm(ctx, "mac reset",
			"Discard the pending MAC journal? The recorded previous address is abandoned and will not be restored.", yes); code >= 0 {
			return code
		}
		return c.call(ctx, control.Request{Op: control.OpMACReset, Force: true})
	case "help", "--help", "-h":
		c.printHelp("mac")
		return 0
	default:
		return c.localFailure("mac", usageErr(helpUnknownMessage("mac", verb)))
	}
}

// macArgs accepts --yes (and, for reset, --force) before or after the
// positional argument; the standard flag parser stops at the first positional
// word and would otherwise read a trailing --yes as an argument.
func macArgs(args []string, allowForce bool) (yes bool, positional []string, ok bool) {
	for _, arg := range args {
		switch {
		case arg == "--yes" || arg == "-yes" || arg == "-y":
			yes = true
		case allowForce && (arg == "--force" || arg == "-force"):
			// The caller checks presence separately; consuming it keeps it out
			// of the positional list.
		case strings.HasPrefix(arg, "-"):
			return false, nil, false
		default:
			positional = append(positional, arg)
		}
	}
	return yes, positional, true
}

func macHasFlag(args []string, want string) bool {
	for _, arg := range args {
		if arg == want || arg == strings.TrimPrefix(want, "-") {
			return true
		}
	}
	return false
}

// macConfirm returns -1 to proceed. Otherwise it prints the cancellation and
// returns the command's exit code; a non-interactive terminal without --yes is
// a usage error rather than a silent change.
func (c *cli) macConfirm(ctx context.Context, command, title string, yes bool) int {
	if yes {
		return -1
	}
	if c.canPrompt() {
		if c.confirm(ctx, title) {
			return -1
		}
		fmt.Fprintf(c.stdout, "%s: cancelled; no change was made\n", command)
		return 0
	}
	return c.localFailure(command, usageErr(command+" requires --yes on a non-interactive terminal"))
}

func (c *cli) printMACStatus(d map[string]any) {
	if target, ok := d["target"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "profile: %s (%s) on %s\n",
			control.SanitizeTerminal(fmt.Sprint(target["name"])),
			control.SanitizeTerminal(fmt.Sprint(target["kind"])),
			control.SanitizeTerminal(fmt.Sprint(target["device"])))
	}
	fmt.Fprintf(c.stdout, "cloned MAC: %s\n", macOrUnset(d["profile_cloned_mac"]))
	fmt.Fprintf(c.stdout, "live MAC: %s\npermanent MAC: %s\n",
		macOrUnknown(d["live_mac"]), macOrUnknown(d["permanent_mac"]))
	fmt.Fprintf(c.stdout, "profile randomizes: %v\nsystem randomizes: %v\n",
		yesNo(d["profile_randomizes"]), yesNo(d["system_randomizes"]))
	fmt.Fprintf(c.stdout, "modify permission: %v (own: %v, can modify: %v)\n",
		d["modify_permission"], d["own_modify_permission"], yesNo(d["can_modify"]))
}

func (c *cli) printMACResult(d map[string]any) {
	fmt.Fprintf(c.stdout, "changed: %v", yesNo(d["changed"]))
	if already, _ := d["already_applied"].(bool); already {
		fmt.Fprint(c.stdout, " (already applied)")
	}
	if rolled, _ := d["rolled_back"].(bool); rolled {
		fmt.Fprint(c.stdout, " (rolled back)")
	}
	if recovered, _ := d["recovered"].(bool); recovered {
		fmt.Fprint(c.stdout, " (recovered)")
	}
	fmt.Fprintln(c.stdout)
	if verified, ok := d["live_verified"].(bool); ok {
		fmt.Fprintf(c.stdout, "live address verified: %v\n", yesNo(verified))
	}
	if status, ok := d["status"].(map[string]any); ok && status != nil {
		c.printMACStatus(status)
	}
}

func (c *cli) printMACDiscarded(d map[string]any) {
	fmt.Fprintf(c.stdout, "journal present: %v\n", yesNo(d["present"]))
	if unsafe, _ := d["unsafe"].(bool); unsafe {
		fmt.Fprintf(c.stdout, "journal unsafe: %v\n", control.SanitizeTerminal(fmt.Sprint(d["unsafe_reason"])))
		return
	}
	for _, key := range []string{"uuid", "name", "phase", "previous_value", "applied_value"} {
		if value, ok := d[key]; ok && value != nil && fmt.Sprint(value) != "" {
			fmt.Fprintf(c.stdout, "%s: %s\n", key, control.SanitizeTerminal(fmt.Sprint(value)))
		}
	}
}

func macOrUnset(v any) string {
	if v == nil || fmt.Sprint(v) == "" {
		return "(unset; NetworkManager defaults apply)"
	}
	return control.SanitizeTerminal(fmt.Sprint(v))
}

func macOrUnknown(v any) string {
	if v == nil || fmt.Sprint(v) == "" {
		return "(unknown)"
	}
	return control.SanitizeTerminal(fmt.Sprint(v))
}
