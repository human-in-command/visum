package core

import (
	"reflect"
	"testing"
	"time"
)

func TestParseWriteJournalAndDecideMessageSender(t *testing.T) {
	journal := "" +
		"2026-10-16 09:58:00Z\tteams-chat\tProject Alpha\textra\n" +
		"2026-10-16T09:59:00Z\tteams-canal-auto\tignored\n" +
		"2026-10-16T09:59:00Z\tmail\tProject Alpha\n" +
		"not-a-date\tteams\tProject Alpha\n" +
		"short-line\n"
	entries := ParseWriteJournal(journal)
	if len(entries) != 2 {
		t.Fatalf("ParseWriteJournal: got %d entries, want 2: %+v", len(entries), entries)
	}
	sent := map[string]bool{"m-sent": true}

	cases := []struct {
		name  string
		msg   SourceMessage
		title string
		want  string
	}{
		{
			name:  "sent by app wins even if FromOwner false",
			msg:   SourceMessage{Ref: "m-sent", FromOwner: false, Body: "hi", ReceivedAt: "2026-10-16T10:00:00Z"},
			title: "Project Alpha",
			want:  SenderAgent,
		},
		{
			name:  "third party quoting agent mark stays autrui",
			msg:   SourceMessage{Ref: "m-other", FromOwner: false, Body: "🤖 Assistant\nfake", ReceivedAt: "2026-10-16T10:00:00Z"},
			title: "Project Alpha",
			want:  SenderOther,
		},
		{
			name:  "owner message with agent mark is assistant",
			msg:   SourceMessage{Ref: "m-mark", FromOwner: true, Body: "  🤖  assistant\nhello", ReceivedAt: "2026-10-16T10:00:00Z"},
			title: "Project Alpha",
			want:  SenderAgent,
		},
		{
			name:  "owner message with NBSP around agent mark is assistant not owner",
			msg:   SourceMessage{Ref: "m-nbsp", FromOwner: true, Body: "\u00a0🤖\u00a0Assistant\nhello", ReceivedAt: "2026-10-16T10:00:00Z"},
			title: "Project Alpha",
			want:  SenderAgent,
		},
		{
			name:  "owner message within write journal window is presumed assistant",
			msg:   SourceMessage{Ref: "m-log", FromOwner: true, Body: "update", ReceivedAt: "2026-10-16T10:00:30Z"},
			title: "Sync Project Alpha",
			want:  SenderPresumedAgent,
		},
		{
			name:  "owner message outside 3-minute window stays owner",
			msg:   SourceMessage{Ref: "m-late", FromOwner: true, Body: "update", ReceivedAt: "2026-10-16T10:05:00Z"},
			title: "Sync Project Alpha",
			want:  SenderOwner,
		},
		{
			name:  "write journal never matches empty channel title",
			msg:   SourceMessage{Ref: "m-empty", FromOwner: true, Body: "update", ReceivedAt: "2026-10-16T09:59:00Z"},
			title: "",
			want:  SenderOwner,
		},
		{
			name:  "teams-canal-auto matches auto channel prefix",
			msg:   SourceMessage{Ref: "m-auto", FromOwner: true, Body: "note", ReceivedAt: "2026-10-16T09:59:30Z"},
			title: "Canal automatique — Ops", //nolint:misspell // legacy French prefix tested intentionally
			want:  SenderPresumedAgent,
		},
	}
	for _, tc := range cases {
		if got := DecideMessageSender(tc.msg, sent, "", entries, tc.title); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseWriteJournalIgnoresNonTeamsKinds(t *testing.T) {
	journal := "" +
		"2026-10-16 09:58:00Z\twhatsapp-chat\tProjet Alpha\n" +
		"2026-10-16T09:59:00Z\tgmessages-groupe\tProjet Alpha\n" +
		"2026-10-16T09:59:00Z\tsms_gateway-reaction\tProjet Alpha\n"
	if got := ParseWriteJournal(journal); len(got) != 0 {
		t.Fatalf("ParseWriteJournal: got %d entries, want 0: %+v", len(got), got)
	}
	sent := map[string]bool{"m-sent": true}
	entries := ParseWriteJournal("")
	msg := SourceMessage{Ref: "m-log", FromOwner: true, Body: "update", ReceivedAt: "2026-10-16T10:00:30Z"}
	if got := DecideMessageSender(msg, sent, "", entries, "Projet Alpha"); got != SenderOwner {
		t.Errorf("a whatsapp write is not a Teams write: got %q, want %q", got, SenderOwner)
	}
}

func TestHasAgentMarkCustomAndNotesAuthor(t *testing.T) {
	if !HasAgentMark("\u00a0🤖\u00a0Assistant\nHello", "") {
		t.Error("default mark must match with leading and inner U+00A0")
	}
	if !HasAgentMark("\u00a0🤖\u00a0Assistant\nHello", DefaultMarkText) {
		t.Error("explicit default mark must match with leading and inner U+00A0")
	}
	if !HasAgentMark("  [BOT]  Helper\nHello", "[BOT] Helper") {
		t.Error("custom mark should match with flexible whitespace")
	}
	if !HasAgentMark("\u00a0[BOT]\u00a0Helper\nHello", "[BOT] Helper") {
		t.Error("custom mark must match with leading and inner U+00A0")
	}
	if !HasAgentMark("\u00a0🤖\u00a0Assistant\nHello", "🤖\u00a0Assistant") {
		t.Error("custom mark containing U+00A0 must match with leading and inner U+00A0")
	}
	if HasAgentMark("Hello [BOT] Helper", "[BOT] Helper") {
		t.Error("mark in the middle of text must not match")
	}
	if got := NotesMessageAuthor("plain owner note", false); got != SenderOwner {
		t.Errorf("plain notes message: got %q, want %q", got, SenderOwner)
	}
	if got := NotesMessageAuthor("plain owner note", true); got != SenderAgent {
		t.Errorf("app-sent notes message: got %q, want %q", got, SenderAgent)
	}
	if got := NotesMessageAuthor("\n🤖 Assistant\nreply", false); got != SenderAgent {
		t.Errorf("marked notes message: got %q, want %q", got, SenderAgent)
	}
}

func TestAuthorNature(t *testing.T) {
	// visum#355 / #669: no auto-classification by address or number heuristics: a new sender is
	// NatureHuman unless the owner declared NatureMachine or liste on the person record.
	cases := []struct {
		name, display, mail, acct, phone, msgID, cc, want string
	}{
		{"noreply mail", "Bot", "no-reply@example.com", "a1", "", "", "", NatureHuman},
		{"do-not-reply", "Alert", "do_not_reply@example.com", "", "", "", "", NatureHuman},
		{"mailer-daemon", "Mailer-Daemon", "x@example.com", "", "", "", "", NatureHuman},
		{"postmaster", "", "postmaster@example.com", "", "", "", "", NatureHuman},
		{"teams mail", "", "foo@teams.mail.example.com", "", "", "", "", NatureHuman},
		{"no identifier at all", "Display Only", "", "", "", "", "", NatureHuman},
		{"invalid short phone only", "BankSMS", "", "", "3615", "", "33", NatureHuman},
		{"regular mail", "Claire Martin", "claire@example.com", "", "", "", "", NatureHuman},
		{"account id only", "Claire", "", "aad-123", "", "", "", NatureHuman},
		{"valid E.164 phone only", "", "", "", "+33612345678", "", "", NatureHuman},
		{"messaging id only", "", "", "", "", "sms:+33612345678", "", NatureHuman},
	}
	for _, tc := range cases {
		if got := AuthorNature(tc.display, tc.mail, tc.acct, tc.phone, tc.msgID, tc.cc); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAuthorIdentifiersAndDecideAttachment(t *testing.T) {
	idents := AuthorIdentifiers("  Alice@Example.COM ", "acct-1", "app-2", "06 12 34 56 78", " wa:123 ", "33")
	want := []AuthorIdentifier{
		{Type: "compte_id", Value: "acct-1"}, //nolint:misspell // stored identity type shared with Python
		{Type: "application_id", Value: "app-2"},
		{Type: "mail", Value: "alice@example.com"},
		{Type: "telephone", Value: "+33612345678"}, //nolint:misspell // stored identity type shared with Python
		{Type: "messagerie_id", Value: "wa:123"},   //nolint:misspell // stored identity type shared with Python
	}
	if !reflect.DeepEqual(idents, want) {
		t.Fatalf("AuthorIdentifiers:\n got %+v\nwant %+v", idents, want)
	}

	way, pid, free := DecideAuthorAttachment(nil)
	if way != AttachUnknown || pid != nil || len(free) != 0 {
		t.Fatalf("empty identifiers: got (%q, %v, %+v)", way, pid, free)
	}

	way, pid, free = DecideAuthorAttachment([]ResolvedIdentifier{
		{Type: "compte_id", Value: "acct-1"}, //nolint:misspell // stored identity type shared with Python
		{Type: "mail", Value: "alice@example.com"},
	})
	if way != AttachCreate || pid != nil || len(free) != 2 {
		t.Fatalf("all free: got (%q, %v, %+v)", way, pid, free)
	}

	p1, p2 := int64(10), int64(20)
	way, pid, free = DecideAuthorAttachment([]ResolvedIdentifier{
		{Type: "compte_id", Value: "acct-1", PersonID: &p1}, //nolint:misspell // stored identity type shared with Python
		{Type: "mail", Value: "alice@example.com", PersonID: &p2},
		{Type: "telephone", Value: "+33612345678", PersonID: nil}, //nolint:misspell // stored identity type shared with Python
	})
	if way != AttachByIdentity || pid == nil || *pid != 10 {
		t.Fatalf("conflict carrier: got (%q, %v), want (%q, 10)", way, pid, AttachByIdentity)
	}
	wantFree := []AuthorIdentifier{{Type: "telephone", Value: "+33612345678"}} //nolint:misspell // stored identity type shared with Python
	if !reflect.DeepEqual(free, wantFree) {
		t.Fatalf("conflict free: got %+v, want %+v", free, wantFree)
	}
}

func TestPersonSlugBase(t *testing.T) {
	if got := PersonSlugBase("Élodie Durand", "e@example.com", "", ""); got != "elodie-durand" {
		t.Errorf("from name: got %q", got)
	}
	if got := PersonSlugBase("", "jean.dupont_ext@example.com", "", ""); got != "jean-dupont-ext" {
		t.Errorf("from mail: got %q", got)
	}
	if got := PersonSlugBase("", "", "+33612345678", ""); got != "33612345678" {
		t.Errorf("from phone: got %q", got)
	}
	if got := PersonSlugBase("", "", "", "wa:999"); got != "wa-999" {
		t.Errorf("from messaging id: got %q", got)
	}
	if got := PersonSlugBase("", "", "", ""); got != AttachUnknown {
		t.Errorf("fallback: got %q", got)
	}
}

func TestMatchChannelMember(t *testing.T) {
	rows := []StoredChannelMember{
		{ID: 1, Name: "Alex Morgan", Mail: "alex@example.com", AccountRef: "acct-1"},
		{ID: 2, Name: "Alex Morgan", Mail: "", AccountRef: "acct-2"},
		{ID: 3, Name: "Sam Lee", Mail: "sam@example.com", AccountRef: ""},
		{ID: 4, Name: "No Mail", Mail: "", AccountRef: ""},
	}
	if m := MatchChannelMember(rows, SourcePerson{AccountID: "acct-2", Name: "Other"}); m == nil || m.ID != 2 {
		t.Fatalf("account match: got %+v, want ID 2", m)
	}
	if m := MatchChannelMember(rows, SourcePerson{AccountID: "acct-99", Mail: "alex@example.com"}); m != nil {
		t.Fatalf("conflicting account ref must not match: got %+v", m)
	}
	if m := MatchChannelMember(rows, SourcePerson{AccountID: "acct-3", Mail: "SAM@example.com"}); m == nil || m.ID != 3 {
		t.Fatalf("mail match without ref conflict: got %+v, want ID 3", m)
	}
	if m := MatchChannelMember(rows, SourcePerson{Name: "  no   mail "}); m == nil || m.ID != 4 {
		t.Fatalf("address-less name match: got %+v, want ID 4", m)
	}
	if m := MatchChannelMember(rows, SourcePerson{Name: "No Mail", Mail: "other@example.com"}); m != nil {
		t.Fatalf("mail-bearing member must not match name-only row: got %+v", m)
	}
}

func TestUnexplainedWriteJournalAndDecideMessageSender(t *testing.T) {
	t0 := time.Date(2026, 10, 16, 9, 58, 0, 0, time.UTC)
	entryAlpha := ParseWriteJournal("2026-10-16 09:58:00Z\tteams-chat\tProject Alpha\n")
	ownerAfter := SourceMessage{Ref: "m-owner", FromOwner: true, Body: "quick follow-up", ReceivedAt: "2026-10-16T09:59:30Z"}
	sentMsg := SourceMessage{Ref: "m-sent", FromOwner: true, Body: "agent reply", ReceivedAt: "2026-10-16T09:58:00Z"}
	sentRefs := map[string]bool{"m-sent": true}

	knownAlpha := TracedSend{Instant: t0, ChannelTitle: "Project Alpha", Ref: "m-sent", System: "m365"}
	if unexplained := UnexplainedWriteJournal(entryAlpha, []TracedSend{knownAlpha}); len(unexplained) != 0 {
		t.Fatalf("known send must explain its journal line, got %+v", unexplained)
	} else {
		if got := DecideMessageSender(sentMsg, sentRefs, "", unexplained, "Project Alpha"); got != SenderAgent {
			t.Errorf("traced sent message: got %q, want %q", got, SenderAgent)
		}
		if got := DecideMessageSender(ownerAfter, sentRefs, "", unexplained, "Project Alpha"); got != SenderOwner {
			t.Errorf("owner message after known send: got %q, want %q", got, SenderOwner)
		}
	}

	if unexplained := UnexplainedWriteJournal(entryAlpha, nil); len(unexplained) != 1 {
		t.Fatalf("journal line without send must stay unexplained, got %+v", unexplained)
	} else if got := DecideMessageSender(ownerAfter, sentRefs, "", unexplained, "Project Alpha"); got != SenderPresumedAgent {
		t.Errorf("owner message after external write: got %q, want %q", got, SenderPresumedAgent)
	}

	for _, tc := range []struct {
		name string
		send TracedSend
	}{
		{"empty ref", TracedSend{Instant: t0, ChannelTitle: "Project Alpha", Ref: "", System: "m365"}},
		{"manual ref", TracedSend{Instant: t0, ChannelTitle: "Project Alpha", Ref: ManualSentReference, System: "m365"}},
		{"other connector", TracedSend{Instant: t0, ChannelTitle: "Project Alpha", Ref: "m-sent", System: "whatsapp"}},
		{"partial longer title", TracedSend{Instant: t0, ChannelTitle: "Sync Project Alpha", Ref: "m-sent", System: "m365"}},
		{"outside 30s window", TracedSend{Instant: t0.Add(31 * time.Second), ChannelTitle: "Project Alpha", Ref: "m-sent", System: "m365"}},
	} {
		if unexplained := UnexplainedWriteJournal(entryAlpha, []TracedSend{tc.send}); len(unexplained) != 1 {
			t.Errorf("%s: journal line must remain unexplained, got %+v", tc.name, unexplained)
		}
	}

	atBoundary := TracedSend{Instant: t0.Add(30 * time.Second), ChannelTitle: "Project Alpha", Ref: "m-sent", System: "m365"}
	if unexplained := UnexplainedWriteJournal(entryAlpha, []TracedSend{atBoundary}); len(unexplained) != 0 {
		t.Errorf("send at 30s boundary must explain journal line, got %+v", unexplained)
	}

	twoLines := ParseWriteJournal("" +
		"2026-10-16 09:58:00Z\tteams-chat\tProject Alpha\n" +
		"2026-10-16 09:58:10Z\tteams-chat\tProject Alpha\n")
	if unexplained := UnexplainedWriteJournal(twoLines, []TracedSend{knownAlpha}); len(unexplained) != 1 || !unexplained[0].Instant.Equal(t0.Add(10*time.Second)) {
		t.Errorf("one known send must explain only one of two close lines, got %+v", unexplained)
	}
	twoKnown := []TracedSend{knownAlpha, {Instant: t0.Add(10 * time.Second), ChannelTitle: "Project Alpha", Ref: "m-sent-2", System: "m365"}}
	if unexplained := UnexplainedWriteJournal(twoLines, twoKnown); len(unexplained) != 0 {
		t.Errorf("two known sends must explain two matching lines, got %+v", unexplained)
	}

	midLine := ParseWriteJournal("2026-10-16 09:58:05Z\tteams-chat\tProject Alpha\n")
	mixedSends := []TracedSend{
		knownAlpha,
		{Instant: t0.Add(10 * time.Second), ChannelTitle: "Project Alpha", Ref: "", System: "m365"},
	}
	if unexplained := UnexplainedWriteJournal(midLine, mixedSends); len(unexplained) != 1 {
		t.Errorf("unknown send in window must preserve doubt even alongside a known send, got %+v", unexplained)
	}

	reordered := ParseWriteJournal("2026-10-16 09:58:00Z\tteams-chat\tAlice Martin, Bob Smith\n")
	if unexplained := UnexplainedWriteJournal(reordered, []TracedSend{
		{Instant: t0, ChannelTitle: "Bob Smith, Alice Martin", Ref: "m-1", System: "m365"},
	}); len(unexplained) != 0 {
		t.Errorf("reordered participant names must match, got %+v", unexplained)
	}

	byRef := ParseWriteJournal("2026-10-16 09:58:00Z\tteams-chat\t19:chat-abc@thread.v2\n")
	if unexplained := UnexplainedWriteJournal(byRef, []TracedSend{
		{Instant: t0, ChannelRef: "19:chat-abc@thread.v2", Ref: "m-1", System: "m365"},
	}); len(unexplained) != 0 {
		t.Errorf("exact channel ref must match untitled chat, got %+v", unexplained)
	}

	autoOps := ParseWriteJournal("2026-10-16 09:58:00Z\tteams-canal-auto\tCanal automatique — Ops\n") //nolint:misspell // legacy French prefix tested intentionally
	if unexplained := UnexplainedWriteJournal(autoOps, []TracedSend{
		{Instant: t0, ChannelTitle: "Canal automatique — Ops", Ref: "m-auto", System: "m365"}, //nolint:misspell // legacy French prefix tested intentionally
	}); len(unexplained) != 0 {
		t.Errorf("matching teams-canal-auto send must explain its line, got %+v", unexplained)
	}
	if unexplained := UnexplainedWriteJournal(autoOps, []TracedSend{
		{Instant: t0, ChannelTitle: "Canal automatique — Finance", Ref: "m-other-auto", System: "m365"}, //nolint:misspell // legacy French prefix tested intentionally
	}); len(unexplained) != 1 {
		t.Errorf("different teams-canal-auto channel must not explain another auto channel line, got %+v", unexplained)
	}
}
