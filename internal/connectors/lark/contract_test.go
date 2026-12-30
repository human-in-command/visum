package lark

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

//go:embed testdata
var recorded embed.FS

const (
	testClientID     = "synthetic-lark-client-id"
	testClientSecret = "synthetic-lark-client-secret"
	testAccessToken  = "synthetic-lark-access-token"
	testRefreshToken = "synthetic-lark-refresh-token"
	testNextAccess   = "synthetic-lark-access-token-2"
	testNextRefresh  = "synthetic-lark-refresh-token-2"
)

func baseSettings() map[string]string {
	return map[string]string{
		settingClientID:     testClientID,
		settingClientSecret: testClientSecret,
		settingSendMode:     directSendValue,
	}
}

func storedToken(ttl time.Duration) core.ConnectorToken {
	return core.ConnectorToken{
		Access:    testAccessToken,
		Refresh:   testRefreshToken,
		ExpiresAt: contracttest.Now.Add(ttl),
		Scope:     strings.Join(requestedScopes(true), " "),
	}
}

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (f stubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponse(status int, payload any) *http.Response {
	raw, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(raw))),
	}
}

func rawResponse(status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func openTestConnector(
	t testing.TB,
	settingsMap map[string]string,
	token *core.ConnectorToken,
	transport http.RoundTripper,
) (*Connector, *contracttest.Tokens) {
	t.Helper()
	encoded, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	var tokens *contracttest.Tokens
	if token != nil {
		tokens = contracttest.NewTokens(Name, *token)
	} else {
		tokens = &contracttest.Tokens{}
	}
	if transport == nil {
		transport = contracttest.NewTape()
	}
	c, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Tokens:    tokens,
		Clock:     contracttest.Clock{},
		Transport: transport,
		Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatalf("open lark connector: %v", err)
	}
	return c.(*Connector), tokens
}

func TestLarkContract(t *testing.T) {
	token := storedToken(time.Hour)
	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseSettings(),
		SecretSettings: []string{settingClientID, settingClientSecret},
		Token:          &token,
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Rights(ctx)
				},
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Contains(rights.Scopes, "im:chat:readonly") {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/owner.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if owner.Name != "Camille Demo" || owner.Mail != "camille.demo@example.test" ||
						!slices.Equal(owner.MessagingIDs, []string{"lk:ou_owner_1"}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/collect.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					if !col.FirstPass || !slices.Equal(col.InitialSections, []string{"chats"}) {
						t.Fatalf("expected first pass chats: first=%t sections=%v", col.FirstPass, col.InitialSections)
					}
					if len(col.Channels) != 2 || len(col.Messages) != 3 {
						t.Fatalf("unexpected counts: channels=%d messages=%d", len(col.Channels), len(col.Messages))
					}
					if col.Messages[0].Ref != "lk:oc_chat_grp_2/om_beta_1" ||
						col.Messages[1].Ref != "lk:oc_chat_grp_1/om_grp_1" ||
						col.Messages[2].Ref != "lk:oc_chat_grp_2/om_beta_2" {
						t.Fatalf("unexpected message order: %+v", col.Messages)
					}
					if col.Messages[1].MentionsOwner == nil || !*col.Messages[1].MentionsOwner {
						t.Fatalf("expected group mention of owner: %+v", col.Messages[1])
					}
					if !col.Messages[2].FromOwner || col.Messages[2].MentionsOwner == nil || *col.Messages[2].MentionsOwner {
						t.Fatalf("unexpected owner message: %+v", col.Messages[2])
					}
				},
			},
			{
				Name: "read chat",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref:   "lk:oc_chat_p2p_1",
						After: "2026-01-15T09:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "lk:oc_chat_p2p_1/om_p2p_2" {
						t.Fatalf("unexpected ReadChat messages: %+v", msgs)
					}
				},
			},
			{
				Name: "read conversation",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorConversations).ReadConversation(ctx, core.ChatQuery{
						Ref:   "lk:oc_chat_p2p_1",
						After: "2026-01-15T09:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "lk:oc_chat_p2p_1/om_p2p_2" {
						t.Fatalf("unexpected ReadConversation messages: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/chat_members.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "lk:oc_chat_grp_1")
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 2 || members[0].MessagingID != "lk:ou_owner_1" || members[1].MessagingID != "lk:ou_alex_1" {
						t.Fatalf("unexpected members: %+v", members)
					}
				},
			},
			{
				Name: "list attachments",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/list_attachments.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ListAttachments(ctx, "lk:oc_chat_p2p_1/om_file_1")
				},
				Check: func(t *testing.T, value any) {
					files := value.([]core.SourceFile)
					if len(files) != 1 || files[0].ID != "file:file_v3_1" || files[0].Name != "report.pdf" {
						t.Fatalf("unexpected attachments: %+v", files)
					}
				},
			},
			{
				Name: "read attachment",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/read_attachment.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{
						MessageRef: "lk:oc_chat_p2p_1/om_file_1",
						FileID:     "file:file_v3_1",
					})
				},
				Check: func(t *testing.T, value any) {
					att := value.(core.AttachmentContent)
					if att.Name != "report.pdf" || att.Type != "application/pdf" || string(att.Content) != "synthetic-pdf-bytes" {
						t.Fatalf("unexpected attachment content: %+v", att)
					}
				},
			},
			{
				Name: "list history chats",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/history_chats.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					chats, truncated, err := c.(core.ConnectorHistoryChats).ListHistoryChats(ctx)
					if err != nil {
						return nil, err
					}
					if truncated {
						t.Fatalf("expected truncated=false")
					}
					return chats, nil
				},
				Check: func(t *testing.T, value any) {
					chats := value.([]core.HistoryChat)
					if len(chats) != 2 || chats[0].Channel.Ref != "lk:oc_chat_grp_2" ||
						chats[0].Channel.Type != core.ChannelTypeGroupChat {
						t.Fatalf("unexpected history chats: %+v", chats)
					}
				},
			},
			{
				Name: "page history chat",
				Tape: contracttest.LoadExchanges(t, recorded, "testdata/history_page.json"),
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorHistoryChats).PageHistoryChat(ctx, "lk:oc_chat_grp_1", "", "2026-01-15T09:00:00Z")
				},
				Check: func(t *testing.T, value any) {
					page := value.(core.HistoryChatPage)
					if len(page.Messages) != 2 || page.Next != "tok_hist_2" || page.Oldest != "2026-01-15T08:00:00Z" {
						t.Fatalf("unexpected history page: %+v", page)
					}
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "lk:oc_chat_p2p_1",
				Tape:      contracttest.LoadExchanges(t, recorded, "testdata/send_chat.json"),
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "lk:oc_chat_p2p_1",
						Body:    "Hello from Visum",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusOK || got.MessageRef != "lk:oc_chat_p2p_1/om_sent_1" {
						t.Fatalf("unexpected write receipt: %+v", got)
					}
				},
			},
		},
	})
}
