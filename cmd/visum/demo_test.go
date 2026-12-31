package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func demoEnv(t *testing.T) (dir, realDB string) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("ASSISTANT_CONF", filepath.Join(dir, "absent", "visum.ini"))
	realDB = filepath.Join(dir, "real", "real.db")
	if err := os.MkdirAll(filepath.Dir(realDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realDB, []byte("marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_DB", realDB)
	t.Setenv("VISUM_LANG", "en")
	t.Setenv("TZ", "UTC")
	return dir, realDB
}

func countRows(t *testing.T, db *store.DB, query string) int64 {
	t.Helper()
	var n int64
	err := db.Tx(context.Background(), func(ops core.StoreOps) error {
		var qerr error
		n, qerr = ops.QueryInt64(context.Background(), query)
		return qerr
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDemoCreatesAnIsolatedTrialDatabase(t *testing.T) {
	dir, realDB := demoEnv(t)
	folder := filepath.Join(dir, "trial")
	stdout, stderr, code := call(t, "--json", "demo", "--dir", folder)
	if code != 0 || stderr != "" {
		t.Fatalf("demo: exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	doc := decodeEnvelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["people"] != float64(10) || data["messages"] != float64(12) || data["topics"] != float64(3) ||
		data["request_message_id"] != float64(42) || data["approval_message_id"] != float64(108) ||
		data["proposal"] != float64(1) {
		t.Errorf("demo data: %+v", data)
	}
	wantDB := filepath.Join(folder, "demo.db")
	if data["db"] != wantDB {
		t.Errorf("db path %v, want %s", data["db"], wantDB)
	}
	content, err := os.ReadFile(realDB)
	if err != nil || string(content) != "marker" {
		t.Errorf("the real database changed: %q %v", content, err)
	}
	db, err := store.OpenDepot(context.Background(), wantDB)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	mark, found, err := db.Setting(context.Background(), "demo")
	if err != nil || !found || mark != "1" {
		t.Errorf("trial mark: %q %v %v", mark, found, err)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM message"); n != 12 {
		t.Errorf("messages: %d", n)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM proposition"); n != 1 {
		t.Errorf("proposals: %d", n)
	}
	var status string
	err = db.Tx(context.Background(), func(ops core.StoreOps) error {
		var qerr error
		status, qerr = ops.QueryString(context.Background(), "SELECT statut FROM message WHERE id=42")
		return qerr
	})
	if err != nil || status != "propose" {
		t.Errorf("request message status: %q %v", status, err)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM secret"); n != 0 {
		t.Errorf("secrets in the trial database: %d", n)
	}
}

func TestDemoRefusesToOverwriteWithoutForce(t *testing.T) {
	dir, _ := demoEnv(t)
	folder := filepath.Join(dir, "trial")
	if _, _, code := call(t, "--json", "demo", "--dir", folder); code != 0 {
		t.Fatalf("first demo: exit %d", code)
	}
	stdout, _, code := call(t, "--json", "demo", "--dir", folder)
	if code != 6 {
		t.Fatalf("second demo: exit %d, stdout %s", code, stdout)
	}
	doc := decodeEnvelope(t, stdout)
	block, _ := doc["error"].(map[string]any)
	if block["code"] != "already_exists" {
		t.Errorf("second demo code: %+v", block)
	}
	if _, _, code := call(t, "--json", "demo", "--dir", folder, "--force"); code != 0 {
		t.Errorf("forced demo: exit %d", code)
	}
}

func TestDemoRefusesANonTrialFile(t *testing.T) {
	dir, _ := demoEnv(t)
	folder := filepath.Join(dir, "plain")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "demo.db"), []byte("marker"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := call(t, "--json", "demo", "--dir", folder, "--force")
	if code != 2 {
		t.Fatalf("exit %d, stdout %s", code, stdout)
	}
	_, reason := errorReason(t, decodeEnvelope(t, stdout))
	if !strings.Contains(reason, "is not a trial database") {
		t.Errorf("reason: %q", reason)
	}

	visumFolder := filepath.Join(dir, "visumdb")
	existing, err := store.OpenDepot(context.Background(), filepath.Join(visumFolder, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = existing.Close()
	stdout, _, code = call(t, "--json", "demo", "--dir", visumFolder, "--force")
	if code != 2 {
		t.Fatalf("exit %d, stdout %s", code, stdout)
	}
	_, reason = errorReason(t, decodeEnvelope(t, stdout))
	if !strings.Contains(reason, "is not a trial database") {
		t.Errorf("reason for a Visum database without the mark: %q", reason)
	}
	reopened, err := store.OpenDepot(context.Background(), filepath.Join(visumFolder, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if n := countRows(t, reopened, "SELECT COUNT(*) FROM message"); n != 0 {
		t.Errorf("the refused database was overwritten: %d messages", n)
	}
}

func TestDemoRefusesTheRealDatabasePath(t *testing.T) {
	dir, _ := demoEnv(t)
	folder := filepath.Join(dir, "trial")
	confPath := filepath.Join(dir, "visum.ini")
	ini := "[base]\nchemin = " + filepath.Join(folder, "demo.db") + "\n"
	if err := os.WriteFile(confPath, []byte(ini), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ASSISTANT_CONF", confPath)
	stdout, _, code := call(t, "--json", "demo", "--dir", folder)
	if code != 2 {
		t.Fatalf("exit %d, stdout %s", code, stdout)
	}
	_, reason := errorReason(t, decodeEnvelope(t, stdout))
	if !strings.Contains(reason, "is the default database") {
		t.Errorf("reason: %q", reason)
	}
}

func TestDemoDefaultFolderIsVisumDemo(t *testing.T) {
	dir, _ := demoEnv(t)
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	stdout, _, code := call(t, "--json", "demo")
	if code != 0 {
		t.Fatalf("demo: exit %d, stdout %s", code, stdout)
	}
	wantDB := filepath.Join(work, "visum-demo", "demo.db")
	data, _ := decodeEnvelope(t, stdout)["data"].(map[string]any)
	if data["db"] != wantDB {
		t.Errorf("default folder db: %v, want %s", data["db"], wantDB)
	}
}

func TestDemoRefusesExplicitDB(t *testing.T) {
	for _, tc := range []struct {
		name string
		lang string
		args []string
		want string
	}{
		{"before", "en", []string{"--db", "other.db", "demo"}, "use --dir"},
		{"after", "fr", []string{"demo", "--db", "other.db"}, "utiliser --dir"},
		{"inline_before", "en", []string{"--db=other.db", "demo"}, "use --dir"},
		{"inline_after", "en", []string{"demo", "--db=other.db", "--dir", "elsewhere"}, "use --dir"},
		{"empty_before", "en", []string{"--db=", "demo"}, "use --dir"},
		{"empty_after", "en", []string{"demo", "--db", ""}, "use --dir"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, realDB := demoEnv(t)
			t.Setenv("VISUM_LANG", tc.lang)
			t.Chdir(dir)
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"--json"}, tc.args...), &stdout, &stderr)
			if code != 2 {
				t.Fatalf("exit %d, stdout %s, stderr %s", code, &stdout, &stderr)
			}
			kind, reason := errorReason(t, decodeEnvelope(t, stdout.String()))
			if kind != "usage" || !strings.Contains(reason, tc.want) {
				t.Errorf("expected localized usage error: %q, %q", kind, reason)
			}
			for _, absent := range []string{"other.db", "visum-demo", "elsewhere"} {
				if _, err := os.Stat(absent); !os.IsNotExist(err) {
					t.Errorf("%s was not left absent: %v", absent, err)
				}
			}
			data, err := os.ReadFile(realDB)
			if err != nil || string(data) != "marker" {
				t.Errorf("the configured database was modified: %q, %v", data, err)
			}
		})
	}
}
