// The optional `access_mode` setting (#672), pure: the two modes (`open`, the default, and
// `protected`, where a call must present a client key), which value wins — a value set with
// `setting set` over `[general] access_mode` in `assistant.ini`, which over the default — and the
// approval rule: only relaxing `protected` back to `open` widens the access, everything else is
// free. The enforcement itself is #673.

package core

import "strings"

// Names of the access-mode setting and of its two values.
const (
	SettingAccessMode   = "access_mode"
	AccessModeOpen      = "open"
	AccessModeProtected = "protected"
)

// ParseAccessMode reads one access-mode value as written: trimmed, lower-case; `protected` reads as
// `protected`, everything else (absent, blank, `open`, invalid) reads as `open`.
func ParseAccessMode(raw string, present bool) string {
	if present && strings.ToLower(strings.TrimSpace(raw)) == AccessModeProtected {
		return AccessModeProtected
	}
	return AccessModeOpen
}

// EffectiveAccessMode answers the access mode in use: the set value wins when it holds a valid mode,
// else `[general] access_mode` of the configuration, else `open`. A nil configuration says nothing.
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

// AccessModeChangeRequiresApproval reports whether changing the effective access mode requires the
// owner's approval: only relaxing `protected` to `open` does — enabling `protected`, or keeping the
// mode unchanged, tightens or holds the guard and is free.
func AccessModeChangeRequiresApproval(oldEffective, newEffective string) bool {
	return oldEffective == AccessModeProtected && newEffective == AccessModeOpen
}

// ClientKeyGateRequired reports whether a call must present a client key (#673): only `protected`
// mode gates anything, so `open` (the default) changes nothing but the management of the keys. In
// `protected` mode the calls that never reach the owner's data stay free (no command, `demo` on its
// own trial database, and `serve`, which reads no user data before answering). `client-key` through
// the agent socket asks for a key in both modes (#795): only an `admin` key manages the keys there. On
// the owner's terminal it is free without a key — the local recovery path —, and in `protected` mode a
// key presented there is checked like anywhere else. Every other command, reads included, is gated.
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
