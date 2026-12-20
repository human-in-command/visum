// The native `register note` (ported from `cmd_registre_noter` of `assistant/services_envoi.py`): a decision-log
// entry for a message that calls for a reply, even with no action. It needs no approval of the owner. A reply read
// from a file (`--file`) goes through the attachment path rules, which are not ported yet: Python answers the whole
// command line then, before anything is written.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// registerNoteDecl is the native `register note MESSAGE --judgment yes|no --reason ... [--options ...] [--text ...]`.
func registerNoteDecl() verbDecl {
	return verbDecl{
		internal: "registre noter",
		decl: commandDecl{
			positionals: []posDecl{{name: "message", required: true, isInt: true}},
			options: []optDecl{
				{flag: "--judgment", dest: "jugement", kind: optChoice, choices: registerJudgmentValues, required: true},
				{flag: "--reason", dest: "raison", kind: optText, required: true},
				{flag: "--options", dest: "options", kind: optAppendText},
				{flag: "--text", dest: "texte", kind: optText},
				{flag: "--file", dest: "fichier", kind: optText},
			},
		},
		native: registerNoteVerb,
	}
}

// registerNoteVerb answers `register note`.
func registerNoteVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	if v.has("fichier") {
		return handToPython(native, v, stdout, stderr)
	}
	options, err := core.RegisterNoteOptions(v.all("options"))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	messageID := v.posInt(0)
	done, err := native.db.RegisterNote(ctx, store.RegisterNoteInput{
		MessageID: messageID, Text: core.RegisterNoteText(v.text("texte")), Options: options,
		Judgment: v.choice("jugement"), Reason: v.text("raison"), By: v.globals.actor,
		Now: nowISO(native), DefaultMark: defaultMarkOf(native)})
	if err != nil {
		if errors.Is(err, store.ErrMessageNotFound) {
			reason := native.rt.tr.T("msg.services_envoi.message_not_found", core.IntParam("id", messageID))
			return failCode(native, internal, "message_introuvable", reason, wantJSON, stdout, stderr)
		}
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	card, err := native.db.ProposalShow(ctx, done.ProposalID)
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	data := objectOf(
		fld("proposition", proposalProfileValue(card.Proposal)),
		fld("mode", objectOf(
			fld("envoi", core.StringValue(done.Send)),
			fld("marque", core.StringValue(done.Mark)),
			fld("regle_mode_id", int64PtrValue(done.RuleID)),
		)),
	)
	return succeed(native, internal, data, nil, wantJSON, stdout, stderr)
}
