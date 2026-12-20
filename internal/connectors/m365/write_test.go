package m365

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	ownerAnswer = `{"id":"owner-1","displayName":"Camille Demo","mail":"camille.demo@example.com"}`
	pairMembers = `{"value":[{"displayName":"Camille Demo","email":"camille.demo@example.com","userId":"owner-1"},` +
		`{"displayName":"Alex Sample","email":"alex@example.com","userId":"other-1"}]}`
	strangeMembers = `{"value":[{"displayName":"Camille Demo","email":"camille.demo@example.com","userId":"owner-1"},` +
		`{"displayName":"Alex Sample","email":"alex@example.com","userId":"other-1"},` +
		`{"displayName":"Kim Stranger","email":"kim@example.com","userId":"other-9"}]}`
	draftToAlex = `{"toRecipients":[{"emailAddress":{"address":"alex@example.com"}}],"ccRecipients":[],"bccRecipients":[],"subject":"Plan"}`
	draftToKim  = `{"toRecipients":[{"emailAddress":{"address":"kim@example.com"}}],"ccRecipients":[],"bccRecipients":[],"subject":"Plan"}`
	noFile      = `{"value":[]}`
)

func permitted(t *testing.T, action, targetRef string) core.WriteAuthorization {
	t.Helper()
	authorization, err := contracttest.Authorize(action, targetRef)
	if err != nil {
		t.Fatal(err)
	}
	return authorization
}

// writing opens a connected account on the answers of Graph.
func writing(t *testing.T, answers ...reply) (*account, *microsoft) {
	t.Helper()
	provider, token := &microsoft{answers: answers}, stored(time.Hour)
	return openAccount(t, provider, &token, application()), provider
}

// methods are the requests received, as "POST /me/messages".
func (m *microsoft) methods() []string {
	out := []string{}
	for _, one := range m.asked {
		address, _, _ := strings.Cut(strings.TrimPrefix(one.address, graphRoot), "?")
		out = append(out, one.method+" "+address)
	}
	return out
}

func expectAsked(t *testing.T, provider *microsoft, want ...string) {
	t.Helper()
	if got := provider.methods(); !slices.Equal(got, want) {
		t.Errorf("asked %q\nwant  %q", got, want)
	}
}

func simpleMail() core.MailWrite {
	return core.MailWrite{Operation: core.MailCreate, Subject: "Plan", HTMLBody: "<p>Plan</p>",
		Recipients: core.MailRecipients{To: []string{"alex@example.com"}}}
}

func TestAWriteIsNotSentAgain(t *testing.T) {
	for name, c := range map[string]struct {
		answer    reply
		code      string
		uncertain bool
	}{
		"a refused token": {answer(http.StatusUnauthorized, `{}`), core.CodeAuthRequired, false},
		"a short wait":    {answer(http.StatusTooManyRequests, `{}`, "Retry-After", "1"), core.CodeRateLimited, false},
		"a server error":  {answer(http.StatusServiceUnavailable, `{}`), core.CodeWriteUncertain, true},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, c.answer)
			_, err := opened.SendChat(context.Background(), permitted(t, core.PreflightActionMessage, "chat-1"),
				core.ChatMessageWrite{ChatRef: "chat-1", Body: "Hello"})
			if failure := failureOf(t, err); failure.Code != c.code || core.WriteMayHaveLeft(err) != c.uncertain {
				t.Errorf("got %+v", failure)
			}
			expectAsked(t, provider, "POST /chats/chat-1/messages")
		})
	}
}

func TestAWriteForAnotherTargetSendsNothing(t *testing.T) {
	ctx := context.Background()
	opened, provider := writing(t)
	message, agenda := permitted(t, core.PreflightActionMessage, "chat-2"), permitted(t, core.PreflightActionAgenda, core.WriteCalendarRef("ev-2"))
	mail := permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailReply))
	_, chat := opened.SendChat(ctx, message, core.ChatMessageWrite{ChatRef: "chat-1", Body: "Hello"})
	_, first := opened.OpenChat(ctx, message, core.NewChatWrite{TargetRef: "chat-nouveau:7", Recipients: []core.ChatTarget{alex()}})
	_, reaction := opened.React(ctx, message, core.ReactionWrite{ChatRef: "chat-2", MessageRef: "m-1", Reaction: "like"})
	_, own := opened.SendOwnerMail(ctx, mail, core.OwnerMailWrite{Subject: "Report"})
	_, created := opened.WriteMail(ctx, mail, simpleMail())
	_, event := opened.WriteCalendar(ctx, agenda, core.CalendarWrite{Operation: core.CalendarDelete, EventRef: "ev-1"})
	_, none := opened.SendChat(ctx, core.WriteAuthorization{}, core.ChatMessageWrite{ChatRef: "chat-1", Body: "Hello"})
	for name, err := range map[string]error{"chat": chat, "first message": first, "reaction": reaction, "owner mail": own,
		"mail": created, "calendar": event, "no authorization": none} {
		if err == nil {
			t.Errorf("%s: the authorization of another write is accepted", name)
		}
	}
	expectAsked(t, provider)
}

func TestAMailThatCannotBeRightIsRefusedBeforeAnyRequest(t *testing.T) {
	for name, change := range map[string]func(*core.MailWrite){
		"a draft to leave":      func(m *core.MailWrite) { m.DraftOnly = true },
		"an unreadable address": func(m *core.MailWrite) { m.Recipients.Cc = []string{"alex at example"} },
		"no primary recipient": func(m *core.MailWrite) {
			m.Recipients = core.MailRecipients{Cc: []string{"alex@example.com"}}
		},
		"a file too large": func(m *core.MailWrite) {
			m.Files = []core.OutgoingFile{{Name: "film.bin", Content: make([]byte, core.MailFileMax+1)}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t)
			mail := simpleMail()
			change(&mail)
			_, err := opened.WriteMail(context.Background(), permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), mail)
			if _ = failureOf(t, err); core.WriteMayHaveLeft(err) {
				t.Errorf("the refusal is uncertain: %v", err)
			}
			expectAsked(t, provider)
		})
	}
}

func TestADraftThatIsNotTheDeclaredMailIsNeverSent(t *testing.T) {
	const created, path = `{"id":"draft-1"}`, "/me/messages/draft-1"
	read := []string{"POST /me/messages", "GET " + path, "GET " + path + "/attachments", "DELETE " + path}
	for name, c := range map[string]struct {
		answers []reply
		asked   []string
		gaps    bool
		deleted bool
	}{
		"another recipient": {[]reply{answer(201, created), answer(200, draftToKim), answer(200, noFile), answer(204, "")}, read, true, true},
		"a file nobody declared": {[]reply{answer(201, created), answer(200, draftToAlex),
			answer(200, `{"value":[{"id":"a-1","name":"salaries.xlsx","size":10,"isInline":false}]}`), answer(204, "")}, read, true, true},
		"a draft that stays": {[]reply{answer(201, created), answer(200, draftToKim), answer(200, noFile), answer(403, `{}`)}, read, true, false},
		"an unreadable draft": {[]reply{answer(201, created), answer(403, `{}`), answer(204, "")},
			[]string{"POST /me/messages", "GET " + path, "DELETE " + path}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, c.answers...)
			_, err := opened.WriteMail(context.Background(), permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), simpleMail())
			failure := failureOf(t, err)
			if core.WriteMayHaveLeft(err) || len(failure.Gaps) > 0 != c.gaps ||
				failure.Leftover != (core.ConnectorLeftover{DraftRef: "draft-1", DraftDeleted: c.deleted}) {
				t.Errorf("got %+v", failure)
			}
			expectAsked(t, provider, c.asked...)
		})
	}
}

func TestAFailedSendKeepsTheDraftOnlyWhenTheMailMayHaveLeft(t *testing.T) {
	const path = "/me/messages/draft-1"
	for name, c := range map[string]struct {
		status    int
		uncertain bool
	}{"a server error": {503, true}, "a refusal": {403, false}} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, answer(201, `{"id":"draft-1"}`), answer(200, draftToAlex), answer(200, noFile),
				answer(c.status, `{}`), answer(204, ""))
			_, err := opened.WriteMail(context.Background(), permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), simpleMail())
			failure := failureOf(t, err)
			if core.WriteMayHaveLeft(err) != c.uncertain ||
				failure.Leftover != (core.ConnectorLeftover{DraftRef: "draft-1", DraftDeleted: !c.uncertain}) {
				t.Errorf("got %+v", failure)
			}
			asked := []string{"POST /me/messages", "GET " + path, "GET " + path + "/attachments", "POST " + path + "/send"}
			if !c.uncertain {
				asked = append(asked, "DELETE "+path)
			}
			expectAsked(t, provider, asked...)
		})
	}
}

func TestADraftThatIsNotCreatedIsACertainFailure(t *testing.T) {
	for name, c := range map[string]struct {
		answer reply
		stale  bool
	}{
		"a server error":    {answer(503, `{"error":{"code":"ServiceUnavailable"}}`), false},
		"a mail that moved": {answer(404, `{"error":{"code":"ErrorItemNotFound"}}`), true},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, c.answer)
			mail := simpleMail()
			mail.Operation, mail.OriginalRef = core.MailReply, "mail-1"
			_, err := opened.WriteMail(context.Background(), permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailReply)), mail)
			if failure := failureOf(t, err); core.WriteMayHaveLeft(err) || failure.StaleReference != c.stale {
				t.Errorf("got %+v", failure)
			}
			expectAsked(t, provider, "POST /me/messages/mail-1/createReply")
		})
	}
}

func TestTheAddressOfAnUploadIsNeverShown(t *testing.T) {
	const secret = "synthetic-upload-key"
	opened, provider := writing(t, answer(201, `{"id":"draft-1"}`),
		answer(201, `{"uploadUrl":"https://upload.example.com/`+secret+`?token=`+secret+`"}`), answer(401, `{}`), answer(204, ""))
	mail := simpleMail()
	mail.Files = []core.OutgoingFile{{Name: "film.bin", Content: make([]byte, core.MailDirectFileMax+1)}}
	_, err := opened.WriteMail(context.Background(), permitted(t, core.PreflightActionMail, core.WriteMailRef(core.MailCreate)), mail)
	if failure := failureOf(t, err); failure.Code != core.CodeExternal || !failure.Leftover.DraftDeleted ||
		strings.Contains(err.Error(), secret) {
		t.Errorf("got %+v", failure)
	}
	if len(provider.asked) != 4 || provider.asked[2].method != http.MethodPut || provider.asked[2].credential != "" {
		t.Errorf("the part is not sent once and without the token: %q", provider.methods())
	}
}

func TestAChatIsWrittenToOnlyWhenItsMembersAreTheExpectedOnes(t *testing.T) {
	pair := `{"id":"chat-1","chatType":"oneOnOne"}`
	create, members, post := "POST /chats", "GET /chats/chat-1/members", "POST /chats/chat-1/messages"
	for name, c := range map[string]struct {
		answers   []reply
		asked     []string
		uncertain bool
		left      string
	}{
		"a creation that is not known": {[]reply{answer(503, `{}`)}, []string{create}, false, ""},
		"a creation without id":        {[]reply{answer(201, `{}`)}, []string{create}, false, ""},
		"another kind of chat":         {[]reply{answer(201, `{"id":"chat-1","chatType":"group"}`)}, []string{create}, false, "chat-1"},
		"a stranger":                   {[]reply{answer(201, pair), answer(200, strangeMembers)}, []string{create, members}, false, "chat-1"},
		"unreadable members":           {[]reply{answer(201, pair), answer(403, `{}`)}, []string{create, members}, false, "chat-1"},
		"a message that may have left": {[]reply{answer(201, pair), answer(200, pairMembers), answer(503, `{}`)},
			[]string{create, members, post}, true, "chat-1"},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, append([]reply{answer(200, ownerAnswer)}, c.answers...)...)
			_, err := opened.OpenChat(context.Background(), permitted(t, core.PreflightActionMessage, "chat-nouveau:7"),
				core.NewChatWrite{TargetRef: "chat-nouveau:7", Body: "Hello", Recipients: []core.ChatTarget{alex()}})
			if failure := failureOf(t, err); core.WriteMayHaveLeft(err) != c.uncertain || failure.Leftover.ChatRef != c.left {
				t.Errorf("got %+v", failure)
			}
			expectAsked(t, provider, append([]string{"GET /me"}, c.asked...)...)
		})
	}
}

func TestAGroupIsCreatedOnce(t *testing.T) {
	const target = "chat-groupe-nouveau:7,8" //nolint:misspell // stored prefix, shared with Python
	chat := core.NewChatWrite{TargetRef: target, Topic: "Trip", Body: "Hello", Recipients: []core.ChatTarget{alex(), robin()}}
	for name, created := range map[string]reply{"a server error": answer(503, `{}`), "no id": answer(201, `{}`)} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t, answer(200, ownerAnswer), created)
			_, err := opened.OpenChat(context.Background(), permitted(t, core.PreflightActionMessage, target), chat)
			if _ = failureOf(t, err); !core.WriteMayHaveLeft(err) {
				t.Errorf("a group that may exist is told as a certain failure: %v", err)
			}
			expectAsked(t, provider, "GET /me", "POST /chats")
		})
	}
	t.Run("a group that exists", func(t *testing.T) {
		everyone := strings.TrimSuffix(pairMembers, "]}") + `,{"displayName":"Robin Trial","email":"o'robin@example.com","userId":"other-2"}]}`
		opened, provider := writing(t, answer(200, ownerAnswer), answer(200, everyone), answer(201, `{"id":"m-2"}`))
		known := chat
		known.ChatRef = "group-1"
		receipt, err := opened.OpenChat(context.Background(), permitted(t, core.PreflightActionMessage, target), known)
		if err != nil || receipt.Created || receipt.ChatRef != "group-1" || receipt.MessageRef != "m-2" {
			t.Errorf("got %+v %v", receipt, err)
		}
		expectAsked(t, provider, "GET /me", "GET /chats/group-1/members", "POST /chats/group-1/messages")
	})
	t.Run("the same person twice", func(t *testing.T) {
		opened, provider := writing(t, answer(200, ownerAnswer))
		twice := chat
		twice.Recipients = []core.ChatTarget{alex(), alex()}
		_, err := opened.OpenChat(context.Background(), permitted(t, core.PreflightActionMessage, target), twice)
		_ = failureOf(t, err)
		expectAsked(t, provider, "GET /me")
	})
}

func TestAReactionIsAnEmoji(t *testing.T) {
	opened, _ := writing(t)
	for text, want := range map[string]string{" Heart ": reactionEmojis["heart"], "🎉": "🎉", "👍🏽": "👍🏽", "1️⃣": "1️⃣", "❤️": "❤️",
		"": "", "great": "", "1": "", "1👍": "", "👍!": "", "é": "", strings.Repeat("🎉", 9): ""} {
		got, err := opened.NormalizeReaction(text)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q gives %q %v, not %q", text, got, err, want)
		}
	}
}

func TestAWholeDayStartsAtMidnightInTheZoneOfTheOwner(t *testing.T) {
	opened, _ := writing(t)
	opened.environment.Config = parisConfig{}
	body, err := opened.blockBody(core.CalendarFields{AllDay: given(true), Start: given("2026-01-19T23:00:00Z"), End: given("2026-01-20T23:00:00Z")})
	if err != nil {
		t.Fatal(err)
	}
	start, isTime := body["start"].(graphTime)
	if !isTime || start.DateTime != "2026-01-20T00:00:00" || zoneNamed(start.Zone) == nil || start.Zone == "UTC" || body["isAllDay"] != true {
		t.Errorf("got %+v", body)
	}
	if _, err := opened.blockBody(core.CalendarFields{AllDay: given(true), Start: given("2026-01-20T00:00:00Z"),
		End: given("2026-01-21T00:00:00Z")}); err == nil {
		t.Error("a whole day that starts at one in the morning is accepted")
	}
}

func TestACalendarWriteThatCannotBeRightSendsNothing(t *testing.T) {
	start, end := given("2026-01-20T08:00:00Z"), given("2026-01-20T09:00:00Z")
	for name, write := range map[string]core.CalendarWrite{
		"a change of no event":    {Operation: core.CalendarModify, Fields: core.CalendarFields{Subject: given("Review")}},
		"a creation over another": {Operation: core.CalendarCreate, EventRef: "ev-1", Fields: core.CalendarFields{Start: start, End: end}},
		"nothing to change":       {Operation: core.CalendarModify, EventRef: "ev-1"},
		"other invitees": {Operation: core.CalendarModify, EventRef: "ev-1",
			Fields: core.CalendarFields{Subject: given("Review"), Invitees: []core.CalendarInvitee{}}},
		"an end before the start":   {Operation: core.CalendarCreate, Fields: core.CalendarFields{Start: end, End: start}},
		"an unknown answer":         {Operation: core.CalendarReply, EventRef: "ev-1", Answer: "maybe"},
		"a comment nobody receives": {Operation: core.CalendarReply, EventRef: "ev-1", Answer: core.CalendarAnswerAccept, Comment: "Yes"},
		"a meeting alone":           {Operation: core.CalendarMeeting, Fields: core.CalendarFields{Start: start, End: end, Subject: given("Review")}},
		"a meeting with the mark of a block": {Operation: core.CalendarMeeting, Fields: core.CalendarFields{Start: start, End: end,
			Subject: given(core.BlockSubject("Review")), Invitees: []core.CalendarInvitee{{Address: "alex@example.com", Role: core.InviteeRequired}}}},
		"an unknown state": {Operation: core.CalendarCreate, Fields: core.CalendarFields{Start: start, End: end, ShownAs: given("asleep")}},
	} {
		t.Run(name, func(t *testing.T) {
			opened, provider := writing(t)
			_, err := opened.WriteCalendar(context.Background(), permitted(t, core.PreflightActionAgenda, core.WriteCalendarRef(write.EventRef)), write)
			if _ = failureOf(t, err); core.WriteMayHaveLeft(err) {
				t.Errorf("the refusal is uncertain: %v", err)
			}
			expectAsked(t, provider)
		})
	}
}
