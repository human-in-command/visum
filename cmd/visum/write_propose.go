// The native `propose` (ported from `cmd_proposer` of `assistant/services_envoi.py` and `assistant/services_chat.py`):
// the draft reply to a received message, or a first message to `--person` (with `--account`), recorded for the owner
// without posting anything. For a received message, the burst is looked for, the mode is locked, and the guardrails
// (unread attachments, a matrix that forbids any reply, an owner reaction) refuse before anything is written; for a
// first message, the existing one-to-one chat or prepared pseudo channel is resolved, the mode is checked against the
// matrix, then the content and tone are checked and the proposal is written. `--file` is read under the attachment
// path rules. An unreadable chat config hands over to Python before anything is read or written.

//nolint:misspell // the internal command and dest names of the registry are French, byte for byte
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// proposeDecl is the native `propose [MESSAGE] [--person P ...] --judgment yes|no --reason ... [--text ...] [--exact]`.
func proposeDecl() verbDecl {
	return verbDecl{
		internal: "proposer",
		decl: commandDecl{
			positionals: []posDecl{{name: "message", isInt: true, help: "arg.proposer.message"}},
			options: []optDecl{
				{flag: "--person", dest: "personne", kind: optAppendText, help: "arg.proposer.personne"},
				{flag: "--account", dest: "compte", kind: optText, help: "arg.compte"},
				{flag: "--text", dest: "texte", kind: optText, help: "arg.texte"},
				{flag: "--file", dest: "fichier", kind: optText, help: "arg.fichier"},
				{flag: "--judgment", dest: "jugement", kind: optChoice, choices: registerJudgmentValues, required: true, help: "arg.proposer.jugement"},
				{flag: "--reason", dest: "raison", kind: optText, required: true, help: "arg.proposer.raison"},
				{flag: "--options", dest: "options", kind: optAppendText, help: "arg.proposer.options"},
				{flag: "--exact", dest: "exact", kind: optFlag, help: "arg.proposer.exact"},
				{flag: "--despite-reaction", dest: "malgre_reaction", kind: optFlag, help: "arg.proposer.malgre-reaction"},
			},
		},
		native: proposeVerb,
	}
}

// proposeRun is one native `propose`.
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
	return writeAppFailure(r.native, r.internal, err, r.wantJSON, r.stdout, r.stderr) // a refusal of the store keeps its code
}

// proposeVerb answers `propose`.
func proposeVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	run := &proposeRun{native: native, v: v, internal: internal, wantJSON: wantJSON, stdout: stdout, stderr: stderr}
	msgID := v.posInt(0)
	hasMsg := v.pos(0) != "" && msgID != 0
	hasPerson := len(v.all("personne")) > 0
	if hasMsg == hasPerson {
		return run.failStore(errors.New(native.rt.tr.T("msg.services_envoi.propose_message_or_person")))
	}
	if hasPerson {
		return run.executePerson(context.Background())
	}
	return run.execute(context.Background(), msgID)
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
	raw, err := readMailTextArg(r.v, tr)
	if err != nil {
		return r.fail(err)
	}
	text := core.RegisterNoteText(raw)
	if text == nil {
		return r.failStore(errors.New(tr.T("msg.services_envoi.propose_text_required")))
	}
	target, err := r.native.db.ProposeTargetOf(ctx, message, channel, r.v.flag("exact"))
	if err != nil {
		return r.failStore(err)
	}
	// the reply closes the whole burst: a claim of another on any of its messages refuses it
	if err := requireUnclaimed(ctx, r.native, r.v, target.AnsweredIDs()...); err != nil {
		return r.fail(err)
	}
	facts, err := r.native.db.ProposeFactsOf(ctx, target, nowISO(r.native), defaultMarkOf(r.native), tr)
	if err != nil {
		return r.failStore(err)
	}
	facts.Checks.Despite = r.v.flag("malgre_reaction")
	if refusals := core.ProposeRefusals(facts.Checks, r.native.rt.loc, tr); len(refusals) > 0 {
		return r.fail(core.NewRefusals(refusals...))
	}
	return r.checkAndWrite(ctx, target, facts, *text, facts.PersonIDs(), "", nil)
}

func (r *proposeRun) executePerson(ctx context.Context) int {
	tr := r.native.rt.tr
	raw, err := readMailTextArg(r.v, tr)
	if err != nil {
		return r.fail(err)
	}
	text := core.RegisterNoteText(raw)
	if text == nil {
		return r.failStore(errors.New(tr.T("msg.services_chat.text_required")))
	}
	entries, allAccounts, defSys, err := loadChatAccountsStrict(ctx, r.native)
	if err != nil {
		return r.fail(err)
	}
	chat, err := resolvePersonChat(ctx, r.native, r.v, entries, allAccounts, defSys)
	if err != nil {
		return r.fail(err)
	}
	target, personIDs, names, newChatRender := chat.target, chat.ids, chat.names, chat.render
	// refused before anything is written: a full seal closes writing to them too
	if _, err := refuseSealedTarget(ctx, r.native.db, sealedTarget{people: personIDs, newText: true}, tr); err != nil {
		return r.fail(err)
	}
	facts, err := r.native.db.ProposePersonFactsOf(ctx, target, personIDs, names, nowISO(r.native), defaultMarkOf(r.native), tr)
	if err != nil {
		return r.failStore(err)
	}
	if refusals := core.ProposePersonModeRefusal(facts.Mode, names, tr); len(refusals) > 0 {
		return r.fail(core.NewRefusals(refusals...))
	}
	return r.checkAndWrite(ctx, target, facts, *text, personIDs, names, &newChatRender)
}

// personChat is the conversation a first message to people goes to (`cible_proposer`): its channel, the people, their
// ids and names, and the `nouveau_chat` block that shows it.
type personChat struct {
	target store.ProposeTarget
	people []store.PreflightPersonRow
	ids    []int64
	names  string
	render core.Value
}

// resolvePersonChat resolves `--person` (repeatable): one person is the known chat of two, or else its conversation not
// created yet; several are the group not created yet. Shared by `propose` and `send`.
func resolvePersonChat(ctx context.Context, native nativeRead, v *leafValues, entries []chatAccountEntry,
	allAccounts []core.Compte, defSys string) (personChat, error) {
	tr := native.rt.tr
	var refs []string
	for _, raw := range v.all("personne") {
		if strings.TrimSpace(raw) != "" {
			refs = append(refs, raw)
		}
	}
	people, err := resolveChatRecipients(ctx, native.db, refs, tr)
	if err != nil {
		return personChat{}, err
	}
	requestedAcc := normalizeAccountRequest(allAccounts, v.text("compte"))
	if len(people) >= 2 {
		return resolvePersonGroup(ctx, native, entries, defSys, requestedAcc, people)
	}
	if len(people) == 0 && len(refs) != 1 {
		return personChat{}, &core.AppError{Reason: tr.T("msg.services_chat.person_count")}
	}
	var person store.PreflightPersonRow
	if len(people) == 1 {
		person = people[0]
	} else {
		p, err := native.db.ResolvePersonExact(ctx, refs[0], tr)
		if err != nil {
			return personChat{}, err
		}
		person = *p
	}
	return resolvePersonPair(ctx, native, entries, defSys, requestedAcc, person)
}

func resolvePersonGroup(ctx context.Context, native nativeRead, entries []chatAccountEntry, defSys, requestedAcc string,
	people []store.PreflightPersonRow) (personChat, error) {
	tr := native.rt.tr
	account, err := resolveGroupChatAccount(entries, defSys, requestedAcc, tr)
	if err != nil {
		return personChat{}, err
	}
	pids := make([]int64, len(people))
	names := make([]string, len(people))
	dests := make([]string, len(people))
	for i, p := range people {
		pids[i] = p.ID
		names[i] = p.Name
		dests[i] = fmt.Sprintf("--recipient %d", p.ID)
	}
	namesJoined := strings.Join(names, ", ")
	// Reachability first: a person the connector cannot reach stops here, never sent to a pre-flight that
	// would refuse the same way with `cannot_create_chat`.
	targets, _, err := resolveGroupChatTargets(ctx, native.db, people, tr)
	if err != nil {
		return personChat{}, err
	}
	chRow, err := native.db.FindPseudoGroupChannel(ctx, pids, account.provider)
	if err != nil {
		return personChat{}, err
	}
	if chRow == nil {
		return personChat{}, &core.AppError{
			Reason: tr.M("msg.services_chat.no_group_prepared",
				core.StringParam("noms", namesJoined),
				core.StringParam("destinataires", strings.Join(dests, " "))),
		}
	}
	cid, _ := chRow["id"].(int64)
	createdRef, err := native.db.CreatedGroupChatRef(ctx, cid, account.provider)
	if err != nil {
		return personChat{}, err
	}
	render := core.NewChatGroupRender(&cid, tr.T("msg.services_chat.title_from_preflight"), targets, nil, createdRef, tr)
	return personChat{target: store.ProposeTarget{Channel: chRow, Pseudo: true}, people: people, ids: pids,
		names: namesJoined, render: render}, nil
}

func resolvePersonPair(ctx context.Context, native nativeRead, entries []chatAccountEntry, defSys, requestedAcc string,
	person store.PreflightPersonRow) (personChat, error) {
	tr := native.rt.tr
	choice, err := resolvePairChatChoice(ctx, native, entries, defSys, requestedAcc, person)
	if err != nil {
		return personChat{}, err
	}
	out := personChat{people: []store.PreflightPersonRow{person}, ids: []int64{person.ID}, names: person.Name}
	if choice.existingID != 0 {
		chRow, err := native.db.ChannelRowByID(ctx, choice.existingID)
		if err != nil {
			return personChat{}, err
		}
		cid := choice.existingID
		out.target = store.ProposeTarget{Channel: chRow, Pseudo: false}
		out.render = core.NewChatPairRender(person.Name, true, &cid, choice.discarded, nil, tr)
		return out, nil
	}
	// Reachability first: a person the connector cannot reach stops here, never sent to a pre-flight that
	// would refuse the same way with `cannot_create_chat`.
	pairTarget := targetForConnector(choice.idents, choice.account.meta, choice.countryCode, tr)
	if refusal := core.PairChatRefusal(person.Name, pairTarget, tr); refusal != nil {
		return personChat{}, refusal
	}
	chRow, err := native.db.FindPseudoPairChannel(ctx, person.ID, choice.account.provider, choice.account.accountID)
	if err != nil {
		return personChat{}, err
	}
	if chRow == nil {
		return personChat{}, &core.AppError{
			Reason: tr.M("msg.services_chat.no_pair_chat",
				core.StringParam("nom", person.Name), core.IntParam("id", person.ID)),
		}
	}
	cid, _ := chRow["id"].(int64)
	out.target = store.ProposeTarget{Channel: chRow, Pseudo: true}
	out.render = core.NewChatPairRender(person.Name, false, &cid, nil, &pairTarget, tr)
	return out, nil
}

// checkAndWrite checks the content and the tone of the text, writes the proposal, and answers.
func (r *proposeRun) checkAndWrite(ctx context.Context, target store.ProposeTarget, facts store.ProposeFacts, text string,
	personIDs []int64, recipients string, newChatRender *core.Value) int {
	tr := r.native.rt.tr
	if warning := core.DespiteReactionWarning(facts.Checks.OwnerReactions, r.native.rt.loc, tr); warning != "" {
		r.warnings = append(r.warnings, warning)
	}
	r.warnings = append(r.warnings, core.TextWarnings(text, tr)...)
	findings := core.CheckContent(text, r.contentTarget(ctx, target), r.markOf(facts.Mode))
	r.warnings = append(r.warnings, core.ContentWarnings(findings, true, tr)...)
	tone, toneFound, err := r.native.db.ProposeTone(ctx, store.ProposeToneInput{Text: text, Target: target,
		PersonIDs: personIDs}, tr)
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
	id, err := r.native.db.ProposeWrite(ctx, store.ProposeWriteInput{Target: target, Facts: facts, Recipients: recipients,
		Text: text, Options: *storedOptions, Judgment: r.v.choice("jugement"), Reason: r.v.text("raison"),
		ToneCheck: toneStored, By: r.v.globals.actor, Now: nowISO(r.native), Translator: tr})
	if err != nil {
		return r.failStore(err)
	}
	return r.answer(ctx, target, facts, personIDs, text, id, findings, toneFound, tone, newChatRender)
}

// markOf is the mark the content is checked against: the marked text of a marked mode, none otherwise.
func (r *proposeRun) markOf(mode core.SendMode) string {
	if mode.Mark == core.MarkMarquee && mode.MarkedText != nil {
		return *mode.MarkedText
	}
	return ""
}

// plainTextConnectors are the connectors that send plain text only (`TEXTE_BRUT`); Gmail composes MIME
// mail, so it never joins them however routed it is.
var plainTextConnectors = core.PlainTextConnectors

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
func (r *proposeRun) answer(ctx context.Context, target store.ProposeTarget, facts store.ProposeFacts, personIDs []int64,
	text string, proposalID int64, findings []core.ContentFinding, toneFound bool, tone store.ToneResult,
	newChatRender *core.Value) int {
	tr := r.native.rt.tr
	card, err := r.native.db.ProposalShow(ctx, proposalID)
	if err != nil {
		return r.failStore(err)
	}
	shown := r.native.db.ProposeShownOf(ctx, store.ProposeShownInput{Target: target, PersonIDs: personIDs,
		ProposalID: proposalID, Text: text, Now: nowISO(r.native), Location: r.native.rt.loc,
		FreshnessMin: freshnessThreshold(r.native.conf), SupportsChats: connectorSupportsChats(tr, r.native.conf), Translator: tr})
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
			fld("regle_mode_id", int64PtrValue(facts.Mode.ShownRuleID())),
			fld("explication", core.ListValue(explanation)),
		)),
	}
	if toneFound {
		fields = append(fields, fld("tone_check", tone.Value))
	}
	fields = append(fields, fld("content_check", core.ContentFindingsValue(findings)))
	if newChatRender != nil {
		fields = append(fields, fld("nouveau_chat", *newChatRender))
	}
	fields = append(fields, fld("bridge", core.NullValue()), fld("carte", shown.Card),
		fld("a_savoir", core.ObjectValue(shown.ToKnow)))
	if shown.Activity != nil {
		r.warnings = append(r.warnings, core.ActivityAlertText(shown.Activity, tr))
		fields = append(fields, fld("activite_externe", core.ActivityPreviewValue(shown.Activity)))
	}
	if shown.Freshness != nil {
		r.warnings = append(r.warnings, shown.Freshness.Warning)
		fields = append(fields, fld("fraicheur_collecte", core.FreshnessReportValue(shown.Freshness)))
	}
	if target.Message != nil {
		if note := r.burstNote(target); note != nil || len(target.Precedents) > 0 {
			fields = append(fields, fld("rafale", r.burstValue(target, note)))
		}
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
