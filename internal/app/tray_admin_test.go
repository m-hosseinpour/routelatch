package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"routelatch/internal/trayui"
)

type adminRunCall struct {
	path string
	args []string
}

func recordingAdmin(t *testing.T, executable string, exitCode int, runErr error, calls *[]adminRunCall) *trayAdmin {
	t.Helper()
	return &trayAdmin{
		executable: executable,
		lookPath: func(name string) (string, error) {
			if name != "pkexec" {
				t.Fatalf("lookPath(%q), want pkexec", name)
			}
			return "/usr/bin/pkexec", nil
		},
		run: func(_ context.Context, path string, args ...string) (int, error) {
			*calls = append(*calls, adminRunCall{path: path, args: append([]string(nil), args...)})
			return exitCode, runErr
		},
	}
}

func TestTrayAdminUsesExactArgv(t *testing.T) {
	const exe = "/opt/routelatch/routelatch"
	cases := []struct {
		name string
		call func(context.Context, trayui.Administrator) error
		want []string
	}{
		{
			name: "tun setup with socks",
			call: func(ctx context.Context, a trayui.Administrator) error {
				return a.TunSetup(ctx, "socks5://127.0.0.1:1080; $(id)")
			},
			want: []string{
				"--disable-internal-agent", exe,
				"tun", "setup", "--socks", "socks5://127.0.0.1:1080; $(id)",
			},
		},
		{
			name: "tun setup without socks",
			call: func(ctx context.Context, a trayui.Administrator) error { return a.TunSetup(ctx, "") },
			want: []string{"--disable-internal-agent", exe, "tun", "setup"},
		},
		{
			name: "tun uninstall",
			call: func(ctx context.Context, a trayui.Administrator) error { return a.TunUninstall(ctx) },
			want: []string{"--disable-internal-agent", exe, "tun", "uninstall"},
		},
		{
			name: "env system setup with proxy",
			call: func(ctx context.Context, a trayui.Administrator) error {
				return a.EnvSystemSetup(ctx, "http://127.0.0.1:7890?x=1 2")
			},
			want: []string{
				"--disable-internal-agent", exe,
				"env", "system", "setup", "--proxy", "http://127.0.0.1:7890?x=1 2",
			},
		},
		{
			name: "env system setup without proxy",
			call: func(ctx context.Context, a trayui.Administrator) error { return a.EnvSystemSetup(ctx, "") },
			want: []string{"--disable-internal-agent", exe, "env", "system", "setup"},
		},
		{
			name: "env system uninstall",
			call: func(ctx context.Context, a trayui.Administrator) error { return a.EnvSystemUninstall(ctx) },
			want: []string{"--disable-internal-agent", exe, "env", "system", "uninstall"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []adminRunCall
			admin := recordingAdmin(t, exe, 0, nil, &calls)
			if err := tc.call(context.Background(), admin); err != nil {
				t.Fatalf("call: %v", err)
			}
			if len(calls) != 1 {
				t.Fatalf("run called %d times, want 1", len(calls))
			}
			if calls[0].path != "/usr/bin/pkexec" {
				t.Fatalf("run path = %q, want /usr/bin/pkexec", calls[0].path)
			}
			if !slices.Equal(calls[0].args, tc.want) {
				t.Fatalf("argv = %q, want %q", calls[0].args, tc.want)
			}
			if slices.Contains(calls[0].args, "-c") || slices.Contains(calls[0].args, "/bin/sh") {
				t.Fatalf("argv contains a shell invocation: %q", calls[0].args)
			}
		})
	}
}

func TestTrayAdminErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		exitCode int
		runErr   error
		want     error
	}{
		{name: "success", exitCode: 0},
		{name: "exit 126 is canceled", exitCode: 126, want: trayui.ErrAdminCanceled},
		{name: "exit 127 is unavailable", exitCode: 127, want: trayui.ErrAdminUnavailable},
		{name: "other nonzero is failed", exitCode: 1, want: trayui.ErrAdminFailed},
		{name: "other nonzero 2 is failed", exitCode: 2, want: trayui.ErrAdminFailed},
		{name: "launch not found is unavailable", exitCode: -1, runErr: exec.ErrNotFound, want: trayui.ErrAdminUnavailable},
		{name: "launch failure is unavailable", exitCode: -1, runErr: errors.New("fork failed"), want: trayui.ErrAdminUnavailable},
		{name: "run context canceled is returned", exitCode: -1, runErr: context.Canceled, want: context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []adminRunCall
			admin := recordingAdmin(t, "/opt/routelatch/routelatch", tc.exitCode, tc.runErr, &calls)
			err := admin.TunSetup(context.Background(), "socks5://127.0.0.1:1080")
			if tc.want == nil {
				if err != nil {
					t.Fatalf("TunSetup = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("TunSetup = %v, want %v", err, tc.want)
			}
			if tc.want != context.Canceled && errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected context error: %v", err)
			}
		})
	}
}

func TestTrayAdminDoesNotLeakOperandsOrHelperOutput(t *testing.T) {
	const secret = "socks5://user:topsecret@127.0.0.1:1080"
	cases := []struct {
		name     string
		exitCode int
		runErr   error
		want     error
	}{
		{
			name: "failed exit", exitCode: 1,
			want: trayui.ErrAdminFailed,
		},
		{
			name: "launch error with operator text", exitCode: -1,
			runErr: fmt.Errorf("pkexec failed for %s: raw stderr", secret),
			want:   trayui.ErrAdminUnavailable,
		},
		{
			name: "exit 126", exitCode: 126,
			want: trayui.ErrAdminCanceled,
		},
		{
			name: "exit 127", exitCode: 127,
			want: trayui.ErrAdminUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls []adminRunCall
			admin := recordingAdmin(t, "/opt/routelatch/routelatch", tc.exitCode, tc.runErr, &calls)
			err := admin.TunSetup(context.Background(), secret)
			if !errors.Is(err, tc.want) {
				t.Fatalf("TunSetup = %v, want %v", err, tc.want)
			}
			if err != nil {
				if strings.Contains(err.Error(), "topsecret") {
					t.Fatalf("error leaked operand: %v", err)
				}
				if strings.Contains(err.Error(), "raw stderr") || strings.Contains(err.Error(), "pkexec failed") {
					t.Fatalf("error leaked helper output: %v", err)
				}
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked full operand: %v", err)
				}
			}
			if len(calls) != 1 || !slices.Contains(calls[0].args, secret) {
				t.Fatalf("operand was not passed as one argv element: %q", calls)
			}
		})
	}
}

func TestTrayAdminUnavailableWithoutPkexec(t *testing.T) {
	runCalled := false
	looked := 0
	admin := &trayAdmin{
		executable: "/opt/routelatch/routelatch",
		lookPath: func(name string) (string, error) {
			looked++
			if name != "pkexec" {
				t.Fatalf("lookPath(%q), want pkexec", name)
			}
			return "", exec.ErrNotFound
		},
		run: func(context.Context, string, ...string) (int, error) {
			runCalled = true
			return 0, nil
		},
	}
	calls := []func(context.Context) error{
		func(ctx context.Context) error { return admin.TunSetup(ctx, "socks5://127.0.0.1:1080") },
		func(ctx context.Context) error { return admin.TunUninstall(ctx) },
		func(ctx context.Context) error { return admin.EnvSystemSetup(ctx, "http://127.0.0.1:7890") },
		func(ctx context.Context) error { return admin.EnvSystemUninstall(ctx) },
	}
	for i, call := range calls {
		if err := call(context.Background()); !errors.Is(err, trayui.ErrAdminUnavailable) {
			t.Fatalf("method %d = %v, want ErrAdminUnavailable", i, err)
		}
	}
	if runCalled {
		t.Fatal("run was called without pkexec")
	}
	if looked != len(calls) {
		t.Fatalf("lookPath called %d times, want %d", looked, len(calls))
	}
}

func TestTrayAdminUnavailableWithUnresolvedExecutable(t *testing.T) {
	lookCalled := false
	runCalled := false
	admin := &trayAdmin{
		executable: "",
		lookPath: func(string) (string, error) {
			lookCalled = true
			return "/usr/bin/pkexec", nil
		},
		run: func(context.Context, string, ...string) (int, error) {
			runCalled = true
			return 0, nil
		},
	}
	if err := admin.TunSetup(context.Background(), ""); !errors.Is(err, trayui.ErrAdminUnavailable) {
		t.Fatalf("TunSetup = %v, want ErrAdminUnavailable", err)
	}
	if lookCalled || runCalled {
		t.Fatalf("unresolved executable still probed/ran: look=%v run=%v", lookCalled, runCalled)
	}
}

func TestTrayAdminContextCancellation(t *testing.T) {
	t.Run("before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		unexpected := false
		admin := &trayAdmin{
			executable: "/opt/routelatch/routelatch",
			lookPath: func(string) (string, error) {
				unexpected = true
				return "/usr/bin/pkexec", nil
			},
			run: func(context.Context, string, ...string) (int, error) {
				unexpected = true
				return 0, nil
			},
		}
		calls := []func(context.Context) error{
			func(ctx context.Context) error { return admin.TunSetup(ctx, "socks5://127.0.0.1:1080") },
			func(ctx context.Context) error { return admin.TunUninstall(ctx) },
			func(ctx context.Context) error { return admin.EnvSystemSetup(ctx, "http://127.0.0.1:7890") },
			func(ctx context.Context) error { return admin.EnvSystemUninstall(ctx) },
		}
		for i, call := range calls {
			if err := call(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("method %d = %v, want context.Canceled", i, err)
			}
		}
		if unexpected {
			t.Fatal("canceled request reached lookPath or run")
		}
	})
	t.Run("during run", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		runCalled := false
		admin := &trayAdmin{
			executable: "/opt/routelatch/routelatch",
			lookPath:   func(string) (string, error) { return "/usr/bin/pkexec", nil },
			run: func(context.Context, string, ...string) (int, error) {
				runCalled = true
				cancel()
				return -1, context.Canceled
			},
		}
		err := admin.TunUninstall(ctx)
		if !runCalled {
			t.Fatal("run was not called")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("TunUninstall = %v, want context.Canceled", err)
		}
		if errors.Is(err, trayui.ErrAdminCanceled) || errors.Is(err, trayui.ErrAdminFailed) || errors.Is(err, trayui.ErrAdminUnavailable) {
			t.Fatalf("cancellation was misclassified: %v", err)
		}
	})
}

func TestTrayAdminRejectsNULOperands(t *testing.T) {
	unexpected := false
	admin := &trayAdmin{
		executable: "/opt/routelatch/routelatch",
		lookPath: func(string) (string, error) {
			unexpected = true
			return "/usr/bin/pkexec", nil
		},
		run: func(context.Context, string, ...string) (int, error) {
			unexpected = true
			return 0, nil
		},
	}
	if err := admin.TunSetup(context.Background(), "socks5\x00evil"); !errors.Is(err, trayui.ErrAdminFailed) {
		t.Fatalf("TunSetup = %v, want ErrAdminFailed", err)
	}
	if err := admin.EnvSystemSetup(context.Background(), "http://\x00evil"); !errors.Is(err, trayui.ErrAdminFailed) {
		t.Fatalf("EnvSystemSetup = %v, want ErrAdminFailed", err)
	}
	if unexpected {
		t.Fatal("NUL operand reached lookPath or run")
	}
}

func writeAdminScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunAdminCommandDiscardsOutputAndReportsExit(t *testing.T) {
	dir := t.TempDir()
	okScript := writeAdminScript(t, dir, "ok",
		"#!/bin/sh\nprintf '%200000s' ''\nprintf '%200000s' '' >&2\nexit 0\n")
	code, err := runAdminCommand(context.Background(), okScript)
	if err != nil || code != 0 {
		t.Fatalf("runAdminCommand(ok) = (%d, %v), want (0, nil)", code, err)
	}
	cancelScript := writeAdminScript(t, dir, "cancel",
		"#!/bin/sh\nprintf 'auth dismissed\\n' >&2\nexit 126\n")
	code, err = runAdminCommand(context.Background(), cancelScript)
	if err != nil || code != 126 {
		t.Fatalf("runAdminCommand(cancel) = (%d, %v), want (126, nil)", code, err)
	}
	code, err = runAdminCommand(context.Background(), filepath.Join(dir, "missing"))
	if err == nil || code != -1 {
		t.Fatalf("runAdminCommand(missing) = (%d, %v), want launch error", code, err)
	}
}

func TestNewTrayAdminResolvesAbsoluteExecutable(t *testing.T) {
	admin, ok := newTrayAdmin().(*trayAdmin)
	if !ok {
		t.Fatal("newTrayAdmin did not return *trayAdmin")
	}
	if admin.executable == "" || !filepath.IsAbs(admin.executable) {
		t.Fatalf("executable = %q, want absolute path", admin.executable)
	}
	if admin.lookPath == nil || admin.run == nil {
		t.Fatalf("newTrayAdmin = %#v, want production seams", admin)
	}
}
