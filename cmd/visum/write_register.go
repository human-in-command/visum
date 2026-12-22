// The native `register note` (ported from `cmd_registre_noter` of `assistant/services_envoi.py`): a decision-log
// entry for a message that calls for a reply, even with no action. It needs no approval of the owner. A reply read
// from a file (`--file`) goes through the attachment path rules.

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
			positionals: []posDecl{{name: "message", required: true, isInt: true, help: "arg.message"}},
			options: []optDecl{
				{flag: "--judgment", dest: "jugement", kind: optChoice, choices: registerJudgmentValues, required: true, help: "arg.registre noter.jugement"},
				{flag: "--reason", dest: "raison", kind: optText, required: true, help: "arg.registre noter.raison"},
				{flag: "--options", dest: "options", kind: optAppendText, help: "arg.registre noter.options"},
				{flag: "--text", dest: "texte", kind: optText, help: "arg.registre noter.texte"},
				{flag: "--file", dest: "fichier", kind: optText, help: "arg.fichier"},
			},
		},
		native: registerNoteVerb,
	}
}

// registerNoteVerb answers `register note`.
func registerNoteVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	options, err := core.RegisterNoteOptions(v.all("options"))
	if err != nil {
		return failUsage(native, internal, err.Error(), wantJSON, stdout, stderr)
	}
	ctx := context.Background()
	messageID := v.posInt(0)
	if v.text("fichier") != "" {
		// An unknown message is answered before the file is read, as the reference orders it.
		if _, _, err := native.db.ProposeMessage(ctx, messageID); err != nil {
			return registerNoteFailure(native, internal, messageID, err, wantJSON, stdout, stderr)
		}
	}
	text, err := readMailTextArg(v, native.rt.tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	done, err := native.db.RegisterNote(ctx, store.RegisterNoteInput{
		MessageID: messageID, Text: core.RegisterNoteText(text), Options: options,
		Judgment: v.choice("jugement"), Reason: v.text("raison"), By: v.globals.actor,
		Now: nowISO(native), DefaultMark: defaultMarkOf(native)})
	if err != nil {
		return registerNoteFailure(native, internal, messageID, err, wantJSON, stdout, stderr)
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

// registerNoteFailure answers a failed read or write of the note's message.
func registerNoteFailure(native nativeRead, internal string, messageID int64, err error, wantJSON bool,
	stdout, stderr io.Writer) int {
	if errors.Is(err, store.ErrMessageNotFound) {
		reason := native.rt.tr.T("msg.services_envoi.message_not_found", core.IntParam("id", messageID))
		return failCode(native, internal, "message_introuvable", reason, wantJSON, stdout, stderr)
	}
	return writeAppFailure(native, internal, err, wantJSON, stdout, stderr) // a refusal of the store keeps its code
}
