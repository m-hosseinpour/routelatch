package control

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/frontend"
)

// TestUDPD21CanaryAcrossStateLogBackupStatus is the row-11 sweep for a UDP
// flow: the destination is deliberately placed in the in-memory registry, the
// service surfaces are exercised (status, snapshot/state write, log, backup),
// and the canary must appear in none of the persisted or reported data. Tray
// and helper consume the same status/lease shapes; their own tests assert the
// same field absence.
func TestUDPD21CanaryAcrossStateLogBackupStatus(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	canary := "rl-udp-canary-" + strings.Repeat("d21", 4) + ".invalid"
	dst := dest(t, canary+":443")
	if _, err := svc.reg.Register(contract.ConnSpec{
		ID: "udp-d21", Kind: contract.ConnSOCKS5UDP, Destination: dst,
		Decision: contract.Decision{
			Mode: contract.ModeTargeted, Class: contract.ClassApproved,
			Route: contract.RouteDirect, Reason: frontend.UDPDirectFallbackReason,
			PolicyVersion: 1,
		},
	}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := svc.configSet(ctx, "udp_mode", string(contract.UDPModeOnFallback)); err != nil {
		t.Fatalf("set udp_mode: %v", err)
	}
	attachFrontend(t, svc, &fakePool{}, &countingDirect{inner: newDirectDialer(nil, nil)})
	svc.noteUDPWarning(contract.UDPWarningDirectFallback)

	status, err := svc.status(ctx)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, err := json.Marshal(svc.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string]string{"status": string(statusJSON), "snapshot": string(stateJSON)} {
		if strings.Contains(raw, canary) {
			t.Fatalf("%s exposed the UDP destination canary", name)
		}
	}
	if !strings.Contains(string(statusJSON), "udp_direct_fallback") {
		t.Fatalf("status did not report the fixed warning; the sweep would be vacuous: %s", statusJSON)
	}

	backup, err := svc.backup(ctx)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if backup.Ref.Path == "" {
		t.Fatalf("backup returned no path")
	}
	logPath := filepath.Join(paths.LogDir, "routelatch.log")
	if info, err := os.Stat(logPath); err != nil || info.Size() == 0 {
		t.Fatalf("the operational log was not exercised: %v", err)
	}

	root := paths.DataDir
	if root == "" {
		root = filepath.Dir(paths.State)
	}
	assertAbsentFromTree(t, root, canary)

	// The registry is the permitted in-memory home; this makes the file scan
	// meaningful rather than a canary that never existed.
	if got := svc.reg.Snapshot(); len(got) != 1 || got[0].Destination != dst {
		t.Fatalf("the canary flow is not in memory: %+v", got)
	}
}
