// Pure rules of the person merge. Nothing is written here: the plan is a list, the store applies it.
//
//nolint:misspell // the stored vocabulary shared with Python is French, byte for byte
package core

import (
	"sort"
)

type FusionCheckPerson struct {
	ID         int64
	Slug       string
	Nature     string
	IsOwner    bool
	MergedInto *int64
	Archived   bool
	Seal       TargetSeal
}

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

type FusionOrderPerson struct {
	ID    int64
	Trust *string // the current confiance level, nil when the person has none
}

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

// A table that does not need a column leaves it nil. Only the store fills these fields.
type FusionRow struct {
	ID            int64
	ValidUntil    *string // valide_au; nil is the current version
	Type          *string
	Value         *string
	Attribute     *string
	Level         *string
	Axis          *string
	Conditions    *string
	FromID        *int64
	ToID          *int64
	GroupID       *int64
	SubjectID     *int64
	CaseID        *int64
	EventID       *int64
	LogID         *int64
	RuleID        *int64
	MandateID     *int64
	CanalID       *int64
	CanalType     *string
	Status        *string
	Send          *string
	Mark          *string
	MarkText      *string
	DefaultSystem *int64
	Text          *string
	System        *string
	Normalized    *string
}

type FusionTableRows struct {
	Garde   []FusionRow
	Absorbe []FusionRow
}

type FusionMergePerson struct {
	ID       int64
	Slug     string
	Name     string
	Category *string
}

// A table absent from Rows has no rows.
type FusionPlanInput struct {
	Garde   FusionMergePerson
	Absorbe FusionMergePerson
	Rows    map[string]FusionTableRows
}

type FusionAction struct {
	Table  string
	Column string
	ID     int64
	Action string
	Reason *string
	Reste  bool
}

type FusionNewAlias struct {
	Alias      string
	Normalized string
	Origin     string
}

type FusionPlan struct {
	GardeID    int64
	AbsorbeID  int64
	Actions    []FusionAction
	AliasToAdd []FusionNewAlias
	Category   *string
	Counts     OrderedObject
	Conflicts  []FusionAction
}

// Marker reason of a postponed historic row, not a message: FusionRegroup keeps its bare id.
const fusionHistoryReason = "historique" //nolint:misspell // internal marker reason, shared with Python

func fusionCurrent(r FusionRow) bool { return r.ValidUntil == nil }

func fusionSortedByID(rows []FusionRow) []FusionRow {
	out := append([]FusionRow{}, rows...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func fusionText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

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

// Stored shape shared with fusion_personne.deplacements; a postponed historic row keeps its bare id.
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
