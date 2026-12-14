package macrand

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const otherUUID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

func addEthernetCandidate(t *testing.T, state fakeState) {
	t.Helper()
	state.set(t, "active", testUUID+":home wifi:wifi:"+testDevice+"\n"+
		otherUUID+":wired:ethernet:eth0\n")
}

func writeJournalAt(t *testing.T, dataDir string, j journal) string {
	t.Helper()
	path := testJournalPath(t, dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDualNICDefaultRoute(t *testing.T) {
	client, state := newFakeState(t)
	addEthernetCandidate(t, state)
	state.set(t, "profile", "")
	state.set(t, "live", testPerm)
	state.set(t, "perm", testPerm)
	state.set(t, "managed", "yes")
	state.set(t, "gateway", "192.168.1.1")
	state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system yes\n")

	client.RouteGet = func(context.Context) (string, error) {
		return "1.1.1.1 via 192.168.1.1 dev eth0 src 192.168.1.20 uid 1000", nil
	}
	st, err := client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Target.Device != "eth0" || st.Target.Kind != KindEthernet {
		t.Fatalf("target = %+v, want the Ethernet default route", st.Target)
	}

	client.RouteGet = func(context.Context) (string, error) {
		return "1.1.1.1 via 192.168.1.1 dev " + testDevice + " src 192.168.1.10 uid 1000", nil
	}
	st, err = client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Target.Device != testDevice {
		t.Fatalf("target device = %q, want %q", st.Target.Device, testDevice)
	}

	// Without a usable routing-table probe the gateway heuristic still runs;
	// two gateways remain ambiguous.
	for name, get := range map[string]func(context.Context) (string, error){
		"probe error": func(context.Context) (string, error) { return "", errors.New("ip: not found") },
		"foreign dev": func(context.Context) (string, error) { return "1.1.1.1 dev tun0", nil },
	} {
		t.Run(name, func(t *testing.T) {
			client.RouteGet = get
			_, err := client.Status(context.Background())
			if !errors.Is(err, ErrAmbiguous) {
				t.Fatalf("err = %v, want ErrAmbiguous", err)
			}
		})
	}
}

func TestVirtualTypesExcluded(t *testing.T) {
	client, state := newFakeState(t)
	state.set(t, "active",
		otherUUID+":vx:vxlan:vxlan0\n"+
			otherUUID+":ipv:ipvlan:ipvl0\n"+
			otherUUID+":wpan:wpan:wpan0\n"+
			otherUUID+":wg:wireguard:wg0\n"+
			testUUID+":wired:wifi:"+testDevice+"\n")
	state.set(t, "profile", "")
	state.set(t, "live", testPerm)
	state.set(t, "perm", testPerm)
	state.set(t, "managed", "yes")
	state.set(t, "gateway", "192.168.1.1")
	state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system yes\n")

	st, err := client.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Target.UUID != testUUID || st.Target.Device != testDevice {
		t.Fatalf("target = %+v, want only the physical profile", st.Target)
	}
}

func TestRevertInactiveProfileDoesNotReactivate(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	upsAfterApply := state.countCalls(t, "connection up ")
	if upsAfterApply == 0 {
		t.Fatal("apply did not activate the profile")
	}

	// The machine is now on another network: the journaled profile is not
	// active any more.
	state.set(t, "active", otherUUID+":other:wifi:other0\n")
	res, err := client.Revert(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if !res.Changed || !res.RolledBack {
		t.Fatalf("result = %+v", res)
	}
	if got := state.countCalls(t, "connection up "); got != upsAfterApply {
		t.Fatalf("revert activated the inactive profile: %d up calls, want %d", got, upsAfterApply)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}

	// Offline: no active connection at all, still no activation and no error.
	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	upsAfterApply = state.countCalls(t, "connection up ")
	state.set(t, "active", "")
	res, err = client.Revert(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("offline Revert: %v", err)
	}
	if res.Status != nil {
		t.Fatalf("offline status should be unavailable: %+v", res.Status)
	}
	if got := state.countCalls(t, "connection up "); got != upsAfterApply {
		t.Fatalf("offline revert activated the profile")
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
}

func TestReconcileInactiveProfileDoesNotReactivate(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	state.set(t, "active", "")
	dataDir := t.TempDir()

	writeJournalAt(t, dataDir, journal{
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
	})
	state.set(t, "profile", "random")

	res, err := client.Reconcile(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !res.Changed || !res.Recovered {
		t.Fatalf("result = %+v", res)
	}
	if got := state.countCalls(t, "connection up "); got != 0 {
		t.Fatalf("reconcile activated the inactive profile (%d up calls)", got)
	}
	if got := state.profile(t); got != "preserve" {
		t.Fatalf("profile = %q, want preserve", got)
	}
}

func TestRevertWithoutJournalIsOfflineNoop(t *testing.T) {
	client := &Client{Path: filepath.Join(t.TempDir(), "missing-nmcli")}
	dataDir := t.TempDir()

	res, err := client.Revert(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	if res.Changed || res.Status != nil || res.RolledBack {
		t.Fatalf("result = %+v, want an empty no-op", res)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no-op revert created a journal: %v", err)
	}
}

func TestDiscardJournalRequiresExplicitForce(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	// The profile is edited elsewhere, so Revert refuses.
	state.set(t, "profile", "permanent")
	if _, err := client.Revert(context.Background(), dataDir); !errors.Is(err, ErrConflict) {
		t.Fatalf("Revert err = %v, want ErrConflict", err)
	}
	callsBefore := len(state.calls(t))

	if _, err := client.DiscardJournal(dataDir, false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("force=false err = %v, want ErrInvalidInput", err)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); err != nil {
		t.Fatalf("journal must survive an unforced discard: %v", err)
	}

	discarded, err := client.DiscardJournal(dataDir, true)
	if err != nil {
		t.Fatalf("DiscardJournal: %v", err)
	}
	if !discarded.Present || discarded.UUID != testUUID || discarded.Phase != phaseActivated {
		t.Fatalf("discard report = %+v", discarded)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
	if got := len(state.calls(t)); got != callsBefore {
		t.Fatalf("discard contacted nmcli: %d calls, want %d", got, callsBefore)
	}
	if got := state.profile(t); got != "permanent" {
		t.Fatalf("discard touched the profile: %q", got)
	}
}

func TestDiscardVanishedProfile(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()

	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	state.set(t, "gone", "1")
	if _, err := client.Revert(context.Background(), dataDir); err == nil {
		t.Fatal("Revert on a vanished profile should fail")
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); err != nil {
		t.Fatalf("journal must remain after the failed revert: %v", err)
	}

	discarded, err := client.DiscardJournal(dataDir, true)
	if err != nil {
		t.Fatalf("DiscardJournal: %v", err)
	}
	if !discarded.Present || discarded.UUID != testUUID || discarded.PreviousValue != "preserve" {
		t.Fatalf("discard report = %+v", discarded)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal should be gone: %v", err)
	}
}

func TestDiscardWithNoJournal(t *testing.T) {
	client := &Client{}
	discarded, err := client.DiscardJournal(t.TempDir(), true)
	if err != nil {
		t.Fatalf("DiscardJournal: %v", err)
	}
	if discarded.Present {
		t.Fatalf("report = %+v, want Present=false", discarded)
	}
}

func TestJournalFileSafety(t *testing.T) {
	journal := journal{
		Version:       journalVersion,
		UUID:          testUUID,
		Name:          "home wifi",
		Type:          "wifi",
		Kind:          KindWiFi,
		Device:        testDevice,
		Property:      "802-11-wireless.cloned-mac-address",
		PreviousValue: "preserve",
		AppliedValue:  "random",
		Phase:         phaseActivated,
		CreatedAt:     time.Now().UTC(),
	}

	t.Run("symlink", func(t *testing.T) {
		dir := t.TempDir()
		path := testJournalPath(t, dir)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "target.json")
		raw, _ := json.Marshal(journal)
		if err := os.WriteFile(target, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}

		if _, err := loadJournal(dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
		client, state := newFakeState(t)
		setupWiFi(t, state, "")
		if _, err := client.Revert(context.Background(), dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("Revert err = %v, want ErrJournal", err)
		}

		discarded, err := client.DiscardJournal(dir, true)
		if err != nil {
			t.Fatalf("DiscardJournal: %v", err)
		}
		if !discarded.Present || !discarded.Unsafe {
			t.Fatalf("report = %+v, want Present and Unsafe", discarded)
		}
		if discarded.UnsafeReason == "" {
			t.Fatalf("report = %+v, want a reason", discarded)
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("symlink not removed: %v", err)
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("discard followed the symlink and removed its target: %v", err)
		}
	})

	t.Run("mode", func(t *testing.T) {
		dir := t.TempDir()
		path := testJournalPath(t, dir)
		if err := saveJournal(dir, &journal); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := loadJournal(dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
		client := &Client{}
		discarded, err := client.DiscardJournal(dir, true)
		if err != nil {
			t.Fatalf("DiscardJournal: %v", err)
		}
		if !discarded.Present || !discarded.Unsafe {
			t.Fatalf("report = %+v", discarded)
		}
		if discarded.UnsafeReason == "" {
			t.Fatalf("report = %+v, want a reason", discarded)
		}
	})

	t.Run("foreign value", func(t *testing.T) {
		dir := t.TempDir()
		bad := journal
		bad.PreviousValue = "permanent && rm -rf /"
		path := writeJournalAt(t, dir, bad)
		if _, err := loadJournal(dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
		client := &Client{}
		if _, err := client.DiscardJournal(dir, true); err != nil {
			t.Fatalf("DiscardJournal: %v", err)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("journal not removed: %v", err)
		}
	})

	t.Run("unknown applied value", func(t *testing.T) {
		dir := t.TempDir()
		bad := journal
		bad.AppliedValue = ""
		writeJournalAt(t, dir, bad)
		if _, err := loadJournal(dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
	})

	t.Run("symlinked directory", func(t *testing.T) {
		dataDir := t.TempDir()
		real := filepath.Join(t.TempDir(), "elsewhere")
		if err := os.Mkdir(real, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, filepath.Join(dataDir, journalDirName)); err != nil {
			t.Fatal(err)
		}
		if _, err := loadJournal(dataDir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
	})

	t.Run("fifo", func(t *testing.T) {
		dir := t.TempDir()
		path := testJournalPath(t, dir)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mkfifo(path, 0o600); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		if _, err := loadJournal(dir); !errors.Is(err, ErrJournal) {
			t.Fatalf("loadJournal err = %v, want ErrJournal", err)
		}
	})
}

func TestSetProfileRejectsForeignValues(t *testing.T) {
	client, state := newFakeState(t)
	for _, value := range []string{"stabel", "permanent ", "AA:BB:CC:DD:EE", "$(reboot)"} {
		if err := client.setProfile(context.Background(), testUUID, "802-11-wireless.cloned-mac-address", value); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("value %q err = %v, want ErrInvalidInput", value, err)
		}
	}
	if got := len(state.calls(t)); got != 0 {
		t.Fatalf("rejected values reached nmcli: %v", state.calls(t))
	}
	for _, value := range []string{"", "preserve", "permanent", "ignore", "random", "stable", "stable-ssid", "AA:BB:CC:DD:EE:01"} {
		if !validClonedMACValue(value) {
			t.Fatalf("value %q should be allowed", value)
		}
	}
}

func TestConcurrentWriterGetsBusy(t *testing.T) {
	client, state := newFakeState(t)
	addEthernetCandidate(t, state)
	state.set(t, "profile", "")
	state.set(t, "live", testPerm)
	state.set(t, "perm", testPerm)
	state.set(t, "managed", "yes")
	state.set(t, "gateway", "192.168.1.1")
	state.set(t, "permissions", "org.freedesktop.NetworkManager.settings.modify.system yes\n")
	dataDir := t.TempDir()

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	client.RouteGet = func(context.Context) (string, error) {
		once.Do(func() { close(entered) })
		<-release
		return "1.1.1.1 dev " + testDevice, nil
	}

	done := make(chan error, 1)
	go func() {
		_, err := client.Apply(context.Background(), ModeStable, dataDir)
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Apply did not reach the route probe")
	}

	if _, err := client.Revert(context.Background(), dataDir); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent Revert err = %v, want ErrBusy", err)
	}
	if _, err := client.Apply(context.Background(), ModeRandom, dataDir); !errors.Is(err, ErrBusy) {
		t.Fatalf("concurrent Apply err = %v, want ErrBusy", err)
	}
	if _, err := os.Stat(testJournalPath(t, dataDir)); !errors.Is(err, os.ErrNotExist) {
		// The first apply has not written its journal yet; the competing
		// writer must not have created one.
		t.Fatalf("competing writer touched the journal: %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := state.profile(t); got != "stable-ssid" {
		t.Fatalf("profile = %q, want stable-ssid", got)
	}
	// Once the first writer finishes, the lock is released and a revert
	// restores the value the first writer recorded.
	res, err := client.Revert(context.Background(), dataDir)
	if err != nil {
		t.Fatalf("Revert after release: %v", err)
	}
	if !res.Changed || state.profile(t) != "" {
		t.Fatalf("revert did not restore the journaled value: %+v", res)
	}
}

func TestStableLiveVerification(t *testing.T) {
	run := func(t *testing.T, permanent string, sticky bool) (Result, error) {
		t.Helper()
		client, state := newFakeState(t)
		setupWiFi(t, state, "")
		if permanent == "" {
			client.PermanentHWAddr = func(context.Context, string, Kind, string) string { return "" }
		} else {
			state.set(t, "perm", permanent)
		}
		if sticky {
			state.set(t, "sticky", "1")
		}
		return client.Apply(context.Background(), ModeStable, t.TempDir())
	}

	t.Run("known permanent", func(t *testing.T) {
		res, err := run(t, testPerm, false)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if !res.LiveVerified || res.Status == nil {
			t.Fatalf("result = %+v, want a verified fresh status", res)
		}
		if strings.EqualFold(res.Status.LiveMAC, testPerm) {
			t.Fatalf("status live MAC is still the permanent address: %q", res.Status.LiveMAC)
		}
	})

	t.Run("stable did not change", func(t *testing.T) {
		_, err := run(t, testPerm, true)
		var step *StepError
		if !errors.As(err, &step) || step.Step != StepVerify || step.RollbackErr != nil {
			t.Fatalf("err = %v, want a clean verify failure", err)
		}
	})

	t.Run("permanent unknown", func(t *testing.T) {
		res, err := run(t, "", false)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if !res.LiveVerified {
			t.Fatalf("result = %+v, want verified by observed change", res)
		}
	})

	t.Run("permanent unknown and unchanged", func(t *testing.T) {
		res, err := run(t, "", true)
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if res.LiveVerified {
			t.Fatalf("result = %+v, want unverified rather than failed", res)
		}
		if res.Status == nil || res.Status.PermanentMAC != "" {
			t.Fatalf("status = %+v", res.Status)
		}
	})
}

func TestApplyReturnsFreshStatus(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "")
	dataDir := t.TempDir()

	res, err := client.Apply(context.Background(), ModeStable, dataDir)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.Status == nil {
		t.Fatal("Apply returned no status")
	}
	if res.Status.ProfileClonedMAC != "stable-ssid" || !res.Status.ProfileRandomizes {
		t.Fatalf("status is stale: %+v", res.Status)
	}
	if res.Status.LiveMAC != normalizeMAC(state.live(t)) {
		t.Fatalf("status live = %q, want the value just read from the device %q", res.Status.LiveMAC, state.live(t))
	}

	res, err = client.Apply(context.Background(), ModeStable, dataDir)
	if err != nil {
		t.Fatalf("second Apply: %v", err)
	}
	if !res.AlreadyApplied || res.Status == nil || res.Status.ProfileClonedMAC != "stable-ssid" {
		t.Fatalf("second Apply = %+v", res)
	}
}
