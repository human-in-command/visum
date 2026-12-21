// Pure offline tests of author nature across collection passes: a new sender is never
// auto-classified as a machine by its address, and an owner-declared nature is preserved
// (visum#355 / #669).

//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func ingestAuthorMessage(t *testing.T, db *DB, ref string) {
	t.Helper()
	ctx := context.Background()
	col := core.Collection{
		Messages: []core.SourceMessage{
			{
				Ref:        ref,
				ChannelRef: "ch-nature",
				ReceivedAt: "2026-10-20T10:00:00Z",
				Body:       "hello",
				Author:     core.SourcePerson{Name: "Bot", Mail: "noreply@example.com"},
			},
		},
	}
	if _, err := db.IngestCollection(ctx, col, IngestOptions{
		System: "demo", Now: "2026-10-20T10:00:00Z", Location: time.UTC,
	}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
}

func authorNatureByMail(t *testing.T, db *DB, mail string) string {
	t.Helper()
	ctx := context.Background()
	var nature string
	err := db.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c,
			"SELECT p.nature FROM personne p JOIN identite i ON i.personne_id=p.id "+
				"WHERE i.type='mail' AND i.valeur=? AND i.valide_au IS NULL", mail)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("no person carries the mail %s", mail)
		}
		nature = rowString(row, "nature")
		return nil
	})
	if err != nil {
		t.Fatalf("read author nature: %v", err)
	}
	return nature
}

// visum#355 / #669: a newly seen noreply address is created as 'humain', never auto-classified
// 'machine' by an address heuristic.
func TestNewSenderIsHumanWhateverItsAddress(t *testing.T) {
	db := openTestDB(t)
	ingestAuthorMessage(t, db, "msg-nature-1")
	if got := authorNatureByMail(t, db, "noreply@example.com"); got != core.NatureHuman {
		t.Fatalf("a new noreply sender is created humain, got nature %q", got)
	}
}

// visum#355 / #669: once the owner declares the person a machine, later collection passes never
// overwrite that nature.
func TestOwnerDeclaredMachineNatureIsPreserved(t *testing.T) {
	db := openTestDB(t)
	ingestAuthorMessage(t, db, "msg-nature-2")
	ctx := context.Background()
	err := db.TxConn(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx,
			"UPDATE personne SET nature='machine' WHERE id IN "+
				"(SELECT personne_id FROM identite WHERE type='mail' AND valeur='noreply@example.com')")
		return err
	})
	if err != nil {
		t.Fatalf("owner declares machine: %v", err)
	}
	ingestAuthorMessage(t, db, "msg-nature-3")
	if got := authorNatureByMail(t, db, "noreply@example.com"); got != core.NatureMachine {
		t.Fatalf("an owner-declared machine nature must survive re-ingest, got nature %q", got)
	}
}
