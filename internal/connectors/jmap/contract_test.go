package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const (
	testToken      = "synthetic-jmap-bearer-token-123456"
	testSessionURL = "https://api.fastmail.com/jmap/session"
	testAPIURL     = "https://api.fastmail.com/jmap/api/"
	testDownload   = "https://api.fastmail.com/jmap/download/{accountId}/{blobId}/{name}?type={type}"
	testUpload     = "https://api.fastmail.com/jmap/upload/{accountId}/"
)

func baseTestSettings(direct bool) map[string]string {
	m := map[string]string{
		settingToken:      testToken,
		settingSessionURL: testSessionURL,
		settingFromEmail:  "camille.demo@example.test",
	}
	if direct {
		m[settingSend] = "direct"
	}
	return m
}

func openTestConnector(
	t testing.TB,
	settingsMap map[string]string,
	transport http.RoundTripper,
) (*Connector, *contracttest.Tape) {
	t.Helper()
	raw, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	var tape *contracttest.Tape
	if tVal, ok := transport.(*contracttest.Tape); ok {
		tape = tVal
	}
	c, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(raw)},
		Clock:     contracttest.Clock{},
		Transport: transport,
		Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return c.(*Connector), tape
}

func jsonEx(method, url string, commits bool, payload any) contracttest.Exchange {
	raw, _ := json.Marshal(payload)
	return contracttest.Exchange{
		Method:  method,
		URL:     url,
		Status:  http.StatusOK,
		Header:  map[string]string{"Content-Type": "application/json"},
		JSON:    raw,
		Commits: commits,
	}
}

func sessionExchange() contracttest.Exchange {
	return jsonEx(http.MethodGet, testSessionURL, false, map[string]any{
		"capabilities": map[string]any{urnCore: map[string]any{}, urnMail: map[string]any{}, urnSubmission: map[string]any{}},
		"primaryAccounts": map[string]string{
			urnMail:       "acc-1",
			urnSubmission: "acc-1",
		},
		"username":    "camille.demo@example.test",
		"apiUrl":      testAPIURL,
		"downloadUrl": testDownload,
		"uploadUrl":   testUpload,
	})
}

func mailboxExchange() contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Mailbox/get", map[string]any{
				"list": []map[string]any{
					{"id": "mb-inbox", "name": "Inbox", "role": "inbox"},
					{"id": "mb-drafts", "name": "Drafts", "role": "drafts"},
					{"id": "mb-sent", "name": "Sent", "role": "sent"},
					{"id": "mb-junk", "name": "Junk", "role": "junk"},
				},
			}, "mb0"},
		},
	})
}

func identityExchange() contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Identity/get", map[string]any{
				"list": []map[string]any{
					{"id": "id-1", "name": "Camille Demo", "email": "camille.demo@example.test"},
				},
			}, "id0"},
		},
	})
}

func queryAndGetExchange(state string, emails []jmapEmail) contracttest.Exchange {
	ids := make([]string, len(emails))
	for i, em := range emails {
		ids[i] = em.ID
	}
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": ids}, "q0"},
			{"Email/get", map[string]any{"state": state, "list": emails}, "em0"},
		},
	})
}

func changesExchange(newState string, created, updated []string) contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/changes", map[string]any{"newState": newState, "created": created, "updated": updated}, "chg0"},
		},
	})
}

func getEmailsExchange(state string, emails []jmapEmail) contracttest.Exchange {
	return jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/get", map[string]any{"state": state, "list": emails}, "em0"},
		},
	})
}

func sampleEmail(id, threadID, mailboxID, receivedAt, subject string) jmapEmail {
	return jmapEmail{
		ID:         id,
		BlobID:     "blob-" + id,
		ThreadID:   threadID,
		MailboxIDs: map[string]bool{mailboxID: true},
		Keywords:   map[string]bool{"$seen": true},
		ReceivedAt: receivedAt,
		MessageID:  []string{"<" + id + "@example.test>"},
		From:       []jmapAddress{{Name: "Alex", Email: "alex@example.test"}},
		To:         []jmapAddress{{Name: "Camille Demo", Email: "camille.demo@example.test"}},
		Subject:    subject,
		TextBody:   []jmapBodyPart{{PartID: "t1", Type: "text/plain"}},
		BodyValues: map[string]jmapBodyValue{"t1": {Value: "Body of " + subject}},
	}
}

func TestJMAPContract(t *testing.T) {
	em1 := sampleEmail("M1", "T1", "mb-inbox", "2026-01-15T09:00:00Z", "Quote")
	em1.Attachments = []jmapBodyPart{{BlobID: "B1", Name: "quote.pdf", Type: "application/pdf", Size: 5}}
	draftCreate := jmapEmail{
		ID:         "D1",
		ThreadID:   "T-D1",
		MailboxIDs: map[string]bool{"mb-drafts": true},
		Keywords:   map[string]bool{"$draft": true, "$seen": true},
		From:       []jmapAddress{{Email: "camille.demo@example.test"}},
		To:         []jmapAddress{{Email: "alex@example.test"}},
		Subject:    "Plan",
		Attachments: []jmapBodyPart{
			{BlobID: "B-UP", Name: "plan.txt", Type: "text/plain", Size: 5},
		},
	}
	ownerDraft := jmapEmail{
		ID:         "D-OWN",
		MailboxIDs: map[string]bool{"mb-drafts": true},
		From:       []jmapAddress{{Email: "camille.demo@example.test"}},
		To:         []jmapAddress{{Email: "camille.demo@example.test"}},
		Subject:    "Report",
	}

	contracttest.Run(t, contracttest.Suite{
		Name:           Name,
		Factory:        Open,
		Settings:       baseTestSettings(true),
		SecretSettings: []string{settingToken},
		Reads: []contracttest.ReadCase{
			{
				Name: "rights",
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Rights(ctx) },
				Check: func(t *testing.T, v any) {
					r := v.(core.ConnectorRights)
					if !r.Valid || !slices.Contains(r.Scopes, "jmap:send") {
						t.Fatalf("unexpected rights: %+v", r)
					}
				},
			},
			{
				Name: "owner",
				Tape: []contracttest.Exchange{sessionExchange(), identityExchange()},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.Owner(ctx) },
				Check: func(t *testing.T, v any) {
					o := v.(core.SourceAccount)
					if o.Mail != "camille.demo@example.test" || o.Name != "Camille Demo" {
						t.Fatalf("unexpected owner: %+v", o)
					}
				},
			},
			{
				Name: "collect",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					mailboxExchange(),
					identityExchange(),
					queryAndGetExchange("s1", []jmapEmail{em1}),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
				},
			},
			{
				Name: "read mail",
				Tape: []contracttest.Exchange{sessionExchange(), mailboxExchange(), getEmailsExchange("s1", []jmapEmail{em1}), identityExchange()},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ReadMail(ctx, "jmap:M1") },
			},
			{
				Name: "read conversation",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					mailboxExchange(),
					identityExchange(),
					jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
						"methodResponses": [][]any{
							{"Thread/get", map[string]any{"list": []map[string]any{{"id": "T1", "emailIds": []string{"M1"}}}}, "th0"},
						},
					}),
					getEmailsExchange("s1", []jmapEmail{em1}),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorConversations).ReadConversation(ctx, core.ChatQuery{Ref: "jmap:thread:T1"})
				},
			},
			{
				Name: "search mail",
				Tape: []contracttest.Exchange{sessionExchange(), mailboxExchange(), queryAndGetExchange("s1", []jmapEmail{em1}), identityExchange()},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorMailSearch).SearchMail(ctx, "Quote", 10)
				},
			},
			{
				Name: "find mail",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
						"methodResponses": [][]any{{"Email/query", map[string]any{"ids": []string{"M1"}}, "q0"}},
					}),
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.(core.ConnectorMailFinder).FindMail(ctx, "<M1@example.test>")
				},
			},
			{
				Name: "list attachments",
				Tape: []contracttest.Exchange{sessionExchange(), getEmailsExchange("s1", []jmapEmail{em1})},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) { return c.ListAttachments(ctx, "jmap:M1") },
			},
			{
				Name: "read attachment",
				Tape: []contracttest.Exchange{
					sessionExchange(),
					getEmailsExchange("s1", []jmapEmail{em1}),
					{
						Method: http.MethodGet,
						URL:    "https://api.fastmail.com/jmap/download/acc-1/B1/quote.pdf?type=application%2Fpdf",
						Status: http.StatusOK,
						Header: map[string]string{"Content-Type": "application/pdf"},
						Text:   "hello",
					},
				},
				Call: func(ctx context.Context, c core.ConnectorRead) (any, error) {
					return c.ReadAttachment(ctx, core.AttachmentQuery{MessageRef: "jmap:M1", FileID: "B1"})
				},
			},
		},
		Writes: []contracttest.WriteCase{
			{
				Name:      "send owner mail",
				Action:    core.PreflightActionMail,
				TargetRef: core.WriteOwnerMailRef,
				Tape: []contracttest.Exchange{
					sessionExchange(),
					identityExchange(),
					mailboxExchange(),
					identityExchange(),
					jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
						"methodResponses": [][]any{{"Email/set", map[string]any{"created": map[string]any{"d0": map[string]any{"id": "D-OWN"}}}, "s0"}},
					}),
					getEmailsExchange("s1", []jmapEmail{ownerDraft}),
					jsonEx(http.MethodPost, testAPIURL, true, map[string]any{
						"methodResponses": [][]any{{"EmailSubmission/set", map[string]any{"created": map[string]any{"sub0": map[string]any{"id": "S1"}}}, "sub0"}},
					}),
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorWrite).SendOwnerMail(ctx, auth, core.OwnerMailWrite{Subject: "Report", Text: "Done"})
				},
			},
			{
				Name:      "write mail direct",
				Action:    core.PreflightActionMail,
				TargetRef: core.WriteMailRef(core.MailCreate),
				Tape: []contracttest.Exchange{
					sessionExchange(),
					mailboxExchange(),
					identityExchange(),
					identityExchange(),
					jsonEx(http.MethodPost, "https://api.fastmail.com/jmap/upload/acc-1/", false, map[string]any{"blobId": "B-UP"}),
					jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
						"methodResponses": [][]any{{"Email/set", map[string]any{"created": map[string]any{"d0": map[string]any{"id": "D1"}}}, "s0"}},
					}),
					getEmailsExchange("s1", []jmapEmail{draftCreate}),
					jsonEx(http.MethodPost, testAPIURL, true, map[string]any{
						"methodResponses": [][]any{{"EmailSubmission/set", map[string]any{"created": map[string]any{"sub0": map[string]any{"id": "S2"}}}, "sub0"}},
					}),
				},
				Call: func(ctx context.Context, c core.ConnectorRead, auth core.WriteAuthorization) (any, error) {
					return c.(core.ConnectorMailWrite).WriteMail(ctx, auth, core.MailWrite{
						Operation:  core.MailCreate,
						Subject:    "Plan",
						HTMLBody:   "<p>Plan</p>",
						Recipients: core.MailRecipients{To: []string{"alex@example.test"}},
						Files:      []core.OutgoingFile{{Name: "plan.txt", Type: "text/plain", Content: []byte("hello")}},
					})
				},
			},
		},
	})
}
