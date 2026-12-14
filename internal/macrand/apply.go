package macrand

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Apply selects the active physical connection behind the default route,
// records its exact cloned-MAC value, switches only that property to the
// requested mode, reactivates the profile and verifies the result.
//
// On any failure after the write it restores the journaled value, reactivates
// the connection and returns a *StepError naming the failed step. The previous
// value is durable before nmcli is called, so a crash can be completed by
// Reconcile. dataDir must be an existing or creatable private data directory;
// the journal lives in a 0700 macrand subdirectory guarded by an exclusive
// lock.
func (c *Client) Apply(ctx context.Context, mode Mode, dataDir string) (Result, error) {
	if !mode.Valid() {
		return Result{}, &StepError{Step: StepDiscover, Err: fmt.Errorf("%w: unsupported mode %q", ErrInvalidInput, mode)}
	}

	lock, err := acquireJournalLock(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepLock, Err: err}
	}
	defer lock.release()

	before, err := c.status(ctx)
	if err != nil {
		return Result{}, &StepError{Step: StepStatus, Err: err}
	}
	if !before.CanModify {
		return Result{}, &StepError{
			Step: StepPerm,
			Err:  fmt.Errorf("%w (settings.modify.system=%s, settings.modify.own=%s)", ErrPermission, before.ModifyPermission, before.OwnModifyPermission),
		}
	}

	applied := modeValue(before.Target.Kind, mode)

	pending, err := loadJournal(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepJournal, Err: err}
	}
	if pending != nil {
		if pending.Phase == phaseActivated && pending.UUID == before.Target.UUID && pending.AppliedValue == applied {
			current, err := c.readProfile(ctx, pending.UUID, pending.Property)
			if err != nil {
				return Result{}, &StepError{Step: StepStatus, Err: err}
			}
			if current != pending.AppliedValue {
				return Result{}, &StepError{Step: StepJournal, Err: conflictError(current, pending.AppliedValue, pending.PreviousValue)}
			}
			st, err := c.freshStatus(ctx, true)
			if err != nil {
				return Result{}, &StepError{Step: StepStatus, Err: err}
			}
			return Result{Status: st, Changed: false, AlreadyApplied: true}, nil
		}
		return Result{}, &StepError{Step: StepJournal, Err: fmt.Errorf("%w: run Reconcile, Revert or DiscardJournal first", ErrPending)}
	}
	if before.ProfileClonedMAC == applied {
		st, err := c.freshStatus(ctx, true)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		return Result{Status: st, Changed: false, AlreadyApplied: true}, nil
	}

	j := &journal{
		Version:       journalVersion,
		UUID:          before.Target.UUID,
		Name:          before.Target.Name,
		Type:          before.Target.Type,
		Kind:          before.Target.Kind,
		Device:        before.Target.Device,
		Property:      before.Target.Property(),
		PreviousValue: before.ProfileClonedMAC,
		AppliedValue:  applied,
		LiveBefore:    before.LiveMAC,
		ActiveAtApply: true,
		Phase:         phaseWritten,
		CreatedAt:     time.Now().UTC(),
	}
	if err := saveJournal(dataDir, j); err != nil {
		return Result{}, &StepError{Step: StepJournal, Err: err}
	}

	if err := c.setProfile(ctx, j.UUID, j.Property, applied); err != nil {
		_, _, rollbackErr := c.restore(ctx, dataDir, j, true)
		return Result{}, &StepError{Step: StepModify, Err: err, RollbackErr: rollbackErr}
	}

	j.Phase = phaseModified
	if err := saveJournal(dataDir, j); err != nil {
		_, _, rollbackErr := c.restore(ctx, dataDir, j, false)
		return Result{}, &StepError{Step: StepJournal, Err: err, RollbackErr: rollbackErr}
	}
	if err := c.reactivate(ctx, j.UUID); err != nil {
		_, _, rollbackErr := c.restore(ctx, dataDir, j, false)
		return Result{}, &StepError{Step: StepActivate, Err: err, RollbackErr: rollbackErr}
	}

	verified, err := c.verifyApplied(ctx, j)
	if err != nil {
		_, _, rollbackErr := c.restore(ctx, dataDir, j, false)
		return Result{}, &StepError{Step: StepVerify, Err: err, RollbackErr: rollbackErr}
	}

	j.Phase = phaseActivated
	if err := saveJournal(dataDir, j); err != nil {
		_, _, rollbackErr := c.restore(ctx, dataDir, j, false)
		return Result{}, &StepError{Step: StepJournal, Err: err, RollbackErr: rollbackErr}
	}

	after, err := c.freshStatus(ctx, true)
	if err != nil {
		return Result{Changed: true, LiveVerified: verified}, &StepError{Step: StepStatus, Err: err}
	}
	return Result{Status: after, Changed: true, LiveVerified: verified}, nil
}

// Revert restores the journaled cloned-MAC value (including an unset value)
// and verifies the stored profile. The profile is reactivated only when it was
// active when the change was applied and NetworkManager still reports it
// active, so a revert on another network or offline never brings the old
// profile up. With no journal it is a no-op that contacts nothing, so it also
// succeeds offline with no active target. A profile edited outside RouteLatch
// is reported as ErrConflict rather than overwritten; DiscardJournal is the
// explicit way out of that state.
func (c *Client) Revert(ctx context.Context, dataDir string) (Result, error) {
	lock, err := acquireJournalLock(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepLock, Err: err}
	}
	defer lock.release()

	j, err := loadJournal(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepJournal, Err: err}
	}
	if j == nil {
		// Nothing was recorded: there is nothing to restore and no reason to
		// resolve a target or start a connection.
		return Result{Changed: false}, nil
	}
	if j.Phase == phaseReverted {
		liveVerified, err := c.verifyRevertedLive(ctx, j)
		if err != nil {
			return Result{}, &StepError{Step: StepRollback, Err: err}
		}
		if err := removeJournal(dataDir); err != nil {
			return Result{}, &StepError{Step: StepJournal, Err: err}
		}
		st, err := c.freshStatus(ctx, false)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		return Result{Status: st, Changed: false, RolledBack: true, Recovered: true, LiveVerified: liveVerified}, nil
	}
	changed, liveVerified, err := c.restore(ctx, dataDir, j, true)
	if err != nil {
		return Result{}, &StepError{Step: StepRollback, Err: err}
	}
	st, err := c.freshStatus(ctx, false)
	if err != nil {
		return Result{}, &StepError{Step: StepStatus, Err: err}
	}
	return Result{Status: st, Changed: changed, RolledBack: true, LiveVerified: liveVerified}, nil
}

// Reconcile completes or rolls back work interrupted by a crash. A journal in
// "activated" phase is a completed change and is reported as such; every other
// phase restores the previous value and removes the journal. Concurrent edits
// are never overwritten.
func (c *Client) Reconcile(ctx context.Context, dataDir string) (Result, error) {
	lock, err := acquireJournalLock(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepLock, Err: err}
	}
	defer lock.release()

	j, err := loadJournal(dataDir)
	if err != nil {
		return Result{}, &StepError{Step: StepJournal, Err: err}
	}
	if j == nil {
		st, err := c.freshStatus(ctx, false)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		return Result{Status: st, Changed: false}, nil
	}

	switch j.Phase {
	case phaseActivated:
		current, err := c.readProfile(ctx, j.UUID, j.Property)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		if current != j.AppliedValue {
			return Result{}, &StepError{Step: StepJournal, Err: conflictError(current, j.AppliedValue, j.PreviousValue)}
		}
		st, err := c.freshStatus(ctx, false)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		return Result{Status: st, Changed: false, AlreadyApplied: true}, nil
	case phaseReverted:
		liveVerified, err := c.verifyRevertedLive(ctx, j)
		if err != nil {
			return Result{}, &StepError{Step: StepRollback, Err: err}
		}
		if err := removeJournal(dataDir); err != nil {
			return Result{}, &StepError{Step: StepJournal, Err: err}
		}
		st, err := c.freshStatus(ctx, false)
		if err != nil {
			return Result{}, &StepError{Step: StepStatus, Err: err}
		}
		return Result{Status: st, Changed: false, RolledBack: true, Recovered: true, LiveVerified: liveVerified}, nil
	}

	changed, liveVerified, err := c.restore(ctx, dataDir, j, false)
	if err != nil {
		return Result{}, &StepError{Step: StepRollback, Err: err}
	}
	st, err := c.freshStatus(ctx, false)
	if err != nil {
		return Result{}, &StepError{Step: StepStatus, Err: err}
	}
	return Result{Status: st, Changed: changed, RolledBack: true, Recovered: true, LiveVerified: liveVerified}, nil
}

// freshStatus re-reads the current state after an operation. When required is
// false an unresolvable target is not an error: the operation itself may have
// left the profile inactive, and the result simply carries no status. A status
// error that is not about an unavailable target is always returned.
func (c *Client) freshStatus(ctx context.Context, required bool) (*Status, error) {
	st, err := c.status(ctx)
	if err != nil {
		if !required && (errors.Is(err, ErrNoTarget) || errors.Is(err, ErrUnmanaged) || errors.Is(err, ErrUnsupported)) {
			return nil, nil
		}
		return nil, err
	}
	return &st, nil
}

// restore returns the profile to PreviousValue. reapply forces an activation
// when the profile is still active even though it already carries the previous
// value, which an explicit Revert needs because the live device may still use
// the clone. A profile that is not active now, or was not active when the
// journal was written, is never brought up. It never overwrites a value that is
// neither the applied value nor the previous one. liveVerified reports whether
// the live address could be confirmed to be back at the previous state.
func (c *Client) restore(ctx context.Context, dataDir string, j *journal, reapply bool) (changed, liveVerified bool, err error) {
	current, err := c.readProfile(ctx, j.UUID, j.Property)
	if err != nil {
		return false, false, fmt.Errorf("read profile before restore: %w", err)
	}
	active := false
	if j.ActiveAtApply {
		active, err = c.connectionActive(ctx, j.UUID)
		if err != nil {
			return false, false, fmt.Errorf("check whether profile is active before restore: %w", err)
		}
	}

	changed = false
	switch current {
	case j.AppliedValue:
		if err := c.setProfile(ctx, j.UUID, j.Property, j.PreviousValue); err != nil {
			return false, false, fmt.Errorf("restore profile value: %w", err)
		}
		changed = true
	case j.PreviousValue:
		// Nothing to write; the profile already carries the previous value.
	default:
		return false, false, conflictError(current, j.AppliedValue, j.PreviousValue)
	}

	if !changed && (!reapply || !active) {
		j.Phase = phaseReverted
		if err := saveJournal(dataDir, j); err != nil {
			return false, false, err
		}
		return false, false, removeJournal(dataDir)
	}

	activated := false
	if active {
		if err := c.reactivate(ctx, j.UUID); err != nil {
			return changed, false, fmt.Errorf("reactivate after restore: %w", err)
		}
		activated = true
	}
	if err := c.verifyProfile(ctx, j.UUID, j.Property, j.PreviousValue); err != nil {
		return changed || activated, false, fmt.Errorf("verify restored profile: %w", err)
	}
	if active {
		liveVerified, err = c.verifyRestoredLive(ctx, j)
		if err != nil {
			return changed || activated, false, fmt.Errorf("verify restored live address: %w", err)
		}
	}
	// Record completion only after the restore is verified. A crash earlier
	// leaves a pending phase, so Reconcile retries instead of assuming success.
	j.Phase = phaseReverted
	if err := saveJournal(dataDir, j); err != nil {
		return changed || activated, liveVerified, err
	}
	return changed || activated, liveVerified, removeJournal(dataDir)
}

// verifyRevertedLive re-checks the live address of a journal whose restore was
// already recorded. An unreadable active list is an error rather than silent
// "inactive", because the device may still carry the applied clone.
func (c *Client) verifyRevertedLive(ctx context.Context, j *journal) (bool, error) {
	if !j.ActiveAtApply {
		return false, nil
	}
	active, err := c.connectionActive(ctx, j.UUID)
	if err != nil {
		return false, fmt.Errorf("check whether profile is active after restore: %w", err)
	}
	if !active {
		return false, nil
	}
	return c.verifyRestoredLive(ctx, j)
}

// verifyRestoredLive reports whether the live address can be confirmed to have
// returned to the journaled previous state. A value that cannot be proven (an
// unset, generated or unknown previous value) is reported as unverified rather
// than failed; a known expected address that does not match is an error.
func (c *Client) verifyRestoredLive(ctx context.Context, j *journal) (bool, error) {
	live, err := c.get(ctx, "GENERAL.HWADDR", "device", "show", j.Device)
	if err != nil {
		return false, err
	}
	live = normalizeMAC(live)
	if live == "" {
		return false, fmt.Errorf("device %q did not report a valid MAC address", j.Device)
	}
	if want := normalizeMAC(j.PreviousValue); want != "" {
		if strings.EqualFold(live, want) {
			return true, nil
		}
		return false, fmt.Errorf("device %q live address %q does not match restored %q", j.Device, live, want)
	}
	permanent := c.permanentMAC(ctx, Target{Device: j.Device, Kind: j.Kind})
	switch strings.ToLower(j.PreviousValue) {
	case "permanent":
		if permanent == "" {
			return false, nil
		}
		if strings.EqualFold(live, permanent) {
			return true, nil
		}
		return false, fmt.Errorf("device %q live address %q does not match its permanent address %q", j.Device, live, permanent)
	case "":
		// An unset value follows a system default, so equality with the
		// permanent address is evidence but a difference is not proof of failure.
		if permanent != "" && strings.EqualFold(live, permanent) {
			return true, nil
		}
	}
	// Returning to the address observed before the change is evidence that the
	// previous state is live again; a fresh random address has no such proof.
	if j.LiveBefore != "" && strings.EqualFold(live, j.LiveBefore) {
		return true, nil
	}
	return false, nil
}

// conflictError points the operator at the only explicit way out of a value
// this package did not write.
func conflictError(current, applied, previous string) error {
	return fmt.Errorf("%w: profile value %q is neither the applied value %q nor the previous value %q; use DiscardJournal to acknowledge and discard the stale journal",
		ErrConflict, current, applied, previous)
}

// verifyApplied checks the stored profile and the live address. verified
// reports whether the live address could be confirmed as a clone: a known
// permanent address that differs, or an observed change. A stable mode whose
// permanent address is unknown and whose live address did not change is
// reported as unverified rather than failed, because an already-applied stable
// address is legitimate.
func (c *Client) verifyApplied(ctx context.Context, j *journal) (verified bool, err error) {
	if err := c.verifyProfile(ctx, j.UUID, j.Property, j.AppliedValue); err != nil {
		return false, err
	}
	live, err := c.get(ctx, "GENERAL.HWADDR", "device", "show", j.Device)
	if err != nil {
		return false, err
	}
	live = normalizeMAC(live)
	if live == "" {
		return false, fmt.Errorf("device %q did not report a valid MAC address", j.Device)
	}
	permanent := c.permanentMAC(ctx, Target{Device: j.Device, Kind: j.Kind})
	if permanent != "" && strings.EqualFold(live, permanent) {
		return false, fmt.Errorf("device %q still uses its permanent MAC", j.Device)
	}
	changed := j.LiveBefore != "" && !strings.EqualFold(live, j.LiveBefore)
	if j.AppliedValue == string(ModeRandom) && j.LiveBefore != "" && !changed {
		return false, fmt.Errorf("random mode did not change the live MAC")
	}
	return permanent != "" || changed, nil
}

func (c *Client) verifyProfile(ctx context.Context, uuid, property, want string) error {
	got, err := c.readProfile(ctx, uuid, property)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("profile value is %q, want %q", got, want)
	}
	return nil
}

func modeValue(kind Kind, mode Mode) string {
	if mode == ModeRandom {
		return string(ModeRandom)
	}
	switch kind {
	case KindWiFi:
		return "stable-ssid"
	case KindEthernet:
		return "stable"
	default:
		return ""
	}
}
