package macrand

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDiscardJournalReportsReadFailure(t *testing.T) {
	client := &Client{}
	dataDir := t.TempDir()
	path := testJournalPath(t, dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// A safe-looking file that is too large to be a journal makes
	// readJournalFile fail after the file checks pass.
	raw := bytes.Repeat([]byte("x"), maxOutputBytes+2)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	discarded, err := client.DiscardJournal(dataDir, true)
	if err != nil {
		t.Fatalf("DiscardJournal: %v", err)
	}
	if !discarded.Present || !discarded.Unsafe {
		t.Fatalf("report = %+v, want Present and Unsafe", discarded)
	}
	if !strings.Contains(discarded.UnsafeReason, "too large") {
		t.Fatalf("unsafe reason = %q, want the read failure", discarded.UnsafeReason)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal not removed: %v", err)
	}
}

func TestVanishedProfileIsTyped(t *testing.T) {
	assertMissing := func(t *testing.T, err error) {
		t.Helper()
		if !errors.Is(err, ErrProfileMissing) {
			t.Fatalf("err = %v, want ErrProfileMissing", err)
		}
		if !strings.Contains(err.Error(), "DiscardJournal") || !strings.Contains(err.Error(), "force=true") {
			t.Fatalf("err = %v, want the explicit forced-discard remedy", err)
		}
	}

	t.Run("revert", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "preserve")
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		state.set(t, "gone", "1")
		_, err := client.Revert(context.Background(), dataDir)
		assertMissing(t, err)
		if _, statErr := os.Stat(testJournalPath(t, dataDir)); statErr != nil {
			t.Fatalf("journal must remain after the failed revert: %v", statErr)
		}
	})

	t.Run("reconcile", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "preserve")
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		state.set(t, "gone", "1")
		_, err := client.Reconcile(context.Background(), dataDir)
		assertMissing(t, err)
	})

	t.Run("apply", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "preserve")
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		state.set(t, "gone", "1")
		_, err := client.Apply(context.Background(), ModeStable, dataDir)
		assertMissing(t, err)
	})
}

func TestUnreadableActiveListIsNotInactive(t *testing.T) {
	client, state := newFakeState(t)
	setupWiFi(t, state, "preserve")
	dataDir := t.TempDir()
	if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	state.failOnce(t, "active")

	res, err := client.Revert(context.Background(), dataDir)
	if err == nil {
		t.Fatal("Revert should fail when the active list cannot be read")
	}
	var step *StepError
	if !errors.As(err, &step) || step.Step != StepRollback {
		t.Fatalf("err = %v, want a rollback step error", err)
	}
	if res.RolledBack {
		t.Fatalf("result = %+v, must not claim a rollback", res)
	}
	if _, statErr := os.Stat(testJournalPath(t, dataDir)); statErr != nil {
		t.Fatalf("journal must remain: %v", statErr)
	}
	if got := state.profile(t); got != "stable-ssid" {
		t.Fatalf("profile = %q, want the applied value untouched", got)
	}
}

func TestRestoreLiveVerification(t *testing.T) {
	t.Run("concrete previous value", func(t *testing.T) {
		const previous = "AA:BB:CC:DD:EE:09"
		client, state := newFakeState(t)
		setupWiFi(t, state, previous)
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		res, err := client.Revert(context.Background(), dataDir)
		if err != nil {
			t.Fatalf("Revert: %v", err)
		}
		if !res.RolledBack || !res.LiveVerified {
			t.Fatalf("result = %+v, want a verified rollback", res)
		}
		if got := state.live(t); !strings.EqualFold(got, previous) {
			t.Fatalf("live = %q, want %q", got, previous)
		}
	})

	t.Run("preserve returns to the observed address", func(t *testing.T) {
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
		if !res.LiveVerified {
			t.Fatalf("result = %+v, want the restored live address verified", res)
		}
	})

	t.Run("inactive profile is unverified", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "preserve")
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		state.set(t, "active", otherUUID+":other:wifi:other0\n")
		res, err := client.Revert(context.Background(), dataDir)
		if err != nil {
			t.Fatalf("Revert: %v", err)
		}
		if !res.RolledBack || res.LiveVerified {
			t.Fatalf("result = %+v, want a rollback with an unverified live address", res)
		}
	})

	t.Run("live mismatch fails the restore", func(t *testing.T) {
		client, state := newFakeState(t)
		setupWiFi(t, state, "AA:BB:CC:DD:EE:09")
		dataDir := t.TempDir()
		if _, err := client.Apply(context.Background(), ModeStable, dataDir); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		state.set(t, "sticky", "1")
		_, err := client.Revert(context.Background(), dataDir)
		var step *StepError
		if !errors.As(err, &step) || step.Step != StepRollback {
			t.Fatalf("err = %v, want a rollback step error", err)
		}
		if _, statErr := os.Stat(testJournalPath(t, dataDir)); statErr != nil {
			t.Fatalf("journal must remain after failed verification: %v", statErr)
		}
	})
}

func TestJournalLockFileSafety(t *testing.T) {
	lockPath := func(t *testing.T, dataDir string) string {
		t.Helper()
		dir, err := journalDir(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, lockName)
	}

	t.Run("private lock", func(t *testing.T) {
		lock, err := acquireJournalLock(t.TempDir())
		if err != nil {
			t.Fatalf("acquireJournalLock: %v", err)
		}
		lock.release()
	})

	t.Run("symlink", func(t *testing.T) {
		dataDir := t.TempDir()
		path := lockPath(t, dataDir)
		target := filepath.Join(t.TempDir(), "target")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireJournalLock(dataDir); !errors.Is(err, ErrJournal) {
			t.Fatalf("err = %v, want ErrJournal", err)
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("lock followed the symlink: %v", err)
		}
	})

	t.Run("mode", func(t *testing.T) {
		dataDir := t.TempDir()
		path := lockPath(t, dataDir)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireJournalLock(dataDir); !errors.Is(err, ErrJournal) {
			t.Fatalf("err = %v, want ErrJournal", err)
		}
	})

	t.Run("fifo", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := unix.Mkfifo(lockPath(t, dataDir), 0o600); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		if _, err := acquireJournalLock(dataDir); !errors.Is(err, ErrJournal) {
			t.Fatalf("err = %v, want ErrJournal", err)
		}
	})

	t.Run("foreign owner", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("changing ownership requires root")
		}
		dataDir := t.TempDir()
		path := lockPath(t, dataDir)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(path, os.Geteuid()+1, os.Getegid()); err != nil {
			t.Fatal(err)
		}
		if _, err := acquireJournalLock(dataDir); !errors.Is(err, ErrJournal) {
			t.Fatalf("err = %v, want ErrJournal", err)
		}
	})
}
