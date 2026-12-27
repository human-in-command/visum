// An open incident is told once, and again after a day while it stays open.
// The line is bounded by the bridge signal length; the account names come first.

package core

import (
	"strings"
	"time"
	"unicode/utf8"
)

const HealthAlertRepeat = 24 * time.Hour

// Prefix of the reglage key of an incident mark: its last alert, ISO UTC.
const HealthMarkPrefix = "health_alert."

// Incident keys that are not an account: the wake-up signal, and the unreadable database,
// whose mark is a file beside it (no mark can be written in a database that cannot be read).
const (
	HealthSignalKey = "signal"
	HealthBaseKey   = "base"
)

// Bounds the database error an alert carries, in characters.
const healthDetailChars = 100

type HealthAlertItem struct {
	Key       string
	Account   string
	Reasons   []string
	Fix       string
	ErrorCode string
	Detail    string
}

type HealthAlertPlan struct {
	Send  []HealthAlertItem
	Clear []string
}

func HealthMarkKey(key string) string { return HealthMarkPrefix + key }

func HealthMarks(rows map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range rows {
		if name, ok := strings.CutPrefix(key, HealthMarkPrefix); ok {
			out[name] = value
		}
	}
	return out
}

// An incident with no mark, or a mark a day old, is told; a mark whose incident is over is dropped.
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
			plan.Send = append(plan.Send, HealthAlertItem{Key: a.Account, Account: a.Account, Reasons: a.Reasons, Fix: a.Fix, ErrorCode: a.ErrorCode})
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

func UnreadableHealthAlert(detail string) HealthAlertItem {
	return HealthAlertItem{Key: HealthBaseKey, Detail: detail}
}

// lastAlert is "" when there is none or it cannot be read: told once a day while it lasts.
func UnreadableAlertDue(lastAlert string, now time.Time) bool { return alertDue(lastAlert, now) }

func (p *HealthAlertPlan) dropMark(key string, marks map[string]string) {
	if _, marked := marks[key]; marked {
		p.Clear = append(p.Clear, key)
	}
}

// The mark is the last alert, "" when none.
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

// The account clauses come first and are kept whole; the ones that do not fit are counted, not told.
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
	fix := item.Fix
	if IsPhoneCode(item.ErrorCode) {
		fix = tr.T("msg.health.fix_" + item.ErrorCode)
	}
	return tr.T("msg.health.account", StringParam("account", item.Account),
		StringParam("reasons", strings.Join(reasons, ", ")), StringParam("fix", fix))
}

// Budget in runes; a single clause too long is cut, so the line never exceeds it.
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
			if len(clauses) > 1 {
				tail := sep + more(len(clauses)-1)
				if headBudget := budget - utf8.RuneCountInString(tail); headBudget >= 2 {
					return truncateAlertClause(clauses[0], headBudget) + tail
				}
				return truncateAlertClause(more(len(clauses)), budget)
			}
			return truncateAlertClause(text, budget)
		}
	}
	return truncateAlertClause(more(len(clauses)), budget)
}

func truncateAlertClause(text string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if budget == 1 {
		return "…"
	}
	if utf8.RuneCountInString(text) <= budget {
		return text
	}
	prefix := searchRunesPrefix(text, budget-1)
	if idx := strings.LastIndexAny(prefix, " \t"); idx > 0 {
		prefix = strings.TrimRight(prefix[:idx], " \t")
	}
	return prefix + "…"
}
