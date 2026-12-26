package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/engine"
	"routelatch/internal/imports"
	"routelatch/internal/pool"
	"routelatch/internal/probes"
)

// PoolListData is the `pool list` payload. Rows never carry credentials, a
// share link or a source origin.
type PoolListData struct {
	Records   []pool.Row  `json:"records"`
	Counts    pool.Counts `json:"counts"`
	Truncated bool        `json:"truncated"`
}

func (s *Service) listPool(ctx context.Context, limit, offset int) (PoolListData, error) {
	if err := ctx.Err(); err != nil {
		return PoolListData{}, err
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	snap := s.Snapshot()
	p := s.poolView(snap.State, s.now().UTC())
	rows := p.List()
	total := len(rows)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := make([]pool.Row, 0, end-offset)
	for _, row := range rows[offset:end] {
		row.DisplayName = SanitizeTerminal(row.DisplayName)
		row.Reason = SanitizeTerminal(row.Reason)
		row.UDPCapability = s.udpCapabilityDisplay(contract.ExitID(row.ID))
		page = append(page, row)
	}
	return PoolListData{Records: page, Counts: p.Counts(), Truncated: end < total}, nil
}

// SourceRow is one `pool sources` row. It keeps the refresh source fields
// (id, ok, records, error) plus the identifying metadata, and never carries
// Origin: a file path or subscription URL is secret-bearing.
type SourceRow struct {
	ID          contract.SourceID   `json:"id"`
	Kind        contract.SourceKind `json:"kind"`
	Label       string              `json:"label"`
	OK          bool                `json:"ok"`
	Records     int                 `json:"records"`
	RefreshedAt time.Time           `json:"refreshed_at,omitzero"`
	Error       string              `json:"error,omitempty"`
	LastErrorAt time.Time           `json:"last_error_at,omitzero"`
}

// PoolSourcesData is the `pool sources` payload.
type PoolSourcesData struct {
	Sources []SourceRow `json:"sources"`
}

// listPoolSources reports every configured source and its persisted last
// error, so a broken file source is visible without running a refresh.
func (s *Service) listPoolSources(ctx context.Context) (PoolSourcesData, error) {
	if err := ctx.Err(); err != nil {
		return PoolSourcesData{}, err
	}
	snap := s.Snapshot()
	sources := append([]contract.Source(nil), snap.State.Sources...)
	sort.SliceStable(sources, func(i, j int) bool {
		if sources[i].Order != sources[j].Order {
			return sources[i].Order < sources[j].Order
		}
		return sources[i].ID < sources[j].ID
	})
	rows := make([]SourceRow, 0, len(sources))
	for _, src := range sources {
		rows = append(rows, SourceRow{
			ID: src.ID, Kind: src.Kind, Label: SanitizeTerminal(src.Label),
			OK: src.LastError == "", Records: countSourceRecords(snap.State, src.ID),
			RefreshedAt: src.RefreshedAt,
			Error:       SanitizeTerminal(src.LastError), LastErrorAt: src.LastErrorAt,
		})
	}
	return PoolSourcesData{Sources: rows}, nil
}

// AddData is the shared shape of `pool add` and `import`.
type AddData struct {
	SourceID contract.SourceID `json:"source_id"`
	Records  RecordCounts      `json:"records"`
	Notices  []string          `json:"notices,omitempty"`
}

// RecordCounts is the documented valid/invalid/unsupported triple.
type RecordCounts struct {
	Valid       int `json:"valid"`
	Invalid     int `json:"invalid"`
	Unsupported int `json:"unsupported"`
}

func addData(result imports.AddResult) AddData {
	notices := make([]string, len(result.Notices))
	for i, n := range result.Notices {
		notices[i] = SanitizeTerminal(n)
	}
	return AddData{
		SourceID: result.SourceID,
		Records:  RecordCounts{Valid: result.Valid, Invalid: result.Invalid, Unsupported: result.Unsupported},
		Notices:  notices,
	}
}

func (s *Service) poolAdd(ctx context.Context, req Request) (AddData, error) {
	if err := s.stoppedFailure("pool.add"); err != nil {
		return AddData{}, err
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return AddData{}, usage("pool add needs a share link or a file path")
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	data, err := s.addAndReload(ctx, func() (imports.AddResult, error) {
		if kind == "file" || kind == "" && isRegularFile(input) {
			return s.refresher.AddFile(ctx, contract.SourceFile, filepath.Base(input), input)
		}
		return s.refresher.AddLink(ctx, input)
	})
	if err != nil {
		return data, err
	}
	s.logger.Logf(levelInfo, "pool.add", "source=%s valid=%d invalid=%d unsupported=%d", data.SourceID, data.Records.Valid, data.Records.Invalid, data.Records.Unsupported)
	return data, nil
}

func (s *Service) importSource(ctx context.Context, req Request) (AddData, error) {
	if err := s.stoppedFailure("import"); err != nil {
		return AddData{}, err
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return AddData{}, usage("import needs a link, file path or subscription URL")
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	data, err := s.addAndReload(ctx, func() (imports.AddResult, error) {
		switch kind {
		case "link":
			return s.refresher.AddLink(ctx, input)
		case "file":
			return s.refresher.AddFile(ctx, contract.SourceFile, filepath.Base(input), input)
		case "v2rayn", "v2rayN":
			return s.refresher.AddFile(ctx, contract.SourceV2rayN, filepath.Base(input), input)
		case "subscription":
			return s.refresher.AddSubscription(ctx, "subscription", input)
		default:
			return imports.AddResult{}, usage("import kind must be link, file, subscription or v2rayn")
		}
	})
	if err != nil {
		return data, err
	}
	s.logger.Logf(levelInfo, "pool.import", "source=%s valid=%d invalid=%d unsupported=%d", data.SourceID, data.Records.Valid, data.Records.Invalid, data.Records.Unsupported)
	return data, nil
}

// buildCheck runs the engine's record validation before the import commit,
// with the same stream-shaping options Start will use. A record-specific
// rejection is downgraded to unsupported; an unexpected error aborts the import
// before anything is written.
func (s *Service) buildCheck(rec contract.Record) (string, error) {
	err := engine.CheckRecordWithOptions(rec, engine.Options{
		FragmentTLSHello: s.Snapshot().Config.TLSFragment,
	})
	if err == nil {
		return "", nil
	}
	var failure *contract.Failure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case contract.Unsupported, contract.ImportInvalid:
			return engine.ReasonRecordRejected, nil
		}
	}
	return "", err
}

// markEngineExcludedLocked persists the engine's per-record exclusions so pool
// list/status never claim a record is usable when the engine refused it. The
// caller holds pubMu (startNetwork's exclusion path or restore).
func (s *Service) markEngineExcludedLocked(ctx context.Context, excluded []engine.ExcludedExit) error {
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		for _, ex := range excluded {
			for i := range st.Records {
				if contract.ExitID(st.Records[i].ID) != ex.ID {
					continue
				}
				if st.Records[i].Status == contract.RecordInvalid {
					continue
				}
				st.Records[i].Status = contract.RecordUnsupported
				st.Records[i].StatusReason = ex.Reason
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	nextPolicy, err := s.rebuildPolicy(after)
	if err != nil {
		return err
	}
	s.commitSnapshotLocked(after, nextPolicy)
	return nil
}

// rollbackImport restores the pre-import records, sources and selection after a
// later reload step failed. The policy version is never allowed to move
// backwards; a selection restore that changes the policy advances it.
func (s *Service) rollbackImport(ctx context.Context, before contract.Snapshot) error {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	current := s.Snapshot()
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		policyChanged := st.Mode != before.State.Mode ||
			st.SelectedExit != before.State.SelectedExit ||
			!reflect.DeepEqual(st.Rules, before.State.Rules)
		currentVersion := st.PolicyVersion
		st.Records = append([]contract.Record(nil), before.State.Records...)
		st.Sources = append([]contract.Source(nil), before.State.Sources...)
		st.Health = append([]contract.ExitHealth(nil), before.State.Health...)
		st.SelectedExit = before.State.SelectedExit
		if policyChanged && st.PolicyVersion <= currentVersion {
			st.PolicyVersion = currentVersion + 1
		}
		return nil
	})
	if err != nil {
		return err
	}
	nextPolicy, err := s.rebuildPolicy(after)
	if err != nil {
		return err
	}
	s.commitSnapshotLocked(after, nextPolicy)
	// Undo exits that were already added to the live engine before the
	// failure, so engine and persisted state agree.
	return s.reconcileExits(ctx, current, after)
}

// addAndReload runs one import with a pre-import snapshot. If the post-commit
// engine/policy reload fails, the imported state is rolled back so the command's
// non-zero exit never leaves the record stored.
func (s *Service) addAndReload(ctx context.Context, do func() (imports.AddResult, error)) (AddData, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before, err := s.store.Load(ctx)
	if err != nil {
		return AddData{}, mapImportError(err)
	}
	result, err := do()
	if err != nil {
		return AddData{}, mapImportError(err)
	}
	notices, err := s.reloadAfterImportReport(ctx)
	if err != nil {
		// The rollback must still run when the caller's request context is
		// already canceled or expired; otherwise the failed import would be
		// reported with a non-zero exit while its record stayed persisted.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if rbErr := s.rollbackImport(rollbackCtx, before); rbErr != nil {
			s.logger.Logf(levelError, "import.rollback", "the imported state could not be rolled back: %s", rbErr.Error())
			return AddData{}, &contract.Failure{
				Kind: contract.Internal, Path: contract.PathLocal, Op: "control.import",
				Message: "the import failed and the pre-import state could not be restored",
				Err:     errors.Join(err, rbErr),
			}
		}
		return AddData{}, err
	}
	data := addData(result)
	data.Notices = append(data.Notices, notices...)
	return data, nil
}

// reloadAfterImport loads the committed state, adds new exits to the live
// engine and installs the matching policy. Imports never bump a policy version
// by themselves; additions do not change an existing destination's route.
func (s *Service) reloadAfterImport(ctx context.Context) error {
	notices, err := s.reloadAfterImportReport(ctx)
	for _, notice := range notices {
		s.logger.Logf(levelWarning, "engine.external.notice", "%s", notice)
	}
	return err
}

// reloadAfterImportReport is reloadAfterImport with the transient
// external-engine notices the caller can show to the user.
func (s *Service) reloadAfterImportReport(ctx context.Context) ([]string, error) {
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	before := s.Snapshot()
	after, err := s.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	lost := lostExits(before, after)
	if len(lost) > 0 && after.State.PolicyVersion <= before.State.PolicyVersion {
		after, err = s.store.Mutate(ctx, func(st *contract.State) error {
			st.PolicyVersion = before.State.PolicyVersion + 1
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	notices, err := s.reconcileExitsReport(ctx, before, after)
	if err != nil {
		return nil, err
	}
	nextPolicy, err := s.rebuildPolicy(after)
	if err != nil {
		return nil, err
	}
	s.commitSnapshotLocked(after, nextPolicy)
	if len(lost) > 0 {
		keep := func(ci contract.ConnInfo) bool {
			if _, gone := lost[ci.Exit]; gone {
				return false
			}
			return routeKeep(nextPolicy)(ci)
		}
		if _, err := s.sweep(ctx, contract.CloseExitGone, nextPolicy.PolicyVersion(), keep); err != nil {
			return nil, err
		}
	}
	return notices, nil
}

// reconcileExits adds and removes engine exits to match the committed state. A
// removed exit is closed by the caller's sweep; this function never dials.
func (s *Service) reconcileExits(ctx context.Context, before, after contract.Snapshot) error {
	notices, err := s.reconcileExitsReport(ctx, before, after)
	for _, notice := range notices {
		s.logger.Logf(levelWarning, "engine.external.notice", "%s", notice)
	}
	return err
}

// reconcileExitsReport is reconcileExits plus the user-facing notices for a
// transient external-engine condition. An Xray-native record whose separate
// process is unavailable stays loaded and is skipped, so the rest of a pool
// add/refresh/restore still commits instead of being rolled back.
func (s *Service) reconcileExitsReport(ctx context.Context, before, after contract.Snapshot) ([]string, error) {
	if s.engine == nil {
		return nil, nil
	}
	// The gate/runtime-setup stand-in cannot recover inside this process, so
	// skip its exits without attempting an AddExit for every record. A real
	// runtime failure is discovered on the first attempt and then treated the
	// same for the rest of this reconcile.
	externalUnavailable := s.externalTransient
	skipped := 0
	want := make(map[contract.ExitID]bool)
	for _, rec := range dialableRecords(after.State) {
		id := contract.ExitID(rec.ID)
		want[id] = true
		if s.engine.HasExit(id) {
			continue
		}
		if externalUnavailable && needsExternalExit(rec) {
			skipped++
			continue
		}
		if _, err := s.engine.AddExit(rec); err != nil {
			if needsExternalExit(rec) && engine.IsExternalUnavailable(err) {
				externalUnavailable = true
				skipped++
				continue
			}
			return nil, err
		}
	}
	for _, rec := range dialableRecords(before.State) {
		id := contract.ExitID(rec.ID)
		if want[id] {
			continue
		}
		if _, err := s.engine.RemoveExit(id); err != nil {
			if needsExternalExit(rec) && engine.IsExternalUnavailable(err) {
				// The exit is already removed from the engine and the failed
				// regeneration withdrew the remaining handoffs (fail closed).
				// Continuing keeps the committed state and the other records
				// consistent; the rest is reported unavailable.
				continue
			}
			return nil, err
		}
	}
	if !s.externalTransient && s.externalFailure == externalFailureRuntime &&
		s.external != nil && s.external.Healthy() {
		// A successful regeneration after a transient process failure clears
		// the runtime verdict so status stops reporting the old condition.
		s.externalFailure = ""
		s.externalReason = ""
	}
	if skipped == 0 {
		return nil, nil
	}
	return []string{fmt.Sprintf(
		"%d Xray-native exit(s) stay loaded because the external Xray engine is unavailable; the other records still apply and these exits are retried after the engine recovers (no re-import needed)",
		skipped)}, nil
}

// ErrRecordNotFound distinguishes a missing pool record.
var ErrRecordNotFound = errors.New("pool record not found")

// PoolRemoveData is the `pool remove` payload.
type PoolRemoveData struct {
	Removed contract.RecordID `json:"removed"`
	Closed  int               `json:"closed"`
}

func (s *Service) poolRemove(ctx context.Context, rawID string) (PoolRemoveData, error) {
	id := contract.RecordID(strings.TrimSpace(rawID))
	if id == "" {
		return PoolRemoveData{}, usage("pool remove needs a record id")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	found := false
	for _, rec := range before.State.Records {
		if rec.ID == id {
			found = true
			break
		}
	}
	if !found {
		return PoolRemoveData{}, NotFound("record " + string(id))
	}
	_, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		_, ok := pool.RemoveRecord(st, id)
		if !ok {
			return ErrRecordNotFound
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrRecordNotFound) {
			return PoolRemoveData{}, NotFound("record " + string(id))
		}
		return PoolRemoveData{}, err
	}
	removeErr := s.engineRemove(contract.ExitID(id))
	keep := func(ci contract.ConnInfo) bool {
		if ci.Exit == contract.ExitID(id) {
			return false
		}
		return routeKeep(nextPolicy)(ci)
	}
	report, err := s.sweep(ctx, contract.CloseExitGone, nextPolicy.PolicyVersion(), keep)
	if err != nil {
		return PoolRemoveData{Removed: id, Closed: report.Closed}, err
	}
	if removeErr != nil {
		return PoolRemoveData{Removed: id, Closed: report.Closed}, removeErr
	}
	s.logger.Logf(levelInfo, "pool.remove", "record=%s closed=%d", id, report.Closed)
	return PoolRemoveData{Removed: id, Closed: report.Closed}, nil
}

func (s *Service) engineRemove(id contract.ExitID) error {
	if s.engine == nil {
		return nil
	}
	_, err := s.engine.RemoveExit(id)
	return err
}

// PoolRepointData is the `pool repoint` payload. Records is the number of
// records retained (repoint itself never imports); the next refresh loads the
// new file.
type PoolRepointData struct {
	SourceID contract.SourceID   `json:"source_id"`
	Kind     contract.SourceKind `json:"kind"`
	Records  int                 `json:"records"`
}

// poolRepoint validates a replacement file with the refresh rules and then
// moves the existing source to it without touching identity, records, health
// or the policy version.
func (s *Service) poolRepoint(ctx context.Context, req Request) (PoolRepointData, error) {
	id := contract.SourceID(strings.TrimSpace(req.SourceID))
	path := strings.TrimSpace(req.Input)
	if id == "" {
		return PoolRepointData{}, usage("pool repoint needs a source id")
	}
	if path == "" {
		return PoolRepointData{}, usage("pool repoint needs a file path")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	src, ok := sourceByID(before.State.Sources, id)
	if !ok {
		return PoolRepointData{}, NotFound("source " + string(id))
	}
	if src.Kind != contract.SourceFile && src.Kind != contract.SourceV2rayN {
		return PoolRepointData{}, usage("only file and v2rayn sources can be repointed; source " + string(id) + " has kind " + string(src.Kind))
	}
	// Store the path the daemon actually validated, so a later refresh from a
	// different working directory reads the same file.
	storedPath := path
	if abs, err := filepath.Abs(path); err == nil {
		storedPath = abs
	}
	// Validate before the commit so a missing, non-regular or unusable file
	// leaves the stored source exactly as it was.
	if _, err := s.refresher.ValidateFileSource(ctx, src, storedPath); err != nil {
		return PoolRepointData{}, mapImportError(err)
	}
	label := imports.SanitizeDisplay(filepath.Base(storedPath))
	if src.Origin == storedPath && src.Label == label && src.LastError == "" {
		return PoolRepointData{SourceID: src.ID, Kind: src.Kind, Records: countSourceRecords(before.State, id)}, nil
	}
	after, _, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		for _, other := range st.Sources {
			if other.ID == id || other.Kind != src.Kind {
				continue
			}
			if imports.SameOrigin(src.Kind, other.Origin, storedPath) {
				return &OpError{
					Kind: contract.StateLocked,
					Message: fmt.Sprintf("source %s already points at this file; refresh or remove it instead of repointing %s onto it",
						SanitizeTerminal(string(other.ID)), SanitizeTerminal(string(id))),
					Exit:   contract.ExitConflict,
					Detail: map[string]any{"source_id": other.ID},
				}
			}
		}
		if _, ok := pool.RepointSource(st, id, storedPath, label); !ok {
			return imports.ErrSourceNotFound
		}
		return nil
	})
	if err != nil {
		return PoolRepointData{}, mapImportError(err)
	}
	records := countSourceRecords(before.State, id)
	if got, ok := sourceByID(after.State.Sources, id); ok {
		src = got
		records = countSourceRecords(after.State, id)
	}
	s.logger.Logf(levelInfo, "pool.repoint", "source=%s kind=%s records=%d", id, src.Kind, records)
	return PoolRepointData{SourceID: id, Kind: src.Kind, Records: records}, nil
}

// PoolSourceRemoveData is the `pool remove-source` payload.
type PoolSourceRemoveData struct {
	Removed        contract.SourceID `json:"removed"`
	RecordsRemoved int               `json:"records_removed"`
	Closed         int               `json:"closed"`
}

// poolRemoveSource removes one import source. Dropping the records only it owns
// is destructive, so without PurgeRecords the command refuses when any record
// would be orphaned and names the flag that continues. The orphan preview runs
// inside the same state mutation as the removal, so a concurrent refresh cannot
// change the record set between the count and the destructive step.
func (s *Service) poolRemoveSource(ctx context.Context, req Request) (PoolSourceRemoveData, error) {
	id := contract.SourceID(strings.TrimSpace(req.SourceID))
	if id == "" {
		return PoolSourceRemoveData{}, usage("pool remove-source needs a source id")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	removed := make(map[contract.ExitID]struct{})
	_, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		preview := pool.InspectSourceRemoval(st, id)
		if !preview.Found {
			return imports.ErrSourceNotFound
		}
		if preview.Orphans > 0 && !req.PurgeRecords {
			return &OpError{
				Kind: contract.StateLocked,
				Message: fmt.Sprintf("source %s still owns %d record(s) that no other source references; re-run with --purge-records to remove the source and those records",
					SanitizeTerminal(string(id)), preview.Orphans),
				Exit:   contract.ExitConflict,
				Detail: map[string]any{"source_id": id, "records": preview.Orphans},
			}
		}
		records, ok := pool.RemoveSource(st, id)
		if !ok {
			return imports.ErrSourceNotFound
		}
		for _, rec := range records {
			removed[contract.ExitID(rec.ID)] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return PoolSourceRemoveData{}, mapImportError(err)
	}
	data := PoolSourceRemoveData{Removed: id, RecordsRemoved: len(removed)}
	if len(removed) == 0 {
		s.logger.Logf(levelInfo, "pool.remove_source", "source=%s records=0 closed=0", id)
		return data, nil
	}
	var removeErr error
	for exit := range removed {
		if err := s.engineRemove(exit); err != nil {
			removeErr = errors.Join(removeErr, err)
		}
	}
	keep := func(ci contract.ConnInfo) bool {
		if _, gone := removed[ci.Exit]; gone {
			return false
		}
		return routeKeep(nextPolicy)(ci)
	}
	report, err := s.sweep(ctx, contract.CloseExitGone, nextPolicy.PolicyVersion(), keep)
	if err != nil {
		return PoolSourceRemoveData{Removed: id, RecordsRemoved: len(removed), Closed: report.Closed}, err
	}
	if removeErr != nil {
		return PoolSourceRemoveData{Removed: id, RecordsRemoved: len(removed), Closed: report.Closed}, removeErr
	}
	data.Closed = report.Closed
	s.logger.Logf(levelInfo, "pool.remove_source", "source=%s records=%d closed=%d", id, len(removed), report.Closed)
	return data, nil
}

func sourceByID(sources []contract.Source, id contract.SourceID) (contract.Source, bool) {
	for _, src := range sources {
		if src.ID == id {
			return src, true
		}
	}
	return contract.Source{}, false
}

// countSourceRecords derives ownership from the record set instead of trusting
// the cached Source.RecordCount, so a legacy or partially migrated state cannot
// make the source view over- or under-report.
func countSourceRecords(state contract.State, id contract.SourceID) int {
	n := 0
	for _, rec := range state.Records {
		for _, src := range rec.SourceIDs {
			if src == id {
				n++
				break
			}
		}
	}
	return n
}

func (s *Service) poolRefresh(ctx context.Context, req Request) (imports.RefreshResult, error) {
	if err := s.stoppedFailure("pool.refresh"); err != nil {
		return imports.RefreshResult{}, err
	}
	var ids []contract.SourceID
	if req.SourceID != "" {
		ids = []contract.SourceID{contract.SourceID(req.SourceID)}
	}
	result, err := s.refresher.Refresh(ctx, ids, req.AllowEmpty)
	if err != nil {
		return imports.RefreshResult{}, err
	}
	anyOK := false
	for _, row := range result.Sources {
		if row.OK {
			anyOK = true
			break
		}
	}
	if !anyOK && len(result.Sources) > 0 {
		// The failed refresh already persisted each source's redacted error.
		// Publish that state (records and policy are unchanged) so `pool
		// sources` reports the breakage without another mutation.
		s.pubMu.Lock()
		prev := s.Snapshot()
		if after, loadErr := s.store.Load(ctx); loadErr == nil {
			s.publishStateSnapshot(prev, after)
		}
		s.pubMu.Unlock()
		return result, &contract.Failure{
			Kind: contract.SourceFetch, Path: contract.PathLocal, Op: "pool.refresh",
			Message: "every selected source failed; the previous pool was kept",
		}
	}

	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	before := s.Snapshot()
	after, err := s.store.Load(ctx)
	if err != nil {
		return result, err
	}
	removed := lostExits(before, after)
	version := after.State.PolicyVersion
	if len(removed) > 0 && version <= before.State.PolicyVersion {
		// Removing records changes the dialable set; fence dials that still
		// carry the old version before closing their connections.
		version = before.State.PolicyVersion + 1
		after, err = s.store.Mutate(ctx, func(st *contract.State) error {
			st.PolicyVersion = version
			return nil
		})
		if err != nil {
			return result, err
		}
	}
	notices, err := s.reconcileExitsReport(ctx, before, after)
	if err != nil {
		return result, err
	}
	nextPolicy, err := s.rebuildPolicy(after)
	if err != nil {
		return result, err
	}
	s.commitSnapshotLocked(after, nextPolicy)
	keep := func(ci contract.ConnInfo) bool {
		if _, gone := removed[ci.Exit]; gone {
			return false
		}
		return routeKeep(nextPolicy)(ci)
	}
	if _, err := s.sweep(ctx, contract.CloseExitGone, nextPolicy.PolicyVersion(), keep); err != nil {
		return result, err
	}
	// RefreshResult has no top-level notice field; attach the transient engine
	// condition to each source row and keep a log line for an empty refresh.
	for _, notice := range notices {
		s.logger.Logf(levelWarning, "engine.external.notice", "%s", notice)
	}
	for i := range result.Sources {
		result.Sources[i].Notices = append(result.Sources[i].Notices, notices...)
	}
	s.logger.Logf(levelInfo, "pool.refresh", "sources=%d kept_last_good=%t", len(result.Sources), result.KeptLastGood)
	return result, nil
}

// lostExits returns exits that were dialable before and are not dialable now,
// whether because the record disappeared or because its status became
// invalid/unsupported. Those connections must be closed before success.
func lostExits(before, after contract.Snapshot) map[contract.ExitID]struct{} {
	now := make(map[contract.ExitID]bool)
	for _, rec := range dialableRecords(after.State) {
		now[contract.ExitID(rec.ID)] = true
	}
	out := make(map[contract.ExitID]struct{})
	for _, rec := range dialableRecords(before.State) {
		id := contract.ExitID(rec.ID)
		if !now[id] {
			out[id] = struct{}{}
		}
	}
	return out
}

// PoolSelectData is the `pool select` payload.
type PoolSelectData struct {
	Selected      contract.ExitID        `json:"selected"`
	PolicyVersion contract.PolicyVersion `json:"policy_version"`
}

func (s *Service) poolSelect(ctx context.Context, rawID string) (PoolSelectData, error) {
	rawID = strings.TrimSpace(rawID)
	if rawID == "" {
		return PoolSelectData{}, usage("pool select needs an exit id or 'auto'")
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	before := s.Snapshot()
	after, nextPolicy, err := s.mutateAndCommit(ctx, func(st *contract.State) error {
		if rawID == "auto" {
			pool.ClearSelection(st)
			return nil
		}
		return pool.SetSelected(st, contract.ExitID(rawID))
	})
	if err != nil {
		if errors.Is(err, pool.ErrExitUnusable) {
			return PoolSelectData{}, &OpError{Kind: contract.StateLocked, Exit: contract.ExitConflict, Message: "the selected exit is not usable (invalid, unsupported or cooling)"}
		}
		return PoolSelectData{}, err
	}
	if nextPolicy.PolicyVersion() > before.State.PolicyVersion {
		if _, err := s.sweep(ctx, contract.CloseRuleChange, nextPolicy.PolicyVersion(), routeKeep(nextPolicy)); err != nil {
			return PoolSelectData{Selected: after.State.SelectedExit, PolicyVersion: nextPolicy.PolicyVersion()}, err
		}
	}
	s.logger.Logf(levelInfo, "pool.select", "selected=%s policy=%d", after.State.SelectedExit, nextPolicy.PolicyVersion())
	return PoolSelectData{Selected: after.State.SelectedExit, PolicyVersion: nextPolicy.PolicyVersion()}, nil
}

// ProbeTestResult is one `pool.test` result row.
type ProbeTestResult struct {
	Exit       contract.ExitID       `json:"exit"`
	Kind       contract.ProbeKind    `json:"kind"`
	Outcome    contract.ProbeOutcome `json:"outcome"`
	DurationMS int64                 `json:"duration_ms"`
	BytesDown  int64                 `json:"bytes_down"`
	Failure    contract.ErrorKind    `json:"failure,omitempty"`
}

// PoolTestData is one `pool.test` slice. NextCursor is the opaque stable
// cursor for the following call, omitted when the requested slice is complete.
// Truncated is set only when the slice stopped before its cursor-covered exits
// finished (for example the probe budget expired); callers resume from
// NextCursor instead of treating that as an unfinished full test.
type PoolTestData struct {
	Results    []ProbeTestResult `json:"results"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
}

type poolTestCandidate struct {
	exit   contract.ExitID
	resume string
}

func (s *Service) poolTest(ctx context.Context, req Request) (PoolTestData, error) {
	return s.poolTestWithBudget(ctx, req, contract.PoolTestBudget)
}

// poolTestWithBudget is poolTest with an injectable probe budget so tests can
// exercise the cutoff deterministically. The budget stops new and in-flight
// probes before the management deadline; the final state commit still uses the
// caller's context.
func (s *Service) poolTestWithBudget(ctx context.Context, req Request, budget time.Duration) (PoolTestData, error) {
	s.opMu.Lock()
	stopped := s.stopped
	s.opMu.Unlock()
	if stopped {
		return PoolTestData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "pool.test", Message: "service is stopped; no probe can run"}
	}
	if s.prober == nil {
		return PoolTestData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "pool.test", Message: "the probe engine is not running"}
	}
	if req.Limit < 0 {
		return PoolTestData{}, usage("pool tcping/real-delay --limit must be a positive count")
	}
	if req.ID != "" && req.Limit > 0 {
		return PoolTestData{}, usage("pool tcping/real-delay --limit cannot be combined with --exit")
	}
	if req.ID != "" && req.Cursor != "" && req.Cursor != poolCursorStart {
		return PoolTestData{}, usage("pool tcping/real-delay cursor cannot be combined with --exit")
	}
	var target contract.Destination
	kind := contract.ProbeTransport
	if strings.TrimSpace(req.Input) != "" {
		dst, ok := probes.ParseTarget(req.Input)
		if !ok {
			return PoolTestData{}, usage("pool real-delay target must be host:port, tcp://host:port or tls://host:port")
		}
		target = dst
		kind = contract.ProbeEgress
	}
	snap := s.Snapshot()
	p := s.poolView(snap.State, s.now().UTC())
	var candidates []poolTestCandidate
	baseNext := ""
	atStart := req.Cursor == "" || req.Cursor == poolCursorStart
	if req.ID != "" {
		exit := contract.ExitID(req.ID)
		if kind == contract.ProbeTransport {
			if rec, ok := p.Record(exit); ok && rec.Protocol.RequiresSidecar() {
				return PoolTestData{}, usage("a hysteria2 exit is reached over QUIC/UDP through the sidecar and has no TCP endpoint; test it with an egress target: pool real-delay --exit <id> --target <host:port>")
			}
		}
		candidates = []poolTestCandidate{{exit: exit, resume: poolCursorStart}}
	} else {
		cursor, err := parsePoolCursor(req.Cursor)
		if err != nil {
			return PoolTestData{}, usage("pool tcping/real-delay cursor is invalid")
		}
		records := p.Records()
		walk := req.Cursor
		if walk == "" {
			walk = poolCursorStart
		}
		for _, rec := range records {
			if !poolRecordAfterCursor(rec, cursor) {
				continue
			}
			// Without a target the default list only holds exits a TCP transport
			// probe can speak for; a sidecar exit would be a false failure.
			if kind == contract.ProbeTransport && rec.Protocol.RequiresSidecar() {
				walk = encodePoolCursor(rec)
				continue
			}
			exit := contract.ExitID(rec.ID)
			if !p.Usable(exit) {
				walk = encodePoolCursor(rec)
				continue
			}
			if req.Limit > 0 && len(candidates) >= req.Limit {
				baseNext = walk
				break
			}
			candidates = append(candidates, poolTestCandidate{exit: exit, resume: walk})
			walk = encodePoolCursor(rec)
		}
	}
	if len(candidates) == 0 {
		if req.ID == "" && atStart {
			if p.Counts().Usable == 0 {
				return PoolTestData{}, &contract.Failure{Kind: contract.PoolUnavailable, Path: contract.PathPool, Op: "pool.test", Message: "no usable exit to test"}
			}
			// Usable exits exist, but every one of them is hysteria2: it is reached
			// over QUIC/UDP through the sidecar and has no TCP endpoint, so a
			// transport probe cannot speak for it. Say that instead of claiming the
			// pool has no exit, and point at the target that would make it testable.
			return PoolTestData{}, usage("the usable exits are hysteria2 only and have no TCP endpoint; test them with an egress target: pool real-delay --target <host:port>")
		}
		// A cursor past the usable records is a completed empty slice, not an error.
		return PoolTestData{Results: []ProbeTestResult{}}, nil
	}
	results := make([]ProbeTestResult, 0, len(candidates))
	var measurements []probes.Measurement
	truncated := false
	next := baseNext
	batchCtx, cancelBatch := context.WithTimeout(ctx, budget)
	defer cancelBatch()
	for i, cand := range candidates {
		if batchCtx.Err() != nil {
			truncated = true
			next = cand.resume
			break
		}
		probeCtx, cancel := context.WithTimeout(batchCtx, contract.ProbeTimeout+2*time.Second)
		m, err := s.prober.RunMeasurement(probeCtx, contract.ProbeRequest{
			Kind: kind, Exit: cand.exit, Destination: target, Trigger: contract.TriggerManual,
			PolicyVersion: snap.State.PolicyVersion,
		})
		cancel()
		if err != nil {
			if batchCtx.Err() != nil || ctx.Err() != nil {
				truncated = true
				next = cand.resume
				break
			}
			// A single exit failing to run is a row for that exit, not a reason
			// to stop covering the rest of the slice.
			outcome := contract.OutcomeCanceled
			failure := contract.Canceled
			if errors.Is(err, context.DeadlineExceeded) {
				outcome = contract.OutcomeTimeout
				failure = contract.Timeout
			}
			results = append(results, ProbeTestResult{Exit: cand.exit, Kind: kind, Outcome: outcome, Failure: failure})
			continue
		}
		if batchCtx.Err() != nil {
			// The batch budget cut this probe short. A timeout or cancel here is
			// not exit evidence, so it must not cool the exit; resume from this
			// exit next time. A definitive result that arrived before the cutoff is
			// still usable.
			if m.Result.Outcome == contract.OutcomeTimeout || m.Result.Outcome == contract.OutcomeCanceled {
				truncated = true
				next = cand.resume
				break
			}
			measurements = append(measurements, m)
			results = append(results, probeResultRow(cand.exit, m))
			if i+1 < len(candidates) {
				truncated = true
				next = candidates[i+1].resume
			} else if baseNext != "" {
				// Every exit in this limited page completed; the cursor still
				// offers the next page, but this slice was not cut short.
				next = baseNext
			}
			break
		}
		measurements = append(measurements, m)
		results = append(results, probeResultRow(cand.exit, m))
	}
	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	prev := s.Snapshot()
	now := s.now().UTC()
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		for _, m := range measurements {
			pool.ApplyProbe(st, m.Result, now)
		}
		pool.SyncStatuses(st, now)
		return nil
	})
	if err != nil {
		return PoolTestData{Results: results, NextCursor: next, Truncated: truncated}, err
	}
	s.publishStateSnapshot(prev, after)
	s.logger.Logf(levelInfo, "pool.test", "results=%d next_cursor=%q truncated=%t", len(results), next, truncated)
	return PoolTestData{Results: results, NextCursor: next, Truncated: truncated}, nil
}

// PoolScanData is one `pool.scan` slice. NextCursor is the opaque stable
// cursor for the following call, omitted when every exit was visited; Next is
// the legacy index cursor retained for older clients. Tested counts exits
// actually probed, not probes (an exit with a configured target gets a
// transport and an egress probe); Skipped counts visited exits that could not be
// verified honestly and therefore received no probe. Results carries the same
// documented rows as `pool.test`.
type PoolScanData struct {
	Tested     int               `json:"tested"`
	Skipped    int               `json:"skipped,omitempty"`
	Total      int               `json:"total"`
	Next       int               `json:"next"`
	NextCursor string            `json:"next_cursor,omitempty"`
	Results    []ProbeTestResult `json:"results,omitempty"`
	Truncated  bool              `json:"truncated,omitempty"`
}

// poolScan checks every dialable exit in stable pool order, starting at the
// caller's cursor. The user starts it explicitly, so it uses TriggerManual:
// that trigger is allowed in all-direct mode, where automatic probes are not.
// It never changes the mode, connected users or the automatic selection; only
// health evidence and its cached summary are written. One call is bounded by
// PoolScanBudget so the tray can show real-delay progress through repeated calls instead
// of holding one management request for the whole pool.
func (s *Service) poolScan(ctx context.Context, req Request) (PoolScanData, error) {
	return s.poolScanWithBudget(ctx, req, contract.PoolScanBudget)
}

// poolScanWithBudget is poolScan with an injectable probe budget so tests can
// exercise the cutoff deterministically without waiting for the real bound.
func (s *Service) poolScanWithBudget(ctx context.Context, req Request, budget time.Duration) (PoolScanData, error) {
	s.opMu.Lock()
	stopped := s.stopped
	s.opMu.Unlock()
	if stopped {
		return PoolScanData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "pool.scan", Message: "service is stopped; no probe can run"}
	}
	if s.prober == nil {
		return PoolScanData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "pool.scan", Message: "the probe engine is not running"}
	}
	snap := s.Snapshot()
	p := s.poolView(snap.State, s.now().UTC())
	type scanCandidate struct {
		exit   contract.ExitID
		rec    contract.Record
		resume string
	}
	all := make([]scanCandidate, 0, len(snap.State.Records))
	walk := poolCursorStart
	for _, rec := range p.Records() {
		if !pool.Dialable(rec) {
			continue
		}
		all = append(all, scanCandidate{
			exit: contract.ExitID(rec.ID), rec: rec, resume: walk,
		})
		walk = encodePoolCursor(rec)
	}
	total := len(all)
	if total == 0 {
		return PoolScanData{Tested: 0, Total: 0, Next: -1}, nil
	}
	var cursor *poolRecordCursor
	if req.Cursor != "" {
		var err error
		cursor, err = parsePoolCursor(req.Cursor)
		if err != nil {
			return PoolScanData{}, usage("pool real-delay cursor is invalid")
		}
	}
	start := 0
	if req.Cursor != "" {
		for start < total && !poolRecordAfterCursor(all[start].rec, cursor) {
			start++
		}
	} else {
		start = req.Offset
		if start < 0 {
			start = 0
		}
		if start > total {
			start = total
		}
	}
	if start >= total {
		return PoolScanData{Tested: 0, Total: total, Next: -1}, nil
	}
	limit := req.Limit
	if limit <= 0 || limit > contract.PoolScanBatch {
		limit = contract.PoolScanBatch
	}
	var targets []contract.Destination
	for _, raw := range snap.Config.Probes.Targets {
		if dst, ok := probes.ParseTarget(raw); ok {
			targets = append(targets, dst)
		}
	}
	probeCeiling := contract.ProbeTimeout + 2*time.Second
	maxProbes := 0
	for _, cand := range all {
		need := len(targets)
		if !cand.rec.Protocol.RequiresSidecar() {
			need++
		}
		if len(targets) == 0 && cand.rec.Protocol.RequiresSidecar() {
			need = 0
		}
		if need > maxProbes {
			maxProbes = need
		}
	}
	if maxProbes > 0 && probeCeiling*time.Duration(maxProbes)+time.Second > contract.PoolScanBudget {
		return PoolScanData{}, usage(fmt.Sprintf("pool real-delay cannot cover %d configured egress targets for one exit within the %s probe slice; reduce probes.targets", len(targets), contract.PoolScanBudget))
	}

	scanCtx, cancelScan := context.WithTimeout(ctx, budget)
	defer cancelScan()
	results := make([]ProbeTestResult, 0, limit)
	measurements := make([]probes.Measurement, 0, limit)
	tested := 0
	skipped := 0
	visited := 0
	end := start
	for end < total && visited < limit {
		if scanCtx.Err() != nil {
			break
		}
		exit := all[end].exit
		rec, ok := p.Record(exit)
		if !ok {
			skipped++
			visited++
			end++
			continue
		}
		sidecar := rec.Protocol.RequiresSidecar()
		if sidecar && len(targets) == 0 {
			// A hysteria2 exit is QUIC/UDP through the sidecar; its TCP port is
			// not evidence and a transport probe would falsely cool it. Without
			// a configured egress target there is no honest probe, so write no
			// health and do not count the exit as checked.
			skipped++
			visited++
			end++
			continue
		}
		probesForExit := len(targets)
		if !sidecar {
			probesForExit++
		}
		reserve := probeCeiling*time.Duration(probesForExit) + time.Second
		if deadline, ok := scanCtx.Deadline(); ok && time.Until(deadline) <= reserve {
			break
		}
		complete := true
		resultStart := len(results)
		measureStart := len(measurements)
		runEgress := sidecar
		if !sidecar {
			probeCtx, cancel := context.WithTimeout(scanCtx, contract.ProbeTimeout+2*time.Second)
			m, err := s.prober.RunMeasurement(probeCtx, contract.ProbeRequest{
				Kind: contract.ProbeTransport, Exit: exit, Trigger: contract.TriggerManual,
				PolicyVersion: snap.State.PolicyVersion,
			})
			cancel()
			cut := scanCtx.Err() != nil || ctx.Err() != nil
			if err != nil {
				results = append(results, probeErrorResult(exit, contract.ProbeTransport, err))
				if cut {
					complete = false
				}
			} else {
				measurements = append(measurements, m)
				results = append(results, probeResultRow(exit, m))
				if cut && (m.Result.Outcome == contract.OutcomeCanceled || m.Result.Outcome == contract.OutcomeTimeout) {
					complete = false
				}
			}
			// Configured egress targets are attempted even when the endpoint
			// transport probe failed: the check claims to cover every target.
			runEgress = true
		}
		if !complete {
			results = results[:resultStart]
			measurements = measurements[:measureStart]
			break
		}
		if runEgress {
			for _, dst := range targets {
				if scanCtx.Err() != nil || ctx.Err() != nil {
					complete = false
					break
				}
				probeCtx, cancel := context.WithTimeout(scanCtx, contract.ProbeTimeout+2*time.Second)
				em, eerr := s.prober.RunMeasurement(probeCtx, contract.ProbeRequest{
					Kind: contract.ProbeEgress, Exit: exit, Destination: dst,
					Trigger: contract.TriggerManual, PolicyVersion: snap.State.PolicyVersion,
				})
				cancel()
				cut := scanCtx.Err() != nil || ctx.Err() != nil
				if eerr != nil {
					if cut {
						complete = false
						break
					}
					results = append(results, probeErrorResult(exit, contract.ProbeEgress, eerr))
					continue
				}
				if cut && (em.Result.Outcome == contract.OutcomeCanceled || em.Result.Outcome == contract.OutcomeTimeout) {
					complete = false
					break
				}
				measurements = append(measurements, em)
				results = append(results, probeResultRow(exit, em))
			}
		}
		if !complete {
			// Drop this exit's partial rows/measurements so a retry from the
			// same cursor cannot duplicate work or apply partial health evidence.
			results = results[:resultStart]
			measurements = measurements[:measureStart]
			break
		}
		tested++
		visited++
		end++
	}

	s.pubMu.Lock()
	defer s.pubMu.Unlock()
	prev := s.Snapshot()
	now := s.now().UTC()
	after, err := s.store.Mutate(ctx, func(st *contract.State) error {
		for _, m := range measurements {
			pool.ApplyProbe(st, m.Result, now)
		}
		pool.SyncStatuses(st, now)
		return nil
	})
	if err != nil {
		return PoolScanData{Tested: tested, Skipped: skipped, Total: total, Next: -1, Results: results}, err
	}
	s.publishStateSnapshot(prev, after)
	next := -1
	nextCursor := ""
	if end < total {
		next = end
		nextCursor = all[end].resume
	}
	truncated := next != -1
	s.logger.Logf(levelInfo, "pool.scan", "tested=%d skipped=%d total=%d next=%d next_cursor=%q truncated=%t", tested, skipped, total, next, nextCursor, truncated)
	return PoolScanData{Tested: tested, Skipped: skipped, Total: total, Next: next, NextCursor: nextCursor, Results: results, Truncated: truncated}, nil
}

func probeResultRow(exit contract.ExitID, m probes.Measurement) ProbeTestResult {
	return ProbeTestResult{
		Exit: exit, Kind: m.Result.Kind, Outcome: m.Result.Outcome,
		DurationMS: m.Result.Duration.Milliseconds(), BytesDown: m.Result.BytesDown,
		Failure: m.Result.Failure,
	}
}

func probeErrorResult(exit contract.ExitID, kind contract.ProbeKind, err error) ProbeTestResult {
	outcome := contract.OutcomeCanceled
	failure := contract.Canceled
	if errors.Is(err, context.DeadlineExceeded) {
		outcome = contract.OutcomeTimeout
		failure = contract.Timeout
	}
	return ProbeTestResult{Exit: exit, Kind: kind, Outcome: outcome, Failure: failure}
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
func mapImportError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, imports.ErrSourceNotFound):
		return NotFound("source")
	}
	var failure *contract.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return err
}

// RerankData is the `pool rerank` payload. It reports the automatic selection
// before and after a re-rank, why every other exit was skipped, and the policy
// version (which rerank never advances).
type RerankData struct {
	SelectedBefore contract.ExitID        `json:"selected_before"`
	SelectedAfter  contract.ExitID        `json:"selected_after"`
	Skipped        []pool.RerankSkip      `json:"skipped"`
	PolicyVersion  contract.PolicyVersion `json:"policy_version"`
}

func (s *Service) rerank(ctx context.Context) (RerankData, error) {
	if err := ctx.Err(); err != nil {
		return RerankData{}, &contract.Failure{Kind: contract.Canceled, Path: contract.PathLocal, Op: "pool.rerank", Message: "rerank canceled"}
	}
	s.opMu.Lock()
	stopped := s.stopped
	reranker := s.reranker
	snap := s.Snapshot()
	s.opMu.Unlock()
	if stopped {
		return RerankData{}, &contract.Failure{Kind: contract.Stopped, Path: contract.PathLocal, Op: "pool.rerank", Message: "service is stopped; no exit can be selected"}
	}
	var (
		result pool.RerankResult
		err    error
	)
	if reranker != nil {
		// Production: re-rank the selector that future pool dials actually use.
		result, err = reranker.Rerank(s.now().UTC())
	} else {
		// A management-only service has no dialer to affect; use a throwaway
		// selector so the command can still report the same ranking decision.
		result, err = pool.NewSelector().Rerank(snap.State, s.now().UTC())
	}
	if err != nil {
		return RerankData{}, err
	}
	data := RerankData{
		SelectedBefore: result.Before,
		SelectedAfter:  result.After,
		Skipped:        result.Skipped,
		PolicyVersion:  result.Version,
	}
	// A changed automatic selection invalidates DNS upstream connections and
	// in-flight queries without bumping PolicyVersion or closing non-DNS flows.
	if result.Before != result.After {
		s.invalidateDNSUpstream()
	}
	if data.Skipped == nil {
		data.Skipped = []pool.RerankSkip{}
	}
	if data.PolicyVersion == 0 {
		data.PolicyVersion = snap.State.PolicyVersion
	}
	if data.SelectedAfter == "" {
		return RerankData{}, &OpError{
			Kind: contract.PoolUnavailable, Exit: contract.ExitPoolUnavailable,
			Message: "no usable exit: the pool is empty, cooling, unsupported or has no target",
			Detail: map[string]any{
				"selected_before": data.SelectedBefore,
				"skipped":         data.Skipped,
				"policy_version":  data.PolicyVersion,
			},
		}
	}
	s.logger.Logf(levelInfo, "pool.rerank", "before=%s after=%s skipped=%d policy=%d", data.SelectedBefore, data.SelectedAfter, len(data.Skipped), data.PolicyVersion)
	return data, nil
}
