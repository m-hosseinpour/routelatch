package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// modeValues and udpModeValues are the documented canonical values in help
// order. A unique prefix is accepted at the command line only (D54); control
// always receives the canonical value, never the prefix.
var (
	modeValues = []string{
		string(contract.ModeTargeted), string(contract.ModeProxyAll),
		string(contract.ModeDirectAll), string(contract.ModeStopped),
	}
	udpModeValues = []string{
		string(contract.UDPModeOff), string(contract.UDPModeOnBlock), string(contract.UDPModeOnFallback),
	}
	socksValues = []string{"on", "off"}
)

// resolvePrefixValue expands a unique case-sensitive prefix to its canonical
// value. An exact match wins even when it also prefixes another value. An
// ambiguous prefix is a usage error that lists the candidates; an unknown value
// is returned unchanged so the command's existing validation answers it.
func resolvePrefixValue(label, value string, canonical []string) (string, error) {
	// An empty value is not a prefix of every value; pass it through so the
	// command's existing validation keeps reporting its own message.
	if value == "" {
		return value, nil
	}
	for _, candidate := range canonical {
		if value == candidate {
			return candidate, nil
		}
	}
	var matches []string
	for _, candidate := range canonical {
		if strings.HasPrefix(candidate, value) {
			matches = append(matches, candidate)
		}
	}
	switch len(matches) {
	case 0:
		return value, nil
	case 1:
		return matches[0], nil
	default:
		return "", usageErr(fmt.Sprintf("ambiguous %s value %q; matches %s", label, value, strings.Join(matches, ", ")))
	}
}

func (c *cli) mode(ctx context.Context, args []string) int {
	if len(args) != 1 {
		return c.localFailure("mode", usageErr("mode needs one of targeted, all-proxy, all-direct, stopped"))
	}
	value, err := resolvePrefixValue("mode", args[0], modeValues)
	if err != nil {
		return c.localFailure("mode", err)
	}
	// D70: switching to all-proxy with no exit that has proven connectivity is
	// a real outage risk. Read the live counters first; a failed read never
	// blocks the command. The prompt is cancelable and changes no routing.
	if value == string(contract.ModeProxyAll) {
		if st, ok := c.modeStatus(ctx); ok && st.Mode != contract.ModeProxyAll && st.Pool.Healthy == 0 {
			fmt.Fprintf(c.stderr,
				"warning: no exit has proven connectivity yet (usable %d, healthy 0); all-proxy will use usable exits without proof\n",
				st.Pool.Usable)
			if c.canPrompt() && !c.confirm(ctx,
				"No exit has proven connectivity. Switch to All proxy anyway? All proxy will use usable exits without proof.") {
				fmt.Fprintln(c.stdout, "mode: cancelled; routing mode unchanged")
				return 0
			}
		}
	}
	return c.call(ctx, control.Request{Op: control.OpMode, Mode: value})
}

// modeStatus reads the live status counters for a pre-switch notice. A
// transport or payload failure returns ok=false and is never treated as
// "healthy is zero" on its own.
func (c *cli) modeStatus(ctx context.Context) (control.StatusData, bool) {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpStatus})
	if err != nil || !env.OK || env.Data == nil {
		return control.StatusData{}, false
	}
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return control.StatusData{}, false
	}
	var st control.StatusData
	if err := json.Unmarshal(raw, &st); err != nil {
		return control.StatusData{}, false
	}
	return st, true
}

func (c *cli) rules(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("rules", usageErr("rules needs list, add, set-kind or remove; run 'routelatch help rules'"))
	}
	switch args[0] {
	case "list":
		return c.call(ctx, control.Request{Op: control.OpRulesList})
	case "add":
		fs := c.newFlags("rules add")
		kind := fs.String("kind", "", "domain|domain_suffix|ip|cidr")
		note := fs.String("note", "", "display note")
		narrow := fs.Bool("narrow", false, "keep the typed host instead of its registrable domain")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("rules add", usageErr("invalid rules add flags"))
		}
		if fs.NArg() != 1 {
			return c.localFailure("rules add", usageErr("rules add needs one hostname, IP or CIDR"))
		}
		return c.call(ctx, control.Request{Op: control.OpRulesAdd, Input: fs.Arg(0), RuleKind: *kind, Note: *note, NarrowSuffix: *narrow})
	case "set-kind":
		fs := c.newFlags("rules set-kind")
		narrow := fs.Bool("narrow", false, "keep the typed host instead of its registrable domain")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("rules set-kind", usageErr("invalid rules set-kind flags"))
		}
		if fs.NArg() != 2 {
			return c.localFailure("rules set-kind", usageErr("rules set-kind needs a rule id and exact or suffix"))
		}
		return c.call(ctx, control.Request{Op: control.OpRulesSetKind, ID: fs.Arg(0), RuleKind: fs.Arg(1), NarrowSuffix: *narrow})
	case "remove":
		if len(args) != 2 {
			return c.localFailure("rules remove", usageErr("rules remove needs one rule id"))
		}
		return c.call(ctx, control.Request{Op: control.OpRulesRemove, ID: args[1]})
	default:
		return c.localFailure("rules", usageErr(helpUnknownMessage("rules", args[0])))
	}
}

func (c *cli) bypass(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("bypass", usageErr("bypass needs list, add or remove; run 'routelatch help bypass'"))
	}
	switch args[0] {
	case "list":
		return c.call(ctx, control.Request{Op: control.OpBypassList})
	case "add":
		fs := c.newFlags("bypass add")
		kind := fs.String("kind", "", "domain|domain_suffix|ip|cidr")
		note := fs.String("note", "", "display note")
		narrow := fs.Bool("narrow", false, "keep the typed host instead of its registrable domain")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("bypass add", usageErr("invalid bypass add flags"))
		}
		if fs.NArg() != 1 {
			return c.localFailure("bypass add", usageErr("bypass add needs one hostname, IP or CIDR"))
		}
		return c.call(ctx, control.Request{Op: control.OpBypassAdd, Input: fs.Arg(0), RuleKind: *kind, Note: *note, NarrowSuffix: *narrow})
	case "remove":
		if len(args) != 2 {
			return c.localFailure("bypass remove", usageErr("bypass remove needs one bypass id"))
		}
		return c.call(ctx, control.Request{Op: control.OpBypassRemove, ID: args[1]})
	default:
		return c.localFailure("bypass", usageErr(helpUnknownMessage("bypass", args[0])))
	}
}

func (c *cli) pool(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("pool", usageErr("pool needs list, sources, add, remove, remove-source, repoint, refresh, check, test, select or rerank; run 'routelatch help pool'"))
	}
	switch args[0] {
	case "list":
		fs := c.newFlags("pool list")
		limit := fs.Int("limit", 100, "page size")
		offset := fs.Int("offset", 0, "page offset")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("pool list", usageErr("invalid pool list flags"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolList, Limit: *limit, Offset: *offset})
	case "sources":
		if len(args) != 1 {
			return c.localFailure("pool sources", usageErr("pool sources takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolSources})
	case "repoint":
		if len(args) != 3 {
			return c.localFailure("pool repoint", usageErr("pool repoint needs one source id and one file path"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolRepoint, SourceID: args[1], Input: args[2]})
	case "remove-source":
		// Accept --purge-records before or after the source id; the standard
		// flag parser stops at the first positional argument.
		purge := false
		var positional []string
		for _, arg := range args[1:] {
			switch arg {
			case "--purge-records", "-purge-records":
				purge = true
			default:
				if strings.HasPrefix(arg, "-") {
					return c.localFailure("pool remove-source", usageErr("invalid pool remove-source flags"))
				}
				positional = append(positional, arg)
			}
		}
		if len(positional) != 1 {
			return c.localFailure("pool remove-source", usageErr("pool remove-source needs one source id"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolRemoveSource, SourceID: positional[0], PurgeRecords: purge})
	case "add":
		fs := c.newFlags("pool add")
		file := fs.Bool("file", false, "treat the input as a local file")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("pool add", usageErr("invalid pool add flags"))
		}
		if fs.NArg() != 1 {
			return c.localFailure("pool add", usageErr("pool add needs one share link or file path"))
		}
		kind := ""
		if *file {
			kind = "file"
		}
		return c.call(ctx, control.Request{Op: control.OpPoolAdd, Input: fs.Arg(0), Kind: kind})
	case "remove":
		if len(args) != 2 {
			return c.localFailure("pool remove", usageErr("pool remove needs one record id"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolRemove, ID: args[1]})
	case "refresh":
		fs := c.newFlags("pool refresh")
		source := fs.String("source", "", "source id")
		all := fs.Bool("all", false, "refresh every source")
		allowEmpty := fs.Bool("allow-empty", false, "accept a source with zero records")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("pool refresh", usageErr("invalid pool refresh flags"))
		}
		if fs.NArg() > 0 {
			return c.localFailure("pool refresh", usageErr("pool refresh takes no positional arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolRefresh, SourceID: *source, All: *all, AllowEmpty: *allowEmpty})
	case "tcping":
		fs := c.newFlags("pool tcping")
		exit := fs.String("exit", "", "one exit id")
		limit := fs.Int("limit", 0, "test at most N usable exits (default: all)")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("pool tcping", usageErr("invalid pool tcping flags"))
		}
		if fs.NArg() > 0 {
			return c.localFailure("pool tcping", usageErr("pool tcping takes no positional arguments; use pool real-delay --target HOST:PORT for one egress target"))
		}
		limitSet := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "limit" {
				limitSet = true
			}
		})
		if limitSet && *limit <= 0 {
			return c.localFailure("pool tcping", usageErr("pool tcping --limit must be a positive count"))
		}
		if *exit != "" && *limit > 0 {
			return c.localFailure("pool tcping", usageErr("pool tcping --limit cannot be combined with --exit"))
		}
		return c.poolTCPingCommand(ctx, control.Request{Op: control.OpPoolTest, ID: *exit, Limit: *limit})
	case "real-delay":
		fs := c.newFlags("pool real-delay")
		target := fs.String("target", "", "egress target host:port, tcp://host:port or tls://host:port")
		exit := fs.String("exit", "", "one exit id (requires --target)")
		limit := fs.Int("limit", 0, "test at most N usable exits (requires --target; default: all)")
		if err := fs.Parse(args[1:]); err != nil {
			return c.localFailure("pool real-delay", usageErr("invalid pool real-delay flags"))
		}
		if fs.NArg() > 0 {
			return c.localFailure("pool real-delay", usageErr("pool real-delay takes no positional arguments; use --target HOST:PORT"))
		}
		limitSet, targetSet := false, false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "limit":
				limitSet = true
			case "target":
				targetSet = true
			}
		})
		if limitSet && *limit <= 0 {
			return c.localFailure("pool real-delay", usageErr("pool real-delay --limit must be a positive count"))
		}
		if *exit != "" && *limit > 0 {
			return c.localFailure("pool real-delay", usageErr("pool real-delay --limit cannot be combined with --exit"))
		}
		if targetSet && strings.TrimSpace(*target) == "" {
			return c.localFailure("pool real-delay", usageErr("pool real-delay --target must be host:port, tcp://host:port or tls://host:port"))
		}
		if strings.TrimSpace(*target) == "" {
			if *exit != "" || limitSet {
				return c.localFailure("pool real-delay", usageErr("pool real-delay --exit and --limit require --target"))
			}
			return c.poolRealDelayCommand(ctx)
		}
		return c.poolRealDelayTargetCommand(ctx, control.Request{Op: control.OpPoolTest, ID: *exit, Input: *target, Limit: *limit})
	case "select":
		if len(args) != 2 {
			return c.localFailure("pool select", usageErr("pool select needs one exit id or 'auto'"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolSelect, ID: args[1]})
	case "rerank":
		if len(args) != 1 {
			return c.localFailure("pool rerank", usageErr("pool rerank takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpPoolRerank})
	default:
		return c.localFailure("pool", usageErr(helpUnknownMessage("pool", args[0])))
	}
}

func (c *cli) importCmd(ctx context.Context, args []string) int {
	if len(args) != 2 {
		return c.localFailure("import", usageErr("import needs a kind (link, file, subscription, v2rayn) and an input"))
	}
	return c.call(ctx, control.Request{Op: control.OpImport, Kind: args[0], Input: args[1]})
}

func (c *cli) diagnose(ctx context.Context, args []string) int {
	fs := c.newFlags("diagnose")
	direct := fs.Bool("direct", false, "direct probes only")
	poolFlag := fs.Bool("pool", false, "pool-path diagnosis (outside v1)")
	if err := fs.Parse(args); err != nil {
		return c.localFailure("diagnose", usageErr("invalid diagnose flags"))
	}
	if fs.NArg() != 1 {
		return c.localFailure("diagnose", usageErr("diagnose needs one host:port"))
	}
	kind := ""
	if *poolFlag && !*direct {
		kind = "pool"
	}
	return c.call(ctx, control.Request{Op: control.OpDiagnose, Input: fs.Arg(0), Kind: kind})
}

func (c *cli) proposals(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("proposals", usageErr("proposals needs list, accept, reject, un-reject, recheck or clear; run 'routelatch help proposals'"))
	}
	switch args[0] {
	case "list":
		return c.proposalsList(ctx)
	case "accept":
		if len(args) != 2 {
			return c.localFailure("proposals accept", usageErr("proposals accept needs one proposal id"))
		}
		return c.call(ctx, control.Request{Op: control.OpProposalsAccept, ID: args[1]})
	case "reject":
		fs := c.newFlags("proposals reject")
		note := fs.String("note", "", "decision note")
		permanent := fs.Bool("permanent", false, "reject this proposal permanently")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return c.localFailure("proposals reject", usageErr("proposals reject needs one proposal id"))
		}
		return c.call(ctx, control.Request{Op: control.OpProposalsReject, ID: fs.Arg(0), Note: *note, Permanent: *permanent})
	case "un-reject":
		if len(args) != 2 {
			return c.localFailure("proposals un-reject", usageErr("proposals un-reject needs one proposal id"))
		}
		return c.call(ctx, control.Request{Op: control.OpProposalsUnreject, ID: args[1]})
	case "recheck":
		if len(args) != 2 {
			return c.localFailure("proposals recheck", usageErr("proposals recheck needs one proposal id"))
		}
		return c.call(ctx, control.Request{Op: control.OpProposalsRecheck, ID: args[1]})
	case "clear":
		fs := c.newFlags("proposals clear")
		all := fs.Bool("all", false, "remove every proposal, including pending")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
			return c.localFailure("proposals clear", usageErr("proposals clear takes no arguments; use --all to remove every proposal"))
		}
		op := control.OpProposalsClear
		if *all {
			op = control.OpProposalsClearAll
		}
		return c.call(ctx, control.Request{Op: op})
	default:
		return c.localFailure("proposals", usageErr(helpUnknownMessage("proposals", args[0])))
	}
}

// proposalsList is the one proposals verb that would otherwise look like a
// persisted history. Pending/decided proposals live in the running service's
// memory and are lost on restart (D21), so with no service nothing can be
// listed; the explicit permanent rejection list is stored in state (D92) but is
// managed through the same running-service operation.
func (c *cli) proposalsList(ctx context.Context) int {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpProposalsList})
	if err != nil {
		if errors.Is(err, control.ErrNotRunning) {
			return c.localFailure("proposals list", &contract.Failure{
				Kind: contract.Stopped, Path: contract.PathLocal, Op: "cli",
				Message: "proposals are kept only in the running service's memory and are lost on restart; the permanent rejection list is stored in state, but listing and managing it needs the running service, so nothing can be listed while RouteLatch is not running",
			})
		}
		return c.localFailure("proposals list", err)
	}
	return c.print(env)
}

// udpCmd is the UDP pilot surface (D45). status is a thin alias for udp.status;
// mode validates the value through the same control path as config set
// udp_mode and reports the live switch's closes.
func (c *cli) udpCmd(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("udp", usageErr("udp needs status, mode <off|on-block|on-fallback> or failover <on|off>; run 'routelatch help udp'"))
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return c.localFailure("udp status", usageErr("udp status takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpUDPStatus})
	case "mode":
		if len(args) != 2 {
			return c.localFailure("udp mode", usageErr("udp mode needs on-block, on-fallback or off"))
		}
		value, err := resolvePrefixValue("udp mode", args[1], udpModeValues)
		if err != nil {
			return c.localFailure("udp mode", err)
		}
		return c.call(ctx, control.Request{Op: control.OpUDPMode, Mode: value})
	case "failover":
		if len(args) != 2 {
			return c.localFailure("udp failover", usageErr("udp failover needs on or off"))
		}
		value, err := resolvePrefixValue("udp failover", args[1], socksValues)
		if err != nil {
			return c.localFailure("udp failover", err)
		}
		return c.call(ctx, control.Request{Op: control.OpUDPFailover, Failover: value})
	case "help", "--help", "-h":
		c.printHelp("udp")
		return int(contract.ExitOK)
	default:
		return c.localFailure("udp", usageErr(helpUnknownMessage("udp", args[0])))
	}
}

func (c *cli) config(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("config", usageErr("config needs get, set or path; run 'routelatch help config'"))
	}
	switch args[0] {
	case "get":
		return c.call(ctx, control.Request{Op: control.OpConfigGet})
	case "path":
		return c.call(ctx, control.Request{Op: control.OpConfigPath})
	case "set":
		if len(args) < 3 {
			return c.localFailure("config set", usageErr("config set needs a key and a value"))
		}
		value := strings.Join(args[2:], " ")
		return c.call(ctx, control.Request{Op: control.OpConfigSet, Key: args[1], Value: value})
	default:
		return c.localFailure("config", usageErr(helpUnknownMessage("config", args[0])))
	}
}

func (c *cli) desktop(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("desktop", usageErr("desktop needs 'proxy status|set|restore' or 'entry install|status|remove'; run 'routelatch help desktop'"))
	}
	switch args[0] {
	case "entry":
		return c.desktopEntry(ctx, args[1:])
	case "proxy":
	default:
		return c.localFailure("desktop", usageErr(helpUnknownMessage("desktop", args[0])))
	}
	if len(args) < 2 {
		return c.localFailure("desktop proxy", usageErr("desktop proxy needs status, set or restore; run 'routelatch help desktop proxy'"))
	}
	switch args[1] {
	case "status":
		return c.call(ctx, control.Request{Op: control.OpDesktopStatus})
	case "set":
		return c.call(ctx, control.Request{Op: control.OpDesktopSet})
	case "restore":
		env, err := c.client().Call(ctx, control.Request{Op: control.OpDesktopRestore})
		if err == nil {
			return c.print(env)
		}
		if errors.Is(err, control.ErrNotRunning) {
			if code, handled := c.desktopRestoreOffline(ctx); handled {
				return code
			}
		}
		return c.localFailure("desktop proxy restore", err)
	default:
		return c.localFailure("desktop proxy", usageErr(helpUnknownMessage("desktop proxy", args[1])))
	}
}
