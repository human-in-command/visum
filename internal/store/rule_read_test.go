// Unit tests of the rule reads: the listing filters, cutoff and version markers, the full card with
// its origin, ancestry and trace, the not-found refusal, and the read-only guarantee.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const ruleListNow = "2026-11-25T10:00:00Z"

func seedRulesFixture(t *testing.T, db *DB) {
	t.Helper()
	seedPerson(t, db, 1, "acc-1", "Alex Example")
	seedPerson(t, db, 2, "acc-2", "Blair Sample")
	insertRow(t, db, "parole",
		Field{Name: "id", Value: int64(1)}, Field{Name: "canal_fil", Value: int64(12)},
		Field{Name: "canal_msg", Value: int64(34)}, Field{Name: "statut_verif", Value: "verifiee"},
		Field{Name: "source", Value: "bridge"}, Field{Name: "dite_le", Value: "2026-11-01T09:00:00Z"})
	// The legacy decision table is read-only since migration 37; this in-memory fixture only
	// seeds the row a carried-over rule came from, so its insert trigger comes off first.
	execState(t, db, "DROP TRIGGER IF EXISTS decision_lecture_seule_insert")
	insertRow(t, db, "decision",
		Field{Name: "id", Value: int64(3)}, Field{Name: "texte", Value: "Earlier decision words."},
		Field{Name: "valide_du", Value: "2026-10-01T08:00:00Z"})
	insertRule := func(id int64, text string, moments string, source string, extra ...Field) {
		fields := []Field{
			{Name: "id", Value: id}, {Name: "texte", Value: text},
			{Name: "moments", Value: moments}, {Name: "source", Value: source},
			{Name: "cree_le", Value: "2026-11-01T08:00:00Z"},
		}
		insertRow(t, db, "rule", append(fields, extra...)...)
	}
	insertRule(1, "Keep answers short.", `["writing"]`, "deduit")
	insertRule(2, "Answer Alex with short answers.", `["writing","closing"]`, "dit_titulaire",
		Field{Name: "parole_id", Value: int64(1)}, Field{Name: "citation", Value: "short answers please"},
		Field{Name: "ticket", Value: "PROJ-1"}, Field{Name: "rang", Value: int64(2)})
	insertRule(3, "Ended rule text.", `["writing"]`, "deduit",
		Field{Name: "fin_le", Value: "2026-11-10T08:00:00Z"})
	// Newest first: remplacee_par_id points at the next version, a foreign key.
	insertRule(6, "Current wording.", `["writing"]`, "dit_titulaire",
		Field{Name: "parole_id", Value: int64(1)})
	insertRule(5, "Second wording.", `["writing"]`, "deduit",
		Field{Name: "retiree_le", Value: "2026-11-12T08:00:00Z"}, Field{Name: "remplacee_par_id", Value: int64(6)})
	insertRule(4, "First wording.", `["writing"]`, "deduit",
		Field{Name: "retiree_le", Value: "2026-11-10T08:00:00Z"}, Field{Name: "remplacee_par_id", Value: int64(5)},
		Field{Name: "origine_table", Value: "decision"}, Field{Name: "origine_id", Value: int64(3)})
	insertRule(7, "Still to sort wording.", `[]`, "deduit", Field{Name: "a_trier", Value: int64(1)})
	insertRow(t, db, "rule_target",
		Field{Name: "id", Value: int64(1)}, Field{Name: "rule_id", Value: int64(2)},
		Field{Name: "personne_id", Value: int64(1)})
	insertRow(t, db, "rule_target",
		Field{Name: "id", Value: int64(2)}, Field{Name: "rule_id", Value: int64(3)},
		Field{Name: "personne_id", Value: int64(2)})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "rule"}, Field{Name: "ligne_id", Value: int64(2)},
		Field{Name: "champ", Value: "source"}, Field{Name: "avant", Value: "deduit"},
		Field{Name: "apres", Value: "dit_titulaire"}, Field{Name: "par", Value: "code"},
		Field{Name: "le", Value: "2026-11-05T08:00:00Z"})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "rule"}, Field{Name: "ligne_id", Value: int64(2)},
		Field{Name: "champ", Value: "rattachement"}, Field{Name: "avant", Value: "before text"},
		Field{Name: "apres", Value: "after text"}, Field{Name: "par", Value: "code"},
		Field{Name: "le", Value: "2026-11-06T08:00:00Z"})
	insertRow(t, db, "historique",
		Field{Name: "table_nom", Value: "rule"}, Field{Name: "ligne_id", Value: int64(2)},
		Field{Name: "champ", Value: "moments"}, Field{Name: "apres", Value: "ignored"},
		Field{Name: "par", Value: "code"}, Field{Name: "le", Value: "2026-11-07T08:00:00Z"})
}

func TestRuleListFiltersCutoffAndMarkers(t *testing.T) {
	db := openTestDB(t)
	seedRulesFixture(t, db)
	loc := parisLoc(t)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	active, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, Location: loc, Translator: tr})
	if err != nil {
		t.Fatal(err)
	}
	// In force, newest first: 7 (to sort but standing), 6, 2, 1. Ended 3 and withdrawn 4-5 are out.
	wantIDs := []int64{7, 6, 2, 1}
	if len(active.Rules) != len(wantIDs) {
		t.Fatalf("active rules: %+v", active.Rules)
	}
	for i, id := range wantIDs {
		if active.Rules[i].ID != id {
			t.Fatalf("newest first: %+v", active.Rules)
		}
	}
	if active.Total != 4 || active.Truncated {
		t.Fatalf("total: %+v", active)
	}
	byID := map[int64]RuleLine{}
	for _, line := range active.Rules {
		byID[line.ID] = line
	}
	if byID[2].Targets == nil || byID[2].Targets["person"] == nil || byID[2].Targets["person"][0] == "" {
		t.Fatalf("the person target is named: %+v", byID[2])
	}
	if byID[2].Approval == nil || *byID[2].Approval != "thread 12 msg 34" {
		t.Fatalf("the approval label: %+v", byID[2].Approval)
	}
	if byID[2].Ticket == nil || *byID[2].Ticket != "PROJ-1" {
		t.Fatalf("the ticket: %+v", byID[2].Ticket)
	}
	if byID[6].History == nil || *byID[6].History == "" {
		t.Fatalf("the third version carries a marker: %+v", byID[6])
	}
	if !byID[7].ToSort {
		t.Fatalf("the to-sort flag shows: %+v", byID[7])
	}
	all, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, All: true, Location: loc, Translator: tr})
	if err != nil || len(all.Rules) != 7 {
		t.Fatalf("all rules on demand: %+v err %v", all, err)
	}
	onlySort, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, ToSortOnly: true, Location: loc, Translator: tr})
	if err != nil || len(onlySort.Rules) != 1 || onlySort.Rules[0].ID != 7 {
		t.Fatalf("only to-sort: %+v err %v", onlySort, err)
	}
	closing, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, Moments: []string{"closing"}, Location: loc, Translator: tr})
	if err != nil || len(closing.Rules) != 1 || closing.Rules[0].ID != 2 {
		t.Fatalf("by moment: %+v err %v", closing, err)
	}
	targeted, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, All: true,
		Targets: core.RuleTargetSet{Person: []int64{2}}, Location: loc, Translator: tr})
	if err != nil || len(targeted.Rules) != 1 || targeted.Rules[0].ID != 3 {
		t.Fatalf("by resolved target: %+v err %v", targeted, err)
	}
	one := 2
	warned := ""
	cut, err := db.RuleList(ctx, RuleListOptions{NowISO: ruleListNow, Limit: &one, Location: loc, Translator: tr,
		Warn: func(msg string) { warned = msg }})
	if err != nil || len(cut.Rules) != 2 || cut.Total != 4 || !cut.Truncated || warned == "" {
		t.Fatalf("cut list: %+v warned=%q err=%v", cut, warned, err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a rule list writes nothing")
	}
}

func TestRuleShowOriginAncestryAndTrace(t *testing.T) {
	db := openTestDB(t)
	seedRulesFixture(t, db)
	loc := parisLoc(t)
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	before := historiqueRows(t, db)
	ctx := context.Background()
	current, err := db.RuleShow(ctx, 6, loc, tr)
	if err != nil {
		t.Fatal(err)
	}
	if current.At == nil || current.Text != "Current wording." {
		t.Fatalf("the card: %+v", current)
	}
	if len(current.Replaced) != 1 || current.Replaced[0].ID != 5 ||
		len(current.Replaced[0].Replaced) != 1 || current.Replaced[0].Replaced[0].ID != 4 {
		t.Fatalf("the ancestry nests: %+v", current.Replaced)
	}
	origin := current.Replaced[0].Replaced[0].Origin
	if origin == nil || origin.Table != "decision" || origin.Text == nil || *origin.Text != "Earlier decision words." {
		t.Fatalf("the origin words: %+v", origin)
	}
	stated, err := db.RuleShow(ctx, 2, loc, tr)
	if err != nil {
		t.Fatal(err)
	}
	if len(stated.Trace) != 2 {
		t.Fatalf("the trace keeps rattachement and source rows only: %+v", stated.Trace)
	}
	if stated.Trace[0].Field != "source" || stated.Trace[0].After == nil || *stated.Trace[0].After != "stated_by_owner" {
		t.Fatalf("source values are translated in the trace: %+v", stated.Trace[0])
	}
	if _, err := db.RuleShow(ctx, 999, loc, tr); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("a missing rule: %v", err)
	}
	if got := historiqueRows(t, db); got != before {
		t.Fatal("a rule show writes nothing")
	}
}
