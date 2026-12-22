// Pure tests of the client-key roles (#795): each role against each class, and the rules of the admin keys.

package core

import (
	"errors"
	"testing"
)

func TestRoleAllowsEachClass(t *testing.T) {
	classes := []CommandClass{ClassRead, ClassDraft, ClassSend, ClassGovernance, ClassKeyAdmin, ClassConsole}
	for _, c := range []struct {
		role string
		want []bool // one per class, in the order above
	}{
		{RoleReader, []bool{true, false, false, false, false, false}},
		{RoleDrafter, []bool{true, true, false, false, false, false}},
		{RoleSender, []bool{true, true, true, false, false, false}},
		{RoleOwner, []bool{true, true, true, true, false, false}},
		{RoleAdmin, []bool{true, true, true, true, true, false}},
		{"", []bool{false, false, false, false, false, false}},
		{"root", []bool{false, false, false, false, false, false}},
		{"Owner", []bool{false, false, false, false, false, false}},
	} {
		for i, class := range classes {
			if got := RoleAllows(c.role, class); got != c.want[i] {
				t.Errorf("RoleAllows(%q, %v) = %v, want %v", c.role, class, got, c.want[i])
			}
		}
		if RoleAllows(c.role, ClassUnset) {
			t.Errorf("%q: a leaf without a class must be refused", c.role)
		}
	}
}

func TestRoleNeededIsTheLowestThatAllows(t *testing.T) {
	for class, want := range map[CommandClass]string{
		ClassRead: RoleReader, ClassDraft: RoleDrafter, ClassSend: RoleSender, ClassGovernance: RoleOwner,
		ClassKeyAdmin: RoleAdmin, ClassConsole: "", ClassUnset: "",
	} {
		if got := RoleNeeded(class); got != want {
			t.Errorf("RoleNeeded(%v) = %q, want %q", class, got, want)
		}
	}
}

func TestIsClientRole(t *testing.T) {
	for _, role := range ClientRoles {
		if !IsClientRole(role) {
			t.Errorf("%q is a role", role)
		}
	}
	for _, role := range []string{"", "console", "superadmin", "ADMIN", " admin"} {
		if IsClientRole(role) {
			t.Errorf("%q is no role", role)
		}
	}
}

func TestAnAdminKeyTakesNoReach(t *testing.T) {
	if err := CheckRoleReach(RoleAdmin, true); !errors.Is(err, ErrAdminKeyReach) {
		t.Errorf("admin with a reach: %v", err)
	}
	if err := CheckRoleReach(RoleAdmin, false); err != nil {
		t.Errorf("admin without a reach: %v", err)
	}
	for _, role := range []string{RoleReader, RoleDrafter, RoleSender, RoleOwner} {
		if err := CheckRoleReach(role, true); err != nil {
			t.Errorf("%s with a reach: %v", role, err)
		}
	}
}

func TestTheLastAdminKeyIsKeptThroughTheSocket(t *testing.T) {
	for _, c := range []struct {
		name          string
		served        bool
		current, next string // next "" is a revocation
		otherAdmins   int
		refused       bool
	}{
		{"demoting the last admin", true, RoleAdmin, RoleOwner, 0, true},
		{"revoking the last admin", true, RoleAdmin, "", 0, true},
		{"the last admin kept admin", true, RoleAdmin, RoleAdmin, 0, false},
		{"another admin stays", true, RoleAdmin, RoleReader, 1, false},
		{"revoking one admin of two", true, RoleAdmin, "", 1, false},
		{"revoking another key", true, RoleOwner, "", 0, false},
		{"promoting a key", true, RoleReader, RoleAdmin, 0, false},
		{"the console demotes the last admin", false, RoleAdmin, RoleOwner, 0, false},
		{"the console revokes the last admin", false, RoleAdmin, "", 0, false},
	} {
		err := CheckLastAdmin(c.served, c.current, c.next, c.otherAdmins)
		if c.refused != errors.Is(err, ErrLastAdminKey) || (!c.refused && err != nil) {
			t.Errorf("%s: %v, refused want %v", c.name, err, c.refused)
		}
	}
}
