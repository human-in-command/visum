// Unit tests of `wakeup pace list`: only the paces in force, the named target, and the read-only
// guarantee.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"testing"
)

func TestPaceListInForceOnly(t *testing.T) {
	db := openTestDB(t)
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_groupe"}, Field{Name: "ref_externe", Value: "group:10"},
		Field{Name: "titre", Value: "Chat Ten"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(3)}, Field{Name: "slug", Value: "fixture-topic"},
		Field{Name: "libelle", Value: "Fixture Topic"})
	insertPace := func(id int64, axis string, minutes int64, fin string, extra ...Field) {
		fields := []Field{
			{Name: "id", Value: id}, {Name: "axe", Value: axis},
			{Name: "minutes", Value: minutes}, {Name: "raison", Value: "fixture reason"},
			{Name: "par", Value: "assistant"}, {Name: "fin_le", Value: fin},
		}
		insertRow(t, db, "wake_pace", append(fields, extra...)...)
	}
	insertPace(1, "conversation", 30, "2026-12-01T00:00:00Z", Field{Name: "canal_id", Value: int64(10)})
	insertPace(2, "topic", 60, "2026-11-20T00:00:00Z", Field{Name: "sujet_id", Value: int64(3)})
	insertPace(3, "team", 45, "2026-12-01T00:00:00Z", Field{Name: "cible", Value: "team fixture"},
		Field{Name: "arrete_le", Value: "2026-11-24T00:00:00Z"})
	before := historiqueRows(t, db)
	result, err := db.PaceList(context.Background(), "2026-11-25T10:00:00Z", parisLoc(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Paces) != 1 || result.Total != 1 {
		t.Fatalf("only the pace in force: %+v", result)
	}
	line := result.Paces[0]
	if line.EveryMinutes != 30 || line.Target == nil || *line.Target != "Chat Ten (#10)" {
		t.Fatalf("the pace line: %+v", line)
	}
	if line.EndsAt == nil || *line.EndsAt != "2026-12-01T01:00+01:00" {
		t.Fatalf("the end renders local: %+v", line.EndsAt)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a pace list writes nothing")
	}
}
