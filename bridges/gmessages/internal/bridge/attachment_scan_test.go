package bridge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

const scanTarget = "/chats/101/messages/7001/attachments/act-old"

func newPagedMediaBackend(targetPage, lastPage int, calls *[]string) *fakeBackend {
	fb := newConnectedFakeBackend()
	fb.fetchMsgsFn = func(_ context.Context, _ string, _ int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		*calls = append(*calls, cursor.GetLastItemID())
		page := len(*calls)
		msg := &gmproto.Message{MessageID: strconv.Itoa(8000 + page), ConversationID: "101"}
		if page == targetPage {
			msg.MessageID = "7001"
			msg.MessageInfo = []*gmproto.MessageInfo{{
				ActionMessageID: new("act-old"),
				Data: &gmproto.MessageInfo_MediaContent{
					MediaContent: &gmproto.MediaContent{MediaID: "media-old", MediaName: "old.pdf"},
				},
			}}
		}
		resp := &gmproto.ListMessagesResponse{Messages: []*gmproto.Message{msg}}
		if page < lastPage {
			resp.Cursor = &gmproto.Cursor{LastItemID: msg.MessageID, LastItemTimestamp: int64(1000 - page)}
		}
		return resp, nil
	}
	fb.downloadMediaFn = func(context.Context, string, []byte) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("old-bytes")), nil
	}
	return fb
}

func TestAttachmentLookupPaginatesHistory(t *testing.T) {
	cases := []struct {
		name       string
		targetPage int
		lastPage   int
		wantStatus int
		wantCalls  int
	}{
		{"found on page 3", 3, 5, http.StatusOK, 3},
		{"found on the last allowed page", maxAttachmentScanPages, 100, http.StatusOK, maxAttachmentScanPages},
		{"absent from whole history", 0, 4, http.StatusNotFound, 4},
		{"page cap with endless cursors", 0, 1000, http.StatusNotFound, maxAttachmentScanPages},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			var calls []string
			srv := newTestServer(t, newPagedMediaBackend(tc.targetPage, tc.lastPage, &calls), true, &logs)
			rec := doReq(srv, http.MethodGet, scanTarget, "Bearer "+testAuthToken, nil, nil)
			if rec.Code != tc.wantStatus || len(calls) != tc.wantCalls {
				t.Fatalf("download -> %d after %d pages: %s", rec.Code, len(calls), rec.Body.String())
			}
			if tc.wantStatus == http.StatusOK && rec.Body.String() != "old-bytes" {
				t.Errorf("body = %q", rec.Body.String())
			}
			if len(calls) > 1 && (calls[0] != "" || calls[1] != "8001") {
				t.Errorf("cursors = %q", calls)
			}
		})
	}
}

func TestAttachmentLookupStopsOnRepeatedCursor(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	calls := 0
	fb.fetchMsgsFn = func(context.Context, string, int64, *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		calls++
		return &gmproto.ListMessagesResponse{
			Messages: []*gmproto.Message{{MessageID: "8001", ConversationID: "101"}},
			Cursor:   &gmproto.Cursor{LastItemID: "8001", LastItemTimestamp: 1},
		}, nil
	}
	srv := newTestServer(t, fb, true, &logs)
	rec := doReq(srv, http.MethodGet, scanTarget, "Bearer "+testAuthToken, nil, nil)
	if rec.Code != http.StatusNotFound || calls != 2 {
		t.Fatalf("download -> %d after %d pages", rec.Code, calls)
	}
}
