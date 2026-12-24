// A configuration without Microsoft 365 must never aim its wake-ups at a Teams chat that cannot exist.

package core

import "strings"

// No channel wakes the agent; wake-ups are kept and listed as open, never as failed signals.
const NotificationModeNone = "none"

const NotesChatDefault = "48:notes"

// An inactive account counts. An unreadable account section answers true, so the install keeps its mode
// rather than silently losing its wake-ups.
func Microsoft365Configured(f *INIFile) bool {
	spaces, err := ReadSpaces(f)
	if err != nil {
		return true
	}
	for _, account := range spaces.Accounts {
		if account.Provider == "m365" {
			return true
		}
	}
	return false
}

// An empty value follows the accounts: notes with a Microsoft 365 account, none without.
func ResolveNotificationMode(raw string, microsoft365 bool, tr *Translator) (string, error) {
	if raw == "" {
		if microsoft365 {
			return "notes", nil
		}
		return NotificationModeNone, nil
	}
	mode := strings.ToLower(pythonStrip(raw))
	if mode == "commande" { //nolint:misspell // the removed French spelling of the setting
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.mode_retire",
			StringParam("mode", mode), StringParam("nouveau", "command"))}
	}
	if !containsString(NotificationModes, mode) {
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.mode_inconnu",
			StringParam("mode", mode), StringParam("modes", strings.Join(NotificationModes, " | ")))}
	}
	if mode == "notes" && !microsoft365 {
		return "", &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notification.mode_sans_microsoft365")}
	}
	return mode, nil
}

// Every reader of the mode goes through here, never through the raw setting.
func ConfiguredNotificationMode(f *INIFile, tr *Translator) (string, error) {
	raw, _ := f.Value("notification", "mode")
	return ResolveNotificationMode(raw, Microsoft365Configured(f), tr)
}

// A declared chats_notes, even an empty one, is never replaced by the default.
func ApplyAccountDefaults(f *INIFile) {
	if _, declared := f.Value(CollectSection, "chats_notes"); declared || !Microsoft365Configured(f) {
		return
	}
	_ = f.Set(CollectSection, "chats_notes", NotesChatDefault)
}

// A configuration error for the wake-ups only: the collection warns and carries on, never refuses.
func NotesModeWithoutMicrosoft365(f *INIFile) bool {
	raw, _ := f.Value("notification", "mode")
	return strings.ToLower(pythonStrip(raw)) == "notes" && !Microsoft365Configured(f)
}

// "" when the line may go on; the reason is known before any send, never after one.
func NotesLineBlocked(mode string, modeErr error, chatsNotes string, tr *Translator) string {
	if modeErr != nil {
		return modeErr.Error()
	}
	if mode == NotificationModeNone {
		return tr.T("msg.notification.no_channel")
	}
	if _, err := NotesChatRef(chatsNotes, tr); err != nil {
		return err.Error()
	}
	return ""
}
