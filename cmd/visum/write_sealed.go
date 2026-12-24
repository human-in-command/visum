// The sealed-person gate of every outbound write of the command line (#694): send, first message, mail, reaction and
// calendar write, and the pre-flight that prepares them (#931). Each path says who it reaches, refuseSealedTarget
// alone decides, and it stops on `person_sealed` before any call to a connector, in a dry run too.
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

// sealedTarget is who a write reaches, as far as the path knows: the conversation, the people, the addresses.
type sealedTarget struct {
	channel   int64
	people    []int64
	addresses []string
}

// refuseSealedTarget is the one refusal of a sealed target, for the pre-flight and for every write.
func refuseSealedTarget(ctx context.Context, db *store.DB, target sealedTarget, tr *core.Translator) error {
	sealed, err := db.ChannelTargetSealed(ctx, target.channel)
	if err == nil && !sealed {
		sealed, err = db.AnyPersonSealed(ctx, target.people)
	}
	if err == nil && !sealed {
		var found []string
		found, err = db.SealedRecipients(ctx, target.addresses)
		sealed = len(found) > 0
	}
	if err != nil {
		return err
	}
	return sealedRefusal(sealed, tr)
}

// sealedRefusal is the `person_sealed` refusal when sealed, nil otherwise. Pure.
func sealedRefusal(sealed bool, tr *core.Translator) error {
	return sealedOnly(core.EvaluateSend(core.SendRequest{TargetSealed: sealed}, tr))
}

// sealedGate refuses a send to a sealed conversation or person.
func (r *sendRun) sealedGate(ctx context.Context) error {
	return refuseSealedTarget(ctx, r.native.db, sealedTarget{channel: cmdMustInt(r.target.Channel, "id"),
		people: firstAddressees(r.first, cmdRowString(r.target.Channel, "type"))}, r.native.rt.tr)
}

// sealedGate refuses a reaction in a sealed conversation.
func (r *reactRun) sealedGate(ctx context.Context, channelID int64) error {
	return refuseSealedTarget(ctx, r.native.db, sealedTarget{channel: channelID}, r.native.rt.tr)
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
	return refuseSealedTarget(ctx, r.native.db,
		sealedTarget{addresses: slices.Concat(calc.To, calc.Cc, calc.Bcc)}, tr)
}

// calendarPreflightTarget is who a calendar pre-flight reaches: whom its write would (calendarTargets), and the people
// the caller declared. The other attendees of the event are not reached by an answer to its invitation.
func calendarPreflightTarget(op string, event *core.AgendaEvent, participants []store.EventParticipant,
	invitees []core.CalendarInvitee, declared []int64) sealedTarget {
	ids, addresses := calendarTargets(op, event, participants, invitees)
	return sealedTarget{people: slices.Concat(ids, declared), addresses: addresses}
}

// sealedTargetOfPreflight is who the pre-flight reaches: a calendar write as above; else its conversation, its mail
// recipients, and its people unless it writes in a group that exists, which the definition of a sealed conversation
// judges.
func (r *preflightOpenRun) sealedTargetOfPreflight(ctx context.Context, pids []int64) (sealedTarget, error) {
	if prep := r.agendaPrep; prep != nil {
		var participants []store.EventParticipant
		if prep.Event != nil {
			var err error
			if participants, err = r.native.db.EventParticipants(ctx, prep.Event.ID); err != nil {
				return sealedTarget{}, err
			}
		}
		if len(r.v.all("destinataire")) == 0 { //nolint:misspell // internal dest name
			pids = nil // the recipients taken by default are every attendee
		}
		return calendarPreflightTarget(prep.Operation, prep.Event, participants, prep.Invitees, pids), nil
	}
	target := sealedTarget{people: pids}
	if r.channel != nil {
		target.channel = r.channel.ID
		if r.newChatRender == nil &&
			(r.channel.Type == core.ChannelTypeGroupChat || r.channel.Type == core.ChannelTypeTeam) {
			target.people = nil
		}
	}
	for _, line := range r.mailLines {
		target.addresses = append(target.addresses, line.Address)
	}
	return target, nil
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
	return refuseSealedTarget(ctx, c.native.db, sealedTarget{people: ids, addresses: addresses}, c.native.rt.tr)
}
