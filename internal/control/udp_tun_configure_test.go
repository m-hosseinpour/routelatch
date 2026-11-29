package control

import (
	"context"
	"errors"
	"testing"

	"routelatch/internal/contract"
)

// TestConfigSetUDPModeConfiguresTunBeforePersist pins §11.2 guarantee 3 on the
// engine side: with TUN on, `tun.configure` runs before the config write, so a
// rejected route never becomes the saved preference.
func TestConfigSetUDPModeConfiguresTunBeforePersist(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOn, Helper: contract.TunHelperInstalled}}
	svc, st, _, ctx := newTunService(t, rt)
	var seen contract.UDPMode
	rt.onConfigure = func(contract.UDPMode) {
		snap, err := st.Load(ctx)
		if err != nil {
			t.Errorf("load during configure: %v", err)
			return
		}
		seen = snap.Config.UDPMode
	}
	data, err := svc.configSet(ctx, "udp_mode", "off")
	if err != nil {
		t.Fatalf("config set: %v", err)
	}
	if got := rt.configured(); len(got) != 1 || got[0] != contract.UDPModeOff {
		t.Fatalf("configure calls=%v, want [off]", got)
	}
	if seen != contract.DefaultUDPMode {
		t.Fatalf("configure saw persisted udp_mode=%q; it must run before the write", seen)
	}
	if data.Values.UDPMode != contract.UDPModeOff {
		t.Fatalf("config set returned %q", data.Values.UDPMode)
	}
	snap, err := st.Load(ctx)
	if err != nil || snap.Config.UDPMode != contract.UDPModeOff {
		t.Fatalf("persisted udp_mode=%q err=%v", snap.Config.UDPMode, err)
	}
}

func TestConfigSetUDPModeConfigureFailureKeepsValue(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{
		status:       contract.TunStatus{State: contract.TunOn, Helper: contract.TunHelperInstalled},
		configureErr: &contract.TunError{Kind: contract.Unsupported, Reason: contract.TunReasonHelperUnavailable},
	}
	svc, st, _, ctx := newTunService(t, rt)
	_, err := svc.configSet(ctx, "udp_mode", "on-fallback")
	if err == nil {
		t.Fatal("config set succeeded although tun.configure failed")
	}
	env := EnvelopeFor("config set", nil, err)
	if env.Error == nil || env.Error.Kind != contract.Unsupported {
		t.Fatalf("error=%+v, want unsupported", env.Error)
	}
	if svc.Snapshot().Config.UDPMode != contract.DefaultUDPMode {
		t.Fatalf("failed configure changed the in-memory value to %q", svc.Snapshot().Config.UDPMode)
	}
	snap, loadErr := st.Load(ctx)
	if loadErr != nil || snap.Config.UDPMode != contract.DefaultUDPMode {
		t.Fatalf("failed configure persisted %q err=%v", snap.Config.UDPMode, loadErr)
	}
}

func TestConfigSetUDPModeSkipsConfigureWhenTunOff(t *testing.T) {
	ctx := context.Background()
	rt := &fakeTun{status: contract.TunStatus{State: contract.TunOff, Helper: contract.TunHelperInstalled}}
	svc, _, _, ctx := newTunService(t, rt)
	if _, err := svc.configSet(ctx, "udp_mode", "off"); err != nil {
		t.Fatal(err)
	}
	if got := rt.configured(); len(got) != 0 {
		t.Fatalf("configure calls=%v with TUN off, want none", got)
	}
	if svc.Snapshot().Config.UDPMode != contract.UDPModeOff {
		t.Fatalf("udp_mode=%q, want off persisted", svc.Snapshot().Config.UDPMode)
	}
}

// oldTunRuntime proves the version-skew path: a runtime without the optional
// configure capability cannot be asked to switch, so config set must refuse.
type oldTunRuntime struct{ status contract.TunStatus }

func (o *oldTunRuntime) Status(context.Context) (contract.TunStatus, error) {
	return o.status, nil
}
func (o *oldTunRuntime) Enable(context.Context) error  { return nil }
func (o *oldTunRuntime) Disable(context.Context) error { return nil }

func TestConfigSetUDPModeOldRuntimeIsUnsupported(t *testing.T) {
	ctx := context.Background()
	rt := &oldTunRuntime{status: contract.TunStatus{State: contract.TunOn, Helper: contract.TunHelperInstalled}}
	svc, _, _, ctx := newTunService(t, rt)
	_, err := svc.configSet(ctx, "udp_mode", "off")
	if err == nil {
		t.Fatal("config set succeeded without the live configure capability")
	}
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Kind != contract.Unsupported {
		t.Fatalf("error=%v, want unsupported", err)
	}
	if svc.Snapshot().Config.UDPMode != contract.DefaultUDPMode {
		t.Fatalf("old helper changed udp_mode to %q", svc.Snapshot().Config.UDPMode)
	}
}
