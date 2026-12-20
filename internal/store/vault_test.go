// Unit tests of the connector vault (ported from tests/test_coffre.py): serialization and the reading
// of the old files, account isolation, the merge of the app settings, the refusal recording, the
// summary that names keys only — and the negative tests that matter most: no secret value ever reaches
// an error, a rendering, a summary or the history journal. Every test opens its own in-memory
// database; the legacy files live in a temporary folder.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// tokenFixture is a token bundle of the tests; its values are the secrets the negative tests look for.
func tokenFixture() map[string]any {
	return map[string]any{
		"access_token": "ACCES-SECRET", "refresh_token": "REFRESH-SECRET",
		"expires_at": 4102444800, "scope": "Mail.Read offline_access",
	}
}

func TestSerializeSecretStableAndRefusesNestedValues(t *testing.T) {
	text, err := serializeSecret(map[string]any{"b": 1, "a": "x", "c": nil, "d": true})
	if err != nil {
		t.Fatalf("serialize: %v", err)
	}
	var back map[string]any
	if err := json.Unmarshal([]byte(text), &back); err != nil {
		t.Fatalf("the value round-trips: %v", err)
	}
	if back["a"] != "x" || back["d"] != true {
		t.Fatalf("got %v", back)
	}
	if !strings.HasPrefix(text, `{"a":`) {
		t.Fatalf("the keys are sorted: %s", text)
	}
	for _, bad := range []map[string]any{
		{"a": map[string]any{"b": 1}},
		{"a": []any{1}},
	} {
		if _, err := serializeSecret(bad); err == nil {
			t.Fatal("a nested value is refused")
		} else if strings.Contains(err.Error(), "ACCES-SECRET") {
			t.Fatal("a serialization refusal names no value")
		}
	}
}

func TestDeserializeSecretTreatsABrokenLineAsAbsent(t *testing.T) {
	for _, text := range []string{"", "{", "[1]", "null"} {
		if got := deserializeSecret(text); got != nil {
			t.Fatalf("%q: got %v", text, got)
		}
	}
}

func TestReadEnvText(t *testing.T) {
	text := "# c\n\nTENANT_ID = 't'\nCLIENT_ID=\"c\"\nsans_egal\nimap_host=h=1\n"
	env := ReadEnvText(text, false)
	if env["TENANT_ID"] != "t" || env["CLIENT_ID"] != "c" || env["imap_host"] != "h=1" {
		t.Fatalf("got %v", env)
	}
	if ReadEnvText(text, true)["IMAP_HOST"] != "h=1" {
		t.Fatal("upper-cased keys")
	}
}

func TestVaultUnknownKeyRefused(t *testing.T) {
	db := openTestDB(t)
	v := NewVault(db, "")
	for _, key := range [][2]string{{"slack", "jeton"}, {"m365", "password"}} {
		if _, err := v.Read(context.Background(), key[0], key[1]); !errors.Is(err, ErrVaultUnknownKey) {
			t.Fatalf("got %v", err)
		}
	}
}

func TestVaultAccountsAreIsolated(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	defaultVault := NewVault(db, "")
	perso := NewVault(db, "perso")
	if err := defaultVault.Write(ctx, "gmail", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got, _ := perso.Read(ctx, "gmail", "jeton"); got != nil {
		t.Fatal("the personal account starts empty")
	}
	persoToken := tokenFixture()
	persoToken["access_token"] = "PERSO-SECRET"
	if err := perso.Write(ctx, "gmail", "jeton", persoToken, "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, _ := defaultVault.Read(ctx, "gmail", "jeton")
	if got["access_token"] != "ACCES-SECRET" {
		t.Fatalf("the default account keeps its own token: %v", got["access_token"])
	}
}

func TestVaultNeverTouchesTheHistoryJournal(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	before := scalar(t, db, "SELECT COUNT(*) FROM historique")
	v := NewVault(db, "")
	if err := v.Write(ctx, "m365", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	v.RecordRefusal(ctx, "m365", tokenFixture(), "invalid_grant")
	if _, err := v.MergeApp(ctx, "imap", map[string]string{"IMAP_HOST": "h", "IMAP_PASSWORD": "pw"}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if after := scalar(t, db, "SELECT COUNT(*) FROM historique"); after != before {
		t.Fatalf("the vault wrote %d history lines", after-before)
	}
}

func TestVaultSummaryCarriesNoValue(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	v := NewVault(db, "")
	if err := v.Write(ctx, "m365", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := v.Write(ctx, "imap", "app",
		map[string]any{"IMAP_PASSWORD": "MOT-DE-PASSE", "IMAP_HOST": "h"}, "settings"); err != nil {
		t.Fatalf("write: %v", err)
	}
	summary, err := v.Summary(ctx)
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	rendered, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	text := string(rendered)
	for _, secret := range []string{"ACCES-SECRET", "REFRESH-SECRET", "MOT-DE-PASSE"} {
		if strings.Contains(text, secret) {
			t.Fatalf("the summary carries the secret %s", secret)
		}
	}
	if !strings.Contains(text, "IMAP_PASSWORD") {
		t.Fatal("the summary names the keys")
	}
	for _, entry := range summary {
		if strings.Contains(entry.String(), "ACCES-SECRET") {
			t.Fatal("the String of an entry carries no value")
		}
	}
}

func TestVaultMergeAppKeepsAndRemoves(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	v := NewVault(db, "")
	if err := v.Write(ctx, "gmail", "app",
		map[string]any{"CLIENT_ID": "i", "CLIENT_SECRET": "s"}, "settings"); err != nil {
		t.Fatalf("write: %v", err)
	}
	kept, err := v.MergeApp(ctx, "gmail", map[string]string{"ENVOI": "direct", "CLIENT_SECRET": ""})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(kept) != 2 || kept[0] != "CLIENT_ID" || kept[1] != "ENVOI" {
		t.Fatalf("got %v", kept)
	}
	got, _ := v.Read(ctx, "gmail", "app")
	if _, still := got["CLIENT_SECRET"]; still {
		t.Fatal("an empty value removes the key")
	}
	if got["ENVOI"] != "direct" {
		t.Fatalf("got %v", got)
	}
}

func TestVaultRecordRefusalOnlyWhenDefinitiveAndMatching(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	v := NewVault(db, "")
	if err := v.Write(ctx, "m365", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	// an error a renewal could clear: nothing recorded
	v.RecordRefusal(ctx, "m365", tokenFixture(), "temporarily_unavailable")
	if got, _ := v.Read(ctx, "m365", "jeton"); got["refuse_le"] != nil {
		t.Fatal("a passing error records nothing")
	}
	// a token that is not the stored one: nothing recorded
	other := tokenFixture()
	other["refresh_token"] = "OTHER-SECRET"
	v.RecordRefusal(ctx, "m365", other, "invalid_grant")
	if got, _ := v.Read(ctx, "m365", "jeton"); got["refuse_le"] != nil {
		t.Fatal("a different token records nothing")
	}
	// the stored token, refused for good: the date lands with it
	v.RecordRefusal(ctx, "m365", tokenFixture(), "interaction_required")
	got, _ := v.Read(ctx, "m365", "jeton")
	if got["refuse_le"] == nil || got["refuse_le"] == "" {
		t.Fatal("the refusal date is recorded")
	}
}

func TestVaultCorePortGetAndNames(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	v := NewVault(db, "")
	if _, ok, err := v.Get("m365"); err != nil || ok {
		t.Fatalf("an absent provider: ok=%v err=%v", ok, err)
	}
	if err := v.Write(ctx, "gmail", "app", map[string]any{"CLIENT_ID": "i"}, "settings"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := v.Write(ctx, "m365", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	names, err := v.Names()
	if err != nil {
		t.Fatalf("names: %v", err)
	}
	if len(names) != 2 || names[0] != "gmail" || names[1] != "m365" {
		t.Fatalf("got %v", names)
	}
	value, ok, err := v.Get("gmail")
	if err != nil || !ok || !strings.Contains(value, "CLIENT_ID") {
		t.Fatalf("get: ok=%v err=%v", ok, err)
	}
	if strings.Contains(value, "ACCES-SECRET") {
		t.Fatal("a token secret never answers the app port")
	}
}

func TestVaultTokenLockPathNextToTheDatabase(t *testing.T) {
	db := openTestDB(t)
	if got, _ := NewVault(db, "").TokenLockPath(context.Background(), "m365"); got != "" {
		t.Fatalf("an in-memory database locks nothing: %q", got)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir()) // SQLite names the file it opened, not the link to it
	if err != nil {
		t.Fatalf("temporary folder: %v", err)
	}
	file, err := OpenDepot(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = file.Close() }()
	got, _ := NewVault(file, "perso").TokenLockPath(context.Background(), "gmail")
	if got != filepath.Join(dir, "jeton-gmail-perso.lock") {
		t.Fatalf("got %q", got)
	}
	if got, _ := NewVault(file, "").TokenLockPath(context.Background(), "m365"); got != filepath.Join(dir, "jeton-m365.lock") {
		t.Fatalf("got %q", got)
	}
}

func TestImportLegacyPoursThenRenamesWithoutOverwriting(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token.json")
	tokenJSON, _ := json.Marshal(tokenFixture())
	if err := os.WriteFile(tokenPath, tokenJSON, 0o600); err != nil {
		t.Fatalf("write the legacy token: %v", err)
	}
	envPath := filepath.Join(dir, "app.env")
	if err := os.WriteFile(envPath, []byte("TENANT_ID=t\nCLIENT_ID=c\n"), 0o600); err != nil {
		t.Fatalf("write the legacy settings: %v", err)
	}
	v := NewVault(db, "")
	facts, err := v.ImportLegacy(ctx, []LegacyFile{
		{Provider: "m365", Nature: "app", Path: envPath},
		{Provider: "m365", Nature: "jeton", Path: tokenPath},
	}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(facts) != 2 {
		t.Fatalf("got %v", facts)
	}
	if rendered, _ := json.Marshal(facts); strings.Contains(string(rendered), "ACCES-SECRET") {
		t.Fatal("the import facts carry no value")
	}
	got, _ := v.Read(ctx, "m365", "jeton")
	if got["access_token"] != "ACCES-SECRET" {
		t.Fatalf("the token is in the vault: %v", got)
	}
	if _, err := os.Stat(tokenPath + legacySuffix); err != nil {
		t.Fatalf("the legacy file is renamed away: %v", err)
	}
	if _, err := os.Stat(envPath + legacySuffix); err != nil {
		t.Fatalf("the legacy settings are renamed away: %v", err)
	}
	// a second pass takes in nothing: the files are gone
	facts, err = v.ImportLegacy(ctx, []LegacyFile{
		{Provider: "m365", Nature: "jeton", Path: tokenPath},
	}, nil)
	if err != nil || len(facts) != 0 {
		t.Fatalf("second pass: %v %v", facts, err)
	}
}

func TestImportLegacyNeverOverwritesAMigratedFileOrAStoredSecret(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token.json")
	if err := os.WriteFile(tokenPath+legacySuffix, []byte("previous"), 0o600); err != nil {
		t.Fatalf("write the migrated file: %v", err)
	}
	tokenJSON, _ := json.Marshal(tokenFixture())
	if err := os.WriteFile(tokenPath, tokenJSON, 0o600); err != nil {
		t.Fatalf("write the legacy token: %v", err)
	}
	v := NewVault(db, "")
	facts, err := v.ImportLegacy(ctx, []LegacyFile{
		{Provider: "m365", Nature: "jeton", Path: tokenPath},
	}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(facts) != 1 || facts[0].Renamed != tokenPath+legacySuffix+".2" {
		t.Fatalf("got %+v", facts)
	}
	if data, err := os.ReadFile(tokenPath + legacySuffix); err != nil || string(data) != "previous" {
		t.Fatalf("the migrated file is never overwritten: %v %q", err, data)
	}
	// a stored secret wins over a legacy file dropped later
	if err := v.Write(ctx, "m365", "jeton", map[string]any{"access_token": "STORED-SECRET"},
		"connection"); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(tokenPath, tokenJSON, 0o600); err != nil {
		t.Fatalf("drop the legacy file again: %v", err)
	}
	if _, err := v.ImportLegacy(ctx, []LegacyFile{
		{Provider: "m365", Nature: "jeton", Path: tokenPath},
	}, nil); err != nil {
		t.Fatalf("import again: %v", err)
	}
	got, _ := v.Read(ctx, "m365", "jeton")
	if got["access_token"] != "STORED-SECRET" {
		t.Fatal("a legacy file never replaces a stored secret")
	}
}

func TestImportLegacyLeavesAnUnreadableFileInPlace(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token.json")
	if err := os.WriteFile(tokenPath, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	v := NewVault(db, "")
	facts, err := v.ImportLegacy(ctx, []LegacyFile{
		{Provider: "m365", Nature: "jeton", Path: tokenPath},
	}, nil)
	if err != nil || len(facts) != 0 {
		t.Fatalf("got %v %v", facts, err)
	}
	if _, err := os.Stat(tokenPath); err != nil {
		t.Fatal("an unreadable file stays in place")
	}
	if got, _ := v.Read(ctx, "m365", "jeton"); got != nil {
		t.Fatal("nothing was poured into the vault")
	}
}

func TestConnectionStateNeverExposesSecrets(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	now := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)

	v := NewVault(db, "")
	if err := v.Write(ctx, "m365", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write token: %v", err)
	}
	if err := v.Write(ctx, "m365", "app", map[string]any{"TENANT_ID": "TENANT-SECRET", "CLIENT_ID": "CLIENT-SECRET"}, "settings"); err != nil {
		t.Fatalf("write app: %v", err)
	}
	m365, err := db.ConnectionState(ctx, "m365", "", "", nil, now, tr, time.UTC)
	if err != nil || !m365.Valid || len(m365.Scopes) != 2 {
		t.Fatalf("m365 state: %+v err=%v", m365, err)
	}
	raw, _ := json.Marshal(m365)
	for _, secret := range []string{"ACCES-SECRET", "REFRESH-SECRET", "TENANT-SECRET", "CLIENT-SECRET"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("m365 state leaked %s", secret)
		}
	}

	// Gmail without calendar scope warns; dedicated account is isolated.
	acct := NewVault(db, "work_gmail")
	if err := acct.Write(ctx, "gmail", "jeton", tokenFixture(), "connection"); err != nil {
		t.Fatalf("write gmail token: %v", err)
	}
	if err := acct.Write(ctx, "gmail", "app", map[string]any{"CLIENT_SECRET": "GMAIL-SECRET", "ENVOI": "direct"}, "settings"); err != nil {
		t.Fatalf("write gmail app: %v", err)
	}
	gmail, err := db.ConnectionState(ctx, "gmail", "work_gmail", "", nil, now, tr, time.UTC)
	if err != nil || !gmail.Valid || gmail.AgendaEnabled || gmail.Warning == "" || gmail.Send != "direct" {
		t.Fatalf("gmail state: %+v err=%v", gmail, err)
	}
	if rawGmail, _ := json.Marshal(gmail); strings.Contains(string(rawGmail), "GMAIL-SECRET") {
		t.Fatal("gmail state leaked CLIENT_SECRET")
	}

	// IMAP with password stored never exposes password.
	if err := v.Write(ctx, "imap", "app", map[string]any{
		"IMAP_HOST": "imap.example", "IMAP_USER": "u@example.com", "IMAP_PASSWORD": "IMAP-PASSWORD-SECRET",
	}, "settings"); err != nil {
		t.Fatalf("write imap: %v", err)
	}
	imap, err := db.ConnectionState(ctx, "imap", "", "", nil, now, tr, time.UTC)
	if err != nil || !imap.Valid || !imap.Connected || imap.Account != "u@example.com" || imap.Send != "brouillon" {
		t.Fatalf("imap state: %+v err=%v", imap, err)
	}
	if rawImap, _ := json.Marshal(imap); strings.Contains(string(rawImap), "IMAP-PASSWORD-SECRET") {
		t.Fatal("imap state leaked password")
	}

	// WhatsApp with missing settings is invalid offline without network calls.
	wa, err := db.ConnectionState(ctx, "whatsapp", "", "", nil, now, tr, time.UTC)
	if err != nil || wa.Kind != "bridge_invalid" || wa.Valid || wa.Err == nil {
		t.Fatalf("whatsapp invalid state: %+v err=%v", wa, err)
	}
}
