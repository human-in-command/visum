package core

import (
	"slices"
	"strings"
	"testing"
)

const preflightOpenedAt = "2026-10-16T10:00:00Z"

// rereadRefs is the references of some messages, in order.
func rereadRefs(messages []RereadMessage) []string {
	refs := []string{}
	for _, m := range messages {
		refs = append(refs, m.Ref)
	}
	return refs
}

func TestRereadSince(t *testing.T) {
	if got, err := RereadSince(preflightOpenedAt); err != nil || got != "2026-10-16T09:50:00Z" {
		t.Errorf("read again since %q, %v", got, err)
	}
	if _, err := RereadSince("yesterday"); err == nil {
		t.Error("an instant that does not read gives a bound")
	}
}

func TestMessagesToShow(t *testing.T) {
	const before, after = "2026-10-16T09:59:00Z", "2026-10-16T10:01:00Z"
	for _, c := range []struct {
		name    string
		message RereadMessage
		known   map[string]string
		shown   []string
		want    bool
	}{
		{"arrived since", RereadMessage{Ref: "m", ReceivedAt: after}, map[string]string{"m": before}, nil, true},
		{"read before", RereadMessage{Ref: "m", ReceivedAt: before}, map[string]string{"m": before}, nil, false},
		{"at the very opening", RereadMessage{Ref: "m", ReceivedAt: preflightOpenedAt}, map[string]string{"m": preflightOpenedAt}, nil, false},
		{"never collected", RereadMessage{Ref: "m", ReceivedAt: before}, nil, nil, true},
		{"collected since", RereadMessage{Ref: "m", ReceivedAt: before}, map[string]string{"m": after}, nil, true},
		{"already shown", RereadMessage{Ref: "m", ReceivedAt: after}, nil, []string{"m"}, false},
		{"of the owner", RereadMessage{Ref: "m", ReceivedAt: after, FromOwner: true}, nil, nil, false},
		{"without a reference", RereadMessage{ReceivedAt: after}, nil, nil, false},
		{"instant that does not read", RereadMessage{Ref: "m", ReceivedAt: "?"}, map[string]string{"m": before}, nil, true},
	} {
		got := MessagesToShow([]RereadMessage{c.message}, c.known, preflightOpenedAt, c.shown)
		if (len(got) == 1) != c.want {
			t.Errorf("%s: shown %v, want %v", c.name, rereadRefs(got), c.want)
		}
	}
	unsorted := []RereadMessage{{Ref: "c", ReceivedAt: "2026-10-16T10:02:00Z"}, {Ref: "b", ReceivedAt: after}, {Ref: "a", ReceivedAt: "2026-10-16T10:01:00.000Z"}}
	if got := rereadRefs(MessagesToShow(unsorted, nil, preflightOpenedAt, nil)); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("order of the messages: %q", got)
	}
}

func TestOwnerMessagesSince(t *testing.T) {
	const after = "2026-10-16T10:01:00Z"
	for _, c := range []struct {
		name    string
		message RereadMessage
		want    bool
	}{
		{"by hand", RereadMessage{Ref: "m", ReceivedAt: after, FromOwner: true, Body: "I will do it"}, true},
		{"mark quoted further on", RereadMessage{Ref: "m", ReceivedAt: after, FromOwner: true, Body: "see \U0001f916 Assistant"}, true},
		{"instant that does not read", RereadMessage{Ref: "m", FromOwner: true}, true},
		{"before", RereadMessage{Ref: "m", ReceivedAt: preflightOpenedAt, FromOwner: true}, false},
		{"of somebody else", RereadMessage{Ref: "m", ReceivedAt: after}, false},
		{"sent by the application", RereadMessage{Ref: "sent", ReceivedAt: after, FromOwner: true}, false},
		{"with the mark", RereadMessage{Ref: "m", ReceivedAt: after, FromOwner: true, Body: "\n \U0001f916 assistant\nGood evening"}, false},
	} {
		got := OwnerMessagesSince([]RereadMessage{c.message}, preflightOpenedAt, []string{"sent"})
		if (len(got) == 1) != c.want {
			t.Errorf("%s: %v, want %v", c.name, rereadRefs(got), c.want)
		}
	}
}

func TestEvaluateMoved(t *testing.T) {
	message := []RereadMessage{{Ref: "m1", ReceivedAt: "2026-10-16T10:05:00Z", Body: "Not today", AuthorName: "Ida"}}
	for _, c := range []struct {
		name     string
		check    MovedCheck
		decision string
		want     []string
		shown    int
	}{
		{"nothing moved", MovedCheck{Reread: RereadDone}, MovedOK, nil, 0},
		{"nothing to read", MovedCheck{Reread: RereadNotNeeded, Automatic: true}, MovedOK, nil, 0},
		{"not read, on the owner's word", MovedCheck{Reread: RereadFailed, RereadDetail: "offline"}, MovedOK, nil, 0},
		{"new message, simulation", MovedCheck{Reread: RereadDone, Simulated: true, NewMessages: message}, MovedOK, nil, 1},
		{"mark of a channel that is not read", MovedCheck{Reread: RereadNotNeeded, ToReconfirm: true, Unchecked: true}, MovedOK, nil, 0},

		{"new message", MovedCheck{Reread: RereadDone, NewMessages: message}, MovedShow, []string{CodeConversationMoved}, 1},
		{"shown, not confirmed again", MovedCheck{Reread: RereadDone, ToReconfirm: true}, MovedReconfirm, []string{CodeConversationMoved}, 0},
		{"the owner wrote", MovedCheck{Reread: RereadDone, OwnerMessages: message, NewMessages: message}, MovedNewPreflight, []string{CodeOwnerWroteConversation}, 2},
		{"the owner wrote, automatic mode", MovedCheck{Reread: RereadDone, OwnerMessages: message, AutoMode: true}, MovedNewPreflight, []string{CodeOwnerWroteConversation}, 1},
		{"the owner replied", MovedCheck{Reread: RereadDone, Automatic: true, OwnerReplies: message}, MovedProposal, []string{CodeOwnerWroteConversation}, 1},
		{"the owner replied, simulation", MovedCheck{Reread: RereadDone, Automatic: true, Simulated: true, OwnerReplies: message}, MovedProposal, []string{CodeOwnerWroteConversation}, 1},
		{"automatic, not read", MovedCheck{Reread: RereadFailed, Automatic: true, RereadDetail: "offline"}, MovedProposal, []string{CodeConversationNotReread}, 0},
		{"automatic, not read, simulation", MovedCheck{Reread: RereadFailed, Automatic: true, Simulated: true}, MovedProposal, []string{CodeConversationNotReread}, 0},
		{"nothing filled in", MovedCheck{}, MovedProposal, []string{CodeConversationNotReread}, 0},
		{"outcome nobody knows", MovedCheck{Reread: "maybe"}, MovedProposal, []string{CodeConversationNotReread}, 0},
	} {
		for _, lang := range []string{"en", "fr"} {
			got := EvaluateMoved(c.check, parisZone(t), mustTranslator(t, lang))
			checkRefusals(t, lang+", "+c.name, got.Refusals, c.want...)
			if got.Decision != c.decision || len(got.Shown) != c.shown {
				t.Errorf("%s: decision %q, %d messages shown", c.name, got.Decision, len(got.Shown))
			}
		}
	}
}

// TestMovedText holds the text Python shows for the same message.
func TestMovedText(t *testing.T) {
	tr := mustTranslator(t, "en")
	message := RereadMessage{Ref: "m1", ReceivedAt: "2026-10-16T10:05:00Z", Body: "Not today", Subject: "Q3", AuthorName: "Ida",
		Channel: "Team", Reasons: []string{"same person"}, Command: "visum read 3"}
	got := EvaluateMoved(MovedCheck{Reread: RereadDone, NewMessages: []RereadMessage{message}}, parisZone(t), tr)
	const want = "conversation moved since pre-flight opened: 1 new message(s) from others shown below. Review them, adapt your text if needed, " +
		"reconfirm with `preflight confirm`, then retry.\n--- Ida — 2026-10-16T12:05+02:00 [Team (same person) — visum read 3]\nSubject: Q3\nNot today"
	if len(got.Refusals) != 1 || got.Refusals[0].Reason != want {
		t.Errorf("reason %+v\nwant %q", got.Refusals, want)
	}
	shown := ShowMessages([]RereadMessage{{Ref: "m", Body: strings.Repeat("word ", ExchangeTextBound/4), AuthorMail: "ida@example.com"}, {Ref: "n", Subject: "Hi", Body: "Hi there"}}, parisZone(t), tr)
	if !shown[0].Truncated || shown[0].Author != "ida@example.com" || shown[1].Truncated || shown[1].Author != "?" || shown[1].Text != "Hi there" {
		t.Errorf("shown messages: %+v", shown[1])
	}
}

func TestAuditSendJournal(t *testing.T) {
	lines := []string{"2026-10-16 10:00:00\tteams\tIda", "2026-10-16T10:05:00Z\tmail-nouveau\tx", "2026-10-16 10:06:00\tmail-brouillon\tx",
		"2026-10-16 09:59:59\tteams\tIda", "not a line", ""}
	got, err := AuditSendJournal(lines, 2, preflightOpenedAt)
	if want := (SendJournalAudit{Since: preflightOpenedAt, JournalLines: 2, StoredSends: 2, Consistent: true}); err != nil || got != want {
		t.Errorf("audit %+v, %v, want %+v", got, err, want)
	}
	if got, err := AuditSendJournal(lines, 3, preflightOpenedAt); err != nil || got.Gap != -1 || got.Consistent {
		t.Errorf("a missing trace goes unseen: %+v, %v", got, err)
	}
	if _, err := AuditSendJournal(lines, 0, ""); err == nil {
		t.Error("an audit without a bound answers")
	}
}
