//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func seedFollowApproval(t *testing.T, db *DB, id int64) {
	t.Helper()
	insertRow(t, db, "parole",
		Field{Name: "id", Value: id}, Field{Name: "canal_fil", Value: int64(1)}, Field{Name: "canal_msg", Value: int64(1)},
		Field{Name: "statut_verif", Value: "verifiee"})
}

func senderTargetOf(id int64) core.FollowTarget {
	return core.FollowTarget{Axis: "sender", PersonID: &id}
}

func TestFollowSetManyWritesOneRulePerPersonUnderOneApproval(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	seedFollowApproval(t, db, 4)
	got, err := db.FollowSetMany(context.Background(), []core.FollowTarget{senderTargetOf(1), senderTargetOf(2)},
		"mute", nil, 0, 4, "titulaire", "2026-12-20T08:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rules) != 2 || len(got.Replaced) != 0 {
		t.Fatalf("two rules, nothing replaced: %+v", got)
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM follow_rule WHERE valide_au IS NULL AND parole_id=4"); n != 2 {
		t.Fatalf("rules under the approval: %d", n)
	}
}

func TestFollowSetManyWritesNothingWhenOneTargetIsRefused(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedFollowApproval(t, db, 4)
	_, err := db.FollowSetMany(context.Background(), []core.FollowTarget{senderTargetOf(1), {Axis: "sender"}},
		"mute", nil, 0, 4, "titulaire", "2026-12-20T08:00:00Z")
	if err == nil {
		t.Fatal("a target that says nothing is accepted")
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM follow_rule"); n != 0 {
		t.Fatalf("rules written before the refusal: %d", n)
	}
}

func TestFollowConfirmRecordsTheApprovalOnTheRule(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedFollowApproval(t, db, 4)
	insertRow(t, db, "follow_rule",
		Field{Name: "id", Value: int64(1)}, Field{Name: "axe", Value: "sender"},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "mute"},
		Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"}, Field{Name: "origine", Value: core.FollowOriginDefault})
	lines, err := db.FollowConfirm(context.Background(), []int64{1}, 4, "titulaire")
	if err != nil || len(lines) != 1 {
		t.Fatalf("confirm: %+v err %v", lines, err)
	}
	if lines[0].ApprovalID == nil || *lines[0].ApprovalID != 4 {
		t.Fatalf("approval on the confirmed rule: %+v", lines[0])
	}
	if n := scalar(t, db, "SELECT COUNT(*) FROM follow_rule WHERE id=1 AND origine=? AND parole_id=4",
		core.FollowOriginConfirmed); n != 1 {
		t.Fatalf("stored confirmation: %d", n)
	}
}

func TestFollowListShowsApprovalOfRulesConfirmedBeforeTheColumn(t *testing.T) {
	db := openTestDB(t)
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedFollowApproval(t, db, 6)
	insertRow(t, db, "follow_rule",
		Field{Name: "id", Value: int64(2)}, Field{Name: "axe", Value: "sender"},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "mute"},
		Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"}, Field{Name: "origine", Value: core.FollowOriginConfirmed})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "follow_rule"}, Field{Name: "ligne_id", Value: int64(2)},
		Field{Name: "champ", Value: "origine"}, Field{Name: "apres", Value: core.FollowOriginConfirmed},
		Field{Name: "par", Value: "titulaire"}, Field{Name: "parole_id", Value: int64(6)},
		Field{Name: "le", Value: "2026-11-02T08:00:00Z"})
	insertRow(t, db, "follow_rule",
		Field{Name: "id", Value: int64(3)}, Field{Name: "axe", Value: "sender"},
		Field{Name: "personne_id", Value: int64(1)}, Field{Name: "niveau", Value: "mute"},
		Field{Name: "valide_du", Value: "2026-11-01T08:00:00Z"}, Field{Name: "origine", Value: core.FollowOriginDefault})
	got, err := db.FollowList(context.Background(), false)
	if err != nil || len(got.Rules) != 2 {
		t.Fatalf("list: %+v err %v", got, err)
	}
	byID := map[int64]FollowLine{}
	for _, line := range got.Rules {
		byID[line.ID] = line
	}
	if line := byID[2]; line.ApprovalID == nil || *line.ApprovalID != 6 {
		t.Fatalf("approval from the history: %+v", line)
	}
	if line := byID[3]; line.ApprovalID != nil {
		t.Fatalf("a rule with no approval shows one: %+v", line)
	}
}
