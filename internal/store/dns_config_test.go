package store

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"routelatch/internal/contract"
)

// TestDNSConfigOldAndInvalidLoad pins §12.2/§12.8: the additive DNS config
// fields decode to false/empty on an old config, schema_version stays 2, and
// the store loads a persisted missing or invalid resolver instead of rejecting
// the file. Validation belongs to the config set/dns on boundaries.
func TestDNSConfigOldAndInvalidLoad(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	old := `{"schema_version":2,"http_listen":"127.0.0.1:8317","socks_listen":"127.0.0.1:8318","log_level":"info"}`
	writeConfigFile(t, s, old)
	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatalf("load old config: %v", err)
	}
	if snap.Config.DNSViaPool || snap.Config.DNSResolver != "" || snap.Config.DNSResolverServerName != "" {
		t.Fatalf("old config DNS fields = (%v, %q, %q), want false/empty/empty",
			snap.Config.DNSViaPool, snap.Config.DNSResolver, snap.Config.DNSResolverServerName)
	}
	if snap.Config.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("schema_version = %d, want %d", snap.Config.SchemaVersion, contract.SchemaVersionCurrent)
	}
	onDisk, err := os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != old {
		t.Fatalf("load rewrote old config: %s", onDisk)
	}

	cases := []struct {
		raw        string
		resolver   string
		serverName string
		state      contract.DNSResolverState
	}{
		{`{"schema_version":2,"dns_via_pool":true}`, "", "", contract.DNSResolverMissing},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"http://203.0.113.10/dns-query"}`, "http://203.0.113.10/dns-query", "", contract.DNSResolverInvalid},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"https://dns.example/dns-query?token=secret"}`, "https://dns.example/dns-query?token=secret", "", contract.DNSResolverInvalid},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"not a url"}`, "not a url", "", contract.DNSResolverInvalid},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"https://127.0.0.1/dns-query"}`, "https://127.0.0.1/dns-query", "", contract.DNSResolverInvalid},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"https://203.0.113.10/dns-query","dns_resolver_server_name":"dns.example"}`, "https://203.0.113.10/dns-query", "dns.example", contract.DNSResolverConfigured},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver":"https://dns.example/dns-query","dns_resolver_server_name":"dns.example"}`, "https://dns.example/dns-query", "dns.example", contract.DNSResolverInvalid},
		{`{"schema_version":2,"dns_via_pool":true,"dns_resolver_server_name":"bad name"}`, "", "bad name", contract.DNSResolverInvalid},
	}
	for _, tc := range cases {
		s := newTestStore(t)
		writeConfigFile(t, s, tc.raw)
		snap, err := s.Load(ctx)
		if err != nil {
			t.Fatalf("load config %s: %v", tc.raw, err)
		}
		if !snap.Config.DNSViaPool || snap.Config.DNSResolver != tc.resolver || snap.Config.DNSResolverServerName != tc.serverName {
			t.Fatalf("loaded config %s = via_pool %v resolver %q server_name %q",
				tc.raw, snap.Config.DNSViaPool, snap.Config.DNSResolver, snap.Config.DNSResolverServerName)
		}
		if state := contract.DNSResolverStateForPair(snap.Config.DNSResolver, snap.Config.DNSResolverServerName); state != tc.state {
			t.Fatalf("loaded config %s pair state = %q, want %q", tc.raw, state, tc.state)
		}
		if snap.Config.SchemaVersion != contract.SchemaVersionCurrent {
			t.Fatalf("schema_version = %d, want %d", snap.Config.SchemaVersion, contract.SchemaVersionCurrent)
		}
		// The store preserves the persisted text so status can classify the
		// resolver as missing/invalid instead of losing it.
		onDisk, err := os.ReadFile(s.Paths().Config)
		if err != nil {
			t.Fatal(err)
		}
		if string(onDisk) != tc.raw {
			t.Fatalf("load rewrote config: %s", onDisk)
		}
	}
}

// TestDNSConfigWriteShape pins §12.2: dns_via_pool is always emitted like
// tun_enabled, dns_resolver is omitted when empty and round-trips when set.
func TestDNSConfigWriteShape(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSViaPool = false
		cfg.DNSResolver = ""
		cfg.DNSResolverServerName = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if value, present := stored["dns_via_pool"]; !present || value != false {
		t.Fatalf("stored config = %s, want explicit dns_via_pool=false", raw)
	}
	if _, present := stored["dns_resolver"]; present {
		t.Fatalf("stored config = %s, want dns_resolver omitted when empty", raw)
	}
	if _, present := stored["dns_resolver_server_name"]; present {
		t.Fatalf("stored config = %s, want dns_resolver_server_name omitted when empty", raw)
	}
	if stored["schema_version"] != float64(contract.SchemaVersionCurrent) {
		t.Fatalf("stored config = %s, want schema_version %d", raw, contract.SchemaVersionCurrent)
	}

	const resolver = "https://203.0.113.10:8443/custom"
	const serverName = "dns.example"
	snap, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSViaPool = true
		cfg.DNSResolver = resolver
		cfg.DNSResolverServerName = serverName
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Config.DNSViaPool || snap.Config.DNSResolver != resolver || snap.Config.DNSResolverServerName != serverName {
		t.Fatalf("mutated config = (%v, %q, %q)", snap.Config.DNSViaPool, snap.Config.DNSResolver, snap.Config.DNSResolverServerName)
	}
	raw, err = os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored["dns_via_pool"] != true || stored["dns_resolver"] != resolver || stored["dns_resolver_server_name"] != serverName {
		t.Fatalf("stored config = %s", raw)
	}
	reloaded, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Config.DNSViaPool || reloaded.Config.DNSResolver != resolver || reloaded.Config.DNSResolverServerName != serverName {
		t.Fatalf("reloaded config = (%v, %q, %q)", reloaded.Config.DNSViaPool, reloaded.Config.DNSResolver, reloaded.Config.DNSResolverServerName)
	}
	cleared, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSResolverServerName = ""
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Config.DNSResolverServerName != "" || cleared.Config.DNSResolver != resolver {
		t.Fatalf("cleared config = (%q, %q)", cleared.Config.DNSResolver, cleared.Config.DNSResolverServerName)
	}
	raw, err = os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	var clearedStored map[string]any
	if err := json.Unmarshal(raw, &clearedStored); err != nil {
		t.Fatal(err)
	}
	if _, present := clearedStored["dns_resolver_server_name"]; present {
		t.Fatalf("stored config = %s, want dns_resolver_server_name omitted after clear", raw)
	}
}

// TestDNSBackupRestoreLeavesConfigUntouched pins §12.2/§12.8: the backup
// envelope covers State only, contains no resolver URL/query, and restoring a
// state backup leaves live Config (dns_via_pool/dns_resolver) untouched.
func TestDNSBackupRestoreLeavesConfigUntouched(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	const oldResolver = "https://203.0.113.10/dns-query"
	const serverName = "dns.example"
	if _, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSViaPool = true
		cfg.DNSResolver = oldResolver
		cfg.DNSResolverServerName = serverName
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutate(ctx, func(st *contract.State) error {
		st.PolicyVersion++
		st.Mode = contract.ModeDirectAll
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := s.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	backupRaw, err := os.ReadFile(ref.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{oldResolver, serverName, "203.0.113.10", "dns-query", `"dns_resolver"`, `"dns_resolver_server_name"`, `"dns_via_pool"`} {
		if strings.Contains(string(backupRaw), banned) {
			t.Fatalf("backup contains resolver/config material %q: %s", banned, backupRaw)
		}
	}

	const newResolver = "https://198.51.100.20/custom"
	const newServerName = "other.example"
	if _, err := s.MutateConfig(ctx, func(cfg *contract.Config) error {
		cfg.DNSViaPool = false
		cfg.DNSResolver = newResolver
		cfg.DNSResolverServerName = newServerName
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	configBefore, err := os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := s.Restore(ctx, ref)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.State.Mode != contract.ModeDirectAll {
		t.Fatalf("restored state mode = %q, want all-direct", restored.State.Mode)
	}
	if restored.Config.DNSViaPool || restored.Config.DNSResolver != newResolver || restored.Config.DNSResolverServerName != newServerName {
		t.Fatalf("restore changed live config: (%v, %q, %q)",
			restored.Config.DNSViaPool, restored.Config.DNSResolver, restored.Config.DNSResolverServerName)
	}
	configAfter, err := os.ReadFile(s.Paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	if string(configAfter) != string(configBefore) {
		t.Fatalf("restore rewrote live config: before=%s after=%s", configBefore, configAfter)
	}
	stateRaw, err := os.ReadFile(s.Paths().State)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{newResolver, newServerName, "198.51.100.20", "dns-query", `"dns_resolver"`, `"dns_resolver_server_name"`, `"dns_via_pool"`} {
		if strings.Contains(string(stateRaw), banned) {
			t.Fatalf("state contains resolver/config material %q: %s", banned, stateRaw)
		}
	}
}
