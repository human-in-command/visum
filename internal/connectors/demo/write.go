// Nothing leaves a trial database. Writes stays apart from Connector, which declares no write.

package demo

import (
	"cmp"
	"context"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const SimulatedPrefix = "simulated:"

const JournalSuffix = "-simulated"

type Writes struct {
	tr *core.Translator
}

var _ core.ConnectorWrite = Writes{}

var _ core.ConnectorReactions = Writes{}

var _ core.ConnectorCalendarWrite = Writes{}

func NewWrites(tr *core.Translator) Writes { return Writes{tr: tr} }

// Built from the pre-flight it consumed (single use: one reference per write).
func SimulatedRef(authorization core.WriteAuthorization, target string) string {
	return SimulatedPrefix + authorization.PreflightID() + ":" + target
}

func IsSimulated(ref string) bool { return strings.HasPrefix(ref, SimulatedPrefix) }

func (w Writes) SendChat(_ context.Context, authorization core.WriteAuthorization,
	message core.ChatMessageWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, message.ChatRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, message.ChatRef)}, nil
}

func (w Writes) SendOwnerMail(_ context.Context, authorization core.WriteAuthorization,
	_ core.OwnerMailWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMail, core.WriteOwnerMailRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, core.WriteOwnerMailRef)}, nil
}

// The trial connector declares no reaction: only this write port writes.
func (w Writes) React(_ context.Context, authorization core.WriteAuthorization,
	reaction core.ReactionWrite) (core.WriteReceipt, error) {
	if err := authorization.Permit(core.PreflightActionReaction, reaction.ChatRef, w.tr); err != nil {
		return core.WriteReceipt{}, err
	}
	return core.WriteReceipt{MessageRef: SimulatedRef(authorization, reaction.ChatRef)}, nil
}

func (w Writes) WriteCalendar(_ context.Context, authorization core.WriteAuthorization,
	write core.CalendarWrite) (core.CalendarReceipt, error) {
	target := core.WriteCalendarRef(write.EventRef)
	if err := authorization.Permit(core.PreflightActionAgenda, target, w.tr); err != nil {
		return core.CalendarReceipt{}, err
	}
	ref := SimulatedRef(authorization, target)
	receipt := core.CalendarReceipt{EventRef: ref}
	if write.Operation == core.CalendarCreate || write.Operation == core.CalendarMeeting {
		ev := simulatedCalendarEvent(ref, write)
		receipt.Event = &ev
	}
	return receipt, nil
}

func simulatedCalendarEvent(ref string, write core.CalendarWrite) core.SourceEvent {
	subject := strings.TrimSpace(calendarText(write.Fields.Subject))
	if write.Operation == core.CalendarCreate {
		subject = core.BlockSubject(subject)
	}
	attendees := make([]core.SourceAttendee, 0, len(write.Fields.Invitees))
	for _, invitee := range write.Fields.Invitees {
		address := strings.ToLower(strings.TrimSpace(invitee.Address))
		if address == "" {
			continue
		}
		attendees = append(attendees, core.SourceAttendee{
			Mail: address,
			Role: cmp.Or(invitee.Role, core.InviteeRequired),
		})
	}
	return core.SourceEvent{
		Ref:            ref,
		Type:           "singleInstance",
		Subject:        subject,
		Start:          calendarText(write.Fields.Start),
		End:            calendarText(write.Fields.End),
		AllDay:         write.Fields.AllDay != nil && *write.Fields.AllDay,
		OrganizerName:  OwnerName,
		OrganizerMail:  OwnerMail,
		OwnerOrganizes: true,
		OwnerAnswer:    "organizer",
		ShownAs:        cmp.Or(calendarText(write.Fields.ShownAs), "busy"),
		Online:         write.Operation == core.CalendarMeeting && write.Fields.Teams != nil && *write.Fields.Teams,
		Signature:      ref,
		Attendees:      attendees,
		Change:         core.EventNew,
	}
}

func calendarText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

var _ core.ConnectorMailWrite = Writes{}

func (w Writes) WriteMail(_ context.Context, authorization core.WriteAuthorization,
	mail core.MailWrite) (core.MailReceipt, error) {
	target := core.WriteMailRef(mail.Operation)
	if err := authorization.Permit(core.PreflightActionMail, target, w.tr); err != nil {
		return core.MailReceipt{}, err
	}
	receipt := core.MailReceipt{WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, target)},
		Verified: core.MailContent{Operation: mail.Operation, Subject: mail.Subject, Recipients: mail.Recipients}}
	if mail.DraftOnly {
		receipt.DraftRef = receipt.MessageRef
	}
	return receipt, nil
}

var _ core.ConnectorChatOpener = Writes{}

func (w Writes) OpenChat(_ context.Context, authorization core.WriteAuthorization,
	chat core.NewChatWrite) (core.NewChatReceipt, error) {
	if err := authorization.Permit(core.PreflightActionMessage, chat.TargetRef, w.tr); err != nil {
		return core.NewChatReceipt{}, err
	}
	chatRef, created := chat.ChatRef, false
	if chatRef == "" {
		chatRef, created = SimulatedPrefix+"chat:"+authorization.PreflightID(), true
	}
	members := []core.SourcePerson{{Name: OwnerName, Mail: OwnerMail}}
	for _, recipient := range chat.Recipients {
		members = append(members, core.SourcePerson{Name: recipient.Name, Mail: recipient.Mail})
	}
	return core.NewChatReceipt{
		WriteReceipt: core.WriteReceipt{MessageRef: SimulatedRef(authorization, chatRef)},
		ChatRef:      chatRef,
		Created:      created,
		Members:      members,
	}, nil
}
