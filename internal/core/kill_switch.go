package core

// KillSwitchSetting is the name of the setting that holds the automatic-send kill switch.
const KillSwitchSetting = "auto_suspendu" //nolint:misspell // setting name shared with Python

// KillSwitchOn reads the stored value of the kill switch: only the exact text "1" suspends the automatic sends.
// An absent setting reads as "" and so as off.
func KillSwitchOn(value string) bool {
	return value == "1"
}
