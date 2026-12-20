// The native `visum note list`, `log list` and `link search` reads (issue #437): ported from
// `assistant/services_memoire.py` (`note_lister`, `journal_lister`, `lien_chercher`). The other
// verbs of the three objects stay with Python: they are declared here without a native handler,
// so the group hands them over unchanged.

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

// journalTypeValues are the stored journal type values for `log list --type` (TYPES_JOURNAL).
var journalTypeValues = []string{"interaction", "correction", "lecon", "operation", "audit"}

// noteGroupDecl declares the `note` object: only `note list` is native.
func noteGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"add":    {internal: "note ajouter"}, // delegated to Python
		"list":   {internal: "note lister", decl: noteListDecl(), native: noteListVerb},
		"remove": {internal: "note retirer"}, // delegated to Python
	}
	return groupDecl{object: "note", verbs: verbs, order: sortedVerbs(verbs)}
}

// noteListDecl is the leaf reading of `note list`.
func noteListDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--on", dest: "sur", kind: optText},      //nolint:misspell // internal dest name
		{flag: "--all", dest: "tous", kind: optFlag},    //nolint:misspell // internal dest name
		{flag: "--limit", dest: "limite", kind: optInt}, //nolint:misspell // internal dest name
	}}
}

// noteListVerb answers `note list` natively.
func noteListVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	sink := &warnSink{}
	on := v.text("sur") //nolint:misspell // internal dest name
	result, err := native.db.NoteList(context.Background(), store.NoteListOptions{
		On:       on,
		All:      v.flag("tous"),       //nolint:misspell // internal dest name
		Limit:    v.limitPtr("limite"), //nolint:misspell // internal dest name
		Location: native.rt.loc,
		Warn:     sink.add,
	})
	if err != nil {
		if errors.Is(err, store.ErrInvalidScope) {
			reason := native.rt.tr.T("msg.services_memoire.bad_scope", //nolint:misspell // internal message key
				core.StringParam("texte", on), core.StringParam("tables", englishScopeTables())) //nolint:misspell // internal param names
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

// englishScopeTables is the public pipe list of the tables a scope may name
// (`parse_portee`'s refusal, `person|case|topic|message|channel|attachment`).
func englishScopeTables() string {
	names := make([]string, len(core.ScopeTables))
	for i, table := range core.ScopeTables {
		ref := core.ScopeRef(table, 0)
		if i := strings.LastIndex(ref, ":"); i >= 0 {
			ref = ref[:i]
		}
		names[i] = ref
	}
	return strings.Join(names, "|")
}

// logGroupDecl declares the `log` object: only `log list` is native.
func logGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"add":  {internal: "journal ajouter"}, // delegated to Python
		"list": {internal: "journal lister", decl: logListDecl(), native: logListVerb},
	}
	return groupDecl{object: "log", verbs: verbs, order: sortedVerbs(verbs)}
}

// logListDecl is the leaf reading of `log list`.
func logListDecl() commandDecl {
	return commandDecl{options: []optDecl{
		{flag: "--person", dest: "personne", kind: optText}, //nolint:misspell // internal dest name
		{flag: "--case", dest: "dossier", kind: optInt},     //nolint:misspell // internal dest name
		{flag: "--type", dest: "type", kind: optChoice, choices: journalTypeValues},
		{flag: "--limit", dest: "limite", kind: optInt}, //nolint:misspell // internal dest name
	}}
}

// logListVerb answers `log list` natively.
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

// linkGroupDecl declares the `link` object: only `link search` is native.
func linkGroupDecl() groupDecl {
	verbs := map[string]verbDecl{
		"search": {internal: "lien chercher", decl: linkSearchDecl(), native: linkSearchVerb},
	}
	return groupDecl{object: "link", verbs: verbs, order: sortedVerbs(verbs)}
}

// linkSearchDecl is the leaf reading of `link search`.
func linkSearchDecl() commandDecl {
	return commandDecl{positionals: []posDecl{
		{name: "systeme", required: true}, //nolint:misspell // internal positional name
		{name: "valeur", required: true},  //nolint:misspell // internal positional name
	}}
}

// linkSearchVerb answers `link search` natively.
func linkSearchVerb(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) int {
	system := v.pos(0)
	value := v.pos(1)
	known := core.KnownLinkSystems(core.IntegratedConnectors)
	if !core.IsKnownLinkSystem(system, known) {
		reason := native.rt.tr.T("msg.services_memoire.unknown_system", //nolint:misspell // internal message key
			core.StringParam("systeme", system), core.StringParam("attendus", strings.Join(known, "|"))) //nolint:misspell // internal param names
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
		fld("systeme", core.StringValue(result.System)),           //nolint:misspell // internal key, translated at the boundary
		fld("valeur", core.StringValue(result.Value)),             //nolint:misspell // internal key, translated at the boundary
		fld("liens", core.ListValue(linkHitValues(result.Links))), //nolint:misspell // internal key, translated at the boundary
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

// linkHitValues is the links block of `link search`.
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

// linkMessageValues is the recent-messages block of a linked case.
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

// linkLogValues is the recent log lines of a linked case or ticket.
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

// runNote answers the `note` group.
func runNote(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, noteGroupDecl())
}

// runLog answers the `log` group.
func runLog(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, logGroupDecl())
}

// runLink answers the `link` group.
func runLink(argv []string, req request, prog0 string, stdout, stderr io.Writer) int {
	return runGroup(argv, req, prog0, stdout, stderr, linkGroupDecl())
}
