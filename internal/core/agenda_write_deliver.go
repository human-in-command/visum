//nolint:misspell // the internal keys and stored values are French, byte for byte
package core

import (
	"fmt"
	"unicode/utf8"
)

// Detail length bound in runes.
const calendarUncertainDetailRunes = 200

var calendarOwnerAnswers = map[string]string{CalendarAnswerAccept: "accepted", CalendarAnswerDecline: "declined",
	CalendarAnswerTentative: "tentativelyAccepted"}

func CalendarOwnerAnswer(answer string) string { return calendarOwnerAnswers[answer] }

func CalendarJournalKind(operation string) string { return "agenda-" + operation }

// A nil event id names the creation.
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

// id is the send number, or "?" when only the reservation index knows it.
func UncertainCalendarRefusal(id Param, operation string, tr *Translator) Refusal {
	if operation == "" {
		operation = "?"
	}
	return Refusal{Code: CodeAgendaUncertain, Rule: tr.T("regle.envoi_unique"), RuleFirst: true,
		Reason: tr.T("msg.services_agenda.uncertain_pending", id, StringParam("operation", operation))}
}

// A 5xx may have left (uncertain); other statuses are certain refusals. Nil below 300.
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

// The reservation is kept: the write may have left.
func UncertainCalendarFailure(sendID int64, cause error, tr *Translator) error {
	detail := cause.Error()
	if utf8.RuneCountInString(detail) > calendarUncertainDetailRunes {
		detail = string([]rune(detail)[:calendarUncertainDetailRunes])
	}
	return &ConnectorError{Code: CodeWriteUncertain, Reason: tr.T("msg.services_agenda.uncertain_kept",
		IntParam("id", sendID), StringParam("type", pythonFailureKind(cause)), StringParam("detail", detail))}
}

// Status 0 and an empty CreatedRef mean the connector gave none.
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

// Keys follow Python's order.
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
