package m365

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const contractChat = "chat-1@unq.gbl.spaces"

// equals is the check of a value that must be exactly this one.
func equals(want any) func(*testing.T, any) {
	return func(t *testing.T, got any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	}
}

// done is the receipt of a write that gives no reference.
func done(status int) core.WriteReceipt { return core.WriteReceipt{Status: status} }

func given[T any](value T) *T { return &value }

func TestTheConnectorKeepsTheContract(t *testing.T) {
	token := stored(time.Hour)
	contracttest.Run(t, contracttest.Suite{Name: Name, Factory: Open, Settings: application(), Config: utcConfig{},
		SecretSettings: []string{settingTenant, settingClient}, Token: &token,
		Reads: contractReads(t), Writes: append(contractChatWrites(t), append(contractMailWrites(t), contractCalendarWrites(t)...)...)})
}

func tapeOf(t *testing.T, name string) []contracttest.Exchange {
	t.Helper()
	return contracttest.LoadExchanges(t, recorded, "testdata/contract/"+name+".json")
}

func contractReads(t *testing.T) []contracttest.ReadCase {
	t.Helper()
	return []contracttest.ReadCase{
		{Name: "rights", Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) }},
		{Name: "owner", Tape: contracttest.LoadExchanges(t, recorded, "testdata/owner.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Owner(ctx) }},
		{Name: "chat", Tape: tapeOf(t, "read_chat"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.ReadChat(ctx, core.ChatQuery{Ref: contractChat})
			},
			Check: func(t *testing.T, value any) { expectRefs(t, value.([]core.SourceMessage), "m-1") }},
		{Name: "members", Tape: tapeOf(t, "chat_members"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ChatMembers(ctx, contractChat) },
			Check: equals([]core.SourcePerson{{Name: "Camille Demo", Mail: "camille.demo@example.com", AccountID: "owner-1"},
				{Name: "Alex Sample", Mail: "alex@example.com", AccountID: "other-1"}})},
		{Name: "mail", Tape: contracttest.LoadExchanges(t, recorded, "testdata/mail.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ReadMail(ctx, "mail-1=") }},
		{Name: "search", Tape: tapeOf(t, "search_mail"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorMailSearch).SearchMail(ctx, "invoice", 20)
			},
			Check: func(t *testing.T, value any) {
				msgs := value.([]core.SourceMessage)
				if len(msgs) != 1 || msgs[0].Ref != "mail-1=" || msgs[0].Subject != "Invoice" ||
					msgs[0].Body != "Please find the invoice attached." {
					t.Errorf("got %+v", msgs)
				}
				if len(msgs) == 1 && msgs[0].MailFacts != nil {
					t.Errorf("a search asks for no header: %+v", msgs[0].MailFacts)
				}
				if len(msgs) == 1 && !slices.ContainsFunc(msgs[0].Recipients, func(r core.SourceRecipient) bool {
					return r.Mail == "robin.hidden@example.com" && r.Role == core.MailRoleBcc
				}) {
					t.Errorf("a search gives the blind copies: %+v", msgs[0].Recipients)
				}
			}},
		{Name: "attachments", Tape: tapeOf(t, "list_attachments"),
			Call:  func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ListAttachments(ctx, "mail-1=") },
			Check: equals([]core.SourceFile{{ID: "file-1", Name: "quote.pdf", Type: "application/pdf", Size: 5}})},
		{Name: "attachment", Tape: tapeOf(t, "read_attachment"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "mail-1=", FileID: "file-1"})
			},
			Check: equals(core.AttachmentContent{Name: "quote.pdf", Type: "application/pdf", Content: []byte("hello")})},
		{Name: "moved mail", Tape: tapeOf(t, "find_mail"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorMailFinder).FindMail(ctx, "<quote@example.com>")
			},
			Check: equals([]string{"mail-9="})},
		{Name: "source class", Tape: tapeOf(t, "source_class"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorSourceClass).ReadSourceClass(ctx, "mail-1=")
			},
			Check: equals(core.SourceClassOther)},
		{Name: "calendar", Tape: contracttest.LoadExchanges(t, recorded, "testdata/calendar.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				events, _, err := c.(core.ConnectorCalendarRead).ReadCalendar(ctx,
					core.TimeSpan{Start: "2026-01-20T00:00:00Z", End: "2026-01-22T00:00:00Z"}, "")
				return events, err
			}},
		{Name: "event", Tape: tapeOf(t, "read_event"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorCalendarRead).ReadEvent(ctx, "ev-1", "")
			}},
		{Name: "collect", Tape: tapeOf(t, "collect_notes"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.Collect(ctx, core.CollectRequest{Scope: core.CollectNotes, NoteChats: []string{"48:notes"},
					Now: core.ToUTCISO(contracttest.Now)})
			},
			Check: func(t *testing.T, value any) { expectRefs(t, value.(core.Collection).Messages, "m-1") }},
	}
}

func contractChatWrites(t *testing.T) []contracttest.WriteCase {
	t.Helper()
	members := []core.SourcePerson{{Name: "Camille Demo", Mail: "camille.demo@example.com", AccountID: "owner-1"},
		{Name: "Alex Sample", Mail: "alex@example.com", AccountID: "other-1"}}
	open := func(chat core.NewChatWrite) func(context.Context, core.ConnectorRead, core.WriteAuthorization) (any, error) {
		return func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
			return c.(core.ConnectorChatOpener).OpenChat(ctx, authorization, chat)
		}
	}
	return []contracttest.WriteCase{
		{Name: "chat", Action: core.PreflightActionMessage, TargetRef: contractChat, Tape: tapeOf(t, "send_chat"),
			Call: func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorWrite).SendChat(ctx, authorization, core.ChatMessageWrite{ChatRef: contractChat, HTML: true,
					Body: `<p>Plan</p><img src="` + core.HostedImageSource(1) + `">`, Images: []core.OutgoingFile{{Type: "image/png", Content: []byte("hello")}}})
			},
			Check: equals(core.WriteReceipt{Status: 201, MessageRef: "m-2", HostedImages: given(1)})},
		{Name: "first message", Action: core.PreflightActionMessage, TargetRef: "chat-nouveau:7", Tape: tapeOf(t, "open_pair"),
			Call: open(core.NewChatWrite{TargetRef: "chat-nouveau:7", Body: "Hello & welcome", Recipients: []core.ChatTarget{alex()}}),
			Check: equals(core.NewChatReceipt{WriteReceipt: core.WriteReceipt{Status: 201, MessageRef: "m-2"},
				ChatRef: contractChat, Members: members})},
		{Name: "first message to a group", Action: core.PreflightActionMessage, TargetRef: "chat-groupe-nouveau:7,8", //nolint:misspell // stored prefix, shared with Python
			Tape: tapeOf(t, "open_group"),
			Call: open(core.NewChatWrite{TargetRef: "chat-groupe-nouveau:7,8", Topic: " Trip ", Body: "Hello & welcome", //nolint:misspell // stored prefix, shared with Python
				Recipients: []core.ChatTarget{alex(), robin()}}),
			Check: equals(core.NewChatReceipt{WriteReceipt: core.WriteReceipt{Status: 201, MessageRef: "m-2"}, ChatRef: "group-1",
				Created: true, Members: append(members, core.SourcePerson{Name: "Robin Trial", Mail: "o'robin@example.com", AccountID: "other-2"})})},
		{Name: "reaction", Action: core.PreflightActionReaction, TargetRef: contractChat, Tape: tapeOf(t, "react"),
			Call: func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorReactions).React(ctx, authorization,
					core.ReactionWrite{ChatRef: contractChat, MessageRef: "m-1", Reaction: "Like"})
			},
			Check: equals(done(204))},
	}
}

func alex() core.ChatTarget {
	return core.ChatTarget{PersonID: 7, Name: "Alex Sample", User: "other-1", By: "compte_id", AccountID: "other-1"} //nolint:misspell // stored kind, shared with Python
}

func robin() core.ChatTarget {
	return core.ChatTarget{PersonID: 8, Name: "Robin Trial", User: "o'robin@example.com", By: "mail", Mail: "o'robin@example.com"}
}

func writeMail(mail core.MailWrite) func(context.Context, core.ConnectorRead, core.WriteAuthorization) (any, error) {
	return func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
		return c.(core.ConnectorMailWrite).WriteMail(ctx, authorization, mail)
	}
}

// newMail is a mail with a small file, an image of its body and a file large enough to be sent in parts.
func newMail() core.MailWrite {
	return core.MailWrite{Operation: core.MailCreate, Subject: "Plan", HTMLBody: "<p>Plan</p>",
		Recipients: core.MailRecipients{To: []string{" Alex@example.com", "alex@example.com"}, Bcc: []string{"robin@example.com"}},
		Files: []core.OutgoingFile{{Name: "plan.txt", Content: []byte("hello")},
			{Name: "logo.png", Type: "image/png", ContentID: "logo@visum", Content: []byte("hello")},
			{Name: "film.bin", Content: make([]byte, core.MailDirectFileMax+1)}}}
}

func contractMailWrites(t *testing.T) []contracttest.WriteCase {
	t.Helper()
	answered := core.MailRecipients{To: []string{"alex@example.com"}, Cc: []string{"robin@example.com"}, Bcc: []string{}}
	receipt := func(ref string, content core.MailContent) core.MailReceipt {
		return core.MailReceipt{WriteReceipt: core.WriteReceipt{Status: 202, MessageRef: ref}, DraftRef: ref, Verified: content}
	}
	return []contracttest.WriteCase{
		{Name: "mail to the owner", Action: core.PreflightActionMail, TargetRef: core.WriteOwnerMailRef, Tape: tapeOf(t, "owner_mail"),
			Call: func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorWrite).SendOwnerMail(ctx, authorization, core.OwnerMailWrite{Subject: "Report", Text: "Done <all>"})
			},
			Check: equals(done(202))},
		{Name: "new mail", Action: core.PreflightActionMail, TargetRef: core.WriteMailRef(core.MailCreate), Tape: tapeOf(t, "create_mail"),
			Call: writeMail(newMail()),
			Check: equals(receipt("draft-1=", core.MailContent{Operation: core.MailCreate, Subject: "Plan",
				Recipients: core.MailRecipients{To: []string{"alex@example.com"}, Cc: []string{}, Bcc: []string{"robin@example.com"}},
				Files:      []core.MailFile{{Name: "plan.txt", Size: 300}, {Name: "film.bin", Size: core.MailDirectFileMax + 201}}}))},
		{Name: "reply", Action: core.PreflightActionMail, TargetRef: core.WriteMailRef(core.MailReply), Tape: tapeOf(t, "reply_mail"),
			Call: writeMail(core.MailWrite{Operation: core.MailReply, OriginalRef: "mail-1=", Recipients: answered, HTMLBody: "<p>See below</p>"}),
			Check: equals(receipt("draft-1", core.MailContent{Operation: core.MailReply, Subject: "RE: Quote", Recipients: answered,
				Files: []core.MailFile{}}))},
		{Name: "forward", Action: core.PreflightActionMail, TargetRef: core.WriteMailRef(core.MailForward), Tape: tapeOf(t, "forward_mail"),
			Call: writeMail(core.MailWrite{Operation: core.MailForward, OriginalRef: "mail-1=", Recipients: answered, Subject: "FW: Quote",
				HTMLBody: "<p>See below</p>", OriginalFiles: []core.SourceFile{{Name: "quote.pdf", Size: 1234}}}),
			Check: equals(receipt("draft-1", core.MailContent{Operation: core.MailForward, Subject: "RE: Quote", Recipients: answered,
				Files: []core.MailFile{{Name: "quote.pdf", Size: 1300}}}))},
	}
}

func contractCalendarWrites(t *testing.T) []contracttest.WriteCase {
	t.Helper()
	one := func(name, tape string, write core.CalendarWrite, check func(*testing.T, any)) contracttest.WriteCase {
		return contracttest.WriteCase{Name: name, Action: core.PreflightActionAgenda, TargetRef: core.WriteCalendarRef(write.EventRef),
			Tape: tapeOf(t, tape), Check: check,
			Call: func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, authorization, write)
			}}
	}
	known := func(status int) func(*testing.T, any) {
		return equals(core.CalendarReceipt{WriteReceipt: done(status), EventRef: "ev-1="})
	}
	created := func(link, subject string) func(*testing.T, any) {
		return func(t *testing.T, value any) {
			got := value.(core.CalendarReceipt)
			if got.Status != 201 || got.EventRef != "ev-1" || got.MeetingLink != link || got.Event == nil ||
				got.Event.Subject != subject || got.Event.Start != "2026-01-20T08:00:00Z" {
				t.Errorf("got %+v, event %+v", got, got.Event)
			}
		}
	}
	start, end := given("2026-01-20T08:00:00Z"), given("2026-01-20T09:00:00Z")
	return []contracttest.WriteCase{
		one("answer", "answer_event", core.CalendarWrite{Operation: core.CalendarReply, EventRef: "ev-1=",
			Answer: core.CalendarAnswerTentative, Comment: " Maybe late ", SendAnswer: true}, known(202)),
		one("block", "create_event", core.CalendarWrite{Operation: core.CalendarCreate, Fields: core.CalendarFields{Start: start, End: end,
			Subject: given("Focus"), Private: given(true), Body: given("Write <it>"), Location: given("Home")}}, created("", core.BlockSubject("Focus"))),
		one("meeting", "create_meeting", core.CalendarWrite{Operation: core.CalendarMeeting, Fields: core.CalendarFields{Start: start, End: end,
			Subject: given("Review "), Body: given("Agenda <1>"), ShownAs: given("tentative"), Teams: given(true),
			Invitees: []core.CalendarInvitee{{Address: "Alex@example.com", Role: core.InviteeRequired},
				{Address: "robin@example.com", Role: core.InviteeOptional}}}}, created("https://teams.example.com/join/1", "Review")),
		one("change", "change_event", core.CalendarWrite{Operation: core.CalendarModify, EventRef: "ev-1=",
			Fields: core.CalendarFields{Subject: given("Review"), End: given("2026-01-20T10:00:00Z"), Location: given("")}}, known(200)),
		one("removal", "delete_event", core.CalendarWrite{Operation: core.CalendarDelete, EventRef: "ev-1="}, known(204)),
	}
}
