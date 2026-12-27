package bridge

import (
	"slices"
	"strings"
	"sync"
	"time"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

const (
	chatListSafetyInterval = time.Hour
	chatChangeWindow       = 10 * time.Minute
	phonePingInterval      = 15 * time.Minute
	firstReadRetry         = time.Minute
	maxReadRetry           = 15 * time.Minute
)

type mirrorState int

const (
	mirrorServed mirrorState = iota
	mirrorStale
	mirrorBeyond
)

type mirrorEntry struct {
	conv      *gmproto.Conversation
	id        string
	ts        int64
	seq       uint64
	changedAt time.Time
	listed    bool
	gone      bool
}

type mirrorTicket struct {
	epoch uint64
	seq   uint64
}

type mirrorMark struct {
	messageID string
	ts        int64
	seq       uint64
}

type chatPage struct {
	convs        []*gmproto.Conversation
	next         string
	changedBelow bool
}

type ChatMirror struct {
	reading sync.Mutex

	mu          sync.Mutex
	entries     map[string]*mirrorEntry
	ahead       map[string]mirrorMark
	epoch       uint64
	readEpoch   uint64
	seq         uint64
	readAt      time.Time
	gapAt       time.Time
	gap         bool
	complete    bool
	tailTS      int64
	tailID      string
	phoneCursor *gmproto.Cursor
	failures    int
	retryAt     time.Time
	lastErr     error
}

func NewChatMirror() *ChatMirror {
	return &ChatMirror{entries: map[string]*mirrorEntry{}, ahead: map[string]mirrorMark{}, gap: true}
}

func (m *ChatMirror) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch++
	m.gap = true
}

func (m *ChatMirror) Reachable() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetRetry()
}

func (m *ChatMirror) resetRetry() {
	m.failures, m.retryAt, m.lastErr = 0, time.Time{}, nil
}

func (m *ChatMirror) waiting(now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now.Before(m.retryAt) {
		return m.lastErr
	}
	return nil
}

func (m *ChatMirror) readFailed(now time.Time, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delay := maxReadRetry
	if m.failures < 4 {
		delay = firstReadRetry << m.failures
	}
	m.failures++
	m.retryAt, m.lastErr = now.Add(delay), err
}

func conversationKey(conv *gmproto.Conversation) string {
	if id := conv.GetConversationID(); id != "" {
		return id
	}
	return conv.GetSomeKindOfGroupID().GetConversationID()
}

func latestMessageKey(conv *gmproto.Conversation) string {
	if id := conv.GetLatestMessageID(); id != "" {
		return id
	}
	return conv.GetLatestMessageAnotherID().GetMessageID()
}

func inInbox(conv *gmproto.Conversation) bool {
	status := conv.GetStatus()
	return status == gmproto.ConversationStatus_ACTIVE || status == gmproto.ConversationStatus_UNKNOWN_CONVERSATION_STATUS
}

func conversationChanged(before, after *gmproto.Conversation) bool {
	return before.GetUnread() != after.GetUnread() ||
		before.GetLastMessageTimestamp() != after.GetLastMessageTimestamp() ||
		latestMessageKey(before) != latestMessageKey(after) ||
		before.GetStatus() != after.GetStatus()
}

func compareListPosition(ts int64, id string, otherTS int64, otherID string) int {
	switch {
	case ts > otherTS:
		return -1
	case ts < otherTS:
		return 1
	default:
		return strings.Compare(otherID, id)
	}
}

func (m *ChatMirror) ApplyConversation(conv *gmproto.Conversation, now time.Time) {
	id := conversationKey(conv)
	if id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetRetry()
	m.seq++
	entry := &mirrorEntry{conv: conv, id: id, ts: conv.GetLastMessageTimestamp(), seq: m.seq, changedAt: now, gone: !inInbox(conv)}
	if prev := m.entries[id]; prev != nil {
		if len(conv.GetParticipants()) == 0 {
			conv.Participants = prev.conv.GetParticipants()
		}
		if !conversationChanged(prev.conv, conv) {
			entry.changedAt = prev.changedAt
		}
		entry.listed = prev.listed
	}
	m.entries[id] = entry
	if mark, ok := m.ahead[id]; ok && (entry.gone || entry.ts >= mark.ts || latestMessageKey(conv) == mark.messageID) {
		delete(m.ahead, id)
	}
}

func (m *ChatMirror) ApplyMessage(conversationID, messageID string, ts int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetRetry()
	if conversationID == "" || m.readAt.IsZero() {
		return
	}
	if entry := m.entries[conversationID]; entry != nil {
		if ts <= entry.ts || messageID == latestMessageKey(entry.conv) {
			return
		}
	} else if ts <= m.readAt.UnixMicro() {
		return
	}
	m.seq++
	m.ahead[conversationID] = mirrorMark{messageID: messageID, ts: ts, seq: m.seq}
}

func (m *ChatMirror) begin() mirrorTicket {
	m.mu.Lock()
	defer m.mu.Unlock()
	return mirrorTicket{epoch: m.epoch, seq: m.seq}
}

func (m *ChatMirror) fresh(now time.Time) bool {
	if m.readAt.IsZero() || m.readEpoch != m.epoch || len(m.ahead) > 0 {
		return false
	}
	age := now.Round(0).Sub(m.readAt)
	return age >= 0 && age < chatListSafetyInterval
}

func (m *ChatMirror) covered(entry *mirrorEntry) bool {
	return m.complete || entry.listed || compareListPosition(entry.ts, entry.id, m.tailTS, m.tailID) <= 0
}

func (m *ChatMirror) page(now time.Time, limit int, after *gmproto.Cursor, justRead bool) (chatPage, mirrorState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !justRead && !m.fresh(now) {
		return chatPage{}, mirrorStale
	}
	var served, below []*mirrorEntry
	for _, entry := range m.entries {
		if entry.gone || (after != nil &&
			compareListPosition(entry.ts, entry.id, after.GetLastItemTimestamp(), after.GetLastItemID()) <= 0) {
			continue
		}
		if m.covered(entry) {
			served = append(served, entry)
		} else {
			below = append(below, entry)
		}
	}
	if len(served) == 0 && !m.complete {
		return chatPage{}, mirrorBeyond
	}
	slices.SortFunc(served, func(a, b *mirrorEntry) int { return compareListPosition(a.ts, a.id, b.ts, b.id) })
	var out chatPage
	if len(served) > limit {
		last := served[limit-1]
		out.next = encodeMirrorCursor(last.id, last.ts)
		below = append(below, served[limit:]...)
		served = served[:limit]
	} else if !m.complete {
		out.next = EncodeCursor(m.phoneCursor)
	}
	out.convs = make([]*gmproto.Conversation, 0, len(served))
	for _, entry := range served {
		out.convs = append(out.convs, entry.conv)
	}
	recent := func(at time.Time) bool { return now.Sub(at) < chatChangeWindow }
	out.changedBelow = out.next != "" &&
		(recent(m.gapAt) || slices.ContainsFunc(below, func(e *mirrorEntry) bool { return recent(e.changedAt) }))
	return out, mirrorServed
}

func (m *ChatMirror) resumeCursor() *gmproto.Cursor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phoneCursor
}

func (m *ChatMirror) store(ticket mirrorTicket, now time.Time, resp *gmproto.ListConversationsResponse) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetRetry()
	next, tail := m.entriesRead(ticket, now, resp.GetConversations())
	m.phoneCursor = resp.GetCursor()
	m.complete = tail == nil || m.phoneCursor.GetLastItemID() == ""
	m.tailTS, m.tailID = tail.GetLastMessageTimestamp(), conversationKey(tail)
	for id, prev := range m.entries {
		if next[id] != nil {
			continue
		}
		prev.listed = false
		if prev.seq > ticket.seq || (now.Sub(prev.changedAt) < chatChangeWindow && !m.covered(prev)) {
			next[id] = prev
		}
	}
	m.entries = next
	for id, mark := range m.ahead {
		if mark.seq <= ticket.seq {
			delete(m.ahead, id)
		}
	}
	m.readAt, m.readEpoch = now.Round(0), ticket.epoch
	if m.gap {
		m.gapAt = now
		m.gap = m.epoch != ticket.epoch
	}
}

func (m *ChatMirror) entriesRead(
	ticket mirrorTicket, now time.Time, convs []*gmproto.Conversation,
) (map[string]*mirrorEntry, *gmproto.Conversation) {
	next := make(map[string]*mirrorEntry, len(m.entries))
	var tail *gmproto.Conversation
	for _, conv := range convs {
		id := conversationKey(conv)
		if id == "" {
			continue
		}
		if tail == nil || !conv.GetPinned() {
			tail = conv
		}
		prev := m.entries[id]
		if prev != nil && prev.seq > ticket.seq {
			prev.listed = true
			next[id] = prev
			continue
		}
		entry := &mirrorEntry{conv: conv, id: id, ts: conv.GetLastMessageTimestamp(), seq: ticket.seq, listed: true}
		if prev != nil {
			entry.changedAt = prev.changedAt
			if conversationChanged(prev.conv, conv) {
				entry.changedAt = now
			}
		}
		next[id] = entry
	}
	return next, tail
}
