// The delivery of the wake-ups of a client key (visum#433), pure: a key may have a wake command of its own, which only
// the console writes since it is a program the collection runs; without one, its wake-ups go through the main channel,
// whose lines then say whose they are.

package core

import "strings"

// CodeConsoleOnly refuses a call only the owner's terminal may make.
const CodeConsoleOnly = "console_only"

// KeyWakeCommand is the wake command of a key: the program, and whether it is started without waiting for its end.
type KeyWakeCommand struct {
	KeyID   int64
	Command string
	Detach  bool
}

// KeyedNotifier is a wake channel that tells the keys with a channel of their own apart. ForKey answers that channel
// and true, or the main one and false; the main one is nil when no channel is configured.
type KeyedNotifier interface {
	WakeupNotifier
	ForKey(keyID int64) (channel WakeupNotifier, own bool)
}

// ChannelOf is the channel of a wake-up: its key's own when it has one, the main one otherwise.
func ChannelOf(notifier WakeupNotifier, keyID int64) (channel WakeupNotifier, own bool) {
	if keyed, ok := notifier.(KeyedNotifier); ok {
		return keyed.ForKey(keyID)
	}
	return notifier, false
}

// KeyCardPrefix opens a line or a card that reaches the owner's thread on behalf of a key: its label, so that the
// owner knows which agent it is about. Empty without a label.
func KeyCardPrefix(label string) string {
	if label = strings.TrimSpace(label); label == "" {
		return ""
	}
	return "[" + label + "] "
}

// ConsoleOnly refuses a call that is not the console's: one that came through the Visum socket, or that presents a
// client key, whatever the key. Nil for the owner's terminal.
func ConsoleOnly(presentedKey string, served bool, tr *Translator) error {
	if presentedKey == "" && !served {
		return nil
	}
	return &AppError{Code: CodeConsoleOnly, Reason: tr.T("msg.client_key.console_only")}
}
