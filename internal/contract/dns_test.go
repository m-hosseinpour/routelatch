package contract_test

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
)

func TestDNSConfigAdditiveJSON(t *testing.T) {
	var old contract.Config
	if err := json.Unmarshal([]byte(`{"schema_version":3,"http_listen":"127.0.0.1:8317","socks_listen":"127.0.0.1:8318","log_level":"info"}`), &old); err != nil {
		t.Fatalf("old config without DNS fields: %v", err)
	}
	if old.DNSViaPool || old.DNSResolver != "" || old.DNSResolverServerName != "" {
		t.Fatalf("old config DNS fields = (%v, %q, %q), want false/empty/empty", old.DNSViaPool, old.DNSResolver, old.DNSResolverServerName)
	}
	if old.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("schema_version = %d, want %d", old.SchemaVersion, contract.SchemaVersionCurrent)
	}
	if contract.SchemaVersionCurrent != 3 {
		t.Fatalf("schema version = %d; version 3 removes the obsolete engine_external preference as additive-compatible", contract.SchemaVersionCurrent)
	}

	for _, want := range []bool{false, true} {
		raw, err := json.Marshal(contract.Config{SchemaVersion: contract.SchemaVersionCurrent, DNSViaPool: want})
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		value, present := decoded["dns_via_pool"]
		if !present || value != want {
			t.Fatalf("config JSON = %s, want explicit dns_via_pool=%v", raw, want)
		}
		if _, present := decoded["dns_resolver"]; present {
			t.Fatalf("config JSON = %s, want dns_resolver omitted when empty", raw)
		}
		if _, present := decoded["dns_resolver_server_name"]; present {
			t.Fatalf("config JSON = %s, want dns_resolver_server_name omitted when empty", raw)
		}
		if decoded["schema_version"] != float64(contract.SchemaVersionCurrent) {
			t.Fatalf("config JSON = %s, schema_version must stay %d", raw, contract.SchemaVersionCurrent)
		}
	}

	const resolver = "https://203.0.113.10/dns-query"
	const serverName = "dns.example"
	raw, err := json.Marshal(contract.Config{
		SchemaVersion:         contract.SchemaVersionCurrent,
		DNSViaPool:            true,
		DNSResolver:           resolver,
		DNSResolverServerName: serverName,
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["dns_via_pool"] != true || decoded["dns_resolver"] != resolver || decoded["dns_resolver_server_name"] != serverName {
		t.Fatalf("config JSON = %s", raw)
	}
	if decoded["schema_version"] != float64(contract.SchemaVersionCurrent) {
		t.Fatalf("config JSON = %s, schema_version must stay %d", raw, contract.SchemaVersionCurrent)
	}
}

func TestParseDNSResolverValid(t *testing.T) {
	cases := []struct {
		raw          string
		addr         string
		hostname     string
		port         uint16
		portExplicit bool
		path         string
		canonical    string
	}{
		{"https://203.0.113.10/dns-query", "203.0.113.10", "", 443, false, "/dns-query", "https://203.0.113.10/dns-query"},
		{"https://203.0.113.10", "203.0.113.10", "", 443, false, "/dns-query", "https://203.0.113.10/dns-query"},
		{"https://203.0.113.10/", "203.0.113.10", "", 443, false, "/dns-query", "https://203.0.113.10/dns-query"},
		{"https://203.0.113.10:8443/custom/path", "203.0.113.10", "", 8443, true, "/custom/path", "https://203.0.113.10:8443/custom/path"},
		{"https://203.0.113.10:443/x", "203.0.113.10", "", 443, true, "/x", "https://203.0.113.10:443/x"},
		{"https://203.0.113.10:00080/x", "203.0.113.10", "", 80, true, "/x", "https://203.0.113.10:80/x"},
		{"https://203.0.113.10/dns%2Dquery", "203.0.113.10", "", 443, false, "/dns%2Dquery", "https://203.0.113.10/dns%2Dquery"},
		{"https://[2001:db8::1]/dns-query", "2001:db8::1", "", 443, false, "/dns-query", "https://[2001:db8::1]/dns-query"},
		{"https://[2001:db8::1]", "2001:db8::1", "", 443, false, "/dns-query", "https://[2001:db8::1]/dns-query"},
		{"https://[2001:db8::1]/", "2001:db8::1", "", 443, false, "/dns-query", "https://[2001:db8::1]/dns-query"},
		{"https://[2001:db8::1]:4443/x", "2001:db8::1", "", 4443, true, "/x", "https://[2001:db8::1]:4443/x"},
		{"https://[2001:0db8:0:0::1]/dns-query", "2001:db8::1", "", 443, false, "/dns-query", "https://[2001:db8::1]/dns-query"},
		{"https://[::ffff:203.0.113.10]/dns-query", "203.0.113.10", "", 443, false, "/dns-query", "https://203.0.113.10/dns-query"},
		{"https://[::ffff:203.0.113.10]:8443/x", "203.0.113.10", "", 8443, true, "/x", "https://203.0.113.10:8443/x"},
		{"https://192.0.2.1/dns-query/", "192.0.2.1", "", 443, false, "/dns-query/", "https://192.0.2.1/dns-query/"},
		{"https://dns.example/dns-query", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://dns.example", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://dns.example/", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://DNS.Example:8443/DNS-Query", "", "dns.example", 8443, true, "/DNS-Query", "https://dns.example:8443/DNS-Query"},
		{"https://xn--bcher-kva.example/dns-query", "", "xn--bcher-kva.example", 443, false, "/dns-query", "https://xn--bcher-kva.example/dns-query"},
		{"https://a-b.c0.example/dns-query", "", "a-b.c0.example", 443, false, "/dns-query", "https://a-b.c0.example/dns-query"},
		{"https://123.example/dns-query", "", "123.example", 443, false, "/dns-query", "https://123.example/dns-query"},
		{"https://192.0.2.1.example/dns-query", "", "192.0.2.1.example", 443, false, "/dns-query", "https://192.0.2.1.example/dns-query"},
		{"https://dns.example/a/./b", "", "dns.example", 443, false, "/a/b", "https://dns.example/a/b"},
		{"https://dns.example/a/../b", "", "dns.example", 443, false, "/b", "https://dns.example/b"},
		{"https://dns.example/a/.", "", "dns.example", 443, false, "/a/", "https://dns.example/a/"},
		{"https://dns.example/a/..", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://dns.example/.", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://dns.example/..", "", "dns.example", 443, false, "/dns-query", "https://dns.example/dns-query"},
		{"https://dns.example/a/%2e%2e/b", "", "dns.example", 443, false, "/a/%2E%2E/b", "https://dns.example/a/%2E%2E/b"},
		{"https://dns.example/a/%2e/b", "", "dns.example", 443, false, "/a/%2E/b", "https://dns.example/a/%2E/b"},
		{"https://dns.example/a%2fb/c", "", "dns.example", 443, false, "/a%2Fb/c", "https://dns.example/a%2Fb/c"},
		{"https://dns.example/dns%2dquery", "", "dns.example", 443, false, "/dns%2Dquery", "https://dns.example/dns%2Dquery"},
		{"https://dns.example/%7euser/", "", "dns.example", 443, false, "/%7Euser/", "https://dns.example/%7Euser/"},
		{"https://203.0.113.10/a/../b/", "203.0.113.10", "", 443, false, "/b/", "https://203.0.113.10/b/"},
	}
	for _, tc := range cases {
		got, err := contract.ParseDNSResolver(tc.raw)
		if err != nil {
			t.Fatalf("ParseDNSResolver(%q): %v", tc.raw, err)
		}
		if (tc.addr == "" && got.Addr.IsValid()) || (tc.addr != "" && got.Addr.String() != tc.addr) ||
			got.Hostname != tc.hostname || got.IsHostname() != (tc.hostname != "") ||
			got.Port != tc.port || got.PortExplicit != tc.portExplicit || got.Path != tc.path {
			t.Fatalf("ParseDNSResolver(%q) = {%v %q %d %v %q}, want {%s %q %d %v %q}",
				tc.raw, got.Addr, got.Hostname, got.Port, got.PortExplicit, got.Path,
				tc.addr, tc.hostname, tc.port, tc.portExplicit, tc.path)
		}
		if !got.Valid() {
			t.Fatalf("ParseDNSResolver(%q) gave an invalid resolver", tc.raw)
		}
		if canonical := got.String(); canonical != tc.canonical {
			t.Fatalf("ParseDNSResolver(%q).String() = %q, want %q", tc.raw, canonical, tc.canonical)
		}
		wantHost := tc.hostname
		if wantHost == "" {
			wantHost = tc.addr
		}
		wantHostPort := wantHost
		if strings.Contains(wantHostPort, ":") {
			wantHostPort = "[" + wantHostPort + "]"
		}
		if hp := got.HostPort(); !strings.HasPrefix(hp, wantHostPort+":") {
			t.Fatalf("ParseDNSResolver(%q).HostPort() = %q", tc.raw, hp)
		}
		if err := contract.ValidateDNSResolver(tc.raw); err != nil {
			t.Fatalf("ValidateDNSResolver(%q) = %v", tc.raw, err)
		}
		if state := contract.DNSResolverStateFor(tc.raw); state != contract.DNSResolverConfigured {
			t.Fatalf("DNSResolverStateFor(%q) = %q, want configured", tc.raw, state)
		}
		if state := contract.DNSResolverStateForPair(tc.raw, ""); state != contract.DNSResolverConfigured {
			t.Fatalf("DNSResolverStateForPair(%q, empty) = %q, want configured", tc.raw, state)
		}
	}
}

func TestParseDNSResolverRejectsInvalid(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"dns.example",
		"http://203.0.113.10/dns-query",
		"tls://203.0.113.10/dns-query",
		"tcp://203.0.113.10/dns-query",
		"quic://203.0.113.10/dns-query",
		"HTTPS://203.0.113.10/dns-query",
		"http://dns.example/dns-query",
		"https://localhost/dns-query",
		"https://localhost:8443/dns-query",
		"https://dns.example./dns-query",
		"https://.dns.example/dns-query",
		"https://dns..example/dns-query",
		"https://-dns.example/dns-query",
		"https://dns-.example/dns-query",
		"https://dns_bad.example/dns-query",
		"https://dns%2eexample/dns-query",
		"https://dücher.example/dns-query",
		"https://Ａ.example/dns-query",
		"https://1.2.3/dns-query",
		"https://127.1/dns-query",
		"https://0x7f.1/dns-query",
		"https://example.123/dns-query",
		"https:///dns-query",
		"https://",
		"https:203.0.113.10/dns-query",
		"https://2001:db8::1/dns-query",
		"https://[203.0.113.10]/dns-query",
		"https://user@203.0.113.10/dns-query",
		"https://user:pass@203.0.113.10/dns-query",
		"https://user@dns.example/dns-query",
		"https://203.0.113.10/dns-query?",
		"https://203.0.113.10/dns-query?x=1",
		"https://203.0.113.10/dns-query?token=secret",
		"https://203.0.113.10/dns-query#",
		"https://203.0.113.10/dns-query#frag",
		"https://dns.example/dns-query?",
		"https://dns.example/dns-query?x=1",
		"https://dns.example/dns-query#",
		"https://dns.example/dns-query#frag",
		"https://203.0.113.10:/dns-query",
		"https://203.0.113.10:0/dns-query",
		"https://203.0.113.10:65536/dns-query",
		"https://203.0.113.10:-1/dns-query",
		"https://203.0.113.10:abc/dns-query",
		"https://dns.example:0/dns-query",
		"https://dns.example:65536/dns-query",
		"https://dns.example:/dns-query",
		"https://[2001:db8::1]:/x",
		"https://[2001:db8::1]:0/x",
		"https://[2001:db8::1]:99999/x",
		"https://127.0.0.1/dns-query",
		"https://127.1.2.3/dns-query",
		"https://[::1]/dns-query",
		"https://[::ffff:127.0.0.1]/dns-query",
		"https://[::ffff:127.0.0.2]/dns-query",
		"https://169.254.1.1/dns-query",
		"https://[fe80::1]/dns-query",
		"https://[fe80::1%25eth0]/dns-query",
		"https://[2001:db8::1%25eth0]/dns-query",
		"https://0.0.0.0/dns-query",
		"https://0.1.2.3/dns-query",
		"https://[::]/dns-query",
		"https://[::ffff:0.0.0.0]/dns-query",
		"https://[::ffff:0.1.2.3]/dns-query",
		"https://224.0.0.1/dns-query",
		"https://239.1.2.3/dns-query",
		"https://[ff02::1]/dns-query",
		"https://[fec0::1]/dns-query",
		"https://[fec0:0:0:1::1]/dns-query",
		"https://[::127.0.0.1]/dns-query",
		"https://[::192.0.2.1]/dns-query",
		"https://[::ffff:0:1]/dns-query",
		"https://[64:ff9b::203.0.113.10]/dns-query",
		"https://[64:ff9b:1::1]/dns-query",
		"https://[100::1]/dns-query",
		"https://[2001::1]/dns-query",
		"https://[2002::1]/dns-query",
		"https://[5f00::1]/dns-query",
		"https://240.0.0.1/dns-query",
		"https://255.255.255.255/dns-query",
		"https://[::ffff:240.0.0.1]/dns-query",
		" https://203.0.113.10/dns-query",
		"https://203.0.113.10/dns-query ",
		"https://203.0.113.10/dns query",
		"https://203.0.113.10/dns-query\n",
		"https://203.0.113.10/dns\\query",
		"https://dns.example/dns\\query",
		"https://203.0.113.10@127.0.0.1/dns-query",
	}
	for _, raw := range invalid {
		got, err := contract.ParseDNSResolver(raw)
		if err == nil {
			t.Fatalf("ParseDNSResolver(%q) succeeded with %+v, want rejection", raw, got)
		}
		if !errors.Is(err, contract.ErrDNSResolverInvalid) {
			t.Fatalf("ParseDNSResolver(%q) err = %v, want ErrDNSResolverInvalid", raw, err)
		}
		for _, secret := range []string{"secret", "token", "pass", "https://", "dns.example"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("ParseDNSResolver(%q) error echoes %q: %v", raw, secret, err)
			}
		}
		if got.Valid() {
			t.Fatalf("ParseDNSResolver(%q) returned a Valid() resolver on failure", raw)
		}
		if state := contract.DNSResolverStateFor(raw); raw != "" && state != contract.DNSResolverInvalid {
			t.Fatalf("DNSResolverStateFor(%q) = %q, want invalid", raw, state)
		}
	}
	if state := contract.DNSResolverStateFor(""); state != contract.DNSResolverMissing {
		t.Fatalf("DNSResolverStateFor(empty) = %q, want missing", state)
	}
	var zero contract.DNSResolver
	if zero.Valid() || zero.String() != "" || zero.HostPort() != "" {
		t.Fatal("zero DNSResolver must be invalid and print nothing")
	}
	bad := contract.DNSResolver{Addr: zero.Addr, Port: 443, Path: "/dns-query"}
	if bad.Valid() {
		t.Fatal("DNSResolver with an invalid address was Valid")
	}
}

func TestDNSResolverHostnameBounds(t *testing.T) {
	label63 := strings.Repeat("a", 63)
	maxHost := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("b", 61)
	if len(maxHost) != 253 {
		t.Fatalf("maxHost length = %d, want 253", len(maxHost))
	}
	if _, err := contract.ParseDNSResolver("https://" + maxHost + "/dns-query"); err != nil {
		t.Fatalf("253-byte hostname rejected: %v", err)
	}
	longHost := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("b", 62)
	if len(longHost) != 254 {
		t.Fatalf("longHost length = %d, want 254", len(longHost))
	}
	if _, err := contract.ParseDNSResolver("https://" + longHost + "/dns-query"); err == nil {
		t.Fatal("254-byte hostname accepted")
	}
	tooLongLabel := strings.Repeat("a", 64) + ".example"
	if _, err := contract.ParseDNSResolver("https://" + tooLongLabel + "/dns-query"); err == nil {
		t.Fatal("64-byte hostname label accepted")
	}
}

func TestCanonicalDNSResolverPath(t *testing.T) {
	valid := []struct {
		raw  string
		want string
	}{
		{"", "/dns-query"},
		{"/", "/dns-query"},
		{"/dns-query", "/dns-query"},
		{"/dns-query/", "/dns-query/"},
		{"/a/./b", "/a/b"},
		{"/a/../b", "/b"},
		{"/a/.", "/a/"},
		{"/a/./", "/a/"},
		{"/a/..", "/dns-query"},
		{"/a/b/..", "/a/"},
		{"/.", "/dns-query"},
		{"/..", "/dns-query"},
		{"/a/%2e%2e/b", "/a/%2E%2E/b"},
		{"/a/%2e/b", "/a/%2E/b"},
		{"/a%2fb/c", "/a%2Fb/c"},
		{"/dns%2dquery", "/dns%2Dquery"},
		{"/%7euser/", "/%7Euser/"},
		{"/a//b/", "/a//b/"},
		{"/a/../%2E/./b", "/%2E/b"},
	}
	for _, tc := range valid {
		got, err := contract.CanonicalDNSResolverPath(tc.raw)
		if err != nil {
			t.Fatalf("CanonicalDNSResolverPath(%q): %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("CanonicalDNSResolverPath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		again, err := contract.CanonicalDNSResolverPath(got)
		if err != nil || again != got {
			t.Fatalf("CanonicalDNSResolverPath(%q) not idempotent: (%q, %v)", got, again, err)
		}
	}
	invalid := []string{
		"dns-query",
		"/dns query",
		"/dns\\query",
		"/dns?x=1",
		"/dns#frag",
		"/dns%zz",
		"/dns%2",
		"/dns\u00a0query",
		"/dns\nquery",
	}
	for _, raw := range invalid {
		if got, err := contract.CanonicalDNSResolverPath(raw); err == nil {
			t.Fatalf("CanonicalDNSResolverPath(%q) = %q, want rejection", raw, got)
		} else if !errors.Is(err, contract.ErrDNSResolverInvalid) {
			t.Fatalf("CanonicalDNSResolverPath(%q) err = %v", raw, err)
		}
	}
}

func TestDNSResolverServerNameAndPair(t *testing.T) {
	validNames := map[string]string{
		"":                      "",
		"DNS.Example":           "dns.example",
		"xn--bcher-kva.example": "xn--bcher-kva.example",
		"a-b.c0.example":        "a-b.c0.example",
		"123.example":           "123.example",
		"0x7f.example":          "0x7f.example",
	}
	for raw, want := range validNames {
		got, err := contract.ParseDNSResolverServerName(raw)
		if err != nil || got != want {
			t.Fatalf("ParseDNSResolverServerName(%q) = (%q, %v), want %q", raw, got, err, want)
		}
		if err := contract.ValidateDNSResolverServerName(raw); err != nil {
			t.Fatalf("ValidateDNSResolverServerName(%q) = %v", raw, err)
		}
	}
	invalidNames := []string{
		"localhost",
		"example",
		"dns.example.",
		".dns.example",
		"dns..example",
		"-dns.example",
		"dns-.example",
		"dns_bad.example",
		"203.0.113.10",
		"127.1",
		"[2001:db8::1]",
		"2001:db8::1",
		"d\u00fccher.example",
		"\uff21.example",
		"dns%2eexample",
		strings.Repeat("a", 64) + ".example",
		strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 62),
	}
	for _, raw := range invalidNames {
		if got, err := contract.ParseDNSResolverServerName(raw); err == nil {
			t.Fatalf("ParseDNSResolverServerName(%q) = %q, want rejection", raw, got)
		} else if !errors.Is(err, contract.ErrDNSResolverServerNameInvalid) {
			t.Fatalf("ParseDNSResolverServerName(%q) err = %v", raw, err)
		} else if strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "dns.example") || strings.Contains(err.Error(), "203.0.113.10") {
			t.Fatalf("ParseDNSResolverServerName(%q) error echoes value: %v", raw, err)
		}
		if err := contract.ValidateDNSResolverServerName(raw); !errors.Is(err, contract.ErrDNSResolverServerNameInvalid) {
			t.Fatalf("ValidateDNSResolverServerName(%q) = %v", raw, err)
		}
	}

	pairValid := []struct {
		resolver   string
		serverName string
		wantName   string
		hostname   bool
	}{
		{"https://203.0.113.10/dns-query", "", "", false},
		{"https://203.0.113.10/dns-query", "DNS.Example", "dns.example", false},
		{"https://[2001:db8::1]:8443/dns-query", "dns.example", "dns.example", false},
		{"https://dns.example/dns-query", "", "", true},
	}
	for _, tc := range pairValid {
		resolver, name, err := contract.ValidateDNSResolverPair(tc.resolver, tc.serverName)
		if err != nil {
			t.Fatalf("ValidateDNSResolverPair(%q, %q): %v", tc.resolver, tc.serverName, err)
		}
		if !resolver.Valid() || resolver.IsHostname() != tc.hostname || name != tc.wantName {
			t.Fatalf("ValidateDNSResolverPair(%q, %q) = (%+v, %q)", tc.resolver, tc.serverName, resolver, name)
		}
		if got := contract.DNSResolverStateForPair(tc.resolver, tc.serverName); got != contract.DNSResolverConfigured {
			t.Fatalf("DNSResolverStateForPair(%q, %q) = %q, want configured", tc.resolver, tc.serverName, got)
		}
	}
	pairInvalid := []struct {
		resolver   string
		serverName string
	}{
		{"", "dns.example"},
		{"https://dns.example/dns-query", "dns.example"},
		{"https://127.0.0.1/dns-query", "dns.example"},
		{"not a url", ""},
		{"not a url", "dns.example"},
		{"https://203.0.113.10/dns-query", "203.0.113.10"},
		{"https://203.0.113.10/dns-query", "bad_name.example"},
	}
	for _, tc := range pairInvalid {
		if _, _, err := contract.ValidateDNSResolverPair(tc.resolver, tc.serverName); err == nil {
			t.Fatalf("ValidateDNSResolverPair(%q, %q) accepted", tc.resolver, tc.serverName)
		}
		if got := contract.DNSResolverStateForPair(tc.resolver, tc.serverName); got != contract.DNSResolverInvalid {
			t.Fatalf("DNSResolverStateForPair(%q, %q) = %q, want invalid", tc.resolver, tc.serverName, got)
		}
	}
	if got := contract.DNSResolverStateForPair("", ""); got != contract.DNSResolverMissing {
		t.Fatalf("DNSResolverStateForPair(empty, empty) = %q, want missing", got)
	}

	// A resolver change to a hostname while an override is stored is rejected;
	// an IP-to-IP change keeps a valid override.
	if _, _, err := contract.ValidateDNSResolverUpdate("https://dns.example/dns-query", "dns.example"); !errors.Is(err, contract.ErrDNSResolverServerNameInvalid) {
		t.Fatalf("hostname update with stored override err = %v, want ErrDNSResolverServerNameInvalid", err)
	}
	resolver, name, err := contract.ValidateDNSResolverUpdate("https://198.51.100.20/dns-query", "DNS.Example")
	if err != nil || name != "dns.example" || !resolver.Valid() || resolver.IsHostname() {
		t.Fatalf("IP update keeping override = (%+v, %q, %v)", resolver, name, err)
	}
	resolver, name, err = contract.ValidateDNSResolverUpdate("https://198.51.100.20/dns-query", "")
	if err != nil || name != "" || !resolver.Valid() || resolver.IsHostname() {
		t.Fatalf("IP update after hostname = (%+v, %q, %v)", resolver, name, err)
	}
	if _, _, err := contract.ValidateDNSResolverUpdate("https://198.51.100.20/dns-query", "bad_name.example"); !errors.Is(err, contract.ErrDNSResolverServerNameInvalid) {
		t.Fatalf("IP update with invalid stored override err = %v", err)
	}
}

func TestDNSResolverHandConstructedValidation(t *testing.T) {
	addr := netip.MustParseAddr("203.0.113.10")
	valid := contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns-query"}
	if !valid.Valid() || valid.HostPort() != "203.0.113.10:443" {
		t.Fatalf("valid hand-constructed resolver = Valid:%v HostPort:%q", valid.Valid(), valid.HostPort())
	}
	validExplicit := contract.DNSResolver{Addr: addr, Port: 8443, PortExplicit: true, Path: "/custom%2Dpath"}
	if !validExplicit.Valid() || validExplicit.HostPort() != "203.0.113.10:8443" ||
		validExplicit.String() != "https://203.0.113.10:8443/custom%2Dpath" {
		t.Fatalf("valid explicit resolver = Valid:%v HostPort:%q String:%q",
			validExplicit.Valid(), validExplicit.HostPort(), validExplicit.String())
	}

	invalid := []struct {
		name string
		r    contract.DNSResolver
	}{
		{"zero", contract.DNSResolver{}},
		{"path empty", contract.DNSResolver{Addr: addr, Port: 443, Path: ""}},
		{"path slash only", contract.DNSResolver{Addr: addr, Port: 443, Path: "/"}},
		{"path no slash", contract.DNSResolver{Addr: addr, Port: 443, Path: "dns-query"}},
		{"path space", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns query"}},
		{"path unicode space", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns\u00a0query"}},
		{"path control", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns\nquery"}},
		{"path backslash", contract.DNSResolver{Addr: addr, Port: 443, Path: `/dns\query`}},
		{"path query", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns?x=1"}},
		{"path fragment", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns#frag"}},
		{"path bad escape", contract.DNSResolver{Addr: addr, Port: 443, Path: "/dns%zz"}},
		{"port zero", contract.DNSResolver{Addr: addr, Port: 0, Path: "/dns-query"}},
		{"port without explicit flag", contract.DNSResolver{Addr: addr, Port: 8443, Path: "/dns-query"}},
		{"loopback host", contract.DNSResolver{Addr: netip.MustParseAddr("127.0.0.1"), Port: 443, Path: "/dns-query"}},
		{"mapped host", contract.DNSResolver{Addr: netip.MustParseAddr("::ffff:203.0.113.10"), Port: 443, Path: "/dns-query"}},
		{"site-local host", contract.DNSResolver{Addr: netip.MustParseAddr("fec0::1"), Port: 443, Path: "/dns-query"}},
		{"ipv4-compatible host", contract.DNSResolver{Addr: netip.MustParseAddr("::127.0.0.1"), Port: 443, Path: "/dns-query"}},
		{"zoned host", contract.DNSResolver{Addr: netip.MustParseAddr("fe80::1%eth0"), Port: 443, Path: "/dns-query"}},
	}
	for _, tc := range invalid {
		if tc.r.Valid() {
			t.Fatalf("%s: hand-constructed resolver was Valid: %+v", tc.name, tc.r)
		}
		if got := tc.r.String(); got != "" {
			t.Fatalf("%s: String() = %q, want empty", tc.name, got)
		}
		if got := tc.r.HostPort(); got != "" {
			t.Fatalf("%s: HostPort() = %q, want empty (must not mask invalid)", tc.name, got)
		}
	}
}

func TestDNSStatusAndWarningsSanitized(t *testing.T) {
	wantWarnings := map[contract.DNSWarning]string{
		contract.DNSWarningPoolRequiresTun:         "dns_pool_requires_tun",
		contract.DNSWarningPoolUnavailable:         "dns_pool_unavailable",
		contract.DNSWarningPoolUnsupported:         "dns_pool_unsupported",
		contract.DNSWarningResolverMissing:         "dns_resolver_missing",
		contract.DNSWarningResolverInvalid:         "dns_resolver_invalid",
		contract.DNSWarningResolverTLSInvalid:      "dns_resolver_tls_invalid",
		contract.DNSWarningResolverRedirectInvalid: "dns_resolver_redirect_invalid",
		contract.DNSWarningPoolUnapprovedVisible:   "dns_pool_unapproved_visible",
		contract.DNSWarningPoolAllDirect:           "dns_pool_all_direct",
		contract.DNSWarningPoolModeMismatch:        "dns_pool_mode_mismatch",
	}
	for got, want := range wantWarnings {
		if string(got) != want {
			t.Fatalf("DNS warning %q, want %q", got, want)
		}
		if !got.Valid() {
			t.Fatalf("DNS warning %q is not Valid", got)
		}
		if strings.ContainsAny(string(got), ":/?. ") {
			t.Fatalf("DNS warning %q contains non-identifier text", got)
		}
	}
	if len(contract.DNSWarnings()) != len(wantWarnings) ||
		len(contract.DNSReasons()) != len(wantWarnings) {
		t.Fatalf("DNSWarnings() = %v, want all %d identifiers", contract.DNSWarnings(), len(wantWarnings))
	}
	var reason contract.DNSReason = contract.DNSWarningResolverRedirectInvalid
	if !reason.Valid() || contract.SanitizeDNSWarning(reason) != contract.DNSWarningResolverRedirectInvalid {
		t.Fatalf("DNSReason %q must be valid with the new redirect identifier", reason)
	}
	foundRedirect := false
	for _, r := range contract.DNSReasons() {
		if r == contract.DNSWarningResolverRedirectInvalid {
			foundRedirect = true
		}
	}
	if !foundRedirect {
		t.Fatalf("DNSReasons() = %v, missing dns_resolver_redirect_invalid", contract.DNSReasons())
	}
	for _, unknown := range []contract.DNSWarning{
		"https://203.0.113.10/dns-query?q=secret",
		"dns_custom_free_text",
		"",
	} {
		if unknown.Valid() || contract.SanitizeDNSWarning(unknown) != "" {
			t.Fatalf("unknown DNS warning %q was accepted or not dropped", unknown)
		}
	}
	if got := contract.SanitizeDNSWarning(contract.DNSWarningPoolUnavailable); got != contract.DNSWarningPoolUnavailable {
		t.Fatalf("SanitizeDNSWarning(known) = %q", got)
	}

	// The enums stay on the documented vocabulary and unknown actual never
	// collapses to direct.
	for _, want := range []string{"direct", "pool"} {
		if got := contract.DNSMode(want); !got.Valid() {
			t.Fatalf("DNSMode(%q) invalid", want)
		}
	}
	for _, want := range []string{"direct", "pool", "unavailable"} {
		if got := contract.DNSActual(want); !got.Valid() {
			t.Fatalf("DNSActual(%q) invalid", want)
		}
	}
	for _, want := range []string{"off", "applied", "applying", "mismatch", "error"} {
		if got := contract.DNSState(want); !got.Valid() {
			t.Fatalf("DNSState(%q) invalid", want)
		}
	}
	for _, want := range []string{"configured", "missing", "invalid"} {
		if got := contract.DNSResolverState(want); !got.Valid() {
			t.Fatalf("DNSResolverState(%q) invalid", want)
		}
	}
	if got, ok := contract.ParseDNSMode("https://bad.example"); ok || got != contract.DNSModeDirect {
		t.Fatalf("ParseDNSMode(bad) = (%q, %v)", got, ok)
	}

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	good := contract.DNSStatus{
		Desired: contract.DNSModePool, Actual: contract.DNSActualPool,
		State: contract.DNSStateApplied, Resolver: contract.DNSResolverConfigured,
		Since: now, LastError: contract.DNSWarningPoolUnavailable,
	}
	raw, err := json.Marshal(good)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	wantKeys := map[string]bool{
		"desired": true, "actual": true, "state": true, "resolver": true,
		"since": true, "last_error": true,
	}
	for key := range decoded {
		if !wantKeys[key] {
			t.Fatalf("unexpected status.dns field %q in %s", key, raw)
		}
	}
	for key := range wantKeys {
		if _, ok := decoded[key]; !ok {
			t.Fatalf("missing status.dns field %q in %s", key, raw)
		}
	}
	for _, banned := range []string{"warnings", "url", "query", "exit", "domain", "resolver_url"} {
		if strings.Contains(string(raw), `"`+banned+`"`) {
			t.Fatalf("status.dns contains banned key %q: %s", banned, raw)
		}
	}

	zeroSince, err := json.Marshal(contract.DNSStatus{
		Desired: contract.DNSModeDirect, Actual: contract.DNSActualDirect,
		State: contract.DNSStateOff, Resolver: contract.DNSResolverMissing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroSince), `"since"`) {
		t.Fatalf("status.dns serialized a zero since: %s", zeroSince)
	}

	// A defect or hostile payload that stuffs a URL/query into every field is
	// pinned to the fixed vocabulary: unknown actual becomes unavailable, never
	// direct, and the free text is dropped.
	hostile := contract.DNSStatus{
		Desired:   contract.DNSMode("https://203.0.113.10/dns-query?q=canary"),
		Actual:    contract.DNSActual("https://203.0.113.10/dns-query?q=canary"),
		State:     contract.DNSState("https://203.0.113.10/dns-query?q=canary"),
		Resolver:  contract.DNSResolverState("https://203.0.113.10/dns-query?q=canary"),
		LastError: contract.DNSReason("https://203.0.113.10/dns-query?q=canary"),
	}
	got := contract.NormalizeDNSStatus(hostile)
	if got.Desired != contract.DNSModeDirect || got.Actual != contract.DNSActualUnavailable ||
		got.State != contract.DNSStateError || got.Resolver != contract.DNSResolverMissing || got.LastError != "" {
		t.Fatalf("NormalizeDNSStatus(hostile) = %+v", got)
	}
	if got.Normalized() != got {
		t.Fatalf("Normalized() != NormalizeDNSStatus()")
	}
	sanitized, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range []string{"https://", "203.0.113.10", "dns-query", "?", "canary"} {
		if strings.Contains(string(sanitized), canary) {
			t.Fatalf("sanitized status.dns contains %q: %s", canary, sanitized)
		}
	}
}

func TestTunDNSModeCapabilityAndTargets(t *testing.T) {
	values := map[contract.TunDNSMode]string{
		contract.TunDNSDirect:      "direct",
		contract.TunDNSPool:        "pool",
		contract.TunDNSUnavailable: "unavailable",
	}
	for got, want := range values {
		if string(got) != want || !got.Valid() {
			t.Fatalf("TunDNSMode %q, want %q", got, want)
		}
	}
	if got, ok := contract.ParseTunDNSMode("not-a-path"); ok || got != contract.TunDNSUnavailable {
		t.Fatalf("ParseTunDNSMode(bad) = (%q, %v), want unavailable", got, ok)
	}
	if got, ok := contract.ParseTunDNSMode("direct"); !ok || got != contract.TunDNSDirect {
		t.Fatalf("ParseTunDNSMode(direct) = (%q, %v)", got, ok)
	}
	if got := contract.TunDNSModeForActual(contract.DNSActual("unknown")); got != contract.TunDNSUnavailable {
		t.Fatalf("TunDNSModeForActual(unknown) = %q, want unavailable", got)
	}
	if got := contract.TunDNSModeForActual(contract.DNSActualPool); got != contract.TunDNSPool {
		t.Fatalf("TunDNSModeForActual(pool) = %q, want pool", got)
	}
	if got := contract.NormalizeTunDNSMode(contract.TunDNSMode("https://evil.invalid")); got != contract.TunDNSUnavailable {
		t.Fatalf("NormalizeTunDNSMode(unknown) = %q, want unavailable", got)
	}

	if contract.TunHelperCapabilityNone.SupportsDNSThroughPool() {
		t.Fatal("empty helper capability claimed DNS support")
	}
	if !contract.TunHelperCapabilityDNSV1.SupportsDNSThroughPool() {
		t.Fatal("dns-v1 capability did not report DNS support")
	}
	if contract.TunHelperCapability("dns-v2").SupportsDNSThroughPool() {
		t.Fatal("unknown helper capability claimed DNS support")
	}

	validTargets := map[string]string{
		"127.0.0.1:53":   "127.0.0.1:53",
		"127.0.0.1:5353": "127.0.0.1:5353",
		"[::1]:53":       "[::1]:53",
		"[::1]:00053":    "[::1]:53",
	}
	for raw, want := range validTargets {
		got, ok := contract.NormalizeLoopbackTarget(raw)
		if !ok || got != want {
			t.Fatalf("NormalizeLoopbackTarget(%q) = (%q, %v), want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{
		"", "localhost:53", "192.168.1.1:53", "0.0.0.0:53", "[::]:53",
		"127.0.0.1", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:abc",
		"[::1%lo]:53", "[::ffff:127.0.0.1]:53", "https://127.0.0.1:53",
	} {
		if got, ok := contract.NormalizeLoopbackTarget(raw); ok {
			t.Fatalf("NormalizeLoopbackTarget(%q) = %q, want rejection", raw, got)
		}
	}

	if !(contract.TunDNSSettings{Mode: contract.DNSModeDirect}).Valid() {
		t.Fatal("direct DNS settings without target should be valid")
	}
	if !(contract.TunDNSSettings{Mode: contract.DNSModePool, Target: "127.0.0.1:5353"}).Valid() {
		t.Fatal("pool DNS settings with loopback target should be valid")
	}
	for _, bad := range []contract.TunDNSSettings{
		{Mode: contract.DNSModePool},
		{Mode: contract.DNSModeDirect, Target: "192.168.1.1:53"},
		{Mode: contract.DNSMode("unavailable"), Target: "127.0.0.1:5353"},
		{Mode: contract.DNSModePool, Target: "127.0.0.1:0"},
	} {
		if bad.Valid() {
			t.Fatalf("TunDNSSettings%+v was accepted", bad)
		}
	}
}
