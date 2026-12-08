package acceptance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeA21State seeds one usable but unproven socks5 exit in targeted mode, no
// probe target and an approved canary destination. The service then starts with
// usable>0/healthy==0, which is the D70 light-alert condition.
func writeA21State(t *testing.T, dir string, port uint16, canary string) {
	t.Helper()
	const srcID = "s-a21c0ffee001"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	doc := map[string]any{
		"schema_version": 1,
		"policy_version": 1,
		"mode":           "targeted",
		"rules": []any{
			map[string]any{
				"id": "r-a21canary", "kind": "domain", "host": canary,
				"origin": "user", "added_at": now,
			},
		},
		"sources": []any{
			map[string]any{
				"id": srcID, "kind": "manual", "label": "a21", "order": 0,
				"added_at": now, "record_count": 1,
			},
		},
		"records": []any{
			map[string]any{
				"id":           "x-a21-usable",
				"dedupe_key":   "sha256:" + strings.Repeat("0", 32) + "a21usable",
				"source_ids":   []any{srcID},
				"display_name": "a21-usable",
				"protocol":     "socks5",
				"server":       "127.0.0.1",
				"port":         port,
				"credentials":  map[string]any{},
				"transport":    "raw",
				"security":     "none",
				"status":       "unknown",
				"order":        0,
				"added_at":     now,
			},
		},
		"health":     []any{},
		"desktop":    map[string]any{},
		"updated_at": now,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("marshal A21 state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatalf("write A21 state: %v", err)
	}
}

func statusPool(t *testing.T, svc *service) map[string]any {
	t.Helper()
	pool, _ := svc.mustOK("status").mapData(t)["pool"].(map[string]any)
	if pool == nil {
		t.Fatal("status carried no pool object")
	}
	return pool
}

// TestA21NoHealthyAlertAndConfirmation is the focused acceptance cell for
// R27/D70: a real service process starts with a usable exit but no proven
// connectivity, publishes the light alert with additive counters and no false
// retry, and the non-interactive CLI switch to all-proxy only prints the fixed
// notice. It also keeps the approved canary destination out of those new
// surfaces (D21).
func TestA21NoHealthyAlertAndConfirmation(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "a21")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	endpoint := newLegacyDialCounter(t)
	canary := "rl-a21-canary-" + randomHex(t, 8) + ".invalid"
	writeA21State(t, dir, endpoint.port(), canary)

	svc := startService(t, env, dir, serviceConfig{})
	t.Cleanup(func() { _ = svc.stop() })

	// The startup guardian arms the alert before the first regular tick; poll
	// briefly so the status read cannot win that startup race.
	var pool map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pool = statusPool(t, svc)
		if alert, _ := pool["alert"].(map[string]any); alert["active"] == true {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	alert, _ := pool["alert"].(map[string]any)
	if alert["active"] != true {
		t.Fatalf("pool alert never became active: %+v", pool)
	}
	if num(pool["usable"]) != 1 || num(pool["healthy"]) != 0 ||
		num(pool["usable_count"]) != 1 || num(pool["healthy_count"]) != 0 {
		r.fail("A21", "status counters = usable %v healthy %v usable_count %v healthy_count %v, want 1/0/1/0",
			pool["usable"], pool["healthy"], pool["usable_count"], pool["healthy_count"])
	} else {
		r.pass("A21", "startup with usable=1 healthy=0 publishes the additive counts without a proven exit")
	}
	if str(alert["reason"]) != "no_healthy_exit" || alert["retrying"] != false {
		r.fail("A21", "alert = %+v, want reason no_healthy_exit with retrying=false without a target", alert)
	} else {
		r.pass("A21", "the light alert names no_healthy_exit and does not promise a retry a targetless pool cannot make")
	}
	if _, ok := alert["next_retry_at"]; ok {
		r.fail("A21", "targetless alert carried next_retry_at: %+v", alert)
	} else {
		r.pass("A21", "the targetless no-healthy alert carries no next_retry_at")
	}
	if _, ok := alert["since"]; !ok {
		r.fail("A21", "active alert omitted since: %+v", alert)
	}

	statusOut := svc.mustOK("status")
	if strings.Contains(strings.ToLower(statusOut.stdout+statusOut.stderr), canary) ||
		strings.Contains(strings.ToLower(statusOut.stdout+statusOut.stderr), "token=") {
		r.fail("A21", "D21: status echoed the approved canary destination")
	} else {
		r.pass("A21", "D21: the new status alert fields carry no destination or URL")
	}

	// The CLI is non-interactive in this harness (and uses --json), so the
	// documented path is a fixed stderr notice followed by the unchanged mode
	// request. Nothing about the confirmation names the canary destination.
	switchRes := svc.cli("mode", "all-proxy")
	if switchRes.code != 0 || !switchRes.env.OK {
		r.fail("A21", "non-interactive all-proxy switch failed: exit=%d stderr=%s", switchRes.code, switchRes.stderr)
	} else if !strings.Contains(switchRes.stderr, "without proof") {
		r.fail("A21", "non-interactive all-proxy switch omitted the fixed proof notice: %q", switchRes.stderr)
	} else if strings.Contains(strings.ToLower(switchRes.stdout+switchRes.stderr), canary) ||
		strings.Contains(strings.ToLower(switchRes.stdout+switchRes.stderr), "token=") {
		r.fail("A21", "D21: the confirmation notice echoed the approved canary destination")
	} else {
		r.pass("A21", "the non-interactive all-proxy switch prints the fixed notice, continues, and leaks no destination")
	}

	after := statusPool(t, svc)
	if data := svc.mustOK("status").mapData(t); str(data["mode"]) != "all-proxy" {
		r.fail("A21", "mode after the non-interactive switch = %q, want all-proxy", str(data["mode"]))
	} else if afterAlert, _ := after["alert"].(map[string]any); afterAlert["active"] != true ||
		str(afterAlert["reason"]) != "no_healthy_exit" || afterAlert["retrying"] != false {
		r.fail("A21", "all-proxy alert = %+v, want the same honest no-healthy alert", afterAlert)
	} else {
		r.pass("A21", "all-proxy keeps the honest light alert after the switch")
	}
}
