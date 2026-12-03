package acceptance

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestA20BypassWinsOverApproved proves the user-visible direct bypass on the
// real HTTP frontend: an approved destination in all-proxy normally uses the
// pool, a bypass entry makes the same destination direct (no exit dial), and
// removing the entry returns it to the pool. The TUN TCP path hands traffic to
// the same SOCKS frontend, so this exercises the policy TUN relies on.
func TestA20BypassWinsOverApproved(t *testing.T) {
	r := report{t: t}
	env := newTestEnv(t)
	dir := filepath.Join(env.home, "bypass")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	fx := newFixtureSet(t)
	dest := newEchoPeer(t)
	svc := startService(t, env, dir, serviceConfig{})
	t.Cleanup(func() { _ = svc.stop() })
	svc.mustOK("import", "file", fx.filePath)
	svc.mustOK("rules", "add", "--kind", "domain", "exact.rl.test")
	svc.mustOK("pool", "select", str(findRecord(t, svc.mustOK("pool", "list"), "socks5")["id"]))
	svc.mustOK("mode", "all-proxy")
	target := fmt.Sprintf("exact.rl.test:%d", dest.port())

	// Baseline: the approved destination uses the pool and echoes.
	conn, br, code, err := connectHTTP(t, svc.httpAddr, target)
	if err != nil || code != 200 {
		t.Fatalf("baseline pool tunnel: code=%d err=%v", code, err)
	}
	if got, echoErr := tunnelEcho(t, conn, br, "pool-baseline"); echoErr != nil || got != "pool-baseline" {
		t.Fatalf("baseline pool echo: got=%q err=%v", got, echoErr)
	}
	_ = conn.Close()

	// The bypass wins even though the exact approved rule also matches.
	added := svc.mustOK("bypass", "add", "--kind", "domain", "exact.rl.test").mapData(t)
	dialsBefore := fx.socks.dialCount()
	direct, _, directCode, _ := connectHTTP(t, svc.httpAddr, target)
	if direct != nil {
		_ = direct.Close()
	}
	time.Sleep(300 * time.Millisecond)
	if isDirectError(directCode) && fx.socks.dialCount() == dialsBefore {
		r.pass("A20", "bypass wins over an approved rule in all-proxy: HTTP %d with 0 exit dials", directCode)
	} else {
		r.fail("A20", "after bypass add: HTTP %d, exit dials %d→%d", directCode, dialsBefore, fx.socks.dialCount())
	}

	// Removing the entry restores the pool route.
	svc.mustOK("bypass", "remove", str(added["bypass"].(map[string]any)["id"]))
	pooled, poolBr, poolCode, poolErr := connectHTTP(t, svc.httpAddr, target)
	if poolErr != nil || poolCode != 200 {
		t.Fatalf("pool tunnel after bypass removal: code=%d err=%v", poolCode, poolErr)
	}
	if got, echoErr := tunnelEcho(t, pooled, poolBr, "pool-restored"); echoErr != nil || got != "pool-restored" {
		t.Fatalf("pool echo after bypass removal: got=%q err=%v", got, echoErr)
	}
	_ = pooled.Close()
	if fx.socks.dialCount() > dialsBefore {
		r.pass("A20", "removing the bypass entry returns the destination to the pool")
	} else {
		r.fail("A20", "pool dial count did not grow after bypass removal")
	}
}
