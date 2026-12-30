package core

import (
	"testing"
	"time"
)

func TestConversationUrgencyRankAndSectionOf(t *testing.T) {
	if urgencyRank("immediate") != 0 || urgencyRank("point") != 1 || urgencyRank("aucune") != 2 || urgencyRank("other") != 3 {
		t.Fatal("unexpected urgencyRank ordering")
	}
	if _, ok := conversationStateRank(StateClosed); !ok {
		t.Fatal("expected closed state to be recognized")
	}
	if _, ok := conversationStateRank("nonexistent"); ok {
		t.Fatal("expected unknown state to return false")
	}

	for _, tc := range []struct {
		state  string
		causes []string
		want   string
	}{
		{StateToHandle, []string{ConversationFirstContactCause, ConversationFirstContactCause}, ConversationSectionFirstContacts},
		{StateToHandle, []string{ConversationFirstContactCause, "reply"}, ConversationSectionToHandle},
		{StateToHandle, nil, ConversationSectionToHandle},
		{StateToValidate, nil, ConversationSectionToHandle},
		{StateToConfirm, nil, ConversationSectionToConfirm},
		{StateToRead, nil, ConversationSectionToRead},
		{StateInformational, nil, ConversationSectionInformational},
		{StateHandledByOwner, nil, ConversationSectionHandled},
		{StateHandledAuto, nil, ConversationSectionHandled},
		{StateClosed, nil, ""},
		{"unknown", nil, ""},
	} {
		if got := ConversationSectionOf(tc.state, tc.causes); got != tc.want {
			t.Fatalf("ConversationSectionOf(%q, %v) = %q, want %q", tc.state, tc.causes, got, tc.want)
		}
	}
}

func TestGroupConversationsAndSections(t *testing.T) {
	ch1, ch2 := int64(1), int64(2)
	rep1, rep2 := int64(10), int64(25)
	title1 := "Channel One"
	pairs := []ConversationPair{
		{Message: ConversationMessage{ID: 1, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T08:00:00Z"}, State: StateClosed},
		{Message: ConversationMessage{ID: 2, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T09:00:00Z"}, State: "unknown"},
		{Message: ConversationMessage{ID: 5, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T10:00:00Z", Urgency: "point"}, State: StateToHandle, Cause: "reply"},
		{Message: ConversationMessage{ID: 3, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T09:30:00Z", Urgency: "immediate"}, State: StateToValidate, Cause: "draft"},
		{Message: ConversationMessage{ID: 4, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T11:00:00Z"}, State: StateToConfirm, CoveredBy: &rep1},
		{Message: ConversationMessage{ID: 6, ChannelID: &ch1, ChannelType: "mail", ReceivedAt: "2026-05-01T12:00:00Z"}, State: StateToConfirm, CoveredBy: &rep2},
		{Message: ConversationMessage{ID: 7, ChannelID: &ch2, ChannelType: "chat", ReceivedAt: "2026-05-01T07:00:00Z"}, State: StateToHandle, Cause: ConversationFirstContactCause},
		{Message: ConversationMessage{ID: 8, ChannelID: nil, ChannelType: "sms", ReceivedAt: "2026-05-01T06:00:00Z"}, State: StateToRead},
		{Message: ConversationMessage{ID: 9, ChannelID: nil, ChannelType: "sms", ReceivedAt: "2026-05-01T06:30:00Z"}, State: StateToRead},
	}
	channels := map[int64]ConversationChannel{
		1: {Title: &title1, Type: ""},
		2: {Type: "teams"},
	}

	entries := GroupConversations(pairs, channels)
	if len(entries) != 3 {
		t.Fatalf("expected 3 grouped entries, got %d", len(entries))
	}

	first := entries[0]
	if first.Conversation == nil || *first.Conversation != 1 || first.ChannelType != "mail" || first.Urgency != "immediate" {
		t.Fatalf("unexpected first entry: %+v", first)
	}
	if first.FirstContact || first.CoveredByReply == nil || *first.CoveredByReply != 25 {
		t.Fatalf("unexpected first flags: firstContact=%v covered=%v", first.FirstContact, first.CoveredByReply)
	}
	if len(first.ToValidateIDs) != 1 || first.ToValidateIDs[0] != 3 || len(first.ToConfirmIDs) != 2 {
		t.Fatalf("unexpected related IDs: validate=%v confirm=%v", first.ToValidateIDs, first.ToConfirmIDs)
	}

	second := entries[1]
	if second.Section != ConversationSectionFirstContacts || !second.FirstContact || second.Urgency != "aucune" || second.ChannelType != "teams" {
		t.Fatalf("unexpected second entry: %+v", second)
	}

	third := entries[2]
	if third.Conversation != nil || third.Messages != 2 || third.Section != ConversationSectionToRead {
		t.Fatalf("expected nil channel IDs grouped together: %+v", third)
	}

	visible := ConversationsBySection(entries, false)
	if len(visible) != len(ConversationSections) {
		t.Fatalf("unexpected visible section count: %d", len(visible))
	}
	all := ConversationsBySection(entries, true)
	if len(all) != len(ConversationAllSections) {
		t.Fatalf("unexpected all section count: %d", len(all))
	}
	counts := ConversationSectionCounts(entries)
	if counts[ConversationSectionToHandle] != 1 || counts[ConversationSectionFirstContacts] != 1 || counts[ConversationSectionToRead] != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
}

func TestWaitingCasesLastWordEntriesAndElapsedParts(t *testing.T) {
	loc := time.UTC
	now := "2026-05-06T12:00:00Z"
	cases := []CaseRow{
		{ID: 3, Title: "No deadline", State: "waiting"},
		{ID: 2, Title: "Later", State: "waiting", Deadline: "2026-05-08T12:00:00Z"},
		{ID: 1, Title: "Bad", State: "waiting", Deadline: "not-a-date"},
		{ID: 4, Title: "Other", State: "open", Deadline: "2026-05-07T12:00:00Z"},
	}
	waiting := WaitingCases(cases, "waiting", now, loc)
	if len(waiting) != 3 || waiting[0].CaseID != 2 || waiting[1].CaseID != 1 || waiting[2].CaseID != 3 {
		t.Fatalf("unexpected waiting order: %+v", waiting)
	}
	if waiting[0].WorkingDays == nil || waiting[1].WorkingDays != nil || waiting[2].Deadline != nil {
		t.Fatalf("unexpected waiting deadline fields: %+v", waiting)
	}

	owner := "titulaire"
	assistant := "assistant_presume"
	other := "contact"
	mode := "draft"
	t1 := "2026-05-04T12:00:00Z"
	t2 := "2026-05-05T12:00:00Z"
	old := "2026-05-01T12:00:00Z"
	caseID := int64(9)
	deadline := "2026-05-08T12:00:00Z"
	entries := LastWordEntries([]LastWordInput{
		{ChannelID: 1, ChannelType: "mail", Sender: &owner, ReceivedAt: &t1, MeetingResponse: true},
		{ChannelID: 2, ChannelType: "mail", Sender: nil, ReceivedAt: &t1},
		{ChannelID: 3, ChannelType: "mail", Sender: &other, ReceivedAt: &t1},
		{ChannelID: 4, ChannelType: "notes", Sender: &owner, ReceivedAt: &t1},
		{ChannelID: 5, ChannelType: "mail", Sender: &owner, ReceivedAt: &old},
		{ChannelID: 6, ChannelType: "mail", Sender: &assistant, ReceivedAt: &t2, Mode: &mode},
		{ChannelID: 7, ChannelType: "mail", Sender: &owner, ReceivedAt: &t1, Mode: &mode},
	}, "2026-05-03T00:00:00Z", now, loc, map[int64]CaseDeadline{
		7: {CaseID: &caseID, Deadline: &deadline},
	})
	if len(entries) != 2 || entries[0].Conversation != 7 || entries[1].Conversation != 6 {
		t.Fatalf("unexpected last-word entries: %+v", entries)
	}
	if entries[0].LastWord != "owner" || entries[0].Mode != nil || entries[0].CaseID == nil || entries[0].WorkingDays == nil {
		t.Fatalf("unexpected owner entry: %+v", entries[0])
	}
	if entries[1].LastWord != "assistant" || entries[1].Mode == nil || *entries[1].Mode != "draft" {
		t.Fatalf("unexpected assistant entry: %+v", entries[1])
	}

	unit, n, err := ElapsedParts("2026-05-06T12:05:00Z", now)
	if err != nil || unit != "min" || n != 0 {
		t.Fatalf("negative elapsed got (%q, %d, %v)", unit, n, err)
	}
	if u, v, err := ElapsedParts("2026-05-06T11:30:00Z", now); err != nil || u != "min" || v != 30 {
		t.Fatalf("minutes elapsed got (%q, %d, %v)", u, v, err)
	}
	if u, v, err := ElapsedParts("2026-05-06T09:00:00Z", now); err != nil || u != "h" || v != 3 {
		t.Fatalf("hours elapsed got (%q, %d, %v)", u, v, err)
	}
	if u, v, err := ElapsedParts("2026-05-04T12:00:00Z", now); err != nil || u != "d" || v != 2 {
		t.Fatalf("days elapsed got (%q, %d, %v)", u, v, err)
	}
	if _, _, err := ElapsedParts("bad", now); err == nil {
		t.Fatal("expected error for invalid iso")
	}
	if _, _, err := ElapsedParts(now, "bad"); err == nil {
		t.Fatal("expected error for invalid nowISO")
	}
}

func TestGroupConversationsConfirmOnlyAndMissingChannel(t *testing.T) {
	ch := int64(42)
	repLow, repHigh := int64(11), int64(37)
	entries := GroupConversations([]ConversationPair{
		{Message: ConversationMessage{ID: 1, ChannelID: &ch, ChannelType: "chat", ReceivedAt: "2026-05-02T08:00:00Z"}, State: StateToConfirm, CoveredBy: &repLow},
		{Message: ConversationMessage{ID: 2, ChannelID: &ch, ChannelType: "chat", ReceivedAt: "2026-05-02T09:00:00Z"}, State: StateToConfirm, CoveredBy: &repHigh},
	}, nil)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	entry := entries[0]
	if entry.State != StateToConfirm || entry.ChannelType != "chat" {
		t.Fatalf("unexpected confirm entry: %+v", entry)
	}
	if entry.CoveredByReply == nil || *entry.CoveredByReply != repHigh {
		t.Fatalf("expected highest CoveredBy %d, got %v", repHigh, entry.CoveredByReply)
	}
	if len(entry.ToConfirmIDs) != 0 {
		t.Fatalf("expected ToConfirmIDs omitted when bucket state is StateToConfirm, got %v", entry.ToConfirmIDs)
	}
}
