// What a calendar command refuses when it cannot do what it is asked (ported from `capacite` of
// `assistant/connecteurs/registre.py`, `lire_reference` of `assistant/services_preflight.py` and `texte_operation` of
// `assistant/noyau/agenda.py`): a connector without the ability, a pre-flight reference, an operation without a text.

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

// CalendarPreflightReference reads a reference as Python does, any decimal digits included, and answers it in its
// PF-<id> form. false when it is unreadable: the pre-flight is then simply absent.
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

// decimalDigit is the ASCII digit of the same value: each script holds its ten digits in a row, from zero.
func decimalDigit(r rune) rune {
	zero := r
	for unicode.IsDigit(zero - 1) {
		zero--
	}
	return '0' + (r-zero)%10
}

// CalendarCapabilityMissing is the failure of a connector that does not have a calendar ability. ability is the last
// part of the key that names it (`label.capacite.<ability>`).
func CalendarCapabilityMissing(connector, ability string, tr *Translator) error {
	label := tr.TOr("label.capacite."+ability, tr.T("label.capacite.defaut"))
	return &AppError{Code: CodeExternal, Reason: tr.T("msg.registre.capability_missing",
		StringParam("connector", connector), StringParam("capability", label))}
}

// UnsealableCalendarRefusal says why an operation has no canonical text.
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
