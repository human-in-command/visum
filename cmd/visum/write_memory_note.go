// The reference order is kept exactly: scope read, its object there, text there, then the approval gate,
// which runs before anything is written.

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

// The owner's approval is required of the owner's own note, never of the assistant's; an assistant note on an
// attachment takes the place of the previous one.
func noteAddVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	on := v.pos(0)
	table, id, err := core.ParseScopeRef(on)
	if err != nil {
		reason := badScopeText(native.rt.tr, on)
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
	if paroleID == 0 && core.NoteStatedByOwner(v.text("source")) {
		originWarnings = append(originWarnings, native.rt.tr.T("msg.services_memoire.note_without_approval")) //nolint:misspell // internal message key
	}
	return succeed(native, internal, objectOf(fields...), originWarnings, wantJSON, stdout, stderr)
}

func noteRemoveDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.note remove.id"}},
		options: []optDecl{
			{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"}, //nolint:misspell // internal dest name
			approvalOption(false),
		},
	}
}

// Removing a note corrects the base's knowledge, so the owner's verified word is always required,
// except on an already retired note, which changes nothing.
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

// The owner's approval stays optional, but a given one must be verifiable and is traced with the entry.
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

func logAddCaseID(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	raw := v.text("dossier") //nolint:misspell // internal dest name
	if raw == "" {
		return 0, 0, true
	}
	return caseIDOfRef(native, raw, internal, wantJSON, stdout, stderr)
}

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

func logAddTopicID(native nativeRead, v *leafValues, internal string, wantJSON bool,
	stdout, stderr io.Writer) (int64, int, bool) {
	ref := v.text("sujet") //nolint:misspell // internal dest name
	if ref == "" {
		return 0, 0, true
	}
	return topicIDOfRef(native, ref, internal, wantJSON, stdout, stderr)
}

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

func numericIDReason(native nativeRead, label, raw string) string {
	return native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
		core.StringParam("nom", label), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
}

// A value that reads as no instant is answered as written: a write never crashes on a bad row.
func localISOValue(raw string, loc *time.Location) core.Value {
	parsed, err := core.ParseUTC(raw)
	if err != nil {
		return core.StringValue(raw)
	}
	return core.StringValue(core.LocalISO(parsed, loc))
}
