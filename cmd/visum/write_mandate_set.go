// The native `mandate set` (ported from `cmd_mandat_poser` of `assistant/services_regles.py`): a mandate with at
// least one matrix line, proposed, or active at once when the owner's approval backs it. The lines are checked
// and their references resolved before anything is written; the end date is read in the configured zone.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// mandateSetDecl is the native `mandate set`.
func mandateSetDecl() verbDecl {
	return verbDecl{
		internal: "mandat poser", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--title", dest: "titre", kind: optText, required: true, help: "arg.mandate set.title"},                         //nolint:misspell // internal dest name
			{flag: "--text", dest: "texte", kind: optText, help: "arg.texte"},                                                      //nolint:misspell // internal dest name
			{flag: "--channel", dest: "canal", kind: optText, help: "arg.canal"},                                                   //nolint:misspell // internal dest name
			{flag: "--channel-type", dest: "canal_type", kind: optChoice, choices: core.StyleChannelTypes, help: "arg.canal-type"}, //nolint:misspell // internal dest name
			{flag: "--person", dest: "personne", kind: optText, help: "arg.personne"},                                              //nolint:misspell // internal dest name
			{flag: "--topic", dest: "sujet", kind: optText, help: "arg.sujet"},                                                     //nolint:misspell // internal dest name
			{flag: "--group", dest: "groupe", kind: optText, help: "arg.groupe"},                                                   //nolint:misspell // internal dest name
			{flag: "--send", dest: "envoi", kind: optChoice, choices: core.MandateSends, help: "arg.envoi"},                        //nolint:misspell // internal dest name
			{flag: "--mark", dest: "marque", kind: optChoice, choices: core.MandateMarks, help: "arg.mandat poser.marque"},         //nolint:misspell // internal dest name
			{flag: "--marked-text", dest: "texte_marque", kind: optText, help: "arg.mandate set.marked-text"},                      //nolint:misspell // internal dest name
			{flag: "--line", dest: "ligne", kind: optAppendText, convert: convertPairs, help: "arg.ligne"},                         //nolint:misspell // internal dest name
			{flag: "--approval", dest: "parole", kind: optText, help: "arg.parole"},                                                //nolint:misspell // internal dest name
			{flag: "--commitment", dest: "engagement", kind: optFlag, help: "arg.mandat poser.engagement"},
			{flag: "--supervision", dest: "supervision", kind: optChoice, choices: core.MandateSupervisions, help: "arg.mandate set.supervision"},
			{flag: "--expires-at", dest: "expire_le", kind: optText, help: "arg.expire-le"},                                    //nolint:misspell // internal dest name
			{flag: "--origin", dest: "origine", kind: optChoice, choices: core.MandateOrigins, help: "arg.mandate set.origin"}, //nolint:misspell // internal dest name
			{flag: "--justification", dest: "justification", kind: optText, help: "arg.mandate set.justification"},
			{flag: "--ticket", dest: "ticket", kind: optText, help: "arg.mandate set.ticket"},
			keyOption("arg.mandate set.key"),
		}},
		native: mandateSetVerb,
	}
}

// mandateLineFromOptions is the line the `--send` options describe.
func mandateLineFromOptions(v *leafValues) core.MandateLineDraft {
	return core.MandateLineDraft{
		Channel: textOptPtr(v, "canal"), ChannelType: textOptPtr(v, "canal_type"), Person: textOptPtr(v, "personne"), //nolint:misspell // internal dest names
		Group: textOptPtr(v, "groupe"), Topic: textOptPtr(v, "sujet"), Send: textOptPtr(v, "envoi"), //nolint:misspell // internal dest names
		Mark: textOptPtr(v, "marque"), MarkedText: textOptPtr(v, "texte_marque"), //nolint:misspell // internal dest names
	}
}

// resolveMandateLine checks one line and resolves its references (`_ligne`); a refusal is written and its exit
// code answered with false.
func resolveMandateLine(native nativeRead, internal string, draft core.MandateLineDraft, defaultMark string,
	wantJSON bool, stdout, stderr io.Writer) (store.MandateLineRow, int, bool) {
	send, mark, err := core.CheckMandateLine(draft, defaultMark, native.rt.tr)
	if err != nil {
		return store.MandateLineRow{}, writeAppFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	ids, err := native.db.ResolveMandateLine(context.Background(), store.MandateLineRefs{
		Channel: draft.Channel, Person: draft.Person, Group: draft.Group, Topic: draft.Topic})
	if err != nil {
		return store.MandateLineRow{}, lineEntityFailure(native, internal, err, wantJSON, stdout, stderr), false
	}
	if ids.PersonID != nil && ids.GroupID != nil {
		return store.MandateLineRow{}, writeAppFailure(native, internal, core.MandatePersonOrGroupError(native.rt.tr),
			wantJSON, stdout, stderr), false
	}
	return store.MandateLineRow{ChannelID: ids.ChannelID, ChannelType: draft.ChannelType, PersonID: ids.PersonID,
		GroupID: ids.GroupID, TopicID: ids.TopicID, Send: send, Mark: mark, MarkedText: draft.MarkedText}, 0, true
}

// mandateSetVerb answers `mandate set`.
func mandateSetVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	fromOptions := mandateLineFromOptions(v)
	if err := core.CheckMandateOptions(fromOptions, tr); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	defaultMark, err := core.CheckedDefaultMark(defaultMarkOf(native))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	lines := []store.MandateLineRow{}
	if fromOptions.Send != nil {
		line, code, ok := resolveMandateLine(native, internal, fromOptions, defaultMark, wantJSON, stdout, stderr)
		if !ok {
			return code
		}
		lines = append(lines, line)
	}
	for _, text := range v.all("ligne") { //nolint:misspell // internal dest name
		draft, err := core.ParseMandateLineText(text, tr)
		if err != nil {
			return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
		}
		line, code, ok := resolveMandateLine(native, internal, draft, defaultMark, wantJSON, stdout, stderr)
		if !ok {
			return code
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return writeAppFailure(native, internal, core.MandateNeedsLineError(tr), wantJSON, stdout, stderr)
	}
	expires, err := core.MandateExpiry(v.text("expire_le"), func(text string) (string, error) { //nolint:misspell // internal dest name
		return core.HumanToUTCISO(text, native.rt.loc)
	}, tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	var keyID *int64
	if id, named := v.intValue("cle_client"); named { //nolint:misspell // internal dest name
		if _, err := native.db.ActiveClientKey(context.Background(), id); err != nil {
			return clientKeyFailure(native, internal, id, err, wantJSON, stdout, stderr)
		}
		keyID = &id
	}
	approval := store.MandateApproval{}
	if reference := textOptPtr(v, "parole"); reference != nil { //nolint:misspell // internal dest name
		var outcome *gateOutcome
		if approval, outcome = requireApproval(native, v, internal, reference, wantJSON, stdout, stderr); outcome != nil {
			return outcome.code
		}
	}
	origin, err := core.MandateOrigin(v.choice("origine"), approval.ID != 0, tr) //nolint:misspell // internal dest name
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	supervision := v.choice("supervision")
	if supervision == "" {
		supervision = core.SupervisionPerPhase
	}
	ctx := context.Background()
	id, outside, err := native.db.MandateCreate(ctx, store.MandateCreateInput{
		Title: v.text("titre"), Text: textOptPtr(v, "texte"), Origin: origin, Supervision: supervision, //nolint:misspell // internal dest names
		ExpiresAt: expires, Justification: textOptPtr(v, "justification"), Ticket: textOptPtr(v, "ticket"),
		Commitment: v.flag("engagement"), KeyID: keyID, Lines: lines, By: v.globals.actor, Approval: approval,
		Now: nowISO(native), ActivationReason: tr.T("msg.services_regles.set_on_owner_word"),
	})
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	warnings := notesWarning(native, id, approval, outside)
	withoutTopic, err := native.db.MandateAutoLinesWithoutTopic(ctx, id)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if withoutTopic > 0 {
		warnings = append(warnings, tr.M("msg.services_regles.auto_line_without_topic", core.IntParam("id", id)))
	}
	if v.flag("engagement") && approval.ID == 0 {
		warnings = append(warnings, tr.M("msg.services_regles.commitment_mandate_stays_proposed", core.IntParam("id", id)))
	}
	return mandateAnswer(native, internal, id, []core.Field{fld("actif", core.BoolValue(approval.ID != 0))}, //nolint:misspell // internal key, translated at the boundary
		warnings, wantJSON, stdout, stderr)
}
