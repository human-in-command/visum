package bluesky

import (
	"context"
	"net/http"
	"testing"
)

func TestHistoryChatsAndPaging(t *testing.T) {
	ctx := context.Background()
	c, err := openTestConnector(t, map[string]string{
		settingHandle:      testHandle,
		settingAppPassword: testAppPassword,
		settingPDSURL:      testBaseURL,
	}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path + "?" + req.URL.RawQuery {
		case "/xrpc/" + createSessionNSID + "?":
			return jsonResponse(http.StatusOK, `{"accessJwt":"`+testAccessJWT+`","refreshJwt":"`+testRefreshJWT+`","handle":"`+testHandle+`","did":"`+testOwnerDID+`"}`), nil
		case "/xrpc/" + listConvosNSID + "?limit=50":
			return jsonResponse(http.StatusOK, `{
				"cursor":"page2",
				"convos":[{"id":"c1","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"},{"did":"`+testPeerDID+`","handle":"alex.example.test"}]}]
			}`), nil
		case "/xrpc/" + listConvosNSID + "?cursor=page2&limit=50":
			return jsonResponse(http.StatusOK, `{
				"convos":[{"id":"c2","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"},{"did":"did:plc:peer333","handle":"sam.example.test"}]}]
			}`), nil
		case "/xrpc/" + getConvoNSID + "?convoId=c1":
			return jsonResponse(http.StatusOK, `{"convo":{"id":"c1","members":[{"did":"`+testOwnerDID+`"},{"did":"`+testPeerDID+`"}]}}`), nil
		case "/xrpc/" + getMessagesNSID + "?convoId=c1&limit=50":
			return jsonResponse(http.StatusOK, `{
				"cursor":"older_1",
				"messages":[
					{"$type":"`+messageViewType+`","id":"m2","text":"Second","sentAt":"2026-01-15T09:00:00Z","sender":{"did":"`+testOwnerDID+`"}},
					{"$type":"`+messageViewType+`","id":"m1","text":"First","sentAt":"2026-01-15T08:00:00Z","sender":{"did":"`+testPeerDID+`"}}
				]
			}`), nil
		case "/xrpc/" + getMessagesNSID + "?convoId=c1&cursor=older_1&limit=50":
			return jsonResponse(http.StatusOK, `{
				"messages":[
					{"$type":"`+messageViewType+`","id":"m0","text":"Oldest","sentAt":"2026-01-15T07:00:00Z","sender":{"did":"`+testPeerDID+`"}}
				]
			}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	chats, more, err := c.ListHistoryChats(ctx)
	if err != nil || more || len(chats) != 2 {
		t.Fatalf("ListHistoryChats failed: chats=%+v more=%v err=%v", chats, more, err)
	}

	page1, err := c.PageHistoryChat(ctx, "bsky:c1", "", "")
	if err != nil || page1.Next != "older_1" || page1.Oldest != "2026-01-15T08:00:00Z" || len(page1.Messages) != 2 {
		t.Fatalf("PageHistoryChat page1 failed: %+v err=%v", page1, err)
	}
	if page1.Messages[0].Ref != "bsky:c1:m1" || page1.Messages[1].Ref != "bsky:c1:m2" {
		t.Fatalf("expected chronological ascending order: %+v", page1.Messages)
	}

	page2, err := c.PageHistoryChat(ctx, "bsky:c1", page1.Next, "")
	if err != nil || page2.Next != "" || page2.Oldest != "2026-01-15T07:00:00Z" || len(page2.Messages) != 1 {
		t.Fatalf("PageHistoryChat page2 failed: %+v err=%v", page2, err)
	}

	if _, err := c.PageHistoryChat(ctx, "invalid", "", ""); err == nil {
		t.Fatal("expected error for invalid chat ref")
	}
}
