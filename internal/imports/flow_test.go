package imports

import (
	"context"
	"net/url"
	"testing"

	"routelatch/internal/contract"
)

// TestVLESSFlowAllowList pins the exact VLESS flow allow-list across the three
// importer entry points: a share link, a v2rayN profile and a raw node record.
// Only plain Vision and its UDP/443 variant are accepted; every other non-empty
// value stays an invalid_flow rejection (docs/contracts.md §11.5).
func TestVLESSFlowAllowList(t *testing.T) {
	im := newTestImporter()
	accepted := []string{"", "xtls-rprx-vision", "xtls-rprx-vision-udp443"}
	rejected := []string{
		"xtls-rprx-vision-udp4430",
		"xtls-rprx-vision-udp443-extra",
		"XTLS-RPRX-VISION-UDP443",
		"xtls-rprx-direct",
		"xtls-rprx-vision-extra",
	}

	rawNode := func(flow string) (contract.RecordStatus, string) {
		return validateNode(node{
			protocol:  contract.ProtocolVLESS,
			server:    "example.com",
			port:      443,
			creds:     contract.Credentials{UserID: testUUID},
			transport: contract.TransportTLS,
			security:  contract.SecurityTLS,
			flow:      flow,
		}, nil)
	}

	for _, flow := range accepted {
		name := flow
		if name == "" {
			name = "empty"
		}
		t.Run("accept/"+name, func(t *testing.T) {
			link := "vless://" + testUUID + "@example.com:443?security=tls&flow=" + url.QueryEscape(flow)
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
			if err != nil || len(recs) != 1 {
				t.Fatalf("link import: records=%d err=%v", len(recs), err)
			}
			if recs[0].Status != contract.RecordUnknown || recs[0].Flow != flow {
				t.Fatalf("link: status=%s reason=%s flow=%q", recs[0].Status, recs[0].StatusReason, recs[0].Flow)
			}

			payload := `[{"configType":5,"address":"example.com","port":443,"id":"` + testUUID +
				`","streamSecurity":"tls","flow":"` + flow + `"}]`
			recs, err = im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(payload))
			if err != nil || len(recs) != 1 {
				t.Fatalf("v2rayN import: records=%d err=%v", len(recs), err)
			}
			if recs[0].Status != contract.RecordUnknown || recs[0].Flow != flow {
				t.Fatalf("v2rayN: status=%s reason=%s flow=%q", recs[0].Status, recs[0].StatusReason, recs[0].Flow)
			}

			if status, reason := rawNode(flow); status != contract.RecordUnknown || reason != "" {
				t.Fatalf("raw node: status=%s reason=%s", status, reason)
			}
		})
	}

	for _, flow := range rejected {
		t.Run("reject/"+flow, func(t *testing.T) {
			link := "vless://" + testUUID + "@example.com:443?security=tls&flow=" + url.QueryEscape(flow)
			recs, err := im.Import(context.Background(), testSource(contract.SourceManual, link), []byte(link))
			if err != nil || len(recs) != 1 {
				t.Fatalf("link import: records=%d err=%v", len(recs), err)
			}
			if recs[0].Status != contract.RecordInvalid || recs[0].StatusReason != ReasonInvalidFlow {
				t.Fatalf("link: status=%s reason=%s", recs[0].Status, recs[0].StatusReason)
			}

			payload := `[{"configType":5,"address":"example.com","port":443,"id":"` + testUUID +
				`","streamSecurity":"tls","flow":"` + flow + `"}]`
			recs, err = im.Import(context.Background(), testSource(contract.SourceV2rayN, "v.json"), []byte(payload))
			if err != nil || len(recs) != 1 {
				t.Fatalf("v2rayN import: records=%d err=%v", len(recs), err)
			}
			if recs[0].Status != contract.RecordInvalid || recs[0].StatusReason != ReasonInvalidFlow {
				t.Fatalf("v2rayN: status=%s reason=%s", recs[0].Status, recs[0].StatusReason)
			}

			if status, reason := rawNode(flow); status != contract.RecordInvalid || reason != ReasonInvalidFlow {
				t.Fatalf("raw node: status=%s reason=%s", status, reason)
			}
		})
	}
}
