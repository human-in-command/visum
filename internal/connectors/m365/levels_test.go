// What each request of Graph needs, and the refusals above a level. Pure: no request is made.

package m365

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestRequestNeed(t *testing.T) {
	for _, one := range []struct {
		method, address string
		part            core.Part
		need            core.PartLevel
	}{
		{http.MethodGet, "/me?$select=id", "", ""},
		{http.MethodGet, "/me/messages?$top=5", core.PartMail, core.LevelRead},
		{http.MethodGet, graphRoot + "/me/mailFolders/inbox", core.PartMail, core.LevelRead},
		{http.MethodPost, "/me/messages", core.PartMail, core.LevelDraft},
		{http.MethodPost, "/me/messages/abc/createReply", core.PartMail, core.LevelDraft},
		{http.MethodDelete, "/me/messages/abc", core.PartMail, core.LevelDraft},
		{http.MethodPatch, "/me/messages/abc", core.PartMail, core.LevelDraft},
		{http.MethodPost, "/me/messages/abc/send", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/sendMail", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/messages/abc/reply", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/messages/abc/replyAll", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/messages/abc/forward", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/mailFolders/inbox/messages", core.PartMail, core.LevelSend},
		{http.MethodPost, "/me/messages/a%2Fb/createForward", core.PartMail, core.LevelDraft},
		{http.MethodPost, "/me/messages/abc/attachments/createUploadSession", core.PartMail, core.LevelDraft},
		{http.MethodGet, "/me/calendarView?startDateTime=x", core.PartCalendar, core.LevelRead},
		{http.MethodPost, "/me/events/abc/accept", core.PartCalendar, core.LevelWrite},
		{http.MethodGet, "/me/joinedTeams", core.PartChat, core.LevelRead},
		{http.MethodGet, "/shares/u!abc/driveItem", core.PartChat, core.LevelRead},
		{http.MethodPost, "/chats", core.PartChat, core.LevelSend},
		{http.MethodPost, "/chats/19:a@thread.v2/messages", core.PartChat, core.LevelSend},
	} {
		part, need, known := requestNeed(one.method, one.address)
		if !known || part != one.part || need != one.need {
			t.Errorf("%s %s: %q %q %v, want %q %q", one.method, one.address, part, need, known, one.part, one.need)
		}
	}
	for _, address := range []string{"/me/contacts", "/users/x", "/me/messagesX"} {
		if _, _, known := requestNeed(http.MethodGet, address); known {
			t.Errorf("%s must not be known", address)
		}
	}
}

// levelled is a connector that can reach nothing: a test that got to a request would fail on its nil client.
func levelled(t *testing.T, text string) *Connector {
	t.Helper()
	config, err := core.ParseINI([]byte("[compte.work]\nprovider = m365\n" + text))
	if err != nil {
		t.Fatal(err)
	}
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	return &Connector{environment: connectors.Environment{Config: config, Translator: tr}}
}

func refusedByLevel(t *testing.T, name string, err error) {
	t.Helper()
	var refusal *core.AppError
	if !errors.As(err, &refusal) || refusal.Code != core.CodePartLevel || refusal.Exit() != 3 {
		t.Errorf("%s: %v, want a part_level refusal of exit 3", name, err)
	}
}

func TestRequestsAboveALevelAreRefused(t *testing.T) {
	c := levelled(t, "mail = draft\ncalendar = read\nchat = off\n")
	refusedByLevel(t, "send a draft", c.permitRequest(http.MethodPost, "/me/messages/a/send"))
	refusedByLevel(t, "owner mail", c.permitRequest(http.MethodPost, "/me/sendMail"))
	refusedByLevel(t, "new event", c.permitRequest(http.MethodPost, "/me/events"))
	refusedByLevel(t, "read a chat", c.permitRequest(http.MethodGet, "/me/chats"))
	refusedByLevel(t, "unknown address", c.permitRequest(http.MethodGet, "/me/contacts"))
	for _, allowed := range [][2]string{{http.MethodPost, "/me/messages"}, {http.MethodGet, "/me/events/a"},
		{http.MethodGet, "/me"}} {
		if err := c.permitRequest(allowed[0], allowed[1]); err != nil {
			t.Errorf("%v: %v", allowed, err)
		}
	}
}

// Without any key, no request is refused, not even one of no known part.
func TestNoKeyRefusesNoRequest(t *testing.T) {
	c := levelled(t, "")
	for _, one := range [][2]string{{http.MethodPost, "/me/sendMail"}, {http.MethodPost, "/me/events"},
		{http.MethodPost, "/chats"}, {http.MethodGet, "/me/contacts"}} {
		if err := c.permitRequest(one[0], one[1]); err != nil {
			t.Errorf("%v: %v", one, err)
		}
	}
	for _, part := range core.Parts {
		for _, need := range []core.PartLevel{core.LevelRead, core.LevelSend, core.LevelWrite} {
			if need == core.LevelSend && part == core.PartCalendar || need == core.LevelWrite && part != core.PartCalendar {
				continue
			}
			if err := c.require(part, need); err != nil {
				t.Errorf("%s %s: %v", part, need, err)
			}
		}
	}
}

func TestSectionsFollowTheParts(t *testing.T) {
	names := func(c *Connector, request core.CollectRequest) []string {
		parts, err := c.parts()
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, one := range sectionsWithin(sections(request), parts) {
			out = append(out, one.name)
		}
		return out
	}
	all := core.CollectRequest{Scope: core.CollectAll, NoteChats: []string{"48:notes"}}
	for _, one := range []struct {
		keys string
		want []string
	}{
		{"", []string{"mails", "agenda", "chats", "canaux_equipe", "notes"}},
		{"chat = off\n", []string{"mails", "agenda"}},
		{"mail = off\ncalendar = read\nchat = read\n", []string{"agenda", "chats", "canaux_equipe", "notes"}},
		{"mail = off\ncalendar = off\nchat = off\n", []string{}},
	} {
		got := names(levelled(t, one.keys), all)
		if !slices.Equal(got, one.want) {
			t.Errorf("%q: %v, want %v", one.keys, got, one.want)
		}
	}
}

func TestWritesAboveALevelAreRefusedBeforeAnyRequest(t *testing.T) {
	c := levelled(t, "mail = read\ncalendar = read\nchat = read\n")
	for name, write := range writesOf(t, c) {
		refusedByLevel(t, name, write(context.Background()))
	}
}

// writesOf is every write of the connector, each with an authorization that permits it.
func writesOf(t *testing.T, c *Connector) map[string]func(context.Context) error {
	t.Helper()
	allow := func(action, target string) core.WriteAuthorization {
		authorization, err := contracttest.Authorize(action, target)
		if err != nil {
			t.Fatal(err)
		}
		return authorization
	}
	mark, err := core.AuthorizeMark(1, Name, "mail-1=", c.environment.Translator)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]func(context.Context) error{
		"chat message": func(ctx context.Context) error {
			_, err := c.SendChat(ctx, allow(core.PreflightActionMessage, "19:a@thread.v2"),
				core.ChatMessageWrite{ChatRef: "19:a@thread.v2", Body: "x"})
			return err
		},
		"new chat": func(ctx context.Context) error {
			_, err := c.OpenChat(ctx, allow(core.PreflightActionMessage, "new"), core.NewChatWrite{TargetRef: "new"})
			return err
		},
		"reaction": func(ctx context.Context) error {
			_, err := c.React(ctx, allow(core.PreflightActionReaction, "19:a@thread.v2"),
				core.ReactionWrite{ChatRef: "19:a@thread.v2", MessageRef: "1", Reaction: "like"})
			return err
		},
		"owner mail": func(ctx context.Context) error {
			_, err := c.SendOwnerMail(ctx, allow(core.PreflightActionMail, core.WriteOwnerMailRef), core.OwnerMailWrite{})
			return err
		},
		"mail": func(ctx context.Context) error {
			_, err := c.WriteMail(ctx, allow(core.PreflightActionMail, core.WriteMailRef(core.MailCreate)),
				core.MailWrite{Operation: core.MailCreate})
			return err
		},
		"mail draft": func(ctx context.Context) error {
			_, err := c.WriteMail(ctx, allow(core.PreflightActionMail, core.WriteMailRef(core.MailCreate)),
				core.MailWrite{Operation: core.MailCreate, DraftOnly: true})
			return err
		},
		"calendar": func(ctx context.Context) error {
			_, err := c.WriteCalendar(ctx, allow(core.PreflightActionAgenda, core.WriteCalendarRef("")),
				core.CalendarWrite{Operation: core.CalendarCreate})
			return err
		},
		"mark": func(ctx context.Context) error {
			_, err := c.SetMark(ctx, mark, core.MarkWrite{MessageRef: "mail-1=", Kind: core.MarkFlag})
			return err
		},
	}
}

// The next pages Graph gives take forms of their own: they belong to the read that gave them, under any level.
func TestNextPagesFollowTheReadThatGaveThem(t *testing.T) {
	const next = graphRoot + "/me/mailFolders('inbox')/messages?$skiptoken=a"
	const other = graphRoot + "/users('u-1')/messages?$skiptoken=b"
	provider := &microsoft{answers: []reply{
		answer(200, `{"value":[{}],"@odata.nextLink":"`+next+`"}`),
		answer(200, `{"value":[{}],"@odata.nextLink":"`+other+`"}`),
		answer(200, `{"value":[{}]}`),
	}}
	token := stored(time.Hour)
	opened := openAccount(t, provider, &token, application())
	opened.environment.Config = levelled(t, "mail = read\n").environment.Config
	items, truncated, err := getPages[graphMail](context.Background(), opened.graph, "/me/messages?$top=1", 5, nil)
	if err != nil || truncated || len(items) != 3 {
		t.Fatalf("%d items, truncated %v, %v", len(items), truncated, err)
	}
}
