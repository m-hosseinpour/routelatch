package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"routelatch/internal/trayui"
)

// trayAdmin invokes the current executable through pkexec with a fixed argv.
// --disable-internal-agent is always present so pkexec never falls back to a
// textual terminal prompt. lookPath and run are seams for tests.
type trayAdmin struct {
	executable string
	lookPath   func(string) (string, error)
	run        func(context.Context, string, ...string) (int, error)
}

// newTrayAdmin builds the privileged-helper adapter for the tray child. An
// unresolved executable path is reported by each call as unavailable.
func newTrayAdmin() trayui.Administrator {
	executable := ""
	if exe, err := os.Executable(); err == nil {
		if abs, err := filepath.Abs(exe); err == nil {
			executable = abs
		}
	}
	return &trayAdmin{
		executable: executable,
		lookPath:   exec.LookPath,
		run:        runAdminCommand,
	}
}

func (a *trayAdmin) TunSetup(ctx context.Context, socks string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	args := []string{"tun", "setup"}
	if socks != "" {
		if strings.IndexByte(socks, 0) >= 0 {
			return trayui.ErrAdminFailed
		}
		args = append(args, "--socks", socks)
	}
	return a.runPrivileged(ctx, args...)
}

func (a *trayAdmin) TunUninstall(ctx context.Context) error {
	return a.runPrivileged(ctx, "tun", "uninstall")
}

func (a *trayAdmin) EnvSystemSetup(ctx context.Context, proxy string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	args := []string{"env", "system", "setup"}
	if proxy != "" {
		if strings.IndexByte(proxy, 0) >= 0 {
			return trayui.ErrAdminFailed
		}
		args = append(args, "--proxy", proxy)
	}
	return a.runPrivileged(ctx, args...)
}

func (a *trayAdmin) EnvSystemUninstall(ctx context.Context) error {
	return a.runPrivileged(ctx, "env", "system", "uninstall")
}

// runPrivileged waits for pkexec to finish; the caller's context bounds the
// wait. Errors are static and never carry helper output or operand text.
func (a *trayAdmin) runPrivileged(ctx context.Context, subargs ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.executable == "" || strings.IndexByte(a.executable, 0) >= 0 {
		return trayui.ErrAdminUnavailable
	}
	pkexec, err := a.lookPath("pkexec")
	if err != nil || pkexec == "" {
		return trayui.ErrAdminUnavailable
	}
	args := make([]string, 0, 2+len(subargs))
	args = append(args, "--disable-internal-agent", a.executable)
	args = append(args, subargs...)

	exitCode, runErr := a.run(ctx, pkexec, args...)
	if runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(runErr, context.Canceled) || errors.Is(runErr, context.DeadlineExceeded) {
			return runErr
		}
		return trayui.ErrAdminUnavailable
	}
	switch exitCode {
	case 0:
		return nil
	case 126:
		return trayui.ErrAdminCanceled
	case 127:
		return trayui.ErrAdminUnavailable
	default:
		return trayui.ErrAdminFailed
	}
}

// runAdminCommand runs pkexec with stdin and output pointed at /dev/null and no
// pipes, so no supervisor descriptor or helper output reaches the tray.
func runAdminCommand(ctx context.Context, path string, args ...string) (int, error) {
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return -1, ctxErr
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code, nil
		}
		return -1, errors.New("the authorization helper terminated by a signal")
	}
	return -1, err
}
