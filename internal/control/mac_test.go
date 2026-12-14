package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/macrand"
)

// fakeMAC is an offline MAC seam. It records what the service asked for and
// never runs nmcli, so no test can mutate the host's NetworkManager.
type fakeMAC struct {
	status       macrand.Status
	statusErr    error
	applyResult  macrand.Result
	applyErr     error
	revertResult macrand.Result
	revertErr    error
	resetResult  macrand.Discarded
	resetErr     error

	applied []macrand.Mode
	reverts int
	resets  []bool
}

func (f *fakeMAC) Status(context.Context) (macrand.Status, error) {
	return f.status, f.statusErr
}

func (f *fakeMAC) Apply(_ context.Context, mode macrand.Mode) (macrand.Result, error) {
	f.applied = append(f.applied, mode)
	return f.applyResult, f.applyErr
}

func (f *fakeMAC) Revert(context.Context) (macrand.Result, error) {
	f.reverts++
	return f.revertResult, f.revertErr
}

func (f *fakeMAC) Reset(force bool) (macrand.Discarded, error) {
	f.resets = append(f.resets, force)
	return f.resetResult, f.resetErr
}

func newMACService(t *testing.T, mac MACController, tun contract.TunRuntime) (*Service, context.Context) {
	t.Helper()
	st, paths := newServiceStore(t)
	svc, err := NewService(context.Background(), Options{
		Store: st, Paths: paths, LogOutput: io.Discard, MAC: mac, Tun: tun,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close(context.Background()) })
	return svc, context.Background()
}

func sampleMACStatus() macrand.Status {
	return macrand.Status{
		Target: macrand.Target{
			UUID: "11111111-2222-3333-4444-555555555555", Name: "home",
			Type: "802-11-wireless", Device: "wlan0", Kind: macrand.KindWiFi,
		},
		ProfileClonedMAC:  "stable-ssid",
		ProfileRandomizes: true,
		LiveMAC:           "02:00:00:00:00:01",
		PermanentMAC:      "00:11:22:33:44:55",
		ModifyPermission:  "yes",
		CanModify:         true,
	}
}

func TestMACStatusAndModes(t *testing.T) {
	fake := &fakeMAC{
		status:       sampleMACStatus(),
		applyResult:  macrand.Result{Status: ptrMACStatus(sampleMACStatus()), Changed: true, LiveVerified: true},
		revertResult: macrand.Result{Changed: true, RolledBack: true, LiveVerified: true},
		resetResult:  macrand.Discarded{Present: true, UUID: "11111111-2222-3333-4444-555555555555", Phase: "activated"},
	}
	svc, ctx := newMACService(t, fake, nil)

	data, err := svc.Handle(ctx, Request{Op: OpMACStatus})
	if err != nil {
		t.Fatal(err)
	}
	status, ok := data.(macrand.Status)
	if !ok || status.Target.Device != "wlan0" || status.LiveMAC != "02:00:00:00:00:01" {
		t.Fatalf("mac status = %#v", data)
	}

	for _, mode := range []string{"stable", "random"} {
		data, err := svc.Handle(ctx, Request{Op: OpMACApply, MACMode: mode})
		if err != nil {
			t.Fatalf("mac apply %s: %v", mode, err)
		}
		result, ok := data.(macrand.Result)
		if !ok || !result.Changed {
			t.Fatalf("mac apply %s = %#v", mode, data)
		}
	}
	if len(fake.applied) != 2 || fake.applied[0] != macrand.ModeStable || fake.applied[1] != macrand.ModeRandom {
		t.Fatalf("applied modes = %v", fake.applied)
	}

	if _, err := svc.Handle(ctx, Request{Op: OpMACRevert}); err != nil {
		t.Fatal(err)
	}
	if fake.reverts != 1 {
		t.Fatalf("reverts = %d", fake.reverts)
	}

	if _, err := svc.Handle(ctx, Request{Op: OpMACApply, MACMode: "sideways"}); err == nil {
		t.Fatal("unknown mac_mode succeeded")
	}

	statusJSON, err := json.Marshal(EnvelopeFor("mac status", status, nil))
	if err != nil {
		t.Fatal(err)
	}
	var shape map[string]any
	if err := json.Unmarshal(statusJSON, &shape); err != nil {
		t.Fatal(err)
	}
	body, _ := shape["data"].(map[string]any)
	for _, key := range []string{"target", "live_mac", "permanent_mac", "profile_cloned_mac", "can_modify"} {
		if _, ok := body[key]; !ok {
			t.Fatalf("mac status JSON missing %q: %s", key, statusJSON)
		}
	}
}

func TestMACResetRequiresForce(t *testing.T) {
	fake := &fakeMAC{resetResult: macrand.Discarded{Present: true}}
	svc, ctx := newMACService(t, fake, nil)

	_, err := svc.Handle(ctx, Request{Op: OpMACReset})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.InvalidDestination || opErr.Exit != contract.ExitUsage {
		t.Fatalf("mac reset without force = %v", err)
	}
	if len(fake.resets) != 0 {
		t.Fatalf("reset reached the controller without force: %v", fake.resets)
	}

	data, err := svc.Handle(ctx, Request{Op: OpMACReset, Force: true})
	if err != nil {
		t.Fatal(err)
	}
	if discarded, ok := data.(macrand.Discarded); !ok || !discarded.Present {
		t.Fatalf("mac reset = %#v", data)
	}
	if len(fake.resets) != 1 || !fake.resets[0] {
		t.Fatalf("reset force values = %v", fake.resets)
	}
}

func TestMACTunGuard(t *testing.T) {
	for _, state := range []contract.TunState{contract.TunOn, contract.TunStarting, contract.TunStopping} {
		t.Run(string(state), func(t *testing.T) {
			fake := &fakeMAC{status: sampleMACStatus()}
			rt := &fakeTun{status: contract.TunStatus{State: state, Helper: contract.TunHelperInstalled}}
			svc, ctx := newMACService(t, fake, rt)

			for _, req := range []Request{{Op: OpMACApply, MACMode: "stable"}, {Op: OpMACRevert}} {
				if _, err := svc.Handle(ctx, req); err == nil {
					t.Fatalf("%s was allowed with tun %s", req.Op, state)
				} else {
					var opErr *OpError
					if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported ||
						opErr.Detail["reason"] != ReasonMACRequiresTunOff {
						t.Fatalf("%s error = %#v", req.Op, err)
					}
				}
			}
			if len(fake.applied) != 0 || fake.reverts != 0 {
				t.Fatalf("guard did not stop the controller: applied=%v reverts=%d", fake.applied, fake.reverts)
			}

			if _, err := svc.Handle(ctx, Request{Op: OpMACStatus}); err != nil {
				t.Fatalf("mac status was refused with tun %s: %v", state, err)
			}
			if _, err := svc.Handle(ctx, Request{Op: OpMACReset, Force: true}); err != nil {
				t.Fatalf("mac reset was refused with tun %s: %v", state, err)
			}
		})
	}
}

func TestMACUnavailableWithoutSeam(t *testing.T) {
	svc, ctx := newMACService(t, nil, nil)
	_, err := svc.Handle(ctx, Request{Op: OpMACStatus})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported || opErr.Detail["reason"] != ReasonMACUnavailable {
		t.Fatalf("nil seam error = %#v", err)
	}
}

func TestMACOperationErrorKeepsFrozenKind(t *testing.T) {
	fake := &fakeMAC{applyErr: &macrand.StepError{Step: macrand.StepPerm, Err: macrand.ErrPermission}}
	svc, ctx := newMACService(t, fake, nil)
	_, err := svc.Handle(ctx, Request{Op: OpMACApply, MACMode: "stable"})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported || opErr.Detail["step"] != macrand.StepPerm {
		t.Fatalf("permission error = %#v", err)
	}
}

func ptrMACStatus(st macrand.Status) *macrand.Status { return &st }
