// A role that is empty or unknown, and a leaf with no class, are refused.

package core

import (
	"errors"
	"slices"
)

type CommandClass int

// The order is the ladder of the roles: reordering them changes what each role reaches.
const (
	ClassUnset CommandClass = iota // a leaf nobody classified: refused to every key
	ClassRead
	ClassDraft // writes local memory, proposes, collects: nothing leaves towards others
	ClassSend
	ClassGovernance
	ClassKeyAdmin
	ClassConsole // runs outside the gate, on the machine: no role grants it
)

const (
	RoleReader  = "reader"
	RoleDrafter = "drafter"
	RoleSender  = "sender"
	RoleOwner   = "owner"
	RoleAdmin   = "admin"
)

var ClientRoles = []string{RoleReader, RoleDrafter, RoleSender, RoleOwner, RoleAdmin}

var roleCeiling = map[string]CommandClass{
	RoleReader: ClassRead, RoleDrafter: ClassDraft, RoleSender: ClassSend, RoleOwner: ClassGovernance,
	RoleAdmin: ClassKeyAdmin,
}

const (
	CodeRoleRefused  = "role_refused"
	CodeAdminReach   = "admin_key_reach"
	CodeLastAdminKey = "last_admin_key"
)

var (
	ErrAdminKeyReach = errors.New("an admin key takes no reach")
	ErrLastAdminKey  = errors.New("the last admin key is kept through the socket")
)

func IsClientRole(role string) bool { return slices.Contains(ClientRoles, role) }

func RoleAllows(role string, class CommandClass) bool {
	return class > ClassUnset && class <= roleCeiling[role]
}

// "" when no role may.
func RoleNeeded(class CommandClass) string {
	for _, role := range ClientRoles {
		if RoleAllows(role, class) {
			return role
		}
	}
	return ""
}

// Refused: an admin key with a reach could grant another key more than it reads itself.
func CheckRoleReach(role string, hasReach bool) error {
	if role == RoleAdmin && hasReach {
		return ErrAdminKeyReach
	}
	return nil
}

// Refuses, through the socket, to demote or revoke the last active admin key: next "" is a revocation.
// The console is not held back.
func CheckLastAdmin(served bool, current, next string, otherAdmins int) error {
	if served && current == RoleAdmin && next != RoleAdmin && otherAdmins == 0 {
		return ErrLastAdminKey
	}
	return nil
}
