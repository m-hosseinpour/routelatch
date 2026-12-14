package engine

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/xtls/xray-core/infra/conf/serial"

	"routelatch/internal/contract"
)

func fingerprintRecord(security contract.Security) contract.Record {
	rec := contract.Record{
		ID: "x-fp", DedupeKey: "sha256:x-fp",
		Protocol: contract.ProtocolVLESS, Server: "127.0.0.1", Port: 443,
		Credentials: contract.Credentials{UserID: flowTestUUID},
		Transport:   contract.TransportRaw, Security: security,
		SNI: "rl.test", Status: contract.RecordUnknown,
	}
	if security == contract.SecurityReality {
		rec.Fingerprint = "chrome"
		rec.PublicKey = realityFlowKey
		rec.ShortID = "ab12"
	}
	return rec
}

// TestFingerprintPolicyAcrossTLSBearingSecurity keeps TLS and REALITY on the
// same uTLS table and refuses the two presets that turn uTLS off. Empty stays
// the core's Chrome default.
func TestFingerprintPolicyAcrossTLSBearingSecurity(t *testing.T) {
	for _, security := range []contract.Security{contract.SecurityTLS, contract.SecurityReality} {
		base := fingerprintRecord(security)
		for _, fp := range []string{"", "chrome", "firefox", "safari", "Chrome"} {
			rec := base
			rec.Fingerprint = fp
			if err := validateRecord(rec); err != nil {
				t.Fatalf("%s/%q: validateRecord: %v", security, fp, err)
			}
		}
		for _, fp := range []string{"unsafe", "hellogolang", "UNSAFE", "HelloGolang"} {
			rec := base
			rec.Fingerprint = fp
			err := validateRecord(rec)
			if err == nil {
				t.Fatalf("%s/%q was accepted", security, fp)
			}
			if kind := failureKindOf(t, err); kind != contract.Unsupported {
				t.Fatalf("%s/%q: kind = %q, want unsupported", security, fp, kind)
			}
			var failure *contract.Failure
			if !errors.As(err, &failure) || failure.Message != unsupportedFingerprintReason {
				t.Fatalf("%s/%q: message = %v", security, fp, err)
			}
		}
		for _, fp := range []string{"nonesuch", "not-a-utls-name"} {
			rec := base
			rec.Fingerprint = fp
			err := validateRecord(rec)
			if err == nil {
				t.Fatalf("%s/%q was accepted", security, fp)
			}
			if kind := failureKindOf(t, err); kind != contract.ImportInvalid {
				t.Fatalf("%s/%q: kind = %q, want import_invalid", security, fp, kind)
			}
		}
	}
}

// TestFingerprintNormalizedBeforeEmission pins the emitted value: the pinned
// core's uTLS table is lowercase, and REALITY does not fold case. A padded or
// mixed-case import must still emit a name the dialer can find.
func TestFingerprintNormalizedBeforeEmission(t *testing.T) {
	for _, security := range []contract.Security{contract.SecurityTLS, contract.SecurityReality} {
		rec := fingerprintRecord(security)
		rec.Fingerprint = "  Chrome "
		ob, err := buildOutboundWith(rec, outboundOptions{})
		if err != nil {
			t.Fatalf("%s: buildOutboundWith: %v", security, err)
		}
		got := ""
		switch security {
		case contract.SecurityTLS:
			got = ob.Stream.TLS.Fingerprint
		case contract.SecurityReality:
			got = ob.Stream.Reality.Fingerprint
		}
		if got != "chrome" {
			t.Fatalf("%s: emitted fingerprint = %q, want chrome", security, got)
		}
		if err := CheckRecordWithOptions(rec, Options{}); err != nil {
			t.Fatalf("%s: CheckRecordWithOptions: %v", security, err)
		}
	}
}

func fragmentRecord(id string, mutate func(*contract.Record)) contract.Record {
	rec := contract.Record{
		ID: contract.RecordID(id), DedupeKey: "sha256:" + id,
		Protocol: contract.ProtocolVLESS, Server: "127.0.0.1", Port: 443,
		Credentials: contract.Credentials{UserID: flowTestUUID},
		Transport:   contract.TransportRaw, Security: contract.SecurityTLS,
		SNI: "rl.test", Status: contract.RecordUnknown,
	}
	if mutate != nil {
		mutate(&rec)
	}
	return rec
}

// TestFragmentAbsentWhenOff pins the default: no option means no finalmask, and
// the per-record document still loads. The generated document is otherwise
// unchanged.
func TestFragmentAbsentWhenOff(t *testing.T) {
	rec := fragmentRecord("x-off", nil)
	ob, err := buildOutbound(rec)
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	if ob.Stream == nil || ob.Stream.FinalMask != nil {
		t.Fatalf("default stream = %#v", ob.Stream)
	}
	raw, err := generatedConfig("warning", []coreOutbound{*ob})
	if err != nil {
		t.Fatalf("generatedConfig: %v", err)
	}
	if strings.Contains(string(raw), "finalmask") {
		t.Fatalf("finalmask present while the option is off: %s", raw)
	}
	if _, err := singleOutboundConfig(*ob); err != nil {
		t.Fatalf("the pinned core rejected the default outbound: %v", err)
	}
}

// TestFragmentOnlyOnEligibleOutbounds proves the split reaches TLS/REALITY
// TCP-carried exits only and never adds mux or TCP Fast Open.
func TestFragmentOnlyOnEligibleOutbounds(t *testing.T) {
	tests := []struct {
		name     string
		rec      contract.Record
		eligible bool
	}{
		{"vless tls raw", fragmentRecord("x-raw", nil), true},
		{"trojan tls ws", fragmentRecord("x-ws", func(r *contract.Record) {
			r.Protocol = contract.ProtocolTrojan
			r.Credentials = contract.Credentials{Password: "trojan-secret"}
			r.Transport = contract.TransportWS
			r.Host, r.Path = "rl.test", "/ws"
		}), true},
		{"vless tls grpc", fragmentRecord("x-grpc", func(r *contract.Record) {
			r.Transport = contract.TransportGRPC
			r.GRPCService = "svc"
		}), true},
		{"vless reality raw", fragmentRecord("x-reality", func(r *contract.Record) {
			r.Security = contract.SecurityReality
			r.Fingerprint = "chrome"
			r.PublicKey = realityFlowKey
			r.ShortID = "ab12"
		}), true},
		{"vless tls xhttp h2", fragmentRecord("x-h2", func(r *contract.Record) {
			r.Transport = contract.TransportXHTTP
			r.Path, r.ALPN = "/x", []string{"h2"}
		}), true},
		{"vless tls xhttp h3", fragmentRecord("x-h3", func(r *contract.Record) {
			r.Transport = contract.TransportXHTTP
			r.Path, r.ALPN = "/x", []string{"h3"}
		}), false},
		{"vless tls xhttp h3 plus h2", fragmentRecord("x-h3h2", func(r *contract.Record) {
			r.Transport = contract.TransportXHTTP
			r.Path, r.ALPN = "/x", []string{"h3", "h2"}
		}), true},
		{"vless plaintext raw", fragmentRecord("x-none", func(r *contract.Record) {
			r.Security = contract.SecurityNone
			r.SNI = ""
		}), false},
		{"shadowsocks", contract.Record{
			ID: "x-ss", DedupeKey: "sha256:x-ss",
			Protocol: contract.ProtocolShadowsocks, Server: "127.0.0.1", Port: 443,
			Credentials:       contract.Credentials{Password: "password"},
			ShadowsocksMethod: "aes-128-gcm",
			Transport:         contract.TransportRaw, Security: contract.SecurityNone,
			Status: contract.RecordUnknown,
		}, false},
		{"hysteria2 sidecar", contract.Record{
			ID: "x-hy", DedupeKey: "sha256:x-hy",
			Protocol: contract.ProtocolHysteria2, Server: "hy.example.com", Port: 443,
			Credentials: contract.Credentials{Password: "auth-secret"},
			Transport:   contract.TransportRaw, Security: contract.SecurityTLS,
			Status: contract.RecordUnknown,
		}, false},
	}

	for _, tc := range tests {
		ob, err := buildOutboundWith(tc.rec, outboundOptions{fragmentTLSHello: true})
		if err != nil {
			t.Fatalf("%s: buildOutboundWith: %v", tc.name, err)
		}
		hasMask := ob != nil && ob.Stream != nil && ob.Stream.FinalMask != nil
		if hasMask != tc.eligible {
			t.Fatalf("%s: finalmask = %v, want %v", tc.name, hasMask, tc.eligible)
		}
		if !tc.eligible {
			continue
		}
		if _, err := singleOutboundConfig(*ob); err != nil {
			t.Fatalf("%s: the pinned core rejected the fragmented outbound: %v", tc.name, err)
		}
		raw, err := generatedConfig("warning", []coreOutbound{*ob})
		if err != nil {
			t.Fatalf("%s: generatedConfig: %v", tc.name, err)
		}
		for _, forbidden := range []string{`"mux"`, `"tcpFastOpen"`} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("%s emitted %s: %s", tc.name, forbidden, raw)
			}
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: config is not JSON: %v", tc.name, err)
		}
		stream := doc["outbounds"].([]any)[1].(map[string]any)["streamSettings"].(map[string]any)
		mask := stream["finalmask"].(map[string]any)["tcp"].([]any)[0].(map[string]any)
		if mask["type"] != "fragment" {
			t.Fatalf("%s: mask type = %v", tc.name, mask["type"])
		}
		settings := mask["settings"].(map[string]any)
		if settings["packets"] != "tlshello" || settings["maxSplit"] != "3-6" {
			t.Fatalf("%s: settings = %v", tc.name, settings)
		}
	}
}

// TestFragmentAddsOnlyFinalMask compares the same outbound on and off: the only
// structural difference is the finalmask block.
func TestFragmentAddsOnlyFinalMask(t *testing.T) {
	rec := fragmentRecord("x-diff", nil)
	off, err := buildOutbound(rec)
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	on, err := buildOutboundWith(rec, outboundOptions{fragmentTLSHello: true})
	if err != nil {
		t.Fatalf("buildOutboundWith: %v", err)
	}
	rawOff, err := generatedConfig("warning", []coreOutbound{*off})
	if err != nil {
		t.Fatalf("generatedConfig off: %v", err)
	}
	rawOn, err := generatedConfig("warning", []coreOutbound{*on})
	if err != nil {
		t.Fatalf("generatedConfig on: %v", err)
	}

	var docOff, docOn map[string]any
	if err := json.Unmarshal(rawOff, &docOff); err != nil {
		t.Fatalf("off config: %v", err)
	}
	if err := json.Unmarshal(rawOn, &docOn); err != nil {
		t.Fatalf("on config: %v", err)
	}
	outOff := docOff["outbounds"].([]any)[1].(map[string]any)
	outOn := docOn["outbounds"].([]any)[1].(map[string]any)
	streamOn := outOn["streamSettings"].(map[string]any)
	if _, ok := streamOn["finalmask"]; !ok {
		t.Fatalf("finalmask missing: %s", rawOn)
	}
	delete(streamOn, "finalmask")
	if !reflect.DeepEqual(outOff, outOn) {
		t.Fatalf("enabling the fragment changed unrelated fields:\noff: %v\non:  %v", outOff, outOn)
	}
}

// TestFragmentPinnedCoreAndOptionFlow proves the pinned loader accepts both
// documents and that Start/CheckRecordWithOptions carry the same option.
func TestFragmentPinnedCoreAndOptionFlow(t *testing.T) {
	rec := fragmentRecord("x-flow", nil)
	off, err := buildOutbound(rec)
	if err != nil {
		t.Fatalf("buildOutbound: %v", err)
	}
	on, err := buildOutboundWith(rec, outboundOptions{fragmentTLSHello: true})
	if err != nil {
		t.Fatalf("buildOutboundWith: %v", err)
	}
	for name, ob := range map[string]*coreOutbound{"off": off, "on": on} {
		raw, err := generatedConfig("warning", []coreOutbound{*ob})
		if err != nil {
			t.Fatalf("%s: generatedConfig: %v", name, err)
		}
		if _, err := serial.LoadJSONConfig(strings.NewReader(string(raw))); err != nil {
			t.Fatalf("%s: pinned core rejected the document: %v", name, err)
		}
	}

	if err := CheckRecordWithOptions(rec, Options{FragmentTLSHello: true}); err != nil {
		t.Fatalf("CheckRecordWithOptions: %v", err)
	}
	e, err := Start(Options{Exits: []contract.Record{rec}, LogLevel: "none", FragmentTLSHello: true})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = e.Stop(context.Background()) }()
	if !strings.Contains(string(e.ConfigForTest()), "finalmask") {
		t.Fatalf("Start ignored the option: %s", e.ConfigForTest())
	}
}
