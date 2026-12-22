// What `preflight open` takes from the proposal of `--proposal` and from the message answered: the text it binds, the
// recipient and the qualified topic.
package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// readBoundProposal reads the proposal of `--proposal` and the text it binds, before anything is written.
func (r *preflightOpenRun) readBoundProposal(ctx context.Context) (int, bool) {
	id, ok := r.v.intValue("proposition") //nolint:misspell // internal dest name
	if !ok || id == 0 {
		return 0, false
	}
	tr := r.native.rt.tr
	proposal, err := r.native.db.SendProposalOf(ctx, id)
	if errors.Is(err, store.ErrProposalNotFound) {
		return failCode(r.native, r.internal, "proposition_introuvable", //nolint:misspell // internal error code
			tr.T("msg.services_envoi.proposal_not_found", core.IntParam("id", id)), r.wantJSON, r.stdout, r.stderr), true
	}
	if err != nil {
		return r.failStore(err), true
	}
	answer, _, err := r.native.db.SendAnswerOf(ctx, id)
	if err != nil {
		return r.failStore(err), true
	}
	bound, err := core.BindProposal(core.ProposalToBind{ID: id, State: cmdRowString(proposal, "etat"), //nolint:misspell // stored key
		Answer: cmdRowString(answer, "reponse"), FinalText: cmdRowString(answer, "texte_final"), //nolint:misspell // stored keys
		Text: cmdRowString(proposal, "texte")}, tr) //nolint:misspell // stored key
	if err != nil {
		return r.fail(err), true
	}
	r.bound = &bound
	r.proposalMessageID = intField(proposal, "message_id")
	r.proposalChannelID = intField(proposal, "canal_id") //nolint:misspell // stored key
	return 0, false
}

// requireUnclaimedTarget refuses a message another caller holds, named by `--message` or by the proposal, before
// anything is read at the source or written.
func (r *preflightOpenRun) requireUnclaimedTarget(ctx context.Context) error {
	var ids []int64
	if id, ok := r.v.intValue("message"); ok && id != 0 {
		ids = append(ids, id)
	}
	if r.proposalMessageID != nil {
		ids = append(ids, *r.proposalMessageID)
	}
	return requireUnclaimed(ctx, r.native, r.v, ids...)
}

// proposalElsewhere refuses a `--message` or `--channel` that is not the one of the proposal.
func (r *preflightOpenRun) proposalElsewhere() int {
	return r.fail(core.NewRefusals(core.Refusal{Code: core.CodeProposalForOtherMessage,
		Rule:   r.native.rt.tr.T("rule_label.proposal"),
		Reason: r.native.rt.tr.T("msg.services_preflight.proposal_elsewhere", core.IntParam("id", r.bound.ID))}))
}

// inferFromTarget takes from the message answered, or the conversation of the proposal, what the command line did
// not say: the recipient and the qualified topic.
func (r *preflightOpenRun) inferFromTarget(ctx context.Context) error {
	if r.action == core.PreflightActionAgenda {
		return nil
	}
	tr := r.native.rt.tr
	needRecipient := r.mailPrep == nil && len(r.v.all("destinataire")) == 0 //nolint:misspell // internal dest name
	if r.msg == nil {
		if !needRecipient || r.bound == nil || r.channel == nil {
			return nil
		}
		row, err := r.native.db.ChannelRowByID(ctx, r.channel.ID)
		if err != nil {
			return err
		}
		people, err := r.native.db.FirstSendPeopleOf(ctx, row, tr)
		if err != nil {
			return err
		}
		for _, person := range people {
			r.inferredRecip = append(r.inferredRecip, strconv.FormatInt(person.ID, 10))
		}
		return nil
	}
	if needRecipient && r.msg.AuthorPersonID != nil {
		r.inferredRecip = []string{strconv.FormatInt(*r.msg.AuthorPersonID, 10)}
	}
	if r.v.text("sujet") != "" { //nolint:misspell // internal dest name
		return nil
	}
	if r.msg.TopicID == nil || !core.DeclaredTopicDrives(*r.msg.TopicID, r.msg.TopicID, r.msg.TopicSource) {
		fix := core.QualifyTopicCommand(tr, r.msg.ID, "")
		return core.NewRefusals(core.Refusal{Code: core.CodeTopicMissing, Rule: tr.T("regle.preflight"), Fix: &fix,
			Reason: tr.T("msg.services_preflight.message_without_topic", core.IntParam("message", r.msg.ID))})
	}
	slug, err := r.native.db.TopicSlug(ctx, *r.msg.TopicID)
	r.inferredTopic = slug
	return err
}
