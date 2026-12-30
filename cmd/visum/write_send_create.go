// A first message posts only when the members read again are exactly those expected. A failure that proves nothing
// left releases the reservation (keeping a group opened without a message); any other keeps it, so nothing is sent
// twice.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func (r *sendRun) deliverNew(ctx context.Context, opener core.ConnectorChatOpener,
	authorization core.WriteAuthorization, c *sendCheck, d *sendDelivery, plan sendReportPlan) int {
	opened, err := opener.OpenChat(ctx, authorization, r.newChatWrite(c))
	if err == nil {
		err = core.FirstSendHTTPFailure(r.connectorLabel(), opened.Status, r.native.rt.tr)
	}
	if err != nil {
		return r.createFailed(ctx, c, d, err)
	}
	r.journalAccepted(c, d)
	chatRef := opened.ChatRef
	if chatRef == "" && r.first.pairTarget != nil {
		chatRef = r.first.pairTarget.Ref
	}
	if chatRef != "" {
		if d.channelID, err = r.attachChat(ctx, chatRef, opened.Members); err != nil {
			return r.fail(core.DeliveredNotRecorded(d.reserved.SendID, err, r.native.rt.tr))
		}
	}
	d.chatRef = opened.ChatRef
	return r.complete(ctx, c, d, opened.WriteReceipt, plan)
}

func (r *sendRun) newChatWrite(c *sendCheck) core.NewChatWrite {
	write := core.NewChatWrite{TargetRef: cmdRowString(r.target.Channel, "ref_externe"), Body: c.markedText,
		Images: outgoingImages(c)}
	if c.html != nil {
		write.Body, write.HTML = *c.html, true
	}
	if r.first.group {
		write.Recipients, write.Topic, write.ChatRef = r.first.groupTargets.Targets, r.sealedTitle(), r.first.createdRef
	} else {
		write.Recipients = []core.ChatTarget{*r.first.pairTarget}
	}
	return write
}

func (r *sendRun) createFailed(ctx context.Context, c *sendCheck, d *sendDelivery, cause error) int {
	tr := r.native.rt.tr
	var failure *core.ConnectorError
	chatRef := ""
	if errors.As(cause, &failure) {
		chatRef = failure.Leftover.ChatRef
	}
	channelID := cmdMustInt(r.target.Channel, "id")
	if !core.WriteMayHaveLeft(cause) {
		var created *int64
		if d.reserved.ProposalCreated {
			created = &d.reserved.ProposalID
		}
		if err := r.native.db.ReleaseSend(ctx, d.reserved.SendID, created); err != nil {
			return r.failUsage(err.Error())
		}
		suffix := ""
		if r.first.group && chatRef != "" {
			if _, err := r.native.db.Link(ctx, "canal", channelID, cmdRowString(r.target.Channel, "systeme"),
				"chat_cree", chatRef, ""); err != nil {
				return r.failUsage(err.Error())
			}
			suffix = core.GroupLeftWithoutMessage(chatRef, channelID, tr)
		}
		switch {
		case failure != nil && len(failure.Gaps) > 0:
			return r.fail(core.CreatedMembersRefusal(failure, suffix, tr))
		case suffix != "":
			return r.fail(&core.ConnectorError{Code: core.CodeExternal, Reason: cause.Error() + suffix})
		}
		return r.fail(cause)
	}
	r.keepMarkApproval(c)
	r.journal(d.kind+core.SendJournalUncertainSuffix, d.target, d.approval, c.markedText)
	if chatRef != "" {
		final, err := r.attachChat(ctx, chatRef, nil)
		if err == nil && final != channelID {
			err = r.native.db.MoveSendChannel(ctx, d.reserved.SendID, d.reserved.ProposalID, final)
		}
		if err != nil {
			cause = fmt.Errorf("%w; %w", cause, err)
		}
	}
	if r.first.group && chatRef == "" {
		return r.fail(core.UncertainGroupCreation(d.reserved.SendID, r.first.names, cause, tr))
	}
	return r.fail(core.UncertainFirstSendFailure(d.reserved.SendID, r.first.names, cause, tr))
}

func (r *sendRun) attachChat(ctx context.Context, chatRef string, members []core.SourcePerson) (int64, error) {
	owner, err := r.connector.Owner(ctx)
	if err != nil {
		owner = core.SourceAccount{} // reading the owner again must not lose the trace of the send
	}
	title := r.first.people[0].Name
	targets := []core.ChatTarget{}
	if r.first.group {
		title = cmp.Or(r.sealedTitle(), r.first.names)
		targets = r.first.groupTargets.Targets
	} else if r.first.pairTarget != nil {
		targets = []core.ChatTarget{*r.first.pairTarget}
	}
	defaultCode := r.native.conf.Opt("general", "default_country_code")
	return r.native.db.AttachCreatedChat(ctx, store.ChatAttachment{Channel: r.target.Channel, ChatRef: chatRef,
		Title: title, Members: members, Owner: owner, Correspondence: core.Correspondence(targets, r.first.ids),
		Phone: func(text string) string {
			phone, err := core.NormalizePhoneNumber(text, nil, defaultCode)
			if err != nil {
				return ""
			}
			return phone
		}, By: cmp.Or(r.v.globals.actor, "assistant"), Now: nowISO(r.native)})
}
