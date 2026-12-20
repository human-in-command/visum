// The double of Teams: fixed answers by address, and a long chat in memory.

package m365

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const chatList = "/me/chats?$expand=lastMessagePreview,members&$top=50"

var theOwner = core.SourceAccount{Name: "Owner", Mail: ownAddress, Addresses: []string{ownAddress}, AccountID: "owner-1"}

// teams answers each address of Graph with what it holds, and 404 for the others.
type teams struct {
	answers map[string]reply
	asked   []sent
}

func (d *teams) RoundTrip(request *http.Request) (*http.Response, error) {
	address := strings.TrimPrefix(request.URL.String(), graphRoot)
	given, known := d.answers[address]
	switch {
	case known:
	case address == ownerPath:
		given = answer(http.StatusOK, `{"id":"owner-1","displayName":"Owner","mail":"`+ownAddress+`"}`)
	case address == chatList:
		given = list()
	default:
		given = answer(http.StatusNotFound, `{}`)
	}
	one := &microsoft{answers: []reply{given}}
	response, err := one.RoundTrip(request)
	d.asked = append(d.asked, one.asked...)
	return response, err
}

// addresses are the paths asked, the identity and the list of the chats left out.
func (d *teams) addresses() []string {
	out := []string{}
	for _, one := range d.asked {
		address := strings.TrimPrefix(one.address, graphRoot)
		if address != ownerPath && address != chatList {
			out = append(out, address)
		}
	}
	return out
}

func list(items ...string) reply {
	return answer(http.StatusOK, `{"value":[`+strings.Join(items, ",")+`]}`)
}

// post is a message of Graph. Each extra is a field, `"name":value`.
func post(id, at string, extra ...string) string {
	fields := append([]string{fmt.Sprintf(`"id":%q,"createdDateTime":%q,"messageType":"message"`, id, at),
		`"from":{"user":{"id":"other-1","displayName":"Alex"}}`, `"body":{"contentType":"text","content":"t"}`}, extra...)
	return "{" + strings.Join(fields, ",") + "}"
}

func openTeams(t *testing.T, transport http.RoundTripper) *account {
	t.Helper()
	token := stored(time.Hour)
	return openAccount(t, transport, &token, nil)
}

// readSection runs one section alone, on a connector just opened.
func readSection(t *testing.T, transport http.RoundTripper, request core.CollectRequest,
	read func(context.Context, *pass, *core.Collection) (bool, error)) (core.Collection, bool, error) {
	t.Helper()
	if request.Now == "" {
		request.Now = core.ToUTCISO(contracttest.Now)
	}
	found := emptyCollection()
	initial, err := read(context.Background(), &pass{Connector: openTeams(t, transport).Connector, request: request, owner: theOwner}, &found)
	return found, initial, err
}

func refsOf(messages []core.SourceMessage) []string {
	refs := []string{}
	for _, message := range messages {
		refs = append(refs, message.Ref)
	}
	return refs
}

func expectRefs(t *testing.T, messages []core.SourceMessage, want ...string) {
	t.Helper()
	if got := refsOf(messages); !slices.Equal(got, want) {
		t.Errorf("got the messages %v, want %v", got, want)
	}
}

func expectCursor(t *testing.T, cursors core.ConnectorCursors, name, want string) {
	t.Helper()
	if got := string(cursors[name]); got != want {
		t.Errorf("the cursor %s is %s, want %s", name, got, want)
	}
}

// longChat is a chat of so many messages, one a second, that every reference reaches. The list shows it as "c".
type longChat struct {
	count   int
	refuses int // the status given to a read of its messages, 0 to answer it
	asked   int
}

const beforeLongChat = "2026-11-02T10:00:00Z"

func longChatAt(n int) string {
	return instant(beforeLongChat).Add(time.Duration(n+1) * time.Second).Format(time.RFC3339)
}

func (l *longChat) RoundTrip(request *http.Request) (*http.Response, error) {
	path, query := strings.TrimPrefix(request.URL.Path, "/v1.0"), request.URL.Query()
	given := answer(http.StatusOK, `{"members":[]}`)
	switch {
	case path == "/me/chats":
		given = list(`{"id":"c","chatType":"oneOnOne","members":[],"lastMessagePreview":` + l.post(l.count-1) + `}`)
	case strings.HasSuffix(path, "/messages"):
		l.asked++
		given = l.page(query)
		if l.refuses != 0 {
			given = answer(l.refuses, ``)
		}
	}
	return (&microsoft{answers: []reply{given}}).RoundTrip(request)
}

func (*longChat) post(n int) string { return post(strconv.Itoa(n), longChatAt(n)) }

func (l *longChat) page(query url.Values) reply {
	first := l.count - 1
	if before, filtered := strings.CutPrefix(query.Get("$filter"), "createdDateTime lt "); filtered {
		for first >= 0 && !instant(longChatAt(first)).Before(instant(before)) {
			first--
		}
	}
	top, _ := strconv.Atoi(query.Get("$top"))
	skip, _ := strconv.Atoi(query.Get("$skip"))
	items := []json.RawMessage{}
	for n := first - skip; n >= 0 && len(items) < top; n-- {
		items = append(items, json.RawMessage(l.post(n)))
	}
	content := map[string]any{"value": items}
	if first-skip-top >= 0 {
		query.Set("$skip", strconv.Itoa(skip+top))
		content["@odata.nextLink"] = graphRoot + "/me/chats/c/messages?" + query.Encode()
	}
	encoded, err := json.Marshal(content)
	if err != nil {
		return reply{err: err}
	}
	return answer(http.StatusOK, string(encoded))
}
