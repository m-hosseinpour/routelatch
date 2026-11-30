package engine

import (
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

const flowTestUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

func flowTestRecord(flow string) contract.Record {
	return contract.Record{
		ID:          "x-flow",
		DedupeKey:   "sha256:x-flow",
		Protocol:    contract.ProtocolVLESS,
		Server:      "127.0.0.1",
		Port:        443,
		Credentials: contract.Credentials{UserID: flowTestUUID},
		Transport:   contract.TransportTLS,
		Security:    contract.SecurityTLS,
		SNI:         "rl.test",
		Flow:        flow,
		Status:      contract.RecordUnknown,
	}
}

func failureKindOf(t *testing.T, err error) contract.ErrorKind {
	t.Helper()
	var f *contract.Failure
	if !errors.As(err, &f) {
		t.Fatalf("error %v is not a *contract.Failure", err)
	}
	return f.Kind
}

// TestVLESSFlowAllowListAndOutbound keeps the engine's VLESS flow allow-list
// exactly aligned with the importer: empty, plain Vision and the UDP/443
// variant pass through unchanged to the generated outbound, and the pinned
// core's own config loader accepts the result.
func TestVLESSFlowAllowListAndOutbound(t *testing.T) {
	for _, flow := range []string{"", "xtls-rprx-vision", "xtls-rprx-vision-udp443"} {
		rec := flowTestRecord(flow)
		if err := validateRecord(rec); err != nil {
			t.Fatalf("flow %q: validateRecord: %v", flow, err)
		}
		ob, err := buildOutbound(rec)
		if err != nil {
			t.Fatalf("flow %q: buildOutbound: %v", flow, err)
		}
		if _, err := singleOutboundConfig(*ob); err != nil {
			t.Fatalf("flow %q: the pinned core rejected the outbound: %v", flow, err)
		}
		settings, ok := ob.Settings.(vlessSettings)
		if !ok || len(settings.Vnext) != 1 || len(settings.Vnext[0].Users) != 1 {
			t.Fatalf("flow %q: settings = %#v", flow, ob.Settings)
		}
		if got := settings.Vnext[0].Users[0].Flow; got != flow {
			t.Fatalf("flow %q: outbound carries %q", flow, got)
		}
		if flow != "" {
			raw, err := generatedConfig("warning", []coreOutbound{*ob})
			if err != nil {
				t.Fatalf("flow %q: generatedConfig: %v", flow, err)
			}
			if !strings.Contains(string(raw), `"flow": "`+flow+`"`) {
				t.Fatalf("flow %q missing from the generated config: %s", flow, raw)
			}
		}
	}

	for _, flow := range []string{
		"xtls-rprx-vision-udp4430",
		"xtls-rprx-vision-udp443-extra",
		"xtls-rprx-vision-udp443 ",
		"XTLS-RPRX-VISION-UDP443",
		"xtls-rprx-direct",
	} {
		err := validateRecord(flowTestRecord(flow))
		if err == nil {
			t.Fatalf("flow %q was accepted by the engine", flow)
		}
		if kind := failureKindOf(t, err); kind != contract.ImportInvalid {
			t.Fatalf("flow %q: kind = %q, want import_invalid", flow, kind)
		}
	}
}

// TestVLESSFlowIsRejectedForOtherProtocols keeps the new value from widening
// another protocol's surface: Trojan, SOCKS5 and hysteria2 still refuse a flow.
func TestVLESSFlowIsRejectedForOtherProtocols(t *testing.T) {
	for _, flow := range []string{"xtls-rprx-vision", "xtls-rprx-vision-udp443"} {
		cases := []struct {
			name string
			rec  contract.Record
		}{
			{
				name: "trojan",
				rec: contract.Record{
					ID: "x-trojan", DedupeKey: "sha256:x-trojan",
					Protocol: contract.ProtocolTrojan, Server: "127.0.0.1", Port: 443,
					Credentials: contract.Credentials{Password: "pw"},
					Transport:   contract.TransportRaw, Security: contract.SecurityNone,
					Flow: flow, Status: contract.RecordUnknown,
				},
			},
			{
				name: "socks5",
				rec: contract.Record{
					ID: "x-socks", DedupeKey: "sha256:x-socks",
					Protocol: contract.ProtocolSOCKS5, Server: "127.0.0.1", Port: 1080,
					Transport: contract.TransportRaw, Security: contract.SecurityNone,
					Flow: flow, Status: contract.RecordUnknown,
				},
			},
			{
				name: "hysteria2",
				rec: contract.Record{
					ID: "x-hy", DedupeKey: "sha256:x-hy",
					Protocol: contract.ProtocolHysteria2, Server: "hy.example.com", Port: 443,
					Credentials: contract.Credentials{Password: "auth-secret"},
					Transport:   contract.TransportRaw, Security: contract.SecurityTLS,
					Flow: flow, Status: contract.RecordUnknown,
				},
			},
		}
		for _, tc := range cases {
			err := validateRecord(tc.rec)
			if err == nil {
				t.Fatalf("%s accepted flow %q", tc.name, flow)
			}
			if kind := failureKindOf(t, err); kind != contract.Unsupported {
				t.Fatalf("%s flow %q: kind = %q, want unsupported", tc.name, flow, kind)
			}
		}
	}
}
