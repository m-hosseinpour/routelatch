package imports

import (
	"context"
	"encoding/base64"
	"testing"

	"routelatch/internal/contract"
)

// TestLinkReasonsForNeverDialableSchemes pins the importer's reasons, which the
// pool view reuses when it derives a legacy unknown record (docs/contracts.md
// §5.3–5.4).
func TestLinkReasonsForNeverDialableSchemes(t *testing.T) {
	im := newTestImporter()
	cases := []struct {
		name     string
		link     string
		protocol contract.Protocol
		reason   string
	}{
		{"http exit", "http://exit.example.com:8080/#legacy-http", contract.ProtocolHTTP, contract.ReasonHTTPExitNotVerified},
		{"https exit", "https://exit.example.com/#legacy-https", contract.ProtocolHTTP, contract.ReasonHTTPExitNotVerified},
		{"unknown scheme", "tuic://example.com:443#legacy-tuic", contract.Protocol("tuic"), contract.ReasonProtocolUnsupported},
	}
	for _, tc := range cases {
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
		if err != nil {
			t.Fatalf("%s: import: %v", tc.name, err)
		}
		if len(recs) != 1 {
			t.Fatalf("%s: records=%d", tc.name, len(recs))
		}
		rec := recs[0]
		if rec.Status != contract.RecordUnsupported || rec.StatusReason != tc.reason || rec.Protocol != tc.protocol {
			t.Fatalf("%s: got status=%s reason=%s protocol=%s, want unsupported/%s/%s",
				tc.name, rec.Status, rec.StatusReason, rec.Protocol, tc.reason, tc.protocol)
		}
	}
	// Pin the wire-visible literals; the importer and view share these constants.
	if contract.ReasonProtocolUnsupported != "protocol_unsupported" ||
		contract.ReasonHTTPExitNotVerified != "http_exit_not_verified" {
		t.Fatal("wire-visible reason literals changed")
	}
}

// TestRealityLinkAcceptedWithFields is the acceptance side of the former
// "reality_not_verified" rejection: the fields needed to build a REALITY
// outbound are projected exactly, and distinct REALITY handshakes keep distinct
// dedupe keys.
func TestRealityLinkAcceptedWithFields(t *testing.T) {
	im := newTestImporter()
	link := func(pbk, sid, spx string) string {
		u := "vless://" + testUUID + "@example.com:443?security=reality&fp=chrome&sni=www.example.com&pbk=" + pbk
		if sid != "" {
			u += "&sid=" + sid
		}
		if spx != "" {
			u += "&spx=" + spx
		}
		return u
	}
	importOne := func(raw string) contract.Record {
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, raw), []byte(raw))
		if err != nil {
			t.Fatalf("import: %v", err)
		}
		if len(recs) != 1 {
			t.Fatalf("records=%d", len(recs))
		}
		return recs[0]
	}

	base := importOne(link(realityTestKey, "ab12", "%2Fprobe"))
	if base.Status != contract.RecordUnknown || base.StatusReason != "" {
		t.Fatalf("status=%s reason=%s", base.Status, base.StatusReason)
	}
	if base.Protocol != contract.ProtocolVLESS || base.Security != contract.SecurityReality ||
		base.Transport != contract.TransportRaw || base.SNI != "www.example.com" ||
		base.Fingerprint != "chrome" || base.PublicKey != realityTestKey ||
		base.ShortID != "ab12" || base.SpiderX != "/probe" {
		t.Fatalf("reality fields: %+v", base)
	}

	// An empty shortId and spiderX are valid; the core applies its own "/"
	// default to spiderX.
	sparse := importOne(link(realityTestKey, "", ""))
	if sparse.Status != contract.RecordUnknown || sparse.ShortID != "" || sparse.SpiderX != "" {
		t.Fatalf("sparse reality: status=%s shortId=%q spiderX=%q", sparse.Status, sparse.ShortID, sparse.SpiderX)
	}
	// The core defaults an omitted spiderX to "/", so both shapes are the same
	// handshake and must share one identity.
	if withSlash := importOne(link(realityTestKey, "", "%2F")); withSlash.DedupeKey != sparse.DedupeKey {
		t.Fatal("an omitted spiderX must hash like the core's / default")
	}

	for name, other := range map[string]contract.Record{
		"public key": importOne(link(base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")), "ab12", "%2Fprobe")),
		"short id":   importOne(link(realityTestKey, "cd34", "%2Fprobe")),
		"spiderX":    importOne(link(realityTestKey, "ab12", "%2Fother")),
	} {
		if other.DedupeKey == base.DedupeKey {
			t.Fatalf("a different REALITY %s must change the dedupe key", name)
		}
	}
}

// TestShadowsocksVMessReasons pins the new wire-visible reason literals and the
// protocol-scoped identity inputs. Existing non-SS/VMess keys must not change.
func TestShadowsocksVMessReasons(t *testing.T) {
	if contract.ReasonVMessAlterIDUnsupported != "vmess_alter_id_unsupported" ||
		contract.ReasonVMessSecurityUnsupported != "vmess_security_unsupported" ||
		contract.ReasonShadowsocksMethodUnsupported != "shadowsocks_method_unsupported" ||
		contract.ReasonShadowsocksPluginUnsupported != "shadowsocks_plugin_unsupported" {
		t.Fatal("wire-visible reason literals changed")
	}

	im := newTestImporter()
	ssLink := func(method, password string) string {
		userinfo := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + password))
		return "ss://" + userinfo + "@ss.example.com:8388#SS"
	}
	vmessLink := func(cipher string) string {
		raw := `{"add":"vm.example.com","port":443,"id":"` + testUUID + `","aid":0,"scy":"` + cipher + `"}`
		return "vmess://" + base64.RawStdEncoding.EncodeToString([]byte(raw))
	}
	importOne := func(link string) contract.Record {
		t.Helper()
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
		if err != nil {
			t.Fatalf("import: %v", err)
		}
		if len(recs) != 1 {
			t.Fatalf("records=%d", len(recs))
		}
		return recs[0]
	}

	ssBase := importOne(ssLink("aes-128-gcm", "pw"))
	if ssBase.Status != contract.RecordUnknown || ssBase.ShadowsocksMethod != "aes-128-gcm" {
		t.Fatalf("ss base: %+v", ssBase)
	}
	if other := importOne(ssLink("aes-256-gcm", "pw")); other.DedupeKey == ssBase.DedupeKey {
		t.Fatal("a different SS method must change the dedupe key")
	}
	if other := importOne(ssLink("aes-128-gcm", "pw2")); other.DedupeKey == ssBase.DedupeKey {
		t.Fatal("a different SS password must change the dedupe key")
	}
	if same := importOne(ssLink("aead_aes_128_gcm", "pw")); same.DedupeKey != ssBase.DedupeKey {
		t.Fatal("an SS method alias with the same cipher must hash like the canonical method")
	}

	vmBase := importOne(vmessLink("auto"))
	if vmBase.Status != contract.RecordUnknown || vmBase.VMessSecurity != "auto" {
		t.Fatalf("vmess base: %+v", vmBase)
	}
	if other := importOne(vmessLink("aes-128-gcm")); other.DedupeKey == vmBase.DedupeKey {
		t.Fatal("a different VMess cipher must change the dedupe key")
	}

	// The new fields are protocol-scoped: a VLESS record with stray SS/VMess
	// fields must keep exactly its previous key.
	plain := contract.Record{
		Protocol: contract.ProtocolVLESS, Server: "example.com", Port: 443,
		Credentials: contract.Credentials{UserID: testUUID},
		Transport:   contract.TransportTLS, Security: contract.SecurityTLS,
	}
	stray := plain
	stray.ShadowsocksMethod = "aes-128-gcm"
	stray.VMessSecurity = "aes-128-gcm"
	if DedupeKey(plain) != DedupeKey(stray) {
		t.Fatal("SS/VMess fields changed a non-SS/VMess dedupe key")
	}
}
