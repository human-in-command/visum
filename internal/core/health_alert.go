// The alert decision of `visum health --notify` (#765), the dead-man's switch: which degraded accounts, which refused
// wake-up signal and which unreadable database are told to the owner now. The check runs on its own timer, so it also
// answers when no collection pass ran at all. Pure: the caller reads the verdicts, the marks and the clock. An open
// incident is told once, again after a day while it stays open, and its mark goes as soon as it is over. The line told
// is bounded by the bridge's signal length, the account names first.

package core

import (
	"strings"
	"time"
	"unicode/utf8"
)

// HealthAlertRepeat is how long an open incident stays quiet after it was told.
const HealthAlertRepeat = 24 * time.Hour

// HealthMarkPrefix starts the reglage key of the mark of an open incident: the instant of its last alert (ISO UTC).
const HealthMarkPrefix = "health_alert."

// The keys of the incidents that are not an account: the wake-up signal, and the database that cannot be read (its
// mark is a file beside the database, since no mark can be read or written in a database that cannot be read).
const (
	HealthSignalKey = "signal"
	HealthBaseKey   = "base"
)

// healthDetailChars bounds the database error an alert carries.
const healthDetailChars = 100

// HealthAlertItem is one incident to tell: an account, the wake-up signal, or the unreadable database.
type HealthAlertItem struct {
	Key     string
	Account string
	Reasons []string
	Fix     string
	Detail  string // what the check could not read, for the database incident
}

// HealthAlertPlan is what to do now: the incidents to tell, and the marks to drop because their incident is over (an
// account ok again, or no longer known), so that the next incident is told at once.
type HealthAlertPlan struct {
	Send  []HealthAlertItem
	Clear []string
}

// HealthMarkKey is the reglage key of the mark of an incident.
func HealthMarkKey(key string) string { return HealthMarkPrefix + key }

// HealthMarks turns the reglage rows read under HealthMarkPrefix into the marks of the incidents, by incident key.
func HealthMarks(rows map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range rows {
		if name, ok := strings.CutPrefix(key, HealthMarkPrefix); ok {
			out[name] = value
		}
	}
	return out
}

// PlanHealthAlerts decides what to tell now. marks holds the instant of the last alert of each open incident; an
// incident with no mark, or whose mark is a day old or more, is told. An account ok again drops its mark, and so does
// a mark whose incident is no longer seen. The signal is an incident like an account.
func PlanHealthAlerts(report HealthReport, marks map[string]string, now time.Time) HealthAlertPlan {
	plan := HealthAlertPlan{}
	seen := map[string]bool{}
	for _, a := range report.Accounts {
		seen[a.Account] = true
		if !a.Degraded() {
			plan.dropMark(a.Account, marks)
			continue
		}
		if alertDue(marks[a.Account], now) {
			plan.Send = append(plan.Send, HealthAlertItem{Key: a.Account, Account: a.Account, Reasons: a.Reasons, Fix: a.Fix})
		}
	}
	seen[HealthSignalKey] = true
	if report.SignalRefused {
		if alertDue(marks[HealthSignalKey], now) {
			plan.Send = append(plan.Send, HealthAlertItem{Key: HealthSignalKey})
		}
	} else {
		plan.dropMark(HealthSignalKey, marks)
	}
	for key := range marks {
		if !seen[key] {
			plan.Clear = append(plan.Clear, key)
		}
	}
	return plan
}

// UnreadableHealthAlert is the incident of a database that cannot be read.
func UnreadableHealthAlert(detail string) HealthAlertItem {
	return HealthAlertItem{Key: HealthBaseKey, Detail: detail}
}

// UnreadableAlertDue says that an unreadable database is to be told now. lastAlert is the instant kept beside the
// database ("" when there is none, or when it cannot be read): it is told once a day while it lasts.
func UnreadableAlertDue(lastAlert string, now time.Time) bool { return alertDue(lastAlert, now) }

// dropMark schedules the mark of an incident that is over, when there is one.
func (p *HealthAlertPlan) dropMark(key string, marks map[string]string) {
	if _, marked := marks[key]; marked {
		p.Clear = append(p.Clear, key)
	}
}

// alertDue says that an incident with this mark (its last alert, "" when none) is to be told now.
func alertDue(mark string, now time.Time) bool {
	if mark == "" {
		return true
	}
	last, err := ParseUTC(mark)
	if err != nil {
		return true
	}
	return now.Sub(last) >= HealthAlertRepeat
}

// HealthAlertText is the one line the owner is told, in the language of the call, bounded by the bridge's signal
// length. The account clauses come first and are kept whole; the ones that do not fit are counted, not told.
func HealthAlertText(items []HealthAlertItem, tr *Translator) string {
	head := tr.T("msg.health.alert", StringParam("incidents", ""))
	budget := wakeupSignalChars - utf8.RuneCountInString(head)
	clauses := make([]string, 0, len(items))
	for _, item := range items {
		clauses = append(clauses, healthClause(item, tr))
	}
	incidents := healthIncidents(clauses, func(n int) string {
		return tr.T("msg.health.more", IntParam("n", int64(n)))
	}, tr.T("msg.health.separator"), budget)
	return tr.T("msg.health.alert", StringParam("incidents", incidents))
}

// healthClause is the text of one incident.
func healthClause(item HealthAlertItem, tr *Translator) string {
	switch item.Key {
	case HealthBaseKey:
		return tr.T("msg.health.database", StringParam("error", searchRunesPrefix(item.Detail, healthDetailChars)))
	case HealthSignalKey:
		return tr.T("msg.health.signal")
	}
	reasons := make([]string, 0, len(item.Reasons))
	for _, reason := range item.Reasons {
		reasons = append(reasons, tr.T("msg.health.reason."+reason))
	}
	return tr.T("msg.health.account", StringParam("account", item.Account),
		StringParam("reasons", strings.Join(reasons, ", ")), StringParam("fix", item.Fix))
}

// healthIncidents joins the clauses within budget runes. When some do not fit, the last ones are dropped and counted
// by more; a single clause too long is cut, so the line never exceeds the budget.
func healthIncidents(clauses []string, more func(int) string, sep string, budget int) string {
	for n := len(clauses); n >= 1; n-- {
		parts := append([]string{}, clauses[:n]...)
		if n < len(clauses) {
			parts = append(parts, more(len(clauses)-n))
		}
		text := strings.Join(parts, sep)
		if utf8.RuneCountInString(text) <= budget {
			return text
		}
		if n == 1 {
			return searchRunesPrefix(text, budget)
		}
	}
	return searchRunesPrefix(more(len(clauses)), budget)
}
