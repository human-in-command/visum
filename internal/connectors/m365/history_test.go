// Offline contract tests of the historical backfill (zero network: Graph answers from a fixed tape): the chat
// list with its members and its cut, the pages of the messages of a chat (the system and deleted ones left out,
// the resume filter and its fallback when Graph refuses it), the pages of the mails (drafts, junk and the
// deleted ones left out, the sent folder read without any folder call), and the bound of what the current
// collection already covered, read from its cursors alone.

package m365

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// tape answers each address of Graph with what it holds, the identity included, and 404 for the others.
type tape struct {
	answers map[string]reply
	asked   []string
}

func (d *tape) RoundTrip(request *http.Request) (*http.Response, error) {
	address := strings.TrimPrefix(request.URL.String(), graphRoot)
	given := d.answers[address]
	if address == ownerPath {
		given = answer(200, `{"id":"owner-1","displayName":"Owner","mail":"`+ownAddress+`"}`)
	} else if _, known := d.answers[address]; !known {
		given = answer(404, `{}`)
	}
	one := &microsoft{answers: []reply{given}}
	response, err := one.RoundTrip(request)
	d.asked = append(d.asked, address)
	return response, err
}

// askedExcept is what was asked, the identity left out.
func (d *tape) askedExcept(skip ...string) []string {
	out := []string{}
	for _, address := range d.asked {
		if address != ownerPath && !slices.Contains(skip, address) {
			out = append(out, address)
		}
	}
	return out
}

// member is a chat member of the tape.
func member(name, mail, account string) string {
	return `{"displayName":` + quote(name) + `,"email":` + quote(mail) + `,"userId":` + quote(account) + `,"tenantId":"t1"}`
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// chatOf is one chat of the list of the tape.
func chatOf(id, kind, topic, preview string, members ...string) string {
	chat := `{"id":` + quote(id) + `,"chatType":` + quote(kind)
	if topic != "" {
		chat += `,"topic":` + quote(topic)
	}
	chat += `,"members":[` + strings.Join(members, ",") + `]`
	if preview != "" {
		chat += `,"lastMessagePreview":{"id":"last","createdDateTime":` + quote(preview) + `}`
	}
	return chat + "}"
}

// mailOf is one mail of the tape, `id` first: the fields the backfill asks for.
func mailOf(id, at, fromMail, folder string, draft bool) string {
	draftJSON := "false"
	if draft {
		draftJSON = "true"
	}
	name := strings.TrimSuffix(fromMail, "@example.com")
	return fmt.Sprintf(`{"id":%q,"receivedDateTime":%q,"sentDateTime":%q,"subject":"Fixture subject",`+
		`"from":{"emailAddress":{"name":%q,"address":%q}},`+
		`"toRecipients":[{"emailAddress":{"name":"Fixture To","address":"to@example.com"}}],`+
		`"bodyPreview":"fixture","body":{"contentType":"text","content":"fixture"},`+
		`"conversationId":"conv-%s","isDraft":%s,"parentFolderId":%q}`,
		id, at, at, name, fromMail, id, draftJSON, folder)
}

// the folder answers of the tape: every well-known folder, none with a child.
var folderAnswers = map[string]reply{
	"/me/mailFolders/sentitems?$select=id,childFolderCount":    answer(200, `{"id":"sent-1","childFolderCount":0}`),
	"/me/mailFolders/junkemail?$select=id,childFolderCount":    answer(200, `{"id":"junk-1","childFolderCount":0}`),
	"/me/mailFolders/deleteditems?$select=id,childFolderCount": answer(200, `{"id":"trash-1","childFolderCount":0}`),
}

// openHistory opens a connector on a tape.
func openHistory(t *testing.T, d *tape) *Connector {
	t.Helper()
	return openTeams(t, d).Connector
}

func TestHistoryListsTheChatsWithTheirMembers(t *testing.T) {
	d := &tape{answers: map[string]reply{
		chatList: answer(200, `{"value":[`+
			chatOf("chat-1", "oneOnOne", "", "2026-11-20T10:00:00.213Z",
				member("Alex", "alex@example.com", "aad-a"), member("Owner", ownAddress, "owner-1"))+`,`+
			chatOf("chat-2", "group", "Fixture team", "", member("Alex", "alex@example.com", "aad-a"))+`],`+
			`"@odata.nextLink":"https://`+graphHost+`/v1.0/me/chats?$expand=lastMessagePreview,members&$top=50&skiptoken=2"}`),
		"/me/chats?$expand=lastMessagePreview,members&$top=50&skiptoken=2": answer(200, `{"value":[`+
			chatOf("chat-3", "oneOnOne", "", "2026-10-01T08:00:00Z",
				member("Blake", "blake@example.com", "aad-b"), member("Owner", ownAddress, "owner-1"))+`]}`),
	}}
	chats, truncated, err := openHistory(t, d).ListHistoryChats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Error("the list ended: not truncated")
	}
	if len(chats) != 3 {
		t.Fatalf("%d chats", len(chats))
	}
	first := chats[0]
	if first.Channel.Ref != "chat-1" || first.Channel.Type != core.ChannelTypeChat1a1 {
		t.Errorf("the first chat: %+v", first.Channel)
	}
	if first.Preview != "2026-11-20T10:00:00Z" {
		t.Errorf("the preview is normalized to UTC ISO: %q", first.Preview)
	}
	if !slices.ContainsFunc(first.Channel.Members, func(p core.SourcePerson) bool { return p.AccountID == "aad-a" }) {
		t.Errorf("the members were read: %+v", first.Channel.Members)
	}
	if chats[1].Preview != "" {
		t.Errorf("a chat without preview answers none: %q", chats[1].Preview)
	}
	if chats[2].Channel.Title != "Blake" {
		t.Errorf("a chat without a topic is titled by its other member: %q", chats[2].Channel.Title)
	}
}

func TestHistoryPagesTheMessagesOfAChat(t *testing.T) {
	base := "/me/chats/chat-1/messages?$top=50&$orderby=createdDateTime%20desc"
	page := answer(200, `{"value":[`+
		`{"id":"m1","createdDateTime":"2026-11-20T10:00:00Z","messageType":"message","from":{"user":{"id":"aad-a","displayName":"Alex"}},"body":{"contentType":"text","content":"one"}},`+
		`{"id":"m2","createdDateTime":"2026-11-19T09:00:00Z","messageType":"unknownEvent","from":{"user":{"id":"aad-a"}},"body":{}},`+
		`{"id":"m3","createdDateTime":"2026-11-18T08:00:00Z","messageType":"message","isDeleted":true,"from":{"user":{"id":"aad-a"}},"body":{}}`+
		`],"@odata.nextLink":"https://`+graphHost+`/v1.0/chats/page-2"}`)
	d := &tape{answers: map[string]reply{base: page}}
	got, err := openHistory(t, d).PageHistoryChat(context.Background(), "chat-1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Ref != "m1" {
		t.Errorf("the system and deleted events are left out: %+v", got.Messages)
	}
	if got.Next != "https://"+graphHost+"/v1.0/chats/page-2" {
		t.Errorf("the next page: %q", got.Next)
	}
	if got.Oldest != "2026-11-18T08:00:00Z" {
		t.Errorf("the oldest raw date, skipped events included: %q", got.Oldest)
	}
	// a resume asks Graph to start under the oldest item already read
	filtered := "/me/chats/chat-1/messages?$top=50&$orderby=createdDateTime%20desc&$filter=createdDateTime%20le%202026-11-10T00:00:00Z"
	resume := &tape{answers: map[string]reply{filtered: answer(200, `{"value":[]}`)}}
	if _, err = openHistory(t, resume).PageHistoryChat(context.Background(), "chat-1", "", "2026-11-10T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if asked := resume.askedExcept(); len(asked) != 1 || asked[0] != filtered {
		t.Errorf("the resume asks the filtered page: %v", asked)
	}
	// a nextLink is followed as it is
	next := &tape{answers: map[string]reply{"/chats/page-2": answer(200, `{"value":[]}`)}}
	if _, err = openHistory(t, next).PageHistoryChat(context.Background(), "chat-1", "https://"+graphHost+"/v1.0/chats/page-2", ""); err != nil {
		t.Fatal(err)
	}
	if asked := next.askedExcept(); len(asked) != 1 || asked[0] != "/chats/page-2" {
		t.Errorf("the nextLink is followed as it is: %v", asked)
	}
}

func TestHistoryWalksThePagesWhenGraphRefusesTheFilter(t *testing.T) {
	base := "/me/chats/chat-1/messages?$top=50&$orderby=createdDateTime%20desc"
	filtered := base + "&$filter=createdDateTime%20le%202026-11-01T00:00:00Z"
	d := &tape{answers: map[string]reply{
		filtered: answer(400, `{}`),
		base: answer(200, `{"value":[`+
			`{"id":"m1","createdDateTime":"2026-11-20T10:00:00Z","messageType":"message","from":{"user":{"id":"aad-a"}},"body":{}},`+
			`{"id":"m2","createdDateTime":"2026-11-10T10:00:00Z","messageType":"message","from":{"user":{"id":"aad-a"}},"body":{}}`+
			`],"@odata.nextLink":"https://`+graphHost+`/v1.0/chats/walk-2"}`),
		"/chats/walk-2": answer(200, `{"value":[`+
			`{"id":"m3","createdDateTime":"2026-11-01T00:00:00Z","messageType":"message","from":{"user":{"id":"aad-a"}},"body":{}}`+
			`],"@odata.nextLink":"https://`+graphHost+`/v1.0/chats/walk-3"}`),
	}}
	got, err := openHistory(t, d).PageHistoryChat(context.Background(), "chat-1", "", "2026-11-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	asked := d.askedExcept()
	want := []string{filtered, base, "/chats/walk-2"}
	if !slices.Equal(asked, want) {
		t.Errorf("the pages walked again until the resume date: %v", asked)
	}
	if len(got.Messages) != 1 || got.Messages[0].Ref != "m3" || got.Oldest != "2026-11-01T00:00:00Z" {
		// like the reference, only the page that crosses the resume date is answered, the ones above were only walked
		t.Errorf("the page that crosses the resume date: %d messages, oldest %q", len(got.Messages), got.Oldest)
	}
}

func TestHistoryPagesTheReceivedMails(t *testing.T) {
	base := "/me/messages?$top=30&$orderby=receivedDateTime%20desc&$select=" + mailFields
	answers := maps.Clone(folderAnswers)
	answers[base] = answer(200, `{"value":[`+strings.Join([]string{
		mailOf("k1", "2026-11-20T10:00:00Z", "alex@example.com", "inbox", false),
		mailOf("d1", "2026-11-19T10:00:00Z", "alex@example.com", "inbox", true),
		mailOf("j1", "2026-11-18T10:00:00Z", "alex@example.com", "junk-1", false),
		mailOf("o1", "2026-06-01T10:00:00Z", "alex@example.com", "inbox", false),
	}, ",")+`],"@odata.nextLink":"https://`+graphHost+`/v1.0/mails/page-2"}`)
	d := &tape{answers: answers}
	got, err := openHistory(t, d).PageHistoryMails(context.Background(), historyMailFolderAll, "", "", "2026-07-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Ref != "k1" {
		t.Errorf("drafts, junk and the mails out of the window are left out: %+v", got.Messages)
	}
	if !got.Done || got.Next != "" {
		t.Errorf("the page crossed the window start: done %v next %q", got.Done, got.Next)
	}
	if got.Oldest != "2026-06-01T10:00:00Z" {
		t.Errorf("the oldest raw date: %q", got.Oldest)
	}
	if len(got.Channels) != 1 || got.Channels[0].Ref != "conv-k1" {
		t.Errorf("the conversation of each kept mail: %+v", got.Channels)
	}
	if len(got.Messages[0].Recipients) != 1 || got.Messages[0].Recipients[0].Role != "to" {
		t.Errorf("the recipients were read: %+v", got.Messages[0].Recipients)
	}
	if got.Messages[0].FromOwner {
		t.Error("a received mail of somebody else is not the owner's")
	}
}

func TestHistoryPagesTheSentMailsWithoutAnyFolderCall(t *testing.T) {
	base := "/me/mailFolders/sentitems/messages?$top=30&$orderby=sentDateTime%20desc&$select=" + mailFields
	d := &tape{answers: map[string]reply{
		base: answer(200, `{"value":[`+strings.Join([]string{
			mailOf("s1", "2026-11-20T10:00:00Z", ownAddress, "sent-1", false),
			mailOf("s2", "2026-11-19T10:00:00Z", ownAddress, "sent-1", true),
		}, ",")+`]}`),
	}}
	got, err := openHistory(t, d).PageHistoryMails(context.Background(), historyMailFolderSent, "", "", "2026-07-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Ref != "s1" {
		t.Errorf("the drafts are left out: %+v", got.Messages)
	}
	if !got.Messages[0].FromOwner {
		t.Error("a mail the account sent is the owner's")
	}
	if !got.Done {
		t.Error("no next page: done")
	}
	for key := range folderAnswers {
		if slices.Contains(d.asked, strings.TrimPrefix("https://"+graphHost+"/v1.0"+key, graphRoot)) {
			t.Errorf("the sent folder is read without any folder call: %v", d.asked)
		}
	}
	if asked := d.askedExcept(); len(asked) != 1 || asked[0] != base {
		t.Errorf("one call only: %v", asked)
	}
}

func TestHistoryRefusesAnUnknownFolder(t *testing.T) {
	if _, err := openHistory(t, &tape{answers: map[string]reply{}}).
		PageHistoryMails(context.Background(), "archives", "", "", ""); err == nil {
		t.Error("an unknown folder is refused")
	}
}

func TestHistoryCollectionBound(t *testing.T) {
	conn := openHistory(t, &tape{answers: map[string]reply{}})
	// mails: never read, then read with a coverage date
	cursors := cursorsOf(t, `{}`)
	if seeded, bound := conn.HistoryCollectionBound(cursors, "mails", ""); seeded || bound != "" {
		t.Errorf("a collection that never read the mails: %v %q", seeded, bound)
	}
	cursors = cursorsOf(t, `{"mails_vus":["a"],"mails_reprise":{"jusqu_a":"2026-11-01T00:00:00Z","avant":"x"}}`)
	if seeded, bound := conn.HistoryCollectionBound(cursors, "mails", ""); !seeded || bound != "2026-11-01T00:00:00Z" {
		t.Errorf("the bound of the mails: %v %q", seeded, bound)
	}
	// a chat never read by the collection
	cursors = cursorsOf(t, `{}`)
	if seeded, _ := conn.HistoryCollectionBound(cursors, "chat", "chat-1"); seeded {
		t.Error("a collection that never read the chats covers none")
	}
	// a chat with a gap: above the gap start, the backlog is still the collection's
	cursors = cursorsOf(t, `{"chats":{"chat-1":["2026-11-20T10:00:00Z","k",{"depuis":"2026-11-15T00:00:00Z","avant":"2026-11-18T00:00:00Z"}]}}`)
	if seeded, bound := conn.HistoryCollectionBound(cursors, "chat", "chat-1"); !seeded || bound != "2026-11-15T00:00:00Z" {
		t.Errorf("the bound of a chat with a gap: %v %q", seeded, bound)
	}
	// a chat without a gap: its cursor is the bound
	cursors = cursorsOf(t, `{"chats":{"chat-1":["2026-11-20T10:00:00Z","k"],"chat-2":["2026-10-02T09:00:00Z","j"]}}`)
	if seeded, bound := conn.HistoryCollectionBound(cursors, "chat", "chat-1"); !seeded || bound != "2026-11-20T10:00:00Z" {
		t.Errorf("the bound of a caught-up chat: %v %q", seeded, bound)
	}
	// a chat the collection never saw: an hour before the newest message of any chat
	if _, bound := conn.HistoryCollectionBound(cursors, "chat", "chat-9"); bound != "2026-11-20T09:00:00Z" {
		t.Errorf("the bound of an unknown chat: %q", bound)
	}
	// no dated cursor at all: unknown, but the chats were read
	cursors = cursorsOf(t, `{"chats":{"chat-1":[null,"k"]}}`)
	if seeded, bound := conn.HistoryCollectionBound(cursors, "chat", "chat-9"); !seeded || bound != "" {
		t.Errorf("no dated cursor: %v %q", seeded, bound)
	}
}
