package control

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/egress"
	"routelatch/internal/engine"
	"routelatch/internal/store"
	"routelatch/internal/update"
)

// stubExternal is a control-level fake for the process-backed runtime. It has
// no process, so it can prove the wiring, the handoffs the engine consumes and
// the status fields without a live Xray binary.
type stubExternal struct {
	mu      sync.Mutex
	exits   []engine.ExternalExit
	healthy bool
	err     error
	syncs   int
	stopped bool
}

func (s *stubExternal) Sync(_ context.Context, exits []engine.ExternalExit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncs++
	s.exits = append([]engine.ExternalExit(nil), exits...)
	s.healthy = s.err == nil
	return s.err
}

func (s *stubExternal) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return contract.SidecarHandoff{}, false
	}
	for _, exit := range s.exits {
		if exit.ID == id {
			return contract.SidecarHandoff{Address: "127.0.0.1:1", Username: "u", Password: "p"}, true
		}
	}
	return contract.SidecarHandoff{}, false
}

func (s *stubExternal) Healthy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.healthy
}

func (s *stubExternal) Stop(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	s.healthy = false
	return nil
}

func (s *stubExternal) syncedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.exits)
}

// stubXrayVersion is newer than any embedded pin this build can carry, so the
// ordering gate accepts it without pinning an exact version.
const stubXrayVersion = "99.12.1"

// writeStubXray creates the default install layout with an executable that only
// answers `version`. It is a test stand-in, not an Xray binary, and never
// starts a process because the tests inject the runtime.
func writeStubXray(t *testing.T, paths store.Paths) string {
	t.Helper()
	return writeStubXrayVersion(t, paths, stubXrayVersion)
}

func writeStubXrayVersion(t *testing.T, paths store.Paths, version string) string {
	t.Helper()
	dir := filepath.Join(paths.StateDir, externalEnginesDirName, externalEngineName, "current")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, externalBinaryName)
	script := "#!/bin/sh\necho 'Xray " + version + " (go1.22)'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func clearExternalEnv(t *testing.T) {
	t.Helper()
	t.Setenv(externalExecEnv, "")
}

// loadConfigSnapshot reads the persisted config through the store (not the
// service's in-memory snapshot), so a refusal is proven not to have written.
func loadConfigSnapshot(t *testing.T, ctx context.Context, st *store.Store) (contract.Config, error) {
	t.Helper()
	snap, err := st.Load(ctx)
	if err != nil {
		return contract.Config{}, err
	}
	return snap.Config, nil
}

func setExternalEnabled(t *testing.T, st *store.Store, enabled bool) {
	t.Helper()
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.EngineExternal = enabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestConfigSetEngineExternalRequiresGate pins the refusal conditions and their
// exact requirement text, and that a refusal changes nothing.
func TestConfigSetEngineExternalRequiresGate(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)

	t.Run("udp_mode", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })
		writeStubXray(t, paths)

		_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err == nil || !strings.Contains(err.Error(), "udp_mode=off") {
			t.Fatalf("enable with udp_mode=%q err = %v, want the udp_mode requirement", contract.DefaultUDPMode, err)
		}
		var opErr *OpError
		var failure *contract.Failure
		if !errors.As(err, &opErr) && (!errors.As(err, &failure) || failure.Kind != contract.Unsupported) {
			t.Fatalf("refusal error = %v, want a typed unsupported failure", err)
		}
		if svc.Snapshot().Config.EngineExternal {
			t.Fatal("refused enable changed the in-memory config")
		}
		cfg, err := loadConfigSnapshot(t, ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.EngineExternal {
			t.Fatal("refused enable was persisted")
		}
	})

	t.Run("tun", func(t *testing.T) {
		st, paths := newServiceStore(t)
		writeStubXray(t, paths)
		if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
			cfg.TunEnabled = true
			cfg.UDPMode = contract.UDPModeOff
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })

		_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err == nil || !strings.Contains(err.Error(), "requires TUN off") {
			t.Fatalf("enable with TUN on err = %v, want the TUN requirement", err)
		}
	})

	t.Run("missing binary", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "udp_mode", Value: "off"}); err != nil {
			t.Fatal(err)
		}

		_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err == nil || !strings.Contains(err.Error(), "Xray executable") {
			t.Fatalf("enable without a binary err = %v, want the executable requirement", err)
		}
		if svc.Snapshot().Config.EngineExternal {
			t.Fatal("refused enable changed the in-memory config")
		}
	})

	t.Run("relative override", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "udp_mode", Value: "off"}); err != nil {
			t.Fatal(err)
		}
		t.Setenv(externalExecEnv, "relative/xray")

		_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err == nil || !strings.Contains(err.Error(), "absolute path") {
			t.Fatalf("enable with a relative override err = %v, want the absolute-path requirement", err)
		}
	})

	t.Run("not executable", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "udp_mode", Value: "off"}); err != nil {
			t.Fatal(err)
		}
		path := writeStubXray(t, paths)
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err == nil || !strings.Contains(err.Error(), "not executable") {
			t.Fatalf("enable with a non-executable binary err = %v, want the executable requirement", err)
		}
	})

	t.Run("ready", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })
		writeStubXray(t, paths)
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "udp_mode", Value: "off"}); err != nil {
			t.Fatal(err)
		}

		data, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
		if err != nil {
			t.Fatalf("enable with every requirement met: %v", err)
		}
		cfg := data.(ConfigData)
		if !cfg.Values.EngineExternal {
			t.Fatal("config set returned engine_external=false")
		}
		if !strings.Contains(cfg.Notice, "next engine start") {
			t.Fatalf("notice = %q, want the restart requirement", cfg.Notice)
		}
		persisted, err := loadConfigSnapshot(t, ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if !persisted.EngineExternal {
			t.Fatal("engine.external was not persisted")
		}
		if persisted.SchemaVersion != contract.SchemaVersionCurrent {
			t.Fatalf("schema_version = %d, want %d unchanged", persisted.SchemaVersion, contract.SchemaVersionCurrent)
		}
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "maybe"}); err == nil {
			t.Fatal("invalid engine.external value was accepted")
		}
	})
}

// TestExternalEngineStatusAndWiring proves the service selects external mode at
// start, hands the record to the runtime, and reports the process-backed state.
func TestExternalEngineStatusAndWiring(t *testing.T) {
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-status"))
	writeStubXray(t, paths)
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fake := &stubExternal{}
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: io.Discard, External: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(context.Background()); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}

	data, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Mode != engineModeExternal {
		t.Fatalf("engine mode = %q, want external", data.Engine.Mode)
	}
	if !data.Engine.Available || !data.Engine.Healthy {
		t.Fatalf("engine status = %+v, want available and healthy", data.Engine)
	}
	if data.Engine.Version != stubXrayVersion {
		t.Fatalf("engine version = %q, want the probed version", data.Engine.Version)
	}
	if data.Engine.Reason != "" {
		t.Fatalf("engine reason = %q, want none", data.Engine.Reason)
	}
	if got := fake.syncedCount(); got != 1 {
		t.Fatalf("runtime synced %d exits, want one", got)
	}
	if !svc.engine.HasExit(contract.ExitID("x-ext-status")) {
		t.Fatal("the external record is not registered with the engine")
	}
}

// newExternalService builds a service with the injected runtime and, when a
// TUN runtime is supplied, the offline TUN seams so no host state is touched.
func newExternalService(t *testing.T, st *store.Store, paths store.Paths, external engine.ExternalRuntime, tun contract.TunRuntime) *Service {
	t.Helper()
	opts := Options{Store: st, Paths: paths, LogOutput: io.Discard, External: external}
	if tun != nil {
		opts.Tun = tun
		opts.Bypass = egress.NewController()
		opts.PhysicalInterface = func() (string, error) { return "eth0", nil }
		opts.TunBindingCheck = func() error { return nil }
		opts.TunTargetLive = func(string) bool { return false }
		opts.TunLinkPresent = func() bool { return false }
	}
	svc, err := NewService(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	return svc
}

// TestExternalStartGateRefusesWithoutEmbeddedFallback proves a gate that no
// longer holds is reported and fails closed, not silently served by the
// embedded core.
func TestExternalStartGateRefusesWithoutEmbeddedFallback(t *testing.T) {
	clearExternalEnv(t)
	cases := []struct {
		name    string
		config  func(*contract.Config)
		stub    bool
		version string
		reason  string
	}{
		{"missing binary", func(cfg *contract.Config) { cfg.UDPMode = contract.UDPModeOff }, false, "", "Xray executable"},
		{"udp gate", func(cfg *contract.Config) {}, true, stubXrayVersion, "udp_mode=off"},
		{"tun gate", func(cfg *contract.Config) {
			cfg.UDPMode = contract.UDPModeOff
			cfg.TunEnabled = true
		}, true, stubXrayVersion, "requires TUN off"},
		{"older binary", func(cfg *contract.Config) { cfg.UDPMode = contract.UDPModeOff }, true, "25.1.1", "older than the embedded core"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, paths := newServiceStore(t)
			freePortConfig(t, st)
			storeTestRecords(t, st, vlessTestRecord("x-ext-gate"))
			if tc.stub {
				writeStubXrayVersion(t, paths, tc.version)
			}
			if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
				cfg.EngineExternal = true
				tc.config(cfg)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			fake := &stubExternal{}
			tun := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
			svc := newExternalService(t, st, paths, fake, tun)
			if err := svc.StartNetwork(context.Background()); err != nil {
				t.Fatalf("StartNetwork must keep management alive: %v", err)
			}

			data, err := svc.status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if data.Engine.Mode != engineModeExternal || data.Engine.Available || data.Engine.Healthy {
				t.Fatalf("engine status = %+v, want unavailable external mode", data.Engine)
			}
			if !strings.Contains(data.Engine.Reason, tc.reason) {
				t.Fatalf("engine reason = %q, want it to name %q", data.Engine.Reason, tc.reason)
			}
			if fake.syncedCount() != 0 {
				t.Fatal("the injected runtime was used although the gate refused")
			}
			if svc.engine.HasExit(contract.ExitID("x-ext-gate")) {
				t.Fatal("the Xray-native record stayed registered despite the gate")
			}
			_, err = svc.engine.Dial(context.Background(), engine.DialRequest{
				Exit:          contract.ExitID("x-ext-gate"),
				Destination:   contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
				PolicyVersion: svc.Snapshot().State.PolicyVersion,
			})
			if err == nil {
				t.Fatal("dial succeeded with a refused external engine")
			}
			var failure *contract.Failure
			if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable {
				t.Fatalf("dial error = %v, want pool_unavailable", err)
			}
		})
	}
}

// TestDoctorReportsExternalEngineCondition proves doctor uses the same gate and
// reports the same requirement without secrets.
func TestDoctorReportsExternalEngineCondition(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)

	t.Run("missing binary", func(t *testing.T) {
		st, paths := newServiceStore(t)
		setExternalEnabled(t, st, true)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })

		data, err := svc.doctor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		check := findCheck(t, data, "engine")
		if check.Status != "warn" || !strings.Contains(check.Detail, "Xray executable") {
			t.Fatalf("engine check = %+v, want a warning naming the executable", check)
		}
		if check.Fix == "" {
			t.Fatal("engine check has no fix hint")
		}
	})

	t.Run("ready", func(t *testing.T) {
		st, paths := newServiceStore(t)
		writeStubXray(t, paths)
		if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
			cfg.EngineExternal = true
			cfg.UDPMode = contract.UDPModeOff
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })

		data, err := svc.doctor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		check := findCheck(t, data, "engine")
		if check.Status != "ok" || !strings.Contains(check.Detail, stubXrayVersion) {
			t.Fatalf("engine check = %+v, want the probed version", check)
		}
	})

	t.Run("off", func(t *testing.T) {
		st, paths := newServiceStore(t)
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })

		data, err := svc.doctor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		check := findCheck(t, data, "engine")
		if check.Status != "ok" || !strings.Contains(check.Detail, "embedded") {
			t.Fatalf("engine check = %+v, want the embedded mode", check)
		}
	})
}

// TestExternalEngineStatusReportsDeadProcess proves a process that dies after
// start is reported unhealthy and that its exits fail closed.
func TestExternalEngineStatusReportsDeadProcess(t *testing.T) {
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-dead"))
	writeStubXray(t, paths)
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fake := &stubExternal{}
	svc := newExternalService(t, st, paths, fake, nil)
	if err := svc.StartNetwork(context.Background()); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}

	fake.mu.Lock()
	fake.err = errors.New("process exited")
	fake.healthy = false
	fake.mu.Unlock()

	data, err := svc.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Mode != engineModeExternal || !data.Engine.Available || data.Engine.Healthy {
		t.Fatalf("engine status = %+v, want available but unhealthy external mode", data.Engine)
	}
	if data.Engine.Reason != externalUnhealthyReason {
		t.Fatalf("engine reason = %q, want %q", data.Engine.Reason, externalUnhealthyReason)
	}
	_, err = svc.engine.Dial(context.Background(), engine.DialRequest{
		Exit:          contract.ExitID("x-ext-dead"),
		Destination:   contract.Destination{Kind: contract.DestDomain, Host: "example.com", Port: 443},
		PolicyVersion: svc.Snapshot().State.PolicyVersion,
	})
	if err == nil {
		t.Fatal("dial succeeded after the external process exited")
	}
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.PoolUnavailable {
		t.Fatalf("dial error = %v, want pool_unavailable", err)
	}
}

// TestConfigSetEngineExternalVersionGate proves the external binary may not be
// older than the embedded pin, while newer and equal calendar versions are
// accepted; no exact version is required.
func TestConfigSetEngineExternalVersionGate(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	embedded := engine.CoreVersion()
	const older = "25.1.1"
	if cmp, err := update.CompareVersions(update.EngineXray, older, embedded); err != nil || cmp >= 0 {
		t.Fatalf("test setup: %q is not older than the embedded %q (cmp=%d, err=%v)", older, embedded, cmp, err)
	}

	cases := []struct {
		name    string
		version string
		refuse  bool
	}{
		{"older", older, true},
		{"equal", embedded, false},
		{"newer", stubXrayVersion, false},
		{"not calendar coded", "1.8.24", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, paths := newServiceStore(t)
			svc := newTestService(t, st, paths)
			t.Cleanup(func() { _ = svc.Close(context.Background()) })
			if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "udp_mode", Value: "off"}); err != nil {
				t.Fatal(err)
			}
			writeStubXrayVersion(t, paths, tc.version)

			_, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: "on"})
			if !tc.refuse {
				if err != nil {
					t.Fatalf("version %s was refused: %v", tc.version, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("version %s was accepted", tc.version)
			}
			if !strings.Contains(err.Error(), "Xray") {
				t.Fatalf("refusal = %v, want a clear version reason", err)
			}
			if tc.version == older && !strings.Contains(err.Error(), "older than the embedded core") {
				t.Fatalf("refusal = %v, want the ordering requirement", err)
			}
			if svc.Snapshot().Config.EngineExternal {
				t.Fatalf("a refused version %s was enabled", tc.version)
			}
		})
	}
}

// TestTunEnableRefusedWhileExternalEngineConfigured proves TUN cannot be
// enabled over the external engine, either from the persisted mode or while a
// running engine is still external after a live switch to embedded.
func TestTunEnableRefusedWhileExternalEngineConfigured(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)

	t.Run("configured", func(t *testing.T) {
		st, paths := newServiceStore(t)
		writeStubXray(t, paths)
		if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
			cfg.EngineExternal = true
			cfg.UDPMode = contract.UDPModeOff
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
		svc := newExternalService(t, st, paths, nil, rt)

		_, err := svc.tunEnable(ctx)
		if err == nil || !strings.Contains(err.Error(), "engine.external requires TUN off") {
			t.Fatalf("tun enable err = %v, want the engine.external requirement", err)
		}
		if enables, _ := rt.counts(); enables != 0 {
			t.Fatalf("the TUN runtime was asked to enable %d time(s)", enables)
		}
		if svc.Snapshot().Config.TunEnabled {
			t.Fatal("the refusal persisted the TUN wish")
		}
		persisted, err := loadConfigSnapshot(t, ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if persisted.TunEnabled {
			t.Fatal("the refusal persisted tun_enabled to disk")
		}
	})

	t.Run("active", func(t *testing.T) {
		st, paths := newServiceStore(t)
		freePortConfig(t, st)
		writeStubXray(t, paths)
		if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
			cfg.EngineExternal = true
			cfg.UDPMode = contract.UDPModeOff
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
		svc := newExternalService(t, st, paths, nil, rt)
		if err := svc.StartNetwork(ctx); err != nil {
			t.Fatalf("StartNetwork: %v", err)
		}
		if svc.engineMode != engineModeExternal {
			t.Fatalf("engine mode = %q, want external", svc.engineMode)
		}
		// Switching the wish off does not stop the running external engine.
		if _, err := svc.configSet(ctx, "engine.external", "off"); err != nil {
			t.Fatal(err)
		}
		if svc.Snapshot().Config.EngineExternal {
			t.Fatal("engine.external was not switched off")
		}

		_, err := svc.tunEnable(ctx)
		if err == nil || !strings.Contains(err.Error(), "engine.external requires TUN off") {
			t.Fatalf("tun enable err = %v, want the active external engine requirement", err)
		}
		if enables, _ := rt.counts(); enables != 0 {
			t.Fatalf("the TUN runtime was asked to enable %d time(s)", enables)
		}
	})
}

func findCheck(t *testing.T, data DoctorData, name string) Check {
	t.Helper()
	for _, check := range data.Checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("doctor has no %q check: %+v", name, data.Checks)
	return Check{}
}

// TestExternalGateFailureIsTransientAndRecoversOnRestart proves a broken gate
// leaves the record loaded and valid, so the next engine start retries it
// without a pool refresh or re-import.
func TestExternalGateFailureIsTransientAndRecoversOnRestart(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-transient"))
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	first := newExternalService(t, st, paths, &stubExternal{}, nil)
	if err := first.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork with a broken gate: %v", err)
	}
	snap, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.Records) != 1 || snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("gate failure rewrote the record: %+v", snap.State.Records)
	}
	data, err := first.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Available || !strings.Contains(data.Engine.Reason, "no re-import needed") {
		t.Fatalf("engine status = %+v, want an unavailable reason with the recovery path", data.Engine)
	}
	if data.Pool.Usable != 0 || data.Pool.Healthy != 0 {
		t.Fatalf("pool counts = %+v, want the unavailable record excluded from usable/healthy", data.Pool)
	}
	if !strings.Contains(strings.Join(data.Warnings, " "), "temporarily unavailable") {
		t.Fatalf("warnings = %v, want the external unavailability warning", data.Warnings)
	}
	listed, err := first.listPool(ctx, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Records) != 1 || listed.Records[0].Status != contract.RecordUnsupported ||
		listed.Records[0].Reason != contract.ReasonExternalUnavailable || listed.Counts.Usable != 0 {
		t.Fatalf("pool list = %+v, want the transient external verdict", listed)
	}
	if first.engine.HasExit(contract.ExitID("x-ext-transient")) {
		t.Fatal("the gate-failed exit was registered")
	}
	if err := first.Close(ctx); err != nil {
		t.Fatalf("close first service: %v", err)
	}

	// Fix the condition, restart, and retry from the same stored records.
	writeStubXray(t, paths)
	second := newExternalService(t, st, paths, &stubExternal{}, nil)
	if err := second.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork after the fix: %v", err)
	}
	if !second.engine.HasExit(contract.ExitID("x-ext-transient")) {
		t.Fatal("the record was not retried after the gate was fixed")
	}
	snap, err = st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("record status = %q after recovery, want the loaded unknown record", snap.State.Records[0].Status)
	}
	data, err = second.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !data.Engine.Available || data.Engine.Reason != "" {
		t.Fatalf("engine status = %+v, want available after the fix", data.Engine)
	}
}

// TestExternalConfigDirSymlinkRefused proves a symlinked credential directory
// disables the external runtime instead of writing a config through the link.
func TestExternalConfigDirSymlinkRefused(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-link"))
	writeStubXray(t, paths)
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	link := filepath.Join(paths.StateDir, externalConfigDirName)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(ctx) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork must keep management alive: %v", err)
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Available || !strings.Contains(data.Engine.Reason, "runtime could not be configured") {
		t.Fatalf("engine status = %+v, want the symlink refusal", data.Engine)
	}
	if svc.engine.HasExit(contract.ExitID("x-ext-link")) {
		t.Fatal("an exit was registered through a symlinked config directory")
	}
	snap, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("record status = %q, want it left loaded", snap.State.Records[0].Status)
	}
}

// TestExternalBrokenGatePoolAddAndRefreshKeepCommitted proves that adding or
// refreshing records while the external gate is broken no longer rolls the
// operation back: the records stay loaded, the engine skips them, and the
// command reports the transient notice instead of failing.
func TestExternalBrokenGatePoolAddAndRefreshKeepCommitted(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	svc := newExternalService(t, st, paths, &stubExternal{}, nil)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork with a broken gate: %v", err)
	}

	link := "trojan://pass-one@example.com:443?security=tls&type=raw#one"
	added, err := svc.poolAdd(ctx, Request{Input: link})
	if err != nil {
		t.Fatalf("pool add with a broken gate: %v", err)
	}
	if !strings.Contains(strings.Join(added.Notices, " "), "stay loaded") {
		t.Fatalf("pool add notices = %v, want the transient external notice", added.Notices)
	}
	snap, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.Records) != 1 || snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("record was not kept loaded and valid: %+v", snap.State.Records)
	}
	if svc.engine.HasExit(contract.ExitID(snap.State.Records[0].ID)) {
		t.Fatal("the Xray-native record was registered while the gate was broken")
	}

	path := filepath.Join(t.TempDir(), "pool.txt")
	content := link + "\ntrojan://pass-two@example.com:443?security=tls&type=raw#two\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile, err := svc.poolAdd(ctx, Request{Input: path, Kind: "file"})
	if err != nil {
		t.Fatalf("file pool add with a broken gate: %v", err)
	}
	if !strings.Contains(strings.Join(fromFile.Notices, " "), "stay loaded") {
		t.Fatalf("file add notices = %v, want the transient external notice", fromFile.Notices)
	}

	refreshed, err := svc.poolRefresh(ctx, Request{SourceID: string(fromFile.SourceID)})
	if err != nil {
		t.Fatalf("pool refresh with a broken gate: %v", err)
	}
	refreshNotices := make([]string, 0, len(refreshed.Sources))
	for _, row := range refreshed.Sources {
		refreshNotices = append(refreshNotices, row.Notices...)
	}
	if !strings.Contains(strings.Join(refreshNotices, " "), "stay loaded") {
		t.Fatalf("refresh notices = %v, want the transient external notice", refreshNotices)
	}
	snap, err = st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.Records) != 2 {
		t.Fatalf("records after refresh = %+v, want both kept", snap.State.Records)
	}
	for _, rec := range snap.State.Records {
		if rec.Status != contract.RecordUnknown {
			t.Fatalf("record %s status = %s, want unknown (no persisted verdict)", rec.ID, rec.Status)
		}
		if svc.engine.HasExit(contract.ExitID(rec.ID)) {
			t.Fatalf("record %s was registered while the gate was broken", rec.ID)
		}
	}
}

// TestExternalRuntimeFailureIsTransientAndRecovers proves a gate that passed
// but whose process failed to start stays a runtime condition: the record is
// not persisted as unsupported, status/doctor distinguish it from the gate, and
// the next reconcile registers it once the process works again.
func TestExternalRuntimeFailureIsTransientAndRecovers(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-runtime"))
	writeStubXray(t, paths)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.EngineExternal = true
		cfg.UDPMode = contract.UDPModeOff
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	fake := &stubExternal{err: errors.New("process start failed")}
	svc := newExternalService(t, st, paths, fake, nil)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork with a failing runtime: %v", err)
	}
	snap, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.Records) != 1 || snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("runtime failure rewrote the record: %+v", snap.State.Records)
	}
	if svc.engine.HasExit(contract.ExitID("x-ext-runtime")) {
		t.Fatal("the record was registered despite the failed process start")
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Failure != externalFailureRuntime || !strings.Contains(data.Engine.Reason, "did not start") {
		t.Fatalf("engine status = %+v, want a runtime failure distinct from the gate", data.Engine)
	}
	doctor, err := svc.doctor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	check := findCheck(t, doctor, "engine")
	if check.Status != "warn" || !strings.Contains(check.Detail, "runtime failed") {
		t.Fatalf("engine check = %+v, want the runtime warning", check)
	}

	// The process recovers; the next reconcile retries the loaded record.
	fake.mu.Lock()
	fake.err = nil
	fake.mu.Unlock()
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatalf("reconcile after the runtime recovered: %v", err)
	}
	if !svc.engine.HasExit(contract.ExitID("x-ext-runtime")) {
		t.Fatal("the record was not retried after the runtime recovered")
	}
	snap, err = st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State.Records[0].Status != contract.RecordUnknown {
		t.Fatalf("record status = %q after recovery, want unknown", snap.State.Records[0].Status)
	}
	data, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !data.Engine.Available || !data.Engine.Healthy || data.Engine.Failure != "" || data.Engine.Reason != "" {
		t.Fatalf("engine status = %+v, want recovered available/healthy", data.Engine)
	}
}

// TestUDPModeRefusedWhileExternalEngine proves udp_mode cannot move off while
// the external engine is configured or active, so approved UDP never falls
// back to a direct live switch.
func TestUDPModeRefusedWhileExternalEngine(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)

	for _, active := range []bool{false, true} {
		name := "configured"
		if active {
			name = "active"
		}
		t.Run(name, func(t *testing.T) {
			st, paths := newServiceStore(t)
			freePortConfig(t, st)
			writeStubXray(t, paths)
			if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
				cfg.EngineExternal = true
				cfg.UDPMode = contract.UDPModeOff
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			svc := newExternalService(t, st, paths, &stubExternal{}, nil)
			if active {
				if err := svc.StartNetwork(ctx); err != nil {
					t.Fatalf("StartNetwork: %v", err)
				}
			}
			for _, set := range []func() error{
				func() error {
					_, err := svc.configSet(ctx, "udp_mode", "on-block")
					return err
				},
				func() error {
					_, err := svc.udpModeOp(ctx, "on-fallback")
					return err
				},
			} {
				err := set()
				if err == nil || !strings.Contains(err.Error(), "engine.external requires udp_mode=off") {
					t.Fatalf("udp switch err = %v, want the engine.external requirement", err)
				}
			}
			snap, err := st.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Config.UDPMode != contract.UDPModeOff {
				t.Fatalf("refused switch persisted udp_mode=%q", snap.Config.UDPMode)
			}
			if _, err := svc.configSet(ctx, "udp_mode", "off"); err != nil {
				t.Fatalf("setting the already-required off value was refused: %v", err)
			}
		})
	}
}
