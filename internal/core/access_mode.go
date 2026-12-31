package core

import "strings"

const (
	SettingAccessMode   = "access_mode"
	AccessModeOpen      = "open"
	AccessModeProtected = "protected"
)

// Invalid or absent values fall back to `open` on purpose, hiding the bad value.
func ParseAccessMode(raw string, present bool) string {
	if present && strings.ToLower(strings.TrimSpace(raw)) == AccessModeProtected {
		return AccessModeProtected
	}
	return AccessModeOpen
}

// A nil configuration gives no mode: the default `open` applies.
func EffectiveAccessMode(conf *INIFile, dbRaw string, dbFound bool) string {
	if dbFound {
		if mode := strings.ToLower(strings.TrimSpace(dbRaw)); mode == AccessModeOpen || mode == AccessModeProtected {
			return mode
		}
	}
	if conf != nil {
		return ParseAccessMode(conf.Opt("general", SettingAccessMode), true)
	}
	return AccessModeOpen
}

// Only `protected` to `open` needs the owner's approval; tightening or holding the mode is free.
func AccessModeChangeRequiresApproval(oldEffective, newEffective string) bool {
	return oldEffective == AccessModeProtected && newEffective == AccessModeOpen
}

// Only `protected` gates calls on a client key (#673); `open` changes only key management.
// Free in `protected`: no command, `demo` (trial database), `serve`; `client-key` on the agent socket needs an admin key (#795).
// The owner's terminal is free without a key (local recovery); a key presented there is still checked.
func ClientKeyGateRequired(accessMode, command string, servedBySocket, keyPresented bool) bool {
	if command == "client-key" {
		return servedBySocket || (accessMode == AccessModeProtected && keyPresented)
	}
	if accessMode != AccessModeProtected {
		return false
	}
	switch command {
	case "", "demo", "serve":
		return false
	default:
		return true
	}
}

func OwnerRunsWithoutKey(leaf, role string, servedBySocket bool) bool {
	return role == RoleOwner && strings.HasPrefix(leaf, "client-key ") &&
		!ClientKeyGateRequired(AccessModeProtected, "client-key", servedBySocket, false)
}
