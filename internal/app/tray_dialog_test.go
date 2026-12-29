package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"routelatch/internal/trayui"
)

type dialogRunCall struct {
	path string
	args []string
}

func writeDialogScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTrayDialogInputUsesExactArgv(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		path     string
		req      trayui.InputRequest
		wantArgs []string
	}{
		{
			name:     "kdialog",
			tool:     "kdialog",
			path:     "/usr/bin/kdialog",
			req:      trayui.InputRequest{Title: "RouteLatch — Add rule", Prompt: "Destination host or IP"},
			wantArgs: []string{"--title", "RouteLatch — Add rule", "--inputbox", "Destination host or IP"},
		},
		{
			name:     "zenity fallback",
			tool:     "zenity",
			path:     "/usr/bin/zenity",
			req:      trayui.InputRequest{Title: "RouteLatch — Add rule", Prompt: "Destination host or IP; $(id)"},
			wantArgs: []string{"--entry", "--title", "RouteLatch — Add rule", "--text", "Destination host or IP; $(id)"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var looked []string
			var call dialogRunCall
			calls := 0
			d := &trayDialog{
				lookPath: func(name string) (string, error) {
					looked = append(looked, name)
					if name == tc.tool {
						return tc.path, nil
					}
					return "", exec.ErrNotFound
				},
				run: func(_ context.Context, path string, args ...string) ([]byte, int, error) {
					calls++
					call = dialogRunCall{path: path, args: append([]string(nil), args...)}
					return []byte("  alice $(id)\r\n"), 0, nil
				},
			}
			value, ok, err := d.Input(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("Input: %v", err)
			}
			if !ok || value != "  alice $(id)" {
				t.Fatalf("Input = (%q, %v), want (\"  alice $(id)\", true)", value, ok)
			}
			if calls != 1 {
				t.Fatalf("run called %d times, want 1", calls)
			}
			if call.path != tc.path {
				t.Fatalf("run path = %q, want %q", call.path, tc.path)
			}
			if !slices.Equal(call.args, tc.wantArgs) {
				t.Fatalf("argv = %q, want %q", call.args, tc.wantArgs)
			}
			wantLooked := []string{"kdialog"}
			if tc.tool == "zenity" {
				wantLooked = []string{"kdialog", "zenity"}
			}
			if !slices.Equal(looked, wantLooked) {
				t.Fatalf("lookPath order = %q, want %q", looked, wantLooked)
			}
		})
	}
}

func TestTrayDialogFileUsesExactArgv(t *testing.T) {
	cases := []struct {
		name     string
		tool     string
		path     string
		req      trayui.FileRequest
		wantArgs []string
	}{
		{
			name: "kdialog startDir and filter",
			tool: "kdialog",
			path: "/usr/bin/kdialog",
			req: trayui.FileRequest{
				Title: "Restore backup", StartDir: "/data/rl/backups",
				FilterName: "RouteLatch backups", FilterPattern: "*.rlbackup",
			},
			wantArgs: []string{
				"--title", "Restore backup", "--getopenfilename", "/data/rl/backups",
				"RouteLatch backups (*.rlbackup)",
			},
		},
		{
			name:     "kdialog empty startDir no filter",
			tool:     "kdialog",
			path:     "/usr/bin/kdialog",
			req:      trayui.FileRequest{Title: "Pick file"},
			wantArgs: []string{"--title", "Pick file", "--getopenfilename", ""},
		},
		{
			name:     "kdialog pattern without name",
			tool:     "kdialog",
			path:     "/usr/bin/kdialog",
			req:      trayui.FileRequest{Title: "Pick", StartDir: ".", FilterPattern: "*.json"},
			wantArgs: []string{"--title", "Pick", "--getopenfilename", ".", "*.json"},
		},
		{
			name: "zenity startDir and filter",
			tool: "zenity",
			path: "/usr/bin/zenity",
			req: trayui.FileRequest{
				Title: "Restore backup", StartDir: "/data/rl/backups",
				FilterName: "RouteLatch backups", FilterPattern: "*.rlbackup",
			},
			wantArgs: []string{
				"--file-selection", "--title=Restore backup",
				"--filename=/data/rl/backups/",
				"--file-filter=RouteLatch backups | *.rlbackup",
			},
		},
		{
			name:     "zenity startDir with trailing slash",
			tool:     "zenity",
			path:     "/usr/bin/zenity",
			req:      trayui.FileRequest{Title: "Pick", StartDir: "/data/rl/backups/"},
			wantArgs: []string{"--file-selection", "--title=Pick", "--filename=/data/rl/backups/"},
		},
		{
			name:     "zenity empty startDir no filter",
			tool:     "zenity",
			path:     "/usr/bin/zenity",
			req:      trayui.FileRequest{Title: "Pick"},
			wantArgs: []string{"--file-selection", "--title=Pick"},
		},
		{
			name: "zenity pattern without name",
			tool: "zenity",
			path: "/usr/bin/zenity",
			req:  trayui.FileRequest{Title: "Pick", StartDir: "/tmp", FilterPattern: "*.json"},
			wantArgs: []string{
				"--file-selection", "--title=Pick", "--filename=/tmp/",
				"--file-filter=*.json",
			},
		},
		{
			name: "zenity literal startDir with spaces and metacharacters",
			tool: "zenity",
			path: "/usr/bin/zenity",
			req:  trayui.FileRequest{Title: "Pick $HOME", StartDir: "/tmp/a b $(id)"},
			wantArgs: []string{
				"--file-selection", "--title=Pick $HOME",
				"--filename=/tmp/a b $(id)/",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var call dialogRunCall
			calls := 0
			d := &trayDialog{
				lookPath: func(name string) (string, error) {
					if name == tc.tool {
						return tc.path, nil
					}
					return "", exec.ErrNotFound
				},
				run: func(_ context.Context, path string, args ...string) ([]byte, int, error) {
					calls++
					call = dialogRunCall{path: path, args: append([]string(nil), args...)}
					return []byte("/tmp/picked file\n"), 0, nil
				},
			}
			value, ok, err := d.File(context.Background(), tc.req)
			if err != nil {
				t.Fatalf("File: %v", err)
			}
			if !ok || value != "/tmp/picked file" {
				t.Fatalf("File = (%q, %v), want (%q, true)", value, ok, "/tmp/picked file")
			}
			if calls != 1 {
				t.Fatalf("run called %d times, want 1", calls)
			}
			if call.path != tc.path {
				t.Fatalf("run path = %q, want %q", call.path, tc.path)
			}
			if !slices.Equal(call.args, tc.wantArgs) {
				t.Fatalf("argv = %q, want %q", call.args, tc.wantArgs)
			}
		})
	}
}

func TestTrayDialogDoesNotFallBackAfterFoundBinaryFails(t *testing.T) {
	var looked []string
	runs := 0
	d := &trayDialog{
		lookPath: func(name string) (string, error) {
			looked = append(looked, name)
			switch name {
			case "kdialog":
				return "/usr/bin/kdialog", nil
			case "zenity":
				return "/usr/bin/zenity", nil
			}
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			runs++
			return nil, 2, nil
		},
	}
	_, ok, err := d.File(context.Background(), trayui.FileRequest{Title: "Pick", StartDir: "/tmp"})
	if ok || !errors.Is(err, trayui.ErrDialogUnavailable) {
		t.Fatalf("File = (%v, %v), want ErrDialogUnavailable", ok, err)
	}
	if runs != 1 {
		t.Fatalf("run called %d times, want 1", runs)
	}
	if !slices.Equal(looked, []string{"kdialog"}) {
		t.Fatalf("lookPath = %q, want only kdialog", looked)
	}
}

func TestTrayDialogMissingToolIsUnavailable(t *testing.T) {
	runCalled := false
	looked := 0
	d := &trayDialog{
		lookPath: func(string) (string, error) {
			looked++
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			runCalled = true
			return nil, 0, nil
		},
	}
	if _, ok, err := d.Input(context.Background(), trayui.InputRequest{Title: "T", Prompt: "P"}); ok || !errors.Is(err, trayui.ErrDialogUnavailable) {
		t.Fatalf("Input = (%v, %v), want ErrDialogUnavailable", ok, err)
	}
	if _, ok, err := d.File(context.Background(), trayui.FileRequest{Title: "T", StartDir: "/tmp"}); ok || !errors.Is(err, trayui.ErrDialogUnavailable) {
		t.Fatalf("File = (%v, %v), want ErrDialogUnavailable", ok, err)
	}
	if runCalled {
		t.Fatal("run was called with no dialog binary")
	}
	if looked != 4 {
		t.Fatalf("lookPath called %d times, want 4", looked)
	}
}

func TestTrayDialogExitAndOutputHandling(t *testing.T) {
	cases := []struct {
		name       string
		stdout     []byte
		exitCode   int
		runErr     error
		wantValue  string
		wantOK     bool
		wantErr    error
		wantNotErr error
	}{
		{
			name:   "accept trims trailing CRLF",
			stdout: []byte("alice\r\n"), exitCode: 0,
			wantValue: "alice", wantOK: true,
		},
		{
			name:   "preserves leading and internal text",
			stdout: []byte("  a\r\nb\n\n"), exitCode: 0,
			wantValue: "  a\r\nb", wantOK: true,
		},
		{
			name:   "accept empty value",
			stdout: nil, exitCode: 0,
			wantValue: "", wantOK: true,
		},
		{
			name:     "cancel exit 1",
			exitCode: 1,
		},
		{
			name:     "failure exit 2",
			exitCode: 2,
			wantErr:  trayui.ErrDialogUnavailable,
		},
		{
			name:     "signal failure",
			exitCode: -1, runErr: errors.New("native dialog terminated by a signal"),
			wantErr: trayui.ErrDialogUnavailable,
		},
		{
			name:     "launch failure",
			exitCode: -1, runErr: exec.ErrNotFound,
			wantErr: trayui.ErrDialogUnavailable,
		},
		{
			name:     "context canceled from run",
			exitCode: -1, runErr: context.Canceled,
			wantErr: context.Canceled, wantNotErr: trayui.ErrDialogUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &trayDialog{
				lookPath: func(name string) (string, error) {
					if name == "kdialog" {
						return "/usr/bin/kdialog", nil
					}
					return "", exec.ErrNotFound
				},
				run: func(context.Context, string, ...string) ([]byte, int, error) {
					return tc.stdout, tc.exitCode, tc.runErr
				},
			}
			value, ok, err := d.Input(context.Background(), trayui.InputRequest{Title: "T", Prompt: "P"})
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if value != tc.wantValue {
				t.Fatalf("value = %q, want %q", value, tc.wantValue)
			}
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			} else if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantNotErr != nil && errors.Is(err, tc.wantNotErr) {
				t.Fatalf("err = %v, must not be %v", err, tc.wantNotErr)
			}
		})
	}
}

func TestTrayDialogFileCancelReturnsNotAccepted(t *testing.T) {
	d := &trayDialog{
		lookPath: func(name string) (string, error) {
			if name == "zenity" {
				return "/usr/bin/zenity", nil
			}
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			return []byte("/tmp/ignored"), 1, nil
		},
	}
	value, ok, err := d.File(context.Background(), trayui.FileRequest{Title: "Pick", StartDir: "/tmp"})
	if value != "" || ok || err != nil {
		t.Fatalf("File = (%q, %v, %v), want (\"\", false, nil)", value, ok, err)
	}
}

func TestTrayDialogCanceledContextSkipsWork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	unexpected := false
	d := &trayDialog{
		lookPath: func(string) (string, error) {
			unexpected = true
			return "/usr/bin/kdialog", nil
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			unexpected = true
			return nil, 0, nil
		},
	}
	if _, ok, err := d.Input(ctx, trayui.InputRequest{Title: "T", Prompt: "P"}); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("Input = (%v, %v), want context.Canceled", ok, err)
	}
	if _, ok, err := d.File(ctx, trayui.FileRequest{Title: "T", StartDir: "/tmp"}); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("File = (%v, %v), want context.Canceled", ok, err)
	}
	if unexpected {
		t.Fatal("canceled request reached lookPath or run")
	}
}

func TestTrayDialogRunCancellationIsReturned(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &trayDialog{
		lookPath: func(name string) (string, error) {
			if name == "kdialog" {
				return "/usr/bin/kdialog", nil
			}
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			cancel()
			return nil, -1, context.Canceled
		},
	}
	if _, ok, err := d.Input(ctx, trayui.InputRequest{Title: "T", Prompt: "P"}); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("Input = (%v, %v), want context.Canceled", ok, err)
	}
}

func TestTrayDialogRejectsNULBytes(t *testing.T) {
	unexpected := false
	d := &trayDialog{
		lookPath: func(string) (string, error) {
			unexpected = true
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) ([]byte, int, error) {
			unexpected = true
			return nil, 0, nil
		},
	}
	inputCases := []trayui.InputRequest{
		{Title: "bad\x00title", Prompt: "P"},
		{Title: "T", Prompt: "bad\x00prompt"},
	}
	for _, req := range inputCases {
		if _, ok, err := d.Input(context.Background(), req); ok || err == nil || !errors.Is(err, trayui.ErrDialogUnavailable) {
			t.Fatalf("Input(%+v) = (%v, %v), want ErrDialogUnavailable", req, ok, err)
		}
	}
	fileCases := []trayui.FileRequest{
		{Title: "bad\x00title", StartDir: "/tmp"},
		{Title: "T", StartDir: "/tmp/\x00evil"},
		{Title: "T", StartDir: "/tmp", FilterName: "bad\x00name", FilterPattern: "*.x"},
		{Title: "T", StartDir: "/tmp", FilterName: "Backup", FilterPattern: "*\x00.x"},
	}
	for _, req := range fileCases {
		if _, ok, err := d.File(context.Background(), req); ok || err == nil || !errors.Is(err, trayui.ErrDialogUnavailable) {
			t.Fatalf("File(%+v) = (%v, %v), want ErrDialogUnavailable", req, ok, err)
		}
	}
	if unexpected {
		t.Fatal("NUL request reached lookPath or run")
	}
}

func TestDialogOutputBufferEnforcesLimit(t *testing.T) {
	overflowed := false
	buf := &dialogOutputBuffer{limit: 8, onOverflow: func() { overflowed = true }}
	n, err := buf.Write([]byte("12345678"))
	if err != nil || n != 8 || overflowed || buf.overflow {
		t.Fatalf("exact limit Write = (%d, %v), overflow=%v/%v", n, err, overflowed, buf.overflow)
	}
	if got := string(buf.buf.Bytes()); got != "12345678" {
		t.Fatalf("buffer = %q", got)
	}
	n, err = buf.Write([]byte("9"))
	if err == nil || n != 0 || !overflowed || !buf.overflow {
		t.Fatalf("overflow Write = (%d, %v), overflow=%v/%v", n, err, overflowed, buf.overflow)
	}
}

func TestRunDialogCommandCapturesStdoutAndNeverReturnsStderr(t *testing.T) {
	dir := t.TempDir()
	script := writeDialogScript(t, dir, "dialog",
		"#!/bin/sh\nprintf 'hello\\r\\n'\nprintf 'noise\\n' >&2\nexit 0\n")
	out, code, err := runDialogCommand(context.Background(), script)
	if err != nil || code != 0 {
		t.Fatalf("runDialogCommand = (%q, %d, %v)", out, code, err)
	}
	if string(out) != "hello\r\n" {
		t.Fatalf("stdout = %q, want %q", out, "hello\r\n")
	}
}

func TestRunDialogCommandReportsExitCode(t *testing.T) {
	dir := t.TempDir()
	script := writeDialogScript(t, dir, "dialog", "#!/bin/sh\nexit 1\n")
	out, code, err := runDialogCommand(context.Background(), script)
	if err != nil || code != 1 || len(out) != 0 {
		t.Fatalf("runDialogCommand = (%q, %d, %v), want (empty, 1, nil)", out, code, err)
	}
	whitespaceScript := writeDialogScript(t, dir, "whitespace", "#!/bin/sh\nprintf '  \\n' >&2\nexit 1\n")
	out, code, err = runDialogCommand(context.Background(), whitespaceScript)
	if err != nil || code != 1 || len(out) != 0 {
		t.Fatalf("whitespace stderr exit 1 = (%q, %d, %v), want a plain cancel", out, code, err)
	}
}

func TestRunDialogCommandTreatsExitOneWithStderrAsStartFailure(t *testing.T) {
	dir := t.TempDir()
	const diagnostic = "Gtk-WARNING **: cannot open display: secret-host"
	script := writeDialogScript(t, dir, "zenity-fail",
		"#!/bin/sh\nprintf '"+diagnostic+"\\n' >&2\nexit 1\n")
	out, code, err := runDialogCommand(context.Background(), script)
	if err == nil || code != -1 || out != nil {
		t.Fatalf("runDialogCommand = (%q, %d, %v), want start failure", out, code, err)
	}
	if strings.Contains(err.Error(), "secret-host") || strings.Contains(err.Error(), "Gtk-WARNING") {
		t.Fatalf("start failure leaked dialog stderr: %v", err)
	}
}

func TestTrayDialogStderrOnExitOneIsUnavailable(t *testing.T) {
	dir := t.TempDir()
	script := writeDialogScript(t, dir, "zenity-fail",
		"#!/bin/sh\nprintf 'Gtk-WARNING: cannot open display\\n' >&2\nexit 1\n")
	d := &trayDialog{
		lookPath: func(name string) (string, error) {
			if name == "zenity" {
				return script, nil
			}
			return "", exec.ErrNotFound
		},
		run: runDialogCommand,
	}
	value, ok, err := d.Input(context.Background(), trayui.InputRequest{Title: "T", Prompt: "P"})
	if ok || value != "" || !errors.Is(err, trayui.ErrDialogUnavailable) {
		t.Fatalf("Input = (%q, %v, %v), want ErrDialogUnavailable", value, ok, err)
	}
	if strings.Contains(err.Error(), "display") {
		t.Fatalf("stderr diagnostic leaked through the adapter: %v", err)
	}
}

func TestLimitedBufferBoundsStderrWithoutFailing(t *testing.T) {
	buf := &limitedBuffer{limit: 4}
	n, err := buf.Write([]byte("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("Write = (%d, %v), want (6, nil)", n, err)
	}
	n, err = buf.Write([]byte("gh"))
	if err != nil || n != 2 {
		t.Fatalf("second Write = (%d, %v), want (2, nil)", n, err)
	}
	if got := buf.buf.String(); got != "abcd" {
		t.Fatalf("buffer = %q, want abcd", got)
	}
}

func TestRunDialogCommandRejectsOversizedOutput(t *testing.T) {
	dir := t.TempDir()
	script := writeDialogScript(t, dir, "dialog", "#!/bin/sh\nprintf '%70000s' ''\n")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, code, err := runDialogCommand(ctx, script)
	if !errors.Is(err, errDialogOutputLimit) {
		t.Fatalf("runDialogCommand = (%q, %d, %v), want output limit error", out, code, err)
	}
	if out != nil || code != -1 {
		t.Fatalf("runDialogCommand = (%q, %d), want (nil, -1)", out, code)
	}
	if ctx.Err() != nil {
		t.Fatalf("oversized output was not rejected before context ended: %v", ctx.Err())
	}
}

func TestTrayDialogPassesRequestLiterallyWithoutShell(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "pwned")
	writeDialogScript(t, bin, "kdialog", "#!/bin/sh\nprintf '%s\\0' \"$@\"\n")
	evilDir := t.TempDir()
	evil := writeDialogScript(t, evilDir, "evil-dialog",
		"#!/bin/sh\ntouch '"+marker+"'\nexit 0\n")
	t.Setenv("PATH", bin)
	// Neither $DIALOG nor any other environment variable may select the binary.
	t.Setenv("DIALOG", evil)
	t.Setenv("TERMINAL", evil)

	title := "Title $(touch " + marker + ")"
	prompt := "Prompt; touch " + marker + " `id` 'quote'"
	value, ok, err := newTrayDialog().Input(context.Background(), trayui.InputRequest{
		Title: title, Prompt: prompt,
	})
	if err != nil || !ok {
		t.Fatalf("Input = (%q, %v, %v)", value, ok, err)
	}
	got := strings.Split(strings.TrimSuffix(value, "\x00"), "\x00")
	want := []string{"--title", title, "--inputbox", prompt}
	if !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("shell metacharacters in the request were interpreted")
	}
}

func TestNewTrayDialogHasProductionSeams(t *testing.T) {
	d, ok := newTrayDialog().(*trayDialog)
	if !ok || d.lookPath == nil || d.run == nil {
		t.Fatalf("newTrayDialog = %#v, want production seams", d)
	}
}
