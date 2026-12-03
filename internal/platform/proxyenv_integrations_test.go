package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxyEnvUserToolIntegrationsRoundTrip(t *testing.T) {
	f := newProxyEnvFixture(t)
	gitConfig := filepath.Join(f.home, ".gitconfig")
	npmrc := filepath.Join(f.home, ".npmrc")
	pip := filepath.Join(f.home, ".config", "pip", "pip.conf")
	f.write(t, gitConfig, "[user]\n\tname = Test User\n")
	f.write(t, npmrc, "registry=https://registry.npmjs.org/\n")
	f.write(t, pip, "[global]\nindex-url = https://pypi.org/simple\n")

	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !result.Inspection.Applied {
		t.Fatalf("base environment not applied: %+v", result.Inspection)
	}
	git := f.read(t, gitConfig)
	if !strings.Contains(git, "name = Test User") || !strings.Contains(git, proxyEnvBlockStart) ||
		!strings.Contains(git, "path = \""+filepath.Join(f.config, "routelatch", "gitconfig")+"\"") {
		t.Fatalf(".gitconfig = %q", git)
	}
	managedGit := f.read(t, filepath.Join(f.config, "routelatch", "gitconfig"))
	if !strings.Contains(managedGit, "[http]\n\tproxy = "+f.values.HTTPProxy) ||
		!strings.Contains(managedGit, "[https]\n\tproxy = "+f.values.HTTPProxy) {
		t.Fatalf("managed git config = %q", managedGit)
	}
	npm := f.read(t, npmrc)
	for _, want := range []string{
		"registry=https://registry.npmjs.org/",
		"proxy=" + f.values.HTTPProxy,
		"https-proxy=" + f.values.HTTPProxy,
		"noproxy=" + f.values.NoProxy,
	} {
		if !strings.Contains(npm, want) {
			t.Fatalf(".npmrc missing %q:\n%s", want, npm)
		}
	}
	pipText := f.read(t, pip)
	if strings.Count(pipText, "[global]") != 1 {
		t.Fatalf("pip config has duplicate [global]:\n%s", pipText)
	}
	if !strings.Contains(pipText, "index-url = https://pypi.org/simple") ||
		!strings.Contains(pipText, "proxy = "+f.values.HTTPProxy) {
		t.Fatalf("pip config = %q", pipText)
	}

	inspection, err := f.manager.Inspect(f.values)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	found := map[string]ProxyEnvFileState{}
	for _, file := range inspection.Files {
		found[file.Scope] = file
	}
	for _, scope := range []string{
		ProxyEnvScopeGitConfig, ProxyEnvScopeGitInclude, ProxyEnvScopeNpm, ProxyEnvScopePip,
	} {
		file, ok := found[scope]
		if !ok || !file.Present || !file.Managed || file.Drifted {
			t.Fatalf("%s state = %+v", scope, file)
		}
	}

	// A second apply is a no-op.
	second, err := f.manager.Apply(context.Background(), f.values)
	if err != nil || second.Changed {
		t.Fatalf("second apply = %+v, %v", second, err)
	}

	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if got := f.read(t, gitConfig); got != "[user]\n\tname = Test User\n" {
		t.Fatalf(".gitconfig was not restored: %q", got)
	}
	if got := f.read(t, npmrc); got != "registry=https://registry.npmjs.org/\n" {
		t.Fatalf(".npmrc was not restored: %q", got)
	}
	if got := f.read(t, pip); got != "[global]\nindex-url = https://pypi.org/simple\n" {
		t.Fatalf("pip config was not restored: %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.config, "routelatch", "gitconfig")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("managed git config still exists after revert (err=%v)", err)
	}
}

func TestProxyEnvPipLeavesAnExistingProxyAlone(t *testing.T) {
	f := newProxyEnvFixture(t)
	pip := filepath.Join(f.home, ".config", "pip", "pip.conf")
	original := "[global]\nproxy = http://user.example:8080\nindex-url = https://pypi.org/simple\n"
	f.write(t, pip, original)
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !strings.Contains(result.Notice, "pip config already sets proxy") {
		t.Fatalf("notice = %q", result.Notice)
	}
	if got := f.read(t, pip); got != original {
		t.Fatalf("pip config changed: %q", got)
	}
	inspection, err := f.manager.Inspect(f.values)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	for _, file := range inspection.Files {
		if file.Scope == ProxyEnvScopePip && file.Managed {
			t.Fatalf("pip was reported managed despite the user proxy: %+v", file)
		}
	}
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	if got := f.read(t, pip); got != original {
		t.Fatalf("pip config was not preserved on revert: %q", got)
	}
}

func TestProxyEnvPipRemovesAConflictingBlock(t *testing.T) {
	f := newProxyEnvFixture(t)
	pip := filepath.Join(f.home, ".config", "pip", "pip.conf")
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	// The user adds their own proxy while RouteLatch is active. The next apply
	// must remove our block rather than leave two proxy options.
	content := f.read(t, pip)
	content += "proxy = http://user.example:8080\n"
	f.write(t, pip, content)
	inspection, err := f.manager.Inspect(f.values)
	if err != nil {
		t.Fatalf("inspect with an outside proxy: %v", err)
	}
	var pipDrifted bool
	for _, file := range inspection.Files {
		if file.Scope == ProxyEnvScopePip && file.Drifted {
			pipDrifted = true
		}
	}
	if !pipDrifted {
		t.Fatalf("pip duplicate was not reported as drift: %+v", inspection.Files)
	}
	result, err := f.manager.Apply(context.Background(), f.values)
	if err != nil {
		t.Fatalf("repair apply: %v", err)
	}
	if !strings.Contains(result.Notice, "removed its conflicting block") {
		t.Fatalf("notice = %q", result.Notice)
	}
	repaired := f.read(t, pip)
	if strings.Contains(repaired, proxyEnvBlockStart) || strings.Count(repaired, "proxy") != 1 {
		t.Fatalf("repaired pip config = %q", repaired)
	}
	if !strings.Contains(repaired, "http://user.example:8080") {
		t.Fatalf("user proxy was lost: %q", repaired)
	}
}

func TestProxyEnvPipCreatesOneGlobalSectionWhenMissing(t *testing.T) {
	f := newProxyEnvFixture(t)
	pip := filepath.Join(f.home, ".config", "pip", "pip.conf")
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	content := f.read(t, pip)
	if strings.Count(content, "[global]") != 1 || !strings.Contains(content, "proxy = "+f.values.HTTPProxy) {
		t.Fatalf("pip config = %q", content)
	}
	if _, err := f.manager.Revert(context.Background()); err != nil {
		t.Fatalf("revert: %v", err)
	}
	content = f.read(t, pip)
	if strings.Contains(content, "proxy") || strings.Count(content, "[global]") > 1 {
		t.Fatalf("pip proxy survived revert: %q", content)
	}
}

func TestProxyEnvForeignGitManagedFileIsRefused(t *testing.T) {
	f := newProxyEnvFixture(t)
	managed := filepath.Join(f.config, "routelatch", "gitconfig")
	f.write(t, managed, "[http]\n\tproxy = http://foreign.example:1\n")
	_, err := f.manager.Apply(context.Background(), f.values)
	var conflict *ProxyEnvConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("apply error = %v, want ProxyEnvConflict", err)
	}
	if conflict.Path != managed {
		t.Fatalf("conflict path = %q, want %q", conflict.Path, managed)
	}
}

func TestProxyEnvIntegrationDriftIsVisibleAndReapplyRepairs(t *testing.T) {
	f := newProxyEnvFixture(t)
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("apply: %v", err)
	}
	managed := filepath.Join(f.config, "routelatch", "gitconfig")
	f.write(t, managed, ProxyEnvFileMarker+"\n[http]\n\tproxy = http://hand.example:1\n")
	inspection, err := f.manager.Inspect(f.values)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	var drifted bool
	for _, file := range inspection.Files {
		if file.Scope == ProxyEnvScopeGitConfig && file.Drifted {
			drifted = true
		}
	}
	if !drifted {
		t.Fatalf("git integration drift was not reported: %+v", inspection.Files)
	}
	if _, err := f.manager.Apply(context.Background(), f.values); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	if got := f.read(t, managed); !strings.Contains(got, f.values.HTTPProxy) {
		t.Fatalf("re-apply did not repair the managed git config: %q", got)
	}
}
