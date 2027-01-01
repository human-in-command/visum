package slack

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func contractGet(path, query string, body string) contracttest.Exchange {
	return contracttest.Exchange{
		Method: http.MethodGet,
		URL:    testAPIURL + "/" + path + query,
		Status: http.StatusOK,
		JSON:   json.RawMessage(body),
	}
}

func TestSlackContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:    Name,
		Factory: Open,
		Settings: map[string]string{
			settingURL:      testAPIURL,
			settingToken:    testToken,
			settingSendMode: directSendValue,
		},
		SecretSettings: []string{settingToken},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Rights(ctx)
				},
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Contains(rights.Scopes, "slack:read") || !slices.Contains(rights.Scopes, "slack:write") {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Tape: []contracttest.Exchange{
					contractGet("auth.test", "", `{"ok":true,"user_id":"U_OWNER","user":"camille"}`),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if owner.Name != "camille" || !slices.Equal(owner.MessagingIDs, []string{"sl:U_OWNER"}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Tape: []contracttest.Exchange{
					contractGet("auth.test", "", `{"ok":true,"user_id":"U_OWNER","user":"camille"}`),
					contractGet("users.conversations",
						"?types=public_channel,private_channel,mpim,im&exclude_archived=true&limit=200",
						`{"ok":true,"channels":[{"id":"C_1","name":"project","is_channel":true}],"response_metadata":{"next_cursor":""}}`),
					contractGet("conversations.history", "?channel=C_1&limit=100",
						`{"ok":true,"messages":[{"type":"message","ts":"1768464000.000100","user":"U_ALEX","text":"Ping <@U_OWNER>"}],"has_more":false}`),
					contractGet("users.info", "?user=U_ALEX", testAlexUser),
					contractGet("users.info", "?user=U_OWNER", testOwnerInfo),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					if len(col.Channels) != 1 || len(col.Messages) != 1 {
						t.Fatalf("unexpected counts: channels=%d messages=%d", len(col.Channels), len(col.Messages))
					}
					if col.Messages[0].MentionsOwner == nil || !*col.Messages[0].MentionsOwner {
						t.Fatalf("expected MentionsOwner=true: %+v", col.Messages[0])
					}
				},
			},
			{
				Name: "read chat",
				Tape: []contracttest.Exchange{
					contractGet("auth.test", "", `{"ok":true,"user_id":"U_OWNER","user":"camille"}`),
					contractGet("conversations.info", "?channel=C_1", `{"ok":true,"channel":{"id":"C_1","name":"project","is_channel":true}}`),
					contractGet("conversations.history", "?channel=C_1&limit=20&oldest=1768464000.000000&latest=1768555800.000000",
						`{"ok":true,"messages":[{"ts":"1768464060.000000","user":"U_ALEX","text":"Update"}],"has_more":false}`),
					contractGet("users.info", "?user=U_ALEX", testAlexUser),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref:   "sl:C_1",
						After: "2026-01-15T08:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "sl:C_1:1768464060.000000" {
						t.Fatalf("unexpected ReadChat: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Tape: []contracttest.Exchange{
					contractGet("conversations.members", "?channel=C_1&limit=200",
						`{"ok":true,"members":["U_OWNER","U_ALEX"],"response_metadata":{"next_cursor":""}}`),
					contractGet("users.info", "?user=U_OWNER", testOwnerInfo),
					contractGet("users.info", "?user=U_ALEX", testAlexUser),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "sl:C_1")
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 2 || members[0].MessagingID != "sl:U_OWNER" {
						t.Fatalf("unexpected members: %+v", members)
					}
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "sl:C_1",
				Tape: []contracttest.Exchange{
					{
						Method:      http.MethodPost,
						URL:         testAPIURL + "/chat.postMessage",
						RequestJSON: json.RawMessage(`{"channel":"C_1","text":"Hello from Visum"}`),
						Status:      http.StatusOK,
						JSON:        json.RawMessage(`{"ok":true,"channel":"C_1","ts":"1768464200.000400"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "sl:C_1",
						Body:    "Hello from Visum",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusOK || got.MessageRef != "sl:C_1:1768464200.000400" {
						t.Fatalf("unexpected write receipt: %+v", got)
					}
				},
			},
			{
				Name:      "send thread reply",
				Action:    core.PreflightActionMessage,
				TargetRef: "sl:C_1:1768464000.000100",
				Tape: []contracttest.Exchange{
					{
						Method:      http.MethodPost,
						URL:         testAPIURL + "/chat.postMessage",
						RequestJSON: json.RawMessage(`{"channel":"C_1","text":"Thread reply","thread_ts":"1768464000.000100"}`),
						Status:      http.StatusOK,
						JSON:        json.RawMessage(`{"ok":true,"channel":"C_1","ts":"1768464300.000500"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "sl:C_1:1768464000.000100",
						Body:    "Thread reply",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.MessageRef != "sl:C_1:1768464300.000500" {
						t.Fatalf("unexpected thread write receipt: %+v", got)
					}
				},
			},
		},
	})
}
