package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPassErrorClassLabel(t *testing.T) {
	en := mustTranslator(t, "en")
	fr := mustTranslator(t, "fr")
	for class, want := range map[string][2]string{
		"ErreurAuth":           {"AuthError", "ErreurAuth"}, //nolint:misspell // stored class names shared with Python
		"ErreurConnecteur":     {"ConnectorError", "ErreurConnecteur"},
		"ErreurEnvoiIncertain": {"UncertainSendError", "ErreurEnvoiIncertain"},
	} {
		if got := PassErrorClassLabel(class, en); got != want[0] {
			t.Errorf("%q in English: %q, want %q", class, got, want[0])
		}
		if got := PassErrorClassLabel(class, fr); got != want[1] {
			t.Errorf("%q in French: %q, want %q", class, got, want[1])
		}
	}
	if got := PassErrorClassLabel("SomethingElse", en); got != "SomethingElse" {
		t.Errorf("an unknown class stands as written: %q", got)
	}
}

func TestPassKindLabelAndCursorMerge(t *testing.T) {
	if got := PassKind(PassOptions{TeamsOnly: true}); got != PassKindTeams {
		t.Errorf("TeamsOnly: got %q", got)
	}
	if got := PassKind(PassOptions{NotesOnly: true}); got != PassKindNotes {
		t.Errorf("NotesOnly: got %q", got)
	}
	if got := PassKind(PassOptions{WithoutTeams: true}); got != PassKindMails {
		t.Errorf("WithoutTeams: got %q", got)
	}
	if got := PassKind(PassOptions{}); got != PassKindComplete {
		t.Errorf("default: got %q", got)
	}
	if got := PassLabel("m365", PassKindTeams); got != "m365:teams" {
		t.Errorf("PassLabel teams: got %q", got)
	}
	if got := PassLabel("m365", PassKindMails); got != "m365" {
		t.Errorf("PassLabel mails: got %q", got)
	}

	// Merging a Teams pass never overwrites mails/agenda sections and unions limites_signalees.
	current := ParseCursorValue(&CursorRow{Value: `{
		"v": 1,
		"mails_vus": ["m1"],
		"chats": {"c1": "t1"},
		"canaux_equipe_incomplet": true,
		"limites_signalees": ["lim-a"]
	}`})
	fresh := ParseCursorValue(&CursorRow{Value: `{
		"mails_vus": ["SHOULD_NOT_OVERWRITE"],
		"chats": {"c1": "t2"},
		"canaux_equipe": {"t1": "2026-10-16T10:00:00Z"},
		"limites_signalees": ["lim-a", "lim-b"]
	}`})
	merged := MergeCursors(current, fresh, CursorSectionsForPass(PassKindTeams))
	if string(merged["mails_vus"]) != `["m1"]` {
		t.Errorf("mails_vus must stay untouched by teams pass: got %s", merged["mails_vus"])
	}
	if string(merged["chats"]) != `{"c1": "t2"}` {
		t.Errorf("chats must update: got %s", merged["chats"])
	}
	if _, stillIncomplete := merged["canaux_equipe_incomplet"]; stillIncomplete {
		t.Error("canaux_equipe_incomplet must be cleared once canaux_equipe completes")
	}
	if string(merged["limites_signalees"]) != `["lim-a","lim-b"]` {
		t.Errorf("limites_signalees must union without duplicates: got %s", merged["limites_signalees"])
	}
	if ParseCursorValue(&CursorRow{Value: "{bad-json"}) == nil {
		t.Error("unparseable cursor row must return empty non-nil map")
	}
}

func TestCursorsAfterErrors(t *testing.T) {
	previous := ParseCursorValue(&CursorRow{Value: `{
		"chats": {"c1": "old-1", "c3": null},
		"mails_vus": ["m1"],
		"agenda": {"ev1": "sig-old"}
	}`})
	next := ParseCursorValue(&CursorRow{Value: `{
		"chats": {"c1": "new-1", "c2": "new-2", "c3": "new-3"},
		"notes": {"n1": ["2026-10-16T10:00:00Z", "id1"]},
		"mails_vus": ["m1", "m2", "m3"],
		"agenda": {"ev1": "sig-new", "ev2": "sig-2"}
	}`})
	rolled := CursorsAfterErrors(previous, next,
		[]string{"c1", "c2", "c3", "n1"},
		[]string{"m2"},
		[]string{"ev1", "ev2"})

	// notes was absent from previous and n1 failed -> whole "notes" section dropped so seeding stays initial.
	if _, hasNotes := rolled["notes"]; hasNotes {
		t.Errorf("incomplete initial notes seeding must drop notes section: got %s", rolled["notes"])
	}
	var chats map[string]string
	_ = json.Unmarshal(rolled["chats"], &chats)
	if chats["c1"] != "old-1" || chats["c2"] != "" || chats["c3"] != "" {
		t.Errorf("chats rollback: got %+v", chats)
	}
	var mails []string
	_ = json.Unmarshal(rolled["mails_vus"], &mails)
	if !reflect.DeepEqual(mails, []string{"m1", "m3"}) {
		t.Errorf("mails_vus rollback: got %+v", mails)
	}
	var agenda map[string]string
	_ = json.Unmarshal(rolled["agenda"], &agenda)
	if agenda["ev1"] != "sig-old" || agenda["ev2"] != "" {
		t.Errorf("agenda rollback: got %+v", agenda)
	}
}

func TestBackoffWindowRoutesAndHotChats(t *testing.T) {
	next, pause := BackoffAfter429(0, 0)
	if next != 120 || pause != 120 {
		t.Errorf("first 429: got (%d,%d), want (120,120)", next, pause)
	}
	next, pause = BackoffAfter429(120, 300.2)
	if next != 240 || pause != 301 {
		t.Errorf("429 with longer Retry-After: got (%d,%d), want (240,301)", next, pause)
	}
	next, _ = BackoffAfter429(600, 0)
	if next != 900 {
		t.Errorf("429 cap: got %d, want 900", next)
	}
	if rem := PauseRemainingSeconds("2026-10-16T10:01:00Z", "2026-10-16T10:00:30Z"); rem != 31 {
		t.Errorf("PauseRemainingSeconds active: got %d, want 31", rem)
	}
	if rem := PauseRemainingSeconds("2026-10-16T10:00:00Z", "2026-10-16T10:00:30Z"); rem != 0 {
		t.Errorf("PauseRemainingSeconds expired: got %d, want 0", rem)
	}

	if got := OffHoursMode(true, []string{"48:notes"}, false, false); got != PassKindNotes {
		t.Errorf("OffHoursMode notes: got %q", got)
	}
	if got := TeamsRoute(true, []string{"48:notes"}, false, false, 15); got != PassKindNotes {
		t.Errorf("TeamsRoute minute 15: got %q", got)
	}
	if got := TeamsRoute(true, []string{"48:notes"}, false, false, 16); got != "rien" { //nolint:misspell // route name shared with Python
		t.Errorf("TeamsRoute minute 16: got %q", got)
	}
	if got := ConfiguredNoteRefs(" 48:notes, ,19:abc "); !reflect.DeepEqual(got, []string{"48:notes", "19:abc"}) {
		t.Errorf("ConfiguredNoteRefs: got %+v", got)
	}
	if got := AfterForNoteRead("", json.RawMessage(`["2026-10-16T09:00:00Z","m1"]`)); got != "2026-10-16T09:00:00Z" {
		t.Errorf("AfterForNoteRead from cursor: got %q", got)
	}
	if !ShouldContinueLoop(10, []string{"c1"}, 15, 50, true) || ShouldContinueLoop(40, []string{"c1"}, 15, 50, true) {
		t.Error("ShouldContinueLoop budget check failed")
	}

	acct1 := int64(1)
	acct2 := int64(2)
	channels := []ChannelWindowRow{
		{System: "m365", AccountID: &acct1, Type: ChannelTypeChat1a1, ExternalRef: "c1", HotUntil: "2026-10-16T10:15:00Z"},
		{System: "m365", AccountID: &acct2, Type: ChannelTypeChat1a1, ExternalRef: "c2", HotUntil: "2026-10-16T10:15:00Z"},
		{System: "m365", AccountID: nil, Type: ChannelTypeGroupChat, ExternalRef: "c3", ReactiveUntil: "2026-10-16T10:20:00Z"},
		{System: "m365", AccountID: &acct1, Type: ChannelMail, ExternalRef: "m1", HotUntil: "2026-10-16T10:20:00Z"},
	}
	mine := ChannelsOfAccount(channels, "m365", &acct1)
	if got := HotChatRefs(mine, "2026-10-16T10:00:00Z"); !reflect.DeepEqual(got, []string{"c1"}) {
		t.Errorf("HotChatRefs: got %+v", got)
	}
	if got := ReactiveChatRefs(mine, "2026-10-16T10:00:00Z"); !reflect.DeepEqual(got, []string{"c3"}) {
		t.Errorf("ReactiveChatRefs: got %+v", got)
	}

	p1, p2 := int64(1), int64(2)
	// First non-owner message has nil author -> must return nil, never fall through to older message p2.
	if got := HotChatInterlocutor([]HotChatAuthorRow{
		{FromOwner: true, AuthorPersonID: &p1},
		{FromOwner: false, AuthorPersonID: nil},
		{FromOwner: false, AuthorPersonID: &p2},
	}); got != nil {
		t.Errorf("HotChatInterlocutor with nil newest non-owner: got %d, want nil", *got)
	}
	if got := HotChatInterlocutor([]HotChatAuthorRow{
		{FromOwner: true, AuthorPersonID: &p1},
		{FromOwner: false, AuthorPersonID: &p2},
	}); got == nil || *got != p2 {
		t.Errorf("HotChatInterlocutor with known non-owner: got %v, want %d", got, p2)
	}
}

func TestPassHealthWarningsAndLockPath(t *testing.T) {
	fourFails := []string{"ECHEC : a", "ECHEC : b", "ECHEC : c", "ECHEC : d"} //nolint:misspell // stored error prefix
	if got := HealthFailureCount(PassKindTeams, fourFails); got != 0 {
		t.Errorf("4 failures on teams must stay 0: got %d", got)
	}
	if got := HealthFailureCount(PassKindMails, fourFails); got != 4 {
		t.Errorf("4 failures on mails must be 4: got %d", got)
	}
	if got := UnreadableChatsIn("avertissements : chat illisible 19:abc\u00a0suite"); !reflect.DeepEqual(got, []string{"19:abc"}) { //nolint:misspell // stored format
		t.Errorf("UnreadableChatsIn must stop at NBSP: got %+v", got)
	}
	streak := []string{
		"avertissements : zeta warn 42 | alpha warn 7 | chat illisible c1", //nolint:misspell // stored format
		"avertissements : alpha warn 3 | zeta warn 99 | chat illisible c1", //nolint:misspell // stored format
	}
	if got := PersistentUnreadableChats(streak, 2); !reflect.DeepEqual(got, []string{"c1"}) {
		t.Errorf("PersistentUnreadableChats: got %+v", got)
	}
	wantRep := []PassWarning{
		{Key: "zeta warn #", Text: "zeta warn 42"},
		{Key: "alpha warn #", Text: "alpha warn 7"},
	}
	if got := RepeatedWarnings(streak, 2); !reflect.DeepEqual(got, wantRep) {
		t.Errorf("RepeatedWarnings must preserve newest-pass order: got %+v, want %+v", got, wantRep)
	}
	if !WarningStreakBroken("zeta warn #", []string{"avertissements : other"}) { //nolint:misspell // stored format
		t.Error("WarningStreakBroken should be true when missing")
	}
	formatted := FormatPassWarnings([]string{"minor warning", "chat illisible c9"})
	if !strings.HasPrefix(formatted, "avertissements : chat illisible c9 | minor warning") { //nolint:misspell // stored format
		t.Errorf("unreadable chat warning must sort first: got %q", formatted)
	}

	msgs := []WakeupMessage{
		{ID: 1, Owner: false},
		{ID: 2, Owner: false},
		{ID: 3, Owner: true, OwnerNotes: false},
		{ID: 4, Owner: true, OwnerNotes: true},
	}
	MarkAnsweredWakeups(msgs, map[int64]bool{2: true})
	if got := CountNewToHandle(msgs); got != 2 {
		t.Errorf("CountNewToHandle: got %d, want 2 (id 1 and owner notes id 4)", got)
	}
	if got := CollectionLockPath(":memory:", "collecte"); got != "" { //nolint:misspell // lock suffix
		t.Errorf("memory db lock path must be empty: got %q", got)
	}
	if got := CollectionLockPath("data/visum.db", "teams"); got != "data/visum.db.teams.lock" {
		t.Errorf("file db lock path: got %q", got)
	}
}
