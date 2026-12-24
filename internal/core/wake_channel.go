// Only the console writes a key's wake command: it is a program the collection runs (visum#433).

package core

import "strings"

const CodeConsoleOnly = "console_only"

type KeyWakeCommand struct {
	KeyID   int64
	Command string
	Detach  bool
}

// The main channel is nil when none is configured.
type KeyedNotifier interface {
	WakeupNotifier
	ForKey(keyID int64) (channel WakeupNotifier, own bool)
}

func ChannelOf(notifier WakeupNotifier, keyID int64) (channel WakeupNotifier, own bool) {
	if keyed, ok := notifier.(KeyedNotifier); ok {
		return keyed.ForKey(keyID)
	}
	return notifier, false
}

// Its label says which agent a card is about; empty without a label.
func KeyCardPrefix(label string) string {
	if label = strings.TrimSpace(label); label == "" {
		return ""
	}
	return "[" + label + "] "
}

// Refuses a call through the socket or with a client key, whatever the key. Nil for the owner's terminal.
func ConsoleOnly(presentedKey string, served bool, tr *Translator) error {
	if presentedKey == "" && !served {
		return nil
	}
	return &AppError{Code: CodeConsoleOnly, Reason: tr.T("msg.client_key.console_only")}
}
