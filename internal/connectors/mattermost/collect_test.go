package mattermost

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestCollectFirstPassSecondPassAndScopes(t *testing.T) {
	ctx := context.Background()
	tape := contracttest.NewTape(
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`{"id":"u_owner","username":"camille","email":"camille@example.test","first_name":"Camille","last_name":"Demo"}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me/channels",
			Status: http.StatusOK,
			JSON: json.RawMessage(`[
				{"id":"ch_dm","type":"D","name":"u_owner__u_alex"},
				{"id":"ch_grp","type":"G","display_name":"Core Team"}
			]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_dm/posts?per_page=60",
			Status: http.StatusOK,
			JSON: json.RawMessage(`{
				"order":["p_dm_1"],
				"posts":{"p_dm_1":{"id":"p_dm_1","create_at":1768464000000,"update_at":1768464000000,"user_id":"u_alex","channel_id":"ch_dm","message":"Hello"}}
			}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users?in_channel=ch_dm&page=0&per_page=100",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`[{"id":"u_owner","username":"camille"},{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_grp/posts?per_page=60",
			Status: http.StatusForbidden,
			JSON:   json.RawMessage(`{"id":"api.context.permissions.app_error","message":"forbidden","status_code":403}`),
		},
	)

	c, err := openTestConnector(t, map[string]string{
		settingURL:   testBaseURL,
		settingToken: testToken,
	}, tape)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	noop, err := c.Collect(ctx, core.CollectRequest{Scope: core.CollectWithoutTeams})
	if err != nil || len(noop.Messages) != 0 {
		t.Fatalf("expected noop for CollectWithoutTeams: %+v err=%v", noop, err)
	}
	noopNotes, err := c.Collect(ctx, core.CollectRequest{Scope: core.CollectNotes})
	if err != nil || len(noopNotes.Messages) != 0 {
		t.Fatalf("expected noop for CollectNotes: %+v err=%v", noopNotes, err)
	}

	first, err := c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("first collect: %v", err)
	}
	if !first.FirstPass || !slices.Equal(first.InitialSections, []string{"chats", core.SectionForChannelType(core.ChannelTypeTeam)}) {
		t.Fatalf("expected first pass chats: %+v", first)
	}
	if len(first.Channels) != 1 || first.Channels[0].Title != "Alex Test" {
		t.Fatalf("unexpected channels: %+v", first.Channels)
	}
	if len(first.Messages) != 1 || first.Messages[0].Ref != "mm:ch_dm:p_dm_1" {
		t.Fatalf("unexpected messages: %+v", first.Messages)
	}

	secondTape := contracttest.NewTape(
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`{"id":"u_owner","username":"camille","email":"camille@example.test","first_name":"Camille","last_name":"Demo"}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me/channels",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`[{"id":"ch_dm","type":"D","name":"u_owner__u_alex"}]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_dm/posts?since=1768464000000",
			Status: http.StatusOK,
			JSON: json.RawMessage(`{
				"order":["p_dm_1"],
				"posts":{"p_dm_1":{"id":"p_dm_1","create_at":1768464000000,"update_at":1768464060000,"edit_at":1768464060000,"user_id":"u_alex","channel_id":"ch_dm","message":"Hello edited"}}
			}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users?in_channel=ch_dm&page=0&per_page=100",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`[{"id":"u_owner","username":"camille"},{"id":"u_alex","username":"alex","first_name":"Alex","last_name":"Test"}]`),
		},
	)
	c2, err := openTestConnector(t, map[string]string{
		settingURL:   testBaseURL,
		settingToken: testToken,
	}, secondTape)
	if err != nil {
		t.Fatalf("open second: %v", err)
	}

	second, err := c2.Collect(ctx, core.CollectRequest{
		Now:     core.ToUTCISO(contracttest.Now),
		Cursors: first.Cursors,
	})
	if err != nil {
		t.Fatalf("second collect: %v", err)
	}
	if second.FirstPass || len(second.Messages) != 1 || second.Messages[0].Body != "Hello edited" {
		t.Fatalf("expected edited message on second pass: %+v", second)
	}
}

func TestCollectPartialChannelWarning(t *testing.T) {
	ctx := context.Background()
	tape := contracttest.NewTape(
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`{"id":"u_owner","username":"camille"}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users/me/channels",
			Status: http.StatusOK,
			JSON: json.RawMessage(`[
				{"id":"ch_bad","type":"O","display_name":"Broken"},
				{"id":"ch_ok","type":"O","display_name":"General"}
			]`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_bad/posts?per_page=60",
			Status: http.StatusNotFound,
			JSON:   json.RawMessage(`{"message":"not found","status_code":404}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/channels/ch_ok/posts?per_page=60",
			Status: http.StatusOK,
			JSON: json.RawMessage(`{
				"order":["p_1"],
				"posts":{"p_1":{"id":"p_1","create_at":1768464000000,"update_at":1768464000000,"user_id":"u_alex","channel_id":"ch_ok","message":"Hi"}}
			}`),
		},
		contracttest.Exchange{
			Method: http.MethodGet,
			URL:    testBaseURL + "/api/v4/users?in_channel=ch_ok&page=0&per_page=100",
			Status: http.StatusOK,
			JSON:   json.RawMessage(`[]`),
		},
	)
	c, err := openTestConnector(t, map[string]string{
		settingURL:   testBaseURL,
		settingToken: testToken,
	}, tape)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	col, err := c.Collect(ctx, core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if len(col.Warnings) != 1 || len(col.Messages) != 1 {
		t.Fatalf("expected 1 warning and 1 message, got warnings=%v messages=%d", col.Warnings, len(col.Messages))
	}
}
