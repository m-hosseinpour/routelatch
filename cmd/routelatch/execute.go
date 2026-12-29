package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"routelatch/internal/autostart"
	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/platform"
	"routelatch/internal/proposals"
	"routelatch/internal/service"
	"routelatch/internal/store"
)

type cli struct {
	jsonOut    bool
	dataDir    string
	dataDirSet bool
	stdout     io.Writer
	stderr     io.Writer
	paths      store.Paths
	// confirmFn and interactive are test seams for the D70 prompt. Production
	// leaves them nil and uses huh on a real terminal.
	confirmFn   func(context.Context, string) bool
	interactive func() bool
	// inputFn is the test seam for textual prompts; production leaves it nil.
	inputFn func(context.Context, string, *string) error
}

func main() {
	code := Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}

// Execute parses global flags, dispatches one command and returns its documented
// exit status. It is exported inside package main so tests can run commands
// against an in-process management server.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	c := &cli{stdout: stdout, stderr: stderr}
	rest, err := c.parseGlobal(args)
	if err != nil {
		return c.localFailure("", err)
	}
	if len(rest) == 0 {
		c.usage()
		return int(contract.ExitUsage)
	}
	// -v and --version are top-level aliases of version (D54). They are only
	// recognized at the command position, so no other command's parser ever
	// receives them as one of its own flags.
	if rest[0] == "-v" || rest[0] == "--version" {
		if len(rest) != 1 {
			return c.localFailure("version", usageErr("version takes no arguments"))
		}
		return c.versionCommand()
	}
	// Short aliases are an input convenience only (D53/D54): rewrite them before
	// help resolution and dispatch so every help page, human line and JSON
	// envelope keeps the canonical name.
	rest = normalizeAliases(rest)
	// Explicit help must not need a service, socket or data directory, and
	// --help must never reach a command parser as an invalid flag.
	if path, ok := helpRequest(rest); ok {
		c.printHelp(path)
		return int(contract.ExitOK)
	}
	if rest[0] == "help" {
		return c.localFailure("help", usageErr("unknown command: "+strings.Join(rest[1:], " ")+"; run 'routelatch help' for the command list"))
	}
	// Version reporting must work without a service, socket or data directory.
	if rest[0] == "version" {
		if len(rest) != 1 {
			return c.localFailure("version", usageErr("version takes no arguments"))
		}
		return c.versionCommand()
	}
	// The privileged TUN service is a unit entrypoint, not a user command. It
	// owns no instance paths, and it must work without a login home directory.
	if rest[0] == "__tun-service" {
		return c.tunService(ctx, rest[1:])
	}
	// The privileged system-proxy helper is a unit entrypoint as well.
	if rest[0] == "__systemproxy-service" {
		return c.systemProxyService(ctx, rest[1:])
	}
	// The TUN helper installer is privileged CLI-only and never uses instance
	// paths or the management socket. Intercept it before ResolvePaths so sudo's
	// root home cannot choose a data directory (docs/contracts.md §10.3–§10.4).
	if rest[0] == "tun" && len(rest) > 1 && (rest[1] == "setup" || rest[1] == "uninstall") {
		return c.tunPrivileged(ctx, rest[1:])
	}
	// System package-manager setup is also privileged CLI-only and must run
	// without resolving the invoking user's instance (D62).
	if rest[0] == "env" && len(rest) > 2 && rest[1] == "system" && (rest[2] == "setup" || rest[2] == "uninstall") {
		return c.envSystem(ctx, rest[2:])
	}
	paths, err := store.ResolvePaths(c.dataDir)
	if err != nil {
		return c.localFailure(rest[0], err)
	}
	c.paths = paths
	return c.dispatch(ctx, rest)
}

// topLevelAliases maps a short command word to its canonical name (D54). Only
// the exact token at the command position is rewritten; a longer word that
// merely starts with an alias stays unknown.
var topLevelAliases = map[string]string{
	"st":   "status",
	"diag": "diagnose",
}

// commandAliases maps a noun's short subcommand to its canonical name (D53).
// The canonical name stays in help, human output and the JSON envelope; only
// the dispatch input is rewritten. A noun without the canonical subcommand gets
// no alias, so an unknown command still fails as before.
var commandAliases = map[string]map[string]string{
	"rules":     {"ls": "list", "rm": "remove"},
	"pool":      {"ls": "list", "rm": "remove"},
	"proposals": {"ls": "list"},
}

// normalizeAliases rewrites a short command or subcommand at the command
// position. It also accepts the help form, so 'help st' resolves to the status
// page and 'help rules ls' to the documented page; aliases have no help pages
// of their own.
func normalizeAliases(args []string) []string {
	if len(args) == 0 {
		return args
	}
	out := append([]string(nil), args...)
	if canonical, ok := topLevelAliases[out[0]]; ok {
		out[0] = canonical
	} else if out[0] == "help" && len(out) > 1 {
		if canonical, ok := topLevelAliases[out[1]]; ok {
			out[1] = canonical
		}
	}
	if len(out) < 2 {
		return out
	}
	offsets := []int{0}
	if out[0] == "help" {
		offsets = append(offsets, 1)
	}
	for _, offset := range offsets {
		if offset+1 >= len(out) {
			continue
		}
		aliases, ok := commandAliases[out[offset]]
		if !ok {
			continue
		}
		canonical, ok := aliases[out[offset+1]]
		if !ok {
			continue
		}
		out[offset+1] = canonical
		return out
	}
	return out
}

// parseGlobal removes --json and --data-dir from anywhere before a literal
// "--" so a per-command parser never sees them.
func (c *cli) parseGlobal(args []string) ([]string, error) {
	var rest []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		switch {
		case arg == "--json" || arg == "-json":
			c.jsonOut = true
		case arg == "--data-dir":
			if i+1 >= len(args) {
				return nil, usageErr("--data-dir needs a value")
			}
			c.dataDir = args[i+1]
			c.dataDirSet = true
			i++
		case strings.HasPrefix(arg, "--data-dir="):
			c.dataDir = strings.TrimPrefix(arg, "--data-dir=")
			c.dataDirSet = true
		default:
			rest = append(rest, arg)
		}
	}
	return rest, nil
}

func (c *cli) dispatch(ctx context.Context, args []string) int {
	cmd := args[0]
	rest := args[1:]
	switch cmd {
	case "help", "--help", "-h":
		c.printHelp("")
		return 0
	case "run":
		return c.run(ctx, rest)
	case "__app-supervisor":
		return c.appSupervisor(ctx)
	case "__app-tray":
		return c.appTray()
	case "menu":
		return c.menu(ctx)
	case "status":
		return c.call(ctx, control.Request{Op: control.OpStatus})
	case "tun":
		return c.tunCmd(ctx, rest)
	case "udp":
		return c.udpCmd(ctx, rest)
	case "dns":
		return c.dnsCmd(ctx, rest)
	case "mac":
		return c.macCmd(ctx, rest)
	case "mode":
		return c.mode(ctx, rest)
	case "rules":
		return c.rules(ctx, rest)
	case "bypass":
		return c.bypass(ctx, rest)
	case "pool":
		return c.pool(ctx, rest)
	case "import":
		return c.importCmd(ctx, rest)
	case "diagnose":
		return c.diagnose(ctx, rest)
	case "proposals":
		return c.proposals(ctx, rest)
	case "config":
		return c.config(ctx, rest)
	case "update":
		return c.updateCmd(ctx, rest)
	case "doctor":
		return c.doctor(ctx)
	case "autostart":
		return c.autostart(ctx, rest)
	case "service":
		return c.serviceCmd(ctx, rest)
	case "env":
		return c.env(ctx, rest)
	case "exec":
		return c.exec(ctx, rest)
	case "desktop":
		return c.desktop(ctx, rest)
	case "backup":
		return c.backup(ctx)
	case "restore":
		if len(rest) != 1 {
			return c.localFailure("restore", usageErr("restore needs one backup path"))
		}
		return c.restore(ctx, rest[0])
	default:
		return c.localFailure(cmd, usageErr("unknown command: "+cmd+"; run 'routelatch help' for the command list"))
	}
}

func (c *cli) client() *control.Client {
	return &control.Client{Path: c.paths.Socket}
}

// backup and restore fall back to the offline store when no service is
// running. The CLI then owns the single-writer lock for that call (§4.4).
func (c *cli) backup(ctx context.Context) int {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpBackup})
	if err == nil {
		return c.print(env)
	}
	if !errors.Is(err, control.ErrNotRunning) {
		return c.localFailure("backup", err)
	}
	st, lock, code := c.openOffline(ctx, "backup")
	if code != -1 {
		return code
	}
	defer lock.Release()
	ref, err := st.Backup(ctx)
	return c.print(control.EnvelopeFor("backup", map[string]any{"ref": ref}, err))
}

func (c *cli) restore(ctx context.Context, ref string) int {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpRestore, Ref: ref})
	if err == nil {
		return c.print(env)
	}
	if !errors.Is(err, control.ErrNotRunning) {
		return c.localFailure("restore", err)
	}
	st, lock, code := c.openOffline(ctx, "restore")
	if code != -1 {
		return code
	}
	defer lock.Release()
	_, backupState, ierr := st.InspectBackup(ref)
	if ierr != nil {
		return c.print(control.EnvelopeFor("restore", nil, ierr))
	}
	if rerr := proposals.ValidateRejections(backupState.RejectedProposals); rerr != nil {
		return c.print(control.EnvelopeFor("restore", nil, &contract.Failure{
			Kind: contract.StateCorrupt, Path: contract.PathLocal, Op: "store.restore",
			Message: "backup contains an invalid permanently rejected proposal; nothing was changed", Err: rerr,
		}))
	}
	orphanRejections := proposals.HasOrphanUnrouteRejections(&backupState)
	snap, err := st.RestorePath(ctx, ref)
	if err == nil && orphanRejections {
		pruned, perr := st.Mutate(ctx, func(state *contract.State) error {
			proposals.PruneUnrouteRejections(state)
			return nil
		})
		if perr != nil {
			err = perr
		} else {
			snap = pruned
		}
	}
	data := map[string]any{"mode": snap.State.Mode, "policy_version": snap.State.PolicyVersion, "closed": 0}
	if err == nil {
		data["notice"] = "state restored offline; managed NO_PROXY/desktop settings were not refreshed; run 'routelatch env on' or 'routelatch desktop proxy set' after starting the service if they are in use"
	}
	return c.print(control.EnvelopeFor("restore", data, err))
}

func (c *cli) desktopRestoreOffline(ctx context.Context) (int, bool) {
	st, lock, code := c.openOffline(ctx, "desktop proxy restore")
	if code != -1 || st == nil {
		return code, true
	}
	defer lock.Release()
	snap, err := st.Load(ctx)
	if err != nil {
		return c.print(control.EnvelopeFor("desktop proxy restore", nil, err)), true
	}
	if !snap.State.Desktop.Applied && len(snap.State.Desktop.Keys) == 0 {
		return c.print(control.EnvelopeFor("desktop proxy restore", control.DesktopData{Notice: "no desktop proxy setting was applied by RouteLatch"}, nil)), true
	}
	adapter := &platform.DesktopAdapter{Runner: platform.ExecRunner{}, Now: time.Now}
	result, err := adapter.Restore(ctx, snap.State.Desktop)
	if err != nil {
		return c.print(control.EnvelopeFor("desktop proxy restore", nil, err)), true
	}
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.Desktop = result.State
		return nil
	}); err != nil {
		return c.print(control.EnvelopeFor("desktop proxy restore", nil, err)), true
	}
	data := control.DesktopData{
		Environment: snap.State.Desktop.Environment, Supported: true,
		Applied: result.State.Applied, PreviousSet: len(result.State.Keys) > 0,
		Restored: result.Restored, UserModified: result.UserModified, Failed: result.Failed,
	}
	return c.print(control.EnvelopeFor("desktop proxy restore", data, nil)), true
}

// openOffline opens the store and takes the instance lock. code is -1 when the
// caller may use st; otherwise it is the already-printed exit status.
func (c *cli) openOffline(ctx context.Context, command string) (*store.Store, *store.Lock, int) {
	st, err := store.Open(store.Options{Paths: c.paths})
	if err != nil {
		return nil, nil, c.localFailure(command, err)
	}
	lock, err := st.Acquire(ctx)
	if err != nil {
		return nil, nil, c.localFailure(command, err)
	}
	return st, lock, -1
}

// doctor falls back to an offline check when no service is running. A corrupt
// state still produces the documented exit 10 instead of "not running", and
// the offline path never touches the network. Opening the store may rewrite
// legacy proposal residue (D21), so this command is not strictly read-only.
func (c *cli) doctor(ctx context.Context) int {
	env, err := c.client().Call(ctx, control.Request{Op: control.OpDoctor})
	if err == nil {
		return c.print(env)
	}
	if !errors.Is(err, control.ErrNotRunning) {
		return c.localFailure("doctor", err)
	}
	st, openErr := store.Open(store.Options{Paths: c.paths, AllowInsecure: true})
	if openErr != nil {
		return c.localFailure("doctor", openErr)
	}
	lock, lockErr := st.Acquire(ctx)
	if lockErr != nil {
		return c.localFailure("doctor", lockErr)
	}
	defer lock.Release()
	svc, svcErr := control.NewService(ctx, control.Options{
		Store: st, Paths: c.paths, LogOutput: io.Discard,
		TrayProbe: appTrayProbe, PIDFDProbe: appPIDFDProbe,
		MAC:           control.NewMACController(c.paths.StateDir),
		UpdateFactory: control.NewUpdateFactory(control.UpdateFactoryConfig{StateDir: c.paths.StateDir}),
	})
	if svcErr != nil {
		return c.localFailure("doctor", svcErr)
	}
	data, handleErr := svc.Handle(ctx, control.Request{Op: control.OpDoctor})
	return c.print(control.EnvelopeFor("doctor", data, handleErr))
}

// env keeps the bare launcher view byte-compatible and adds the managed
// system-wide environment subcommands (D49).
func (c *cli) env(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.call(ctx, control.Request{Op: control.OpEnv})
	}
	if args[0] == "system" {
		return c.envSystem(ctx, args[1:])
	}
	if args[0] == "socks" {
		return c.envSocks(ctx, args[1:])
	}
	if len(args) != 1 {
		return c.localFailure("env", usageErr("env takes no arguments, or one of status, on, off, auto, socks or system"))
	}
	switch args[0] {
	case "status":
		return c.call(ctx, control.Request{Op: control.OpEnvStatus})
	case "on", "off", "auto":
		return c.call(ctx, control.Request{Op: control.OpEnvSet, Mode: args[0]})
	default:
		return c.localFailure("env", usageErr("env takes status, on, off, auto, socks or system; run 'routelatch help env'"))
	}
}

// envSocks toggles the D66 ALL_PROXY rendering. It accepts the same unique
// prefix rule as the other enum values and sends the canonical on/off value.
func (c *cli) envSocks(ctx context.Context, args []string) int {
	if len(args) != 1 {
		return c.localFailure("env socks", usageErr("env socks needs on or off"))
	}
	value, err := resolvePrefixValue("env socks", args[0], socksValues)
	if err != nil {
		return c.localFailure("env socks", err)
	}
	return c.call(ctx, control.Request{Op: control.OpEnvSocks, SOCKS: value})
}

// call sends one request and prints either the JSON envelope or human output.
func (c *cli) call(ctx context.Context, req control.Request) int {
	env, err := c.client().Call(ctx, req)
	if err != nil {
		if errors.Is(err, control.ErrNotRunning) {
			return c.localFailure(control.CommandName(req.Op), &contract.Failure{
				Kind: contract.Stopped, Path: contract.PathLocal, Op: "cli",
				Message: "RouteLatch is not running (management socket is absent); start it with 'routelatch run'",
			})
		}
		return c.localFailure(control.CommandName(req.Op), err)
	}
	return c.print(env)
}

func (c *cli) print(env contract.Envelope) int {
	if c.jsonOut {
		env = redactJSONResolver(env)
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(env); err != nil {
			fmt.Fprintln(c.stderr, "error: cannot write JSON output")
			return int(contract.ExitError)
		}
	} else {
		c.human(env)
	}
	return int(control.ExitCodeForEnvelope(env))
}

// redactJSONResolver removes the explicit dns_resolver and
// dns_resolver_server_name from JSON config values for every command except
// `config get` (the documented D21 exception, docs/contracts.md §12.9.3).
// `config set` echoes the stored values, so without this layer even an
// unrelated key would disclose either explicit resolver setting.
func redactJSONResolver(env contract.Envelope) contract.Envelope {
	if env.Command == "config get" || env.Data == nil {
		return env
	}
	// Responses normally arrive as decoded maps, but offline or typed results
	// are normalized through JSON so the same redaction applies to both.
	raw, err := json.Marshal(env.Data)
	if err != nil {
		return env
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return env
	}
	values, ok := data["values"].(map[string]any)
	if !ok {
		return env
	}
	changed := false
	for _, key := range []string{"dns_resolver", "dns_resolver_server_name"} {
		if _, present := values[key]; present {
			delete(values, key)
			changed = true
		}
	}
	if !changed {
		return env
	}
	env.Data = data
	return env
}

func (c *cli) human(env contract.Envelope) {
	if !env.OK {
		if env.Error != nil {
			fmt.Fprintln(c.stderr, "error:", env.Error.Message)
			if len(env.Error.Detail) > 0 {
				if ref, ok := env.Error.Detail["source_id"]; ok {
					fmt.Fprintln(c.stderr, "source:", control.SanitizeTerminal(fmt.Sprint(ref)))
				}
				if reason, ok := env.Error.Detail["reason"]; ok &&
					(strings.HasPrefix(env.Command, "tun ") || strings.HasPrefix(env.Command, "mac ") || strings.HasPrefix(env.Command, "dns ")) {
					fmt.Fprintln(c.stderr, "reason:", control.SanitizeTerminal(fmt.Sprint(reason)))
				}
			}
		} else {
			fmt.Fprintln(c.stderr, "error: command failed")
		}
		return
	}
	// Offline commands (doctor, backup, restore) build their envelope in this
	// process, so Data is often a typed struct; service responses arrive as
	// the decoded map. Normalize once so every human printer reads one shape.
	if _, ok := env.Data.(map[string]any); !ok && env.Data != nil {
		if raw, err := json.Marshal(env.Data); err == nil {
			var body map[string]any
			if json.Unmarshal(raw, &body) == nil {
				env.Data = body
			}
		}
	}
	switch env.Command {
	case "status":
		if d, ok := env.Data.(map[string]any); ok {
			c.printStatus(d)
			return
		}
	case "mode":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "mode: %v (policy %v)\n", d["mode"], d["policy_version"])
			if closed, ok := d["closed"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "closed: %v live, %v pending; kept: %v; %vms\n",
					closed["count"], closed["pending"], d["kept"], d["duration_ms"])
			}
			return
		}
	case "tun status", "tun on", "tun off":
		if d, ok := env.Data.(map[string]any); ok {
			c.printTun(d)
			return
		}
	case "udp status":
		if d, ok := env.Data.(map[string]any); ok {
			c.printUDPStatus(d)
			return
		}
	case "dns status", "dns on", "dns off":
		if d, ok := env.Data.(map[string]any); ok {
			c.printDNSStatus(d)
			return
		}
	case "mac status":
		if d, ok := env.Data.(map[string]any); ok {
			c.printMACStatus(d)
			return
		}
	case "mac apply", "mac revert":
		if d, ok := env.Data.(map[string]any); ok {
			c.printMACResult(d)
			return
		}
	case "mac reset":
		if d, ok := env.Data.(map[string]any); ok {
			c.printMACDiscarded(d)
			return
		}
	case "udp mode":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "udp mode: %v\n", d["udp_mode"])
			if closed, ok := d["closed"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "closed: %v live, %v pending\n", closed["count"], closed["pending"])
			}
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "udp failover":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "udp failover: %v\n", d["udp_failover"])
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "tun setup":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "TUN helper installed for uid %v (changed: %v)\n", d["allowed_uid"], yesNo(d["changed"]))
			fmt.Fprintf(c.stdout, "unit: %v\nsocket: %v\nconfig: %v\nbinary: %v\ntmpfiles: %v\n",
				d["unit"], d["socket_unit"], d["config"], d["binary"], d["tmpfiles"])
			return
		}
	case "tun uninstall":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "TUN helper removed (changed: %v)\n", yesNo(d["changed"]))
			if removed, ok := d["removed"].([]any); ok {
				for _, item := range removed {
					fmt.Fprintf(c.stdout, "removed: %v\n", item)
				}
			}
			return
		}
	case "rules list":
		if d, ok := env.Data.(map[string]any); ok {
			if rules, ok := d["rules"].([]any); ok {
				if len(rules) == 0 {
					fmt.Fprintln(c.stdout, "no approved destinations")
					return
				}
				rows := make([][]string, 0, len(rules))
				for _, item := range rules {
					if r, ok := item.(map[string]any); ok {
						note, _ := r["note"].(string)
						rows = append(rows, []string{fmt.Sprint(r["id"]), fmt.Sprint(r["kind"]), fmt.Sprint(ruleOperandFromJSON(r)), note})
					}
				}
				c.humanTable([]string{"ID", "KIND", "OPERAND", "NOTE"}, rows)
			}
			return
		}
	case "rules add":
		if d, ok := env.Data.(map[string]any); ok {
			if r, ok := d["rule"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "approved %v (%v)\n", ruleOperandFromJSON(r), r["id"])
			}
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "rules set-kind":
		if d, ok := env.Data.(map[string]any); ok {
			if r, ok := d["rule"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "rule %v is now %v (%v); closed %v connection(s)\n",
					r["id"], r["kind"], ruleOperandFromJSON(r), d["closed"])
			}
			return
		}
	case "bypass list":
		if d, ok := env.Data.(map[string]any); ok {
			if entries, ok := d["bypass"].([]any); ok {
				if len(entries) == 0 {
					fmt.Fprintln(c.stdout, "no direct bypass entries")
					return
				}
				rows := make([][]string, 0, len(entries))
				for _, item := range entries {
					if r, ok := item.(map[string]any); ok {
						note, _ := r["note"].(string)
						rows = append(rows, []string{fmt.Sprint(r["id"]), fmt.Sprint(r["kind"]), fmt.Sprint(ruleOperandFromJSON(r)), note})
					}
				}
				c.humanTable([]string{"ID", "KIND", "OPERAND", "NOTE"}, rows)
			}
			return
		}
	case "bypass add":
		if d, ok := env.Data.(map[string]any); ok {
			if r, ok := d["bypass"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "bypass %v (%v)\n", ruleOperandFromJSON(r), r["id"])
			}
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "bypass remove":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "removed %v; closed %v connection(s)\n", firstNonEmpty(d["removed"]), d["closed"])
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "rules remove", "pool remove":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "removed %v; closed %v connection(s)\n", firstNonEmpty(d["removed"]), d["closed"])
			return
		}
	case "pool list":
		if d, ok := env.Data.(map[string]any); ok {
			records, _ := d["records"].([]any)
			if len(records) == 0 {
				fmt.Fprintln(c.stdout, "pool is empty; run 'pool refresh --all' or 'pool add <link>'")
			} else {
				rows := make([][]string, 0, len(records))
				for _, item := range records {
					if r, ok := item.(map[string]any); ok {
						status := fmt.Sprint(r["status"])
						if reason, _ := r["status_reason"].(string); reason != "" {
							status += " (" + reason + ")"
						}
						delay := "—"
						if ms := poolDelayMS(r); ms > 0 {
							delay = fmt.Sprintf("%d ms", ms)
						}
						rows = append(rows, []string{
							fmt.Sprint(r["id"]), status, delay, fmt.Sprint(r["protocol"]),
							poolEndpoint(r),
							fmt.Sprint(r["transport"]), fmt.Sprint(r["security"]),
							fmt.Sprint(r["udp_capability"]),
							fmt.Sprint(r["display_name"]),
						})
					}
				}
				c.humanTable([]string{"ID", "STATUS", "TCPING", "PROTOCOL", "EXIT", "TRANSPORT", "SECURITY", "UDP", "NAME"}, rows)
			}
			if counts, ok := d["counts"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "total %v, usable %v, healthy %v, cooling %v\n", counts["total"], counts["usable"], counts["healthy"], counts["cooling"])
			}
			if d["truncated"] == true {
				fmt.Fprintln(c.stdout, "truncated; use --limit/--offset for the next page")
			}
			return
		}
	case "pool refresh":
		if d, ok := env.Data.(map[string]any); ok {
			if sources, ok := d["sources"].([]any); ok {
				for _, item := range sources {
					if s, ok := item.(map[string]any); ok {
						fmt.Fprintf(c.stdout, "%v ok=%v records=%v %v\n", s["id"], s["ok"], s["records"], s["error"])
					}
				}
			}
			return
		}
	case "pool sources":
		if d, ok := env.Data.(map[string]any); ok {
			sources, _ := d["sources"].([]any)
			if len(sources) == 0 {
				fmt.Fprintln(c.stdout, "no import sources; run 'pool add' or 'import'")
				return
			}
			rows := make([][]string, 0, len(sources))
			for _, item := range sources {
				if s, ok := item.(map[string]any); ok {
					lastError, _ := s["error"].(string)
					rows = append(rows, []string{
						fmt.Sprint(s["id"]), fmt.Sprint(s["kind"]), fmt.Sprint(s["label"]),
						fmt.Sprint(s["ok"]), fmt.Sprint(s["records"]), lastError,
					})
				}
			}
			c.humanTable([]string{"ID", "KIND", "LABEL", "OK", "RECORDS", "LAST ERROR"}, rows)
			return
		}
	case "pool repoint":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "repointed source %v (%v); %v record(s) kept\n", d["source_id"], d["kind"], d["records"])
			fmt.Fprintf(c.stdout, "run 'pool refresh --source %v' to load the new file\n", d["source_id"])
			return
		}
	case "pool remove-source":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "removed source %v; removed %v record(s); closed %v connection(s)\n",
				d["removed"], d["records_removed"], d["closed"])
			return
		}
	case "pool real-delay":
		if d, ok := env.Data.(map[string]any); ok {
			results, _ := d["results"].([]any)
			if _, scan := d["total"]; scan {
				canceled := 0
				for _, item := range results {
					if r, ok := item.(map[string]any); ok {
						if r["outcome"] == string(contract.OutcomeCanceled) {
							canceled++
						}
						fmt.Fprintf(c.stdout, "%v  %v  %v  %vms  %v bytes\n", r["exit"], r["kind"], r["outcome"], r["duration_ms"], r["bytes_down"])
					}
				}
				tested, skipped, total := countValue(d["tested"]), countValue(d["skipped"]), countValue(d["total"])
				switch {
				case skipped > 0 && canceled > 0:
					fmt.Fprintf(c.stdout, "Real delay finished (%d of %d exits; %d unverified: no egress target; %d probes canceled)\n", tested, total, skipped, canceled)
				case skipped > 0:
					fmt.Fprintf(c.stdout, "Real delay finished (%d of %d exits; %d unverified: no egress target)\n", tested, total, skipped)
				case canceled > 0:
					fmt.Fprintf(c.stdout, "Real delay finished (%d of %d exits; %d probes canceled)\n", tested, total, canceled)
				default:
					fmt.Fprintf(c.stdout, "Real delay finished (%d exits)\n", tested)
				}
				if truncated, _ := d["truncated"].(bool); truncated {
					fmt.Fprintln(c.stderr, "pool real-delay stopped early; some probes were canceled or timed out")
				}
				return
			}
			for _, item := range results {
				if r, ok := item.(map[string]any); ok {
					fmt.Fprintf(c.stdout, "%v  %v  %v  %vms  %v bytes\n", r["exit"], r["kind"], r["outcome"], r["duration_ms"], r["bytes_down"])
				}
			}
			if truncated, _ := d["truncated"].(bool); truncated {
				fmt.Fprintln(c.stderr, "pool real-delay stopped early; some probes were canceled or timed out")
			}
			return
		}
	case "pool tcping":
		if d, ok := env.Data.(map[string]any); ok {
			if results, ok := d["results"].([]any); ok {
				for _, item := range results {
					if r, ok := item.(map[string]any); ok {
						fmt.Fprintf(c.stdout, "%v  %v  %v  %vms  %v bytes\n", r["exit"], r["kind"], r["outcome"], r["duration_ms"], r["bytes_down"])
					}
				}
			}
			if truncated, _ := d["truncated"].(bool); truncated {
				fmt.Fprintln(c.stderr, "pool tcping stopped early; some probes were canceled or timed out")
			}
			return
		}
	case "pool add", "import":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "source %v: %v valid, %v invalid, %v unsupported\n", d["source_id"], nested(d, "records", "valid"), nested(d, "records", "invalid"), nested(d, "records", "unsupported"))
			if notices, ok := d["notices"].([]any); ok {
				for _, n := range notices {
					fmt.Fprintln(c.stderr, n)
				}
			}
			return
		}
	case "pool select":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "selected: %v (policy %v)\n", firstNonEmpty(d["selected"]), d["policy_version"])
			return
		}
	case "pool rerank":
		if d, ok := env.Data.(map[string]any); ok {
			before, _ := d["selected_before"].(string)
			after, _ := d["selected_after"].(string)
			fmt.Fprintf(c.stdout, "selected before: %v\nselected after: %v\n", displayExit(before), displayExit(after))
			if before == after && before != "" {
				fmt.Fprintln(c.stdout, "selection unchanged")
			}
			if skipped, ok := d["skipped"].([]any); ok {
				pinned := false
				for _, item := range skipped {
					if s, ok := item.(map[string]any); ok {
						if s["reason"] == "pinned" {
							pinned = true
						}
						fmt.Fprintf(c.stdout, "skipped: %v (%v)\n", s["exit"], s["reason"])
					}
				}
				if pinned {
					fmt.Fprintln(c.stdout, "selection is pinned; the manual selection is unchanged")
				}
				if len(skipped) == 0 {
					fmt.Fprintln(c.stdout, "skipped: none")
				}
			}
			fmt.Fprintf(c.stdout, "policy version: %v\n", d["policy_version"])
			return
		}
	case "diagnose":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "diagnose %v (%v)\n", destinationText(d["destination"]), d["kind"])
			if attempts, ok := d["attempts"].([]any); ok {
				for _, item := range attempts {
					if a, ok := item.(map[string]any); ok {
						fmt.Fprintf(c.stdout, "  %v: %v", a["kind"], a["outcome"])
						if status, ok := a["http_status"]; ok && status != nil {
							fmt.Fprintf(c.stdout, " HTTP %v", status)
						}
						fmt.Fprintf(c.stdout, " %vms\n", a["duration_ms"])
					}
				}
			}
			fmt.Fprintf(c.stdout, "eligible: %v", d["eligible"])
			if reason, ok := d["reason"].(string); ok && reason != "" {
				fmt.Fprintf(c.stdout, "  reason: %v", reason)
			}
			if id, ok := d["proposal_id"].(string); ok && id != "" {
				fmt.Fprintf(c.stdout, "  proposal: %v", id)
			}
			fmt.Fprintln(c.stdout)
			return
		}
	case "proposals list":
		if d, ok := env.Data.(map[string]any); ok {
			list, _ := d["proposals"].([]any)
			if len(list) == 0 {
				fmt.Fprintln(c.stdout, "no proposals")
			} else {
				rows := make([][]string, 0, len(list))
				for _, item := range list {
					if p, ok := item.(map[string]any); ok {
						rows = append(rows, []string{
							fmt.Sprint(p["id"]), fmt.Sprint(p["kind"]),
							proposalDestinationLabel(p), fmt.Sprint(p["status"]), fmt.Sprint(p["expires_at"]),
						})
					}
				}
				c.humanTable([]string{"ID", "KIND", "DESTINATION", "STATUS", "EXPIRES"}, rows)
			}
			if rejected, ok := d["rejected_permanently"].([]any); ok && len(rejected) > 0 {
				fmt.Fprintln(c.stdout, "permanently rejected:")
				rows := make([][]string, 0, len(rejected))
				for _, item := range rejected {
					if p, ok := item.(map[string]any); ok {
						rows = append(rows, []string{
							fmt.Sprint(p["id"]), fmt.Sprint(p["kind"]),
							proposalDestinationLabel(p), fmt.Sprint(p["rejected_at"]),
						})
					}
				}
				c.humanTable([]string{"ID", "KIND", "DESTINATION", "REJECTED"}, rows)
			}
			return
		}
	case "proposals accept":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "accepted proposal; rule %v\n", d["rule_id"])
			return
		}
	case "proposals reject":
		if d, ok := env.Data.(map[string]any); ok {
			if d["status"] == string(contract.ProposalRejectedPermanently) {
				fmt.Fprintln(c.stdout, "proposal rejected permanently")
			} else {
				fmt.Fprintln(c.stdout, "proposal rejected")
			}
			return
		}
	case "proposals un-reject":
		if _, ok := env.Data.(map[string]any); ok {
			fmt.Fprintln(c.stdout, "permanent rejection cleared; the destination or rule can be suggested again")
			return
		}
	case "config get", "config set":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "path: %v\n", d["path"])
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			if values, ok := d["values"].(map[string]any); ok {
				for _, key := range []string{"http_listen", "socks_listen", "log_level", "udp_mode"} {
					fmt.Fprintf(c.stdout, "%v: %v\n", key, values[key])
				}
				if updates, ok := values["updates"].(map[string]any); ok {
					check := updates["check"]
					if check == nil {
						check = true
					}
					fmt.Fprintf(c.stdout, "updates.check: %v\n", yesNo(check))
					fmt.Fprintf(c.stdout, "updates.auto_install: %v\n", yesNo(updates["auto_install"]))
				}
				fmt.Fprintf(c.stdout, "privacy.tls_fragment: %v\n", yesNo(values["privacy_tls_fragment"]))
				if v, ok := values["dns_via_pool"]; ok {
					fmt.Fprintf(c.stdout, "dns_via_pool: %v\n", yesNo(v))
				}
				// config get is the only command that displays the user-supplied
				// resolver URL or server-name override (D21 config exception,
				// docs/contracts.md §12.9.3).
				if env.Command == "config get" {
					if resolver, _ := values["dns_resolver"].(string); resolver != "" {
						fmt.Fprintf(c.stdout, "dns_resolver: %v\n", control.SanitizeTerminal(resolver))
					}
					if serverName, _ := values["dns_resolver_server_name"].(string); serverName != "" {
						fmt.Fprintf(c.stdout, "dns_resolver_server_name: %v\n", control.SanitizeTerminal(serverName))
					}
				}
			}
			return
		}
	case "config path":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "config: %v\nstate: %v\nsocket: %v\n", d["config"], d["state"], d["socket"])
			if logPath, ok := d["log"].(string); ok && logPath != "" {
				fmt.Fprintf(c.stdout, "log: %v\n", logPath)
			} else {
				fmt.Fprintln(c.stdout, "log: unknown (the running service does not report the log path; restart it after upgrading)")
			}
			return
		}
	case "update status", "update check":
		if d, ok := env.Data.(map[string]any); ok {
			c.printUpdateStatus(d)
			return
		}
	case "update install":
		if d, ok := env.Data.(map[string]any); ok {
			installed, _ := d["installed"].(bool)
			if installed {
				fmt.Fprintf(c.stdout, "installed %v %v at %v\n", d["engine"], d["version"], d["path"])
				if notice, _ := d["notice"].(string); notice != "" {
					fmt.Fprintln(c.stderr, notice)
				}
			} else {
				fmt.Fprintf(c.stdout, "%v: %v\n", d["engine"], firstNonEmpty(d["notice"]))
			}
			return
		}
	case "doctor":
		if d, ok := env.Data.(map[string]any); ok {
			if checks, ok := d["checks"].([]any); ok {
				for _, item := range checks {
					if ch, ok := item.(map[string]any); ok {
						fmt.Fprintf(c.stdout, "[%v] %v: %v", ch["status"], ch["name"], ch["detail"])
						if fix, _ := ch["fix"].(string); fix != "" {
							fmt.Fprintf(c.stdout, "  (%v)", fix)
						}
						fmt.Fprintln(c.stdout)
					}
				}
			}
			return
		}
	case "env":
		if d, ok := env.Data.(map[string]any); ok {
			for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY"} {
				fmt.Fprintf(c.stdout, "%v=%v\n", key, d[key])
			}
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "env status", "env set", "env socks":
		if d, ok := env.Data.(map[string]any); ok {
			c.printEnvState(d)
			return
		}
	case "env system setup":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "System package-manager proxy helper installed for uid %v (changed: %v)\n", d["allowed_uid"], yesNo(d["changed"]))
			fmt.Fprintf(c.stdout, "unit: %v\nsocket: %v\nconfig: %v\nbinary: %v\ntmpfiles: %v\n",
				d["unit"], d["socket_unit"], d["config"], d["binary"], d["tmpfiles"])
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, "notice:", control.SanitizeTerminal(notice))
			}
			return
		}
	case "env system uninstall":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "System package-manager proxy helper removed (changed: %v)\n", yesNo(d["changed"]))
			if removed, ok := d["removed"].([]any); ok {
				for _, item := range removed {
					fmt.Fprintf(c.stdout, "removed: %v\n", item)
				}
			}
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, "notice:", control.SanitizeTerminal(notice))
			}
			return
		}
	case "backup":
		if d, ok := env.Data.(map[string]any); ok {
			if ref, ok := d["ref"].(map[string]any); ok {
				fmt.Fprintf(c.stdout, "backup: %v (%v)\n", ref["path"], ref["checksum"])
			}
			return
		}
	case "restore":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "restored mode %v at policy %v; closed %v connection(s)\n", d["mode"], d["policy_version"], d["closed"])
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stderr, notice)
			}
			return
		}
	case "desktop proxy status":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "environment: %v supported: %v applied: %v previous recorded: %v\n",
				d["environment"], d["supported"], d["applied"], d["previous_set"])
			if conflicts, ok := d["conflict"].([]any); ok && len(conflicts) > 0 {
				fmt.Fprintf(c.stdout, "conflict: changed outside RouteLatch: %v\n", conflicts)
			}
			if notice, ok := d["notice"].(string); ok && notice != "" {
				fmt.Fprintln(c.stdout, "notice:", notice)
			}
			return
		}
	case "desktop proxy set":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "desktop proxy applied for %v\n", d["environment"])
			return
		}
	case "desktop proxy restore":
		if d, ok := env.Data.(map[string]any); ok {
			if notice, _ := d["notice"].(string); notice != "" {
				fmt.Fprintln(c.stdout, notice)
				return
			}
			modified := "none"
			if keys, ok := d["user_modified"].([]any); ok && len(keys) > 0 {
				modified = fmt.Sprint(keys)
			}
			fmt.Fprintf(c.stdout, "desktop proxy restored; modified by user: %v\n", modified)
			if failed, ok := d["failed"].([]any); ok && len(failed) > 0 {
				fmt.Fprintf(c.stdout, "failed to restore: %v\n", failed)
			}
			return
		}
	case "desktop entry install", "desktop entry status", "desktop entry remove":
		if d, ok := env.Data.(map[string]any); ok {
			fmt.Fprintf(c.stdout, "desktop entry: %v\n", control.SanitizeTerminal(fmt.Sprint(d["path"])))
			fmt.Fprintf(c.stdout, "present: %v\nmanaged: %v\nexec: %v\n",
				yesNo(d["present"]), yesNo(d["managed"]), control.SanitizeTerminal(fmt.Sprint(d["exec"])))
			return
		}
	case "autostart status", "autostart enable", "autostart disable":
		if d, ok := env.Data.(map[string]any); ok {
			switch env.Command {
			case "autostart enable":
				fmt.Fprintf(c.stdout, "autostart entry enabled: %v\n", d["path"])
			case "autostart disable":
				fmt.Fprintf(c.stdout, "autostart entry disabled: %v\n", d["path"])
			default:
				fmt.Fprintf(c.stdout, "autostart entry: %v\n", d["path"])
			}
			fmt.Fprintf(c.stdout, "enabled: %v\nmanaged: %v\n", yesNo(d["enabled"]), yesNo(d["managed"]))
			fmt.Fprintf(c.stdout, "tray available: %v\npidfd available: %v\n",
				yesNo(d["tray_available"]), yesNo(d["pidfd_available"]))
			if d["conflict"] == autostart.ConflictService {
				fmt.Fprintln(c.stderr, "warning: a managed RouteLatch service unit exists; disable one of autostart and the service")
			}
			return
		}
	case "service install", "service uninstall", "service status":
		if d, ok := env.Data.(map[string]any); ok {
			switch env.Command {
			case "service install":
				fmt.Fprintf(c.stdout, "service installed: %v\n", d["unit"])
			case "service uninstall":
				fmt.Fprintf(c.stdout, "service uninstalled: %v\n", d["unit"])
			default:
				fmt.Fprintf(c.stdout, "service unit: %v\n", d["unit"])
			}
			fmt.Fprintf(c.stdout, "enabled: %v\nactive: %v\nmanaged: %v\n",
				yesNo(d["enabled"]), yesNo(d["active"]), yesNo(d["managed"]))
			fmt.Fprintf(c.stdout, "linger: %v\n", d["linger"])
			if d["conflict"] == service.ConflictAutostart {
				fmt.Fprintln(c.stderr, "warning: a managed autostart entry exists; disable one of autostart and the service")
			}
			return
		}
	}
	// Fallback: print the data as indented JSON on stdout.
	raw, _ := json.MarshalIndent(env.Data, "", "  ")
	fmt.Fprintln(c.stdout, string(raw))
}

// printEnvState renders the managed proxy environment view. The mode line is
// explicit about "follows desktop" so an auto default is not mistaken for an
// explicit on.
func (c *cli) printEnvState(d map[string]any) {
	fmt.Fprintf(c.stdout, "env mode: %v (follows desktop: %v)\n", d["mode"], yesNo(d["follow_desktop"]))
	applied := fmt.Sprintf("applied: %v", yesNo(d["applied"]))
	if at, _ := d["applied_at"].(string); at != "" {
		applied += " at " + control.SanitizeTerminal(at)
	}
	fmt.Fprintln(c.stdout, applied)
	fmt.Fprintf(c.stdout, "desktop proxy applied: %v\n", yesNo(d["desktop_applied"]))
	fmt.Fprintf(c.stdout, "socks5 ALL_PROXY: %v\n", yesNo(d["socks"]))
	if system, ok := d["system"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "system package managers: installed=%v applied=%v\n",
			yesNo(system["installed"]), yesNo(system["applied"]))
		if files, ok := system["files"].([]any); ok {
			for _, item := range files {
				file, ok := item.(map[string]any)
				if !ok {
					continue
				}
				fmt.Fprintf(c.stdout, "system file: %v (%v) present=%v managed=%v drifted=%v\n",
					control.SanitizeTerminal(fmt.Sprint(file["path"])), control.SanitizeTerminal(fmt.Sprint(file["scope"])),
					file["present"], file["managed"], file["drifted"])
			}
		}
		if notice, _ := system["notice"].(string); notice != "" {
			fmt.Fprintln(c.stderr, "system notice:", control.SanitizeTerminal(notice))
		}
	}
	if files, ok := d["files"].([]any); ok {
		for _, item := range files {
			file, ok := item.(map[string]any)
			if !ok {
				continue
			}
			fmt.Fprintf(c.stdout, "file: %v (%v) present=%v managed=%v drifted=%v\n",
				control.SanitizeTerminal(fmt.Sprint(file["path"])), control.SanitizeTerminal(fmt.Sprint(file["scope"])),
				file["present"], file["managed"], file["drifted"])
		}
	}
	if keys, ok := d["keys"].([]any); ok {
		names := make([]string, 0, len(keys))
		for _, key := range keys {
			names = append(names, control.SanitizeTerminal(fmt.Sprint(key)))
		}
		fmt.Fprintln(c.stdout, "keys:", strings.Join(names, ", "))
	}
	if notice, _ := d["notice"].(string); notice != "" {
		fmt.Fprintln(c.stderr, "notice:", control.SanitizeTerminal(notice))
	}
}

func (c *cli) printUpdateStatus(d map[string]any) {
	fmt.Fprintf(c.stdout, "automatic checks: %v, auto-install: %v, checking: %v\n",
		yesNo(d["enabled"]), yesNo(d["auto_install"]), yesNo(d["checking"]))
	if checked, _ := d["checked_at"].(string); checked != "" {
		fmt.Fprintf(c.stdout, "last check: %v\n", control.SanitizeTerminal(checked))
	} else {
		fmt.Fprintln(c.stdout, "last check: never")
	}
	engines, _ := d["engines"].([]any)
	for _, item := range engines {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		current := "-"
		if value, _ := row["current"].(string); value != "" {
			current = control.SanitizeTerminal(value)
		}
		latest := "-"
		if value, _ := row["latest"].(string); value != "" {
			latest = control.SanitizeTerminal(value)
		}
		line := fmt.Sprintf("%v: current %v, latest %v", row["engine"], current, latest)
		if row["update_available"] == true {
			line += " (update available"
			if kind, _ := row["kind"].(string); kind != "" && kind != "none" {
				line += ", " + control.SanitizeTerminal(kind)
			}
			line += ")"
		}
		if row["installed"] != true {
			line += " [not installed]"
		}
		fmt.Fprintln(c.stdout, line)
		if path, _ := row["path"].(string); path != "" {
			fmt.Fprintf(c.stdout, "  path: %v\n", control.SanitizeTerminal(path))
		}
		if reason, _ := row["reason"].(string); reason != "" {
			fmt.Fprintf(c.stdout, "  reason: %v\n", control.SanitizeTerminal(reason))
		}
		if row["confirmation_required"] == true {
			fmt.Fprintln(c.stdout, "  confirmation required before an automatic install")
		}
		if errText, _ := row["error"].(string); errText != "" {
			fmt.Fprintf(c.stderr, "warning: %v: %v\n", row["engine"], control.SanitizeTerminal(errText))
		}
	}
}

func (c *cli) printStatus(d map[string]any) {
	fmt.Fprintf(c.stdout, "mode: %v (policy %v)\n", d["mode"], d["policy_version"])
	// An older running service does not send selected_exit. Absence must not be
	// printed as "auto": that service may hold a manual pin, and claiming
	// automatic ranking is exactly the misreading this line exists to prevent.
	selected, present := d["selected_exit"].(string)
	switch {
	case !present:
		selected = "unknown (the running service does not report selected_exit; restart it after upgrading)"
	case selected == "":
		selected = "auto"
	default:
		selected = control.SanitizeTerminal(selected)
	}
	fmt.Fprintf(c.stdout, "exit: %s\n", selected)
	switch {
	case d["ready"] == true:
		fmt.Fprintln(c.stdout, "ready: yes")
	case d["ready"] == false:
		fmt.Fprintln(c.stdout, "ready: no")
	}
	if l, ok := d["listeners"].(map[string]any); ok {
		suffix := ""
		if open, present := d["listeners_open"].(bool); present && !open {
			suffix = " (closed)"
		}
		fmt.Fprintf(c.stdout, "listeners: http %v, socks %v%s\n", l["http"], l["socks"], suffix)
	}
	if p, ok := d["pool"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "pool: %v total, %v usable, %v healthy, %v cooling\n", p["total"], p["usable"], p["healthy"], p["cooling"])
		if alert, ok := p["alert"].(map[string]any); ok && alert["active"] == true {
			reason := "no usable exit"
			if alert["reason"] == string(contract.PoolAlertNoHealthy) {
				reason = "no healthy exit"
			}
			retry := "retrying"
			if alert["retrying"] != true {
				retry = "nothing to check"
			}
			fmt.Fprintf(c.stdout, "pool alert: %s (%s)\n", reason, retry)
		}
	}
	if cn, ok := d["connections"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "connections: %v open, %v dialing\n", cn["open"], cn["dialing"])
	}
	if diag, ok := d["diagnostics"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "diagnostics: enabled=%v queued=%v\n", diag["enabled"], diag["queued"])
	}
	if tun, ok := d["tun"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "tun: %v (udp %v, mode %v)\n",
			tun["state"], tun["udp"], tun["udp_mode"])
	}
	if dn, ok := d["dns"].(map[string]any); ok {
		line := fmt.Sprintf("dns: %s (desired: %s, state: %s, resolver: %s)",
			control.SanitizeTerminal(fmt.Sprint(dn["actual"])),
			control.SanitizeTerminal(fmt.Sprint(dn["desired"])),
			control.SanitizeTerminal(fmt.Sprint(dn["state"])),
			control.SanitizeTerminal(fmt.Sprint(dn["resolver"])))
		if reason, _ := dn["last_error"].(string); reason != "" {
			line += ", last error: " + control.SanitizeTerminal(reason)
		}
		fmt.Fprintln(c.stdout, line)
	}
	// The engine object is additive; an older service does not send it, so an
	// absent key prints nothing instead of inventing a mode.
	if eng, ok := d["engine"].(map[string]any); ok {
		line := fmt.Sprintf("engine: %v (available %v",
			control.SanitizeTerminal(fmt.Sprint(eng["mode"])), yesNo(eng["available"]))
		if version, _ := eng["version"].(string); version != "" {
			line += ", version " + control.SanitizeTerminal(version)
		}
		fmt.Fprintln(c.stdout, line+")")
		if reason, _ := eng["reason"].(string); reason != "" {
			fmt.Fprintf(c.stdout, "engine reason: %s\n", control.SanitizeTerminal(reason))
		}
	}
	if warnings, ok := d["warnings"].([]any); ok {
		for _, w := range warnings {
			fmt.Fprintln(c.stderr, "warning:", w)
		}
	}
}

func (c *cli) printTun(d map[string]any) {
	// `tun status` returns {tun, warnings, udp_counters}; `tun on/off` still
	// return the flat tun object. Accept both so neither shape is misread.
	counters, _ := d["udp_counters"].(map[string]any)
	warnings, _ := d["warnings"].([]any)
	if inner, ok := d["tun"].(map[string]any); ok {
		d = inner
	}
	fmt.Fprintf(c.stdout, "tun: %v (desired: %v, helper: %v)\n",
		control.SanitizeTerminal(fmt.Sprint(d["state"])), yesNo(d["desired"]),
		control.SanitizeTerminal(fmt.Sprint(d["helper"])))
	if iface, _ := d["interface"].(string); iface != "" {
		fmt.Fprintf(c.stdout, "interface: %v\n", control.SanitizeTerminal(iface))
	}
	fmt.Fprintf(c.stdout, "dns: %v, udp: %v, ipv6: %v\n", d["dns"], d["udp"], yesNo(d["ipv6"]))
	if mode, ok := d["udp_mode"]; ok {
		fmt.Fprintf(c.stdout, "udp mode: %v (desired %v, state %v, applied %v)\n",
			mode, d["udp_desired"], d["udp_state"], d["udp_applied_route"])
	}
	if last, ok := d["udp_last"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "udp last: %v since %v (%v switch(es))\n",
			last["route"], last["since"], last["switches"])
	}
	if down, ok := d["engine_down"].(map[string]any); ok {
		if until, present := down["until"]; present && until != "" {
			fmt.Fprintf(c.stdout, "engine down: %v since %v until %v (%v episode(s))\n",
				down["route"], down["since"], until, down["count"])
		} else {
			fmt.Fprintf(c.stdout, "engine down: %v since %v (active, %v episode(s))\n",
				down["route"], down["since"], down["count"])
		}
	}
	if counters != nil {
		fmt.Fprintf(c.stdout, "udp counters: blocked_engine_down=%v flushed_flows=%v\n",
			counterText(counters["blocked_engine_down"]), counterText(counters["flushed_flows"]))
	}
	if since, _ := d["since"].(string); since != "" {
		fmt.Fprintf(c.stdout, "since: %v\n", control.SanitizeTerminal(since))
	}
	if last, _ := d["last_error"].(string); last != "" {
		fmt.Fprintf(c.stdout, "last error: %v\n", control.SanitizeTerminal(last))
	}
	if detail, _ := d["detail"].(string); detail != "" {
		fmt.Fprintf(c.stdout, "detail: %v\n", control.SanitizeTerminal(detail))
	}
	for _, w := range warnings {
		fmt.Fprintln(c.stderr, "warning:", w)
	}
}

// printDNSStatus prints the dedicated `dns status`/`dns on`/`dns off` view:
// the authoritative {dns, warnings} payload, without the resolver URL, query,
// destination or exit. Warnings come only from the top-level warnings field.
func (c *cli) printDNSStatus(d map[string]any) {
	outer := d
	if inner, ok := outer["dns"].(map[string]any); ok {
		d = inner
	}
	line := fmt.Sprintf("dns: %s (desired: %s, state: %s, resolver: %s)",
		control.SanitizeTerminal(fmt.Sprint(d["actual"])),
		control.SanitizeTerminal(fmt.Sprint(d["desired"])),
		control.SanitizeTerminal(fmt.Sprint(d["state"])),
		control.SanitizeTerminal(fmt.Sprint(d["resolver"])))
	if since, _ := d["since"].(string); since != "" {
		line += ", since: " + control.SanitizeTerminal(since)
	}
	if reason, _ := d["last_error"].(string); reason != "" {
		line += ", last error: " + control.SanitizeTerminal(reason)
	}
	fmt.Fprintln(c.stdout, line)
	if warnings, ok := outer["warnings"].([]any); ok {
		for _, w := range warnings {
			fmt.Fprintln(c.stderr, "warning:", control.SanitizeTerminal(fmt.Sprint(w)))
		}
	}
	if notice, _ := outer["notice"].(string); notice != "" {
		fmt.Fprintln(c.stderr, control.SanitizeTerminal(notice))
	}
}

// counterText keeps an unavailable owner distinct from a real zero: a null
// counter prints as "unknown", not 0 (docs/contracts.md §11.2).
func counterText(v any) any {
	if v == nil {
		return "unknown"
	}
	return v
}

// printUDPStatus prints the dedicated `udp status` view. Without confirmed TUN
// coverage the route fields are absent; the state line explains why instead of
// inventing a route.
func (c *cli) printUDPStatus(d map[string]any) {
	fmt.Fprintf(c.stdout, "udp mode: %v\n", d["udp_mode"])
	fmt.Fprintf(c.stdout, "udp failover: %v\n", d["udp_failover"])
	if _, ok := d["udp_desired"]; ok {
		fmt.Fprintf(c.stdout, "tun udp: desired %v, state %v, route %v\n",
			d["udp_desired"], d["udp_state"], d["udp_applied_route"])
		if last, ok := d["udp_last"].(map[string]any); ok {
			fmt.Fprintf(c.stdout, "udp last: %v since %v (%v switch(es))\n",
				last["route"], last["since"], last["switches"])
		}
		if down, ok := d["engine_down"].(map[string]any); ok {
			if until, present := down["until"]; present && until != "" {
				fmt.Fprintf(c.stdout, "engine down: %v since %v until %v (%v episode(s))\n",
					down["route"], down["since"], until, down["count"])
			} else {
				fmt.Fprintf(c.stdout, "engine down: %v since %v (active, %v episode(s))\n",
					down["route"], down["since"], down["count"])
			}
		}
	} else {
		fmt.Fprintf(c.stdout, "tun: %v (no UDP route applied)\n", d["tun_state"])
	}
	if counters, ok := d["udp_counters"].(map[string]any); ok {
		fmt.Fprintf(c.stdout, "udp counters: blocked_engine_down=%v flushed_flows=%v dropped_caps=%v\n",
			counterText(counters["blocked_engine_down"]), counterText(counters["flushed_flows"]),
			counterText(counters["dropped_caps"]))
		fmt.Fprintf(c.stdout, "udp failover counters: attempts=%v success=%v refused=%v\n",
			counterText(counters["failover_attempts"]), counterText(counters["failover_success"]),
			counterText(counters["failover_refused"]))
	}
	if warnings, ok := d["warnings"].([]any); ok {
		for _, w := range warnings {
			fmt.Fprintln(c.stderr, "warning:", w)
		}
	}
}

func nested(m map[string]any, keys ...string) any {
	var cur any = m
	for _, key := range keys {
		next, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = next[key]
	}
	return cur
}

func ruleOperandFromJSON(r map[string]any) any {
	for _, key := range []string{"host", "addr", "prefix"} {
		if v, ok := r[key].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func displayExit(id string) string {
	if id == "" {
		return "(none)"
	}
	return id
}

func firstNonEmpty(v any) any {
	if s, ok := v.(string); ok && s == "" {
		return "auto"
	}
	return v
}

func yesNo(v any) string {
	if v == true {
		return "yes"
	}
	return "no"
}

// poolEndpoint renders the exit endpoint with IPv6 brackets. It reads only the
// documented pool row fields; the hostname/address is not a route claim.
func poolEndpoint(row map[string]any) string {
	server, _ := row["server"].(string)
	port := fmt.Sprint(row["port"])
	if server == "" {
		return ":" + port
	}
	return net.JoinHostPort(server, port)
}

// humanTable aligns the human list output. The JSON envelope stays the stable
// machine contract; this table only makes the same fields readable over SSH.
func (c *cli) humanTable(header []string, rows [][]string) {
	w := tabwriter.NewWriter(c.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(header, "\t"))
	for _, row := range rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
}

func (c *cli) localFailure(command string, err error) int {
	env := control.EnvelopeFor(command, nil, err)
	if c.jsonOut {
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(env)
	} else if env.Error != nil {
		fmt.Fprintln(c.stderr, "error:", env.Error.Message)
	}
	code := control.ExitCodeForEnvelope(env)
	// A second instance is documented as exit 4 for `run`, while the kind table
	// maps StateLocked to conflict (6); the run command overrides that below.
	return int(code)
}

func usageErr(message string) error {
	return &control.OpError{Kind: contract.InvalidDestination, Message: message, Exit: contract.ExitUsage}
}

func (c *cli) newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}
