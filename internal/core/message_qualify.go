// The pure rules of `message qualify` (ported from `assistant/services_etat.py` and
// `assistant/services_suite.py`): what the gesture needs to be
// coherent, the day a follow-up gets when none is named, and the coded reason of "no answer needed".
// Nothing here reads a clock, a file or a database: the callers inject the instant and the stored facts.
package core

import "time"

// NoReplyReason is the coded reason written when the agent says that no answer is needed
// (`RAISON` of the Python module for unanswered closures).
const NoReplyReason = "no_reply_needed"

// QualifyClearedRetry is the stored word of a retry date cleared by `--retry none`.
const QualifyClearedRetry = "aucune" //nolint:misspell // internal marker, shared with Python

// followUpStatuses are the statuses a follow-up date is declared on explicitly (`services_suite.REGLES`).
var followUpStatuses = []string{"clos", "ignore", "envoye"} //nolint:misspell // stored status values, shared with Python

// Message keys of the follow-up refusals.
const (
	QualifyNeedsDateKey = "msg.services_suite.needs_date"
	QualifyNeedsTodoKey = "msg.services_suite.needs_todo"
)

// QualifyHasRetry reports whether a retry date is posed: given, and not the cleared word.
func QualifyHasRetry(retry *string) bool {
	return retry != nil && *retry != QualifyClearedRetry
}

// CheckFollowUp is `services_suite.controler`: what is to be done does not go with a cleared date, and a date on
// a settled message needs what is to be done, unless a follow-up already stands (`already`) and only its date
// moves. It answers the message key of the refusal, "" when the gesture is coherent.
func CheckFollowUp(status string, retry *string, todo string, already bool) string {
	if todo != "" && retry != nil && *retry == QualifyClearedRetry {
		return QualifyNeedsDateKey
	}
	if QualifyHasRetry(retry) && containsString(followUpStatuses, status) && todo == "" && !already {
		return QualifyNeedsTodoKey
	}
	return ""
}

// DefaultRetryApplies reports whether Visum gives the day itself (`services_suite.date_par_defaut`): what is to
// be done is named, no date is, and no date already stands on the message (`alreadyDated`).
func DefaultRetryApplies(todo string, retry *string, alreadyDated bool) bool {
	return todo != "" && retry == nil && !alreadyDated
}

// DefaultRetryDate is the local day of the next weekly review, counted from tomorrow (the day Visum gives to a
// follow-up that names none).
func DefaultRetryDate(table *ScheduleTable, now time.Time, loc *time.Location) string {
	return table.NextWeeklyReviewDate(now.AddDate(0, 0, 1), loc)
}

// NoReplyReasonText is the coded reason of "no answer is needed", with the agent's own words after it
// (`raison` of the same Python module).
func NoReplyReasonText(detail *string) string {
	if detail != nil {
		if trimmed := pythonStrip(*detail); trimmed != "" {
			return NoReplyReason + ": " + trimmed
		}
	}
	return NoReplyReason
}

// QualifyHasContent reports whether the gesture asks for something: a status, a topic, a case, a retry date,
// something to do or a ticket, or the no-reply flag.
func QualifyHasContent(noReply bool, given ...bool) bool {
	if noReply {
		return true
	}
	for _, g := range given {
		if g {
			return true
		}
	}
	return false
}

// QualifyTrim is the text of an optional option as the reference reads it: stripped, empty when blank.
func QualifyTrim(text *string) string {
	if text == nil {
		return ""
	}
	return pythonStrip(*text)
}
