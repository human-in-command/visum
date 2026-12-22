// The automatic-send kill switch, read in one place (#788): the setting name and how its stored value reads, so
// every reader agrees on what suspends the automatic sends. Pure.

package core

// KillSwitchSetting is the name of the setting that holds the automatic-send kill switch.
const KillSwitchSetting = "auto_suspendu" //nolint:misspell // setting name shared with Python

// KillSwitchOn reads the stored value of the kill switch: only the exact text "1" suspends the automatic sends.
// An absent setting reads as "" and so as off.
func KillSwitchOn(value string) bool {
	return value == "1"
}
