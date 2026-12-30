// `health --notify` (#765), the dead-man's switch on its own timer, is the one read command that writes, and only
// its alert marks (in reglage, or in a file beside an unreadable database). Exit 4 while anything is degraded,
// told now or earlier, and also when the database cannot be read at all.
package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
	"github.com/human-in-command/visum/internal/store"
)

const healthCommand = "health"

// Milliseconds: the check answers in seconds, never after the store's 30 s wait.
const healthNotifyBusyMs = 5000

// The history journal accepts only code, assistant or titulaire: a mark is written by the code.
const healthMarkBy = "code"

// A database that cannot be read cannot keep its own mark: it goes in a 0600 file beside it, removed as soon
// as the database reads again.
const healthMarkSuffix = ".health-alert"

type healthCheck struct {
	native         nativeRead
	readable       bool
	report         core.HealthReport
	marks          map[string]string
	unreadable     string
	markPath       string // the file of the unreadable database's mark, "" when there is no database file
	unreadableMark string // the instant of its last alert, "" when none
	// refused is set when the client key of the call has a reach (#721) or a role too low (#795): the database is fine,
	// the caller may not run the check, and nobody is alerted.
	refused core.Failure
	// keyless is set when the client-key gate refused the call for its key: its configuration warnings stay unsaid.
	keyless bool
}

func readHealthForAlert(ctx context.Context, rt runtimeConfig, argv []string, globals globalOpts) healthCheck {
	open := func(c context.Context, path string) (*store.DB, error) {
		return store.OpenDepotBusy(c, path, healthNotifyBusyMs)
	}
	dbPath, pathErr := resolveDBPath(rt.conf, globals, rt.tr)
	markPath := ""
	if pathErr == nil {
		markPath = unreadableMarkPath(dbPath)
	}
	native, err := openNativeOn(rt, healthCommand, argv, globals, open)
	var refused *core.AppError
	if errors.As(err, &refused) && refused.Code == core.CodeOutsideReach {
		return healthCheck{refused: refused}
	}
	if isRoleRefusal(err) {
		return healthCheck{refused: nativeFailure(err), keyless: true}
	}
	if err != nil {
		return healthCheck{unreadable: err.Error(), markPath: markPath, unreadableMark: readUnreadableMark(markPath),
			keyless: len(confWarningsAfterGate([]string{""}, err)) == 0}
	}
	report, err := collectHealthReport(ctx, native)
	if err == nil {
		var rows map[string]string
		if rows, err = native.db.SettingRows(ctx, core.HealthMarkPrefix); err == nil {
			return healthCheck{native: native, readable: true, report: report, marks: core.HealthMarks(rows),
				markPath: markPath}
		}
	}
	_ = native.db.Close()
	return healthCheck{unreadable: err.Error(), markPath: markPath, unreadableMark: readUnreadableMark(markPath)}
}

// "" for an in-memory database.
func unreadableMarkPath(dbPath string) string {
	if dbPath == "" || dbPath == ":memory:" {
		return ""
	}
	return dbPath + healthMarkSuffix
}

// "" when the mark is absent or unreadable: the incident is told again, as such a mark silences nothing.
func readUnreadableMark(path string) string {
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path) //nolint:gosec // the file beside the database this command was given
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (c healthCheck) close() {
	if c.readable {
		_ = c.native.db.Close()
	}
}

// An unreadable database is itself the incident, told once a day while it lasts.
func (c healthCheck) plan(now time.Time) core.HealthAlertPlan {
	if !c.readable {
		if !core.UnreadableAlertDue(c.unreadableMark, now) {
			return core.HealthAlertPlan{}
		}
		return core.HealthAlertPlan{Send: []core.HealthAlertItem{core.UnreadableHealthAlert(c.unreadable)}}
	}
	return core.PlanHealthAlerts(c.report, c.marks, now)
}

type alertOutcome struct {
	text string
	sent bool
	why  string
}

// A notifier that cannot be built or fails is a fact of the answer, never a crash: nothing is marked, so
// the next run tells it again.
func tellHealthAlert(ctx context.Context, rt runtimeConfig, c healthCheck, items []core.HealthAlertItem,
	warnings *[]string) alertOutcome {
	text := core.HealthAlertText(items, rt.tr)
	conf := rt.conf
	var notes core.NotesSender
	var host core.WakeHost
	if dir := wakeHostDir(c.markPath); dir != "" {
		host = platform.NewWakeHost(dir) // a database that cannot be read: beside it, as its mark
	}
	if c.readable {
		conf = c.native.conf
		host = wakeHost(c.native)
		notes = notesWriter{native: c.native, warn: func(w string) { *warnings = append(*warnings, w) }}
	}
	wake, err := notifier.New(conf, notifier.Options{Translator: rt.tr, Notes: notes, Host: host})
	if err != nil {
		return alertOutcome{text: text, why: err.Error()}
	}
	if wake == nil {
		return alertOutcome{text: text, why: rt.tr.T("msg.health.no_channel")}
	}
	sent, detail, err := wake.Wake(ctx, text)
	if err != nil {
		return alertOutcome{text: text, why: err.Error()}
	}
	return alertOutcome{text: text, sent: sent, why: detail}
}

func wakeHostDir(markPath string) string {
	path := markPath
	if path == "" {
		path = core.WritesLogPath(core.GoSystem(runtime.GOOS), environMap(), platform.HomeDir())
		if !filepath.IsAbs(path) {
			return ""
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return filepath.Dir(abs)
}

// An unreadable database's mark is written only once the alert went. A write that fails is a warning: the
// worst case is one alert repeated.
func recordHealthMarks(ctx context.Context, c healthCheck, plan core.HealthAlertPlan, sent bool, now time.Time,
	warnings *[]string) {
	if !c.readable {
		if sent && c.markPath != "" {
			if err := os.WriteFile(c.markPath, []byte(core.ToUTCISO(now)), 0o600); err != nil {
				*warnings = append(*warnings, err.Error())
			}
		}
		return
	}
	if c.markPath != "" {
		if err := os.Remove(c.markPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			*warnings = append(*warnings, err.Error())
		}
	}
	if sent {
		for _, item := range plan.Send {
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
	if check.refused != nil {
		return writeFailure(healthCommand, check.refused, now, rt.loc, rt.tr, wantJSON, stdout, stderr)
	}
	if !check.keyless {
		sayConfWarnings(healthCommand, rt.confWarnings, stderr)
	}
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
		value, err := healthWithGaps(check.report, native)
		if err != nil {
			warnings = append(warnings, err.Error())
		}
		data = withAlert(value, alert)
	}
	code = succeed(native, healthCommand, data, warnings, wantJSON, stdout, stderr)
	if code == exitOK && degraded {
		return exitHealthDegraded
	}
	return code
}

func alertValue(outcome alertOutcome) core.Value {
	return objectOf(
		fld("text", core.StringValue(outcome.text)),
		fld("sent", core.BoolValue(outcome.sent)),
		fld("detail", nullableTextValue(nonEmptyPtr(outcome.why))),
	)
}

func withAlert(data core.Value, alert core.Value) core.Value {
	if data.Kind == core.ValueObject {
		data.Object.Set("alert", alert)
	}
	return data
}

func unreadableHealthValue(reason string, alert core.Value) core.Value {
	return objectOf(
		fld("degraded", core.BoolValue(true)),
		fld("database_readable", core.BoolValue(false)),
		fld("error", core.StringValue(reason)),
		fld("alert", alert),
	)
}
