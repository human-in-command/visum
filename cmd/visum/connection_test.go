// Tests of the native `visum connection` command end to end on temporary databases: `--settings`
// (without leaking values), `--import-files` (migrating app.env / token.json), `--state` (token
// scopes and settings keys), trial database refusals, and targeted Python delegation for live flows.
package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func withFakeSettingsInput(t *testing.T, input string) {
	t.Helper()
	prev := readSettingsInput
	readSettingsInput = func(_ string, _ io.Writer) (string, error) {
		return input, nil
	}
	t.Cleanup(func() { readSettingsInput = prev })
}

func TestConnectionSettingsStoresAndNeverPrintsSecrets(t *testing.T) {
	_, dbPath := settingEnv(t)
	withFakeSettingsInput(t, "TENANT_ID=TENANT-SECRET\nCLIENT_ID=CLIENT-SECRET\n")

	stdout, stderr, code := call(t, "--json", "connection", "--settings")
	if code != 0 || stderr != "" {
		t.Fatalf("settings: exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	for _, secret := range []string{"TENANT-SECRET", "CLIENT-SECRET"} {
		if strings.Contains(stdout, secret) {
			t.Fatalf("stdout leaked %s: %s", secret, stdout)
		}
	}
	doc := decodeEnvelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	if data["provider"] != "m365" || data["account"] != nil || data["stored_in"] != dbPath {
		t.Fatalf("unexpected data: %+v", data)
	}

	// Empty value removes the key from the vault.
	withFakeSettingsInput(t, "TENANT_ID=\n")
	stdout, _, code = call(t, "--json", "connection", "--settings")
	if code != 0 {
		t.Fatalf("remove key: exit %d, stdout %s", code, stdout)
	}
	db, err := store.OpenDepot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	app, err := store.NewVault(db, "").Read(context.Background(), "m365", "app")
	if err != nil {
		t.Fatal(err)
	}
	if _, still := app["TENANT_ID"]; still || app["CLIENT_ID"] != "CLIENT-SECRET" {
		t.Fatalf("vault app mismatch: %+v", app)
	}
}

func TestConnectionSettingsRefusals(t *testing.T) {
	settingEnv(t)

	withFakeSettingsInput(t, "CLIENT_SECRET=SECRET-VALUE\n")
	stdout, _, code := call(t, "--json", "connection", "--settings")
	if code != exitUsage {
		t.Fatalf("unknown key: exit %d, stdout %s", code, stdout)
	}
	if strings.Contains(stdout, "SECRET-VALUE") {
		t.Fatalf("error leaked secret value: %s", stdout)
	}

	withFakeSettingsInput(t, "# only comment\n")
	stdout, _, code = call(t, "--json", "connection", "--settings")
	if code != exitUsage {
		t.Fatalf("empty input: exit %d, stdout %s", code, stdout)
	}

	withFakeSettingsInput(t, "TENANT_ID=x\n")
	stdout, _, code = call(t, "--json", "connection", "--settings", "--connector", "demo")
	if code != exitUsage {
		t.Fatalf("demo connector settings: exit %d, stdout %s", code, stdout)
	}
}

func TestConnectionImportFilesAndState(t *testing.T) {
	dir, dbPath := settingEnv(t)
	m365Dir := filepath.Join(dir, ".config", "m365")
	if err := os.MkdirAll(m365Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m365Dir, "app.env"), []byte("TENANT_ID=T-SECRET\nCLIENT_ID=C-SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m365Dir, "token.json"),
		[]byte(`{"access_token":"TOK-SECRET","refresh_token":"REF-SECRET","expires_at":4102444800,"scope":"https://graph.microsoft.com/Mail.Read offline_access"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := call(t, "--json", "connection", "--import-files")
	if code != 0 || stderr != "" {
		t.Fatalf("import-files: exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	for _, secret := range []string{"T-SECRET", "C-SECRET", "TOK-SECRET", "REF-SECRET"} {
		if strings.Contains(stdout, secret) {
			t.Fatalf("import-files leaked %s: %s", secret, stdout)
		}
	}
	doc := decodeEnvelope(t, stdout)
	data, _ := doc["data"].(map[string]any)
	imported, _ := data["imported"].([]any)
	if len(imported) != 2 || data["stored_in"] != dbPath {
		t.Fatalf("imported: %+v", data)
	}

	// `--state` shows token scopes and setting key names, never secrets.
	stdout, stderr, code = call(t, "--json", "connection", "--state")
	if code != 0 || stderr != "" {
		t.Fatalf("state: exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	for _, secret := range []string{"T-SECRET", "C-SECRET", "TOK-SECRET", "REF-SECRET"} {
		if strings.Contains(stdout, secret) {
			t.Fatalf("state leaked %s: %s", secret, stdout)
		}
	}
	if !strings.Contains(stdout, `"Mail.Read"`) || !strings.Contains(stdout, `"TENANT_ID"`) {
		t.Fatalf("expected scopes and setting names in %s", stdout)
	}
}

func TestConnectionDemoAndDelegation(t *testing.T) {
	dir, dbPath := settingEnv(t)
	demoDir := filepath.Join(dir, "trial")
	if _, _, code := call(t, "--json", "demo", "--dir", demoDir); code != 0 {
		t.Fatalf("create demo: exit %d", code)
	}
	t.Setenv("ASSISTANT_DB", filepath.Join(demoDir, "demo.db"))

	stdout, _, code := call(t, "--json", "connection", "--state")
	if code != 0 || !strings.Contains(stdout, `"demo": true`) {
		t.Fatalf("demo state: exit %d, stdout %s", code, stdout)
	}
	stdout, _, code = call(t, "--json", "connection", "--import-files")
	if code != exitUsage {
		t.Fatalf("demo import-files: exit %d, stdout %s", code, stdout)
	}
	stdout, _, code = call(t, "--json", "connection", "--connector", "m365")
	if code != exitUsage {
		t.Fatalf("demo locked connector: exit %d, stdout %s", code, stdout)
	}

	// Real DB live OAuth delegates to Python; `--help` is native.
	t.Setenv("ASSISTANT_DB", dbPath)
	if _, _, code := call(t, "connection"); code != 42 {
		t.Fatalf("live oauth must delegate, got exit %d", code)
	}
	stdout, stderr, code := call(t, "connection", "--help")
	if code != 0 || stderr != "" {
		t.Fatalf("connection help: exit %d stderr %q", code, stderr)
	}
	if len(delegatedArgv) != 0 {
		t.Fatalf("connection help must render natively, got %v", delegatedArgv)
	}
	if !strings.Contains(stdout, "usage: visum connection") || !strings.Contains(stdout, "--state") {
		t.Fatalf("connection help: %s", stdout)
	}
}
