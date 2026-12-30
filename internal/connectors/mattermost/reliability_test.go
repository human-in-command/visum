package mattermost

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

const reliabilityBaseMS = int64(1768464000000)

func getExchange(path, body string) contracttest.Exchange {
	return contracttest.Exchange{
		Method: http.MethodGet,
		URL:    testBaseURL + "/api/v4" + path,
		Status: http.StatusOK,
		JSON:   json.RawMessage(body),
	}
}

func userIDsExchange(request, answer string) contracttest.Exchange {
	return contracttest.Exchange{
		Method:      http.MethodPost,
		URL:         testBaseURL + "/api/v4/users/ids",
		RequestJSON: json.RawMessage(request),
		Status:      http.StatusOK,
		JSON:        json.RawMessage(answer),
	}
}

func openTapeConnector(t *testing.T, tape *contracttest.Tape) *Connector {
	t.Helper()
	c, err := openTestConnector(t, map[string]string{settingURL: testBaseURL, settingToken: testToken}, tape)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return c
}

func assertTapePlayed(t *testing.T, tape *contracttest.Tape) {
	t.Helper()
	for _, problem := range tape.Problems() {
		t.Error(problem)
	}
}

func marshalPosts(t *testing.T, list mmPostList) string {
	t.Helper()
	encoded, err := json.Marshal(list)
	if err != nil {
		t.Fatalf("marshal posts: %v", err)
	}
	return string(encoded)
}

func syntheticPost(id, userID string, createAt int64) mmPost {
	return mmPost{ID: id, CreateAt: createAt, UpdateAt: createAt, UserID: userID, ChannelID: "ch_1", Message: "msg " + id}
}

func TestHistoryPagingIgnoresThreadRootsOutsideOrder(t *testing.T) {
	list := mmPostList{Posts: map[string]mmPost{}}
	for i := range postsPerPage {
		id := fmt.Sprintf("p_%02d", i)
		list.Order = append(list.Order, id)
		list.Posts[id] = syntheticPost(id, "u_alex", reliabilityBaseMS-int64(i)*1000)
	}
	list.Posts["p_root"] = syntheticPost("p_root", "u_alex", reliabilityBaseMS-86400000)
	tape := contracttest.NewTape(
		getExchange("/users/me", `{"id":"u_owner","username":"camille"}`),
		getExchange("/channels/ch_1", `{"id":"ch_1","type":"O"}`),
		getExchange("/channels/ch_1/posts?per_page=60", marshalPosts(t, list)),
		userIDsExchange(`["u_alex"]`, `[{"id":"u_alex","username":"alex"}]`),
	)

	page, err := openTapeConnector(t, tape).PageHistoryChat(context.Background(), "mm:ch_1", "", "")
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	wantOldest := core.ToUTCISO(time.UnixMilli(reliabilityBaseMS - int64(postsPerPage-1)*1000).UTC())
	if page.Next != "p_59" || page.Oldest != wantOldest {
		t.Fatalf("unexpected cursor: next=%q oldest=%q want %q", page.Next, page.Oldest, wantOldest)
	}
	if len(page.Messages) != postsPerPage+1 || page.Messages[0].Ref != "mm:ch_1:p_root" {
		t.Fatalf("expected the thread root first: len=%d", len(page.Messages))
	}
	assertTapePlayed(t, tape)
}

func TestPostsWithinOneSecondAreChronological(t *testing.T) {
	list := mmPostList{
		Order: []string{"p_a", "p_c", "p_b"},
		Posts: map[string]mmPost{
			"p_a": syntheticPost("p_a", "u_alex", reliabilityBaseMS+900),
			"p_b": syntheticPost("p_b", "u_alex", reliabilityBaseMS+100),
			"p_c": syntheticPost("p_c", "u_alex", reliabilityBaseMS+500),
		},
	}
	msgs := parsePostList(list, "ch_1", core.ChannelTypeTeam, "u_owner", "camille", nil)
	refs := make([]string, 0, len(msgs))
	for _, msg := range msgs {
		refs = append(refs, msg.Ref)
	}
	if !slices.Equal(refs, []string{"mm:ch_1:p_b", "mm:ch_1:p_c", "mm:ch_1:p_a"}) {
		t.Fatalf("unexpected order: %v", refs)
	}
}

func TestReadChatResolvesUnknownAuthorsInBatches(t *testing.T) {
	list := mmPostList{Posts: map[string]mmPost{}}
	ids := make([]string, 0, userIDsBatchSize+1)
	for i := range userIDsBatchSize + 1 {
		id := fmt.Sprintf("p_%03d", i)
		userID := fmt.Sprintf("u_%03d", i)
		ids = append(ids, userID)
		list.Order = append(list.Order, id)
		list.Posts[id] = syntheticPost(id, userID, reliabilityBaseMS-int64(i)*1000)
	}
	first, err := json.Marshal(ids[:userIDsBatchSize])
	if err != nil {
		t.Fatalf("marshal ids: %v", err)
	}
	tape := contracttest.NewTape(
		getExchange("/users/me", `{"id":"u_owner","username":"camille"}`),
		getExchange("/channels/ch_1", `{"id":"ch_1","type":"O"}`),
		getExchange("/channels/ch_1/posts?per_page=200", marshalPosts(t, list)),
		userIDsExchange(string(first), `[{"id":"u_000","username":"alex","first_name":"Alex","last_name":"Test"}]`),
		userIDsExchange(`["u_100"]`, `[{"id":"u_100","username":"sam","first_name":"Sam","last_name":"Test"}]`),
	)

	msgs, err := openTapeConnector(t, tape).ReadChat(context.Background(), core.ChatQuery{Ref: "mm:ch_1", Limit: 200})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(msgs) != userIDsBatchSize+1 || msgs[0].Author.Name != "Sam Test" || msgs[len(msgs)-1].Author.Name != "Alex Test" {
		t.Fatalf("authors not resolved: len=%d", len(msgs))
	}
	assertTapePlayed(t, tape)
}

func TestReadChatKeepsMessagesWhenUserLookupFails(t *testing.T) {
	failed := userIDsExchange(`["u_alex"]`, `{"message":"not found","status_code":404}`)
	failed.Status = http.StatusNotFound
	tape := contracttest.NewTape(
		getExchange("/users/me", `{"id":"u_owner","username":"camille"}`),
		getExchange("/channels/ch_1", `{"id":"ch_1","type":"O"}`),
		getExchange("/channels/ch_1/posts?per_page=50",
			`{"order":["p_1"],"posts":{"p_1":{"id":"p_1","create_at":1768464000000,"user_id":"u_alex","message":"Hi"}}}`),
		failed,
	)

	msgs, err := openTapeConnector(t, tape).ReadChat(context.Background(), core.ChatQuery{Ref: "mm:ch_1"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Author.MessagingID != "mm:u_alex" || msgs[0].Author.Name != "" {
		t.Fatalf("unexpected messages: %+v", msgs)
	}
	assertTapePlayed(t, tape)
}

func TestCollectResolvesAuthorsBeyondChannelMembers(t *testing.T) {
	tape := contracttest.NewTape(
		getExchange("/users/me", `{"id":"u_owner","username":"camille"}`),
		getExchange("/users/me/channels", `[{"id":"ch_1","type":"O","display_name":"General"}]`),
		getExchange("/channels/ch_1/posts?per_page=60",
			`{"order":["p_1"],"posts":{"p_1":{"id":"p_1","create_at":1768464000000,"user_id":"u_alex","message":"Hi"}}}`),
		getExchange("/users?in_channel=ch_1&page=0&per_page=100", `[{"id":"u_owner","username":"camille"}]`),
		userIDsExchange(`["u_alex"]`, `[{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
	)

	col, err := openTapeConnector(t, tape).Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(col.Messages) != 1 || col.Messages[0].Author.Name != "Alex Test" {
		t.Fatalf("author not resolved: %+v", col.Messages)
	}
	assertTapePlayed(t, tape)
}
