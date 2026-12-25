package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

func TestCLIDNSHostnameResolverServerNameAndD21(t *testing.T) {
	rt := newCLIDNSRuntime(contract.TunOff)
	dir := startInProcessWithTun(t, rt)
	const resolverInput = "https://203.0.113.10/a/../doh-r16i3-canary%2f"
	const resolver = "https://203.0.113.10/doh-r16i3-canary%2F"
	const serverName = "doh-r16i3-server.example"

	// Clearing without a resolver is always accepted and idempotent; setting an
	// override without an IP-literal resolver is rejected without echo.
	for i := 0; i < 2; i++ {
		clear := runCLI(t, dir, "config", "set", "dns.resolver_server_name", "")
		if clear.code != 0 || !clear.env.OK {
			t.Fatalf("clear without resolver #%d = %+v (code %d)", i, clear.env, clear.code)
		}
	}
	badMissing := runCLI(t, dir, "config", "set", "dns.resolver_server_name", serverName)
	if badMissing.code != int(contract.ExitUsage) || badMissing.env.OK || badMissing.env.Error == nil ||
		badMissing.env.Error.Kind != contract.InvalidDestination {
		t.Fatalf("server name without resolver = %+v (code %d)", badMissing.env, badMissing.code)
	}
	if strings.Contains(badMissing.stdout+badMissing.stderr, serverName) {
		t.Fatalf("missing-resolver error echoed server name: %s %s", badMissing.stdout, badMissing.stderr)
	}

	set := runCLI(t, dir, "config", "set", "dns.resolver", resolverInput)
	if set.code != 0 || !set.env.OK || set.env.Command != "config set" {
		t.Fatalf("config set dns.resolver = %+v (code %d)", set.env, set.code)
	}
	setValues, _ := tunData(t, set)["values"].(map[string]any)
	if _, leaked := setValues["dns_resolver"]; leaked {
		t.Fatalf("config set JSON included dns_resolver: %v", setValues)
	}
	if notice, _ := tunData(t, set)["notice"].(string); notice == "" {
		t.Fatal("config set dns.resolver returned no notice")
	}
	getResolver := runCLI(t, dir, "config", "get")
	getResolverValues, _ := tunData(t, getResolver)["values"].(map[string]any)
	if getResolverValues["dns_resolver"] != resolver {
		t.Fatalf("config get resolver = %v, want canonical %q", getResolverValues["dns_resolver"], resolver)
	}
	if _, present := getResolverValues["dns_resolver_server_name"]; present {
		t.Fatalf("config get included empty server name: %v", getResolverValues)
	}

	// Invalid overrides are fixed usage errors without echoing the value.
	for _, bad := range []string{"203.0.113.10", "bad_name.example", "localhost", "doh.example."} {
		got := runCLI(t, dir, "config", "set", "dns.resolver_server_name", bad)
		if got.code != int(contract.ExitUsage) || got.env.OK || got.env.Error == nil ||
			got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("config set invalid server name %q = %+v (code %d)", bad, got.env, got.code)
		}
		if strings.Contains(got.stdout+got.stderr, bad) {
			t.Fatalf("invalid server name %q echoed: %s %s", bad, got.stdout, got.stderr)
		}
	}

	setServer := runCLI(t, dir, "config", "set", "dns.resolver_server_name", "DoH-R16I3-Server.Example")
	if setServer.code != 0 || !setServer.env.OK {
		t.Fatalf("config set server name = %+v (code %d)", setServer.env, setServer.code)
	}
	serverValues, _ := tunData(t, setServer)["values"].(map[string]any)
	if _, leaked := serverValues["dns_resolver"]; leaked {
		t.Fatalf("config set JSON included dns_resolver: %v", serverValues)
	}
	if _, leaked := serverValues["dns_resolver_server_name"]; leaked {
		t.Fatalf("config set JSON included dns_resolver_server_name: %v", serverValues)
	}
	humanServerSet := runCLIHumanDNS(t, dir, "config", "set", "dns.resolver_server_name", "DoH-R16I3-Server.Example")
	if humanServerSet.code != 0 || strings.Contains(humanServerSet.stdout+humanServerSet.stderr, serverName) ||
		strings.Contains(humanServerSet.stdout+humanServerSet.stderr, resolver) {
		t.Fatalf("human config set echoed explicit DNS values: %+v", humanServerSet)
	}

	// config get is the only command that displays both explicit values.
	get := runCLI(t, dir, "config", "get")
	if get.code != 0 || !get.env.OK {
		t.Fatalf("config get = %+v (code %d)", get.env, get.code)
	}
	getValues, _ := tunData(t, get)["values"].(map[string]any)
	if getValues["dns_resolver"] != resolver || getValues["dns_resolver_server_name"] != serverName {
		t.Fatalf("config get values = %v", getValues)
	}
	humanGet := runCLIHumanDNS(t, dir, "config", "get")
	if humanGet.code != 0 || !strings.Contains(humanGet.stdout, "dns_resolver: "+resolver) ||
		!strings.Contains(humanGet.stdout, "dns_resolver_server_name: "+serverName) {
		t.Fatalf("human config get = %+v", humanGet)
	}

	// Unrelated config set redacts both explicit values.
	logSet := runCLI(t, dir, "config", "set", "log_level", "debug")
	if logSet.code != 0 || !logSet.env.OK {
		t.Fatalf("config set log_level = %+v (code %d)", logSet.env, logSet.code)
	}
	logValues, _ := tunData(t, logSet)["values"].(map[string]any)
	if _, leaked := logValues["dns_resolver"]; leaked {
		t.Fatalf("config set log_level JSON included dns_resolver: %v", logValues)
	}
	if _, leaked := logValues["dns_resolver_server_name"]; leaked {
		t.Fatalf("config set log_level JSON included dns_resolver_server_name: %v", logValues)
	}

	// status/dns status/tun status/doctor never show either value or canaries.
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
		var out, errOut bytes.Buffer
		code := Execute(context.Background(), tc.args, &out, &errOut)
		if code != 0 {
			t.Fatalf("%s exit = %d (%s)", tc.name, code, errOut.String())
		}
		combined := out.String() + errOut.String()
		for _, leaked := range []string{resolver, "doh-r16i3-canary", serverName, "203.0.113.10"} {
			if strings.Contains(combined, leaked) {
				t.Fatalf("%s leaked %q: %s", tc.name, leaked, combined)
			}
		}
	}

	// Changing to a hostname resolver while an override is stored is rejected
	// without echo or state change.
	rejectHost := runCLI(t, dir, "config", "set", "dns.resolver", "https://hostname-r16i3.example/dns-query")
	if rejectHost.code != int(contract.ExitUsage) || rejectHost.env.OK || rejectHost.env.Error == nil {
		t.Fatalf("hostname resolver with stored override = %+v (code %d)", rejectHost.env, rejectHost.code)
	}
	if strings.Contains(rejectHost.stdout+rejectHost.stderr, "hostname-r16i3.example") ||
		strings.Contains(rejectHost.stdout+rejectHost.stderr, serverName) {
		t.Fatalf("rejected resolver change echoed values: %s %s", rejectHost.stdout, rejectHost.stderr)
	}
	afterReject := runCLI(t, dir, "config", "get")
	afterRejectValues, _ := tunData(t, afterReject)["values"].(map[string]any)
	if afterRejectValues["dns_resolver"] != resolver || afterRejectValues["dns_resolver_server_name"] != serverName {
		t.Fatalf("rejected change altered config: %v", afterRejectValues)
	}

	// Clearing is accepted and idempotent; then a hostname resolver is accepted
	// with canonical lowercase host and canonical path.
	for i := 0; i < 2; i++ {
		clear := runCLI(t, dir, "config", "set", "dns.resolver_server_name", "")
		if clear.code != 0 || !clear.env.OK {
			t.Fatalf("clear server name #%d = %+v (code %d)", i, clear.env, clear.code)
		}
	}
	getClear := runCLI(t, dir, "config", "get")
	clearValues, _ := tunData(t, getClear)["values"].(map[string]any)
	if clearValues["dns_resolver"] != resolver {
		t.Fatalf("clear altered resolver: %v", clearValues)
	}
	if _, present := clearValues["dns_resolver_server_name"]; present {
		t.Fatalf("cleared config still includes server name: %v", clearValues)
	}
	setHost := runCLI(t, dir, "config", "set", "dns.resolver", "https://Hostname-R16I3.Example:8443/a/../dns%2f")
	if setHost.code != 0 || !setHost.env.OK {
		t.Fatalf("config set hostname resolver = %+v (code %d)", setHost.env, setHost.code)
	}
	getHost := runCLI(t, dir, "config", "get")
	hostValues, _ := tunData(t, getHost)["values"].(map[string]any)
	if hostValues["dns_resolver"] != "https://hostname-r16i3.example:8443/dns%2F" {
		t.Fatalf("hostname resolver config = %v", hostValues)
	}
	if _, leaked := hostValues["dns_resolver_server_name"]; leaked {
		t.Fatalf("hostname resolver config gained a server name: %v", hostValues)
	}
	rejectOverride := runCLI(t, dir, "config", "set", "dns.resolver_server_name", "doh-r16i3-other.example")
	if rejectOverride.code != int(contract.ExitUsage) || rejectOverride.env.OK ||
		strings.Contains(rejectOverride.stdout+rejectOverride.stderr, "doh-r16i3-other.example") {
		t.Fatalf("override with hostname resolver = %+v (code %d)", rejectOverride.env, rejectOverride.code)
	}
	clearHost := runCLI(t, dir, "config", "set", "dns.resolver_server_name", "")
	if clearHost.code != 0 || !clearHost.env.OK {
		t.Fatalf("clear with hostname resolver = %+v (code %d)", clearHost.env, clearHost.code)
	}
}

func TestCLIDNSRedactJSONResolverRemovesBothKeys(t *testing.T) {
	values := func() map[string]any {
		return map[string]any{
			"values": map[string]any{
				"log_level":                "info",
				"dns_resolver":             "https://resolver-r16i3.example/dns-query",
				"dns_resolver_server_name": "server-r16i3.example",
			},
		}
	}
	for _, command := range []string{"config set", "status", "doctor", "dns status", "tun status"} {
		env := contract.Envelope{Command: command, OK: true, Data: values()}
		out := redactJSONResolver(env)
		data, _ := out.Data.(map[string]any)
		if data == nil {
			t.Fatalf("%s redaction lost data", command)
		}
		v, _ := data["values"].(map[string]any)
		if _, leaked := v["dns_resolver"]; leaked {
			t.Fatalf("%s redaction kept dns_resolver: %v", command, v)
		}
		if _, leaked := v["dns_resolver_server_name"]; leaked {
			t.Fatalf("%s redaction kept dns_resolver_server_name: %v", command, v)
		}
		if v["log_level"] != "info" {
			t.Fatalf("%s redaction lost unrelated value: %v", command, v)
		}
	}
	// A values map containing only the server name is still redacted.
	onlyServer := contract.Envelope{Command: "config set", OK: true, Data: map[string]any{
		"values": map[string]any{"dns_resolver_server_name": "server-r16i3.example"},
	}}
	out := redactJSONResolver(onlyServer)
	v, _ := out.Data.(map[string]any)["values"].(map[string]any)
	if _, leaked := v["dns_resolver_server_name"]; leaked {
		t.Fatalf("server-name-only redaction kept value: %v", v)
	}
	// config get keeps both explicit values.
	get := contract.Envelope{Command: "config get", OK: true, Data: values()}
	kept := redactJSONResolver(get)
	kv, _ := kept.Data.(map[string]any)["values"].(map[string]any)
	if kv["dns_resolver"] != "https://resolver-r16i3.example/dns-query" ||
		kv["dns_resolver_server_name"] != "server-r16i3.example" {
		t.Fatalf("config get redaction changed explicit DNS values: %v", kv)
	}
}
