package trayui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

// TestRunningJobOnlyBlocksItsOwnDomain covers the per-domain job rule: jobs in
// different resource domains run together, a running job keeps only its own
// domain disabled, and an exclusive coverage transition blocks new mutations
// while it runs. Pool selection stays available during a probe job because it
// changes no record or probe target. The probe engine is one shared resource,
// so a second probe job waits even when its own domain is free.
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
			start: ActionPoolTCPingAll,
			gate:  control.OpPoolTest,
			enabled: []string{
				"mode.targeted", "mode.stop", "udp.mode.off", "rules.r-116.remove",
				"proposals.pending.p-route-2.accept", "pool.auto",
				poolRowKey(fixturePoolID(0)) + ".select",
				"desktop.refresh", "desktop.toggle", "desktop.restore", "desktop.clear",
				"envproxy.refresh", "envproxy.mode.on", "coverage.toggle",
				"data.backup", "diagnostics.doctor", "settings.autostart",
				"diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"pool.realdelay", "pool.refresh", "pool.rerank", "pool.tcping.all",
				poolRowKey(fixturePoolID(0)) + ".test",
				"proposals.pending.p-route-2.recheck", "advanced.restart",
			},
		},
		{
			name:  "proposal recheck",
			start: ActionProposalRecheck,
			gate:  control.OpProposalsRecheck,
			enabled: []string{
				"mode.targeted", "udp.mode.off", "rules.r-116.remove", "pool.auto",
				"pool.refresh", "desktop.refresh", "desktop.toggle",
				"envproxy.refresh", "envproxy.mode.on", "coverage.toggle",
				"data.backup", "diagnostics.doctor", "settings.autostart",
				"diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"proposals.pending.p-route-2.accept", "proposals.pending.p-route-2.reject",
				"proposals.pending.p-route-2.recheck", "proposals.clear", "proposals.clear_all",
				"pool.realdelay", "pool.tcping.all", "advanced.restart",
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
				"pool.auto", "pool.realdelay", "pool.refresh", "pool.tcping.all",
				"proposals.pending.p-route-2.accept", "coverage.toggle",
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
				"pool.realdelay", "pool.refresh", "pool.tcping.all",
				"proposals.pending.p-route-2.accept", "proposals.pending.p-route-2.recheck",
				"desktop.refresh", "desktop.toggle", "envproxy.refresh", "envproxy.mode.on",
				"coverage.toggle", "diagnostics.doctor", "settings.autostart",
				"diagnostics.logpath", "quit.now",
			},
			disabled: []string{
				"data.backup", "advanced.restart",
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

// TestPoolSelectionStaysAvailableDuringEveryProbeJob covers each pool probe
// kind that shares the selection's domain. A future probeJob classification
// change cannot silently restore the original block for one of them.
func TestPoolSelectionStaysAvailableDuringEveryProbeJob(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		start  Action
		gate   string
		target Target
	}{
		{"test tcping selected exit", ActionPoolTCPing, control.OpPoolTest, Target{ExitID: contract.ExitID(fixturePoolID(0))}},
		{"test tcping", ActionPoolTCPingAll, control.OpPoolTest, Target{}},
		{"test real delay", ActionPoolRealDelay, control.OpPoolScan, Target{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSetup(t, newFixture(), nil)
			entered, release := s.caller.gateOn(tc.gate)
			if res, err := s.ctl.Trigger(ctx, tc.start, tc.target); err != nil || res.Status != ResultJobStarted {
				t.Fatalf("start %s = %+v, %v", tc.start, res, err)
			}
			<-entered
			defer release()

			for _, key := range []string{"pool.auto", poolRowKey(fixturePoolID(0)) + ".select"} {
				if n, ok := findNode(s.ctl.View().Root, key); !ok || !n.Enabled {
					t.Fatalf("%s = %+v (found %t), want enabled during %s", key, n, ok, tc.start)
				}
			}
			if res, err := s.ctl.Trigger(ctx, ActionPoolSelectAuto, Target{}); err != nil || res.Status != ResultCompleted {
				t.Fatalf("selection during %s = %+v, %v", tc.start, res, err)
			}
			if got := s.caller.countOp(control.OpPoolSelect); got != 1 {
				t.Fatalf("pool select requests during %s = %d, want 1", tc.start, got)
			}
			release()
			waitFor(t, tc.name+" job completion", func() bool { return s.ctl.View().Job == nil })
		})
	}
}

// TestJobDomainRejectsClicksAndRunsUnrelatedActions checks the same rule on the
// click path: a disabled item and a rejected click cannot disagree, and the
// selection exception holds for both the probe and refresh job kinds.
func TestJobDomainRejectsClicksAndRunsUnrelatedActions(t *testing.T) {
	ctx := context.Background()
	s := newSetup(t, newFixture(), nil)
	entered, release := s.caller.gateOn(control.OpPoolTest)
	if _, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{}); err != nil {
		t.Fatal(err)
	}
	<-entered
	defer release()

	// Selection does not conflict with a probe: probes target explicit exits
	// and pool.select is one atomic selection/policy-version commit.
	if res, err := s.ctl.Trigger(ctx, ActionPoolSelectAuto, Target{}); err != nil || res.Status != ResultCompleted {
		t.Fatalf("pool selection during a probe job = %+v, %v", res, err)
	}
	if got := s.caller.countOp(control.OpPoolSelect); got != 1 {
		t.Fatalf("pool select reached the socket %d time(s), want 1", got)
	}
	if res, err := s.ctl.Trigger(ctx, ActionModeAllProxy, Target{}); err != nil || res.Status != ResultCompleted {
		t.Fatalf("mode change during a pool job = %+v, %v", res, err)
	}
	if res, err := s.ctl.Trigger(ctx, ActionProposalAccept, Target{ProposalID: "p-route-2"}); err != nil || res.Status != ResultCompleted {
		t.Fatalf("proposal accept during a pool job = %+v, %v", res, err)
	}

	// A refresh job still owns the record set, so selection waits for it.
	release()
	waitFor(t, "pool test completion", func() bool { return s.ctl.View().Job == nil })
	refreshEntered, releaseRefresh := s.caller.gateOn(control.OpPoolRefresh)
	if _, err := s.ctl.Trigger(ctx, ActionPoolRefresh, Target{}); err != nil {
		t.Fatal(err)
	}
	<-refreshEntered
	if _, err := s.ctl.Trigger(ctx, ActionPoolSelectAuto, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("pool selection during a refresh job = %v, want ErrBusy", err)
	}
	if got := s.caller.countOp(control.OpPoolSelect); got != 1 {
		t.Fatalf("pool select requests = %d, want only the probe-time selection", got)
	}
	releaseRefresh()
	waitFor(t, "pool refresh completion", func() bool { return s.ctl.View().Job == nil })

	// A coverage transition owns the service mutation lock while it runs: a new
	// mode change must wait, not race it.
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

// TestJobsRunConcurrentlyInDifferentDomains pins the complete model: a pool
// probe and a coverage transition run together, both are shown, the exclusive
// transition blocks new mutations, and the probe job is not interrupted by it.
func TestJobsRunConcurrentlyInDifferentDomains(t *testing.T) {
	ctx := context.Background()
	s := newSetup(t, newFixture(), nil)

	poolEntered, releasePool := s.caller.gateOn(control.OpPoolTest)
	if res, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("pool test start = %+v, %v", res, err)
	}
	<-poolEntered
	defer releasePool()

	coverageEntered, releaseCoverage := s.caller.gateOn(control.OpTunEnable)
	if res, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("coverage start during a pool job = %+v, %v", res, err)
	}
	<-coverageEntered
	defer releaseCoverage()

	view := s.ctl.View()
	if len(view.Jobs) != 2 {
		t.Fatalf("jobs = %+v, want the pool probe and the coverage transition", view.Jobs)
	}
	if view.Job == nil || view.Job.Name != "pool tcping" {
		t.Fatalf("primary job = %+v, want the oldest running pool probe", view.Job)
	}
	for _, key := range []string{"job", "job.tun.enable"} {
		if n, ok := findNode(view.Root, key); !ok || n.Enabled {
			t.Fatalf("%s = %+v (found %t), want a disabled running-job row", key, n, ok)
		}
	}
	// The coverage transition owns host-wide coverage: every new mutation
	// waits, while the already-running probe job keeps its own state.
	if n, _ := findNode(view.Root, "mode.targeted"); n.Enabled {
		t.Fatal("mode enabled while a coverage transition runs")
	}
	if n, _ := findNode(view.Root, "coverage.toggle"); n.Enabled {
		t.Fatal("coverage toggle enabled while its transition runs")
	}
	if res, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second job during a coverage transition = %+v, %v, want ErrBusy", res, err)
	}
	if res, err := s.ctl.Trigger(ctx, ActionRestartEngine, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("restart during jobs = %+v, %v, want ErrBusy", res, err)
	}

	// Finishing the coverage transition leaves the pool probe running and its
	// own domain still blocked.
	releaseCoverage()
	waitFor(t, "coverage transition end", func() bool { return len(s.ctl.View().Jobs) == 1 })
	view = s.ctl.View()
	if view.Jobs[0].Name != "pool tcping" {
		t.Fatalf("remaining job = %+v, want the pool probe", view.Jobs)
	}
	if n, _ := findNode(view.Root, "coverage.toggle"); !n.Enabled {
		t.Fatal("coverage toggle stayed disabled after its transition ended")
	}

	releasePool()
	waitFor(t, "all jobs end", func() bool { return len(s.ctl.View().Jobs) == 0 })
}

// TestProcessJobsWaitForRunningJobs pins the process-job rule: restart and
// quit-with-restore cannot start while a non-exclusive job runs, and their menu
// items are disabled by the same rule as the rejected click.
func TestProcessJobsWaitForRunningJobs(t *testing.T) {
	ctx := context.Background()
	fx := newFixture()
	fx.desktop = control.DesktopData{Environment: "GNOME", Supported: true, Applied: true, PreviousSet: true}
	s := newSetup(t, fx, nil)

	entered, release := s.caller.gateOn(control.OpBackup)
	if _, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); err != nil {
		t.Fatal(err)
	}
	<-entered
	defer release()

	view := s.ctl.View()
	if n, ok := findNode(view.Root, "quit.restore"); !ok || n.Enabled {
		t.Fatalf("quit.restore = %+v (found %t), want disabled while a job runs", n, ok)
	}
	if _, err := s.ctl.Trigger(ctx, ActionQuitRestoreDesktop, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("quit-with-restore during a job = %v, want ErrBusy", err)
	}
	if _, err := s.ctl.Trigger(ctx, ActionRestartEngine, Target{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("restart during a job = %v, want ErrBusy", err)
	}
	if got := s.caller.countOp(control.OpDesktopRestore); got != 0 {
		t.Fatalf("a blocked quit-with-restore reached desktop.restore %d time(s)", got)
	}
	release()
	waitFor(t, "backup job end", func() bool { return s.ctl.View().Job == nil })
}

// TestMACActionsWaitForEveryOtherJob covers one direction of the MAC
// exclusivity rule: a running pool probe/scan, proposal recheck, update install
// or TUN transition blocks both MAC apply and revert, and the click reaches no
// MAC operation. MAC reset stays a data-only job and is not part of this rule.
func TestMACActionsWaitForEveryOtherJob(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		start  Action
		gate   string
		target Target
	}{
		{"pool tcping", ActionPoolTCPingAll, control.OpPoolTest, Target{}},
		{"pool real delay", ActionPoolRealDelay, control.OpPoolScan, Target{}},
		{"proposal recheck", ActionProposalRecheck, control.OpProposalsRecheck, Target{ProposalID: "p-route-2"}},
		{"update install", ActionUpdateInstall, control.OpUpdateInstall, Target{UpdateEngine: "xray"}},
		{"tun transition", ActionTunEnable, control.OpTunEnable, Target{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFixture()
			fx.engine, fx.update = fixtureEngineUpdate()
			s := newSetup(t, fx, nil)
			entered, release := s.caller.gateOn(tc.gate)
			if res, err := s.ctl.Trigger(ctx, tc.start, tc.target); err != nil || res.Status != ResultJobStarted {
				t.Fatalf("start %s = %+v, %v", tc.name, res, err)
			}
			<-entered
			defer release()

			if _, err := s.ctl.Trigger(ctx, ActionMACApply, Target{MACMode: macModeStable}); !errors.Is(err, ErrBusy) {
				t.Fatalf("MAC apply during %s = %v, want ErrBusy", tc.name, err)
			}
			if _, err := s.ctl.Trigger(ctx, ActionMACRevert, Target{}); !errors.Is(err, ErrBusy) {
				t.Fatalf("MAC revert during %s = %v, want ErrBusy", tc.name, err)
			}
			if got := s.caller.countOp(control.OpMACApply) + s.caller.countOp(control.OpMACRevert); got != 0 {
				t.Fatalf("MAC operation reached the socket %d time(s) during %s", got, tc.name)
			}
			release()
			waitFor(t, tc.name+" job end", func() bool { return s.ctl.View().Job == nil })
		})
	}
}

// TestMACJobBlocksEveryOtherJob covers the other direction: while MAC apply
// runs, every other job and process mutation waits, and the menu disables them.
func TestMACJobBlocksEveryOtherJob(t *testing.T) {
	ctx := context.Background()
	fx := newFixture()
	fx.engine, fx.update = fixtureEngineUpdate()
	s := newSetup(t, fx, nil)

	entered, release := s.caller.gateOn(control.OpMACApply)
	if res, err := s.ctl.Trigger(ctx, ActionMACApply, Target{MACMode: macModeStable}); err != nil || res.Status != ResultJobStarted {
		t.Fatalf("MAC apply start = %+v, %v", res, err)
	}
	<-entered
	defer release()

	others := []struct {
		name   string
		action Action
		target Target
	}{
		{"pool tcping", ActionPoolTCPingAll, Target{}},
		{"pool real delay", ActionPoolRealDelay, Target{}},
		{"proposal recheck", ActionProposalRecheck, Target{ProposalID: "p-route-2"}},
		{"update install", ActionUpdateInstall, Target{UpdateEngine: "xray"}},
		{"tun enable", ActionTunEnable, Target{}},
		{"restart", ActionRestartEngine, Target{}},
		{"quit restore", ActionQuitRestoreDesktop, Target{}},
		{"MAC revert", ActionMACRevert, Target{}},
	}
	for _, tc := range others {
		if _, err := s.ctl.Trigger(ctx, tc.action, tc.target); !errors.Is(err, ErrBusy) {
			t.Errorf("%s during MAC apply = %v, want ErrBusy", tc.name, err)
		}
	}
	view := s.ctl.View()
	for _, key := range []string{"pool.tcping.all", "pool.realdelay", "proposals.pending.p-route-2.recheck", "updates.install.xray", "coverage.toggle", "advanced.restart", "privacy.mac.revert"} {
		n, ok := findNode(view.Root, key)
		if !ok || n.Enabled {
			t.Errorf("%s enabled = %+v (found %t), want disabled during MAC apply", key, n, ok)
		}
	}
	release()
	waitFor(t, "MAC job end", func() bool { return s.ctl.View().Job == nil })
}

// TestPrimaryJobPromotesAfterFirstFinishes pins the View.Job/menu-key behavior
// when the oldest job ends before a later job: the remaining job becomes the
// primary "job" row and View.Job points at it.
func TestPrimaryJobPromotesAfterFirstFinishes(t *testing.T) {
	ctx := context.Background()
	s := newSetup(t, newFixture(), nil)

	poolEntered, releasePool := s.caller.gateOn(control.OpPoolTest)
	if _, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{}); err != nil {
		t.Fatal(err)
	}
	<-poolEntered
	defer releasePool()
	coverageEntered, releaseCoverage := s.caller.gateOn(control.OpTunEnable)
	if _, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil {
		t.Fatal(err)
	}
	<-coverageEntered
	defer releaseCoverage()

	releasePool()
	waitFor(t, "pool job end", func() bool { return len(s.ctl.View().Jobs) == 1 })
	view := s.ctl.View()
	if view.Job == nil || view.Job.Name != "tun enable" {
		t.Fatalf("primary job = %+v, want the remaining coverage transition", view.Job)
	}
	job, ok := findNode(view.Root, "job")
	if !ok || !strings.Contains(job.Label, "tun enable") || job.Enabled {
		t.Fatalf("primary job row = %+v (found %t), want the coverage transition", job, ok)
	}
	if _, ok := findNode(view.Root, "job.tun.enable"); ok {
		t.Fatal("the promoted coverage job kept its secondary key")
	}

	releaseCoverage()
	waitFor(t, "coverage transition end", func() bool { return len(s.ctl.View().Jobs) == 0 })
}

// TestStopListeningInterruptsOnlyProbeJobs pins the Stop-during-job rule: the
// service closes the probe engine, so a probe job ends as Interrupted instead
// of claiming a completed check. An unrelated job keeps running.
func TestDiagnoseJoinsSharedProbeJobRules(t *testing.T) {
	ctx := context.Background()
	newDiagnoseSetup := func() *controllerSetup {
		dlg := &fakeDialog{onIn: func(InputRequest) (string, bool, error) { return "example.com:443", true, nil }}
		return newSetup(t, newFixture(), func(o *Options) { o.Dialog = dlg })
	}

	t.Run("blocks concurrent probe jobs", func(t *testing.T) {
		s := newDiagnoseSetup()
		entered, release := s.caller.gateOn(control.OpDiagnose)
		if res, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); err != nil || res.Status != ResultJobStarted {
			t.Fatalf("diagnose trigger = %+v, %v", res, err)
		}
		<-entered
		defer release()
		view := s.ctl.View()
		for _, key := range []string{"pool.realdelay", "pool.realdelay.target", "pool.tcping.all", "proposals.pending.p-route-2.recheck"} {
			if n, ok := findNode(view.Root, key); !ok || n.Enabled {
				t.Fatalf("%s during diagnose = %+v, ok=%t, want disabled", key, n, ok)
			}
		}
		if _, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{}); !errors.Is(err, ErrBusy) {
			t.Fatalf("pool probe during diagnose = %v, want ErrBusy", err)
		}
		if _, err := s.ctl.Trigger(ctx, ActionProposalRecheck, Target{ProposalID: "p-route-2"}); !errors.Is(err, ErrBusy) {
			t.Fatalf("recheck during diagnose = %v, want ErrBusy", err)
		}
		release()
		waitFor(t, "diagnose job end", func() bool { return s.ctl.View().Job == nil })
		if got := s.ctl.View().LastAction; !strings.Contains(got, "Diagnose finished") {
			t.Fatalf("diagnose last action = %q", got)
		}
	})

	t.Run("stop listening interrupts diagnose", func(t *testing.T) {
		s := newDiagnoseSetup()
		entered, release := s.caller.gateOn(control.OpDiagnose)
		if _, err := s.ctl.Trigger(ctx, ActionDiagnose, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		if res, err := s.ctl.Trigger(ctx, ActionStopListening, Target{}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("stop during diagnose = %+v, %v", res, err)
		}
		waitFor(t, "diagnose job end after stop", func() bool { return s.ctl.View().Job == nil })
		if !notified(resultNotes(s.notifier.all()), "Interrupted") {
			t.Fatalf("notifications = %+v, want Interrupted", resultNotes(s.notifier.all()))
		}
	})
}

func TestStopListeningInterruptsOnlyProbeJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("probe job", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpPoolTest)
		if _, err := s.ctl.Trigger(ctx, ActionPoolTCPingAll, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		defer release()
		if res, err := s.ctl.Trigger(ctx, ActionStopListening, Target{}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("stop during a probe job = %+v, %v", res, err)
		}
		waitFor(t, "probe job end", func() bool { return s.ctl.View().Job == nil })
		if !notified(resultNotes(s.notifier.all()), "Interrupted") {
			t.Fatalf("notifications = %+v, want Interrupted", resultNotes(s.notifier.all()))
		}
		if !notified(resultNotes(s.notifier.all()), "Stopped listening") {
			t.Fatalf("notifications = %+v, want the stop result", resultNotes(s.notifier.all()))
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
// for restart, quit-with-restore and TUN: while one runs, every new mutation is
// blocked. Process jobs also require an empty job list; a coverage transition
// may start beside unrelated non-exclusive jobs.
func TestExclusiveJobCoversEveryMutation(t *testing.T) {
	exclusive := []Action{ActionRestartEngine, ActionQuitRestoreDesktop, ActionTunEnable, ActionTunDisable, ActionMACApply, ActionMACRevert, ActionMACReset}
	for _, a := range exclusive {
		if !exclusiveJob(a) {
			t.Errorf("%s is not marked exclusive", a)
		}
	}
	for _, a := range []Action{ActionPoolRefresh, ActionPoolTCPing, ActionPoolRealDelay, ActionProposalRecheck, ActionDesktopSet, ActionEnvSet, ActionBackup, ActionDoctor, ActionAutostartToggle, ActionUpdateCheck, ActionUpdateInstall} {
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
	// stay enabled during a job whose resource it edits. The read-only requests
	// are the only ones that stay domain-free.
	for _, a := range allActions {
		if kindOf(a) != kindRequest {
			continue
		}
		if a == ActionDesktopRefresh || a == ActionEnvRefresh || a == ActionMACStatus {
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
	// Restart/quit own the engine and cannot interleave with another job;
	// MAC apply/revert reactivate the link, so they are process jobs too. A
	// TUN transition is exclusive only while it runs.
	for _, a := range []Action{ActionRestartEngine, ActionQuitRestoreDesktop, ActionMACApply, ActionMACRevert} {
		if !processJob(a) {
			t.Errorf("%s must be a process job", a)
		}
	}
	for _, a := range []Action{ActionTunEnable, ActionTunDisable, ActionBackup, ActionPoolTCPing, ActionMACReset} {
		if processJob(a) {
			t.Errorf("%s must not require an empty job list", a)
		}
	}
}
