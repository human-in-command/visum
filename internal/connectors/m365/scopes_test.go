// The table of rights by part and level. Pure.

package m365

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// today is the list a new connection asks for without any level, written out so that no change of it goes unseen.
const today = "openid profile offline_access email User.Read Calendars.Read Mail.Read Chat.Read " +
	"ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Files.Read.All Sites.Read.All " +
	"Contacts.Read People.Read Tasks.Read Presence.Read Notes.Read Mail.Send Chat.ReadWrite User.ReadBasic.All " +
	"Calendars.ReadWrite Mail.ReadWrite"

func TestNoLevelAsksExactlyTodaysList(t *testing.T) {
	if got := scopesWithin(signInScopes, core.AccountParts{}); got != today {
		t.Fatalf("sign-in without any key asks %q, want %q", got, today)
	}
	renewed := strings.TrimSuffix(today, " Calendars.ReadWrite Mail.ReadWrite")
	if got := scopesWithin(defaultScopes, core.AccountParts{}); got != renewed {
		t.Fatalf("renewal without any key asks %q, want %q", got, renewed)
	}
}

func TestRightsOfEachPartAndLevel(t *testing.T) {
	const identity = "openid profile offline_access email User.Read"
	const chatRead = "Chat.Read ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Files.Read.All " +
		"Sites.Read.All Presence.Read User.ReadBasic.All"
	off := core.AccountParts{Mail: core.LevelOff, Calendar: core.LevelOff, Chat: core.LevelOff}
	for _, one := range []struct {
		name  string
		parts func(*core.AccountParts)
		added string
	}{
		{"everything off", func(*core.AccountParts) {}, ""},
		{"mail read", func(p *core.AccountParts) { p.Mail = core.LevelRead }, "Mail.Read"},
		{"mail draft", func(p *core.AccountParts) { p.Mail = core.LevelDraft }, "Mail.Read Mail.ReadWrite"},
		{"mail send", func(p *core.AccountParts) { p.Mail = core.LevelSend }, "Mail.Read Mail.Send Mail.ReadWrite"},
		{"calendar read", func(p *core.AccountParts) { p.Calendar = core.LevelRead }, "Calendars.Read"},
		{"calendar write", func(p *core.AccountParts) { p.Calendar = core.LevelWrite }, "Calendars.Read Calendars.ReadWrite"},
		{"chat read", func(p *core.AccountParts) { p.Chat = core.LevelRead }, chatRead},
		{"chat send", func(p *core.AccountParts) { p.Chat = core.LevelSend }, chatRead + " Chat.ReadWrite"},
	} {
		parts := off
		one.parts(&parts)
		got := strings.Fields(scopesWithin(signInScopes, parts))
		want := strings.Fields(identity + " " + one.added)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s asks %v, want %v", one.name, got, want)
		}
	}
}

func TestDraftMailReadCalendarNoChatAsksNoWriteItRefuses(t *testing.T) {
	asked := scopesWithin(signInScopes,
		core.AccountParts{Mail: core.LevelDraft, Calendar: core.LevelRead, Chat: core.LevelOff})
	want := "openid profile offline_access email User.Read Calendars.Read Mail.Read Mail.ReadWrite"
	if asked != want {
		t.Fatalf("asked %q, want %q", asked, want)
	}
}

// A level says nothing of the parts that have no key: they keep their rights.
func TestOneKeyLeavesTheOtherParts(t *testing.T) {
	asked := strings.Fields(scopesWithin(signInScopes, core.AccountParts{Chat: core.LevelOff}))
	for _, right := range []string{"Mail.Read", "Mail.Send", "Mail.ReadWrite", "Calendars.ReadWrite"} {
		if !slices.Contains(asked, right) {
			t.Errorf("chat = off must keep %s: %v", right, asked)
		}
	}
}

func TestFullNamesAndUnknownRights(t *testing.T) {
	token := "https://graph.microsoft.com/mail.send https://graph.microsoft.com/Mail.Read " +
		"Mail.ReadWrite.Shared offline_access"
	got := scopesWithin(token, core.AccountParts{Mail: core.LevelRead})
	if want := "https://graph.microsoft.com/Mail.Read offline_access"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
