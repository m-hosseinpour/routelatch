package engine

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"routelatch/internal/contract"
)

// ExternalExit is one Xray-native outbound the separate Xray process must
// serve. ID is the stable application identity of the exit, Tag is the engine
// tag the generated routing rule names, and Outbound is the typed document the
// external process receives. It is re-marshalled from the typed record, never
// copied from an imported link.
type ExternalExit struct {
	ID       string          `json:"id"`
	Tag      string          `json:"tag"`
	Outbound json.RawMessage `json:"outbound"`
}

// ExternalRuntime is the narrow interface for the separate Xray process
// (internal/xrayexec implements the real one behind an adapter in control).
// It is deliberately small so a local fake can prove the handoff, refusal and
// regeneration behavior without a live Xray binary.
//
// Invariants:
//   - Sync regenerates the whole document and restarts the process. Empty exits
//     stops it. On any failure no handoff is published and Healthy is false; a
//     caller must treat every external exit as undialable, never as a cue to
//     use direct or any internal engine.
//   - HandoffByID returns the loopback endpoint of one explicit exit. A missing
//     id is never permission to dial another exit or the destination directly.
//   - Stop is idempotent and withdraws every handoff.
type ExternalRuntime interface {
	Sync(ctx context.Context, exits []ExternalExit) error
	HandoffByID(id string) (contract.SidecarHandoff, bool)
	Healthy() bool
	Stop(ctx context.Context) error
}

const (
	// ReasonExternalUnavailable is the stable StatusReason for an Xray-native
	// record the engine refused because the separate process is absent, failed
	// to start, or published no handoff. Such an exit is reported and never
	// dialed, and it is never routed through direct or an internal engine.
	//
	// It describes the current process, not the record: a missing, old or
	// failed binary, runtime start/Sync failure or missing handoff must stay
	// transient so the next engine start retries the exit without a pool
	// refresh or a re-import. A caller must not persist it as a record verdict.
	ReasonExternalUnavailable = contract.ReasonExternalUnavailable

	// externalSyncTimeout bounds one process start so a stuck executable cannot
	// hold service startup indefinitely. The runtime applies the same bound
	// itself.
	externalSyncTimeout = 15 * time.Second
)

// ErrExternalUnavailable marks an AddExit/RemoveExit failure caused by the
// external process rather than by the record. A caller may keep the record
// loaded, report the condition, and retry on the next reconcile or start; it
// must never turn this into a persisted per-record verdict.
var ErrExternalUnavailable = errors.New("external Xray engine unavailable")

// IsExternalUnavailable reports whether err came from the external runtime
// being absent, failing to start, or publishing no handoff.
func IsExternalUnavailable(err error) bool {
	return errors.Is(err, ErrExternalUnavailable)
}

// externalUnavailable wraps a runtime failure with the transient marker while
// preserving the *contract.Failure for errors.As and the CLI kind mapping.
func externalUnavailable(err error) error {
	return errors.Join(ErrExternalUnavailable, err)
}

// externalExitFor projects one Xray-native spec into the external document.
func externalExitFor(spec *exitSpec) (ExternalExit, error) {
	raw, err := json.Marshal(spec.outbound)
	if err != nil {
		return ExternalExit{}, &contract.Failure{
			Kind:    contract.Internal,
			Path:    contract.PathLocal,
			Exit:    spec.exit.ID,
			Op:      "engine.external",
			Message: "the external exit document could not be encoded",
			Err:     err,
		}
	}
	return ExternalExit{ID: string(spec.exit.ID), Tag: spec.exit.Tag, Outbound: raw}, nil
}

// externalExitsFrom builds the exit list for one snapshot of specs. A spec
// whose document cannot be encoded is returned as an exclusion instead of
// aborting the whole generation; it is never dialable afterwards.
func externalExitsFrom(specs []*exitSpec) ([]ExternalExit, []ExcludedExit) {
	exits := make([]ExternalExit, 0, len(specs))
	var excluded []ExcludedExit
	for _, spec := range specs {
		if !spec.external {
			continue
		}
		exit, err := externalExitFor(spec)
		if err != nil {
			excluded = append(excluded, ExcludedExit{
				ID: spec.exit.ID, Kind: contract.Unsupported, Reason: ReasonExternalUnavailable,
				Detail: "the external exit document could not be encoded",
			})
			continue
		}
		exits = append(exits, exit)
	}
	return exits, excluded
}

// externalExitsLocked builds the list from a consistent view of the exit table.
// It must be called with e.mu held (read or write).
func (e *Engine) externalExitsLocked() ([]ExternalExit, []ExcludedExit) {
	specs := make([]*exitSpec, 0, len(e.exits))
	for _, spec := range e.exits {
		if spec.external {
			specs = append(specs, spec)
		}
	}
	return externalExitsFrom(specs)
}

// syncExternal regenerates the runtime from a prebuilt snapshot. It must NOT
// hold e.mu: a start can take externalSyncTimeout and would otherwise block
// every dial and Stop. It returns the runtime it used so a caller that loses a
// race with Stop can stop exactly that process. Callers hold e.syncMu, which
// serializes regenerations; the runtime pointer is read under e.mu so a
// concurrent Stop cannot cause a data race.
func (e *Engine) syncExternal(ctx context.Context, exits []ExternalExit) (ExternalRuntime, error) {
	e.mu.RLock()
	external := e.external
	e.mu.RUnlock()
	if external == nil {
		return nil, &contract.Failure{
			Kind:    contract.Unsupported,
			Path:    contract.PathLocal,
			Op:      "engine.external",
			Message: "the external Xray engine is unavailable; the exit was not added",
		}
	}
	return external, external.Sync(ctx, exits)
}

// syncExternalExits is the Start-time publication of handoffs. Every accepted
// Xray-native exit is handed to the separate process; an exit the process does
// not publish, and every exit after a failed Sync, is excluded with a stable
// reason. Xray-native exits have no in-process handler, so excluding them is
// the only outcome: there is no fallback to direct or an embedded engine.
func (e *Engine) syncExternalExits(accepted []*exitSpec) {
	exits, excluded := externalExitsFrom(accepted)
	e.excludeExternalExits(excluded)
	if len(exits) == 0 {
		return
	}
	if e.external == nil {
		e.excludeExternalExits(externalExclusions(exits,
			"the external Xray engine is unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), externalSyncTimeout)
	err := e.external.Sync(ctx, exits)
	cancel()
	if err != nil {
		e.excludeExternalExits(externalExclusions(exits,
			"the external Xray process did not accept the exit list"))
		return
	}
	var missing []ExternalExit
	for _, exit := range exits {
		if _, ok := e.external.HandoffByID(exit.ID); !ok {
			missing = append(missing, exit)
		}
	}
	e.excludeExternalExits(externalExclusions(missing,
		"the external Xray process published no handoff for the exit"))
}

// externalExclusions is the stable, redacted exclusion for one set of exits.
func externalExclusions(exits []ExternalExit, detail string) []ExcludedExit {
	out := make([]ExcludedExit, 0, len(exits))
	for _, exit := range exits {
		out = append(out, ExcludedExit{
			ID: contract.ExitID(exit.ID), Kind: contract.Unsupported,
			Reason: ReasonExternalUnavailable, Detail: detail, Transient: true,
		})
	}
	return out
}

// excludeExternalExits reports and removes a set of exits. It is safe at Start
// and from an AddExit regeneration.
func (e *Engine) excludeExternalExits(excluded []ExcludedExit) {
	if len(excluded) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ex := range excluded {
		delete(e.exits, ex.ID)
		e.excluded = append(e.excluded, ex)
	}
}

// externalStopped reports whether a Stop landed while a regeneration was in
// flight, in which case the runtime it used must be stopped again so no
// process outlives the stopped engine.
func (e *Engine) externalStopped(external ExternalRuntime) bool {
	e.mu.RLock()
	stopped := e.stopped
	e.mu.RUnlock()
	if !stopped || external == nil {
		return stopped
	}
	ctx, cancel := context.WithTimeout(context.Background(), externalSyncTimeout)
	defer cancel()
	_ = external.Stop(ctx)
	return true
}
