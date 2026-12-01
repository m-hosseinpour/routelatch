package desktopentry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

const testExecutable = "/opt/Route Latch/bin/routelatch"

func testManager(t *testing.T) (*Manager, string) {
	t.Helper()
	base := t.TempDir()
	return &Manager{DataBase: base, Executable: testExecutable}, filepath.Join(base, "applications", Filename)
}

func expectConflict(t *testing.T, err error) {
	t.Helper()
	var opErr *control.OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("error = %v, want OpError", err)
	}
	if opErr.Exit != contract.ExitConflict {
		t.Fatalf("exit = %d, want %d (%v)", opErr.Exit, contract.ExitConflict, err)
	}
}

func TestDesktopEntryContent(t *testing.T) {
	raw, err := DesktopEntry("/usr/bin/routelatch")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		"[Desktop Entry]\n",
		"Type=Application\n",
		"Name=RouteLatch\n",
		"Comment=Send approved destinations through a proxy pool\n",
		`Exec="/usr/bin/routelatch" run` + "\n",
		"Icon=routelatch\n",
		"Terminal=false\n",
		"StartupNotify=false\n",
		"Categories=Network;\n",
		MarkerKey + "\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("entry is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "NoDisplay") {
		t.Errorf("menu entry carries NoDisplay:\n%s", text)
	}
	if strings.Contains(text, "Autostart") || strings.Contains(text, "X-GNOME-Autostart") {
		t.Errorf("menu entry carries an autostart key:\n%s", text)
	}
	if !strings.HasSuffix(text, "\n") {
		t.Fatal("entry has no trailing newline")
	}
}

func TestDesktopEntryRequiresAbsoluteExecutable(t *testing.T) {
	for _, exe := range []string{"", "relative/path"} {
		if _, err := DesktopEntry(exe); err == nil {
			t.Fatalf("DesktopEntry(%q) accepted a non-absolute path", exe)
		}
	}
	if _, err := DesktopEntry("/a\nb"); err == nil {
		t.Fatal("a control character was accepted")
	}
}

func TestDataBase(t *testing.T) {
	lookup := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	if got, err := DataBase(lookup(map[string]string{"XDG_DATA_HOME": "/data/home"}), "/home/user"); err != nil || got != "/data/home" {
		t.Fatalf("XDG_DATA_HOME base = %q, %v", got, err)
	}
	if got, err := DataBase(lookup(map[string]string{"XDG_DATA_HOME": "relative"}), "/home/user"); err != nil || got != "/home/user/.local/share" {
		t.Fatalf("fallback base = %q, %v", got, err)
	}
	if _, err := DataBase(lookup(nil), ""); err == nil {
		t.Fatal("missing home and XDG_DATA_HOME was accepted")
	}
}

func TestInstallStatusRemoveRoundTrip(t *testing.T) {
	m, path := testManager(t)
	ctx := context.Background()

	before, err := m.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Present || before.Managed || before.Path != path || before.Exec != testExecutable {
		t.Fatalf("initial status = %+v", before)
	}

	installed, err := m.Install(ctx)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if !installed.Present || !installed.Managed || installed.Path != path || installed.Exec != testExecutable {
		t.Fatalf("install status = %+v", installed)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `Exec="`+testExecutable+`" run`) {
		t.Fatalf("entry = %s", raw)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("file mode = %04o, want 0644", info.Mode().Perm())
	}

	// A second install is idempotent and leaves the same file in place.
	again, err := m.Install(ctx)
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if !again.Present || !again.Managed {
		t.Fatalf("second install status = %+v", again)
	}
	if got, _ := os.ReadFile(path); string(got) != string(raw) {
		t.Fatal("second install rewrote different content")
	}

	status, err := m.Status(ctx)
	if err != nil || !status.Present || !status.Managed {
		t.Fatalf("status after install = %+v, %v", status, err)
	}

	removed, err := m.Remove(ctx)
	if err != nil {
		t.Fatalf("remove: %v", err)
	}
	if removed.Present || removed.Managed {
		t.Fatalf("remove status = %+v", removed)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("entry still exists after remove: %v", err)
	}
	// Removing a missing entry is a successful no-op.
	if _, err := m.Remove(ctx); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

func TestInstallRefusesForeignFile(t *testing.T) {
	m, path := testManager(t)
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := "[Desktop Entry]\nType=Application\nExec=/usr/bin/other\n"
	if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := m.Install(ctx); err == nil {
		t.Fatal("install overwrote a foreign entry")
	} else {
		expectConflict(t, err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != foreign {
		t.Fatalf("foreign entry changed to %q", raw)
	}
	status, err := m.Status(ctx)
	if err != nil || !status.Present || status.Managed {
		t.Fatalf("foreign status = %+v, %v", status, err)
	}
	if _, err := m.Remove(ctx); err == nil {
		t.Fatal("remove deleted a foreign entry")
	} else {
		expectConflict(t, err)
	}
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("foreign entry was removed: %v", err)
	}
}
