// The native person writes (ported from `assistant/services_memoire.py`): `person add`, `person
// alias`, `person nature`, `person trust`, `person fact` and `person topic`. Every write resolves
// its person reference exactly first (an approximate match is refused before anything is written),
// runs its approval gate before the transaction, and answers the same keys as the reference.
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// resolveWritePerson resolves a person reference the way the memory writes do
// (`services_memoire.resoudre_personne`, exact): an exact reference resolves, a unique fuzzy one at
// a perfect score resolves, an approximate match is refused (`reference_ambigue`), nobody answers
// with `personne_introuvable` and several with `reference_ambigue`. The exit code of a refusal is
// already written when ok is false.
func resolveWritePerson(native nativeRead, ref, internal string, wantJSON bool,
	stdout, stderr io.Writer) (store.PersonWriteRef, int, bool) {
	trimmed := strings.TrimSpace(ref)
	person, err := native.db.ResolvePersonWrite(context.Background(), ref)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrPersonNotFound):
			refusal := personNotFoundRefusal(native, trimmed)
			return store.PersonWriteRef{}, failCode(native, internal, refusal.code, refusal.reason,
				wantJSON, stdout, stderr), false
		case errors.Is(err, store.ErrAmbiguousPerson):
			refusal := ambiguousPersonRefusal(native, trimmed)
			return store.PersonWriteRef{}, failCode(native, internal, refusal.code, refusal.reason,
				wantJSON, stdout, stderr), false
		default:
			return store.PersonWriteRef{}, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
		}
	}
	if !core.WriteResolutionOK(person.Fuzzy, person.Score) {
		reason := native.rt.tr.T("msg.services_memoire.fuzzy_write_refused", //nolint:misspell // internal message key
			core.StringParam("ref", trimmed), core.IntParam("id", person.ID),
			core.StringParam("nom", person.Name), core.StringParam("slug", person.Slug)) //nolint:misspell // locale parameter names
		return store.PersonWriteRef{}, failCode(native, internal, "reference_ambigue", //nolint:misspell // internal error code
			reason, wantJSON, stdout, stderr), false
	}
	return person, 0, true
}

// memoryApproval runs the approval gate of a memory write (`services_memoire._parole`): required
// runs the gate whatever the flag says (an absent approval is refused by the gate itself), optional
// runs it only when the flag stood. It answers the approval id (0 for none); the exit code of a
// refusal is already written when ok is false.
func memoryApproval(native nativeRead, v *leafValues, internal string, required bool, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	reference := textOptPtr(v, "parole") //nolint:misspell // internal dest name
	if reference == nil && !required {
		return 0, 0, true
	}
	approval, outcome := requireApproval(native, v, internal, reference, wantJSON, stdout, stderr)
	if outcome != nil {
		return 0, outcome.code, false
	}
	return approval.ID, 0, true
}

// personAddDecl is the native `person add`.
func personAddDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "name", required: true, help: "arg.person add.name"}},
		options: []optDecl{
			{flag: "--slug", dest: "slug", kind: optText, help: "arg.person add.slug"},
			{flag: "--nature", dest: "nature", kind: optChoice, choices: core.PersonNatures, help: "arg.person add.nature"}, //nolint:misspell // internal dest name
			{flag: "--category", dest: "categorie", kind: optText, help: "arg.categorie"},                                   //nolint:misspell // internal dest name
		},
	}
}

// personAddVerb answers `person add` (`personne_ajouter`).
func personAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	name := pythonStrip(v.pos(0))
	if core.NormalizeName(name) == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_name") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	slug := v.text("slug")
	if slug == "" {
		slug = core.SlugName(name)
	}
	near, err := native.db.PersonNearByName(context.Background(), name)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	warnings := make([]string, 0, len(near))
	for _, person := range near {
		warnings = append(warnings, native.rt.tr.T("msg.services_memoire.possible_duplicate", //nolint:misspell // internal message key
			core.IntParam("id", person.ID), core.StringParam("nom", person.Name))) //nolint:misspell // locale parameter name
	}
	result, err := native.db.PersonAdd(context.Background(), store.PersonAddInput{
		Name: name, Slug: slug, Nature: v.choice("nature"), Category: textOptPtr(v, "categorie"), //nolint:misspell // internal dest names
		By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		if errors.Is(err, store.ErrSlugTaken) {
			reason := native.rt.tr.T("msg.services_memoire.slug_exists", core.StringParam("slug", slug)) //nolint:misspell // internal message key
			return failCode(native, internal, "deja_existant", reason, wantJSON, stdout, stderr)         //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(result.ID)),
		fld("slug", core.StringValue(result.Slug)),
		fld("nom", core.StringValue(result.Name)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// personAliasDecl is the native `person alias`.
func personAliasDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person alias.ref"}, {name: "alias", required: true, help: "arg.person alias.alias"}},
		options: []optDecl{
			{flag: "--origin", dest: "origine", kind: optChoice, choices: core.AliasOrigins, help: "arg.person alias.origin"}, //nolint:misspell // internal dest name
			approvalOption(false),
			originSpaceOption(),
		},
	}
}

// personAliasVerb answers `person alias` (`personne_alias`).
func personAliasVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	alias := pythonStrip(v.pos(1))
	if core.NormalizeName(alias) == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_alias") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	origin := v.choice("origine")
	if origin == "" {
		origin = "dictee" //nolint:misspell // stored default alias origin, shared with Python
	}
	paroleID, code, ok := memoryApproval(native, v, internal, origin == "correction_titulaire", wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	originWarnings, originCode, originOK := declareOrigin(native, v, "", internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	added, err := native.db.PersonAliasAdd(context.Background(), store.PersonAliasAddInput{
		PersonID: person.ID, Alias: alias, Origin: origin, By: v.globals.actor, ParoleID: paroleID})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if !added.Created {
		data := objectOf(
			fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
			fld("alias", core.StringValue(alias)),
			fld("cree", core.BoolValue(false)), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, originWarnings, wantJSON, stdout, stderr)
	}
	shared, err := native.db.PersonAliasesShared(context.Background(), core.NormalizeName(alias), person.ID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	warnings := []string{}
	if len(shared) > 0 {
		warnings = append(warnings, native.rt.tr.T("msg.services_memoire.alias_shared", //nolint:misspell // internal message key
			core.StringParam("slugs", strings.Join(shared, ", ")))) //nolint:misspell // locale parameter name
	}
	data := objectOf(
		fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
		fld("alias", core.StringValue(alias)),
		fld("id", core.IntValue(added.ID)),
		fld("cree", core.BoolValue(true)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, append(warnings, originWarnings...), wantJSON, stdout, stderr)
}

// personNatureDecl is the native `person nature`. Reclassifying a sender is the owner's decision
// (#355): the approval reference is required, never the agent's own words.
func personNatureDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person nature.ref"}},
		options: []optDecl{
			{flag: "--nature", dest: "nature", kind: optChoice, choices: core.PersonNatures, required: true, help: "arg.person nature.nature"}, //nolint:misspell // internal dest name
			approvalOption(true),
			originSpaceOption(),
		},
	}
}

// personNatureVerb answers `person nature` (`personne_nature`).
func personNatureVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if person.IsOwner {
		reason := native.rt.tr.T("msg.services_memoire.owner_not_reclassifiable") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	nature := v.choice("nature")
	originWarnings, originCode, originOK := declareOrigin(native, v, "", internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	changed, err := native.db.PersonNatureSet(context.Background(), person.ID, nature, paroleID, v.globals.actor)
	if err != nil {
		return failElementWrite(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("personne", core.IntValue(person.ID)), //nolint:misspell // internal key, translated at the boundary
		fld("slug", core.StringValue(person.Slug)),
		fld("nature", core.StringValue(nature)),
		fld("change", core.BoolValue(len(changed) > 0)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
}

// personTrustDecl is the native `person trust`.
func personTrustDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person trust.ref"}},
		options: []optDecl{
			{flag: "--level", dest: "niveau", kind: optChoice, choices: core.TrustLevels, required: true, help: "arg.person trust.level"}, //nolint:misspell // internal dest name
			{flag: "--reason", dest: "raison", kind: optText, required: true, help: "arg.raison"},                                         //nolint:misspell // internal dest name
			approvalOption(false),
			originSpaceOption(),
		},
	}
}

// trustNeedsApproval says a trust level needs the owner's approval: always from a key with a reach (#799), since the
// level it sets on a person is read from every space.
func trustNeedsApproval(reach *core.Reach) bool { return reach != nil }

// personTrustVerb answers `person trust` (`personne_confiance`).
func personTrustVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	paroleID, code, ok := memoryApproval(native, v, internal, trustNeedsApproval(native.db.Reach()), wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	level := v.choice("niveau")
	originWarnings, originCode, originOK := declareOrigin(native, v, "", internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	id, created, err := native.db.PersonTrustSet(context.Background(), person.ID, level,
		textOptPtr(v, "raison"), paroleID, v.globals.actor, nowISO(native)) //nolint:misspell // internal dest name
	if err != nil {
		return failElementWrite(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
		fld("confiance", core.StringValue(level)),      //nolint:misspell // internal key, translated at the boundary
		fld("id", core.IntValue(id)),
		fld("nouvelle_version", core.BoolValue(created)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
}

// personFactDecl is the native `person fact`.
func personFactDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person fact.ref"}},
		options: []optDecl{
			{flag: "--attribute", dest: "attribut", kind: optText, required: true, help: "arg.person fact.attribute"},          //nolint:misspell // internal dest name
			{flag: "--value", dest: "valeur", kind: optText, required: true, help: "arg.person fact.value"},                    //nolint:misspell // internal dest name
			{flag: "--source", dest: "source", kind: optChoice, choices: core.FactSources, required: true, help: "arg.source"}, //nolint:misspell // internal dest name
			{flag: "--proof", dest: "preuve", kind: optText, help: "arg.person fact.proof"},                                    //nolint:misspell // internal dest name
			approvalOption(false),
			originSpaceOption(),
		},
	}
}

// personFactVerb answers `person fact` (`personne_fait`).
func personFactVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	attribute := core.FactAttributeInternal(v.text("attribut"))
	source := v.choice("source")
	paroleID, code, ok := memoryApproval(native, v, internal, source == "dit_titulaire", wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	originWarnings, originCode, originOK := declareOrigin(native, v, v.text("preuve"), internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	id, created, err := native.db.PersonFactSet(context.Background(), person.ID, attribute, v.text("valeur"), //nolint:misspell // internal dest names
		source, textOptPtr(v, "preuve"), paroleID, v.globals.actor, nowISO(native))
	if err != nil {
		return failElementWrite(native, internal, err, wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
		fld("fait", core.IntValue(id)),
		fld("attribut", core.StringValue(attribute)),      //nolint:misspell // internal key, translated at the boundary
		fld("valeur", core.StringValue(v.text("valeur"))), //nolint:misspell // internal key, translated at the boundary
		fld("nouvelle_version", core.BoolValue(created)),  //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
}

// personTopicDecl is the native `person topic`.
func personTopicDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "ref", required: true, help: "arg.person topic.ref"}, {name: "topic", required: true, help: "arg.personne sujet.sujet"}},
		options: []optDecl{
			{flag: "--role", dest: "role", kind: optText, help: "arg.person topic.role"},                       //nolint:misspell // internal dest name
			{flag: "--source", dest: "source", kind: optChoice, choices: core.FactSources, help: "arg.source"}, //nolint:misspell // internal dest name
			{flag: "--remove", dest: "retirer", kind: optFlag, help: "arg.retirer"},                            //nolint:misspell // internal dest name
			approvalOption(false),
			originSpaceOption(),
		},
	}
}

// personTopicVerb answers `person topic` (`personne_sujet_lier`).
func personTopicVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	person, code, ok := resolveWritePerson(native, v.pos(0), internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	topic, err := native.db.TopicFindExact(context.Background(), v.pos(1))
	if err != nil {
		if errors.Is(err, store.ErrTopicNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.topic_not_found", //nolint:misspell // internal message key
				core.StringParam("ref", strings.TrimSpace(v.pos(1)))) //nolint:misspell // locale parameter name
			return failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	source := v.choice("source")
	if source == "" {
		source = "suppose" //nolint:misspell // stored default source, shared with Python
	}
	paroleID, code, ok := memoryApproval(native, v, internal, source == "dit_titulaire", wantJSON, stdout, stderr) //nolint:misspell // internal dest name
	if !ok {
		return code
	}
	originWarnings, originCode, originOK := declareOrigin(native, v, "", internal, wantJSON, stdout, stderr)
	if !originOK {
		return originCode
	}
	result, err := native.db.PersonTopicLink(context.Background(), store.PersonTopicLinkInput{
		PersonID: person.ID, TopicID: topic.ID, Role: textOptPtr(v, "role"), Source: source, //nolint:misspell // internal dest names
		Remove: v.flag("retirer"), By: v.globals.actor, ParoleID: paroleID, Now: nowISO(native)})
	if err != nil {
		return failElementWrite(native, internal, err, wantJSON, stdout, stderr)
	}
	if v.flag("retirer") {
		if !result.HadLink {
			data := objectOf(
				fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
				fld("sujet", core.StringValue(topic.Slug)),
				fld("retire", core.BoolValue(false)),                                                    //nolint:misspell // internal key, translated at the boundary
				fld("raison", core.StringValue(native.rt.tr.T("msg.services_memoire.no_current_link"))), //nolint:misspell // internal message key
			)
			return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
		}
		data := objectOf(
			fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
			fld("sujet", core.StringValue(topic.Slug)),
			fld("retire", core.BoolValue(true)), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("personne", core.StringValue(person.Slug)), //nolint:misspell // internal key, translated at the boundary
		fld("sujet", core.StringValue(topic.Slug)),
		fld("role", nullableTextValue(textOptPtr(v, "role"))), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(source)),
		fld("id", core.IntValue(result.ID)),
		fld("cree", core.BoolValue(result.Created)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, withCommonWarning(native, originWarnings), wantJSON, stdout, stderr)
}
