package jmap

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func resumedCursors(t *testing.T, seen, junk []string) core.ConnectorCursors {
	t.Helper()
	cursors := core.ConnectorCursors{}
	for key, value := range map[string]any{
		"mails_reprise":      resumeCursor{AccountID: "acc-1", EmailState: "state-1"},
		"mails_vus":          seen,
		"mails_indesirables": junk,
	} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("marshal %s: %v", key, err)
		}
		cursors[key] = raw
	}
	return cursors
}

func collectResumed(t *testing.T, cursors core.ConnectorCursors, limit int, exchanges ...contracttest.Exchange) core.Collection {
	t.Helper()
	tape := contracttest.NewTape(append([]contracttest.Exchange{sessionExchange(), mailboxExchange(), identityExchange()}, exchanges...)...)
	c, _ := openTestConnector(t, baseTestSettings(false), tape)
	col, err := c.Collect(context.Background(), core.CollectRequest{
		Cursors: cursors, MailLimit: limit, Now: core.ToUTCISO(contracttest.Now),
	})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if problems := tape.Problems(); len(problems) > 0 {
		t.Fatalf("unexpected exchanges: %v", problems)
	}
	return col
}

func pageEmail(n int) jmapEmail {
	at := contracttest.Now.Add(-time.Duration(n) * time.Minute)
	return sampleEmail(fmt.Sprintf("N%d", n), fmt.Sprintf("T%d", n), "mb-inbox", core.ToUTCISO(at), "New")
}

func messageRefs(col core.Collection) []string {
	refs := make([]string, len(col.Messages))
	for i, message := range col.Messages {
		refs[i] = message.Ref
	}
	return refs
}

func savedState(t *testing.T, col core.Collection) string {
	t.Helper()
	return parseResumeCursor(col.Cursors["mails_reprise"]).EmailState
}

func pageRequest(t *testing.T, position, limit int) json.RawMessage {
	t.Helper()
	query := map[string]any{
		"accountId": "acc-1",
		"sort":      []map[string]any{{"property": "receivedAt", "isAscending": false}},
		"limit":     limit,
	}
	if position > 0 {
		query["position"] = position
	}
	raw, err := json.Marshal(map[string]any{
		"using": []string{urnCore, urnMail},
		"methodCalls": [][]any{
			{"Email/query", query, "q0"},
			{"Email/get", map[string]any{
				"accountId":           "acc-1",
				"#ids":                map[string]any{"resultOf": "q0", "name": "Email/query", "path": "/ids"},
				"properties":          emailFetchProperties,
				"fetchTextBodyValues": true,
				"fetchHTMLBodyValues": true,
			}, "em0"},
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return raw
}

func TestCollectExpiredStatePagesBackToASeenMail(t *testing.T) {
	seen := pageEmail(4)
	seen.Keywords = map[string]bool{}
	first := queryAndGetExchange("state-2", []jmapEmail{pageEmail(0), pageEmail(1)})
	first.RequestJSON = pageRequest(t, 0, 2)
	second := queryAndGetExchange("state-3", []jmapEmail{pageEmail(1), pageEmail(2)})
	second.RequestJSON = pageRequest(t, 2, 2)
	third := queryAndGetExchange("state-4", []jmapEmail{pageEmail(3), seen})
	third.RequestJSON = pageRequest(t, 4, 2)
	col := collectResumed(t, resumedCursors(t, []string{"jmap:N4"}, nil), 2,
		jmapErrorExchange("cannotCalculateChanges", "expired", "chg0"), first, second, third)
	if got := messageRefs(col); !slices.Equal(got, []string{"jmap:N3", "jmap:N2", "jmap:N1", "jmap:N0"}) {
		t.Fatalf("unexpected messages: %v", got)
	}
	if len(col.Gaps) != 0 {
		t.Fatalf("no mail was skipped, got gaps %+v", col.Gaps)
	}
	if got := savedState(t, col); got != "state-2" {
		t.Fatalf("expected the state of the first page, got %q", got)
	}
	last := col.ReadStates[len(col.ReadStates)-1]
	if last.MessageRef != "jmap:N4" || !last.Unread {
		t.Fatalf("expected the read state of the seen mail, got %+v", last)
	}
}

func TestCollectExpiredStateStopsAtTheEndOfTheMailbox(t *testing.T) {
	clamped := jsonEx(http.MethodPost, testAPIURL, false, map[string]any{
		"methodResponses": [][]any{
			{"Email/query", map[string]any{"ids": []string{"N0"}, "limit": 1}, "q0"},
			{"Email/get", map[string]any{"state": "state-2", "list": []jmapEmail{pageEmail(0)}}, "em0"},
		},
	})
	col := collectResumed(t, resumedCursors(t, nil, nil), 2,
		jmapErrorExchange("cannotCalculateChanges", "expired", "chg0"),
		clamped,
		queryAndGetExchange("state-2", []jmapEmail{pageEmail(1)}),
	)
	if got := messageRefs(col); !slices.Equal(got, []string{"jmap:N1", "jmap:N0"}) {
		t.Fatalf("unexpected messages: %v", got)
	}
	if len(col.Gaps) != 0 {
		t.Fatalf("the whole mailbox was read, got gaps %+v", col.Gaps)
	}
}

func TestCollectExpiredStateRecordsAGapAtThePageCap(t *testing.T) {
	exchanges := []contracttest.Exchange{jmapErrorExchange("cannotCalculateChanges", "expired", "chg0")}
	for n := range maxExpiredPages {
		exchanges = append(exchanges, queryAndGetExchange("state-2", []jmapEmail{pageEmail(n)}))
	}
	col := collectResumed(t, resumedCursors(t, []string{"jmap:OLD"}, nil), 1, exchanges...)
	if len(col.Messages) != maxExpiredPages {
		t.Fatalf("expected %d messages, got %d", maxExpiredPages, len(col.Messages))
	}
	want := core.CollectionGap{Channel: "mails", To: pageEmail(maxExpiredPages - 1).ReceivedAt, Reason: core.GapPageLimit}
	if !slices.Equal(col.Gaps, []core.CollectionGap{want}) {
		t.Fatalf("gaps %+v, want %+v", col.Gaps, want)
	}
}

func TestCollectRefreshesTheReadStateOfASeenMail(t *testing.T) {
	unread := sampleEmail("M1", "T1", "mb-archive", "2025-06-01T09:00:00Z", "Known")
	unread.Keywords = map[string]bool{}
	read := sampleEmail("M2", "T2", "mb-inbox", "2026-01-15T09:00:00Z", "Known")
	col := collectResumed(t, resumedCursors(t, []string{"jmap:M1", "jmap:M2"}, nil), 0,
		changesExchange("state-2", nil, []string{"M1", "M2"}),
		getEmailsExchange("state-2", []jmapEmail{unread, read}),
	)
	if len(col.Messages) != 0 || len(col.Channels) != 0 {
		t.Fatalf("a seen mail was collected again: %+v", col.Messages)
	}
	if len(col.ReadStates) != 2 {
		t.Fatalf("expected 2 read states, got %+v", col.ReadStates)
	}
	first, second := col.ReadStates[0], col.ReadStates[1]
	if first.MessageRef != "jmap:M1" || first.ChannelRef != "jmap:thread:T1" || !first.Unread || first.Read == nil || *first.Read {
		t.Fatalf("expected M1 unread, got %+v", first)
	}
	if second.MessageRef != "jmap:M2" || second.Unread || second.Read == nil || !*second.Read {
		t.Fatalf("expected M2 read, got %+v", second)
	}
}

func TestCollectKeepsOnlyNewlyArrivedMailsAmongUpdated(t *testing.T) {
	const recent, old = "2026-01-15T09:00:00Z", "2025-06-01T09:00:00Z"
	draft := sampleEmail("DRAFT", "T7", "mb-inbox", recent, "Draft")
	draft.Keywords["$draft"] = true
	emails := []jmapEmail{
		sampleEmail("ARCHIVED", "T1", "mb-archive", recent, "Archived"),
		sampleEmail("OLDINBOX", "T2", "mb-inbox", old, "Old"),
		sampleEmail("RECENT", "T3", "mb-inbox", recent, "Recent"),
		sampleEmail("SENT", "T4", "mb-sent", recent, "Sent"),
		sampleEmail("RESCUED", "T5", "mb-inbox", old, "Out of junk"),
		sampleEmail("JUNK", "T6", "mb-junk", recent, "Junk"),
		draft,
		sampleEmail("CREATED", "T8", "mb-archive", old, "Created"),
	}
	updated := make([]string, len(emails))
	for i, email := range emails {
		updated[i] = email.ID
	}
	col := collectResumed(t, resumedCursors(t, nil, []string{"jmap:RESCUED"}), 0,
		changesExchange("state-2", []string{"CREATED"}, updated),
		getEmailsExchange("state-2", emails),
	)
	got := messageRefs(col)
	slices.Sort(got)
	if !slices.Equal(got, []string{"jmap:CREATED", "jmap:RECENT", "jmap:RESCUED", "jmap:SENT"}) {
		t.Fatalf("unexpected messages: %v", got)
	}
	if junk := decodeStringCursor(col.Cursors["mails_indesirables"]); !slices.Contains(junk, "jmap:JUNK") {
		t.Fatalf("expected the junk mail to be remembered, got %v", junk)
	}
	if savedState(t, col) != "state-2" {
		t.Fatalf("expected the new state to be saved")
	}
}
