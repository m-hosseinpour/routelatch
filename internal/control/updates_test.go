package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/update"
)

type fakeUpdateChecker struct {
	mu       sync.Mutex
	calls    []update.Engine
	statuses map[update.Engine]update.Status
}

func (f *fakeUpdateChecker) Check(_ context.Context, engine update.Engine, current string) update.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, engine)
	status := f.statuses[engine]
	status.Engine = engine
	status.Current = current
	if status.CheckedAt.IsZero() {
		status.CheckedAt = time.Now().UTC()
	}
	return status
}

func (f *fakeUpdateChecker) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeUpdateInstaller struct {
	mu         sync.Mutex
	dir        string
	current    map[update.Engine]string
	installs   []update.Release
	installErr error
}

func newFakeInstaller(dir string) *fakeUpdateInstaller {
	return &fakeUpdateInstaller{dir: dir, current: make(map[update.Engine]string)}
}

func (f *fakeUpdateInstaller) Dir() string { return f.dir }

func (f *fakeUpdateInstaller) Current(engine update.Engine) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if version := f.current[engine]; version != "" {
		return version, nil
	}
	return "", update.ErrNotInstalled
}

func (f *fakeUpdateInstaller) CurrentPath(engine update.Engine) (string, error) {
	version, err := f.Current(engine)
	if err != nil {
		return "", err
	}
	return filepath.Join(f.dir, string(engine), version, string(engine)), nil
}

func (f *fakeUpdateInstaller) Install(_ context.Context, release update.Release, _ update.Platform) (update.InstallResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.installErr != nil {
		return update.InstallResult{}, f.installErr
	}
	f.installs = append(f.installs, release)
	f.current[release.Engine] = release.Version
	return update.InstallResult{
		Engine: release.Engine, Version: release.Version,
		BinaryPath: filepath.Join(f.dir, string(release.Engine), release.Version, string(release.Engine)),
	}, nil
}

func (f *fakeUpdateInstaller) installCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.installs)
}

func updateTestRelease(t *testing.T, engine update.Engine, tag string) update.Release {
	t.Helper()
	if _, err := update.CompareVersions(engine, tag, tag); err != nil {
		t.Fatalf("tag %q: %v", tag, err)
	}
	release := update.Release{
		Engine: engine, Tag: tag,
		Version: strings.TrimPrefix(tag, "v"),
	}
	platform := update.Platform{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}
	name, err := update.AssetName(engine, release.Version, platform)
	if err != nil {
		t.Fatalf("asset name: %v", err)
	}
	sum := sha256.Sum256([]byte("asset"))
	release.Assets = []update.Asset{{
		Name: name, Size: 1, URL: "https://github.com/example/asset",
		Digest: "sha256:" + hex.EncodeToString(sum[:]),
	}}
	return release
}

func TestUpdateAutoCheckDisabledIssuesNoRequest(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"tag_name":"v26.3.28","draft":false,"prerelease":false}`))
	}))
	defer server.Close()

	st, paths := newServiceStore(t)
	disabled := false
	if _, err := st.MutateConfig(context.Background(), func(cfg *contract.Config) error {
		cfg.Updates.Check = &disabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: os.Stderr,
		UpdateFactory: NewUpdateFactory(UpdateFactoryConfig{StateDir: paths.StateDir, BaseURL: server.URL}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if svc.updateChecker == nil {
		t.Fatal("production factory did not wire a checker")
	}
	svc.maybeAutoCheck()
	svc.maybeAutoCheck()
	time.Sleep(50 * time.Millisecond)
	if got := requests.Load(); got != 0 {
		t.Fatalf("disabled automatic checks issued %d HTTP request(s)", got)
	}
	if status := svc.updateStatusData(context.Background()); status.Enabled {
		t.Fatalf("status enabled = true while the preference is off: %+v", status)
	}
}

func TestUpdateAutoCheckRunsOncePerInterval(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"tag_name":"v26.3.28","draft":false,"prerelease":false}`))
	}))
	defer server.Close()

	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	writeStubXrayVersion(t, paths, "26.3.27")
	// The resolved sidecar makes the sing-box check reach HTTP as well.
	sidecarDir := filepath.Join(paths.StateDir, "engines", "sing-box", "current")
	if err := os.MkdirAll(sidecarDir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho 'sing-box version 1.14.4'\n"
	if err := os.WriteFile(filepath.Join(sidecarDir, "sing-box"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
		UpdateFactory: NewUpdateFactory(UpdateFactoryConfig{StateDir: paths.StateDir, BaseURL: server.URL}),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(want int64) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if requests.Load() >= want {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("HTTP requests = %d, want %d", requests.Load(), want)
	}
	svc.maybeAutoCheck()
	waitFor(2)
	// Wait for the in-flight flag to clear so a second call would be due.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		svc.updates.mu.Lock()
		checking := svc.updates.checking
		svc.updates.mu.Unlock()
		if !checking {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	svc.maybeAutoCheck()
	time.Sleep(50 * time.Millisecond)
	if got := requests.Load(); got != 2 {
		t.Fatalf("same-day checks issued %d requests, want 2", got)
	}
	nowMu.Lock()
	now = now.Add(autoCheckInterval)
	nowMu.Unlock()
	svc.maybeAutoCheck()
	waitFor(4)
}

func TestUpdateAutoInstallPolicyAndRefusal(t *testing.T) {
	ctx := context.Background()
	installsDir := t.TempDir()
	installer := newFakeInstaller(installsDir)
	checker := &fakeUpdateChecker{}
	st, paths := newServiceStore(t)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: os.Stderr,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	patch := updateTestRelease(t, update.EngineXray, "v26.12.23")
	patchStatus := []update.Status{{
		Engine: update.EngineXray, Current: minimumExternalXrayVersion, Latest: patch.Version,
		UpdateAvailable: true, Release: patch,
	}}
	// Automatic install is off by default.
	svc.autoInstallUpdates(context.Background(), patchStatus)
	if installer.installCount() != 0 {
		t.Fatal("auto-install ran while the preference was off")
	}
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.Updates.AutoInstall = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Rebuild the service snapshot so it observes the persisted preference.
	svc, err = NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: os.Stderr,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.autoInstallUpdates(context.Background(), patchStatus)
	if installer.installCount() != 1 {
		t.Fatalf("patch installs = %d, want 1", installer.installCount())
	}
	below := updateTestRelease(t, update.EngineXray, "v26.12.21")
	svc.autoInstallUpdates(context.Background(), []update.Status{{
		Engine: update.EngineXray, Current: "26.12.20", Latest: below.Version,
		UpdateAvailable: true, Release: below,
	}})
	if installer.installCount() != 1 {
		t.Fatal("a release below the minimum Xray version was auto-installed")
	}
	major := updateTestRelease(t, update.EngineXray, "v27.1.1")
	svc.autoInstallUpdates(context.Background(), []update.Status{{
		Engine: update.EngineXray, Current: patch.Version, Latest: major.Version,
		UpdateAvailable: true, Release: major,
	}})
	if installer.installCount() != 1 {
		t.Fatal("a major update installed without confirmation")
	}

	lockedDir := t.TempDir()
	if err := os.Chmod(lockedDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockedDir, 0o755) })
	locked := newFakeInstaller(lockedDir)
	svc.updateInstaller = locked
	svc.autoInstallUpdates(context.Background(), patchStatus)
	if locked.installCount() != 0 {
		t.Fatal("auto-install wrote to a non-writable install root")
	}
	if _, err := svc.updateInstallOp(ctx, "xray"); err == nil {
		t.Fatal("manual install did not refuse a non-writable install root")
	} else if kind := failureKindOfControl(t, err); kind != contract.PolicyDenied {
		t.Fatalf("manual install refusal kind = %q, want policy_denied", kind)
	}
}

func TestUpdateStatusShape(t *testing.T) {
	st, paths := newServiceStore(t)
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: os.Stderr,
		UpdateChecker: &fakeUpdateChecker{}, UpdateInstaller: newFakeInstaller(t.TempDir()),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(svc.updateStatusData(context.Background()))
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"enabled", "auto_install", "checking", "engines"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("update status has no %q key: %s", key, raw)
		}
	}
	engines, ok := body["engines"].([]any)
	if !ok || len(engines) != 2 {
		t.Fatalf("engines = %v", body["engines"])
	}
	row, _ := engines[0].(map[string]any)
	for _, key := range []string{"engine", "update_available", "kind", "installed", "confirmation_required"} {
		if _, ok := row[key]; !ok {
			t.Fatalf("engine row has no %q key: %v", key, row)
		}
	}
}

func TestUpdateFactoryUsesServiceDial(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"tag_name":"v26.3.28","draft":false,"prerelease":false}`))
	}))
	defer server.Close()

	factory := NewUpdateFactory(UpdateFactoryConfig{StateDir: t.TempDir(), BaseURL: server.URL})
	var dials atomic.Int64
	parts, err := factory(func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return (&net.Dialer{}).DialContext(ctx, network, address)
	})
	if err != nil {
		t.Fatal(err)
	}
	parts.Checker.Check(context.Background(), update.EngineXray, "26.3.27")
	if dials.Load() == 0 || requests.Load() == 0 {
		t.Fatalf("factory did not use the supplied dial (dials=%d requests=%d)", dials.Load(), requests.Load())
	}
}

func TestConfigSetTLSFragmentMentionsNextStart(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	data, err := svc.configSet(context.Background(), "privacy.tls_fragment", "on")
	if err != nil {
		t.Fatal(err)
	}
	if !data.Values.TLSFragment || !strings.Contains(data.Notice, "next engine start") {
		t.Fatalf("config set = %+v", data)
	}
	if !strings.Contains(data.Notice, TLSFragmentWarning) ||
		!strings.Contains(data.Notice, "Cloudflare-fronted") ||
		!strings.Contains(data.Notice, "time out") {
		t.Fatalf("enabling TLS fragmentation did not warn about rejected fragmented handshakes: %q", data.Notice)
	}
	off, err := svc.configSet(context.Background(), "privacy.tls_fragment", "off")
	if err != nil {
		t.Fatal(err)
	}
	if off.Values.TLSFragment || strings.Contains(off.Notice, "Cloudflare-fronted") {
		t.Fatalf("disabling TLS fragmentation kept the enable warning: %+v", off)
	}
	// The import preview validates with the same option Start receives.
	rec := contract.Record{
		ID: "x-frag", DedupeKey: "sha256:x-frag",
		Protocol: contract.ProtocolVLESS, Server: "127.0.0.1", Port: 443,
		Credentials: contract.Credentials{UserID: "11111111-1111-1111-1111-111111111111"},
		Transport:   contract.TransportRaw, Security: contract.SecurityTLS,
		SNI: "rl.test", Status: contract.RecordUnknown,
	}
	if _, err := svc.buildCheck(rec); err != nil {
		t.Fatalf("preview with the fragment option: %v", err)
	}
}

func failureKindOfControl(t *testing.T, err error) contract.ErrorKind {
	t.Helper()
	var failure *contract.Failure
	if errors.As(err, &failure) {
		return failure.Kind
	}
	var opErr *OpError
	if errors.As(err, &opErr) {
		return opErr.Kind
	}
	t.Fatalf("error %v has no typed kind", err)
	return ""
}

func updateEngineRow(t *testing.T, data UpdateStatusData, eng update.Engine) UpdateEngineStatus {
	t.Helper()
	for _, row := range data.Engines {
		if row.Engine == eng {
			return row
		}
	}
	t.Fatalf("update status has no %s row: %+v", eng, data.Engines)
	return UpdateEngineStatus{}
}

// newInstallTestService builds a service with injected update seams, without
// any network access.
func newInstallTestService(t *testing.T, checker UpdateChecker, installer UpdateInstaller) *Service {
	t.Helper()
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// TestUpdateInstallXrayInstallsWhenAbsent proves an absent external binary is
// installed even when the latest stable release equals the minimum supported
// version.
func TestUpdateInstallXrayInstallsWhenAbsent(t *testing.T) {
	clearSidecarEnv(t)
	t.Setenv(externalExecEnv, "")
	ctx := context.Background()
	release := updateTestRelease(t, update.EngineXray, "v"+minimumExternalXrayVersion)
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: false, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	before := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if before.Installed {
		t.Fatalf("status before install = %+v, want installed=false", before)
	}
	data, err := svc.updateInstallOp(ctx, "xray")
	if err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	if !data.Installed || data.Version != release.Version {
		t.Fatalf("install data = %+v, want version %s installed", data, release.Version)
	}
	if installer.installCount() != 1 {
		t.Fatalf("installs = %d, want 1", installer.installCount())
	}
	if !strings.Contains(data.Notice, "restart") {
		t.Fatalf("notice = %q, want a restart notice", data.Notice)
	}
	after := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if !after.Installed || after.Current != release.Version {
		t.Fatalf("status after install = %+v, want installed current=%s", after, release.Version)
	}
}

func TestUpdateInstallXrayAlreadyInstalledAtLatestIsNoOp(t *testing.T) {
	clearSidecarEnv(t)
	t.Setenv(externalExecEnv, "")
	ctx := context.Background()
	release := updateTestRelease(t, update.EngineXray, "v"+minimumExternalXrayVersion)
	installer := newFakeInstaller(t.TempDir())
	installer.current[update.EngineXray] = release.Version
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: false, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	data, err := svc.updateInstallOp(ctx, "xray")
	if err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	if !data.Installed || data.Version != release.Version {
		t.Fatalf("install data = %+v, want the already-installed release", data)
	}
	if installer.installCount() != 0 {
		t.Fatalf("installs = %d, want 0 for an already-installed release", installer.installCount())
	}
	if !strings.Contains(data.Notice, "restart required") || !strings.Contains(data.Notice, "already installed") {
		t.Fatalf("notice = %q, want the already-installed restart notice", data.Notice)
	}
}

func TestUpdateInstallXrayRefusesLatestOlderThanMinimum(t *testing.T) {
	clearSidecarEnv(t)
	ctx := context.Background()
	older := "v20.1.1"
	if cmp, err := update.CompareVersions(update.EngineXray, strings.TrimPrefix(older, "v"), minimumExternalXrayVersion); err != nil || cmp >= 0 {
		t.Fatalf("test release %s is not older than minimum %s (cmp=%d err=%v)", older, minimumExternalXrayVersion, cmp, err)
	}
	release := updateTestRelease(t, update.EngineXray, older)
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: false, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	_, err := svc.updateInstallOp(ctx, "xray")
	if err == nil {
		t.Fatal("install of a release older than the minimum supported version was attempted")
	}
	if kind := failureKindOfControl(t, err); kind != contract.PolicyDenied {
		t.Fatalf("refusal kind = %q, want policy_denied", kind)
	}
	if !strings.Contains(err.Error(), "older than the minimum supported version") {
		t.Fatalf("refusal = %v, want the minimum-version requirement", err)
	}
	if installer.installCount() != 0 {
		t.Fatalf("installs = %d, want 0", installer.installCount())
	}
}

func TestUpdateInstallSingBoxInstallsWhenAbsent(t *testing.T) {
	clearSidecarEnv(t)
	ctx := context.Background()
	release := updateTestRelease(t, update.EngineSingBox, "v1.14.4")
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineSingBox: {Latest: release.Version, UpdateAvailable: true, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	before := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineSingBox)
	if before.Installed || before.Current != "" {
		t.Fatalf("status before install = %+v, want installed=false current=\"\"", before)
	}
	data, err := svc.updateInstallOp(ctx, "sing-box")
	if err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	if !data.Installed || data.Version != release.Version {
		t.Fatalf("install data = %+v, want version %s installed", data, release.Version)
	}
	if installer.installCount() != 1 {
		t.Fatalf("installs = %d, want 1", installer.installCount())
	}
}

// TestUpdateInstallXrayEnvOverrideKeepsStatusOnEnvBinary proves the post-install
// overlay never claims a managed pointer that runtime precedence will not use.
func TestUpdateInstallXrayEnvOverrideKeepsStatusOnEnvBinary(t *testing.T) {
	ctx := context.Background()
	envScript := writeXrayVersionScript(t, t.TempDir(), "27.1.1")
	t.Setenv(externalExecEnv, envScript)
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: true, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	data, err := svc.updateInstallOp(ctx, "xray")
	if err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	if data.Current != "27.1.1" || data.Version != release.Version {
		t.Fatalf("install data = %+v, want current=27.1.1 managed=%s", data, release.Version)
	}
	if !strings.Contains(data.Notice, externalExecEnv) || !strings.Contains(data.Notice, "takes precedence") {
		t.Fatalf("notice = %q, want the environment override named", data.Notice)
	}
	if strings.Contains(data.Notice, "restart required") {
		t.Fatalf("notice = %q still claims the managed pointer will be used", data.Notice)
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if row.Current != "27.1.1" || row.Path != envScript {
		t.Fatalf("status row = %+v, want the environment binary still current", row)
	}
	if !row.Installed || row.InstalledVersion != release.Version {
		t.Fatalf("status row = %+v, want the managed install shown separately", row)
	}
	if !strings.Contains(row.InstalledPath, release.Version) {
		t.Fatalf("installed path = %q, want the managed version", row.InstalledPath)
	}
}

func TestUpdateInstallSingBoxEnvOverrideKeepsStatusOnEnvBinary(t *testing.T) {
	ctx := context.Background()
	clearSidecarEnv(t)
	envScript := writeSingBoxVersionScript(t, t.TempDir(), "1.13.0")
	t.Setenv(sidecarExecutableEnv, envScript)
	release := updateTestRelease(t, update.EngineSingBox, "v1.14.4")
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineSingBox: {Latest: release.Version, UpdateAvailable: true, Release: release},
	}}
	svc := newInstallTestService(t, checker, installer)

	data, err := svc.updateInstallOp(ctx, "sing-box")
	if err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	if data.Current != "1.13.0" || data.Version != release.Version {
		t.Fatalf("install data = %+v, want current=1.13.0 managed=%s", data, release.Version)
	}
	if !strings.Contains(data.Notice, sidecarExecutableEnv) || !strings.Contains(data.Notice, "takes precedence") {
		t.Fatalf("notice = %q, want the environment override named", data.Notice)
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineSingBox)
	if row.Current != "1.13.0" || row.Path != envScript {
		t.Fatalf("status row = %+v, want the environment binary still current", row)
	}
	if !row.Installed || row.InstalledVersion != release.Version {
		t.Fatalf("status row = %+v, want the managed install shown separately", row)
	}
}

// TestUpdateStatusManagedXrayIsCurrentAfterRestart proves the managed
// install under the data directory is the running external engine after a
// restart; there is no embedded core to keep current instead.
func TestUpdateStatusManagedXrayIsCurrentAfterRestart(t *testing.T) {
	clearSidecarEnv(t)
	t.Setenv(externalExecEnv, "")
	ctx := context.Background()
	st, paths := newServiceStore(t)
	installer := newFakeInstaller(filepath.Join(paths.StateDir, externalEnginesDirName))
	installer.current[update.EngineXray] = "27.2.1"
	versionDir := filepath.Join(installer.dir, "xray", "27.2.1")
	writeXrayVersionScript(t, versionDir, "27.2.1")
	engineDir := filepath.Join(installer.dir, "xray")
	if err := os.Symlink("27.2.1", filepath.Join(engineDir, "current")); err != nil {
		t.Fatal(err)
	}
	managedPath := filepath.Join(versionDir, "xray")
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: false, Release: release},
	}}

	// Fresh services model restarts: only the installer files remain.
	for attempt := 0; attempt < 2; attempt++ {
		svc, err := NewService(ctx, Options{
			Store: st, Paths: paths, LogOutput: io.Discard,
			UpdateChecker: checker, UpdateInstaller: installer,
		})
		if err != nil {
			t.Fatal(err)
		}
		check := func(when string) {
			t.Helper()
			row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
			if row.Current != release.Version || row.Path != managedPath {
				t.Fatalf("attempt %d %s row = %+v, want the managed external binary current", attempt, when, row)
			}
			if row.InstalledVersion != release.Version || row.InstalledPath != managedPath {
				t.Fatalf("attempt %d %s row = %+v, want installed_version/path from the managed pointer", attempt, when, row)
			}
			if strings.Contains(row.Reason, "unused") || row.Error != "" {
				t.Fatalf("attempt %d %s row = %+v, want no unused/error claim for the managed binary", attempt, when, row)
			}
		}
		check("before a check")
		if _, err := svc.runUpdateCheck(ctx); err != nil {
			t.Fatalf("attempt %d runUpdateCheck: %v", attempt, err)
		}
		check("after a check")
	}
}

func TestUpdateStatusEnvOverrideReportsManagedInstallAfterRestart(t *testing.T) {
	clearSidecarEnv(t)
	ctx := context.Background()
	envScript := writeXrayVersionScript(t, t.TempDir(), "27.1.1")
	t.Setenv(externalExecEnv, envScript)
	installer := newFakeInstaller(t.TempDir())
	installer.current[update.EngineXray] = "27.2.1"
	managedPath := filepath.Join(installer.dir, "xray", "27.2.1", "xray")
	release := updateTestRelease(t, update.EngineXray, "v27.2.1")
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: true, Release: release},
	}}

	// A fresh service models a restart: the in-memory install record is gone,
	// but the installer pointer and the environment override remain.
	for attempt := 0; attempt < 2; attempt++ {
		svc := newInstallTestService(t, checker, installer)
		if _, err := svc.runUpdateCheck(ctx); err != nil {
			t.Fatalf("attempt %d runUpdateCheck: %v", attempt, err)
		}
		row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
		if row.Current != "27.1.1" || row.Path != envScript {
			t.Fatalf("attempt %d row = %+v, want the environment binary still current", attempt, row)
		}
		if row.InstalledVersion != release.Version || row.InstalledPath != managedPath {
			t.Fatalf("attempt %d row = %+v, want installed_version/path from the managed pointer", attempt, row)
		}
		if !row.UpdateAvailable {
			t.Fatalf("attempt %d row = %+v, want an update for the older running override", attempt, row)
		}
		if !strings.Contains(row.Reason, externalExecEnv) || !strings.Contains(row.Reason, "unused until") {
			t.Fatalf("attempt %d reason = %q, want the override named and the managed install marked unused", attempt, row.Reason)
		}
	}
}

func writeSingBoxVersionScript(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sing-box")
	script := "#!/bin/sh\necho 'sing-box version " + version + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEngineVersionCacheRejectsStaleProbeAfterInvalidation pins the generation
// check: a probe in flight across clear/clearEngine must not repopulate the
// cache with the pre-invalidation answer.
func TestEngineVersionCacheRejectsStaleProbeAfterInvalidation(t *testing.T) {
	var cache engineVersionCache
	now := time.Now()
	beforeClear := cache.generation()
	cache.clear()
	if cache.put(update.EngineXray, "stale", "/stale/xray", false, nil, beforeClear, now) {
		t.Fatal("a probe started before clear() was inserted")
	}
	if _, _, _, _, ok := cache.get(update.EngineXray, now); ok {
		t.Fatal("clear() kept a stale entry")
	}
	beforeClearEngine := cache.generation()
	cache.clearEngine(update.EngineXray)
	if cache.put(update.EngineXray, "stale", "/stale/xray", false, nil, beforeClearEngine, now) {
		t.Fatal("a probe started before clearEngine() was inserted")
	}
	if _, _, _, _, ok := cache.get(update.EngineXray, now); ok {
		t.Fatal("clearEngine() kept a stale entry")
	}
	fresh := cache.generation()
	if !cache.put(update.EngineXray, "fresh", "/fresh/xray", true, nil, fresh, now) {
		t.Fatal("a probe started after invalidation was rejected")
	}
	version, path, installed, err, ok := cache.get(update.EngineXray, now)
	if !ok || version != "fresh" || path != "/fresh/xray" || !installed || err != nil {
		t.Fatalf("fresh entry = %s %s %v %v ok=%v", version, path, installed, err, ok)
	}
}

func TestConfigSetInvalidatesEngineVersionCache(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	gen := svc.versions.generation()
	if !svc.versions.put(update.EngineXray, "cached", "/cached/xray", false, nil, gen, svc.now()) {
		t.Fatal("seed cache entry was rejected")
	}
	if _, err := svc.configSet(ctx, "log_level", "debug"); err != nil {
		t.Fatalf("configSet: %v", err)
	}
	if _, _, _, _, ok := svc.versions.get(update.EngineXray, svc.now()); ok {
		t.Fatal("configSet kept the cached engine version")
	}
}

func TestEngineStartInvalidatesEngineVersionCache(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	gen := svc.versions.generation()
	if !svc.versions.put(update.EngineXray, "cached", "/cached/xray", false, nil, gen, svc.now()) {
		t.Fatal("seed cache entry was rejected")
	}
	svc.initExternal(nil)
	if _, _, _, _, ok := svc.versions.get(update.EngineXray, svc.now()); ok {
		t.Fatal("engine start kept the cached engine version")
	}
}

func TestRestoreInvalidatesEngineVersionCache(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		state.Mode = contract.ModeStopped
		state.PolicyVersion++
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := st.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	gen := svc.versions.generation()
	if !svc.versions.put(update.EngineXray, "cached", "/cached/xray", false, nil, gen, svc.now()) {
		t.Fatal("seed cache entry was rejected")
	}
	if _, err := svc.restore(ctx, ref.Path); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, _, _, _, ok := svc.versions.get(update.EngineXray, svc.now()); ok {
		t.Fatal("restore kept the cached engine version")
	}
}

// TestUpdateInstallStatusIsConsistent proves a verified install updates the
// cached view for that engine: the just-installed version is current, not a
// newer release than itself, and doctor does not report "X -> X".
func TestUpdateInstallStatusIsConsistent(t *testing.T) {
	ctx := context.Background()
	installer := newFakeInstaller(t.TempDir())
	checker := &fakeUpdateChecker{}
	st, paths := newServiceStore(t)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	release := updateTestRelease(t, update.EngineXray, "v27.1.1")
	checker.statuses = map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: true, Release: release, CheckedAt: time.Now().UTC()},
	}
	if _, err := svc.runUpdateCheck(ctx); err != nil {
		t.Fatalf("runUpdateCheck: %v", err)
	}
	if _, err := svc.updateInstallOp(ctx, "xray"); err != nil {
		t.Fatalf("updateInstallOp: %v", err)
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineXray)
	if row.Current != release.Version || row.Latest != release.Version {
		t.Fatalf("post-install row = %+v, want current=latest=%s", row, release.Version)
	}
	if row.UpdateAvailable || row.Kind != update.UpdateNone.String() || !row.Installed {
		t.Fatalf("post-install row still claims an update: %+v", row)
	}
	if !strings.Contains(row.Path, release.Version) {
		t.Fatalf("post-install path = %q, want the installed version", row.Path)
	}
	if check := svc.updateDoctorCheck(ctx); check.Status != "ok" {
		t.Fatalf("doctor after install = %+v, want ok", check)
	}
}

// TestCurrentEngineVersionMirrorsExternalGate pins the runtime path precedence:
// an absolute ROUTELATCH_XRAY_EXEC wins over the installer current pointer.
func TestCurrentEngineVersionMirrorsExternalGate(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	installer := newFakeInstaller(filepath.Join(paths.StateDir, externalEnginesDirName))
	installer.current[update.EngineXray] = "26.3.27"
	writeXrayVersionScript(t, filepath.Join(installer.dir, "xray", "26.3.27"), "26.3.27")
	managed := filepath.Join(installer.dir, "xray", "current")
	if err := os.Symlink(filepath.Join(installer.dir, "xray", "26.3.27"), managed); err != nil {
		t.Fatal(err)
	}
	pointer := filepath.Join(managed, "xray")
	envScript := writeXrayVersionScript(t, t.TempDir(), "27.1.1")

	t.Setenv(externalExecEnv, envScript)
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	version, path, installed, err := svc.currentEngineVersion(ctx, update.EngineXray)
	if err != nil {
		t.Fatalf("with env: %v", err)
	}
	if version != "27.1.1" || path != envScript || installed {
		t.Fatalf("env precedence = %s %s installed=%v, want the environment binary", version, path, installed)
	}

	t.Setenv(externalExecEnv, "")
	svc, err = NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	version, path, installed, err = svc.currentEngineVersion(ctx, update.EngineXray)
	if err != nil {
		t.Fatalf("with pointer: %v", err)
	}
	if version != "26.3.27" || path != pointer || !installed {
		t.Fatalf("pointer fallback = %s %s installed=%v, want the installed pointer", version, path, installed)
	}
}

func writeXrayVersionScript(t *testing.T, dir, version string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "xray")
	script := "#!/bin/sh\necho 'Xray " + version + "'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestEngineVersionCacheAvoidsRepeatedExec proves a status poll does not exec
// the engine every time, and that a configuration change invalidates the probe.
func TestEngineVersionCacheAvoidsRepeatedExec(t *testing.T) {
	ctx := context.Background()
	st, paths := newServiceStore(t)
	calls := filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\nprintf 'call\\n' >> '" + calls + "'\necho 'Xray 26.3.28'\n"
	exe := filepath.Join(t.TempDir(), "xray")
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(externalExecEnv, exe)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	svc.updateStatusData(ctx)
	svc.updateStatusData(ctx)
	raw, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(raw), "call\n"); got != 1 {
		t.Fatalf("version probe ran %d times across two status calls, want 1", got)
	}
	if _, err := svc.configSet(ctx, "log_level", "debug"); err != nil {
		t.Fatal(err)
	}
	svc.updateStatusData(ctx)
	raw, err = os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(raw), "call\n"); got != 2 {
		t.Fatalf("version probe ran %d times after a config change, want 2", got)
	}
}

// TestOptionalEngineAbsenceIsNotAnError keeps the optional sing-box sidecar out
// of the status error/doctor warning unless a hysteria2 record needs it.
func TestOptionalEngineAbsenceIsNotAnError(t *testing.T) {
	clearSidecarEnv(t)
	ctx := context.Background()
	st, paths := newServiceStore(t)
	svc, err := NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	row := updateEngineRow(t, svc.updateStatusData(ctx), update.EngineSingBox)
	if row.Error != "" || !strings.Contains(row.Reason, "optional engine not installed") {
		t.Fatalf("absent optional engine row = %+v, want a non-error optional reason", row)
	}
	if check := svc.updateDoctorCheck(ctx); check.Status == "warn" && strings.Contains(check.Detail, "sing-box") {
		t.Fatalf("doctor warned about an unused optional engine: %+v", check)
	}

	storeTestRecords(t, st, hysteria2TestRecord("x-hy-needed"))
	svc, err = NewService(ctx, Options{Store: st, Paths: paths, LogOutput: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	row = updateEngineRow(t, svc.updateStatusData(ctx), update.EngineSingBox)
	if row.Error == "" {
		t.Fatalf("missing required engine row = %+v, want an error", row)
	}
}

type blockingUpdateChecker struct {
	once     sync.Once
	started  chan struct{}
	canceled atomic.Int64
}

func (b *blockingUpdateChecker) Check(ctx context.Context, engine update.Engine, current string) update.Status {
	b.once.Do(func() { close(b.started) })
	<-ctx.Done()
	b.canceled.Add(1)
	return update.Status{Engine: engine, Current: current, Err: ctx.Err()}
}

// TestUpdateAutoCheckIsCanceledAndJoinedOnClose proves shutdown cancels a
// pending automatic check and waits for it instead of leaking the goroutine.
func TestUpdateAutoCheckIsCanceledAndJoinedOnClose(t *testing.T) {
	checker := &blockingUpdateChecker{started: make(chan struct{})}
	st, paths := newServiceStore(t)
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: io.Discard, UpdateChecker: checker,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.maybeAutoCheck()
	select {
	case <-checker.started:
	case <-time.After(3 * time.Second):
		t.Fatal("automatic check did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- svc.Close(context.Background()) }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not join the canceled update check")
	}
	if checker.canceled.Load() == 0 {
		t.Fatal("the pending check was not canceled by Close")
	}
}

type blockingUpdateInstaller struct {
	*fakeUpdateInstaller
	once     sync.Once
	started  chan struct{}
	canceled atomic.Int64
}

func (b *blockingUpdateInstaller) Install(ctx context.Context, _ update.Release, _ update.Platform) (update.InstallResult, error) {
	b.once.Do(func() { close(b.started) })
	<-ctx.Done()
	b.canceled.Add(1)
	return update.InstallResult{}, ctx.Err()
}

// TestUpdateAutoInstallIsCanceledAndJoinedOnClose proves a shutdown during an
// automatic install cancels the install context, records no install, and
// still joins the background worker.
func TestUpdateAutoInstallIsCanceledAndJoinedOnClose(t *testing.T) {
	ctx := context.Background()
	clearSidecarEnv(t)
	clearExternalEnv(t)
	st, paths := newServiceStore(t)
	writeStubXrayVersion(t, paths, minimumExternalXrayVersion)
	if _, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.Updates.AutoInstall = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release := updateTestRelease(t, update.EngineXray, "v26.12.23")
	if cmp, err := update.CompareVersions(update.EngineXray, release.Version, minimumExternalXrayVersion); err != nil || cmp <= 0 {
		t.Fatalf("test release %s is not newer than minimum %s (cmp=%d err=%v)", release.Version, minimumExternalXrayVersion, cmp, err)
	}
	checker := &fakeUpdateChecker{statuses: map[update.Engine]update.Status{
		update.EngineXray: {Latest: release.Version, UpdateAvailable: true, Release: release},
	}}
	installer := &blockingUpdateInstaller{
		fakeUpdateInstaller: newFakeInstaller(t.TempDir()),
		started:             make(chan struct{}),
	}
	svc, err := NewService(ctx, Options{
		Store: st, Paths: paths, LogOutput: io.Discard,
		UpdateChecker: checker, UpdateInstaller: installer,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.maybeAutoCheck()
	select {
	case <-installer.started:
	case <-time.After(3 * time.Second):
		t.Fatal("automatic install did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- svc.Close(ctx) }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not join the canceled automatic install")
	}
	if installer.canceled.Load() == 0 {
		t.Fatal("the pending automatic install was not canceled by Close")
	}
	svc.updates.mu.Lock()
	_, recorded := svc.updates.installed[update.EngineXray]
	svc.updates.mu.Unlock()
	if recorded {
		t.Fatal("a canceled automatic install was recorded as installed")
	}
}
