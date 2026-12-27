package app

import (
	"context"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"routelatch/internal/contract"
	"routelatch/internal/trayui"
)

func TestNotificationActionPairsAreKeyLabelAlternation(t *testing.T) {
	got := notificationActionPairs([]NotifyButton{
		{Key: "0", Label: "Accept"},
		{Key: "1", Label: "Reject"},
	})
	want := []string{"0", "Accept", "1", "Reject"}
	if len(got) != len(want) {
		t.Fatalf("action pairs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("action pairs = %v, want %v", got, want)
		}
	}
	if got := notificationActionPairs(nil); len(got) != 0 {
		t.Fatalf("nil buttons produced %v", got)
	}
}

func TestNotificationActionDispatcherInvokesAndReleasesEntries(t *testing.T) {
	type invoked struct {
		action trayui.Action
		target trayui.Target
	}
	var got []invoked
	d := &notificationActionDispatcher{
		onAction: func(action trayui.Action, target trayui.Target) {
			got = append(got, invoked{action: action, target: target})
		},
		entries: make(map[uint32][]trayui.NotificationAction),
		done:    make(chan struct{}),
		signals: make(chan *dbus.Signal, 1),
	}
	id := uint32(41)
	actions := []trayui.NotificationAction{
		{Label: "Accept", Action: trayui.ActionProposalAccept, Target: trayui.Target{ProposalID: "p-1"}},
		{Label: "Reject", Action: trayui.ActionProposalReject, Target: trayui.Target{ProposalID: "p-1"}},
	}
	d.register(id, actions)
	if d.pendingCount() != 1 {
		t.Fatalf("pending entries = %d, want 1", d.pendingCount())
	}
	// A signal for another object path, an unknown id, a malformed key or an
	// out-of-range index is ignored and never invokes an action.
	d.handleSignal(&dbus.Signal{
		Name: notificationInterface + "." + notificationMemberAct,
		Path: "/some/other/path", Body: []any{id, "0"},
	})
	d.handleSignal(&dbus.Signal{
		Name: notificationInterface + "." + notificationMemberAct,
		Path: notificationObjectPath, Body: []any{uint32(99), "0"},
	})
	for _, key := range []string{"x", "-1", "01", "2"} {
		d.handleSignal(&dbus.Signal{
			Name: notificationInterface + "." + notificationMemberAct,
			Path: notificationObjectPath, Body: []any{id, key},
		})
	}
	// Those malformed signals remove nothing, so the valid button still fires.
	if d.pendingCount() != 1 {
		t.Fatalf("malformed signal cleared the entry: count=%d", d.pendingCount())
	}
	d.handleSignal(&dbus.Signal{
		Name: notificationInterface + "." + notificationMemberAct,
		Path: notificationObjectPath, Body: []any{id, "1"},
	})
	if len(got) != 1 || got[0].action != trayui.ActionProposalReject || got[0].target.ProposalID != "p-1" {
		t.Fatalf("invoked actions = %+v", got)
	}
	if d.pendingCount() != 0 {
		t.Fatalf("action entry survived ActionInvoked: count=%d", d.pendingCount())
	}

	// NotificationClosed removes the entry without invoking anything (the
	// normal timeout/dismiss path); Close drops any remaining mappings.
	d.register(id, actions)
	d.handleSignal(&dbus.Signal{
		Name: notificationInterface + "." + notificationMemberDone,
		Path: notificationObjectPath, Body: []any{id, uint32(1)},
	})
	if d.pendingCount() != 0 || len(got) != 1 {
		t.Fatalf("NotificationClosed result: count=%d invoked=%+v", d.pendingCount(), got)
	}
	d.register(42, actions)
	d.Close()
	if d.pendingCount() != 0 {
		t.Fatalf("Close left %d pending entries", d.pendingCount())
	}
}

// TestNotificationActionDispatcherRegistersBeforeEarlySignal covers the
// send/register window: NotificationClosed or ActionInvoked arriving while
// Notify is still in progress is processed only after the mapping exists.
func TestNotificationActionDispatcherRegistersBeforeEarlySignal(t *testing.T) {
	got := make(chan trayui.NotificationAction, 1)
	d := &notificationActionDispatcher{
		onAction: func(action trayui.Action, target trayui.Target) {
			got <- trayui.NotificationAction{Action: action, Target: target}
		},
		entries: make(map[uint32][]trayui.NotificationAction),
		done:    make(chan struct{}),
		signals: make(chan *dbus.Signal, 1),
	}
	actions := []trayui.NotificationAction{{
		Label: "Accept", Action: trayui.ActionProposalAccept,
		Target: trayui.Target{ProposalID: "p-register"},
	}}
	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	sendDone := make(chan error, 1)
	go func() {
		_, err := d.sendAndRegister(func() (uint32, error) {
			close(sendEntered)
			<-releaseSend
			return 17, nil
		}, actions)
		sendDone <- err
	}()
	<-sendEntered
	signalDone := make(chan struct{})
	go func() {
		d.handleSignal(&dbus.Signal{
			Name: notificationInterface + "." + notificationMemberAct,
			Path: notificationObjectPath, Body: []any{uint32(17), "0"},
		})
		close(signalDone)
	}()
	// The signal must wait for the send+register critical section; before
	// release the action cannot have fired.
	select {
	case a := <-got:
		t.Fatalf("action fired before registration: %+v", a)
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseSend)
	if err := <-sendDone; err != nil {
		t.Fatalf("sendAndRegister: %v", err)
	}
	select {
	case <-signalDone:
	case <-time.After(2 * time.Second):
		t.Fatal("early signal stayed blocked after registration")
	}
	select {
	case a := <-got:
		if a.Action != trayui.ActionProposalAccept || a.Target.ProposalID != "p-register" {
			t.Fatalf("invoked action = %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("early ActionInvoked was dropped")
	}

	// An early NotificationClosed removes the mapping after registration.
	sendEntered = make(chan struct{})
	releaseSend = make(chan struct{})
	go func() {
		_, err := d.sendAndRegister(func() (uint32, error) {
			close(sendEntered)
			<-releaseSend
			return 18, nil
		}, actions)
		sendDone <- err
	}()
	<-sendEntered
	closed := make(chan struct{})
	go func() {
		d.handleSignal(&dbus.Signal{
			Name: notificationInterface + "." + notificationMemberDone,
			Path: notificationObjectPath, Body: []any{uint32(18), uint32(1)},
		})
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("NotificationClosed ran during sendAndRegister")
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseSend)
	<-sendDone
	<-closed
	if d.pendingCount() != 0 {
		t.Fatalf("early NotificationClosed left %d entries", d.pendingCount())
	}
}

func TestTrayNotifierKeepsActionableProposalsSeparateAndUndeduplicated(t *testing.T) {
	sent := make(chan trayui.Notification, 8)
	notifier := newTrayActionNotifier(func(ctx context.Context, note trayui.Notification) (uint32, error) {
		sent <- note
		return 1, nil
	})
	note := trayui.Notification{
		Title: "RouteLatch", Body: "New route proposal: live.example:443",
		Actions: []trayui.NotificationAction{{
			Label: "Accept", Action: trayui.ActionProposalAccept,
			Target: trayui.Target{ProposalID: "p-1"},
		}},
	}
	notifier.Notify(note)
	notifier.Notify(note) // same body is intentionally not deduplicated by body
	notifier.Notify(trayui.Notification{Title: "RouteLatch", Body: "Rule removed"})
	for i, want := range []string{note.Body, note.Body, "Rule removed"} {
		select {
		case got := <-sent:
			if got.Body != want {
				t.Fatalf("notification %d = %+v, want body %q", i, got, want)
			}
			if i < 2 && (len(got.Actions) != 1 || got.Actions[0].Label != "Accept") {
				t.Fatalf("notification %d lost actions: %+v", i, got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("notification %d was not delivered", i)
		}
	}
	_ = notifier.Close()
}

// TestTrayNotifierDeliversMoreThanOldCapAndDiscardsQueueOnClose covers the
// per-pending-proposal queue contract: no fixed threshold drops cards, and
// Close stops immediately instead of sending queued proposal notifications.
func TestTrayNotifierDeliversMoreThanOldCapAndDiscardsQueueOnClose(t *testing.T) {
	sent := make(chan trayui.Notification, 128)
	notifier := newTrayActionNotifier(func(ctx context.Context, note trayui.Notification) (uint32, error) {
		sent <- note
		return 1, nil
	})
	action := trayui.NotificationAction{Label: "Reject", Action: trayui.ActionProposalReject, Target: trayui.Target{ProposalID: "p-many"}}
	const total = 40
	for i := 0; i < total; i++ {
		body := "New route proposal: proposal-" + string(rune('a'+i%26)) + ".example:443"
		notifier.Notify(trayui.Notification{
			Title: "RouteLatch", Body: body, Actions: []trayui.NotificationAction{action},
		})
	}
	for i := 0; i < total; i++ {
		select {
		case <-sent:
		case <-time.After(2 * time.Second):
			t.Fatalf("proposal notification %d of %d was dropped", i, total)
		}
	}
	_ = notifier.Close()

	// While one notification is in flight, queued cards are dropped on Close
	// rather than each waiting for its own delivery timeout.
	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	delivered := make(chan string, 8)
	notifier = newTrayActionNotifier(func(ctx context.Context, note trayui.Notification) (uint32, error) {
		select {
		case sendEntered <- struct{}{}:
		default:
		}
		<-releaseSend
		delivered <- note.Body
		return 1, nil
	})
	notifier.Notify(trayui.Notification{Title: "RouteLatch", Body: "first", Actions: []trayui.NotificationAction{action}})
	select {
	case <-sendEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("first notification did not start")
	}
	for i := 0; i < 5; i++ {
		notifier.Notify(trayui.Notification{Title: "RouteLatch", Body: "queued", Actions: []trayui.NotificationAction{action}})
	}
	closed := make(chan struct{})
	go func() {
		_ = notifier.Close()
		close(closed)
	}()
	// Shutdown must be waiting on the in-flight send, not draining the queue;
	// releasing the send lets Close finish promptly with only that one card.
	time.Sleep(50 * time.Millisecond)
	close(releaseSend)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close waited on queued proposal notifications")
	}
	if got := <-delivered; got != "first" {
		t.Fatalf("in-flight card = %q, want first", got)
	}
	select {
	case got := <-delivered:
		t.Fatalf("queued card %q was delivered after Close", got)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestTrayNotifierActionNotificationSanitizesSenderFields(t *testing.T) {
	sent := make(chan trayui.Notification, 1)
	notifier := newTrayActionNotifier(func(ctx context.Context, note trayui.Notification) (uint32, error) {
		sent <- note
		return 2, nil
	})
	notifier.Notify(trayui.Notification{
		Title: "RouteLatch\x1b[31m", Body: "New route proposal: evil\x1b[2J\r\n.example:443",
		Actions: []trayui.NotificationAction{{
			Label: "Reject\x1b[2J", Action: trayui.ActionProposalReject,
			Target: trayui.Target{ProposalID: contract.ProposalID("p-2")},
		}},
	})
	select {
	case got := <-sent:
		for _, text := range []string{got.Title, got.Body, got.Actions[0].Label} {
			for _, r := range text {
				if r == '\x1b' || r == '\r' || r == '\n' {
					t.Fatalf("unsanitized control sequence in %q", text)
				}
			}
		}
		if len(got.Actions) != 1 || got.Actions[0].Target.ProposalID != "p-2" {
			t.Fatalf("sanitized notification lost its target: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("notification was not delivered")
	}
	_ = notifier.Close()
}
