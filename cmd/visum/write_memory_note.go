// The native note and log writes (ported from `note_ajouter`, `note_retirer` and `journal_ajouter`
// of `assistant/services_memoire.py`, issue #442): `note add`, `note remove` and `log add`. The
// reference order is kept exactly: the scope is read, its object must be there, the text must be
// there, then the approval gate runs before anything is written.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// noteAddDecl is the native `note add <on> <text> [--author ...] [--source ...] [--approval ...]`.
func noteAddDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{
			{name: "on", required: true, convert: convertScopeToken, help: "arg.note ajouter.sur"},
			{name: "text", required: true, help: "arg.texte"},
		},
		options: []optDecl{
			{flag: "--author", dest: "auteur", kind: optChoice, choices: core.NoteAuthorValues, help: "arg.note add.author"}, //nolint:misspell // internal dest name
			{flag: "--source", dest: "source", kind: optText, help: "arg.source"},
			approvalOption(false),
			originSpaceOption(),
		},
	}
}

// noteAddVerb answers `note add` (`note_ajouter`): the owner's approval is required of the owner's
// own note, never of the assistant's; an assistant note on an attachment takes the place of the
// previous one.
func noteAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	on := v.pos(0)
	table, id, err := core.ParseScopeRef(on)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.bad_scope", //nolint:misspell // internal message key
			core.StringParam("texte", on), core.StringParam("tables", englishScopeTables())) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	found, err := native.db.NoteTarget(context.Background(), table, id)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	if !found {
		code, reason := noteTargetRefusal(native, table, id)
		if table == "sujet" { //nolint:misspell // stored table name, shared with Python
			return writeFailure(internal, &core.AppError{Code: code, Reason: reason, Fix: reachTopicFix(native)},
				native.now, native.rt.loc, native.rt.tr, wantJSON, stdout, stderr)
		}
		return failCode(native, internal, code, reason, wantJSON, stdout, stderr)
	}
	text := pythonStrip(v.pos(1))
	if text == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_text") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	author := v.choice("auteur") //nolint:misspell // internal dest name
	if author == "" {
		author = "assistant" //nolint:misspell // stored default author, shared with Python
	}
	paroleID, gateCode, gateOK := memoryApproval(native, v, internal, core.NoteApprovalRequired(author),
		wantJSON, stdout, stderr)
	if !gateOK {
		return gateCode
	}
	var originWarnings []string
	if table, _, err := core.ParseScopeRef(on); err == nil && table == "personne" {
		var originCode int
		var originOK bool
		originWarnings, originCode, originOK = declareOrigin(native, v, v.text("source"), internal, wantJSON, stdout, stderr)
		if !originOK {
			return originCode
		}
	}
	result, err := native.db.NoteAdd(context.Background(), store.NoteAddInput{
		On: on, Text: text, Author: author, Source: textOptPtr(v, "source"), //nolint:misspell // internal dest name
		ParoleID: paroleID, By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("id", core.IntValue(result.ID)),
		fld("sur", core.StringValue(result.On)), //nolint:misspell // internal key, translated at the boundary
	}
	if result.ReplacesID != nil {
		fields = append(fields, fld("remplace_id", core.IntValue(*result.ReplacesID))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), originWarnings, wantJSON, stdout, stderr)
}

// noteRemoveDecl is the native `note remove <id> [--reason ...] [--approval ...]`.
func noteRemoveDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.note remove.id"}},
		options: []optDecl{
			{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"}, //nolint:misspell // internal dest name
			approvalOption(false),
		},
	}
}

// noteRemoveVerb answers `note remove` (`note_retirer`): a note is knowledge of the base, removing
// one is a correction, so the owner's verified word is always required — except when the note is
// already retired, which changes nothing and is answered as such.
func noteRemoveVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	id := v.posInt(0)
	note, err := native.db.NoteFind(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrNoteNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.note_not_found", core.IntParam("id", id)) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)       //nolint:misspell // internal error code
		}
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if note.ValidTo != nil {
		data := objectOf(
			fld("id", core.IntValue(note.ID)),
			fld("deja_retiree", core.BoolValue(true)), //nolint:misspell // internal key, translated at the boundary
		)
		return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
	}
	paroleID, gateCode, gateOK := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr)
	if !gateOK {
		return gateCode
	}
	err = native.db.NoteRemove(context.Background(), store.NoteRemoveInput{
		NoteID: note.ID, Reason: v.text("raison"), By: v.globals.actor, //nolint:misspell // internal dest name
		ParoleID: paroleID, Now: nowISO(native)})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(note.ID)),
		fld("sur", core.StringValue(core.ScopeRef(note.ObjectTable, note.ObjectID))), //nolint:misspell // internal key, translated at the boundary
		fld("retiree", core.BoolValue(true)),                                         //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}

// logAddDecl is the native
// `log add <title> [--type ...] [--text ...] [--person ...] [--case ...] [--topic ...] [--message ...] [--ticket ...] [--date ...] [--approval ...]`.
func logAddDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "title", required: true, help: "arg.log add.title"}},
		options: []optDecl{
			{flag: "--type", dest: "type", kind: optChoice, choices: journalTypeValues, help: "arg.log add.type"},
			{flag: "--text", dest: "texte", kind: optText, help: "arg.texte"},             //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optText, help: "arg.personne"},     //nolint:misspell // internal dest name
			{flag: "--case", dest: "dossier", kind: optText, help: "arg.dossier"},         //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.sujet"},            //nolint:misspell // internal dest name
			{flag: "--message", dest: "message", kind: optText, help: "arg.message"},      //nolint:misspell // internal dest name
			{flag: "--ticket", dest: "ticket", kind: optText, help: "arg.log add.ticket"}, //nolint:misspell // internal dest name
			{flag: "--date", dest: "le", kind: optText, help: "arg.journal ajouter.le"},   //nolint:misspell // internal dest name
			approvalOption(false),
		},
	}
}

// logAddVerb answers `log add` (`journal_ajouter`): the title must be there, every reference is
// resolved exactly (a person may resolve fuzzily, with a warning), and the owner's approval stays
// optional — but a given one must be verifiable and is traced with the entry.
func logAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	title := pythonStrip(v.pos(0))
	if title == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_title") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	warnings := []string{}
	var personID int64
	if ref := v.text("personne"); ref != "" { //nolint:misspell // internal dest name
		id, code, ok := resolveCasePerson(native, ref, internal, wantJSON, stdout, stderr, &warnings)
		if !ok {
			return code
		}
		personID = id
	}
	caseID, code, ok := logAddCaseID(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	topicID, code, ok := logAddTopicID(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	messageID, code, ok := logAddMessageID(native, v, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	paroleID, gateCode, gateOK := memoryApproval(native, v, internal, false, wantJSON, stdout, stderr)
	if !gateOK {
		return gateCode
	}
	at := ""
	if raw := v.text("le"); raw != "" { //nolint:misspell // internal dest name
		parsed, err := core.DeadlineInstant(raw, native.rt.loc)
		if err != nil {
			reason := native.rt.tr.T("msg.services_memoire.bad_date", core.StringParam("texte", raw)) //nolint:misspell // internal message key
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		at = parsed
	}
	result, err := native.db.LogAdd(context.Background(), store.LogAddInput{
		Title: title, Type: v.choice("type"), Text: textOptPtr(v, "texte"), PersonID: personID, //nolint:misspell // internal dest names
		CaseID: caseID, TopicID: topicID, MessageID: messageID, Ticket: textOptPtr(v, "ticket"),
		At: at, ParoleID: paroleID, By: v.globals.actor})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("id", core.IntValue(result.ID)),
		fld("le", localISOValue(result.At, native.rt.loc)), //nolint:misspell // internal key, translated at the boundary
	)
	return succeed(native, internal, data, warnings, wantJSON, stdout, stderr)
}

// logAddCaseID reads `log add --case` (`trouver` on the dossier table): a numeric reference of a case
// that is there.
func logAddCaseID(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	raw := v.text("dossier") //nolint:misspell // internal dest name
	if raw == "" {
		return 0, 0, true
	}
	return caseIDOfRef(native, raw, internal, wantJSON, stdout, stderr)
}

// caseIDOfRef resolves a case reference (`trouver` on the dossier table): numeric, and there.
func caseIDOfRef(native nativeRead, raw, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := numericIDReason(native, caseLabel(native), raw)
		return 0, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	if _, err = native.db.CaseFind(context.Background(), id); err != nil {
		if errors.Is(err, store.ErrCaseNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", caseLabel(native)), core.IntParam("id", id)) //nolint:misspell // internal param name
			return 0, failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr), false //nolint:misspell // internal error code
		}
		return 0, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return id, 0, true
}

// logAddTopicID reads `log add --topic` (`trouver_sujet`): a slug or an id of a topic that is there.
func logAddTopicID(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	ref := v.text("sujet") //nolint:misspell // internal dest name
	if ref == "" {
		return 0, 0, true
	}
	return topicIDOfRef(native, ref, internal, wantJSON, stdout, stderr)
}

// topicIDOfRef resolves a topic reference (`trouver_sujet`): a slug or an id of a topic that is there.
func topicIDOfRef(native nativeRead, ref, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	topic, err := native.db.TopicFindExact(context.Background(), ref)
	if err != nil {
		if errors.Is(err, store.ErrTopicNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.topic_not_found", //nolint:misspell // internal message key
				core.StringParam("ref", strings.TrimSpace(ref))) //nolint:misspell // locale parameter name
			return 0, failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr), false //nolint:misspell // internal error code
		}
		return 0, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return topic.ID, 0, true
}

// logAddMessageID reads `log add --message` (`trouver` on the message table): a numeric reference of
// a message that is there.
func logAddMessageID(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	raw := v.text("message")
	if raw == "" {
		return 0, 0, true
	}
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := numericIDReason(native, native.rt.tr.T("label.table.message"), raw) //nolint:misspell // internal message key
		return 0, failUsage(native, internal, reason, wantJSON, stdout, stderr), false
	}
	if _, err = native.db.MessageFind(context.Background(), id); err != nil {
		if errors.Is(err, store.ErrMessageNotFound) {
			code, reason := messageNotFoundRefusal(native, id)
			return 0, failCode(native, internal, code, reason, wantJSON, stdout, stderr), false
		}
		return 0, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return id, 0, true
}

// noteTargetRefusal is the not-found refusal of the object a note scope names: the label of the
// table, and its catalogue code (a person and a message have their own).
func noteTargetRefusal(native nativeRead, table string, id int64) (string, string) {
	reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
		core.StringParam("nom", native.rt.tr.TOr("label.table."+table, table)), core.IntParam("id", id)) //nolint:misspell // internal param name
	switch table {
	case "personne": //nolint:misspell // stored table name, shared with Python
		return "personne_introuvable", reason //nolint:misspell // internal error code
	case "message":
		return "message_introuvable", reason //nolint:misspell // internal error code
	default:
		return "introuvable", reason //nolint:misspell // internal error code
	}
}

// numericIDReason is the refusal of a reference that must be a number and is not one.
func numericIDReason(native nativeRead, label, raw string) string {
	return native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
		core.StringParam("nom", label), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
}

// localISOValue renders a stored UTC instant in the owner's zone (temps.heure_locale); a value that
// reads as none is answered as written, a write never crashes on a bad row.
func localISOValue(raw string, loc *time.Location) core.Value {
	parsed, err := core.ParseUTC(raw)
	if err != nil {
		return core.StringValue(raw)
	}
	return core.StringValue(core.LocalISO(parsed, loc))
}
