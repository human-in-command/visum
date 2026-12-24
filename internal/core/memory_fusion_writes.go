// The pure rules of the person merge (ported from `assistant/noyau/fusion.py`): the refusals of
// `verifier_fusion`, the merge plan of `planifier_fusion` — what happens to every row touching the
// absorbed person (reported to the kept one, closed, or left on the archived person), its
// regrouped stored form (`regrouper`), and the keep/absorb order of the duplicate gesture
// (`ordre_fusion`). Nothing is written here: the plan is a list, the store applies it.
//
//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"sort"
)

// FusionCheckPerson is one person as the merge check sees it: a `personne` row, as the reference
// reads it.
type FusionCheckPerson struct {
	ID         int64
	Slug       string
	Nature     string
	IsOwner    bool
	MergedInto *int64 // fusionnee_dans_id
	Archived   bool   // archive_le stands
	Seal       TargetSeal
}

// FusionCheck is `verifier_fusion`: the refusals that stand against the merge, empty when it is
// allowed. The same person refuses alone; the owner, an already merged person, an archived kept
// person and two different natures each add one refusal, as in the reference.
func FusionCheck(garde, absorbe FusionCheckPerson, forceNature bool, tr *Translator) []Refusal {
	if garde.ID == absorbe.ID {
		return []Refusal{{
			Code:   "meme_personne", //nolint:misspell // internal code, translated at the boundary
			Reason: tr.T("msg.fusion.same_person", IntParam("id", garde.ID)),
		}}
	}
	refusals := []Refusal{}
	if garde.IsOwner || absorbe.IsOwner {
		ownerID := absorbe.ID
		if garde.IsOwner {
			ownerID = garde.ID
		}
		refusals = append(refusals, Refusal{
			Code:   "titulaire", //nolint:misspell // internal code, translated at the boundary
			Reason: tr.T("msg.fusion.owner_not_mergeable", IntParam("id", ownerID)),
		})
	}
	for _, role := range []struct {
		key    string
		person FusionCheckPerson
	}{
		{"msg.fusion.role_kept", garde},       //nolint:misspell // internal message key
		{"msg.fusion.role_absorbed", absorbe}, //nolint:misspell // internal message key
	} {
		if role.person.MergedInto != nil {
			refusals = append(refusals, Refusal{
				Code: "deja_fusionnee", //nolint:misspell // internal code, translated at the boundary
				Reason: tr.T("msg.fusion.already_merged", //nolint:misspell // internal message key
					StringParam("role", tr.T(role.key)), IntParam("id", role.person.ID),
					StringParam("slug", role.person.Slug), IntParam("dans", *role.person.MergedInto)),
			})
		}
	}
	// only the owner's approval lifts or lightens a seal, and the absorbed person takes the kept one's
	if absorbe.Seal > garde.Seal {
		refusal := sealedPersonRefusal(tr)
		refusal.Reason = tr.T("msg.fusion.seal_would_lift", IntParam("garde", garde.ID), IntParam("absorbe", absorbe.ID))
		refusals = append(refusals, refusal)
	}
	if garde.Archived && garde.MergedInto == nil {
		refusals = append(refusals, Refusal{
			Code:   "garde_archivee",                                                                            //nolint:misspell // internal code, translated at the boundary
			Reason: tr.T("msg.fusion.kept_archived", IntParam("id", garde.ID), StringParam("slug", garde.Slug)), //nolint:misspell // internal message key
		})
	}
	if garde.Nature != absorbe.Nature && !forceNature {
		refusals = append(refusals, Refusal{
			Code: "nature_differente", //nolint:misspell // internal code, translated at the boundary
			Reason: tr.T("msg.fusion.different_natures", //nolint:misspell // internal message key
				StringParam("garde", garde.Nature), StringParam("absorbe", absorbe.Nature)),
		})
	}
	return refusals
}

// FusionOrderPerson is one side of the duplicate gesture: the person and its current trust level.
type FusionOrderPerson struct {
	ID    int64
	Trust *string // the current confiance level, nil when the person has none
}

// FusionOrder is `ordre_fusion`: (kept, absorbed) to unite two people — the qualified one first,
// then the older one (the lower id), ties keeping the given order.
func FusionOrder(a, b FusionOrderPerson) (FusionOrderPerson, FusionOrderPerson) {
	qualified := func(p FusionOrderPerson) bool {
		trust := "a_qualifier" //nolint:misspell // stored trust level, shared with Python
		if p.Trust != nil {
			trust = *p.Trust
		}
		return trust != "a_qualifier"
	}
	rank := func(p FusionOrderPerson) struct {
		unqualified bool
		id          int64
	} {
		return struct {
			unqualified bool
			id          int64
		}{!qualified(p), p.ID}
	}
	ka, kb := rank(a), rank(b)
	if (!ka.unqualified && kb.unqualified) ||
		(ka.unqualified == kb.unqualified && ka.id <= kb.id) {
		return a, b
	}
	return b, a
}

// FusionRow is one table row as the merge planner sees it. Every column a planner rule reads has a
// field; a table that does not need a column leaves it nil. Only the store fills it, from the row
// it read.
type FusionRow struct {
	ID            int64
	ValidUntil    *string // valide_au; nil is the current version
	Type          *string // identite, relation, lien
	Value         *string // identite, fait_personne, lien
	Attribute     *string // fait_personne
	Level         *string // confiance, follow_rule
	Axis          *string // follow_rule
	Conditions    *string // follow_rule: what it is about beside the person
	FromID        *int64  // relation (de_personne_id)
	ToID          *int64  // relation (vers_personne_id)
	GroupID       *int64  // groupe_membre, regle_mode, style_titulaire
	SubjectID     *int64  // personne_sujet, regle_mode, style_titulaire
	CaseID        *int64  // dossier_personne
	EventID       *int64  // evenement_participant
	LogID         *int64  // journal_personne
	RuleID        *int64  // rule_target
	MandateID     *int64  // regle_mode
	CanalID       *int64  // regle_mode, style_titulaire
	CanalType     *string // regle_mode, style_titulaire
	Status        *string // style_titulaire
	Send          *string // regle_mode (envoi)
	Mark          *string // regle_mode (marque)
	MarkText      *string // regle_mode (texte_marque)
	DefaultSystem *int64  // regle_mode (defaut_systeme)
	Text          *string // note
	System        *string // lien
	Normalized    *string // personne_alias
}

// FusionTableRows are the rows of one table for the two people of a merge.
type FusionTableRows struct {
	Garde   []FusionRow
	Absorbe []FusionRow
}

// FusionMergePerson is one person of a merge: what the plan reads beyond the check.
type FusionMergePerson struct {
	ID       int64
	Slug     string
	Name     string // nom
	Category *string
}

// FusionPlanInput carries the two people and every row touching them, per table; a table absent
// from Rows carries no row.
type FusionPlanInput struct {
	Garde   FusionMergePerson
	Absorbe FusionMergePerson
	Rows    map[string]FusionTableRows
}

// FusionAction is one planned move of one row: reporter (the column moves to the kept person),
// fermer (the current version is closed and then reported, unless Reste), or ignorer (the row
// stays on the archived person).
type FusionAction struct {
	Table  string
	Column string
	ID     int64
	Action string
	Reason *string
	Reste  bool // the closed version stays on the absorbed person (self-relation)
}

// FusionNewAlias is one alias the absorbed person's name or slug becomes on the kept one.
type FusionNewAlias struct {
	Alias      string
	Normalized string
	Origin     string // import
}

// FusionPlan is the plan of `planifier_fusion`: the actions in their order, the aliases to add,
// the category the kept person takes over, the counts per table.column and action, and the
// conflicts (every action but reporter).
type FusionPlan struct {
	GardeID    int64
	AbsorbeID  int64
	Actions    []FusionAction
	AliasToAdd []FusionNewAlias
	Category   *string
	Counts     OrderedObject
	Conflicts  []FusionAction
}

// fusionHistoryReason is the marker reason of a postponed historic row: not a message, the shape
// `regrouper` reads to keep the bare id.
const fusionHistoryReason = "historique" //nolint:misspell // internal marker reason, shared with Python

// fusionCurrent is `_en_cours`: a row whose version stands (valide_au NULL).
func fusionCurrent(r FusionRow) bool { return r.ValidUntil == nil }

// fusionSortedByID orders rows by id, as every planner rule does.
func fusionSortedByID(rows []FusionRow) []FusionRow {
	out := append([]FusionRow{}, rows...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// fusionText reads a nullable text column of a row.
func fusionText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// fusionID reads a nullable integer column of a row.
func fusionID(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

// fusionSameText compares two nullable text columns the way Python compares `.get()` values.
func fusionSameText(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// fusionSameNumber compares two nullable integer columns the way Python compares `.get()` values.
func fusionSameNumber(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// FusionRegroup is `regrouper`: the stored form of the plan — {table.column: {action: [ids or
// {id, raison}]}} — the shape `fusion_personne.deplacements` keeps. A postponed historic row keeps
// its bare id; every other action keeps its reason.
func FusionRegroup(actions []FusionAction) OrderedObject {
	out := NewOrderedObject()
	for _, x := range actions {
		target := x.Table + "." + x.Column
		inner := OrderedObject{}
		if current, ok := out.Get(target); ok && current.Kind == ValueObject {
			inner = current.Object
		}
		items := []Value{}
		if seen, ok := inner.Get(x.Action); ok && seen.Kind == ValueList {
			items = seen.List
		}
		var item Value
		if x.Action == "reporter" && (x.Reason == nil || *x.Reason == fusionHistoryReason) {
			item = IntValue(x.ID)
		} else {
			raison := NullValue()
			if x.Reason != nil {
				raison = StringValue(*x.Reason)
			}
			item = ObjectValue(NewOrderedObject(
				Field{Key: "id", Value: IntValue(x.ID)},
				Field{Key: "raison", Value: raison}, //nolint:misspell // internal key, translated at the boundary
			))
		}
		items = append(items, item)
		inner.Set(x.Action, ListValue(items))
		out.Set(target, ObjectValue(inner))
	}
	return out
}
