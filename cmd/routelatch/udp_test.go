package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestCLIUDPStatusAndMode covers the dedicated UDP surface end to end against
// an in-process management server: one envelope, schema 1 and the documented
// fields.
func TestCLIUDPStatusAndMode(t *testing.T) {
	dir := startInProcess(t)

	status := runCLI(t, dir, "udp", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "udp status" || status.env.SchemaVersion != 1 {
		t.Fatalf("udp status = %+v (code %d, stderr %s)", status.env, status.code, status.stderr)
	}
	data, _ := status.env.Data.(map[string]any)
	if data["udp_mode"] != string(contract.DefaultUDPMode) {
		t.Fatalf("udp_mode = %v, want %s", data["udp_mode"], contract.DefaultUDPMode)
	}
	if data["tun_state"] != string(contract.TunOff) {
		t.Fatalf("tun_state = %v, want off", data["tun_state"])
	}
	if _, ok := data["udp_counters"].(map[string]any); !ok {
		t.Fatalf("udp status has no udp_counters: %v", data)
	}
	if _, present := data["udp_desired"]; present {
		t.Fatalf("udp status claimed a route without TUN: %v", data)
	}
	if data["udp_failover"] != false {
		t.Fatalf("default udp_failover = %v, want false", data["udp_failover"])
	}

	failover := runCLI(t, dir, "udp", "failover", "on")
	if failover.code != 0 || !failover.env.OK || failover.env.Command != "udp failover" {
		t.Fatalf("udp failover = %+v (code %d, stderr %s)", failover.env, failover.code, failover.stderr)
	}
	failoverData, _ := failover.env.Data.(map[string]any)
	if failoverData["udp_failover"] != true {
		t.Fatalf("udp failover returned %v, want true", failoverData["udp_failover"])
	}
	if status := runCLI(t, dir, "udp", "status"); status.code != 0 {
		t.Fatalf("udp status after failover = %+v", status.env)
	} else if afterData, _ := status.env.Data.(map[string]any); afterData["udp_failover"] != true {
		t.Fatalf("status udp_failover = %v after enable", afterData["udp_failover"])
	}
	if got := runCLI(t, dir, "config", "set", "udp_failover", "off"); got.code != 0 {
		t.Fatalf("config set udp_failover = %+v", got.env)
	}
	if off := runCLI(t, dir, "udp", "failover", "of"); off.code != 0 {
		t.Fatalf("udp failover off prefix = %+v", off.env)
	} else if offData, _ := off.env.Data.(map[string]any); offData["udp_failover"] != false {
		t.Fatalf("udp failover off prefix returned %v", offData["udp_failover"])
	}

	mode := runCLI(t, dir, "udp", "mode", "on-fallback")
	if mode.code != 0 || !mode.env.OK || mode.env.Command != "udp mode" {
		t.Fatalf("udp mode = %+v (code %d, stderr %s)", mode.env, mode.code, mode.stderr)
	}
	modeData, _ := mode.env.Data.(map[string]any)
	if modeData["udp_mode"] != string(contract.UDPModeOnFallback) {
		t.Fatalf("udp mode returned %v", modeData["udp_mode"])
	}
	closed, _ := modeData["closed"].(map[string]any)
	if closed["count"] != float64(0) || closed["pending"] != float64(0) {
		t.Fatalf("closed = %v, want no close", modeData["closed"])
	}

	after := runCLI(t, dir, "udp", "status")
	afterData, _ := after.env.Data.(map[string]any)
	if afterData["udp_mode"] != string(contract.UDPModeOnFallback) {
		t.Fatalf("status udp_mode = %v after the switch", afterData["udp_mode"])
	}

	// The shared helper keeps config set/get working unchanged.
	if got := runCLI(t, dir, "config", "set", "udp_mode", "off"); got.code != 0 {
		t.Fatalf("config set udp_mode = %+v", got.env)
	}
	if got := runCLI(t, dir, "config", "get"); got.code != 0 {
		t.Fatalf("config get = %+v", got.env)
	} else if values, _ := got.env.Data.(map[string]any)["values"].(map[string]any); values["udp_mode"] != "off" {
		t.Fatalf("config get udp_mode = %v", values["udp_mode"])
	}
}

func TestCLIUDPUsageErrors(t *testing.T) {
	dir := startInProcess(t)
	cases := [][]string{
		{"udp"},
		{"udp", "mode"},
		{"udp", "mode", "direct"},
		{"udp", "failover"},
		{"udp", "failover", "maybe"},
		{"udp", "status", "extra"},
		{"udp", "frobnicate"},
	}
	for _, args := range cases {
		got := runCLI(t, dir, args...)
		if got.code != int(contract.ExitUsage) {
			t.Fatalf("%v exit = %d, want 2 (%+v)", args, got.code, got.env)
		}
		if got.env.Error == nil || got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("%v envelope = %+v, want invalid_destination", args, got.env)
		}
	}
}

// TestCLIUDPModeHumanOutput checks the non-JSON presentation and that a usage
// failure still goes to stderr with exit 2.
func TestCLIUDPModeHumanOutput(t *testing.T) {
	dir := startInProcess(t)
	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "udp", "status"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("human udp status exit = %d (stderr %s)", code, errOut.String())
	}
	for _, want := range []string{"udp mode: on-block", "udp failover: false", "tun: off", "udp counters:", "udp failover counters:"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("human udp status output missing %q: %q", want, out.String())
		}
	}

	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"--data-dir", dir, "udp", "failover", "on"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("human udp failover exit = %d (stderr %s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "udp failover: true") {
		t.Fatalf("human udp failover output = %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"--data-dir", dir, "udp", "mode", "on-fallback"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("human udp mode exit = %d (stderr %s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "udp mode: on-fallback") ||
		!strings.Contains(out.String(), "closed: 0 live, 0 pending") {
		t.Fatalf("human udp mode output = %q", out.String())
	}

	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"--data-dir", dir, "udp", "mode", "direct"}, &out, &errOut)
	if code != int(contract.ExitUsage) || !strings.Contains(errOut.String(), "udp mode must be") {
		t.Fatalf("human invalid mode exit=%d stderr=%q", code, errOut.String())
	}
}
