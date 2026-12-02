package pool

import (
	"testing"
	"time"

	"routelatch/internal/contract"
)

// TestEffectiveStatusDerivesLegacyUnsupported covers the view-only derivation
// for a state record that still says unknown about a protocol v1 can never dial
// (docs/contracts.md §5.3).
func TestEffectiveStatusDerivesLegacyUnsupported(t *testing.T) {
	now := t0()
	httpRec := record("x-http", 0, contract.RecordUnknown)
	httpRec.Protocol = contract.ProtocolHTTP
	httpRec.StatusReason = "engine_record_rejected" // stale reason must not win
	emptyStatusHTTP := record("x-http-empty", 1, "")
	emptyStatusHTTP.Protocol = contract.ProtocolHTTP
	tuicRec := record("x-tuic", 2, contract.RecordUnknown)
	tuicRec.Protocol = contract.Protocol("tuic")
	emptyStatusScheme := record("x-unknown-scheme", 3, "")
	// Must be a scheme v1 can never dial: hysteria2 is now supported and would
	// keep its stored status rather than derive protocol_unsupported.
	emptyStatusScheme.Protocol = contract.Protocol("ftp")
	hysteria2Rec := record("x-hysteria2", 11, contract.RecordUnknown)
	hysteria2Rec.Protocol = contract.ProtocolHysteria2
	emptyStatusHysteria2 := record("x-hysteria2-empty", 12, "")
	emptyStatusHysteria2.Protocol = contract.ProtocolHysteria2
	ssRec := record("x-ss", 13, contract.RecordUnknown)
	ssRec.Protocol = contract.ProtocolShadowsocks
	vmessRec := record("x-vmess", 14, contract.RecordUnknown)
	vmessRec.Protocol = contract.ProtocolVMess
	vlessRec := record("x-vless", 4, contract.RecordUnknown)
	emptyStatusVLESS := record("x-vless-empty", 5, "")
	emptyProtocol := record("x-no-proto", 6, contract.RecordUnknown)
	emptyProtocol.Protocol = ""
	unsupportedRec := record("x-unsupported", 7, contract.RecordUnsupported)
	unsupportedRec.StatusReason = contract.ReasonInsecureTLSRemoved
	invalidRec := record("x-invalid", 8, contract.RecordInvalid)
	healthyRec := record("x-healthy", 9, contract.RecordHealthy)
	coolingRec := record("x-cooling", 10, contract.RecordCooling)
	coolingRec.StatusReason = "cooling:timeout"

	cases := []struct {
		name   string
		rec    contract.Record
		status contract.RecordStatus
		reason string
	}{
		{"http unknown", httpRec, contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http empty status", emptyStatusHTTP, contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"unknown scheme unknown", tuicRec, contract.RecordUnsupported, contract.ReasonProtocolUnsupported},
		{"unknown scheme empty status", emptyStatusScheme, contract.RecordUnsupported, contract.ReasonProtocolUnsupported},
		{"hysteria2 unknown stays unknown", hysteria2Rec, contract.RecordUnknown, ""},
		{"hysteria2 empty status stays unknown", emptyStatusHysteria2, contract.RecordUnknown, ""},
		{"shadowsocks unknown stays unknown", ssRec, contract.RecordUnknown, ""},
		{"vmess unknown stays unknown", vmessRec, contract.RecordUnknown, ""},
		{"vless unknown stays unknown", vlessRec, contract.RecordUnknown, ""},
		{"vless empty status stays unknown", emptyStatusVLESS, contract.RecordUnknown, ""},
		{"empty protocol stays as today", emptyProtocol, contract.RecordUnknown, ""},
		{"stored unsupported keeps its reason", unsupportedRec, contract.RecordUnsupported, contract.ReasonInsecureTLSRemoved},
		{"invalid keeps invalid", invalidRec, contract.RecordInvalid, "invalid"},
		{"healthy keeps healthy", healthyRec, contract.RecordHealthy, ""},
		{"cooling keeps cooling", coolingRec, contract.RecordCooling, "cooling:timeout"},
	}
	for _, tc := range cases {
		status, reason := EffectiveStatus(tc.rec, contract.ExitHealth{}, now)
		if status != tc.status || reason != tc.reason {
			t.Errorf("%s: got %s/%q, want %s/%q", tc.name, status, reason, tc.status, tc.reason)
		}
	}
}

// TestUndialableDerivationWinsOverStoredStatus locks the rule that a protocol v1
// can never dial reports the importer's verdict whatever the stored status is
// (legacy cooling, healthy, unsupported with a pre-R5 engine reason), while a
// supported protocol keeps every stored status and stored invalid stays invalid.
func TestUndialableDerivationWinsOverStoredStatus(t *testing.T) {
	now := t0()
	withProtocol := func(id string, order int, protocol contract.Protocol, status contract.RecordStatus, reason string) contract.Record {
		rec := record(id, order, status)
		rec.Protocol = protocol
		rec.StatusReason = reason
		return rec
	}
	coolingHealth := func(exit contract.ExitID, until time.Time) contract.ExitHealth {
		h := health(exit, contract.HealthCooling, 0, 0)
		h.CooldownUntil = until
		h.LastFailureKind = contract.ExitUnreachable
		return h
	}

	cases := []struct {
		name   string
		rec    contract.Record
		h      contract.ExitHealth
		status contract.RecordStatus
		reason string
	}{
		{"http stored cooling", withProtocol("x-http-cooling", 0, contract.ProtocolHTTP, contract.RecordCooling, "cooling:timeout"), contract.ExitHealth{}, contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http stored healthy", withProtocol("x-http-healthy", 1, contract.ProtocolHTTP, contract.RecordHealthy, ""), contract.ExitHealth{}, contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http stored unsupported keeps no engine reason", withProtocol("x-http-unsupported", 2, contract.ProtocolHTTP, contract.RecordUnsupported, "engine_record_rejected"), contract.ExitHealth{}, contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http stored cooling with live health", withProtocol("x-http-live", 3, contract.ProtocolHTTP, contract.RecordCooling, "cooling:timeout"), coolingHealth("x-http-live", now.Add(time.Minute)), contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http stored cooling with expired health", withProtocol("x-http-expired", 4, contract.ProtocolHTTP, contract.RecordCooling, "cooling:timeout"), coolingHealth("x-http-expired", now.Add(-time.Minute)), contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"http stored cooling with healthy cache", withProtocol("x-http-cache", 5, contract.ProtocolHTTP, contract.RecordCooling, "cooling:timeout"), health("x-http-cache", contract.HealthHealthy, 10, 3), contract.RecordUnsupported, contract.ReasonHTTPExitNotVerified},
		{"tuic stored cooling", withProtocol("x-tuic-cooling", 6, contract.Protocol("tuic"), contract.RecordCooling, "cooling:timeout"), contract.ExitHealth{}, contract.RecordUnsupported, contract.ReasonProtocolUnsupported},
		{"tuic stored unsupported keeps no engine reason", withProtocol("x-tuic-unsupported", 7, contract.Protocol("tuic"), contract.RecordUnsupported, "engine_record_rejected"), contract.ExitHealth{}, contract.RecordUnsupported, contract.ReasonProtocolUnsupported},
		{"http stored invalid stays invalid", withProtocol("x-http-invalid", 8, contract.ProtocolHTTP, contract.RecordInvalid, ""), contract.ExitHealth{}, contract.RecordInvalid, "invalid"},
		{"tuic stored invalid stays invalid", withProtocol("x-tuic-invalid", 9, contract.Protocol("tuic"), contract.RecordInvalid, "tls_verification_disabled"), contract.ExitHealth{}, contract.RecordInvalid, "tls_verification_disabled"},
		{"vless stored cooling stays cooling", withProtocol("x-vless-cooling", 10, contract.ProtocolVLESS, contract.RecordCooling, "cooling:timeout"), contract.ExitHealth{}, contract.RecordCooling, "cooling:timeout"},
		{"vless stored healthy stays healthy", withProtocol("x-vless-healthy", 11, contract.ProtocolVLESS, contract.RecordHealthy, ""), contract.ExitHealth{}, contract.RecordHealthy, ""},
		{"vless stored unsupported keeps the engine reason", withProtocol("x-vless-unsupported", 12, contract.ProtocolVLESS, contract.RecordUnsupported, "engine_record_rejected"), contract.ExitHealth{}, contract.RecordUnsupported, "engine_record_rejected"},
		{"vless unknown with live health cools", withProtocol("x-vless-live", 13, contract.ProtocolVLESS, contract.RecordUnknown, ""), coolingHealth("x-vless-live", now.Add(time.Minute)), contract.RecordCooling, "cooling:exit_unreachable"},
		{"vless unknown with expired health is unknown", withProtocol("x-vless-expired", 14, contract.ProtocolVLESS, contract.RecordUnknown, ""), coolingHealth("x-vless-expired", now.Add(-time.Minute)), contract.RecordUnknown, ""},
	}
	for _, tc := range cases {
		status, reason := EffectiveStatus(tc.rec, tc.h, now)
		if status != tc.status || reason != tc.reason {
			t.Errorf("%s: got %s/%q, want %s/%q", tc.name, status, reason, tc.status, tc.reason)
		}
	}
}

// TestDerivedUnsupportedWinsOverCachedHealth proves a stale health entry cannot
// report a never-dialable protocol as healthy.
func TestDerivedUnsupportedWinsOverCachedHealth(t *testing.T) {
	now := t0()
	rec := record("x-http", 0, contract.RecordUnknown)
	rec.Protocol = contract.ProtocolHTTP
	status, reason := EffectiveStatus(rec, health("x-http", contract.HealthHealthy, 10, 3), now)
	if status != contract.RecordUnsupported || reason != contract.ReasonHTTPExitNotVerified {
		t.Fatalf("got %s/%q, want unsupported/%q", status, reason, contract.ReasonHTTPExitNotVerified)
	}
}

// TestBuildCountsDerivedUnsupported is the agreement point for pool list,
// status warnings and doctor: the record leaves unknown and joins unsupported.
func TestBuildCountsDerivedUnsupported(t *testing.T) {
	now := t0()
	httpRec := record("x-http", 0, contract.RecordUnknown)
	httpRec.Protocol = contract.ProtocolHTTP
	tuicRec := record("x-tuic", 1, contract.RecordUnknown)
	tuicRec.Protocol = contract.Protocol("tuic")
	good := record("x-good", 2, contract.RecordUnknown)
	emptyStatus := record("x-empty", 3, "")
	emptyStatus.Protocol = contract.Protocol("ftp")
	ssRec := record("x-ss", 4, contract.RecordUnknown)
	ssRec.Protocol = contract.ProtocolShadowsocks
	vmessRec := record("x-vmess", 5, contract.RecordUnknown)
	vmessRec.Protocol = contract.ProtocolVMess
	state := contract.State{Records: []contract.Record{httpRec, tuicRec, good, emptyStatus, ssRec, vmessRec}}

	p := Build(state, now)
	counts := p.Counts()
	if counts.Total != 6 || counts.Unsupported != 3 || counts.Unknown != 3 || counts.Usable != 3 {
		t.Fatalf("counts=%+v", counts)
	}
	for id, want := range map[contract.RecordID]string{
		"x-http":  contract.ReasonHTTPExitNotVerified,
		"x-tuic":  contract.ReasonProtocolUnsupported,
		"x-empty": contract.ReasonProtocolUnsupported,
		"x-good":  "",
		"x-ss":    "",
		"x-vmess": "",
	} {
		rec, ok := p.Record(contract.ExitID(id))
		if !ok {
			t.Fatalf("record %s missing", id)
		}
		if rec.StatusReason != want {
			t.Errorf("%s reason=%q, want %q", id, rec.StatusReason, want)
		}
	}
	for _, id := range []contract.ExitID{"x-http", "x-tuic", "x-empty"} {
		if rec, _ := p.Record(id); rec.Status != contract.RecordUnsupported {
			t.Errorf("%s status=%s, want unsupported", id, rec.Status)
		}
	}
	if p.Usable("x-http") || p.Usable("x-tuic") || p.Usable("x-empty") {
		t.Fatal("a derived-unsupported record must not be usable")
	}
	if !p.Usable("x-ss") || !p.Usable("x-vmess") {
		t.Fatal("supported SS/VMess records must stay usable")
	}
	if !Dialable(good) {
		t.Fatal("a legacy unknown vless record must stay dialable")
	}
	if Dialable(httpRec) || Dialable(tuicRec) || Dialable(emptyStatus) {
		t.Fatal("a protocol v1 cannot dial must not be dialable")
	}
	if !Dialable(contract.Record{Protocol: "", Server: "example.com", Port: 443, Status: contract.RecordUnknown}) {
		t.Fatal("an empty protocol keeps its previous handling (out of scope)")
	}
	// REALITY is supported again (decision 2026-12-02): a valid record with an
	// unknown status is dialable, while the stored unsupported verdict and the
	// skip-verify guard still win.
	reality := contract.Record{
		Protocol: contract.ProtocolVLESS, Server: "example.com", Port: 443,
		Transport: contract.TransportRaw, Security: contract.SecurityReality,
		Status: contract.RecordUnknown,
	}
	if !Dialable(reality) {
		t.Fatal("an unknown REALITY record must be dialable")
	}
	reality.Status = contract.RecordUnsupported
	if Dialable(reality) {
		t.Fatal("a stored unsupported REALITY record must not be dialable")
	}
}

// TestEffectiveStatusDerivesStoredGeckoWithoutObfsPassword covers the stored
// legacy record that predates the import gate: a gecko obfs block without a
// password is never dialable because sing-box refuses the generated config.
// The view reports the importer's verdict whatever the stored status says,
// without touching state, and a healthy gecko or an hysteria2 record without
// obfs keeps its previous handling.
func TestEffectiveStatusDerivesStoredGeckoWithoutObfsPassword(t *testing.T) {
	now := t0()
	bad := func(id string, order int, status contract.RecordStatus, reason string) contract.Record {
		rec := record(id, order, status)
		rec.Protocol = contract.ProtocolHysteria2
		rec.Credentials = contract.Credentials{Password: "auth-secret"}
		rec.Hysteria2Obfs = "gecko"
		rec.StatusReason = reason
		return rec
	}
	healthyBad := bad("x-hy-bad-healthy", 0, contract.RecordHealthy, "")
	coolingBad := bad("x-hy-bad-cooling", 1, contract.RecordCooling, "cooling:timeout")
	storedUnsupportedBad := bad("x-hy-bad-unsupported", 2, contract.RecordUnsupported, "sidecar_unavailable")
	invalidBad := bad("x-hy-bad-invalid", 3, contract.RecordInvalid, "missing_obfs_password")
	good := bad("x-hy-gecko-ok", 4, contract.RecordUnknown, "")
	good.Hysteria2ObfsPassword = "obfs-secret"
	noObfs := record("x-hy-no-obfs", 5, contract.RecordUnknown)
	noObfs.Protocol = contract.ProtocolHysteria2
	noObfs.Credentials = contract.Credentials{Password: "auth-secret"}

	state := contract.State{
		Records: []contract.Record{healthyBad, coolingBad, storedUnsupportedBad, invalidBad, good, noObfs},
		Health: []contract.ExitHealth{
			health("x-hy-bad-healthy", contract.HealthHealthy, 10, 3),
			{Exit: "x-hy-bad-cooling", Status: contract.HealthCooling, CooldownUntil: now.Add(time.Minute), LastFailureKind: contract.ExitUnreachable},
		},
	}
	p := Build(state, now)
	for id, want := range map[contract.RecordID]contract.RecordStatus{
		"x-hy-bad-healthy":     contract.RecordUnsupported,
		"x-hy-bad-cooling":     contract.RecordUnsupported,
		"x-hy-bad-unsupported": contract.RecordUnsupported,
		"x-hy-bad-invalid":     contract.RecordInvalid,
		"x-hy-gecko-ok":        contract.RecordUnknown,
		"x-hy-no-obfs":         contract.RecordUnknown,
	} {
		rec, ok := p.Record(contract.ExitID(id))
		if !ok {
			t.Fatalf("record %s missing", id)
		}
		if rec.Status != want {
			t.Errorf("%s status=%s, want %s", id, rec.Status, want)
		}
		if rec.Status == contract.RecordUnsupported && rec.StatusReason != contract.ReasonMissingObfsPassword {
			t.Errorf("%s reason=%q, want %q", id, rec.StatusReason, contract.ReasonMissingObfsPassword)
		}
	}
	counts := p.Counts()
	if counts.Total != 6 || counts.Unsupported != 3 || counts.Invalid != 1 ||
		counts.Unknown != 2 || counts.Healthy != 0 || counts.Cooling != 0 || counts.Usable != 2 {
		t.Fatalf("counts=%+v", counts)
	}
	if p.Usable("x-hy-bad-healthy") || p.Usable("x-hy-bad-cooling") {
		t.Fatal("a stored gecko record without an obfs password must not be usable")
	}
	if !p.Usable("x-hy-gecko-ok") || !p.Usable("x-hy-no-obfs") {
		t.Fatal("healthy gecko and no-obfs hysteria2 records must stay usable")
	}
	for _, rec := range []contract.Record{healthyBad, coolingBad, storedUnsupportedBad} {
		if Dialable(rec) {
			t.Fatalf("%s must not be dialable", rec.ID)
		}
	}
	if !Dialable(good) || !Dialable(noObfs) {
		t.Fatal("gecko with a password and hysteria2 without obfs must stay dialable")
	}
}
