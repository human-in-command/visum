package demo_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/core"
)

func TestDemoContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:    demo.Name,
		Factory: demo.Open,
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Rights(ctx)
				},
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || rights.ExpiresAt != "" {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if owner.Mail != demo.OwnerMail || owner.Name != demo.OwnerName || !slices.Equal(owner.Addresses, []string{demo.OwnerMail}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{
						Cursors: core.ConnectorCursors{"messages": json.RawMessage(`{"n":1}`)},
					})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					if len(col.Messages) != 0 || len(col.Events) != 0 || string(col.Cursors["messages"]) != `{"n":1}` {
						t.Fatalf("unexpected collection: %+v", col)
					}
				},
			},
			{
				Name: "read chat",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{Ref: "chat-daniel"})
				},
				Check: func(t *testing.T, value any) {
					if msgs := value.([]core.SourceMessage); len(msgs) != 0 {
						t.Fatalf("expected empty chat messages, got %d", len(msgs))
					}
				},
			},
			{
				Name: "read conversation",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					conv, err := connectors.Ability[core.ConnectorConversations](c, "lire_conversation", nil)
					if err != nil {
						return nil, err
					}
					return conv.ReadConversation(ctx, core.ChatQuery{Ref: "mail-1"})
				},
				Check: func(t *testing.T, value any) {
					if msgs := value.([]core.SourceMessage); len(msgs) != 0 {
						t.Fatalf("expected empty conversation, got %d", len(msgs))
					}
				},
			},
			{
				Name: "chat members",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "chat-daniel")
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 2 || members[1].Mail != "daniel.okafor@brightwater-foods.example" {
						t.Fatalf("unexpected chat-daniel members: %+v", members)
					}
				},
			},
			{
				Name: "list attachments",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ListAttachments(ctx, "msg-1")
				},
				Check: func(t *testing.T, value any) {
					if files := value.([]core.SourceFile); len(files) != 0 {
						t.Fatalf("expected no attachments, got %d", len(files))
					}
				},
			},
		},
	})
}

func TestDemoRegistryAndLock(t *testing.T) {
	registry := connectors.NewRegistry()
	if err := demo.Register(registry, nil); err != nil {
		t.Fatalf("register demo: %v", err)
	}
	if err := registry.Lock(demo.Name, nil); err != nil {
		t.Fatalf("lock demo: %v", err)
	}
	for _, asked := range []string{"", demo.Name} {
		c, err := registry.Open(asked, connectors.Environment{})
		if err != nil {
			t.Fatalf("open %q: %v", asked, err)
		}
		if gaps := connectors.DeclarationGaps(demo.Name, c); len(gaps) != 0 {
			t.Fatalf("declaration gaps: %v", gaps)
		}
	}
	if _, err := registry.Open("m365", connectors.Environment{}); err == nil {
		t.Fatal("expected locked registry to refuse m365")
	}
}

func TestDemoRefusalsAndAbilities(t *testing.T) {
	ctx := context.Background()
	c, err := demo.Open(connectors.Environment{})
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}

	if _, err := c.ReadMail(ctx, "msg-1"); err == nil {
		t.Fatal("expected ReadMail to refuse")
	} else {
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || !ce.StaleReference || ce.Exit() != core.ExitExternal {
			t.Fatalf("unexpected ReadMail error: %v", err)
		}
	}

	if _, err := c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "msg-1", FileID: "att-1"}); err == nil {
		t.Fatal("expected ReadAttachment to refuse")
	} else {
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Exit() != core.ExitExternal {
			t.Fatalf("unexpected ReadAttachment error: %v", err)
		}
	}

	for _, check := range []func() error{
		func() error { _, e := connectors.Ability[core.ConnectorWrite](c, "write", nil); return e },
		func() error { _, e := connectors.Ability[core.ConnectorReactions](c, "reagir", nil); return e },
		func() error { _, e := connectors.Ability[core.ConnectorMailWrite](c, "creer_mail", nil); return e },
		func() error { _, e := connectors.Ability[core.ConnectorCalendarWrite](c, "agenda", nil); return e },
	} {
		err := check()
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Exit() != core.ExitExternal {
			t.Fatalf("expected ConnectorError (exit %d), got %v", core.ExitExternal, err)
		}
	}

	members, err := c.ChatMembers(ctx, "chat-delivery")
	if err != nil || len(members) != 4 {
		t.Fatalf("chat-delivery members: %v, %+v", err, members)
	}
	unknown, err := c.ChatMembers(ctx, "unknown-chat")
	if err != nil || len(unknown) != 0 {
		t.Fatalf("unknown chat members: %v, %+v", err, unknown)
	}

	finder, err := connectors.Ability[core.ConnectorMailFinder](c, "retrouver_mail", nil)
	if err != nil {
		t.Fatalf("ConnectorMailFinder: %v", err)
	}
	if refs, err := finder.FindMail(ctx, "<id@example.com>"); err != nil || len(refs) != 0 {
		t.Fatalf("FindMail: %v, %v", err, refs)
	}

	mode, err := connectors.Ability[core.ConnectorSendMode](c, "envoi_mode", nil)
	if err != nil {
		t.Fatalf("ConnectorSendMode: %v", err)
	}
	if draftOnly, err := mode.DraftOnly(ctx); err != nil || draftOnly {
		t.Fatalf("DraftOnly: %v, %v", err, draftOnly)
	}
}

func TestDemoNormalizeReaction(t *testing.T) {
	c, err := demo.Open(connectors.Environment{})
	if err != nil {
		t.Fatalf("open demo: %v", err)
	}
	rn, err := connectors.Ability[core.ConnectorReactionNames](c, "valider_reaction", nil)
	if err != nil {
		t.Fatalf("ConnectorReactionNames: %v", err)
	}

	for input, want := range map[string]string{
		"like":      "\U0001F44D",
		" LIKE ":    "\U0001F44D",
		"heart":     "\u2764\ufe0f",
		"laugh":     "\U0001F606",
		"surprised": "\U0001F62E",
		"sad":       "\U0001F622",
		"angry":     "\U0001F620",
		"🎉":         "🎉",
	} {
		got, err := rn.NormalizeReaction(input)
		if err != nil || got != want {
			t.Errorf("NormalizeReaction(%q) = (%q, %v), want (%q, nil)", input, got, err, want)
		}
	}

	for _, bad := range []string{"", "   ", "unknown", "123456789", "🎉a", "🎉 🎉"} {
		if got, err := rn.NormalizeReaction(bad); err == nil {
			t.Errorf("NormalizeReaction(%q) = %q, want error", bad, got)
		} else {
			var ae *core.AppError
			if !errors.As(err, &ae) || ae.Exit() != core.ExitUsage {
				t.Errorf("NormalizeReaction(%q) error = %v, want AppError(ExitUsage)", bad, err)
			}
		}
	}
}
