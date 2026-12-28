package store

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestSchema2StateMigratesToCurrent proves a schema-2 state file is accepted
// and stamped with the current schema without rewriting its records.
func TestSchema2StateMigratesToCurrent(t *testing.T) {
	s := newTestStore(t)
	oldState := `{"schema_version":2,"policy_version":4,"mode":"targeted","rules":[],"sources":[],"records":[],"health":[],"desktop":{},"updated_at":"2026-11-01T00:00:00Z"}`
	if err := os.WriteFile(s.Paths().State, []byte(oldState), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatalf("load schema-2 state: %v", err)
	}
	if snap.State.SchemaVersion != contract.SchemaVersionCurrent || contract.SchemaVersionCurrent != 3 {
		t.Fatalf("state schema = %d (current %d), want 3", snap.State.SchemaVersion, contract.SchemaVersionCurrent)
	}
	if snap.State.PolicyVersion != 4 || snap.State.Mode != contract.ModeTargeted {
		t.Fatalf("migrated state changed policy/mode: %+v", snap.State)
	}
}

// TestSchema2ConfigAcceptsAndDropsEngineExternal proves old engine_external
// on/off preferences are accepted on load, ignored, and removed on the next
// config write under schema 3.
func TestSchema2ConfigAcceptsAndDropsEngineExternal(t *testing.T) {
	ctx := context.Background()
	for _, value := range []string{"true", "false", `"on"`, `"off"`} {
		t.Run("engine_external="+value, func(t *testing.T) {
			s := newTestStore(t)
			oldConfig := `{"schema_version":2,"http_listen":"127.0.0.1:8317","socks_listen":"127.0.0.1:8318","log_level":"info","engine_external":` + value + `}`
			writeConfigFile(t, s, oldConfig)
			snap, err := s.Load(ctx)
			if err != nil {
				t.Fatalf("load schema-2 config: %v", err)
			}
			if snap.Config.SchemaVersion != contract.SchemaVersionCurrent {
				t.Fatalf("config schema = %d, want %d", snap.Config.SchemaVersion, contract.SchemaVersionCurrent)
			}
			if snap.Config.HTTPListen != "127.0.0.1:8317" || snap.Config.SOCKSListen != "127.0.0.1:8318" || snap.Config.LogLevel != "info" {
				t.Fatalf("loaded config = %+v", snap.Config)
			}
			onDisk, err := os.ReadFile(s.Paths().Config)
			if err != nil {
				t.Fatal(err)
			}
			if string(onDisk) != oldConfig {
				t.Fatalf("load rewrote old config: %s", onDisk)
			}
			if _, err := s.Mutate(ctx, func(st *contract.State) error { return nil }); err != nil {
				t.Fatal(err)
			}
			if _, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
				cfg.LogLevel = "debug"
				return nil
			}); err != nil {
				t.Fatalf("mutate migrated config: %v", err)
			}
			raw, err := os.ReadFile(s.Paths().Config)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), "engine_external") || strings.Contains(string(raw), "engine.external") {
				t.Fatalf("config write kept removed engine_external key: %s", raw)
			}
			var stored map[string]any
			if err := json.Unmarshal(raw, &stored); err != nil {
				t.Fatalf("decode stored config: %v", err)
			}
			if stored["schema_version"] != float64(3) || stored["log_level"] != "debug" {
				t.Fatalf("stored config = %s, want schema_version 3 and log_level debug", raw)
			}
		})
	}
}
