package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

func newEchoingBackend(status gmproto.MessageStatusType) *fakeBackend {
	fb := newConnectedFakeBackend()
	fb.CacheConversation(&gmproto.Conversation{ConversationID: "101", DefaultOutgoingID: "1"})
	fb.sendMsgFn = func(_ context.Context, req *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		fb.pushEcho(&gmproto.Message{
			MessageID:      "9001",
			ConversationID: req.GetConversationID(),
			TmpID:          req.GetTmpID(),
			MessageStatus:  &gmproto.MessageStatus{Status: status},
		})
		return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
	}
	return fb
}

func TestSendFailedEchoIsUncertain(t *testing.T) {
	for _, status := range []gmproto.MessageStatusType{
		gmproto.MessageStatusType_OUTGOING_FAILED_GENERIC,
		gmproto.MessageStatusType_OUTGOING_CANCELED,
		gmproto.MessageStatusType_MESSAGE_STATUS_OUTGOING_FAILED_EMERGENCY_PROTOCOL_DETERMINATION_MESSAGE,
	} {
		t.Run(status.String(), func(t *testing.T) {
			var logs bytes.Buffer
			fb := newEchoingBackend(status)
			srv := newTestServer(t, fb, false, &logs)
			body := SendRequest{ConversationID: "101", Text: "Hello"}
			hdr := map[string]string{"Idempotency-Key": "visum-PF-1223"}

			for attempt := range 2 {
				rec := doReq(srv, http.MethodPost, "/send", "Bearer "+testAuthToken, body, hdr)
				var env struct {
					OK    bool      `json:"ok"`
					Error ErrorBody `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if rec.Code != http.StatusBadGateway || env.OK || env.Error.Code != "send_uncertain" || env.Error.Certain {
					t.Fatalf("attempt %d -> %d: %s", attempt, rec.Code, rec.Body.String())
				}
				if attempt == 0 && !strings.Contains(env.Error.Message, status.String()) {
					t.Errorf("message does not name the status: %q", env.Error.Message)
				}
			}
			if fb.getSendCalls() != 1 {
				t.Fatalf("sendCalls = %d, want 1", fb.getSendCalls())
			}
			_, stored, found := srv.idempotency.Lookup("visum-PF-1223", HashSendPayload(body))
			if !found || stored.State != IdempotencyUncertain || stored.SendResult != nil {
				t.Fatalf("idempotency record = %+v, found = %v", stored, found)
			}
		})
	}
}

func TestSendNonFailedEchoStaysSent(t *testing.T) {
	for _, status := range []gmproto.MessageStatusType{
		gmproto.MessageStatusType_OUTGOING_COMPLETE,
		gmproto.MessageStatusType_OUTGOING_DELIVERED,
		gmproto.MessageStatusType_OUTGOING_DISPLAYED,
		gmproto.MessageStatusType_OUTGOING_SENDING,
		gmproto.MessageStatusType_STATUS_UNKNOWN,
	} {
		t.Run(status.String(), func(t *testing.T) {
			var logs bytes.Buffer
			srv := newTestServer(t, newEchoingBackend(status), false, &logs)
			rec := doReq(srv, http.MethodPost, "/send", "Bearer "+testAuthToken,
				SendRequest{ConversationID: "101", Text: "Hello"}, map[string]string{"Idempotency-Key": "visum-PF-1223"})
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"sent"`) {
				t.Fatalf("POST /send -> %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
