package bluesky

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSessionDIDDocRefreshAndErrors(t *testing.T) {
	ctx := context.Background()

	t.Run("didDoc pds resolution and single refresh on ExpiredToken", func(t *testing.T) {
		var calls []string
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
		}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			calls = append(calls, req.Method+" "+req.URL.String())
			switch {
			case req.URL.String() == testBaseURL+"/xrpc/"+createSessionNSID:
				if req.Header.Get(ChatProxyHeader) != "" {
					t.Fatal("createSession must not send Atproto-Proxy")
				}
				return jsonResponse(http.StatusOK, `{
					"accessJwt":"`+testAccessJWT+`",
					"refreshJwt":"`+testRefreshJWT+`",
					"handle":"`+testHandle+`",
					"did":"`+testOwnerDID+`",
					"didDoc":{"service":[{"id":"#atproto_pds","type":"AtprotoPersonalDataServer","serviceEndpoint":"`+testDelegated+`"}]}
				}`), nil
			case req.URL.String() == testDelegated+"/xrpc/"+getConvoNSID+"?convoId=c1" &&
				req.Header.Get("Authorization") == "Bearer "+testAccessJWT:
				if req.Header.Get(ChatProxyHeader) != ChatProxyValue {
					t.Fatalf("missing proxy header: %q", req.Header.Get(ChatProxyHeader))
				}
				return jsonResponse(http.StatusBadRequest, `{"error":"ExpiredToken","message":"Token has expired"}`), nil
			case req.URL.String() == testDelegated+"/xrpc/"+refreshSessionNSID:
				if req.Header.Get(ChatProxyHeader) != "" {
					t.Fatal("refreshSession must not send Atproto-Proxy")
				}
				if req.Header.Get("Authorization") != "Bearer "+testRefreshJWT {
					t.Fatalf("unexpected refresh auth: %q", req.Header.Get("Authorization"))
				}
				return jsonResponse(http.StatusOK, `{
					"accessJwt":"synthetic-access-jwt-2",
					"refreshJwt":"synthetic-refresh-jwt-2",
					"handle":"`+testHandle+`",
					"did":"`+testOwnerDID+`"
				}`), nil
			case req.URL.String() == testDelegated+"/xrpc/"+getConvoNSID+"?convoId=c1" &&
				req.Header.Get("Authorization") == "Bearer synthetic-access-jwt-2":
				return jsonResponse(http.StatusOK, `{"convo":{"id":"c1","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"}]}}`), nil
			default:
				return jsonResponse(http.StatusNotFound, `{"error":"NotFound"}`), nil
			}
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		members, err := c.ChatMembers(ctx, "bsky:c1")
		if err != nil || len(members) != 1 {
			t.Fatalf("ChatMembers failed: members=%+v err=%v", members, err)
		}
		if len(calls) != 4 {
			t.Fatalf("expected 4 calls (createSession, getConvo, refreshSession, getConvo), got %d: %v", len(calls), calls)
		}
	})

	t.Run("bad token scope returns CodeAuthRequired", func(t *testing.T) {
		c, err := openTestConnector(t, map[string]string{
			settingHandle:      testHandle,
			settingAppPassword: testAppPassword,
			settingPDSURL:      testBaseURL,
		}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, createSessionNSID) {
				return jsonResponse(http.StatusOK, `{"accessJwt":"`+testAccessJWT+`","refreshJwt":"`+testRefreshJWT+`","handle":"`+testHandle+`","did":"`+testOwnerDID+`"}`), nil
			}
			return jsonResponse(http.StatusBadRequest, `{"error":"InvalidRequest","message":"Bad token scope"}`), nil
		}))
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		_, err = c.Collect(ctx, core.CollectRequest{Now: "2026-01-15T09:00:00Z"})
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
			t.Fatalf("expected CodeAuthRequired, got %+v", err)
		}
		if !strings.Contains(strings.ToLower(ce.Reason), "app password") {
			t.Fatalf("expected bad_token_scope reason, got %q", ce.Reason)
		}
	})
}

func TestCollectFirstPassIncrementalPartialAndScope(t *testing.T) {
	ctx := context.Background()

	cNoop, err := openTestConnector(t, map[string]string{
		settingHandle:      testHandle,
		settingAppPassword: testAppPassword,
		settingPDSURL:      testBaseURL,
	}, stubRoundTripper(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected HTTP call for no-op scope: %s", req.URL.String())
		return nil, nil
	}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, scope := range []core.CollectScope{core.CollectWithoutTeams, core.CollectNotes} {
		col, err := cNoop.Collect(ctx, core.CollectRequest{
			Scope:   scope,
			Cursors: core.ConnectorCursors{"chats": json.RawMessage(`{"log_cursor":"rev1"}`)},
		})
		if err != nil || string(col.Cursors["chats"]) != `{"log_cursor":"rev1"}` {
			t.Fatalf("scope %q failed: col=%+v err=%v", scope, col, err)
		}
	}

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
				"convos":[
					{"id":"c1","rev":"r1","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"},{"did":"`+testPeerDID+`","handle":"alex.example.test","displayName":"Alex"}]},
					{"id":"c_err","rev":"r2","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"}]}
				]
			}`), nil
		case "/xrpc/" + getMessagesNSID + "?convoId=c1&limit=50":
			return jsonResponse(http.StatusOK, `{
				"messages":[
					{"$type":"`+messageViewType+`","id":"m1","rev":"r10","text":"Hi","sentAt":"2026-01-15T08:00:00Z","sender":{"did":"`+testPeerDID+`"}}
				]
			}`), nil
		case "/xrpc/" + getMessagesNSID + "?convoId=c_err&limit=50":
			return jsonResponse(http.StatusForbidden, `{"error":"Forbidden","message":"blocked"}`), nil
		case "/xrpc/" + getLogNSID + "?":
			return jsonResponse(http.StatusOK, `{"cursor":"rev_10","logs":[]}`), nil
		case "/xrpc/" + getLogNSID + "?cursor=rev_10":
			return jsonResponse(http.StatusOK, `{
				"cursor":"rev_12",
				"logs":[
					{"$type":"`+logCreateMessageType+`","rev":"rev_11","convoId":"c1","message":{"$type":"`+messageViewType+`","id":"m1","rev":"r10","text":"Hi","sentAt":"2026-01-15T08:00:00Z","sender":{"did":"`+testPeerDID+`"}}},
					{"$type":"`+logCreateMessageType+`","rev":"rev_12","convoId":"c2","message":{"$type":"`+messageViewType+`","id":"m2","rev":"r12","text":"New DM","sentAt":"2026-01-15T08:05:00Z","sender":{"did":"`+testPeerDID+`"}}}
				]
			}`), nil
		case "/xrpc/" + getLogNSID + "?cursor=rev_12":
			return jsonResponse(http.StatusOK, `{"cursor":"rev_12","logs":[]}`), nil
		case "/xrpc/" + getConvoNSID + "?convoId=c2":
			return jsonResponse(http.StatusOK, `{"convo":{"id":"c2","members":[{"did":"`+testOwnerDID+`","handle":"`+testHandle+`"},{"did":"`+testPeerDID+`","handle":"alex.example.test"}]}}`), nil
		default:
			return jsonResponse(http.StatusNotFound, `{}`), nil
		}
	}))
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	first, err := c.Collect(ctx, core.CollectRequest{Now: "2026-01-15T08:01:00Z"})
	if err != nil {
		t.Fatalf("first collect: %v", err)
	}
	if !first.FirstPass || len(first.InitialSections) != 1 || first.InitialSections[0] != "chats" {
		t.Fatalf("expected FirstPass with chats section: %+v", first)
	}
	if len(first.Messages) != 1 || len(first.Channels) != 1 || len(first.Warnings) != 1 {
		t.Fatalf("unexpected first collect result: msgs=%d chs=%d warnings=%v", len(first.Messages), len(first.Channels), first.Warnings)
	}

	second, err := c.Collect(ctx, core.CollectRequest{
		Now:     "2026-01-15T08:06:00Z",
		Cursors: first.Cursors,
	})
	if err != nil {
		t.Fatalf("second collect: %v", err)
	}
	if second.FirstPass || len(second.Messages) != 1 || second.Messages[0].Ref != "bsky:c2:m2" || len(second.Channels) != 1 {
		t.Fatalf("unexpected second collect: %+v", second)
	}
}
