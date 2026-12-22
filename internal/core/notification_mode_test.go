package core

import (
	"fmt"
	"strings"
	"testing"
)

// accountsINI is a configuration declaring one account per given provider, in order. No account
// declared means the connector settings decide, as in the loader.
func accountsINI(t *testing.T, providers ...string) *INIFile {
	t.Helper()
	f := NewINI()
	for i, provider := range providers {
		if err := f.Set(fmt.Sprintf("compte.c%d", i), "provider", provider); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestAbsentModeFollowsTheMicrosoft365Account(t *testing.T) {
	tr := approvalTestTranslator(t)
	cases := []struct {
		name string
		f    *INIFile
		want string
	}{
		{"Microsoft 365 alone", accountsINI(t, "m365"), "notes"},
		{"Gmail only", accountsINI(t, "gmail"), NotificationModeNone},
		{"WhatsApp then Microsoft 365", accountsINI(t, "whatsapp", "m365"), "notes"},
		{"Microsoft 365 then WhatsApp", accountsINI(t, "m365", "whatsapp"), "notes"},
		{"IMAP and SMS gateway only", accountsINI(t, "imap", "sms_gateway"), NotificationModeNone},
		{"empty configuration keeps the default module", NewINI(), "notes"},
	}
	for _, c := range cases {
		got, err := ConfiguredNotificationMode(c.f, tr)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q (%v), want %q", c.name, got, err, c.want)
		}
	}
}

func TestAbsentModeWithoutAccountsSettingIsNone(t *testing.T) {
	tr := approvalTestTranslator(t)
	f := NewINI()
	if err := f.Set("connecteur", "module", "gmail"); err != nil {
		t.Fatal(err)
	}
	if got, err := ConfiguredNotificationMode(f, tr); err != nil || got != NotificationModeNone {
		t.Errorf("Gmail module: got %q (%v), want none", got, err)
	}
	if got, err := ResolveNotificationMode("", false, tr); err != nil || got != NotificationModeNone {
		t.Errorf("absent without Microsoft 365: got %q (%v)", got, err)
	}
}

func TestExplicitNotesWithoutMicrosoft365IsAConfigurationError(t *testing.T) {
	tr := approvalTestTranslator(t)
	_, err := ResolveNotificationMode("notes", false, tr)
	appErr, ok := err.(*AppError)
	if !ok || appErr.Code != codeConfigInvalid {
		t.Fatalf("explicit notes without Microsoft 365 must be config_invalid, got %v", err)
	}
	if !strings.Contains(appErr.Reason, "command") || !strings.Contains(appErr.Reason, "none") {
		t.Errorf("the fix must name command and none: %q", appErr.Reason)
	}
	if got, err := ResolveNotificationMode("notes", true, tr); err != nil || got != "notes" {
		t.Errorf("explicit notes with Microsoft 365: got %q (%v)", got, err)
	}
}

func TestNoneIsAcceptedAndUnknownValuesStayRefused(t *testing.T) {
	tr := approvalTestTranslator(t)
	for _, mode := range []string{"none", " None ", "command", "bridge"} {
		if _, err := ResolveNotificationMode(mode, false, tr); err != nil {
			t.Errorf("%q must be accepted without Microsoft 365: %v", mode, err)
		}
	}
	for _, mode := range []string{"commande", "pigeon", "nothing"} {
		if _, err := ResolveNotificationMode(mode, true, tr); err == nil {
			t.Errorf("%q must be refused", mode)
		}
	}
}

func TestChatsNotesDefaultOnlyWithMicrosoft365(t *testing.T) {
	gmail := accountsINI(t, "gmail")
	ApplyAccountDefaults(gmail)
	if _, declared := gmail.Value(CollectSection, "chats_notes"); declared {
		t.Error("a Gmail-only configuration must get no notes chat default")
	}

	m365 := accountsINI(t, "m365")
	ApplyAccountDefaults(m365)
	if got := m365.Opt(CollectSection, "chats_notes"); got != NotesChatDefault {
		t.Errorf("Microsoft 365 default: %q", got)
	}
}

func TestDeclaredChatsNotesIsNeverReplaced(t *testing.T) {
	f := accountsINI(t, "m365")
	if err := f.Set(CollectSection, "chats_notes", ""); err != nil {
		t.Fatal(err)
	}
	ApplyAccountDefaults(f)
	if got := f.Opt(CollectSection, "chats_notes"); got != "" {
		t.Errorf("a declared empty chats_notes must stay empty, got %q", got)
	}
}
