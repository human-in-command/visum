package jmap

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestReadConversationWindow(t *testing.T) {
	const first = "2026-06-01T10:00:00Z"
	const middle = "2026-06-01T10:30:00Z"
	const last = "2026-06-01T11:00:00Z"
	const offset = "2026-06-01T12:00:00+02:00"
	const thread = "jmap:thread:T1"
	const single = "jmap:mail:M2"
	for _, tc := range []struct {
		query core.ChatQuery
		want  []string
	}{
		{core.ChatQuery{Ref: thread, Limit: 2}, []string{"jmap:M2", "jmap:M3"}},
		{core.ChatQuery{Ref: thread, After: first}, []string{"jmap:M2", "jmap:M3"}},
		{core.ChatQuery{Ref: thread, After: offset}, []string{"jmap:M2", "jmap:M3"}},
		{core.ChatQuery{Ref: thread, Until: middle, Limit: 1}, []string{"jmap:M2"}},
		{core.ChatQuery{Ref: single, After: offset, Until: middle}, []string{"jmap:M2"}},
		{core.ChatQuery{Ref: single, Until: first}, nil},
		{core.ChatQuery{Ref: single, After: middle}, nil},
	} {
		exchanges := []contracttest.Exchange{sessionExchange(), mailboxExchange(), identityExchange()}
		emails := []jmapEmail{sampleEmail("M2", "", "mb-inbox", middle, "Middle")}
		if tc.query.Ref == thread {
			exchanges = append(exchanges, jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
				"methodResponses": [][]any{
					{"Thread/get", map[string]any{"list": []map[string]any{{"id": "T1", "emailIds": []string{"M1", "M2", "M3"}}}}, "th0"},
				},
			}))
			emails = []jmapEmail{
				sampleEmail("M3", "T1", "mb-inbox", last, "Last"),
				sampleEmail("M1", "T1", "mb-inbox", first, "First"),
				sampleEmail("M2", "T1", "mb-inbox", middle, "Middle"),
			}
		}
		tape := contracttest.NewTape(append(exchanges, getEmailsExchange("s1", emails))...)
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		messages, err := c.ReadConversation(context.Background(), tc.query)
		if err != nil {
			t.Fatal(err)
		}
		var refs []string
		for _, msg := range messages {
			refs = append(refs, msg.Ref)
		}
		if !slices.Equal(refs, tc.want) {
			t.Errorf("ReadConversation(%+v) = %v, want %v", tc.query, refs, tc.want)
		}
	}
}

func excludedReadEmails() []jmapEmail {
	const at = "2026-06-01T10:00:00Z"
	normal := sampleEmail("M1", "T1", "mb-inbox", at, "Normal")
	draft := sampleEmail("D1", "T1", "mb-inbox", "2026-06-01T11:00:00Z", "Draft")
	draft.Keywords["$draft"] = true
	junk := sampleEmail("J1", "T1", "mb-junk", "2026-06-01T12:00:00Z", "Junk")
	mixed := sampleEmail("J2", "T1", "mb-junk", "2026-06-01T13:00:00Z", "Mixed")
	mixed.MailboxIDs["mb-inbox"] = true
	return []jmapEmail{normal, draft, junk, mixed}
}

func TestReadConversationDiscardsBeforeLimit(t *testing.T) {
	emails := excludedReadEmails()
	thread := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{{"Thread/get", map[string]any{"list": []map[string]any{{"id": "T1", "emailIds": []string{"M1", "D1", "J1", "J2"}}}}, "th0"}},
	})
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), thread, getEmailsExchange("s1", emails))
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	got, err := c.ReadConversation(context.Background(), core.ChatQuery{Ref: "jmap:thread:T1", Limit: 1})
	if err != nil || len(got) != 1 || got[0].Ref != "jmap:M1" || len(tape.Problems()) != 0 {
		t.Fatalf("conversation: %v %v %v", got, err, tape.Problems())
	}
	for _, em := range emails[1:] {
		em.ThreadID = ""
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), identityExchange(), getEmailsExchange("s1", []jmapEmail{em}))
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		got, err := c.ReadConversation(context.Background(), core.ChatQuery{Ref: "jmap:mail:" + em.ID})
		if err != nil || len(got) != 0 || len(tape.Problems()) != 0 {
			t.Errorf("fallback %s: %v %v %v", em.ID, got, err, tape.Problems())
		}
	}
}

func TestSearchMailDiscardedResponse(t *testing.T) {
	tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), queryAndGetExchange("s1", excludedReadEmails()), identityExchange())
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	got, err := c.SearchMail(context.Background(), "Quote", 4)
	if err != nil || len(got) != 1 || got[0].Ref != "jmap:M1" || len(tape.Problems()) != 0 {
		t.Fatalf("search: %v %v %v", got, err, tape.Problems())
	}
}

func TestSearchMailDiscardedQuery(t *testing.T) {
	for _, text := range []string{"Quote", ""} {
		var req struct {
			Using       []string `json:"using"`
			MethodCalls [][]any  `json:"methodCalls"`
		}
		if err := json.Unmarshal(pageRequest(t, 0, 4), &req); err != nil {
			t.Fatal(err)
		}
		condition := map[string]any{"notKeyword": "$draft"}
		if text != "" {
			condition["text"] = text
		}
		req.MethodCalls[0][1].(map[string]any)["filter"] = map[string]any{"operator": "AND", "conditions": []any{condition, map[string]any{"operator": "NOT", "conditions": []any{map[string]any{"inMailbox": "mb-junk"}}}}}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		exchange := queryAndGetExchange("s1", excludedReadEmails()[:1])
		exchange.RequestJSON = raw
		tape := contracttest.NewTape(sessionExchange(), mailboxExchange(), exchange, identityExchange())
		c, _ := openTestConnector(t, baseTestSettings(false), tape)
		got, err := c.SearchMail(context.Background(), text, 4)
		if err != nil || len(got) != 1 || got[0].Ref != "jmap:M1" || len(tape.Problems()) != 0 {
			t.Errorf("query %q: %v %v %v", text, got, err, tape.Problems())
		}
	}
}

func TestFindMailExcludesDrafts(t *testing.T) {
	exchange := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{"methodResponses": [][]any{{"Email/query", map[string]any{"ids": []string{"M1"}}, "q0"}}})
	request := map[string]any{"using": []string{urnCore, urnMail}, "methodCalls": [][]any{{"Email/query", map[string]any{"accountId": "acc-1", "filter": map[string]any{"header": []string{"Message-ID", "<M1@example.test>"}, "notKeyword": "$draft"}}, "q0"}}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	exchange.RequestJSON = raw
	tape := contracttest.NewTape(sessionExchange(), exchange)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	got, err := c.FindMail(context.Background(), " <M1@example.test> ")
	if err != nil || !slices.Equal(got, []string{"jmap:M1"}) || len(tape.Problems()) != 0 {
		t.Fatalf("find: %v %v %v", got, err, tape.Problems())
	}
}

func TestSearchMailFilterMultipleJunkRoles(t *testing.T) {
	for _, tc := range []struct {
		roles map[string]string
		want  string
	}{
		{map[string]string{"in": "inbox"}, `{"notKeyword":"$draft"}`},
		{map[string]string{"z": "junk", "a": "junk", "in": "inbox"}, `{"conditions":[{"notKeyword":"$draft"},{"conditions":[{"inMailbox":"a"}],"operator":"NOT"},{"conditions":[{"inMailbox":"z"}],"operator":"NOT"}],"operator":"AND"}`},
	} {
		got, err := json.Marshal(searchMailFilter("  ", tc.roles))
		if err != nil || string(got) != tc.want {
			t.Errorf("filter=%s want=%s err=%v", got, tc.want, err)
		}
	}
}
