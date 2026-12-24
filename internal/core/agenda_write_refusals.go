//nolint:misspell // the message and label keys shared with Python are French, byte for byte
package core

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var calendarPreflightPattern = regexp.MustCompile(`^(?i)(?:pf-?)?(\p{Nd}+)$`)

// Any decimal digits read as Python does; false when unreadable: the pre-flight is then simply absent.
func CalendarPreflightReference(text string) (string, bool) {
	match := calendarPreflightPattern.FindStringSubmatch(pythonStrip(text))
	if match == nil {
		return "", false
	}
	digits := strings.Map(decimalDigit, match[1])
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return "", false
	}
	return FormatPreflightReference(id), true
}

func decimalDigit(r rune) rune {
	zero := r
	for unicode.IsDigit(zero - 1) {
		zero--
	}
	return '0' + (r-zero)%10
}

func CalendarCapabilityMissing(connector, ability string, tr *Translator) error {
	return &AppError{Code: CodeUnsupportedCapability, Reason: CapabilityMissingReason(connector, ability, tr)}
}

func UnsealableCalendarRefusal(write CalendarWrite, tr *Translator) error {
	var reason string
	switch {
	case !slices.Contains(CalendarOperations, write.Operation):
		operation := write.Operation
		if operation == "" {
			operation = pythonNone
		}
		reason = tr.T("msg.agenda.unknown_operation", StringParam("operation", operation))
	case write.Operation == CalendarReply && !slices.Contains(CalendarAnswers, write.Answer):
		reason = tr.T("msg.agenda.unknown_answer", StringParam("answer", write.Answer),
			StringParam("answers", strings.Join(CalendarAnswers, "|")))
	case write.Operation == CalendarMeeting && len(write.Fields.Invitees) == 0:
		reason = tr.M("msg.agenda.meeting_without_invitee")
	default:
		reason = tr.T("msg.services_agenda.event_required")
	}
	return &AppError{Reason: reason}
}
