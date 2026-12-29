package trayui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// ---------- native dialog / administrator fakes ----------

type fakeDialog struct {
	mu     sync.Mutex
	inputs []InputRequest
	files  []FileRequest
	onIn   func(InputRequest) (string, bool, error)
	onFile func(FileRequest) (string, bool, error)
}

func (d *fakeDialog) Input(_ context.Context, req InputRequest) (string, bool, error) {
	d.mu.Lock()
	d.inputs = append(d.inputs, req)
	fn := d.onIn
	d.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return "", false, nil
}

func (d *fakeDialog) File(_ context.Context, req FileRequest) (string, bool, error) {
	d.mu.Lock()
	d.files = append(d.files, req)
	fn := d.onFile
	d.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return "", false, nil
}

func (d *fakeDialog) counts() (int, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.inputs), len(d.files)
}

func (d *fakeDialog) lastInput() (InputRequest, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.inputs) == 0 {
		return InputRequest{}, false
	}
	return d.inputs[len(d.inputs)-1], true
}

func (d *fakeDialog) lastFile() (FileRequest, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.files) == 0 {
		return FileRequest{}, false
	}
	return d.files[len(d.files)-1], true
}

type fakeAdmin struct {
	mu             sync.Mutex
	tunSetups      []string
	tunUninstalls  int
	envSetups      []string
	envUninstalls  int
	onTunSetup     func(context.Context, string) error
	onTunUninstall func(context.Context) error
	onEnvSetup     func(context.Context, string) error
	onEnvUninstall func(context.Context) error
}

func (a *fakeAdmin) TunSetup(ctx context.Context, socks string) error {
	a.mu.Lock()
	a.tunSetups = append(a.tunSetups, socks)
	fn := a.onTunSetup
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, socks)
	}
	return nil
}

func (a *fakeAdmin) TunUninstall(ctx context.Context) error {
	a.mu.Lock()
	a.tunUninstalls++
	fn := a.onTunUninstall
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (a *fakeAdmin) EnvSystemSetup(ctx context.Context, proxy string) error {
	a.mu.Lock()
	a.envSetups = append(a.envSetups, proxy)
	fn := a.onEnvSetup
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx, proxy)
	}
	return nil
}

func (a *fakeAdmin) EnvSystemUninstall(ctx context.Context) error {
	a.mu.Lock()
	a.envUninstalls++
	fn := a.onEnvUninstall
	a.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	return nil
}

func (a *fakeAdmin) snapshot() (tunSetups []string, tunUninstalls int, envSetups []string, envUninstalls int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.tunSetups...), a.tunUninstalls, append([]string(nil), a.envSetups...), a.envUninstalls
}

func requestsWithOp(c *fixtureCaller, op string) []control.Request {
	var out []control.Request
	for _, req := range c.requests() {
		if req.Op == op {
			out = append(out, req)
		}
	}
	return out
}

func resultTexts(s *controllerSetup) []string {
	texts := []string{s.ctl.View().LastAction}
	for _, note := range resultNotes(s.notifier.all()) {
		texts = append(texts, note.Title, note.Body)
	}
	return texts
}

func assertNoLeak(t *testing.T, s *controllerSetup, canaries ...string) {
	t.Helper()
	for _, text := range resultTexts(s) {
		for _, canary := range canaries {
			if strings.Contains(text, canary) {
				t.Fatalf("outcome text leaked %q: %q", canary, text)
			}
		}
	}
	view := s.ctl.View()
	for _, label := range allLabels(view.Root) {
		for _, canary := range canaries {
			if strings.Contains(label, canary) {
				t.Fatalf("menu label leaked %q: %q", canary, label)
			}
		}
	}
}

func assertOutcomesNoLeak(t *testing.T, s *controllerSetup, canaries ...string) {
	t.Helper()
	for _, text := range resultTexts(s) {
		for _, canary := range canaries {
			if strings.Contains(text, canary) {
				t.Fatalf("outcome text leaked %q: %q", canary, text)
			}
		}
	}
}

func TestRuleAndBypassAddDialogsPayloadsAndGenericOutcomes(t *testing.T) {
	ctx := context.Background()
	fx := newFixture()
	dlg := &fakeDialog{}
	dlg.onIn = func(req InputRequest) (string, bool, error) {
		if req.AllowEmpty || req.Title == "" || req.Prompt == "" {
			t.Errorf("rule input request = %+v", req)
		}
		return "added.example", true, nil
	}
	s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
	view := s.ctl.View()

	for _, prefix := range []string{"rules.add", "bypass.add"} {
		menu, ok := findNode(view.Root, prefix)
		if !ok || menu.Kind != NodeSubmenu {
			t.Fatalf("%s submenu = %+v, ok=%t", prefix, menu, ok)
		}
		want := map[string]struct {
			label  string
			kind   contract.RuleKind
			narrow bool
		}{
			prefix + ".domain": {"Exact hostname…", contract.RuleDomain, false},
			prefix + ".suffix": {"Host and subdomains…", contract.RuleDomainSuffix, false},
			prefix + ".narrow": {"Narrow suffix (typed host and subdomains)…", contract.RuleDomainSuffix, true},
			prefix + ".ip":     {"IP address…", contract.RuleIP, false},
			prefix + ".cidr":   {"CIDR range…", contract.RuleCIDR, false},
		}
		for key, w := range want {
			n, ok := findNode(view.Root, key)
			if !ok || !n.Enabled || n.Label != w.label || n.Target.RuleKind != w.kind || n.Target.NarrowSuffix != w.narrow || n.Target.Input != "" {
				t.Fatalf("%s = %+v, ok=%t", key, n, ok)
			}
		}
	}
	if n, ok := findNode(view.Root, "rules.add.terminal"); ok {
		t.Fatalf("removed terminal row still rendered: %+v", n)
	}

	// Rule add is a job and sends the exact kind/narrow flags with the dialog
	// operand, while the outcome never echoes the operand.
	if res, err := s.ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: contract.RuleDomainSuffix, NarrowSuffix: true}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("rule add trigger = %+v, %v", res, err)
	}
	waitFor(t, "rule add job", func() bool { return s.ctl.View().Job == nil })
	reqs := requestsWithOp(s.caller, control.OpRulesAdd)
	if len(reqs) != 1 || reqs[0].Input != "added.example" || reqs[0].RuleKind != string(contract.RuleDomainSuffix) || !reqs[0].NarrowSuffix {
		t.Fatalf("rules.add requests = %+v", reqs)
	}
	if got := s.ctl.View().LastAction; got != "Approved rule added" {
		t.Fatalf("rule add last action = %q", got)
	}
	assertOutcomesNoLeak(t, s, "added.example")

	// Duplicate notice wording is generic too, with no operand or service text.
	fx = newFixture()
	fx.ruleAddNotice = "destination is already approved"
	dlg = &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "dup.example", true, nil }}
	s = newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
	if _, err := s.ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: contract.RuleDomain}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "duplicate rule add", func() bool { return s.ctl.View().Job == nil })
	if got := s.ctl.View().LastAction; got != "Rule already approved" {
		t.Fatalf("duplicate rule last action = %q", got)
	}
	assertNoLeak(t, s, "dup.example")

	// Bypass add uses its own management op and generic result.
	fx = newFixture()
	dlg = &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "bypass.example", true, nil }}
	s = newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
	if res, err := s.ctl.Trigger(ctx, ActionBypassAdd, Target{RuleKind: contract.RuleCIDR}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("bypass add trigger = %+v, %v", res, err)
	}
	waitFor(t, "bypass add job", func() bool { return s.ctl.View().Job == nil })
	reqs = requestsWithOp(s.caller, control.OpBypassAdd)
	if len(reqs) != 1 || reqs[0].Input != "bypass.example" || reqs[0].RuleKind != string(contract.RuleCIDR) {
		t.Fatalf("bypass.add requests = %+v", reqs)
	}
	if got := s.ctl.View().LastAction; got != "Bypass entry added" {
		t.Fatalf("bypass add last action = %q", got)
	}
	assertOutcomesNoLeak(t, s, "bypass.example")

	// Invalid rule kind and narrow-with-IP are rejected before the dialog opens.
	dlg = &fakeDialog{}
	s = newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
	if _, err := s.ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: "bogus"}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("invalid rule kind = %v, want ErrBlocked", err)
	}
	if _, err := s.ctl.Trigger(ctx, ActionBypassAdd, Target{RuleKind: contract.RuleIP, NarrowSuffix: true}); !errors.Is(err, ErrBlocked) {
		t.Fatalf("narrow IP bypass = %v, want ErrBlocked", err)
	}
	if in, file := dlg.counts(); in != 0 || file != 0 {
		t.Fatalf("invalid rule kinds opened dialogs: %d/%d", in, file)
	}
}

func TestPromptDialogCancellationEmptyAndErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("cancel is a silent no-op", func(t *testing.T) {
		for _, action := range []Action{ActionRuleAdd, ActionRestore, ActionPoolRealDelayTarget} {
			fx := newFixture()
			fx.status["selected_exit"] = string(fixturePoolID(0))
			dlg := &fakeDialog{
				onIn:   func(InputRequest) (string, bool, error) { return "", false, nil },
				onFile: func(FileRequest) (string, bool, error) { return "", false, nil },
			}
			s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
			target := Target{RuleKind: contract.RuleDomain}
			if action == ActionPoolRealDelayTarget {
				target = Target{}
			}
			beforeRequests := len(s.caller.requests())
			beforeNotes := len(s.notifier.all())
			beforeLast := s.ctl.View().LastAction
			beforeFP := s.ctl.View().Fingerprint
			res, err := s.ctl.Trigger(ctx, action, target)
			if err != nil || res.Status != ResultNoop || res.Message != "" {
				t.Fatalf("%s cancel = %+v, %v", action, res, err)
			}
			if len(s.caller.requests()) != beforeRequests || len(s.notifier.all()) != beforeNotes ||
				s.ctl.View().LastAction != beforeLast || s.ctl.View().Fingerprint != beforeFP || s.ctl.View().Job != nil {
				t.Fatalf("%s cancel changed state", action)
			}
		}
	})

	t.Run("required empty input is rejected before a request or job", func(t *testing.T) {
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "   ", true, nil }}
		s := newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
		beforeRequests := len(s.caller.requests())
		_, err := s.ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: contract.RuleDomain})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("empty rule add = %v, want ErrInvalidInput", err)
		}
		if len(s.caller.requests()) != beforeRequests || s.ctl.View().Job != nil {
			t.Fatal("empty input reached the socket or started a job")
		}
		if got := s.ctl.View().LastAction; got != "Failed: invalid input" {
			t.Fatalf("empty input last action = %q", got)
		}
	})

	t.Run("empty server name is allowed and clears", func(t *testing.T) {
		fx := newFixture()
		fx.config.DNSResolverServerName = "old.example"
		dlg := &fakeDialog{onIn: func(req InputRequest) (string, bool, error) {
			if !req.AllowEmpty {
				t.Errorf("server name request did not allow empty: %+v", req)
			}
			return "   ", true, nil
		}}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		if res, err := s.ctl.Trigger(ctx, ActionDNSResolverServerName, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("server name trigger = %+v, %v", res, err)
		}
		waitFor(t, "server name clear job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpConfigSet)
		if len(reqs) != 1 || reqs[0].Key != "dns.resolver_server_name" || reqs[0].Value != "" {
			t.Fatalf("server name clear requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "DNS resolver server name cleared" {
			t.Fatalf("server name clear last action = %q", got)
		}
	})

	t.Run("server name is trimmed", func(t *testing.T) {
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "  doh.example  ", true, nil }}
		s := newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
		if _, err := s.ctl.Trigger(ctx, ActionDNSResolverServerName, Target{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "server name update job", func() bool { return s.ctl.View().Job == nil })
		req := requestsWithOp(s.caller, control.OpConfigSet)
		if len(req) != 1 || req[0].Value != "doh.example" {
			t.Fatalf("server name requests = %+v", req)
		}
		if got := s.ctl.View().LastAction; got != "DNS resolver server name updated" {
			t.Fatalf("server name last action = %q", got)
		}
		assertNoLeak(t, s, "doh.example")
	})

	t.Run("empty probes targets clears", func(t *testing.T) {
		fx := newFixture()
		fx.config.Probes.Targets = []string{"tls://old.example:443"}
		dlg := &fakeDialog{onIn: func(req InputRequest) (string, bool, error) {
			if !req.AllowEmpty {
				t.Errorf("probe targets request did not allow empty: %+v", req)
			}
			return "", true, nil
		}}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		if res, err := s.ctl.Trigger(ctx, ActionConfigSetValue, Target{ConfigKey: "probes.targets"}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("probes targets clear = %+v, %v", res, err)
		}
		reqs := requestsWithOp(s.caller, control.OpConfigSet)
		if len(reqs) != 1 || reqs[0].Key != "probes.targets" || reqs[0].Value != "" {
			t.Fatalf("probes targets clear requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Setting updated: probes.targets" {
			t.Fatalf("probes targets last action = %q", got)
		}
	})

	t.Run("dialog errors are bounded and raw text stays out", func(t *testing.T) {
		const canary = "raw-dialog-secret https://203.0.113.9/x"
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "", false, errors.New(canary) }}
		s := newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
		before := len(s.caller.requests())
		_, err := s.ctl.Trigger(ctx, ActionPoolRealDelayTarget, Target{})
		if !errors.Is(err, ErrDialogUnavailable) {
			t.Fatalf("dialog error = %v, want ErrDialogUnavailable", err)
		}
		if len(s.caller.requests()) != before || s.ctl.View().Job != nil {
			t.Fatal("dialog error reached the socket or started a job")
		}
		if got := s.ctl.View().LastAction; got != "Failed: dialog unavailable" {
			t.Fatalf("dialog error last action = %q", got)
		}
		assertNoLeak(t, s, "raw-dialog-secret", "203.0.113.9", "https://")

		none := newSetup(t, newFixture(), nil)
		if _, err := none.ctl.Trigger(ctx, ActionRuleAdd, Target{RuleKind: contract.RuleDomain}); !errors.Is(err, ErrDialogUnavailable) {
			t.Fatalf("missing dialog = %v, want ErrDialogUnavailable", err)
		}
	})
}

func TestPromptDialogRunsOutsideControllerLock(t *testing.T) {
	ctx := context.Background()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var s *controllerSetup
	dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) {
		// Snapshot and View both acquire c.mu; if Trigger held it while opening
		// the dialog this would deadlock instead of returning quickly.
		done := make(chan struct{})
		go func() {
			s.ctl.Snapshot()
			s.ctl.View()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Errorf("dialog callback deadlocked against controller lock")
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return "lockcheck.example", true, nil
	}}
	s = newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
	done := make(chan struct{})
	go func() {
		_, _ = s.ctl.Trigger(ctx, ActionDiagnose, Target{})
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("dialog was never opened")
	}
	if s.ctl.View().Job != nil {
		t.Fatal("a job started before the dialog returned")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("trigger did not return after dialog")
	}
	waitFor(t, "diagnose job", func() bool { return s.ctl.View().Job == nil })
}

func TestPoolAddImportRepointRemoveSourceAndSourcesMenu(t *testing.T) {
	ctx := context.Background()

	newPoolSetup := func(fx fixture) (*controllerSetup, *fakeDialog) {
		dlg := &fakeDialog{}
		dlg.onIn = func(InputRequest) (string, bool, error) { return "vless://input-secret", true, nil }
		dlg.onFile = func(FileRequest) (string, bool, error) { return "/tmp/path-secret.txt", true, nil }
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		return s, dlg
	}

	t.Run("add exit link and file", func(t *testing.T) {
		s, dlg := newPoolSetup(newFixture())
		view := s.ctl.View()
		for key, tc := range map[string]struct{ label, kind string }{
			"pool.add.link": {"From share link…", "link"},
			"pool.add.file": {"From file…", "file"},
		} {
			n, ok := findNode(view.Root, key)
			if !ok || !n.Enabled || n.Action != ActionPoolAdd || n.Label != tc.label || n.Target.InputKind != tc.kind {
				t.Fatalf("%s = %+v, ok=%t", key, n, ok)
			}
		}
		if n, ok := findNode(view.Root, "pool.add"); !ok || n.Label != "Add exit" || n.Kind != NodeSubmenu {
			t.Fatalf("add exit submenu = %+v, ok=%t", n, ok)
		}

		node, _ := findNode(view.Root, "pool.add.link")
		if res, err := s.ctl.Trigger(ctx, node.Action, node.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("link add trigger = %+v, %v", res, err)
		}
		waitFor(t, "link add job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpPoolAdd)
		if len(reqs) != 1 || reqs[0].Input != "vless://input-secret" || reqs[0].Kind != "link" {
			t.Fatalf("pool.add link requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Added 2 valid, 1 invalid, 0 unsupported" {
			t.Fatalf("pool.add last action = %q", got)
		}
		assertNoLeak(t, s, "input-secret", "vless://")
		if _, ok := dlg.lastInput(); !ok {
			t.Fatal("link add did not use the input dialog")
		}

		node, _ = findNode(s.ctl.View().Root, "pool.add.file")
		if _, err := s.ctl.Trigger(ctx, node.Action, node.Target); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "file add job", func() bool { return s.ctl.View().Job == nil })
		reqs = requestsWithOp(s.caller, control.OpPoolAdd)
		if len(reqs) != 2 || reqs[1].Input != "/tmp/path-secret.txt" || reqs[1].Kind != "file" {
			t.Fatalf("pool.add file requests = %+v", reqs)
		}
		if _, ok := dlg.lastFile(); !ok {
			t.Fatal("file add did not use the file dialog")
		}
		assertNoLeak(t, s, "path-secret", "/tmp/")
	})

	t.Run("import source kinds use the right dialog", func(t *testing.T) {
		s, dlg := newPoolSetup(newFixture())
		view := s.ctl.View()
		want := map[string]struct {
			label string
			kind  string
			file  bool
		}{
			"pool.import.link":         {"Share link…", "link", false},
			"pool.import.file":         {"Local file…", "file", true},
			"pool.import.subscription": {"Subscription URL…", "subscription", false},
			"pool.import.v2rayn":       {"v2rayN export…", "v2rayn", true},
		}
		for key, tc := range want {
			n, ok := findNode(view.Root, key)
			if !ok || !n.Enabled || n.Action != ActionPoolImport || n.Label != tc.label || n.Target.InputKind != tc.kind {
				t.Fatalf("%s = %+v, ok=%t", key, n, ok)
			}
			beforeIn, beforeFile := dlg.counts()
			if _, err := s.ctl.Trigger(ctx, n.Action, n.Target); err != nil {
				t.Fatalf("%s trigger: %v", key, err)
			}
			waitFor(t, key+" job", func() bool { return s.ctl.View().Job == nil })
			afterIn, afterFile := dlg.counts()
			if tc.file && afterFile != beforeFile+1 {
				t.Fatalf("%s used file dialog %d times", key, afterFile-beforeFile)
			}
			if !tc.file && afterIn != beforeIn+1 {
				t.Fatalf("%s used input dialog %d times", key, afterIn-beforeIn)
			}
		}
		reqs := requestsWithOp(s.caller, control.OpImport)
		if len(reqs) != 4 {
			t.Fatalf("import requests = %d, want 4", len(reqs))
		}
		seenKinds := map[string]bool{}
		for _, req := range reqs {
			seenKinds[req.Kind] = true
		}
		for _, kind := range []string{"link", "file", "subscription", "v2rayn"} {
			if !seenKinds[kind] {
				t.Fatalf("import kind %q missing from %+v", kind, reqs)
			}
		}
		if got := s.ctl.View().LastAction; got != "Imported 3 valid, 0 invalid, 1 unsupported" {
			t.Fatalf("import last action = %q", got)
		}
		assertNoLeak(t, s, "input-secret", "path-secret")
	})

	t.Run("sources menu and per-source actions", func(t *testing.T) {
		fx := newFixture()
		fx.sources = []control.SourceRow{
			{ID: "s-file", Kind: contract.SourceFile, Label: "/home/user/secret-file.yaml", OK: true, Records: 4},
			{ID: "s-v2", Kind: contract.SourceV2rayN, OK: false, Records: 2, Error: "failed at https://203.0.113.9/sub and /tmp/secret-path"},
			{ID: "s-sub", Kind: contract.SourceSubscription, OK: true, Records: 5},
		}
		s, _ := newPoolSetup(fx)
		view := s.ctl.View()
		menu, ok := findNode(view.Root, "pool.sources")
		if !ok || menu.Label != "Sources (3)" || menu.Kind != NodeSubmenu {
			t.Fatalf("sources menu = %+v, ok=%t", menu, ok)
		}
		fileSource, ok := findNode(view.Root, "pool.source.s-file")
		if !ok || !strings.Contains(fileSource.Label, "file") || !strings.Contains(fileSource.Label, "4 records") || !strings.Contains(fileSource.Label, "ok") {
			t.Fatalf("file source node = %+v, ok=%t", fileSource, ok)
		}
		if n, ok := findNode(fileSource, "pool.source.s-file.repoint"); !ok || !n.Enabled || n.Action != ActionPoolRepoint || n.Target.SourceID != "s-file" {
			t.Fatalf("file repoint node = %+v, ok=%t", n, ok)
		}
		v2Source, _ := findNode(view.Root, "pool.source.s-v2")
		if !strings.Contains(v2Source.Label, "error") {
			t.Fatalf("failed source label = %q", v2Source.Label)
		}
		if n, ok := findNode(v2Source, "pool.source.s-v2.repoint"); !ok || n.Action != ActionPoolRepoint {
			t.Fatalf("v2rayn repoint node = %+v, ok=%t", n, ok)
		}
		subSource, _ := findNode(view.Root, "pool.source.s-sub")
		if n, ok := findNode(subSource, "pool.source.s-sub.repoint"); ok {
			t.Fatalf("subscription source offered repoint: %+v", n)
		}
		for _, label := range allLabels(view.Root) {
			for _, forbidden := range []string{"secret-file", "secret-path", "203.0.113.9", "https://", "/home/user"} {
				if strings.Contains(label, forbidden) {
					t.Fatalf("source label leaked %q: %q", forbidden, label)
				}
			}
		}

		// Refresh this source sends source_id, not all=true.
		refresh, _ := findNode(view.Root, "pool.source.s-file.refresh")
		if refresh.Action != ActionPoolRefresh || refresh.Target.SourceID != "s-file" {
			t.Fatalf("source refresh node = %+v", refresh)
		}
		if _, err := s.ctl.Trigger(ctx, refresh.Action, refresh.Target); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "source refresh", func() bool { return s.ctl.View().Job == nil })
		refreshes := requestsWithOp(s.caller, control.OpPoolRefresh)
		if len(refreshes) != 1 || refreshes[0].SourceID != "s-file" || refreshes[0].All {
			t.Fatalf("per-source refresh request = %+v", refreshes)
		}
		if got := s.ctl.View().LastAction; got != "Source refreshed" {
			t.Fatalf("per-source refresh last action = %q", got)
		}

		// Repoint uses the file dialog and never echoes the path.
		repoint, _ := findNode(view.Root, "pool.source.s-file.repoint")
		if res, err := s.ctl.Trigger(ctx, repoint.Action, repoint.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("repoint trigger = %+v, %v", res, err)
		}
		waitFor(t, "repoint job", func() bool { return s.ctl.View().Job == nil })
		repoints := requestsWithOp(s.caller, control.OpPoolRepoint)
		if len(repoints) != 1 || repoints[0].SourceID != "s-file" || repoints[0].Input != "/tmp/path-secret.txt" {
			t.Fatalf("repoint requests = %+v", repoints)
		}
		if got := s.ctl.View().LastAction; got != "Source repointed" {
			t.Fatalf("repoint last action = %q", got)
		}
		assertNoLeak(t, s, "path-secret", "/tmp/")

		// Remove keep vs purge.
		remove, _ := findNode(view.Root, "pool.source.s-file.remove")
		if remove.Label != "Remove source (keep shared exits)" || remove.Target.PurgeRecords {
			t.Fatalf("remove keep node = %+v", remove)
		}
		purge, _ := findNode(view.Root, "pool.source.s-file.remove-purge")
		if purge.Label != "Remove source and delete its exits…" || !purge.Target.PurgeRecords {
			t.Fatalf("remove purge node = %+v", purge)
		}
		if _, err := s.ctl.Trigger(ctx, purge.Action, purge.Target); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "purge source job", func() bool { return s.ctl.View().Job == nil })
		removes := requestsWithOp(s.caller, control.OpPoolRemoveSource)
		if len(removes) != 1 || removes[0].SourceID != "s-file" || !removes[0].PurgeRecords {
			t.Fatalf("remove-source requests = %+v", removes)
		}
		if got := s.ctl.View().LastAction; got != "Source and its exits removed" {
			t.Fatalf("purge last action = %q", got)
		}
		assertOutcomesNoLeak(t, s, "s-file")
	})

	t.Run("sources paginate locally", func(t *testing.T) {
		fx := newFixture()
		for i := 0; i < PageSize+3; i++ {
			fx.sources = append(fx.sources, control.SourceRow{
				ID: contract.SourceID(fmt.Sprintf("s-%02d", i)), Kind: contract.SourceFile, OK: true, Records: 1,
			})
		}
		s := newSetup(t, fx, nil)
		menu, _ := findNode(s.ctl.View().Root, "pool.sources")
		if menu.Label != fmt.Sprintf("Sources (%d)", PageSize+3) {
			t.Fatalf("sources label = %q", menu.Label)
		}
		page2, ok := directChild(menu, "pool.sources.page.2")
		if !ok || page2.Label != "Page 2/2" {
			t.Fatalf("sources page 2 = %+v, ok=%t", page2, ok)
		}
		if got := countDirectChildrenWithPrefix(menu, "pool.source."); got != PageSize {
			t.Fatalf("source page 1 nodes = %d", got)
		}
	})

	t.Run("source list failure is unavailable", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		s.caller.setFail(control.OpPoolSources, contract.ExternalToolFailed, "source list failed")
		if err := s.ctl.RefreshLists(ctx); err == nil {
			t.Fatal("pool sources failure did not surface")
		}
		if view := s.ctl.View(); view.Engine != EngineUnavailable || s.ctl.Snapshot().ListsKnown {
			t.Fatalf("pool sources failure left stale current lists: %+v", view.Engine)
		}
	})
}

func TestPoolRealDelayTargetDiagnoseAndRestoreJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("real delay target uses pool.test input and job loop", func(t *testing.T) {
		const canary = "203.0.113.9:443"
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return canary, true, nil }}
		s := newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
		node, ok := findNode(s.ctl.View().Root, "pool.realdelay.target")
		if !ok || node.Label != "Test real delay with a target…" || node.Action != ActionPoolRealDelayTarget || !node.Enabled {
			t.Fatalf("target node = %+v, ok=%t", node, ok)
		}
		if res, err := s.ctl.Trigger(ctx, node.Action, node.Target); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("real delay target trigger = %+v, %v", res, err)
		}
		waitFor(t, "real delay target job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpPoolTest)
		if len(reqs) != 1 || reqs[0].Input != canary || reqs[0].ID != "" || reqs[0].Kind != "" {
			t.Fatalf("real delay target requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Real delay target finished (1 results)" {
			t.Fatalf("real delay target last action = %q", got)
		}
		assertNoLeak(t, s, canary, "203.0.113.9")

		truncated := newFixture()
		truncated.poolTestTruncated = true
		dlg = &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return canary, true, nil }}
		s = newSetup(t, truncated, func(o *Options) { o.Dialog = dlg })
		if _, err := s.ctl.Trigger(ctx, ActionPoolRealDelayTarget, Target{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "truncated target job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; !strings.HasPrefix(got, "Real delay target stopped early") {
			t.Fatalf("truncated real delay target = %q", got)
		}
	})

	t.Run("diagnose reports attempts and eligibility without destination", func(t *testing.T) {
		const canary = "diagnose-secret.example:443"
		fx := newFixture()
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return canary, true, nil }}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		if n, ok := findNode(s.ctl.View().Root, "diagnostics.diagnose"); !ok || n.Label != "Diagnose destination…" || n.Action != ActionDiagnose || !n.Enabled {
			t.Fatalf("diagnose node = %+v, ok=%t", n, ok)
		}
		if res, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("diagnose trigger = %+v, %v", res, err)
		}
		waitFor(t, "diagnose job", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpDiagnose)
		if len(reqs) != 1 || reqs[0].Input != canary {
			t.Fatalf("diagnose requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Diagnose finished: 2 attempts · eligible" {
			t.Fatalf("diagnose last action = %q", got)
		}
		assertNoLeak(t, s, canary, "diagnose-secret")

		// Not eligible is reported honestly, still without a destination.
		fx = newFixture()
		fx.diagnose = &control.DiagnoseData{Eligible: false, Attempts: []control.AttemptView{{Kind: contract.ProbeDirectTLS, Outcome: contract.OutcomeTLSFailure}}}
		dlg = &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return canary, true, nil }}
		s = newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		if _, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "not eligible diagnose job", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "Diagnose finished: 1 attempts · not eligible" {
			t.Fatalf("not eligible diagnose last action = %q", got)
		}
		assertNoLeak(t, s, canary)
	})

	t.Run("restore uses state backup picker and refreshes every layer", func(t *testing.T) {
		const canaryPath = "/tmp/state-secret-backup.json"
		fx := newFixture()
		fx.paths = control.ConfigPathData{Config: "/opt/rl/config.json", State: "/opt/rl/state.json", Socket: "/opt/rl/run/control.sock"}
		dlg := &fakeDialog{onFile: func(FileRequest) (string, bool, error) { return canaryPath, true, nil }}
		s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
		node, ok := findNode(s.ctl.View().Root, "data.restore")
		if !ok || node.Label != "Restore backup…" || node.Action != ActionRestore || !node.Enabled {
			t.Fatalf("restore node = %+v, ok=%t", node, ok)
		}
		entered, release := s.caller.gateOn(control.OpRestore)
		res, err := s.ctl.Trigger(ctx, node.Action, node.Target)
		if err != nil || res.Status != ResultJobStarted {
			t.Fatalf("restore trigger = %+v, %v", res, err)
		}
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("restore request never reached caller")
		}
		req, ok := dlg.lastFile()
		if !ok || req.StartDir != "/opt/rl/backup" || req.FilterName != "State backups" || req.FilterPattern != "state-*.json" {
			t.Fatalf("restore file request = %+v, ok=%t", req, ok)
		}
		// Mutate every layer while restore is in flight so the post-restore
		// RefreshAll (not only RefreshCore) is what makes them visible.
		s.caller.mu.Lock()
		s.caller.fx.status["mode"] = string(contract.ModeDirectAll)
		s.caller.fx.status["warnings"] = []string{"post-restore warning"}
		s.caller.fx.rules = []control.RuleView{{ID: "r-restored", Kind: contract.RuleDomain, Host: "restored.example", Origin: contract.RuleOriginUser}}
		s.caller.fx.desktop = control.DesktopData{Environment: "KDE", Supported: true, Applied: true, Cleared: true, Notice: "restored desktop notice"}
		s.caller.fx.proxyEnv.System.Installed = true
		s.caller.fx.config.LogLevel = "debug"
		s.caller.fx.config.Diagnostics.Enabled = true
		s.caller.fx.pool = nil
		s.caller.fx.counts = poolZero()
		s.caller.mu.Unlock()
		desktopBefore := s.caller.countOp(control.OpDesktopStatus)
		configBefore := s.caller.countOp(control.OpConfigGet)
		release()
		waitFor(t, "restore completion", func() bool { return s.ctl.View().Job == nil })
		reqs := requestsWithOp(s.caller, control.OpRestore)
		if len(reqs) != 1 || reqs[0].Ref != canaryPath {
			t.Fatalf("restore requests = %+v", reqs)
		}
		if got := s.ctl.View().LastAction; got != "Backup restored" {
			t.Fatalf("restore last action = %q", got)
		}
		assertNoLeak(t, s, canaryPath, "state-secret")
		// RefreshAll reads desktop and config after the restore.
		waitFor(t, "restore full refresh", func() bool {
			snap := s.ctl.Snapshot()
			return s.caller.countOp(control.OpDesktopStatus) > desktopBefore &&
				s.caller.countOp(control.OpConfigGet) > configBefore &&
				len(snap.Rules) == 1 && snap.Rules[0].ID == "r-restored" &&
				snap.Desktop.Applied && snap.Config.LogLevel == "debug"
		})
		if n, ok := findNode(s.ctl.View().Root, "desktop.notice"); !ok || !strings.Contains(n.Label, "restored desktop notice") {
			t.Fatalf("desktop notice after restore refresh = %+v, ok=%t", n, ok)
		}
		if n, _ := findNode(s.ctl.View().Root, "settings.config"); !strings.Contains(n.Label, "log debug") {
			t.Fatalf("config summary after restore refresh = %q", n.Label)
		}
	})

	t.Run("restore start dir keeps the exact state path and rejects NUL", func(t *testing.T) {
		longState := "/tmp/" + strings.Repeat("segment-", 20) + "state.json"
		cases := []struct {
			name      string
			state     string
			wantStart string
			wantLabel string
		}{
			{
				name:      "repeated whitespace is not collapsed in StartDir",
				state:     "/opt/rl/My  Data/state.json",
				wantStart: "/opt/rl/My  Data/backup",
				wantLabel: "/opt/rl/My Data/state.json",
			},
			{
				name:      "long state path is not truncated in StartDir",
				state:     longState,
				wantStart: filepath.Dir(longState) + "/backup",
			},
			{
				name:      "NUL state path is rejected",
				state:     "/opt/rl/bad\x00/state.json",
				wantStart: "",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fx := newFixture()
				fx.paths = control.ConfigPathData{Config: "/opt/rl/config.json", State: tc.state, Socket: "/opt/rl/run/control.sock"}
				dlg := &fakeDialog{onFile: func(FileRequest) (string, bool, error) { return "", false, nil }}
				s := newSetup(t, fx, func(o *Options) { o.Dialog = dlg })
				if tc.wantLabel != "" {
					if n, ok := findNode(s.ctl.View().Root, "settings.paths"); !ok || !strings.Contains(n.Label, tc.wantLabel) {
						t.Fatalf("paths display = %+v, ok=%t, want sanitized %q", n, ok, tc.wantLabel)
					}
				}
				if res, err := s.ctl.Trigger(ctx, ActionRestore, Target{}); err != nil || res.Status != ResultNoop {
					t.Fatalf("restore trigger = %+v, %v, want silent cancel no-op", res, err)
				}
				req, ok := dlg.lastFile()
				if !ok || req.StartDir != tc.wantStart {
					t.Fatalf("restore file request = %+v, ok=%t, want StartDir %q", req, ok, tc.wantStart)
				}
				if tc.state != "" && !strings.Contains(tc.state, "\x00") {
					assertNoLeak(t, s, tc.state)
				}
			})
		}
	})
}
