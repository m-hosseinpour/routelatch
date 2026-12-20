package main

import (
	"context"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// dnsCmd is the thin CLI surface for the independent DNS-through-pool switch
// (D80, docs/contracts.md §12.5). It validates and applies only through the
// management ops; it never reads config or state on its own.
func (c *cli) dnsCmd(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return c.localFailure("dns", usageErr("dns needs status, on or off; run 'routelatch help dns'"))
	}
	switch args[0] {
	case "status":
		if len(args) != 1 {
			return c.localFailure("dns status", usageErr("dns status takes no arguments"))
		}
		return c.call(ctx, control.Request{Op: control.OpDNSStatus})
	case "on", "off":
		if len(args) != 1 {
			return c.localFailure("dns "+args[0], usageErr("dns "+args[0]+" takes no arguments"))
		}
		op := control.OpDNSOn
		if args[0] == "off" {
			op = control.OpDNSOff
		}
		return c.call(ctx, control.Request{Op: op})
	case "help", "--help", "-h":
		c.printHelp("dns")
		return int(contract.ExitOK)
	default:
		return c.localFailure("dns", usageErr(helpUnknownMessage("dns", args[0])))
	}
}
