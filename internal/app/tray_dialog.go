package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"routelatch/internal/trayui"
)

// trayDialogAllowlist is the fixed native-dialog set. There is deliberately no
// $DIALOG lookup and no shell: a binary outside this list can never be executed,
// and a missing kdialog falls back only to zenity.
var trayDialogAllowlist = []string{"kdialog", "zenity"}

// maxDialogOutput bounds the user text read from a dialog. A longer response is
// rejected instead of buffered or handed to the controller.
const maxDialogOutput = 64 << 10

// maxDialogStderr bounds the diagnostic text kept from a dialog process. It is
// never shown; only whether a nonzero exit was a real failure or a plain
// cancellation is inspected.
const maxDialogStderr = 4 << 10

var errDialogOutputLimit = errors.New("native dialog output exceeded the limit")

// trayDialog runs one allowlisted native desktop dialog. lookPath and run are
// seams for tests; production uses exec.LookPath and exec.CommandContext.
type trayDialog struct {
	lookPath func(string) (string, error)
	run      func(context.Context, string, ...string) ([]byte, int, error)
}

// newTrayDialog builds the native-dialog adapter for the tray child.
func newTrayDialog() trayui.Dialog {
	return &trayDialog{
		lookPath: exec.LookPath,
		run:      runDialogCommand,
	}
}

// Input asks for one line of freeform text through the first available native
// dialog. Only the fixed Title and Prompt labels are placed in argv; no part of
// the answer or any other caller data is ever passed to the dialog process.
func (d *trayDialog) Input(ctx context.Context, req trayui.InputRequest) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if err := validateDialogStrings(req.Title, req.Prompt); err != nil {
		return "", false, err
	}
	return d.request(ctx, func(tool string) []string {
		switch tool {
		case "kdialog":
			return []string{"--title", req.Title, "--inputbox", req.Prompt}
		case "zenity":
			return []string{"--entry", "--title", req.Title, "--text", req.Prompt}
		default:
			return nil
		}
	})
}

// File asks for one existing file through the native open-file chooser. The
// StartDir and filter are controller-provided labels, not destination data.
func (d *trayDialog) File(ctx context.Context, req trayui.FileRequest) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if err := validateDialogStrings(req.Title, req.StartDir, req.FilterName, req.FilterPattern); err != nil {
		return "", false, err
	}
	return d.request(ctx, func(tool string) []string {
		switch tool {
		case "kdialog":
			args := []string{"--title", req.Title, "--getopenfilename", req.StartDir}
			if filter := kdialogFilter(req); filter != "" {
				args = append(args, filter)
			}
			return args
		case "zenity":
			args := []string{"--file-selection", "--title=" + req.Title}
			if req.StartDir != "" {
				dir := req.StartDir
				if !strings.HasSuffix(dir, "/") {
					dir += "/"
				}
				args = append(args, "--filename="+dir)
			}
			if filter := zenityFilter(req); filter != "" {
				args = append(args, "--file-filter="+filter)
			}
			return args
		default:
			return nil
		}
	})
}

func validateDialogStrings(values ...string) error {
	for _, value := range values {
		if strings.IndexByte(value, 0) >= 0 {
			return fmt.Errorf("%w: invalid request", trayui.ErrDialogUnavailable)
		}
	}
	return nil
}

func kdialogFilter(req trayui.FileRequest) string {
	if req.FilterPattern == "" {
		return ""
	}
	if req.FilterName == "" {
		return req.FilterPattern
	}
	return req.FilterName + " (" + req.FilterPattern + ")"
}

func zenityFilter(req trayui.FileRequest) string {
	if req.FilterPattern == "" {
		return ""
	}
	if req.FilterName == "" {
		return req.FilterPattern
	}
	return req.FilterName + " | " + req.FilterPattern
}

func (d *trayDialog) request(ctx context.Context, buildArgs func(tool string) []string) (string, bool, error) {
	tool, path, ok := d.findTool()
	if !ok {
		return "", false, trayui.ErrDialogUnavailable
	}
	args := buildArgs(tool)
	if len(args) == 0 {
		return "", false, trayui.ErrDialogUnavailable
	}
	stdout, exitCode, err := d.run(ctx, path, args...)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", false, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return "", false, err
		}
		return "", false, fmt.Errorf("%w: %s", trayui.ErrDialogUnavailable, tool)
	}
	switch exitCode {
	case 0:
		return strings.TrimRight(string(stdout), "\r\n"), true, nil
	case 1:
		return "", false, nil
	default:
		return "", false, fmt.Errorf("%w: %s exited with status %d", trayui.ErrDialogUnavailable, tool, exitCode)
	}
}

// findTool resolves the first allowlisted dialog found in PATH. A found binary
// is never skipped in favour of a later one when it fails to run.
func (d *trayDialog) findTool() (name, path string, ok bool) {
	for _, name := range trayDialogAllowlist {
		found, err := d.lookPath(name)
		if err != nil || found == "" {
			continue
		}
		return name, found, true
	}
	return "", "", false
}

// runDialogCommand runs one dialog without a shell, with stdin on /dev/null,
// stdout captured up to maxDialogOutput bytes and a bounded stderr capture used
// only to tell a real startup failure from a plain cancel.
func runDialogCommand(ctx context.Context, path string, args ...string) ([]byte, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, -1, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	cmd := exec.CommandContext(runCtx, path, args...)
	cmd.Stdin = nil
	stderr := &limitedBuffer{limit: maxDialogStderr}
	cmd.Stderr = stderr
	out := &dialogOutputBuffer{limit: maxDialogOutput, onOverflow: cancel}
	cmd.Stdout = out

	err := cmd.Run()
	if out.overflow {
		return nil, -1, errDialogOutputLimit
	}
	if err == nil {
		return append([]byte(nil), out.buf.Bytes()...), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, -1, ctxErr
		}
		if code := exitErr.ExitCode(); code >= 0 {
			if code == 1 && hasNonWhitespace(stderr.buf.Bytes()) {
				// Both kdialog and zenity use exit 1 for cancel, but a
				// display/initialization failure also exits 1 and writes a
				// diagnostic to stderr. Treat that as a start failure rather
				// than silently swallowing the click.
				return nil, -1, errors.New("native dialog failed to start")
			}
			return append([]byte(nil), out.buf.Bytes()...), code, nil
		}
		return nil, -1, errors.New("native dialog terminated by a signal")
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, -1, ctxErr
	}
	return nil, -1, err
}

// dialogOutputBuffer keeps at most limit bytes and stops the child through the
// overflow callback as soon as a larger response is seen.
type dialogOutputBuffer struct {
	limit      int
	buf        bytes.Buffer
	overflow   bool
	onOverflow func()
}

func (b *dialogOutputBuffer) Write(p []byte) (int, error) {
	if b.overflow {
		return 0, errDialogOutputLimit
	}
	if len(p) > b.limit-b.buf.Len() {
		b.overflow = true
		if b.onOverflow != nil {
			b.onOverflow()
		}
		return 0, errDialogOutputLimit
	}
	return b.buf.Write(p)
}

// limitedBuffer keeps at most limit bytes and discards the rest so a verbose
// child cannot block on a full stderr pipe or make the tray buffer unbounded
// output.
type limitedBuffer struct {
	limit int
	buf   bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := b.limit - b.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

func hasNonWhitespace(b []byte) bool {
	return len(bytes.TrimSpace(b)) > 0
}
