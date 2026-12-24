// The native identifier writes (ported from `assistant/services_identites.py`): `person
// identity-add` attaches a phone number (E.164) to a person, `person identity-confirm` and
// `person identity-unlink` decide the attachments collection made by name alone. The choices are
// checked before anything is written, exactly as the reference does.
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// identityAddDecl is the native `person identity-add`.
func identityAddDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "personne", required: true, help: "arg.personne identite-ajouter.personne"}}, //nolint:misspell // internal positional name
		options: []optDecl{
			{flag: "--phone", dest: "telephone", kind: optText, required: true, help: "arg.personne identite-ajouter.telephone"}, //nolint:misspell // internal dest name
			originSpaceOption(),
		},
	}
}

// identityAddVerb answers `person identity-add`.
func identityAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	text := v.text("telephone")
	defaultCode := native.conf.Opt("general", "default_country_code")
	number, err := core.NormalizePhoneNumber(text, nil, defaultCode)
	if err != nil {
		refusal := core.PhoneRefusalFailure(err, text, defaultCode, native.rt.tr)
		return writeAppFailure(native, internal, refusal, wantJSON, stdout, stderr)
	}
	originWarnings, originCode, originOK := declareOrigin(native, v, "", internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	result, err := native.db.IdentityAdd(context.Background(), store.IdentityAddInput{
		PersonID: person.ID, Number: number, By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		var taken *store.PhoneTakenError
		if errors.As(err, &taken) {
			other, nerr := native.db.PersonName(context.Background(), taken.PersonID)
			if nerr != nil {
				return failUsage(native, internal, nerr.Error(), wantJSON, stdout, stderr)
			}
			if other == "" {
				other = "?"
			}
			reason := native.rt.tr.T("msg.services_identites.phone_taken", //nolint:misspell // internal message key
				core.StringParam("numero", number), core.StringParam("nom", other), core.IntParam("id", taken.PersonID))
			return failCode(native, internal, "deja_existant", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(result.ID)),
		fld("personne", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("id", core.IntValue(person.ID)),
			fld("slug", core.StringValue(person.Slug)),
			fld("nom", core.StringValue(person.Name)), //nolint:misspell // internal key, translated at the boundary
		)),
		fld("systeme", core.StringValue(result.System)),
		fld("type", core.StringValue("telephone")),
		fld("valeur", core.StringValue(number)),
		fld("cree", core.BoolValue(result.Created)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, originWarnings, wantJSON, stdout, stderr)
}

// identityDecisionDecl is the native `person identity-confirm` and `person identity-unlink`.
func identityDecisionDecl(help string) commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "identity", required: true, variadic: true, help: help}},
	}
}

// identityRefs reads the identity references of a decision command: every positional token.
func identityRefs(v *leafValues) []string {
	return v.positionals
}

// identityChoices picks the identifiers a decision names, writing the refusal when one of them is
// not a current identifier linked by name alone.
func identityChoices(native nativeRead, internal string, refs []string, wantJSON bool,
	stdout, stderr io.Writer) ([]store.IdentityChoice, int, bool) {
	choices, err := native.db.IdentityChoices(context.Background(), refs)
	if err != nil {
		var notByName *store.IdentityNotByNameError
		if errors.As(err, &notByName) {
			reason := native.rt.tr.T("msg.identites.not_by_name", core.StringParam("ref", notByName.Ref))  //nolint:misspell // internal message key
			return nil, failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr), false //nolint:misspell // internal error code
		}
		return nil, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return choices, 0, true
}

// identityConfirmVerb answers `person identity-confirm`.
func identityConfirmVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	refs := identityRefs(v)
	choices, code, ok := identityChoices(native, internal, refs, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if err := native.db.IdentityConfirm(context.Background(), choices, v.globals.actor); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	waiting, err := native.db.IdentitiesWaiting(context.Background())
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	ids := make([]core.Value, len(choices))
	for i, choice := range choices {
		ids[i] = core.IntValue(choice.ID)
	}
	data := objectOf(
		fld("confirmes", core.ListValue(ids)),             //nolint:misspell // internal key, translated at the boundary
		fld("a_confirmer", core.IntValue(int64(waiting))), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// identityUnlinkVerb answers `person identity-unlink`.
func identityUnlinkVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	refs := identityRefs(v)
	choices, code, ok := identityChoices(native, internal, refs, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	refusals := []core.Refusal{}
	for _, choice := range choices {
		if choice.Sealed {
			refusals = append(refusals, core.SealedUnlinkRefusal(choice.ID, choice.PersonID, native.rt.tr))
		}
	}
	if len(refusals) > 0 {
		return writeFailure(internal, core.NewRefusals(refusals...), native.now, native.rt.loc,
			native.rt.tr, wantJSON, stdout, stderr)
	}
	if err := native.db.IdentityUnlink(context.Background(), choices, v.globals.actor, nowISO(native)); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	ids := make([]core.Value, len(choices))
	for i, choice := range choices {
		ids[i] = core.IntValue(choice.ID)
	}
	note := native.rt.tr.T("msg.identites.unlinked_note") //nolint:misspell // internal message key
	data := objectOf(
		fld("retires", core.ListValue(ids)), //nolint:misspell // internal key, translated at the boundary
		fld("note", core.StringValue(note)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
