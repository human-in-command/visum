package bluesky

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func sessionExchange() contracttest.Exchange {
	return contracttest.Exchange{
		Method:      http.MethodPost,
		URL:         testBaseURL + "/xrpc/" + createSessionNSID,
		RequestJSON: json.RawMessage(`{"identifier":"` + testHandle + `","password":"` + testAppPassword + `"}`),
		Status:      http.StatusOK,
		JSON:        json.RawMessage(`{"accessJwt":"` + testAccessJWT + `","refreshJwt":"` + testRefreshJWT + `","handle":"` + testHandle + `","did":"` + testOwnerDID + `","email":"camille@example.test"}`),
	}
}

func TestBlueskyContract(t *testing.T) {
	contracttest.Run(t, contracttest.Suite{
		Name:    Name,
		Factory: Open,
		Settings: map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
			settingSendMode:    directSendValue,
		},
		SecretSettings: []string{settingAppPassword},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Rights(ctx)
				},
				Check: func(t *testing.T, value any) {
					rights := value.(core.ConnectorRights)
					if !rights.Valid || !slices.Contains(rights.Scopes, "bluesky:read") || !slices.Contains(rights.Scopes, "bluesky:write") {
						t.Fatalf("unexpected rights: %+v", rights)
					}
				},
			},
			{
				Name: "owner",
				Tape: []contracttest.Exchange{sessionExchange()},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Owner(ctx)
				},
				Check: func(t *testing.T, value any) {
					owner := value.(core.SourceAccount)
					if owner.Name != testHandle || owner.Mail != "camille@example.test" ||
						!slices.Equal(owner.MessagingIDs, []string{"bsky:" + testOwnerDID}) {
						t.Fatalf("unexpected owner: %+v", owner)
					}
				},
			},
			{
				Name: "collect",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + listConvosNSID + "?limit=50",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"convos":[{"id":"c_1","rev":"r_1","members":[{"did":"` + testOwnerDID + `","handle":"` + testHandle + `"},{"did":"` + testPeerDID + `","handle":"alex.example.test","displayName":"Alex"}]}]}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + getMessagesNSID + "?convoId=c_1&limit=50",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"messages":[{"$type":"` + messageViewType + `","id":"m_1","rev":"r_1","text":"Hello","sentAt":"2026-01-15T08:00:00Z","sender":{"did":"` + testPeerDID + `"}}]}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + getLogNSID,
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"cursor":"r_1","logs":[]}`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
				},
				Check: func(t *testing.T, value any) {
					col := value.(core.Collection)
					if len(col.Channels) != 1 || len(col.Messages) != 1 || !col.FirstPass {
						t.Fatalf("unexpected collection: %+v", col)
					}
				},
			},
			{
				Name: "read chat",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + getConvoNSID + "?convoId=c_1",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"convo":{"id":"c_1","members":[{"did":"` + testOwnerDID + `","handle":"` + testHandle + `"},{"did":"` + testPeerDID + `","handle":"alex.example.test"}]}}`),
					},
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + getMessagesNSID + "?convoId=c_1&limit=20",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"messages":[{"$type":"` + messageViewType + `","id":"m_2","text":"Update","sentAt":"2026-01-15T08:05:00Z","sender":{"did":"` + testPeerDID + `"}}]}`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadChat(ctx, core.ChatQuery{
						Ref:   "bsky:c_1",
						After: "2026-01-15T08:00:00Z",
						Limit: 20,
					})
				},
				Check: func(t *testing.T, value any) {
					msgs := value.([]core.SourceMessage)
					if len(msgs) != 1 || msgs[0].Ref != "bsky:c_1:m_2" {
						t.Fatalf("unexpected ReadChat: %+v", msgs)
					}
				},
			},
			{
				Name: "chat members",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					{
						Method: http.MethodGet,
						URL:    testBaseURL + "/xrpc/" + getConvoNSID + "?convoId=c_1",
						Status: http.StatusOK,
						JSON:   json.RawMessage(`{"convo":{"id":"c_1","members":[{"did":"` + testOwnerDID + `","handle":"` + testHandle + `"},{"did":"` + testPeerDID + `","handle":"alex.example.test","displayName":"Alex"}]}}`),
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ChatMembers(ctx, "bsky:c_1")
				},
				Check: func(t *testing.T, value any) {
					members := value.([]core.SourcePerson)
					if len(members) != 2 || members[0].MessagingID != "bsky:"+testOwnerDID {
						t.Fatalf("unexpected members: %+v", members)
					}
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send chat",
				Action:    core.PreflightActionMessage,
				TargetRef: "bsky:c_1",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					{
						Method:      http.MethodPost,
						URL:         testBaseURL + "/xrpc/" + sendMessageNSID,
						RequestJSON: json.RawMessage(`{"convoId":"c_1","message":{"text":"Hello from Visum"}}`),
						Status:      http.StatusOK,
						JSON:        json.RawMessage(`{"id":"m_sent_1"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "bsky:c_1",
						Body:    "Hello from Visum",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusOK || got.MessageRef != "bsky:c_1:m_sent_1" {
						t.Fatalf("unexpected write receipt: %+v", got)
					}
				},
			},
			{
				Name:      "send reply",
				Action:    core.PreflightActionMessage,
				TargetRef: "bsky:c_1:m_root",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					{
						Method:      http.MethodPost,
						URL:         testBaseURL + "/xrpc/" + sendMessageNSID,
						RequestJSON: json.RawMessage(`{"convoId":"c_1","message":{"text":"Reply from Visum","replyTo":{"messageId":"m_root"}}}`),
						Status:      http.StatusOK,
						JSON:        json.RawMessage(`{"id":"m_sent_2"}`),
						Commits:     true,
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendChat(ctx, auth, core.ChatMessageWrite{
						ChatRef: "bsky:c_1:m_root",
						Body:    "Reply from Visum",
					})
				},
				Check: func(t *testing.T, receipt any) {
					got := receipt.(core.WriteReceipt)
					if got.Status != http.StatusOK || got.MessageRef != "bsky:c_1:m_sent_2" {
						t.Fatalf("unexpected reply write receipt: %+v", got)
					}
				},
			},
		},
	})
}
