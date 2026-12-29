package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routelatch/internal/systemproxy"
)

type setupRunner struct {
	calls [][]string
}

func (r *setupRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return "", nil
}

func setupFixture(t *testing.T) (*Manager, Paths, *setupRunner) {
	t.Helper()
	root := t.TempDir()
	paths := Paths{
		ServiceUnit: filepath.Join(root, "systemd", ServiceUnitName),
		SocketUnit:  filepath.Join(root, "systemd", SocketUnitName),
		Config:      filepath.Join(root, "etc", "routelatch", "proxy.json"),
		Binary:      filepath.Join(root, "libexec", "proxy-service"),
		Tmpfiles:    filepath.Join(root, "tmpfiles", "routelatch-proxy.conf"),
		RuntimeDir:  filepath.Join(root, "run", "routelatch-proxy"),
	}
	source := filepath.Join(root, "routelatch")
	if err := os.WriteFile(source, []byte("fake binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &setupRunner{}
	manager := &Manager{
		Runner:   runner,
		LookPath: func(string) (string, error) { return "/fake/tool", nil },
		Getenv:   func(string) string { return "1000" },
		Euid:     func() int { return 0 },
		Getuid:   func() int { return 1000 },
		Executable: func() (string, error) {
			return source, nil
		},
		Ready:      func(string, int) error { return nil },
		Paths:      paths,
		ProxyPaths: systemproxyPathsForTest(t, root),
	}
	return manager, paths, runner
}

func systemproxyPathsForTest(t *testing.T, root string) (out systemproxy.Paths) {
	t.Helper()
	apt := filepath.Join(root, "apt", "apt.conf.d")
	dnf := filepath.Join(root, "dnf", "libdnf5.conf.d")
	if err := os.MkdirAll(apt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dnf, 0o755); err != nil {
		t.Fatal(err)
	}
	out.APT = filepath.Join(apt, "95-routelatch-proxy.conf")
	out.DNF5 = filepath.Join(dnf, "95-routelatch-proxy.conf")
	return out
}

func TestInstallAndUninstallConverge(t *testing.T) {
	manager, paths, runner := setupFixture(t)
	status, err := manager.Install(context.Background())
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !status.Managed || !status.Changed || status.AllowedUID != 1000 {
		t.Fatalf("status = %+v", status)
	}
	for _, path := range []string{paths.ServiceUnit, paths.SocketUnit, paths.Config, paths.Tmpfiles, paths.Binary} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	unit, _ := os.ReadFile(paths.ServiceUnit)
	for _, want := range []string{
		"ExecStart=" + paths.Binary + " __systemproxy-service",
		"ReadWritePaths=-/etc/apt/apt.conf.d -/etc/dnf/libdnf5.conf.d",
		"ProtectSystem=strict", "NoNewPrivileges=yes", "RestrictAddressFamilies=AF_UNIX",
	} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("service unit missing %q:\n%s", want, unit)
		}
	}
	socket, _ := os.ReadFile(paths.SocketUnit)
	for _, want := range []string{"ListenStream=", "SocketMode=0600", "SocketUser=1000", "Accept=yes"} {
		if !strings.Contains(string(socket), want) {
			t.Fatalf("socket unit missing %q:\n%s", want, socket)
		}
	}
	config, _ := os.ReadFile(paths.Config)
	if !strings.Contains(string(config), `"allowed_uid":1000`) || !strings.Contains(string(config), `"managed_by":"routelatch"`) || !strings.Contains(string(config), `"proxy":"http://127.0.0.1:8317"`) {
		t.Fatalf("config = %s", config)
	}
	var sawTmpfiles, sawReload, sawEnable bool
	for _, call := range runner.calls {
		if len(call) > 1 && call[1] == "--create" {
			sawTmpfiles = true
		}
		if len(call) > 1 && call[1] == "daemon-reload" {
			sawReload = true
		}
		if len(call) > 3 && call[1] == "enable" && call[2] == "--now" && call[3] == SocketUnitName {
			sawEnable = true
		}
	}
	if !sawTmpfiles || !sawReload || !sawEnable {
		t.Fatalf("install calls = %v (tmpfiles=%t reload=%t enable=%t)", runner.calls, sawTmpfiles, sawReload, sawEnable)
	}

	// Setup owns the installed files, so a permissive or drifted mode is
	// corrected rather than preserved.
	if err := os.Chmod(paths.Config, 0o600); err != nil {
		t.Fatal(err)
	}
	drifted, err := manager.Install(context.Background())
	if err != nil {
		t.Fatalf("mode repair install: %v", err)
	}
	if !drifted.Changed {
		t.Fatal("mode drift was not repaired")
	}
	if info, err := os.Stat(paths.Config); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("config mode = %v (err=%v), want 0644", info.Mode().Perm(), err)
	}

	// A second install is idempotent.
	second, err := manager.Install(context.Background())
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if second.Changed {
		t.Fatalf("idempotent install rewrote files")
	}

	// Put the package-manager drop-ins in place, then uninstall must remove them.
	if _, err := systemproxy.Apply(manager.ProxyPaths, "http://127.0.0.1:8317"); err != nil {
		t.Fatalf("system proxy apply: %v", err)
	}
	removed, err := manager.Uninstall(context.Background())
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if !removed.Changed || len(removed.Removed) == 0 {
		t.Fatalf("uninstall status = %+v", removed)
	}
	for _, path := range []string{paths.ServiceUnit, paths.SocketUnit, paths.Config, paths.Tmpfiles, paths.Binary, manager.ProxyPaths.APT, manager.ProxyPaths.DNF5} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s remains after uninstall (err=%v)", path, err)
		}
	}
}

func TestInstallPreservesTheConfiguredListenerOnUpgradeRerun(t *testing.T) {
	manager, paths, _ := setupFixture(t)
	manager.Proxy = "http://127.0.0.1:9317"
	if _, err := manager.Install(context.Background()); err != nil {
		t.Fatalf("first install: %v", err)
	}
	manager.Proxy = ""
	status, err := manager.Install(context.Background())
	if err != nil {
		t.Fatalf("rerun install: %v", err)
	}
	if status.Proxy != "http://127.0.0.1:9317" {
		t.Fatalf("status proxy = %q", status.Proxy)
	}
	raw, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"proxy":"http://127.0.0.1:9317"`) {
		t.Fatalf("config = %s", raw)
	}
}

func TestTargetUIDPrefersSudoAndAcceptsPkexec(t *testing.T) {
	for name, tc := range map[string]struct {
		env      map[string]string
		uid      int
		want     int
		wantErr  bool
		wantText string
	}{
		"sudo wins when both set":       {env: map[string]string{"SUDO_UID": "1001", "PKEXEC_UID": "2002"}, uid: 0, want: 1001},
		"pkexec when sudo absent":       {env: map[string]string{"PKEXEC_UID": "2002"}, uid: 0, want: 2002},
		"pkexec zero refused":           {env: map[string]string{"PKEXEC_UID": "0"}, uid: 1000, wantErr: true, wantText: "PKEXEC_UID"},
		"pkexec invalid refused":        {env: map[string]string{"PKEXEC_UID": "not-a-uid"}, uid: 1000, wantErr: true, wantText: "PKEXEC_UID"},
		"pkexec negative refused":       {env: map[string]string{"PKEXEC_UID": "-1"}, uid: 1000, wantErr: true, wantText: "PKEXEC_UID"},
		"invalid sudo is not masked":    {env: map[string]string{"SUDO_UID": "bad", "PKEXEC_UID": "2002"}, uid: 0, wantErr: true, wantText: "SUDO_UID"},
		"direct root refused":           {env: map[string]string{}, uid: 0, wantErr: true, wantText: "root"},
		"real uid fallback when no env": {env: map[string]string{}, uid: 1000, want: 1000},
	} {
		t.Run(name, func(t *testing.T) {
			manager, _, _ := setupFixture(t)
			manager.Getuid = func() int { return tc.uid }
			manager.Getenv = func(key string) string { return tc.env[key] }
			got, err := manager.targetUID()
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), tc.wantText) {
					t.Fatalf("targetUID error = %v, want mention of %q", err, tc.wantText)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("targetUID = %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func TestInstallUsesPkexecUIDWhenSudoUIDAbsent(t *testing.T) {
	manager, paths, _ := setupFixture(t)
	manager.Getuid = func() int { return 0 }
	manager.Getenv = func(key string) string {
		if key == "PKEXEC_UID" {
			return "2345"
		}
		return ""
	}
	status, err := manager.Install(context.Background())
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if status.AllowedUID != 2345 {
		t.Fatalf("status allowed_uid = %d, want 2345", status.AllowedUID)
	}
	socket, err := os.ReadFile(paths.SocketUnit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(socket), "SocketUser=2345") {
		t.Fatalf("socket unit does not serve pkexec caller uid:\n%s", socket)
	}
	tmpfiles, err := os.ReadFile(paths.Tmpfiles)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tmpfiles), " 755 2345 - -") {
		t.Fatalf("tmpfiles entry does not use pkexec caller uid: %q", tmpfiles)
	}
	config, err := os.ReadFile(paths.Config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), `"allowed_uid":2345`) {
		t.Fatalf("config does not use pkexec caller uid: %s", config)
	}
}

func TestInstallRefusesForeignUnitAndRootTarget(t *testing.T) {
	manager, paths, _ := setupFixture(t)
	if err := os.MkdirAll(filepath.Dir(paths.ServiceUnit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ServiceUnit, []byte("[Unit]\nDescription=foreign\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Install(context.Background()); err == nil {
		t.Fatal("install overwrote a foreign unit")
	}

	manager, _, _ = setupFixture(t)
	manager.Getenv = func(string) string { return "" }
	manager.Getuid = func() int { return 0 }
	if _, err := manager.Install(context.Background()); err == nil {
		t.Fatal("install accepted root as the target user")
	}
}
