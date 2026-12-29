package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestCollectScopeSkipsAndPartialChatWarning(t *testing.T) {
	token := storedToken(time.Hour)
	calls := 0
	cSkip, _ := openTestConnector(t, baseSettings(), &token, stubRoundTripper(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusOK, map[string]any{"code": 0}), nil
	}))
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		col, err := cSkip.Collect(context.Background(), core.CollectRequest{Scope: scope})
		if err != nil || len(col.Messages) != 0 || calls != 0 {
			t.Fatalf("scope %q should skip without HTTP calls: err=%v calls=%d", scope, err, calls)
		}
	}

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
						"items":      []map[string]any{{"chat_id": "oc_bad", "name": "Forbidden", "chat_mode": "group"}},
						"page_token": "p2",
						"has_more":   true,
					},
				}), nil
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items":    []map[string]any{{"chat_id": "oc_ok", "name": "Open", "chat_mode": "p2p"}},
					"has_more": false,
				},
			}), nil
		case messagesPath:
			if req.URL.Query().Get("container_id") == "oc_bad" {
				return jsonResponse(http.StatusForbidden, map[string]any{"code": 230002, "msg": "forbidden"}), nil
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_1",
							"chat_id":     "oc_ok",
							"msg_type":    "text",
							"create_time": "1768468200000",
							"sender":      map[string]any{"id": "ou_other", "sender_type": "user"},
							"body":        map[string]any{"content": `{"text":"hello"}`},
						},
					},
					"has_more": false,
				},
			}), nil
		default:
			return jsonResponse(http.StatusNotFound, map[string]any{"code": 232001}), nil
		}
	})

	c, _ := openTestConnector(t, baseSettings(), &token, transport)
	col, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("Collect should succeed despite one forbidden chat: %v", err)
	}
	if len(col.Warnings) != 1 || !strings.Contains(col.Warnings[0], "oc_bad") {
		t.Fatalf("expected warning for oc_bad, got %v", col.Warnings)
	}
	if len(col.Channels) != 1 || col.Channels[0].Ref != "lk:oc_ok" || len(col.Messages) != 1 {
		t.Fatalf("unexpected collected data: channels=%+v messages=%+v", col.Channels, col.Messages)
	}
}

func TestCollectCursorDedupAndOverlap(t *testing.T) {
	token := storedToken(time.Hour)
	var seenStartTime string
	transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case userInfoPath:
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_owner_1"},
			}), nil
		case chatsPath:
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items":    []map[string]any{{"chat_id": "oc_1", "name": "Chat 1", "chat_mode": "p2p"}},
					"has_more": false,
				},
			}), nil
		case messagesPath:
			seenStartTime = req.URL.Query().Get("start_time")
			return jsonResponse(http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"items": []map[string]any{
						{
							"message_id":  "om_new",
							"chat_id":     "oc_1",
							"msg_type":    "text",
							"create_time": "1768468800000",
							"sender":      map[string]any{"id": "ou_other", "sender_type": "user"},
							"body":        map[string]any{"content": `{"text":"new message"}`},
						},
						{
							"message_id":  "om_old",
							"chat_id":     "oc_1",
							"msg_type":    "text",
							"create_time": "1768467600000",
							"sender":      map[string]any{"id": "ou_other", "sender_type": "user"},
							"body":        map[string]any{"content": `{"text":"already seen"}`},
						},
					},
					"has_more": false,
				},
			}), nil
		default:
			return jsonResponse(http.StatusNotFound, map[string]any{}), nil
		}
	})

	c, _ := openTestConnector(t, baseSettings(), &token, transport)
	prevCursors := core.ConnectorCursors{
		"chats": json.RawMessage(`{"lk:oc_1":{"ts":"2026-01-15T09:00:00Z","vus":["lk:oc_1/om_old"],"plancher":"2026-01-15T08:00:00Z"}}`),
	}
	col, err := c.Collect(context.Background(), core.CollectRequest{
		Cursors: prevCursors,
		Now:     core.ToUTCISO(contracttest.Now),
	})
	if err != nil {
		t.Fatalf("second pass Collect failed: %v", err)
	}
	if col.FirstPass || seenStartTime != "1768464000" {
		t.Fatalf("expected overlap start_time=1768464000 and FirstPass=false, got start=%q first=%t", seenStartTime, col.FirstPass)
	}
	if len(col.Messages) != 1 || col.Messages[0].Ref != "lk:oc_1/om_new" {
		t.Fatalf("expected only deduplicated new message, got %+v", col.Messages)
	}
}

func TestCollectAbortsImmediatelyOnGlobalErrors(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		larkCode  int
		wantCode  string
		cancelCtx bool
	}{
		{name: "auth required stops before next chat", status: http.StatusOK, larkCode: 99991672, wantCode: core.CodeAuthRequired},
		{name: "rate limited stops before next chat", status: http.StatusOK, larkCode: larkCodeRateLimit, wantCode: core.CodeRateLimited},
		{name: "canceled context stops before next chat", status: http.StatusForbidden, larkCode: 230002, cancelCtx: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := storedToken(time.Hour)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			queriedChats := []string{}
			transport := stubRoundTripper(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case userInfoPath:
					return jsonResponse(http.StatusOK, map[string]any{
						"code": 0, "data": map[string]any{"name": "Camille", "open_id": "ou_owner_1"},
					}), nil
				case chatsPath:
					return jsonResponse(http.StatusOK, map[string]any{
						"code": 0,
						"data": map[string]any{
							"items": []map[string]any{
								{"chat_id": "oc_first", "name": "First", "chat_mode": "p2p"},
								{"chat_id": "oc_second", "name": "Second", "chat_mode": "p2p"},
							},
							"has_more": false,
						},
					}), nil
				case messagesPath:
					cid := req.URL.Query().Get("container_id")
					queriedChats = append(queriedChats, cid)
					if tc.cancelCtx {
						cancel()
					}
					return jsonResponse(tc.status, map[string]any{"code": tc.larkCode, "msg": "global error"}), nil
				default:
					return jsonResponse(http.StatusNotFound, map[string]any{}), nil
				}
			})

			c, _ := openTestConnector(t, baseSettings(), &token, transport)
			_, err := c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
			if err == nil {
				t.Fatal("expected Collect to fail on global error")
			}
			if len(queriedChats) != 1 || queriedChats[0] != "oc_first" {
				t.Fatalf("expected immediate stop after first chat, queried=%v", queriedChats)
			}
			if tc.wantCode != "" {
				var ce *core.ConnectorError
				if !errors.As(err, &ce) || ce.Code != tc.wantCode {
					t.Fatalf("expected %s, got %v", tc.wantCode, err)
				}
			}
		})
	}
}
