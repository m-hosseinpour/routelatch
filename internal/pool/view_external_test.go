package pool

import (
	"testing"

	"routelatch/internal/contract"
)

// TestExternalUnavailableViewIsHonestWithoutRewritingState proves the
// presentation-only override: Xray-native records stop counting as usable or
// healthy while the separate process is down, while SOCKS5, the hysteria2
// sidecar, invalid records and genuine per-record verdicts keep their meaning.
func TestExternalUnavailableViewIsHonestWithoutRewritingState(t *testing.T) {
	now := t0()
	vlessHealthy := record("x-vless-healthy", 0, contract.RecordHealthy)
	vlessUnknown := record("x-vless-unknown", 1, contract.RecordUnknown)
	socks := record("x-socks", 2, contract.RecordHealthy)
	socks.Protocol = contract.ProtocolSOCKS5
	hy2 := record("x-hy2", 3, contract.RecordHealthy)
	hy2.Protocol = contract.ProtocolHysteria2
	invalid := record("x-invalid", 4, contract.RecordInvalid)
	unsupported := record("x-unsupported", 5, contract.RecordUnsupported)
	unsupported.StatusReason = contract.ReasonInsecureTLSRemoved
	state := contract.State{
		Records: []contract.Record{vlessHealthy, vlessUnknown, socks, hy2, invalid, unsupported},
		Health: []contract.ExitHealth{
			health("x-vless-healthy", contract.HealthHealthy, 10, 2),
			health("x-socks", contract.HealthHealthy, 10, 2),
			health("x-hy2", contract.HealthHealthy, 10, 2),
		},
	}

	baseline := Build(state, now)
	if got := baseline.Counts(); got.Usable != 4 || got.Healthy != 3 || got.Unsupported != 1 {
		t.Fatalf("baseline counts = %+v, want the stored view", got)
	}

	p := Build(state, now, WithExternalUnavailable(true))
	counts := p.Counts()
	if counts.Total != 6 || counts.Unsupported != 3 || counts.Invalid != 1 ||
		counts.Healthy != 2 || counts.Usable != 2 || counts.Cooling != 0 || counts.Unknown != 0 {
		t.Fatalf("counts = %+v, want external records excluded from usable/healthy", counts)
	}
	for _, id := range []contract.ExitID{"x-vless-healthy", "x-vless-unknown"} {
		rec, ok := p.Record(id)
		if !ok {
			t.Fatalf("record %s missing", id)
		}
		if rec.Status != contract.RecordUnsupported || rec.StatusReason != contract.ReasonExternalUnavailable {
			t.Fatalf("%s = %s/%q, want unsupported/%q", id, rec.Status, rec.StatusReason, contract.ReasonExternalUnavailable)
		}
		if p.Usable(id) {
			t.Fatalf("%s is usable while the external engine is unavailable", id)
		}
	}
	if !p.Usable("x-socks") || !p.Usable("x-hy2") {
		t.Fatal("SOCKS5 and hysteria2 records must stay usable; the external process does not serve them")
	}
	if rec, _ := p.Record("x-invalid"); rec.Status != contract.RecordInvalid {
		t.Fatalf("invalid record = %s, want invalid", rec.Status)
	}
	if rec, _ := p.Record("x-unsupported"); rec.StatusReason != contract.ReasonInsecureTLSRemoved {
		t.Fatalf("stored unsupported reason = %q, want the stricter record verdict", rec.StatusReason)
	}

	rows := p.List()
	reasons := make(map[contract.RecordID]string, len(rows))
	statuses := make(map[contract.RecordID]contract.RecordStatus, len(rows))
	for _, row := range rows {
		reasons[row.ID] = row.Reason
		statuses[row.ID] = row.Status
	}
	for _, id := range []contract.RecordID{"x-vless-healthy", "x-vless-unknown"} {
		if statuses[id] != contract.RecordUnsupported || reasons[id] != contract.ReasonExternalUnavailable {
			t.Fatalf("row %s = %s/%q, want unsupported/%q", id, statuses[id], reasons[id], contract.ReasonExternalUnavailable)
		}
	}
	if statuses["x-socks"] != contract.RecordHealthy || reasons["x-socks"] != "" {
		t.Fatalf("SOCKS5 row = %s/%q, want healthy", statuses["x-socks"], reasons["x-socks"])
	}

	// The view never mutates the snapshot it was built from.
	if state.Records[0].Status != contract.RecordHealthy || state.Records[1].Status != contract.RecordUnknown {
		t.Fatalf("view rewrote persisted state: %+v", state.Records[:2])
	}
}
