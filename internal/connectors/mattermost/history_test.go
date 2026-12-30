package mattermost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
)

func TestHistoryChatsAndPaging(t *testing.T) {
	ctx := context.Background()
	order := make([]string, 0, postsPerPage)
	posts := make(map[string]mmPost, postsPerPage)
	baseMS := int64(1768464000000)
	for i := range postsPerPage {
		id := fmt.Sprintf("p_%02d", i)
		order = append(order, id)
		posts[id] = mmPost{
			ID:        id,
			CreateAt:  baseMS - int64(i)*1000,
			UpdateAt:  baseMS - int64(i)*1000,
			UserID:    "u_alex",
			ChannelID: "ch_team",
			Message:   "msg " + id,
		}
	}
	pageJSON, err := json.Marshal(mmPostList{Order: order, Posts: posts})
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}

	tape := contracttest.NewTape(
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me/channels",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`[{"id":"ch_team","type":"O","display_name":"Town Square"}]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`{"id":"u_owner","username":"camille"}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_team/posts?per_page=60",
			Status: http.StatusOK,
			JSON:   pageJSON,
		},
		contracttest.Exchange{
			Method:      http.MethodPost,
			URL:         testBaseURL + "/api/v4/users/ids",
			RequestJSON: json.RawMessage(`["u_alex"]`),
			Status:      http.StatusOK,
			JSON:        json.RawMessage(`[{"id":"u_alex","username":"alex"}]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_team/posts?before=p_59&per_page=60",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`{"order":["p_60"],"posts":{"p_60":{"id":"p_60","create_at":1768463900000,"update_at":1768463900000,"user_id":"u_alex","channel_id":"ch_team","message":"older"}}}`),
		},
	)
	c, err := openTestConnector(t, map[string]string{
		settingURL:   testBaseURL,
		settingToken: testToken,
	}, tape)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	chats, truncated, err := c.ListHistoryChats(ctx)
	if err != nil || truncated || len(chats) != 1 || chats[0].Channel.Ref != "mm:ch_team" {
		t.Fatalf("unexpected ListHistoryChats: chats=%+v truncated=%v err=%v", chats, truncated, err)
	}

	page1, err := c.PageHistoryChat(ctx, "mm:ch_team", "", "")
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(page1.Messages) != postsPerPage || page1.Next != "p_59" || page1.Oldest == "" {
		t.Fatalf("unexpected page 1: len=%d next=%q oldest=%q", len(page1.Messages), page1.Next, page1.Oldest)
	}

	page2, err := c.PageHistoryChat(ctx, "mm:ch_team", page1.Next, "")
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(page2.Messages) != 1 || page2.Next != "" {
		t.Fatalf("unexpected page 2: len=%d next=%q", len(page2.Messages), page2.Next)
	}
}
