// The wake channels of an install with several client keys (visum#433): the main one, and one for each key that has a
// wake command of its own. A key's command runs whatever `[notification] mode` says of the main channel, with the time
// limit of `[notification] delai_s` when it is waited for.

package notifier

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
)

// ByKey gives each key its channel. Main is nil when the install has none (mode none).
type ByKey struct {
	Main core.WakeupNotifier
	Keys map[int64]core.WakeupNotifier
}

// ForKey implements core.KeyedNotifier.
func (b ByKey) ForKey(keyID int64) (core.WakeupNotifier, bool) {
	if channel, ok := b.Keys[keyID]; ok && channel != nil {
		return channel, true
	}
	return b.Main, false
}

// Wake implements core.WakeupNotifier: a line with no key goes through the main channel.
func (b ByKey) Wake(ctx context.Context, line string) (bool, string, error) {
	if b.Main == nil {
		return false, "", nil
	}
	return b.Main.Wake(ctx, line)
}

// keyConf is the configuration with the wake command of a key in the place of the main one.
type keyConf struct {
	core.Config
	command string
}

// Value implements core.Config.
func (k keyConf) Value(section, key string) (string, bool) {
	if section == "notification" && key == "commande_reveil" {
		return k.command, true
	}
	return k.Config.Value(section, key)
}

// WithKeys adds the keys that have a wake command to the main channel. hostOf is the process host of a key: each has
// its own marker, so that the agent of one key at work never holds the wake-ups of another. Without such a key the
// main channel is answered as it is.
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
			out.Keys[c.KeyID] = &CommandNotifier{Conf: own, Run: run, Tr: tr}
		}
	}
	return out
}
