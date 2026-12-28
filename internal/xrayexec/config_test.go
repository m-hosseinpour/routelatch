package xrayexec

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	vlessOutbound  = `{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","encryption":"none"},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"a.example.com"}}}`
	trojanOutbound = `{"protocol":"trojan","tag":"rl-x2","settings":{"address":"b.example.com","port":8443,"password":"secret"},"streamSettings":{"network":"grpc","grpcSettings":{"serviceName":"svc"},"security":"tls","tlsSettings":{"serverName":"b.example.com"}}}`
)

func testExit(id, tag, outbound string) Exit {
	return Exit{ID: id, Tag: tag, Outbound: json.RawMessage(outbound)}
}

func fixedGenerator(ports []uint16, tokens []string) (portAllocator, tokenSource) {
	pi, ti := 0, 0
	nextPort := func() (uint16, error) {
		port := ports[pi]
		pi++
		return port, nil
	}
	nextToken := func() (string, error) {
		token := tokens[ti]
		ti++
		return token, nil
	}
	return nextPort, nextToken
}

func assertDocumentEquals(t *testing.T, raw []byte, want string) {
	t.Helper()
	var got, expected any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode generated config: %v", err)
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		t.Fatalf("decode expected config: %v", err)
	}
	if !reflect.DeepEqual(got, expected) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(expected, "", "  ")
		t.Fatalf("config mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestGenerateGolden(t *testing.T) {
	exits := []Exit{
		testExit("x1", "rl-x1", vlessOutbound),
		testExit("x2", "rl-x2", trojanOutbound),
	}
	nextPort, nextToken := fixedGenerator([]uint16{41001, 41002}, []string{"user-1", "pass-1", "user-2", "pass-2"})
	gen, err := generate(exits, GenerateOptions{}, nextPort, nextToken)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	const want = `{
	  "log": {"logLevel": "warning", "error": "none", "access": "none"},
	  "inbounds": [
	    {"tag": "rl-in-rl-x1", "listen": "127.0.0.1", "port": 41001, "protocol": "socks",
	     "settings": {"auth": "password", "accounts": [{"user": "user-1", "pass": "pass-1"}], "udp": true}},
	    {"tag": "rl-in-rl-x2", "listen": "127.0.0.1", "port": 41002, "protocol": "socks",
	     "settings": {"auth": "password", "accounts": [{"user": "user-2", "pass": "pass-2"}], "udp": true}}
	  ],
	  "outbounds": [
	    {"protocol": "blackhole", "tag": "rl-blocked"},
	    {"protocol": "vless", "tag": "rl-x1", "settings": {"address": "a.example.com", "port": 443, "id": "11111111-1111-1111-1111-111111111111", "encryption": "none"},
	     "streamSettings": {"network": "tcp", "security": "tls", "tlsSettings": {"serverName": "a.example.com"}}},
	    {"protocol": "trojan", "tag": "rl-x2", "settings": {"address": "b.example.com", "port": 8443, "password": "secret"},
	     "streamSettings": {"network": "grpc", "grpcSettings": {"serviceName": "svc"}, "security": "tls", "tlsSettings": {"serverName": "b.example.com"}}}
	  ],
	  "routing": {
	    "domainStrategy": "AsIs",
	    "rules": [
	      {"type": "field", "inboundTag": ["rl-in-rl-x1"], "outboundTag": "rl-x1"},
	      {"type": "field", "inboundTag": ["rl-in-rl-x2"], "outboundTag": "rl-x2"},
	      {"type": "field", "network": "tcp,udp", "outboundTag": "rl-blocked"}
	    ]
	  }
	}`
	assertDocumentEquals(t, gen.Raw, want)

	if len(gen.Handoffs) != 2 {
		t.Fatalf("handoffs=%d", len(gen.Handoffs))
	}
	if got := gen.Handoffs["rl-x1"]; got.Address != "127.0.0.1:41001" || got.Username != "user-1" || got.Password != "pass-1" {
		t.Fatalf("handoff=%+v", got)
	}
}

func TestGenerateGoldenBypassMerge(t *testing.T) {
	withStream := `{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","encryption":"none"},"streamSettings":{"network":"ws","security":"tls","tlsSettings":{"serverName":"a.example.com"},"wsSettings":{"host":"a.example.com","path":"/ws"},"sockopt":{"mark":7,"tcpFastOpen":true}}}`
	withoutStream := `{"protocol":"trojan","tag":"rl-x2","settings":{"address":"b.example.com","port":8443,"password":"secret"}}`
	exits := []Exit{
		testExit("x1", "rl-x1", withStream),
		testExit("x2", "rl-x2", withoutStream),
	}
	nextPort, nextToken := fixedGenerator([]uint16{41003, 41004}, []string{"user-1", "pass-1", "user-2", "pass-2"})
	gen, err := generate(exits, GenerateOptions{LogLevel: "debug", BypassInterface: "eth0"}, nextPort, nextToken)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	const want = `{
	  "log": {"logLevel": "debug", "error": "none", "access": "none"},
	  "inbounds": [
	    {"tag": "rl-in-rl-x1", "listen": "127.0.0.1", "port": 41003, "protocol": "socks",
	     "settings": {"auth": "password", "accounts": [{"user": "user-1", "pass": "pass-1"}], "udp": true}},
	    {"tag": "rl-in-rl-x2", "listen": "127.0.0.1", "port": 41004, "protocol": "socks",
	     "settings": {"auth": "password", "accounts": [{"user": "user-2", "pass": "pass-2"}], "udp": true}}
	  ],
	  "outbounds": [
	    {"protocol": "blackhole", "tag": "rl-blocked"},
	    {"protocol": "vless", "tag": "rl-x1", "settings": {"address": "a.example.com", "port": 443, "id": "11111111-1111-1111-1111-111111111111", "encryption": "none"},
	     "streamSettings": {"network": "ws", "security": "tls", "tlsSettings": {"serverName": "a.example.com"},
	                        "wsSettings": {"host": "a.example.com", "path": "/ws"},
	                        "sockopt": {"mark": 7, "tcpFastOpen": true, "interface": "eth0"}}},
	    {"protocol": "trojan", "tag": "rl-x2", "settings": {"address": "b.example.com", "port": 8443, "password": "secret"},
	     "streamSettings": {"sockopt": {"interface": "eth0"}}}
	  ],
	  "routing": {
	    "domainStrategy": "AsIs",
	    "rules": [
	      {"type": "field", "inboundTag": ["rl-in-rl-x1"], "outboundTag": "rl-x1"},
	      {"type": "field", "inboundTag": ["rl-in-rl-x2"], "outboundTag": "rl-x2"},
	      {"type": "field", "network": "tcp,udp", "outboundTag": "rl-blocked"}
	    ]
	  }
	}`
	assertDocumentEquals(t, gen.Raw, want)
}

func TestGenerateFreshEndpointsAndCredentials(t *testing.T) {
	exits := []Exit{testExit("x1", "rl-x1", vlessOutbound), testExit("x2", "rl-x2", trojanOutbound)}
	first, err := Generate(exits, GenerateOptions{})
	if err != nil {
		t.Fatalf("first generate: %v", err)
	}
	second, err := Generate(exits, GenerateOptions{})
	if err != nil {
		t.Fatalf("second generate: %v", err)
	}
	addresses := map[string]bool{}
	for tag, handoff := range first.Handoffs {
		if !strings.HasPrefix(handoff.Address, "127.0.0.1:") {
			t.Fatalf("%s is not loopback: %s", tag, handoff.Address)
		}
		if addresses[handoff.Address] {
			t.Fatalf("duplicate loopback endpoint %s", handoff.Address)
		}
		addresses[handoff.Address] = true
		if len(handoff.Username) != 32 || len(handoff.Password) != 32 {
			t.Fatalf("%s credentials are not 16 random bytes", tag)
		}
		if handoff == second.Handoffs[tag] {
			t.Fatalf("%s reused a handoff across generations", tag)
		}
	}
}

func TestGenerateRejectsBadExits(t *testing.T) {
	cases := []struct {
		name  string
		exits []Exit
		opts  GenerateOptions
	}{
		{"duplicate tag", []Exit{testExit("x1", "rl-x1", vlessOutbound), testExit("x2", "rl-x1", `{"protocol":"trojan","tag":"rl-x1","settings":{}}`)}, GenerateOptions{}},
		{"duplicate id", []Exit{testExit("x1", "rl-x1", vlessOutbound), testExit("x1", "rl-x2", `{"protocol":"trojan","tag":"rl-x2","settings":{}}`)}, GenerateOptions{}},
		{"empty id", []Exit{testExit("", "rl-x1", vlessOutbound)}, GenerateOptions{}},
		{"control character in id", []Exit{testExit("x1\n", "rl-x1", vlessOutbound)}, GenerateOptions{}},
		{"blocked tag", []Exit{testExit("x1", BlockedTag, vlessOutbound)}, GenerateOptions{}},
		{"inbound prefix tag", []Exit{testExit("x1", inboundTagPrefix+"x", vlessOutbound)}, GenerateOptions{}},
		{"empty outbound", []Exit{testExit("x1", "rl-x1", ``)}, GenerateOptions{}},
		{"array outbound", []Exit{testExit("x1", "rl-x1", `[]`)}, GenerateOptions{}},
		{"null outbound", []Exit{testExit("x1", "rl-x1", `null`)}, GenerateOptions{}},
		{"string outbound", []Exit{testExit("x1", "rl-x1", `"xray"`)}, GenerateOptions{}},
		{"syntax error", []Exit{testExit("x1", "rl-x1", `{`)}, GenerateOptions{}},
		{"missing outbound tag", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless"}`)}, GenerateOptions{}},
		{"non-string outbound tag", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless","tag":5}`)}, GenerateOptions{}},
		{"mismatched outbound tag", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless","tag":"rl-other"}`)}, GenerateOptions{}},
		{"missing protocol", []Exit{testExit("x1", "rl-x1", `{"tag":"rl-x1"}`)}, GenerateOptions{}},
		{"trailing data", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless","tag":"rl-x1"} {}`)}, GenerateOptions{}},
		{"bad bypass interface", []Exit{testExit("x1", "rl-x1", vlessOutbound)}, GenerateOptions{BypassInterface: "eth 0"}},
		{"non-object streamSettings", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless","tag":"rl-x1","streamSettings":[]}`)}, GenerateOptions{BypassInterface: "eth0"}},
		{"non-object sockopt", []Exit{testExit("x1", "rl-x1", `{"protocol":"vless","tag":"rl-x1","streamSettings":{"sockopt":"all"}}`)}, GenerateOptions{BypassInterface: "eth0"}},
	}
	for _, tc := range cases {
		if _, err := Generate(tc.exits, tc.opts); err == nil {
			t.Fatalf("%s was accepted", tc.name)
		}
	}
	if _, err := Generate(nil, GenerateOptions{}); err == nil {
		t.Fatal("an empty exit list was accepted")
	}
}

func TestGenerateAcceptsValidBypassInterfaces(t *testing.T) {
	for _, name := range []string{"eth0", "enp0s3", "br-lan", "wl.1", "wg0"} {
		if _, err := Generate([]Exit{testExit("x1", "rl-x1", vlessOutbound)}, GenerateOptions{BypassInterface: name}); err != nil {
			t.Fatalf("valid interface %q was rejected: %v", name, err)
		}
	}
}

func TestGenerateRejectsUntrustedOutboundShapes(t *testing.T) {
	cases := []struct {
		name     string
		outbound string
	}{
		{"freedom protocol", `{"protocol":"freedom","tag":"rl-x1","settings":{}}`},
		{"blackhole protocol", `{"protocol":"blackhole","tag":"rl-x1","settings":{}}`},
		{"dns protocol", `{"protocol":"dns","tag":"rl-x1","settings":{}}`},
		{"loopback protocol", `{"protocol":"loopback","tag":"rl-x1","settings":{}}`},
		{"socks protocol", `{"protocol":"socks","tag":"rl-x1","settings":{}}`},
		{"mux key", `{"protocol":"vless","tag":"rl-x1","settings":{},"mux":{"enabled":true}}`},
		{"sendThrough key", `{"protocol":"vless","tag":"rl-x1","settings":{},"sendThrough":"0.0.0.0"}`},
		{"proxySettings key", `{"protocol":"vless","tag":"rl-x1","settings":{},"proxySettings":{"tag":"x"}}`},
		{"freedom key", `{"protocol":"vless","tag":"rl-x1","settings":{},"freedom":{}}`},
		{"dns key", `{"protocol":"vless","tag":"rl-x1","settings":{},"dns":{}}`},
		{"unknown top-level key", `{"protocol":"vless","tag":"rl-x1","settings":{},"policy":{}}`},
		{"unknown streamSettings key", `{"protocol":"vless","tag":"rl-x1","settings":{},"streamSettings":{"transport":"ws"}}`},
		{"dialerProxy in sockopt", `{"protocol":"vless","tag":"rl-x1","settings":{},"streamSettings":{"sockopt":{"dialerProxy":"x"}}}`},
		{"unknown sockopt key", `{"protocol":"vless","tag":"rl-x1","settings":{},"streamSettings":{"sockopt":{"acceptProxyProtocol":true}}}`},
		{"forbidden key inside settings", `{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","sendThrough":"x"}}`},
		{"legacy nested vnext", `{"protocol":"vless","tag":"rl-x1","settings":{"vnext":[]}}`},
		{"legacy nested servers", `{"protocol":"trojan","tag":"rl-x1","settings":{"servers":[]}}`},
		{"non-object settings", `{"protocol":"vless","tag":"rl-x1","settings":[]}`},
		{"non-object streamSettings", `{"protocol":"vless","tag":"rl-x1","settings":{},"streamSettings":[]}`},
		{"non-object sockopt", `{"protocol":"vless","tag":"rl-x1","settings":{},"streamSettings":{"sockopt":"all"}}`},
	}
	for _, tc := range cases {
		if _, err := Generate([]Exit{testExit("x1", "rl-x1", tc.outbound)}, GenerateOptions{}); err == nil {
			t.Fatalf("%s was accepted", tc.name)
		}
	}
}

func TestGenerateAcceptsAllowedProtocolsAndNullSections(t *testing.T) {
	outbounds := []string{
		`{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","encryption":"none"},"streamSettings":null}`,
		`{"protocol":"vmess","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","security":"auto"}}`,
		`{"protocol":"trojan","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"password":"secret"}}`,
		`{"protocol":"shadowsocks","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"method":"aes-128-gcm","password":"secret"}}`,
		`{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","encryption":"none"},"streamSettings":{"sockopt":null}}`,
		`{"protocol":"vless","tag":"rl-x1","settings":{"address":"a.example.com","port":443,"id":"11111111-1111-1111-1111-111111111111","encryption":"none"},"streamSettings":{"network":"tcp","sockopt":{"tcpFastOpen":true,"mark":7}}}`,
	}
	for _, outbound := range outbounds {
		if _, err := Generate([]Exit{testExit("x1", "rl-x1", outbound)}, GenerateOptions{}); err != nil {
			t.Fatalf("%s was rejected: %v", outbound, err)
		}
		if _, err := Generate([]Exit{testExit("x1", "rl-x1", outbound)}, GenerateOptions{BypassInterface: "eth0"}); err != nil {
			t.Fatalf("%s with bypass was rejected: %v", outbound, err)
		}
	}
}

func TestGenerateRejectsUnsafeTags(t *testing.T) {
	tags := []string{
		"rl x1",
		"rl\tx1",
		"rl\x00x1",
		`rl"x1`,
		"rl'x1",
		"rl`x1",
		"rl\u202ex1",
		"rl\u200bx1",
		"rl\u00a0x1",
	}
	for _, tag := range tags {
		outbound, err := json.Marshal(map[string]any{
			"protocol": "vless",
			"tag":      tag,
			"settings": map[string]any{},
		})
		if err != nil {
			t.Fatalf("marshal outbound: %v", err)
		}
		if _, err := Generate([]Exit{testExit("x1", tag, string(outbound))}, GenerateOptions{}); err == nil {
			t.Fatalf("tag %q was accepted", tag)
		}
	}
}
