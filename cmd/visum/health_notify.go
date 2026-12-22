// The alert of `visum health --notify` (#765), the dead-man's switch on its own timer, which also answers when no
// collection pass ran at all. It reads the verdicts on a database that answers within seconds, decides which incident
// is new (core.PlanHealthAlerts), tells it through the configured notifier, and keeps one mark per incident in
// reglage. It is the one read command that writes, and only those marks. Exit 4 while anything is degraded, told now
// or earlier, and also when the database cannot be read at all.
package main

import (
	"context"
	"io"
	"time"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// healthCommand is the command word of the check, as the envelope names it.
const healthCommand = "health"

// healthNotifyBusyMs bounds every wait of the check on the database: it answers in seconds, never the store's 30 s.
const healthNotifyBusyMs = 5000

// healthMarkBy is who the history journal names when the check writes a mark: the code, not a person (the journal
// accepts only code, assistant or titulaire).
const healthMarkBy = "code"

// healthCheck is what the check could read: the native state, the verdicts and the marks of the last alerts when the
// database opened and answered, otherwise why it did not.
type healthCheck struct {
	native     nativeRead
	readable   bool
	report     core.HealthReport
	marks      map[string]string
	unreadable string
}

// readHealthForAlert opens the database with the short busy timeout and reads the verdicts and the marks.
func readHealthForAlert(ctx context.Context, rt runtimeConfig, argv []string, globals globalOpts) healthCheck {
	open := func(c context.Context, path string) (*store.DB, error) {
		return store.OpenDepotBusy(c, path, healthNotifyBusyMs)
	}
	native, err := openNativeOn(rt, argv, globals, open)
	if err != nil {
		return healthCheck{unreadable: err.Error()}
	}
	report, err := collectHealthReport(ctx, native)
	if err == nil {
		var rows map[string]string
		if rows, err = native.db.SettingRows(ctx, core.HealthMarkPrefix); err == nil {
			return healthCheck{native: native, readable: true, report: report, marks: core.HealthMarks(rows)}
		}
	}
	_ = native.db.Close()
	return healthCheck{unreadable: err.Error()}
}

// close releases the database of a check that could read it.
func (c healthCheck) close() {
	if c.readable {
		_ = c.native.db.Close()
	}
}

// plan decides what to tell now. A database that could not be read is itself the incident, told at every run.
func (c healthCheck) plan(now time.Time) core.HealthAlertPlan {
	if !c.readable {
		return core.HealthAlertPlan{Send: []core.HealthAlertItem{core.UnreadableHealthAlert(c.unreadable)}}
	}
	return core.PlanHealthAlerts(c.report, c.marks, now)
}

// alertOutcome is what became of the text told: whether the notifier took it, and its detail.
type alertOutcome struct {
	text string
	sent bool
	why  string
}

// tellHealthAlert sends the incidents as one line through the configured notifier. A notifier that cannot be built
// or fails is a fact of the answer, never a crash: nothing is marked, so the next run tells it again.
func tellHealthAlert(ctx context.Context, rt runtimeConfig, c healthCheck, items []core.HealthAlertItem,
	warnings *[]string) alertOutcome {
	text := core.HealthAlertText(items, rt.tr)
	conf := rt.conf
	var notes core.NotesSender
	if c.readable {
		conf = c.native.conf
		notes = notesWriter{native: c.native, warn: func(w string) { *warnings = append(*warnings, w) }}
	}
	wake, err := notifier.New(conf, notifier.Options{Translator: rt.tr, Notes: notes})
	if err != nil {
		return alertOutcome{text: text, why: err.Error()}
	}
	sent, detail, err := wake.Wake(ctx, text)
	if err != nil {
		return alertOutcome{text: text, why: err.Error()}
	}
	return alertOutcome{text: text, sent: sent, why: detail}
}

// recordHealthMarks writes the mark of every incident told, and drops the marks of the incidents that are over. A
// write that fails is a warning: the worst case is one alert repeated.
func recordHealthMarks(ctx context.Context, c healthCheck, plan core.HealthAlertPlan, sent bool, now time.Time,
	warnings *[]string) {
	if !c.readable {
		return
	}
	if sent {
		for _, item := range plan.Send {
			if item.Key == core.HealthBaseKey {
				continue
			}
			key := core.HealthMarkKey(item.Key)
			if err := c.native.db.SetSetting(ctx, key, core.ToUTCISO(now), healthMarkBy, 0); err != nil {
				*warnings = append(*warnings, err.Error())
			}
		}
	}
	for _, key := range plan.Clear {
		if _, err := c.native.db.DeleteSetting(ctx, core.HealthMarkKey(key), healthMarkBy); err != nil {
			*warnings = append(*warnings, err.Error())
		}
	}
}

// runHealthNotify is `visum health --notify`: the check, its alert, its marks, and the answer with the alert in it.
func runHealthNotify(prog0 string, argv []string, globals globalOpts, wantJSON bool,
	stdout, stderr io.Writer) int {
	rt, code, ok := loadRuntime(prog0, healthCommand, argv, wantJSON, stdout, stderr)
	if !ok {
		return code
	}
	now := time.Now()
	ctx := context.Background()
	check := readHealthForAlert(ctx, rt, argv, globals)
	defer check.close()
	plan := check.plan(now)
	var warnings []string
	alert := core.NullValue()
	if len(plan.Send) > 0 {
		outcome := tellHealthAlert(ctx, rt, check, plan.Send, &warnings)
		recordHealthMarks(ctx, check, plan, outcome.sent, now, &warnings)
		alert = alertValue(outcome)
	} else {
		recordHealthMarks(ctx, check, plan, false, now, &warnings)
	}
	degraded := !check.readable || check.report.Degraded
	native := nativeRead{rt: rt, now: now}
	data := unreadableHealthValue(check.unreadable, alert)
	if check.readable {
		native = check.native
		data = withAlert(healthReportValue(check.report, native), alert)
	}
	code = succeed(native, healthCommand, data, warnings, wantJSON, stdout, stderr)
	if code == exitOK && degraded {
		return exitHealthDegraded
	}
	return code
}

// alertValue is the alert of this run in the answer: its text, whether the notifier took it, and why not.
func alertValue(outcome alertOutcome) core.Value {
	return objectOf(
		fld("text", core.StringValue(outcome.text)),
		fld("sent", core.BoolValue(outcome.sent)),
		fld("detail", nullableTextValue(nonEmptyPtr(outcome.why))),
	)
}

// withAlert lays the alert of the run on the answer (null when nothing was new to tell).
func withAlert(data core.Value, alert core.Value) core.Value {
	if data.Kind == core.ValueObject {
		data.Object.Set("alert", alert)
	}
	return data
}

// unreadableHealthValue is the answer when the database could not be read: degraded, with why.
func unreadableHealthValue(reason string, alert core.Value) core.Value {
	return objectOf(
		fld("degraded", core.BoolValue(true)),
		fld("database_readable", core.BoolValue(false)),
		fld("error", core.StringValue(reason)),
		fld("alert", alert),
	)
}
