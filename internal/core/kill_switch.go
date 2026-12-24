// The automatic-send kill switch, read in one place (#788), so every reader agrees on what suspends sends.

package core

const KillSwitchSetting = "auto_suspendu" //nolint:misspell // setting name shared with Python

// Only the exact text "1" suspends the automatic sends; an absent setting reads as "" and so as off.
func KillSwitchOn(value string) bool {
	return value == "1"
}
