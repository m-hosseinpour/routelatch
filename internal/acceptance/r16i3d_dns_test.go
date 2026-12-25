package acceptance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// requireIsolatedAcceptanceDNSEnv gates the shipped-binary DNS acceptance
// cells. The product reaches fixed helper paths (/run/routelatch-tun and
// /etc/routelatch/tun.json), so these cells must run only inside the
// disposable --network none container harness. Ordinary runs skip without the
// gate/marker, and even a marked host-like environment refuses when either
// helper artifact is present.
func requireIsolatedAcceptanceDNSEnv(t *testing.T) {
	t.Helper()
	if os.Getenv("RL_ACCEPT_DNS_TEST") != "1" {
		t.Skip("set RL_ACCEPT_DNS_TEST=1 to run the shipped-binary DNS acceptance cell")
	}
	if os.Getenv("RL_ACCEPT_DNS_ISOLATED") != "1" {
		t.Skip("set RL_ACCEPT_DNS_ISOLATED=1 only inside the disposable --network none container harness")
	}
	for _, path := range []string{"/run/routelatch-tun/control.sock", "/etc/routelatch/tun.json"} {
		if _, err := os.Lstat(path); err == nil {
			t.Fatalf("refusing gated DNS acceptance outside an isolated container: %s is present", path)
		} else if !os.IsNotExist(err) {
			t.Fatalf("refusing gated DNS acceptance: cannot verify %s is absent: %v", path, err)
		}
	}
}

// R16-I-3D gated acceptance cell for the follow-up DNS surface, driven through
// the shipped binary with TUN off (no helper). It proves hostname resolver
// grammar/canonicalization/validation, the server-name override pair rules,
// D21 on the surfaces exercised here (config-set echoes, status/dns
// status/tun status/doctor/diagnose, service output, state, a non-empty
// log_level=info log file and State-only backup), State-only backup/restore, no
// PolicyVersion bump for DNS-only changes, and the persisted-invalid-pair
// fail-closed classification. The tray surface is covered by the
// internal/trayui offline unit tests, and runtime log/helper/lease surfaces by
// the disposable-container r16i3 harness scenario 10. The cell requires the
// container-only isolation marker above.
func TestR16I3DDNSFollowupCLIStatusD21Backup(t *testing.T) {
	requireIsolatedAcceptanceDNSEnv(t)
	r := report{t: t}
	env := newTestEnv(t)
	root := filepath.Dir(env.home)
	dir := filepath.Join(env.home, "dns-followup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("data dir: %v", err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	svc := startService(t, env, dir, serviceConfig{})
	svc.mustOK("config", "set", "log_level", "info")

	dataMap := func(res cliResult) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(res.env.Data, &m); err != nil {
			t.Fatalf("decode data: %v (%s)", err, res.stdout)
		}
		return m
	}
	cfgValues := func() map[string]any {
		t.Helper()
		m := dataMap(svc.mustOK("config", "get"))
		v, _ := m["values"].(map[string]any)
		return v
	}
	noValues := func(label, text string, values ...string) {
		t.Helper()
		for _, v := range values {
			if strings.Contains(text, v) {
				r.fail("R16I3D", "%s leaked %q", label, v)
				return
			}
		}
	}
	wantFailNoEcho := func(label string, args []string, forbidden ...string) {
		t.Helper()
		res := svc.cli(args...)
		if res.code == 0 || res.env.OK {
			r.fail("R16I3D", "%s unexpectedly succeeded: %s", label, res.stdout)
			return
		}
		noValues(label, res.stdout+res.stderr, forbidden...)
	}

	pv := dataMap(svc.mustOK("status"))["policy_version"]

	// Invalid hostname/URL shapes remain rejected without echoing input.
	badHotnames := []string{
		"https://localhost/dns-query",
		"https://example.com./dns-query",
		"https://1234/dns-query",
		"https://exa_mple.com/dns-query",
		"https://Exämple.com/dns-query",
		"https://example.com/dns-query?q=1",
		"https://example.com/dns-query#frag",
		"https://user@example.com/dns-query",
		"https://[fe80::1%25eth0]/dns-query",
	}
	badRejected := true
	for _, in := range badHotnames {
		res := svc.cli("config", "set", "dns.resolver", in)
		if res.code == 0 || res.env.OK {
			r.fail("R16I3D", "invalid resolver %q accepted", in)
			badRejected = false
			continue
		}
		if strings.Contains(res.stdout+res.stderr, "Exämple.com") {
			r.fail("R16I3D", "invalid resolver error echoed input")
			badRejected = false
		}
	}
	if badRejected {
		r.pass("R16I3D", "invalid hostname/URL resolver shapes are rejected with fixed errors")
	}

	// Clearing is always accepted and idempotent; a non-empty override needs a
	// valid IP-literal resolver and never echoes its value.
	for i := 0; i < 2; i++ {
		res := svc.mustOK("config", "set", "dns.resolver_server_name", "")
		if v, ok := dataMap(res)["values"].(map[string]any); ok {
			if _, present := v["dns_resolver_server_name"]; present {
				r.fail("R16I3D", "clear response included server-name key")
			}
		}
	}
	wantFailNoEcho("override without resolver", []string{"config", "set", "dns.resolver_server_name", "no-resolver-override.example"}, "no-resolver-override.example")

	// Hostname resolver canonicalizes lowercase hostname/path and persists only
	// in Config (shown by explicit config get), with no PolicyVersion bump.
	hostInput := "https://Resolver-Followup.Example:8443/a/../dns%2f"
	setHost := svc.mustOK("config", "set", "dns.resolver", hostInput)
	noValues("hostname resolver config set echo", setHost.stdout+setHost.stderr,
		hostInput, "Resolver-Followup.Example", "resolver-followup.example", "8443/dns%2F")
	values := cfgValues()
	if values["dns_resolver"] != "https://resolver-followup.example:8443/dns%2F" {
		r.fail("R16I3D", "hostname resolver canonical value = %v", values["dns_resolver"])
	}
	if _, present := values["dns_resolver_server_name"]; present {
		r.fail("R16I3D", "hostname resolver gained a server-name override")
	}
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I3D", "hostname resolver change bumped PolicyVersion")
	}
	r.pass("R16I3D", "hostname resolver canonicalizes and is displayed only by config get")

	// Override is rejected with a hostname resolver and when missing.
	wantFailNoEcho("override with hostname resolver", []string{"config", "set", "dns.resolver_server_name", "override-followup.example"}, "override-followup.example", "resolver-followup.example")
	if cfgValues()["dns_resolver"] != "https://resolver-followup.example:8443/dns%2F" {
		r.fail("R16I3D", "rejected override changed hostname resolver")
	}

	// Switch to an IP-literal resolver, set a canonical override, and verify
	// both values are redacted from every surface except config get.
	ipResolver := "https://203.0.113.20:8443/start"
	svc.mustOK("config", "set", "dns.resolver", ipResolver)
	setName := svc.mustOK("config", "set", "dns.resolver_server_name", "Override-Followup.Example")
	noValues("server-name config set echo", setName.stdout+setName.stderr,
		"Override-Followup.Example", "override-followup.example", "203.0.113.20")
	values = cfgValues()
	if values["dns_resolver"] != ipResolver || values["dns_resolver_server_name"] != "override-followup.example" {
		r.fail("R16I3D", "config get pair = %v / %v", values["dns_resolver"], values["dns_resolver_server_name"])
	}
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I3D", "server-name change bumped PolicyVersion")
	}
	leaks := []string{ipResolver, "203.0.113.20", "override-followup.example", "Override-Followup.Example"}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"status json", []string{"--json", "--data-dir", dir, "status"}},
		{"status text", []string{"--data-dir", dir, "status"}},
		{"dns status json", []string{"--json", "--data-dir", dir, "dns", "status"}},
		{"dns status text", []string{"--data-dir", dir, "dns", "status"}},
		{"tun status json", []string{"--json", "--data-dir", dir, "tun", "status"}},
		{"doctor json", []string{"--json", "--data-dir", dir, "doctor"}},
	} {
		res := svc.cliEnvHuman(nil, 20*time.Second, tc.args...)
		if strings.Contains(res.stdout+res.stderr, "\"ok\":false") || res.code != 0 {
			r.fail("R16I3D", "%s failed: code=%d %s", tc.name, res.code, res.stdout+res.stderr)
			continue
		}
		noValues(tc.name, res.stdout+res.stderr, leaks...)
	}
	diag := svc.cli("diagnose", "127.0.0.1:1")
	noValues("diagnose", diag.stdout+diag.stderr, leaks...)
	noValues("service stdout/stderr", svc.Stdout()+svc.Stderr(), leaks...)
	for _, leak := range leaks {
		for _, hit := range filesContaining(t, root, leak) {
			if hit == cfgPath {
				continue
			}
			r.fail("R16I3D", "%s leaked into non-config file %s", leak, strings.TrimPrefix(hit, root))
		}
	}
	logPath := filepath.Join(dir, "log", "routelatch.log")
	logRaw, logErr := os.ReadFile(logPath)
	if logErr != nil {
		r.fail("R16I3D", "log scan target unreadable: %v", logErr)
	} else if strings.TrimSpace(string(logRaw)) == "" {
		r.fail("R16I3D", "log scan target is empty at log_level=info")
	} else if !strings.Contains(string(logRaw), "service.init") && !strings.Contains(string(logRaw), "listeners.start") {
		r.fail("R16I3D", "log scan target lacks startup log entries: %q", string(logRaw))
	} else {
		r.pass("R16I3D", "info log scan target is non-empty with startup entries")
	}
	r.pass("R16I3D", "status/dns status/tun status/doctor/diagnose/service output/state/log/backup hide resolver URL and server-name override")

	// Changing resolver to a hostname while the override is stored is rejected
	// without echo or change.
	wantFailNoEcho("hostname resolver with stored override", []string{"config", "set", "dns.resolver", "https://resolver-followup.example/dns-query"}, "resolver-followup.example", "override-followup.example", "Override-Followup.Example")
	values = cfgValues()
	if values["dns_resolver"] != ipResolver || values["dns_resolver_server_name"] != "override-followup.example" {
		r.fail("R16I3D", "rejected hostname resolver changed config: %v", values)
	}

	// State-only backup excludes both explicit DNS values and keys; restore
	// leaves live Config untouched.
	cfgBefore, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	backup := svc.mustOK("backup")
	ref, _ := dataMap(backup)["ref"].(map[string]any)
	backupPath, _ := ref["path"].(string)
	if backupPath == "" {
		r.fail("R16I3D", "backup returned no path")
	} else {
		braw, err := os.ReadFile(backupPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, needle := range []string{ipResolver, "203.0.113.20", "override-followup.example", `"dns_resolver"`, `"dns_resolver_server_name"`} {
			if strings.Contains(string(braw), needle) {
				r.fail("R16I3D", "State backup contains DNS config data %q", needle)
			}
		}
		cfgAfterBackup, _ := os.ReadFile(cfgPath)
		if string(cfgBefore) != string(cfgAfterBackup) {
			r.fail("R16I3D", "backup changed config.json")
		}
		svc.mustOK("config", "set", "dns.resolver", "https://203.0.113.21/next")
		cfgChanged, _ := os.ReadFile(cfgPath)
		svc.mustOK("restore", backupPath)
		cfgAfterRestore, _ := os.ReadFile(cfgPath)
		if string(cfgChanged) != string(cfgAfterRestore) {
			r.fail("R16I3D", "restore changed live Config")
		}
	}
	// Restore is a State mutation and may bump PolicyVersion; this test only
	// checks that Config (including both explicit DNS values) survives it.
	if dataMap(svc.mustOK("dns", "status"))["dns"] == nil {
		r.fail("R16I3D", "dns status missing after restore")
	}
	r.pass("R16I3D", "State-only backup/restore excludes and preserves resolver/server-name")
	pv = dataMap(svc.mustOK("status"))["policy_version"]

	// Clear is accepted/idempotent with an IP resolver; then a hostname resolver
	// is accepted and an override with it is rejected again.
	if values = cfgValues(); values["dns_resolver"] != "https://203.0.113.21/next" {
		r.fail("R16I3D", "live IP resolver after backup change = %v", values["dns_resolver"])
	}
	svc.mustOK("config", "set", "dns.resolver", ipResolver)
	for i := 0; i < 2; i++ {
		svc.mustOK("config", "set", "dns.resolver_server_name", "")
	}
	if v := cfgValues(); v["dns_resolver"] != ipResolver {
		r.fail("R16I3D", "clear changed IP resolver")
	} else if _, present := v["dns_resolver_server_name"]; present {
		r.fail("R16I3D", "cleared config still has server-name key")
	}
	svc.mustOK("config", "set", "dns.resolver", "https://resolver-followup.example/dns-query")
	wantFailNoEcho("override with hostname resolver after clear", []string{"config", "set", "dns.resolver_server_name", "override-followup.example"}, "override-followup.example")
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I3D", "DNS-only clear/switch bumped PolicyVersion")
	}
	r.pass("R16I3D", "clear is accepted/idempotent and hostname resolver pair rules hold")

	// Persisted invalid pair is loadable, classified invalid, fail-closed, and
	// hidden from status; explicit clear restores a valid pair.
	if err := svc.stop(); err != nil {
		t.Fatalf("stop service: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfgDoc map[string]any
	if err := json.Unmarshal(raw, &cfgDoc); err != nil {
		t.Fatal(err)
	}
	cfgDoc["dns_resolver"] = "https://203.0.113.20/dns-query"
	cfgDoc["dns_resolver_server_name"] = "bad_name.example"
	cfgDoc["dns_via_pool"] = false
	updated, err := json.MarshalIndent(cfgDoc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, append(updated, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	svc = startDNSKeepConfig(t, env, dir, serviceConfig{HTTPListen: svc.httpAddr, SOCKSListen: svc.socksAddr})
	st := dataMap(svc.mustOK("status"))
	dnsObj, _ := st["dns"].(map[string]any)
	if dnsObj["resolver"] != "invalid" {
		r.fail("R16I3D", "persisted invalid pair resolver enum = %v, want invalid", dnsObj["resolver"])
	}
	noValues("persisted invalid pair status", svc.mustOK("status").stdout, "bad_name.example", "203.0.113.20")
	wantFailNoEcho("resolver change with persisted invalid override", []string{"config", "set", "dns.resolver", "https://203.0.113.30/dns-query"}, "bad_name.example", "203.0.113.30")
	pv = dataMap(svc.mustOK("status"))["policy_version"]
	svc.mustOK("config", "set", "dns.resolver_server_name", "")
	if dataMap(svc.mustOK("status"))["policy_version"] != pv {
		r.fail("R16I3D", "persisted invalid pair recovery bumped PolicyVersion")
	}
	svc.mustOK("config", "set", "dns.resolver", "https://203.0.113.30/dns-query")
	if v := cfgValues(); v["dns_resolver"] != "https://203.0.113.30/dns-query" {
		r.fail("R16I3D", "clear + valid resolver change failed: %v", v)
	}
	r.pass("R16I3D", "persisted invalid resolver/server-name pair is invalid fail-closed and clearable")
}
