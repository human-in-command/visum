// The native case writes (ported from `dossier_ouvrir`, `dossier_etat`, `dossier_lier` and
// `dossier_delier` of `assistant/services_memoire.py`): `case open` opens a case with its burst,
// `case state` changes its status with the closure cascade, `case link` attaches an external
// object and `case unlink` removes one on the owner's approval. The SQL is the store's, the pure
// rules the core's; this file reads the options, gates the approvals and words the refusals.

//nolint:misspell // the internal command names of the registry are French, byte for byte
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

// caseOpenDecl is the native
// `case open <title> [--topic ...] [--deadline ...] [--person ...] [--from-message ...] [--state ...] [--never-retry]`.
func caseOpenDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "title", required: true, help: "arg.case open.title"}},
		options: []optDecl{
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.dossier ouvrir.sujet"},                                 //nolint:misspell // internal dest name
			{flag: "--deadline", dest: "echeance", kind: optText, help: "arg.dossier ouvrir.echeance"},                        //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.dossier ouvrir.personne"},                    //nolint:misspell // internal dest name
			{flag: "--from-message", dest: "depuis_message", kind: optText, help: "arg.dossier ouvrir.depuis-message"},        //nolint:misspell // internal dest name
			{flag: "--state", dest: "etat", kind: optChoice, choices: core.ActiveCaseStates, help: "arg.dossier ouvrir.etat"}, //nolint:misspell // internal dest name
			{flag: "--never-retry", dest: "ne_jamais_relancer", kind: optFlag, help: "arg.case open.never-retry"},             //nolint:misspell // internal dest name
		},
	}
}

// caseStateDecl is the native
// `case state <id> --state <state> [--reason ...] [--deadline ...] [--dry-run] [--approval ...]`.
func caseStateDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, help: "arg.case state.id"}},
		options: []optDecl{
			{flag: "--state", dest: "etat", kind: optChoice, choices: caseStateValues, required: true, help: "arg.etat"}, //nolint:misspell // internal dest name
			{flag: "--reason", dest: "raison", kind: optText, help: "arg.raison"},                                        //nolint:misspell // internal dest name
			{flag: "--deadline", dest: "echeance", kind: optText, help: "arg.dossier etat.echeance"},                     //nolint:misspell // internal dest name
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.simuler"},                                       //nolint:misspell // internal dest name
			approvalOption(false),
		},
	}
}

// caseLinkDecl is the native `case link <id> <system> <value> [--type ...] [--caption ...]`.
func caseLinkDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{
			{name: "id", required: true, help: "arg.case link.id"}, {name: "system", required: true, help: "arg.dossier lier.systeme"}, {name: "value", required: true, help: "arg.case link.value"},
		},
		options: []optDecl{
			{flag: "--type", dest: "type", kind: optText, help: "arg.case link.type"},          //nolint:misspell // internal dest name
			{flag: "--caption", dest: "libelle", kind: optText, help: "arg.case link.caption"}, //nolint:misspell // internal dest name
		},
	}
}

// caseUnlinkDecl is the native `case unlink <id> --approval <reference>`.
func caseUnlinkDecl() commandDecl {
	return commandDecl{
		positionals: []posDecl{{name: "id", required: true, isInt: true, help: "arg.dossier delier.id"}},
		options:     []optDecl{approvalOption(true)},
	}
}

// caseOpenVerb answers `case open`.
func caseOpenVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	title := pythonStrip(v.pos(0))
	if title == "" {
		reason := native.rt.tr.T("msg.services_memoire.empty_title") //nolint:misspell // internal message key
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	var topicID int64
	if ref := textOptPtr(v, "sujet"); ref != nil && *ref != "" {
		topic, err := native.db.TopicFindExact(context.Background(), *ref)
		if err != nil {
			if errors.Is(err, store.ErrTopicNotFound) {
				reason := native.rt.tr.T("msg.services_memoire.topic_not_found", //nolint:misspell // internal message key
					core.StringParam("ref", strings.TrimSpace(*ref))) //nolint:misspell // locale parameter name
				return failCode(native, internal, "sujet_introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
			}
			return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
		}
		topicID = topic.ID
	}
	warnings := []string{}
	people := []int64{}
	for _, ref := range v.all("personne") {
		id, code, ok := resolveCasePerson(native, ref, internal, wantJSON, stdout, stderr, &warnings)
		if !ok {
			return code
		}
		people = append(people, id)
	}
	state := "ouvert" //nolint:misspell // stored default state, shared with Python
	if standing := v.choice("etat"); standing != "" {
		state = standing
	}
	deadline, code, ok := caseDeadline(native, v, state, "", internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	var fromID int64
	if ref := textOptPtr(v, "depuis_message"); ref != nil && *ref != "" {
		id, err := strconv.ParseInt(strings.TrimSpace(*ref), 10, 64)
		if err != nil {
			reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
				core.StringParam("nom", native.rt.tr.T("label.table.message")), core.StringParam("valeur", *ref)) //nolint:misspell // internal param names
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		fromID = id
	}
	result, err := native.db.CaseOpen(context.Background(), store.CaseOpenInput{
		Title: title, TopicID: topicID, PeopleIDs: people, State: state, Deadline: deadline, //nolint:misspell // internal dest names
		NeverRetry: v.flag("ne_jamais_relancer"), FromID: fromID,
		By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		if errors.Is(err, store.ErrMessageNotFound) {
			code, reason := messageNotFoundRefusal(native, fromID)
			return failCode(native, internal, code, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("id", core.IntValue(result.ID)),
		fld("titre", core.StringValue(result.Title)), //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(result.State)),  //nolint:misspell // internal key, translated at the boundary
	}
	if result.Deadline != "" {
		fields = append(fields, fld("echeance_paris", caseDeadlineValue(result.Deadline, native.rt.loc))) //nolint:misspell // internal key, translated at the boundary
	}
	if result.From {
		fields = append(fields, fld("rattaches", int64ListValue(result.Attached))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), warnings, wantJSON, stdout, stderr)
}

// caseStateVerb answers `case state`.
func caseStateVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	raw := v.pos(0)
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", caseLabel(native)), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	current, err := native.db.CaseFind(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrCaseNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", caseLabel(native)), core.IntParam("id", id)) //nolint:misspell // internal param name
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	dryRun := v.flag("a_sec") //nolint:misspell // internal dest name
	paroleID := int64(0)
	if !dryRun {
		got, gateCode, gateOK := memoryApproval(native, v, internal, false, wantJSON, stdout, stderr)
		if !gateOK {
			return gateCode
		}
		paroleID = got
	}
	state := v.choice("etat") //nolint:misspell // internal dest name
	deadline, code, ok := caseDeadline(native, v, state, current.State, internal, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	result, err := native.db.CaseState(context.Background(), store.CaseStateInput{
		CaseID: id, State: state, Reason: textOptPtr(v, "raison"), Deadline: deadline, //nolint:misspell // internal dest names
		DryRun: dryRun, ParoleID: paroleID, By: v.globals.actor, Now: nowISO(native)})
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("id", core.IntValue(result.ID)),
		fld("avant", core.StringValue(result.Before)), //nolint:misspell // internal key, translated at the boundary
		fld("etat", core.StringValue(result.State)),   //nolint:misspell // internal key, translated at the boundary
	}
	if result.Deadline != "" {
		fields = append(fields, fld("echeance_paris", caseDeadlineValue(result.Deadline, native.rt.loc))) //nolint:misspell // internal key, translated at the boundary
	}
	if result.Closing {
		fields = append(fields,
			fld("messages_clos", int64ListValue(result.Closed)),     //nolint:misspell // internal key, translated at the boundary
			fld("raison_messages", core.StringValue(result.Reason))) //nolint:misspell // internal key, translated at the boundary
	}
	if dryRun {
		fields = append(fields, fld("a_sec", core.BoolValue(true))) //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// caseLinkVerb answers `case link`.
func caseLinkVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	raw := v.pos(0)
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", caseLabel(native)), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	caseInfo, err := native.db.CaseFind(context.Background(), id)
	if err != nil {
		if errors.Is(err, store.ErrCaseNotFound) {
			reason := native.rt.tr.T("msg.services_memoire.not_found", //nolint:misspell // internal message key
				core.StringParam("nom", caseLabel(native)), core.IntParam("id", id)) //nolint:misspell // internal param name
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr) //nolint:misspell // internal error code
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	system := v.pos(1)
	known := core.KnownLinkSystems(core.IntegratedConnectors)
	if !core.IsKnownLinkSystem(system, known) {
		reason := native.rt.tr.T("msg.services_memoire.unknown_system", //nolint:misspell // internal message key
			core.StringParam("systeme", system), core.StringParam("attendus", strings.Join(known, "|"))) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	linkType := core.LinkTypeDefault(system, v.text("type"), core.IntegratedConnectors)
	lienID, err := native.db.CaseLink(context.Background(), caseInfo.ID, system, linkType, v.pos(2), textOptPtr(v, "libelle")) //nolint:misspell // internal dest name
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("dossier", core.IntValue(caseInfo.ID)),
		fld("lien", core.IntValue(lienID)),
		fld("systeme", core.StringValue(system)), //nolint:misspell // internal key, translated at the boundary
		fld("valeur", core.StringValue(v.pos(2))),
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// caseUnlinkVerb answers `case unlink`: the link is read and validated before the approval gate,
// as the reference reads it, then removed on the owner's approval.
func caseUnlinkVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	raw := v.pos(0)
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		reason := native.rt.tr.T("msg.services_memoire.numeric_id_expected", //nolint:misspell // internal message key
			core.StringParam("nom", "lien"), core.StringParam("valeur", raw)) //nolint:misspell // internal param names
		return failUsage(native, internal, reason, wantJSON, stdout, stderr)
	}
	link, err := native.db.CaseUnlinkCheck(context.Background(), id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrLinkNotFound):
			reason := native.rt.tr.T("msg.services_memoire.link_not_found", core.IntParam("id", id)) //nolint:misspell // internal message key
			return failCode(native, internal, "introuvable", reason, wantJSON, stdout, stderr)       //nolint:misspell // internal error code
		case errors.Is(err, store.ErrLinkNotCase):
			reason := native.rt.tr.T("msg.services_memoire.link_not_case", //nolint:misspell // internal message key
				core.IntParam("id", link.ID),
				core.StringParam("objet", link.ObjectTable+":"+strconv.FormatInt(link.ObjectID, 10))) //nolint:misspell // internal param names
			return failUsage(native, internal, reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	paroleID, code, ok := memoryApproval(native, v, internal, true, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	if err := native.db.CaseUnlink(context.Background(), link, paroleID, v.globals.actor); err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("dossier", core.IntValue(link.ObjectID)),
		fld("lien", core.IntValue(link.ID)),
		fld("systeme", core.StringValue(link.System)), //nolint:misspell // internal key, translated at the boundary
		fld("type", core.StringValue(link.LinkType)),
		fld("valeur", core.StringValue(link.Value)),
		fld("retire", core.BoolValue(true)), //nolint:misspell // internal key, translated at the boundary
	}
	return succeed(native, internal, objectOf(fields...), nil, wantJSON, stdout, stderr)
}

// resolveCasePerson resolves one `case open --person` reference: the reading of
// `resoudre_personne` without the exactness rule — a fuzzy match stands, and the warning says from
// where it was resolved.
func resolveCasePerson(native nativeRead, ref, internal string, wantJSON bool,
	stdout, stderr io.Writer, warnings *[]string) (int64, int, bool) {
	trimmed := strings.TrimSpace(ref)
	person, err := native.db.ResolvePersonWrite(context.Background(), ref)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrPersonNotFound):
			refusal := personNotFoundRefusal(native, trimmed)
			return 0, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), false
		case errors.Is(err, store.ErrAmbiguousPerson):
			refusal := ambiguousPersonRefusal(native, trimmed)
			return 0, failCode(native, internal, refusal.code, refusal.reason, wantJSON, stdout, stderr), false
		default:
			return 0, failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
		}
	}
	if person.Fuzzy {
		*warnings = append(*warnings, native.rt.tr.T("msg.services_memoire.resolved_from", //nolint:misspell // internal message key
			core.StringParam("ref", trimmed), core.IntParam("id", person.ID),
			core.StringParam("nom", person.Name), core.StringParam("slug", person.Slug))) //nolint:misspell // internal param names
	}
	return person.ID, 0, true
}

// caseDeadline reads the `--deadline` option and, when it never stood and the case waits for the
// owner while its state stands, the working-days deadline of `[case] waiting_owner_days`. The
// current state ("" for a new case) says whether the state stands.
func caseDeadline(native nativeRead, v *leafValues, state, current, internal string, wantJSON bool,
	stdout, stderr io.Writer) (string, int, bool) {
	if text := textOptPtr(v, "echeance"); text != nil && *text != "" { //nolint:misspell // internal dest name
		parsed, err := core.DeadlineInstant(*text, native.rt.loc)
		if err != nil {
			reason := native.rt.tr.T("msg.services_memoire.bad_date", core.StringParam("texte", *text)) //nolint:misspell // internal message key
			return "", failUsage(native, internal, reason, wantJSON, stdout, stderr), false
		}
		return parsed, 0, true
	}
	if state != core.CaseStateWaitingOwner || current == state {
		return "", 0, true
	}
	parsed, err := core.WaitingOwnerDeadline(nowISO(native), waitingOwnerDays(native), native.rt.loc)
	if err != nil {
		return "", failUsage(native, internal, err.Error(), wantJSON, stdout, stderr), false
	}
	return parsed, 0, true
}

// caseDeadlineValue is the `echeance_paris` field: the stored UTC instant as the owner reads it.
func caseDeadlineValue(raw string, loc *time.Location) core.Value {
	parsed, err := core.ParseUTC(raw)
	if err != nil {
		return core.StringValue(raw)
	}
	return core.StringValue(core.LocalISO(parsed, loc))
}

// waitingOwnerDays is `[case] waiting_owner_days`: the working days before a case waiting for the
// owner is due, the default when the setting is absent or not a positive count.
func waitingOwnerDays(native nativeRead) int {
	if days, err := strconv.Atoi(native.conf.Opt("case", "waiting_owner_days")); err == nil && days > 0 {
		return days
	}
	return core.DefaultWaitingOwnerDays
}
