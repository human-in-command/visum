package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// Every section the JSON answer of a checkpoint adds shows in its text, the automatic sends to report first (visum#924).
func TestTheTextOfACheckpointShowsEverySectionOfTheJSON(t *testing.T) {
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{rt: runtimeConfig{loc: time.UTC, tr: tr}}
	said, weekly := "See you Tuesday", &store.WeeklyReviewBlock{SignalCount: 1, See: "rule suggest"}
	extras := &store.CheckpointExtras{
		Label:            "8h",
		Paces:            []store.PaceLine{{ID: 1, Axis: "person"}},
		TodayAgenda:      []store.TodayAgendaEntry{{ID: 2}},
		MorningPoint:     &store.AgendaMorningPointResult{},
		DueRetries:       []store.TriageSummary{{}},
		ProposedMandates: []store.ProposedMandate{{ID: 3}},
		AutoReports:      []store.AutoReportEntry{{SendID: 4, AtLocal: "2026-01-05T07:00", Text: &said}},
		WeeklyReview:     weekly,
	}
	keys := func(result store.ToHandleResult) []string {
		var out []string
		for _, field := range core.Translate(toHandleData(result, native), tr).Object.Fields() {
			out = append(out, field.Key)
		}
		return out
	}
	without := keys(store.ToHandleResult{})
	screen := checkpointScreen(extras, native)
	text := strings.Join(screen, "\n")
	for _, key := range keys(store.ToHandleResult{Checkpoint: extras}) {
		shown := slices.ContainsFunc(screen, func(line string) bool {
			return line == "── "+key || strings.HasPrefix(line, "── "+key+": ")
		})
		if !slices.Contains(without, key) && !shown {
			t.Errorf("section %q of the JSON answer is not in the text:\n%s", key, text)
		}
	}
	if len(screen) < 2 || !strings.Contains(screen[1], "4") || !strings.Contains(screen[1], said) {
		t.Errorf("the send to report does not come first:\n%s", text)
	}
}
