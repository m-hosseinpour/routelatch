package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/platform"
)

type envTestRunner struct {
	calls [][]string
	err   error
	show  string
	// track maintains env across set/unset-environment and serves it from
	// show-environment, so a revert sees the values the apply actually set.
	track bool
	env   map[string]string
}

func (r *envTestRunner) Output(_ context.Context, name string, args ...string) (string, error) {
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

type envTestFixture struct {
	svc    *Service
	runner *envTestRunner
	home   string
	state  string
}

func newEnvTestService(t *testing.T) *envTestFixture {
	t.Helper()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	home := t.TempDir()
	runner := &envTestRunner{}
	svc.proxyEnv = &platform.ProxyEnvManager{
		Home: home, ConfigHome: filepath.Join(home, ".config"), StateDir: paths.StateDir, Runner: runner,
		LookPath: func(name string) (string, error) {
			if name == "systemctl" {
				return "/fake/systemctl", nil
			}
			return "", errors.New("not found")
		},
	}
	svc.httpAddr = "127.0.0.1:8317"
	svc.socksAddr = "127.0.0.1:8318"
	svc.listenersOpen = true
	svc.systemProxyFilesPresent = func() bool { return false }
	return &envTestFixture{svc: svc, runner: runner, home: home, state: paths.StateDir}
}

func (f *envTestFixture) env(t *testing.T, req Request) EnvStateData {
	t.Helper()
	raw, err := f.svc.Handle(context.Background(), req)
	if err != nil {
		t.Fatalf("%s: %v", req.Op, err)
	}
	data, ok := raw.(EnvStateData)
	if !ok {
		t.Fatalf("%s returned %T", req.Op, raw)
	}
	return data
}

func (f *envTestFixture) shellEnv() string {
	return filepath.Join(f.home, ".config", "routelatch", "env.sh")
}

func TestEnvStatusSetRoundTripAndPersistence(t *testing.T) {
	f := newEnvTestService(t)
	status := f.env(t, Request{Op: OpEnvStatus})
	if status.Mode != contract.ProxyEnvAuto || !status.FollowDesktop {
		t.Fatalf("default status = %+v, want auto/follow", status)
	}
	if status.Applied {
		t.Fatalf("default status claims applied")
	}
	if len(status.Files) != 10 {
		t.Fatalf("files = %d, want 2 whole files + 4 rc candidates + 4 user-tool entries", len(status.Files))
	}
	if len(status.Keys) != len(platform.ProxyEnvKeys()) {
		t.Fatalf("keys = %v", status.Keys)
	}

	on := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if !on.Applied || on.Mode != contract.ProxyEnvOn || on.AppliedAt == "" {
		t.Fatalf("env on = %+v", on)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("env.sh was not written: %v", err)
	}
	snap := f.svc.Snapshot()
	if snap.State.ProxyEnv.Mode != contract.ProxyEnvOn {
		t.Fatalf("persisted mode = %q", snap.State.ProxyEnv.Mode)
	}
	if snap.State.ProxyEnv.AppliedAt.IsZero() {
		t.Fatalf("applied time was not persisted")
	}
	// A different store handle sees the same persisted preference.
	reloaded, err := f.svc.Store().Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.State.ProxyEnv.Mode != contract.ProxyEnvOn {
		t.Fatalf("reloaded mode = %q", reloaded.State.ProxyEnv.Mode)
	}

	off := f.env(t, Request{Op: OpEnvSet, Mode: "off"})
	if off.Applied || off.Mode != contract.ProxyEnvOff || off.AppliedAt != "" {
		t.Fatalf("env off = %+v", off)
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("env.sh still exists after off (err=%v)", err)
	}

	auto := f.env(t, Request{Op: OpEnvSet, Mode: "auto"})
	if auto.Mode != contract.ProxyEnvAuto || !auto.FollowDesktop || auto.Applied {
		t.Fatalf("env auto = %+v", auto)
	}
}

func TestEnvAutoFollowsDesktopTransitions(t *testing.T) {
	svc, fake := gnomeDesktopService(t)
	fixture := newEnvTestService(t)
	// Reuse the desktop-enabled service so the fake gsettings adapter and the
	// fake home are both in place.
	svc.proxyEnv = fixture.svc.proxyEnv
	if got := svc.Snapshot().State.ProxyEnv.Mode; got != contract.ProxyEnvAuto {
		t.Fatalf("initial env mode = %q", got)
	}

	raw, err := svc.Handle(context.Background(), Request{Op: OpDesktopSet})
	if err != nil {
		t.Fatalf("desktop set: %v", err)
	}
	if data := raw.(DesktopData); !data.Applied {
		t.Fatalf("desktop set did not apply")
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".config", "routelatch", "env.sh")); err != nil {
		t.Fatalf("auto did not apply the environment after desktop set: %v", err)
	}

	if _, err := svc.Handle(context.Background(), Request{Op: OpDesktopRestore}); err != nil {
		t.Fatalf("desktop restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".config", "routelatch", "env.sh")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("auto did not revert after desktop restore (err=%v)", err)
	}

	// Clear is the other desktop transition that must revert in auto mode.
	if _, err := svc.Handle(context.Background(), Request{Op: OpDesktopSet}); err != nil {
		t.Fatalf("desktop set again: %v", err)
	}
	if _, err := svc.Handle(context.Background(), Request{Op: OpDesktopClear}); err != nil {
		t.Fatalf("desktop clear: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.home, ".config", "routelatch", "env.sh")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("auto did not revert after desktop clear (err=%v)", err)
	}
	_ = fake
}

func TestEnvExplicitOnIsNotOverriddenByDesktop(t *testing.T) {
	f := newEnvTestService(t)
	if got := f.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	f.svc.desktopProxyEnvLocked(context.Background(), false)
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("explicit on was reverted by a desktop reconcile: %v", err)
	}
	// A real desktop transition must leave the explicit on files alone too.
	svc, _ := gnomeDesktopService(t)
	svc.proxyEnv = f.svc.proxyEnv
	if _, err := svc.Handle(context.Background(), Request{Op: OpEnvSet, Mode: "on"}); err != nil {
		t.Fatalf("env on: %v", err)
	}
	if _, err := svc.Handle(context.Background(), Request{Op: OpDesktopSet}); err != nil {
		t.Fatalf("desktop set: %v", err)
	}
	if _, err := svc.Handle(context.Background(), Request{Op: OpDesktopRestore}); err != nil {
		t.Fatalf("desktop restore: %v", err)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("explicit on was reverted by desktop restore: %v", err)
	}
}

func TestEnvRevertsOnStopAndShutdown(t *testing.T) {
	f := newEnvTestService(t)
	if got := f.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpMode, Mode: "stopped"}); err != nil {
		t.Fatalf("mode stopped: %v", err)
	}
	if f.svc.listenersOpen {
		t.Fatalf("listenersOpen is still true after stopped")
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stopped did not revert the environment (err=%v)", err)
	}
	status := f.env(t, Request{Op: OpEnvStatus})
	if status.Applied {
		t.Fatalf("status claims applied after stopped")
	}
	if !strings.Contains(status.Notice, "no traffic listener") {
		t.Fatalf("stopped notice = %q", status.Notice)
	}

	other := newEnvTestService(t)
	if got := other.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	if err := other.svc.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(other.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("graceful shutdown did not revert the environment (err=%v)", err)
	}
}

func TestEnvNoOpWhenListenersClosed(t *testing.T) {
	f := newEnvTestService(t)
	f.svc.listenersOpen = false
	result := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if result.Applied {
		t.Fatalf("env on applied while listeners were closed")
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("files were written while listeners were closed (err=%v)", err)
	}
	if !strings.Contains(result.Notice, "no traffic listener") {
		t.Fatalf("notice = %q", result.Notice)
	}
	if f.svc.Snapshot().State.ProxyEnv.Mode != contract.ProxyEnvOn {
		t.Fatalf("the wish was not persisted")
	}
}

func TestEnvImplicitRevertLeavesUnrecordedFilesAlone(t *testing.T) {
	f := newEnvTestService(t)
	values, err := platform.ProxyEnvValuesFor(platform.Targets{
		HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.proxyEnv.Apply(context.Background(), values); err != nil {
		t.Fatalf("seed apply: %v", err)
	}
	// This state is auto with no recorded apply (for example a fresh temp data
	// dir or a second instance). Starting it must not strip files it does not
	// own, and no systemctl call is made.
	before := len(f.runner.calls)
	if _, err := f.svc.reconcileProxyEnvLocked(context.Background(), false, "start"); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("an implicit revert removed files this state never applied: %v", err)
	}
	if len(f.runner.calls) != before {
		t.Fatalf("implicit revert called systemctl")
	}
}

func TestEnvStatusShowsDrift(t *testing.T) {
	f := newEnvTestService(t)
	if got := f.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	if err := os.WriteFile(f.shellEnv(), []byte(platform.ProxyEnvFileMarker+"\nexport HTTP_PROXY='http://127.0.0.1:9999'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status := f.env(t, Request{Op: OpEnvStatus})
	if !status.Applied {
		t.Fatalf("managed files must still count as applied")
	}
	drifted := false
	for _, file := range status.Files {
		if file.Drifted {
			drifted = true
		}
	}
	if !drifted {
		t.Fatalf("status did not report drift: %+v", status.Files)
	}
	if !strings.Contains(status.Notice, "changed outside RouteLatch") {
		t.Fatalf("drift notice = %q", status.Notice)
	}
}

func TestEnvForeignShellEnvIsAConflictNotice(t *testing.T) {
	f := newEnvTestService(t)
	if err := os.MkdirAll(filepath.Dir(f.shellEnv()), 0o700); err != nil {
		t.Fatal(err)
	}
	original := "export HTTP_PROXY=http://foreign.example:1\n"
	if err := os.WriteFile(f.shellEnv(), []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	result := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if result.Applied {
		t.Fatalf("a foreign env.sh was reported as applied")
	}
	if !strings.Contains(result.Notice, "without RouteLatch markers") {
		t.Fatalf("conflict notice = %q", result.Notice)
	}
	raw, err := os.ReadFile(f.shellEnv())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != original {
		t.Fatalf("foreign env.sh was overwritten: %q", raw)
	}
	status := f.env(t, Request{Op: OpEnvStatus})
	if !strings.Contains(status.Notice, "without RouteLatch markers") {
		t.Fatalf("status lost the conflict reason: %q", status.Notice)
	}
}

func TestEnvInvalidModeIsUsage(t *testing.T) {
	f := newEnvTestService(t)
	_, err := f.svc.Handle(context.Background(), Request{Op: OpEnvSet, Mode: "always"})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
		t.Fatalf("invalid env mode error = %v, want usage", err)
	}
	if f.svc.Snapshot().State.ProxyEnv.Mode != contract.ProxyEnvAuto {
		t.Fatalf("invalid mode changed the persisted value")
	}
}

// BLOCKER 1: the restore point may hold a credential-bearing proxy URL. Status
// may name the recorded variables but must never expose their values.
func TestEnvStatusNeverLeaksRestorePointValues(t *testing.T) {
	f := newEnvTestService(t)
	f.runner.show = "HTTP_PROXY=http://user:supersecret@old.example:8080\nhttps_proxy=http://user:supersecret@old.example:8080\n"
	if got := f.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	status := f.env(t, Request{Op: OpEnvStatus})
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"supersecret", "old.example", ":8080"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("status leaked a restore-point value %q: %s", secret, raw)
		}
	}
	if !strings.Contains(status.Notice, "restore point") {
		t.Fatalf("status did not mention the restore point: %q", status.Notice)
	}
	for _, key := range []string{"HTTP_PROXY", "https_proxy"} {
		if !strings.Contains(status.Notice, key) {
			t.Fatalf("status notice does not name %s: %q", key, status.Notice)
		}
	}
}

// MATERIAL 2: a failed rc write leaves no managed file, records no apply, and a
// later stop therefore performs no revert.
func TestEnvPartialApplyFailureLeavesNothingForStopToRevert(t *testing.T) {
	f := newEnvTestService(t)
	f.svc.proxyEnv.WriteFile = func(path string, content []byte) error {
		if strings.HasSuffix(path, ".profile") {
			return errors.New("injected rc write failure")
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return os.WriteFile(path, content, 0o600)
	}
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpEnvSet, Mode: "on"}); err == nil {
		t.Fatal("env on succeeded despite the injected rc failure")
	}
	for _, path := range []string{
		f.shellEnv(),
		filepath.Join(f.home, ".config", "environment.d", platform.ProxyEnvEnvironmentFile),
		filepath.Join(f.home, ".profile"),
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s remains after the failed apply (err=%v)", path, err)
		}
	}
	if !f.svc.Snapshot().State.ProxyEnv.AppliedAt.IsZero() {
		t.Fatal("a failed apply recorded an applied time")
	}
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpMode, Mode: "stopped"}); err != nil {
		t.Fatalf("mode stopped: %v", err)
	}
	for _, call := range f.runner.calls {
		if len(call) > 2 && call[2] == "unset-environment" {
			t.Fatalf("stop reverted an environment that was never applied: %v", call)
		}
	}
}

// FIX 1: if the applied-time persist fails after Apply succeeded, the live
// files and user-manager values are rolled back, so a later stop has nothing to
// revert and new processes are not left pointing at a closed listener.
func TestEnvPersistFailureRollsBackApply(t *testing.T) {
	f := newEnvTestService(t)
	f.runner.track = true
	statePath := f.svc.paths.State
	var savedState []byte
	var sabotageErr error
	sabotaged := false
	f.svc.proxyEnv.WriteFile = func(path string, content []byte) error {
		if !sabotaged {
			sabotaged = true
			savedState, sabotageErr = os.ReadFile(statePath)
			if sabotageErr == nil {
				sabotageErr = os.Remove(statePath)
			}
			if sabotageErr == nil {
				sabotageErr = os.Mkdir(statePath, 0o700)
			}
			if sabotageErr != nil {
				return sabotageErr
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return os.WriteFile(path, content, 0o600)
	}
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpEnvSet, Mode: "on"}); err == nil {
		t.Fatal("env on succeeded although the applied time could not be saved")
	}
	if !sabotaged || sabotageErr != nil {
		t.Fatalf("persist failure was not injected (sabotaged=%t err=%v)", sabotaged, sabotageErr)
	}
	for _, path := range []string{
		f.shellEnv(),
		filepath.Join(f.home, ".config", "environment.d", platform.ProxyEnvEnvironmentFile),
	} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s survived the rollback (err=%v)", path, err)
		}
	}
	profile := filepath.Join(f.home, ".profile")
	if content, err := os.ReadFile(profile); err == nil {
		if strings.Contains(string(content), "# >>> RouteLatch proxy environment >>>") {
			t.Fatalf("the managed block survived the rollback: %q", content)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read .profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.state, platform.ProxyEnvRestoreFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore point survived the rollback (err=%v)", err)
	}
	for key := range f.runner.env {
		t.Fatalf("user-manager variable %s survived the rollback", key)
	}
	if !f.svc.Snapshot().State.ProxyEnv.AppliedAt.IsZero() {
		t.Fatal("a failed persist recorded an applied time in memory")
	}
	// Restore the state file so the later stop can run, then prove it does not
	// revert the already-rolled-back environment a second time.
	if err := os.RemoveAll(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, savedState, 0o600); err != nil {
		t.Fatal(err)
	}
	unsetBefore := countUnsetCalls(f.runner.calls)
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpMode, Mode: "stopped"}); err != nil {
		t.Fatalf("mode stopped: %v", err)
	}
	if got := countUnsetCalls(f.runner.calls); got != unsetBefore {
		t.Fatalf("stop issued %d extra unset-environment calls after the rollback", got-unsetBefore)
	}
}

func countUnsetCalls(calls [][]string) int {
	n := 0
	for _, call := range calls {
		if len(call) > 2 && call[2] == "unset-environment" {
			n++
		}
	}
	return n
}

// COVERAGE: a clean shutdown reverts the files, and the next process start with
// the saved mode re-applies them.
func TestEnvStartAfterShutdownReapplies(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	httpAddr, socksAddr := freePair(t)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.HTTPListen, cfg.SOCKSListen = httpAddr, socksAddr
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	newManager := func(runner *envTestRunner) *platform.ProxyEnvManager {
		return &platform.ProxyEnvManager{
			Home: home, ConfigHome: filepath.Join(home, ".config"), StateDir: paths.StateDir, Runner: runner,
			LookPath: func(name string) (string, error) {
				if name == "systemctl" {
					return "/fake/systemctl", nil
				}
				return "", errors.New("not found")
			},
		}
	}
	first := newTestService(t, st, paths)
	first.proxyEnv = newManager(&envTestRunner{})
	first.httpAddr, first.socksAddr = "127.0.0.1:8317", "127.0.0.1:8318"
	first.listenersOpen = true
	if got := (&envTestFixture{svc: first}).env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied {
		t.Fatalf("env on did not apply")
	}
	shellEnv := filepath.Join(home, ".config", "routelatch", "env.sh")
	if _, err := os.Stat(shellEnv); err != nil {
		t.Fatalf("env.sh was not written: %v", err)
	}
	if err := first.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(shellEnv); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shutdown did not revert the environment (err=%v)", err)
	}

	// D66: the socks preference survives the process. The next start renders
	// ALL_PROXY through the SOCKS5 listener without a separate write.
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.ProxyEnv.SOCKS = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	second := newTestService(t, st, paths)
	second.proxyEnv = newManager(&envTestRunner{})
	if err := second.StartNetwork(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = second.Close(context.Background()) })
	if _, err := os.Stat(shellEnv); err != nil {
		t.Fatalf("start did not re-apply the saved mode: %v", err)
	}
	raw, err := os.ReadFile(shellEnv)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "export ALL_PROXY='socks5h://"+socksAddr+"'") {
		t.Fatalf("start did not render the saved socks preference:\n%s", raw)
	}
	if second.Snapshot().State.ProxyEnv.AppliedAt.IsZero() {
		t.Fatal("start did not record the applied time")
	}
}

// COVERAGE: a process that starts in persisted stopped mode has no listener and
// writes nothing; leaving stopped in the same process opens the listeners and
// applies the saved env mode.
func TestEnvFreshStartFromStoppedApplies(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	httpAddr, socksAddr := freePair(t)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.HTTPListen, cfg.SOCKSListen = httpAddr, socksAddr
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.Mode = contract.ModeStopped
		state.PolicyVersion++
		state.ProxyEnv.Mode = contract.ProxyEnvOn
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc := newTestService(t, st, paths)
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	home := t.TempDir()
	svc.proxyEnv = &platform.ProxyEnvManager{
		Home: home, ConfigHome: filepath.Join(home, ".config"), StateDir: paths.StateDir,
		Runner: &envTestRunner{},
		LookPath: func(name string) (string, error) {
			if name == "systemctl" {
				return "/fake/systemctl", nil
			}
			return "", errors.New("not found")
		},
	}
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("stopped start: %v", err)
	}
	shellEnv := filepath.Join(home, ".config", "routelatch", "env.sh")
	if _, err := os.Stat(shellEnv); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a stopped start wrote the environment (err=%v)", err)
	}
	if _, err := svc.Handle(ctx, Request{Op: OpMode, Mode: "targeted"}); err != nil {
		t.Fatalf("leave stopped: %v", err)
	}
	if _, err := os.Stat(shellEnv); err != nil {
		t.Fatalf("leaving stopped did not apply the saved env mode: %v", err)
	}
}

func TestEnvStatusJSONShape(t *testing.T) {
	f := newEnvTestService(t)
	status := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"applied", "applied_at", "desktop_applied", "files", "follow_desktop",
		"keys", "mode", "notice", "socks", "system",
	}
	var got []string
	for key := range top {
		got = append(got, key)
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("env.status keys = %v, want %v", got, want)
	}
	files, ok := top["files"].([]any)
	if !ok || len(files) == 0 {
		t.Fatalf("files is not a non-empty array: %v", top["files"])
	}
	fileKeys := []string{}
	for key := range files[0].(map[string]any) {
		fileKeys = append(fileKeys, key)
	}
	sort.Strings(fileKeys)
	if strings.Join(fileKeys, ",") != "drifted,managed,path,present,scope" {
		t.Fatalf("file keys = %v", fileKeys)
	}
	if top["applied"] != true || top["mode"] != "on" || top["follow_desktop"] != false {
		t.Fatalf("unexpected values: %v", top)
	}
}

// D66: the socks preference is independent of the three-state mode. It renders
// only while env is applied, atomically rewrites the files and restore point
// when toggled, persists in state, and reaches the bare env/exec view.
func TestEnvSocksPreferenceRenderingAndPersistence(t *testing.T) {
	f := newEnvTestService(t)
	f.runner.track = true

	if status := f.env(t, Request{Op: OpEnvStatus}); status.SOCKS {
		t.Fatalf("default status already reports socks: %+v", status)
	}

	// Toggling while env is off stores only the preference.
	off := f.env(t, Request{Op: OpEnvSocks, SOCKS: "on"})
	if !off.SOCKS || off.Applied || off.AppliedAt != "" {
		t.Fatalf("env socks on while off = %+v", off)
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("env socks on wrote files while env was off (err=%v)", err)
	}
	if !f.svc.Snapshot().State.ProxyEnv.SOCKS {
		t.Fatal("socks preference was not persisted")
	}

	// Applying env uses the stored preference.
	on := f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if !on.Applied || !on.SOCKS {
		t.Fatalf("env on with socks = %+v", on)
	}
	shell := f.readEnvFile(t, f.shellEnv())
	for _, want := range []string{
		"export ALL_PROXY='socks5h://127.0.0.1:8318'",
		"export all_proxy='socks5h://127.0.0.1:8318'",
		"export HTTP_PROXY='http://127.0.0.1:8317'",
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("applied socks env.sh missing %q:\n%s", want, shell)
		}
	}
	if got := f.runner.env["ALL_PROXY"]; got != "socks5h://127.0.0.1:8318" {
		t.Fatalf("systemd ALL_PROXY = %q", got)
	}

	// The preference survives a reload (the restart path).
	reloaded, err := f.svc.Store().Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.State.ProxyEnv.SOCKS {
		t.Fatal("reloaded state lost the socks preference")
	}

	// Toggling off while applied rewrites every managed surface, including the
	// restore point's applied map, leaving no stale socks value.
	back := f.env(t, Request{Op: OpEnvSocks, SOCKS: "off"})
	if !back.Applied || back.SOCKS {
		t.Fatalf("env socks off while applied = %+v", back)
	}
	shell = f.readEnvFile(t, f.shellEnv())
	if strings.Contains(shell, "socks5h://") {
		t.Fatalf("socks value survived the applied toggle off:\n%s", shell)
	}
	if !strings.Contains(shell, "export ALL_PROXY='http://127.0.0.1:8317'") {
		t.Fatalf("ALL_PROXY was not restored to HTTP:\n%s", shell)
	}
	if got := f.runner.env["ALL_PROXY"]; got != "http://127.0.0.1:8317" {
		t.Fatalf("systemd ALL_PROXY after toggle off = %q", got)
	}
	raw, err := os.ReadFile(filepath.Join(f.state, platform.ProxyEnvRestoreFile))
	if err != nil {
		t.Fatal(err)
	}
	var point struct {
		Applied map[string]string `json:"applied"`
	}
	if err := json.Unmarshal(raw, &point); err != nil {
		t.Fatal(err)
	}
	if got := point.Applied["ALL_PROXY"]; got != "http://127.0.0.1:8317" {
		t.Fatalf("restore point kept a stale ALL_PROXY = %q", got)
	}

	// Enabling again is applied, idempotent, and visible in status plus the
	// bare env view that `exec` consumes.
	if got := f.env(t, Request{Op: OpEnvSocks, SOCKS: "on"}); !got.SOCKS || !got.Applied {
		t.Fatalf("env socks on while applied = %+v", got)
	}
	before := f.readEnvFile(t, f.shellEnv())
	if got := f.env(t, Request{Op: OpEnvSocks, SOCKS: "on"}); !got.SOCKS || !got.Applied {
		t.Fatalf("second env socks on = %+v", got)
	}
	if after := f.readEnvFile(t, f.shellEnv()); after != before {
		t.Fatalf("an idempotent socks re-apply rewrote env.sh:\n%s", after)
	}
	if got := strings.Count(before, platform.ProxyEnvFileMarker); got != 1 {
		t.Fatalf("env.sh has %d markers, want 1", got)
	}
	bare := f.bareEnv(t)
	if !bare.SOCKS || bare.ALLProxy != "socks5h://127.0.0.1:8318" ||
		bare.HTTPProxy != "http://127.0.0.1:8317" {
		t.Fatalf("bare env = %+v", bare)
	}

	// Stopping reverts the files and user-manager values, so no dead listener
	// is advertised with a SOCKS ALL_PROXY.
	if _, err := f.svc.Handle(context.Background(), Request{Op: OpMode, Mode: "stopped"}); err != nil {
		t.Fatalf("mode stopped: %v", err)
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stopped left env.sh behind (err=%v)", err)
	}
	if got, ok := f.runner.env["ALL_PROXY"]; ok {
		t.Fatalf("stopped left systemd ALL_PROXY = %q", got)
	}
}

// D66: a socks toggle while the listener is closed must revert a recorded
// apply instead of leaving the previous socks ALL_PROXY pointing at a dead
// port. The preference stays saved for the next start.
func TestEnvSocksWithClosedListenerRevertsAppliedValue(t *testing.T) {
	f := newEnvTestService(t)
	f.runner.track = true
	if got := f.env(t, Request{Op: OpEnvSocks, SOCKS: "on"}); !got.SOCKS || got.Applied {
		t.Fatalf("env socks on while off = %+v", got)
	}
	if got := f.env(t, Request{Op: OpEnvSet, Mode: "on"}); !got.Applied || !got.SOCKS {
		t.Fatalf("env on with socks = %+v", got)
	}
	if got := f.runner.env["ALL_PROXY"]; got != "socks5h://127.0.0.1:8318" {
		t.Fatalf("applied systemd ALL_PROXY = %q", got)
	}

	// A listener closed without a full stopped transition still has the
	// recorded apply, so the reconcile must revert the managed surfaces.
	f.svc.listenersOpen = false
	got := f.env(t, Request{Op: OpEnvSocks, SOCKS: "on"})
	if !got.SOCKS || got.Applied || got.AppliedAt != "" {
		t.Fatalf("env socks with a closed listener = %+v", got)
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed listener left env.sh behind (err=%v)", err)
	}
	if value, ok := f.runner.env["ALL_PROXY"]; ok {
		t.Fatalf("closed listener left systemd ALL_PROXY = %q", value)
	}
	if !strings.Contains(got.Notice, "no traffic listener") {
		t.Fatalf("closed listener notice = %q", got.Notice)
	}
	if !f.svc.Snapshot().State.ProxyEnv.SOCKS {
		t.Fatal("the preference was not saved for the next start")
	}
}

// D66: auto follows an applied desktop proxy, and a socks toggle then writes
// the remote-DNS ALL_PROXY because the listener gate is open.
func TestEnvSocksInAutoFollowsAppliedDesktop(t *testing.T) {
	desktop, _ := gnomeDesktopService(t)
	f := newEnvTestService(t)
	f.runner.track = true
	desktop.proxyEnv = f.svc.proxyEnv
	desktop.httpAddr = f.svc.httpAddr
	desktop.socksAddr = f.svc.socksAddr
	desktop.listenersOpen = true
	if _, err := desktop.Handle(context.Background(), Request{Op: OpDesktopSet}); err != nil {
		t.Fatalf("desktop set: %v", err)
	}
	if snap := desktop.Snapshot(); !snap.State.Desktop.Applied ||
		snap.State.ProxyEnv.Mode != contract.ProxyEnvAuto {
		t.Fatalf("desktop/auto state = %+v", snap.State)
	}

	fixture := &envTestFixture{svc: desktop, runner: f.runner, home: f.home, state: f.state}
	got := fixture.env(t, Request{Op: OpEnvSocks, SOCKS: "on"})
	if !got.SOCKS || !got.Applied || !got.DesktopApplied {
		t.Fatalf("env socks in auto = %+v", got)
	}
	shell := fixture.readEnvFile(t, fixture.shellEnv())
	for _, want := range []string{
		"export ALL_PROXY='socks5h://127.0.0.1:8318'",
		"export all_proxy='socks5h://127.0.0.1:8318'",
		"export HTTP_PROXY='http://127.0.0.1:8317'",
	} {
		if !strings.Contains(shell, want) {
			t.Fatalf("auto socks env.sh missing %q:\n%s", want, shell)
		}
	}
	if got := f.runner.env["ALL_PROXY"]; got != "socks5h://127.0.0.1:8318" {
		t.Fatalf("systemd ALL_PROXY = %q", got)
	}
}

func (f *envTestFixture) readEnvFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

func (f *envTestFixture) bareEnv(t *testing.T) EnvData {
	t.Helper()
	raw, err := f.svc.Handle(context.Background(), Request{Op: OpEnv})
	if err != nil {
		t.Fatalf("bare env: %v", err)
	}
	data, ok := raw.(EnvData)
	if !ok {
		t.Fatalf("bare env returned %T", raw)
	}
	return data
}

func TestEnvSocksInvalidValueIsUsageAndChangesNothing(t *testing.T) {
	f := newEnvTestService(t)
	_, err := f.svc.Handle(context.Background(), Request{Op: OpEnvSocks, SOCKS: "maybe"})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
		t.Fatalf("invalid env socks error = %v, want usage", err)
	}
	if f.svc.Snapshot().State.ProxyEnv.SOCKS {
		t.Fatal("invalid value changed the persisted preference")
	}
}
