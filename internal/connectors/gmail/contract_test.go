package gmail

import (
	"context"
	"embed"
	"reflect"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

//go:embed testdata
var recorded embed.FS

func equals(want any) func(*testing.T, any) {
	return func(t *testing.T, got any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	}
}

func given[T any](value T) *T { return &value }

func TestTheConnectorKeepsTheContract(t *testing.T) {
	token := stored(time.Hour)
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       application(),
		Config:         utcConfig{},
		SecretSettings: []string{settingClientID, settingClientSecret},
		Token:          &token,
		Reads:          contractReads(t),
		Writes:         contractCalendarWrites(t),
	})
}

func tapeOf(t *testing.T, name string) []contracttest.Exchange {
	t.Helper()
	return contracttest.LoadExchanges(t, recorded, "testdata/contract/"+name+".json")
}

func contractReads(t *testing.T) []contracttest.ReadCase {
	t.Helper()
	return []contracttest.ReadCase{
		{
			Name: "rights",
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
		},
		{
			Name: "owner",
			Tape: contracttest.LoadExchanges(t, recorded, "testdata/owner.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Owner(ctx) },
			Check: equals(core.SourceAccount{
				Mail:      "camille.demo@example.test",
				Addresses: []string{"camille.demo@example.test"},
			}),
		},
		{
			Name: "mail",
			Tape: contracttest.LoadExchanges(t, recorded, "testdata/mail.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ReadMail(ctx, "mail-1") },
		},
		{
			Name: "conversation",
			Tape: tapeOf(t, "read_conversation"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorConversations).ReadConversation(ctx, core.ChatQuery{Ref: "thread-1"})
			},
			Check: func(t *testing.T, value any) {
				msgs := value.([]core.SourceMessage)
				if len(msgs) != 1 || msgs[0].Ref != "mail-2" || !msgs[0].FromOwner {
					t.Errorf("got %+v", msgs)
				}
			},
		},
		{
			Name: "search",
			Tape: tapeOf(t, "search_mail"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorMailSearch).SearchMail(ctx, "invoice", 20)
			},
			Check: func(t *testing.T, value any) {
				msgs := value.([]core.SourceMessage)
				if len(msgs) != 1 || msgs[0].Ref != "mail-1" || msgs[0].Subject != "Invoice" {
					t.Errorf("got %+v", msgs)
				}
			},
		},
		{
			Name: "moved mail",
			Tape: tapeOf(t, "find_mail"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorMailFinder).FindMail(ctx, "<quote@example.test>")
			},
			Check: equals([]string{"mail-9"}),
		},
		{
			Name: "source class",
			Tape: tapeOf(t, "source_class"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorSourceClass).ReadSourceClass(ctx, "mail-1")
			},
			Check: equals(core.SourceClassOther),
		},
		{
			Name: "attachments",
			Tape: tapeOf(t, "list_attachments"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.ListAttachments(ctx, "mail-1")
			},
			Check: equals([]core.SourceFile{{ID: "1", Name: "quote.pdf", Type: "application/pdf", Size: 5}}),
		},
		{
			Name: "attachment",
			Tape: tapeOf(t, "read_attachment"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "mail-1", FileID: "1"})
			},
			Check: equals(core.AttachmentContent{Name: "quote.pdf", Type: "application/pdf", Content: []byte("hello")}),
		},
		{
			Name: "calendar",
			Tape: contracttest.LoadExchanges(t, recorded, "testdata/calendar.json"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				events, _, err := c.(core.ConnectorCalendarRead).ReadCalendar(ctx,
					core.TimeSpan{Start: "2026-01-20T00:00:00Z", End: "2026-01-22T00:00:00Z"}, "*")
				return events, err
			},
			Check: func(t *testing.T, value any) {
				events := value.([]core.SourceEvent)
				if len(events) != 3 || events[2].Ref != "team@example.test::ev-3" {
					t.Errorf("got %+v", events)
				}
			},
		},
		{
			Name: "event",
			Tape: tapeOf(t, "read_event"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.(core.ConnectorCalendarRead).ReadEvent(ctx, "ev-1", "*")
			},
			Check: func(t *testing.T, value any) {
				events := value.([]core.SourceEvent)
				if len(events) != 1 || events[0].Ref != "ev-1" {
					t.Errorf("got %+v", events)
				}
			},
		},
		{
			Name: "collect",
			Tape: tapeOf(t, "collect_mails"),
			Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
				return c.Collect(ctx, core.CollectRequest{
					Scope: core.CollectWithoutTeams,
					Now:   core.ToUTCISO(contracttest.Now),
				})
			},
			Check: func(t *testing.T, value any) {
				got := value.(core.Collection)
				if !got.FirstPass || len(got.Messages) != 1 || got.Messages[0].Ref != "mail-1" ||
					len(got.Events) != 1 || got.Events[0].Change != core.EventNew || got.CalendarRead == nil {
					t.Errorf("got %+v", got)
				}
			},
		},
	}
}

func contractCalendarWrites(t *testing.T) []contracttest.WriteCase {
	t.Helper()
	one := func(name, tape string, write core.CalendarWrite, check func(*testing.T, any)) contracttest.WriteCase {
		return contracttest.WriteCase{
			Name:      name,
			Action:    core.PreflightActionAgenda,
			TargetRef: core.WriteCalendarRef(write.EventRef),
			Tape:      tapeOf(t, tape),
			Check:     check,
			Call: func(ctx context.Context, c core.ConnectorRead, authorization core.WriteAuthorization) (any, error) {
				return c.(core.ConnectorCalendarWrite).WriteCalendar(ctx, authorization, write)
			},
		}
	}
	known := func(status int) func(*testing.T, any) {
		return equals(core.CalendarReceipt{WriteReceipt: core.WriteReceipt{Status: status}, EventRef: "ev-1"})
	}
	start, end := given("2026-01-20T08:00:00Z"), given("2026-01-20T09:00:00Z")
	return []contracttest.WriteCase{
		one("answer", "answer_event", core.CalendarWrite{
			Operation:  core.CalendarReply,
			EventRef:   "ev-1",
			Answer:     core.CalendarAnswerTentative,
			Comment:    "Maybe late",
			SendAnswer: true,
		}, known(200)),
		one("block", "create_event", core.CalendarWrite{
			Operation: core.CalendarCreate,
			Fields: core.CalendarFields{
				Start: start, End: end, Subject: given("Focus"),
				Private: given(true), Body: given("Write <it>"), Location: given("Home"),
			},
		}, func(t *testing.T, value any) {
			got := value.(core.CalendarReceipt)
			if got.Status != 201 || got.EventRef != "ev-1" {
				t.Errorf("got %+v", got)
			}
		}),
		one("meeting", "create_meeting", core.CalendarWrite{
			Operation: core.CalendarMeeting,
			Fields: core.CalendarFields{
				Start: start, End: end, Subject: given("Review "),
				Body: given("Agenda"), ShownAs: given("free"), Teams: given(true),
				Invitees: []core.CalendarInvitee{
					{Address: "Alex@example.test", Role: core.InviteeRequired},
					{Address: "robin@example.test", Role: core.InviteeOptional},
				},
			},
		}, func(t *testing.T, value any) {
			got := value.(core.CalendarReceipt)
			if got.Status != 201 || got.EventRef != "ev-1" || got.MeetingLink != "https://meet.example.test/join/1" ||
				got.Event == nil || got.Event.Subject != "Review" || got.Event.Start != "2026-01-20T08:00:00Z" {
				t.Errorf("got %+v, event %+v", got, got.Event)
			}
		}),
		one("change", "change_event", core.CalendarWrite{
			Operation: core.CalendarModify,
			EventRef:  "ev-1",
			Fields: core.CalendarFields{
				Subject:  given("Review"),
				End:      given("2026-01-20T10:00:00Z"),
				Location: given(""),
			},
		}, known(200)),
		one("removal", "delete_event", core.CalendarWrite{
			Operation: core.CalendarDelete,
			EventRef:  "ev-1",
		}, known(204)),
	}
}
