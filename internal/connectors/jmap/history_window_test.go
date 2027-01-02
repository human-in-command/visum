package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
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

func TestPageHistoryWindowNotFoundAccepted(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	kept := sampleEmail("kept", "T1", "mb-inbox", end, "Kept")

	t.Run("mixed list and notFound including last id", func(t *testing.T) {
		ex := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{
				{"Email/query", map[string]any{"ids": []string{"kept", "gone"}, "limit": 2}, "q0"},
				{"Email/get", map[string]any{
					"state":    "state",
					"list":     []jmapEmail{kept},
					"notFound": []string{"gone"},
				}, "em0"},
			},
		})
		ex.RequestJSON = historyRequest(t, 0)
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), ex)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil {
			t.Fatal(err)
		}
		if p.Done || p.Next != "1:gone" || len(p.Messages) != 1 || p.Messages[0].Ref != "jmap:kept" {
			t.Fatalf("unexpected page: %+v", p)
		}
		if problems := tape.Problems(); len(problems) != 0 {
			t.Fatalf("unexpected exchanges: %v", problems)
		}
	})

	t.Run("all notFound", func(t *testing.T) {
		ex := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{
				{"Email/query", map[string]any{"ids": []string{"gone1", "gone2"}, "limit": 2}, "q0"},
				{"Email/get", map[string]any{
					"state":    "state",
					"list":     []jmapEmail{},
					"notFound": []string{"gone1", "gone2"},
				}, "em0"},
			},
		})
		ex.RequestJSON = historyRequest(t, 0)
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), ex)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil {
			t.Fatal(err)
		}
		if p.Done || p.Next != "1:gone2" || len(p.Messages) != 0 || p.Oldest != "" {
			t.Fatalf("unexpected page: %+v", p)
		}
		if problems := tape.Problems(); len(problems) != 0 {
			t.Fatalf("unexpected exchanges: %v", problems)
		}
	})
}

func TestValidateHistoryPageRejectsWithCounts(t *testing.T) {
	a := sampleEmail("a", "T1", "mb-inbox", "2026-01-01T12:00:00Z", "A")
	cases := []struct {
		name string
		page emailPage
		want string
	}{
		{
			name: "missing id not in notFound",
			page: emailPage{ids: []string{"a", "b"}, emails: []jmapEmail{a}, last: true},
			want: "ids=2 emails=1 not_found=0 last=true",
		},
		{
			name: "duplicate in notFound",
			page: emailPage{ids: []string{"a", "b"}, emails: []jmapEmail{}, notFound: []string{"a", "a"}, last: false},
			want: "ids=2 emails=0 not_found=2 last=false",
		},
		{
			name: "overlap between list and notFound",
			page: emailPage{ids: []string{"a", "b"}, emails: []jmapEmail{a}, notFound: []string{"a"}, last: true},
			want: "ids=2 emails=1 not_found=1 last=true",
		},
		{
			name: "unknown id in notFound",
			page: emailPage{ids: []string{"a", "b"}, emails: []jmapEmail{a}, notFound: []string{"unknown"}, last: false},
			want: "ids=2 emails=1 not_found=1 last=false",
		},
		{
			name: "extra id in notFound",
			page: emailPage{ids: []string{"a"}, emails: []jmapEmail{a}, notFound: []string{"b"}, last: true},
			want: "ids=1 emails=1 not_found=1 last=true",
		},
		{
			name: "duplicate in list",
			page: emailPage{ids: []string{"a", "b"}, emails: []jmapEmail{a, a}, last: true},
			want: "ids=2 emails=2 not_found=0 last=true",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateHistoryPage(tc.page)
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestPageHistoryWindowStopsWhenOldestPrecedesStart(t *testing.T) {
	const start = "2026-01-01T00:00:00Z"
	const end = "2026-01-02T00:00:00Z"
	inside := sampleEmail("inside", "T1", "mb-inbox", "2026-01-01T12:00:00Z", "Inside")
	beforeStart := sampleEmail("older", "T2", "mb-inbox", "2025-12-31T23:59:59Z", "Older")

	t.Run("stops when oldest is before start on non-last page", func(t *testing.T) {
		ex := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{
				{"Email/query", map[string]any{"ids": []string{"inside", "older"}, "limit": 2}, "q0"},
				{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{inside, beforeStart}}, "em0"},
			},
		})
		ex.RequestJSON = historyRequest(t, 0)
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), ex)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil {
			t.Fatal(err)
		}
		if !p.Done || p.Next != "" || len(p.Messages) != 1 || p.Messages[0].Ref != "jmap:inside" {
			t.Fatalf("expected stopped page with only inside mail, got %+v", p)
		}
		if problems := tape.Problems(); len(problems) != 0 {
			t.Fatalf("unexpected exchanges: %v", problems)
		}
	})

	t.Run("continues when all emails are at or after start on non-last page", func(t *testing.T) {
		atStart := sampleEmail("at-start", "T2", "mb-inbox", start, "At start")
		ex := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
			"methodResponses": [][]any{
				{"Email/query", map[string]any{"ids": []string{"inside", "at-start"}, "limit": 2}, "q0"},
				{"Email/get", map[string]any{"state": "state", "list": []jmapEmail{inside, atStart}}, "em0"},
			},
		})
		ex.RequestJSON = historyRequest(t, 0)
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), ex)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		p, err := c.PageHistoryWindow(context.Background(), mailGapChannel, start, end, "")
		if err != nil {
			t.Fatal(err)
		}
		if p.Done || p.Next == "" || len(p.Messages) != 2 {
			t.Fatalf("expected continuing page, got %+v", p)
		}
		if problems := tape.Problems(); len(problems) != 0 {
			t.Fatalf("unexpected exchanges: %v", problems)
		}
	})
}
