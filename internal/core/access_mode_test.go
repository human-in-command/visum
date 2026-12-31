package core

import (
	"strings"
	"testing"
)

func TestValidateClientKeyLabel(t *testing.T) {
	long := strings.Repeat("a", 81)
	for _, c := range []struct {
		name, in, want string
		wantErr        bool
	}{
		{"valid", " laptop ", "laptop", false},
		{"simple", "laptop", "laptop", false},
		{"eighty runes", strings.Repeat("a", 80), strings.Repeat("a", 80), false},
		{"empty", "", "", true},
		{"whitespace only", "   ", "", true},
		{"too long", long, "", true},
		{"control character", "lap\ntop", "", true},
		{"tab", "lap\ttop", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ValidateClientKeyLabel(c.in)
			if c.wantErr {
				if err == nil || got != "" {
					t.Errorf("validate(%q) = %q, %v; want a refusal", c.in, got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Errorf("validate(%q) = %q, %v; want %q", c.in, got, err, c.want)
			}
		})
	}
}

func TestParseAccessMode(t *testing.T) {
	for _, c := range []struct {
		raw     string
		present bool
		want    string
	}{
		{"protected", true, AccessModeProtected},
		{"  PROTECTED ", true, AccessModeProtected},
		{"open", true, AccessModeOpen},
		{"guarded", true, AccessModeOpen},
		{"", true, AccessModeOpen},
		{"anything", false, AccessModeOpen},
	} {
		if got := ParseAccessMode(c.raw, c.present); got != c.want {
			t.Errorf("ParseAccessMode(%q, %v) = %q, want %q", c.raw, c.present, got, c.want)
		}
	}
}

func TestEffectiveAccessModeDBOverINIOverDefault(t *testing.T) {
	withINI := DefaultINI(SystemLinux)
	_ = withINI.Set("general", SettingAccessMode, "protected")
	cases := []struct {
		name    string
		conf    *INIFile
		dbRaw   string
		dbFound bool
		want    string
	}{
		{"nothing says anything", DefaultINI(SystemLinux), "", false, AccessModeOpen},
		{"the file alone", withINI, "", false, AccessModeProtected},
		{"the set value wins", withINI, "open", true, AccessModeOpen},
		{"the set value alone", DefaultINI(SystemLinux), "protected", true, AccessModeProtected},
		{"an invalid set value falls to the file", withINI, "bogus", true, AccessModeProtected},
		{"a blank set value falls to the file", withINI, " ", true, AccessModeProtected},
		{"no configuration", nil, "", false, AccessModeOpen},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := EffectiveAccessMode(c.conf, c.dbRaw, c.dbFound); got != c.want {
				t.Errorf("EffectiveAccessMode = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAccessModeChangeRequiresApproval(t *testing.T) {
	for _, c := range []struct {
		oldMode, newMode string
		want             bool
	}{
		{AccessModeProtected, AccessModeOpen, true},
		{AccessModeOpen, AccessModeProtected, false},
		{AccessModeOpen, AccessModeOpen, false},
		{AccessModeProtected, AccessModeProtected, false},
	} {
		if got := AccessModeChangeRequiresApproval(c.oldMode, c.newMode); got != c.want {
			t.Errorf("AccessModeChangeRequiresApproval(%q, %q) = %v, want %v",
				c.oldMode, c.newMode, got, c.want)
		}
	}
}

func TestClientKeyGateRequired(t *testing.T) {
	for _, c := range []struct {
		name      string
		mode      string
		command   string
		served    bool
		presented bool
		want      bool
	}{
		{"open mode gates nothing, not even send", AccessModeOpen, "send", false, false, false},
		{"blank mode gates nothing", "", "send", false, false, false},
		{"protected gates a read", AccessModeProtected, "state", false, false, true},
		{"protected gates setting", AccessModeProtected, "setting", false, false, true},
		{"protected gates welcome and to-handle", AccessModeProtected, "welcome", false, false, true},
		{"protected gates send and collect", AccessModeProtected, "send", false, false, true},
		{"no command is exempt", AccessModeProtected, "", false, false, false},
		{"demo is exempt", AccessModeProtected, "demo", false, false, false},
		{"serve is exempt", AccessModeProtected, "serve", false, false, false},
		{"client-key is free on the owner's terminal", AccessModeProtected, "client-key", false, false, false},
		{"a key presented on the terminal is checked", AccessModeProtected, "client-key", false, true, true},
		{"open mode checks no key on the terminal", AccessModeOpen, "client-key", false, true, false},
		{"client-key is gated through the socket", AccessModeProtected, "client-key", true, false, true},
		{"even in open mode", AccessModeOpen, "client-key", true, false, true},
	} {
		if got := ClientKeyGateRequired(c.mode, c.command, c.served, c.presented); got != c.want {
			t.Errorf("%s: ClientKeyGateRequired(%q, %q, %v, %v) = %v, want %v",
				c.name, c.mode, c.command, c.served, c.presented, got, c.want)
		}
	}
}

func TestOwnerRunsWithoutKey(t *testing.T) {
	for _, c := range []struct {
		leaf, role string
		served     bool
		want       bool
	}{
		{"client-key list", RoleOwner, false, true},
		{"client-key subscribe", RoleOwner, false, true},
		{"client-key list", RoleOwner, true, false},
		{"client-key list", RoleSender, false, false},
		{"client-key create", RoleOwner, false, true},
		{"client-key revoke", RoleOwner, false, true},
		{"client-key create", RoleSender, false, false},
		{"setting set", RoleOwner, false, false},
	} {
		if got := OwnerRunsWithoutKey(c.leaf, c.role, c.served); got != c.want {
			t.Errorf("%s, %s, served %v: got %v, want %v", c.leaf, c.role, c.served, got, c.want)
		}
	}
}
