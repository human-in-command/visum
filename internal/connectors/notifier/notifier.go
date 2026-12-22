// Which channel wakes the agent (ported from `notifieur` of `assistant/notification.py`): the mode of the configuration
// is read once, and the bridge and the self-notes chat are put behind the same port as the wake command.

package notifier

import (
	"context"
	"fmt"

	"github.com/human-in-command/visum/internal/connectors/bridge"
	"github.com/human-in-command/visum/internal/core"
)

// Options are the injected parts of a notifier. A nil part keeps the real one, except Notes, which has no real
// default: the self-notes mode without a sender is refused by name.
type Options struct {
	Translator *core.Translator
	BridgeRun  bridge.Runner
	CommandRun CommandRunner
	Notes      core.NotesSender
	// Host starts and watches the detached wake command (`[notification] detach = 1`).
	Host core.WakeHost
}

// New is the wake-up notifier of a configuration (`notifieur`). An unknown mode is a configuration error, never
// guessed. The mode `none` has no notifier: a nil one signals nothing, so the wake-ups stay open for on-demand reading
// (SignalWakeups skips a nil notifier and records no failed signal).
func New(conf *core.INIFile, opts Options) (core.WakeupNotifier, error) {
	tr := opts.Translator
	mode, err := core.ConfiguredNotificationMode(conf, tr)
	if err != nil {
		return nil, fmt.Errorf("notification mode: %w", err)
	}
	switch mode {
	case core.NotificationModeNone:
		return nil, nil
	case "bridge":
		return BridgeNotifier{Bridge: bridge.New(conf, opts.BridgeRun)}, nil
	case "command":
		value, _ := conf.Value("notification", core.SettingWakeDetach)
		detach, err := core.WakeDetach(value, tr)
		if err != nil {
			return nil, fmt.Errorf("notification detach: %w", err)
		}
		if detach {
			return &DetachedNotifier{Conf: conf, Host: opts.Host, Tr: tr}, nil
		}
		return &CommandNotifier{Conf: conf, Run: opts.CommandRun, Tr: tr}, nil
	}
	if opts.Notes == nil {
		return nil, &core.AppError{Code: "config_invalid", Reason: "self-notes notification has no sender"}
	}
	return NotesNotifier{Sender: opts.Notes, Tr: tr}, nil
}

// BridgeNotifier wakes through the control bridge (action `wake`).
type BridgeNotifier struct{ Bridge *bridge.Bridge }

// Wake implements core.WakeupNotifier. The bridge refuses an empty or overlong line before any call.
func (b BridgeNotifier) Wake(ctx context.Context, line string) (bool, string, error) {
	ok, detail := b.Bridge.Wake(ctx, line)
	return ok, detail, nil
}

// NotesNotifier wakes through a marked line in the owner's self-notes chat.
type NotesNotifier struct {
	Sender core.NotesSender
	Tr     *core.Translator
}

// Wake implements core.WakeupNotifier.
func (n NotesNotifier) Wake(ctx context.Context, line string) (bool, string, error) {
	res, err := n.Sender.SendNotes(ctx, line, n.Tr.T("msg.notification.nature_wakeup"))
	if err != nil {
		return false, "", fmt.Errorf("notes notification: %w", err)
	}
	if res.OK {
		return true, n.Tr.T("msg.notification.sent_ref", core.IntParam("envoi", res.SendID)), nil
	}
	return false, res.Reason, nil
}
