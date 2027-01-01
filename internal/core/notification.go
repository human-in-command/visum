package core

import (
	"context"
	"strconv"
	"strings"
)

const (
	NotificationDelayDefaultSeconds = 30
	NotificationCapDefault          = 20

	NotifyHeldPrefix = "retenu" //nolint:misspell // stored value shared with Python

	RefusalNoBridge = "without_bridge" //nolint:misspell // catalogue internal code shared with Python
)

type NotificationDecision struct {
	Send   bool
	Reason string // empty when Send is true
}

// A held notification is kept as a wake-up, never dropped.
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

func NotificationTextWithHeld(text string, held int, tr *Translator) string {
	if held <= 0 {
		return text
	}
	return tr.M("msg.notification.held_by_cap", IntParam("n", int64(held))) + "\n" + text
}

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

// Seconds a wake command may run.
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

func NotesChatRef(raw string, tr *Translator) (string, error) {
	for _, entry := range strings.Split(raw, ",") {
		if ref := pythonStrip(entry); ref != "" {
			return ref, nil
		}
	}
	return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.chats_notes_vide")}
}

func RequireBridgeMode(mode, feature string, tr *Translator) error {
	if mode == "bridge" {
		return nil
	}
	return NewRefusals(Refusal{Code: RefusalNoBridge, Rule: "[notification] mode",
		Reason: tr.T("refus.notification.hors_pont", StringParam("quoi", feature), StringParam("mode", mode))})
}

func WakeLine(text string, tr *Translator) (string, string) {
	line := pythonStrip(text)
	if line == "" {
		return "", tr.T("msg.notification.empty_wake_line")
	}
	return line, ""
}

// The only outbound write made on its own. It goes through the pre-flight, audit and send path.
// A failure never loses the wake-up it announces.
type NotesSender interface {
	SendNotes(ctx context.Context, text, nature string) (NotesResult, error)
}

type NotesResult struct {
	OK        bool
	Reason    string // why nothing left, or the uncertainty; empty on success
	SendID    int64  // the send row, 0 when none was kept
	MessageID string // the provider reference, when known
}
