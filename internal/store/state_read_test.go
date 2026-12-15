// Unit tests of the read-only state queries and the vault rights reading: seeded defaults, pass
// failures counted in order, active mandates, open wake-ups, notes chats, reactive channels, and
// rights that never carry a secret value.
package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// execState writes rows on a transaction connection, the way a fixture would.
func execState(t *testing.T, db *DB, query string, args ...any) {
	t.Helper()
	err := db.tx(context.Background(), func(c *sql.Conn) error {
		_, err := c.ExecContext(context.Background(), query, args...)
		return err
	})
	if err != nil {
		t.Fatalf("write %q: %v", query, err)
	}
}

func TestStateSnapshotSeededDefaults(t *testing.T) {
	db := openTestDB(t)
	snap, err := db.StateSnapshot(context.Background(), "2026-10-20T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastPass != nil || snap.ConsecutiveFailures != 0 || len(snap.ActiveMandates) != 0 ||
		len(snap.OpenWakeups) != 0 || snap.AutoSuspended {
		t.Fatalf("empty snapshot expected: %+v", snap)
	}
	if snap.Phase == nil || *snap.Phase != "adoption" {
		t.Fatalf("seeded phase: %v", snap.Phase)
	}
	if snap.CollectMode == nil || *snap.CollectMode != "reel" { //nolint:misspell // stored mode value, shared with Python
		t.Fatalf("seeded collect mode: %v", snap.CollectMode)
	}
}

func TestStateSnapshotPassesMandatesWakeups(t *testing.T) {
	db := openTestDB(t)
	execState(t, db, "INSERT INTO passe (debut, fin, connecteur, nouveaux, mode, erreurs) VALUES (?,?,?,?,?,?)",
		"2026-10-20T08:00:00Z", "2026-10-20T08:01:00Z", "m365", 2, "reel", "fixture failure") //nolint:misspell // stored mode value, shared with Python
	execState(t, db, "INSERT INTO passe (debut, fin, connecteur, nouveaux, mode, erreurs) VALUES (?,?,?,?,?,?)",
		"2026-10-20T09:00:00Z", nil, "m365", 0, "reel", "second failure") //nolint:misspell // stored mode value, shared with Python
	execState(t, db, "INSERT INTO passe (debut, fin, connecteur, nouveaux, mode) VALUES (?,?,?,?,?)",
		"2026-10-20T09:30:00Z", "2026-10-20T09:31:00Z", "m365", 1, "reel") //nolint:misspell // stored mode value, shared with Python
	execState(t, db, "INSERT INTO mandat (titre, origine, etat, actif_du, expire_le) VALUES (?,?,?,?,?)",
		"Fixture mandate", "titulaire", "actif", "2026-10-19T10:00:00Z", "2026-11-18T10:00:00Z")
	execState(t, db, "INSERT INTO mandat (titre, origine, etat, expire_le) VALUES (?,?,?,?)",
		"Expired mandate", "titulaire", "actif", "2026-10-01T10:00:00Z")
	execState(t, db, "INSERT INTO reveil (le, agent, motif, detail) VALUES (?,?,?,?)",
		"2026-10-20T09:00:00Z", "fixture-agent", "titulaire", "notes chat")
	execState(t, db, "INSERT INTO reveil (le, agent, motif, suite, pris_en_compte_le) VALUES (?,?,?,?,?)",
		"2026-10-20T08:00:00Z", "fixture-agent", "titulaire", "agi", "2026-10-20T08:05:00Z")

	snap, err := db.StateSnapshot(context.Background(), "2026-10-20T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if snap.LastPass == nil || snap.LastPass.Errors != nil {
		t.Fatalf("last pass is the clean one: %+v", snap.LastPass)
	}
	if len(snap.RecentFailures) != 2 || snap.ConsecutiveFailures != 0 {
		t.Fatalf("failures: %d recent, %d consecutive", len(snap.RecentFailures), snap.ConsecutiveFailures)
	}
	if len(snap.ActiveMandates) != 1 || snap.ActiveMandates[0].Title == nil || *snap.ActiveMandates[0].Title != "Fixture mandate" {
		t.Fatalf("mandates: %+v", snap.ActiveMandates)
	}
	if len(snap.OpenWakeups) != 1 || len(snap.OwnerOpenWakeupIDs) != 1 {
		t.Fatalf("wake-ups: %+v owner=%v", snap.OpenWakeups, snap.OwnerOpenWakeupIDs)
	}
}

func TestNotesChatsAndReactiveChannels(t *testing.T) {
	db := openTestDB(t)
	execState(t, db, "INSERT INTO canal (systeme, type, ref_externe, titre, reactif_jusqu_a) VALUES (?,?,?,?,?)",
		"m365", "notes", "48:notes", "Notes", "2026-10-21T10:00:00Z")
	var canalID int64
	err := db.readConn(context.Background(), func(c *sql.Conn) error {
		return c.QueryRowContext(context.Background(), "SELECT id FROM canal WHERE ref_externe='48:notes'").Scan(&canalID)
	})
	if err != nil {
		t.Fatal(err)
	}
	execState(t, db, "INSERT INTO message (canal_id, de_titulaire, recu_le, emetteur, statut) VALUES (?,?,?,?,?)",
		canalID, 1, "2026-10-20T08:00:00Z", "titulaire", "nouveau") //nolint:misspell // stored values, shared with Python
	execState(t, db, "INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES (?,?,?,?,?)",
		"m365", 0, "etat", `{"notes": {"dernier": "x"}}`, "2026-10-20T08:00:00Z") //nolint:misspell // stored cursor key, shared with Python

	chats, err := db.NotesChatStates(context.Background(), "m365", 0, []string{"48:notes", "99:missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 || chats[0].Messages != 1 || !chats[0].Seeded {
		t.Fatalf("chats: %+v", chats)
	}
	if chats[0].LastFrom == nil || *chats[0].LastFrom != "titulaire" {
		t.Fatalf("last from: %v", chats[0].LastFrom)
	}
	if chats[1].ChannelID != nil {
		t.Fatalf("missing chat stays unknown: %+v", chats[1])
	}
	reactive, err := db.ReactiveChannels(context.Background(), "2026-10-20T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(reactive) != 1 || reactive[0].ID != canalID {
		t.Fatalf("reactive: %+v", reactive)
	}
}

func TestConnectorRightsNoTokenNoSettings(t *testing.T) {
	db := openTestDB(t)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	for _, provider := range []string{"m365", "gmail", "imap", "sms_gateway", "whatsapp", "gmessages"} {
		rights, unreadable := db.ConnectorRights(context.Background(), provider, now, tr, time.UTC)
		if unreadable {
			t.Fatalf("%s: fresh base rights must be readable", provider)
		}
		if rights.Valid == nil || *rights.Valid {
			t.Fatalf("%s: fresh base is not connected: %+v", provider, rights)
		}
		if rights.Err == nil || *rights.Err == "" {
			t.Fatalf("%s: a reason is expected", provider)
		}
	}
	rights, unreadable := db.ConnectorRights(context.Background(), "demo", now, tr, time.UTC)
	if unreadable || rights.Valid == nil || !*rights.Valid {
		t.Fatalf("demo rights: %+v unreadable=%v", rights, unreadable)
	}
	if _, unreadable := db.ConnectorRights(context.Background(), "nope", now, tr, time.UTC); !unreadable {
		t.Fatal("an unknown connector is unreadable")
	}
}

func TestConnectorRightsFromVaultToken(t *testing.T) {
	db := openTestDB(t)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	vault := NewVault(db, "")
	err = vault.Write(context.Background(), "m365", "jeton", map[string]any{ //nolint:misspell // stored nature name, shared with Python
		"access_token": "fixture-access", "refresh_token": "fixture-refresh",
		"expires_at": float64(now.Add(time.Hour).Unix()),
		"scope":      "https://graph.microsoft.com/Mail.Read User.Read Mail.Read",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	rights, unreadable := db.ConnectorRights(context.Background(), "m365", now, tr, time.UTC)
	if unreadable || rights.Valid == nil || !*rights.Valid {
		t.Fatalf("rights: %+v unreadable=%v err=%v", rights, unreadable, rights.Err)
	}
	if len(rights.Scopes) != 2 || rights.Scopes[0] != "Mail.Read" {
		t.Fatalf("short scopes: %v", rights.Scopes)
	}
	if rights.ExpiresAt == nil || !strings.HasPrefix(*rights.ExpiresAt, "2026-10-20T11:00:00") {
		t.Fatalf("expiry: %v", rights.ExpiresAt)
	}
	// No secret value may ride along in any rendered field.
	rendered := strings.Join(append(rights.Scopes, []string{*rights.ExpiresAt}...), " ")
	if strings.Contains(rendered, "fixture-access") || strings.Contains(rendered, "fixture-refresh") {
		t.Fatal("a secret value leaked into the rights")
	}
}
