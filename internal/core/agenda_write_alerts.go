// The alerts of a calendar pre-flight (ported from `alertes` of `assistant/noyau/agenda.py`) and the refusal each
// blocking one becomes at the write (`REFUS_ALERTE`). Pure: the event, who is there and what overlaps in, the alerts
// out, the blocking ones first.

package core

import (
	"strings"
	"time"
)

// The blocking alerts of a calendar pre-flight, as stored.
const (
	alertEventCancelled   = "evenement_annule"
	alertOwnerOrganizes   = "titulaire_organisateur"
	alertEventIsBlock     = "evenement_bloc"
	alertNotABlock        = "pas_un_bloc"
	alertDecisionOpposite = "decision_contraire"
)

// calendarAlertCode is the code of the refusal a blocking alert becomes. An alert nobody listed still refuses.
func calendarAlertCode(alert string) string {
	switch alert {
	case alertEventCancelled:
		return CodeAgendaEventCancelled
	case alertOwnerOrganizes:
		return CodeAgendaOwnerOrganizes
	case alertEventIsBlock:
		return CodeAgendaEventIsBlock
	case alertNotABlock:
		return CodeAgendaNotABlock
	case alertDecisionOpposite:
		return CodeAgendaDecisionOpposite
	default:
		return CodePreflightBlockingAlert
	}
}

// LinkedEvent is an event a block is linked to: its number, its subject and the answer of the owner.
type LinkedEvent struct {
	ID      int64
	Subject string
	Answer  string
}

// CalendarContext is everything the alerts of a calendar write read. Event is nil for a creation. Committed and Lifted
// are the overlaps the write would create and remove. LinkedBlock is the block linked to the invitation being answered,
// LinkedInvitations the invitations linked to the block being deleted. Outside are the invitees out of the domains of
// the owner.
type CalendarContext struct {
	Write             CalendarWrite
	Event             *AgendaEvent
	Attendees         []AgendaAttendee
	Committed         []AgendaOverlap
	Lifted            []AgendaOverlap
	Decision          *AgendaDecision
	Commitment        CalendarCommitment
	LinkedBlock       *LinkedEvent
	LinkedInvitations []LinkedEvent
	Outside           []CalendarInvitee
}

// describeOverlaps is some overlaps in words: subject, local time, minutes.
func describeOverlaps(overlaps []AgendaOverlap, separator string, loc *time.Location, tr *Translator) string {
	texts := make([]string, len(overlaps))
	for i, overlap := range overlaps {
		subject, at := tr.T("msg.agenda.untitled"), overlap.Event.StartISO
		if overlap.Event.Subject != nil && *overlap.Event.Subject != "" {
			subject = *overlap.Event.Subject
		}
		if start, err := ParseUTC(at); err == nil {
			at = ShortLocalTime(start, loc)
		}
		texts[i] = tr.T("msg.agenda.describe", StringParam("subject", subject), StringParam("time", at),
			IntParam("minutes", int64(overlap.Minutes)))
	}
	return strings.Join(texts, separator)
}

// CalendarAlerts is the alerts of a calendar write and the questions to put to the owner (`alertes`).
func CalendarAlerts(c CalendarContext, loc *time.Location, tr *Translator) ([]PreflightAlert, []string) {
	list := &alertList{alerts: []PreflightAlert{}, questions: []string{}}
	calendarTargetAlerts(list, c, tr)
	calendarDecisionAlerts(list, c, tr)
	if c.Commitment.Required != CommitmentNo {
		list.add("engagement", AlertAttention, tr.T("msg.agenda.alert_commitment", StringParam("reason", c.Commitment.Reason)))
	}
	if c.Write.Operation == CalendarMeeting {
		meetingAlerts(list, c, tr)
	}
	if labels := ImportantAttendeeLabels(c.Attendees); len(labels) > 0 {
		list.add("personnes_importantes", AlertAttention, tr.T("msg.agenda.alert_key_attendees",
			StringParam("people", strings.Join(labels, tr.ListSeparator()))))
	}
	if len(c.Committed) > 0 {
		list.add("conflit_engage", AlertAttention, tr.T("msg.agenda.alert_conflict_committed", //nolint:misspell // name shared with Python
			StringParam("events", describeOverlaps(c.Committed, tr.ListSeparator(), loc, tr))))
		if OwnerStatedDecision(c.Decision) == nil {
			list.ask(tr.T("msg.agenda.ask_conflict", StringParam("events", describeOverlaps(c.Committed, ", ", loc, tr))))
		}
	}
	if len(c.Lifted) > 0 {
		list.add("conflit_leve", AlertInfo, tr.T("msg.agenda.alert_conflict_lifted", //nolint:misspell // name shared with Python
			StringParam("events", describeOverlaps(c.Lifted, tr.ListSeparator(), loc, tr))))
	}
	linkAlerts(list, c, tr)
	return sortAlerts(list.alerts), list.questions
}

// calendarTargetAlerts blocks a write the event cannot take, and tells who a change of it would reach.
func calendarTargetAlerts(list *alertList, c CalendarContext, tr *Translator) {
	operation, ev := c.Write.Operation, c.Event
	if ev != nil && ev.Cancelled {
		list.add(alertEventCancelled, AlertBlocking, tr.T("msg.agenda.alert_cancelled"))
	}
	if operation == CalendarReply && ev != nil {
		if ev.IsOrganizer {
			list.add(alertOwnerOrganizes, AlertBlocking, tr.T("msg.agenda.alert_owner_organizer"))
		} else if ev.Block {
			list.add(alertEventIsBlock, AlertBlocking, tr.T("msg.agenda.alert_is_block"))
		}
	}
	if operation != CalendarModify && operation != CalendarDelete {
		return
	}
	if !EventModifiable(ev) {
		list.add(alertNotABlock, AlertBlocking, tr.M("msg.agenda.alert_not_a_block"))
		return
	}
	others := []string{}
	for _, attendee := range c.Attendees {
		if attendee.IsOwner {
			continue
		}
		name := attendee.Name
		if name == "" {
			name = "?"
		}
		others = append(others, name)
	}
	if len(others) == 0 {
		return
	}
	names := StringParam("attendees", strings.Join(others, tr.ListSeparator()))
	if operation == CalendarDelete {
		list.add("cancels_for_attendees", AlertAttention, tr.T("msg.agenda.alert_delete_with_attendees", names))
	} else {
		list.add("updates_for_attendees", AlertAttention, tr.T("msg.agenda.alert_modify_with_attendees", names))
	}
}

// calendarDecisionAlerts blocks a reply that contradicts the owner, else recalls the standing decision.
func calendarDecisionAlerts(list *alertList, c CalendarContext, tr *Translator) {
	if text := CalendarContradiction(c.Write.Operation, c.Write.Answer, c.Decision, tr); text != "" {
		list.add(alertDecisionOpposite, AlertBlocking, text)
		return
	}
	if c.Decision == nil || c.Write.Operation != CalendarReply {
		return
	}
	note := ""
	if OwnerStatedDecision(c.Decision) == nil {
		note = tr.T("msg.agenda.alert_assistant_note")
	}
	list.add("decision_en_cours", AlertInfo, tr.T("msg.agenda.alert_current_decision", IntParam("id", c.Decision.ID),
		StringParam("label", decisionLabel(c.Decision.Decision, tr)), StringParam("source", tr.Value(c.Decision.Source)),
		StringParam("note", note)))
}

// meetingAlerts tells who a meeting invites, the ones out of the domains of the owner, and a missing link.
func meetingAlerts(list *alertList, c CalendarContext, tr *Translator) {
	invited := []string{}
	for _, invitee := range c.Write.Fields.Invitees {
		invited = append(invited, invitee.Address+" ("+tr.Value(invitee.Role)+")")
	}
	list.add("convocation", AlertAttention, tr.T("msg.agenda.alert_convocation",
		StringParam("invitees", strings.Join(invited, tr.ListSeparator()))))
	if len(c.Outside) > 0 {
		outside := make([]string, len(c.Outside))
		for i, invitee := range c.Outside {
			outside[i] = invitee.Address
		}
		list.add("invites_hors_domaine", AlertAttention, tr.T("msg.agenda.alert_outside_domain",
			StringParam("invitees", strings.Join(outside, ", "))))
	}
	if c.Write.Fields.Teams == nil || !*c.Write.Fields.Teams {
		list.add("sans_lien_teams", AlertInfo, tr.T("msg.agenda.alert_no_teams"))
	}
}

// linkAlerts recalls the link between a block and an invitation.
func linkAlerts(list *alertList, c CalendarContext, tr *Translator) {
	subject := func(link LinkedEvent) Param {
		if link.Subject == "" {
			return StringParam("subject", tr.T("msg.agenda.untitled"))
		}
		return StringParam("subject", link.Subject)
	}
	if c.LinkedBlock != nil {
		list.add("bloc_lie", AlertInfo, tr.T("msg.agenda.alert_block_linked", IntParam("id", c.LinkedBlock.ID), subject(*c.LinkedBlock)))
	}
	if c.Write.Operation != CalendarDelete || len(c.LinkedInvitations) == 0 {
		return
	}
	texts := make([]string, len(c.LinkedInvitations))
	for i, link := range c.LinkedInvitations {
		answer := link.Answer
		if answer == "" {
			answer = "?"
		}
		texts[i] = tr.T("msg.agenda.invitation_ref", IntParam("id", link.ID), subject(link), StringParam("answer", answer))
	}
	list.add("bloc_lie_a_invitation", AlertInfo, tr.T("msg.agenda.alert_block_linked_to_invitation",
		StringParam("invitations", strings.Join(texts, ", "))))
}
