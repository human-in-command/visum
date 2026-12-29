package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

const testAuthToken = "bridge-test-tok-18"

type fakeBackend struct {
	mu              sync.Mutex
	status          StatusResult
	listConvsFn     func(context.Context, gmproto.ListConversationsRequest_Folder, int64, *gmproto.Cursor) (*gmproto.ListConversationsResponse, error)
	getConvFn       func(context.Context, string) (*gmproto.Conversation, error)
	getOrCreateFn   func(context.Context, string) (*gmproto.Conversation, error)
	fetchMsgsFn     func(context.Context, string, int64, *gmproto.Cursor) (*gmproto.ListMessagesResponse, error)
	sendMsgFn       func(context.Context, *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error)
	markReadFn      func(context.Context, string, string) error
	downloadMediaFn func(context.Context, string, []byte) (io.ReadCloser, error)
	fullImageFn     func(context.Context, string, string) (*gmproto.Message, error)

	mirror        *ChatMirror
	sendCalls     int
	markReadCalls int
	lastSendReq   *gmproto.SendMessageRequest
	convs         map[string]*gmproto.Conversation
	media         map[MediaKey]MediaDescriptor
	echoWaiters   map[string]chan *gmproto.Message
}

var _ Backend = (*fakeBackend)(nil)

func (f *fakeBackend) getSendCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sendCalls
}

func (f *fakeBackend) getMarkReadCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.markReadCalls
}

func newConnectedFakeBackend() *fakeBackend {
	return &fakeBackend{
		status: StatusResult{
			Paired:          true,
			LoggedIn:        true,
			Connected:       true,
			PhoneResponding: true,
			PhoneState:      "responding",
			State:           "connected",
			IsGoogleAccount: true,
			SIMs: []SIMInfo{{
				ParticipantID: "1",
				PhoneNumber:   "+33639980102",
				RCSEnabled:    true,
				IsDefault:     true,
				SIMNumber:     1,
			}},
			StartedAt: "2026-12-14T21:00:00Z",
		},
		convs:       make(map[string]*gmproto.Conversation),
		media:       make(map[MediaKey]MediaDescriptor),
		echoWaiters: make(map[string]chan *gmproto.Message),
	}
}

func (f *fakeBackend) Status() StatusResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeBackend) ChatMirror() *ChatMirror { return f.mirror }

func (f *fakeBackend) ListConversations(ctx context.Context, folder gmproto.ListConversationsRequest_Folder, limit int64, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
	if f.listConvsFn != nil {
		return f.listConvsFn(ctx, folder, limit, cursor)
	}
	return &gmproto.ListConversationsResponse{}, nil
}

func (f *fakeBackend) GetConversation(ctx context.Context, conversationID string) (*gmproto.Conversation, error) {
	if f.getConvFn != nil {
		return f.getConvFn(ctx, conversationID)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.convs[conversationID], nil
}

func (f *fakeBackend) GetOrCreateConversation(ctx context.Context, phone string) (*gmproto.Conversation, error) {
	if f.getOrCreateFn != nil {
		return f.getOrCreateFn(ctx, phone)
	}
	return nil, errors.New("not configured")
}

func (f *fakeBackend) FetchMessages(ctx context.Context, conversationID string, limit int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	if f.fetchMsgsFn != nil {
		return f.fetchMsgsFn(ctx, conversationID, limit, cursor)
	}
	return &gmproto.ListMessagesResponse{}, nil
}

func (f *fakeBackend) SendMessage(ctx context.Context, req *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
	f.mu.Lock()
	f.sendCalls++
	f.lastSendReq = req
	fn := f.sendMsgFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
}

func (f *fakeBackend) MarkRead(ctx context.Context, conversationID, messageID string) error {
	f.mu.Lock()
	f.markReadCalls++
	fn := f.markReadFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, conversationID, messageID)
	}
	return nil
}

func (f *fakeBackend) DownloadMedia(ctx context.Context, mediaID string, key []byte) (io.ReadCloser, error) {
	if f.downloadMediaFn != nil {
		return f.downloadMediaFn(ctx, mediaID, key)
	}
	return nil, errors.New("no media")
}

func (f *fakeBackend) GetFullSizeImage(ctx context.Context, messageID, actionMessageID string) (*gmproto.Message, error) {
	if f.fullImageFn != nil {
		return f.fullImageFn(ctx, messageID, actionMessageID)
	}
	return nil, errors.New("no full image")
}

func (f *fakeBackend) ResolveSIMPayload(conv *gmproto.Conversation) *gmproto.SIMPayload {
	return &gmproto.SIMPayload{Two: 2, SIMNumber: 1}
}

func (f *fakeBackend) CachedConversation(conversationID string) *gmproto.Conversation {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.convs[conversationID]
}

func (f *fakeBackend) CacheConversation(conv *gmproto.Conversation) {
	if conv == nil || conv.GetConversationID() == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.convs[conv.GetConversationID()] = conv
}

func (f *fakeBackend) RememberMedia(descriptors []MediaDescriptor) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, d := range descriptors {
		f.media[MediaKey{ConversationID: d.ConversationID, MessageID: d.MessageID, PartID: d.PartID}] = d
	}
}

func (f *fakeBackend) LookupMedia(key MediaKey) (MediaDescriptor, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.media[key]
	return d, ok
}

func (f *fakeBackend) RegisterEchoWaiter(tmpID string) (<-chan *gmproto.Message, func()) {
	ch := make(chan *gmproto.Message, 1)
	f.mu.Lock()
	f.echoWaiters[tmpID] = ch
	f.mu.Unlock()
	return ch, func() {
		f.mu.Lock()
		delete(f.echoWaiters, tmpID)
		f.mu.Unlock()
	}
}

func (f *fakeBackend) pushEcho(msg *gmproto.Message) {
	f.mu.Lock()
	ch, ok := f.echoWaiters[msg.GetTmpID()]
	if ok {
		delete(f.echoWaiters, msg.GetTmpID())
	}
	f.mu.Unlock()
	if ok {
		ch <- msg
		close(ch)
	}
}

func newTestServer(t *testing.T, fb *fakeBackend, readOnly bool, logBuf *bytes.Buffer) *Server {
	t.Helper()
	seq := 0
	var mu sync.Mutex
	srv, err := NewServer(fb, ServerConfig{
		AuthToken:      testAuthToken,
		ReadOnly:       readOnly,
		EchoWait:       50 * time.Millisecond,
		RequestTimeout: 2 * time.Second,
		Logger:         NewSafeLogger(logBuf),
		NewTmpID: func() string {
			mu.Lock()
			defer mu.Unlock()
			seq++
			return "tmp-test-" + strconv.Itoa(seq)
		},
		Now: func() time.Time {
			return time.Date(2026, 12, 14, 21, 30, 0, 0, time.UTC)
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func doReq(srv http.Handler, method, target, authHeader string, body any, extraHeaders map[string]string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rdr = strings.NewReader(b)
		default:
			raw, _ := json.Marshal(b)
			rdr = bytes.NewReader(raw)
		}
	}
	req := httptest.NewRequest(method, target, rdr)
	req.Host = "127.0.0.1:8765"
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestAuthRequiredOnEveryRoute(t *testing.T) {
	var logs bytes.Buffer
	srv := newTestServer(t, newConnectedFakeBackend(), false, &logs)

	routes := [][2]string{
		{http.MethodGet, "/health"},
		{http.MethodGet, "/status"},
		{http.MethodGet, "/chats"},
		{http.MethodGet, "/chats/101"},
		{http.MethodGet, "/chats/101/participants"},
		{http.MethodGet, "/chats/101/messages"},
		{http.MethodGet, "/chats/101/messages/5001/attachments/p1"},
		{http.MethodPost, "/send"},
		{http.MethodPost, "/chats/101/read"},
		{http.MethodGet, "/nonexistent"},
	}
	for _, rt := range routes {
		for _, badAuth := range []string{"", "Bearer wrong-token-value", "Basic dXNlcjpwYXNz"} {
			rec := doReq(srv, rt[0], rt[1], badAuth, nil, nil)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s auth=%q -> %d, want 401", rt[0], rt[1], badAuth, rec.Code)
			}
			if rec.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("%s %s missing WWW-Authenticate: Bearer", rt[0], rt[1])
			}
			var env ErrorEnvelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.OK || env.Error.Code != "unauthorized" {
				t.Errorf("%s %s unexpected error body: %s", rt[0], rt[1], rec.Body.String())
			}
		}
	}
}

func TestChatsMessagesSincePaginationAndNoAutoMarkRead(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	t1 := time.Date(2026, 12, 14, 21, 0, 0, 0, time.UTC).UnixMicro()
	t2 := time.Date(2026, 12, 14, 21, 10, 0, 0, time.UTC).UnixMicro()
	conv := &gmproto.Conversation{
		ConversationID:       "101",
		Name:                 "Nadia Essai",
		Unread:               true,
		DefaultOutgoingID:    "1",
		Type:                 gmproto.ConversationType_RCS,
		Status:               gmproto.ConversationStatus_ACTIVE,
		LastMessageTimestamp: t2,
		Participants: []*gmproto.Participant{{
			ID:        &gmproto.SmallInfo{Type: gmproto.IdentifierType_PHONE, Number: "+33639980199", ParticipantID: "42"},
			FullName:  "Nadia Essai",
			IsVisible: true,
		}},
	}
	fb.listConvsFn = func(_ context.Context, folder gmproto.ListConversationsRequest_Folder, _ int64, _ *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
		if folder != gmproto.ListConversationsRequest_INBOX {
			t.Errorf("unexpected folder %v", folder)
		}
		return &gmproto.ListConversationsResponse{
			Conversations: []*gmproto.Conversation{conv},
			Cursor:        &gmproto.Cursor{LastItemID: "101", LastItemTimestamp: t2},
		}, nil
	}
	fb.fetchMsgsFn = func(_ context.Context, convID string, _ int64, _ *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		return &gmproto.ListMessagesResponse{
			TotalMessages: 2,
			Cursor:        &gmproto.Cursor{LastItemID: "5001", LastItemTimestamp: t1},
			Messages: []*gmproto.Message{
				{
					MessageID:      "5002",
					ConversationID: convID,
					ParticipantID:  "42",
					Timestamp:      t2,
					Type:           4,
					MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_INCOMING_COMPLETE},
					MessageInfo:    []*gmproto.MessageInfo{{Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: "Recent"}}}},
				},
				{
					MessageID:      "5001",
					ConversationID: convID,
					ParticipantID:  "1",
					Timestamp:      t1,
					Type:           1,
					MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_OUTGOING_COMPLETE},
					MessageInfo:    []*gmproto.MessageInfo{{Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: "Older"}}}},
				},
			},
		}, nil
	}

	srv := newTestServer(t, fb, false, &logs)
	auth := "Bearer " + testAuthToken

	rec := doReq(srv, http.MethodGet, "/chats?folder=inbox&limit=25", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /chats -> %d: %s", rec.Code, rec.Body.String())
	}
	var chatsEnv struct {
		OK      bool            `json:"ok"`
		Results ChatsListResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &chatsEnv); err != nil {
		t.Fatalf("unmarshal chats: %v", err)
	}
	if !chatsEnv.OK || len(chatsEnv.Results.Data) != 1 || !chatsEnv.Results.Data[0].Unread || !chatsEnv.Results.Pagination.HasMore {
		t.Fatalf("unexpected chats result: %+v", chatsEnv.Results)
	}

	rec = doReq(srv, http.MethodGet, "/chats/101/messages?since=2026-12-14T21:05:00Z", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /messages -> %d: %s", rec.Code, rec.Body.String())
	}
	var msgsEnv struct {
		OK      bool               `json:"ok"`
		Results MessagesListResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &msgsEnv); err != nil {
		t.Fatalf("unmarshal messages: %v", err)
	}
	if len(msgsEnv.Results.Data) != 1 || msgsEnv.Results.Data[0].ID != "5002" {
		t.Fatalf("since filter mismatch: %+v", msgsEnv.Results.Data)
	}
	if msgsEnv.Results.Pagination.HasMore || msgsEnv.Results.Pagination.NextCursor != "" {
		t.Errorf("expected pagination stopped after crossing since, got %+v", msgsEnv.Results.Pagination)
	}

	if fb.getMarkReadCalls() != 0 {
		t.Errorf("GET routes called MarkRead %d times, want 0", fb.getMarkReadCalls())
	}

	rec = doReq(srv, http.MethodPost, "/chats/101/read", auth, ReadRequest{MessageID: "5002"}, nil)
	if rec.Code != http.StatusOK || fb.getMarkReadCalls() != 1 {
		t.Fatalf("POST /read -> %d (calls=%d): %s", rec.Code, fb.getMarkReadCalls(), rec.Body.String())
	}
}

func TestSendIdempotencyEchoPendingAndFailureClassification(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	fb.CacheConversation(&gmproto.Conversation{
		ConversationID:    "101",
		DefaultOutgoingID: "1",
		Type:              gmproto.ConversationType_RCS,
	})
	fb.sendMsgFn = func(_ context.Context, req *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		fb.pushEcho(&gmproto.Message{
			MessageID:      "9001",
			ConversationID: req.GetConversationID(),
			TmpID:          req.GetTmpID(),
			Timestamp:      time.Date(2026, 12, 14, 21, 30, 0, 0, time.UTC).UnixMicro(),
			MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_OUTGOING_COMPLETE},
		})
		return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
	}

	srv := newTestServer(t, fb, false, &logs)
	auth := "Bearer " + testAuthToken

	rec := doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Hello"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing Idempotency-Key -> %d, want 400", rec.Code)
	}

	hdr := map[string]string{"Idempotency-Key": "visum-PF-10-hash"}
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Hello"}, hdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /send -> %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		OK      bool       `json:"ok"`
		Results SendResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal send: %v", err)
	}
	if env.Results.MessageID == nil || *env.Results.MessageID != "9001" || env.Results.Pending || env.Results.IdempotentReplay {
		t.Fatalf("unexpected send result: %+v", env.Results)
	}
	if fb.getSendCalls() != 1 {
		t.Fatalf("sendCalls = %d, want 1", fb.getSendCalls())
	}

	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Hello"}, hdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("replay POST /send -> %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Results.IdempotentReplay {
		t.Fatalf("expected idempotent_replay=true, got %+v", env.Results)
	}
	if fb.getSendCalls() != 1 {
		t.Fatalf("sendCalls after replay = %d, want 1", fb.getSendCalls())
	}

	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Changed"}, hdr)
	if rec.Code != http.StatusConflict || fb.getSendCalls() != 1 {
		t.Fatalf("conflict POST /send -> %d (calls=%d)", rec.Code, fb.getSendCalls())
	}

	fb.mu.Lock()
	fb.sendMsgFn = func(_ context.Context, _ *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
	}
	fb.mu.Unlock()
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Pending"}, map[string]string{"Idempotency-Key": "visum-PF-11-pend"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pending POST /send -> %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Results.Pending || env.Results.MessageID != nil {
		t.Fatalf("expected pending=true & message_id=nil, got %+v", env.Results)
	}

	fb.mu.Lock()
	fb.sendMsgFn = func(_ context.Context, _ *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		return nil, libgm.ErrPhoneNotResponding
	}
	fb.mu.Unlock()
	callsBefore := fb.getSendCalls()
	timeoutHdr := map[string]string{"Idempotency-Key": "visum-PF-12-timeout"}
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Timeout"}, timeoutHdr)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("timeout POST /send -> %d, want 504", rec.Code)
	}
	var errEnv ErrorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil || errEnv.Error.Certain {
		t.Fatalf("expected certain=false on 504, got %+v", errEnv)
	}
	if fb.getSendCalls() != callsBefore+1 {
		t.Fatalf("SendMessage retried on timeout: calls=%d", fb.getSendCalls())
	}
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Timeout"}, timeoutHdr)
	if rec.Code != http.StatusBadGateway || fb.getSendCalls() != callsBefore+1 {
		t.Fatalf("replay after uncertain -> %d (calls=%d), want 502 with zero replay", rec.Code, fb.getSendCalls())
	}

	// The key is released, so a retry after the fix is not stuck.
	fb.mu.Lock()
	fb.sendMsgFn = func(_ context.Context, _ *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_FAILURE_4}, nil
	}
	fb.mu.Unlock()
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Fail4"}, map[string]string{"Idempotency-Key": "visum-PF-13-f4"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("FAILURE_4 -> %d, want 422", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errEnv); err != nil || !errEnv.Error.Certain || errEnv.Error.Code != "not_default_sms_app" {
		t.Fatalf("unexpected FAILURE_4 envelope: %+v", errEnv)
	}
	fb.mu.Lock()
	fb.sendMsgFn = func(_ context.Context, _ *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		return &gmproto.SendMessageResponse{Status: gmproto.SendMessageResponse_SUCCESS}, nil
	}
	fb.mu.Unlock()
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Fail4"}, map[string]string{"Idempotency-Key": "visum-PF-13-f4"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry after certain 422 -> %d, want 202 (released key)", rec.Code)
	}

	// A known key answers its cached outcome, never a false 412.
	fb.mu.Lock()
	fb.status.State = "disconnected"
	fb.status.Connected = false
	fb.mu.Unlock()
	callsBefore = fb.getSendCalls()
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Offline"}, map[string]string{"Idempotency-Key": "visum-PF-14-off"})
	if rec.Code != http.StatusPreconditionFailed || fb.getSendCalls() != callsBefore {
		t.Fatalf("disconnected new key -> %d (calls=%d), want 412 with 0 calls", rec.Code, fb.getSendCalls())
	}
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Hello"}, hdr)
	if rec.Code != http.StatusOK || fb.getSendCalls() != callsBefore {
		t.Fatalf("disconnected replay of succeeded key -> %d (calls=%d), want cached 200", rec.Code, fb.getSendCalls())
	}
	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Timeout"}, timeoutHdr)
	if rec.Code != http.StatusBadGateway || fb.getSendCalls() != callsBefore {
		t.Fatalf("disconnected replay of uncertain key -> %d (calls=%d), want cached 502", rec.Code, fb.getSendCalls())
	}
}

func TestAttachmentDownloadSizeCapAndReadOnlyMode(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	fb.RememberMedia([]MediaDescriptor{
		{
			ConversationID: "101",
			MessageID:      "5010",
			PartID:         "act-1",
			MediaID:        "media-ok",
			DecryptionKey:  []byte("secret-media-decryption-key-1234"),
			Filename:       "report.pdf",
			MimeType:       "application/pdf",
			Size:           11,
		},
		{
			ConversationID: "101",
			MessageID:      "5010",
			PartID:         "act-big",
			MediaID:        "media-big",
			DecryptionKey:  []byte("secret-media-decryption-key-1234"),
			Filename:       "huge.bin",
			MimeType:       "application/octet-stream",
			Size:           MaxAttachmentBytes + 1,
		},
	})
	fb.downloadMediaFn = func(_ context.Context, mediaID string, _ []byte) (io.ReadCloser, error) {
		if mediaID == "media-ok" {
			return io.NopCloser(strings.NewReader("%PDF-sample")), nil
		}
		return nil, errors.New("unexpected media id")
	}

	srv := newTestServer(t, fb, true, &logs)
	auth := "Bearer " + testAuthToken

	rec := doReq(srv, http.MethodGet, "/chats/101/messages/5010/attachments/act-1", auth, nil, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "%PDF-sample" {
		t.Fatalf("attachment download -> %d: %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/pdf" || rec.Header().Get("X-Attachment-Filename") != "report.pdf" {
		t.Errorf("unexpected attachment headers: %+v", rec.Header())
	}

	rec = doReq(srv, http.MethodGet, "/chats/101/messages/5010/attachments/act-big", auth, nil, nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized attachment -> %d, want 413", rec.Code)
	}

	rec = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: "101", Text: "Blocked"}, map[string]string{"Idempotency-Key": "visum-PF-ro-1"})
	if rec.Code != http.StatusForbidden || fb.getSendCalls() != 0 {
		t.Fatalf("read-only POST /send -> %d (calls=%d), want 403", rec.Code, fb.getSendCalls())
	}
	rec = doReq(srv, http.MethodPost, "/chats/101/read", auth, ReadRequest{MessageID: "5010"}, nil)
	if rec.Code != http.StatusForbidden || fb.getMarkReadCalls() != 0 {
		t.Fatalf("read-only POST /read -> %d (calls=%d), want 403", rec.Code, fb.getMarkReadCalls())
	}
}

func TestLogsContainZeroSecretsContentOrContacts(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()

	canaryBody := "CANARY_BODY_PRIVATE_TEXT_9876"
	canaryPhone := "+33639980177"
	canaryName := "CANARY_CONTACT_NAME_XYZ"
	canaryConv := "CANARY_CONV_ID_777"
	canaryMsg := "CANARY_MSG_ID_888"
	canaryErr := "upstream error leaking user@example.test and cookie=CANARY_COOKIE_VAL"

	fb.CacheConversation(&gmproto.Conversation{
		ConversationID:    canaryConv,
		Name:              canaryName,
		DefaultOutgoingID: "1",
		Participants: []*gmproto.Participant{{
			ID:        &gmproto.SmallInfo{Type: gmproto.IdentifierType_PHONE, Number: canaryPhone, ParticipantID: "42"},
			FullName:  canaryName,
			IsVisible: true,
		}},
	})
	fb.fetchMsgsFn = func(_ context.Context, _ string, _ int64, _ *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		return nil, events.HTTPError{Action: canaryErr, Resp: &http.Response{StatusCode: http.StatusInternalServerError}}
	}
	fb.sendMsgFn = func(_ context.Context, _ *gmproto.SendMessageRequest) (*gmproto.SendMessageResponse, error) {
		return nil, errors.New(canaryErr)
	}

	srv := newTestServer(t, fb, false, &logs)
	auth := "Bearer " + testAuthToken

	_ = doReq(srv, http.MethodGet, "/chats/"+canaryConv+"/messages", auth, nil, nil)
	_ = doReq(srv, http.MethodPost, "/send", auth, SendRequest{ConversationID: canaryConv, Text: canaryBody}, map[string]string{"Idempotency-Key": "visum-PF-log-1"})
	_ = doReq(srv, http.MethodGet, "/chats/"+canaryConv+"/messages/"+canaryMsg+"/attachments/p1", "Bearer wrong-canary-tok", nil, nil)

	out := logs.String()
	if out == "" {
		t.Fatal("expected structured HTTP log lines, got empty log buffer")
	}
	for _, forbidden := range []string{
		testAuthToken,
		"wrong-canary-tok",
		canaryBody,
		canaryPhone,
		canaryName,
		canaryConv,
		canaryMsg,
		"CANARY_COOKIE_VAL",
		"user@example.test",
	} {
		if strings.Contains(out, forbidden) {
			t.Errorf("bridge logs leaked sensitive value %q:\n%s", forbidden, out)
		}
	}
}

func TestSendByPhoneAndReadbackResolution(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	fb.getOrCreateFn = func(_ context.Context, phone string) (*gmproto.Conversation, error) {
		if phone != "+33639980199" {
			t.Errorf("unexpected phone %q", phone)
		}
		return &gmproto.Conversation{
			ConversationID:    "202",
			DefaultOutgoingID: "1",
			Type:              gmproto.ConversationType_SMS,
		}, nil
	}
	fb.fetchMsgsFn = func(_ context.Context, convID string, _ int64, _ *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		fb.mu.Lock()
		tmpID := fb.lastSendReq.GetTmpID()
		fb.mu.Unlock()
		return &gmproto.ListMessagesResponse{
			Messages: []*gmproto.Message{{
				MessageID:      "8801",
				ConversationID: convID,
				TmpID:          tmpID,
				Timestamp:      time.Date(2026, 12, 14, 21, 30, 0, 0, time.UTC).UnixMicro(),
				MessageStatus:  &gmproto.MessageStatus{Status: gmproto.MessageStatusType_OUTGOING_DELIVERED},
			}},
		}, nil
	}

	srv := newTestServer(t, fb, false, &logs)
	auth := "Bearer " + testAuthToken
	rec := doReq(srv, http.MethodPost, "/send", auth,
		SendRequest{Phone: "+33639980199", Text: "First message"},
		map[string]string{"Idempotency-Key": "visum-PF-phone-1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /send by phone -> %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		OK      bool       `json:"ok"`
		Results SendResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if env.Results.ConversationID != "202" || env.Results.MessageID == nil || *env.Results.MessageID != "8801" || env.Results.Pending {
		t.Fatalf("unexpected phone send result: %+v", env.Results)
	}
}

func TestDNSRebindingBrowserOriginPathTraversalAndPanicIsolation(t *testing.T) {
	var logs bytes.Buffer
	fb := newConnectedFakeBackend()
	fetchCalls := 0
	fb.fetchMsgsFn = func(_ context.Context, _ string, _ int64, _ *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
		fetchCalls++
		panic("CANARY_PANIC_SECRET_VALUE")
	}
	srv := newTestServer(t, fb, false, &logs)
	auth := "Bearer " + testAuthToken

	for _, badHost := range []string{"evil.example:8765", "192.0.2.1:8765", ""} {
		req := httptest.NewRequest(http.MethodGet, "/status", nil)
		req.Host = badHost
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("Host=%q -> %d, want 403", badHost, rec.Code)
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != "forbidden_host" {
			t.Errorf("Host=%q unexpected body: %s", badHost, rec.Body.String())
		}
	}

	for _, okHost := range []string{"[::1]:8765", "localhost:8765"} {
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Host = okHost
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("Host=%q -> %d, want 200", okHost, rec.Code)
		}
	}

	for _, hdrs := range []map[string]string{
		{"Origin": "http://evil.example"},
		{"Origin": "http://127.0.0.1:8765"},
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-origin"},
	} {
		rec := doReq(srv, http.MethodGet, "/status", auth, nil, hdrs)
		if rec.Code != http.StatusForbidden {
			t.Errorf("headers=%v -> %d, want 403", hdrs, rec.Code)
		}
		var env ErrorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Error.Code != "forbidden_origin" {
			t.Errorf("headers=%v unexpected body: %s", hdrs, rec.Body.String())
		}
	}

	for _, badPath := range []string{
		"/chats/..%2F..%2Fetc%2Fpasswd/messages",
		"/chats/101/messages/5001/attachments/..%5Csecret",
	} {
		rec := doReq(srv, http.MethodGet, badPath, auth, nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("path=%q -> %d, want 400", badPath, rec.Code)
		}
	}
	if fetchCalls != 0 {
		t.Errorf("encoded path traversal reached backend %d times, want 0", fetchCalls)
	}

	rec := doReq(srv, http.MethodGet, "/chats/101/messages", auth, nil, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic handler -> %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "CANARY_PANIC_SECRET_VALUE") || strings.Contains(logs.String(), "CANARY_PANIC_SECRET_VALUE") {
		t.Errorf("panic value leaked into response or logs")
	}
}

func TestHandleStatusPhoneSilentAndDisconnected(t *testing.T) {
	fb := newConnectedFakeBackend()
	srv := newTestServer(t, fb, false, &bytes.Buffer{})
	srv.phoneSilent.Store(true)
	auth := "Bearer " + testAuthToken

	rec := doReq(srv, http.MethodGet, "/status", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status connected+silent -> %d", rec.Code)
	}
	var env struct {
		OK      bool         `json:"ok"`
		Results StatusResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !env.Results.Connected || env.Results.PhoneResponding || env.Results.PhoneState != "unreachable" {
		t.Fatalf("connected+silent status = %+v, want connected=true phone_responding=false phone_state=unreachable", env.Results)
	}

	fb.mu.Lock()
	fb.status.Connected = false
	fb.status.State = "disconnected"
	fb.status.PhoneState = "unknown"
	fb.mu.Unlock()

	rec = doReq(srv, http.MethodGet, "/status", auth, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status disconnected+silent -> %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode disconnected status: %v", err)
	}
	if env.Results.Connected || env.Results.PhoneResponding || env.Results.PhoneState != "unknown" {
		t.Fatalf("disconnected+silent status = %+v, want connected=false phone_responding=false phone_state=unknown", env.Results)
	}
}
