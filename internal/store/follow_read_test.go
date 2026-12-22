// Unit tests of `follow list`: active rules by default, the removed ones too on demand, the named
// target, and the read-only guarantee.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"testing"
)

func TestFollowListActiveAndAll(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	insertRow(t, db, "canal",
		Field{Name: "id", Value: int64(10)}, Field{Name: "systeme", Value: "demo"},
		Field{Name: "type", Value: "chat_1a1"}, Field{Name: "ref_externe", Value: "chat:10"},
		Field{Name: "titre", Value: "Chat Ten"})
	insertRow(t, db, "sujet",
		Field{Name: "id", Value: int64(3)}, Field{Name: "slug", Value: "fixture-topic"},
		Field{Name: "libelle", Value: "Fixture Topic"})
	insertFollow := func(id int64, axis string, extra ...Field) {
		fields := []Field{
			{Name: "id", Value: id}, {Name: "axe", Value: axis},
			{Name: "niveau", Value: "watch"}, {Name: "valide_du", Value: "2026-11-01T08:00:00Z"},
		}
		insertRow(t, db, "follow_rule", append(fields, extra...)...)
	}
	insertFollow(1, "sender", Field{Name: "personne_id", Value: int64(1)})
	insertFollow(2, "conversation", Field{Name: "canal_id", Value: int64(10)},
		Field{Name: "valide_au", Value: "2026-11-10T08:00:00Z"})
	// The legacy urgency table is read-only since migration 30; this in-memory fixture only
	// seeds the row the follow rule points to, so its insert trigger comes off first.
	execState(t, db, "DROP TRIGGER IF EXISTS regle_urgence_lecture_seule_insert")
	insertRow(t, db, "regle_urgence",
		Field{Name: "id", Value: int64(9)}, Field{Name: "type", Value: "personne"},
		Field{Name: "motif", Value: "fixture"}, Field{Name: "valide_du", Value: "2026-10-01T08:00:00Z"})
	insertFollow(3, "source_type", Field{Name: "cible", Value: "chat_1a1"},
		Field{Name: "regle_urgence_id", Value: int64(9)})
	insertFollow(4, "topic", Field{Name: "sujet_id", Value: int64(3)})
	before := historiqueRows(t, db)
	ctx := context.Background()
	active, err := db.FollowList(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(active.Rules) != 3 || active.Total != 3 {
		t.Fatalf("active by default: %+v", active)
	}
	if active.Rules[0].Target == nil || *active.Rules[0].Target != "Alex Example (#1)" {
		t.Fatalf("the person target is named: %+v", active.Rules[0])
	}
	// The effective order: the person, then the topic, then the channel type.
	if active.Rules[2].Target == nil || *active.Rules[2].Target != "chat_1a1" {
		t.Fatalf("the stored target stands when no id replaces it: %+v", active.Rules[2])
	}
	if active.Rules[2].UrgencyRuleID == nil || *active.Rules[2].UrgencyRuleID != 9 {
		t.Fatalf("the urgency link shows: %+v", active.Rules[2])
	}
	all, err := db.FollowList(ctx, true)
	if err != nil || len(all.Rules) != 4 {
		t.Fatalf("all on demand: %+v err %v", all, err)
	}
	if all.Rules[3].ValidTo == nil || *all.Rules[3].ValidTo != "2026-11-10T08:00:00Z" {
		t.Fatalf("the removed rule keeps its end: %+v", all.Rules[3])
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a follow list writes nothing")
	}
}
