// The role of a client key (#795): the class of command each role reaches, and the rules of the `admin` keys. Pure.
// A leaf of the command table declares its class; the gate compares it with the role of the calling key. A role that
// is empty or unknown, and a leaf without a class, are refused.

package core

import (
	"errors"
	"slices"
)

// CommandClass is what a command leaf does, seen from the roles.
type CommandClass int

// The closed list of classes. The order is the ladder of the roles: a role reaches every class up to its own.
const (
	ClassUnset      CommandClass = iota // a leaf nobody classified: refused to every key
	ClassRead                           // reads
	ClassDraft                          // writes local memory, proposes, collects: nothing leaves towards others
	ClassSend                           // writes outside, or prepares a send
	ClassGovernance                     // changes who is who, or what the agent may do
	ClassKeyAdmin                       // manages the client keys
	ClassConsole                        // runs outside the gate, on the machine: no role grants it
)

// The roles of a client key, the lowest first.
const (
	RoleReader  = "reader"
	RoleDrafter = "drafter"
	RoleSender  = "sender"
	RoleOwner   = "owner"
	RoleAdmin   = "admin"
)

// ClientRoles is the closed list of roles, the lowest first.
var ClientRoles = []string{RoleReader, RoleDrafter, RoleSender, RoleOwner, RoleAdmin}

// The highest class of each role.
var roleCeiling = map[string]CommandClass{
	RoleReader: ClassRead, RoleDrafter: ClassDraft, RoleSender: ClassSend, RoleOwner: ClassGovernance,
	RoleAdmin: ClassKeyAdmin,
}

// The codes of the refusals of the roles.
const (
	CodeRoleRefused  = "role_refused"
	CodeAdminReach   = "admin_key_reach"
	CodeLastAdminKey = "last_admin_key"
)

// The rules of the `admin` keys.
var (
	ErrAdminKeyReach = errors.New("an admin key takes no reach")
	ErrLastAdminKey  = errors.New("the last admin key is kept through the socket")
)

// IsClientRole says role is one of the closed list, as written.
func IsClientRole(role string) bool { return slices.Contains(ClientRoles, role) }

// RoleAllows says a key of this role may call a leaf of this class.
func RoleAllows(role string, class CommandClass) bool {
	return class > ClassUnset && class <= roleCeiling[role]
}

// RoleNeeded is the lowest role that may call a leaf of this class, "" when no role may.
func RoleNeeded(class CommandClass) string {
	for _, role := range ClientRoles {
		if RoleAllows(role, class) {
			return role
		}
	}
	return ""
}

// CheckRoleReach refuses an `admin` key with a reach: it could give another key more than it reads itself.
func CheckRoleReach(role string, hasReach bool) error {
	if role == RoleAdmin && hasReach {
		return ErrAdminKeyReach
	}
	return nil
}

// CheckLastAdmin refuses, through the socket, to demote or revoke the last active `admin` key: current is the role the
// key holds, next the one it would hold ("" for a revocation), otherAdmins the other active `admin` keys. The console
// is not held back.
func CheckLastAdmin(served bool, current, next string, otherAdmins int) error {
	if served && current == RoleAdmin && next != RoleAdmin && otherAdmins == 0 {
		return ErrLastAdminKey
	}
	return nil
}
