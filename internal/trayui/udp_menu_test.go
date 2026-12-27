package trayui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"routelatch/internal/contract"
	"routelatch/internal/control"
)

func udpMenuItem(t *testing.T, root Node, key string) Node {
	t.Helper()
	n, ok := findNode(root, key)
	if !ok {
		t.Fatalf("missing UDP menu item %q", key)
	}
	return n
}

func TestUDPMenuStatusAndRadioItems(t *testing.T) {
	s := newSetup(t, newFixture(), nil)
	view := s.ctl.View()

	udp, ok := findNode(view.Root, "udp")
	if !ok || udp.Kind != NodeSubmenu || udp.Label != "UDP" {
		t.Fatalf("udp submenu = %+v", udp)
	}
	status := udpMenuItem(t, view.Root, "udp.status")
	if status.Enabled || status.Label != "UDP: on-block" {
		t.Fatalf("udp status = %+v, want the configured mode without a route while coverage is off", status)
	}

	want := []struct {
		key   string
		label string
		mode  contract.UDPMode
	}{
		{"udp.mode.off", "Off — no UDP proxy", contract.UDPModeOff},
		{"udp.mode.on-block", "On — block pool limits (on-block)", contract.UDPModeOnBlock},
		{"udp.mode.on-fallback", "On — direct fallback (on-fallback)", contract.UDPModeOnFallback},
	}
	for _, tc := range want {
		n := udpMenuItem(t, view.Root, tc.key)
		if !n.Enabled || n.Action != ActionUDPMode || n.Target.UDPMode != tc.mode {
			t.Fatalf("%s = %+v", tc.key, n)
		}
		if n.Label != tc.label {
			t.Fatalf("%s label = %q, want %q", tc.key, n.Label, tc.label)
		}
		if checked := n.Checked && n.Check == CheckRadio; checked != (tc.mode == contract.UDPModeOnBlock) {
			t.Fatalf("%s checked = %t/%v, want only on-block checked", tc.key, n.Checked, n.Check)
		}
	}
	if reason, ok := findNode(view.Root, "udp.mode.reason"); ok {
		t.Fatalf("unexpected unavailable reason while the engine is ready: %+v", reason)
	}
}

func TestUDPMenuRouteLineFollowsTunState(t *testing.T) {
	onBlock := newFixture()
	onBlock.status["udp_mode"] = string(contract.UDPModeOnBlock)
	onBlock.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPProxied, Helper: contract.TunHelperInstalled,
	}
	view := newSetup(t, onBlock, nil).ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: on-block · route proxied" {
		t.Fatalf("on-block status = %q", got)
	}

	offDirect := newFixture()
	offDirect.status["udp_mode"] = string(contract.UDPModeOff)
	offDirect.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPDirect, Helper: contract.TunHelperInstalled,
	}
	view = newSetup(t, offDirect, nil).ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: off · route direct" {
		t.Fatalf("off/direct status = %q", got)
	}

	fallbackBlocked := newFixture()
	fallbackBlocked.status["udp_mode"] = string(contract.UDPModeOnFallback)
	fallbackBlocked.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, Helper: contract.TunHelperMissing,
	}
	view = newSetup(t, fallbackBlocked, nil).ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: on-fallback · route blocked" {
		t.Fatalf("fallback/blocked status = %q", got)
	}

	// Coverage off, unknown and starting carry no route claim: the route is only
	// known while TUN is confirmed on.
	off := newFixture()
	off.tun = contract.TunStatus{
		Desired: false, State: contract.TunOff, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPBlocked, Helper: contract.TunHelperInstalled,
	}
	view = newSetup(t, off, nil).ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: on-block" {
		t.Fatalf("coverage-off status = %q, want no route word", got)
	}

	unknown := newFixture()
	unknown.noTun = true
	view = newSetup(t, unknown, nil).ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: on-block" {
		t.Fatalf("unknown-TUN status = %q, want no route word", got)
	}
}

func TestUDPMenuRadioDispatchesThroughManagement(t *testing.T) {
	fx := newFixture()
	fx.udpClosed = control.CloseData{Count: 3, Pending: 1}
	s := newSetup(t, fx, nil)

	res, err := s.ctl.Trigger(context.Background(), ActionUDPMode, Target{UDPMode: contract.UDPModeOnFallback})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("udp mode trigger = %+v, %v", res, err)
	}
	if n := s.caller.countOp(control.OpUDPMode); n != 1 {
		t.Fatalf("udp.mode requests = %d, want 1", n)
	}
	var gotMode string
	for _, req := range s.caller.requests() {
		if req.Op == control.OpUDPMode {
			gotMode = req.Mode
		}
	}
	if gotMode != string(contract.UDPModeOnFallback) {
		t.Fatalf("udp.mode request mode = %q", gotMode)
	}

	const want = "UDP mode: on-fallback · 3 flows closed · 1 pending closed"
	if got := s.ctl.View().LastAction; got != want {
		t.Fatalf("last action = %q, want %q", got, want)
	}
	notes := resultNotes(s.notifier.all())
	if len(notes) != 1 || notes[0].Body != want || notes[0].Title != "RouteLatch" {
		t.Fatalf("notifications = %+v", notes)
	}

	view := s.ctl.View()
	if got := s.ctl.Snapshot().Status.UDPMode; got != contract.UDPModeOnFallback {
		t.Fatalf("snapshot udp mode = %q", got)
	}
	if n := udpMenuItem(t, view.Root, "udp.mode.on-fallback"); !n.Checked || n.Check != CheckRadio {
		t.Fatalf("on-fallback radio = %+v", n)
	}
	if n := udpMenuItem(t, view.Root, "udp.mode.on-block"); n.Checked {
		t.Fatalf("on-block stayed checked: %+v", n)
	}

	// Re-selecting the current mode is a harmless idempotent call with no close
	// report; it must not be rejected.
	s.caller.mu.Lock()
	s.caller.fx.udpClosed = control.CloseData{}
	s.caller.mu.Unlock()
	res, err = s.ctl.Trigger(context.Background(), ActionUDPMode, Target{UDPMode: contract.UDPModeOnFallback})
	if err != nil || res.Status != ResultCompleted {
		t.Fatalf("idempotent udp mode = %+v, %v", res, err)
	}
	if got := s.ctl.View().LastAction; got != "UDP mode: on-fallback" {
		t.Fatalf("idempotent last action = %q", got)
	}
}

func TestUDPMenuStatusLineRefreshesAfterModeChange(t *testing.T) {
	fx := newFixture()
	fx.status["udp_mode"] = string(contract.UDPModeOnBlock)
	fx.tun = contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPProxied, Helper: contract.TunHelperInstalled,
	}
	s := newSetup(t, fx, nil)
	ctx := context.Background()

	if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); err != nil {
		t.Fatal(err)
	}
	// The switch carries the preference but no applied route, so the last
	// proven route word stays until the status refresh.
	if got := udpMenuItem(t, s.ctl.View().Root, "udp.status").Label; got != "UDP: off · route proxied" {
		t.Fatalf("status after the switch = %q, want the previous proven route", got)
	}

	s.caller.setTun(contract.TunStatus{
		Desired: true, State: contract.TunOn, DNS: contract.TunDNSDirect,
		UDP: contract.TunUDPDirect, Helper: contract.TunHelperInstalled,
	})
	if err := s.ctl.RefreshStatus(ctx); err != nil {
		t.Fatal(err)
	}
	view := s.ctl.View()
	if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: off · route direct" {
		t.Fatalf("status after refresh = %q, want the refreshed route word", got)
	}
	if n := udpMenuItem(t, view.Root, "udp.mode.off"); !n.Checked || n.Check != CheckRadio {
		t.Fatalf("off radio after refresh = %+v", n)
	}
}

func TestUDPModeResultLabelUsesSingularFlow(t *testing.T) {
	got := udpModeResultLabel(contract.UDPModeOff, control.CloseData{Count: 1, Pending: 1})
	const want = "UDP mode: off · 1 flow closed · 1 pending closed"
	if got != want {
		t.Fatalf("result label = %q, want %q", got, want)
	}
}

func TestUDPMenuGating(t *testing.T) {
	ctx := context.Background()

	t.Run("exclusive job running", func(t *testing.T) {
		// A TUN transition holds the service mutation lock and owns the
		// host-wide coverage, so the UDP switch stays disabled (D56).
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpTunEnable)
		if _, err := s.ctl.Trigger(ctx, ActionTunEnable, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		view := s.ctl.View()
		for _, key := range []string{"udp.mode.off", "udp.mode.on-block", "udp.mode.on-fallback"} {
			if n := udpMenuItem(t, view.Root, key); n.Enabled {
				t.Fatalf("%s enabled while an exclusive job runs", key)
			}
		}
		reason := udpMenuItem(t, view.Root, "udp.mode.reason")
		if !strings.Contains(reason.Label, "another job is running") {
			t.Fatalf("reason = %q", reason.Label)
		}
		if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); !errors.Is(err, ErrBusy) {
			t.Fatalf("udp mode during an exclusive job = %v, want ErrBusy", err)
		}
		if s.caller.countOp(control.OpUDPMode) != 0 {
			t.Fatal("a blocked udp.mode reached the socket")
		}
		release()
		waitFor(t, "job completion", func() bool { return s.ctl.View().Job == nil })
	})

	t.Run("unrelated job running", func(t *testing.T) {
		// A backup job reads and copies state; the UDP radio is unrelated and
		// must stay clickable while it runs (D56).
		s := newSetup(t, newFixture(), nil)
		entered, release := s.caller.gateOn(control.OpBackup)
		if _, err := s.ctl.Trigger(ctx, ActionBackup, Target{}); err != nil {
			t.Fatal(err)
		}
		<-entered
		view := s.ctl.View()
		for _, key := range []string{"udp.mode.off", "udp.mode.on-block", "udp.mode.on-fallback"} {
			if n := udpMenuItem(t, view.Root, key); !n.Enabled {
				t.Fatalf("%s disabled while an unrelated job runs", key)
			}
		}
		if _, ok := findNode(view.Root, "udp.mode.reason"); ok {
			t.Fatal("udp reason row shown for an unrelated job")
		}
		if res, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); err != nil || res.Status != ResultCompleted {
			t.Fatalf("udp mode during an unrelated job = %+v, %v", res, err)
		}
		if got := s.caller.countOp(control.OpUDPMode); got != 1 {
			t.Fatalf("udp.mode requests = %d, want 1", got)
		}
		release()
		waitFor(t, "job completion", func() bool { return s.ctl.View().Job == nil })
	})

	t.Run("stopped still changes the preference", func(t *testing.T) {
		fx := newFixture()
		fx.status["mode"] = string(contract.ModeStopped)
		fx.status["listeners_open"] = false
		fx.status["resume_requires_restart"] = false
		s := newSetup(t, fx, nil)
		view := s.ctl.View()
		for _, key := range []string{"udp.mode.off", "udp.mode.on-block", "udp.mode.on-fallback"} {
			if n := udpMenuItem(t, view.Root, key); !n.Enabled {
				t.Fatalf("%s disabled in stopped mode", key)
			}
		}
		if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); err != nil {
			t.Fatalf("udp mode while stopped = %v", err)
		}
		if s.caller.countOp(control.OpUDPMode) != 1 {
			t.Fatal("stopped preference change did not reach udp.mode")
		}
	})

	t.Run("unavailable", func(t *testing.T) {
		s := newSetup(t, newFixture(), nil)
		s.caller.setTransport(true)
		if err := s.ctl.RefreshStatus(ctx); err == nil {
			t.Fatal("transport failure should be reported")
		}
		view := s.ctl.View()
		if n := udpMenuItem(t, view.Root, "udp.mode.on-block"); n.Enabled {
			t.Fatalf("radio enabled while the engine is unavailable: %+v", n)
		}
		if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("udp mode while unavailable = %v, want ErrUnavailable", err)
		}
	})

	t.Run("unknown UDP status", func(t *testing.T) {
		fx := newFixture()
		fx.noTun = true
		s := newSetup(t, fx, nil)
		view := s.ctl.View()
		if n := udpMenuItem(t, view.Root, "udp.mode.off"); n.Enabled {
			t.Fatalf("radio enabled without a UDP view: %+v", n)
		}
		reason := udpMenuItem(t, view.Root, "udp.mode.reason")
		if !strings.Contains(reason.Label, "UDP status is unavailable") {
			t.Fatalf("reason = %q", reason.Label)
		}
		if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("udp mode without a UDP view = %v, want ErrBlocked", err)
		}
		if s.caller.countOp(control.OpUDPMode) != 0 {
			t.Fatal("a blocked udp.mode reached the socket")
		}
	})

	t.Run("unknown configured mode", func(t *testing.T) {
		fx := newFixture()
		delete(fx.status, "udp_mode")
		s := newSetup(t, fx, nil)
		view := s.ctl.View()
		if got := udpMenuItem(t, view.Root, "udp.status").Label; got != "UDP: unknown" {
			t.Fatalf("status = %q", got)
		}
		if n := udpMenuItem(t, view.Root, "udp.mode.on-block"); n.Enabled {
			t.Fatalf("radio enabled without a known configured mode: %+v", n)
		}
		if _, err := s.ctl.Trigger(ctx, ActionUDPMode, Target{UDPMode: contract.UDPModeOff}); !errors.Is(err, ErrBlocked) {
			t.Fatalf("udp mode with an unknown configured mode = %v, want ErrBlocked", err)
		}
	})
}

func TestUDPMenuAndResultCarryNoDestination(t *testing.T) {
	fx := newFixture()
	fx.udpClosed = control.CloseData{Count: 1}
	s := newSetup(t, fx, nil)
	if _, err := s.ctl.Trigger(context.Background(), ActionUDPMode, Target{UDPMode: contract.UDPModeOnFallback}); err != nil {
		t.Fatal(err)
	}
	udp, _ := findNode(s.ctl.View().Root, "udp")
	walk(udp, func(n Node) {
		for _, forbidden := range []string{"example", "://", "secret", "routed."} {
			if strings.Contains(n.Label, forbidden) {
				t.Fatalf("UDP label leaked %q: %q", forbidden, n.Label)
			}
		}
	})
	for _, note := range resultNotes(s.notifier.all()) {
		for _, forbidden := range []string{"example", "://", "secret", "routed."} {
			if strings.Contains(note.Body, forbidden) {
				t.Fatalf("UDP notification leaked %q: %+v", forbidden, note)
			}
		}
	}
}
