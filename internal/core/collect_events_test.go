package core

import (
	"testing"
	"time"
)

func TestIsBlockSubjectAndEventMessageType(t *testing.T) {
	if !IsBlockSubject("[Bloc assistant] Deep work") { //nolint:misspell // mark shared with Python
		t.Error("plain block subject should match")
	}
	if !IsBlockSubject("\u00a0 [Bloc assistant] Focus") { //nolint:misspell // mark shared with Python
		t.Error("block subject with leading NBSP should match")
	}
	if IsBlockSubject("Review [Bloc assistant] notes") { //nolint:misspell // mark shared with Python
		t.Error("mark in middle of subject must not match")
	}
	if got := EventMessageType(true, EventModified); got != EventMessageCancelled {
		t.Errorf("cancelled event type: got %q", got)
	}
	if got := EventMessageType(false, EventModified); got != EventMessageModified {
		t.Errorf("modified event type: got %q", got)
	}
	if got := EventMessageType(false, EventNew); got != EventMessageNew {
		t.Errorf("new event type: got %q", got)
	}
}

func TestMeetingChangeSoonAndOutcome(t *testing.T) {
	before := &EventSnapshot{
		Start:       "2026-10-18T10:00:00Z",
		End:         "2026-10-18T11:00:00Z",
		OwnerAnswer: "accepted",
	}
	moved := SourceEvent{
		Start:       "2026-10-19T14:00:00Z",
		End:         "2026-10-19T15:00:00Z",
		OwnerAnswer: "accepted",
	}
	if got := MeetingChange(before, moved); got != EventChangeMoved {
		t.Errorf("moved meeting: got %q", got)
	}
	cancelled := moved
	cancelled.Cancelled = true
	if got := MeetingChange(before, cancelled); got != EventChangeCancelled {
		t.Errorf("cancelled meeting: got %q", got)
	}
	declinedBefore := *before
	declinedBefore.OwnerAnswer = "declined"
	if got := MeetingChange(&declinedBefore, cancelled); got != "" {
		t.Errorf("previously declined meeting must stay silent: got %q", got)
	}
	declinedNow := cancelled
	declinedNow.OwnerAnswer = "declined"
	if got := MeetingChange(before, declinedNow); got != "" {
		t.Errorf("newly declined meeting must stay silent: got %q", got)
	}
	alreadyCancelled := *before
	alreadyCancelled.Cancelled = true
	if got := MeetingChange(&alreadyCancelled, cancelled); got != "" {
		t.Errorf("already cancelled meeting must stay silent: got %q", got)
	}
	sameTime := SourceEvent{Start: before.Start, End: before.End, OwnerAnswer: "accepted"}
	if got := MeetingChange(before, sameTime); got != "" {
		t.Errorf("same-time edit must not count as movement: got %q", got)
	}

	now := "2026-10-16T10:00:00Z"
	if !MeetingChangeSoon(before, moved, now, 7) {
		t.Error("meeting 2 days out should be soon within 7 days")
	}
	farBefore := &EventSnapshot{Start: "2026-11-10T10:00:00Z", End: "2026-11-10T11:00:00Z"}
	farEv := SourceEvent{Start: "2026-11-12T10:00:00Z", End: "2026-11-12T11:00:00Z"}
	if MeetingChangeSoon(farBefore, farEv, now, 7) {
		t.Error("meeting > 7 days out must not be soon")
	}
	// Moved from soon to far: old time is still within horizon, so still soon.
	if !MeetingChangeSoon(before, farEv, now, 7) {
		t.Error("meeting moved from near future to far future must still be soon")
	}

	if got := MeetingChangeOutcome("", false, "urgent", true); got != EventOutcomeRule {
		t.Errorf("urgent rule without movement: got %q", got)
	}
	if got := MeetingChangeOutcome("", false, "checkpoint", true); got != EventOutcomeRule {
		t.Errorf("checkpoint rule without movement: got %q", got)
	}
	if got := MeetingChangeOutcome(EventChangeMoved, true, "mute", true); got != "" {
		t.Errorf("mute rule must silence moved meeting: got %q", got)
	}
	if got := MeetingChangeOutcome(EventChangeMoved, true, "watch", true); got != "" {
		t.Errorf("watch rule must silence moved meeting: got %q", got)
	}
	if got := MeetingChangeOutcome(EventChangeMoved, true, "follow", true); got != EventOutcomeWake {
		t.Errorf("follow rule leaves soon moved meeting to wake: got %q", got)
	}
	if got := MeetingChangeOutcome(EventChangeMoved, false, "follow", false); got != EventOutcomeCheckpoint {
		t.Errorf("distant moved meeting without rule: got %q", got)
	}
}

func TestFormatClearSpan(t *testing.T) {
	paris, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	same := FormatClearSpan("2026-12-11T13:00:00Z", "2026-12-11T14:00:00Z", paris)
	if same != "2026-12-11 14:00-15:00" {
		t.Errorf("same-day span: got %q", same)
	}
	cross := FormatClearSpan("2026-12-11T22:30:00Z", "2026-12-12T00:15:00Z", paris)
	if cross != "2026-12-11 23:30-2026-12-12 01:15" {
		t.Errorf("cross-day span: got %q", cross)
	}
	utcSame := FormatClearSpan("2026-12-11T13:00:00Z", "2026-12-11T14:00:00Z", time.UTC)
	if utcSame != "2026-12-11 13:00-14:00" {
		t.Errorf("UTC same-day span: got %q", utcSame)
	}
}

func TestAbsentEventsAndMovedSeries(t *testing.T) {
	now := "2026-10-16T10:00:00Z"
	win := TimeSpan{Start: "2026-10-16T00:00:00Z", End: "2026-10-30T00:00:00Z"}
	known := []StoredEventForAbsence{
		{ID: 1, Ref: "ev-seen", Start: "2026-10-17T10:00:00Z", SeenAt: "2026-10-16T09:00:00Z"},
		{ID: 2, Ref: "ev-missing-late", ICalUID: "uid-2", Start: "2026-10-20T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z"},
		{ID: 3, Ref: "ev-missing-early", ICalUID: "uid-series", Start: "2026-10-18T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z"},
		{ID: 4, Ref: "ev-outside-win", Start: "2026-11-05T10:00:00Z", SeenAt: "2026-10-16T09:00:00Z"},
		{ID: 5, Ref: "ev-past", Start: "2026-10-16T08:00:00Z", SeenAt: "2026-10-15T09:00:00Z"},
		{ID: 6, Ref: "ev-stale", Start: "2026-10-19T10:00:00Z", SeenAt: "2026-10-01T09:00:00Z"},
		{ID: 7, Ref: "ev-owner", Start: "2026-10-19T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z", OwnerOrganizes: true},
		{ID: 8, Ref: "ev-block", Start: "2026-10-19T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z", Block: true},
		{ID: 9, Ref: "ev-declined", Start: "2026-10-19T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z", OwnerAnswer: "declined"},
		{ID: 10, Ref: "ev-cancelled", Start: "2026-10-19T10:00:00Z", SeenAt: "2026-10-15T09:00:00Z", Cancelled: true},
	}
	missing := AbsentEvents(known, map[string]bool{"ev-seen": true}, win, now)
	if len(missing) != 2 || missing[0].ID != 3 || missing[1].ID != 2 {
		t.Fatalf("AbsentEvents: got %+v, want IDs [3, 2]", missing)
	}
	// Empty window (partial read) must yield zero absents.
	if empty := AbsentEvents(known, map[string]bool{}, TimeSpan{}, now); len(empty) != 0 {
		t.Fatalf("partial read with empty window must yield no absents: got %+v", empty)
	}

	fresh := []SourceEvent{
		{Ref: "ev-seen", Start: "2026-10-17T10:00:00Z"},
		{Ref: "ev-series-new-2", ICalUID: "uid-series", Start: "2026-10-25T10:00:00Z"},
		{Ref: "ev-series-new-1", ICalUID: "uid-series", Start: "2026-10-19T14:00:00Z"},
	}
	moved := MovedSeries(missing, known, fresh, now)
	match, ok := moved["uid-series"]
	if !ok || match.Missing.ID != 3 || match.NewIndex != 2 {
		t.Fatalf("MovedSeries: got %+v, want uid-series -> Missing.ID=3 NewIndex=2", moved)
	}
}

func TestWrittenRecentlyByUsAndValidateEvent(t *testing.T) {
	now := "2026-10-16T10:15:00Z"
	if ok, err := WrittenRecentlyByUs("2026-10-16T10:05:00Z", now, 15); err != nil || !ok {
		t.Errorf("10 minutes ago should count as written recently by us: ok=%v err=%v", ok, err)
	}
	if ok, err := WrittenRecentlyByUs("2026-10-16T10:00:00Z", now, 15); err != nil || ok {
		t.Errorf("exactly 15 minutes ago must not count (strict <): ok=%v err=%v", ok, err)
	}
	if ok, err := WrittenRecentlyByUs("", now, 15); err != nil || ok {
		t.Errorf("empty cursor timestamp must return (false, nil): ok=%v err=%v", ok, err)
	}
	if _, err := WrittenRecentlyByUs("not-a-timestamp", now, 15); err == nil {
		t.Error("unparseable cursor timestamp must return an error")
	}
	if _, err := WrittenRecentlyByUs("2026-10-16T10:05:00Z", "not-a-timestamp", 15); err == nil {
		t.Error("unparseable current timestamp must return an error")
	}
	if ValidateIngestEvent(SourceEvent{Ref: "", Signature: "s1"}) == "" {
		t.Error("empty Ref must fail validation")
	}
	if ValidateIngestEvent(SourceEvent{Ref: "e1", Signature: ""}) == "" {
		t.Error("empty Signature must fail validation")
	}
	if got := ValidateIngestEvent(SourceEvent{Ref: "e1", Signature: "s1"}); got != "" {
		t.Errorf("valid event got %q", got)
	}
}

func TestChooseCursorRow(t *testing.T) {
	rows := []CursorRow{
		{AccountID: 0, Value: `{"legacy":true}`},
		{AccountID: 2, Value: ""},
		{AccountID: 3, Value: `{"other":true}`},
	}
	// Present account row with empty value wins over legacy row with content.
	if got := ChooseCursorRow(rows, 2); got == nil || got.AccountID != 2 || got.Value != "" {
		t.Fatalf("empty account row must beat legacy row: got %+v", got)
	}
	// Absent account falls back to legacy row (0), never another account.
	if got := ChooseCursorRow(rows, 9); got == nil || got.AccountID != 0 {
		t.Fatalf("absent account must fall back to legacy row 0: got %+v", got)
	}
	// Without legacy row, absent account returns nil (never another account's row).
	noLegacy := []CursorRow{{AccountID: 3, Value: `{"other":true}`}}
	if got := ChooseCursorRow(noLegacy, 9); got != nil {
		t.Fatalf("must never return another account's cursor row: got %+v", got)
	}
}

func TestBlockSubjectCarriesItsMarkOnce(t *testing.T) {
	for subject, want := range map[string]string{
		"Focus":                        "[Bloc assistant] Focus", //nolint:misspell // mark shared with Python
		"\u00a0[Bloc assistant]Focus ": "[Bloc assistant] Focus", //nolint:misspell // mark shared with Python
		"":                             "[Bloc assistant]",       //nolint:misspell // mark shared with Python
	} {
		if got := BlockSubject(subject); got != want {
			t.Errorf("%q gives %q, not %q", subject, got, want)
		}
	}
}
