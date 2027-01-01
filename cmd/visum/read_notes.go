//nolint:misspell // the internal command and dest names cited in the comments are French, shared with Python
package main

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

var journalTypeValues = []string{"interaction", "correction", "lecon", "operation", "audit"}

func noteAddLeaf() verbDecl {
	return verbDecl{internal: "note ajouter", decl: noteAddDecl(), native: noteAddVerb}
}

func noteListLeaf() verbDecl {
	return verbDecl{internal: "note lister", decl: noteListDecl(), native: noteListVerb}
}

func noteRemoveLeaf() verbDecl {
	return verbDecl{internal: "note retirer", decl: noteRemoveDecl(), native: noteRemoveVerb}
}

func noteListDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--on", dest: "sur", kind: optText, convert: convertScopeToken, help: "arg.note lister.sur"}, //nolint:misspell // internal dest name
		{flag: "--all", dest: "tous", kind: optFlag, help: "arg.toutes"},                                    //nolint:misspell // internal dest name
		{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"},                                 //nolint:misspell // internal dest name
	}}
}

func noteListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	on := v.text("sur") //nolint:misspell // internal dest name
	// said whether or not a note was left out: saying it only then would tell that a hidden object has notes
	if native.db.Reach() != nil {
		sink.add(native.rt.tr.T("msg.services_memoire.notes_reach_cut")) //nolint:misspell // internal message key
	}
	result, err := native.db.NoteList(context.Background(), store.NoteListOptions{
		On:       on,
		All:      v.flag("tous"),       //nolint:misspell // internal dest name
		Limit:    v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location: native.rt.loc,
		Warn:     sink.add,
	})
	if err != nil {
		if errors.Is(err, store.ErrInvalidScope) {
			reason := badScopeText(native.rt.tr, on)
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Notes))
	for i, line := range result.Notes {
		values[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("objet_table", core.StringValue(line.Object)), //nolint:misspell // internal key, translated at the boundary
			fld("objet_id", core.IntValue(line.ObjectID)),     //nolint:misspell // internal key, translated at the boundary
			fld("texte", core.StringValue(line.Text)),         //nolint:misspell // internal key, translated at the boundary
			fld("auteur", core.StringValue(line.Author)),      //nolint:misspell // internal key, translated at the boundary
			fld("source", nullableTextValue(line.Source)),
			fld("valide_du", nullableTextValue(line.ValidFrom)), //nolint:misspell // internal key, translated at the boundary
			fld("valide_au", nullableTextValue(line.ValidTo)),   //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("notes", core.ListValue(values)),
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, sink.lines, wantJSON, stdout, stderr)
}

func englishScopeTables() string {
	names := make([]string, len(core.ScopeTables))
	for i, table := range core.ScopeTables {
		names[i] = englishScopeName(table)
	}
	return strings.Join(names, "|")
}

func englishScopeName(table string) string {
	ref := core.ScopeRef(table, 0)
	if i := strings.LastIndex(ref, ":"); i >= 0 {
		return ref[:i]
	}
	return ref
}

func badScopeText(tr *core.Translator, on string) string {
	word, rest, found := strings.Cut(on, ":")
	typed := on
	if found {
		typed = englishScopeName(word) + ":" + rest
	}
	key := "msg.services_memoire.bad_scope"
	if word == "personne" || word == "person" { //nolint:misspell // internal scope word, translated at the boundary
		key = "msg.services_memoire.bad_scope_person"
	}
	return tr.T(key, core.StringParam("texte", typed), core.StringParam("tables", englishScopeTables())) //nolint:misspell // internal param names
}

func logAddLeaf() verbDecl {
	return verbDecl{internal: "journal ajouter", decl: logAddDecl(), native: logAddVerb}
}

func logListLeaf() verbDecl {
	return verbDecl{internal: "journal lister", decl: logListDecl(), native: logListVerb}
}

func logListDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--person", dest: "personne", kind: optText, help: "arg.personne"}, //nolint:misspell // internal dest name
		{flag: "--case", dest: "dossier", kind: optInt, help: "arg.dossier"},      //nolint:misspell // internal dest name
		{flag: "--type", dest: "type", kind: optChoice, choices: journalTypeValues, help: "arg.log list.type"},
		{flag: "--limit", dest: "limite", kind: optInt, help: "arg.limite"}, //nolint:misspell // internal dest name
	}}
}

func logListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	person := v.text("personne") //nolint:misspell // internal dest name
	result, extraNote, err := native.db.LogList(context.Background(), store.LogListOptions{
		PersonRef: person,
		CaseID:    int64OptPtr(v, "dossier"), //nolint:misspell // internal dest name
		Type:      v.choice("type"),
		Limit:     v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location:  native.rt.loc,
		Warn:      sink.add,
	})
	if err != nil {
		return personFailure(native, internal, person, err, wantJSON, stdout, stderr)
	}
	values := make([]core.Value, len(result.Entries))
	for i, line := range result.Entries {
		values[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("le", nullableTextValue(line.At)),      //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(line.Type)),   //nolint:misspell // internal key, translated at the boundary
			fld("titre", core.StringValue(line.Title)), //nolint:misspell // internal key, translated at the boundary
			fld("texte", nullableTextValue(line.Text)), //nolint:misspell // internal key, translated at the boundary
			fld("ticket", nullableTextValue(line.Ticket)),
			fld("personne_id", int64PtrValue(line.PersonID)), //nolint:misspell // internal key, translated at the boundary
			fld("dossier_id", int64PtrValue(line.CaseID)),    //nolint:misspell // internal key, translated at the boundary
		)
	}
	data := objectOf(
		fld("entrees", core.ListValue(values)), //nolint:misspell // internal key, translated at the boundary
		fld("total", core.IntValue(int64(result.Total))),
		fld("tronque", core.BoolValue(result.Truncated)), //nolint:misspell // internal key, translated at the boundary
	)
	// the reference warns in resolution order: the person note first, the cut notice last
	warnings := []string{}
	if extraNote != "" {
		warnings = append(warnings, extraNote)
	}
	warnings = append(warnings, sink.lines...)
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

func linkSearchLeaf() verbDecl {
	return verbDecl{internal: "lien chercher", decl: linkSearchDecl(), native: linkSearchVerb}
}

func linkSearchDecl() commandDecl {
	return commandDecl{positionals: []posDecl{
		{name: "systeme", required: true, public: "system", help: "arg.lien chercher.systeme"}, //nolint:misspell // internal positional name
		{name: "valeur", required: true, public: "value", help: "arg.link search.value"},       //nolint:misspell // internal positional name
	}}
}

func linkSearchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	value := v.pos(1)
	known := core.KnownLinkSystems(core.IntegratedConnectors)
	system, found := choiceInternal(known, v.pos(0))
	if !found {
		reason := native.rt.tr.T("msg.services_memoire.unknown_system", //nolint:misspell // internal message key
			core.StringParam("systeme", v.pos(0)), core.StringParam("attendus", linkSystemList(known))) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	result, err := native.db.LinkSearch(context.Background(), system, value, core.IntegratedConnectors,
		native.rt.loc)
	if err != nil {
		if errors.Is(err, store.ErrEmptyLinkValue) {
			reason := native.rt.tr.T("msg.services_memoire.empty_value") //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("systeme", core.StringValue(choiceEnglish(result.System))), //nolint:misspell // internal key, translated at the boundary
		fld("valeur", core.StringValue(result.Value)),                  //nolint:misspell // internal key, translated at the boundary
		fld("liens", core.ListValue(linkHitValues(result.Links))),      //nolint:misspell // internal key, translated at the boundary
	)
	// a complement block stands as soon as it applies, even empty: an absent block is not an empty one
	if result.Messages != nil {
		data.Object.Set("messages", core.ListValue(linkMessageValues(result.Messages)))
	}
	if result.Log != nil {
		data.Object.Set("journal", core.ListValue(linkLogValues(result.Log))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

func linkHitValues(hits []store.LinkHit) []core.Value {
	values := make([]core.Value, len(hits))
	for i, hit := range hits {
		values[i] = objectOf(
			fld("lien", core.IntValue(hit.Link)),       //nolint:misspell // internal key, translated at the boundary
			fld("valeur", core.StringValue(hit.Value)), //nolint:misspell // internal key, translated at the boundary
			fld("type", core.StringValue(hit.Type)),
			fld("libelle", nullableTextValue(hit.Caption)),             //nolint:misspell // internal key, translated at the boundary
			fld("objet", core.StringValue(hit.Object)),                 //nolint:misspell // internal key, translated at the boundary
			fld("objet_libelle", nullableTextValue(hit.ObjectCaption)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return values
}

func linkMessageValues(lines []store.LinkMessageLine) []core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		values[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("recu_paris", nullableTextValue(line.ReceivedAt)), //nolint:misspell // internal key, translated at the boundary
			fld("objet", nullableTextValue(line.Subject)),         //nolint:misspell // internal key, translated at the boundary
			fld("statut", core.StringValue(line.Status)),          //nolint:misspell // internal key, translated at the boundary
		)
	}
	return values
}

func linkLogValues(lines []store.LinkLogLine) []core.Value {
	values := make([]core.Value, len(lines))
	for i, line := range lines {
		values[i] = objectOf(
			fld("id", core.IntValue(line.ID)),
			fld("le", nullableTextValue(line.At)),      //nolint:misspell // internal key, translated at the boundary
			fld("titre", core.StringValue(line.Title)), //nolint:misspell // internal key, translated at the boundary
		)
	}
	return values
}
