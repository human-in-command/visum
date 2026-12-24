// The origins of a person card (#930): the `--space` a person write names, what the answer of a write of no known
// origin says, the origins on the owner's card, and `person place`, which places the ones of no known origin.

package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// originSpaceOption is the `--space` of a write on a person: the space what it writes comes from.
func originSpaceOption() optDecl {
	return optDecl{flag: "--space", dest: "espace_origine", kind: optText, help: "arg.origin_space"} //nolint:misspell // internal dest name
}

// declareOrigin places what this write will write in the space it names. It answers the warning of a write that
// leaves it of no known origin, said only when some key has a reach. A key with a reach is its own origin.
func declareOrigin(native nativeRead, v *leafValues, proof, internal string, wantJSON bool,
	stdout, stderr io.Writer) ([]string, int, bool) {
	ctx := context.Background()
	if native.db.Reach() != nil {
		return nil, 0, true
	}
	if ref := v.text("espace_origine"); ref != "" { //nolint:misspell // internal dest name
		id, refusal, err := resolveRuleSpace(native, ref)
		if err != nil {
			return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
		}
		if refusal != nil {
			return nil, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), false
		}
		native.db.SetOriginSpace(id)
		return nil, 0, true
	}
	limited, err := native.db.LimitedKeysExist(ctx)
	if err != nil {
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	if !limited || core.ProofMessage(proof) != 0 {
		return nil, 0, true
	}
	return []string{native.rt.tr.T("msg.origin.unknown")}, 0, true
}

// originElementWords names, in an answer, the kind of element a table holds.
var originElementWords = map[string]string{"fait_personne": "fact", "confiance": "trust", "note": "note",
	"personne_alias": "surname", "personne_sujet": "topic", "relation": "link", "identite": "address", //nolint:misspell // the stored table name
	"personne": "category"}

// personOrigins adds to the card of the owner where each element comes from, when some key has a reach.
func personOrigins(native nativeRead, card core.Value, personID int64) (core.Value, error) {
	ctx := context.Background()
	limited, err := native.db.LimitedKeysExist(ctx)
	if err != nil || !limited || native.db.Reach() != nil {
		return card, err
	}
	elements, err := native.db.CardOrigins(ctx, personID)
	if err != nil {
		return card, err
	}
	out := make([]core.Value, len(elements))
	for i, element := range elements {
		out[i] = objectOf(
			fld("element", core.StringValue(originElementWords[element.Table])),
			fld("id", core.IntValue(element.ID)),
			fld("origines", strListValue(element.Origins)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	card.Object.Set("origines", core.ListValue(out)) //nolint:misspell // internal key, translated at the boundary
	return card, nil
}

// personPlaceDecl is `person place [REF] | --all, with --common | --space`.
func personPlaceDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", help: "arg.person place.ref"}},
		options: []optDecl{
			{flag: "--all", dest: "tous", kind: optFlag, help: "arg.person place.all"},         //nolint:misspell // internal dest name
			{flag: "--common", dest: "commun", kind: optFlag, help: "arg.person place.common"}, //nolint:misspell // internal dest name
			originSpaceOption(),
			{flag: "--clear", dest: "retirer", kind: optFlag, help: "arg.person place.clear"}, //nolint:misspell // internal dest name
			approvalOption(true),
		},
	}
}

func personPlaceVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	ref, all, common, space := v.pos(0), v.flag("tous"), v.flag("commun"), v.text("espace_origine") //nolint:misspell // internal dest names
	clearing := v.flag("retirer")                                                                   //nolint:misspell // internal dest name
	named := 0
	for _, given := range []bool{common, space != "", clearing} {
		if given {
			named++
		}
	}
	if (ref == "") != all || named != 1 {
		return failUsage(native, internal, native.rt.tr.T("msg.origin.place_usage"), wantJSON, stdout, stderr)
	}
	var personID, spaceID int64
	if !all {
		person, code, ok := resolveWritePerson(native, ref, internal, wantJSON, stdout, stderr)
		if !ok {
			return code
		}
		personID = person.ID
	}
	if space != "" {
		id, refusal, err := resolveRuleSpace(native, space)
		if err != nil {
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		if refusal != nil {
			return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
		}
		spaceID = id
	}
	_, outcome := requireApproval(native, v, internal, textOptPtr(v, "parole"), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if outcome != nil {
		return outcome.code
	}
	counted := "ranges" //nolint:misspell // internal key, translated at the boundary
	var placed, left int
	var warnings []string
	var err error
	if clearing {
		counted = "retires" //nolint:misspell // internal key, translated at the boundary
		placed, left, err = native.db.ClearPlaced(context.Background(), personID)
	} else {
		var done store.Placing
		done, err = native.db.PlaceElements(context.Background(), personID, spaceID)
		placed, left = done.Placed, done.Left
		if done.Elsewhere > 0 {
			target := ref
			if all {
				target = "--all"
			}
			warnings = append(warnings, native.rt.tr.T("msg.origin.already_placed",
				core.IntParam("count", int64(done.Elsewhere)), core.StringParam("where", strings.Join(done.Where, ", ")),
				core.StringParam("target", target)))
		}
	}
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	return succeed(native, internal, objectOf(
		fld(counted, core.IntValue(int64(placed))),
		fld("restants", core.IntValue(int64(left))), //nolint:misspell // internal key, translated at the boundary
	), warnings, wantJSON, stdout, stderr)
}

// failElementWrite answers the failure of a write on a card: the refusal to replace what the key does not read has
// its own code, and names nothing of what is held.
func failElementWrite(native nativeRead, internal string, err error, wantJSON bool, stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrElementHidden) {
		return failCode(native, internal, "valeur_non_montree", native.rt.tr.T("msg.origin.value_hidden"), //nolint:misspell // internal error code
			wantJSON, stdout, stderr)
	}
	return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
}

// withCommonWarning adds, to the answer of a write over a value declared common, that every agent reads the new one.
func withCommonWarning(native nativeRead, warnings []string) []string {
	if native.db.WroteCommon() {
		return append(warnings, native.rt.tr.T("msg.origin.wrote_common"))
	}
	return warnings
}
