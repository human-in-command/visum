package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
)

func TestPageHistoryWindowBounds(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	draft := sampleEmail("draft", "D", "mb-drafts", end, "Draft")
	draft.Keywords["$draft"] = true
	junk := sampleEmail("junk", "J", "mb-junk", start, "Junk")
	e := queryAndGetExchange("state", []jmapEmail{
		sampleEmail("last", "T", "mb-inbox", end, "Last"),
		draft,
		junk,
		sampleEmail("first", "T", "mb-inbox", start, "First"),
	})
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), e)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Messages) != 2 || p.Messages[0].Ref != "jmap:last" || p.Messages[1].Ref != "jmap:first" || len(p.Channels) != 1 || !p.Done || p.Next != "" || p.Oldest != start {
		t.Fatalf("unexpected page %+v", p)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}

func TestPageHistoryWindowPagesAndFailure(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	firstEmail := sampleEmail("last", "T1", "mb-inbox", end, "Last")
	first := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": []string{"last"}, "limit": 1}, "q0"},
			{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{firstEmail}}, "em0"},
		},
	})
	first.RequestJSON = historyRequest(t, 0)
	secondEmail := sampleEmail("first", "T2", "mb-inbox", start, "First")
	second := queryAndGetExchange("state", []jmapEmail{secondEmail})
	second.RequestJSON = historyRequest(t, 1)
	for _, fail := range []bool{false, true} {
		next := second
		if fail {
			next = jmapErrorExchange("serverFail", "unavailable", "q0")
		}
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), first, mailboxExchange(), next)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil || p.Done || p.Next != "1" || len(p.Messages) != 1 {
			t.Fatalf("first page: %+v; %v", p, err)
		}
		p, err = c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, p.Next)
		if fail {
			if err == nil || p.Done {
				t.Fatalf("failed page: %+v; %v", p, err)
			}
		} else if err != nil || !p.Done || p.Next != "" || len(p.Messages) != 1 || p.Messages[0].Ref != "jmap:first" {
			t.Fatalf("second page: %+v; %v", p, err)
		}
		if problems := tape.Problems(); len(problems) != 0 {
			t.Fatalf("unexpected exchanges: %v", problems)
		}
	}
}

func historyRequest(t *testing.T, pos int) json.RawMessage {
	t.Helper()
	var request struct {
		Using []string `json:"using"`
		Calls [][]any  `json:"methodCalls"`
	}
	if err := json.Unmarshal(pageRequest(t, pos, defaultCollectLimit), &request); err != nil {
		t.Fatal(err)
	}
	request.Calls[0][1].(map[string]any)["filter"] = map[string]any{"after": "2026-01-01T00:00:00Z", "before": "2026-01-02T00:00:01Z"}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPageHistoryWindowInvalidInputs(t *testing.T) {
	for _, tc := range []struct{ folder, start, end, cursor string }{
		{"bad", "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", ""},
		{mailGapChannel, "bad", "2026-01-02T00:00:00Z", ""},
		{mailGapChannel, "2026-01-01T00:00:00Z", "bad", ""},
		{mailGapChannel, "2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z", ""},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "-1"},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "invalid"},
	} {
		tape := contracttest.NewTape()
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), tc.folder, tc.start, tc.end, tc.cursor)
		if err == nil || p.Done || len(tape.Problems()) != 0 {
			t.Fatalf("unexpected input result: %+v %+v %v", tc, p, err)
		}
	}
}

func TestPageHistoryWindowUnreadableMail(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	e := queryAndGetExchange("state", []jmapEmail{sampleEmail("invalid", "T", "mb-inbox", "bad date", "Message")})
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), e)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
	if err == nil || p.Done {
		t.Fatalf("unreadable receivedAt: %+v; %v", p, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}
