package core

import (
	"slices"
	"testing"
)

func TestChatsToReread(t *testing.T) {
	const now = "2026-10-16T12:00:00Z"
	candidates := []ReactionCandidate{{"old", "2026-10-16T08:00:00Z"}, {"older", "2026-10-16T07:00:00Z"}, {"new", "2026-10-16T09:00:00Z"},
		{"newer", "2026-10-16T10:00:00Z"}, {"just read", "2026-10-16T11:00:00Z"}, {"due", "2026-10-16T11:00:00Z"}}
	reread := map[string]string{"old": "2026-10-16T11:00:00Z", "older": "2026-10-16T10:00:00Z", "just read": "2026-10-16T11:45:01Z", "due": "2026-10-16T11:45:00Z"}
	for _, c := range []struct {
		limit int
		want  []string
	}{
		{10, []string{"newer", "new", "older", "old", "due"}}, {3, []string{"newer", "new", "older"}}, {0, []string{}}, {-1, []string{}},
	} {
		if got, err := ChatsToReread(candidates, reread, now, c.limit, 15); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("limit %d: %q, %v, want %q", c.limit, got, err, c.want)
		}
	}
	if _, err := ChatsToReread(candidates, reread, "", 10, 15); err == nil {
		t.Error("chats are chosen without a current instant")
	}
	if _, err := ChatsToReread(candidates, map[string]string{"old": "?"}, now, 10, 15); err == nil {
		t.Error("a last reading that does not read goes unseen")
	}
}

func TestReactionChanges(t *testing.T) {
	like, heart := MessageReaction{ID: 1, AccountID: "a", Reaction: "like"}, MessageReaction{ID: 2, AccountID: "a", Reaction: "heart"}
	other := MessageReaction{AccountID: "b", Reaction: "like"}
	stored := []MessageReaction{like, heart}
	added, removed := ReactionChanges(stored, []MessageReaction{{AccountID: "a", Reaction: "like"}, other, other}, true)
	if !slices.Equal(added, []MessageReaction{other}) || !slices.Equal(removed, []int64{2}) {
		t.Errorf("added %+v, removed %v", added, removed)
	}
	if added, removed = ReactionChanges(stored, nil, true); len(added) != 0 || !slices.Equal(removed, []int64{1, 2}) {
		t.Errorf("no reaction left: added %+v, removed %v", added, removed)
	}
	if added, removed = ReactionChanges(stored, nil, false); len(added) != 0 || len(removed) != 0 {
		t.Errorf("reactions nobody read changed: added %+v, removed %v", added, removed)
	}
}

func TestReactionSender(t *testing.T) {
	for _, c := range []struct {
		fromOwner, application bool
		want                   string
	}{{true, false, SenderOwner}, {true, true, SenderAgent}, {false, false, SenderOther}, {false, true, SenderOther}} {
		if got := ReactionSender(MessageReaction{FromOwner: c.fromOwner}, c.application); got != c.want {
			t.Errorf("sender of %+v: %q", c, got)
		}
	}
}

func TestSettledMessageIDs(t *testing.T) {
	const active, closed = "nouveau", "clos"
	unknown := func(id int64, hour string) TriageMessage {
		m := otherMessage(id, hour, active, 0)
		m.AuthorPersonID = nil
		return m
	}
	burst := []TriageMessage{otherMessage(1, "10:00:00", active, 5), otherMessage(2, "10:01:00", active, 6), otherMessage(3, "10:02:00", closed, 5),
		otherMessage(4, "10:03:00", active, 5), otherMessage(5, "10:04:00", active, 5)}
	for _, c := range []struct {
		name     string
		messages []TriageMessage
		id       int64
		want     []int64
	}{
		{"the burst of the same author, up to it", burst, 4, []int64{1, 4}},
		{"the first one", burst, 1, []int64{1}},
		{"one already closed", burst, 3, nil},
		{"one nobody knows", burst, 9, nil},
		{"a reply of the owner", []TriageMessage{replyMessage(1, "10:00:00", SenderOwner)}, 1, nil},
		{"before a reply", append([]TriageMessage{replyMessage(9, "10:05:00", SenderOwner)}, burst...), 4, []int64{4}},
		{"after a reply", []TriageMessage{otherMessage(1, "10:00:00", active, 5), replyMessage(2, "10:01:00", SenderOwner), otherMessage(3, "10:02:00", active, 5)}, 3, []int64{3}},
		{"author nobody knows", []TriageMessage{otherMessage(1, "10:00:00", active, 5), unknown(2, "10:01:00")}, 2, []int64{2}},
	} {
		if got, err := SettledMessageIDs(c.messages, c.id); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	if _, err := SettledMessageIDs([]TriageMessage{{ID: 1, Status: active, AuthorPersonID: ptr(int64(5)), ReceivedAt: "?"}}, 1); err == nil {
		t.Error("a message whose instant does not read is settled")
	}
}
