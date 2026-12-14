package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
	"routelatch/internal/macrand"
	"routelatch/internal/store"
)

type fakeMACController struct {
	status    macrand.Status
	result    macrand.Result
	discarded macrand.Discarded

	applied []macrand.Mode
	reverts int
	resets  []bool
}

func (f *fakeMACController) Status(context.Context) (macrand.Status, error) {
	return f.status, nil
}

func (f *fakeMACController) Apply(_ context.Context, mode macrand.Mode) (macrand.Result, error) {
	f.applied = append(f.applied, mode)
	return f.result, nil
}

func (f *fakeMACController) Revert(context.Context) (macrand.Result, error) {
	f.reverts++
	return f.result, nil
}

func (f *fakeMACController) Reset(force bool) (macrand.Discarded, error) {
	f.resets = append(f.resets, force)
	return f.discarded, nil
}

func startMACService(t *testing.T, mac control.MACController) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rlmac")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Paths: paths})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := control.NewService(context.Background(), control.Options{
		Store: st, Paths: paths, LogOutput: io.Discard, MAC: mac,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := control.NewServer(control.ServerOptions{Path: paths.Socket, Handler: svc, AllowStale: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return dir
}

func sampleFakeMACStatus() macrand.Status {
	return macrand.Status{
		Target: macrand.Target{
			UUID: "11111111-2222-3333-4444-555555555555", Name: "home",
			Type: "802-3-ethernet", Device: "eth0", Kind: macrand.KindEthernet,
		},
		ProfileClonedMAC:  "stable",
		ProfileRandomizes: true,
		LiveMAC:           "02:00:00:00:00:01",
		PermanentMAC:      "00:11:22:33:44:55",
		ModifyPermission:  "yes",
		CanModify:         true,
	}
}

func TestMACCLIStatusModesAndReset(t *testing.T) {
	st := sampleFakeMACStatus()
	fake := &fakeMACController{
		status:    st,
		result:    macrand.Result{Status: &st, Changed: true, LiveVerified: true},
		discarded: macrand.Discarded{Present: true, UUID: st.Target.UUID, Phase: "activated"},
	}
	dir := startMACService(t, fake)

	status := runCLI(t, dir, "mac", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "mac status" {
		t.Fatalf("mac status = %+v (code %d)", status.env, status.code)
	}
	data, _ := status.env.Data.(map[string]any)
	if data["live_mac"] != st.LiveMAC || data["permanent_mac"] != st.PermanentMAC {
		t.Fatalf("mac status data = %#v", data)
	}
	target, _ := data["target"].(map[string]any)
	if target["device"] != "eth0" {
		t.Fatalf("mac status target = %#v", target)
	}

	for _, mode := range []string{"stable", "random"} {
		got := runCLI(t, dir, "mac", "apply", mode, "--yes")
		if got.code != 0 || !got.env.OK || got.env.Command != "mac apply" {
			t.Fatalf("mac apply %s = %+v (code %d, stderr %s)", mode, got.env, got.code, got.stderr)
		}
	}
	if len(fake.applied) != 2 || fake.applied[0] != macrand.ModeStable || fake.applied[1] != macrand.ModeRandom {
		t.Fatalf("applied modes = %v", fake.applied)
	}

	revert := runCLI(t, dir, "mac", "revert", "--yes")
	if revert.code != 0 || !revert.env.OK || revert.env.Command != "mac revert" || fake.reverts != 1 {
		t.Fatalf("mac revert = %+v (code %d), reverts %d", revert.env, revert.code, fake.reverts)
	}

	reset := runCLI(t, dir, "mac", "reset", "--force", "--yes")
	if reset.code != 0 || !reset.env.OK || reset.env.Command != "mac reset" {
		t.Fatalf("mac reset = %+v (code %d)", reset.env, reset.code)
	}
	if len(fake.resets) != 1 || !fake.resets[0] {
		t.Fatalf("reset force values = %v", fake.resets)
	}
}

func TestMACCLIRequiresYesNonInteractively(t *testing.T) {
	fake := &fakeMACController{status: sampleFakeMACStatus(), result: macrand.Result{Changed: true}}
	dir := startMACService(t, fake)

	for _, args := range [][]string{
		{"mac", "apply", "stable"},
		{"mac", "revert"},
		{"mac", "reset", "--force"},
	} {
		got := runCLI(t, dir, args...)
		if got.code != 2 {
			t.Fatalf("%v exit = %d, want 2 (%+v)", args, got.code, got.env)
		}
		if got.env.Error == nil || got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("%v error = %+v", args, got.env.Error)
		}
	}
	if len(fake.applied) != 0 || fake.reverts != 0 || len(fake.resets) != 0 {
		t.Fatalf("non-interactive commands reached the controller: %+v", fake)
	}
}

func TestMACCLIResetNeedsForce(t *testing.T) {
	fake := &fakeMACController{}
	dir := startMACService(t, fake)

	got := runCLI(t, dir, "mac", "reset", "--yes")
	if got.code != 2 || got.env.Error == nil || got.env.Error.Kind != contract.InvalidDestination {
		t.Fatalf("mac reset without force = %+v (code %d)", got.env, got.code)
	}
	if len(fake.resets) != 0 {
		t.Fatalf("reset without force reached the controller: %v", fake.resets)
	}
}

func TestMACCLIConfirmAcceptAndDecline(t *testing.T) {
	fake := &fakeMACController{status: sampleFakeMACStatus(), result: macrand.Result{Changed: true}}
	dir := startMACService(t, fake)
	paths, err := store.ResolvePathsFor(dir, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	accepted := &cli{
		stdout: &out, stderr: &errOut, paths: paths,
		confirmFn: func(context.Context, string) bool { return true },
	}
	if code := accepted.macCmd(context.Background(), []string{"apply", "stable"}); code != 0 {
		t.Fatalf("accepted apply exit = %d (%s)", code, errOut.String())
	}
	if len(fake.applied) != 1 || fake.applied[0] != macrand.ModeStable {
		t.Fatalf("accepted apply modes = %v", fake.applied)
	}

	out.Reset()
	declined := &cli{
		stdout: &out, stderr: &errOut, paths: paths,
		confirmFn: func(context.Context, string) bool { return false },
	}
	if code := declined.macCmd(context.Background(), []string{"revert"}); code != 0 {
		t.Fatalf("declined revert exit = %d (%s)", code, errOut.String())
	}
	if fake.reverts != 0 {
		t.Fatalf("declined revert reached the controller")
	}
	if !bytes.Contains(out.Bytes(), []byte("cancelled")) {
		t.Fatalf("declined output = %q", out.String())
	}
}

func TestMACCLIUnavailable(t *testing.T) {
	dir := startMACService(t, nil)

	got := runCLI(t, dir, "mac", "status")
	if got.code != 7 {
		t.Fatalf("unavailable mac status exit = %d, want 7 (%+v)", got.code, got.env)
	}
	if got.env.Error == nil || got.env.Error.Kind != contract.Unsupported {
		t.Fatalf("unavailable error = %+v", got.env.Error)
	}
	if got.env.Error.Detail["reason"] != control.ReasonMACUnavailable {
		t.Fatalf("unavailable reason = %v", got.env.Error.Detail)
	}
}
