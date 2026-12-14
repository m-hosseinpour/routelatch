package main

import (
	"context"
	"strings"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// updateCmd is the engine release surface. status and check return the same
// status object; check performs one explicit release check first. install takes
// the engine id only and always requires the running service.
func (c *cli) updateCmd(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("update", usageErr("update needs status, check or install <xray|sing-box>; run 'routelatch help update'"))
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return c.localFailure("update status", usageErr("update status takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpUpdateStatus})
	case "check":
		if len(args) != 1 {
			return c.localFailure("update check", usageErr("update check takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpUpdateCheck})
	case "install":
		if len(args) != 2 {
			return c.localFailure("update install", usageErr("update install needs xray or sing-box"))
		}
		id := strings.ToLower(strings.TrimSpace(args[1]))
		if id != "xray" && id != "sing-box" {
			return c.localFailure("update install", usageErr("update install needs xray or sing-box"))
		}
		return c.call(ctx, control.Request{Op: control.OpUpdateInstall, ID: id})
	case "help", "--help", "-h":
		c.printHelp("update")
		return int(contract.ExitOK)
	default:
		return c.localFailure("update", usageErr(helpUnknownMessage("update", args[0])))
	}
}
