package m365

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const (
	sharedAddress = "https://example.sharepoint.com/sites/a/plan é.pdf?web=1"
	downloadURL   = "https://files.example.com/download/secret-path?tempauth=secret-key"
)

func sharePath() string {
	return "/shares/u!" + base64.RawURLEncoding.EncodeToString([]byte(sharedAddress)) + "/driveItem"
}

const filedMessage = `{"id":"m1","attachments":[{"id":"a1","name":"plan.pdf","contentType":"reference","contentUrl":"` + sharedAddress + `"},
	{"id":"a2","name":"card","contentType":"application/vnd.card"}],"body":{"contentType":"html",
	"content":"<img src=\"https://graph.microsoft.com/v1.0/x/hostedContents/aWQ9MQ==/$value\"><img src=\"x/hostedContents/..%2F..%2Fme/$value\">"}}`

func TestASharedFileIsReadWithoutTheToken(t *testing.T) {
	provider := &teams{answers: map[string]reply{
		"/me/chats/19:a@x/messages/m1":                 answer(http.StatusOK, filedMessage),
		"/teams/t1/channels/c1/messages/m0/replies/m1": answer(http.StatusOK, filedMessage),
		sharePath(): answer(http.StatusOK, `{"name":"plan.pdf","size":4,"@microsoft.graph.downloadUrl":"`+downloadURL+`"}`),
		downloadURL: answer(http.StatusOK, "%PDF", "Content-Type", "application/pdf")}}
	opened := openTeams(t, provider)
	for _, query := range []core.AttachmentQuery{
		{ChannelRef: "19:a@x", ChannelType: core.ChannelTypeChat1a1, MessageRef: "m1", FileID: "a1"},
		{ChannelRef: "t1/c1", ChannelType: core.ChannelTypeTeam, MessageRef: "m1", ParentRef: "m0", FileID: "a1"}} {
		file, err := opened.ReadAttachment(context.Background(), query)
		if err != nil || file.Name != "plan.pdf" || file.Type != "application/pdf" || string(file.Content) != "%PDF" {
			t.Fatalf("got %+v, %v", file, err)
		}
		last := provider.asked[len(provider.asked)-1]
		if last.address != downloadURL || last.credential != "" {
			t.Errorf("the token of the owner goes to %s", last.address)
		}
		if before := provider.asked[len(provider.asked)-2]; before.credential == "" {
			t.Errorf("%s is asked without the token", before.address)
		}
	}
}

func TestASharedFileThatCannotBeReadSaysWhy(t *testing.T) {
	query := core.AttachmentQuery{ChannelRef: "c", ChannelType: core.ChannelTypeGroupChat, MessageRef: "m1", FileID: "a1", MaxBytes: 10}
	item := func(fields string) reply { return answer(http.StatusOK, `{"name":"plan.pdf",`+fields+`}`) }
	link := `"@microsoft.graph.downloadUrl":"` + downloadURL + `"`
	for name, c := range map[string]struct {
		file           string
		share, content reply
		status         int
		told           string
	}{
		"not shared":       {"a1", answer(http.StatusForbidden, ``), reply{}, http.StatusForbidden, "not shared with the owner"},
		"a folder":         {"a1", item(`"folder":{"childCount":1},` + link), reply{}, 0, "a folder"},
		"an address apart": {"a1", item(`"@microsoft.graph.downloadUrl":"http://files.example.com/a"`), reply{}, 0, "a folder"},
		"too large":        {"a1", item(`"size":11,` + link), reply{}, 0, "beyond the read limit"},
		"refused":          {"a1", item(link), answer(http.StatusUnauthorized, ``), http.StatusUnauthorized, "download refused"},
		"redirected":       {"a1", item(link), answer(http.StatusFound, ``, "Location", "https://example.net"), http.StatusFound, "download refused"},
		"without a link":   {"a2", reply{}, reply{}, 0, "has no file link"},
		"not there":        {"a9", reply{}, reply{}, 0, "not found in the chat message"},
		"a path":           {"..%2F..%2Fme", reply{}, reply{}, 0, "not found in the chat message"},
	} {
		query.FileID = c.file
		provider := &teams{answers: map[string]reply{"/me/chats/c/messages/m1": answer(http.StatusOK, filedMessage),
			sharePath(): c.share, downloadURL: c.content}}
		_, err := openTeams(t, provider).ReadAttachment(context.Background(), query)
		failure := failureOf(t, err)
		if failure.Code != core.CodeExternal || failure.Status != c.status || !strings.Contains(failure.Error(), c.told) {
			t.Errorf("%s: %s %d %q", name, failure.Code, failure.Status, failure.Error())
		}
		if strings.Contains(failure.Error(), "secret") {
			t.Errorf("%s: the address of the file is told: %q", name, failure.Error())
		}
	}
}

func TestAPastedImageIsReadFromGraph(t *testing.T) {
	query := core.AttachmentQuery{ChannelRef: "19:a@x", ChannelType: core.ChannelTypeGroupChat, MessageRef: "m1", FileID: "aWQ9MQ=="}
	address := "/chats/19:a@x/messages/m1/hostedContents/aWQ9MQ==/$value"
	provider := &teams{answers: map[string]reply{"/me/chats/19:a@x/messages/m1": answer(http.StatusOK, filedMessage),
		address: answer(http.StatusOK, "\x89PNG", "Content-Type", "image/png; x=1")}}
	opened := openTeams(t, provider)
	image, err := opened.ReadAttachment(context.Background(), query)
	if err != nil || image.Name != "image-1.png" || image.Type != "image/png" || string(image.Content) != "\x89PNG" {
		t.Errorf("got %+v, %v", image, err)
	}
	provider.answers[address] = answer(http.StatusNotFound, ``)
	_, err = opened.ReadAttachment(context.Background(), query)
	if failure := failureOf(t, err); failure.Status != http.StatusNotFound || !strings.Contains(failure.Error(), "image not accessible") {
		t.Errorf("got %d %q", failure.Status, failure.Error())
	}
}
