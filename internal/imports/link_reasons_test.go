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
		{"unknown scheme", "vmess://eyJhZGQiOiJleGFtcGxlLmNvbSJ9#legacy-vmess", contract.Protocol("vmess"), contract.ReasonProtocolUnsupported},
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
