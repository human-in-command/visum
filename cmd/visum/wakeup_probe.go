// `visum wakeup test [--dry-run]` (issue #840): try the wake command without waiting for a real wake-up. The dry
// run shows the argument list; the run starts it once with the line `wakeup test`. The database only gets the
// journal line of the run.
package main

import (
	"context"
	"io"

	"github.com/human-in-command/visum/internal/connectors/notifier"
	"github.com/human-in-command/visum/internal/core"
)

// wakeupTestDecl declares `wakeup test [--dry-run]`.
func wakeupTestDecl() verbDecl {
	return verbDecl{
		internal: "reveil essayer", //nolint:misspell // internal command name, translated at the boundary
		decl: commandDecl{options: []optDecl{
			{flag: "--dry-run", dest: "a_sec", kind: optFlag, help: "arg.reveil essayer.a-sec"}, //nolint:misspell // internal dest name
		}},
		native: wakeupTestVerb,
	}
}

// wakeupTestPlan is what a test would run: the argument list of a real wake-up and the channel that would run it.
type wakeupTestPlan struct {
	argv     []string
	through  []string
	detach   bool
	warnings []string
}

// planWakeupTest reads the configuration as a real wake-up would, whatever the notification mode.
func planWakeupTest(conf *core.INIFile, host core.WakeHost, tr *core.Translator) (wakeupTestPlan, error) {
	argv, err := notifier.WakeArgv(conf, core.WakeTestLine, tr)
	if err != nil {
		return wakeupTestPlan{}, err
	}
	value, _ := conf.Value("notification", core.SettingWakeDetach)
	detach, err := core.WakeDetach(value, tr)
	if err != nil {
		return wakeupTestPlan{}, err
	}
	plan := wakeupTestPlan{argv: argv, detach: detach}
	if detach {
		plan.through = host.Through()
	}
	// The command is tried whatever the mode says: a mode that would not run it, or a wrong one, is only told.
	mode, err := core.ConfiguredNotificationMode(conf, tr)
	switch {
	case err != nil:
		plan.warnings = append(plan.warnings, err.Error())
	case mode != "command":
		plan.warnings = append(plan.warnings, tr.T("msg.notification.wake_test_other_mode",
			core.StringParam("mode", mode)))
	}
	return plan, nil
}

// wakeupTestVerb answers `wakeup test`.
func wakeupTestVerb(native nativeRead, v *leafValues, internal string, wantJSON bool, stdout, stderr io.Writer) int {
	tr := native.rt.tr
	host := wakeHost(native)
	plan, err := planWakeupTest(native.conf, host, tr)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	fields := []core.Field{
		fld("argv", wordList(plan.argv)),
		fld("detach", core.BoolValue(plan.detach)),
	}
	if plan.detach {
		fields = append(fields, fld("launched_through", wordList(plan.through)),
			fld("log", core.StringValue(host.LogPath())))
	}
	if v.flag("a_sec") { //nolint:misspell // internal dest name
		if plan.detach {
			plan.warnings = append(plan.warnings, tr.T("msg.notification.wake_test_scope_note"))
		}
		return succeed(native, internal, objectOf(fields...), plan.warnings, wantJSON, stdout, stderr)
	}
	ran, err := runWakeupTest(context.Background(), native, plan.detach, host)
	if err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if err := native.db.RecordWakeTest(context.Background(), ran.status, v.globals.actor, nowISO(native)); err != nil {
		return writeAppFailure(native, internal, err, wantJSON, stdout, stderr)
	}
	if failure := wakeupTestFailure(ran); failure != nil {
		return writeAppFailure(native, internal, failure, wantJSON, stdout, stderr)
	}
	fields = append(fields, fld("status", core.StringValue(ran.status)))
	if ran.exited {
		fields = append(fields, fld("exit_status", core.IntValue(int64(ran.code))))
	}
	fields = append(fields, fld("output", core.StringValue(ran.detail)))
	return succeed(native, internal, objectOf(fields...), plan.warnings, wantJSON, stdout, stderr)
}

// wakeupTestRun is what one run came to: started, held, exited, timeout or not_started.
type wakeupTestRun struct {
	status string
	exited bool
	code   int
	detail string
}

// wakeupTestFailure is the failure a run answers with when the wake command did not run to a zero exit: it did not
// start, timed out, or ended with a non-zero status. Its reason is the detail the run already gave, and its code is
// the external family (exit 4). Nil for a command that started, a run held by the previous one, and an exit of 0.
func wakeupTestFailure(ran wakeupTestRun) error {
	failed := ran.status == "not_started" || ran.status == "timeout" || (ran.status == "exited" && ran.code != 0)
	if !failed {
		return nil
	}
	return &core.AppError{Code: "external", Reason: ran.detail}
}

// runWakeupTest runs the wake command once, through the channel a real wake-up takes.
func runWakeupTest(ctx context.Context, native nativeRead, detach bool, host core.WakeHost) (wakeupTestRun, error) {
	if detach {
		channel := &notifier.DetachedNotifier{Conf: native.conf, Host: host, Tr: native.rt.tr}
		started, held, detail, err := channel.WakeAfterHeld(ctx, core.WakeTestLine, 0)
		status := "not_started"
		switch {
		case held:
			status = "held"
		case started:
			status = "started"
		}
		return wakeupTestRun{status: status, detail: detail}, err
	}
	channel := &notifier.CommandNotifier{Conf: native.conf, Tr: native.rt.tr}
	outcome, err := channel.Try(ctx, core.WakeTestLine)
	status := "not_started"
	switch {
	case outcome.Exited:
		status = "exited"
	case outcome.TimedOut:
		status = "timeout"
	}
	return wakeupTestRun{status: status, exited: outcome.Exited, code: outcome.Code, detail: outcome.Detail}, err
}

// wordList is a list of texts, empty rather than null.
func wordList(items []string) core.Value {
	values := make([]core.Value, len(items))
	for i, item := range items {
		values[i] = core.StringValue(item)
	}
	return core.ListValue(values)
}
