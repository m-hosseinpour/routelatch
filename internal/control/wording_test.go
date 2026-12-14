package control

import (
	"context"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestUserFacingTunAndDoctorTextSaysTun keeps the doctor/tun wording on the
// product term. "Coverage" was internal design prose and is not a menu label.
func TestUserFacingTunAndDoctorTextSaysTun(t *testing.T) {
	rt := &fakeTun{status: contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, Helper: contract.TunHelperInstalled,
	}}
	svc, _, _, _ := newTunEngineService(t, rt, true)
	doc, err := svc.doctor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range doc.Checks {
		text := check.Detail + " " + check.Fix
		if strings.Contains(strings.ToLower(text), "coverage") {
			t.Fatalf("doctor check %q still says coverage: %q", check.Name, text)
		}
	}
	status, err := svc.tunStatusOp(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(status.Tun.Detail), "coverage") {
		t.Fatalf("tun detail still says coverage: %q", status.Tun.Detail)
	}
}

// TestUserFacingTunLogsSayTunMode keeps operator log text on the product term.
// These constants are the exact strings the service logs for TUN transitions.
func TestUserFacingTunLogsSayTunMode(t *testing.T) {
	logs := []string{
		logTunUnavailable, logTunPeer, logTunHealthy, logTunCloseFailed, logTunSidecarLoopRisk,
	}
	for _, msg := range logs {
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "coverage") {
			t.Errorf("user-facing TUN log still says coverage: %q", msg)
		}
		if !strings.Contains(lower, "tun") {
			t.Errorf("user-facing TUN log does not say TUN: %q", msg)
		}
	}
}
