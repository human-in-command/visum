// Unit tests of the reading-seen write of #453: the old unread plan of the reading summary and the
// bulk closure with its reason. In-memory databases only, closed at the end of each test.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"testing"
)

// seedReadingCanal writes one conversation with a to-read message shown at two checkpoints: the
// history rows a checkpoint leaves in `historique` (champ `lecture`, avant `reel`).
func seedReadingCanal(t *testing.T, db *DB) {
	t.Helper()
	insertRow(t, db, "espace", Field{Name: "id", Value: int64(1)}, Field{Name: "slug", Value: "work-fixture"},
		Field{Name: "nom", Value: "Work Fixture"}, Field{Name: "categorie", Value: "pro"})
	insertRow(t, db, "canal", Field{Name: "id", Value: int64(40)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:40"},
		Field{Name: "titre", Value: "Fixture reading chat"}, Field{Name: "espace_id", Value: int64(1)})
	insertRow(t, db, "message", Field{Name: "id", Value: int64(300)}, Field{Name: "canal_id", Value: int64(40)},
		Field{Name: "recu_le", Value: "2026-12-10T09:00:00Z"}, Field{Name: "statut", Value: "a_lire"},
		Field{Name: "emetteur", Value: "autrui"}, Field{Name: "de_titulaire", Value: int64(0)})
	for i, at := range []string{"2026-12-16T08:00:00Z", "2026-12-17T08:00:00Z"} {
		insertRow(t, db, "reveil", Field{Name: "id", Value: int64(50 + i)}, Field{Name: "le", Value: at},
			Field{Name: "agent", Value: "fixture"}, Field{Name: "motif", Value: "point"})
		insertRow(t, db, "historique", Field{Name: "table_nom", Value: "reveil"},
			Field{Name: "ligne_id", Value: int64(50 + i)}, Field{Name: "champ", Value: "lecture"},
			Field{Name: "avant", Value: "reel"}, Field{Name: "apres", Value: "[300]"}, Field{Name: "le", Value: at})
	}
}

func TestReadingOldGroupsListsTheTwiceShownGroup(t *testing.T) {
	db := openTestDB(t)
	seedReadingCanal(t, db)

	groups, err := db.ReadingOldGroups(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Conversation == nil || *groups[0].Conversation != 40 {
		t.Fatalf("groups: %+v", groups)
	}
	if len(groups[0].IDs) != 1 || groups[0].IDs[0] != 300 {
		t.Fatalf("ids: %v", groups[0].IDs)
	}
}

func TestReadingSeenCloseJournalsEveryMessageWithTheReason(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	seedReadingCanal(t, db)

	if err := db.ReadingSeenClose(ctx, []int64{300}, "assistant", 9, "2026-12-18T08:00:00Z"); err != nil {
		t.Fatal(err)
	}
	row := storeOne(t, db, "SELECT * FROM message_statut WHERE message_id=300")
	if row == nil || row["statut"] != "clos" || row["raison"] != "seen_per_owner" || row["parole_id"] != int64(9) {
		t.Fatalf("the closure carries its reason and approval: %+v", row)
	}
	if row := storeOne(t, db, "SELECT statut FROM message WHERE id=300"); row == nil || row["statut"] != "clos" {
		t.Fatalf("the cache column is refreshed: %+v", row)
	}
}
