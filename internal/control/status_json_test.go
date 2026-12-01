package control

import (
	"encoding/json"
	"testing"

	"routelatch/internal/contract"
)

// TestStatusDataMenuHeaderKeys pins the JSON keys the terminal menu header
// reads. The menu decodes the envelope into a map, so a tag rename here would
// silently drop a header token while the menu tests stayed green.
func TestStatusDataMenuHeaderKeys(t *testing.T) {
	data := StatusData{
		Mode:          contract.ModeTargeted,
		Ready:         true,
		ListenersOpen: false,
		Pool: poolStatusData{
			Usable: 2, Total: 5,
			Alert: poolAlertData{Active: true},
		},
		Connections: connectionsData{Open: 3},
		Tun:         &contract.TunStatus{State: contract.TunOn},
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["mode"] != "targeted" || body["ready"] != true || body["listeners_open"] != false {
		t.Fatalf("top-level header keys = %v", body)
	}
	pool, _ := body["pool"].(map[string]any)
	if pool["usable"] != float64(2) || pool["total"] != float64(5) {
		t.Fatalf("pool keys = %v", pool)
	}
	alert, _ := pool["alert"].(map[string]any)
	if alert["active"] != true {
		t.Fatalf("pool.alert keys = %v", alert)
	}
	connections, _ := body["connections"].(map[string]any)
	if connections["open"] != float64(3) {
		t.Fatalf("connections keys = %v", connections)
	}
	tun, _ := body["tun"].(map[string]any)
	if tun["state"] != "on" {
		t.Fatalf("tun keys = %v", tun)
	}
}
