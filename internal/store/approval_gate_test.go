package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func approvalTestDepot(t *testing.T) *DB {
	t.Helper()
	db, err := OpenDepot(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestDeclaredApprovalsNumberTheirOwnSequence(t *testing.T) {
	ctx := context.Background()
	db := approvalTestDepot(t)
	for want := int64(1); want <= 3; want++ {
		id, err := db.DeclareApproval(ctx, "oral")
		if err != nil {
			t.Fatal(err)
		}
		record, found, err := db.ApprovalByID(ctx, id)
		if err != nil || !found || record.Thread != -1 || record.Message != want || !record.Row().IsDeclared() {
			t.Fatalf("%+v %v %v", record, found, err)
		}
	}
}

func TestNotesApprovalIsCheckedAgainstTheStoredMessage(t *testing.T) {
	ctx := context.Background()
	db := approvalTestDepot(t)
	tr, _ := core.NewTranslator("en")
	seed := []string{
		"INSERT INTO canal (id, systeme, ref_externe, type, titre) VALUES (1, 'demo', 'c-notes', 'notes', 'Notes')",
		"INSERT INTO canal (id, systeme, ref_externe, type, titre) VALUES (2, 'demo', 'c-chat', 'chat_1a1', 'Chat')",
		"INSERT INTO message (id, canal_id, ref_message, de_titulaire, recu_le, corps_texte) " +
			"VALUES (5, 1, 'm-5', 1, '2026-12-01T10:00:00Z', 'yes, go')",
		"INSERT INTO message (id, canal_id, ref_message, de_titulaire, recu_le, corps_texte) " +
			"VALUES (6, 2, 'm-6', 1, '2026-12-01T10:00:00Z', 'yes')",
		"INSERT INTO message (id, canal_id, ref_message, de_titulaire, recu_le, corps_texte) " +
			"VALUES (7, 1, 'm-7', 1, '2026-12-01T10:00:00Z', '🤖 Assistant: done')",
	}
	err := db.Tx(ctx, func(ops core.StoreOps) error {
		for _, statement := range seed {
			if _, err := ops.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed the messages: %v", err)
	}
	for ref, want := range map[string]string{"6": core.CodeWrongAuthor, "7": core.CodeWrongAuthor, "8": core.CodeApprovalUnverified} {
		_, err := db.CheckNotesApproval(ctx, ref, "2026-12-02T00:00:00Z", tr)
		var refusals *core.RefusalsError
		if !errors.As(err, &refusals) || refusals.Refusals[0].Code != want {
			t.Errorf("notes %s: %v", ref, err)
		}
	}
	first, err := db.CheckNotesApproval(ctx, "5", "2026-12-02T00:00:00Z", tr)
	if err != nil {
		t.Fatal(err)
	}
	again, err := db.CheckNotesApproval(ctx, "5", "2026-12-03T00:00:00Z", tr)
	if err != nil || again != first {
		t.Fatalf("a verified notes approval is reused: %d %d %v", first, again, err)
	}
	record, _, _ := db.ApprovalByID(ctx, first)
	if record.Thread != 0 || record.Message != 5 || !record.Row().IsNotes() || *record.ExternalRef != "m-5" ||
		core.ApprovalLabel(record.Row(), tr) != "notes m-5" {
		t.Fatalf("%+v", record)
	}
}

func TestBackupOfAMemoryDatabaseIsRefused(t *testing.T) {
	db := approvalTestDepot(t)
	if _, err := db.Backup(context.Background(), "", time.Now(), 5); !errors.Is(err, ErrBackupNoFile) {
		t.Fatalf("%v", err)
	}
}
