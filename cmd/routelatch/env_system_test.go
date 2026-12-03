package main

import (
	"context"
	"io"
	"testing"

	systemproxysetup "routelatch/internal/systemproxy/setup"
)

// TestEnvSystemSetupLeavesTheProxyUnsetUnlessGiven catches the upgrade path:
// an omitted --proxy must reach the manager as empty so it can keep the
// listener recorded by an earlier root setup instead of resetting it.
func TestEnvSystemSetupLeavesTheProxyUnsetUnlessGiven(t *testing.T) {
	old := newSystemProxySetupManager
	defer func() { newSystemProxySetupManager = old }()
	var calls []string
	newSystemProxySetupManager = func(proxy string) *systemproxysetup.Manager {
		calls = append(calls, proxy)
		return &systemproxysetup.Manager{
			Euid: func() int { return 1 },
		}
	}
	c := &cli{stdout: io.Discard, stderr: io.Discard}
	if code := c.envSystem(context.Background(), []string{"setup"}); code == 0 {
		t.Fatal("non-root setup unexpectedly succeeded")
	}
	if len(calls) != 1 || calls[0] != "" {
		t.Fatalf("omitted --proxy reached the manager as %q, want empty", calls)
	}
	calls = nil
	if code := c.envSystem(context.Background(), []string{"setup", "--proxy", "http://127.0.0.1:9317"}); code == 0 {
		t.Fatal("non-root setup unexpectedly succeeded")
	}
	if len(calls) != 1 || calls[0] != "http://127.0.0.1:9317" {
		t.Fatalf("explicit --proxy reached the manager as %q", calls)
	}
}
