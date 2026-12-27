package app

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"routelatch/internal/trayui"
)

var errNotificationNoBus = errors.New("no session bus")

const (
	notificationObjectPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	notificationInterface  = "org.freedesktop.Notifications"
	notificationMemberAct  = "ActionInvoked"
	notificationMemberDone = "NotificationClosed"
)

// notificationActionDispatcher owns the in-memory map from a host
// notification id to the closed tray actions it was allowed to trigger. The
// body (which may include a live proposal destination, D87) is never stored
// here; entries release their action/target as soon as the host reports
// ActionInvoked or NotificationClosed, and Close drops everything pending.
type notificationActionDispatcher struct {
	conn     *dbus.Conn
	onAction func(trayui.Action, trayui.Target)

	mu      sync.Mutex
	entries map[uint32][]trayui.NotificationAction

	signals   chan *dbus.Signal
	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	matches   [][]dbus.MatchOption
}

func notificationMatchOptions(member string) []dbus.MatchOption {
	return []dbus.MatchOption{
		dbus.WithMatchObjectPath(notificationObjectPath),
		dbus.WithMatchInterface(notificationInterface),
		dbus.WithMatchMember(member),
		dbus.WithMatchSender(notificationInterface),
	}
}

func newNotificationActionDispatcher(conn *dbus.Conn, onAction func(trayui.Action, trayui.Target)) (*notificationActionDispatcher, error) {
	if conn == nil {
		return nil, errNotificationNoBus
	}
	d := &notificationActionDispatcher{
		conn:     conn,
		onAction: onAction,
		entries:  make(map[uint32][]trayui.NotificationAction),
		signals:  make(chan *dbus.Signal, 32),
		done:     make(chan struct{}),
	}
	members := []string{notificationMemberAct, notificationMemberDone}
	for _, member := range members {
		options := notificationMatchOptions(member)
		d.matches = append(d.matches, options)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := conn.AddMatchSignalContext(ctx, options...)
		cancel()
		if err != nil {
			_ = d.removeMatches()
			return nil, err
		}
	}
	conn.Signal(d.signals)
	d.wg.Add(1)
	go d.loop()
	return d, nil
}

func (d *notificationActionDispatcher) loop() {
	defer d.wg.Done()
	for {
		select {
		case <-d.done:
			return
		case sig, ok := <-d.signals:
			if !ok {
				return
			}
			d.handleSignal(sig)
		}
	}
}

func (d *notificationActionDispatcher) handleSignal(sig *dbus.Signal) {
	if d == nil || sig == nil || sig.Path != notificationObjectPath {
		return
	}
	if len(sig.Body) == 0 {
		return
	}
	id, ok := sig.Body[0].(uint32)
	if !ok {
		return
	}
	switch sig.Name {
	case notificationInterface + "." + notificationMemberAct:
		if len(sig.Body) < 2 {
			return
		}
		key, ok := sig.Body[1].(string)
		if !ok {
			return
		}
		d.invoke(id, key)
	case notificationInterface + "." + notificationMemberDone:
		d.remove(id)
	}
}

func (d *notificationActionDispatcher) register(id uint32, actions []trayui.NotificationAction) {
	if d == nil || len(actions) == 0 {
		return
	}
	copied := append([]trayui.NotificationAction(nil), actions...)
	d.mu.Lock()
	d.entries[id] = copied
	d.mu.Unlock()
}

// sendAndRegister performs the Notify call and installs the action mapping
// while holding the same lock handleSignal uses. A NotificationClosed or
// ActionInvoked signal therefore cannot overtake its notification id during
// the register window: it is serialized after the entry exists (and removes or
// invokes it normally). send must not call back into this dispatcher.
func (d *notificationActionDispatcher) sendAndRegister(send func() (uint32, error), actions []trayui.NotificationAction) (uint32, error) {
	if d == nil {
		return send()
	}
	copied := append([]trayui.NotificationAction(nil), actions...)
	d.mu.Lock()
	defer d.mu.Unlock()
	id, err := send()
	if err != nil {
		return 0, err
	}
	if len(copied) > 0 {
		d.entries[id] = copied
	}
	return id, nil
}

func (d *notificationActionDispatcher) invoke(id uint32, key string) {
	if d == nil {
		return
	}
	index, err := strconv.Atoi(key)
	if err != nil || index < 0 || strconv.Itoa(index) != key {
		return
	}
	d.mu.Lock()
	actions, ok := d.entries[id]
	if !ok || index >= len(actions) {
		d.mu.Unlock()
		return
	}
	delete(d.entries, id)
	d.mu.Unlock()
	if d.onAction != nil {
		d.onAction(actions[index].Action, actions[index].Target)
	}
}

func (d *notificationActionDispatcher) remove(id uint32) {
	if d == nil {
		return
	}
	d.mu.Lock()
	delete(d.entries, id)
	d.mu.Unlock()
}

func (d *notificationActionDispatcher) pendingCount() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.entries)
}

func (d *notificationActionDispatcher) removeMatches() error {
	if d.conn == nil || len(d.matches) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var firstErr error
	for _, options := range d.matches {
		if err := d.conn.RemoveMatchSignalContext(ctx, options...); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close unsubscribes the D-Bus signal listener and releases every pending
// action mapping. It is safe to call more than once.
func (d *notificationActionDispatcher) Close() {
	if d == nil {
		return
	}
	d.closeOnce.Do(func() {
		close(d.done)
		if d.conn != nil {
			d.conn.RemoveSignal(d.signals)
		}
		_ = d.removeMatches()
		d.wg.Wait()
		d.mu.Lock()
		clear(d.entries)
		d.mu.Unlock()
	})
}
