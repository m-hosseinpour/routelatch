package store

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"routelatch/internal/contract"
)

func udpWarnings(s *Store) []contract.UDPWarning {
	return s.Residue().ConfigWarnings
}

func hasUDPWarning(warnings []contract.UDPWarning, want contract.UDPWarning) bool {
	for _, got := range warnings {
		if got == want {
			return true
		}
	}
	return false
}

// TestConfigUDPModeDefaultAndRoundTrip pins §11.2: udp_mode is additive, an
// older config without it loads as on-block, a valid value round-trips, and
// schema_version does not move.
func TestConfigUDPModeDefaultAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	writeConfigFile(t, s, `{"schema_version":1}`)
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Config.UDPMode != contract.UDPModeOnBlock {
		t.Fatalf("udp_mode = %q, want on-block for a config without the key", snap.Config.UDPMode)
	}
	if snap.Config.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("schema_version = %d, want %d", snap.Config.SchemaVersion, contract.SchemaVersionCurrent)
	}
	if got := udpWarnings(s); len(got) != 0 {
		t.Fatalf("config warnings = %v, want none for a config without the key", got)
	}

	writeConfigFile(t, s, `{"schema_version":2,"udp_mode":"on-fallback"}`)
	snap, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Config.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("udp_mode = %q, want on-fallback", snap.Config.UDPMode)
	}

	// A config write keeps the additive field explicit and the schema stable.
	snap, err = s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.UDPMode = contract.UDPModeOff
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Config.UDPMode != contract.UDPModeOff {
		t.Fatalf("mutated udp_mode = %q, want off", snap.Config.UDPMode)
	}
	raw, err := os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["udp_mode"] != "off" {
		t.Fatalf("stored config = %s, want explicit udp_mode=off", raw)
	}
	if stored["schema_version"] != float64(contract.SchemaVersionCurrent) {
		t.Fatalf("stored config = %s, want schema_version %d", raw, contract.SchemaVersionCurrent)
	}
	snap, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Config.UDPMode != contract.UDPModeOff {
		t.Fatalf("reloaded udp_mode = %q, want off", snap.Config.UDPMode)
	}
}

// TestPreReleaseUDPEnabledIsIgnored pins §11.2: a pre-release udp_enabled key
// is ignored, the mode stays on-block (never off and never enabled by the old
// value), the file is left untouched, and udp_mode_migrated is reported once.
func TestPreReleaseUDPEnabledIsIgnored(t *testing.T) {
	ctx := context.Background()
	for _, old := range []string{`false`, `true`, `null`} {
		s := newTestStore(t)
		raw := `{"schema_version":1,"udp_enabled":` + old + `}`
		writeConfigFile(t, s, raw)
		snap, err := s.Load(ctx)
		if err != nil {
			t.Fatalf("udp_enabled=%s: %v", old, err)
		}
		if snap.Config.UDPMode != contract.UDPModeOnBlock {
			t.Fatalf("udp_enabled=%s gave udp_mode=%q, want on-block", old, snap.Config.UDPMode)
		}
		if !hasUDPWarning(udpWarnings(s), contract.UDPWarningModeMigrated) {
			t.Fatalf("udp_enabled=%s: warnings = %v, want udp_mode_migrated", old, udpWarnings(s))
		}
		// Loading again is still safe and does not duplicate the notice.
		if _, err := s.Load(ctx); err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, warning := range udpWarnings(s) {
			if warning == contract.UDPWarningModeMigrated {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("udp_enabled=%s: udp_mode_migrated reported %d times, want 1", old, count)
		}
		onDisk, err := os.ReadFile(s.Paths().Config)
		if err != nil {
			t.Fatal(err)
		}
		if string(onDisk) != raw {
			t.Fatalf("load rewrote config: %s", onDisk)
		}
	}
}

// TestInvalidUDPModeFallsBackToOnBlock pins §11.2: an unknown or malformed
// value becomes on-block with udp_mode_invalid, never off/direct.
func TestInvalidUDPModeFallsBackToOnBlock(t *testing.T) {
	ctx := context.Background()
	cases := []string{
		`"direct"`,
		`""`,
		`"on_block"`,
		`"proxy"`,
		`true`,
		`null`,
		`7`,
	}
	for _, value := range cases {
		s := newTestStore(t)
		writeConfigFile(t, s, `{"schema_version":2,"udp_mode":`+value+`}`)
		snap, err := s.Load(ctx)
		if err != nil {
			t.Fatalf("udp_mode=%s: %v", value, err)
		}
		if snap.Config.UDPMode != contract.UDPModeOnBlock {
			t.Fatalf("udp_mode=%s gave %q, want on-block", value, snap.Config.UDPMode)
		}
		if !hasUDPWarning(udpWarnings(s), contract.UDPWarningModeInvalid) {
			t.Fatalf("udp_mode=%s: warnings = %v, want udp_mode_invalid", value, udpWarnings(s))
		}
		if snap.Config.SchemaVersion != contract.SchemaVersionCurrent {
			t.Fatalf("udp_mode=%s: schema_version = %d", value, snap.Config.SchemaVersion)
		}
	}
}

// TestPreReleaseKeyAndInvalidModeBothReported proves the two independent
// notices do not mask each other.
func TestPreReleaseKeyAndInvalidModeBothReported(t *testing.T) {
	s := newTestStore(t)
	writeConfigFile(t, s, `{"schema_version":1,"udp_enabled":true,"udp_mode":"nope"}`)
	if _, err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	warnings := udpWarnings(s)
	if !hasUDPWarning(warnings, contract.UDPWarningModeMigrated) ||
		!hasUDPWarning(warnings, contract.UDPWarningModeInvalid) {
		t.Fatalf("warnings = %v, want both udp_mode_migrated and udp_mode_invalid", warnings)
	}
}
