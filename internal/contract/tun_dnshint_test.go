package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestTunDNSHintJSONShape(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(contract.TunDNSHint{
		Addr:      "192.0.2.1",
		Name:      "example.com",
		ExpiresAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["addr"] != "192.0.2.1" || decoded["name"] != "example.com" {
		t.Fatalf("hint JSON=%s", raw)
	}
	if _, ok := decoded["expires_at"]; !ok {
		t.Fatalf("hint JSON lacks expires_at: %s", raw)
	}
	if len(decoded) != 3 {
		t.Fatalf("hint JSON=%s, want exactly addr/name/expires_at", raw)
	}
}
