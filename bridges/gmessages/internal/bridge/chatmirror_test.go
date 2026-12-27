package bridge

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

var mirrorNow = time.Date(2026, 12, 14, 21, 30, 0, 0, time.UTC)

func mirrorConv(id string, minute int, unread bool) *gmproto.Conversation {
	return &gmproto.Conversation{
		ConversationID:       id,
		LatestMessageID:      "m-" + id + "-" + strconv.Itoa(minute),
		LastMessageTimestamp: mirrorNow.Add(time.Duration(minute-1000) * time.Minute).UnixMicro(),
		Unread:               unread,
		Status:               gmproto.ConversationStatus_ACTIVE,
	}
}

func readInto(m *ChatMirror, now time.Time, more bool, convs ...*gmproto.Conversation) {
	resp := &gmproto.ListConversationsResponse{Conversations: convs}
	if more {
		last := convs[len(convs)-1]
		resp.Cursor = &gmproto.Cursor{LastItemID: last.GetConversationID(), LastItemTimestamp: last.GetLastMessageTimestamp()}
	}
	m.store(m.begin(), now, resp)
}

func pageIDs(page chatPage) string {
	out := ""
	for _, conv := range page.convs {
		out += conv.GetConversationID()
	}
	return out
}

func wantPage(t *testing.T, m *ChatMirror, now time.Time, want string) chatPage {
	t.Helper()
	page, state := m.page(now, 50, nil, false)
	if state != mirrorServed || pageIDs(page) != want {
		t.Fatalf("page = %q (state %d), want %q from memory", pageIDs(page), state, want)
	}
	return page
}

func wantStale(t *testing.T, m *ChatMirror, now time.Time) {
	t.Helper()
	if _, state := m.page(now, 50, nil, false); state != mirrorStale {
		t.Fatalf("state = %d, want a new read of the phone", state)
	}
}

func TestMirrorReadsAtStartAfterAGapAndSlowly(t *testing.T) {
	m := NewChatMirror()
	wantStale(t, m, mirrorNow)
	readInto(m, mirrorNow, false, mirrorConv("a", 2, false), mirrorConv("b", 1, false))
	wantPage(t, m, mirrorNow.Add(chatListSafetyInterval-time.Second), "ab")
	wantStale(t, m, mirrorNow.Add(chatListSafetyInterval))
	m.Invalidate()
	wantStale(t, m, mirrorNow)
}

func TestMirrorFollowsLiveEvents(t *testing.T) {
	m := NewChatMirror()
	readInto(m, mirrorNow, false, mirrorConv("a", 2, false), mirrorConv("b", 1, false))

	m.ApplyConversation(mirrorConv("b", 3, true), mirrorNow)
	if page := wantPage(t, m, mirrorNow, "ba"); !page.convs[0].GetUnread() {
		t.Fatal("unread state of the event must be served")
	}
	archived := mirrorConv("a", 2, false)
	archived.Status = gmproto.ConversationStatus_ARCHIVED
	m.ApplyConversation(archived, mirrorNow)
	wantPage(t, m, mirrorNow, "b")
}

func TestMirrorMessageAheadOfItsConversation(t *testing.T) {
	m := NewChatMirror()
	readInto(m, mirrorNow, false, mirrorConv("a", 1, false))
	next := mirrorConv("a", 5, true)

	m.ApplyMessage("a", next.GetLatestMessageID(), next.GetLastMessageTimestamp())
	wantStale(t, m, mirrorNow)
	m.ApplyConversation(next, mirrorNow)
	wantPage(t, m, mirrorNow, "a")

	m.ApplyMessage("a", next.GetLatestMessageID(), next.GetLastMessageTimestamp())
	m.ApplyMessage("a", "older", next.GetLastMessageTimestamp()-1)
	wantPage(t, m, mirrorNow, "a")

	m.ApplyMessage("new", "first", mirrorNow.Add(time.Second).UnixMicro())
	wantStale(t, m, mirrorNow)
}

func TestMirrorTrustLostDuringARead(t *testing.T) {
	m := NewChatMirror()
	ticket := m.begin()
	m.Invalidate()
	m.ApplyConversation(mirrorConv("a", 9, true), mirrorNow)
	m.store(ticket, mirrorNow, &gmproto.ListConversationsResponse{
		Conversations: []*gmproto.Conversation{mirrorConv("a", 1, false)},
	})
	page, _ := m.page(mirrorNow, 50, nil, true)
	if len(page.convs) != 1 || !page.convs[0].GetUnread() {
		t.Fatal("an event received during the read must win over what was read")
	}
	wantStale(t, m, mirrorNow)
}

func TestMirrorPagesKeepEveryConversation(t *testing.T) {
	m := NewChatMirror()
	readInto(m, mirrorNow, true, mirrorConv("a", 4, false), mirrorConv("b", 3, false),
		mirrorConv("c", 2, false), mirrorConv("d", 1, false))

	first, _ := m.page(mirrorNow, 2, nil, false)
	after, mirrored, err := decodeListCursor(first.next)
	if err != nil || !mirrored || pageIDs(first) != "ab" {
		t.Fatalf("first page %q, mirrored %v, err %v", pageIDs(first), mirrored, err)
	}
	m.ApplyConversation(mirrorConv("d", 8, true), mirrorNow)
	second, _ := m.page(mirrorNow, 2, after, false)
	if pageIDs(second) != "c" {
		t.Fatalf("second page %q, want c", pageIDs(second))
	}
	resume, mirrored, err := decodeListCursor(second.next)
	if err != nil || mirrored || resume.GetLastItemID() != "d" {
		t.Fatalf("under the memory the phone cursor is given back, got %v %v %v", resume, mirrored, err)
	}
}

func TestMirrorSaysAChangeLiesBelow(t *testing.T) {
	m := NewChatMirror()
	readInto(m, mirrorNow, true, mirrorConv("a", 3, false), mirrorConv("b", 2, false))
	later := mirrorNow.Add(chatChangeWindow)
	if page := wantPage(t, m, later, "ab"); page.changedBelow {
		t.Fatal("nothing changed below")
	}
	m.ApplyConversation(mirrorConv("old", 1, true), later)
	if page := wantPage(t, m, later, "ab"); !page.changedBelow {
		t.Fatal("a conversation changed below the memory")
	}
}

func TestMirrorSpacesFailedReads(t *testing.T) {
	m := NewChatMirror()
	failure := errors.New("no answer")
	now := mirrorNow
	for _, minutes := range []int{1, 2, 4, 8, 15, 15} {
		m.readFailed(now, failure)
		delay := time.Duration(minutes) * time.Minute
		if !errors.Is(m.waiting(now.Add(delay-time.Second)), failure) || m.waiting(now.Add(delay)) != nil {
			t.Fatalf("expected a wait of %s", delay)
		}
		now = now.Add(delay)
	}
	m.readFailed(now, failure)
	m.Reachable()
	if m.waiting(now) != nil {
		t.Fatal("a sign of life must lift the wait")
	}
}

func TestEventsThatLoseTrust(t *testing.T) {
	for _, evt := range []any{
		&events.ListenTemporaryError{}, &events.ListenRecovered{}, &events.PhoneNotResponding{},
		&events.PhoneRespondingAgain{}, &events.NoDataReceived{}, &events.HackySetActiveMayFail{}, &events.PingFailed{},
		&gmproto.UserAlertEvent{AlertType: gmproto.AlertType_BROWSER_ACTIVE},
	} {
		if !leavesGap(evt) {
			t.Errorf("%T must lead to a new read", evt)
		}
	}
	for _, evt := range []any{
		&events.AuthTokenRefreshed{}, &gmproto.Conversation{},
		&gmproto.UserAlertEvent{AlertType: gmproto.AlertType_MOBILE_BATTERY_LOW},
	} {
		if leavesGap(evt) {
			t.Errorf("%T must not lead to a new read", evt)
		}
	}
}

func listChatsOnce(srv *Server) int {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/chats", nil)
	req.Header.Set("Authorization", "Bearer "+testAuthToken)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec.Code
}

func TestListChatsAsksThePhoneOnlyWhenNeeded(t *testing.T) {
	fb := newConnectedFakeBackend()
	fb.mirror = NewChatMirror()
	reads, failing := 0, false
	fb.listConvsFn = func(context.Context, gmproto.ListConversationsRequest_Folder, int64, *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
		reads++
		if failing {
			return nil, context.DeadlineExceeded
		}
		return &gmproto.ListConversationsResponse{Conversations: []*gmproto.Conversation{mirrorConv("a", 1, false)}}, nil
	}
	srv := newTestServer(t, fb, false, &bytes.Buffer{})
	expect := func(label string, code, wantReads int) {
		t.Helper()
		if got := listChatsOnce(srv); got != code || reads != wantReads {
			t.Fatalf("%s: status %d after %d reads, want %d after %d", label, got, reads, code, wantReads)
		}
	}

	expect("start", http.StatusOK, 1)
	expect("nothing moved", http.StatusOK, 1)

	fb.status.State = "phone_unreachable"
	fb.mirror.Invalidate()
	expect("phone away", http.StatusServiceUnavailable, 1)

	fb.status.State, failing = "connected", true
	expect("failed read", http.StatusGatewayTimeout, 2)
	expect("waiting, never the old list", http.StatusGatewayTimeout, 2)

	failing = false
	fb.mirror.Reachable()
	expect("back", http.StatusOK, 3)
}
