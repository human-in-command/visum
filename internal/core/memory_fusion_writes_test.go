// Unit tests of the pure merge rules: the check refusals, the keep/absorb order, the plan of every
// table family, and the regrouped stored form. No database, no clock.

//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"strings"
	"testing"
)

func fusionTestTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func fusionTextPtr(s string) *string { return &s }

func fusionInt64Ptr(i int64) *int64 { return &i }

func TestFusionCheckRefusesAsTheReferenceDoes(t *testing.T) {
	tr := fusionTestTranslator(t)
	human := FusionCheckPerson{ID: 3, Slug: "camille", Nature: "humain"} //nolint:misspell // stored nature, shared with Python
	other := FusionCheckPerson{ID: 4, Slug: "daniel", Nature: "humain"}  //nolint:misspell // stored nature, shared with Python
	if refusals := FusionCheck(human, other, false, tr); len(refusals) != 0 {
		t.Errorf("two different humans merge freely, got %v", refusals)
	}
	// The same person refuses alone, whatever else holds.
	refusals := FusionCheck(human, human, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "meme_personne" {
		t.Errorf("the same person: %v", refusals)
	}
	// The owner refuses, on either side, and names the owner.
	owner := FusionCheckPerson{ID: 1, Slug: "nadia", Nature: "humain", IsOwner: true} //nolint:misspell // stored nature
	refusals = FusionCheck(owner, other, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "titulaire" ||
		!strings.Contains(refusals[0].Reason, "#1") {
		t.Errorf("the owner kept: %v", refusals)
	}
	refusals = FusionCheck(other, owner, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "titulaire" || !strings.Contains(refusals[0].Reason, "#1") {
		t.Errorf("the owner absorbed: %v", refusals)
	}
	// An already merged person refuses on either side, and says where it went.
	merged := FusionCheckPerson{ID: 9, Slug: "gone", Nature: "humain", MergedInto: fusionInt64Ptr(2)} //nolint:misspell // stored nature
	refusals = FusionCheck(merged, other, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "deja_fusionnee" || !strings.Contains(refusals[0].Reason, "#2") {
		t.Errorf("the merged kept: %v", refusals)
	}
	refusals = FusionCheck(other, merged, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "deja_fusionnee" {
		t.Errorf("the merged absorbed: %v", refusals)
	}
	// An archived kept person refuses; an archived absorbed one does not (it is inert anyway).
	archived := FusionCheckPerson{ID: 8, Slug: "old", Nature: "humain", Archived: true} //nolint:misspell // stored nature
	refusals = FusionCheck(archived, other, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "garde_archivee" {
		t.Errorf("the archived kept: %v", refusals)
	}
	if refusals := FusionCheck(other, archived, false, tr); len(refusals) != 0 {
		t.Errorf("the archived absorbed merges: %v", refusals)
	}
	// Different natures refuse, unless forced.
	machine := FusionCheckPerson{ID: 7, Slug: "bot", Nature: "machine"} //nolint:misspell // stored nature
	refusals = FusionCheck(human, machine, false, tr)
	if len(refusals) != 1 || refusals[0].Code != "nature_differente" {
		t.Errorf("the different natures: %v", refusals)
	}
	if refusals := FusionCheck(human, machine, true, tr); len(refusals) != 0 {
		t.Errorf("--force-nature allows them: %v", refusals)
	}
	// The refusals accumulate, in the reference order.
	refusals = FusionCheck(FusionCheckPerson{ID: 1, Nature: "humain", IsOwner: true}, //nolint:misspell // stored nature
		FusionCheckPerson{ID: 7, Nature: "machine", MergedInto: fusionInt64Ptr(2)}, false, tr)
	codes := []string{}
	for _, refusal := range refusals {
		codes = append(codes, refusal.Code)
	}
	if strings.Join(codes, ",") != "titulaire,deja_fusionnee,nature_differente" {
		t.Errorf("the order of the refusals: %v", codes)
	}
}

func TestFusionOrderPutsTheQualifiedFirst(t *testing.T) {
	// The qualified one is kept, whoever it is.
	qualified := FusionOrderPerson{ID: 9, Trust: fusionTextPtr("haute")} //nolint:misspell // stored trust level
	toQualify := FusionOrderPerson{ID: 2}
	keep, absorb := FusionOrder(toQualify, qualified)
	if keep.ID != 9 || absorb.ID != 2 {
		t.Errorf("the qualified kept: %d %d", keep.ID, absorb.ID)
	}
	keep, absorb = FusionOrder(qualified, toQualify)
	if keep.ID != 9 || absorb.ID != 2 {
		t.Errorf("the qualified kept, given second: %d %d", keep.ID, absorb.ID)
	}
	// Without qualification, the older (lower id) is kept, and ties keep the given order.
	keep, absorb = FusionOrder(FusionOrderPerson{ID: 5}, FusionOrderPerson{ID: 3})
	if keep.ID != 3 || absorb.ID != 5 {
		t.Errorf("the older kept: %d %d", keep.ID, absorb.ID)
	}
	keep, absorb = FusionOrder(FusionOrderPerson{ID: 3, Trust: fusionTextPtr("a_qualifier")}, FusionOrderPerson{ID: 5}) //nolint:misspell // stored trust level
	if keep.ID != 3 || absorb.ID != 5 {
		t.Errorf("an a_qualifier trust is no qualification: %d %d", keep.ID, absorb.ID)
	}
	keep, absorb = FusionOrder(FusionOrderPerson{ID: 4}, FusionOrderPerson{ID: 4})
	if keep.ID != 4 || absorb.ID != 4 {
		t.Errorf("a tie keeps the given order: %d %d", keep.ID, absorb.ID)
	}
}

// fusionPlanRow builds one row of the planner input.
func fusionPlanRow(id int64, fields ...func(*FusionRow)) FusionRow {
	row := FusionRow{ID: id}
	for _, field := range fields {
		field(&row)
	}
	return row
}

func TestPlanFusionVersionedTablesReportHistoryAndCloseDuplicates(t *testing.T) {
	tr := fusionTestTranslator(t)
	closed := "2026-01-01T00:00:00Z"
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1, Slug: "kept", Name: "Kept Person"},
		Absorbe: FusionMergePerson{ID: 2, Slug: "gone", Name: "Gone Person"},
		Rows: map[string]FusionTableRows{
			"identite": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) { r.Type = fusionTextPtr("mail"); r.Value = fusionTextPtr("shared@example.test") }),
				},
				Absorbe: []FusionRow{
					fusionPlanRow(21, func(r *FusionRow) { r.Type = fusionTextPtr("mail"); r.Value = fusionTextPtr("SHARED@EXAMPLE.TEST") }),
					fusionPlanRow(22, func(r *FusionRow) { r.Type = fusionTextPtr("mail"); r.Value = fusionTextPtr("other@example.test") }),
					fusionPlanRow(23, func(r *FusionRow) {
						r.Type = fusionTextPtr("mail")
						r.Value = fusionTextPtr("history@example.test")
						r.ValidUntil = &closed
					}),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 3 {
		t.Fatalf("three actions: %v", plan.Actions)
	}
	// The same identifier in another case closes (the key lowercases and trims the value, the
	// reason keeps the row as written).
	if plan.Actions[0].ID != 21 || plan.Actions[0].Action != "fermer" ||
		plan.Actions[0].Reason == nil || !strings.Contains(*plan.Actions[0].Reason, "mail SHARED@EXAMPLE.TEST") {
		t.Errorf("the duplicate identifier: %+v", plan.Actions[0])
	}
	// The new identifier is reported.
	if plan.Actions[1].ID != 22 || plan.Actions[1].Action != "reporter" || plan.Actions[1].Reason != nil {
		t.Errorf("the new identifier: %+v", plan.Actions[1])
	}
	// The history is reported with the marker reason.
	if plan.Actions[2].ID != 23 || plan.Actions[2].Action != "reporter" ||
		plan.Actions[2].Reason == nil || *plan.Actions[2].Reason != "historique" {
		t.Errorf("the history: %+v", plan.Actions[2])
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].ID != 21 {
		t.Errorf("the conflict is the closing: %v", plan.Conflicts)
	}
	// The counts name the table and column, one number per action.
	counts, ok := plan.Counts.Get("identite.personne_id")
	if !ok || counts.Kind != ValueObject {
		t.Fatalf("the counts name the table and column: %v", plan.Counts.Keys())
	}
	if closed, ok := counts.Object.Get("fermer"); !ok || closed.Int != 1 {
		t.Errorf("one closing counted: %v", closed)
	}
	if reported, ok := counts.Object.Get("reporter"); !ok || reported.Int != 2 {
		t.Errorf("two reports counted: %v", reported)
	}
}

func TestPlanFusionFactsKeepTheKeptValuesInTheReason(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1, Slug: "kept", Name: "Kept"},
		Absorbe: FusionMergePerson{ID: 2, Slug: "gone", Name: "Gone"},
		Rows: map[string]FusionTableRows{
			"fait_personne": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) { r.Attribute = fusionTextPtr("fonction"); r.Value = fusionTextPtr("lead") }),
				},
				Absorbe: []FusionRow{
					fusionPlanRow(21, func(r *FusionRow) { r.Attribute = fusionTextPtr("fonction"); r.Value = fusionTextPtr("manager") }),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 1 || plan.Actions[0].Action != "fermer" {
		t.Fatalf("one closing: %v", plan.Actions)
	}
	reason := *plan.Actions[0].Reason
	if !strings.Contains(reason, `fonction: "manager"`) || !strings.Contains(reason, `keeps "lead"`) {
		t.Errorf("the reason names both values: %q", reason)
	}
}

func TestPlanFusionConfianceKeepsOneCurrentTrust(t *testing.T) {
	tr := fusionTestTranslator(t)
	plan := func(kept, absorbed []FusionRow) []FusionAction {
		input := FusionPlanInput{
			Garde:   FusionMergePerson{ID: 1},
			Absorbe: FusionMergePerson{ID: 2},
			Rows:    map[string]FusionTableRows{"confiance": {Garde: kept, Absorbe: absorbed}},
		}
		return PlanFusion(input, tr).Actions
	}
	toQualify := fusionTextPtr("a_qualifier") //nolint:misspell // stored trust level
	high := fusionTextPtr("haute")            //nolint:misspell // stored trust level
	level := func(l *string) func(*FusionRow) {
		return func(r *FusionRow) { r.Level = l }
	}
	// The kept one is qualified: the absorbed closes, the kept prevails.
	actions := plan([]FusionRow{fusionPlanRow(11, level(high))}, []FusionRow{fusionPlanRow(21, level(toQualify))})
	if len(actions) != 1 || actions[0].ID != 21 || actions[0].Action != "fermer" {
		t.Errorf("the qualified kept prevails: %v", actions)
	}
	// The kept one is not qualified, the absorbed is: the kept closes, the absorbed is reported.
	actions = plan([]FusionRow{fusionPlanRow(11, level(toQualify))}, []FusionRow{fusionPlanRow(21, level(high))})
	if len(actions) != 2 || actions[0].ID != 11 || actions[0].Action != "fermer" ||
		actions[1].ID != 21 || actions[1].Action != "reporter" {
		t.Errorf("the qualified absorbed replaces: %v", actions)
	}
	// Neither has a current trust row: the history is reported, nothing stands.
	actions = plan(nil, nil)
	if len(actions) != 0 {
		t.Errorf("no trust rows: %v", actions)
	}
	// The absorbed has only history: it is reported, nothing closes.
	actions = plan([]FusionRow{fusionPlanRow(11, level(high))},
		[]FusionRow{fusionPlanRow(21, level(toQualify), func(r *FusionRow) { r.ValidUntil = fusionTextPtr("2026-01-01T00:00:00Z") })})
	if len(actions) != 1 || actions[0].ID != 21 || actions[0].Action != "reporter" ||
		actions[0].Reason == nil || *actions[0].Reason != "historique" {
		t.Errorf("the history alone: %v", actions)
	}
}

func TestPlanFusionRelationsNeverLeaveTheAbsorbedAlone(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1},
		Absorbe: FusionMergePerson{ID: 2},
		Rows: map[string]FusionTableRows{
			"relation": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) {
						r.Type = fusionTextPtr("connait")
						r.FromID = fusionInt64Ptr(1)
						r.ToID = fusionInt64Ptr(3)
					}),
				},
				Absorbe: []FusionRow{
					// A self-relation after the move closes and stays.
					fusionPlanRow(21, func(r *FusionRow) {
						r.Type = fusionTextPtr("connait")
						r.FromID = fusionInt64Ptr(2)
						r.ToID = fusionInt64Ptr(2)
					}),
					// The relation the kept one already holds (2→3 becomes 1→3) closes.
					fusionPlanRow(22, func(r *FusionRow) {
						r.Type = fusionTextPtr("connait")
						r.FromID = fusionInt64Ptr(2)
						r.ToID = fusionInt64Ptr(3)
					}),
					// A new one is reported.
					fusionPlanRow(23, func(r *FusionRow) {
						r.Type = fusionTextPtr("aime")
						r.FromID = fusionInt64Ptr(2)
						r.ToID = fusionInt64Ptr(3)
					}),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 3 {
		t.Fatalf("three actions: %v", plan.Actions)
	}
	if plan.Actions[0].ID != 21 || plan.Actions[0].Action != "fermer" || !plan.Actions[0].Reste ||
		plan.Actions[0].Column != "de_personne_id" {
		t.Errorf("the self-relation: %+v", plan.Actions[0])
	}
	if plan.Actions[1].ID != 22 || plan.Actions[1].Action != "fermer" || plan.Actions[1].Reste {
		t.Errorf("the existing relation: %+v", plan.Actions[1])
	}
	if plan.Actions[2].ID != 23 || plan.Actions[2].Action != "reporter" {
		t.Errorf("the new relation: %+v", plan.Actions[2])
	}
}

func TestPlanFusionUniqueTablesLeaveTheExactDuplicate(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1},
		Absorbe: FusionMergePerson{ID: 2},
		Rows: map[string]FusionTableRows{
			"personne_alias": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) { r.Normalized = fusionTextPtr("kept alias") }),
				},
				Absorbe: []FusionRow{
					fusionPlanRow(21, func(r *FusionRow) { r.Normalized = fusionTextPtr("kept alias") }),
					fusionPlanRow(22, func(r *FusionRow) { r.Normalized = fusionTextPtr("new alias") }),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 2 {
		t.Fatalf("two actions: %v", plan.Actions)
	}
	if plan.Actions[0].ID != 21 || plan.Actions[0].Action != "ignorer" {
		t.Errorf("the exact duplicate stays: %+v", plan.Actions[0])
	}
	if plan.Actions[1].ID != 22 || plan.Actions[1].Action != "reporter" {
		t.Errorf("the new alias is reported: %+v", plan.Actions[1])
	}
}

func TestPlanFusionModeRulesIgnoreTheSameScope(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1},
		Absorbe: FusionMergePerson{ID: 2},
		Rows: map[string]FusionTableRows{
			"regle_mode": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) {
						r.Send = fusionTextPtr("auto")
						r.Mark = fusionTextPtr("marquee")
						r.DefaultSystem = fusionInt64Ptr(0)
					}),
				},
				Absorbe: []FusionRow{
					fusionPlanRow(21, func(r *FusionRow) {
						r.Send = fusionTextPtr("auto")
						r.Mark = fusionTextPtr("marquee")
						r.DefaultSystem = fusionInt64Ptr(0)
					}),
					fusionPlanRow(22, func(r *FusionRow) {
						r.Send = fusionTextPtr("jamais")
						r.Mark = fusionTextPtr("ninja")
						r.DefaultSystem = fusionInt64Ptr(0)
					}),
					fusionPlanRow(23, func(r *FusionRow) {
						r.Send = fusionTextPtr("auto")
						r.Mark = fusionTextPtr("marquee")
						r.DefaultSystem = fusionInt64Ptr(0)
						r.CanalType = fusionTextPtr("notes")
					}),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 3 {
		t.Fatalf("three actions: %v", plan.Actions)
	}
	if plan.Actions[0].ID != 21 || plan.Actions[0].Action != "ignorer" ||
		!strings.Contains(*plan.Actions[0].Reason, "identical") {
		t.Errorf("the identical rule: %+v", plan.Actions[0])
	}
	if plan.Actions[1].ID != 22 || plan.Actions[1].Action != "ignorer" ||
		!strings.Contains(*plan.Actions[1].Reason, "different rule") {
		t.Errorf("the different rule: %+v", plan.Actions[1])
	}
	if plan.Actions[2].ID != 23 || plan.Actions[2].Action != "reporter" {
		t.Errorf("another scope is reported: %+v", plan.Actions[2])
	}
}

func TestPlanFusionStyleClosesTheCoveredScope(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1},
		Absorbe: FusionMergePerson{ID: 2},
		Rows: map[string]FusionTableRows{
			"style_titulaire": {
				Garde: []FusionRow{
					fusionPlanRow(11, func(r *FusionRow) { r.Status = fusionTextPtr("valide") }), //nolint:misspell // stored status
				},
				Absorbe: []FusionRow{
					fusionPlanRow(21, func(r *FusionRow) { r.Status = fusionTextPtr("valide") }),  //nolint:misspell // stored status
					fusionPlanRow(22, func(r *FusionRow) { r.Status = fusionTextPtr("refuse") }),  //nolint:misspell // stored status
					fusionPlanRow(23, func(r *FusionRow) { r.Status = fusionTextPtr("propose") }), //nolint:misspell // stored status
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	if len(plan.Actions) != 3 {
		t.Fatalf("three actions: %v", plan.Actions)
	}
	if plan.Actions[0].ID != 21 || plan.Actions[0].Action != "fermer" {
		t.Errorf("the covered scope closes: %+v", plan.Actions[0])
	}
	if plan.Actions[1].ID != 22 || plan.Actions[1].Action != "reporter" {
		t.Errorf("a refused style is reported: %+v", plan.Actions[1])
	}
	if plan.Actions[2].ID != 23 || plan.Actions[2].Action != "reporter" {
		t.Errorf("another proposed style is reported: %+v", plan.Actions[2])
	}
}

func TestPlanFusionSimplesAndAliasesAndCategory(t *testing.T) {
	tr := fusionTestTranslator(t)
	category := fusionTextPtr("client") //nolint:misspell // stored category
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1, Slug: "kept", Name: "Kept Person"},
		Absorbe: FusionMergePerson{ID: 2, Slug: "gone", Name: "Gone Person", Category: category},
		Rows: map[string]FusionTableRows{
			"canal_membre": {Absorbe: []FusionRow{fusionPlanRow(31)}},
			"message":      {Absorbe: []FusionRow{fusionPlanRow(32)}},
			"note": {
				Absorbe: []FusionRow{
					fusionPlanRow(41, func(r *FusionRow) { r.Text = fusionTextPtr("  a note  ") }),
				},
			},
		},
	}
	plan := PlanFusion(input, tr)
	// The note is planned before the simples, which report by id.
	if len(plan.Actions) != 3 {
		t.Fatalf("three actions: %v", plan.Actions)
	}
	if plan.Actions[0].Table != "note" || plan.Actions[0].Column != "objet_id" || plan.Actions[0].ID != 41 {
		t.Errorf("the note: %+v", plan.Actions[0])
	}
	if plan.Actions[1].Table != "canal_membre" || plan.Actions[1].Column != "personne_id" || plan.Actions[1].ID != 31 {
		t.Errorf("the canal member: %+v", plan.Actions[1])
	}
	if plan.Actions[2].Table != "message" || plan.Actions[2].Column != "auteur_personne_id" || plan.Actions[2].ID != 32 {
		t.Errorf("the message: %+v", plan.Actions[2])
	}
	// The absorbed name and slug become aliases of the kept one.
	if len(plan.AliasToAdd) != 2 {
		t.Fatalf("two aliases: %v", plan.AliasToAdd)
	}
	if plan.AliasToAdd[0].Alias != "Gone Person" || plan.AliasToAdd[0].Normalized != "gone person" ||
		plan.AliasToAdd[0].Origin != "import" {
		t.Errorf("the name alias: %+v", plan.AliasToAdd[0])
	}
	if plan.AliasToAdd[1].Alias != "gone" || plan.AliasToAdd[1].Normalized != "gone" {
		t.Errorf("the slug alias: %+v", plan.AliasToAdd[1])
	}
	// The category is taken over when the kept one has none.
	if plan.Category == nil || *plan.Category != "client" {
		t.Errorf("the category: %v", plan.Category)
	}
}

func TestPlanFusionKeepsTheCategoryAlreadyHeld(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1, Category: fusionTextPtr("pro")},
		Absorbe: FusionMergePerson{ID: 2, Category: fusionTextPtr("client")},
	}
	if plan := PlanFusion(input, tr); plan.Category != nil {
		t.Errorf("the kept category stands: %v", plan.Category)
	}
}

func TestPlanFusionAliasAlreadyCarriedIsNotAdded(t *testing.T) {
	tr := fusionTestTranslator(t)
	input := FusionPlanInput{
		Garde:   FusionMergePerson{ID: 1, Slug: "kept", Name: "Kept Person"},
		Absorbe: FusionMergePerson{ID: 2, Slug: "gone", Name: "Gone Person"},
		Rows: map[string]FusionTableRows{
			"personne_alias": {
				Garde: []FusionRow{
					fusionPlanRow(51, func(r *FusionRow) { r.Normalized = fusionTextPtr("gone person") }),
					fusionPlanRow(52, func(r *FusionRow) { r.Normalized = fusionTextPtr("gone") }),
				},
			},
		},
	}
	// The absorbed name and slug already exist as aliases: neither is added again.
	if plan := PlanFusion(input, tr); len(plan.AliasToAdd) != 0 {
		t.Fatalf("no alias to add: %v", plan.AliasToAdd)
	}
}

func TestFusionRegroupKeepsTheStoredShape(t *testing.T) {
	history := "historique"
	reason := "merge"
	actions := []FusionAction{
		{Table: "identite", Column: "personne_id", ID: 21, Action: "reporter"},
		{Table: "identite", Column: "personne_id", ID: 22, Action: "reporter", Reason: &history},
		{Table: "identite", Column: "personne_id", ID: 23, Action: "fermer", Reason: &reason},
		{Table: "note", Column: "objet_id", ID: 41, Action: "reporter"},
	}
	grouped := FusionRegroup(actions)
	keys := grouped.Keys()
	if len(keys) != 2 || keys[0] != "identite.personne_id" || keys[1] != "note.objet_id" {
		t.Fatalf("the outer keys: %v", keys)
	}
	identite, _ := grouped.Get("identite.personne_id")
	inner := identite.Object
	innerKeys := inner.Keys()
	if len(innerKeys) != 2 || innerKeys[0] != "reporter" || innerKeys[1] != "fermer" {
		t.Fatalf("the action keys: %v", innerKeys)
	}
	reporters, _ := inner.Get("reporter")
	if len(reporters.List) != 2 || reporters.List[0].Int != 21 || reporters.List[1].Int != 22 {
		t.Errorf("the reported ids keep their bare form: %v", reporters.List)
	}
	fermers, _ := inner.Get("fermer")
	entry := fermers.List[0].Object
	id, _ := entry.Get("id")
	why, _ := entry.Get("raison")
	if id.Int != 23 || why.Text != "merge" {
		t.Errorf("the closing keeps its reason: %v %v", id, why)
	}
}
