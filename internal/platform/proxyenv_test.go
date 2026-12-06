package platform

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type proxyEnvRunner struct {
	calls [][]string
	err   error
	// show is the previous user-manager environment returned by
	// `systemctl --user show-environment`.
	show string
	// track maintains env across set/unset-environment and serves it from
	// show-environment, so revert sees the values the apply actually set.
	track bool
	env   map[string]string
}

func (r *proxyEnvRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if r.err != nil {
		return "", r.err
	}
	verb := ""
	if len(args) > 1 {
		verb = args[1]
	}
	switch verb {
	case "show-environment":
		if r.track && r.show == "" {
			keys := make([]string, 0, len(r.env))
			for key := range r.env {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			lines := make([]string, 0, len(keys))
			for _, key := range keys {
				lines = append(lines, key+"="+r.env[key])
			}
			return strings.Join(lines, "\n"), nil
		}
		return r.show, nil
	case "set-environment":
		if r.track {
			if r.env == nil {
				r.env = map[string]string{}
			}
			for _, arg := range args[2:] {
				if i := strings.IndexByte(arg, '='); i > 0 {
					r.env[arg[:i]] = arg[i+1:]
				}
			}
		}
	case "unset-environment":
		if r.track {
			for _, key := range args[2:] {
				delete(r.env, key)
			}
		}
	}
	return "", nil
}

func proxyEnvLookPath(name string) (string, error) {
	if name == "systemctl" {
		return "/fake/bin/systemctl", nil
	}
	return "", errors.New("not found")
}

type proxyEnvFixture struct {
	manager *ProxyEnvManager
	runner  *proxyEnvRunner
	home    string
	config  string
	state   string
	values  ProxyEnvValues
}

func newProxyEnvFixture(t *testing.T) *proxyEnvFixture {
	t.Helper()
	home := t.TempDir()
	config := filepath.Join(home, ".config")
	state := filepath.Join(home, ".local", "state", "routelatch")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &proxyEnvRunner{track: true}
	targets := Targets{HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318"}
	values, err := ProxyEnvValuesFor(targets)
	if err != nil {
		t.Fatalf("values: %v", err)
	}
	return &proxyEnvFixture{
		manager: &ProxyEnvManager{
			Home: home, ConfigHome: config, StateDir: state, Runner: runner, LookPath: proxyEnvLookPath,
		},
		runner: runner,
		home:   home,
		config: config,
		state:  state,
		values: values,
	}
}

func (f *proxyEnvFixture) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *proxyEnvFixture) read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func TestProxyEnvApplyRevertRoundTripIsExact(t *testing.T) {
	f := newProxyEnvFixture(t)
	zshrc := filepath.Join(f.home, ".zshrc")
	bashrc := filepath.Join(f.home, ".bashrc")
	unrelatedEnv := filepath.Join(f.config, "environment.d", "50-other.conf")
	f.write(t, zshrc, "setopt auto_cd\n")
	f.write(t, bashrc, "alias ll='ls -l'") // deliberately no trailing newline
	f.write(t, unrelatedEnv, "OTHER=1\n")

	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !result.Inspection.Applied {
		t.Fatalf("apply did not derive an applied state: %+v", result.Inspection)
	}
	if len(f.runner.calls) != 2 {
		t.Fatalf("systemctl calls = %d, want show-environment then set-environment", len(f.runner.calls))
	}
	if got := f.runner.calls[0]; got[2] != "show-environment" {
		t.Fatalf("first systemctl call = %v, want show-environment", got)
	}
	call := f.runner.calls[1]
	if call[0] != "systemctl" || call[1] != "--user" || call[2] != "set-environment" {
		t.Fatalf("unexpected systemctl call: %v", call)
	}
	if len(call) != 3+len(ProxyEnvKeys()) {
		t.Fatalf("systemctl call carries %d keys, want %d", len(call)-3, len(ProxyEnvKeys()))
	}

	shellEnv := filepath.Join(f.config, "routelatch", "env.sh")
	envD := filepath.Join(f.config, "environment.d", ProxyEnvEnvironmentFile)
	shell := f.read(t, shellEnv)
	if !strings.HasPrefix(shell, ProxyEnvFileMarker) {
		t.Fatalf("env.sh does not start with the marker: %q", shell)
	}
	for _, want := range []string{
		"export HTTP_PROXY='http://127.0.0.1:8317'",
		"export http_proxy='http://127.0.0.1:8317'",
		"export ALL_PROXY='http://127.0.0.1:8317'",
		"export all_proxy='http://127.0.0.1:8317'",
		"export NO_PROXY='" + NoProxy + "'",
		"export no_proxy='" + NoProxy + "'",
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("env.sh missing %q:\n%s", want, shell)
		}
	}
	envFile := f.read(t, envD)
	if !strings.Contains(envFile, "HTTP_PROXY=http://127.0.0.1:8317\n") ||
		!strings.Contains(envFile, "no_proxy="+NoProxy+"\n") {
		t.Fatalf("environment.d missing both spellings:\n%s", envFile)
	}

	// A second apply is idempotent: the block is never duplicated and no file
	// is rewritten.
	second, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if second.Changed {
		t.Fatalf("idempotent re-apply rewrote a file")
	}
	if got := strings.Count(f.read(t, zshrc), proxyEnvBlockStart); got != 1 {
		t.Fatalf(".zshrc has %d blocks, want 1", got)
	}
	if got := strings.Count(f.read(t, bashrc), proxyEnvBlockStart); got != 1 {
		t.Fatalf(".bashrc has %d blocks, want 1", got)
	}
	if !second.Inspection.Applied {
		t.Fatalf("second apply lost applied state")
	}

	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if got := f.read(t, zshrc); got != "setopt auto_cd\n" {
		t.Fatalf(".zshrc was not restored byte-for-byte: %q", got)
	}
	if got := f.read(t, bashrc); got != "alias ll='ls -l'" {
		t.Fatalf(".bashrc was not restored byte-for-byte: %q", got)
	}
	if got := f.read(t, unrelatedEnv); got != "OTHER=1\n" {
		t.Fatalf("unrelated environment.d file changed: %q", got)
	}
	for _, path := range []string{shellEnv, envD} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s still exists after revert (err=%v)", path, err)
		}
	}
	if f.runner.calls[len(f.runner.calls)-1][2] != "unset-environment" {
		t.Fatalf("revert did not clear the user environment: %v", f.runner.calls)
	}
}

func TestProxyEnvCreatesOnlyProfileWhenNoRCFiles(t *testing.T) {
	f := newProxyEnvFixture(t)
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !result.Inspection.Applied {
		t.Fatalf("apply was not applied")
	}
	for _, name := range []string{".profile"} {
		if _, err := os.Stat(filepath.Join(f.home, name)); err != nil {
			t.Fatalf("%s was not created: %v", name, err)
		}
	}
	for _, name := range []string{".zshrc", ".bashrc", ".bash_profile"} {
		if _, err := os.Stat(filepath.Join(f.home, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s was created although only .profile is allowed (err=%v)", name, err)
		}
	}
	if got := strings.Count(f.read(t, filepath.Join(f.home, ".profile")), proxyEnvBlockStart); got != 1 {
		t.Fatalf(".profile block count = %d", got)
	}
}

func TestProxyEnvForeignShellEnvIsRefused(t *testing.T) {
	f := newProxyEnvFixture(t)
	shellEnv := filepath.Join(f.config, "routelatch", "env.sh")
	f.write(t, shellEnv, "export HTTP_PROXY=http://foreign.example:1\n")
	_, err := f.manager.Apply(context.Background(), f.values)
	var conflict *ProxyEnvConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("apply error = %v, want ProxyEnvConflict", err)
	}
	if conflict.Path != shellEnv {
		t.Fatalf("conflict path = %q", conflict.Path)
	}
	if got := f.read(t, shellEnv); got != "export HTTP_PROXY=http://foreign.example:1\n" {
		t.Fatalf("foreign env.sh was overwritten: %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.config, "environment.d", ProxyEnvEnvironmentFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("environment.d was written after a refused conflict")
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("systemctl was called after a refused conflict")
	}
}

func TestProxyEnvDriftIsDetected(t *testing.T) {
	f := newProxyEnvFixture(t)
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	shellEnv := filepath.Join(f.config, "routelatch", "env.sh")
	f.write(t, shellEnv, ProxyEnvFileMarker+"\nexport HTTP_PROXY='http://127.0.0.1:9999'\n")
	inspection, err := f.manager.Inspect(f.values)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	var shellDrift bool
	for _, file := range inspection.Files {
		if file.Path == shellEnv {
			if !file.Managed || !file.Drifted {
				t.Fatalf("env.sh state = %+v, want managed+drifted", file)
			}
			shellDrift = true
		}
	}
	if !shellDrift {
		t.Fatalf("env.sh not present in inspection: %+v", inspection.Files)
	}
	if !inspection.Applied {
		t.Fatalf("managed files must still count as applied while drifted")
	}
}

func TestProxyEnvSystemctlUnavailableIsOnlyANotice(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.manager.LookPath = func(string) (string, error) { return "", errors.New("not found") }
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply with a missing systemctl must not fail: %v", err)
	}
	if !strings.Contains(result.Notice, "systemd user environment") {
		t.Fatalf("notice = %q, want a systemd notice", result.Notice)
	}
	if !result.Inspection.Applied {
		t.Fatalf("files were not applied")
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("systemctl was called although it is unavailable")
	}
}

func TestProxyEnvSystemctlFailureIsOnlyANotice(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.runner.err = errors.New("no user bus")
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply with a failing systemctl must not fail: %v", err)
	}
	if !strings.Contains(result.Notice, "systemd user environment") {
		t.Fatalf("notice = %q", result.Notice)
	}
}

// MATERIAL 3: a whole file that is a symlink is refused at preflight, because
// apply would follow it while revert would remove the link and leave the
// managed content in the target.
func TestProxyEnvSymlinkedWholeFileIsRefused(t *testing.T) {
	for _, name := range []string{"shell-env", "environment.d"} {
		t.Run(name, func(t *testing.T) {
			f := newProxyEnvFixture(t)
			shellEnv := filepath.Join(f.config, "routelatch", "env.sh")
			envD := filepath.Join(f.config, "environment.d", ProxyEnvEnvironmentFile)
			target := filepath.Join(f.home, "dotfiles", "managed")
			f.write(t, target, ProxyEnvFileMarker+"\nexport HTTP_PROXY='http://127.0.0.1:1111'\n")
			link := shellEnv
			if name == "environment.d" {
				link = envD
			}
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}

			_, err := f.manager.Apply(context.Background(), f.values)
			var conflict *ProxyEnvConflict
			if !errors.As(err, &conflict) {
				t.Fatalf("apply error = %v, want ProxyEnvConflict", err)
			}
			if conflict.Path != link {
				t.Fatalf("conflict path = %q, want %q", conflict.Path, link)
			}
			info, err := os.Lstat(link)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				t.Fatal("symlink was replaced")
			}
			if got := f.read(t, target); !strings.Contains(got, "127.0.0.1:1111") {
				t.Fatalf("target was changed: %q", got)
			}
			if len(f.runner.calls) != 0 {
				t.Fatalf("systemctl was called after a refused symlink")
			}
		})
	}
}

// Rc files may stay symlink-followed: only our block is edited there, so apply
// and revert both change the target and leave the link itself alone.
func TestProxyEnvRCSymlinkKeepsLinkAndOnlyEditsBlock(t *testing.T) {
	f := newProxyEnvFixture(t)
	target := filepath.Join(f.home, "dotfiles", "zshrc")
	original := "setopt auto_cd\n"
	f.write(t, target, original)
	zshrc := filepath.Join(f.home, ".zshrc")
	if err := os.Symlink(target, zshrc); err != nil {
		t.Fatal(err)
	}

	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply through an rc symlink: %v", err)
	}
	info, err := os.Lstat(zshrc)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("rc symlink was replaced by a regular file")
	}
	if got := f.read(t, target); !strings.Contains(got, proxyEnvBlockStart) {
		t.Fatalf("target did not receive the block: %q", got)
	}

	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert through an rc symlink: %v", err)
	}
	info, err = os.Lstat(zshrc)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("revert removed the rc symlink")
	}
	if got := f.read(t, target); got != original {
		t.Fatalf("target was not restored byte-for-byte: %q", got)
	}
}

// BLOCKER 1: a revert with no prior apply must not invoke systemctl at all.
func TestProxyEnvBareRevertDoesNotTouchUserEnvironment(t *testing.T) {
	f := newProxyEnvFixture(t)
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("bare revert: %v", err)
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("bare revert called systemctl: %v", f.runner.calls)
	}
}

// BLOCKER 1: values that existed before apply are restored on revert, not
// blanked; keys that did not exist are unset.
func TestProxyEnvRevertRestoresPreviousUserEnvironmentValues(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.runner.env = map[string]string{
		"HTTP_PROXY": "http://user:secret@old.example:8080",
		"no_proxy":   "localhost",
		"OTHER":      "untouched",
	}
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	restore := filepath.Join(f.state, ProxyEnvRestoreFile)
	info, err := os.Stat(restore)
	if err != nil {
		t.Fatalf("restore point: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("restore point mode = %04o, want 0600", info.Mode().Perm())
	}
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}

	var setArgs, unsetArgs []string
	for _, call := range f.runner.calls {
		switch call[2] {
		case "set-environment":
			setArgs = append(setArgs, call[3:]...)
		case "unset-environment":
			unsetArgs = append(unsetArgs, call[3:]...)
		}
	}
	if !containsArg(setArgs, "HTTP_PROXY=http://user:secret@old.example:8080") ||
		!containsArg(setArgs, "no_proxy=localhost") {
		t.Fatalf("previous values were not restored: %v", setArgs)
	}
	if containsArg(setArgs, "OTHER=untouched") {
		t.Fatalf("an unrelated variable was restored: %v", setArgs)
	}
	for _, key := range []string{"HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if !containsArg(unsetArgs, key) {
			t.Fatalf("%s was not unset on revert: %v", key, unsetArgs)
		}
	}
	for _, key := range []string{"HTTP_PROXY", "no_proxy"} {
		if containsArg(unsetArgs, key) {
			t.Fatalf("a restored key was also unset: %s in %v", key, unsetArgs)
		}
	}
	if _, err := os.Stat(restore); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore point still exists after a successful revert (err=%v)", err)
	}
}

// BLOCKER 1: with no pre-existing values, revert unsets the keys RouteLatch
// set and never calls set-environment.
func TestProxyEnvRevertUnsetsKeysThatHadNoPreviousValue(t *testing.T) {
	f := newProxyEnvFixture(t)
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	beforeRevert := len(f.runner.calls)
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	revertCalls := f.runner.calls[beforeRevert:]
	if len(revertCalls) != 2 || revertCalls[0][2] != "show-environment" || revertCalls[1][2] != "unset-environment" {
		t.Fatalf("revert calls = %v, want show-environment then one unset-environment", revertCalls)
	}
	if got := revertCalls[1][3:]; len(got) != len(ProxyEnvKeys()) {
		t.Fatalf("unset keys = %v, want all %d", got, len(ProxyEnvKeys()))
	}
}

// FIX 3: a key the user changed by hand after apply is left untouched and only
// named in the notice; the other managed keys are still cleared.
func TestProxyEnvRevertLeavesHandChangedKeyAlone(t *testing.T) {
	f := newProxyEnvFixture(t)
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	f.runner.env["HTTP_PROXY"] = "http://hand.example:9"
	before := len(f.runner.calls)
	result, err := f.manager.Revert(context.Background())
	if err != nil {
		t.Fatalf("revert: %v", err)
	}
	if got := f.runner.env["HTTP_PROXY"]; got != "http://hand.example:9" {
		t.Fatalf("hand-changed HTTP_PROXY = %q, want it left alone", got)
	}
	for _, key := range ProxyEnvKeys() {
		if key == "HTTP_PROXY" {
			continue
		}
		if value, ok := f.runner.env[key]; ok {
			t.Fatalf("managed %s survived revert with %q", key, value)
		}
	}
	if !strings.Contains(result.Notice, "HTTP_PROXY") {
		t.Fatalf("revert notice does not name the hand-changed key: %q", result.Notice)
	}
	if strings.Contains(result.Notice, "hand.example") {
		t.Fatalf("revert notice leaked the hand-changed value: %q", result.Notice)
	}
	for _, call := range f.runner.calls[before:] {
		if len(call) > 2 && call[2] == "unset-environment" && containsArg(call[3:], "HTTP_PROXY") {
			t.Fatalf("revert unset a hand-changed key: %v", call)
		}
	}
	if _, err := os.Stat(filepath.Join(f.state, ProxyEnvRestoreFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore point still exists after revert (err=%v)", err)
	}
}

// FIX 2: a truncated restore point from a crash mid-write is treated as absent
// and rewritten instead of blocking the user-manager layer forever.
func TestProxyEnvCorruptRestorePointIsRewritten(t *testing.T) {
	f := newProxyEnvFixture(t)
	restore := filepath.Join(f.state, ProxyEnvRestoreFile)
	f.write(t, restore, `{"previous":{"HTTP_PROXY":"http://old.example:1"`)
	f.runner.env = map[string]string{"HTTP_PROXY": "http://old.example:1"}
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply with a corrupt restore point: %v", err)
	}
	if strings.Contains(result.Notice, "restore point") {
		t.Fatalf("apply refused the corrupt restore point: %q", result.Notice)
	}
	point, exists, err := f.manager.readRestorePoint()
	if err != nil || !exists {
		t.Fatalf("restore point was not rewritten (exists=%t err=%v)", exists, err)
	}
	if got := point.Previous["HTTP_PROXY"]; got != "http://old.example:1" {
		t.Fatalf("rewritten previous HTTP_PROXY = %q", got)
	}
	if got := point.Applied["HTTP_PROXY"]; got != f.values.HTTPProxy {
		t.Fatalf("rewritten applied HTTP_PROXY = %q", got)
	}
	raw := f.read(t, restore)
	if !json.Valid([]byte(raw)) {
		t.Fatalf("restore point is still not valid JSON: %q", raw)
	}
}

// FIX 2: a later apply refreshes the recorded set values without overwriting the
// original previous values a valid point owns.
func TestProxyEnvReapplyKeepsPreviousValues(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.runner.env = map[string]string{"HTTP_PROXY": "http://old.example:1"}
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	other, err := ProxyEnvValuesFor(Targets{HTTPListen: "127.0.0.1:9317", SOCKSListen: "127.0.0.1:9318"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.Apply(context.Background(), other); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	point, exists, err := f.manager.readRestorePoint()
	if err != nil || !exists {
		t.Fatalf("restore point (exists=%t err=%v)", exists, err)
	}
	if got := point.Previous["HTTP_PROXY"]; got != "http://old.example:1" {
		t.Fatalf("second apply overwrote previous HTTP_PROXY = %q", got)
	}
	if got := point.Applied["HTTP_PROXY"]; got != other.HTTPProxy {
		t.Fatalf("second apply did not record the new value: %q", got)
	}
}

// A failed show-environment means the user bus is absent: the file layer still
// applies and the live environment is not guessed at.
func TestProxyEnvShowEnvironmentFailureStillAppliesFiles(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.runner.err = errors.New("no user bus")
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply with no user bus must not fail: %v", err)
	}
	if !result.Inspection.Applied {
		t.Fatalf("files were not applied")
	}
	if !strings.Contains(result.Notice, "systemd user environment") {
		t.Fatalf("notice = %q", result.Notice)
	}
	for _, call := range f.runner.calls {
		if call[2] == "set-environment" {
			t.Fatalf("set-environment ran without a restore point: %v", call)
		}
	}
	if _, err := os.Stat(filepath.Join(f.state, ProxyEnvRestoreFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a restore point was written after a failed read (err=%v)", err)
	}
}

// MATERIAL 2: a failure at the rc step undoes the whole-file writes instead of
// leaving a half-applied environment.
func TestProxyEnvPartialApplyRollsBackEarlierWrites(t *testing.T) {
	f := newProxyEnvFixture(t)
	profile := filepath.Join(f.home, ".profile")
	f.manager.WriteFile = func(path string, content []byte) error {
		if path == profile {
			return errors.New("injected rc write failure")
		}
		return writeManagedFile(path, content)
	}
	_, err := f.manager.Apply(context.Background(), f.values)
	if err == nil || !strings.Contains(err.Error(), "injected rc write failure") {
		t.Fatalf("apply error = %v, want the injected failure", err)
	}
	for _, path := range []string{
		filepath.Join(f.config, "routelatch", "env.sh"),
		filepath.Join(f.config, "environment.d", ProxyEnvEnvironmentFile),
		profile,
	} {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("%s remains after a failed apply (err=%v)", path, statErr)
		}
	}
	if len(f.runner.calls) != 0 {
		t.Fatalf("systemctl ran after a failed file write: %v", f.runner.calls)
	}
}

// MATERIAL 2 variant: a file that already existed is restored, not deleted.
func TestProxyEnvPartialApplyRestoresAnExistingRcFile(t *testing.T) {
	f := newProxyEnvFixture(t)
	zshrc := filepath.Join(f.home, ".zshrc")
	original := "setopt auto_cd\n"
	f.write(t, zshrc, original)
	f.manager.WriteFile = func(path string, content []byte) error {
		if path == zshrc && strings.Contains(string(content), proxyEnvBlockStart) {
			return errors.New("injected rc write failure")
		}
		return writeManagedFile(path, content)
	}
	if _, err := f.manager.Apply(context.Background(), f.values); err == nil {
		t.Fatal("apply succeeded despite the injected failure")
	}
	if got := f.read(t, zshrc); got != original {
		t.Fatalf(".zshrc was not restored: %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.config, "routelatch", "env.sh")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("env.sh was not rolled back (err=%v)", err)
	}
}

// MINOR 4: a relative XDG_CONFIG_HOME falls back to ~/.config, matching the
// XDG rule desktopentry.DataBase already applies.
func TestProxyEnvRelativeXDGConfigHomeFallsBack(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.manager.ConfigHome = "relative/config"
	paths := f.manager.Paths()
	if paths.ShellEnv != filepath.Join(f.home, ".config", "routelatch", "env.sh") {
		t.Fatalf("shell env path = %q", paths.ShellEnv)
	}
	if paths.EnvironmentD != filepath.Join(f.home, ".config", "environment.d", ProxyEnvEnvironmentFile) {
		t.Fatalf("environment.d path = %q", paths.EnvironmentD)
	}
}

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestProxyEnvIncompleteBlockIsAConflict(t *testing.T) {
	f := newProxyEnvFixture(t)
	zshrc := filepath.Join(f.home, ".zshrc")
	original := "setopt auto_cd\n" + proxyEnvBlockStart + "\n"
	f.write(t, zshrc, original)
	_, err := f.manager.Apply(context.Background(), f.values)
	var conflict *ProxyEnvConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("apply error = %v, want ProxyEnvConflict", err)
	}
	if got := f.read(t, zshrc); got != original {
		t.Fatalf("incomplete block was modified: %q", got)
	}
}

func TestProxyEnvKeysAndValuesMatchTheLauncherBuilder(t *testing.T) {
	targets := Targets{HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318"}
	values, err := ProxyEnvValuesFor(targets)
	if err != nil {
		t.Fatal(err)
	}
	built, err := BuildProxyEnvironment(nil, targets)
	if err != nil {
		t.Fatal(err)
	}
	pairs := map[string]string{}
	for _, entry := range built {
		if i := strings.IndexByte(entry, '='); i > 0 {
			pairs[entry[:i]] = entry[i+1:]
		}
	}
	for _, pair := range values.assignments() {
		if pairs[pair[0]] != pair[1] {
			t.Fatalf("%s = %q, launcher builder has %q", pair[0], pair[1], pairs[pair[0]])
		}
	}
	if len(values.Environment()) != 8 {
		t.Fatalf("environment carries %d keys, want 8", len(values.Environment()))
	}
}

// D66: enabling socks re-renders every managed surface while the env is
// applied, updates the restore point's applied map, and reverts a previous
// socks5 ALL_PROXY value instead of leaving the RouteLatch one behind.
func TestProxyEnvSOCKSAllProxyRendersAndToggles(t *testing.T) {
	f := newProxyEnvFixture(t)
	httpTargets := Targets{HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318"}
	socksTargets := httpTargets
	socksTargets.SOCKSAllProxy = true
	plain, err := ProxyEnvValuesFor(httpTargets)
	if err != nil {
		t.Fatal(err)
	}
	socks, err := ProxyEnvValuesFor(socksTargets)
	if err != nil {
		t.Fatal(err)
	}
	shellEnv := filepath.Join(f.config, "routelatch", "env.sh")

	if _, err := f.manager.Apply(context.Background(), plain); err != nil {
		t.Fatalf("default apply: %v", err)
	}
	if got := f.read(t, shellEnv); !strings.Contains(got, "export ALL_PROXY='http://127.0.0.1:8317'") {
		t.Fatalf("default ALL_PROXY is not the HTTP listener:\n%s", got)
	}

	changed, err := f.manager.Apply(context.Background(), socks)
	if err != nil {
		t.Fatalf("socks apply: %v", err)
	}
	if !changed.Changed {
		t.Fatal("enabling socks did not rewrite the managed files")
	}
	shell := f.read(t, shellEnv)
	for _, want := range []string{
		"export HTTP_PROXY='http://127.0.0.1:8317'",
		"export HTTPS_PROXY='http://127.0.0.1:8317'",
		"export ALL_PROXY='socks5h://127.0.0.1:8318'",
		"export all_proxy='socks5h://127.0.0.1:8318'",
		"export http_proxy='http://127.0.0.1:8317'",
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("socks env.sh missing %q:\n%s", want, shell)
		}
	}
	envD := f.read(t, filepath.Join(f.config, "environment.d", ProxyEnvEnvironmentFile))
	if !strings.Contains(envD, "ALL_PROXY=socks5h://127.0.0.1:8318\n") ||
		!strings.Contains(envD, "HTTP_PROXY=http://127.0.0.1:8317\n") {
		t.Fatalf("socks environment.d was not rendered:\n%s", envD)
	}

	// The restore point must carry the new ALL_PROXY value, not a stale one.
	raw, err := os.ReadFile(filepath.Join(f.state, ProxyEnvRestoreFile))
	if err != nil {
		t.Fatal(err)
	}
	var point struct {
		Applied map[string]string `json:"applied"`
	}
	if err := json.Unmarshal(raw, &point); err != nil {
		t.Fatal(err)
	}
	if point.Applied["ALL_PROXY"] != "socks5h://127.0.0.1:8318" ||
		point.Applied["HTTP_PROXY"] != "http://127.0.0.1:8317" {
		t.Fatalf("restore point applied map = %v", point.Applied)
	}

	// A second apply with the same preference is idempotent.
	second, err := f.manager.Apply(context.Background(), socks)
	if err != nil {
		t.Fatalf("second socks apply: %v", err)
	}
	if second.Changed {
		t.Fatal("an idempotent socks re-apply rewrote a file")
	}

	// Turning it off restores every value exactly.
	if _, err := f.manager.Apply(context.Background(), plain); err != nil {
		t.Fatalf("disable apply: %v", err)
	}
	shell = f.read(t, shellEnv)
	if strings.Contains(shell, "socks5h://") {
		t.Fatalf("socks value survived the toggle off:\n%s", shell)
	}
	if !strings.Contains(shell, "export ALL_PROXY='http://127.0.0.1:8317'") {
		t.Fatalf("ALL_PROXY was not restored to HTTP:\n%s", shell)
	}
}

func TestProxyEnvRevertRestoresPreviousSOCKSAllProxy(t *testing.T) {
	f := newProxyEnvFixture(t)
	f.runner.env = map[string]string{
		"ALL_PROXY": "socks5://old.example:1080",
		"all_proxy": "socks5://old.example:1080",
	}
	targets := Targets{
		HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318", SOCKSAllProxy: true,
	}
	values, err := ProxyEnvValuesFor(targets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.Apply(context.Background(), values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	beforeRevert := len(f.runner.calls)
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	restored := false
	for _, call := range f.runner.calls[beforeRevert:] {
		if len(call) > 2 && call[2] == "set-environment" {
			for _, arg := range call[3:] {
				if arg == "ALL_PROXY=socks5://old.example:1080" {
					restored = true
				}
				if strings.Contains(arg, "socks5h://127.0.0.1:8318") {
					t.Fatalf("revert left the RouteLatch SOCKS value behind: %v", call)
				}
			}
		}
	}
	if !restored {
		t.Fatalf("revert did not restore the previous ALL_PROXY value: %v", f.runner.calls)
	}
}
