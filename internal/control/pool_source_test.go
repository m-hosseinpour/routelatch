package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"routelatch/internal/contract"
	"routelatch/internal/pool"
	"routelatch/internal/store"
)

func writeSourceFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func seedFileSource(t *testing.T, svc *Service, path string) contract.SourceID {
	t.Helper()
	result, err := svc.refresher.AddFile(context.Background(), contract.SourceFile, filepath.Base(path), path)
	if err != nil {
		t.Fatalf("seed %s: %v", filepath.Base(path), err)
	}
	if err := svc.reloadAfterImport(context.Background()); err != nil {
		t.Fatal(err)
	}
	return result.SourceID
}

func markHealthy(t *testing.T, svc *Service, st *store.Store, exit contract.ExitID) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		pool.ApplyProbe(state, contract.ProbeResult{
			Kind: contract.ProbeEgress, Exit: exit, Outcome: contract.OutcomeSuccess,
			BytesDown: 128, Duration: 25 * time.Millisecond,
		}, time.Now().UTC())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
}

func sourceInState(t *testing.T, state contract.State, id contract.SourceID) contract.Source {
	t.Helper()
	for _, src := range state.Sources {
		if src.ID == id {
			return src
		}
	}
	t.Fatalf("source %s is missing", id)
	return contract.Source{}
}

func TestPoolRepointKeepsRecordsAndHealthThenRefreshSucceeds(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	link := "trojan://pass-one@example.com:443?security=tls&type=raw#one"
	oldPath := filepath.Join(t.TempDir(), "old.txt")
	newPath := filepath.Join(t.TempDir(), "new.txt")
	writeSourceFile(t, oldPath, link+"\n")
	writeSourceFile(t, newPath, link+"\n")

	id := seedFileSource(t, svc, oldPath)
	before := svc.Snapshot().State
	if len(before.Records) != 1 {
		t.Fatalf("records = %+v", before.Records)
	}
	exit := contract.ExitID(before.Records[0].ID)
	markHealthy(t, svc, st, exit)
	before = svc.Snapshot().State
	if len(before.Health) != 1 {
		t.Fatalf("health = %+v", before.Health)
	}

	// The old file is already gone; repoint must only validate the new one.
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	data, err := svc.poolRepoint(ctx, Request{SourceID: string(id), Input: newPath})
	if err != nil {
		t.Fatalf("repoint: %v", err)
	}
	if data.SourceID != id || data.Kind != contract.SourceFile || data.Records != 1 {
		t.Fatalf("repoint data = %+v", data)
	}
	after := svc.Snapshot().State
	src := sourceInState(t, after, id)
	if src.Origin != newPath || src.Label != "new.txt" || src.LastError != "" {
		t.Fatalf("repointed source = %+v", src)
	}
	if !reflect.DeepEqual(after.Records, before.Records) {
		t.Fatalf("records changed:\nbefore %+v\nafter %+v", before.Records, after.Records)
	}
	if !reflect.DeepEqual(after.Health, before.Health) {
		t.Fatalf("health changed:\nbefore %+v\nafter %+v", before.Health, after.Health)
	}
	if after.PolicyVersion != before.PolicyVersion {
		t.Fatalf("policy version changed: %d -> %d", before.PolicyVersion, after.PolicyVersion)
	}

	// A subsequent refresh loads the new file and keeps the existing health.
	result, err := svc.poolRefresh(ctx, Request{SourceID: string(id)})
	if err != nil {
		t.Fatalf("refresh after repoint: %v", err)
	}
	if len(result.Sources) != 1 || !result.Sources[0].OK || result.Sources[0].Records != 1 {
		t.Fatalf("refresh result = %+v", result)
	}
	refreshed := svc.Snapshot().State
	if len(refreshed.Records) != 1 || refreshed.Records[0].ID != contract.RecordID(exit) {
		t.Fatalf("refreshed records = %+v", refreshed.Records)
	}
	if !reflect.DeepEqual(refreshed.Health, before.Health) {
		t.Fatalf("refresh lost health:\nbefore %+v\nafter %+v", before.Health, refreshed.Health)
	}
}

func TestPoolRepointReimportKeepsIdentityCoherent(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.txt")
	newPath := filepath.Join(dir, "new.txt")
	writeSourceFile(t, oldPath, "trojan://pass-one@example.com:443?security=tls&type=raw#old\n")
	writeSourceFile(t, newPath, "trojan://pass-two@example.net:443?security=tls&type=raw#new\n")
	id := seedFileSource(t, svc, oldPath)
	if _, err := svc.poolRepoint(ctx, Request{SourceID: string(id), Input: newPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.poolRefresh(ctx, Request{SourceID: string(id)}); err != nil {
		t.Fatal(err)
	}

	// Re-importing the current file is idempotent and keeps the source ID.
	result, err := svc.refresher.AddFile(ctx, contract.SourceFile, filepath.Base(newPath), newPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceID != id {
		t.Fatalf("re-import of the current file got %s, want %s", result.SourceID, id)
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	if state := svc.Snapshot().State; len(state.Sources) != 1 {
		t.Fatalf("re-import of the current file duplicated the source: %+v", state.Sources)
	}

	// Re-importing the old path must create a distinct source, not silently
	// take over the repointed one.
	result, err = svc.refresher.AddFile(ctx, contract.SourceFile, filepath.Base(oldPath), oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceID == id {
		t.Fatal("re-imported old path reused the repointed source ID")
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	state := svc.Snapshot().State
	if len(state.Sources) != 2 {
		t.Fatalf("sources after re-import = %+v", state.Sources)
	}
	if got := sourceInState(t, state, id); got.Origin != newPath {
		t.Fatalf("repointed source was silently changed: %+v", got)
	}
	if got := sourceInState(t, state, result.SourceID); got.Origin != oldPath {
		t.Fatalf("re-imported source = %+v", got)
	}
}

func TestPoolRepointRejectsUnusableFileWithoutChangingSource(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	link := "trojan://pass-one@example.com:443?security=tls&type=raw#one"
	oldPath := filepath.Join(t.TempDir(), "old.txt")
	writeSourceFile(t, oldPath, link+"\n")
	id := seedFileSource(t, svc, oldPath)
	before := svc.Snapshot().State

	emptyPath := filepath.Join(t.TempDir(), "empty.txt")
	writeSourceFile(t, emptyPath, "")
	junkPath := filepath.Join(t.TempDir(), "junk.txt")
	writeSourceFile(t, junkPath, "not a share link\n")
	cases := map[string]string{
		"missing":   filepath.Join(t.TempDir(), "gone.txt"),
		"directory": t.TempDir(),
		"empty":     emptyPath,
		"junk":      junkPath,
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.poolRepoint(context.Background(), Request{SourceID: string(id), Input: target}); err == nil {
				t.Fatal("repoint accepted an unusable file")
			} else {
				var failure *contract.Failure
				if !errors.As(err, &failure) || failure.Kind != contract.SourceFetch {
					t.Fatalf("error = %v, want source_fetch", err)
				}
			}
			after := svc.Snapshot().State
			src := sourceInState(t, after, id)
			if src.Origin != before.Sources[0].Origin {
				t.Fatalf("failed repoint changed origin to %q", src.Origin)
			}
			if !reflect.DeepEqual(after.Records, before.Records) {
				t.Fatal("failed repoint changed records")
			}
		})
	}
}

func TestPoolRepointRefusesNonFileSource(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	link := "trojan://pass-one@example.com:443?security=tls&type=raw#manual"
	added, err := svc.refresher.AddLink(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = svc.poolRepoint(ctx, Request{SourceID: string(added.SourceID), Input: filepath.Join(t.TempDir(), "x.txt")})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitUsage {
		t.Fatalf("error = %v, want usage exit 2", err)
	}
}

func TestPoolRepointUnknownSource(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	path := filepath.Join(t.TempDir(), "nodes.txt")
	writeSourceFile(t, path, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	_, err := svc.poolRepoint(context.Background(), Request{SourceID: "s-missing", Input: path})
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.NotFound {
		t.Fatalf("error = %v, want not_found", err)
	}
}

func TestPoolRepointRefusesAnOriginAnotherSourceOwns(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.txt")
	pathB := filepath.Join(dir, "b.txt")
	writeSourceFile(t, pathA, "trojan://pass-one@example.com:443?security=tls&type=raw#a\n")
	writeSourceFile(t, pathB, "trojan://pass-two@example.net:443?security=tls&type=raw#b\n")
	idA := seedFileSource(t, svc, pathA)
	idB := seedFileSource(t, svc, pathB)

	_, err := svc.poolRepoint(ctx, Request{SourceID: string(idA), Input: pathB})
	var opErr *OpError
	if !errors.As(err, &opErr) || opErr.Exit != contract.ExitConflict {
		t.Fatalf("error = %v, want conflict exit 6", err)
	}
	if opErr.Detail["source_id"] != idB || !strings.Contains(opErr.Message, string(idB)) {
		t.Fatalf("refusal = %+v", opErr)
	}
	if src := sourceInState(t, svc.Snapshot().State, idA); src.Origin != pathA {
		t.Fatalf("failed repoint changed source A: %+v", src)
	}
}

func TestPoolRepointV2rayNSource(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	profile := `[{"configType":5,"address":"one.example.com","port":443,"id":"11111111-1111-4111-8111-111111111111","network":"ws","streamSecurity":"tls","sni":"one.example.com","path":"/ws","remarks":"One"}]`
	oldPath := filepath.Join(t.TempDir(), "old.json")
	newPath := filepath.Join(t.TempDir(), "new.json")
	writeSourceFile(t, oldPath, profile)
	writeSourceFile(t, newPath, profile)
	result, err := svc.refresher.AddFile(ctx, contract.SourceV2rayN, "old.json", oldPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	before := svc.Snapshot().State
	if len(before.Records) != 1 {
		t.Fatalf("records = %+v", before.Records)
	}
	data, err := svc.poolRepoint(ctx, Request{SourceID: string(result.SourceID), Input: newPath})
	if err != nil {
		t.Fatalf("repoint v2rayn: %v", err)
	}
	if data.Kind != contract.SourceV2rayN || data.Records != 1 {
		t.Fatalf("repoint data = %+v", data)
	}
	after := svc.Snapshot().State
	src := sourceInState(t, after, result.SourceID)
	if src.Kind != contract.SourceV2rayN || src.Origin != newPath {
		t.Fatalf("repointed source = %+v", src)
	}
	if !reflect.DeepEqual(after.Records, before.Records) {
		t.Fatal("repoint changed records")
	}
}

func TestPoolRepointStoresAbsolutePath(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	path := filepath.Join(t.TempDir(), "nodes.txt")
	writeSourceFile(t, path, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.txt")
	writeSourceFile(t, oldPath, "trojan://pass-two@example.net:443?security=tls&type=raw#old\n")
	id := seedFileSource(t, svc, oldPath)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.poolRepoint(context.Background(), Request{SourceID: string(id), Input: rel}); err != nil {
		t.Fatalf("repoint relative path: %v", err)
	}
	if src := sourceInState(t, svc.Snapshot().State, id); src.Origin != path {
		t.Fatalf("stored origin = %q, want %q", src.Origin, path)
	}
}

func TestPoolRepointWinsOverInFlightRefresh(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	oldPath := filepath.Join(t.TempDir(), "old.txt")
	newPath := filepath.Join(t.TempDir(), "new.txt")
	writeSourceFile(t, oldPath, "trojan://pass-one@example.com:443?security=tls&type=raw#old\n")
	writeSourceFile(t, newPath, "trojan://pass-two@example.net:443?security=tls&type=raw#new\n")
	id := seedFileSource(t, svc, oldPath)

	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	svc.refresher.BuildCheck = func(contract.Record) (string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return "", nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.poolRefresh(ctx, Request{All: true})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("refresh never reached its build check")
	}
	if _, err := svc.poolRepoint(ctx, Request{SourceID: string(id), Input: newPath}); err != nil {
		t.Fatalf("repoint during refresh: %v", err)
	}
	close(release)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("refresh after a repoint reported success")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("refresh did not finish")
	}
	state := svc.Snapshot().State
	src := sourceInState(t, state, id)
	if src.Origin != newPath || src.LastError != "" {
		t.Fatalf("in-flight refresh overwrote the repointed source: %+v", src)
	}
	if len(state.Records) != 1 {
		t.Fatalf("stale refresh changed records: %+v", state.Records)
	}
}

func TestPoolSourcesSanitizesStoredLabelsAndErrors(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nodes.txt")
	writeSourceFile(t, path, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	id := seedFileSource(t, svc, path)
	if _, err := st.Mutate(ctx, func(state *contract.State) error {
		for i := range state.Sources {
			if state.Sources[i].ID == id {
				state.Sources[i].Label = "bad\x1b[31m"
				state.Sources[i].LastError = "err\x1b]0;x\x07"
				state.Sources[i].LastErrorAt = time.Now().UTC()
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.reloadAfterImport(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := svc.listPoolSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Sources) != 1 {
		t.Fatalf("rows = %+v", rows.Sources)
	}
	// Exact values prove the hostile row was actually read and sanitized; a
	// missing republish would leave the friendly "nodes.txt" label.
	if rows.Sources[0].Label != "bad" || rows.Sources[0].Error != "err" {
		t.Fatalf("stored control characters were not sanitized: %+v", rows.Sources[0])
	}
}

func TestPoolRemoveSourceRefusesToOrphanRecords(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	link := "trojan://pass-one@example.com:443?security=tls&type=raw#one"
	path := filepath.Join(t.TempDir(), "one.txt")
	writeSourceFile(t, path, link+"\n")
	id := seedFileSource(t, svc, path)
	before := svc.Snapshot().State

	_, err := svc.poolRemoveSource(context.Background(), Request{SourceID: string(id)})
	var opErr *OpError
	if !errors.As(err, &opErr) {
		t.Fatalf("error = %v, want a refused change", err)
	}
	if opErr.Exit != contract.ExitConflict || !strings.Contains(opErr.Message, "--purge-records") {
		t.Fatalf("refusal = exit %d message %q", opErr.Exit, opErr.Message)
	}
	if got, _ := opErr.Detail["records"].(int); got != 1 {
		t.Fatalf("refusal records = %v, want 1", opErr.Detail["records"])
	}
	after := svc.Snapshot().State
	if !reflect.DeepEqual(after.Sources, before.Sources) || !reflect.DeepEqual(after.Records, before.Records) {
		t.Fatal("refused removal changed state")
	}
}

func TestPoolRemoveSourcePurgesOnlyItsRecords(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.txt")
	pathB := filepath.Join(dir, "b.txt")
	writeSourceFile(t, pathA, "trojan://pass-one@example.com:443?security=tls&type=raw#a\n")
	writeSourceFile(t, pathB, "trojan://pass-two@example.net:443?security=tls&type=raw#b\n")
	idA := seedFileSource(t, svc, pathA)
	idB := seedFileSource(t, svc, pathB)
	before := svc.Snapshot().State
	for _, rec := range before.Records {
		if len(rec.SourceIDs) == 1 && rec.SourceIDs[0] == idA {
			markHealthy(t, svc, st, contract.ExitID(rec.ID))
		}
	}

	data, err := svc.poolRemoveSource(ctx, Request{SourceID: string(idA), PurgeRecords: true})
	if err != nil {
		t.Fatalf("remove-source: %v", err)
	}
	if data.Removed != idA || data.RecordsRemoved != 1 {
		t.Fatalf("remove data = %+v", data)
	}
	after := svc.Snapshot().State
	if len(after.Sources) != 1 || after.Sources[0].ID != idB {
		t.Fatalf("sources after remove = %+v", after.Sources)
	}
	if len(after.Records) != 1 {
		t.Fatalf("records after remove = %+v", after.Records)
	}
	for _, source := range after.Records[0].SourceIDs {
		if source == idA {
			t.Fatal("purged record still references the removed source")
		}
	}
	if len(after.Health) != 0 {
		t.Fatalf("health of the purged record survived: %+v", after.Health)
	}
}

func TestPoolRemoveSourceKeepsSharedRecords(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	link := "trojan://pass-one@example.com:443?security=tls&type=raw#shared"
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.txt")
	pathB := filepath.Join(dir, "b.txt")
	writeSourceFile(t, pathA, link+"\n")
	writeSourceFile(t, pathB, link+"\n")
	idA := seedFileSource(t, svc, pathA)
	idB := seedFileSource(t, svc, pathB)
	before := svc.Snapshot().State
	if len(before.Records) != 1 || len(before.Records[0].SourceIDs) != 2 {
		t.Fatalf("shared record = %+v", before.Records)
	}

	data, err := svc.poolRemoveSource(context.Background(), Request{SourceID: string(idA)})
	if err != nil {
		t.Fatalf("remove shared source: %v", err)
	}
	if data.RecordsRemoved != 0 {
		t.Fatalf("remove data = %+v", data)
	}
	after := svc.Snapshot().State
	if len(after.Sources) != 1 || after.Sources[0].ID != idB {
		t.Fatalf("sources after remove = %+v", after.Sources)
	}
	if len(after.Records) != 1 || !reflect.DeepEqual(after.Records[0].SourceIDs, []contract.SourceID{idB}) {
		t.Fatalf("shared record after remove = %+v", after.Records)
	}
}

func TestPoolRemoveSourceUnknownID(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	_, err := svc.poolRemoveSource(context.Background(), Request{SourceID: "s-missing"})
	var failure *contract.Failure
	if !errors.As(err, &failure) || failure.Kind != contract.NotFound {
		t.Fatalf("error = %v, want not_found", err)
	}
}

func TestPoolSourcesReportsBrokenSourceWithoutOrigin(t *testing.T) {
	st, paths := newServiceStore(t)
	svc := newTestService(t, st, paths)
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "nodes.txt")
	writeSourceFile(t, path, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	id := seedFileSource(t, svc, path)

	rows, err := svc.listPoolSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Sources) != 1 || rows.Sources[0].ID != id || !rows.Sources[0].OK || rows.Sources[0].Records != 1 {
		t.Fatalf("healthy source row = %+v", rows.Sources)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.poolRefresh(ctx, Request{SourceID: string(id)}); err == nil {
		t.Fatal("refresh of a deleted file unexpectedly succeeded")
	}
	rows, err = svc.listPoolSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Sources) != 1 || rows.Sources[0].OK || rows.Sources[0].Error == "" {
		t.Fatalf("broken source row = %+v", rows.Sources)
	}
	blob, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), path) || strings.Contains(string(blob), dir) {
		t.Fatalf("source view leaked a private path: %s", blob)
	}
}
