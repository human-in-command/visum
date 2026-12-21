package m365

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestSearchMailQueryEncodingAndSelect(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		limit        int
		wantTop      string
		wantSearch   string
		wantRawQuery string
	}{
		{
			name:         "simple term with default limit",
			query:        "invoice",
			limit:        0,
			wantTop:      "20",
			wantSearch:   `"invoice"`,
			wantRawQuery: `$search=%22invoice%22&$top=20&$select=` + searchMailFields,
		},
		{
			name:         "quotes and backslashes escaped",
			query:        `from:alex@example.com "Q4\budget"`,
			limit:        15,
			wantTop:      "15",
			wantSearch:   `"from:alex@example.com \"Q4\\budget\""`,
			wantRawQuery: `$search=%22from:alex@example.com%20%5C%22Q4%5C%5Cbudget%5C%22%22&$top=15&$select=` + searchMailFields,
		},
		{
			name:       "plus and ampersand preserved",
			query:      "C++ & Go",
			limit:      5,
			wantTop:    "5",
			wantSearch: `"C++ & Go"`,
		},
		{
			name:       "negative limit clamped to 1",
			query:      "budget",
			limit:      -10,
			wantTop:    "1",
			wantSearch: `"budget"`,
		},
		{
			name:       "excess limit clamped to 100",
			query:      "budget",
			limit:      500,
			wantTop:    "100",
			wantSearch: `"budget"`,
		},
	}

	token := stored(time.Hour)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[]}`)}}
			msgs, err := openAccount(t, provider, &token, nil).SearchMail(context.Background(), tc.query, tc.limit)
			if err != nil {
				t.Fatalf("SearchMail: %v", err)
			}
			if len(msgs) != 0 {
				t.Fatalf("got %d messages, want 0", len(msgs))
			}
			if len(provider.asked) != 1 {
				t.Fatalf("asked %d requests, want 1", len(provider.asked))
			}
			req := provider.asked[0]
			if tc.wantRawQuery != "" && req.query != tc.wantRawQuery {
				t.Errorf("raw query = %q, want %q", req.query, tc.wantRawQuery)
			}
			parsed, err := url.Parse(req.address)
			if err != nil {
				t.Fatalf("parse url: %v", err)
			}
			q := parsed.Query()
			if q.Get("$search") != tc.wantSearch {
				t.Errorf("$search = %q, want %q", q.Get("$search"), tc.wantSearch)
			}
			if q.Get("$top") != tc.wantTop {
				t.Errorf("$top = %q, want %q", q.Get("$top"), tc.wantTop)
			}
			if q.Has("$filter") || q.Has("$orderby") {
				t.Errorf("$search must never be combined with $filter or $orderby: %s", req.query)
			}
			selected := strings.Split(q.Get("$select"), ",")
			if slices.Contains(selected, "body") {
				t.Errorf("$select must omit body: %v", selected)
			}
			if !slices.Contains(selected, "bodyPreview") {
				t.Errorf("$select must include bodyPreview: %v", selected)
			}
		})
	}
}

func TestSearchMailBlankQueryFallback(t *testing.T) {
	token := stored(time.Hour)
	for _, blank := range []string{"", "   \t\n  "} {
		provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[]}`)}}
		msgs, err := openAccount(t, provider, &token, nil).SearchMail(context.Background(), blank, 25)
		if err != nil || len(msgs) != 0 {
			t.Fatalf("got %+v, %v", msgs, err)
		}
		if len(provider.asked) != 1 {
			t.Fatalf("asked %d requests, want 1", len(provider.asked))
		}
		want := "$top=25&$orderby=receivedDateTime%20desc&$select=" + searchMailFields
		if provider.asked[0].query != want {
			t.Errorf("blank query = %q, want %q", provider.asked[0].query, want)
		}
	}
}

func TestSearchMailFilteringAttributionAndPreview(t *testing.T) {
	token := stored(time.Hour)
	searchBody := `{"value":[` +
		`{"id":"kept-other","receivedDateTime":"2026-01-14T10:00:00Z","subject":"Contract","from":{"emailAddress":{"name":"Alex","address":"Alex@Example.com"}},"toRecipients":[{"emailAddress":{"name":"Camille","address":"camille@example.com"}}],"bodyPreview":"Line one\r\n\tLine   two","hasAttachments":true,"conversationId":"conv-1","internetMessageId":"<1@example.com>","inferenceClassification":"focused","isDraft":false,"parentFolderId":"INBOX"},` +
		`{"id":"kept-sent","receivedDateTime":"2026-01-14T09:00:00Z","subject":"Re: Contract","from":{"emailAddress":{"name":"Camille","address":"camille@example.com"}},"bodyPreview":"Sent reply","conversationId":"conv-1","internetMessageId":"<2@example.com>","inferenceClassification":"other","isDraft":false,"parentFolderId":"SENT"},` +
		`{"id":"spoofed-inbox","receivedDateTime":"2026-01-14T08:30:00Z","subject":"Fake","from":{"emailAddress":{"name":"Camille","address":"camille@example.com"}},"bodyPreview":"Not in sent","conversationId":"conv-2","internetMessageId":"<3@example.com>","isDraft":false,"parentFolderId":"INBOX"},` +
		`{"id":"draft-1","receivedDateTime":"2026-01-14T08:00:00Z","subject":"Draft","isDraft":true,"parentFolderId":"DRAFTS"},` +
		`{"id":"junk-sub","receivedDateTime":"2026-01-14T07:00:00Z","subject":"Spam","isDraft":false,"parentFolderId":"JUNK-SUB"},` +
		`{"id":"trash-sub","receivedDateTime":"2026-01-14T06:00:00Z","subject":"Deleted","isDraft":false,"parentFolderId":"TRASH-SUB"}` +
		`]}`
	provider := &microsoft{answers: []reply{
		answer(http.StatusOK, searchBody),
		answer(http.StatusOK, `{"id":"SENT","childFolderCount":0}`),
		answer(http.StatusOK, `{"id":"JUNK","childFolderCount":1}`),
		answer(http.StatusOK, `{"value":[{"id":"JUNK-SUB","childFolderCount":0}]}`),
		answer(http.StatusOK, `{"id":"TRASH","childFolderCount":1}`),
		answer(http.StatusOK, `{"value":[{"id":"TRASH-SUB","childFolderCount":0}]}`),
		answer(http.StatusOK, `{"id":"owner-1","displayName":"Camille","mail":"camille@example.com","userPrincipalName":"camille@example.com"}`),
	}}
	msgs, err := openAccount(t, provider, &token, nil).SearchMail(context.Background(), "contract", 10)
	if err != nil {
		t.Fatalf("SearchMail: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3: %+v", len(msgs), msgs)
	}
	if msgs[0].Ref != "kept-other" || msgs[0].Body != "Line one Line two" || msgs[0].FromOwner ||
		msgs[0].Author.Mail != "alex@example.com" || msgs[0].SourceClass != core.SourceClassPrimary || !msgs[0].HasAttachments {
		t.Errorf("msgs[0] = %+v", msgs[0])
	}
	if msgs[1].Ref != "kept-sent" || !msgs[1].FromOwner || msgs[1].SourceClass != core.SourceClassOther ||
		msgs[1].Body != "Sent reply" {
		t.Errorf("msgs[1] = %+v", msgs[1])
	}
	if msgs[2].Ref != "spoofed-inbox" || msgs[2].FromOwner {
		t.Errorf("inbox mail claiming owner address must not set FromOwner: %+v", msgs[2])
	}
	for _, msg := range msgs {
		if problems := contracttest.NormalizationProblems(msg); len(problems) > 0 {
			t.Errorf("%s normalization problems: %v", msg.Ref, problems)
		}
	}
}

func TestSearchMailRateLimitAndGraphErrors(t *testing.T) {
	token := stored(time.Hour)
	for name, tc := range map[string]struct {
		answers    []reply
		wantCode   string
		wantRemote string
		wantRetry  float64
	}{
		"429 rate limited": {
			answers:    []reply{answer(http.StatusTooManyRequests, `{"error":{"code":"ApplicationThrottled"}}`, "Retry-After", "12")},
			wantCode:   core.CodeRateLimited,
			wantRemote: "ApplicationThrottled",
			wantRetry:  12,
		},
		"400 graph error": {
			answers:    []reply{answer(http.StatusBadRequest, `{"error":{"code":"SearchError","message":"unsupported"}}`)},
			wantCode:   core.CodeExternal,
			wantRemote: "SearchError",
		},
	} {
		t.Run(name, func(t *testing.T) {
			provider := &microsoft{answers: tc.answers}
			_, err := openAccount(t, provider, &token, nil).SearchMail(context.Background(), "invoice", 20)
			failure := failureOf(t, err)
			if failure.Code != tc.wantCode {
				t.Errorf("code = %q, want %q", failure.Code, tc.wantCode)
			}
			if tc.wantRemote != "" && failure.RemoteCode != tc.wantRemote {
				t.Errorf("remoteCode = %q, want %q", failure.RemoteCode, tc.wantRemote)
			}
			if tc.wantRetry > 0 && (failure.RetryAfter == nil || *failure.RetryAfter != tc.wantRetry) {
				t.Errorf("retryAfter = %v, want %v", failure.RetryAfter, tc.wantRetry)
			}
		})
	}

	provider := &microsoft{answers: []reply{
		answer(http.StatusTooManyRequests, `{"error":{"code":"ApplicationThrottled"}}`, "Retry-After", "1"),
		answer(http.StatusOK, `{"value":[]}`),
	}}
	opened := openAccount(t, provider, &token, nil)
	msgs, err := opened.SearchMail(context.Background(), "invoice", 20)
	if err != nil || len(msgs) != 0 || len(opened.pauses) != 1 || opened.pauses[0] != time.Second {
		t.Errorf("429 retry: msgs=%+v err=%v pauses=%v", msgs, err, opened.pauses)
	}
}
