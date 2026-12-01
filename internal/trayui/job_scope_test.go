package trayui

import (
	"context"
	"errors"
	"testing"

	"routelatch/internal/control"
)

// TestRunningJobOnlyBlocksItsOwnDomain covers D56: a long job keeps the single
// job slot and its own resource domain disabled, while unrelated actions stay
// usable. Jobs that own the engine or host-wide coverage stay exclusive.
func TestRunningJobOnlyBlocksItsOwnDomain(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name     string
		start    Action
		gate     string
		enabled  []string
		disabled []string
	}{
		{
			name:  "pool probe",
			start: ActionPoolTestFirst20,
			gate:  control.OpPoolTest,
			enabled: []string{
				"mode.targeted", "mode.stop", "udp.mode.off", "rules.r-116.remove",
				"proposals.pending.p-route-2.accept", "desktop.refresh", "envproxy.refresh",
				"diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"pool.auto", "pool.scan", "pool.refresh", "pool.rerank", "pool.test.first20",
				"proposals.pending.p-route-2.recheck", "coverage.toggle", "desktop.toggle",
				"envproxy.mode.on", "data.backup", "diagnostics.doctor", "settings.autostart",
				"advanced.restart",
			},
		},
		{
			name:  "proposal recheck",
			start: ActionProposalRecheck,
			gate:  control.OpProposalsRecheck,
			enabled: []string{
				"mode.targeted", "udp.mode.off", "rules.r-116.remove", "pool.auto",
				"desktop.refresh", "envproxy.refresh", "diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"proposals.pending.p-route-2.accept", "proposals.pending.p-route-2.reject",
				"proposals.pending.p-route-2.recheck", "proposals.clear", "proposals.clear_all",
				"coverage.toggle", "desktop.toggle", "envproxy.mode.on", "data.backup",
				"diagnostics.doctor", "settings.autostart", "advanced.restart", "pool.scan",
			},
		},
		{
			name:  "coverage transition",
			start: ActionTunEnable,
			gate:  control.OpTunEnable,
			enabled: []string{
				"desktop.refresh", "envproxy.refresh", "diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"mode.targeted", "mode.stop", "udp.mode.off", "rules.r-116.remove",
				"pool.auto", "proposals.pending.p-route-2.accept", "coverage.toggle",
				"desktop.toggle", "envproxy.mode.on", "data.backup", "diagnostics.doctor",
				"settings.autostart", "advanced.restart",
			},
		},
		{
			name:  "backup",
			start: ActionBackup,
			gate:  control.OpBackup,
			enabled: []string{
				"mode.targeted", "udp.mode.off", "rules.r-116.remove", "pool.auto",
				"proposals.pending.p-route-2.accept", "desktop.refresh", "envproxy.refresh",
				"diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"data.backup", "coverage.toggle", "desktop.toggle", "envproxy.mode.on",
				"diagnostics.doctor", "settings.autostart", "advanced.restart", "pool.scan",
				"proposals.pending.p-route-2.recheck",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			entered, release := s.caller.gateOn(tc.gate)
			var target Target
			if tc.start == ActionProposalRecheck {
				target = Target{ProposalID: "p-route-2"}
			}
			res, err := s.ctl.Trigger(ctx, tc.start, target)
			if err != nil || res.Status != ResultJobStarted {
				t.Fatalf("start %s = %+v, %v", tc.start, res, err)
			}
			<-entered
			defer release()

			view := s.ctl.View()
			if view.Job == nil {
				t.Fatal("no running job in the view")
			}
			for _, key := range tc.enabled {
				n, ok := findNode(view.Root, key)
				if !ok || !n.Enabled {
					t.Errorf("%s enabled = %+v (found %t), want enabled", key, n, ok)
				}
			}
			for _, key := range tc.disabled {
				n, ok := findNode(view.Root, key)
				if !ok || n.Enabled {
					t.Errorf("%s enabled = %+v (found %t), want disabled", key, n, ok)
				}
			}
			release()
			waitFor(t, "job completion", func() bool { return s.ctl.View().Job == nil })
		})
	}
}

// TestJobDomainRejectsClicksAndRunsUnrelatedActions checks the same rule on the
// click path: a disabled item and a rejected click cannot disagree (D56).
func TestJobDomainRejectsClicksAndRunsUnrelatedActions(t *testing.T) {
	ctx := context.Background()
	s := newSetup(t, newFixture(), nil)
	entered, release := s.caller.gateOn(control.OpPoolTest)
	if _, err := s.ctl.Trigger(ctx, ActionPoolTestFirst20, Target{}); err != nil {
		t.Fatal(err)
	}
	<-entered
	defer release()

	if _, err := s.ctl.Trigger(ctx, ActionPoolSelectAuto, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("pool change during a pool job = %v, want ErrBusy", err)
	}
	if got := s.caller.countOp(control.OpPoolSelect); got != 0 {
		t.Fatalf("blocked pool select reached the socket %d time(s)", got)
	}
	if res, err := s.ctl.Trigger(ctx, ActionModeAllProxy, Target{}); err != nil || res.Status != ResultCompleted {
		t.Fatalf("mode change during a pool job = %+v, %v", res, err)
	}
	if res, err := s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: "p-route-2"}); err != nil || res.Status != ResultCompleted {
		t.Fatalf("proposal accept during a pool job = %+v, %v", res, err)
	}

	// A coverage transition owns the service mutation lock: mode must wait,
	// not race it.
	release()
	waitFor(t, "pool test completion", func() bool { return s.ctl.View().Job == nil })
	entered, release = s.caller.gateOn(control.OpTunEnable)
	if _, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil {
		t.Fatal(err)
	}
	<-entered
	defer release()
	if _, err := s.ctl.Trigger(ctx, ActionModeTargeted, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("mode during a coverage transition = %v, want ErrBusy", err)
	}
	if got := s.caller.countOp(control.OpMode); got != 1 {
		t.Fatalf("mode requests = %d, want only the earlier unrelated change", got)
	}
	release()
	waitFor(t, "coverage job completion", func() bool { return s.ctl.View().Job == nil })
}

// TestStopListeningInterruptsOnlyProbeJobs pins the Stop-during-job rule: the
// service closes the probe engine, so a probe job ends as Interrupted instead
// of claiming a completed check. An unrelated job keeps running.
func TestStopListeningInterruptsOnlyProbeJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("probe job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpPoolTest)
		if _, err := s.ctl.Trigger(ctx, ActionPoolTestFirst20, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		if res, err := s.ctl.Trigger(ctx, ActionStopListening, Target{}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("stop during a probe job = %+v, %v", res, err)
		}
		waitFor(t, "probe job end", func() bool { return s.ctl.View().Job == nil })
		if !notified(s.notifier.all(), "Interrupted") {
			t.Fatalf("notifications = %+v, want Interrupted", s.notifier.all())
		}
		if !notified(s.notifier.all(), "Stopped listening") {
			t.Fatalf("notifications = %+v, want the stop result", s.notifier.all())
		}
	})

	t.Run("unrelated job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpBackup)
		if _, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		if res, err := s.ctl.Trigger(ctx, ActionStopListening, Target{}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("stop during an unrelated job = %+v, %v", res, err)
		}
		if s.ctl.View().Job == nil {
			t.Fatal("an unrelated job was interrupted by stop listening")
		}
		release()
		waitFor(t, "backup job end", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; got != "Backup created" {
			t.Fatalf("last action = %q, want the backup result", got)
		}
	})
}

func notified(notes []Notification, body string) bool {
	for _, n := range notes {
		if n.Body == body {
			return true
		}
	}
	return false
}

// TestExclusiveJobCoversEveryMutation keeps the explicit exclusivity contract
// for restart and quit-with-restore, including jobs added later.
func TestExclusiveJobCoversEveryMutation(t *testing.T) {
	exclusive := []Action{ActionRestartEngine, ActionQuitRestoreDesktop, ActionTunEnable, ActionTunDisable}
	for _, a := range exclusive {
		if !exclusiveJob(a) {
			t.Errorf("%s is not marked exclusive", a)
		}
	}
	for _, a := range []Action{ActionPoolRefresh, ActionPoolTest, ActionPoolScan, ActionProposalRecheck, ActionDesktopSet, ActionEnvSet, ActionBackup, ActionDoctor, ActionAutostartToggle} {
		if exclusiveJob(a) {
			t.Errorf("job %s must keep its own domain only", a)
		}
	}
	// Every job must have a domain, otherwise its own mutations would race it.
	for _, a := range allActions {
		if _, isJob := jobName(a); isJob && actionDomain(a) == domainNone {
			t.Errorf("job %s has no job domain", a)
		}
	}
	// Every mutating management action must have a domain, otherwise it would
	// stay enabled during a non-exclusive job whose resource it edits. The two
	// status reads are the only requests that must stay domain-free.
	for _, a := range allActions {
		if kindOf(a) != kindRequest {
			continue
		}
		if a == ActionDesktopRefresh || a == ActionEnvRefresh {
			if actionDomain(a) != domainNone {
				t.Errorf("read-only action %s must not have a job domain", a)
			}
			continue
		}
		if actionDomain(a) == domainNone {
			t.Errorf("mutating action %s has no job domain", a)
		}
	}
	if actionDomain(ActionStopListening) == domainNone || actionDomain(ActionStopListening) == domainEngine {
		t.Fatal("stop listening must stay a mode action")
	}
}
