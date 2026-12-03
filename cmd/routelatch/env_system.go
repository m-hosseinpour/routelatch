package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/platform"
	"routelatch/internal/systemproxy"
	systemproxysetup "routelatch/internal/systemproxy/setup"
)

// systemProxyService is the hidden entrypoint run by the socket-activated
// routelatch-proxy@.service instance. It is not a user command and accepts no
// path or arbitrary value; the root-owned config and the fixed compiled paths
// are the whole input besides the one socket request.
func (c *cli) systemProxyService(ctx context.Context, args []string) int {
	fs := c.newFlags("__systemproxy-service")
	config := fs.String("config", systemproxy.DefaultConfigPath, "root-owned system proxy helper config")
	if err := fs.Parse(args); err != nil {
		return c.localFailure("__systemproxy-service", usageErr("invalid __systemproxy-service arguments"))
	}
	if fs.NArg() != 0 {
		return c.localFailure("__systemproxy-service", usageErr("__systemproxy-service takes no positional arguments"))
	}
	runCtx, stop := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := systemproxy.Run(runCtx, *config, systemproxy.DefaultPaths(), os.Stdin, c.stdout); err != nil {
		fmt.Fprintln(c.stderr, "system proxy service:", err)
		return int(contract.ExitError)
	}
	return int(contract.ExitOK)
}

var newSystemProxySetupManager = func(proxy string) *systemproxysetup.Manager {
	return &systemproxysetup.Manager{
		Runner:     platform.ExecRunner{},
		LookPath:   platform.OSLookPath,
		Getenv:     os.Getenv,
		Euid:       os.Geteuid,
		Getuid:     os.Getuid,
		Executable: os.Executable,
		Paths:      systemproxysetup.DefaultPaths(),
		ProxyPaths: systemproxy.DefaultPaths(),
		Proxy:      proxy,
	}
}

// envSystem handles the privileged installer commands. It is intercepted
// before store.ResolvePaths in Execute, so sudo's root home never chooses an
// instance and no management socket is needed.
func (c *cli) envSystem(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("env system", usageErr("env system needs setup or uninstall; run 'routelatch help env system'"))
	}
	verb := args[0]
	command := "env system " + verb
	switch verb {
	case "setup", "uninstall":
		if hasHelp(args[1:]) {
			c.printHelp("env system " + verb)
			return int(contract.ExitOK)
		}
		proxy := ""
		if verb == "setup" {
			fs := c.newFlags(command)
			fs.StringVar(&proxy, "proxy", "", "loopback HTTP listener to fix in the helper config (default: keep the recorded listener, or http://127.0.0.1:8317)")
			if err := fs.Parse(args[1:]); err != nil {
				return c.localFailure(command, usageErr("invalid env system setup arguments"))
			}
			if fs.NArg() != 0 {
				return c.localFailure(command, usageErr("env system setup takes only --proxy"))
			}
		} else if len(args) != 1 {
			return c.localFailure(command, usageErr("env system uninstall takes no arguments"))
		}
		var status systemproxysetup.Status
		var err error
		if verb == "setup" {
			status, err = newSystemProxySetupManager(proxy).Install(ctx)
		} else {
			status, err = newSystemProxySetupManager("").Uninstall(ctx)
		}
		if err != nil {
			return c.envSystemFailure(command, err)
		}
		return c.print(control.EnvelopeFor(command, envSystemData(status), nil))
	default:
		return c.localFailure("env system", usageErr("unknown env system command: "+verb+"; run 'routelatch help env system'"))
	}
}

func envSystemData(status systemproxysetup.Status) map[string]any {
	data := map[string]any{
		"unit":        status.Unit,
		"socket_unit": status.SocketUnit,
		"config":      status.Config,
		"binary":      status.Binary,
		"tmpfiles":    status.Tmpfiles,
		"changed":     status.Changed,
		"managed":     status.Managed,
	}
	if status.AllowedUID > 0 {
		data["allowed_uid"] = status.AllowedUID
	}
	if status.Proxy != "" {
		data["proxy"] = status.Proxy
	}
	if len(status.Removed) > 0 {
		data["removed"] = status.Removed
	}
	if status.Notice != "" {
		data["notice"] = status.Notice
	}
	return data
}

func (c *cli) envSystemFailure(command string, err error) int {
	env := control.EnvelopeFor(command, nil, err)
	if c.jsonOut {
		return c.print(env)
	}
	if env.Error != nil {
		fmt.Fprintln(c.stderr, "error:", env.Error.Message)
		if reason, _ := env.Error.Detail["reason"].(string); reason != "" {
			fmt.Fprintln(c.stderr, "reason:", reason)
		}
	}
	return int(control.ExitCodeForEnvelope(env))
}
