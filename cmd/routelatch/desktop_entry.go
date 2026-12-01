package main

import (
	"context"

	"routelatch/internal/control"
	"routelatch/internal/desktopentry"
)

// desktopEntry hosts the user-level application-menu entry (D52). It reuses the
// autostart seams for the executable and the user environment so tests can
// point both commands at a temporary tree.
func (c *cli) desktopEntry(ctx context.Context, args []string) int {
	if len(args) != 1 {
		return c.localFailure("desktop entry", usageErr("desktop entry needs install, status or remove; run 'routelatch help desktop entry'"))
	}
	verb := args[0]
	command := "desktop entry " + verb
	switch verb {
	case "install", "status", "remove":
	default:
		return c.localFailure("desktop entry", usageErr(helpUnknownMessage("desktop entry", verb)))
	}
	home, _ := autostartHomeDir()
	base, err := desktopentry.DataBase(autostartGetenv, home)
	if err != nil {
		return c.localFailure(command, err)
	}
	executable, err := autostartExecutable()
	if err != nil {
		return c.localFailure(command, err)
	}
	manager := &desktopentry.Manager{DataBase: base, Executable: executable}
	var status desktopentry.Status
	switch verb {
	case "install":
		status, err = manager.Install(ctx)
	case "status":
		status, err = manager.Status(ctx)
	case "remove":
		status, err = manager.Remove(ctx)
	}
	if err != nil {
		return c.localFailure(command, err)
	}
	return c.print(control.EnvelopeFor(command, map[string]any{
		"path":    status.Path,
		"present": status.Present,
		"managed": status.Managed,
		"exec":    status.Exec,
	}, nil))
}
