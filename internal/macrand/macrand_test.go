package macrand

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testJournalPath(t *testing.T, dataDir string) string {
	t.Helper()
	return filepath.Join(dataDir, journalDirName, journalName)
}

func TestStatusParsing(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "stable-ssid")

	st, err := client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Target.UUID != testUUID || st.Target.Name != "home wifi" || st.Target.Kind != KindWiFi || st.Target.Device != testDevice {
		t.Fatalf("unexpected target: %+v", st.Target)
	}
	if st.Target.Property() != "802-11-wireless.cloned-mac-address" {
		t.Fatalf("unexpected property %q", st.Target.Property())
	}
	if st.ProfileClonedMAC != "stable-ssid" || !st.ProfileRandomizes {
		t.Fatalf("profile view wrong: %+v", st)
	}
	if st.LiveMAC != testPerm || st.PermanentMAC != testPerm {
		t.Fatalf("address view wrong: live=%q permanent=%q", st.LiveMAC, st.PermanentMAC)
	}
	if st.SystemRandomizes {
		t.Fatal("explicit profile must not be reported as a system default")
	}
	if !st.CanModify || st.ModifyPermission != "yes" || st.OwnModifyPermission != "yes" {
		t.Fatalf("permission view wrong: %+v", st)
	}

	// An unset profile with a locally administered live address is the only
	// observable evidence nmcli gives for a system-level randomization default.
	state.set(t, "profile", "")
	state.set(t, "live", "02:11:22:33:44:55")
	st, err = client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.SystemRandomizes || st.ProfileRandomizes {
		t.Fatalf("system randomization not detected: %+v", st)
	}
}

func TestStableAndRandomPropertySelection(t *testing.T) {
	t.Run("wifi stable", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "")
		dataDir := t.TempDir()

		res, err := client.Apply(context.Background(), ModeStable, dataDir)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if !res.Changed {
			t.Fatal("expected a change")
		}
		if got := state.profile(t); got != "stable-ssid" {
			t.Fatalf("profile = %q, want stable-ssid", got)
		}
		if !state.hasCall(t, "connection modify "+testUUID+" 802-11-wireless.cloned-mac-address stable-ssid") {
			t.Fatalf("missing wifi modify call: %v", state.calls(t))
		}
		if !state.hasCall(t, "connection up "+testUUID) {
			t.Fatalf("missing activation call: %v", state.calls(t))
		}
	})

	t.Run("ethernet stable", func(t *testing.T) {
		client, state := newFakeState(t)
		state.set(t, "active", testUUID+":wired:ethernet:eth0\n")
		state.set(t, "profile", "")
		state.set(t, "live", testPerm)
		state.set(t, "perm", testPerm)
		state.set(t, "managed", "yes")
		state.set(t, "gateway", "192.168.1.1")
		state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system yes\n")
		dataDir := t.TempDir()

		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if got := state.profile(t); got != "stable" {
			t.Fatalf("profile = %q, want stable", got)
		}
		if !state.hasCall(t, "connection modify "+testUUID+" 802-3-ethernet.cloned-mac-address stable") {
			t.Fatalf("missing ethernet modify call: %v", state.calls(t))
		}
	})

	t.Run("random", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "")
		dataDir := t.TempDir()

		if _, err := client.Apply(context.Background(), ModeRandom, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if got := state.profile(t); got != "random" {
			t.Fatalf("profile = %q, want random", got)
		}
	})
}

func TestApplyVerifyAndJournal(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	res, err := client.Apply(context.Background(), ModeRandom, dataDir)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !res.Changed || res.Status.ProfileClonedMAC != "random" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Status.LiveMAC == "" || strings.EqualFold(res.Status.LiveMAC, testPerm) {
		t.Fatalf("live address not verified: %+v", res.Status)
	}

	path := testJournalPath(t, dataDir)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("journal missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("journal mode = %04o", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Join(dataDir, journalDirName))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("journal dir mode = %04o", dirInfo.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	var j journal
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	if j.Phase != phaseActivated || j.PreviousValue != "preserve" || j.AppliedValue != "random" {
		t.Fatalf("journal content: %+v", j)
	}
}

func TestPermissionDenied(t *testing.T) {
	for _, value := range []string{"no", "auth"} {
		t.Run(value, func(t *testing.T) {
			client, state := newFakeState(t)
			setupWiFi(t, state, "")
			state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system "+value+"\n")
			dataDir := t.TempDir()

			_, err := client.Apply(context.Background(), ModeStable, dataDir)
			if !errors.Is(err, ErrPermission) {
				t.Fatalf("err = %v, want ErrPermission", err)
			}
			var step *StepError
			if !errors.As(err, &step) || step.Step != StepPerm {
				t.Fatalf("step = %+v", step)
			}
			for _, c := range state.calls(t) {
				if strings.HasPrefix(c, "connection modify") || strings.HasPrefix(c, "connection up") {
					t.Fatalf("unexpected write: %s", c)
				}
			}
			if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("journal must not exist: %v", err)
			}
		})
	}
}

func TestUnsupportedType(t *testing.T) {
	client, state := newFakeState(t)
	state.set(t, "active", testUUID+":cell:gsm:wwan0\n")
	state.set(t, "managed", "yes")
	state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system yes\n")

	_, err := client.Status(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Status err = %v, want ErrUnsupported", err)
	}
	_, err = client.Apply(context.Background(), ModeStable, t.TempDir())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Apply err = %v, want ErrUnsupported", err)
	}
	var step *StepError
	if !errors.As(err, &step) || step.Step != StepStatus {
		t.Fatalf("step = %+v", step)
	}
}

func TestUnmanagedDevice(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	state.set(t, "managed", "no")

	_, err := client.Apply(context.Background(), ModeStable, t.TempDir())
	if !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("err = %v, want ErrUnmanaged", err)
	}
}

func TestConcurrentEditConflict(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// Another tool rewrites the profile. RouteLatch must not clobber it.
	state.set(t, "profile", "permanent")

	_, err := client.Revert(context.Background(), dataDir)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Revert err = %v, want ErrConflict", err)
	}
	if got := state.profile(t); got != "permanent" {
		t.Fatalf("concurrent value overwritten: %q", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); err != nil {
		t.Fatalf("journal must remain for the operator: %v", err)
	}
}

func TestRollbackOnActivationFailure(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()
	state.failOnce(t, "up")

	_, err := client.Apply(context.Background(), ModeRandom, dataDir)
	if err == nil {
		t.Fatal("expected failure")
	}
	var step *StepError
	if !errors.As(err, &step) || step.Step != StepActivate || step.RollbackErr != nil {
		t.Fatalf("step = %+v", step)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want restore to preserve", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone after clean rollback: %v", err)
	}
	if !state.hasCall(t, "connection modify "+testUUID+" 802-11-wireless.cloned-mac-address preserve") {
		t.Fatalf("missing restore call: %v", state.calls(t))
	}
}

func TestRollbackOnModifyFailure(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()
	state.failOnce(t, "modify")

	_, err := client.Apply(context.Background(), ModeRandom, dataDir)
	if err == nil {
		t.Fatal("expected failure")
	}
	var step *StepError
	if !errors.As(err, &step) || step.Step != StepModify || step.RollbackErr != nil {
		t.Fatalf("step = %+v", step)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
	if !state.hasCall(t, "connection up "+testUUID) {
		t.Fatalf("missing reactivation after failed modify: %v", state.calls(t))
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
}

func TestRevert(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	res, err := client.Revert(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if !res.Changed || !res.RolledBack {
		t.Fatalf("result: %+v", res)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
	if !state.hasCall(t, "connection up "+testUUID) {
		t.Fatalf("missing reactivation: %v", state.calls(t))
	}

	// Revert without a journal is a harmless no-op.
	res, err = client.Revert(context.Background(), dataDir)
	if err != nil || res.Changed {
		t.Fatalf("second Revert = %+v, %v", res, err)
	}
}

func TestRevertUnsetJournaledValue(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeRandom, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if _, err := client.Revert(context.Background(), dataDir); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if got := state.profile(t); got != "" {
		t.Fatalf("profile = %q, want unset", got)
	}
	if !state.hasCall(t, "connection modify "+testUUID+" 802-11-wireless.cloned-mac-address ") {
		t.Fatalf("missing reset call: %v", state.calls(t))
	}
}

func TestReconcileCrashBetweenWriteAndActivation(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	j := &journal{
		Version:       journalVersion,
		UUID:          testUUID,
		Name:          "home wifi",
		Type:          "wifi",
		Kind:          KindWiFi,
		Device:        testDevice,
		Property:      "802-11-wireless.cloned-mac-address",
		PreviousValue: "preserve",
		AppliedValue:  "random",
		LiveBefore:    testPerm,
		ActiveAtApply: true,
		Phase:         phaseModified,
		CreatedAt:     time.Now().UTC(),
	}
	if err := saveJournal(dataDir, j); err != nil {
		t.Fatal(err)
	}
	// The modify landed but the process died before activation.
	state.set(t, "profile", "random")

	res, err := client.Reconcile(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !res.Recovered || !res.RolledBack || !res.Changed {
		t.Fatalf("result: %+v", res)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
}

func TestReconcileBeforeWrite(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	j := &journal{
		Version:       journalVersion,
		UUID:          testUUID,
		Name:          "home wifi",
		Type:          "wifi",
		Kind:          KindWiFi,
		Device:        testDevice,
		Property:      "802-11-wireless.cloned-mac-address",
		PreviousValue: "preserve",
		AppliedValue:  "random",
		Phase:         phaseWritten,
		CreatedAt:     time.Now().UTC(),
	}
	if err := saveJournal(dataDir, j); err != nil {
		t.Fatal(err)
	}
	// The modify never landed.
	res, err := client.Reconcile(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !res.Recovered || res.Changed {
		t.Fatalf("result: %+v", res)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
}

func TestReconcileCompletedApply(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	res, err := client.Reconcile(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !res.AlreadyApplied || res.Changed {
		t.Fatalf("result: %+v", res)
	}
	if got := state.profile(t); got != "stable-ssid" {
		t.Fatalf("profile = %q", got)
	}
}

func TestJournalVersionMismatch(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	dataDir := t.TempDir()

	j := journal{
		Version:       99,
		UUID:          testUUID,
		Name:          "home wifi",
		Type:          "wifi",
		Kind:          KindWiFi,
		Device:        testDevice,
		Property:      "802-11-wireless.cloned-mac-address",
		PreviousValue: "",
		AppliedValue:  "random",
		Phase:         phaseActivated,
	}
	raw, _ := json.Marshal(j)
	path := testJournalPath(t, dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := client.Revert(context.Background(), dataDir)
	if !errors.Is(err, ErrJournal) {
		t.Fatalf("err = %v, want ErrJournal", err)
	}
}

func TestTimeout(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	state.failOnce(t, "sleep")
	client.Timeout = 150 * time.Millisecond

	start := time.Now()
	_, err := client.Status(context.Background())
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

func TestApplyRejectsUnsafeActiveLine(t *testing.T) {
	client, state := newFakeState(t)
	state.set(t, "active", "../etc/passwd:bad:wifi:../../tmp\n")
	state.set(t, "managed", "yes")

	_, err := client.Status(context.Background())
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("err = %v, want ErrInvalidInput", err)
	}
}

func TestJournalDirectoryMustBePrivate(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	dataDir := t.TempDir()
	dir := filepath.Join(dataDir, journalDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := client.Apply(context.Background(), ModeStable, dataDir)
	if !errors.Is(err, ErrJournal) {
		t.Fatalf("err = %v, want ErrJournal", err)
	}
}
