package imports

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
)

const testUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

// realityTestKey is a 32-byte base64url value; the pinned core only decodes it,
// it is not a real key.
var realityTestKey = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

func fixedNow() time.Time { return time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC) }

func newTestImporter() *Importer { return NewImporterWithClock(fixedNow) }

func testSource(kind contract.SourceKind, origin string) contract.Source {
	return contract.Source{ID: SourceIDFor(kind, origin), Kind: kind, Origin: origin, Label: "test"}
}

func TestParseVLESSTrojanSocks5(t *testing.T) {
	im := newTestImporter()
	vless := "vless://" + testUUID + "@Example.COM:443?type=xhttp&security=tls&sni=cdn.example.com&fp=chrome&flow=xtls-rprx-vision&alpn=h2,http/1.1&path=%2Fx&host=ws.example.com&mode=auto&extra=%7B%22scMaxEachPostBytes%22%3A1000%7D#Node%20A"
	recs, err := im.Import(context.Background(), testSource(contract.SourceManual, vless), []byte(vless))
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("records=%d", len(recs))
	}
	r := recs[0]
	if r.Status != contract.RecordUnknown {
		t.Fatalf("status=%s reason=%s", r.Status, r.StatusReason)
	}
	if r.Server != "example.com" || r.Port != 443 || r.Transport != contract.TransportXHTTP || r.Security != contract.SecurityTLS {
		t.Fatalf("unexpected record: %+v", r)
	}
	if r.Credentials.UserID != testUUID {
		t.Fatal("uuid not preserved")
	}
	if r.DisplayName != "Node A" {
		t.Fatalf("display=%q", r.DisplayName)
	}
	if len(r.ALPN) != 2 || r.ALPN[0] != "h2" || r.ALPN[1] != "http/1.1" {
		t.Fatalf("alpn=%v", r.ALPN)
	}
	if r.XHTTPExtra["scMaxEachPostBytes"] == nil || r.XHTTPExtra["mode"] != "auto" {
		t.Fatalf("extra=%v", r.XHTTPExtra)
	}

	trojan := "trojan://secret@example.net:8443?security=tls&sni=example.net&type=ws&path=%2Ftr#T"
	recs, err = im.Import(context.Background(), testSource(contract.SourceManual, trojan), []byte(trojan))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Protocol != contract.ProtocolTrojan || recs[0].Credentials.Password != "secret" || recs[0].Credentials.UserID != "" || recs[0].Transport != contract.TransportWS {
		t.Fatalf("trojan: %+v", recs[0])
	}

	socks := "socks5://user:p%40ss@127.0.0.1:1080#S"
	recs, err = im.Import(context.Background(), testSource(contract.SourceManual, socks), []byte(socks))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Protocol != contract.ProtocolSOCKS5 || recs[0].Credentials.UserID != "user" || recs[0].Credentials.Password != "p@ss" || recs[0].Server != "127.0.0.1" {
		t.Fatalf("socks: %+v", recs[0])
	}
}

func TestTrojanCredentialMappingAndDedupe(t *testing.T) {
	im := newTestImporter()
	linkA := "trojan://alpha@example.net:8443?security=tls&sni=example.net#T"
	linkB := "trojan://beta@example.net:8443?security=tls&sni=example.net#T"
	// File import uses the same link parser as a manual link.
	recs, err := im.Import(context.Background(), testSource(contract.SourceFile, "trojan.txt"), []byte(linkA+"\n"+linkB))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("records=%d", len(recs))
	}
	if recs[0].Protocol != contract.ProtocolTrojan || recs[0].Credentials.Password != "alpha" || recs[0].Credentials.UserID != "" {
		t.Fatalf("trojan link canonical fields: %+v", recs[0])
	}
	if recs[0].DedupeKey == recs[1].DedupeKey || recs[0].ID == recs[1].ID {
		t.Fatal("two Trojan links differing only by password must not dedupe together")
	}

	profile := `[{"configType":6,"address":"p.example.net","port":443,"id":"profilepw","streamSecurity":"tls"}]`
	recs, err = im.Import(context.Background(), testSource(contract.SourceV2rayN, "p.json"), []byte(profile))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Credentials.Password != "profilepw" || recs[0].Credentials.UserID != "" {
		t.Fatalf("v2rayN profile credentials: %+v", recs[0])
	}

	outbound := `[{"protocol":"trojan","settings":{"servers":[{"address":"o.example.net","port":443,"password":"outpw"}]},"streamSettings":{"network":"tcp","security":"tls"}}]`
	recs, err = im.Import(context.Background(), testSource(contract.SourceV2rayN, "o.json"), []byte(outbound))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Credentials.Password != "outpw" || recs[0].Credentials.UserID != "" {
		t.Fatalf("v2rayN outbound credentials: %+v", recs[0])
	}
}

func TestDedupeKeyIdentity(t *testing.T) {
	im := newTestImporter()
	a := "vless://" + testUUID + "@example.com:443?security=tls&sni=example.com#Node%20A"
	b := "vless://" + testUUID + "@EXAMPLE.com:443?security=tls&sni=example.com#Different%20Name"
	c := "vless://11111111-2222-3333-4444-555555555555@example.com:443?security=tls&sni=example.com#Node%20A"
	recs, err := im.Import(context.Background(), testSource(contract.SourceManual, "x"), []byte(a+"\n"+b+"\n"+c))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].DedupeKey != recs[1].DedupeKey || recs[0].ID != recs[1].ID {
		t.Fatalf("equivalent links differ: %s vs %s", recs[0].DedupeKey, recs[1].DedupeKey)
	}
	if recs[0].DedupeKey == recs[2].DedupeKey {
		t.Fatal("different uuid must produce a different key")
	}
	if len(recs[0].DedupeKey) != len("sha256:")+64 {
		t.Fatalf("bad key %q", recs[0].DedupeKey)
	}
}

func TestUnsupportedKindsRejectedWithReason(t *testing.T) {
	im := newTestImporter()
	payload := "tuic://example.com:443#unsupported-tuic"
	recs, err := im.Import(context.Background(), testSource(contract.SourceFile, "f"), []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("records=%d", len(recs))
	}
	if recs[0].Status != contract.RecordUnsupported || recs[0].StatusReason != ReasonUnsupportedProtocol {
		t.Fatalf("tuic: status=%s reason=%s", recs[0].Status, recs[0].StatusReason)
	}
}

// TestRealityLinkRejections pins the malformed REALITY combinations that must
// not reach the engine. The accepted shape lives in
// TestRealityLinkAcceptedWithFields (link_reasons_test.go).
func TestRealityLinkRejections(t *testing.T) {
	im := newTestImporter()
	base := "vless://" + testUUID + "@example.com:443?security=reality&fp=chrome&sni=www.example.com&pbk=" + realityTestKey + "&sid=ab12&spx=%2Fprobe"
	cases := []struct {
		name   string
		link   string
		status contract.RecordStatus
		reason string
	}{
		{"missing public key", strings.Replace(base, "&pbk="+realityTestKey, "", 1), contract.RecordInvalid, ReasonInvalidRealityKey},
		{"non-base64 public key", strings.Replace(base, "pbk="+realityTestKey, "pbk=abc", 1), contract.RecordInvalid, ReasonInvalidRealityKey},
		{"padded public key", strings.Replace(base, "pbk="+realityTestKey, "pbk="+realityTestKey+"%3D", 1), contract.RecordInvalid, ReasonInvalidRealityKey},
		{"short id not hex", strings.Replace(base, "sid=ab12", "sid=xyz", 1), contract.RecordInvalid, ReasonInvalidRealityShort},
		{"short id odd length", strings.Replace(base, "sid=ab12", "sid=abc", 1), contract.RecordInvalid, ReasonInvalidRealityShort},
		{"short id too long", strings.Replace(base, "sid=ab12", "sid=00112233445566778899", 1), contract.RecordInvalid, ReasonInvalidRealityShort},
		{"spiderX relative", strings.Replace(base, "spx=%2Fprobe", "spx=probe", 1), contract.RecordInvalid, ReasonInvalidPath},
		{"unsupported fingerprint", strings.Replace(base, "fp=chrome", "fp=unsafe", 1), contract.RecordUnsupported, ReasonUnsupportedFingerprint},
		{"unknown fingerprint", strings.Replace(base, "fp=chrome", "fp=not-a-utls-name", 1), contract.RecordInvalid, ReasonInvalidFingerprint},
		{"websocket transport", base + "&type=ws", contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"tls transport alias", base + "&type=tls", contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"certificate pin", base + "&pinSHA256=" + strings.Repeat("ab", 32), contract.RecordInvalid, ReasonInvalidPin},
		{"verify name", base + "&verifyPeerCertByName=example.com", contract.RecordInvalid, ReasonInvalidVerifyName},
		{"explicit alpn", base + "&alpn=h2", contract.RecordInvalid, ReasonRealityALPN},
		{"allow insecure", base + "&allowInsecure=1", contract.RecordUnsupported, contract.ReasonInsecureTLSRemoved},
	}
	for _, tc := range cases {
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
		if err != nil {
			t.Fatalf("%s: import: %v", tc.name, err)
		}
		if len(recs) != 1 {
			t.Fatalf("%s: records=%d", tc.name, len(recs))
		}
		if recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
			t.Fatalf("%s: status=%s reason=%s, want %s/%s",
				tc.name, recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
		}
	}
}

func TestInsecureTLSQuarantineAndPin(t *testing.T) {
	im := newTestImporter()
	insecure := "vless://" + testUUID + "@example.com:443?security=tls&allowInsecure=1#bad"
	recs, err := im.Import(context.Background(), testSource(contract.SourceManual, insecure), []byte(insecure))
	if err != nil {
		t.Fatal(err)
	}
	r := recs[0]
	if r.Status != contract.RecordUnsupported || r.StatusReason != contract.ReasonInsecureTLSRemoved || !r.InsecureTLS {
		t.Fatalf("insecure record: %+v", r)
	}

	pin := strings.Repeat("ab", 32)
	pinned := "vless://" + testUUID + "@example.com:443?security=tls&allowInsecure=1&pinSHA256=" + pin + "#pinned"
	recs, audit, err := im.ImportWithAudit(context.Background(), testSource(contract.SourceManual, pinned), []byte(pinned))
	if err != nil {
		t.Fatal(err)
	}
	r = recs[0]
	if r.Status != contract.RecordUnknown || r.PinnedPeerCertSHA256 != pin || r.InsecureTLS {
		t.Fatalf("pinned record: %+v", r)
	}
	pinnedKey := r.DedupeKey
	if len(audit.Notices) == 0 || !strings.Contains(strings.Join(audit.Notices, " "), "allow_insecure_ignored") {
		t.Fatalf("pinned record notice: %+v", audit.Notices)
	}
	verified := "vless://" + testUUID + "@example.com:443?security=tls&allowInsecure=1&verifyPeerCertByName=example.com#named"
	recs, audit, err = im.ImportWithAudit(context.Background(), testSource(contract.SourceManual, verified), []byte(verified))
	if err != nil {
		t.Fatal(err)
	}
	if r = recs[0]; r.Status != contract.RecordUnknown || r.InsecureTLS || r.VerifyPeerCertByName != "example.com" {
		t.Fatalf("verified-name record: %+v", r)
	}
	if len(audit.Notices) == 0 {
		t.Fatal("verified-name record has no ignored-insecure notice")
	}
	other := strings.Replace(pinned, pin, strings.Repeat("cd", 32), 1)
	recs2, _ := im.Import(context.Background(), testSource(contract.SourceManual, other), []byte(other))
	if recs2[0].DedupeKey == pinnedKey {
		t.Fatal("pin must be part of the identity")
	}
	bad := "vless://" + testUUID + "@example.com:443?security=tls&pinSHA256=nothex"
	recs, _ = im.Import(context.Background(), testSource(contract.SourceManual, bad), []byte(bad))
	if recs[0].Status != contract.RecordInvalid || recs[0].StatusReason != ReasonInvalidPin {
		t.Fatalf("bad pin: %+v", recs[0])
	}
}

func TestXHTTPExtraAllowList(t *testing.T) {
	im := newTestImporter()
	valid := "vless://" + testUUID + "@example.com:443?type=xhttp&security=tls&extra=%7B%22host%22%3A%22h%22%2C%22xmux%22%3A%7B%22maxConcurrency%22%3A5%7D%7D"
	recs, _ := im.Import(context.Background(), testSource(contract.SourceManual, valid), []byte(valid))
	if recs[0].Status != contract.RecordUnknown || recs[0].XHTTPExtra["host"] != "h" {
		t.Fatalf("valid extra: %+v", recs[0])
	}
	for _, extra := range []string{
		`{"downloadSettings":{"security":"tls"}}`,
		`{"h2Params":"abc"}`,
		`{"unknown":1}`,
	} {
		link := "vless://" + testUUID + "@example.com:443?type=xhttp&security=tls&extra=" + urlQueryEscape(extra)
		recs, _ := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
		if recs[0].Status != contract.RecordInvalid {
			t.Fatalf("extra %s status=%s reason=%s", extra, recs[0].Status, recs[0].StatusReason)
		}
	}
}

func urlQueryEscape(s string) string {
	return strings.NewReplacer(`{`, "%7B", `}`, "%7D", `"`, "%22", `:`, "%3A", `,`, "%2C").Replace(s)
}

func TestOversizedLinkScalarRejected(t *testing.T) {
	im := newTestImporter()
	link := "vless://" + testUUID + "@example.com:443?security=tls&sni=" + strings.Repeat("a", 9000)
	recs, err := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
	if err != nil {
		t.Fatal(err)
	}
	if recs[0].Status != contract.RecordInvalid || recs[0].StatusReason != ReasonInvalidHostHeader {
		t.Fatalf("oversized sni: %+v", recs[0])
	}
}

func TestMissingCredentialDoesNotPanic(t *testing.T) {
	im := newTestImporter()
	for _, link := range []string{
		"vless://example.com:443?security=tls",
		"trojan://example.com:443?security=tls",
	} {
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		if recs[0].Status != contract.RecordInvalid {
			t.Fatalf("%s status=%s", link, recs[0].Status)
		}
	}
}

func TestPartialInvalidPayload(t *testing.T) {
	im := newTestImporter()
	payload := "vless://" + testUUID + "@example.com:443?security=tls#ok\nnot a link\nvless://bad"
	recs, err := im.Import(context.Background(), testSource(contract.SourceFile, "f"), []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("records=%d", len(recs))
	}
	valid, invalid, _ := DescribeCounts(recs)
	if valid != 1 || invalid != 2 {
		t.Fatalf("valid=%d invalid=%d", valid, invalid)
	}
	for _, r := range recs {
		if r.DedupeKey == "" || r.ID == "" {
			t.Fatal("every record needs an identity")
		}
		if r.Status == contract.RecordInvalid && r.StatusReason == "" {
			t.Fatal("invalid record needs a reason")
		}
	}
}

func TestSubscriptionBase64(t *testing.T) {
	im := newTestImporter()
	link := "vless://" + testUUID + "@example.com:443?security=tls#b64"
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		payload := enc.EncodeToString([]byte(link))
		recs, err := im.Import(context.Background(), testSource(contract.SourceSubscription, "https://example.com/sub"), []byte(payload))
		if err != nil {
			t.Fatalf("%v: %v", enc, err)
		}
		if len(recs) != 1 || recs[0].Status != contract.RecordUnknown {
			t.Fatalf("%v: %+v", enc, recs)
		}
	}
}

func TestHTMLAndEmptyRejected(t *testing.T) {
	im := newTestImporter()
	for _, payload := range []string{"  <html>no</html>", "", "   \n"} {
		if _, err := im.Import(context.Background(), testSource(contract.SourceSubscription, "u"), []byte(payload)); err == nil {
			t.Fatalf("payload %q should fail", payload)
		}
	}
	if recs, err := im.Import(context.Background(), contract.Source{Kind: contract.SourceSubscription, AllowEmpty: true}, nil); err != nil || len(recs) != 0 {
		t.Fatalf("allow-empty: %v %v", recs, err)
	}
}

func TestOversizedPayloadRejected(t *testing.T) {
	im := newTestImporter()
	payload := make([]byte, contract.MaxSourceBytes+1)
	for i := range payload {
		payload[i] = 'a'
	}
	if _, err := im.Import(context.Background(), testSource(contract.SourceFile, "f"), payload); err == nil {
		t.Fatal("oversized payload must fail")
	}
}

func TestV2rayNJSON(t *testing.T) {
	im := newTestImporter()
	jsonPayload := `[
	  {"configType":5,"address":"one.example.com","port":443,"id":"` + testUUID + `","network":"ws","streamSecurity":"tls","sni":"one.example.com","path":"/ws","remarks":"One"},
	  {"configType":6,"address":"two.example.com","port":8443,"id":"trojanpass","streamSecurity":"tls","remarks":"Two"},
	  {"configType":4,"address":"127.0.0.1","port":1080,"id":"u","password":"p","remarks":"Socks"},
	  {"configType":1,"address":"vmess.example.com","port":443,"id":"` + testUUID + `","remarks":"VMess"}
	]`
	recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v2.json"), []byte(jsonPayload))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("records=%d", len(recs))
	}
	if recs[0].Protocol != contract.ProtocolVLESS || recs[0].Transport != contract.TransportWS || recs[0].DisplayName != "One" {
		t.Fatalf("vless profile: %+v", recs[0])
	}
	if recs[1].Protocol != contract.ProtocolTrojan || recs[1].Credentials.Password != "trojanpass" || recs[1].Credentials.UserID != "" {
		t.Fatalf("trojan profile: %+v", recs[1])
	}
	if recs[2].Protocol != contract.ProtocolSOCKS5 || recs[2].Credentials.UserID != "u" || recs[2].Credentials.Password != "p" {
		t.Fatalf("socks profile: %+v", recs[2])
	}
	if recs[3].Protocol != contract.ProtocolVMess || recs[3].Credentials.UserID != testUUID ||
		recs[3].VMessSecurity != "auto" || recs[3].Status != contract.RecordUnknown {
		t.Fatalf("vmess: %+v", recs[3])
	}
}

func deepItem() string {
	prefix := `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","x":`
	return prefix + strings.Repeat(`{"a":`, 9) + `1` + strings.Repeat(`}`, 9) + `}`
}

func TestV2rayNMaliciousFixtures(t *testing.T) {
	im := newTestImporter()
	pin := strings.Repeat("ab", 32)
	cases := []struct {
		name   string
		item   string
		status contract.RecordStatus
		reason string
	}{
		{"script", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","script":"alert(1)"}`, contract.RecordInvalid, ReasonScriptField},
		{"root routing", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","routing":{"rules":[]}}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"root dns", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","dns":{"servers":[]}}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"root api", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","api":{"tag":"x"}}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"root env", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","env":{"x":"y"}}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"root inbounds", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","inbounds":[]}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"root log", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","log":{"access":"/tmp/x"}}`, contract.RecordInvalid, ReasonRootScopeKey},
		{"local file", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSettings":{"tlsSettings":{"certificates":[{"certificateFile":"/etc/passwd"}]}}}`, contract.RecordInvalid, ReasonLocalFilePath},
		{"outbound dependency", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","proxySettings":{"tag":"other"}}`, contract.RecordInvalid, ReasonOutboundDependency},
		{"dialer proxy", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSettings":{"sockopt":{"dialerProxy":"other"}}}`, contract.RecordInvalid, ReasonOutboundDependency},
		{"unknown extra", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","network":"xhttp","streamSettings":{"security":"tls","xhttpSettings":{"downloadSettings":{"security":"tls"}}}}`, contract.RecordInvalid, ReasonUnknownExtraKey},
		{"oversized value", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","remarks":"` + strings.Repeat("x", maxJSONStringBytes+1) + `"}`, contract.RecordInvalid, ReasonValueTooLong},
		{"deep", deepItem(), contract.RecordInvalid, ReasonRecordTooDeep},
		{"insecure", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"tls","allowInsecure":"true"}`, contract.RecordUnsupported, contract.ReasonInsecureTLSRemoved},
		{"reality missing key", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"reality","publicKey":"x","shortId":"y"}`, contract.RecordInvalid, ReasonInvalidRealityKey},
		{"reality ws transport", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"reality","network":"ws","realitySettings":{"publicKey":"` + realityTestKey + `","shortId":"ab","fingerprint":"chrome"}}`, contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"reality on socks5", `{"configType":4,"address":"127.0.0.1","port":1080,"id":"u","password":"p","streamSecurity":"reality","publicKey":"` + realityTestKey + `","shortId":"ab","fingerprint":"chrome"}`, contract.RecordUnsupported, ReasonUnsupportedSecurity},
		{"mux dropped", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","mux":{"enabled":true}}`, contract.RecordUnknown, ""},
		{"pinned insecure accepted", `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"tls","allowInsecure":"true","pinnedPeerCertSha256":"` + pin + `"}`, contract.RecordUnknown, ""},
	}
	for _, tc := range cases {
		recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte("["+tc.item+"]"))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(recs) != 1 || recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
			t.Fatalf("%s: status=%s reason=%s want %s/%s", tc.name, recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
		}
	}

	// A whole application config is refused rather than read as a node set.
	appConfig := `{"routing":{"rules":[]},"inbounds":[],"outbounds":[{"protocol":"vless","settings":{"vnext":[{"address":"a.example.com","port":443,"users":[{"id":"` + testUUID + `"}]}]}}]}`
	if _, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(appConfig)); err == nil {
		t.Fatal("application configuration must be refused")
	}
}

// TestImportSanitizerDNSPoolFields pins that neither a subscription link nor a
// v2rayN node can carry the config-level dns_via_pool/dns_resolver fields into
// an imported record; link query attempts are dropped and counted.
func TestImportSanitizerDNSPoolFields(t *testing.T) {
	im := newTestImporter()
	resolver := "https://203.0.113.10/dns-query"
	banned := []string{"dns_via_pool", "dns_resolver", resolver}
	checkRecord := func(t *testing.T, label string, rec contract.Record, base contract.Record) {
		t.Helper()
		if rec.Status != base.Status || rec.DedupeKey != base.DedupeKey || rec.ID != base.ID {
			t.Fatalf("%s changed the imported record identity/status: %+v", label, rec)
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range banned {
			if strings.Contains(string(raw), want) {
				t.Fatalf("%s leaked %q into record JSON: %s", label, want, raw)
			}
		}
	}

	profile := func(extra string) string {
		return `[{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID +
			`","streamSecurity":"tls","sni":"a.example.com"` + extra + `}]`
	}
	nodeSrc := testSource(contract.SourceV2rayN, "node.json")
	baseNodes, err := im.Import(context.Background(), nodeSrc, []byte(profile("")))
	if err != nil || len(baseNodes) != 1 {
		t.Fatalf("baseline node records=%v err=%v", baseNodes, err)
	}
	smuggledNodes, err := im.Import(context.Background(), nodeSrc,
		[]byte(profile(`,"dns_via_pool":true,"dns_resolver":"`+resolver+`"`)))
	if err != nil || len(smuggledNodes) != 1 {
		t.Fatalf("smuggled node records=%v err=%v", smuggledNodes, err)
	}
	checkRecord(t, "v2rayN node", smuggledNodes[0], baseNodes[0])

	query := "vless://" + testUUID + "@a.example.com:443?security=tls&sni=a.example.com"
	subSrc := testSource(contract.SourceSubscription, "https://sub.example/list")
	baseLinks, err := im.Import(context.Background(), subSrc, []byte(query+"#node"))
	if err != nil || len(baseLinks) != 1 {
		t.Fatalf("baseline link records=%v err=%v", baseLinks, err)
	}
	smuggledLink := query + "&dns_via_pool=true&dns_resolver=https%3A%2F%2F203.0.113.10%2Fdns-query#node"
	smuggledLinks, audit, err := im.ImportWithAudit(context.Background(), subSrc, []byte(smuggledLink))
	if err != nil || len(smuggledLinks) != 1 {
		t.Fatalf("smuggled link records=%v err=%v", smuggledLinks, err)
	}
	if audit.DroppedKeys != 2 {
		t.Fatalf("subscription DNS field keys dropped=%d, want 2", audit.DroppedKeys)
	}
	checkRecord(t, "subscription link", smuggledLinks[0], baseLinks[0])
}

// TestV2rayNRealityAccepted covers the v2rayN profile shape: the reality
// handshake fields sit beside streamSecurity and the record is dialable.
func TestV2rayNRealityAccepted(t *testing.T) {
	im := newTestImporter()
	item := `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"reality","network":"tcp","sni":"www.example.com","fingerprint":"chrome","publicKey":"` + realityTestKey + `","shortId":"ab12","spiderX":"/probe"}`
	recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte("["+item+"]"))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("records=%d", len(recs))
	}
	r := recs[0]
	if r.Status != contract.RecordUnknown || r.StatusReason != "" {
		t.Fatalf("status=%s reason=%s", r.Status, r.StatusReason)
	}
	if r.Protocol != contract.ProtocolVLESS || r.Security != contract.SecurityReality ||
		r.Transport != contract.TransportRaw || r.SNI != "www.example.com" ||
		r.Fingerprint != "chrome" || r.PublicKey != realityTestKey ||
		r.ShortID != "ab12" || r.SpiderX != "/probe" {
		t.Fatalf("reality fields: %+v", r)
	}
}

// TestV2rayNNonRealityIgnoresRealityFields keeps a stray publicKey/shortId/
// spiderX on a TLS profile from changing that record's identity or fields.
func TestV2rayNNonRealityIgnoresRealityFields(t *testing.T) {
	im := newTestImporter()
	prefix := `{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","streamSecurity":"tls","sni":"www.example.com"`
	plain, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte("["+prefix+`}]`))
	if err != nil {
		t.Fatal(err)
	}
	baseline := plain[0].DedupeKey
	for name, item := range map[string]string{
		"flat":   prefix + `,"publicKey":"` + realityTestKey + `","shortId":"ab12","spiderX":"/probe"}`,
		"nested": prefix + `,"streamSettings":{"security":"tls","realitySettings":{"publicKey":"` + realityTestKey + `","shortId":"ab12","spiderX":"/probe"}}}`,
	} {
		recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte("["+item+"]"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(recs) != 1 || recs[0].Security != contract.SecurityTLS {
			t.Fatalf("%s: records=%d security=%s", name, len(recs), recs[0].Security)
		}
		if recs[0].PublicKey != "" || recs[0].ShortID != "" || recs[0].SpiderX != "" {
			t.Fatalf("%s: stray REALITY fields were projected: %+v", name, recs[0])
		}
		if recs[0].DedupeKey != baseline {
			t.Fatalf("%s: stray REALITY fields changed the dedupe key", name)
		}
	}
}

// fakeStore is an in-memory contract.Store for refresh tests. It deep-copies
// through JSON so a failed callback never leaves partial state.
type fakeStore struct {
	mu        sync.Mutex
	snapshot  contract.Snapshot
	loadErr   error
	mutateErr error
}

func newFakeStore(state contract.State) *fakeStore {
	state.SchemaVersion = contract.SchemaVersionCurrent
	return &fakeStore{snapshot: contract.Snapshot{State: state, Config: contract.Config{SchemaVersion: contract.SchemaVersionCurrent}}}
}

func (f *fakeStore) Load(context.Context) (contract.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return contract.Snapshot{}, f.loadErr
	}
	return cloneSnapshot(f.snapshot), nil
}

func (f *fakeStore) Mutate(_ context.Context, fn func(*contract.State) error) (contract.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mutateErr != nil {
		return contract.Snapshot{}, f.mutateErr
	}
	next := cloneSnapshot(f.snapshot)
	if err := fn(&next.State); err != nil {
		return contract.Snapshot{}, err
	}
	f.snapshot = next
	return cloneSnapshot(f.snapshot), nil
}

func (f *fakeStore) MutateConfig(_ context.Context, fn func(*contract.Config) error) (contract.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := cloneSnapshot(f.snapshot)
	if err := fn(&next.Config); err != nil {
		return contract.Snapshot{}, err
	}
	f.snapshot = next
	return cloneSnapshot(f.snapshot), nil
}

func (f *fakeStore) Backup(context.Context) (contract.BackupRef, error) {
	return contract.BackupRef{}, errors.New("not implemented")
}

func (f *fakeStore) Restore(context.Context, contract.BackupRef) (contract.Snapshot, error) {
	return contract.Snapshot{}, errors.New("not implemented")
}

func cloneSnapshot(s contract.Snapshot) contract.Snapshot {
	out := s
	out.State.Records = append([]contract.Record(nil), s.State.Records...)
	out.State.Health = append([]contract.ExitHealth(nil), s.State.Health...)
	out.State.Sources = append([]contract.Source(nil), s.State.Sources...)
	for i := range out.State.Records {
		out.State.Records[i].SourceIDs = append([]contract.SourceID(nil), s.State.Records[i].SourceIDs...)
		if s.State.Records[i].XHTTPExtra != nil {
			out.State.Records[i].XHTTPExtra = map[string]any{}
			for k, v := range s.State.Records[i].XHTTPExtra {
				out.State.Records[i].XHTTPExtra[k] = v
			}
		}
	}
	return out
}

type staticFetcher struct {
	body []byte
	err  error
}

func (f staticFetcher) FetchSource(context.Context, contract.Source) ([]byte, error) {
	return f.body, f.err
}

func TestRefreshMissingNamedSourceIsNotFound(t *testing.T) {
	known := contract.Source{ID: SourceIDFor(contract.SourceManual, "known"), Kind: contract.SourceManual, Origin: "known"}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{known}})
	r := NewRefresher(store, staticFetcher{})

	missing := contract.SourceID("s-missing")
	res, err := r.Refresh(context.Background(), []contract.SourceID{missing}, false)
	if err == nil {
		t.Fatal("missing source refresh reported success")
	}
	if !errors.Is(err, ErrSourceNotFound) {
		t.Fatalf("missing source error = %v, want ErrSourceNotFound", err)
	}
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.NotFound {
		t.Fatalf("missing source kind = %v, want not_found", err)
	}
	if len(res.Sources) != 1 || res.Sources[0].ID != missing || res.Sources[0].OK {
		t.Fatalf("missing source row = %#v", res.Sources)
	}
}

func TestRefreshDuplicateAcrossSources(t *testing.T) {
	link := "vless://" + testUUID + "@example.com:443?security=tls#n"
	srcA := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://a.example/sub"), Kind: contract.SourceSubscription, Origin: "https://a.example/sub", Order: 0}
	srcB := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://b.example/sub"), Kind: contract.SourceSubscription, Origin: "https://b.example/sub", Order: 1}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{srcA, srcB}})
	r := NewRefresher(store, staticFetcher{body: []byte(link)})
	if _, err := r.Refresh(context.Background(), []contract.SourceID{srcA.ID, srcB.ID}, false); err != nil {
		t.Fatal(err)
	}
	snap, _ := store.Load(context.Background())
	if len(snap.State.Records) != 1 {
		t.Fatalf("records=%d", len(snap.State.Records))
	}
	if len(snap.State.Records[0].SourceIDs) != 2 {
		t.Fatalf("sources=%v", snap.State.Records[0].SourceIDs)
	}
}

func TestRefreshFailurePreservesLastGood(t *testing.T) {
	link := "vless://" + testUUID + "@example.com:443?security=tls#n"
	src := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://a.example/sub"), Kind: contract.SourceSubscription, Origin: "https://a.example/sub", Order: 0}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{src}})
	r := NewRefresher(store, staticFetcher{body: []byte(link)})
	if _, err := r.Refresh(context.Background(), []contract.SourceID{src.ID}, false); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Load(context.Background())

	r.Fetcher = staticFetcher{err: sourceFailure("subscription returned HTTP 503", nil)}
	res, err := r.Refresh(context.Background(), []contract.SourceID{src.ID}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.KeptLastGood || len(res.Sources) != 1 || res.Sources[0].OK {
		t.Fatalf("result=%+v", res)
	}
	after, _ := store.Load(context.Background())
	if len(after.State.Records) != len(before.State.Records) || after.State.Records[0].ID != before.State.Records[0].ID {
		t.Fatal("failed refresh destroyed the previous pool")
	}
	if after.State.Sources[0].LastError == "" {
		t.Fatal("last error not recorded")
	}
	if strings.Contains(after.State.Sources[0].LastError, "https://") {
		t.Fatalf("source URL leaked into error: %q", after.State.Sources[0].LastError)
	}
}

func TestRefreshReplacesOnlyItsSource(t *testing.T) {
	link1 := "vless://" + testUUID + "@one.example.com:443?security=tls#1"
	link2 := "vless://11111111-2222-3333-4444-555555555555@two.example.com:443?security=tls#2"
	srcA := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://a.example/sub"), Kind: contract.SourceSubscription, Origin: "https://a.example/sub", Order: 0}
	srcB := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://b.example/sub"), Kind: contract.SourceSubscription, Origin: "https://b.example/sub", Order: 1}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{srcA, srcB}})
	r := NewRefresher(store, staticFetcher{body: []byte(link1)})
	if _, err := r.Refresh(context.Background(), []contract.SourceID{srcA.ID}, false); err != nil {
		t.Fatal(err)
	}
	r.Fetcher = staticFetcher{body: []byte(link2)}
	if _, err := r.Refresh(context.Background(), []contract.SourceID{srcB.ID}, false); err != nil {
		t.Fatal(err)
	}
	snap, _ := store.Load(context.Background())
	if len(snap.State.Records) != 2 {
		t.Fatalf("records=%d", len(snap.State.Records))
	}
	byID := map[contract.RecordID]contract.Record{}
	for _, rec := range snap.State.Records {
		byID[rec.ID] = rec
	}
	for _, rec := range snap.State.Records {
		if len(rec.SourceIDs) != 1 {
			t.Fatalf("record %s sources=%v", rec.ID, rec.SourceIDs)
		}
	}
	// Refreshing A with an empty allowed payload must not remove B.
	r.Fetcher = staticFetcher{body: nil}
	if _, err := r.Refresh(context.Background(), []contract.SourceID{srcA.ID}, true); err != nil {
		t.Fatal(err)
	}
	snap, _ = store.Load(context.Background())
	if len(snap.State.Records) != 1 || snap.State.Records[0].ID == "" {
		t.Fatalf("records after empty refresh=%+v", snap.State.Records)
	}
	if snap.State.Records[0].SourceIDs[0] != srcB.ID {
		t.Fatalf("B record lost: %v", snap.State.Records[0].SourceIDs)
	}
}

func TestRefreshZeroValidWithoutAllowEmptyIsError(t *testing.T) {
	src := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://a.example/sub"), Kind: contract.SourceSubscription, Origin: "https://a.example/sub"}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{src}})
	r := NewRefresher(store, staticFetcher{body: []byte("vless://bad")})
	res, err := r.Refresh(context.Background(), []contract.SourceID{src.ID}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !res.KeptLastGood || res.Sources[0].OK {
		t.Fatalf("result=%+v", res)
	}
	snap, _ := store.Load(context.Background())
	if len(snap.State.Records) != 0 {
		t.Fatal("invalid-only payload must not replace the pool")
	}
}

func TestSourceIDShapeAndSecrecy(t *testing.T) {
	origin := "https://user:token@example.com/sub?token=secret"
	id := SourceIDFor(contract.SourceSubscription, origin)
	if len(id) != 14 || !strings.HasPrefix(string(id), "s-") {
		t.Fatalf("source id=%q", id)
	}
	if strings.Contains(string(id), "token") || strings.Contains(string(id), "example.com") {
		t.Fatal("source id leaks the origin")
	}
	if id != SourceIDFor(contract.SourceSubscription, "https://user:token@EXAMPLE.com:443/sub?token=secret") {
		t.Fatal("canonical origin must fold host case and default port")
	}
}

func TestFetchLimits(t *testing.T) {
	ctx := context.Background()
	src := contract.Source{Kind: contract.SourceSubscription}

	html := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>blocked</html>")
	}))
	defer html.Close()
	src.Origin = html.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err == nil {
		t.Fatal("HTML must fail")
	}

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer empty.Close()
	src.Origin = empty.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err == nil {
		t.Fatal("empty must fail")
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "server error", http.StatusServiceUnavailable)
	}))
	defer bad.Close()
	src.Origin = bad.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("non-2xx: %v", err)
	}

	// Three redirects succeed; a fourth is refused.
	var chain = func(n int) http.Handler {
		mux := http.NewServeMux()
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			step := strings.TrimPrefix(r.URL.Path, "/")
			if step == "" {
				http.Redirect(w, r, "/1", http.StatusFound)
				return
			}
			var i int
			fmt.Sscanf(step, "%d", &i)
			if i < n {
				http.Redirect(w, r, fmt.Sprintf("/%d", i+1), http.StatusFound)
				return
			}
			fmt.Fprint(w, "vless://ok")
		})
		return mux
	}
	three := httptest.NewServer(chain(3))
	defer three.Close()
	src.Origin = three.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err != nil {
		t.Fatalf("three redirects should succeed: %v", err)
	}
	four := httptest.NewServer(chain(4))
	defer four.Close()
	src.Origin = four.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err == nil {
		t.Fatal("four redirects must fail")
	}

	// Proxy environment variables must not be used.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "vless://ok") }))
	defer plain.Close()
	src.Origin = plain.URL
	if _, err := NewFetcher().FetchSource(ctx, src); err != nil {
		t.Fatalf("environment proxy was used: %v", err)
	}
}

func TestOversizedFetchRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := strings.Repeat("a", 64<<10)
		for i := 0; i < 65; i++ { // just over 4 MiB
			fmt.Fprint(w, chunk)
		}
	}))
	defer server.Close()
	src := contract.Source{Kind: contract.SourceSubscription, Origin: server.URL}
	if _, err := NewFetcher().FetchSource(context.Background(), src); err == nil {
		t.Fatal("oversized body must fail")
	}
}

func TestRedirectDropsCredentialsAndRejectsScheme(t *testing.T) {
	var mu sync.Mutex
	var authAtTarget, cookieAtTarget string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authAtTarget = r.Header.Get("Authorization")
		cookieAtTarget = r.Header.Get("Cookie")
		mu.Unlock()
		fmt.Fprint(w, "vless://ok")
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "sub", Value: "secret", Path: "/"})
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()

	// Put Basic credentials in the source URL; they must not reach the target.
	srcURL := strings.Replace(source.URL, "http://", "http://user:pass@", 1)
	src := contract.Source{Kind: contract.SourceSubscription, Origin: srcURL}
	if _, err := NewFetcher().FetchSource(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if authAtTarget != "" {
		t.Fatalf("Authorization leaked across redirect: %q", authAtTarget)
	}
	if cookieAtTarget != "" {
		t.Fatalf("Cookie leaked across redirect: %q", cookieAtTarget)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "ftp://example.com/file")
		w.WriteHeader(http.StatusFound)
	}))
	defer bad.Close()
	src.Origin = bad.URL
	if _, err := NewFetcher().FetchSource(context.Background(), src); err == nil {
		t.Fatal("redirect to ftp must fail")
	}
}

func TestAddSourceBuildCheckRunsBeforeCommit(t *testing.T) {
	link := "vless://" + testUUID + "@example.com:443?security=tls#n"
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted})
	r := NewRefresher(store, staticFetcher{})
	r.BuildCheck = func(contract.Record) (string, error) {
		return "engine_record_rejected", nil
	}
	if _, err := r.AddLink(context.Background(), link); err == nil {
		t.Fatal("a source whose only record is unbuildable must fail before the commit")
	}
	after, _ := store.Load(context.Background())
	if len(after.State.Records) != 0 || len(after.State.Sources) != 0 {
		t.Fatalf("unbuildable import persisted state: records=%d sources=%d", len(after.State.Records), len(after.State.Sources))
	}
}

func TestAddSourceBuildCheckErrorAbortsBeforeCommit(t *testing.T) {
	link := "vless://" + testUUID + "@example.com:443?security=tls#n"
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted})
	r := NewRefresher(store, staticFetcher{})
	r.BuildCheck = func(contract.Record) (string, error) {
		return "", errors.New("checker failed")
	}
	if _, err := r.AddLink(context.Background(), link); err == nil {
		t.Fatal("a failing build check must abort the import")
	}
	after, _ := store.Load(context.Background())
	if len(after.State.Records) != 0 || len(after.State.Sources) != 0 {
		t.Fatalf("failed check persisted state: records=%d sources=%d", len(after.State.Records), len(after.State.Sources))
	}
}

func TestRefreshMutateFailureLeavesLastGood(t *testing.T) {
	link := "vless://" + testUUID + "@example.com:443?security=tls#n"
	src := contract.Source{ID: SourceIDFor(contract.SourceSubscription, "https://a.example/sub"), Kind: contract.SourceSubscription, Origin: "https://a.example/sub"}
	store := newFakeStore(contract.State{Mode: contract.ModeTargeted, Sources: []contract.Source{src}})
	r := NewRefresher(store, staticFetcher{body: []byte(link)})
	if _, err := r.Refresh(context.Background(), []contract.SourceID{src.ID}, false); err != nil {
		t.Fatal(err)
	}
	before, _ := store.Load(context.Background())
	store.mutateErr = errors.New("disk full")
	if _, err := r.Refresh(context.Background(), []contract.SourceID{src.ID}, false); err == nil {
		t.Fatal("mutate failure must be returned")
	}
	after, _ := store.Load(context.Background())
	if len(after.State.Records) != len(before.State.Records) || after.State.Records[0].ID != before.State.Records[0].ID {
		t.Fatal("failed mutation changed the pool")
	}
}

func TestV2rayNHTTPIsUnsupported(t *testing.T) {
	im := newTestImporter()
	for _, payload := range []string{
		`[{"configType":10,"address":"http.example.com","port":8080,"id":"u","password":"p"}]`,
		`[{"protocol":"http","address":"http.example.com","port":8080,"id":"u","password":"p"}]`,
	} {
		recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		if recs[0].Protocol != contract.ProtocolHTTP || recs[0].Status != contract.RecordUnsupported || recs[0].StatusReason != ReasonHTTPExitUnverified {
			t.Fatalf("http record: %+v", recs[0])
		}
	}
}

func TestAuditCountsDroppedMuxAndQuery(t *testing.T) {
	im := newTestImporter()
	link := "vless://" + testUUID + "@example.com:443?security=tls&unknownParam=1"
	_, audit, err := im.ImportWithAudit(context.Background(), testSource(contract.SourceManual, link), []byte(link))
	if err != nil {
		t.Fatal(err)
	}
	if audit.DroppedKeys != 1 {
		t.Fatalf("dropped=%d", audit.DroppedKeys)
	}
	payload := `[{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","mux":{"enabled":true}}]`
	records, audit, err := im.ImportWithAudit(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(payload))
	if err != nil || len(records) != 1 {
		t.Fatalf("records=%v err=%v", records, err)
	}
	if audit.DroppedKeys != 1 {
		t.Fatalf("mux dropped=%d", audit.DroppedKeys)
	}
}

func TestFetcherUsesInjectedDialer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "vless://ok")
	}))
	defer server.Close()
	called := 0
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		called++
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}
	src := contract.Source{Kind: contract.SourceSubscription, Origin: server.URL}
	if _, err := NewFetcherWithDialer(dial).FetchSource(context.Background(), src); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if called == 0 {
		t.Fatal("the injected dialer was not used")
	}
}

// TestShadowsocksLinkForms pins the three accepted SS share-link shapes and the
// typed method/password projection (D58). The pinned core, not this test, is
// the authority for the method list; the negatives below pin our rejection.
func TestShadowsocksLinkForms(t *testing.T) {
	im := newTestImporter()
	sip002User := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:sip002-pw"))
	legacy := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:legacy-pw@legacy.example.com:8388"))
	ss2022Key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	cases := []struct {
		name    string
		link    string
		method  string
		pw      string
		server  string
		display string
	}{
		{
			"SIP002 base64 userinfo",
			"ss://" + sip002User + "@ss.example.com:8388#SS%20one",
			"aes-128-gcm", "sip002-pw", "ss.example.com", "SS one",
		},
		{
			"SS2022 plain userinfo",
			"ss://2022-blake3-aes-256-gcm:" + ss2022Key + "@ss2022.example.com:8388#SS2022",
			"2022-blake3-aes-256-gcm", ss2022Key, "ss2022.example.com", "SS2022",
		},
		{
			"legacy fully base64",
			"ss://" + legacy + "#Legacy%20SS",
			"aes-256-gcm", "legacy-pw", "legacy.example.com", "Legacy SS",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(recs) != 1 {
				t.Fatalf("records=%d", len(recs))
			}
			r := recs[0]
			if r.Status != contract.RecordUnknown || r.StatusReason != "" {
				t.Fatalf("status=%s reason=%s", r.Status, r.StatusReason)
			}
			if r.Protocol != contract.ProtocolShadowsocks || r.ShadowsocksMethod != tc.method ||
				r.Credentials.Password != tc.pw || r.Server != tc.server ||
				r.Transport != contract.TransportRaw || r.Security != contract.SecurityNone ||
				r.DisplayName != tc.display {
				t.Fatalf("record: %+v", r)
			}
		})
	}

	// Aliases accepted by the pinned builder map to one canonical method so
	// alias links do not create duplicate records.
	alias := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aead_chacha20_poly1305:alias-pw")) + "@alias.example.com:8388"
	recs, err := im.Import(context.Background(), testSource(contract.SourceManual, alias), []byte(alias))
	if err != nil || len(recs) != 1 {
		t.Fatalf("alias import: %v %d", err, len(recs))
	}
	if recs[0].ShadowsocksMethod != "chacha20-poly1305" {
		t.Fatalf("alias method=%q, want chacha20-poly1305", recs[0].ShadowsocksMethod)
	}
}

func TestShadowsocksLinkRejections(t *testing.T) {
	im := newTestImporter()
	method := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pw"))
	cases := []struct {
		name   string
		link   string
		status contract.RecordStatus
		reason string
	}{
		{"unknown method", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("rc4-md5:pw")) + "@ss.example.com:8388", contract.RecordUnsupported, ReasonShadowsocksMethod},
		{"ss2022 short key", "ss://2022-blake3-aes-256-gcm:short@ss.example.com:8388", contract.RecordInvalid, ReasonShadowsocksKey},
		{"ss2022 chacha multi-key", "ss://2022-blake3-chacha20-poly1305:" + base64.StdEncoding.EncodeToString(make([]byte, 32)) + ":" + base64.StdEncoding.EncodeToString(make([]byte, 32)) + "@ss.example.com:8388", contract.RecordInvalid, ReasonShadowsocksKey},
		{"plugin", "ss://" + method + "@ss.example.com:8388?plugin=obfs-local%3Bobfs%3Dhttp", contract.RecordUnsupported, ReasonShadowsocksPlugin},
		{"plugin empty", "ss://" + method + "@ss.example.com:8388?plugin=", contract.RecordUnsupported, ReasonShadowsocksPlugin},
		{"plugin raw semicolon", "ss://" + method + "@ss.example.com:8388?plugin=obfs-local;obfs=http", contract.RecordUnsupported, ReasonShadowsocksPlugin},
		{"plugin encoded key", "ss://" + method + "@ss.example.com:8388?%70lugin=obfs-local;obfs=http", contract.RecordUnsupported, ReasonShadowsocksPlugin},
		{"tls query parameter", "ss://" + method + "@ss.example.com:8388?sni=x.example.com&allowInsecure=1", contract.RecordUnsupported, ReasonShadowsocksSetting},
		{"malformed base64", "ss://not-base64!!", contract.RecordInvalid, ReasonInvalidJSON},
		{"missing password", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:")) + "@ss.example.com:8388", contract.RecordInvalid, ReasonNoCredential},
		{"missing password plain", "ss://aes-128-gcm:@ss.example.com:8388", contract.RecordInvalid, ReasonNoCredential},
		{"missing port", "ss://" + method + "@ss.example.com", contract.RecordInvalid, ReasonInvalidPort},
		{"missing server", "ss://" + method + "@:8388", contract.RecordInvalid, ReasonInvalidServer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(recs) != 1 || recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
				t.Fatalf("status=%s reason=%s, want %s/%s", recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
			}
			if recs[0].Protocol != contract.ProtocolShadowsocks {
				t.Fatalf("protocol=%q, want shadowsocks on an early rejection", recs[0].Protocol)
			}
		})
	}
}

// vmessJSONLink builds the v2rayN-style base64 JSON link used by the table.
func vmessJSONLink(t *testing.T, raw string) string {
	t.Helper()
	return "vmess://" + base64.RawStdEncoding.EncodeToString([]byte(raw))
}

func TestVMessLinkForms(t *testing.T) {
	im := newTestImporter()
	ws := `{"v":"2","ps":"VM ws","add":"vm.example.com","port":"443","id":"` + testUUID + `","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example.com","path":"/ws","tls":"tls","sni":"vm.example.com","alpn":"h2"}`
	plain := `{"add":"vm2.example.com","port":8443,"id":"` + testUUID + `"}`
	rawHost := `{"v":"2","ps":"VM raw host","add":"vm3.example.com","port":"443","id":"` + testUUID + `","aid":"0","scy":"auto","net":"tcp","type":"none","host":"cdn.example.com","tls":"tls","sni":"vm3.example.com"}`
	cases := []struct {
		name      string
		link      string
		transport contract.Transport
		security  contract.Security
		host      string
		path      string
		sni       string
		display   string
	}{
		{"ws tls", vmessJSONLink(t, ws), contract.TransportWS, contract.SecurityTLS, "cdn.example.com", "/ws", "vm.example.com", "VM ws"},
		{"minimal defaults", vmessJSONLink(t, plain), contract.TransportRaw, contract.SecurityNone, "", "", "", ""},
		{"raw host ignored", vmessJSONLink(t, rawHost), contract.TransportRaw, contract.SecurityTLS, "", "", "vm3.example.com", "VM raw host"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(recs) != 1 {
				t.Fatalf("records=%d", len(recs))
			}
			r := recs[0]
			if r.Status != contract.RecordUnknown || r.StatusReason != "" {
				t.Fatalf("status=%s reason=%s", r.Status, r.StatusReason)
			}
			if r.Protocol != contract.ProtocolVMess || r.Credentials.UserID != testUUID ||
				r.VMessSecurity != "auto" || r.Transport != tc.transport ||
				r.Security != tc.security || r.Host != tc.host || r.Path != tc.path ||
				r.SNI != tc.sni || r.DisplayName != tc.display {
				t.Fatalf("record: %+v", r)
			}
		})
	}

	// The URL-safe (unpadded) base64 spelling accepted by real exporters must
	// produce the same record identity as the standard padded form.
	linkStd := vmessJSONLink(t, plain)
	linkURL := "vmess://" + base64.RawURLEncoding.EncodeToString([]byte(plain))
	std, err := im.Import(context.Background(), testSource(contract.SourceManual, linkStd), []byte(linkStd))
	if err != nil {
		t.Fatal(err)
	}
	urlSafe, err := im.Import(context.Background(), testSource(contract.SourceManual, linkURL), []byte(linkURL))
	if err != nil {
		t.Fatal(err)
	}
	if len(std) != 1 || len(urlSafe) != 1 || std[0].DedupeKey != urlSafe[0].DedupeKey {
		t.Fatalf("base64 spellings differ: %v vs %v", std, urlSafe)
	}

	// An inert host must not fork the identity: the same raw node without it
	// is the same record, while the ws host above stays identity-bearing.
	withHost := vmessJSONLink(t, rawHost)
	withoutHost := vmessJSONLink(t, strings.Replace(rawHost, `"host":"cdn.example.com",`, "", 1))
	if withHost == withoutHost {
		t.Fatal("test payload no longer differs; the identity check would be vacuous")
	}
	withRecs, err := im.Import(context.Background(), testSource(contract.SourceManual, withHost), []byte(withHost))
	if err != nil {
		t.Fatal(err)
	}
	withoutRecs, err := im.Import(context.Background(), testSource(contract.SourceManual, withoutHost), []byte(withoutHost))
	if err != nil {
		t.Fatal(err)
	}
	if withRecs[0].Host != "" || withRecs[0].DedupeKey != withoutRecs[0].DedupeKey ||
		withRecs[0].ID != withoutRecs[0].ID {
		t.Fatalf("raw host changed identity: %+v vs %+v", withRecs[0], withoutRecs[0])
	}
}

func TestVMessLinkRejections(t *testing.T) {
	im := newTestImporter()
	cases := []struct {
		name   string
		link   string
		status contract.RecordStatus
		reason string
	}{
		{"alterId nonzero", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","aid":1,"scy":"auto"}`), contract.RecordUnsupported, ReasonVMessAlterID},
		{"alterId malformed", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","aid":"abc","scy":"auto"}`), contract.RecordUnsupported, ReasonVMessAlterID},
		{"security none", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","aid":0,"scy":"none"}`), contract.RecordUnsupported, ReasonVMessSecurity},
		{"security zero", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","scy":"zero"}`), contract.RecordUnsupported, ReasonVMessSecurity},
		{"security unknown", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","scy":"aes-192-gcm"}`), contract.RecordUnsupported, ReasonVMessSecurity},
		{"malformed base64", "vmess://not-base64!!", contract.RecordInvalid, ReasonInvalidJSON},
		{"missing id", vmessJSONLink(t, `{"add":"vm.example.com","port":443}`), contract.RecordInvalid, ReasonInvalidCredential},
		{"missing port", vmessJSONLink(t, `{"add":"vm.example.com","id":"`+testUUID+`"}`), contract.RecordInvalid, ReasonInvalidPort},
		{"missing address", vmessJSONLink(t, `{"port":443,"id":"`+testUUID+`"}`), contract.RecordInvalid, ReasonInvalidServer},
		{"header obfuscation", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","type":"http"}`), contract.RecordUnsupported, ReasonVMessHeader},
		{"raw path", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","net":"tcp","type":"none","path":"/x"}`), contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"grpc host", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","net":"grpc","path":"svc","host":"cdn.example.com","tls":"tls"}`), contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"xhttp transport", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","net":"xhttp"}`), contract.RecordUnsupported, ReasonUnsupportedTransport},
		{"reality", vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","tls":"reality"}`), contract.RecordUnsupported, ReasonUnsupportedSecurity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(recs) != 1 || recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
				t.Fatalf("status=%s reason=%s, want %s/%s", recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
			}
		})
	}
}

func TestV2rayNShadowsocksAndVMess(t *testing.T) {
	im := newTestImporter()
	ss2022Key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	payload := `[
	  {"configType":3,"address":"ss.example.com","port":8388,"id":"ss-pw","security":"aes-128-gcm","remarks":"SS profile"},
	  {"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID + `","alterId":0,"security":"auto","network":"ws","streamSecurity":"tls","sni":"vm.example.com","path":"/ws","requestHost":"cdn.example.com","remarks":"VMess profile"},
	  {"protocol":"shadowsocks","settings":{"servers":[{"address":"ss2.example.com","port":8388,"method":"2022-blake3-aes-256-gcm","password":"` + ss2022Key + `"}]}},
	  {"protocol":"vmess","settings":{"vnext":[{"address":"vm2.example.com","port":443,"users":[{"id":"` + testUUID + `","security":"auto"}]}]},"streamSettings":{"network":"tcp","security":"tls","tlsSettings":{"serverName":"vm2.example.com"}}}
	]`
	recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v2.json"), []byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 {
		t.Fatalf("records=%d", len(recs))
	}
	ss := recs[0]
	if ss.Protocol != contract.ProtocolShadowsocks || ss.ShadowsocksMethod != "aes-128-gcm" ||
		ss.Credentials.Password != "ss-pw" || ss.Status != contract.RecordUnknown || ss.DisplayName != "SS profile" {
		t.Fatalf("SS profile: %+v", ss)
	}
	vm := recs[1]
	if vm.Protocol != contract.ProtocolVMess || vm.Credentials.UserID != testUUID ||
		vm.VMessSecurity != "auto" || vm.Transport != contract.TransportWS ||
		vm.Security != contract.SecurityTLS || vm.SNI != "vm.example.com" ||
		vm.Host != "cdn.example.com" || vm.Path != "/ws" || vm.Status != contract.RecordUnknown {
		t.Fatalf("VMess profile: %+v", vm)
	}
	ssOut := recs[2]
	if ssOut.Protocol != contract.ProtocolShadowsocks || ssOut.ShadowsocksMethod != "2022-blake3-aes-256-gcm" ||
		ssOut.Credentials.Password != ss2022Key || ssOut.Status != contract.RecordUnknown {
		t.Fatalf("SS outbound: %+v", ssOut)
	}
	vmOut := recs[3]
	if vmOut.Protocol != contract.ProtocolVMess || vmOut.Credentials.UserID != testUUID ||
		vmOut.VMessSecurity != "auto" || vmOut.Security != contract.SecurityTLS ||
		vmOut.SNI != "vm2.example.com" || vmOut.Status != contract.RecordUnknown {
		t.Fatalf("VMess outbound: %+v", vmOut)
	}

	// The same rules apply to profile/outbound shapes, not only share links.
	rejections := []struct {
		name   string
		item   string
		status contract.RecordStatus
		reason string
	}{
		{"profile alterId", `{"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID + `","alterId":1}`, contract.RecordUnsupported, ReasonVMessAlterID},
		{"profile security none", `{"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID + `","security":"none"}`, contract.RecordUnsupported, ReasonVMessSecurity},
		{"profile header", `{"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID + `","alterId":0,"security":"auto","network":"tcp","headerType":"http","streamSecurity":"tls","requestHost":"cdn.example.com"}`, contract.RecordUnsupported, ReasonVMessHeader},
		{"profile nested header", `{"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID + `","alterId":0,"security":"auto","network":"tcp","headerType":"none","streamSettings":{"tcpSettings":{"header":{"type":"http"}}},"requestHost":"cdn.example.com"}`, contract.RecordUnsupported, ReasonVMessHeader},
		{"outbound nested header", `{"protocol":"vmess","settings":{"vnext":[{"address":"vm.example.com","port":443,"users":[{"id":"` + testUUID + `","security":"auto"}]}]},"streamSettings":{"network":"tcp","tcpSettings":{"header":{"type":"http"}}}}`, contract.RecordUnsupported, ReasonVMessHeader},
		{"profile plugin", `{"configType":3,"address":"ss.example.com","port":8388,"id":"pw","security":"aes-128-gcm","plugin":"v2ray-plugin"}`, contract.RecordUnsupported, ReasonShadowsocksPlugin},
		{"profile ss host", `{"configType":3,"address":"ss.example.com","port":8388,"id":"pw","security":"aes-128-gcm","requestHost":"cdn.example.com"}`, contract.RecordUnsupported, ReasonShadowsocksSetting},
		{"outbound method", `{"protocol":"shadowsocks","settings":{"servers":[{"address":"ss.example.com","port":8388,"method":"rc4-md5","password":"pw"}]}}`, contract.RecordUnsupported, ReasonShadowsocksMethod},
		{"outbound ss2022 key", `{"protocol":"shadowsocks","settings":{"servers":[{"address":"ss.example.com","port":8388,"method":"2022-blake3-aes-256-gcm","password":"short"}]}}`, contract.RecordInvalid, ReasonShadowsocksKey},
		{"outbound alterId", `{"protocol":"vmess","settings":{"vnext":[{"address":"vm.example.com","port":443,"users":[{"id":"` + testUUID + `","security":"auto","alterId":1}]}]}}`, contract.RecordUnsupported, ReasonVMessAlterID},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte("["+tc.item+"]"))
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if len(recs) != 1 || recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
				t.Fatalf("status=%s reason=%s, want %s/%s", recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
			}
		})
	}

	// The nested header gate is VMess-only: a VLESS profile keeps its prior
	// behavior so the exception does not leak into other protocols.
	vlessProfile := `{"configType":5,"address":"v.example.com","port":443,"id":"` + testUUID + `","network":"tcp","streamSettings":{"tcpSettings":{"header":{"type":"http"}}},"requestHost":"cdn.example.com"}`
	recs, err = im.Import(context.Background(), testSource(contract.SourceV2rayN, "vless.json"), []byte(vlessProfile))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Status != contract.RecordUnknown || recs[0].Host != "cdn.example.com" {
		t.Fatalf("VLESS nested header changed: %+v", recs[0])
	}
}

// A v2rayN profile with the default tcp header may carry requestHost just like
// the vmess:// form; with header type `none` the pinned core never reads it, so
// the same narrow exception applies (D58 amendment 2026-12-02).
func TestV2rayNVMessRawHostIsInert(t *testing.T) {
	im := newTestImporter()
	profile := `{"configType":1,"address":"vm.example.com","port":443,"id":"` + testUUID +
		`","alterId":0,"security":"auto","network":"tcp","headerType":"none","streamSettings":{"tcpSettings":{"header":{"type":"none"}}},"streamSecurity":"tls","sni":"vm.example.com","requestHost":"cdn.example.com","remarks":"VM raw host"}`
	recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "raw-host.json"), []byte(profile))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("records=%d", len(recs))
	}
	r := recs[0]
	if r.Status != contract.RecordUnknown || r.StatusReason != "" ||
		r.Protocol != contract.ProtocolVMess || r.Transport != contract.TransportRaw ||
		r.Security != contract.SecurityTLS || r.Host != "" || r.Path != "" ||
		r.SNI != "vm.example.com" || r.DisplayName != "VM raw host" {
		t.Fatalf("record: %+v", r)
	}
}

// TestVMessLinkTrustFields keeps the D18 pin/name surface for VMess TLS links:
// a link that asks to skip verification but carries a pin keeps verification
// on, and two links differing only by pin do not dedupe together.
func TestVMessLinkTrustFields(t *testing.T) {
	im := newTestImporter()
	pin := strings.Repeat("ab", 32)
	otherPin := strings.Repeat("cd", 32)
	linkFor := func(pinValue string) string {
		raw := `{"add":"vm.example.com","port":443,"id":"` + testUUID + `","tls":"tls","sni":"vm.example.com","scy":"auto","pinSHA256":"` + pinValue + `","verifyPeerCertByName":"vm.example.com","allowInsecure":true}`
		return vmessJSONLink(t, raw)
	}
	link := linkFor(pin)
	recs, audit, err := im.ImportWithAudit(context.Background(), testSource(contract.SourceManual, link), []byte(link))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("records=%d", len(recs))
	}
	r := recs[0]
	if r.Status != contract.RecordUnknown || r.PinnedPeerCertSHA256 != pin ||
		r.VerifyPeerCertByName != "vm.example.com" || r.InsecureTLS {
		t.Fatalf("VMess pin record: %+v", r)
	}
	if !strings.Contains(strings.Join(audit.Notices, " "), "allow_insecure_ignored") {
		t.Fatalf("notice = %v, want allow_insecure_ignored", audit.Notices)
	}

	other, err := im.Import(context.Background(), testSource(contract.SourceManual, linkFor(otherPin)), []byte(linkFor(otherPin)))
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 1 || other[0].DedupeKey == r.DedupeKey {
		t.Fatal("a different VMess certificate pin must change the dedupe key")
	}

	badLink := vmessJSONLink(t, `{"add":"vm.example.com","port":443,"id":"`+testUUID+`","tls":"tls","pinSHA256":"nothex"}`)
	bad, err := im.Import(context.Background(), testSource(contract.SourceManual, badLink), []byte(badLink))
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 || bad[0].Status != contract.RecordInvalid || bad[0].StatusReason != ReasonInvalidPin {
		t.Fatalf("bad pin: %+v", bad)
	}
}

// TestTLSFingerprintUsesTheSharedUTLSPolicy pins TLS to the same uTLS table as
// REALITY: the two non-uTLS presets are unsupported, unknown names are invalid,
// and a whitespace/mixed-case value is normalized before storage.
func TestTLSFingerprintUsesTheSharedUTLSPolicy(t *testing.T) {
	im := newTestImporter()
	base := "vless://" + testUUID + "@example.com:443?security=tls&fp=chrome&sni=www.example.com"
	cases := []struct {
		name        string
		link        string
		status      contract.RecordStatus
		reason      string
		fingerprint string
	}{
		{"chrome", base, contract.RecordUnknown, "", "chrome"},
		{"unsafe", strings.Replace(base, "fp=chrome", "fp=unsafe", 1), contract.RecordUnsupported, ReasonUnsupportedFingerprint, "unsafe"},
		{"hello golang", strings.Replace(base, "fp=chrome", "fp=hellogolang", 1), contract.RecordUnsupported, ReasonUnsupportedFingerprint, "hellogolang"},
		{"unknown", strings.Replace(base, "fp=chrome", "fp=not-a-utls-name", 1), contract.RecordInvalid, ReasonInvalidFingerprint, "not-a-utls-name"},
		{"normalized", strings.Replace(base, "fp=chrome", "fp=%20Chrome%20", 1), contract.RecordUnknown, "", "chrome"},
	}
	for _, tc := range cases {
		recs, err := im.Import(context.Background(), testSource(contract.SourceManual, tc.link), []byte(tc.link))
		if err != nil {
			t.Fatalf("%s: import: %v", tc.name, err)
		}
		if len(recs) != 1 {
			t.Fatalf("%s: records=%d", tc.name, len(recs))
		}
		if recs[0].Status != tc.status || recs[0].StatusReason != tc.reason {
			t.Fatalf("%s: status=%s reason=%s, want %s/%s", tc.name, recs[0].Status, recs[0].StatusReason, tc.status, tc.reason)
		}
		if recs[0].Fingerprint != tc.fingerprint {
			t.Fatalf("%s: fingerprint=%q, want %q", tc.name, recs[0].Fingerprint, tc.fingerprint)
		}
	}
}

// TestV2rayNProfileDoesNotCarrySSMethodOnOtherProtocols pins the field scope:
// a stray `method` on a VLESS profile must not appear on the SS-typed field.
func TestV2rayNProfileDoesNotCarrySSMethodOnOtherProtocols(t *testing.T) {
	im := newTestImporter()
	item := `[{"configType":5,"address":"a.example.com","port":443,"id":"` + testUUID + `","method":"aes-128-gcm","streamSecurity":"tls"}]`
	recs, err := im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(item))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].ShadowsocksMethod != "" || recs[0].VMessSecurity != "" {
		t.Fatalf("vless profile leaked SS/VMess field: %+v", recs)
	}
}
