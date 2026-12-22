// The detached form of the `command` channel (`[notification] detach = 1`, issue #840): the wake command is
// started and left to work, one run at a time, so a headless agent CLI needs no script of its own to outlive the
// collection pass. The decision is the core's; the process is the platform's, behind core.WakeHost.

package notifier

import (
	"context"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// errNoWakeHost is a detached notifier built without its platform side.
var errNoWakeHost = errors.New("detached wake command has no process host")

// DetachedNotifier starts `[notification] commande_reveil` and does not wait for it.
type DetachedNotifier struct {
	Conf core.Config
	Host core.WakeHost
	Tr   *core.Translator
}

// Wake implements core.WakeupNotifier. A held wake-up answers false: nothing was delivered.
func (d *DetachedNotifier) Wake(ctx context.Context, text string) (bool, string, error) {
	ok, _, detail, err := d.WakeAfterHeld(ctx, text, 0)
	return ok, detail, err
}

// WakeAfterHeld implements core.HoldingNotifier.
func (d *DetachedNotifier) WakeAfterHeld(_ context.Context, text string, held int) (bool, bool, string, error) {
	line, refused := core.WakeLine(text, d.Tr)
	if refused != "" {
		return false, false, refused, nil
	}
	if _, err := WakeArgv(d.Conf, line, d.Tr); err != nil {
		return false, false, "", err
	}
	if d.Host == nil {
		return false, false, "", errNoWakeHost
	}
	var started, holding bool
	var detail string
	err := d.Host.Exclusive(func() error {
		raw, err := d.Host.ReadRun()
		if err != nil {
			return fmt.Errorf("read wake run: %w", err)
		}
		run, known := core.DecodeWakeRun(raw)
		decision := core.DecideWakeLaunch(known && d.Host.Alive(run), held)
		if !decision.Start {
			holding = true
			detail = core.WakeHeldPrefix + ": " + d.Tr.T("msg.notification.wake_held",
				core.IntParam("pid", int64(run.PID)), core.StringParam("since", run.StartedAt))
			return nil
		}
		started, detail, err = d.start(core.WakeLaunchLine(line, decision.Held, d.Tr))
		return err
	})
	if err != nil {
		return false, false, "", fmt.Errorf("detached wake command: %w", err)
	}
	return started, holding, detail, nil
}

// start starts the command for line and records the run. A command that does not start is a fact, never "started".
func (d *DetachedNotifier) start(line string) (bool, string, error) {
	argv, err := WakeArgv(d.Conf, line, d.Tr)
	if err != nil {
		return false, "", err
	}
	run, err := d.Host.Start(argv)
	if err != nil {
		//nolint:nilerr // a command that does not start is told in the detail, not raised
		return false, d.Tr.T("msg.notification.wake_command_not_started",
			core.StringParam("erreur", err.Error()+" ("+d.Host.LogPath()+")")), nil
	}
	raw, err := core.EncodeWakeRun(run)
	if err != nil {
		return false, "", err
	}
	if err := d.Host.WriteRun(raw); err != nil {
		return false, "", fmt.Errorf("write wake run: %w", err)
	}
	return true, d.Tr.T("msg.notification.wake_started", core.StringParam("since", run.StartedAt),
		core.IntParam("pid", int64(run.PID)), core.StringParam("log", d.Host.LogPath())), nil
}
