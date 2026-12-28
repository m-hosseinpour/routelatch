package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"

	"routelatch/internal/contract"
)

// cliDNSRuntime is the in-process TUN control seam for the CLI tests. With
// legacy=true it advertises no DNS capability, so control must refuse the pool
// DNS wish fail-closed.
type cliDNSRuntime struct {
	mu               sync.Mutex
	status           contract.TunStatus
	legacy           bool
	configureCalls   int
	lastConfigureDNS *contract.TunDNSSettings
}

func newCLIDNSRuntime(state contract.TunState) *cliDNSRuntime {
	st := contract.TunStatus{
		State: state, Helper: contract.TunHelperInstalled,
		SocksAddress: "127.0.0.1:8318", DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, UDPView: &contract.TunUDPView{
			Mode: contract.UDPModeOnBlock, Route: contract.TunUDPRouteBlocked,
			State: contract.TunUDPStateApplied,
		},
	}
	if state == contract.TunOn {
		st.Desired = true
	}
	rt := &cliDNSRuntime{status: st}
	return rt
}

func (f *cliDNSRuntime) Status(context.Context) (contract.TunStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status
	if !f.legacy && st.DNSCapability == "" {
		st.DNSCapability = contract.TunHelperCapabilityDNSV1
	}
	return st, nil
}

func (f *cliDNSRuntime) Enable(ctx context.Context) error { return f.EnableWithDNS(ctx, nil) }

func (f *cliDNSRuntime) EnableWithDNS(_ context.Context, dns *contract.TunDNSSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.State = contract.TunOn
	f.status.Desired = true
	if dns != nil && dns.Mode == contract.DNSModePool {
		f.status.DNS = contract.TunDNSPool
	} else {
		f.status.DNS = contract.TunDNSDirect
	}
	return nil
}

func (f *cliDNSRuntime) Disable(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status.State = contract.TunOff
	f.status.Desired = false
	f.status.DNS = contract.TunDNSDirect
	return nil
}

func (f *cliDNSRuntime) ConfigureWithDNS(_ context.Context, mode contract.UDPMode, dns *contract.TunDNSSettings) (contract.TunUDPView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.configureCalls++
	if dns != nil {
		copy := *dns
		f.lastConfigureDNS = &copy
		if dns.Mode == contract.DNSModePool {
			f.status.DNS = contract.TunDNSPool
		} else {
			f.status.DNS = contract.TunDNSDirect
		}
	}
	view := contract.TunUDPView{Mode: mode, Route: contract.TunUDPRouteForMode(mode), State: contract.TunUDPStateApplied}
	f.status.UDPView = &view
	return view, nil
}

func runCLIHumanDNS(t *testing.T, dir string, args ...string) cliResult {
	t.Helper()
	var out, errOut bytes.Buffer
	full := append([]string{"--data-dir", dir}, args...)
	code := Execute(context.Background(), full, &out, &errOut)
	return cliResult{code: code, stdout: out.String(), stderr: errOut.String()}
}

func TestCLIDNSStatusConfigResolverAndWarnings(t *testing.T) {
	const resolver = "https://203.0.113.10:8443/doh-r16i1e-canary"
	rt := newCLIDNSRuntime(contract.TunOff)
	dir := startInProcessWithTun(t, rt)

	// Default: direct DNS, missing resolver, no warnings, {dns,warnings} only.
	status := runCLI(t, dir, "dns", "status")
	if status.code != 0 || !status.env.OK || status.env.Command != "dns status" || status.env.SchemaVersion != 1 {
		t.Fatalf("dns status = %+v (code %d, stderr %s)", status.env, status.code, status.stderr)
	}
	data := tunData(t, status)
	if len(data) != 2 {
		t.Fatalf("dns status keys = %v, want exactly dns/warnings", data)
	}
	if _, leaked := data["dns"].(map[string]any)["warnings"]; leaked {
		t.Fatalf("dns status nested dns.warnings: %v", data["dns"])
	}
	dnsObj := data["dns"].(map[string]any)
	if dnsObj["desired"] != "direct" || dnsObj["actual"] != "direct" ||
		dnsObj["state"] != "off" || dnsObj["resolver"] != "missing" {
		t.Fatalf("default dns = %v", dnsObj)
	}
	if warnings, _ := data["warnings"].([]any); len(warnings) != 0 {
		t.Fatalf("default DNS warnings = %v", data["warnings"])
	}

	// dns on without a resolver is a usage/invalid error, never a silent
	// direct result, and echoes no URL.
	noResolver := runCLI(t, dir, "dns", "on")
	if noResolver.code != int(contract.ExitUsage) || noResolver.env.OK ||
		noResolver.env.Error == nil || noResolver.env.Error.Kind != contract.InvalidDestination {
		t.Fatalf("dns on without resolver = %+v (code %d)", noResolver.env, noResolver.code)
	}
	if strings.Contains(noResolver.stdout+noResolver.stderr, "https://") {
		t.Fatalf("dns on error echoed a URL: %s %s", noResolver.stdout, noResolver.stderr)
	}
	humanNoResolver := runCLIHumanDNS(t, dir, "dns", "on")
	if humanNoResolver.code != int(contract.ExitUsage) || !strings.Contains(humanNoResolver.stderr, "dns.resolver") ||
		strings.Contains(humanNoResolver.stdout+humanNoResolver.stderr, "https://") {
		t.Fatalf("human dns on without resolver = %+v", humanNoResolver)
	}

	// Malformed resolver URLs fail validation without echoing input.
	for _, bad := range []string{
		"https://localhost/dns-query",
		resolver + "?x=1",
		"http://203.0.113.10/dns-query",
		"https://user@203.0.113.10/dns-query",
	} {
		got := runCLI(t, dir, "config", "set", "dns.resolver", bad)
		if got.code != int(contract.ExitUsage) || got.env.OK || got.env.Error == nil ||
			got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("config set bad resolver %q = %+v (code %d)", bad, got.env, got.code)
		}
		if strings.Contains(got.stdout+got.stderr, bad) {
			t.Fatalf("rejected resolver %q was echoed: %s %s", bad, got.stdout, got.stderr)
		}
	}

	set := runCLI(t, dir, "config", "set", "dns.resolver", resolver)
	if set.code != 0 || !set.env.OK || set.env.Command != "config set" {
		t.Fatalf("config set dns.resolver = %+v (code %d)", set.env, set.code)
	}
	setData := tunData(t, set)
	values, _ := setData["values"].(map[string]any)
	if _, leaked := values["dns_resolver"]; leaked {
		t.Fatalf("config set JSON included dns_resolver: %v", values)
	}
	if values["dns_via_pool"] != false {
		t.Fatalf("config set values = %v", values)
	}
	if notice, _ := setData["notice"].(string); notice == "" {
		t.Fatal("config set dns.resolver returned no notice")
	}

	// config get is the only command that displays the resolver URL.
	get := runCLI(t, dir, "config", "get")
	if get.code != 0 || !get.env.OK {
		t.Fatalf("config get = %+v (code %d)", get.env, get.code)
	}
	getValues, _ := tunData(t, get)["values"].(map[string]any)
	if getValues["dns_resolver"] != resolver || getValues["dns_via_pool"] != false {
		t.Fatalf("config get values = %v", getValues)
	}
	humanGet := runCLIHumanDNS(t, dir, "config", "get")
	if humanGet.code != 0 || !strings.Contains(humanGet.stdout, "dns_resolver: "+resolver) ||
		!strings.Contains(humanGet.stdout, "dns_via_pool: no") {
		t.Fatalf("human config get = %+v", humanGet)
	}
	humanSet := runCLIHumanDNS(t, dir, "config", "set", "dns.resolver", resolver)
	if humanSet.code != 0 || strings.Contains(humanSet.stdout+humanSet.stderr, resolver) {
		t.Fatalf("human config set echoed the resolver URL: %+v", humanSet)
	}

	// An unrelated config set must not disclose the stored resolver through
	// its JSON values either; only config get keeps that documented exception.
	logSet := runCLI(t, dir, "config", "set", "log_level", "debug")
	if logSet.code != 0 || !logSet.env.OK {
		t.Fatalf("config set log_level = %+v (code %d)", logSet.env, logSet.code)
	}
	logValues, _ := tunData(t, logSet)["values"].(map[string]any)
	if _, leaked := logValues["dns_resolver"]; leaked {
		t.Fatalf("config set log_level JSON included dns_resolver: %v", logValues)
	}
	if logValues["log_level"] != "debug" {
		t.Fatalf("config set log_level values = %v", logValues)
	}
	getAfter := runCLI(t, dir, "config", "get")
	if getAfter.code != 0 || !getAfter.env.OK {
		t.Fatalf("config get after log_level = %+v (code %d)", getAfter.env, getAfter.code)
	}
	afterValues, _ := tunData(t, getAfter)["values"].(map[string]any)
	if afterValues["dns_resolver"] != resolver {
		t.Fatalf("config get stopped showing the resolver: %v", afterValues)
	}

	// dns_via_pool cannot be set directly.
	if got := runCLI(t, dir, "config", "set", "dns_via_pool", "on"); got.code != int(contract.ExitUsage) ||
		got.env.Error == nil || got.env.Error.Kind != contract.InvalidDestination {
		t.Fatalf("config set dns_via_pool = %+v (code %d)", got.env, got.code)
	}

	// status carries the authoritative dns object and mirrors status.tun.dns;
	// the resolver URL appears nowhere in status/dns status/doctor output.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"status json", []string{"--json", "--data-dir", dir, "status"}},
		{"status text", []string{"--data-dir", dir, "status"}},
		{"dns status json", []string{"--json", "--data-dir", dir, "dns", "status"}},
		{"dns status text", []string{"--data-dir", dir, "dns", "status"}},
		{"tun status", []string{"--json", "--data-dir", dir, "tun", "status"}},
		{"doctor", []string{"--json", "--data-dir", dir, "doctor"}},
	} {
		var out, errOut bytes.Buffer
		code := Execute(context.Background(), tc.args, &out, &errOut)
		if code != 0 {
			t.Fatalf("%s exit = %d (%s)", tc.name, code, errOut.String())
		}
		if strings.Contains(out.String()+errOut.String(), resolver) ||
			strings.Contains(out.String()+errOut.String(), "203.0.113.10") {
			t.Fatalf("%s leaked the resolver: %s %s", tc.name, out.String(), errOut.String())
		}
	}

	// A valid resolver with TUN off stores the wish, reports direct/off and
	// surfaces dns_pool_requires_tun only through top-level warnings.
	on := runCLI(t, dir, "dns", "on")
	if on.code != 0 || !on.env.OK || on.env.Command != "dns on" {
		t.Fatalf("dns on = %+v (code %d, stderr %s)", on.env, on.code, on.stderr)
	}
	onData := tunData(t, on)
	onDNS := onData["dns"].(map[string]any)
	if onDNS["desired"] != "pool" || onDNS["actual"] != "direct" ||
		onDNS["state"] != "off" || onDNS["resolver"] != "configured" {
		t.Fatalf("dns on TUN off = %v", onDNS)
	}
	if _, leaked := onDNS["warnings"]; leaked {
		t.Fatalf("dns on nested dns.warnings: %v", onDNS)
	}
	if warnings, _ := onData["warnings"].([]any); len(warnings) != 1 || warnings[0] != "dns_pool_requires_tun" {
		t.Fatalf("dns on warnings = %v", onData["warnings"])
	}

	after := runCLI(t, dir, "status")
	afterData := tunData(t, after)
	if afterData["dns"].(map[string]any)["desired"] != "pool" ||
		afterData["dns"].(map[string]any)["actual"] != "direct" ||
		afterData["dns"].(map[string]any)["state"] != "off" {
		t.Fatalf("status dns after on = %v", afterData["dns"])
	}
	if _, leaked := afterData["dns"].(map[string]any)["warnings"]; leaked {
		t.Fatalf("status dns has nested warnings: %v", afterData["dns"])
	}
	if tunObj := afterData["tun"].(map[string]any); tunObj["dns"] != "direct" {
		t.Fatalf("status.tun.dns = %v, want direct mirror", tunObj["dns"])
	}
	foundWarning := false
	for _, raw := range afterData["warnings"].([]any) {
		if raw == "dns_pool_requires_tun" {
			foundWarning = true
		}
	}
	if !foundWarning {
		t.Fatalf("status warnings missing dns_pool_requires_tun: %v", afterData["warnings"])
	}

	humanDNS := runCLIHumanDNS(t, dir, "dns", "status")
	if humanDNS.code != 0 || !strings.Contains(humanDNS.stdout, "dns: direct (desired: pool, state: off, resolver: configured)") ||
		!strings.Contains(humanDNS.stderr, "warning: dns_pool_requires_tun") {
		t.Fatalf("human dns status = %+v", humanDNS)
	}
	if strings.Contains(humanDNS.stdout+humanDNS.stderr, resolver) {
		t.Fatalf("human dns status leaked resolver: %+v", humanDNS)
	}
	humanStatus := runCLIHumanDNS(t, dir, "status")
	if humanStatus.code != 0 || !strings.Contains(humanStatus.stdout, "dns: direct (desired: pool, state: off, resolver: configured)") {
		t.Fatalf("human status = %+v", humanStatus)
	}

	// dns off always succeeds and restores the phase-one direct state.
	for i := 0; i < 2; i++ {
		off := runCLI(t, dir, "dns", "off")
		if off.code != 0 || !off.env.OK || off.env.Command != "dns off" {
			t.Fatalf("dns off #%d = %+v (code %d)", i, off.env, off.code)
		}
		offDNS := tunData(t, off)["dns"].(map[string]any)
		if offDNS["desired"] != "direct" || offDNS["actual"] != "direct" || offDNS["state"] != "off" {
			t.Fatalf("dns off #%d data = %v", i, offDNS)
		}
		if warnings, _ := tunData(t, off)["warnings"].([]any); len(warnings) != 0 {
			t.Fatalf("dns off #%d warnings = %v", i, tunData(t, off)["warnings"])
		}
	}
}

func TestCLIDNSOnWithTunOnAndWarnings(t *testing.T) {
	const resolver = "https://203.0.113.10/doh-applied"
	rt := newCLIDNSRuntime(contract.TunOn)
	dir := startInProcessWithTun(t, rt)
	if got := runCLI(t, dir, "config", "set", "dns.resolver", resolver); got.code != 0 {
		t.Fatalf("config set resolver = %+v", got.env)
	}

	on := runCLI(t, dir, "dns", "on")
	if on.code != 0 || !on.env.OK {
		t.Fatalf("dns on TUN on = %+v (code %d)", on.env, on.code)
	}
	data := tunData(t, on)
	dnsObj := data["dns"].(map[string]any)
	// The fixture pool is empty, so TUN-on pool DNS fails closed as unavailable
	// rather than claiming direct or an applied pool path.
	if dnsObj["desired"] != "pool" || dnsObj["actual"] != "unavailable" || dnsObj["state"] != "error" ||
		dnsObj["resolver"] != "configured" {
		t.Fatalf("dns on TUN on = %v", dnsObj)
	}
	warnings, _ := data["warnings"].([]any)
	foundUnapproved, foundUnavailable := false, false
	for _, raw := range warnings {
		switch raw {
		case "dns_pool_unapproved_visible":
			foundUnapproved = true
		case "dns_pool_unavailable":
			foundUnavailable = true
		case "dns_pool_requires_tun":
			t.Fatalf("TUN-on DNS reported requires_tun: %v", warnings)
		}
	}
	if !foundUnapproved || !foundUnavailable {
		t.Fatalf("targeted empty-pool DNS warnings = %v", warnings)
	}
	rt.mu.Lock()
	calls := rt.configureCalls
	rt.mu.Unlock()
	if calls == 0 {
		t.Fatal("dns on TUN on did not configure the TUN DNS path")
	}
	status := runCLI(t, dir, "status")
	statusData := tunData(t, status)
	if statusData["dns"].(map[string]any)["actual"] != "unavailable" ||
		statusData["tun"].(map[string]any)["dns"] != "unavailable" {
		t.Fatalf("status after TUN-on dns = dns %v tun %v", statusData["dns"], statusData["tun"])
	}

	// all-direct keeps pool DNS with the visible warning; an empty pool fails
	// closed (unavailable/error), never direct.
	if got := runCLI(t, dir, "mode", "all-direct"); got.code != 0 {
		t.Fatalf("mode all-direct = %+v", got.env)
	}
	status = runCLI(t, dir, "status")
	allDirectData := tunData(t, status)
	allWarnings, _ := allDirectData["warnings"].([]any)
	foundAllDirect, foundUnavailable := false, false
	for _, raw := range allWarnings {
		switch raw {
		case "dns_pool_all_direct":
			foundAllDirect = true
		case "dns_pool_unavailable":
			foundUnavailable = true
		}
	}
	if !foundAllDirect || !foundUnavailable {
		t.Fatalf("all-direct empty-pool DNS warnings = %v", allWarnings)
	}
	dnsAll := allDirectData["dns"].(map[string]any)
	if dnsAll["desired"] != "pool" || dnsAll["actual"] != "unavailable" || dnsAll["state"] != "error" {
		t.Fatalf("all-direct empty-pool dns = %v", dnsAll)
	}
	if tunObj := allDirectData["tun"].(map[string]any); tunObj["dns"] != "unavailable" {
		t.Fatalf("all-direct tun.dns = %v, want unavailable mirror", tunObj["dns"])
	}

	off := runCLI(t, dir, "dns", "off")
	if off.code != 0 || !off.env.OK {
		t.Fatalf("dns off after applied = %+v", off.env)
	}
	if got := tunData(t, off)["dns"].(map[string]any); got["desired"] != "direct" || got["actual"] != "direct" || got["state"] != "off" {
		t.Fatalf("dns off data = %v", got)
	}
}

func TestCLIDNSStoppedUnsupportedAndUsage(t *testing.T) {
	const resolver = "https://203.0.113.10/doh-stopped"
	rt := newCLIDNSRuntime(contract.TunOff)
	dir := startInProcessWithTun(t, rt)
	if got := runCLI(t, dir, "config", "set", "dns.resolver", resolver); got.code != 0 {
		t.Fatalf("config set resolver = %+v", got.env)
	}
	if got := runCLI(t, dir, "mode", "stopped"); got.code != 0 {
		t.Fatalf("mode stopped = %+v", got.env)
	}

	// In stopped mode the wish is still stored; DNS stays direct/off with the
	// dns_pool_requires_tun warning (verified through the in-process service).
	on := runCLI(t, dir, "dns", "on")
	if on.code != 0 || !on.env.OK {
		t.Fatalf("dns on stopped = %+v (code %d)", on.env, on.code)
	}
	data := tunData(t, on)
	dnsObj := data["dns"].(map[string]any)
	if dnsObj["desired"] != "pool" || dnsObj["actual"] != "direct" || dnsObj["state"] != "off" {
		t.Fatalf("stopped dns on = %v", dnsObj)
	}
	warnings, _ := data["warnings"].([]any)
	if len(warnings) == 0 || warnings[0] != "dns_pool_requires_tun" {
		t.Fatalf("stopped dns on warnings = %v", warnings)
	}
	stopOff := runCLI(t, dir, "dns", "off")
	if stopOff.code != 0 || tunData(t, stopOff)["dns"].(map[string]any)["desired"] != "direct" {
		t.Fatalf("stopped dns off = %+v", stopOff.env)
	}

	// A helper/engine without DNS capability refuses with unsupported and the
	// fixed dns_pool_unsupported reason, persisting no wish.
	legacy := newCLIDNSRuntime(contract.TunOff)
	legacy.legacy = true
	legacyDir := startInProcessWithTun(t, legacy)
	if got := runCLI(t, legacyDir, "config", "set", "dns.resolver", resolver); got.code != 0 {
		t.Fatalf("legacy config set resolver = %+v", got.env)
	}
	refused := runCLI(t, legacyDir, "dns", "on")
	if refused.code != int(contract.ExitUnsupported) || refused.env.OK ||
		refused.env.Error == nil || refused.env.Error.Kind != contract.Unsupported {
		t.Fatalf("legacy dns on = %+v (code %d)", refused.env, refused.code)
	}
	if reason, _ := refused.env.Error.Detail["reason"].(string); reason != string(contract.DNSWarningPoolUnsupported) {
		t.Fatalf("legacy dns on reason = %q", reason)
	}
	legacyAfter := runCLI(t, legacyDir, "status")
	if legacyAfter.code != 0 {
		t.Fatalf("legacy status = %+v", legacyAfter.env)
	}
	if got := tunData(t, legacyAfter)["dns"].(map[string]any); got["desired"] != "direct" {
		t.Fatalf("refused dns on still changed the wish: %v", got)
	}
	humanRefused := runCLIHumanDNS(t, legacyDir, "dns", "on")
	if humanRefused.code != int(contract.ExitUnsupported) || !strings.Contains(humanRefused.stderr, "reason: dns_pool_unsupported") {
		t.Fatalf("human unsupported dns on = %+v", humanRefused)
	}

	// Usage errors for malformed dns invocations.
	for _, args := range [][]string{
		{"dns"},
		{"dns", "status", "extra"},
		{"dns", "on", "extra"},
		{"dns", "off", "extra"},
		{"dns", "sideways"},
	} {
		got := runCLI(t, dir, args...)
		if got.code != int(contract.ExitUsage) || got.env.Error == nil ||
			got.env.Error.Kind != contract.InvalidDestination {
			t.Fatalf("%v exit = %d, envelope %+v; want usage", args, got.code, got.env)
		}
	}
}

func TestCLIDNSOnAllowedWithAlwaysExternalEngineAndRemovedConfigKey(t *testing.T) {
	const resolver = "https://203.0.113.10/doh-external-canary"
	rt := newCLIDNSRuntime(contract.TunOff)
	dir := startInProcessWithTun(t, rt)
	if got := runCLI(t, dir, "config", "set", "engine.external", "on"); got.code != int(contract.ExitUsage) || got.env.Error == nil ||
		!strings.Contains(got.env.Error.Message, "unknown config key") {
		t.Fatalf("removed engine.external config set = %+v (code %d)", got.env, got.code)
	}
	if got := runCLI(t, dir, "config", "set", "dns.resolver", resolver); got.code != 0 {
		t.Fatalf("config set resolver = %+v", got.env)
	}

	allowed := runCLI(t, dir, "dns", "on")
	if allowed.code != 0 || !allowed.env.OK || allowed.env.Error != nil {
		t.Fatalf("external dns on = %+v (code %d)", allowed.env, allowed.code)
	}
	data := tunData(t, allowed)
	dnsObj, _ := data["dns"].(map[string]any)
	if dnsObj["desired"] != "pool" || dnsObj["actual"] != "direct" ||
		dnsObj["state"] != "off" || dnsObj["resolver"] != "configured" {
		t.Fatalf("external dns on status = %v", dnsObj)
	}
	warnings, _ := data["warnings"].([]any)
	if len(warnings) != 1 || warnings[0] != string(contract.DNSWarningPoolRequiresTun) {
		t.Fatalf("external dns on warnings = %v, want dns_pool_requires_tun", warnings)
	}
	if strings.Contains(allowed.stdout+allowed.stderr, resolver) {
		t.Fatalf("external dns on leaked the resolver URL: %s %s", allowed.stdout, allowed.stderr)
	}

	human := runCLIHumanDNS(t, dir, "dns", "on")
	if human.code != 0 || !strings.Contains(human.stdout, "dns: direct (desired: pool, state: off, resolver: configured)") ||
		!strings.Contains(human.stderr, "warning: dns_pool_requires_tun") {
		t.Fatalf("human external dns on = %+v", human)
	}
	if strings.Contains(human.stdout+human.stderr, resolver) {
		t.Fatalf("human external dns on leaked the resolver URL: %+v", human)
	}
}
func TestCLIDNSHumanOnOffAndD21(t *testing.T) {
	const resolver = "https://203.0.113.10/doh-human-canary"
	rt := newCLIDNSRuntime(contract.TunOff)
	dir := startInProcessWithTun(t, rt)
	if got := runCLI(t, dir, "config", "set", "dns.resolver", resolver); got.code != 0 {
		t.Fatalf("config set resolver = %+v", got.env)
	}
	humanOn := runCLIHumanDNS(t, dir, "dns", "on")
	if humanOn.code != 0 || !strings.Contains(humanOn.stdout, "dns: direct (desired: pool, state: off, resolver: configured)") ||
		!strings.Contains(humanOn.stderr, "warning: dns_pool_requires_tun") {
		t.Fatalf("human dns on = %+v", humanOn)
	}
	if strings.Contains(humanOn.stdout+humanOn.stderr, resolver) || strings.Contains(humanOn.stdout+humanOn.stderr, "203.0.113.10") {
		t.Fatalf("human dns on leaked resolver: %+v", humanOn)
	}
	humanOff := runCLIHumanDNS(t, dir, "dns", "off")
	if humanOff.code != 0 || !strings.Contains(humanOff.stdout, "dns: direct (desired: direct, state: off, resolver: configured)") {
		t.Fatalf("human dns off = %+v", humanOff)
	}
	if strings.Contains(humanOff.stdout+humanOff.stderr, resolver) {
		t.Fatalf("human dns off leaked resolver: %+v", humanOff)
	}
}
