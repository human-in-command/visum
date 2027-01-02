package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

const brokenField = "Quote\n── extra section"

const flatField = "Quote ── extra section"

func flatNative(t *testing.T) nativeRead {
	t.Helper()
	return nativeRead{rt: runtimeConfig{loc: time.UTC, tr: mustCmdTranslator(t, core.LangEnglish)}}
}

func assertFlatLines(t *testing.T, lines []string, fields int) {
	t.Helper()
	for _, line := range lines {
		if strings.ContainsAny(line, "\r\n\t\x1b") {
			t.Errorf("line is not flat: %q", line)
		}
	}
	if got := strings.Count(strings.Join(lines, "\n"), flatField); got != fields {
		t.Errorf("flat fields: got %d, want %d:\n%s", got, fields, strings.Join(lines, "\n"))
	}
}

func TestScreenCellKeepsOneLineAtExactWidth(t *testing.T) {
	for input, want := range map[string]string{
		"a\nb":              "a b     ",
		"a\r\nb":            "a b     ",
		"a\t\t  b":          "a b     ",
		"\x1b[31mab\x1b[0m": "ab      ",
		"abcd\nefgh":        "abcd ef…",
		" \n\t ":            "-       ",
	} {
		if got := screenCell(input, 8); got != want {
			t.Errorf("screenCell(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestToHandleScreensKeepFieldsOnTheirLine(t *testing.T) {
	text := brokenField
	result := store.ToHandleResult{
		Sections: map[string][]store.ToHandleConversation{
			core.ConversationSectionToRead: {{Title: &text, Cause: text, Notes: []string{text}}},
		},
		Suites:   []store.SuiteEntry{{MessageID: 1, ToDo: &text, Ticket: &text}},
		Deferred: &store.DeferredQualification{Subjects: []store.DeferredSubject{{Name: text}}, NextCommands: []string{text}},
	}
	assertFlatLines(t, toHandleScreen(result, flatNative(t)), 7)
	awaiting := store.ToHandleAwaitingResult{
		Entries: []core.LastWordEntry{{Title: &text}},
		Cases:   []core.WaitingCase{{CaseID: 1, Title: text}},
	}
	for _, line := range awaitingScreen(awaiting, flatNative(t)) {
		if strings.ContainsAny(line, "\r\n") {
			t.Errorf("line is not flat: %q", line)
		}
	}
}

func TestBriefDayScreenKeepsFieldsOnTheirLine(t *testing.T) {
	text := brokenField
	message := store.BriefMessageLine{Author: text, Excerpt: text}
	result := store.BriefDayResult{
		Urgencies: []string{text},
		Agenda: []store.BriefAgendaLine{{Subject: &text, Organizer: &text,
			Decision: &store.BriefDecisionLine{Label: text, Reason: &text}}},
		OpenPoints: []store.BriefPointLine{{Title: &text, LastMessage: message, ToDo: &text}},
		Cases:      []store.BriefCaseDayLine{{Title: text, Reason: "deadline"}},
		FollowUps:  []store.SuiteEntry{{Title: &text, ToDo: &text}},
		Awaiting:   []store.BriefAwaitingLine{{Title: &text}},
		ToRead:     []store.BriefToReadLine{{Title: &text}},
		Drafts:     []store.BriefDraftLine{{Recipients: &text}},
		Rules:      []store.BriefRuleLine{{Text: text}},
	}
	lines := briefDayScreen(result, flatNative(t))
	assertFlatLines(t, lines, 16)
	if slices.Contains(lines, "── extra section") {
		t.Errorf("unexpected section line:\n%s", strings.Join(lines, "\n"))
	}
}

func TestBriefMeetingScreenKeepsFieldsOnTheirLine(t *testing.T) {
	text := brokenField
	result := store.BriefMeetingResult{
		Event:     store.BriefMeetingEventLine{Subject: &text, Organizer: &text},
		Attendees: []store.BriefAttendeeLine{{Name: text}},
		People: []store.BriefPersonLine{{Name: text, Cases: []store.BriefCaseRef{{ID: 1, Title: &text}},
			Exchanges: []store.BriefMessageLine{{Author: text, Excerpt: text}}}},
	}
	assertFlatLines(t, briefMeetingScreen(result, flatNative(t)), 7)
}

func TestToHandleFirstContactLabel(t *testing.T) {
	conv := int64(12)
	title := "Alex"
	received := "2027-01-01T08:00:00+01:00"
	result := store.ToHandleResult{
		Sections: map[string][]store.ToHandleConversation{
			core.ConversationSectionFirstContacts: {{
				Conversation: &conv,
				Title:        &title,
				ChannelType:  "chat_1a1",
				LastReceived: &received,
				Messages:     1,
				FirstContact: true,
			}},
		},
	}
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		lang   string
		want   string
		forbid string
	}{
		{core.LangEnglish, "no prior reply", "unknown sender"},
		{core.LangFrench, "sans échange préalable", "expéditeur inconnu"},
	} {
		native := nativeRead{now: now, rt: runtimeConfig{loc: time.UTC, tr: mustCmdTranslator(t, tc.lang)}}
		screen := strings.Join(toHandleScreen(result, native), "\n")
		if !strings.Contains(screen, tc.want) {
			t.Errorf("%s: missing %q in:\n%s", tc.lang, tc.want, screen)
		}
		if strings.Contains(screen, tc.forbid) {
			t.Errorf("%s: unexpected %q in:\n%s", tc.lang, tc.forbid, screen)
		}
	}
}
