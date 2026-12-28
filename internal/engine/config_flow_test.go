package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"

	"routelatch/internal/contract"
)

const flowTestUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

var realityFlowKey = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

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
		if !ok || settings.Address != "127.0.0.1" || settings.Port != 443 ||
			settings.ID != flowTestUUID || settings.Encryption != "none" {
			t.Fatalf("flow %q: settings = %#v", flow, ob.Settings)
		}
		if got := settings.Flow; got != flow {
			t.Fatalf("flow %q: outbound carries %q", flow, got)
		}
		raw, err := generatedConfig("warning", []coreOutbound{*ob})
		if err != nil {
			t.Fatalf("flow %q: generatedConfig: %v", flow, err)
		}
		for _, forbidden := range []string{`"vnext"`, `"users"`} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("flow %q emitted removed nested settings %s: %s", flow, forbidden, raw)
			}
		}
		if flow != "" && !strings.Contains(string(raw), `"flow": "`+flow+`"`) {
			t.Fatalf("flow %q missing from the generated config: %s", flow, raw)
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

// TestRealityOutboundConfig proves the REALITY handshake settings reach the
// pinned core, including for both core-backed protocols, and that malformed
// REALITY shapes are refused before construction instead of being silently
// downgraded to plaintext or TLS.
func TestRealityOutboundConfig(t *testing.T) {
	record := func(proto contract.Protocol) contract.Record {
		rec := contract.Record{
			ID: "x-reality", DedupeKey: "sha256:x-reality",
			Protocol: proto, Server: "127.0.0.1", Port: 443,
			Transport: contract.TransportRaw, Security: contract.SecurityReality,
			SNI: "www.example.com", Fingerprint: "chrome",
			PublicKey: realityFlowKey, ShortID: "ab12", SpiderX: "/probe",
			Status: contract.RecordUnknown,
		}
		if proto == contract.ProtocolVLESS {
			rec.Credentials = contract.Credentials{UserID: flowTestUUID}
		} else {
			rec.Credentials = contract.Credentials{Password: "trojan-secret"}
		}
		return rec
	}

	for _, proto := range []contract.Protocol{contract.ProtocolVLESS, contract.ProtocolTrojan} {
		rec := record(proto)
		if err := validateRecord(rec); err != nil {
			t.Fatalf("%s: validateRecord: %v", proto, err)
		}
		ob, err := buildOutbound(rec)
		if err != nil {
			t.Fatalf("%s: buildOutbound: %v", proto, err)
		}
		if ob.Stream == nil || ob.Stream.Security != "reality" || ob.Stream.Reality == nil {
			t.Fatalf("%s: stream = %#v", proto, ob.Stream)
		}
		if ob.Stream.TLS != nil {
			t.Fatalf("%s: REALITY must not emit tlsSettings", proto)
		}
		if _, err := singleOutboundConfig(*ob); err != nil {
			t.Fatalf("%s: the pinned core rejected the outbound: %v", proto, err)
		}
		raw, err := generatedConfig("warning", []coreOutbound{*ob})
		if err != nil {
			t.Fatalf("%s: generatedConfig: %v", proto, err)
		}
		for _, want := range []string{
			`"security": "reality"`, `"realitySettings"`,
			`"serverName": "www.example.com"`, `"fingerprint": "chrome"`,
			`"publicKey": "` + realityFlowKey + `"`, `"shortId": "ab12"`,
			`"spiderX": "/probe"`,
		} {
			if !strings.Contains(string(raw), want) {
				t.Fatalf("%s missing %s from the generated config: %s", proto, want, raw)
			}
		}
		if strings.Contains(string(raw), `"tlsSettings"`) {
			t.Fatalf("%s emitted a TLS block for REALITY: %s", proto, raw)
		}
		for _, forbidden := range []string{`"servers"`, `"vnext"`, `"users"`} {
			if strings.Contains(string(raw), forbidden) {
				t.Fatalf("%s emitted removed nested settings %s: %s", proto, forbidden, raw)
			}
		}
	}

	// The pinned core also accepts REALITY over gRPC and XHTTP; pin that the
	// generated document loads for both so the contract's transport set is
	// reproducible, not just source-inspected.
	for _, tc := range []struct {
		name    string
		network string
		mutate  func(*contract.Record)
	}{
		{"grpc", "grpc", func(r *contract.Record) {
			r.Transport = contract.TransportGRPC
			r.GRPCService = "r31-reality"
		}},
		{"xhttp", "xhttp", func(r *contract.Record) {
			r.Transport = contract.TransportXHTTP
			r.Path = "/r31"
			r.Host = "xhttp.rl.test"
		}},
	} {
		rec := record(contract.ProtocolVLESS)
		tc.mutate(&rec)
		if err := validateRecord(rec); err != nil {
			t.Fatalf("%s: validateRecord: %v", tc.name, err)
		}
		ob, err := buildOutbound(rec)
		if err != nil {
			t.Fatalf("%s: buildOutbound: %v", tc.name, err)
		}
		if _, err := singleOutboundConfig(*ob); err != nil {
			t.Fatalf("%s: the pinned core rejected the outbound: %v", tc.name, err)
		}
		raw, err := generatedConfig("warning", []coreOutbound{*ob})
		if err != nil {
			t.Fatalf("%s: generatedConfig: %v", tc.name, err)
		}
		for _, want := range []string{`"security": "reality"`, `"realitySettings"`, `"network": "` + tc.network + `"`} {
			if !strings.Contains(string(raw), want) {
				t.Fatalf("%s missing %s from the generated config: %s", tc.name, want, raw)
			}
		}
	}

	base := record(contract.ProtocolVLESS)
	cases := []struct {
		name   string
		mutate func(*contract.Record)
		kind   contract.ErrorKind
	}{
		{"websocket transport", func(r *contract.Record) { r.Transport = contract.TransportWS }, contract.Unsupported},
		{"tls transport", func(r *contract.Record) { r.Transport = contract.TransportTLS }, contract.Unsupported},
		{"missing public key", func(r *contract.Record) { r.PublicKey = "" }, contract.ImportInvalid},
		{"bad public key", func(r *contract.Record) { r.PublicKey = "abc" }, contract.ImportInvalid},
		{"bad short id", func(r *contract.Record) { r.ShortID = "xyz" }, contract.ImportInvalid},
		{"relative spiderX", func(r *contract.Record) { r.SpiderX = "probe" }, contract.ImportInvalid},
		{"fingerprint that disables uTLS", func(r *contract.Record) { r.Fingerprint = "unsafe" }, contract.Unsupported},
		{"explicit alpn", func(r *contract.Record) { r.ALPN = []string{"h2"} }, contract.ImportInvalid},
		{"certificate pin", func(r *contract.Record) { r.PinnedPeerCertSHA256 = strings.Repeat("ab", 32) }, contract.ImportInvalid},
	}
	for _, tc := range cases {
		rec := base
		tc.mutate(&rec)
		err := validateRecord(rec)
		if err == nil {
			t.Fatalf("%s was accepted by the engine", tc.name)
		}
		if kind := failureKindOf(t, err); kind != tc.kind {
			t.Fatalf("%s: kind = %q, want %q", tc.name, kind, tc.kind)
		}
	}
}

// TestXHTTPOutboundHasNoMuxOrXUDP pins the structural half of the XHTTP UDP
// claim: the generated outbound carries only allow-listed xhttpSettings and an
// explicit TLS ALPN, with no mux block, xudpConcurrency, xudpProxyUDP443 or
// downloadSettings. H3 keeps exactly ["h3"]; REALITY keeps no TLS block or ALPN.
func TestXHTTPOutboundHasNoMuxOrXUDP(t *testing.T) {
	for _, proto := range []contract.Protocol{contract.ProtocolVLESS, contract.ProtocolTrojan} {
		for _, tc := range []struct {
			name     string
			security contract.Security
			alpn     []string
		}{
			{"tls-h2", contract.SecurityTLS, []string{"h2"}},
			{"tls-h3", contract.SecurityTLS, []string{"h3"}},
			{"reality", contract.SecurityReality, nil},
		} {
			rec := contract.Record{
				ID: "x-xhttp", DedupeKey: "sha256:x-xhttp",
				Protocol: proto, Server: "127.0.0.1", Port: 8443,
				Transport: contract.TransportXHTTP, Security: tc.security,
				Path: "/rl-xhttp", XHTTPExtra: map[string]any{"mode": "packet-up"},
				Status: contract.RecordUnknown,
			}
			if proto == contract.ProtocolVLESS {
				rec.Credentials = contract.Credentials{UserID: flowTestUUID}
			} else {
				rec.Credentials = contract.Credentials{Password: "trojan-secret"}
			}
			if tc.security == contract.SecurityTLS {
				rec.SNI = "xhttp.rl.test"
				rec.ALPN = tc.alpn
				rec.PinnedPeerCertSHA256 = strings.Repeat("ab", 32)
			} else {
				rec.SNI = "cover.rl.test"
				rec.Fingerprint = "chrome"
				rec.PublicKey = realityFlowKey
				rec.ShortID = "ab12"
				rec.SpiderX = "/"
			}
			if err := validateRecord(rec); err != nil {
				t.Fatalf("%s/%s: validateRecord: %v", proto, tc.name, err)
			}
			ob, err := buildOutbound(rec)
			if err != nil {
				t.Fatalf("%s/%s: buildOutbound: %v", proto, tc.name, err)
			}
			if _, err := singleOutboundConfig(*ob); err != nil {
				t.Fatalf("%s/%s: the pinned core rejected the outbound: %v", proto, tc.name, err)
			}
			raw, err := generatedConfig("warning", []coreOutbound{*ob})
			if err != nil {
				t.Fatalf("%s/%s: generatedConfig: %v", proto, tc.name, err)
			}
			for _, forbidden := range []string{`"mux"`, `"xudpConcurrency"`, `"xudpProxyUDP443"`, `"downloadSettings"`} {
				if strings.Contains(string(raw), forbidden) {
					t.Fatalf("%s/%s emitted %s: %s", proto, tc.name, forbidden, raw)
				}
			}

			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("%s/%s: config is not JSON: %v", proto, tc.name, err)
			}
			outbounds := doc["outbounds"].([]any)
			stream := outbounds[1].(map[string]any)["streamSettings"].(map[string]any)
			if stream["network"] != "xhttp" {
				t.Fatalf("%s/%s: network = %v", proto, tc.name, stream["network"])
			}
			xhttp, ok := stream["xhttpSettings"].(map[string]any)
			if !ok || xhttp["mode"] != "packet-up" || xhttp["path"] != "/rl-xhttp" {
				t.Fatalf("%s/%s: xhttpSettings = %v", proto, tc.name, stream["xhttpSettings"])
			}
			if tc.security == contract.SecurityReality {
				if _, ok := stream["tlsSettings"]; ok {
					t.Fatalf("%s/%s emitted tlsSettings for REALITY: %s", proto, tc.name, raw)
				}
				continue
			}
			tlsBlock, ok := stream["tlsSettings"].(map[string]any)
			if !ok {
				t.Fatalf("%s/%s has no tlsSettings: %s", proto, tc.name, raw)
			}
			alpn, ok := tlsBlock["alpn"].([]any)
			if !ok || len(alpn) != len(tc.alpn) {
				t.Fatalf("%s/%s alpn = %v, want %v", proto, tc.name, tlsBlock["alpn"], tc.alpn)
			}
			for i, want := range tc.alpn {
				if alpn[i] != want {
					t.Fatalf("%s/%s alpn = %v, want %v", proto, tc.name, tlsBlock["alpn"], tc.alpn)
				}
			}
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

// TestShadowsocksVMessOutboundConfig proves the typed SS/VMess fields reach the
// pinned core, that the generated documents load, and that malformed or
// unsupported settings are refused before construction (D58).
func TestShadowsocksVMessOutboundConfig(t *testing.T) {
	ss := contract.Record{
		ID: "x-ss", DedupeKey: "sha256:x-ss",
		Protocol: contract.ProtocolShadowsocks, Server: "127.0.0.1", Port: 8388,
		Credentials:       contract.Credentials{Password: "ss-secret"},
		ShadowsocksMethod: "aes-128-gcm",
		Transport:         contract.TransportRaw, Security: contract.SecurityNone,
		Status: contract.RecordUnknown,
	}
	if err := validateRecord(ss); err != nil {
		t.Fatalf("ss validateRecord: %v", err)
	}
	ssOB, err := buildOutbound(ss)
	if err != nil {
		t.Fatalf("ss buildOutbound: %v", err)
	}
	if ssOB.Protocol != "shadowsocks" || ssOB.Stream != nil {
		t.Fatalf("ss outbound: %+v", ssOB)
	}
	settings, ok := ssOB.Settings.(shadowsocksSettings)
	if !ok || settings.Address != "127.0.0.1" || settings.Port != 8388 ||
		settings.Method != "aes-128-gcm" || settings.Password != "ss-secret" {
		t.Fatalf("ss settings: %#v", ssOB.Settings)
	}
	if _, err := singleOutboundConfig(*ssOB); err != nil {
		t.Fatalf("the pinned core rejected the shadowsocks outbound: %v", err)
	}
	raw, err := generatedConfig("warning", []coreOutbound{*ssOB})
	if err != nil {
		t.Fatalf("ss generatedConfig: %v", err)
	}
	for _, want := range []string{`"protocol": "shadowsocks"`, `"method": "aes-128-gcm"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("ss missing %s: %s", want, raw)
		}
	}
	if strings.Contains(string(raw), `"streamSettings"`) || strings.Contains(string(raw), `"alterId"`) ||
		strings.Contains(string(raw), `"servers"`) {
		t.Fatalf("ss emitted an unexpected legacy/stream/mux field: %s", raw)
	}

	// SS2022 has a key-shape gate in the pinned handler constructor, which runs
	// after config load. Prove a valid key reaches that constructor and that an
	// invalid key is refused before it can abort Start (review B1).
	ss2022 := ss
	ss2022.ShadowsocksMethod = "2022-blake3-aes-256-gcm"
	ss2022.Credentials.Password = base64.StdEncoding.EncodeToString(make([]byte, 32))
	if err := validateRecord(ss2022); err != nil {
		t.Fatalf("ss2022 validateRecord: %v", err)
	}
	ss2022OB, err := buildOutbound(ss2022)
	if err != nil {
		t.Fatalf("ss2022 buildOutbound: %v", err)
	}
	ss2022Cfg, err := singleOutboundConfig(*ss2022OB)
	if err != nil {
		t.Fatalf("the pinned core rejected the ss2022 config: %v", err)
	}
	inst, err := core.New(ss2022Cfg)
	if err != nil {
		t.Fatalf("the pinned core rejected the ss2022 key: %v", err)
	}
	_ = inst.Close()

	vmess := func(mutate func(*contract.Record)) contract.Record {
		rec := contract.Record{
			ID: "x-vmess", DedupeKey: "sha256:x-vmess",
			Protocol: contract.ProtocolVMess, Server: "127.0.0.1", Port: 443,
			Credentials:   contract.Credentials{UserID: flowTestUUID},
			VMessSecurity: "auto",
			Transport:     contract.TransportRaw, Security: contract.SecurityNone,
			Status: contract.RecordUnknown,
		}
		if mutate != nil {
			mutate(&rec)
		}
		return rec
	}
	vm := vmess(nil)
	if err := validateRecord(vm); err != nil {
		t.Fatalf("vmess validateRecord: %v", err)
	}
	vmOB, err := buildOutbound(vm)
	if err != nil {
		t.Fatalf("vmess buildOutbound: %v", err)
	}
	if vmOB.Protocol != "vmess" {
		t.Fatalf("vmess protocol=%q", vmOB.Protocol)
	}
	users, ok := vmOB.Settings.(vmessSettings)
	if !ok || users.Address != "127.0.0.1" || users.Port != 443 ||
		users.ID != flowTestUUID || users.Security != "auto" {
		t.Fatalf("vmess settings: %#v", vmOB.Settings)
	}
	if _, err := singleOutboundConfig(*vmOB); err != nil {
		t.Fatalf("the pinned core rejected the vmess outbound: %v", err)
	}
	if vmOB.Stream == nil || vmOB.Stream.Network != "tcp" || vmOB.Stream.WS != nil {
		t.Fatalf("vmess raw stream must not carry ws host settings: %#v", vmOB.Stream)
	}
	raw, err = generatedConfig("warning", []coreOutbound{*vmOB, *ssOB})
	if err != nil {
		t.Fatalf("combined generatedConfig: %v", err)
	}
	if strings.Contains(string(raw), `"alterId"`) || strings.Contains(string(raw), `"vnext"`) ||
		strings.Contains(string(raw), `"users"`) {
		t.Fatalf("vmess emitted legacy/alterId field: %s", raw)
	}
	for _, want := range []string{`"protocol": "vmess"`, `"id": "` + flowTestUUID + `"`, `"security": "auto"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("vmess missing %s: %s", want, raw)
		}
	}
	if _, err := serial.LoadJSONConfig(strings.NewReader(string(raw))); err != nil {
		t.Fatalf("the pinned core rejected the combined document: %v", err)
	}

	// VMess over ws/TLS is the other supported stream shape.
	ws := vmess(func(r *contract.Record) {
		r.Transport = contract.TransportWS
		r.Security = contract.SecurityTLS
		r.SNI = "vm.example.com"
		r.Host = "cdn.example.com"
		r.Path = "/ws"
	})
	if err := validateRecord(ws); err != nil {
		t.Fatalf("vmess ws validateRecord: %v", err)
	}
	wsOB, err := buildOutbound(ws)
	if err != nil {
		t.Fatalf("vmess ws buildOutbound: %v", err)
	}
	if wsOB.Stream == nil || wsOB.Stream.Network != "ws" || wsOB.Stream.Security != "tls" ||
		wsOB.Stream.WS == nil || wsOB.Stream.WS.Path != "/ws" {
		t.Fatalf("vmess ws stream: %#v", wsOB.Stream)
	}
	if _, err := singleOutboundConfig(*wsOB); err != nil {
		t.Fatalf("the pinned core rejected the vmess ws outbound: %v", err)
	}

	cases := []struct {
		name string
		rec  contract.Record
		kind contract.ErrorKind
	}{
		{"ss unknown method", func() contract.Record {
			r := ss
			r.ShadowsocksMethod = "rc4-md5"
			return r
		}(), contract.Unsupported},
		{"ss missing password", func() contract.Record {
			r := ss
			r.Credentials.Password = ""
			return r
		}(), contract.ImportInvalid},
		{"ss2022 short key", func() contract.Record {
			r := ss
			r.ShadowsocksMethod = "2022-blake3-aes-256-gcm"
			r.Credentials.Password = "short"
			return r
		}(), contract.ImportInvalid},
		{"ss2022 chacha multi-key", func() contract.Record {
			r := ss
			r.ShadowsocksMethod = "2022-blake3-chacha20-poly1305"
			key := base64.StdEncoding.EncodeToString(make([]byte, 32))
			r.Credentials.Password = key + ":" + key
			return r
		}(), contract.ImportInvalid},
		{"ss ws transport", func() contract.Record {
			r := ss
			r.Transport = contract.TransportWS
			return r
		}(), contract.Unsupported},
		{"ss tls security", func() contract.Record {
			r := ss
			r.Security = contract.SecurityTLS
			return r
		}(), contract.Unsupported},
		{"ss stray sni", func() contract.Record {
			r := ss
			r.SNI = "x.example.com"
			return r
		}(), contract.Unsupported},
		{"vmess cipher none", vmess(func(r *contract.Record) { r.VMessSecurity = "none" }), contract.Unsupported},
		{"vmess unknown cipher", vmess(func(r *contract.Record) { r.VMessSecurity = "aes-192-gcm" }), contract.Unsupported},
		{"vmess bad uuid", vmess(func(r *contract.Record) { r.Credentials.UserID = strings.Repeat("z", 40) }), contract.ImportInvalid},
		{"vmess xhttp", vmess(func(r *contract.Record) {
			r.Transport = contract.TransportXHTTP
			r.Path = "/x"
		}), contract.Unsupported},
		{"vmess flow", vmess(func(r *contract.Record) { r.Flow = "xtls-rprx-vision" }), contract.ImportInvalid},
		{"vmess tls options without tls", vmess(func(r *contract.Record) { r.SNI = "vm.example.com" }), contract.Unsupported},
		{"vmess host on raw", vmess(func(r *contract.Record) { r.Host = "cdn.example.com" }), contract.Unsupported},
		{"vmess reality", vmess(func(r *contract.Record) { r.Security = contract.SecurityReality }), contract.Unsupported},
	}
	for _, tc := range cases {
		err := validateRecord(tc.rec)
		if err == nil {
			t.Fatalf("%s was accepted by the engine", tc.name)
		}
		if kind := failureKindOf(t, err); kind != tc.kind {
			t.Fatalf("%s: kind = %q, want %q", tc.name, kind, tc.kind)
		}
	}
}
