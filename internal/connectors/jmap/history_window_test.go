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
	second := queryAndGetExchange("state", []jmapEmail{firstEmail, secondEmail})
	second.RequestJSON = historyRequestWithLimit(t, 0, defaultCollectLimit+1)
	for _, fail := range []bool{false, true} {
		next := second
		if fail {
			next = jmapErrorExchange("serverFail", "unavailable", "q0")
		}
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), first, mailboxExchange(), next)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil || p.Done || p.Next != "0:last" || len(p.Messages) != 1 {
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
	return historyRequestWithLimit(t, pos, defaultCollectLimit)
}

func TestPageHistoryWindowInvalidInputs(t *testing.T) {
	for _, tc := range []struct{ folder, start, end, cursor string }{
		{"bad", "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", ""},
		{mailGapChannel, "bad", "2026-01-02T00:00:00Z", ""},
		{mailGapChannel, "2026-01-01T00:00:00Z", "bad", ""},
		{mailGapChannel, "2026-01-02T00:00:00Z", "2026-01-01T00:00:00Z", ""},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "-1"},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "invalid"},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "-1:id"},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "1:"},
		{mailGapChannel, "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z", "99999999999999999999999:id"},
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

func TestPageHistoryWindowRestartsAfterDeletion(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	a := sampleEmail("a", "T1", "mb-inbox", end, "A")
	b := sampleEmail("b", "T2", "mb-inbox", "2026-01-01T18:00:00Z", "B")
	cMail := sampleEmail("c", "T3", "mb-inbox", "2026-01-01T12:00:00Z", "C")
	d := sampleEmail("d", "T4", "mb-inbox", start, "D")
	first := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": []string{"a", "b"}, "limit": 2}, "q0"},
			{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{a, b}}, "em0"},
		},
	})
	first.RequestJSON = historyRequest(t, 0)
	shifted := queryAndGetExchange("state2", []jmapEmail{cMail, d})
	shifted.RequestJSON = historyRequestWithLimit(t, 1, defaultCollectLimit+1)
	restart := queryAndGetExchange("state2", []jmapEmail{b, cMail, d})
	restart.RequestJSON = historyRequest(t, 0)
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), first, mailboxExchange(), shifted, restart)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
	if err != nil || p.Done || p.Next != "1:b" || len(p.Messages) != 2 {
		t.Fatalf("first page: %+v; %v", p, err)
	}
	p, err = c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, p.Next)
	if err != nil || !p.Done || p.Next != "" || len(p.Messages) != 3 ||
		p.Messages[0].Ref != "jmap:b" || p.Messages[1].Ref != "jmap:c" || p.Messages[2].Ref != "jmap:d" {
		t.Fatalf("restarted page: %+v; %v", p, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}

func historyRequestWithLimit(t *testing.T, pos, limit int) json.RawMessage {
	t.Helper()
	var request struct {
		Using []string `json:"using"`
		Calls [][]any  `json:"methodCalls"`
	}
	if err := json.Unmarshal(pageRequest(t, pos, limit), &request); err != nil {
		t.Fatal(err)
	}
	request.Calls[0][1].(map[string]any)["filter"] = map[string]any{"after": "2026-01-01T00:00:00Z", "before": "2026-01-02T00:00:01Z"}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPageHistoryWindowRestartsWhenAnchorIsGone(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	empty := queryAndGetExchange("state2", []jmapEmail{})
	empty.RequestJSON = historyRequestWithLimit(t, 5, defaultCollectLimit+1)
	mail := sampleEmail("unread", "T", "mb-inbox", start, "Unread")
	restart := queryAndGetExchange("state2", []jmapEmail{mail})
	restart.RequestJSON = historyRequest(t, 0)
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), empty, restart)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "5:gone")
	if err != nil || !p.Done || p.Next != "" || len(p.Messages) != 1 || p.Messages[0].Ref != "jmap:unread" {
		t.Fatalf("restarted page after deleted anchor: %+v; %v", p, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}

func TestPageHistoryWindowPreservesFilteredAnchor(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	draft := sampleEmail("draft", "T1", "mb-drafts", end, "Draft")
	draft.Keywords["$draft"] = true
	junk := sampleEmail("junk", "T2", "mb-junk", start, "Junk")
	first := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": []string{"draft"}, "limit": 1}, "q0"},
			{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{draft}}, "em0"},
		},
	})
	first.RequestJSON = historyRequest(t, 0)
	second := queryAndGetExchange("state", []jmapEmail{draft, junk})
	second.RequestJSON = historyRequestWithLimit(t, 0, defaultCollectLimit+1)
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), first, mailboxExchange(), second)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
	if err != nil || p.Done || p.Next != "0:draft" || len(p.Messages) != 0 || p.Oldest != end {
		t.Fatalf("filtered first page: %+v; %v", p, err)
	}
	p, err = c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, p.Next)
	if err != nil || !p.Done || p.Next != "" || len(p.Messages) != 0 || p.Oldest != start {
		t.Fatalf("filtered second page: %+v; %v", p, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}

func TestPageHistoryWindowRejectsNonAdvancingAnchor(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	email := sampleEmail("anchor", "T", "mb-inbox", end, "Anchor")
	e := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": []string{"anchor"}, "limit": 1}, "q0"},
			{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{email}}, "em0"},
		},
	})
	e.RequestJSON = historyRequestWithLimit(t, 0, defaultCollectLimit+1)
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), e)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "0:anchor")
	if err == nil || p.Done {
		t.Fatalf("non-advancing page: %+v; %v", p, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
}
