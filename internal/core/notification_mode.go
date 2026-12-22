// Which wake-up channel a configuration means (`[notification] mode`) once the configured accounts are known: an
// absent mode follows the accounts (the self-notes chat when a Microsoft 365 account is configured, as every install
// has always done; no channel otherwise, `none`), and the notes chat default `48:notes` exists only with such an
// account. It exists because a configuration without Microsoft 365 must not aim its wake-ups at a Teams chat that
// cannot exist. Pure: the caller hands the configuration; nothing here reads a file, a database or a clock.

package core

import "strings"

// NotificationModeNone is `[notification] mode = none`: no channel wakes the agent. The wake-ups are kept and listed
// by `welcome` as open, to be read on demand, never as signals that failed.
const NotificationModeNone = "none"

// NotesChatDefault is the Microsoft Teams self-notes chat, the default of `[collecte] chats_notes` where a Microsoft
// 365 account is configured.
const NotesChatDefault = "48:notes"

// Microsoft365Configured reports whether a Microsoft 365 account is configured: a declared account of that provider,
// or the one the loader synthesizes from the connector settings when no account is declared (the rule of ReadSpaces).
// An inactive account counts, as it always did. An unreadable account section answers true: the install keeps the
// mode it had rather than silently losing its wake-ups.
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

// ResolveNotificationMode is `[notification] mode` given whether a Microsoft 365 account is configured. An absent
// value (an empty setting) follows the accounts: notes with a Microsoft 365 account, none without. The removed
// spelling `commande` and an unknown value are configuration errors. An explicit `notes` needs a Microsoft 365
// account, since the self-notes chat lives there: without one its fix is to name a wake command or `none`.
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

// ConfiguredNotificationMode is the wake-up channel of a configuration: `[notification] mode` resolved against its
// accounts (ResolveNotificationMode). Every reader of the mode goes through here, never through the raw setting.
func ConfiguredNotificationMode(f *INIFile, tr *Translator) (string, error) {
	raw, _ := f.Value("notification", "mode")
	return ResolveNotificationMode(raw, Microsoft365Configured(f), tr)
}

// ApplyAccountDefaults lays the default of the collection notes chat over a loaded configuration: `48:notes` when a
// Microsoft 365 account is configured and `chats_notes` is absent. It runs after the file is laid over the defaults,
// so an account declared in the file decides, and a declared `chats_notes` (even empty) is never replaced.
func ApplyAccountDefaults(f *INIFile) {
	if _, declared := f.Value(CollectSection, "chats_notes"); declared || !Microsoft365Configured(f) {
		return
	}
	_ = f.Set(CollectSection, "chats_notes", NotesChatDefault)
}
