package acceptance

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startDNSKeepConfig starts the shipped service against an existing config
// file without overwriting it (used after seeding a persisted DNS wish).
func startDNSKeepConfig(t *testing.T, env *testEnv, dir string, cfg serviceConfig) *service {
	t.Helper()
	s := &service{t: t, dir: dir, env: env, cfg: cfg, done: make(chan error, 1),
		httpAddr: cfg.HTTPListen, socksAddr: cfg.SOCKSListen}
	cmd := exec.Command(productBin, "--data-dir", dir, "run", "--headless")
	cmd.Env = env.vars
	cmd.Dir = env.tmp
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start run: %v", err)
	}
	s.proc = cmd
	t.Cleanup(func() { _ = s.stop() })
	go func() { _, _ = io.Copy(&lockedWriter{s: s, target: &s.stderr}, stderr) }()
	go func() { _, _ = io.Copy(&lockedWriter{s: s, target: &s.stdout}, stdout) }()
	go func() {
		err := cmd.Wait()
		s.mu.Lock()
		s.exit = err
		s.exitAt = time.Now()
		s.mu.Unlock()
		s.done <- err
	}()
	deadline := time.Now().Add(25 * time.Second)
	for {
		res := s.cli("status")
		if res.code == 0 && res.env.OK {
			return s
		}
		if s.Exited() {
			t.Fatalf("run exited during startup (%d): stderr=%s\nstdout=%s\nerr=%v",
				res.code, s.Stderr(), s.Stdout(), s.ExitErr())
		}
		if time.Now().After(deadline) {
			t.Fatalf("service did not answer status within 25s (%d): %s", res.code, s.Stderr())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// R16-I-1F gated acceptance fixture cell. It drives the shipped binary as a
// real process over the CLI/management surface for the TUN-off DNS switch,
// resolver validation, status/warning placement, State-only backup/restore and
// the D21 resolver-URL exception at log_level=none. The full TUN/engine/relay
// data path runs in the disposable-container r16i3 harness and the gated
// internal/tun test.
func TestR16I1FCLIStatusD21BackupAndMapping(t *testing.T) {
	if os.Getenv("RL_ACCEPT_DNS_TEST") != "1" {
		t.Skip("set RL_ACCEPT_DNS_TEST=1 to run the shipped-binary DNS acceptance cell")
	}
	r := report{t: t}
	env := newTestEnv(t)
	root := filepath.Dir(env.home)
	dir := filepath.Join(env.home, "dns")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	svc := startService(t, env, dir, serviceConfig{})
	svc.mustOK("config", "set", "log_level", "none")
	dataMap := func(res cliResult) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(res.env.Data, &m); err != nil {
			t.Fatalf("decode data: %v (%s)", err, res.stdout)
		}
		return m
	}
	dnsObj := func(m map[string]any) map[string]any {
		t.Helper()
		obj, _ := m["dns"].(map[string]any)
		if obj == nil {
			t.Fatalf("missing dns object: %v", m)
		}
		return obj
	}
	warningsOf := func(m map[string]any) string {
		raw, _ := json.Marshal(m["warnings"])
		return string(raw)
	}

	st := dataMap(svc.mustOK("status"))
	dns := dnsObj(st)
	if dns["desired"] != "direct" || dns["actual"] != "direct" || dns["state"] != "off" || dns["resolver"] != "missing" {
		t.Fatalf("default status.dns = %v", dns)
	}
	if _, has := dns["warnings"]; has {
		t.Fatal("status.dns has an inner warnings field")
	}
	d := dataMap(svc.mustOK("dns", "status"))
	if got, _ := json.Marshal(d["warnings"]); string(got) != "[]" {
		t.Fatalf("default dns status warnings = %s, want []", got)
	}
	if res := svc.cli("dns", "on"); res.code == 0 {
		r.fail("R16I1F", "dns on with no resolver succeeded")
	}
	r.pass("R16I1F", "default off status.dns is direct/off/missing; dns on needs a resolver")

	// Resolver validation: invalid hostname/query/loopback/mapped are
	// rejected; one valid IP-literal URL is accepted and is the only
	// config-get display.
	bad := []string{
		"https://localhost/dns-query",
		"https://example.com./dns-query",
		"https://1234/dns-query",
		"https://exa_mple.com/dns-query",
		"https://203.0.113.10/dns-query?q=1",
		"https://user@203.0.113.10/dns-query",
		"https://[::ffff:127.0.0.1]/dns-query",
		"https://127.0.0.1/dns-query",
		"https://0.1.2.3/dns-query",
	}
	for _, u := range bad {
		res := svc.cli("config", "set", "dns.resolver", u)
		if res.code == 0 || res.env.OK {
			t.Fatalf("invalid resolver %q accepted: %s", u, res.stdout)
		}
	}
	r.pass("R16I1F", "invalid resolver inputs are rejected by config set")

	canaryPath := "/canary-" + randomHex(t, 8)
	resolver := "https://203.0.113.10" + canaryPath
	pv := dataMap(svc.mustOK("status"))["policy_version"]
	set := svc.mustOK("config", "set", "dns.resolver", resolver)
	if strings.Contains(set.stdout+set.stderr, resolver) {
		r.fail("R16I1F", "config set echoed the resolver URL")
	}
	get := svc.mustOK("config", "get")
	if !strings.Contains(get.stdout, resolver) {
		r.fail("R16I1F", "config get did not show the explicit resolver URL")
	}
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I1F", "config set dns.resolver bumped PolicyVersion")
	}
	r.pass("R16I1F", "valid IP-literal resolver accepted; only config get shows it")

	// dns on must never silently claim direct; with no capable helper it is
	// unsupported, with one it stores the wish. Either way no PolicyVersion bump.
	onRes := svc.cli("dns", "on")
	if onRes.code == 0 {
		onData := dataMap(onRes)
		odns := dnsObj(onData)
		if odns["desired"] != "pool" || odns["actual"] != "direct" || odns["state"] != "off" {
			t.Fatalf("dns on with TUN off = %v", odns)
		}
		if _, has := odns["warnings"]; has {
			t.Fatal("dns on status.dns has inner warnings")
		}
		if !strings.Contains(warningsOf(onData), "dns_pool_requires_tun") {
			t.Fatalf("dns on warnings = %v, want dns_pool_requires_tun", onData["warnings"])
		}
		svc.mustOK("dns", "off")
	} else {
		if !strings.Contains(onRes.stdout, "dns_pool_unsupported") || onRes.env.OK {
			t.Fatalf("dns on without a capable helper = %d %s", onRes.code, onRes.stdout)
		}
	}
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I1F", "dns on/off bumped PolicyVersion")
	}
	r.pass("R16I1F", "dns on is fail-closed/unsupported or stores the TUN-off wish")

	// State-only backup/restore leaves Config (resolver/switch) untouched and
	// carries no resolver URL.
	cfgPath := filepath.Join(dir, "config.json")
	cfgBefore, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	backup := svc.mustOK("backup")
	bdata := dataMap(backup)
	ref, _ := bdata["ref"].(map[string]any)
	backupPath, _ := ref["path"].(string)
	if backupPath == "" {
		t.Fatalf("backup returned no path: %v", bdata)
	}
	braw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(braw), canaryPath) || strings.Contains(string(braw), resolver) || strings.Contains(string(braw), "dns_resolver") {
		r.fail("R16I1F", "State backup contains resolver/DNS config data")
	}
	cfgAfterBackup, _ := os.ReadFile(cfgPath)
	if string(cfgBefore) != string(cfgAfterBackup) {
		r.fail("R16I1F", "backup changed config.json")
	}
	newResolver := "https://203.0.113.11" + canaryPath
	svc.mustOK("config", "set", "dns.resolver", newResolver)
	cfgChanged, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(cfgChanged), newResolver) {
		r.fail("R16I1F", "resolver change was not persisted")
	}
	svc.mustOK("restore", backupPath)
	cfgAfterRestore, _ := os.ReadFile(cfgPath)
	if string(cfgChanged) != string(cfgAfterRestore) {
		r.fail("R16I1F", "restore changed config.json (resolver/switch)")
	}
	if !strings.Contains(string(cfgAfterRestore), newResolver) {
		r.fail("R16I1F", "restore lost the live Config resolver")
	}
	r.pass("R16I1F", "State-only backup/restore leaves Config (resolver/switch) untouched")

	// D21: resolver URL/path appears only in explicit config.json; status,
	// dns/tun status, doctor, diagnose, log, state and backup stay clean.
	statusOut := svc.mustOK("status").stdout
	dnsOut := svc.mustOK("dns", "status").stdout
	tunOut := svc.mustOK("tun", "status").stdout
	docOut := svc.mustOK("doctor").stdout
	diag := svc.cli("diagnose", "127.0.0.1:1")
	for name, text := range map[string]string{
		"status": statusOut, "dns status": dnsOut, "tun status": tunOut,
		"doctor": docOut, "diagnose": diag.stdout + diag.stderr,
	} {
		if strings.Contains(text, canaryPath) || strings.Contains(text, newResolver) {
			r.fail("R16I1F", "%s leaked the resolver URL/path", name)
		}
	}
	if strings.Contains(svc.Stdout()+svc.Stderr(), canaryPath) {
		r.fail("R16I1F", "service stdout/stderr leaked the resolver path")
	}
	for _, hit := range filesContaining(t, root, canaryPath) {
		if filepath.Base(hit) != "config.json" {
			r.fail("R16I1F", "resolver URL/path reached non-config file %s", strings.TrimPrefix(hit, root))
		}
	}
	r.pass("R16I1F", "D21 scan: resolver URL/path appears only in explicit config.json")

	// Persisted desired=pool with TUN off: store accepts the file and status
	// reports the pinned TUN-off mapping with top-level warning only.
	if err := svc.stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfgDoc map[string]any
	if err := json.Unmarshal(rawCfg, &cfgDoc); err != nil {
		t.Fatal(err)
	}
	cfgDoc["dns_via_pool"] = true
	httpAddr, _ := cfgDoc["http_listen"].(string)
	socksAddr, _ := cfgDoc["socks_listen"].(string)
	rawCfg, _ = json.MarshalIndent(cfgDoc, "", "  ")
	if err := os.WriteFile(cfgPath, append(rawCfg, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	svc2 := startDNSKeepConfig(t, env, dir, serviceConfig{HTTPListen: httpAddr, SOCKSListen: socksAddr})
	st = dataMap(svc2.mustOK("status"))
	sd := dnsObj(st)
	if sd["desired"] != "pool" || sd["actual"] != "direct" || sd["state"] != "off" || sd["resolver"] != "configured" {
		r.fail("R16I1F", "persisted pool wish with TUN off status.dns = %v", sd)
	}
	if _, has := sd["warnings"]; has {
		r.fail("R16I1F", "status.dns has inner warnings")
	}
	if !strings.Contains(warningsOf(st), "dns_pool_requires_tun") {
		r.fail("R16I1F", "persisted pool wish warning missing: %v", st["warnings"])
	}
	if tun, _ := st["tun"].(map[string]any); tun == nil || tun["dns"] != "direct" || tun["state"] != "off" {
		r.fail("R16I1F", "persisted pool wish status.tun = %v", st["tun"])
	}
	ds := dataMap(svc2.mustOK("dns", "status"))
	if _, has := dnsObj(ds)["warnings"]; has {
		r.fail("R16I1F", "dns status has inner dns.warnings")
	}
	if !strings.Contains(warningsOf(ds), "dns_pool_requires_tun") {
		r.fail("R16I1F", "dns status top-level warnings missing dns_pool_requires_tun")
	}
	// desired=pool with mode stopped keeps the same pinned direct/off mapping
	// with the top-level requires_tun warning and closes listeners.
	svc2.mustOK("mode", "stopped")
	st = dataMap(svc2.mustOK("status"))
	sd = dnsObj(st)
	if sd["desired"] != "pool" || sd["actual"] != "direct" || sd["state"] != "off" || sd["resolver"] != "configured" {
		r.fail("R16I1F", "stopped desired=pool mapping status.dns = %v", sd)
	}
	if _, has := sd["warnings"]; has {
		r.fail("R16I1F", "status.dns has inner warnings")
	}
	if !strings.Contains(warningsOf(st), "dns_pool_requires_tun") {
		r.fail("R16I1F", "stopped desired=pool warning missing: %v", st["warnings"])
	}
	if tun, _ := st["tun"].(map[string]any); tun == nil || tun["dns"] != "direct" || tun["state"] != "off" {
		r.fail("R16I1F", "stopped desired=pool status.tun = %v", st["tun"])
	}
	if open, _ := st["listeners_open"].(bool); open {
		r.fail("R16I1F", "stopped mode kept listeners open")
	}
	if res := svc2.cli("dns", "off"); res.code != 0 || !res.env.OK {
		r.fail("R16I1F", "dns off while stopped failed: %s", res.stdout)
	}
	off := dataMap(svc2.mustOK("status"))
	if od := dnsObj(off); od["desired"] != "direct" || od["actual"] != "direct" || od["state"] != "off" {
		r.fail("R16I1F", "dns off status = %v", od)
	}
	if strings.Contains(warningsOf(off), "dns_pool_requires_tun") {
		r.fail("R16I1F", "dns off kept dns_pool_requires_tun warning")
	}
	if open, _ := off["listeners_open"].(bool); open {
		r.fail("R16I1F", "dns off reopened listeners in stopped mode")
	}
	r.pass("R16I1F", "persisted pool + TUN off and stopped map direct/off with top-level requires_tun; dns off succeeds in stopped mode")
	r.pass("R16I1F", "stopped mode closes listeners and reports honest DNS/TUN status")
}
