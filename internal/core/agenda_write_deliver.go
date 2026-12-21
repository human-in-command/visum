// The pure parts of a real calendar write (ported from `_ecriture` of `assistant/services_agenda.py`): what a failed
// write answers, the target of its journal line, the refusal of a target that still has an uncertain write, and what
// the answer of a write that went out adds to the answer of the dry run.

//nolint:misspell // the internal keys and stored values are French, byte for byte
package core

import (
	"fmt"
	"unicode/utf8"
)

// calendarUncertainDetailRunes bounds the detail of an uncertain calendar write.
const calendarUncertainDetailRunes = 200

// calendarOwnerAnswers are the answers to an invitation as the event stores the owner's one.
var calendarOwnerAnswers = map[string]string{CalendarAnswerAccept: "accepted", CalendarAnswerDecline: "declined",
	CalendarAnswerTentative: "tentativelyAccepted"}

// CalendarOwnerAnswer is what the stored event says after the owner answered.
func CalendarOwnerAnswer(answer string) string { return calendarOwnerAnswers[answer] }

// CalendarJournalKind is the kind of the journal line of a calendar write.
func CalendarJournalKind(operation string) string { return "agenda-" + operation }

// CalendarJournalTarget names the event of a journal line, or the creation when there is none yet.
func CalendarJournalTarget(operation string, eventID *int64) string {
	switch {
	case eventID != nil:
		return fmt.Sprintf("evt-%d", *eventID)
	case operation == CalendarMeeting:
		return "reunion"
	default:
		return "creation"
	}
}

// UncertainCalendarRefusal refuses a write on a target whose earlier write may have left. id is the number of that
// send, or "?" when only the reservation index knows of it.
func UncertainCalendarRefusal(id Param, operation string, tr *Translator) Refusal {
	if operation == "" {
		operation = "?"
	}
	return Refusal{Code: CodeAgendaUncertain, Rule: tr.T("regle.envoi_unique"), RuleFirst: true,
		Reason: tr.T("msg.services_agenda.uncertain_pending", id, StringParam("operation", operation))}
}

// CalendarHTTPFailure is the failure of a calendar write answered with a status of 300 or more, nil below: a 5xx may
// have left (uncertain), anything else is a refusal of the system (certain).
func CalendarHTTPFailure(provider string, status int, tr *Translator) error {
	if status < 300 {
		return nil
	}
	failure := &ConnectorError{Code: CodeExternal, Status: status, Reason: tr.T("msg.services_agenda.http_error",
		StringParam("provider", provider), IntParam("http", int64(status)))}
	if status >= 500 {
		failure.Code = CodeWriteUncertain
	}
	return failure
}

// UncertainCalendarFailure is what a calendar write answers when it may have left: the reservation is kept.
func UncertainCalendarFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > calendarUncertainDetailRunes {
		detail = string([]rune(detail)[:calendarUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_agenda.uncertain_kept",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

// CalendarDone is the proof of a calendar write that went out. Status is 0 and CreatedRef "" when the connector gave
// none; MeetingLink and Next are those of a meeting or of a block just placed.
type CalendarDone struct {
	Operation   string
	SendID      int64
	Status      int
	Approval    string
	Journal     string
	CreatedRef  string
	Deferred    *OwedQualifications
	MeetingLink string
	Next        string
}

// AddCalendarDone extends the answer of a calendar write with its proof, in Python's key order.
func AddCalendarDone(out *OrderedObject, done CalendarDone) {
	status, ref := NullValue(), NullValue()
	if done.Status != 0 {
		status = IntValue(int64(done.Status))
	}
	if done.CreatedRef != "" {
		ref = StringValue(done.CreatedRef)
	}
	out.Set("envoye", BoolValue(true))
	out.Set("envoi_id", IntValue(done.SendID))
	out.Set("http", status)
	out.Set("parole", StringValue(done.Approval))
	out.Set("journal", StringValue(done.Journal))
	out.Set("ref_evenement", ref)
	if done.Deferred != nil {
		out.Set("qualification_differee", QualificationReminderValue(done.Deferred))
	}
	switch done.Operation {
	case CalendarMeeting:
		link := NullValue()
		if done.MeetingLink != "" {
			link = StringValue(done.MeetingLink)
		}
		out.Set("lien_teams", link)
		out.Set("suite", StringValue(done.Next))
	case CalendarCreate:
		out.Set("suite", StringValue(done.Next))
	}
}
