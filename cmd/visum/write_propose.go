// The native `propose MESSAGE` (ported from `cmd_proposer` of `assistant/services_envoi.py`): the draft reply to a
// received message, recorded for the owner without posting anything. The burst the message belongs to is looked for,
// the mode is locked, the guardrails (unread attachments, a matrix that forbids any reply, an owner reaction) refuse
// before anything is written, then the content and the tone of the text are checked and the proposal is written with
// the status of the messages it covers. `--person` (a first message to somebody) and `--file` are Python's whole until
// they are ported: the line is handed over before anything is read or written.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"io"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// proposeDecl is the native `propose [MESSAGE] [--person P ...] --judgment yes|no --reason ... [--text ...] [--exact]`.
func proposeDecl() verbDecl {
	return verbDecl{
		internal: "proposer",
		decl: commandDecl{
			positionals: []posDecl{{name: "message", isInt: true}},
			options: []optDecl{
				{flag: "--person", dest: "personne", kind: optAppendText},
				{flag: "--account", dest: "compte", kind: optText},
				{flag: "--text", dest: "texte", kind: optText},
				{flag: "--file", dest: "fichier", kind: optText},
				{flag: "--judgment", dest: "jugement", kind: optChoice, choices: registerJudgmentValues, required: true},
				{flag: "--reason", dest: "raison", kind: optText, required: true},
				{flag: "--options", dest: "options", kind: optAppendText},
				{flag: "--exact", dest: "exact", kind: optFlag},
				{flag: "--despite-reaction", dest: "malgre_reaction", kind: optFlag},
			},
		},
		native: proposeVerb,
	}
}

// proposeRun is one native `propose MESSAGE`.
type proposeRun struct {
	native   nativeRead
	v        *leafValues
	internal string
	wantJSON bool
	stdout   io.Writer
	stderr   io.Writer
	warnings []string
}

func (r *proposeRun) fail(err error) int {
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr)
}

func (r *proposeRun) failStore(err error) int {
	return failUsage(r.native, r.internal, err.Error(), r.wantJSON, r.stdout, r.stderr)
}

// proposeVerb answers `propose`.
func proposeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	if len(v.all("personne")) > 0 || v.has("fichier") {
		return handToPython(native, v, stdout, stderr)
	}
	run := &proposeRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	if v.pos(0) == "" {
		return run.failStore(errors.New(native.rt.tr.T("msg.services_envoi.propose_message_or_person")))
	}
	return run.execute(context.Background(), v.posInt(0))
}

func (r *proposeRun) execute(ctx context.Context, messageID int64) int {
	tr := r.native.rt.tr
	message, channel, err := r.native.db.ProposeMessage(ctx, messageID)
	if err != nil {
		if errors.Is(err, store.ErrMessageNotFound) {
			reason := tr.T("msg.services_envoi.message_not_found", core.IntParam("id", messageID))
			return failCode(r.native, r.internal, "message_introuvable", reason, r.wantJSON, r.stdout, r.stderr)
		}
		return r.failStore(err)
	}
	text := core.RegisterNoteText(r.v.text("texte"))
	if text == nil {
		return r.failStore(errors.New(tr.T("msg.services_envoi.propose_text_required")))
	}
	target, err := r.native.db.ProposeTargetOf(ctx, message, channel, r.v.flag("exact"))
	if err != nil {
		return r.failStore(err)
	}
	facts, err := r.native.db.ProposeFactsOf(ctx, target, nowISO(r.native), defaultMarkOf(r.native), tr)
	if err != nil {
		return r.failStore(err)
	}
	facts.Checks.Despite = r.v.flag("malgre_reaction")
	if refusals := core.ProposeRefusals(facts.Checks, r.native.rt.loc, tr); len(refusals) > 0 {
		return r.fail(core.NewRefusals(refusals...))
	}
	return r.checkAndWrite(ctx, target, facts, *text)
}

// checkAndWrite checks the content and the tone of the text, writes the proposal, and answers.
func (r *proposeRun) checkAndWrite(ctx context.Context, target store.ProposeTarget, facts store.ProposeFacts, text string) int {
	tr := r.native.rt.tr
	if warning := core.DespiteReactionWarning(facts.Checks.OwnerReactions, r.native.rt.loc, tr); warning != "" {
		r.warnings = append(r.warnings, warning)
	}
	r.warnings = append(r.warnings, core.TextWarnings(text, tr)...)
	findings := core.CheckContent(text, r.contentTarget(ctx, target), r.markOf(facts.Mode))
	r.warnings = append(r.warnings, core.ContentWarnings(findings, true, tr)...)
	tone, toneFound, err := r.native.db.ProposeTone(ctx, store.ProposeToneInput{Text: text, Target: target,
		PersonIDs: facts.PersonIDs()}, tr)
	if err != nil {
		return r.failStore(err)
	}
	var toneStored *string
	if toneFound {
		if warning := core.ToneWarning(tone.Check, tr); warning != "" {
			r.warnings = append(r.warnings, warning)
		}
		stored, err := core.PythonJSON(tone.Value)
		if err != nil {
			return r.failStore(err)
		}
		toneStored = &stored
	}
	options := r.v.all("options")
	if len(options) == 0 {
		options = core.DefaultProposalOptions(tr)
	}
	storedOptions, err := core.RegisterNoteOptions(options)
	if err != nil {
		return r.failStore(err)
	}
	id, err := r.native.db.ProposeWrite(ctx, store.ProposeWriteInput{Target: target, Facts: facts, Text: text,
		Options: *storedOptions, Judgment: r.v.choice("jugement"), Reason: r.v.text("raison"), ToneCheck: toneStored,
		By: r.v.globals.actor, Now: nowISO(r.native), Translator: tr})
	if err != nil {
		return r.failStore(err)
	}
	return r.answer(ctx, target, facts, text, id, findings, toneFound, tone)
}

// markOf is the mark the content is checked against: the marked text of a marked mode, none otherwise.
func (r *proposeRun) markOf(mode core.SendMode) string {
	if mode.Mark == core.MarkMarquee && mode.MarkedText != nil {
		return *mode.MarkedText
	}
	return ""
}

// plainTextConnectors are the connectors that send plain text only (`TEXTE_BRUT`).
var plainTextConnectors = routedConnectors

// contentTarget is what the text is checked for: plain text when the connector of the conversation sends plain text,
// else the rendering of the conversation type.
func (r *proposeRun) contentTarget(ctx context.Context, target store.ProposeTarget) string {
	system := target.ChannelSystem()
	if system == "" {
		if active, _, err := resolveReactionSource(ctx, r.native); err == nil {
			system = active
		}
	}
	if slices.Contains(plainTextConnectors, system) {
		return core.ContentTargetPlain
	}
	return core.ContentTargetFor(target.ChannelType(), target.ChannelType() == core.ChannelMail)
}

// answer shows the proposal written, with the card, the block to know and what the other conversations did.
func (r *proposeRun) answer(ctx context.Context, target store.ProposeTarget, facts store.ProposeFacts, text string,
	proposalID int64, findings []core.ContentFinding, toneFound bool, tone store.ToneResult) int {
	tr := r.native.rt.tr
	card, err := r.native.db.ProposalShow(ctx, proposalID)
	if err != nil {
		return r.failStore(err)
	}
	shown := r.native.db.ProposeShownOf(ctx, store.ProposeShownInput{Target: target, PersonIDs: facts.PersonIDs(),
		ProposalID: proposalID, Text: text, Now: nowISO(r.native), Location: r.native.rt.loc,
		FreshnessMin: freshnessThreshold(r.native.conf), Translator: tr})
	r.warnings = append(r.warnings, shown.Warnings...)
	explanation := make([]core.Value, len(facts.Mode.Explanation))
	for i, line := range facts.Mode.Explanation {
		explanation[i] = core.StringValue(line)
	}
	fields := []core.Field{
		fld("proposition", proposalProfileValue(card.Proposal)),
		fld("mode", objectOf(
			fld("envoi", core.StringValue(facts.Mode.Send)),
			fld("marque", core.StringValue(facts.Mode.Mark)),
			fld("regle_mode_id", int64PtrValue(facts.Mode.RuleID)),
			fld("explication", core.ListValue(explanation)),
		)),
	}
	if toneFound {
		fields = append(fields, fld("tone_check", tone.Value))
	}
	fields = append(fields, fld("content_check", core.ContentFindingsValue(findings)), fld("bridge", core.NullValue()),
		fld("carte", shown.Card), fld("a_savoir", core.ObjectValue(shown.ToKnow)))
	if shown.Activity != nil {
		r.warnings = append(r.warnings, core.ActivityAlertText(shown.Activity, tr))
		fields = append(fields, fld("activite_externe", core.ActivityPreviewValue(shown.Activity)))
	}
	if shown.Freshness != nil {
		r.warnings = append(r.warnings, shown.Freshness.Warning)
		fields = append(fields, fld("fraicheur_collecte", core.FreshnessReportValue(shown.Freshness)))
	}
	if note := r.burstNote(target); note != nil || len(target.Precedents) > 0 {
		fields = append(fields, fld("rafale", r.burstValue(target, note)))
	}
	return succeed(r.native, r.internal, objectOf(fields...), r.warnings, r.wantJSON, r.stdout, r.stderr)
}

// burstNote tells the burst moved the proposal to a later message than the one asked, nil when it did not.
func (r *proposeRun) burstNote(target store.ProposeTarget) *string {
	if !target.Retargeted() {
		return nil
	}
	note := r.native.rt.tr.T("msg.services_envoi.burst_targeted",
		core.IntParam("cible", target.TargetID()), core.IntParam("demande", target.RequestedID))
	return &note
}

func (r *proposeRun) burstValue(target store.ProposeTarget, note *string) core.Value {
	noteValue := core.NullValue()
	if note != nil {
		noteValue = core.StringValue(*note)
	}
	ids := make([]core.Value, 0, len(target.Precedents))
	for _, id := range target.PrecedentIDs() {
		ids = append(ids, core.IntValue(id))
	}
	return objectOf(fld("note", noteValue), fld("message_vise", core.IntValue(target.TargetID())),
		fld("precedents", core.ListValue(ids)))
}
