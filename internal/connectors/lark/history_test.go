package lark

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestHistoryChatsPaginationAndPageHistoryChat(t *testing.T) {
	token := storedToken(time.Hour)
	var seenQueries []string
	transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case userInfoPath:
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_owner_1"},
			}), nil
		case chatsPath:
			if req.URL.Query().Get("page_token") == "" {
				return jsonResponse(http.StatusOK, map[string]any{
					"code": 0,
					"data": map[string]any{
						"items":      []map[string]any{{"chat_id": "oc_1", "name": "Chat 1"}},
						"page_token": "chat_p2",
						"has_more":   true,
					},
				}), nil
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items":    []map[string]any{{"chat_id": "oc_2", "name": "Chat 2"}},
					"has_more": false,
				},
			}), nil
		case chatsPath + "/oc_2":
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"chat_id": "oc_2", "chat_mode": "group"},
			}), nil
		case messagesPath:
			seenQueries = append(seenQueries, req.URL.RawQuery)
			if req.URL.Query().Get("page_token") == "tok_2" {
				return jsonResponse(http.StatusOK, map[string]any{
					"code": 0,
					"data": map[string]any{
						"items": []map[string]any{
							{
								"message_id":  "om_1",
								"chat_id":     "oc_2",
								"msg_type":    "text",
								"create_time": "1768464000000",
								"sender":      map[string]any{"id": "ou_owner_1", "sender_type": "user"},
								"body":        map[string]any{"content": `{"text":"oldest"}`},
							},
						},
						"has_more": false,
					},
				}), nil
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_2",
							"chat_id":     "oc_2",
							"msg_type":    "text",
							"create_time": "1768465800000",
							"sender":      map[string]any{"id": "ou_other", "sender_type": "user"},
							"body":        map[string]any{"content": `{"text":"newer"}`},
						},
					},
					"page_token": "tok_2",
					"has_more":   true,
				},
			}), nil
		default:
			return jsonResponse(http.StatusNotFound, map[string]any{"code": 232001}), nil
		}
	})

	c, _ := openTestConnector(t, baseSettings(), &token, transport)
	chats, truncated, err := c.ListHistoryChats(context.Background())
	if err != nil || truncated || len(chats) != 2 {
		t.Fatalf("ListHistoryChats: len=%d truncated=%t err=%v", len(chats), truncated, err)
	}

	page1, err := c.PageHistoryChat(context.Background(), "lk:oc_2", "", "2026-01-15T09:00:00Z")
	if err != nil || page1.Next != "tok_2" || page1.Oldest != "2026-01-15T08:30:00Z" || len(page1.Messages) != 1 {
		t.Fatalf("PageHistoryChat page 1: %+v %v", page1, err)
	}
	page2, err := c.PageHistoryChat(context.Background(), "lk:oc_2", page1.Next, "")
	if err != nil || page2.Next != "" || page2.Oldest != "2026-01-15T08:00:00Z" || len(page2.Messages) != 1 {
		t.Fatalf("PageHistoryChat page 2: %+v %v", page2, err)
	}
	if len(seenQueries) != 2 {
		t.Fatalf("expected 2 message queries, got %v", seenQueries)
	}
	if _, err := c.PageHistoryChat(context.Background(), "bad-ref", "", ""); err == nil {
		t.Fatal("expected invalid ref error")
	}
}
