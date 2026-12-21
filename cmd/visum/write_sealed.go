// The sealed-person gate of every outbound write of the command line (#694): send, first message, mail, reaction and
// calendar write. Each path resolves who its write reaches, puts it in the request its core guardrail reads, and
// stops on `person_sealed` before any call to a connector, in a dry run too.
package main

import (
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// sealedOnly is the sealed-person refusal of a guardrail's answer as an error, nil when it holds none. The other
// refusals are left to the full evaluation, made once the facts are read.
func sealedOnly(refusals []core.Refusal) error {
	for _, refusal := range refusals {
		if refusal.Code == core.CodePersonSealed {
			return core.NewRefusals(refusal)
		}
	}
	return nil
}

// firstAddressees are the people a first message is addressed to by name: all of them for a conversation to create,
// a one-to-one or a mail; none for a group that exists, which the definition of a sealed conversation judges.
func firstAddressees(first *firstSend, channelType string) []int64 {
	if first == nil || (!first.pseudo && channelType != core.ChannelTypeChat1a1 && channelType != core.ChannelMail) {
		return nil
	}
	return first.ids
}

// sendSealedRefusal asks the guardrail of a first message, or of a send, for its sealed-person refusal.
func sendSealedRefusal(first, sealed bool, tr *core.Translator) error {
	if first {
		return sealedOnly(core.FirstSendRefusals(core.FirstSendChecks{TargetSealed: sealed}, tr))
	}
	return sealedOnly(core.EvaluateSend(core.SendRequest{TargetSealed: sealed}, tr))
}

// sealedGate refuses a send to a sealed conversation or person.
func (r *sendRun) sealedGate(ctx context.Context) error {
	sealed, err := r.native.db.ChannelTargetSealed(ctx, cmdMustInt(r.target.Channel, "id"))
	if err != nil {
		return err
	}
	if !sealed {
		ids := firstAddressees(r.first, cmdRowString(r.target.Channel, "type"))
		if sealed, err = r.native.db.AnyPersonSealed(ctx, ids); err != nil {
			return err
		}
	}
	return sendSealedRefusal(r.first != nil, sealed, r.native.rt.tr)
}

// sealedGate refuses a reaction in a sealed conversation.
func (r *reactRun) sealedGate(ctx context.Context, channelID int64) error {
	sealed, err := r.native.db.ChannelTargetSealed(ctx, channelID)
	if err != nil {
		return err
	}
	return sealedOnly(core.EvaluateReaction(core.ActionRequest{TargetSealed: sealed}, r.native.rt.tr))
}

// mailSealedRefusal asks the mail guardrail for its sealed-recipient refusal.
func mailSealedRefusal(recipients core.MailRecipients, sealed []string, tr *core.Translator) error {
	return sealedOnly(core.EvaluateMailWrite(core.MailWriteGateRequest{Recipients: recipients,
		SealedRecipients: sealed}, tr))
}

// sealedGate refuses a mail or a mail draft with a sealed recipient. The recipients are resolved without the owner's
// addresses, which only the connector gives: the list can only be wider than the one that would leave.
func (r *mailWriteRun) sealedGate(ctx context.Context, plan mailWritePlan) error {
	tr := r.native.rt.tr
	to, cc, bcc, _, err := resolveAllMailRecipients(ctx, r.native.db, r.v, tr)
	if err != nil {
		return err
	}
	original, _ := originalMailInfo(plan.msg)
	calc := core.ResolveMailRecipients(core.MailDraftRecipients{Operation: r.operation, Original: original,
		Declared: core.MailRecipients{To: to, Cc: cc, Bcc: bcc}}, tr)
	sealed, err := r.native.db.SealedRecipients(ctx, slices.Concat(calc.To, calc.Cc, calc.Bcc))
	if err != nil {
		return err
	}
	return mailSealedRefusal(calc.MailRecipients, sealed, tr)
}

// calendarTargets are the people and addresses a calendar write reaches. An answer to an invitation goes to the
// organizer alone; every other operation reaches the organizer, the participants and the invitees given.
func calendarTargets(op string, event *core.AgendaEvent, participants []store.EventParticipant,
	invitees []core.CalendarInvitee) (ids []int64, addresses []string) {
	if event != nil && event.OrganizerID != nil {
		ids = append(ids, *event.OrganizerID)
	}
	if op == core.CalendarReply {
		return ids, nil
	}
	for _, p := range participants {
		if p.PersonID != nil {
			ids = append(ids, *p.PersonID)
		}
		if p.Mail != "" {
			addresses = append(addresses, p.Mail)
		}
	}
	for _, invitee := range invitees {
		addresses = append(addresses, invitee.Address)
	}
	return ids, addresses
}

// sealedGate refuses a calendar write that reaches a sealed person, as far as the event and the invitees known at
// this point tell.
func (c *agendaWriteCall) sealedGate(ctx context.Context, event *core.AgendaEvent) error {
	var participants []store.EventParticipant
	var invitees []core.CalendarInvitee
	var err error
	if event != nil {
		if participants, err = c.native.db.EventParticipants(ctx, event.ID); err != nil {
			return err
		}
	}
	if c.meeting != nil {
		invitees = c.meeting.invitees
	}
	ids, addresses := calendarTargets(c.op, event, participants, invitees)
	sealed, err := c.native.db.AnyPersonSealed(ctx, ids)
	if err != nil {
		return err
	}
	if !sealed {
		found, err := c.native.db.SealedRecipients(ctx, addresses)
		if err != nil {
			return err
		}
		sealed = len(found) > 0
	}
	return sealedOnly(core.EvaluateCalendarWrite(core.ActionRequest{TargetSealed: sealed}, c.native.rt.tr))
}
