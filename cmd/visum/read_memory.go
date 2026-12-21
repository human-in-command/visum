// The native read-only memory commands over people (issue #401): `person search`, `person show`
// and `person identities`. The merge-suggestion block of the Python card is not ported by the
// store read, so it stands absent here as in the store; the person writes and the merge family
// are native since #419 (write_memory_person.go, write_memory_fusion.go).
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// runPerson answers the `person` group.
func runPerson(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, personGroupDecl())
}

func personGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"add":              {internal: "personne ajouter", decl: personAddDecl(), native: personAddVerb},                                                                                                                         //nolint:misspell // internal command name, translated at the boundary
		"alias":            {internal: "personne alias", decl: personAliasDecl(), native: personAliasVerb},                                                                                                                       //nolint:misspell // internal command name, translated at the boundary
		"distinct":         {internal: "personne distinguer", decl: distinctDecl(), native: distinctVerb},                                                                                                                        //nolint:misspell // internal command name, translated at the boundary
		"duplicates":       {internal: "personne doublons", decl: duplicatesDecl(), native: duplicatesVerb},                                                                                                                      //nolint:misspell // internal command name, translated at the boundary
		"fact":             {internal: "personne fait", decl: personFactDecl(), native: personFactVerb},                                                                                                                          //nolint:misspell // internal command name, translated at the boundary
		"identities":       {internal: "personne identites", decl: commandDecl{positionals: []posDecl{{name: "person"}}, options: []optDecl{{flag: "--by-name", dest: "par_nom", kind: optFlag}}}, native: personIdentitiesVerb}, //nolint:misspell // internal command name and dest name
		"identity-add":     {internal: "personne identite-ajouter", decl: identityAddDecl(), native: identityAddVerb},                                                                                                            //nolint:misspell // internal command name, translated at the boundary
		"identity-confirm": {internal: "personne identite-confirmer", decl: identityDecisionDecl(), native: identityConfirmVerb},                                                                                                 //nolint:misspell // internal command name, translated at the boundary
		"identity-unlink":  {internal: "personne identite-retirer", decl: identityDecisionDecl(), native: identityUnlinkVerb},                                                                                                    //nolint:misspell // internal command name, translated at the boundary
		"inventory":        {internal: "personne inventaire", decl: personInventoryDecl(), native: personInventoryVerb},                                                                                                          //nolint:misspell // internal command name, translated at the boundary
		"merge":            {internal: "personne fusionner", decl: mergeDecl(), native: mergeVerb},                                                                                                                               //nolint:misspell // internal command name, translated at the boundary
		"merge-preview":    {internal: "personne fusion-voir", decl: mergePreviewDecl(), native: mergePreviewVerb},                                                                                                               //nolint:misspell // internal command name, translated at the boundary
		"nature":           {internal: "personne nature", decl: personNatureDecl(), native: personNatureVerb},                                                                                                                    //nolint:misspell // internal command name, translated at the boundary
		"seal":             {internal: "personne sceller", decl: personSealDecl(), native: personSealVerb},                                                                                                                       //nolint:misspell // internal command name, translated at the boundary
		"unseal":           {internal: "personne desceller", decl: personUnsealDecl(), native: personUnsealVerb},                                                                                                                 //nolint:misspell // internal command name, translated at the boundary
		"search": {
			internal: "personne chercher", //nolint:misspell // internal command name, translated at the boundary
			decl: commandDecl{
				positionals: []posDecl{{name: "text", required: true}},
				options:     []optDecl{{flag: "--limit", dest: "limite", kind: optInt}}, //nolint:misspell // internal dest name
			},
			native: personSearchVerb,
		},
		"show": {
			internal: "personne voir", //nolint:misspell // internal command name, translated at the boundary
			decl:     commandDecl{positionals: []posDecl{{name: "ref", required: true}}},
			native:   personShowVerb,
		},
		"topic": {internal: "personne sujet", decl: personTopicDecl(), native: personTopicVerb},     //nolint:misspell // internal command name, translated at the boundary
		"trust": {internal: "personne confiance", decl: personTrustDecl(), native: personTrustVerb}, //nolint:misspell // internal command name, translated at the boundary
	}
	return groupDecl{object: "person", verbs: verbs, order: sortedVerbs(verbs)}
}

// personFailure maps a person-resolution error of the store to its catalogue refusal.
func personFailure(native nativeRead, internal, ref string, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	switch {
	case errors.Is(err, store.ErrPersonNotFound):
		refusal := personNotFoundRefusal(native, ref)
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	case errors.Is(err, store.ErrAmbiguousPerson):
		refusal := ambiguousPersonRefusal(native, ref)
		return failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr)
	default:
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
}

// personResolvedWarning is the « resolved from … » warning of a fuzzy person reference.
func personResolvedWarning(native nativeRead, ref string, id int64, name, slug string) string {
	return native.rt.tr.T("msg.services_memoire.resolved_from", //nolint:misspell // internal message key
		core.StringParam("ref", ref), core.IntParam("id", id),
		core.StringParam("nom", name), core.StringParam("slug", slug)) //nolint:misspell // internal param name
}

// personSearchVerb answers `person search` natively.
func personSearchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	result, err := native.db.PersonSearch(context.Background(), v.pos(0), v.limitPtr("limite"), native.rt.loc) //nolint:misspell // internal dest name
	if err != nil {
		if errors.Is(err, store.ErrEmptySearch) {
			reason := native.rt.tr.T("msg.services_memoire.empty_search") //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Results))
	for i, hit := range result.Results {
		values[i] = objectOf(
			fld("id", core.IntValue(hit.ID)),
			fld("slug", core.StringValue(hit.Slug)),
			fld("nom", core.StringValue(hit.Name)), //nolint:misspell // internal key, translated at the boundary
			fld("score", core.FloatValue(hit.Score)),
			fld("via", core.StringValue(hit.Via)),
			fld("fonction", nullableTextValue(hit.Function)),                    //nolint:misspell // internal key, translated at the boundary
			fld("organisation", nullableTextValue(hit.Organization)),            //nolint:misspell // internal key, translated at the boundary
			fld("confiance", nullableTextValue(hit.Trust)),                      //nolint:misspell // internal key, translated at the boundary
			fld("derniere_interaction", nullableTextValue(hit.LastInteraction)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("requete", core.StringValue(result.Query)), //nolint:misspell // internal key, translated at the boundary
		fld("resultats", core.ListValue(values)),       //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// personShowVerb answers `person show` natively.
func personShowVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ref := v.pos(0)
	result, err := native.db.PersonShow(context.Background(), ref, native.rt.loc)
	if err != nil {
		return personFailure(native, internal, strings.TrimSpace(ref), err, wantJSON, stdout, stderr)
	}
	var warnings []string
	if result.ResolutionNote != "" {
		profile := result.Profile
		warnings = append(warnings, personResolvedWarning(native, strings.TrimSpace(ref),
			profile.ID, profile.Name, profile.Slug))
	}
	return succeed(native, internal, personProfileValue(result.Profile), warnings, wantJSON, stdout, stderr)
}

// personProfileValue is the full card of a person, as the reference builds it.
func personProfileValue(profile store.PersonProfile) core.Value {
	return personProfileValueHist(profile, true)
}

// personProfileValueHist is the card, with its fact and trust histories when withHistory holds
// (the context readings show the card without its histories).
func personProfileValueHist(profile store.PersonProfile, withHistory bool) core.Value {
	obj := core.NewOrderedObject(
		fld("id", core.IntValue(profile.ID)),
		fld("slug", core.StringValue(profile.Slug)),
		fld("nom", core.StringValue(profile.Name)), //nolint:misspell // internal key, translated at the boundary
		fld("nature", core.StringValue(profile.Nature)),
		fld("categorie", nullableTextValue(profile.Category)), //nolint:misspell // internal key, translated at the boundary
		fld("est_titulaire", core.BoolValue(profile.IsOwner)), //nolint:misspell // internal key, translated at the boundary
		fld("archivee", core.BoolValue(profile.Archived)),     //nolint:misspell // internal key, translated at the boundary
	)
	if profile.MergedInto == nil {
		obj.Set("fusionnee_dans", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		obj.Set("fusionnee_dans", objectOf( //nolint:misspell // internal key, translated at the boundary
			fld("id", core.IntValue(profile.MergedInto.ID)),
			fld("slug", core.StringValue(profile.MergedInto.Slug)),
			fld("nom", core.StringValue(profile.MergedInto.Name)), //nolint:misspell // internal key, translated at the boundary
		))
	}
	obj.Set("alias", strListValue(profile.Aliases))
	identities := make([]core.Value, len(profile.Identities))
	for i, identity := range profile.Identities {
		identities[i] = objectOf(
			fld("id", core.IntValue(identity.ID)),
			fld("systeme", core.StringValue(identity.System)),  //nolint:misspell // internal key, translated at the boundary
			fld("compte", nullableTextValue(identity.Account)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(identity.Type)),
			fld("valeur", core.StringValue(identity.Value)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("identites", core.ListValue(identities))                  //nolint:misspell // internal key, translated at the boundary
	obj.Set("faits_en_cours", personFactsValue(profile.CurrentFacts)) //nolint:misspell // internal key, translated at the boundary
	if profile.Trust == nil {
		obj.Set("confiance", core.NullValue()) //nolint:misspell // internal key, translated at the boundary
	} else {
		obj.Set("confiance", personTrustValue(*profile.Trust)) //nolint:misspell // internal key, translated at the boundary
	}
	relations := make([]core.Value, len(profile.Relations))
	for i, relation := range profile.Relations {
		relations[i] = objectOf(
			fld("de", core.StringValue(relation.FromName)), //nolint:misspell // internal key, translated at the boundary
			fld("vers", core.StringValue(relation.ToName)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(relation.Type)),
			fld("source", core.StringValue(relation.Source)),
		)
	}
	obj.Set("relations", core.ListValue(relations))
	topics := make([]core.Value, len(profile.Topics))
	for i, topic := range profile.Topics {
		topics[i] = objectOf(
			fld("slug", core.StringValue(topic.Slug)),
			fld("libelle", core.StringValue(topic.Caption)), //nolint:misspell // internal key, translated at the boundary
			fld("role", nullableTextValue(topic.Role)),      //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("sujets", core.ListValue(topics)) //nolint:misspell // internal key, translated at the boundary
	notes := make([]core.Value, len(profile.Notes))
	for i, note := range profile.Notes {
		notes[i] = objectOf(
			fld("id", core.IntValue(note.ID)),
			fld("texte", core.StringValue(note.Text)),    //nolint:misspell // internal key, translated at the boundary
			fld("auteur", core.StringValue(note.Author)), //nolint:misspell // internal key, translated at the boundary
			fld("du", nullableTextValue(note.From)),      //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj.Set("notes", core.ListValue(notes))
	obj.Set("derniere_interaction", nullableTextValue(profile.LastInteraction)) //nolint:misspell // internal key, translated at the boundary
	if withHistory {
		obj.Set("faits_historique", personFactsValue(profile.FactHistory)) //nolint:misspell // internal key, translated at the boundary
		trustHistory := make([]core.Value, len(profile.TrustHistory))
		for i, trust := range profile.TrustHistory {
			trustHistory[i] = personTrustValue(trust)
		}
		obj.Set("confiance_historique", core.ListValue(trustHistory)) //nolint:misspell // internal key, translated at the boundary
	}
	return core.ObjectValue(obj)
}

// personFactsValue is a list of person facts, current or history.
func personFactsValue(facts []store.FactLine) core.Value {
	values := make([]core.Value, len(facts))
	for i, fact := range facts {
		values[i] = objectOf(
			fld("id", core.IntValue(fact.ID)),
			fld("attribut", core.StringValue(fact.Attribute)), //nolint:misspell // internal key, translated at the boundary
			fld("valeur", core.StringValue(fact.Value)),       //nolint:misspell // internal key, translated at the boundary
			fld("source", core.StringValue(fact.Source)),
			fld("preuve", nullableTextValue(fact.Proof)),    //nolint:misspell // internal key, translated at the boundary
			fld("parole", nullableTextValue(fact.Approval)), //nolint:misspell // internal key, translated at the boundary
			fld("du", nullableTextValue(fact.From)),         //nolint:misspell // internal key, translated at the boundary
			fld("au", nullableTextValue(fact.To)),           //nolint:misspell // internal key, translated at the boundary
		)
	}
	return core.ListValue(values)
}

// personTrustValue is one current or historical trust level.
func personTrustValue(trust store.TrustLine) core.Value {
	return objectOf(
		fld("niveau", core.StringValue(trust.Level)),   //nolint:misspell // internal key, translated at the boundary
		fld("raison", nullableTextValue(trust.Reason)), //nolint:misspell // internal key, translated at the boundary
		fld("source", core.StringValue(trust.Source)),
		fld("parole", nullableTextValue(trust.Approval)), //nolint:misspell // internal key, translated at the boundary
		fld("du", nullableTextValue(trust.From)),         //nolint:misspell // internal key, translated at the boundary
		fld("au", nullableTextValue(trust.To)),           //nolint:misspell // internal key, translated at the boundary
	)
}

// personIdentitiesVerb answers `person identities` natively.
func personIdentitiesVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	ref := v.pos(0)
	var warnings []string
	if ref != "" {
		shown, err := native.db.PersonShow(context.Background(), ref, native.rt.loc)
		if err != nil {
			return personFailure(native, internal, strings.TrimSpace(ref), err, wantJSON, stdout, stderr)
		}
		if shown.ResolutionNote != "" {
			profile := shown.Profile
			warnings = append(warnings, personResolvedWarning(native, strings.TrimSpace(ref),
				profile.ID, profile.Name, profile.Slug))
		}
	}
	result, err := native.db.PersonIdentities(context.Background(), ref, v.flag("par_nom"), native.rt.loc) //nolint:misspell // internal dest name
	if err != nil {
		return personFailure(native, internal, strings.TrimSpace(ref), err, wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Identities))
	for i, identity := range result.Identities {
		values[i] = objectOf(
			fld("id", core.IntValue(identity.ID)),
			fld("personne", objectOf( //nolint:misspell // internal key, translated at the boundary
				fld("id", core.IntValue(identity.Person.ID)),
				fld("slug", core.StringValue(identity.Person.Slug)),
				fld("nom", core.StringValue(identity.Person.Name)), //nolint:misspell // internal key, translated at the boundary
			)),
			fld("systeme", core.StringValue(identity.System)),  //nolint:misspell // internal key, translated at the boundary
			fld("compte", nullableTextValue(identity.Account)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(identity.Type)),
			fld("valeur", core.StringValue(identity.Value)),        //nolint:misspell // internal key, translated at the boundary
			fld("depuis_paris", nullableTextValue(identity.Since)), //nolint:misspell // internal key, translated at the boundary
			fld("par_nom", core.BoolValue(identity.ByName)),        //nolint:misspell // internal key, translated at the boundary
			fld("confirme", core.BoolValue(identity.Confirmed)),    //nolint:misspell // internal key, translated at the boundary
		)
	}
	obj := core.NewOrderedObject(
		fld("identites", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("a_confirmer", core.IntValue(int64(result.ToConfirm))), //nolint:misspell // internal key, translated at the boundary
	)
	if result.Note != nil {
		obj.Set("note", core.StringValue(native.rt.tr.T("msg.identites.by_name_note"))) //nolint:misspell // internal message key
	}
	return succeed(native, internal, core.ObjectValue(obj), warnings, wantJSON, stdout, stderr)
}
