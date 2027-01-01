// A key's own wake command ignores the main channel's mode (visum#433).

package notifier

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

type ByKey struct {
	// Main is nil when the install has none (mode none).
	Main core.WakeupNotifier
	Keys map[int64]core.WakeupNotifier
}

func (b ByKey) ForKey(keyID int64) (core.WakeupNotifier, bool) {
	if channel, ok := b.Keys[keyID]; ok && channel != nil {
		return channel, true
	}
	return b.Main, false
}

func (b ByKey) Wake(ctx context.Context, line string) (bool, string, error) {
	if b.Main == nil {
		return false, "", nil
	}
	return b.Main.Wake(ctx, line)
}

type keyConf struct {
	core.Config
	command string
}

func (k keyConf) Value(section, key string) (string, bool) {
	if section == "notification" && key == core.KeyWakeupCommand {
		return k.command, true
	}
	return k.Config.Value(section, key)
}

// Each key has its own marker: an agent of one key never holds another's wake-ups.
func WithKeys(main core.WakeupNotifier, conf core.Config, commands []core.KeyWakeCommand, run CommandRunner,
	hostOf func(keyID int64) core.WakeHost, tr *core.Translator) core.WakeupNotifier {
	if len(commands) == 0 {
		return main
	}
	out := ByKey{Main: main, Keys: map[int64]core.WakeupNotifier{}}
	for _, c := range commands {
		own := keyConf{Config: conf, command: c.Command}
		if c.Detach {
			out.Keys[c.KeyID] = &DetachedNotifier{Conf: own, Host: hostOf(c.KeyID), Tr: tr}
		} else {
			out.Keys[c.KeyID] = &CommandNotifier{Conf: own, Run: run, Tr: tr, StripClientEnv: true}
		}
	}
	return out
}
