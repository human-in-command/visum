package m365

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

type thing struct {
	ID string `json:"id"`
}

func identifiers(things []thing) string {
	ids := make([]string, len(things))
	for i, one := range things {
		ids[i] = one.ID
	}
	return strings.Join(ids, " ")
}

const renewedAnswer = `{"access_token":"` + secondAccess + `","refresh_token":"` + secondRefresh + `","expires_in":3600}`

func TestARefusedTokenIsRenewedOnce(t *testing.T) {
	valid := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusUnauthorized, `{}`),
		answer(http.StatusOK, renewedAnswer), answer(http.StatusOK, `{"id":"a"}`)}}
	opened := openAccount(t, provider, &valid, application())
	var got thing
	if err := opened.graph.get(context.Background(), "/me/things/a", nil, &got); err != nil || got.ID != "a" {
		t.Fatalf("got %q, %v", got.ID, err)
	}
	credentials := []string{}
	for _, request := range provider.asked {
		credentials = append(credentials, request.credential)
	}
	if !slices.Equal(credentials, []string{"Bearer " + firstAccess, "", "Bearer " + secondAccess}) {
		t.Error("the read is not sent again with the new token")
	}
	if opened.token(t).Refresh != secondRefresh {
		t.Error("the new refresh token is lost")
	}

	provider = &microsoft{answers: []reply{answer(http.StatusUnauthorized, `{}`),
		answer(http.StatusOK, renewedAnswer), answer(http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken"}}`)}}
	err := openAccount(t, provider, &valid, application()).graph.get(context.Background(), "/me/things/a", nil, &got)
	if failure := failureOf(t, err); failure.Code != core.CodeAuthRequired || failure.RemoteCode != "InvalidAuthenticationToken" {
		t.Errorf("%s %s", failure.Code, failure.RemoteCode)
	}
	if len(provider.asked) != 3 {
		t.Errorf("%d requests: a token refused twice is not renewed again", len(provider.asked))
	}
}

func TestPagesAreFollowed(t *testing.T) {
	valid := stored(time.Hour)
	tape := contracttest.NewTape(contracttest.LoadExchanges(t, recorded, "testdata/pages.json")...)
	graph := openAccount(t, tape, &valid, nil).graph
	things, truncated, err := getPages[thing](context.Background(), graph, "/me/things?$top=2", 5, nil)
	if err != nil || truncated || identifiers(things) != "a b c" {
		t.Errorf("got %q truncated=%t err=%v", identifiers(things), truncated, err)
	}
	if problems := tape.Problems(); len(problems) != 0 {
		t.Error(problems)
	}

	first := contracttest.LoadExchanges(t, recorded, "testdata/pages.json")[:1]
	graph = openAccount(t, contracttest.NewTape(first...), &valid, nil).graph
	things, truncated, err = getPages[thing](context.Background(), graph, "/me/things?$top=2", 1, nil)
	if err != nil || !truncated || identifiers(things) != "a b" {
		t.Errorf("at the limit: got %q truncated=%t err=%v", identifiers(things), truncated, err)
	}
}

func TestAnAnswerThatIsNotAListIsNeverAnEmptyPage(t *testing.T) {
	valid := stored(time.Hour)
	for _, body := range []string{``, `{}`, `{"value":null}`, `{"value":{}}`, `[]`, `<html>`} {
		provider := &microsoft{answers: []reply{answer(http.StatusOK, body)}}
		things, _, err := getPages[thing](context.Background(), openAccount(t, provider, &valid, nil).graph, "/me/things", 5, nil)
		if err == nil {
			t.Errorf("%q is read as %d things", body, len(things))
			continue
		}
		_ = failureOf(t, err)
	}
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[]}`)}}
	things, _, err := getPages[thing](context.Background(), openAccount(t, provider, &valid, nil).graph, "/me/things", 5, nil)
	if err != nil || things == nil || len(things) != 0 {
		t.Errorf("an empty list: %v %v", things, err)
	}
}

// TestTheTokenGoesToGraphAlone: a next page is an address the answer chose.
func TestTheTokenGoesToGraphAlone(t *testing.T) {
	valid := stored(time.Hour)
	for _, next := range []string{"https://graph.microsoft.com.example.com/v1.0/me", "https://example.com/v1.0/me",
		"http://graph.microsoft.com/v1.0/me", "http://localhost/v1.0/me", "https://user:pass@graph.microsoft.com/v1.0/me", "v1.0/me"} {
		provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[],"@odata.nextLink":"`+next+`"}`)}}
		_, _, err := getPages[thing](context.Background(), openAccount(t, provider, &valid, nil).graph, "/me/things", 5, nil)
		if err == nil || len(provider.asked) != 1 {
			t.Errorf("%s: err=%v, %d requests", next, err, len(provider.asked))
		}
	}
}

func TestTheQueryIsSentAsItIsWritten(t *testing.T) {
	valid := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"value":[]}`)}}
	query := "$expand=lastMessagePreview,members&$top=50"
	if _, _, err := getPage[thing](context.Background(), openAccount(t, provider, &valid, nil).graph, "/me/chats?"+query, nil); err != nil {
		t.Fatal(err)
	}
	if provider.asked[0].query != query {
		t.Errorf("got %s", provider.asked[0].query)
	}
}

func TestAThrottledReadWaitsOnceOrStepsBack(t *testing.T) {
	valid := stored(time.Hour)
	throttled := func(after string) reply {
		return answer(http.StatusTooManyRequests, `{"error":{"code":"TooManyRequests"}}`, "Retry-After", after)
	}
	for name, c := range map[string]struct {
		answers []reply
		pauses  []time.Duration
		after   float64 // the delay told by the failure, 0 for a success
	}{
		"a short delay": {[]reply{throttled("5"), answer(http.StatusOK, `{"id":"a"}`)}, []time.Duration{5 * time.Second}, 0},
		"a second 429":  {[]reply{throttled("5"), throttled("7")}, []time.Duration{5 * time.Second}, 7},
		"a long delay":  {[]reply{throttled("120")}, nil, 120},
	} {
		provider := &microsoft{answers: c.answers}
		opened := openAccount(t, provider, &valid, nil)
		var got thing
		err := opened.graph.get(context.Background(), "/me/things/a", nil, &got)
		if !slices.Equal(opened.pauses, c.pauses) || len(provider.asked) != len(c.answers) {
			t.Errorf("%s: pauses %v, %d requests", name, opened.pauses, len(provider.asked))
		}
		if c.after == 0 {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		failure := failureOf(t, err)
		if failure.Code != core.CodeRateLimited || failure.RetryAfter == nil || *failure.RetryAfter != c.after {
			t.Errorf("%s: %s, delay lost or wrong", name, failure.Code)
		}
	}
}

func TestAGraphFailureGivesItsCodeAndNotItsSentence(t *testing.T) {
	valid := stored(time.Hour)
	for name, c := range map[string]struct{ body, remote, told string }{
		"a code":                        {`{"error":{"code":"ErrorItemNotFound","message":"private words"}}`, "ErrorItemNotFound", "(ErrorItemNotFound)"},
		"an inner code":                 {`{"error":{"code":"Forbidden","message":"private words","innerError":{"code":"AclCheckFailed"}}}`, "Forbidden", "(Forbidden, AclCheckFailed)"},
		"a missing privilege":           {`{"error":{"code":"Forbidden","message":"InsufficientPrivileges - private words"}}`, "Forbidden", "(Forbidden, InsufficientPrivileges)"},
		"a missing privilege as a code": {`{"error":{"code":"InsufficientPrivileges","message":"InsufficientPrivileges"}}`, "InsufficientPrivileges", "(InsufficientPrivileges)"},
		"a sentence as a code":          {`{"error":{"code":"private words"}}`, "", ""},
		"another shape":                 {`{"error":"private words"}`, "", ""},
		"no JSON":                       {`private words`, "", ""},
	} {
		provider := &microsoft{answers: []reply{answer(http.StatusForbidden, c.body)}}
		var got thing
		err := openAccount(t, provider, &valid, nil).graph.get(context.Background(), "/me/things/a?$select=id", nil, &got)
		failure := failureOf(t, err)
		if failure.Status != http.StatusForbidden || failure.Code != core.CodeExternal || failure.RemoteCode != c.remote ||
			!strings.HasSuffix(failure.Reason, c.told) {
			t.Errorf("%s: %d %s %q, %q", name, failure.Status, failure.Code, failure.RemoteCode, failure.Reason)
		}
		if strings.Contains(failure.Reason, "private") || strings.Contains(failure.Reason, "$select") {
			t.Errorf("%s: the reason quotes too much: %q", name, failure.Reason)
		}
	}
}

func TestIdentifiersInAPath(t *testing.T) {
	for id, want := range map[string]string{
		"19:abc_def@unq.gbl.spaces": "19:abc_def@unq.gbl.spaces",
		"AAMk-/+=":                  "AAMk-%2F%2B%3D",
		"a b?c#d&e":                 "a%20b%3Fc%23d%26e",
		"../me":                     "..%2Fme",
	} {
		if got := escapeID(id); got != want {
			t.Errorf("%q: got %q, want %q", id, got, want)
		}
	}
}
