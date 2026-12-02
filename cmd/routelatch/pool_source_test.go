package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCLIFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sourceRows(t *testing.T, result cliResult) []any {
	t.Helper()
	if result.code != 0 || !result.env.OK {
		t.Fatalf("pool sources exit = %d: %+v", result.code, result.env)
	}
	if result.env.Command != "pool sources" {
		t.Fatalf("command = %q, want pool sources", result.env.Command)
	}
	data, _ := result.env.Data.(map[string]any)
	rows, _ := data["sources"].([]any)
	return rows
}

func TestPoolSourceRecoveryCLI(t *testing.T) {
	dir := startInProcess(t)
	files := t.TempDir()
	oldPath := filepath.Join(files, "old.txt")
	newPath := filepath.Join(files, "nodes.txt")
	writeCLIFile(t, oldPath, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	writeCLIFile(t, newPath, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")

	imported := runCLI(t, dir, "import", "file", oldPath)
	if imported.code != 0 {
		t.Fatalf("import exit = %d: %+v", imported.code, imported.env)
	}
	data, _ := imported.env.Data.(map[string]any)
	sourceID, _ := data["source_id"].(string)
	if sourceID == "" {
		t.Fatalf("import data = %+v", data)
	}

	rows := sourceRows(t, runCLI(t, dir, "pool", "sources"))
	if len(rows) != 1 {
		t.Fatalf("sources = %+v", rows)
	}
	row, _ := rows[0].(map[string]any)
	if row["id"] != sourceID || row["ok"] != true || row["kind"] != "file" {
		t.Fatalf("source row = %+v", row)
	}

	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	failed := runCLI(t, dir, "pool", "refresh", "--source", sourceID)
	if failed.code != 1 {
		t.Fatalf("refresh of a deleted file exit = %d, want 1 (%+v)", failed.code, failed.env)
	}
	rows = sourceRows(t, runCLI(t, dir, "pool", "sources"))
	row, _ = rows[0].(map[string]any)
	if row["ok"] != false || row["error"] == "" {
		t.Fatalf("broken source row = %+v", row)
	}
	if strings.Contains(failed.stdout+failed.stderr, oldPath) || strings.Contains(failed.stdout+failed.stderr, files) {
		t.Fatalf("failed refresh leaked a private path: %q %q", failed.stdout, failed.stderr)
	}

	missing := runCLI(t, dir, "pool", "repoint", sourceID, filepath.Join(files, "gone.txt"))
	if missing.code != 1 {
		t.Fatalf("repoint to a missing file exit = %d, want 1 (%+v)", missing.code, missing.env)
	}
	rows = sourceRows(t, runCLI(t, dir, "pool", "sources"))
	row, _ = rows[0].(map[string]any)
	if row["ok"] != false {
		t.Fatalf("failed repoint changed the source: %+v", row)
	}

	repointed := runCLI(t, dir, "pool", "repoint", sourceID, newPath)
	if repointed.code != 0 || !repointed.env.OK || repointed.env.Command != "pool repoint" {
		t.Fatalf("repoint = %+v (code %d)", repointed.env, repointed.code)
	}
	data, _ = repointed.env.Data.(map[string]any)
	if data["source_id"] != sourceID || data["records"] != float64(1) {
		t.Fatalf("repoint data = %+v", data)
	}
	rows = sourceRows(t, runCLI(t, dir, "pool", "sources"))
	row, _ = rows[0].(map[string]any)
	if row["ok"] != true {
		t.Fatalf("repoint did not clear the source error: %+v", row)
	}

	refused := runCLI(t, dir, "pool", "remove-source", sourceID)
	if refused.code != 6 {
		t.Fatalf("remove-source without the flag exit = %d, want 6 (%+v)", refused.code, refused.env)
	}
	if refused.env.Error == nil || !strings.Contains(refused.env.Error.Message, "--purge-records") || !strings.Contains(refused.env.Error.Message, sourceID) {
		t.Fatalf("refusal envelope = %+v", refused.env.Error)
	}
	if len(sourceRows(t, runCLI(t, dir, "pool", "sources"))) != 1 {
		t.Fatal("refused removal dropped the source")
	}

	refreshed := runCLI(t, dir, "pool", "refresh", "--source", sourceID)
	if refreshed.code != 0 || !refreshed.env.OK {
		t.Fatalf("refresh after repoint = %+v (code %d)", refreshed.env, refreshed.code)
	}

	purged := runCLI(t, dir, "pool", "remove-source", sourceID, "--purge-records")
	if purged.code != 0 || !purged.env.OK || purged.env.Command != "pool remove-source" {
		t.Fatalf("remove-source --purge-records = %+v (code %d)", purged.env, purged.code)
	}
	data, _ = purged.env.Data.(map[string]any)
	if data["removed"] != sourceID || data["records_removed"] != float64(1) {
		t.Fatalf("remove data = %+v", data)
	}
	if rows = sourceRows(t, runCLI(t, dir, "pool", "sources")); len(rows) != 0 {
		t.Fatalf("sources after purge = %+v", rows)
	}
	list := runCLI(t, dir, "pool", "list")
	listData, _ := list.env.Data.(map[string]any)
	counts, _ := listData["counts"].(map[string]any)
	if counts["total"] != float64(0) {
		t.Fatalf("pool total after purge = %v", counts["total"])
	}
}

func TestPoolSourceHumanMessagesAreSafe(t *testing.T) {
	dir := startInProcess(t)
	path := filepath.Join(t.TempDir(), "nodes.txt")
	writeCLIFile(t, path, "trojan://pass-one@example.com:443?security=tls&type=raw#one\n")
	imported := runCLI(t, dir, "import", "file", path)
	data, _ := imported.env.Data.(map[string]any)
	sourceID, _ := data["source_id"].(string)
	if imported.code != 0 || sourceID == "" {
		t.Fatalf("import = %+v (code %d)", imported.env, imported.code)
	}

	var out, errOut bytes.Buffer
	code := Execute(context.Background(), []string{"--data-dir", dir, "pool", "sources"}, &out, &errOut)
	if code != 0 || !strings.Contains(out.String(), sourceID) {
		t.Fatalf("human pool sources = code %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
	if strings.ContainsRune(out.String()+errOut.String(), 0x1b) {
		t.Fatal("human pool sources leaked a terminal escape")
	}

	out.Reset()
	errOut.Reset()
	code = Execute(context.Background(), []string{"--data-dir", dir, "pool", "remove-source", sourceID}, &out, &errOut)
	if code != 6 || !strings.Contains(errOut.String(), "--purge-records") {
		t.Fatalf("human refusal = code %d stdout %q stderr %q", code, out.String(), errOut.String())
	}
	if strings.ContainsRune(out.String()+errOut.String(), 0x1b) {
		t.Fatal("human refusal leaked a terminal escape")
	}
}
