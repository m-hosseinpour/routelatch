package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// TestProxyEnvStateDefaultsAndRoundTrip pins D49: an older state without the
// key resolves to auto, and the persisted block stores only the mode and the
// applied time (never a proxy URL).
func TestProxyEnvStateDefaultsAndRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State.ProxyEnv.Mode != contract.ProxyEnvAuto {
		t.Fatalf("default proxy_env mode = %q, want auto", snap.State.ProxyEnv.Mode)
	}

	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := s.Mutate(ctx, func(st *contract.State) error {
		st.ProxyEnv.Mode = contract.ProxyEnvOn
		st.ProxyEnv.AppliedAt = at
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Paths().State)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, `"proxy_env"`) || !strings.Contains(text, `"mode": "on"`) {
		t.Fatalf("state does not carry the proxy_env preference: %s", text)
	}
	if strings.Contains(text, "8317") || strings.Contains(text, "http://") {
		t.Fatalf("state stored a proxy value instead of only the mode: %s", text)
	}
	reloaded, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.State.ProxyEnv.Mode != contract.ProxyEnvOn || !reloaded.State.ProxyEnv.AppliedAt.Equal(at) {
		t.Fatalf("reloaded proxy_env = %+v", reloaded.State.ProxyEnv)
	}

	// An older state file without proxy_env must load as auto.
	old := []byte(`{"schema_version":2,"policy_version":1,"mode":"targeted","rules":[],"sources":[],"records":[],"health":[],"desktop":{},"updated_at":"2026-11-01T00:00:00Z"}`)
	if err := os.WriteFile(s.Paths().State, old, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.State.ProxyEnv.Mode != contract.ProxyEnvAuto {
		t.Fatalf("state without proxy_env mode = %q, want auto", loaded.State.ProxyEnv.Mode)
	}
}
