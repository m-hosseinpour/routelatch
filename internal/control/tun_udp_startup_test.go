package control

import (
	"testing"

	"routelatch/internal/contract"
)

// TestTunStartupConfiguresUDPWhenLeaseDiffers pins §11.2 startup/adoption: a
// healthy adopted helper with a different route than the saved udp_mode must
// receive tun.configure before the engine calls the route applied.
func TestTunStartupConfiguresUDPWhenLeaseDiffers(t *testing.T) {
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled,
		SocksAddress: "127.0.0.1:8318",
		UDPView: &contract.TunUDPView{
			Mode: contract.UDPModeOnBlock, Route: contract.TunUDPRouteProxied,
			State: contract.TunUDPStateApplied,
		},
	}}
	svc, st, _, ctx := newTunEngineService(t, rt, true)
	snap, err := st.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.UDPMode = contract.UDPModeOff
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.snap.Store(&snap)
	if err := svc.prepareTunBypass(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.startTunCoverageLocked(ctx); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got := rt.configured(); len(got) != 1 || got[0] != contract.UDPModeOff {
		t.Fatalf("configure calls=%v, want [off]", got)
	}
}

func TestTunStartupConfiguresMismatchedLeaseEvenWhenModeMatches(t *testing.T) {
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled,
		SocksAddress: "127.0.0.1:8318",
		UDPView: &contract.TunUDPView{
			Mode: contract.UDPModeOnBlock, Route: contract.TunUDPRouteDirect,
			State: contract.TunUDPStateMismatch,
		},
	}}
	svc, _, _, ctx := newTunEngineService(t, rt, true)
	if err := svc.prepareTunBypass(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.startTunCoverageLocked(ctx); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got := rt.configured(); len(got) != 1 || got[0] != contract.DefaultUDPMode {
		t.Fatalf("configure calls=%v, want [%s]", got, contract.DefaultUDPMode)
	}
}

func TestTunStartupSkipsConfigureWhenLeaseAlreadyApplied(t *testing.T) {
	rt := &fakeTun{status: contract.TunStatus{
		State: contract.TunOn, Helper: contract.TunHelperInstalled,
		SocksAddress: "127.0.0.1:8318",
		UDPView: &contract.TunUDPView{
			Mode: contract.DefaultUDPMode, Route: contract.TunUDPRouteProxied,
			State: contract.TunUDPStateApplied,
		},
	}}
	svc, _, _, ctx := newTunEngineService(t, rt, true)
	if err := svc.prepareTunBypass(ctx); err != nil {
		t.Fatal(err)
	}
	if err := svc.startTunCoverageLocked(ctx); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if got := rt.configured(); len(got) != 0 {
		t.Fatalf("configure calls=%v, want none when the lease already matches", got)
	}
}
