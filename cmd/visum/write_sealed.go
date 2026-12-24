// The sealed-person gate of every outbound write of the command line (#694): send, first message, mail, reaction and
// calendar write, and the pre-flight that prepares them (#931). Each path says who it reaches, refuseSealedTarget
// alone decides, and it stops on `person_sealed` before any call to a connector, in a dry run too. A seal of the
// reading only (#914) lets a new message or mail pass, with a warning that a reply will not be shown.
package main

import (
	"context"
	"slices"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// firstAddressees are the people a first message is addressed to by name: all of them for a conversation to create,
// a one-to-one or a mail; none for a group that exists, which the definition of a sealed conversation judges.
func firstAddressees(first *firstSend, channelType string) []int64 {
	if first == nil || (!first.pseudo && channelType != core.ChannelTypeChat1a1 && channelType != core.ChannelMail) {
		return nil
	}
	return first.ids
}

// sealedTarget is who a write reaches, as far as the path knows: the conversation, the people, the addresses. newText
// says it is a new message or mail: neither a reply, a forward, a reaction nor a calendar write.
type sealedTarget struct {
	channel   int64
	people    []int64
	addresses []string
	newText   bool
}

// refuseSealedTarget is the one refusal of a sealed target, for the pre-flight and for every write. It answers the
// seal of a write it lets pass. A key with a limited reach writes to no sealed person, in a group either: it is
// answered `outside_reach`, which names nobody and no reason.
func refuseSealedTarget(ctx context.Context, db *store.DB, target sealedTarget,
	tr *core.Translator) (core.TargetSeal, error) {
	seal, err := db.TargetSeal(ctx, target.channel, target.people, target.addresses)
	if err != nil {
		return seal, err
	}
	if db.Reach() != nil {
		sealed := seal != core.SealNone
		if !sealed {
			// the real members, whom the cut of the key does not show
			sealed, err = db.SealedMemberOfChat(ctx, target.channel)
		}
		if err != nil || !sealed {
			return core.SealNone, err
		}
		return core.SealFull, core.OutsideReachError(tr.T("msg.sealed.left_to_owner"))
	}
	if refusals := core.SealedWriteRefusals(seal, target.newText, tr); len(refusals) > 0 {
		return seal, core.NewRefusals(refusals...)
	}
	return seal, nil
}

// sealedWarnings is what a write let pass under a seal says: the reply will not be shown.
func sealedWarnings(seal core.TargetSeal, tr *core.Translator) []string {
	if seal != core.SealReading {
		return nil
	}
	return []string{tr.T("msg.sealed.reply_not_shown")}
}

// sealedGate refuses a send to a sealed conversation or person, and keeps the seal of one that may leave.
func (r *sendRun) sealedGate(ctx context.Context) error {
	seal, err := refuseSealedTarget(ctx, r.native.db, sealedTarget{channel: cmdMustInt(r.target.Channel, "id"),
		people:  firstAddressees(r.first, cmdRowString(r.target.Channel, "type")),
		newText: r.first != nil}, r.native.rt.tr)
	r.seal = seal
	r.warnings = append(r.warnings, sealedWarnings(seal, r.native.rt.tr)...)
	return err
}

// sealedGate refuses a reaction in a sealed conversation.
func (r *reactRun) sealedGate(ctx context.Context, channelID int64) error {
	_, err := refuseSealedTarget(ctx, r.native.db, sealedTarget{channel: channelID}, r.native.rt.tr)
	return err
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
	seal, err := refuseSealedTarget(ctx, r.native.db, sealedTarget{addresses: slices.Concat(calc.To, calc.Cc, calc.Bcc),
		newText: r.operation == core.MailCreate}, tr)
	r.seal = seal
	r.warnings = append(r.warnings, sealedWarnings(seal, tr)...)
	return err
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
	// no message answered: a new message or mail, the only one a seal of the reading lets pass
	target := sealedTarget{people: pids, newText: r.msg == nil &&
		(r.action == core.PreflightActionMessage || r.action == core.PreflightActionMail)}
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
	var invitees []core.CalendarInvitee
	if c.meeting != nil {
		invitees = c.meeting.invitees
	}
	return refuseSealedCalendar(ctx, c.native, c.op, event, invitees)
}

// refuseSealedCalendar is sealedGate for a caller that holds no write call, the opening of a pre-flight included: its
// answer would name the persons of the event.
func refuseSealedCalendar(ctx context.Context, native nativeRead, op string, event *core.AgendaEvent,
	invitees []core.CalendarInvitee) error {
	var participants []store.EventParticipant
	var err error
	if event != nil {
		if participants, err = native.db.EventParticipants(ctx, event.ID); err != nil {
			return err
		}
	}
	ids, addresses := calendarTargets(op, event, participants, invitees)
	tr := native.rt.tr
	if _, err := refuseSealedTarget(ctx, native.db, sealedTarget{people: ids, addresses: addresses}, tr); err != nil {
		return err
	}
	// a meeting a read shows as a busy slot has nobody to answer; a block of ours linked to one is still ours to remove
	if event == nil || event.Block {
		return nil
	}
	closed, err := native.db.EventClosedToReads(ctx, event.ID)
	if err != nil || !closed {
		return err
	}
	if native.db.Reach() != nil {
		return core.OutsideReachError(tr.T("msg.sealed.left_to_owner"))
	}
	return core.NewRefusals(core.SealedWriteRefusals(core.SealFull, false, tr)...)
}
