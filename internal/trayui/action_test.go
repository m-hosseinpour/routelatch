package trayui

import (
	"reflect"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func TestStableKeyPartIsSafeAndDeterministic(t *testing.T) {
	bad := "id/\x1b[31m\u202e"
	first := stableKeyPart(bad)
	second := stableKeyPart(bad)
	if first != second {
		t.Fatal("stable key is not deterministic")
	}
	if first == "" || first == bad || strings.ContainsAny(first, "/\x1b") {
		t.Fatalf("unsafe key part %q", first)
	}
	if stableKeyPart("r-1") == stableKeyPart("r-2") {
		t.Fatal("distinct ids produced the same key")
	}
}

func TestActionRequestTable(t *testing.T) {
	id := contract.ProposalID("p-1")
	rule := contract.RuleID("r-1")
	exit := contract.ExitID("x-1")
	target := Target{ProposalID: id, RuleID: rule, ExitID: exit, SourceID: "s-1", ProxyEnvMode: contract.ProxyEnvOn, RuleKind: contract.RuleDomainSuffix,
		NarrowSuffix: true, ConfigKey: "updates.check", ConfigValue: "off", UpdateEngine: updateEngineXray,
		MACMode: macModeStable, InputKind: "file", Input: "example.com", PurgeRecords: true, SOCKS: true}

	cases := []struct {
		action Action
		want   control.Request
	}{
		{ActionModeTargeted, control.Request{Op: control.OpMode, Mode: string(contract.ModeTargeted)}},
		{ActionModeAllProxy, control.Request{Op: control.OpMode, Mode: string(contract.ModeProxyAll)}},
		{ActionModeAllDirect, control.Request{Op: control.OpMode, Mode: string(contract.ModeDirectAll)}},
		{ActionStopListening, control.Request{Op: control.OpMode, Mode: string(contract.ModeStopped)}},
		{ActionTunEnable, control.Request{Op: control.OpTunEnable}},
		{ActionTunDisable, control.Request{Op: control.OpTunDisable}},
		{ActionProposalAccept, control.Request{Op: control.OpProposalsAccept, ID: string(id)}},
		{ActionProposalAcceptSuffix, control.Request{Op: control.OpProposalsAccept, ID: string(id), RuleKind: string(contract.RuleDomainSuffix)}},
		{ActionProposalReject, control.Request{Op: control.OpProposalsReject, ID: string(id)}},
		{ActionProposalRejectPermanent, control.Request{Op: control.OpProposalsReject, ID: string(id), Permanent: true}},
		{ActionProposalRecheck, control.Request{Op: control.OpProposalsRecheck, ID: string(id)}},
		{ActionProposalUnreject, control.Request{Op: control.OpProposalsUnreject, ID: string(id)}},
		{ActionProposalsClear, control.Request{Op: control.OpProposalsClear}},
		{ActionProposalsClearAll, control.Request{Op: control.OpProposalsClearAll}},
		{ActionRuleRemove, control.Request{Op: control.OpRulesRemove, ID: string(rule)}},
		{ActionRuleSetKind, control.Request{Op: control.OpRulesSetKind, ID: string(rule), RuleKind: string(contract.RuleDomainSuffix), NarrowSuffix: true}},
		{ActionBypassRemove, control.Request{Op: control.OpBypassRemove, ID: string(rule)}},
		{ActionPoolSelectAuto, control.Request{Op: control.OpPoolSelect, ID: "auto"}},
		{ActionPoolSelect, control.Request{Op: control.OpPoolSelect, ID: string(exit)}},
		{ActionPoolRemove, control.Request{Op: control.OpPoolRemove, ID: string(exit)}},
		{ActionPoolRefresh, control.Request{Op: control.OpPoolRefresh, SourceID: "s-1"}},
		{ActionPoolRerank, control.Request{Op: control.OpPoolRerank}},
		{ActionRuleAdd, control.Request{Op: control.OpRulesAdd, Input: "example.com", RuleKind: string(contract.RuleDomainSuffix), NarrowSuffix: true}},
		{ActionBypassAdd, control.Request{Op: control.OpBypassAdd, Input: "example.com", RuleKind: string(contract.RuleDomainSuffix), NarrowSuffix: true}},
		{ActionPoolAdd, control.Request{Op: control.OpPoolAdd, Input: "example.com", Kind: "file"}},
		{ActionPoolImport, control.Request{Op: control.OpImport, Input: "example.com", Kind: "file"}},
		{ActionPoolRepoint, control.Request{Op: control.OpPoolRepoint, SourceID: "s-1", Input: "example.com"}},
		{ActionPoolRemoveSource, control.Request{Op: control.OpPoolRemoveSource, SourceID: "s-1", PurgeRecords: true}},
		{ActionPoolTCPing, control.Request{Op: control.OpPoolTest, ID: string(exit)}},
		{ActionPoolTCPingAll, control.Request{Op: control.OpPoolTest}},
		{ActionPoolRealDelay, control.Request{Op: control.OpPoolScan, Limit: contract.PoolScanBatch}},
		{ActionPoolRealDelayTarget, control.Request{Op: control.OpPoolTest, Input: "example.com"}},
		{ActionDiagnose, control.Request{Op: control.OpDiagnose, Input: "example.com"}},
		{ActionRestore, control.Request{Op: control.OpRestore, Ref: "example.com"}},
		{ActionDNSResolver, control.Request{Op: control.OpConfigSet, Key: "dns.resolver", Value: "example.com"}},
		{ActionDNSResolverServerName, control.Request{Op: control.OpConfigSet, Key: "dns.resolver_server_name", Value: "example.com"}},
		{ActionEnvSocks, control.Request{Op: control.OpEnvSocks, SOCKS: "on"}},
		{ActionDesktopRefresh, control.Request{Op: control.OpDesktopStatus}},
		{ActionDesktopSet, control.Request{Op: control.OpDesktopSet}},
		{ActionDesktopRestore, control.Request{Op: control.OpDesktopRestore}},
		{ActionDesktopClear, control.Request{Op: control.OpDesktopClear}},
		{ActionEnvRefresh, control.Request{Op: control.OpEnvStatus}},
		{ActionEnvSet, control.Request{Op: control.OpEnvSet, Mode: string(contract.ProxyEnvOn)}},
		{ActionBackup, control.Request{Op: control.OpBackup}},
		{ActionDoctor, control.Request{Op: control.OpDoctor}},
		{ActionConfigSet, control.Request{Op: control.OpConfigSet, Key: "updates.check", Value: "off"}},
		{ActionConfigSetValue, control.Request{Op: control.OpConfigSet, Key: "updates.check", Value: "off"}},
		{ActionUpdateCheck, control.Request{Op: control.OpUpdateCheck}},
		{ActionUpdateInstall, control.Request{Op: control.OpUpdateInstall, ID: "xray"}},
		{ActionMACStatus, control.Request{Op: control.OpMACStatus}},
		{ActionMACApply, control.Request{Op: control.OpMACApply, MACMode: "stable"}},
		{ActionMACRevert, control.Request{Op: control.OpMACRevert}},
		{ActionMACReset, control.Request{Op: control.OpMACReset, Force: true}},
	}
	seen := map[Action]bool{}
	for _, tc := range cases {
		got, ok := requestFor(tc.action, target)
		if !ok {
			t.Fatalf("%s has no request", tc.action)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s request = %+v, want %+v", tc.action, got, tc.want)
		}
		seen[tc.action] = true
	}

	for _, action := range allActions {
		if action == ActionNone {
			continue
		}
		if kindOf(action) == kindNone {
			t.Fatalf("%s has no action kind", action)
		}
		_, hasRequest := requestFor(action, target)
		if kindOf(action) == kindRequest && !hasRequest {
			t.Fatalf("%s is a management action without a request", action)
		}
		if kindOf(action) != kindRequest && hasRequest {
			t.Fatalf("%s is not a management action but has a request", action)
		}
		if seen[action] && kindOf(action) != kindRequest {
			t.Fatalf("%s is listed as a request but has kind %v", action, kindOf(action))
		}
	}
	if got, ok := requestFor(ActionPoolRefresh, Target{}); !ok || !got.All || got.SourceID != "" {
		t.Fatalf("pool refresh all request = %+v, ok=%t", got, ok)
	}
	if got, ok := requestFor(ActionRuleSetKind, Target{RuleID: rule, RuleKind: contract.RuleDomainSuffix, NarrowSuffix: true}); !ok || !got.NarrowSuffix || got.RuleKind != string(contract.RuleDomainSuffix) {
		t.Fatalf("narrow rule conversion request = %+v, ok=%t", got, ok)
	}
	if got, ok := requestFor(ActionEnvSocks, Target{SOCKS: false}); !ok || got.SOCKS != "off" {
		t.Fatalf("env socks off request = %+v, ok=%t", got, ok)
	}
	if got, ok := requestFor(ActionConfigSetValue, Target{ConfigKey: "http_listen", Input: "127.0.0.1:18080"}); !ok || got.Key != "http_listen" || got.Value != "127.0.0.1:18080" {
		t.Fatalf("config set value inputs fallback request = %+v, ok=%t", got, ok)
	}
	if _, ok := requestFor(ActionNone, target); ok {
		t.Fatal("ActionNone produced a request")
	}
	for _, action := range []Action{ActionTerminalMenu, ActionShowLogPath, ActionQuit, ActionQuitRestoreDesktop, ActionQuitKeepDesktop, ActionAutostartToggle,
		ActionTunSetup, ActionTunUninstall, ActionEnvSystemSetup, ActionEnvSystemUninstall} {
		if _, ok := requestFor(action, target); ok {
			t.Fatalf("%s must not be a management request", action)
		}
		if action.String() == "unknown" {
			t.Fatalf("%s has no stable action name", action)
		}
	}
}

func TestActionClassificationAndJobs(t *testing.T) {
	wantJobs := map[Action]string{
		ActionRestartEngine:         "restart engine",
		ActionTunEnable:             "tun enable",
		ActionTunDisable:            "tun disable",
		ActionQuitRestoreDesktop:    "quit and restore desktop proxy",
		ActionPoolRefresh:           "pool refresh",
		ActionPoolTCPing:            "pool tcping",
		ActionPoolTCPingAll:         "pool tcping",
		ActionPoolRealDelay:         "pool real delay",
		ActionPoolRealDelayTarget:   "pool real delay target",
		ActionPoolAdd:               "pool add",
		ActionPoolImport:            "pool import",
		ActionPoolRepoint:           "pool repoint",
		ActionPoolRemoveSource:      "pool remove source",
		ActionRuleAdd:               "rule add",
		ActionBypassAdd:             "bypass add",
		ActionDiagnose:              "diagnose",
		ActionRestore:               "restore backup",
		ActionDNSResolver:           "set DNS resolver",
		ActionDNSResolverServerName: "set DNS resolver server name",
		ActionEnvSocks:              "env socks",
		ActionTunSetup:              "install TUN helper",
		ActionTunUninstall:          "remove TUN helper",
		ActionEnvSystemSetup:        "install package-manager helper",
		ActionEnvSystemUninstall:    "remove package-manager helper",
		ActionProposalRecheck:       "proposal recheck",
		ActionDesktopSet:            "desktop set",
		ActionDesktopRestore:        "desktop restore",
		ActionDesktopClear:          "desktop clear",
		ActionEnvSet:                "env set",
		ActionBackup:                "backup",
		ActionDoctor:                "doctor",
		ActionAutostartToggle:       "autostart",
		ActionUpdateCheck:           "update check",
		ActionUpdateInstall:         "update install",
		ActionMACApply:              "mac apply",
		ActionMACRevert:             "mac revert",
		ActionMACReset:              "mac reset",
	}
	for _, action := range allActions {
		name, ok := jobName(action)
		want, wantOK := wantJobs[action]
		if ok != wantOK || name != want {
			t.Fatalf("%s job = (%q,%t), want (%q,%t)", action, name, ok, want, wantOK)
		}
	}
	if name, ok := jobName(ActionQuit); ok || name != "" {
		t.Fatal("Quit must be synchronous")
	}
}

func TestActionStringsAreUniqueAndLogSafe(t *testing.T) {
	seen := map[string]Action{}
	for _, action := range allActions {
		name := action.String()
		if name == "" {
			t.Fatalf("%d has an empty name", action)
		}
		if prev, ok := seen[name]; ok {
			t.Fatalf("%d and %d share %q", prev, action, name)
		}
		seen[name] = action
		if strings.ContainsAny(name, " \t\r\n\x1b") {
			t.Fatalf("action name %q is not log-safe", name)
		}
	}
}
