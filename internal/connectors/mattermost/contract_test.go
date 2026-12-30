package mattermost

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestMattermostContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:    Name,
		Factory: Open,
		Settings: map[string]string{
			settingURL:      testBaseURL,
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
					if !rights.Valid || !slices.Contains(rights.Scopes, "mattermost:read") || !slices.Contains(rights.Scopes, "mattermost:write") {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Tape: []contracttest.Exchange{
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users/me",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"id":"u_owner","username":"camille","email":"camille@example.test","first_name":"Camille","last_name":"Demo"}`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if owner.Name != "Camille Demo" || owner.Mail != "camille@example.test" ||
						!slices.Equal(owner.MessagingIDs, []string{"mm:u_owner"}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Tape: []contracttest.Exchange{
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users/me",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"id":"u_owner","username":"camille","email":"camille@example.test","first_name":"Camille","last_name":"Demo"}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users/me/channels",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`[{"id":"ch_1","type":"G","display_name":"Project"}]`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/channels/ch_1/posts?per_page=60",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"order":["p_1"],"posts":{"p_1":{"id":"p_1","create_at":1768464000000,"update_at":1768464000000,"user_id":"u_alex","channel_id":"ch_1","message":"Ping @camille"}}}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users?in_channel=ch_1&page=0&per_page=100",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`[{"id":"u_owner","username":"camille"},{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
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
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users/me",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"id":"u_owner","username":"camille"}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/channels/ch_1",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"id":"ch_1","type":"D","name":"u_owner__u_alex"}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/channels/ch_1/posts?since=1768464000000",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"order":["p_2"],"posts":{"p_2":{"id":"p_2","create_at":1768464060000,"update_at":1768464060000,"user_id":"u_alex","channel_id":"ch_1","message":"Update"}}}`),
					},
					{
						Method:      http.MethodPost,
						URL:         testBaseURL + "/api/v4/users/ids",
						RequestJSON: json.RawMessage(`["u_alex"]`),
						Status:      http.StatusOK,
						JSON:        json.RawMessage(`[{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref:   "mm:ch_1",
						After: "2026-01-15T08:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "mm:ch_1:p_2" {
						t.Fatalf("unexpected ReadChat: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Tape: []contracttest.Exchange{
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/api/v4/users?in_channel=ch_1&page=0&per_page=100",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`[{"id":"u_owner","username":"camille"},{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "mm:ch_1")
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 2 || members[0].MessagingID != "mm:u_owner" {
						t.Fatalf("unexpected members: %+v", members)
					}
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "mm:ch_1",
				Tape: []contracttest.Exchange{
					{
						Method:      http.MethodPost,
						URL:         testBaseURL + "/api/v4/posts",
						RequestJSON: json.RawMessage(`{"channel_id":"ch_1","message":"Hello from Visum"}`),
						Status:      http.StatusCreated,
						JSON:        json.RawMessage(`{"id":"p_sent_1"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "mm:ch_1",
						Body:    "Hello from Visum",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusCreated || got.MessageRef != "mm:ch_1:p_sent_1" {
						t.Fatalf("unexpected write receipt: %+v", got)
					}
				},
			},
			{
				Name:      "send thread reply",
				Action:    core.PreflightActionMessage,
				TargetRef: "mm:ch_1:p_root",
				Tape: []contracttest.Exchange{
					{
						Method:      http.MethodPost,
						URL:         testBaseURL + "/api/v4/posts",
						RequestJSON: json.RawMessage(`{"channel_id":"ch_1","message":"Thread reply","root_id":"p_root"}`),
						Status:      http.StatusCreated,
						JSON:        json.RawMessage(`{"id":"p_sent_2"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "mm:ch_1:p_root",
						Body:    "Thread reply",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusCreated || got.MessageRef != "mm:ch_1:p_sent_2" {
						t.Fatalf("unexpected thread write receipt: %+v", got)
					}
				},
			},
		},
	})
}
