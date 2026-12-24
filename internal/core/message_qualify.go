package core

import "time"

const NoReplyReason = "no_reply_needed"

// The stored word that clears a retry date (--retry none).
const QualifyClearedRetry = "aucune" //nolint:misspell // internal marker, shared with Python

var followUpStatuses = []string{"clos", "ignore", "envoye"} //nolint:misspell // stored status values, shared with Python

const (
	QualifyNeedsDateKey = "msg.services_suite.needs_date"
	QualifyNeedsTodoKey = "msg.services_suite.needs_todo"
)

func QualifyHasRetry(retry *string) bool {
	return retry != nil && *retry != QualifyClearedRetry
}

// Answers the message key of the refusal; "" when the gesture is coherent.
func CheckFollowUp(status string, retry *string, todo string, already bool) string {
	if todo != "" && retry != nil && *retry == QualifyClearedRetry {
		return QualifyNeedsDateKey
	}
	if QualifyHasRetry(retry) && containsString(followUpStatuses, status) && todo == "" && !already {
		return QualifyNeedsTodoKey
	}
	return ""
}

func DefaultRetryApplies(todo string, retry *string, alreadyDated bool) bool {
	return todo != "" && retry == nil && !alreadyDated
}

func DefaultRetryDate(table *ScheduleTable, now time.Time, loc *time.Location) string {
	return table.NextWeeklyReviewDate(now.AddDate(0, 0, 1), loc)
}

func NoReplyReasonText(detail *string) string {
	if detail != nil {
		if trimmed := pythonStrip(*detail); trimmed != "" {
			return NoReplyReason + ": " + trimmed
		}
	}
	return NoReplyReason
}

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

func QualifyTrim(text *string) string {
	if text == nil {
		return ""
	}
	return pythonStrip(*text)
}
