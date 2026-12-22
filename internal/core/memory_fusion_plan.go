// The merge plan (ported from `planifier_fusion` and its planner rules of
// `assistant/noyau/fusion.py`): what happens to every row touching the absorbed
// person, in the order the reference plans them. The types and the check live in
// memory_fusion_writes.go; the store applies the plan inside one transaction.
//
//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"strings"
)

// PlanFusion is `planifier_fusion`: what happens to every row touching the absorbed person. The
// order of the actions is the order the reference plans them, and the store applies them in that
// order (closings first, then reports).
func PlanFusion(input FusionPlanInput, tr *Translator) FusionPlan {
	rows := func(table string) ([]FusionRow, []FusionRow) {
		t := input.Rows[table]
		return t.Garde, t.Absorbe
	}
	actions := fusionPlanTables(rows, input, tr)
	actions = append(actions, fusionPlanUniqueTables(rows, input, tr)...)
	actions = append(actions, fusionPlanIdTables(rows)...)
	counts, conflicts := fusionPlanCounts(actions)
	return FusionPlan{
		GardeID: input.Garde.ID, AbsorbeID: input.Absorbe.ID,
		Actions:    actions,
		AliasToAdd: fusionPlanAliases(rows, input),
		Category:   fusionTakeoverCategory(input),
		Counts:     counts,
		Conflicts:  conflicts,
	}
}

// fusionPlanTables plans the versioned tables and the kept-wins ones, in the order the reference
// plans them: identities, facts, trust, relations, group memberships, topics, rules to follow, the
// owner's style and notes.
func fusionPlanTables(rows func(string) ([]FusionRow, []FusionRow), input FusionPlanInput, tr *Translator) []FusionAction {
	actions := []FusionAction{}
	g, a := rows("identite")
	actions = append(actions, fusionPlanVersioned("identite", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) [2]string {
			return [2]string{fusionText(r.Type), strings.ToLower(strings.TrimSpace(fusionText(r.Value)))}
		},
		func(r FusionRow) string { return fusionText(r.Type) + " " + fusionText(r.Value) }, tr)...)

	g, a = rows("fait_personne")
	actions = append(actions, fusionPlanFacts(g, a, tr)...)

	g, a = rows("confiance")
	actions = append(actions, fusionPlanConfiance(g, a, tr)...)

	g, a = rows("relation")
	actions = append(actions, fusionPlanRelation(input.Garde.ID, input.Absorbe.ID, g, a, tr)...)

	g, a = rows("groupe_membre")
	actions = append(actions, fusionPlanVersioned("groupe_membre", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.GroupID) }, nil, tr)...)

	g, a = rows("personne_sujet")
	actions = append(actions, fusionPlanVersioned("personne_sujet", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.SubjectID) }, nil, tr)...)

	g, a = rows("follow_rule")
	actions = append(actions, fusionPlanVersioned("follow_rule", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) [3]string {
			return [3]string{fusionText(r.Axis), fusionText(r.Level), fusionText(r.Conditions)}
		}, nil, tr)...)

	g, a = rows("style_titulaire")
	actions = append(actions, fusionPlanStyle(g, a, tr)...)

	g, a = rows("note")
	actions = append(actions, fusionPlanVersioned("note", "objet_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) string { return strings.TrimSpace(fusionText(r.Text)) }, nil, tr)...)
	return actions
}

// fusionPlanFacts plans the person facts: the kept's current value of an attribute wins, every
// other fact is reported with the kept value in its reason.
func fusionPlanFacts(kept, absorbed []FusionRow, tr *Translator) []FusionAction {
	gardeByAttribute := map[string]*string{}
	for i := range kept {
		if fusionCurrent(kept[i]) && kept[i].Attribute != nil {
			value := fusionText(kept[i].Value)
			gardeByAttribute[*kept[i].Attribute] = &value
		}
	}
	return fusionPlanVersioned("fait_personne", "personne_id", kept, absorbed, //nolint:misspell // table name, shared with Python
		func(r FusionRow) string { return fusionText(r.Attribute) },
		func(r FusionRow) string {
			carried := ""
			if value, ok := gardeByAttribute[fusionText(r.Attribute)]; ok && value != nil {
				carried = *value
			}
			return tr.T("msg.fusion.fact_kept", StringParam("attribut", fusionText(r.Attribute)), //nolint:misspell // internal message key
				StringParam("valeur", fusionText(r.Value)), StringParam("garde", carried))
		}, tr)
}

// fusionPlanUniqueTables plans the tables where one row wins: the exact duplicate is left alone,
// the rest is reported. Rule modes take the kept one's place when the absorbed holds the mode.
func fusionPlanUniqueTables(rows func(string) ([]FusionRow, []FusionRow), input FusionPlanInput, tr *Translator) []FusionAction {
	actions := []FusionAction{}
	g, a := rows("rule_target")
	actions = append(actions, fusionPlanUnique("rule_target", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.RuleID) },
		tr.T("msg.fusion.rule_attached"))...) //nolint:misspell // internal message key

	g, a = rows("regle_mode")
	actions = append(actions, fusionPlanRegleMode(g, a, tr)...)

	g, a = rows("personne_alias")
	actions = append(actions, fusionPlanUnique("personne_alias", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) string { return fusionText(r.Normalized) },
		tr.T("msg.fusion.alias_exists"))...) //nolint:misspell // internal message key

	g, a = rows("dossier_personne")
	actions = append(actions, fusionPlanUnique("dossier_personne", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.CaseID) },
		tr.T("msg.fusion.case_linked"))...) //nolint:misspell // internal message key

	g, a = rows("journal_personne")
	actions = append(actions, fusionPlanUnique("journal_personne", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.LogID) },
		tr.T("msg.fusion.log_linked"))...) //nolint:misspell // internal message key

	g, a = rows("evenement_participant")
	actions = append(actions, fusionPlanUnique("evenement_participant", "personne_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) int64 { return fusionID(r.EventID) },
		tr.T("msg.fusion.event_attending"))...) //nolint:misspell // internal message key

	g, a = rows("lien")
	actions = append(actions, fusionPlanUnique("lien", "objet_id", g, a, //nolint:misspell // table name, shared with Python
		func(r FusionRow) [3]string {
			return [3]string{fusionText(r.System), fusionText(r.Type), fusionText(r.Value)}
		},
		tr.T("msg.fusion.link_exists"))...) //nolint:misspell // internal message key
	return actions
}

// fusionPlanIdTables reports every absorbed row of the tables where only the ids count, in id order.
func fusionPlanIdTables(rows func(string) ([]FusionRow, []FusionRow)) []FusionAction {
	actions := []FusionAction{}
	for _, pair := range []struct{ table, column string }{
		{"canal_membre", "personne_id"}, {"message", "auteur_personne_id"},
		{"message_destinataire", "personne_id"}, {"evenement", "organisateur_id"},
		{"journal", "personne_id"}, {"message_reaction", "personne_id"},
		{"qualification_differee", "personne_id"}, {"follow_condition", "personne_id"},
	} {
		_, absorbed := rows(pair.table)
		for _, r := range fusionSortedByID(absorbed) {
			actions = append(actions, FusionAction{Table: pair.table, Column: pair.column, ID: r.ID, Action: "reporter"})
		}
	}

	return actions
}

// fusionPlanAliases gives the absorbed name and slug to the kept one as aliases (origin import),
// unless one of the two already carries that normalized value.
func fusionPlanAliases(rows func(string) ([]FusionRow, []FusionRow), input FusionPlanInput) []FusionNewAlias {
	g, a := rows("personne_alias")
	held := map[string]bool{}
	for _, r := range append(append([]FusionRow{}, g...), a...) {
		if r.Normalized != nil {
			held[*r.Normalized] = true
		}
	}
	held[NormalizeName(input.Garde.Name)] = true
	alias := []FusionNewAlias{}
	for _, text := range [2]string{input.Absorbe.Name, input.Absorbe.Slug} {
		normalized := NormalizeName(text)
		if normalized != "" && !held[normalized] {
			held[normalized] = true
			alias = append(alias, FusionNewAlias{Alias: text, Normalized: normalized, Origin: "import"}) //nolint:misspell // stored origin, shared with Python
		}
	}
	return alias
}

// fusionTakeoverCategory is the category the absorbed brings when the kept one holds none.
func fusionTakeoverCategory(input FusionPlanInput) *string {
	keptHasCategory := input.Garde.Category != nil && *input.Garde.Category != ""
	absorbedHasCategory := input.Absorbe.Category != nil && *input.Absorbe.Category != ""
	if !keptHasCategory && absorbedHasCategory {
		return input.Absorbe.Category
	}
	return nil
}

// fusionPlanCounts counts the actions per table and column, and keeps the conflicts: every action
// that is not a report.
func fusionPlanCounts(actions []FusionAction) (OrderedObject, []FusionAction) {
	counts := NewOrderedObject()
	conflicts := []FusionAction{}
	for _, x := range actions {
		target := x.Table + "." + x.Column
		inner := OrderedObject{}
		if current, ok := counts.Get(target); ok && current.Kind == ValueObject {
			inner = current.Object
		}
		number := int64(0)
		if seen, ok := inner.Get(x.Action); ok && seen.Kind == ValueInt {
			number = seen.Int
		}
		inner.Set(x.Action, IntValue(number+1))
		counts.Set(target, ObjectValue(inner))
		if x.Action != "reporter" {
			conflicts = append(conflicts, x)
		}
	}
	return counts, conflicts
}

// fusionPlanVersioned is `_planifier_versionnee`: the history of the absorbed is reported; a
// current version whose key the kept one already holds is closed (reason « merge », or the label
// of the table), else reported.
func fusionPlanVersioned[K comparable](table, column string, kept, absorbed []FusionRow,
	key func(FusionRow) K, label func(FusionRow) string, tr *Translator) []FusionAction {
	held := map[K]bool{}
	for _, r := range kept {
		if fusionCurrent(r) {
			held[key(r)] = true
		}
	}
	actions := []FusionAction{}
	for _, r := range fusionSortedByID(absorbed) {
		if !fusionCurrent(r) {
			reason := fusionHistoryReason
			actions = append(actions, FusionAction{Table: table, Column: column, ID: r.ID,
				Action: "reporter", Reason: &reason})
			continue
		}
		k := key(r)
		if held[k] {
			reason := tr.T("msg.fusion.closed") //nolint:misspell // internal message key
			if label != nil {
				reason = tr.T("msg.fusion.closed_detail", StringParam("detail", label(r))) //nolint:misspell // internal message key
			}
			actions = append(actions, FusionAction{Table: table, Column: column, ID: r.ID,
				Action: "fermer", Reason: &reason})
		} else {
			held[k] = true
			actions = append(actions, FusionAction{Table: table, Column: column, ID: r.ID, Action: "reporter"})
		}
	}
	return actions
}

// fusionPlanConfiance is `_planifier_confiance`: one current trust stands — the kept one when it
// is qualified, else the absorbed one when it is; both when neither qualifies.
func fusionPlanConfiance(kept, absorbed []FusionRow, tr *Translator) []FusionAction {
	var keptRow, absorbedRow *FusionRow
	for i := range kept {
		if fusionCurrent(kept[i]) {
			keptRow = &kept[i]
			break
		}
	}
	for i := range absorbed {
		if fusionCurrent(absorbed[i]) {
			absorbedRow = &absorbed[i]
			break
		}
	}
	actions := []FusionAction{}
	for _, r := range fusionSortedByID(absorbed) {
		if !fusionCurrent(r) {
			reason := fusionHistoryReason
			actions = append(actions, FusionAction{Table: "confiance", Column: "personne_id", ID: r.ID,
				Action: "reporter", Reason: &reason})
		}
	}
	if absorbedRow == nil {
		return actions
	}
	switch {
	case keptRow == nil:
		actions = append(actions, FusionAction{Table: "confiance", Column: "personne_id",
			ID: absorbedRow.ID, Action: "reporter"})
	case fusionText(keptRow.Level) == "a_qualifier" && fusionText(absorbedRow.Level) != "a_qualifier": //nolint:misspell // stored trust level, shared with Python
		reason := tr.T("msg.fusion.trust_replaced", StringParam("niveau", fusionText(keptRow.Level))) //nolint:misspell // internal message key
		actions = append(actions, FusionAction{Table: "confiance", Column: "personne_id",
			ID: keptRow.ID, Action: "fermer", Reason: &reason})
		qualified := tr.T("msg.fusion.trust_qualified") //nolint:misspell // internal message key
		actions = append(actions, FusionAction{Table: "confiance", Column: "personne_id",
			ID: absorbedRow.ID, Action: "reporter", Reason: &qualified})
	default:
		reason := tr.T("msg.fusion.trust_kept_prevails", StringParam("niveau", fusionText(keptRow.Level))) //nolint:misspell // internal message key
		actions = append(actions, FusionAction{Table: "confiance", Column: "personne_id",
			ID: absorbedRow.ID, Action: "fermer", Reason: &reason})
	}
	return actions
}

// fusionPlanRelation is `_planifier_relation`: a relation on the absorbed person points again at
// the kept one; a self-relation after the move is closed and stays (Reste), a relation the kept
// one already holds is closed.
func fusionPlanRelation(keptID, absorbedID int64, kept, absorbed []FusionRow, tr *Translator) []FusionAction {
	type relationKey struct {
		Kind string
		From int64
		To   int64
	}
	held := map[relationKey]bool{}
	for _, r := range kept {
		if fusionCurrent(r) {
			held[relationKey{fusionText(r.Type), fusionID(r.FromID), fusionID(r.ToID)}] = true
		}
	}
	after := func(r FusionRow) (int64, int64) {
		from, to := fusionID(r.FromID), fusionID(r.ToID)
		if from == absorbedID {
			from = keptID
		}
		if to == absorbedID {
			to = keptID
		}
		return from, to
	}
	selfRelation := tr.T("msg.fusion.self_relation")     //nolint:misspell // internal message key
	relationExists := tr.T("msg.fusion.relation_exists") //nolint:misspell // internal message key
	actions := []FusionAction{}
	for _, r := range fusionSortedByID(absorbed) {
		column := "vers_personne_id"
		if fusionID(r.FromID) == absorbedID {
			column = "de_personne_id"
		}
		from, to := after(r)
		switch {
		case from == to:
			action := "fermer"
			if !fusionCurrent(r) {
				action = "ignorer"
			}
			actions = append(actions, FusionAction{Table: "relation", Column: column, ID: r.ID,
				Action: action, Reason: &selfRelation, Reste: true})
		case !fusionCurrent(r):
			reason := fusionHistoryReason
			actions = append(actions, FusionAction{Table: "relation", Column: column, ID: r.ID,
				Action: "reporter", Reason: &reason})
		case held[relationKey{fusionText(r.Type), from, to}]:
			actions = append(actions, FusionAction{Table: "relation", Column: column, ID: r.ID,
				Action: "fermer", Reason: &relationExists})
		default:
			held[relationKey{fusionText(r.Type), from, to}] = true
			actions = append(actions, FusionAction{Table: "relation", Column: column, ID: r.ID,
				Action: "reporter"})
		}
	}
	return actions
}

// fusionPlanStyle is `_planifier_style`: the scope index of style rows — at most one valid and one
// proposed current row per scope; the kept one prevails, `refuse` rows are reported.
func fusionPlanStyle(kept, absorbed []FusionRow, tr *Translator) []FusionAction {
	type styleKey struct {
		GroupID   int64
		CanalType string
		CanalID   int64
		SubjectID int64
		Status    string
	}
	scope := func(r FusionRow) styleKey {
		return styleKey{fusionID(r.GroupID), fusionText(r.CanalType), fusionID(r.CanalID),
			fusionID(r.SubjectID), fusionText(r.Status)}
	}
	held := map[styleKey]bool{}
	for _, r := range kept {
		if fusionCurrent(r) {
			held[scope(r)] = true
		}
	}
	covered := tr.T("msg.fusion.style_scope_covered") //nolint:misspell // internal message key
	actions := []FusionAction{}
	for _, r := range fusionSortedByID(absorbed) {
		if !fusionCurrent(r) {
			reason := fusionHistoryReason
			actions = append(actions, FusionAction{Table: "style_titulaire", Column: "personne_id",
				ID: r.ID, Action: "reporter", Reason: &reason})
			continue
		}
		status := fusionText(r.Status)
		if status != "valide" && status != "propose" { //nolint:misspell // stored status values, shared with Python
			actions = append(actions, FusionAction{Table: "style_titulaire", Column: "personne_id",
				ID: r.ID, Action: "reporter"})
			continue
		}
		k := scope(r)
		if held[k] {
			actions = append(actions, FusionAction{Table: "style_titulaire", Column: "personne_id",
				ID: r.ID, Action: "fermer", Reason: &covered})
		} else {
			held[k] = true
			actions = append(actions, FusionAction{Table: "style_titulaire", Column: "personne_id",
				ID: r.ID, Action: "reporter"})
		}
	}
	return actions
}

// fusionPlanUnique is `_planifier_unique`: a table without a version column but with a uniqueness
// — the exact duplicate stays on the absorbed person (ignored, inert on the archived one).
func fusionPlanUnique[K comparable](table, column string, kept, absorbed []FusionRow,
	key func(FusionRow) K, reason string) []FusionAction {
	held := map[K]bool{}
	for _, r := range kept {
		held[key(r)] = true
	}
	actions := []FusionAction{}
	for _, r := range fusionSortedByID(absorbed) {
		k := key(r)
		if held[k] {
			why := reason
			actions = append(actions, FusionAction{Table: table, Column: column, ID: r.ID,
				Action: "ignorer", Reason: &why})
		} else {
			held[k] = true
			actions = append(actions, FusionAction{Table: table, Column: column, ID: r.ID,
				Action: "reporter"})
		}
	}
	return actions
}

// fusionPlanRegleMode is `_planifier_regle_mode`: a mode rule on the scope the kept one already
// rules is ignored, identical or not (the kept one prevails, the reason says which). No closing is
// possible (no column) nor a deletion (sending and proposals reference it).
func fusionPlanRegleMode(kept, absorbed []FusionRow, tr *Translator) []FusionAction {
	type ruleScope struct {
		MandateID int64
		CanalID   int64
		CanalType string
		GroupID   int64
		SubjectID int64
	}
	scopeOf := func(r FusionRow) ruleScope {
		return ruleScope{fusionID(r.MandateID), fusionID(r.CanalID), fusionText(r.CanalType),
			fusionID(r.GroupID), fusionID(r.SubjectID)}
	}
	byScope := map[ruleScope]*FusionRow{}
	for i := range kept {
		byScope[scopeOf(kept[i])] = &kept[i]
	}
	actions := []FusionAction{}
	for i := range absorbed {
		r := absorbed[i]
		s := scopeOf(r)
		g := byScope[s]
		if g == nil {
			byScope[s] = &absorbed[i]
			actions = append(actions, FusionAction{Table: "regle_mode", Column: "personne_id",
				ID: r.ID, Action: "reporter"})
			continue
		}
		sameBody := fusionSameText(g.Send, r.Send) && fusionSameText(g.Mark, r.Mark) &&
			fusionSameText(g.MarkText, r.MarkText) && fusionSameNumber(g.DefaultSystem, r.DefaultSystem)
		if sameBody {
			reason := tr.T("msg.fusion.rule_identical", IntParam("id", g.ID)) //nolint:misspell // internal message key
			actions = append(actions, FusionAction{Table: "regle_mode", Column: "personne_id",
				ID: r.ID, Action: "ignorer", Reason: &reason})
		} else {
			reason := tr.T("msg.fusion.rule_different", IntParam("id", g.ID), //nolint:misspell // internal message key
				StringParam("envoi_g", fusionText(g.Send)), StringParam("marque_g", fusionText(g.Mark)),
				StringParam("envoi_a", fusionText(r.Send)), StringParam("marque_a", fusionText(r.Mark)))
			actions = append(actions, FusionAction{Table: "regle_mode", Column: "personne_id",
				ID: r.ID, Action: "ignorer", Reason: &reason})
		}
	}
	return actions
}
