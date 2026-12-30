// Invented mails only: no real data in tests.

package m365

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestReadMailBodyAsksTheBodyAlone(t *testing.T) {
	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusOK, `{"id":"m1","body":{"contentType":"html","content":"<p>Hi</p>"}}`)}}
	body, err := openAccount(t, provider, &token, nil).ReadMailBody(context.Background(), "m1")
	if err != nil || body != (core.MailBody{ContentType: "html", Content: "<p>Hi</p>"}) {
		t.Fatalf("got %+v, %v", body, err)
	}
	if len(provider.asked) != 1 || provider.asked[0].method != http.MethodGet ||
		!strings.HasSuffix(provider.asked[0].address, "/me/messages/m1?$select=id,body") {
		t.Errorf("asked %+v", provider.asked)
	}
}

func TestReadMailBodyOfAMovedMailIsStale(t *testing.T) {
	token := stored(time.Hour)
	provider := &microsoft{answers: []reply{answer(http.StatusNotFound, `{"error":{"code":"ErrorItemNotFound"}}`)}}
	_, err := openAccount(t, provider, &token, nil).ReadMailBody(context.Background(), "moved")
	if !failureOf(t, err).StaleReference {
		t.Errorf("got %+v", err)
	}
}

func TestDecideMailBody(t *testing.T) {
	list := graphBody{ContentType: "html", Content: "<p>Hello</p><ul><li>one</li><li>two</li></ul>"}
	image := graphBody{ContentType: "html", Content: `<p>see <img src="cid:plan"></p><p>here</p>`}
	cases := map[string]struct {
		stored   string
		body     graphBody
		decision string
		text     string
	}{
		"same text":             {"Hi there", graphBody{ContentType: "html", Content: "<p>Hi there</p>"}, core.RefetchUnchanged, ""},
		"structure only":        {"Hello one two", list, core.RefetchRewritten, "Hello\n- one\n- two"},
		"content changed":       {"Hello one three", list, core.RefetchModified, ""},
		"without image mark":    {"see here", image, core.RefetchRewritten, "see\nhere"},
		"with image mark":       {"see [image 1] here", image, core.RefetchRewritten, "see [image 1]\nhere"},
		"plain text":            {"a - b", graphBody{ContentType: "text", Content: "a\r\n- b"}, core.RefetchRewritten, "a\n- b"},
		"no body at the source": {"Hello", graphBody{}, core.RefetchModified, ""},
	}
	for name, c := range cases {
		decision, text := decideMailBody(c.stored, c.body)
		if decision != c.decision || text != c.text {
			t.Errorf("%s: got %s %q", name, decision, text)
		}
	}
}

func TestWalkRefetchBodiesOverTheConnector(t *testing.T) {
	token := stored(time.Hour)
	found := func(content string) reply {
		return answer(http.StatusOK, `{"id":"m","body":{"contentType":"html","content":"`+content+`"}}`)
	}
	provider := &microsoft{answers: []reply{found("<p>a</p><p>b</p>"), found("<p>same</p>"), found("<p>other</p>"),
		answer(http.StatusNotFound, `{}`), answer(http.StatusForbidden, `{}`)}}
	connector := openAccount(t, provider, &token, nil)
	chosen := []core.RefetchBodyLine{{ID: 1, Ref: "m1", Body: "a b"}, {ID: 2, Ref: "m2", Body: "same"},
		{ID: 3, Ref: "m3", Body: "before"}, {ID: 4, Ref: "m4", Body: "gone"}, {ID: 5, Ref: "m5", Body: "shut"}}
	var tally core.RefetchTally
	var written []core.RefetchBodyBatch
	core.WalkRefetchBodies(chosen,
		func(ref string) (core.MailBody, error) { return connector.ReadMailBody(context.Background(), ref) },
		connector.DecideMailBody, &tally,
		func(batch []core.RefetchBodyBatch) { written = append(written, batch...) }, func(time.Duration) {})
	if tally.Rewritten != 1 || tally.Unchanged != 1 || tally.ModifiedAtSource != 1 || tally.Missing != 1 ||
		tally.Errors != 1 || tally.Failures[0].Status != http.StatusForbidden || tally.Stop != "" {
		t.Errorf("tally %+v", tally)
	}
	if len(written) != 1 || written[0] != (core.RefetchBodyBatch{Body: "a\nb", ID: 1, Previous: "a b"}) {
		t.Errorf("written %+v", written)
	}
}

func TestReadMailBodyRefusesAReplyWithoutABody(t *testing.T) {
	for _, payload := range []string{`{"id":"msg-1"}`, `{"id":"msg-1","body":null}`} {
		token := stored(time.Hour)
		provider := &microsoft{answers: []reply{answer(http.StatusOK, payload)}}
		_, err := openAccount(t, provider, &token, nil).ReadMailBody(context.Background(), "msg-1")
		if failureOf(t, err).Status != http.StatusOK {
			t.Errorf("%s: got %+v", payload, err)
		}
	}
}
