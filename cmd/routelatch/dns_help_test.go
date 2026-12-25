package main

import (
	"strings"
	"testing"
)

func TestHelpAndMenuParityForDNSFollowUp(t *testing.T) {
	helpText := func(args ...string) string {
		t.Helper()
		got := runCLI(t, t.TempDir(), args...)
		if got.code != 0 {
			t.Fatalf("%v exit = %d (%s)", args, got.code, got.stderr)
		}
		return got.stderr
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"dns", []string{"help", "dns"}, []string{"hostname", "dns.resolver_server_name", "empty string clears", "canonical path", "three redirects", "dns_resolver_redirect_invalid"}},
		{"dns status", []string{"help", "dns", "status"}, []string{"dns_resolver_redirect_invalid", "server-name pair"}},
		{"dns on", []string{"help", "dns", "on"}, []string{"dns_resolver_server_name", "hostname"}},
		{"config get", []string{"help", "config", "get"}, []string{"dns_resolver_server_name", "only command"}},
		{"config set", []string{"help", "config", "set"}, []string{"dns.resolver_server_name", "hostname", "IP-literal-only", "empty string", "canonical path", "three redirects", "dns_resolver_redirect_invalid", "PolicyVersion"}},
	} {
		text := helpText(tc.args...)
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s help missing %q:\n%s", tc.name, want, text)
			}
		}
	}
	// Menu parity: the new prompt row maps to the same CLI key and lives with
	// the DNS rows; the resolver row still maps to config set dns.resolver.
	choice, ok := menuChoiceByKey("dns.resolver_server_name")
	if !ok || choice.Group != menuGroupRuntime {
		t.Fatalf("server-name menu row = %+v, %v", choice, ok)
	}
	args, ok := menuCommand("dns.resolver_server_name", "doh.example", "", "")
	if !ok || strings.Join(args, " ") != "config set dns.resolver_server_name doh.example" {
		t.Fatalf("server-name menu command = %v, %v", args, ok)
	}
	args, ok = menuCommand("dns.resolver", "https://resolver.example/dns-query", "", "")
	if !ok || strings.Join(args, " ") != "config set dns.resolver https://resolver.example/dns-query" {
		t.Fatalf("resolver menu command = %v, %v", args, ok)
	}
}
