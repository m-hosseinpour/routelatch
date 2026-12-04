package platform

import (
	"net/netip"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

func TestNoProxyEntriesOnlyAddsSafeForms(t *testing.T) {
	bypass := []contract.Rule{
		{ID: "b-exact", Kind: contract.RuleDomain, Host: "exact.example"},
		{ID: "b-suffix", Kind: contract.RuleDomainSuffix, Host: "suffix.example"},
		{ID: "b-ip", Kind: contract.RuleIP, Addr: netip.MustParseAddr("203.0.113.8")},
		{ID: "b-cidr", Kind: contract.RuleCIDR, Prefix: netip.MustParsePrefix("198.51.100.0/24")},
		{ID: "b-dup", Kind: contract.RuleDomainSuffix, Host: "suffix.example"},
		{ID: "b-v6", Kind: contract.RuleIP, Addr: netip.MustParseAddr("2001:db8::1")},
		{ID: "b-v6-cidr", Kind: contract.RuleCIDR, Prefix: netip.MustParsePrefix("2001:db8::/32")},
	}
	got := NoProxyEntries(bypass)
	want := []string{"198.51.100.0/24", "2001:db8::1", "203.0.113.8", "suffix.example"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("NoProxyEntries = %v, want %v", got, want)
	}
	for _, entry := range got {
		if entry == "exact.example" {
			t.Fatal("an exact domain was copied to NO_PROXY; clients would treat it as a suffix")
		}
		if strings.Contains(entry, ":") && strings.Contains(entry, "/") {
			t.Fatalf("an IPv6 prefix was copied to NO_PROXY: %q", entry)
		}
	}
	value := NoProxyFor(bypass)
	if !strings.HasPrefix(value, NoProxy+",") {
		t.Fatalf("NoProxyFor = %q, want the fixed list first", value)
	}
	for _, entry := range want {
		if !strings.Contains(value, entry) {
			t.Fatalf("NoProxyFor %q lacks %s", value, entry)
		}
	}
	if strings.Contains(value, "exact.example") {
		t.Fatalf("NoProxyFor widened the exact entry: %q", value)
	}
}

func TestNoProxyForWithoutBypassIsUnchanged(t *testing.T) {
	if got := NoProxyFor(nil); got != NoProxy {
		t.Fatalf("NoProxyFor(nil) = %q, want the fixed list", got)
	}
}

// TestNoProxyCarriesNoIPv6Prefix guards client compatibility: httpx 0.27-0.29
// raises InvalidURL("Invalid port: ':'") while constructing a client when a
// NO_PROXY entry is an IPv6 CIDR, which killed a service that reads this
// environment. IPv6 Local/LAN destinations are still direct through the router.
func TestNoProxyCarriesNoIPv6Prefix(t *testing.T) {
	bypass := []contract.Rule{
		{ID: "b-v6-cidr", Kind: contract.RuleCIDR, Prefix: netip.MustParsePrefix("2001:db8::/32")},
		{ID: "b-v4-cidr", Kind: contract.RuleCIDR, Prefix: netip.MustParsePrefix("198.51.100.0/24")},
	}
	for name, value := range map[string]string{
		"fixed":  NoProxy,
		"bypass": NoProxyFor(bypass),
	} {
		for _, entry := range strings.Split(value, ",") {
			if strings.Contains(entry, ":") && strings.Contains(entry, "/") {
				t.Fatalf("%s NO_PROXY = %q carries the IPv6 prefix %q", name, value, entry)
			}
		}
	}
	if !strings.Contains(NoProxyFor(bypass), "198.51.100.0/24") {
		t.Fatal("the IPv4 CIDR bypass entry was not copied to NO_PROXY")
	}
	if !strings.Contains(NoProxy, "::1") {
		t.Fatal("the IPv6 loopback literal is missing from the fixed NO_PROXY list")
	}
}

func TestTargetsNoProxyReachesEnvironmentAndLauncher(t *testing.T) {
	targets := Targets{
		HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318",
		NoProxy: NoProxy + ",suffix.example,203.0.113.8",
	}
	env, err := BuildProxyEnvironment([]string{"HOME=/home/test", "NO_PROXY=evil.example"}, targets)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		values[key] = value
	}
	if values["NO_PROXY"] != targets.NoProxy || values["no_proxy"] != targets.NoProxy {
		t.Fatalf("NO_PROXY = %q/%q, want %q", values["NO_PROXY"], values["no_proxy"], targets.NoProxy)
	}
	if _, inherited := values["HOME"]; !inherited {
		t.Fatal("unrelated inherited variable was dropped")
	}

	proxyValues, err := ProxyEnvValuesFor(targets)
	if err != nil {
		t.Fatal(err)
	}
	if proxyValues.NoProxy != targets.NoProxy {
		t.Fatalf("ProxyEnvValuesFor NoProxy = %q, want %q", proxyValues.NoProxy, targets.NoProxy)
	}
}

func TestTargetsRejectsUnsafeNoProxy(t *testing.T) {
	for _, value := range []string{"ok.example, bad.example", "ok.example,\n", "ok.example,''"} {
		targets := Targets{HTTPListen: "127.0.0.1:8317", SOCKSListen: "127.0.0.1:8318", NoProxy: value}
		if err := targets.Validate(); err == nil {
			t.Fatalf("Validate accepted unsafe NO_PROXY %q", value)
		}
	}
}
