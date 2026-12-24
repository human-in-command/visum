// The guardrails of the native `send` (ported from `cmd_envoyer` of `assistant/services_envoi.py`, between the source
// and the reservation): the mode locked with the topic of the pre-flight, a mark asked with `--mark`, the members of the
// conversation read again, the body that would leave, the rules of the send, the pre-flight it presents, and the
// conversation read again since. Every refusal that applies is gathered, in Python's order, before any answer.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"context"
	"errors"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// sendCheck is what the guardrails of one send found.
type sendCheck struct {
	facts                store.SendFacts
	defaultMark          string
	mode                 core.SendMode // the mode, with the mark asked when there is one
	target               string
	seen                 []string // the members read again, nil when they were not
	expected             []string // the members meant to be there, nil when nobody confirmed them
	groupFree            bool     // a group without an exact-members guard
	confirmed            bool     // the members of such a group were confirmed at the pre-flight
	markedText           string
	html                 *string
	proposal             core.ProposalDecision
	approval             core.ApprovalEvidence
	autoWay              bool
	autoBlockAttachments bool
	refusals             []core.Refusal
	moved                *sendMoved
	markApproval         *int64                     // the approval behind a switch of mark, nil without
	images               []core.InspectedAttachment // the inline images, numbered for the hosted contents
	imageContents        map[string][]byte          // their contents, by name
	imageRefusals        []core.Refusal
}

// check runs every guardrail, then answers the dry run or the refusal, or delivers the send.
func (r *sendRun) check(ctx context.Context) int {
	declared := core.SendDeclaredTopic{Present: r.declared != nil}
	if r.declared != nil {
		declared.ID = r.declared.TopicID
	}
	facts, err := r.sendFacts(ctx, declared)
	if err != nil {
		return r.failUsage(err.Error())
	}
	rawBlock, blockFound, err := r.native.db.Setting(ctx, core.SettingKey(core.SettingAutoBlockAttachments, ""))
	if err != nil {
		return r.failUsage(err.Error())
	}
	c := &sendCheck{
		facts:                facts,
		defaultMark:          facts.Mode.Mark,
		mode:                 facts.Mode,
		autoBlockAttachments: core.ParseAutoBlockAttachmentsValue(rawBlock, blockFound),
	}
	c.mode = core.SealedSendMode(c.mode, r.seal)
	c.autoWay = c.mode.Send == core.SendAuto && !facts.AutoSuspended
	override, err := r.markOverride(ctx, c)
	if err != nil {
		return r.fail(err)
	}
	c.markApproval = override.approval
	if err := r.readMembers(ctx, c); err != nil {
		return r.failUsage(err.Error())
	}
	local, err := r.render(ctx, c)
	if err != nil {
		return r.fail(err)
	}
	r.evaluate(c, local, append(override.refusals, c.imageRefusals...))
	if err := r.qualifyTopicFix(ctx, c); err != nil {
		return r.failUsage(err.Error())
	}
	if r.v.text("preflight") != "" || !r.simulated {
		c.refusals = append(c.refusals, r.preflightRefusals(c)...)
	}
	if r.declared != nil && core.PreflightStateAt(r.declared.State, r.declared.ExpiresAt, nowISO(r.native)) ==
		core.PreflightStateConfirmed {
		moved, err := r.checkMoved(ctx, c)
		if err != nil {
			return r.failUsage(err.Error())
		}
		c.moved = moved
		c.refusals = append(c.refusals, moved.refusals...)
	}
	if r.simulated {
		return succeed(r.native, r.internal, r.summary(c), r.warnings, r.wantJSON, r.stdout, r.stderr)
	}
	if len(c.refusals) > 0 {
		return r.fail(core.NewRefusals(c.refusals...))
	}
	return r.deliver(ctx, c)
}

// qualifyTopicFix tells, on a missing proposal, that the topic the pre-flight declared is not the one of the message,
// so the matrix did not use it: the fix of the refusal then names the command that makes the message carry it.
func (r *sendRun) qualifyTopicFix(ctx context.Context, c *sendCheck) error {
	if r.declared == nil || r.declared.TopicID == nil || r.target.Message == nil {
		return nil
	}
	var topicID *int64
	if id, ok := r.target.Message["sujet_id"].(int64); ok {
		topicID = &id
	}
	if core.DeclaredTopicDrives(*r.declared.TopicID, topicID, cmdRowString(r.target.Message, "sujet_source")) {
		return nil
	}
	for i := range c.refusals {
		if c.refusals[i].Code != core.CodeProposalMissing {
			continue
		}
		slug, err := r.native.db.TopicSlug(ctx, *r.declared.TopicID)
		if err != nil {
			return err
		}
		fix := core.QualifyTopicFix(r.native.rt.tr, cmdMustInt(r.target.Message, "id"), slug)
		c.refusals[i].Fix = &fix
	}
	return nil
}

// sendFacts locks the mode of the send and reads what its guardrails weigh: those of the message answered, or of the
// people a first message goes to, with what the creation of their conversation would take.
func (r *sendRun) sendFacts(ctx context.Context, declared core.SendDeclaredTopic) (store.SendFacts, error) {
	if r.first == nil {
		return r.native.db.SendFactsOf(ctx, store.SendFactsInput{Target: r.target, Declared: declared,
			Now: nowISO(r.native), DefaultMark: defaultMarkOf(r.native), Translator: r.native.rt.tr})
	}
	facts, err := r.native.db.FirstSendFactsOf(ctx, store.FirstSendFactsInput{Channel: r.target.Channel,
		PersonIDs: r.first.ids, Names: r.first.names, Now: nowISO(r.native), DefaultMark: defaultMarkOf(r.native),
		Translator: r.native.rt.tr})
	if err != nil {
		return facts, err
	}
	return facts, r.readCreation(ctx)
}

// ownerMail is the owner's address at the source (`moi`), "" when the source does not answer.
func (r *sendRun) ownerMail(ctx context.Context) string {
	owner, err := r.connector.Owner(ctx)
	if err != nil {
		return ""
	}
	return owner.Mail
}

// readMembers is `membres_du_chat`: who is meant to be in the conversation, and who is there, read again at the
// source. The members that cannot be read again are a warning here and a refusal of the guardrail.
func (r *sendRun) readMembers(ctx context.Context, c *sendCheck) error {
	channelType, ref := cmdRowString(r.target.Channel, "type"), cmdRowString(r.target.Channel, "ref_externe")
	c.target = core.SendTargetKind(channelType, len(c.facts.GuardMembers) > 0 && channelType != core.ChannelMail)
	if r.first != nil && r.first.pseudo {
		// the connector reads the members of a conversation it creates after the creation, before it posts
		if r.first.group {
			c.target = core.TargetChat
		}
		c.expected = []string{}
		return nil
	}
	c.groupFree = r.first == nil && channelType == core.ChannelTypeGroupChat && len(c.facts.GuardMembers) == 0
	var confirmed []string
	if c.groupFree && r.declared != nil {
		stored, _, _ := core.ParseConfirmContext(r.declared.Context)
		confirmed = core.SealedMembers(core.ContextStringList(stored, "membres_chat"))
	}
	c.confirmed = len(confirmed) > 0
	c.expected = core.ExpectedSendMembers(channelType, c.facts.GuardMembers, confirmed)
	if !core.SendMembersRead(channelType, c.target) {
		return nil
	}
	mine := r.ownerMail(ctx)
	if core.OwnNotesChat(channelType, ref) && mine != "" {
		c.seen = []string{mine}
	} else {
		members, err := r.connector.ChatMembers(ctx, ref)
		var failure *core.ConnectorError
		switch {
		case errors.As(err, &failure):
			r.warnings = append(r.warnings, r.native.rt.tr.T("msg.services_envoi.chat_members_not_reread",
				core.StringParam("erreur", failure.Error())))
		case err != nil:
			return err
		default:
			c.seen = core.MemberLabels(members)
			if core.AnyGuardByName(c.expected) {
				c.expected = core.GuardsByAccount(c.expected, members, c.facts.KnownNoAddress)
			}
		}
	}
	c.expected = core.WithOwnerMail(c.expected, mine)
	return nil
}

// render builds the text and the body that would leave, and answers the refusals proper to a send
// (`controles_locaux`). A plain-text connector sends no HTML, nor does a mail.
func (r *sendRun) render(ctx context.Context, c *sendCheck) ([]core.Refusal, error) {
	tr := r.native.rt.tr
	caps := r.connector.Capabilities()
	c.markedText = core.ApplyMark(r.text, c.mode.Mark, c.mode.MarkedText)
	c.imageRefusals = r.inspectImages(c)
	if c.target != core.TargetMail && !caps.PlainTextOnly {
		markText := ""
		if c.mode.MarkedText != nil {
			markText = *c.mode.MarkedText
		}
		body := core.MessageHTML(r.text, c.mode.Mark, markText)
		if len(c.images) > 0 {
			body = core.EmbedImages(body, core.BodyImages(c.images))
		}
		c.html = &body
	}
	draftOnly := false
	if sendMode, ok := r.connector.(core.ConnectorSendMode); ok {
		var err error
		if draftOnly, err = sendMode.DraftOnly(ctx); err != nil {
			return nil, err
		}
	}
	return core.LocalSendRefusals(core.LocalSendCheck{Plain: caps.PlainTextOnly, Limit: caps.MaxTextRunes,
		MarkedText: c.markedText, HTML: c.html, Routed: r.routed, System: cmdRowString(r.target.Channel, "systeme"),
		ChannelType: cmdRowString(r.target.Channel, "type"), Mark: c.mode.Mark, Text: r.text,
		Closed: core.SendClosedReason(caps.Source, draftOnly, tr)}, tr), nil
}

// filterUnsupportedChannelRefusals drops EvaluateSend's empty-target unsupported_channel refusal when c.target == ""
// so LocalSendRefusals alone emits the single refusal naming canal["type"], matching Python.
func filterUnsupportedChannelRefusals(refusals []core.Refusal) []core.Refusal {
	out := make([]core.Refusal, 0, len(refusals))
	for _, ref := range refusals {
		if ref.Code != core.CodeUnsupportedChannel {
			out = append(out, ref)
		}
	}
	return out
}

// evaluate gathers the refusals of the rules of the send (`controler_envoi`), the local ones, the ones of the mark,
// then the last checks of the proposal and of the message.
func (r *sendRun) evaluate(c *sendCheck, local, override []core.Refusal) {
	tr := r.native.rt.tr
	if r.target.Proposal != nil {
		c.proposal = core.ProposalDecision{Present: true, State: cmdRowString(r.target.Proposal, "etat")}
		if r.target.Answer != nil {
			answer := cmdRowString(r.target.Answer, "reponse")
			c.proposal.Answer = &answer
		}
	}
	if r.target.Approval != nil {
		c.approval = core.ApprovalEvidence{Present: true, CheckStatus: cmdRowString(r.target.Approval, "statut_verif"),
			Source: cmdRowString(r.target.Approval, "source")}
	}
	c.refusals = core.EvaluateSend(core.SendRequest{Mode: c.mode, AutoSuspended: c.facts.AutoSuspended,
		TargetKind: c.target, Proposal: c.proposal, Approval: c.approval, Mandate: c.facts.Mandate, VerifyMode: r.verify,
		Now: nowISO(r.native), MailToOwner: c.facts.AuthorIsOwner, Members: r.memberEvidence(c),
		ForbiddenTerms: c.facts.ForbiddenTerms, Text: r.text, UnreadAttachments: c.facts.UnreadAttachments}, tr)
	if c.target == "" {
		c.refusals = filterUnsupportedChannelRefusals(c.refusals)
	}
	c.refusals = append(append(c.refusals, local...), override...)
	c.refusals = append(c.refusals, r.autoBlockAttachmentsRefusals(c)...)
	if c.html != nil {
		if _, warning := core.TeamsSizeRefusals(*c.html, tr); warning != "" {
			r.warnings = append(r.warnings, warning)
		}
	}
	notValidated := false
	for _, refusal := range c.refusals {
		notValidated = notValidated || refusal.Code == core.CodeProposalNotValidated
	}
	c.refusals = append(c.refusals, core.SendProposalRefusals(core.SendProposalCheck{Proposal: c.proposal,
		AlreadyNotValidated: notValidated, MessageSent: cmdRowString(r.target.Message, "statut") == "envoye",
		FirstMessage: r.first != nil}, tr)...)
	if r.first != nil {
		c.refusals = append(c.refusals, r.firstRefusals(c)...)
	}
}

func (r *sendRun) autoBlockAttachmentsRefusals(c *sendCheck) []core.Refusal {
	return sendAutoBlockAttachmentsRefusals(c.autoBlockAttachments, c.autoWay, c.proposal, c.approval, r.verify,
		r.v.all("inline"), c.images, r.native.rt.tr)
}

// sendAutoBlockAttachmentsRefusals checks whether an automatic send carrying inline files/images
// must be refused when `auto_block_attachments` is enabled.
func sendAutoBlockAttachmentsRefusals(blocked, autoWay bool, proposal core.ProposalDecision,
	approval core.ApprovalEvidence, verifyMode string, inlineArgs []string, images []core.InspectedAttachment,
	tr *core.Translator) []core.Refusal {
	automatic := autoWay && !core.ProposalValidated(proposal, approval, verifyMode)
	hasAttachments := len(inlineArgs) > 0 || len(images) > 0
	return core.EvaluateAutoBlockAttachments(blocked, automatic, hasAttachments, tr)
}

// memberEvidence is who is in the conversation and who is meant to be. A first message checks a chat as one-to-one
// only when it exists and is one (`chat_individuel`), and no group against members confirmed at the pre-flight.
func (r *sendRun) memberEvidence(c *sendCheck) core.MemberEvidence {
	channelType := cmdRowString(r.target.Channel, "type")
	ev := core.MemberEvidence{OneToOne: channelType == core.ChannelTypeChat1a1 || channelType == core.ChannelNotes,
		Reread: c.seen != nil, Seen: c.seen, ConfirmedAtPreflight: c.groupFree, ExpectedKnown: c.expected != nil,
		Expected: c.expected}
	if r.first != nil {
		ev.OneToOne = !r.first.pseudo && channelType == core.ChannelTypeChat1a1
		ev.NewConversation = !ev.OneToOne
	}
	return ev
}

// preflightRefusals checks the pre-flight the send presents (`verifier`): confirmed, bound to this text, this
// conversation, these people and this action, and the owner's agreement behind a commitment. As in Python, a send binds
// neither a space nor an account, and members that were not read again are not compared with the sealed ones.
func (r *sendRun) preflightRefusals(c *sendCheck) []core.Refusal {
	tr := r.native.rt.tr
	check := core.AgreementCheck{Approval: c.approval, VerifyMode: r.verify, Text: r.text,
		Recipients: c.facts.RecipientNames, Additions: len(c.images) > 0,
		MembersBound: (cmdRowString(r.target.Channel, "type") != core.ChannelTypeGroupChat &&
			cmdRowString(r.target.Channel, "type") != "canal_equipe") || len(c.facts.GuardMembers) > 0 ||
			c.confirmed || (r.first != nil && r.first.pseudo)}
	if r.target.Proposal != nil {
		check.Proposal = &core.AgreedProposal{State: cmdRowString(r.target.Proposal, "etat"),
			Text: cmdRowString(r.target.Proposal, "texte"), Recipients: cmdRowString(r.target.Proposal, "destinataires")}
	}
	if r.target.Answer != nil {
		check.Answer = &core.OwnerAnswer{Answer: cmdRowString(r.target.Answer, "reponse"),
			FinalText: cmdRowString(r.target.Answer, "texte_final")}
	}
	action := core.PreflightActionMessage
	if c.target == core.TargetMail {
		action = core.PreflightActionMail
	}
	use := core.PreflightUse{Action: action, ChannelID: cmdMustInt(r.target.Channel, "id"),
		TextSeal: core.SealText(r.text), RecipientIDs: interlocutorIDs(c), OwnerIDs: c.facts.OwnerIDs,
		MemberSeal: core.SealMembers(c.seen), CommitmentMandate: c.facts.CommitmentMandate,
		Agreement: core.CheckAgreement(check), Now: nowISO(r.native)}
	if r.first == nil {
		messageID := cmdMustInt(r.target.Message, "id")
		use.MessageID = &messageID
	} else {
		// a first message seals its people, the owners outside them left out, and no composition of members
		use.RecipientIDs, use.OwnerIDs, use.MemberSeal = r.first.ids, r.firstOwnersIgnored(c.facts.OwnerIDs), ""
	}
	memberSeal := use.MemberSeal
	if r.declared == nil {
		return core.EvaluatePreflightUse(nil, use, tr)
	}
	sealed := sealedForSend(*r.declared, memberSeal)
	return append(core.EvaluatePreflightUse(&sealed, use, tr), r.sealedImageRefusals(c)...)
}

// sealedForSend is the stored pre-flight as a send checks it. The composition sealed at the confirmation is compared
// only when the send read the members again (`empreinte_membres` of both sides known), as Python does.
func sealedForSend(f store.PreflightFacts, memberSeal string) core.SealedPreflight {
	sealed := core.SealedPreflight{ID: f.ID, State: f.State, ExpiresAt: f.ExpiresAt, Action: f.Action,
		EventID: f.EventID, MessageID: f.MessageID, SendID: f.SendID, Commitment: f.Commitment, TextSeal: f.TextSeal}
	if f.ChannelID != nil {
		sealed.ChannelID = *f.ChannelID
	}
	for _, id := range store.RecipientPersonIDs(f.Recipients, nil) {
		sealed.Recipients = append(sealed.Recipients, core.PreflightRecipient{PersonID: &id})
	}
	if memberSeal != "" {
		stored, _, _ := core.ParseConfirmContext(f.Context)
		if value, ok := stored.Get("empreinte_membres"); ok && value.Kind == core.ValueString {
			sealed.MemberSeal = value.Text
		}
	}
	return sealed
}

// interlocutorIDs are the people the send goes to that have a record (`inter_ids`).
func interlocutorIDs(c *sendCheck) []int64 {
	ids := []int64{}
	for _, who := range c.facts.Interlocutors {
		if who.PersonID != nil {
			ids = append(ids, *who.PersonID)
		}
	}
	return ids
}

// summary is the answer of the dry run (`resume`).
func (r *sendRun) summary(c *sendCheck) core.Value {
	if r.first != nil {
		return core.FirstSendSummaryValue(r.firstSummaryOf(c), r.native.rt.tr)
	}
	return core.SendSummaryValue(r.summaryOf(c), r.native.rt.tr)
}

// summaryOf is what the dry run reports, which a real send completes.
func (r *sendRun) summaryOf(c *sendCheck) core.SendSummary {
	s := core.SendSummary{Mode: c.mode, DefaultMark: c.defaultMark, AutoWay: c.autoWay, Simulated: r.simulated,
		TargetKind: c.target, MarkedText: c.markedText, HTML: c.html, Refusals: c.refusals, Channel: r.channelName(),
		Preflight: r.v.text("preflight"), Images: c.images}
	if c.moved != nil {
		s.Moved = c.moved.report
	}
	return s
}
