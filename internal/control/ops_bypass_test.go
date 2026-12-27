package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/platform"
	"routelatch/internal/routing"
)

func TestBypassAddListRemoveAndReload(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	before := svc.Snapshot().State.PolicyVersion

	for _, req := range []Request{
		{Input: "old.example", RuleKind: "domain"},
		{Input: "mid.example", RuleKind: "domain_suffix"},
		{Input: "203.0.113.8", RuleKind: "ip"},
	} {
		if _, err := svc.addBypass(ctx, req); err != nil {
			t.Fatalf("add %q: %v", req.Input, err)
		}
	}
	if got := svc.Snapshot().State.PolicyVersion; got != before+3 {
		t.Fatalf("policy version = %d, want %d", got, before+3)
	}

	list, err := svc.listBypass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"203.0.113.8", "mid.example", "old.example"}
	got := make([]string, len(list.Bypass))
	for i, entry := range list.Bypass {
		got[i] = ruleOperandFromView(entry)
		if !strings.HasPrefix(string(entry.ID), "b-") {
			t.Fatalf("bypass id = %q, want a b- prefix", entry.ID)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bypass order = %v, want %v", got, want)
	}

	reopened, err := openTestStore(paths)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.State.Bypass) != 3 || snap.State.Bypass[0].Kind != contract.RuleIP {
		t.Fatalf("reloaded bypass = %+v", snap.State.Bypass)
	}

	removed := list.Bypass[1].ID
	if _, err := svc.removeBypass(ctx, string(removed)); err != nil {
		t.Fatal(err)
	}
	after, err := svc.listBypass(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Bypass) != 2 {
		t.Fatalf("bypass after remove = %+v", after.Bypass)
	}
}

func TestBypassDuplicateAndValidation(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	first, err := svc.addBypass(ctx, Request{Input: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.Notice, "not copied to NO_PROXY") {
		t.Fatalf("exact-domain notice = %q, want the NO_PROXY limitation", first.Notice)
	}
	again, err := svc.addBypass(ctx, Request{Input: "example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Bypass.ID != first.Bypass.ID || !strings.Contains(again.Notice, "already in the bypass list") {
		t.Fatalf("duplicate add = %+v", again)
	}
	if _, err := svc.addBypass(ctx, Request{Input: "127.0.0.1"}); err == nil {
		t.Fatal("local bypass entry was accepted")
	}
	if _, err := svc.addBypass(ctx, Request{Input: "10.0.0.1"}); err == nil {
		t.Fatal("LAN bypass entry was accepted")
	}
}

// TestBypassSuffixDerivesRegistrableDomain pins D88 for the bypass list: the
// default is the registrable domain, and narrow keeps the typed host.
func TestBypassSuffixDerivesRegistrableDomain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		input  string
		narrow bool
		want   string
	}{
		{"default derives", "developers.googleapis.com", false, "googleapis.com"},
		{"narrow keeps host", "developers.googleapis.com", true, "developers.googleapis.com"},
		{"private PSL widens", "raw.githubusercontent.com", false, "githubusercontent.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, paths := newServiceStore(t)
			svc := newTestService(t, st, paths)
			got, err := svc.addBypass(context.Background(), Request{
				Input: tc.input, RuleKind: "suffix", NarrowSuffix: tc.narrow,
			})
			if err != nil {
				t.Fatalf("add bypass %q: %v", tc.input, err)
			}
			if got.Bypass.Kind != contract.RuleDomainSuffix || got.Bypass.Host != tc.want || got.Normalized != tc.want {
				t.Fatalf("bypass = %+v, normalized = %q, want host %q", got.Bypass, got.Normalized, tc.want)
			}
		})
	}
}

func TestBypassSuffixReusesDerivedEntry(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	first, err := svc.addBypass(ctx, Request{Input: "developers.googleapis.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.addBypass(ctx, Request{Input: "storage.googleapis.com", RuleKind: "suffix"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Bypass.ID != first.Bypass.ID || second.Bypass.Host != "googleapis.com" {
		t.Fatalf("second bypass = %+v, want existing entry %+v", second.Bypass, first.Bypass)
	}
	if !strings.Contains(second.Notice, "already in the bypass list") {
		t.Fatalf("second notice = %q, want duplicate notice", second.Notice)
	}
	if entries := svc.Snapshot().State.Bypass; len(entries) != 1 {
		t.Fatalf("bypass = %+v, want one stored entry", entries)
	}
}

func TestBypassPolicyWinsOverApprovedRule(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()

	if _, err := svc.addRule(ctx, Request{Input: "example.com", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.addBypass(ctx, Request{Input: "api.example.com", RuleKind: "domain"}); err != nil {
		t.Fatal(err)
	}
	policy := svc.policy.Load()
	dst, err := routing.NormalizeDestination("api.example.com:443")
	if err != nil {
		t.Fatal(err)
	}
	dec, err := policy.Decide(ctx, dst)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Route != contract.RouteDirect || dec.Class != contract.ClassBypass || dec.Reason != contract.ReasonBypassRule {
		t.Fatalf("bypass decision = %+v, want direct bypass", dec)
	}
}

func TestBypassRefreshesManagedNoProxy(t *testing.T) {
	f := newEnvTestService(t)
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := f.svc.addBypass(context.Background(), Request{Input: "direct.example.net", RuleKind: "suffix", NarrowSuffix: true}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "routelatch", "env.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "no_proxy=") || !strings.Contains(string(data), "direct.example.net") {
		t.Fatalf("managed environment did not receive the bypass suffix:\n%s", data)
	}
	npm, err := os.ReadFile(filepath.Join(f.home, ".npmrc"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(npm), "noproxy=") || !strings.Contains(string(npm), "direct.example.net") {
		t.Fatalf("npm noproxy did not receive the bypass suffix:\n%s", npm)
	}

	// An exact-domain entry is enforced by the router but deliberately not
	// copied into NO_PROXY.
	if _, err := f.svc.addBypass(context.Background(), Request{Input: "exact.example.net", RuleKind: "domain"}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(f.home, ".config", "routelatch", "env.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "exact.example.net") {
		t.Fatalf("exact domain was copied to NO_PROXY:\n%s", data)
	}
}

// TestBypassIPv6CIDRStaysRouterOnly keeps an IPv6 prefix out of NO_PROXY: httpx
// 0.27-0.29 aborts client construction for it, while the router still sends the
// prefix direct (the same reason the fixed list carries no IPv6 prefix).
func TestBypassIPv6CIDRStaysRouterOnly(t *testing.T) {
	f := newEnvTestService(t)
	ctx := context.Background()
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	added, err := f.svc.addBypass(ctx, Request{Input: "2001:db8::/32", RuleKind: "cidr"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(added.Notice, "IPv6 CIDR") {
		t.Fatalf("IPv6 CIDR notice = %q, want the NO_PROXY limitation", added.Notice)
	}
	data, err := os.ReadFile(filepath.Join(f.home, ".config", "routelatch", "env.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "2001:db8::/32") {
		t.Fatalf("IPv6 CIDR was copied to NO_PROXY:\n%s", data)
	}
	if !strings.Contains(string(data), "::1") {
		t.Fatalf("the IPv6 loopback literal was dropped from NO_PROXY:\n%s", data)
	}
	npm, err := os.ReadFile(filepath.Join(f.home, ".npmrc"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(npm), "2001:db8::/32") {
		t.Fatalf("IPv6 CIDR was copied to npm noproxy:\n%s", npm)
	}
}

func ruleOperandFromView(view RuleView) string {
	switch view.Kind {
	case contract.RuleDomain, contract.RuleDomainSuffix:
		return view.Host
	case contract.RuleIP:
		return view.Addr
	case contract.RuleCIDR:
		return view.Prefix
	default:
		return ""
	}
}

func TestRestoreRefreshesManagedNoProxyFromRestoredBypass(t *testing.T) {
	f := newEnvTestService(t)
	ctx := context.Background()
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := f.svc.addBypass(ctx, Request{Input: "keep.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	backup, err := f.svc.backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.addBypass(ctx, Request{Input: "stale.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(f.home, ".config", "routelatch", "env.sh")
	data, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "stale.example") {
		t.Fatalf("fixture env.sh lacks the entry that restore should remove:\n%s", data)
	}
	result, err := f.svc.restore(ctx, backup.Ref.Path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Notice != "" {
		t.Fatalf("restore notice = %q, want none", result.Notice)
	}
	data, err = os.ReadFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "stale.example") || !strings.Contains(string(data), "keep.example") {
		t.Fatalf("restore did not reconcile NO_PROXY:\n%s", data)
	}
}

func TestRestoreRefreshesDesktopNoProxyUsingLiveOwner(t *testing.T) {
	svc, fake := gnomeDesktopService(t)
	ctx := context.Background()
	applyDesktop(t, svc)
	if _, err := svc.addBypass(ctx, Request{Input: "keep.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	backup, err := svc.backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.addBypass(ctx, Request{Input: "stale.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	const key = "org.gnome.system.proxy ignore-hosts"
	if !strings.Contains(fake.values[key], "stale.example") {
		t.Fatalf("fixture ignore-hosts lacks stale entry: %q", fake.values[key])
	}
	result, err := svc.restore(ctx, backup.Ref.Path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Notice != "" {
		t.Fatalf("restore notice = %q, want none", result.Notice)
	}
	if strings.Contains(fake.values[key], "stale.example") || !strings.Contains(fake.values[key], "keep.example") {
		t.Fatalf("restore did not repair the live ignore-hosts: %q", fake.values[key])
	}
	marker := svc.Snapshot().State.Desktop
	found := false
	for _, item := range marker.Keys {
		if item.Name == key {
			found = true
			if item.Applied != fake.values[key] {
				t.Fatalf("marker applied = %q, live = %q", item.Applied, fake.values[key])
			}
		}
	}
	if !found || !marker.Applied {
		t.Fatalf("restored state desktop marker = %+v", marker)
	}
}

func TestRestoreToEnvOffRevertsStaleManagedNoProxy(t *testing.T) {
	f := newEnvTestService(t)
	ctx := context.Background()
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := f.svc.addBypass(ctx, Request{Input: "keep.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	f.env(t, Request{Op: OpEnvSet, Mode: "off"})
	backup, err := f.svc.backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := f.svc.addBypass(ctx, Request{Input: "stale.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("fixture env.sh was not applied before restore: %v", err)
	}
	if _, err := f.svc.restore(ctx, backup.Ref.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("restore to env off left managed env applied: %v", err)
	}
	if !f.svc.Snapshot().State.ProxyEnv.AppliedAt.IsZero() {
		t.Fatal("restore to env off kept a non-zero applied_at")
	}
}

func TestRestoreEnvRefreshRevertsWhenListenerClosed(t *testing.T) {
	f := newEnvTestService(t)
	ctx := context.Background()
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := f.svc.addBypass(ctx, Request{Input: "stale.example", RuleKind: "suffix"}); err != nil {
		t.Fatal(err)
	}
	before := f.svc.Snapshot()
	f.svc.listenersOpen = false
	// The fake user manager can report a legitimate revert notice; the files
	// are what proves the forced revert ran.
	_ = f.svc.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)
	if _, err := os.Stat(f.shellEnv()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("closed listener left managed env applied: %v", err)
	}
}

// TestRestoreDoesNotForceRevertAnotherInstancesEnv covers the ownership guard:
// two data directories share one user/HOME; only the instance whose own state
// recorded an apply may force-revert. Generic managed-file inspection is not
// proof of ownership.
func TestRestoreDoesNotForceRevertAnotherInstancesEnv(t *testing.T) {
	f := newEnvTestService(t) // instance B: owns the shared managed files
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("instance B did not apply env: %v", err)
	}

	stA, pathsA := newServiceStore(t) // instance A: fresh data dir, never applied
	svcA := newTestService(t, stA, pathsA)
	svcA.proxyEnv = &platform.ProxyEnvManager{
		Home: f.home, ConfigHome: filepath.Join(f.home, ".config"), StateDir: pathsA.StateDir,
		Runner: f.runner,
		LookPath: func(name string) (string, error) {
			if name == "systemctl" {
				return "/fake/systemctl", nil
			}
			return "", errors.New("not found")
		},
	}
	svcA.listenersOpen = false
	svcA.systemProxyFilesPresent = func() bool { return false }
	backup, err := svcA.backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcA.restore(context.Background(), backup.Ref.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("instance A removed instance B's managed env: %v", err)
	}
}

func TestRestoreLostTimestampWarnsAndKeepsManagedEnv(t *testing.T) {
	f := newEnvTestService(t)
	ctx := context.Background()
	f.env(t, Request{Op: OpEnvSet, Mode: "on"})
	before := f.svc.Snapshot()
	before.State.ProxyEnv = contract.ProxyEnvState{Mode: contract.ProxyEnvAuto}
	if _, _, err := f.svc.mutateAndCommit(ctx, func(st *contract.State) error {
		st.ProxyEnv.AppliedAt = time.Time{}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.svc.listenersOpen = false
	notice := f.svc.refreshProxyEnvAfterRestorePubHeldLocked(ctx, before)
	if notice == "" || !strings.Contains(notice, "no recorded apply") {
		t.Fatalf("lost-timestamp notice = %q", notice)
	}
	if _, err := os.Stat(f.shellEnv()); err != nil {
		t.Fatalf("lost-timestamp restore removed files without proof: %v", err)
	}
}
