// The alert decision of `visum health --notify` (#765), the dead-man's switch: which degraded accounts, and which
// refused wake-up signal, are told to the owner now. The check runs on its own timer, so it also answers when no
// collection pass ran at all. Pure: the caller reads the verdicts, the marks of the last alerts and the clock. An
// incident is told once, again only after a day while it stays open, and its mark goes as soon as it is over.

package core

import (
	"strings"
	"time"
)

// HealthAlertRepeat is how long an open incident stays quiet after it was told.
const HealthAlertRepeat = 24 * time.Hour

// HealthMarkPrefix starts the reglage key of the mark of an incident: the instant of its last alert (ISO UTC).
const HealthMarkPrefix = "alerte_sante."

// The keys of the incidents that are not an account: the wake-up signal, and the database the check could not read
// (which keeps no mark, since no mark can be read or written without it).
const (
	HealthSignalKey = "signal"
	HealthBaseKey   = "base"
)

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

// UnreadableHealthAlert is the incident of a check that could not read the database: it keeps no mark, so it is told
// at every run while it lasts.
func UnreadableHealthAlert(detail string) HealthAlertItem {
	return HealthAlertItem{Key: HealthBaseKey, Detail: detail}
}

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

// HealthAlertText is the one line the owner is told: the title, then one clause per incident, in the language of the
// call. A wake channel takes one line.
func HealthAlertText(items []HealthAlertItem, tr *Translator) string {
	clauses := make([]string, 0, len(items))
	for _, item := range items {
		switch item.Key {
		case HealthBaseKey:
			clauses = append(clauses, tr.T("msg.sante.base", StringParam("erreur", item.Detail)))
		case HealthSignalKey:
			clauses = append(clauses, tr.T("msg.sante.signal"))
		default:
			reasons := make([]string, 0, len(item.Reasons))
			for _, reason := range item.Reasons {
				reasons = append(reasons, tr.T("msg.sante.raison."+reason))
			}
			clauses = append(clauses, tr.T("msg.sante.compte", StringParam("compte", item.Account),
				StringParam("raisons", strings.Join(reasons, ", ")), StringParam("correction", item.Fix)))
		}
	}
	return tr.T("msg.sante.titre") + " : " + strings.Join(clauses, " ; ")
}
