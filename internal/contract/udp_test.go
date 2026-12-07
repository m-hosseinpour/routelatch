package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"routelatch/internal/contract"
)

// TestParseUDPMode pins the addendum to docs/contracts.md §11.2: three exact
// values, on-block default, and never a silent off/direct for bad input.
func TestParseUDPMode(t *testing.T) {
	cases := []struct {
		raw   string
		want  contract.UDPMode
		valid bool
	}{
		{"off", contract.UDPModeOff, true},
		{"on-block", contract.UDPModeOnBlock, true},
		{"on-fallback", contract.UDPModeOnFallback, true},
		{"", contract.UDPModeOnBlock, false},
		{"direct", contract.UDPModeOnBlock, false},
		{"proxy", contract.UDPModeOnBlock, false},
		{"ON-BLOCK", contract.UDPModeOnBlock, false},
		{"on_block", contract.UDPModeOnBlock, false},
		{" on-block", contract.UDPModeOnBlock, false},
		{"true", contract.UDPModeOnBlock, false},
	}
	for _, tc := range cases {
		got, valid := contract.ParseUDPMode(tc.raw)
		if got != tc.want || valid != tc.valid {
			t.Fatalf("ParseUDPMode(%q) = (%q, %v), want (%q, %v)", tc.raw, got, valid, tc.want, tc.valid)
		}
		if !valid && got == contract.UDPModeOff {
			t.Fatalf("ParseUDPMode(%q) resolved to off; invalid input must stay on-block", tc.raw)
		}
		if got.Valid() != tc.want.Valid() {
			t.Fatalf("UDPMode(%q).Valid() = %v, want %v", got, got.Valid(), tc.want.Valid())
		}
	}
	if contract.DefaultUDPMode != contract.UDPModeOnBlock {
		t.Fatalf("default udp mode = %q, want on-block", contract.DefaultUDPMode)
	}
	modes := contract.UDPModes()
	if len(modes) != 3 || modes[0] != contract.UDPModeOff ||
		modes[1] != contract.UDPModeOnBlock || modes[2] != contract.UDPModeOnFallback {
		t.Fatalf("UDPModes() = %v, want off, on-block, on-fallback", modes)
	}
}

// TestUDPConfigRoundTrip pins §11.2: udp_mode is additive, always emitted and
// does not move schema_version.
func TestUDPConfigRoundTrip(t *testing.T) {
	raw := []byte(`{"schema_version":2,"http_listen":"127.0.0.1:8317","socks_listen":"127.0.0.1:8318","log_level":"info","udp_mode":"on-fallback"}`)
	var cfg contract.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.UDPMode != contract.UDPModeOnFallback {
		t.Fatalf("udp_mode = %q, want on-fallback", cfg.UDPMode)
	}
	if cfg.SchemaVersion != contract.SchemaVersionCurrent {
		t.Fatalf("schema_version = %d, want %d", cfg.SchemaVersion, contract.SchemaVersionCurrent)
	}

	for _, mode := range contract.UDPModes() {
		encoded, err := json.Marshal(contract.Config{SchemaVersion: contract.SchemaVersionCurrent, UDPMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded["udp_mode"] != string(mode) {
			t.Fatalf("config JSON = %s, want explicit udp_mode=%q", encoded, mode)
		}
		if decoded["schema_version"] != float64(contract.SchemaVersionCurrent) {
			t.Fatalf("config JSON = %s, schema_version must stay %d", encoded, contract.SchemaVersionCurrent)
		}
	}

	// The field has no omitempty: even the zero value is written explicitly.
	encoded, err := json.Marshal(contract.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, present := decoded["udp_mode"]; !present {
		t.Fatalf("config JSON = %s, want udp_mode always emitted", encoded)
	}
	if _, present := decoded["udp_failover"]; present {
		t.Fatalf("config JSON = %s, want udp_failover omitted when false", encoded)
	}
	encoded, err = json.Marshal(contract.Config{SchemaVersion: contract.SchemaVersionCurrent, UDPFailover: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["udp_failover"] != true || decoded["schema_version"] != float64(contract.SchemaVersionCurrent) {
		t.Fatalf("config JSON = %s, want udp_failover true and schema unchanged", encoded)
	}
}

// TestUDPIdentifiersStable pins the identifiers later units and A18 consume.
func TestUDPIdentifiersStable(t *testing.T) {
	if contract.ConnSOCKS5UDP != "socks5_udp" {
		t.Fatalf("ConnSOCKS5UDP = %q", contract.ConnSOCKS5UDP)
	}
	capabilities := map[contract.UDPCapability]string{
		contract.UDPCapabilityUnknown:   "unknown",
		contract.UDPCapabilityCapable:   "capable",
		contract.UDPCapabilityIncapable: "incapable",
	}
	for got, want := range capabilities {
		if string(got) != want {
			t.Fatalf("capability %q, want %q", got, want)
		}
	}
	warnings := map[contract.UDPWarning]string{
		contract.UDPWarningDirect:           "udp_direct",
		contract.UDPWarningDirectUnexpected: "udp_direct_unexpected",
		contract.UDPWarningDirectFallback:   "udp_direct_fallback",
		contract.UDPWarningDirectEngineDown: "udp_direct_engine_down",
		contract.UDPWarningBlocked:          "udp_blocked",
		contract.UDPWarningTunBlocked:       "tun_udp_blocked",
		contract.UDPWarningTunModeMismatch:  "tun_udp_mode_mismatch",
		contract.UDPWarningModeInvalid:      "udp_mode_invalid",
		contract.UDPWarningModeMigrated:     "udp_mode_migrated",
		contract.UDPWarningUnapprovedDirect: "udp_unapproved_direct",
		contract.UDPWarningECHIPOnly:        "udp_ech_ip_only",
		contract.UDPWarningFailoverUsed:     "udp_failover_used",
	}
	for got, want := range warnings {
		if string(got) != want {
			t.Fatalf("warning %q, want %q", got, want)
		}
	}
	if len(contract.UDPWarnings()) != len(warnings) {
		t.Fatalf("UDPWarnings() = %v, want all %d identifiers", contract.UDPWarnings(), len(warnings))
	}
	engine := map[contract.UDPCounter]string{
		contract.UDPCounterBlockedPool:           "blocked_pool",
		contract.UDPCounterBlockedCapability:     "blocked_capability",
		contract.UDPCounterBlockedPayload:        "blocked_payload",
		contract.UDPCounterBlockedDirectRejected: "blocked_direct_rejected",
		contract.UDPCounterBlockedFrag:           "blocked_frag",
		contract.UDPCounterPolicyFallbacks:       "policy_fallbacks",
		contract.UDPCounterFailoverAttempts:      "failover_attempts",
		contract.UDPCounterFailoverSuccess:       "failover_success",
		contract.UDPCounterFailoverRefused:       "failover_refused",
	}
	for got, want := range engine {
		if string(got) != want {
			t.Fatalf("counter %q, want %q", got, want)
		}
	}
	if len(contract.EngineUDPCounters()) != len(engine) {
		t.Fatalf("EngineUDPCounters() = %v", contract.EngineUDPCounters())
	}
	tun := map[contract.UDPCounter]string{
		contract.UDPCounterBlockedEngineDown: "blocked_engine_down",
		contract.UDPCounterFlushedFlows:      "flushed_flows",
		contract.UDPCounterDroppedCaps:       "dropped_caps",
	}
	for got, want := range tun {
		if string(got) != want {
			t.Fatalf("counter %q, want %q", got, want)
		}
	}
	if len(contract.TunServiceUDPCounters()) != len(tun) {
		t.Fatalf("TunServiceUDPCounters() = %v", contract.TunServiceUDPCounters())
	}

	limits := map[string][2]int64{
		"UDPPayloadIPv4":            {contract.UDPPayloadIPv4, 1472},
		"UDPPayloadIPv6":            {contract.UDPPayloadIPv6, 1452},
		"UDPFlowQueueDepth":         {contract.UDPFlowQueueDepth, 64},
		"MaxUDPFlows":               {contract.MaxUDPFlows, 2048},
		"MaxUDPFlowsPerAssociation": {contract.MaxUDPFlowsPerAssociation, 256},
		"MaxUDPAssociationsPerPeer": {contract.MaxUDPAssociationsPerPeer, 512},
		"UDPCapabilityCacheEntries": {contract.UDPCapabilityCacheEntries, 256},
		"UDPFlowIdleTimeout":        {int64(contract.UDPFlowIdleTimeout / time.Second), 120},
		"UDPCapabilityCacheTTL":     {int64(contract.UDPCapabilityCacheTTL / time.Minute), 30},
	}
	for name, pair := range limits {
		if pair[0] != pair[1] {
			t.Fatalf("%s = %d, want %d", name, pair[0], pair[1])
		}
	}
}
