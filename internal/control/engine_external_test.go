package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/egress"
	"routelatch/internal/engine"
	"routelatch/internal/store"
	"routelatch/internal/update"
	"routelatch/internal/xrayexec"
)

// stubExternal is a control-level fake for the process-backed runtime. It has
// no process, so it can prove the wiring, the handoffs the engine consumes, the
// bypass switch and the status fields without a live Xray binary.
type stubExternal struct {
	mu          sync.Mutex
	exits       []engine.ExternalExit
	healthy     bool
	err         error
	syncs       int
	stopped     bool
	bypassCalls []string
	bypassErr   error
}

func (s *stubExternal) Sync(_ context.Context, exits []engine.ExternalExit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.syncs++
	if s.err != nil {
		s.healthy = false
		s.exits = nil
		return s.err
	}
	s.exits = append([]engine.ExternalExit(nil), exits...)
	s.healthy = true
	return nil
}

func (s *stubExternal) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil || !s.healthy {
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

func (s *stubExternal) SetBypassInterface(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bypassCalls = append(s.bypassCalls, name)
	return s.bypassErr
}

func (s *stubExternal) syncedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.exits)
}

func (s *stubExternal) bypasses() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bypassCalls...)
}

// stubXrayVersion is newer than the minimum supported external Xray version, so
// ordering checks accept it without pinning an exact release.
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
	root := filepath.Join(paths.StateDir, externalEnginesDirName, externalEngineName)
	versionDir := filepath.Join(root, version)
	writeExecutableVersion(t, filepath.Join(versionDir, externalBinaryName), version)
	// Match the real installer layout: current is a symlink to the version
	// directory, so the production installer pointer remains readable too.
	current := filepath.Join(root, "current")
	if err := os.RemoveAll(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(version, current); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(current, externalBinaryName)
}

func writeExecutableVersion(t *testing.T, path, version string) {
	t.Helper()
	if err := writeVersionScript(path, version); err != nil {
		t.Fatal(err)
	}
}

func writeVersionScript(path, version string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	script := "#!/bin/sh\necho 'Xray " + version + " (go1.22)'\n"
	return os.WriteFile(path, []byte(script), 0o755)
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

// TestEngineExternalConfigKeyRemoved proves the old opt-in key is gone from the
// config surface; both old values are refused as unknown keys and nothing is
// persisted.
func TestEngineExternalConfigKeyRemoved(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	writeStubXray(t, paths)

	for _, value := range []string{"on", "off", "maybe"} {
		if _, err := svc.Handle(ctx, Request{Op: OpConfigSet, Key: "engine.external", Value: value}); err == nil ||
			!strings.Contains(err.Error(), "unknown config key") {
			t.Fatalf("engine.external=%s err = %v, want unknown config key", value, err)
		}
	}
	cfg, err := loadConfigSnapshot(t, ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("schema_version = %d, want %d", cfg.SchemaVersion, contract.SchemaVersionCurrent)
	}
	raw, err := json.Marshal(svc.Snapshot().Config)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "engine_external") || strings.Contains(string(raw), "engine.external") {
		t.Fatalf("config still exposes the removed engine key: %s", raw)
	}
	if svc.Snapshot().State.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("state schema_version = %d, want %d", svc.Snapshot().State.SchemaVersion, contract.SchemaVersionCurrent)
	}
}

// TestExternalGateCasesAndStatus covers every start-time gate condition and
// the accepted calendar-coded versions, proving the external engine is always
// the one selected and a refusal fails closed without embedded fallback.
func TestExternalGateCasesAndStatus(t *testing.T) {
	cases := []struct {
		name      string
		version   string
		stub      bool
		override  string
		chmod644  bool
		accept    bool
		reasonSub string
	}{
		{name: "missing binary", reasonSub: "Xray executable"},
		{name: "relative override", override: "relative/xray", stub: true, reasonSub: "absolute path"},
		{name: "not executable", stub: true, chmod644: true, reasonSub: "not executable"},
		{name: "older than minimum", stub: true, version: "25.1.1", reasonSub: "older than the minimum supported version"},
		{name: "just below minimum", stub: true, version: "26.12.21", reasonSub: "older than the minimum supported version"},
		{name: "not calendar coded", stub: true, version: "1.8.24", reasonSub: "not a calendar-coded"},
		{name: "minimum supported", stub: true, version: minimumExternalXrayVersion, accept: true},
		{name: "newer", stub: true, version: stubXrayVersion, accept: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearExternalEnv(t)
			st, paths := newServiceStore(t)
			freePortConfig(t, st)
			storeTestRecords(t, st, vlessTestRecord("x-ext-gate"))
			var stubPath string
			if tc.stub {
				if tc.version == "" {
					stubPath = writeStubXray(t, paths)
				} else {
					stubPath = writeStubXrayVersion(t, paths, tc.version)
				}
				if tc.chmod644 {
					if err := os.Chmod(stubPath, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.override != "" {
				t.Setenv(externalExecEnv, tc.override)
			}
			fake := &stubExternal{}
			svc := newExternalService(t, st, paths, fake, nil)
			if err := svc.StartNetwork(context.Background()); err != nil {
				t.Fatalf("StartNetwork must keep management alive: %v", err)
			}
			data, err := svc.status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if data.Engine.Mode != engineModeExternal {
				t.Fatalf("engine mode = %q, want external", data.Engine.Mode)
			}
			if tc.accept {
				if !data.Engine.Available || !data.Engine.Healthy || data.Engine.Version != tc.version || data.Engine.Reason != "" {
					t.Fatalf("engine status = %+v, want available healthy version %s", data.Engine, tc.version)
				}
				if fake.syncedCount() != 1 {
					t.Fatalf("runtime synced %d exits, want one", fake.syncedCount())
				}
				if !svc.engine.HasExit(contract.ExitID("x-ext-gate")) {
					t.Fatal("the Xray-native record was not registered with a passing gate")
				}
				return
			}
			if data.Engine.Available || data.Engine.Healthy || data.Engine.Failure != externalFailureGate {
				t.Fatalf("engine status = %+v, want an unavailable gate failure", data.Engine)
			}
			if !strings.Contains(data.Engine.Reason, tc.reasonSub) {
				t.Fatalf("engine reason = %q, want it to name %q", data.Engine.Reason, tc.reasonSub)
			}
			if fake.syncedCount() != 0 {
				t.Fatal("the injected runtime was used although the gate refused")
			}
			if svc.engine.HasExit(contract.ExitID("x-ext-gate")) {
				t.Fatal("the Xray-native record stayed registered despite the gate")
			}
			snap, err := st.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.State.Records) != 1 || snap.State.Records[0].Status != contract.RecordUnknown {
				t.Fatalf("gate refusal rewrote the record: %+v", snap.State.Records)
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

// TestExternalEngineStatusAndWiring proves the service always selects external
// mode at start with no opt-in, hands the record to the runtime, reports the
// process-backed state and allows UDP mode and TUN to remain enabled.
func TestExternalEngineStatusAndWiring(t *testing.T) {
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-status"))
	writeStubXray(t, paths)
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.UDPMode = contract.UDPModeOnFallback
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
	if data.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("udp_mode = %q, want the configured external-engine UDP mode", data.UDPMode)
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

// TestDoctorReportsExternalEngineCondition proves doctor uses the same gate and
// reports the always-external condition without secrets.
func TestDoctorReportsExternalEngineCondition(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)

	t.Run("missing binary", func(t *testing.T) {
		st, paths := newServiceStore(t)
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
		svc := newTestService(t, st, paths)
		t.Cleanup(func() { _ = svc.Close(context.Background()) })

		data, err := svc.doctor(ctx)
		if err != nil {
			t.Fatal(err)
		}
		check := findCheck(t, data, "engine")
		if check.Status != "ok" || !strings.Contains(check.Detail, stubXrayVersion) ||
			!strings.Contains(check.Detail, "TCP and UDP") || !strings.Contains(check.Detail, "TUN uses") {
			t.Fatalf("engine check = %+v, want the probed external version and capabilities", check)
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

// TestTunEnableAppliesExternalBypassAndDisableClears proves TUN is allowed with
// the external engine and that enable/disable switch sockopt.interface on the
// external runtime.
func TestTunEnableAppliesExternalBypassAndDisableClears(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-tun"))
	writeStubXray(t, paths)
	fake := &stubExternal{}
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc := newExternalService(t, st, paths, fake, rt)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	if calls := fake.bypasses(); len(calls) != 0 {
		t.Fatalf("bypass calls before TUN start = %v, want none", calls)
	}
	if _, err := svc.tunEnable(ctx); err != nil {
		t.Fatalf("tun enable with external engine: %v", err)
	}
	if calls := fake.bypasses(); len(calls) != 1 || calls[0] != "eth0" {
		t.Fatalf("bypass calls after enable = %v, want [eth0]", calls)
	}
	if enables, _ := rt.counts(); enables != 1 {
		t.Fatalf("TUN enables = %d, want 1", enables)
	}
	if _, err := svc.tunDisable(ctx); err != nil {
		t.Fatalf("tun disable: %v", err)
	}
	if calls := fake.bypasses(); len(calls) != 2 || calls[0] != "eth0" || calls[1] != "" {
		t.Fatalf("bypass calls after disable = %v, want [eth0, empty]", calls)
	}
	if disables, _ := rt.counts(); disables != 1 {
		t.Fatalf("TUN disables = %d, want 1", disables)
	}
	if svc.Snapshot().Config.TunEnabled {
		t.Fatal("tun disable kept the persisted preference")
	}
	if svc.bypass.Active() || svc.tunBypassInterface != "" {
		t.Fatalf("bypass state after disable = active:%v iface:%q, want off/empty", svc.bypass.Active(), svc.tunBypassInterface)
	}
}

// TestTunEnableFailsClosedWhenExternalBypassFails proves a failed external
// interface bind refuses TUN with the stable reason and leaves no bypass or
// coverage active.
func TestTunEnableFailsClosedWhenExternalBypassFails(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-loop"))
	writeStubXray(t, paths)
	fake := &stubExternal{bypassErr: errors.New("cannot bind interface")}
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc := newExternalService(t, st, paths, fake, rt)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	_, err := svc.tunEnable(ctx)
	if err == nil {
		t.Fatal("tun enable succeeded although the external interface bind failed")
	}
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported || opErr.Detail["reason"] != string(contract.TunReasonExternalLoopRisk) {
		t.Fatalf("tun enable error = %+v, want unsupported/%s", err, contract.TunReasonExternalLoopRisk)
	}
	if enables, _ := rt.counts(); enables != 0 {
		t.Fatalf("TUN runtime was enabled %d time(s) after the bypass failed", enables)
	}
	if svc.bypass.Active() || svc.tunBypassInterface != "" {
		t.Fatalf("bypass remained active after the refusal: active=%v iface=%q", svc.bypass.Active(), svc.tunBypassInterface)
	}
	if calls := fake.bypasses(); len(calls) != 1 || calls[0] != "eth0" {
		t.Fatalf("bypass calls = %v, want the failed eth0 attempt only", calls)
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Tun == nil || data.Tun.State != contract.TunOff || data.Tun.LastError != contract.TunReasonExternalLoopRisk ||
		!strings.Contains(data.Tun.Detail, "external Xray engine cannot bind") {
		t.Fatalf("status.tun = %+v, want off with external_loop_risk", data.Tun)
	}
	if !data.Engine.Available || !data.Engine.Healthy {
		t.Fatalf("engine status = %+v, want the previous safe runtime still available", data.Engine)
	}
}

// TestTunReenableReplacementFailureKeepsActiveBypass proves a failed external
// bypass replacement while TUN is already live restores the previous physical
// interface instead of deactivating app dials under a live overlay.
func TestTunReenableReplacementFailureKeepsActiveBypass(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-reenable"))
	writeStubXray(t, paths)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fake := &stubExternal{}
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc := newExternalService(t, st, paths, fake, rt)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	if !svc.bypass.Active() || svc.tunBypassInterface != "eth0" {
		t.Fatalf("initial bypass active=%v iface=%q, want active eth0", svc.bypass.Active(), svc.tunBypassInterface)
	}
	beforeEnables, _ := rt.counts()
	svc.discoverInterface = func() (string, error) { return "eth1", nil }
	fake.mu.Lock()
	fake.bypassErr = errors.New("cannot bind eth1")
	fake.mu.Unlock()
	_, err := svc.tunEnable(ctx)
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported || opErr.Detail["reason"] != string(contract.TunReasonExternalLoopRisk) {
		t.Fatalf("tun enable error = %+v, want unsupported/%s", err, contract.TunReasonExternalLoopRisk)
	}
	if !svc.bypass.Active() || svc.bypass.Interface() != "eth0" || svc.tunBypassInterface != "eth0" {
		t.Fatalf("failed re-enable disturbed live bypass: active=%v iface=%q service=%q",
			svc.bypass.Active(), svc.bypass.Interface(), svc.tunBypassInterface)
	}
	if afterEnables, _ := rt.counts(); afterEnables != beforeEnables {
		t.Fatalf("TUN enable count changed from %d to %d after failed replacement", beforeEnables, afterEnables)
	}
	if st, err := rt.Status(ctx); err != nil || st.State != contract.TunOn {
		t.Fatalf("live TUN state = %+v err=%v, want still on", st, err)
	}
	if !svc.external.Healthy() {
		t.Fatal("previous external runtime became unhealthy after failed replacement")
	}
	if calls := fake.bypasses(); len(calls) != 1 || calls[0] != "eth1" {
		t.Fatalf("bypass calls = %v, want only failed eth1 attempt", calls)
	}
}

// TestStartupClearsStaleExternalConfig proves startNetwork removes credential
// config left by an abrupt previous service death, even in stopped mode.
func TestStartupClearsStaleExternalConfig(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	for _, stopped := range []bool{false, true} {
		t.Run(fmt.Sprintf("stopped=%v", stopped), func(t *testing.T) {
			st, paths := newServiceStore(t)
			freePortConfig(t, st)
			disableAutoUpdateChecks(t, st)
			writeStubXray(t, paths)
			if stopped {
				if _, err := st.Mutate(ctx, func(s *contract.State) error {
					s.PolicyVersion++
					s.Mode = contract.ModeStopped
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			extDir := filepath.Join(paths.StateDir, externalConfigDirName)
			if err := os.MkdirAll(extDir, 0o700); err != nil {
				t.Fatal(err)
			}
			stale := []string{
				filepath.Join(extDir, "xray.json"),
				filepath.Join(extDir, ".xray-next.json"),
				filepath.Join(extDir, ".xray-leftover.json"),
			}
			for _, path := range stale {
				if err := os.WriteFile(path, []byte(`{"stale":"credential"}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			svc := newExternalService(t, st, paths, &stubExternal{}, nil)
			if err := svc.StartNetwork(ctx); err != nil {
				t.Fatalf("StartNetwork: %v", err)
			}
			for _, path := range stale {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("stale config %s survived start: %v", filepath.Base(path), err)
				}
			}
		})
	}
}

// TestTunStartupCreatesExternalRuntimeWithBypass proves a service started with
// TUN already enabled constructs the external runtime with sockopt.interface
// from the start, before any traffic exits can be dialed.
func TestTunStartupCreatesExternalRuntimeWithBypass(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	writeStubXray(t, paths)
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc := newExternalService(t, st, paths, nil, rt)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	ext, ok := svc.external.(*externalRuntime)
	if !ok {
		t.Fatalf("external runtime = %T, want *externalRuntime", svc.external)
	}
	if ext.opts.BypassInterface != "eth0" || ext.bypass != "eth0" || svc.tunBypassInterface != "eth0" {
		t.Fatalf("bypass wiring = opts:%q runtime:%q service:%q, want eth0", ext.opts.BypassInterface, ext.bypass, svc.tunBypassInterface)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Tun == nil || status.Tun.State != contract.TunOn || status.Tun.LastError != "" {
		t.Fatalf("status.tun = %+v, want on without loop risk", status.Tun)
	}
	if err := svc.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if ext.bypass != "" {
		t.Fatalf("external runtime bypass after shutdown = %q, want cleared", ext.bypass)
	}
}

// TestDNSOnRunsWithExternalEngineAndTUN proves DNS-through-pool is no longer
// excluded when the external engine is active.
func TestDNSOnRunsWithExternalEngineAndTUN(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	base, err := st.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tun := newDNSTun(contract.TunOn)
	tun.mu.Lock()
	tun.status.SocksAddress = base.Config.SOCKSListen
	tun.mu.Unlock()
	seedDNSState(t, st, []contract.Record{vlessTestRecord("x-ext-dns")}, true, false,
		"https://"+controlTestResolverIP+"/dns-query", contract.ModeProxyAll)
	writeStubXray(t, paths)
	fake := &stubExternal{}
	dial := controlDialTo("127.0.0.1:1")
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: tun, External: fake, DNSDial: dial,
		Bypass:            egress.NewController(),
		PhysicalInterface: func() (string, error) { return "eth0", nil },
		TunBindingCheck:   func() error { return nil },
		TunTargetLive:     func(string) bool { return false },
		TunLinkPresent:    func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = svc.Close(context.Background())
		svc.stopDNSRuntimeLocked()
	})
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	data, err := svc.dnsOnOp(ctx)
	if err != nil {
		t.Fatalf("dns on with external engine and TUN: %v", err)
	}
	if data.DNS.Desired != contract.DNSModePool || data.DNS.Actual != contract.DNSActualPool ||
		data.DNS.State != contract.DNSStateApplied {
		t.Fatalf("status.dns = %+v, want pool/applied", data.DNS)
	}
	if slicesContains(data.Warnings, string(contract.DNSWarningPoolUnsupported)) {
		t.Fatalf("dns on warnings = %v, still claims pool DNS unsupported", data.Warnings)
	}
	if !svc.Snapshot().Config.DNSViaPool {
		t.Fatal("dns on did not persist the pool wish")
	}
	if fake.syncedCount() != 1 {
		t.Fatalf("external runtime synced %d exits, want one", fake.syncedCount())
	}
	call, ok := tun.lastConfigure()
	if !ok || call.DNS == nil || call.DNS.Mode != contract.DNSModePool {
		t.Fatalf("tun configure call = %+v, want pool DNS", call)
	}
	status, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.DNS.Actual != contract.DNSActualPool || status.Tun == nil || status.Tun.DNS != contract.TunDNSPool {
		t.Fatalf("status = dns:%+v tun:%+v, want pool DNS mirrored", status.DNS, status.Tun)
	}
	if !status.Engine.Available || !status.Engine.Healthy {
		t.Fatalf("engine status = %+v, want external engine available with DNS on", status.Engine)
	}
}

// TestUDPModeChangesAllowedWithExternalEngine proves non-off UDP modes can be
// set while the external engine is configured and active.
func TestUDPModeChangesAllowedWithExternalEngine(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-udp"))
	writeStubXray(t, paths)
	fake := &stubExternal{}
	svc := newExternalService(t, st, paths, fake, nil)
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	for _, mode := range []string{"on-block", "on-fallback"} {
		if _, err := svc.configSet(ctx, "udp_mode", mode); err != nil {
			t.Fatalf("config set udp_mode=%s with external engine: %v", mode, err)
		}
		persisted, err := loadConfigSnapshot(t, ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		if string(persisted.UDPMode) != mode {
			t.Fatalf("persisted udp_mode = %q, want %s", persisted.UDPMode, mode)
		}
	}
	if _, err := svc.udpModeOp(ctx, "off"); err != nil {
		t.Fatalf("udp mode off with external engine: %v", err)
	}
	if data, err := svc.udpStatusOp(ctx); err != nil {
		t.Fatal(err)
	} else if string(data.UDPMode) != "off" {
		t.Fatalf("udp status mode = %q, want off", data.UDPMode)
	}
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

// fakeExternalProcess implements externalProcess for direct externalRuntime
// replacement tests.
type fakeExternalProcess struct {
	mu           sync.Mutex
	exits        []xrayexec.Exit
	healthy      bool
	syncErr      error
	syncs        int
	replaceSyncs int
	stopCalls    int
}

func (p *fakeExternalProcess) Sync(_ context.Context, exits []xrayexec.Exit) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.syncs++
	if p.syncErr != nil {
		p.healthy = false
		p.exits = nil
		return p.syncErr
	}
	p.exits = append([]xrayexec.Exit(nil), exits...)
	p.healthy = true
	return nil
}

func (p *fakeExternalProcess) SyncReplacing(ctx context.Context, exits []xrayexec.Exit) error {
	p.mu.Lock()
	p.replaceSyncs++
	p.mu.Unlock()
	return p.Sync(ctx, exits)
}

func (p *fakeExternalProcess) HandoffByID(id string) (contract.SidecarHandoff, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.healthy {
		return contract.SidecarHandoff{}, false
	}
	for _, exit := range p.exits {
		if exit.ID == id {
			return contract.SidecarHandoff{Address: "127.0.0.1:2", Username: "u", Password: "p"}, true
		}
	}
	return contract.SidecarHandoff{}, false
}

func (p *fakeExternalProcess) Healthy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.healthy
}

func (p *fakeExternalProcess) Stop(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopCalls++
	p.healthy = false
	p.exits = nil
	return nil
}

func (p *fakeExternalProcess) stopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopCalls > 0
}

func (p *fakeExternalProcess) exitCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.exits)
}

// TestExternalRuntimeBypassReplacementAndRollback proves replacement starts
// the new process with the requested sockopt.interface before stopping the old
// one, and a failed new Sync leaves the previous runtime serving.
func TestExternalRuntimeBypassReplacementAndRollback(t *testing.T) {
	ctx := context.Background()
	p1 := &fakeExternalProcess{}
	p2 := &fakeExternalProcess{}
	p3 := &fakeExternalProcess{syncErr: errors.New("bind failed")}
	p4 := &fakeExternalProcess{}
	queue := []*fakeExternalProcess{p1, p2, p3, p4}
	var optsSeen []xrayexec.Options
	start := func(opts xrayexec.Options) (externalProcess, error) {
		optsSeen = append(optsSeen, opts)
		if len(queue) == 0 {
			return nil, errors.New("no fake process left")
		}
		p := queue[0]
		queue = queue[1:]
		return p, nil
	}
	rt, err := newExternalRuntimeWith(xrayexec.Options{Executable: "/x", ConfigDir: t.TempDir()}, "", start)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Stop(context.Background()) })
	if len(optsSeen) != 1 || optsSeen[0].BypassInterface != "" {
		t.Fatalf("initial opts = %+v, want empty bypass", optsSeen)
	}
	exits := []engine.ExternalExit{{ID: "x", Tag: "rl-x", Outbound: []byte(`{"protocol":"vless"}`)}}
	if err := rt.Sync(ctx, exits); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if !p1.Healthy() || p1.exitCount() != 1 {
		t.Fatalf("initial process healthy=%v exits=%d, want healthy with one exit", p1.Healthy(), p1.exitCount())
	}
	if err := rt.SetBypassInterface(ctx, "eth0"); err != nil {
		t.Fatalf("SetBypassInterface eth0: %v", err)
	}
	if len(optsSeen) != 2 || optsSeen[1].BypassInterface != "eth0" {
		t.Fatalf("replacement opts = %+v, want chain bypass eth0", optsSeen)
	}
	if !p1.stopped() {
		t.Fatal("old process was not stopped after the replacement was published")
	}
	if p2.replaceSyncs != 1 || p1.replaceSyncs != 0 {
		t.Fatalf("replacement sync calls: old=%d new=%d, want 0/1", p1.replaceSyncs, p2.replaceSyncs)
	}
	if !p2.Healthy() || p2.exitCount() != 1 || rt.bypass != "eth0" || rt.opts.BypassInterface != "eth0" {
		t.Fatalf("replacement state = healthy:%v exits:%d bypass:%q opts:%q", p2.Healthy(), p2.exitCount(), rt.bypass, rt.opts.BypassInterface)
	}
	if _, ok := rt.HandoffByID("x"); !ok {
		t.Fatal("replacement process has no handoff for the exit")
	}
	// Same interface is a no-op, not another restart.
	if err := rt.SetBypassInterface(ctx, "eth0"); err != nil {
		t.Fatalf("SetBypassInterface same name: %v", err)
	}
	if len(optsSeen) != 2 {
		t.Fatalf("same-name bypass created %d starts, want 2", len(optsSeen))
	}
	// A failed replacement keeps the previous safe runtime serving.
	if err := rt.SetBypassInterface(ctx, "eth1"); err == nil {
		t.Fatal("failed external replacement succeeded")
	}
	if len(optsSeen) != 3 || optsSeen[2].BypassInterface != "eth1" {
		t.Fatalf("failed replacement opts = %+v, want attempted eth1", optsSeen)
	}
	if !p3.stopped() || p3.exitCount() != 0 {
		t.Fatalf("failed replacement cleanup: stopped=%v exits=%d", p3.stopped(), p3.exitCount())
	}
	if p2.stopped() || !p2.Healthy() || rt.bypass != "eth0" || rt.opts.BypassInterface != "eth0" {
		t.Fatalf("previous runtime was disturbed: stopped=%v healthy=%v bypass=%q opts=%q", p2.stopped(), p2.Healthy(), rt.bypass, rt.opts.BypassInterface)
	}
	if _, ok := rt.HandoffByID("x"); !ok {
		t.Fatal("previous runtime lost its handoff after the failed replacement")
	}
	// Clearing the bypass replaces with a process carrying no interface and
	// withdraws the old one.
	if err := rt.SetBypassInterface(ctx, ""); err != nil {
		t.Fatalf("SetBypassInterface clear: %v", err)
	}
	if len(optsSeen) != 4 || optsSeen[3].BypassInterface != "" {
		t.Fatalf("clear opts = %+v, want empty bypass", optsSeen)
	}
	if !p2.stopped() || !p4.Healthy() || p4.exitCount() != 1 || rt.bypass != "" || rt.opts.BypassInterface != "" {
		t.Fatalf("cleared state = oldStopped:%v healthy:%v exits:%d bypass:%q opts:%q", p2.stopped(), p4.Healthy(), p4.exitCount(), rt.bypass, rt.opts.BypassInterface)
	}
	if err := rt.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, ok := rt.HandoffByID("x"); !p4.stopped() || rt.Healthy() || ok {
		t.Fatalf("after Stop: stopped=%v healthy=%v handoff=%v", p4.stopped(), rt.Healthy(), ok)
	}
	if err := rt.Sync(ctx, exits); err == nil {
		t.Fatal("Sync after Stop succeeded")
	}
}

func disableAutoUpdateChecks(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	disabled := false
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.Updates.Check = &disabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// materializingInstaller is the fake installer with just enough file layout
// for the start-time gate to verify an installed binary without network I/O.
type materializingInstaller struct {
	*fakeUpdateInstaller
}

func (m *materializingInstaller) Install(ctx context.Context, release update.Release, platform update.Platform) (update.InstallResult, error) {
	result, err := m.fakeUpdateInstaller.Install(ctx, release, platform)
	if err != nil {
		return update.InstallResult{}, err
	}
	if err := writeVersionScript(result.BinaryPath, result.Version); err != nil {
		return update.InstallResult{}, err
	}
	engineDir := filepath.Join(m.dir, string(update.EngineXray))
	// The real installer creates a current symlink next to the version dir.
	if err := os.Remove(filepath.Join(engineDir, "current")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return update.InstallResult{}, err
	}
	if err := os.Symlink(result.Version, filepath.Join(engineDir, "current")); err != nil {
		return update.InstallResult{}, err
	}
	return result, nil
}

func (s *Service) waitForUpdate(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal(msg)
}

// TestStartupAutoInstallsMissingXray proves a missing mandatory binary is
// installed once at startup through the verified installer seam, then the gate
// uses the installed version for this start.
func TestStartupAutoInstallsMissingXray(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	disableAutoUpdateChecks(t, st)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-install"))
	installDir := filepath.Join(paths.StateDir, externalEnginesDirName)
	if err := os.MkdirAll(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	accepted := &stubXrayChecker{release: release}
	installer := &materializingInstaller{fakeUpdateInstaller: newFakeInstaller(installDir)}
	fake := &stubExternal{}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, External: fake,
		UpdateChecker: accepted, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	if accepted.callCount() != 1 {
		t.Fatalf("startup release check calls = %d, want 1", accepted.callCount())
	}
	if installer.installCount() != 1 {
		t.Fatalf("startup installs = %d, want 1", installer.installCount())
	}
	if _, err := os.Stat(filepath.Join(installDir, "xray", "current", "xray")); err != nil {
		t.Fatalf("installed current binary missing: %v", err)
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !data.Engine.Available || !data.Engine.Healthy || data.Engine.Version != release.Version {
		t.Fatalf("engine status = %+v, want installed version %s available and healthy", data.Engine, release.Version)
	}
	if fake.syncedCount() != 1 || !svc.engine.HasExit(contract.ExitID("x-ext-install")) {
		t.Fatalf("installed engine wiring: synced=%d hasExit=%v", fake.syncedCount(), svc.engine.HasExit(contract.ExitID("x-ext-install")))
	}
}

// stubXrayChecker is a thread-safe checker for auto-install tests; its status
// can be switched between offline failure and a verified release.
type stubXrayChecker struct {
	mu      sync.Mutex
	calls   int
	release update.Release
	err     error
}

func (c *stubXrayChecker) Check(_ context.Context, engine update.Engine, current string) update.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.err != nil {
		return update.Status{Engine: engine, Current: current, Err: c.err}
	}
	return update.Status{
		Engine: engine, Current: current, Latest: c.release.Version,
		UpdateAvailable: true, Release: c.release, CheckedAt: time.Now().UTC(),
	}
}

func (c *stubXrayChecker) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *stubXrayChecker) set(err error, release update.Release) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
	if release.Version != "" {
		c.release = release
	}
}

// TestStartupAutoInstallFailsClosedAndRetriesInBackground proves an offline or
// failing install leaves startup fail-closed, schedules a bounded retry, and
// installs in the background without restarting the engine process.
func TestStartupAutoInstallFailsClosedAndRetriesInBackground(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	disableAutoUpdateChecks(t, st)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-retry"))
	installDir := filepath.Join(paths.StateDir, externalEnginesDirName)
	if err := os.MkdirAll(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	checker := &stubXrayChecker{
		err:     errors.New("network is offline"),
		release: release,
	}
	installer := &materializingInstaller{fakeUpdateInstaller: newFakeInstaller(installDir)}
	fake := &stubExternal{}
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, External: fake,
		UpdateChecker: checker, UpdateInstaller: installer, Now: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork with an offline install: %v", err)
	}
	if checker.callCount() != 1 || installer.installCount() != 0 {
		t.Fatalf("startup attempt calls=%d installs=%d, want 1/0", checker.callCount(), installer.installCount())
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Mode != engineModeExternal || data.Engine.Available || data.Engine.Healthy ||
		data.Engine.Failure != externalFailureGate ||
		!strings.Contains(data.Engine.Reason, "Xray executable") {
		t.Fatalf("engine status = %+v, want fail-closed gate failure", data.Engine)
	}
	if svc.engine.HasExit(contract.ExitID("x-ext-retry")) {
		t.Fatal("Xray-native exit registered while install was missing")
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if !strings.Contains(row.Error, "retrying") || !strings.Contains(row.Error, "network is offline") {
		t.Fatalf("update row error = %q, want bounded retry notice", row.Error)
	}
	svc.updates.mu.Lock()
	pending := svc.updates.engineInstallPending
	attempts := svc.updates.engineInstallAttempts
	next := svc.updates.engineInstallNext
	svc.updates.mu.Unlock()
	if !pending || attempts != 1 || !next.Equal(time.Date(2026, 12, 28, 1, 1, 0, 0, time.UTC)) {
		t.Fatalf("retry ledger = pending:%v attempts:%d next:%v, want pending/1/+1m", pending, attempts, next)
	}

	// The next probe tick before the delay is a no-op.
	svc.maybeRetryEngineInstall()
	time.Sleep(20 * time.Millisecond)
	if checker.callCount() != 1 {
		t.Fatalf("retry ran before its delay: calls=%d", checker.callCount())
	}
	clockMu.Lock()
	now = next
	clockMu.Unlock()
	checker.set(nil, release)
	svc.maybeRetryEngineInstall()
	svc.waitForUpdate(t, 5*time.Second, func() bool {
		svc.updates.mu.Lock()
		pending := svc.updates.engineInstallPending
		running := svc.updates.engineInstallRunning
		svc.updates.mu.Unlock()
		svc.opMu.Lock()
		reason := svc.externalReason
		svc.opMu.Unlock()
		return !pending && !running && checker.callCount() == 2 && strings.Contains(reason, "restart RouteLatch")
	}, "background install did not complete")
	if installer.installCount() != 1 {
		t.Fatalf("background installs = %d, want 1", installer.installCount())
	}
	if _, err := os.Stat(filepath.Join(installDir, "xray", "current", "xray")); err != nil {
		t.Fatalf("background-installed binary missing: %v", err)
	}
	// The running engine is not restarted: status stays fail-closed and names
	// the required restart; exits remain unregistered until that restart.
	data, err = svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Available || data.Engine.Healthy || !strings.Contains(data.Engine.Reason, "restart RouteLatch") {
		t.Fatalf("engine status after background install = %+v, want unavailable with restart notice", data.Engine)
	}
	if svc.engine.HasExit(contract.ExitID("x-ext-retry")) {
		t.Fatal("background install restarted the engine and registered exits")
	}
}

// TestStartupAutoInstallRetriesAreBounded proves repeated failures stop after
// five total attempts including startup, with capped exponential backoff.
func TestStartupAutoInstallRetriesAreBounded(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	disableAutoUpdateChecks(t, st)
	freePortConfig(t, st)
	installDir := filepath.Join(paths.StateDir, externalEnginesDirName)
	if err := os.MkdirAll(installDir, 0o700); err != nil {
		t.Fatal(err)
	}
	checker := &stubXrayChecker{err: errors.New("network is offline")}
	installer := &materializingInstaller{fakeUpdateInstaller: newFakeInstaller(installDir)}
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		UpdateChecker: checker, UpdateInstaller: installer, Now: clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	wantDelay := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}
	for attempt := 2; attempt <= externalInstallRetryMaxAttempts; attempt++ {
		svc.updates.mu.Lock()
		next := svc.updates.engineInstallNext
		if !svc.updates.engineInstallPending {
			svc.updates.mu.Unlock()
			t.Fatalf("attempt %d: retry was not pending after %d failures", attempt, attempt-1)
		}
		svc.updates.mu.Unlock()
		clockMu.Lock()
		now = next
		clockMu.Unlock()
		svc.maybeRetryEngineInstall()
		svc.waitForUpdate(t, 5*time.Second, func() bool {
			svc.updates.mu.Lock()
			defer svc.updates.mu.Unlock()
			if svc.updates.engineInstallRunning || svc.updates.engineInstallAttempts != attempt || checker.callCount() != attempt {
				return false
			}
			if attempt == externalInstallRetryMaxAttempts {
				return strings.Contains(svc.updates.actionErrs[update.EngineXray], "update install xray")
			}
			return true
		}, "bounded retry attempt did not finish")
		svc.updates.mu.Lock()
		gotAttempts := svc.updates.engineInstallAttempts
		pending := svc.updates.engineInstallPending
		nextAfter := svc.updates.engineInstallNext
		svc.updates.mu.Unlock()
		if gotAttempts != attempt {
			t.Fatalf("attempts after retry %d = %d, want %d", attempt, gotAttempts, attempt)
		}
		if attempt < externalInstallRetryMaxAttempts {
			if !pending {
				t.Fatalf("retry %d did not remain pending", attempt)
			}
			delay := nextAfter.Sub(next)
			want := wantDelay[attempt-1]
			if delay != want {
				t.Fatalf("retry %d delay = %v, want %v", attempt, delay, want)
			}
		} else if pending || !nextAfter.IsZero() {
			t.Fatalf("last retry still pending: pending=%v next=%v", pending, nextAfter)
		}
	}
	if checker.callCount() != externalInstallRetryMaxAttempts || installer.installCount() != 0 {
		t.Fatalf("bounded failure calls=%d installs=%d, want %d/0", checker.callCount(), installer.installCount(), externalInstallRetryMaxAttempts)
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if row.Error == "" || strings.Contains(row.Error, "retrying") ||
		!strings.Contains(row.Error, "update install xray") {
		t.Fatalf("final update row error = %q, want terminal manual-install guidance", row.Error)
	}
	// A much later tick starts no further attempt.
	clockMu.Lock()
	now = now.Add(24 * time.Hour)
	clockMu.Unlock()
	svc.maybeRetryEngineInstall()
	time.Sleep(20 * time.Millisecond)
	if checker.callCount() != externalInstallRetryMaxAttempts {
		t.Fatalf("bounded retry restarted after exhaustion: calls=%d", checker.callCount())
	}
}

// TestStartupAutoInstallSkipsUnsafeTunDownload proves startup does not start a
// network install while TUN coverage cannot be ruled out or bypassed safely.
func TestStartupAutoInstallSkipsUnsafeTunDownload(t *testing.T) {
	ctx := context.Background()
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	disableAutoUpdateChecks(t, st)
	freePortConfig(t, st)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.TunEnabled = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	checker := &stubXrayChecker{release: release}
	installer := &materializingInstaller{fakeUpdateInstaller: newFakeInstaller(filepath.Join(t.TempDir(), "engines"))}
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, Tun: rt,
		UpdateChecker: checker, UpdateInstaller: installer,
		Bypass:            egress.NewController(),
		PhysicalInterface: func() (string, error) { return "", errors.New("no physical interface") },
		TunBindingCheck:   func() error { return nil },
		TunTargetLive:     func(string) bool { return false },
		TunLinkPresent:    func() bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork must keep proxy available: %v", err)
	}
	if checker.callCount() != 0 || installer.installCount() != 0 {
		t.Fatalf("unsafe startup requested install: checks=%d installs=%d", checker.callCount(), installer.installCount())
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data.Engine.Available || !strings.Contains(data.Engine.Reason, "Xray executable") {
		t.Fatalf("engine status = %+v, want fail-closed missing binary", data.Engine)
	}
}

// TestStartupAutoInstallSkippedWithEnvOverride proves an explicit absolute
// override is never replaced or installed behind the user's back.
func TestStartupAutoInstallSkippedWithEnvOverride(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	disableAutoUpdateChecks(t, st)
	freePortConfig(t, st)
	storeTestRecords(t, st, vlessTestRecord("x-ext-env"))
	envScript := writeXrayVersionScript(t, t.TempDir(), stubXrayVersion)
	t.Setenv(externalExecEnv, envScript)
	checker := &stubXrayChecker{}
	installer := &materializingInstaller{fakeUpdateInstaller: newFakeInstaller(filepath.Join(t.TempDir(), "engines"))}
	fake := &stubExternal{}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, External: fake,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	if err := svc.StartNetwork(ctx); err != nil {
		t.Fatalf("StartNetwork: %v", err)
	}
	if checker.callCount() != 0 || installer.installCount() != 0 {
		t.Fatalf("env override triggered install: checks=%d installs=%d", checker.callCount(), installer.installCount())
	}
	data, err := svc.status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !data.Engine.Available || !data.Engine.Healthy || data.Engine.Version != stubXrayVersion {
		t.Fatalf("engine status = %+v, want env override available", data.Engine)
	}
}
