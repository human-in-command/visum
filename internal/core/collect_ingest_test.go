package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestStoredValuesSectionsAndTopicToScope(t *testing.T) {
	if StoredSourceClass("primary") != "primary" || StoredSourceClass("other") != "other" || StoredSourceClass("focused") != "" {
		t.Error("StoredSourceClass mismatch")
	}
	if StoredMeetingResponse("accepted") != "accepted" || StoredMeetingResponse("maybe") != "" {
		t.Error("StoredMeetingResponse mismatch")
	}
	if SectionForChannelType(ChannelNotes) != "notes" ||
		SectionForChannelType(ChannelTypeTeam) != "canaux_equipe" || //nolint:misspell // section name shared with Python
		SectionForChannelType(ChannelMail) != "mails" ||
		SectionForChannelType(ChannelTypeChat1a1) != "chats" {
		t.Error("SectionForChannelType mismatch")
	}
	// Positive and negative cases for IsTopicToScope.
	if !IsTopicToScope("immediate", NatureHuman, true, false) {
		t.Error("new human person with urgency should be topic-to-scope")
	}
	if !IsTopicToScope("point", NatureHuman, false, true) {
		t.Error("unattached channel with urgency should be topic-to-scope")
	}
	if IsTopicToScope("aucune", NatureHuman, true, true) { //nolint:misspell // stored urgency value shared with Python
		t.Error("none urgency must never be topic-to-scope")
	}
	if IsTopicToScope("immediate", NatureMachine, true, true) {
		t.Error("machine author must never be topic-to-scope")
	}
	if IsTopicToScope("immediate", NatureHuman, false, false) {
		t.Error("known person in attached channel must not be topic-to-scope")
	}
}

func TestWakeupMandateCoverageVisum432(t *testing.T) {
	covered, topics := WakeupMandateCoverage(true, []int64{3, 7}, true)
	if !covered || !reflect.DeepEqual(topics, []int64{3, 7}) {
		t.Fatalf("waking message: got (%v, %v)", covered, topics)
	}
	// Negative guardrail (visum#432): when follow level does not wake, auto mandate is suppressed.
	covered, topics = WakeupMandateCoverage(true, []int64{3, 7}, false)
	if covered || len(topics) != 0 {
		t.Fatalf("silent follow level must suppress auto mandate wake: got (%v, %v)", covered, topics)
	}
}

func TestResolveIncomingFollow(t *testing.T) {
	pID := int64(42)
	cID := int64(7)
	rID := int64(1)
	rules := []FollowRule{
		{ID: &rID, Axis: "sender", PersonID: &pID, Level: "urgent"},
	}
	// Explicit urgent rule overrides code default (even on an unknown/other mail).
	res := ResolveIncomingFollow(rules, IncomingFollowInput{
		AuthorPersonID: &pID,
		AuthorMail:     "vip@example.com",
		AuthorNature:   NatureHuman,
		Known:          false,
		ChannelID:      &cID,
		ChannelType:    ChannelMail,
		SourceClass:    SourceClassOther,
		ReceivedAt:     "2026-10-16T10:00:00Z",
	})
	if res.Level != "urgent" || res.Rule == nil || FollowResolutionUrgency(res) != "immediate" {
		t.Fatalf("urgent sender rule: got %+v", res)
	}

	// No rule: unknown sender on 1-to-1 instant messaging -> follow; on social network -> checkpoint.
	imRes := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: false, ChannelType: ChannelTypeChat1a1,
		ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if imRes.Level != "follow" || imRes.Rule != nil {
		t.Fatalf("unknown 1a1 IM default: got %+v", imRes)
	}
	snRes := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: false, ChannelType: ChannelTypeChat1a1,
		SocialNetwork: true, ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if snRes.Level != "checkpoint" {
		t.Fatalf("unknown 1a1 social network default: got %+v", snRes)
	}

	// Mail in CC from known sender -> watch; from unknown -> mute.
	ccRecipients := []MessageRecipient{{Mail: "owner@example.com", Role: "cc"}}
	knownCC := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: true, ChannelType: ChannelMail,
		Recipients: ccRecipients, OwnerAddresses: []string{"owner@example.com"},
		ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if knownCC.Level != "watch" {
		t.Fatalf("known mail CC: got %+v, want watch", knownCC)
	}
	unknownCC := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: false, ChannelType: ChannelMail,
		Recipients: ccRecipients, OwnerAddresses: []string{"owner@example.com"},
		ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if unknownCC.Level != "watch" {
		t.Fatalf("unknown mail CC: got %+v, want watch", unknownCC)
	}

	// Group participation: owner wrote recently -> follow for known; silent group -> watch.
	activeGroup := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: true, ChannelType: ChannelTypeGroupChat,
		LastOwnerWriteISO: "2026-10-10T10:00:00Z", ReceivedAt: "2026-10-16T10:00:00Z", GroupActiveDays: 30,
	})
	if activeGroup.Level != "follow" {
		t.Fatalf("active group known sender: got %+v, want follow", activeGroup)
	}
	silentGroup := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: true, ChannelType: ChannelTypeGroupChat,
		LastOwnerWriteISO: "2026-01-01T10:00:00Z", ReceivedAt: "2026-10-16T10:00:00Z", GroupActiveDays: 30,
	})
	if silentGroup.Level != "watch" {
		t.Fatalf("silent group known sender: got %+v, want watch", silentGroup)
	}

	// visum#687: automation comes from the declared person nature, never from the address.
	autoRes := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: "liste", Known: true, ChannelType: ChannelTypeChat1a1, //nolint:misspell // stored nature, shared with Python
		AuthorMail: "claire@example.com", ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if autoRes.Level != "watch" {
		t.Fatalf("declared list default: got %+v, want watch", autoRes)
	}
	personRes := ResolveIncomingFollow(nil, IncomingFollowInput{
		AuthorNature: NatureHuman, Known: false, ChannelType: ChannelTypeChat1a1,
		AuthorMail: "no-reply@example.com", ReceivedAt: "2026-10-16T10:00:00Z",
	})
	if personRes.Level != "follow" {
		t.Fatalf("technical address must stay a person: got %+v", personRes)
	}
}

func TestOwnerExchangeWakeGatingVisum416(t *testing.T) {
	chID := int64(5)
	pID := int64(9)
	muteRule := FollowRule{Axis: "conversation", ConversationID: &chID, Level: "mute"}
	watchSender := FollowRule{Axis: "sender", PersonID: &pID, Level: "watch"}
	ch := FollowMessageFeatures{ChannelID: &chID, ChannelType: ChannelTypeChat1a1}

	if !ConversationCanWakeExchange(nil, ch) {
		t.Error("default conversation should wake owner exchange")
	}
	if ConversationCanWakeExchange([]FollowRule{muteRule}, ch) {
		t.Error("muted conversation must silence owner exchange")
	}
	if !InterlocutorCanWakeExchange([]FollowRule{watchSender}, nil, ch) {
		t.Error("unknown interlocutor (nil) should wake")
	}
	if InterlocutorCanWakeExchange([]FollowRule{watchSender}, &pID, ch) {
		t.Error("watched 1-to-1 interlocutor must silence owner exchange")
	}
}

func TestDecideMovedMail(t *testing.T) {
	base := MovedMailCandidate{
		ID: 11, ChannelID: 3, ConversationRef: "conv-1", MessageRef: "old-ref",
		ReceivedAt: "2026-10-16T10:00:00Z", Status: "nouveau", //nolint:misspell // stored status shared with Python
	}
	// Safe move: single non-ignored candidate, same channel, same instant, old ref not in pass.
	way, id := DecideMovedMail([]MovedMailCandidate{base}, "new-ref", 3, "conv-1", "2026-10-16T10:00:00Z", map[string]bool{"new-ref": true})
	if way != MovedMailMoved || id != 11 {
		t.Fatalf("safe move: got (%q, %d), want (%q, 11)", way, id, MovedMailMoved)
	}
	// Negative: self-sent mail has BOTH refs in the same pass -> homonym, never collapsed.
	way, id = DecideMovedMail([]MovedMailCandidate{base}, "new-ref", 3, "conv-1", "2026-10-16T10:00:00Z", map[string]bool{"old-ref": true, "new-ref": true})
	if way != MovedMailHomonym || id != 0 {
		t.Fatalf("self-sent copy in same pass: got (%q, %d), want homonym", way, id)
	}
	// Negative: two non-ignored candidates -> homonym.
	way, _ = DecideMovedMail([]MovedMailCandidate{base, {ID: 12, ChannelID: 3, MessageRef: "other", ReceivedAt: base.ReceivedAt, Status: "clos"}}, "new-ref", 3, "conv-1", base.ReceivedAt, nil)
	if way != MovedMailHomonym {
		t.Fatalf("multiple candidates: got %q, want homonym", way)
	}
	// Negative: different ReceivedAt -> homonym.
	way, _ = DecideMovedMail([]MovedMailCandidate{base}, "new-ref", 3, "conv-1", "2026-10-16T10:01:00Z", nil)
	if way != MovedMailHomonym {
		t.Fatalf("different ReceivedAt: got %q, want homonym", way)
	}
	// Ignored row does not block a new message.
	ignored := base
	ignored.Status = "ignore"
	way, _ = DecideMovedMail([]MovedMailCandidate{ignored}, "new-ref", 3, "conv-1", base.ReceivedAt, nil)
	if way != MovedMailNew {
		t.Fatalf("ignored candidate only: got %q, want nouveau", way)
	}
}

func TestPairAttachmentsIdempotency(t *testing.T) {
	existing := []StoredAttachment{
		{ID: 1, Ref: "old-a", Name: "report.pdf"},
		{ID: 2, Ref: "old-b", Name: "logo.png"},
	}
	fresh := []IngestFile{
		{SourceFile: SourceFile{ID: "new-a", Name: "report.pdf"}, Kind: AttachmentKindFile},
		{SourceFile: SourceFile{ID: "old-b", Name: "logo.png"}, Kind: AttachmentKindImage},
		{SourceFile: SourceFile{ID: "new-c", Name: "extra.txt"}, Kind: AttachmentKindFile},
	}
	pairs := PairAttachments(existing, fresh)
	if len(pairs) != 3 {
		t.Fatalf("len=%d, want 3", len(pairs))
	}
	if pairs[0].ExistingID == nil || *pairs[0].ExistingID != 1 {
		t.Errorf("pair 0 (by name): got %v, want 1", pairs[0].ExistingID)
	}
	if pairs[1].ExistingID == nil || *pairs[1].ExistingID != 2 {
		t.Errorf("pair 1 (by ref): got %v, want 2", pairs[1].ExistingID)
	}
	if pairs[2].ExistingID != nil {
		t.Errorf("pair 2 (new): got %v, want nil", pairs[2].ExistingID)
	}
}

func TestMatchEventDedupVisum320(t *testing.T) {
	ids := EventIdentifiers("uid-1", "evt-1")
	existing := []EventDedupCandidate{
		{MessageID: 50, Identifiers: EventIdentifiers("uid-1", ""), ReceivedAt: "2026-10-16T10:30:00Z", Paired: true},
		{MessageID: 51, Identifiers: EventIdentifiers("uid-1", ""), ReceivedAt: "2026-10-16T10:15:00Z"},
		{MessageID: 52, Identifiers: EventIdentifiers("uid-1", ""), ReceivedAt: "2026-10-16T13:00:00Z"},
	}
	got, ok := MatchEventDedup(ids, "2026-10-16T10:00:00Z", existing, 120)
	if !ok || got != 51 {
		t.Fatalf("MatchEventDedup: got (%d, %v), want (51, true)", got, ok)
	}
	// Negative: outside window returns false.
	if _, ok := MatchEventDedup(ids, "2026-10-16T06:00:00Z", existing, 120); ok {
		t.Fatal("candidate outside window must not match")
	}
	if CalendarDuplicateReason(51) != "covered_by_calendar_event #51" {
		t.Errorf("CalendarDuplicateReason: got %q", CalendarDuplicateReason(51))
	}
}

func TestValidateIngestItemsNeverLeakContent(t *testing.T) {
	secretBody := "CONFIDENTIAL_BODY_TOKEN_XYZ"
	secretSubject := "CONFIDENTIAL_SUBJECT_ABC"
	bad := []SourceMessage{
		{Ref: "", ChannelRef: "c1", ReceivedAt: "2026-10-16T10:00:00Z", Subject: secretSubject, Body: secretBody},
		{Ref: "m1", ChannelRef: "", ReceivedAt: "2026-10-16T10:00:00Z", Subject: secretSubject, Body: secretBody},
		{Ref: "m1", ChannelRef: "c1", ReceivedAt: "", Subject: secretSubject, Body: secretBody},
		{Ref: "m1", ChannelRef: "c1", ReceivedAt: "not-a-timestamp", Subject: secretSubject, Body: secretBody},
	}
	for i, m := range bad {
		reason := ValidateIngestMessage(m)
		if reason == "" {
			t.Errorf("case %d: expected validation error", i)
		}
		if strings.Contains(reason, secretBody) || strings.Contains(reason, secretSubject) {
			t.Errorf("case %d: validation error leaked untrusted content: %q", i, reason)
		}
	}
	if reason := ValidateIngestMessage(SourceMessage{Ref: "m1", ChannelRef: "c1", ReceivedAt: "2026-10-16T10:00:00Z"}); reason != "" {
		t.Errorf("valid message rejected: %q", reason)
	}
	if reason := ValidateIngestChannel(SourceChannel{Ref: "", Title: secretSubject}); reason == "" || strings.Contains(reason, secretSubject) {
		t.Errorf("invalid channel reason: %q", reason)
	}
	if reason := ValidateIngestChannel(SourceChannel{Ref: "c1", Type: "unknown_kind", Title: secretSubject}); reason == "" || strings.Contains(reason, secretSubject) {
		t.Errorf("unknown channel type reason: %q", reason)
	}
	if reason := ValidateIngestChannel(SourceChannel{Ref: "c1", Type: ChannelTypeChat1a1}); reason != "" {
		t.Errorf("valid channel rejected: %q", reason)
	}
}
