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
	Host       core.WakeHost
}

// An unknown mode is a configuration error, never guessed. The mode none gives a nil notifier: wake-ups stay open for on-demand reading.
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

type BridgeNotifier struct{ Bridge *bridge.Bridge }

func (b BridgeNotifier) Wake(ctx context.Context, line string) (bool, string, error) {
	ok, detail := b.Bridge.Wake(ctx, line)
	return ok, detail, nil
}

type NotesNotifier struct {
	Sender core.NotesSender
	Tr     *core.Translator
}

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
