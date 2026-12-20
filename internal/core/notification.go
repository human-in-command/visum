// Pure rules of the owner notification (ported from `assistant/notification.py`): the hourly cap, the decision
// to emit, the summary line of held notifications, the settings that drive the channels, and the port of the
// self-notes channel. No database, no clock, no I/O: a caller injects the facts it measured.

package core

import (
	"context"
	"strconv"
	"strings"
)

// Notification defaults shared with Python.
const (
	NotificationDelayDefaultSeconds = 30 // `[notification] delai_s`
	NotificationCapDefault          = 20 // `[notification] plafond_heure`

	// NotifyHeldPrefix opens `reveil.notify_detail` when the hourly cap held the notification back.
	NotifyHeldPrefix = "retenu" //nolint:misspell // stored value shared with Python

	// RefusalNoBridge is the refusal code of a feature that needs the control bridge.
	RefusalNoBridge = "sans_pont" //nolint:misspell // catalogue internal code shared with Python
)

// NotificationDecision says whether a notification goes out and, when it does not, why.
type NotificationDecision struct {
	Send   bool
	Reason string // empty when Send is true
}

// DecideNotification decides whether to emit a notification (`decider`): the kill switch holds everything,
// then the hourly cap holds what exceeds it. A held notification is kept as a wake-up, never dropped.
func DecideNotification(suspended bool, sentLastHour, hourlyCap int, tr *Translator) NotificationDecision {
	if suspended {
		return NotificationDecision{Reason: tr.M("msg.notification.suspended")}
	}
	if sentLastHour >= hourlyCap {
		return NotificationDecision{Reason: tr.T("msg.notification.hourly_cap",
			StringParam("prefixe", NotifyHeldPrefix), IntParam("plafond", int64(hourlyCap)))}
	}
	return NotificationDecision{Send: true}
}

// NotificationTextWithHeld puts a summary line before text when earlier notifications are held by the cap
// (`texte_avec_retenues`).
func NotificationTextWithHeld(text string, held int, tr *Translator) string {
	if held <= 0 {
		return text
	}
	return tr.M("msg.notification.held_by_cap", IntParam("n", int64(held))) + "\n" + text
}

// NotificationHourlyCap is `[notification] plafond_heure`: at least one; a value that is not an integer is a
// configuration error.
func NotificationHourlyCap(raw string, present bool, tr *Translator) (int, error) {
	if !present {
		return NotificationCapDefault, nil
	}
	n, err := strconv.Atoi(pythonStrip(raw))
	if err != nil {
		return 0, &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.plafond_invalide")}
	}
	return max(1, n), nil
}

// NotificationCommandDelay is `[notification] delai_s`, the seconds a wake command may run: at least one; a
// value that is not an integer is a configuration error.
func NotificationCommandDelay(raw string, present bool, tr *Translator) (int, error) {
	if !present {
		return NotificationDelayDefaultSeconds, nil
	}
	n, err := strconv.Atoi(pythonStrip(raw))
	if err != nil {
		return 0, &AppError{Code: codeConfigInvalid, Reason: tr.T("msg.notification.delay_not_int")}
	}
	return max(1, n), nil
}

// NotesChatRef is the self-notes chat of the owner: the first entry of the collection section setting chats_notes
// (`ref_notes`). An empty list is a configuration error.
func NotesChatRef(raw string, tr *Translator) (string, error) {
	for _, entry := range strings.Split(raw, ",") {
		if ref := pythonStrip(entry); ref != "" {
			return ref, nil
		}
	}
	return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.chats_notes_vide")}
}

// RequireBridgeMode refuses a feature that needs the control bridge when the mode is another one
// (`exiger_pont`). The mode is read through NotificationMode first, so an unknown mode never reaches here.
func RequireBridgeMode(mode, feature string, tr *Translator) error {
	if mode == "bridge" {
		return nil
	}
	return NewRefusals(Refusal{Code: RefusalNoBridge, Rule: "[notification] mode",
		Reason: tr.T("refus.notification.hors_pont", StringParam("quoi", feature), StringParam("mode", mode))})
}

// WakeLine is the wake text a channel delivers: the trimmed line, or a refusal when it is empty
// (`Commande.wake`). The bridge applies its own length limit.
func WakeLine(text string, tr *Translator) (string, string) {
	line := pythonStrip(text)
	if line == "" {
		return "", tr.T("msg.notification.empty_wake_line")
	}
	return line, ""
}

// NotesSender is the port of the self-notes channel, the only outbound write the code performs on its own. An
// adapter writes the marked text in the owner's self-notes chat through the pre-flight, audit and send path, and
// answers a fact: whether it left, and why not. A failure never loses the wake-up it announces.
type NotesSender interface {
	SendNotes(ctx context.Context, text, nature string) (NotesResult, error)
}

// NotesResult is what a NotesSender answers.
type NotesResult struct {
	OK        bool
	Reason    string // why nothing left, or the uncertainty; empty on success
	SendID    int64  // the send row, 0 when none was kept
	MessageID string // the provider reference, when known
}
