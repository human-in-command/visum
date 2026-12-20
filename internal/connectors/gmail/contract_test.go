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
				if !got.FirstPass || len(got.Messages) != 1 || got.Messages[0].Ref != "mail-1" {
					t.Errorf("got %+v", got)
				}
			},
		},
	}
}
