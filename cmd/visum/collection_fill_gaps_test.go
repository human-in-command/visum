package main

import (
	"reflect"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// fillGapsFixture is a plan of two fills (the first with an assumed start) and one gap left out, with its outcomes.
func fillGapsFixture() (core.GapFillPlan, []store.GapFillOutcome) {
	first := core.GapFill{Gap: core.RecordedGap{ID: 7, Connector: "imap", Account: "pro", Channel: "INBOX"},
		From: "2026-03-01T08:00:00Z", To: "2026-03-05T18:00:00Z", AssumedStart: true}
	second := core.GapFill{Gap: core.RecordedGap{ID: 8, Connector: "imap", Account: "pro", Channel: "Sent"},
		From: "2026-03-02T00:00:00Z", To: "2026-03-03T00:00:00Z"}
	plan := core.GapFillPlan{
		Fills: []core.GapFill{first, second},
		LeftOut: []core.GapLeftOut{{Gap: core.RecordedGap{ID: 9, Connector: "imap", Account: "pro", Channel: "Old",
			To: "2026-02-01T00:00:00Z"}, Reason: core.GapSkipTooOld}},
	}
	var report store.HistoryReport
	report.Messages.Read, report.Messages.Inserted = 12, 3
	filled := store.GapFillOutcome{Filled: true, Report: report, Wakeups: make([]store.WakeupReportLine, 2)}
	failed := store.GapFillOutcome{Failed: true, Reason: core.GapFillSourceUnreadable}
	return plan, []store.GapFillOutcome{filled, failed}
}

func fillEntry(t *testing.T, list core.Value, i int) core.OrderedObject {
	t.Helper()
	if list.Kind != core.ValueList || i >= len(list.List) {
		t.Fatalf("list item %d missing in %+v", i, list)
	}
	return list.List[i].Object
}

func fieldOf(t *testing.T, obj core.OrderedObject, key string) core.Value {
	t.Helper()
	v, ok := obj.Get(key)
	if !ok {
		t.Fatalf("field %q missing", key)
	}
	return v
}

func TestGapFillsValueShapeAndOrder(t *testing.T) {
	plan, outs := fillGapsFixture()
	list := gapFillsValue(plan, outs, false, false, time.UTC)
	if len(list.List) != 3 {
		t.Fatalf("gap_fills has %d entries, want the two fills then the gap left out", len(list.List))
	}
	wantKeys := []string{"id", "connector", "account", "channel", "from", "to", "assumed_start", "outcome", "reason",
		"read", "inserted", "wake_ups", "unreadable", "write_errors"}
	if got := fillEntry(t, list, 0).Keys(); !reflect.DeepEqual(got, wantKeys) {
		t.Errorf("entry keys = %v, want %v", got, wantKeys)
	}
	first := fillEntry(t, list, 0)
	if fieldOf(t, first, "id").Int != 7 || fieldOf(t, first, "outcome").Text != "filled" {
		t.Errorf("first entry = id %d outcome %q, want 7 filled", fieldOf(t, first, "id").Int, fieldOf(t, first, "outcome").Text)
	}
	if !fieldOf(t, first, "assumed_start").Bool {
		t.Errorf("the assumed start of the first fill is not shown")
	}
	if fieldOf(t, first, "read").Int != 12 || fieldOf(t, first, "inserted").Int != 3 || fieldOf(t, first, "wake_ups").Int != 2 {
		t.Errorf("counts of the first fill are wrong")
	}
	second := fillEntry(t, list, 1)
	if fieldOf(t, second, "outcome").Text != "failed" || fieldOf(t, second, "reason").Text != core.GapFillSourceUnreadable {
		t.Errorf("failed fill = %q / %q, want failed with its reason", fieldOf(t, second, "outcome").Text,
			fieldOf(t, second, "reason").Text)
	}
	left := fillEntry(t, list, 2)
	if fieldOf(t, left, "outcome").Text != core.GapSkipTooOld || fieldOf(t, left, "assumed_start").Bool {
		t.Errorf("gap left out = %q, want too_old without an assumed start", fieldOf(t, left, "outcome").Text)
	}
}

func TestGapFillsValueDryRunListsPlannedFillsOnly(t *testing.T) {
	plan, _ := fillGapsFixture()
	list := gapFillsValue(plan, nil, true, false, time.UTC)
	for i := 0; i < 2; i++ {
		if got := fieldOf(t, fillEntry(t, list, i), "outcome").Text; got != "planned" {
			t.Errorf("dry run entry %d = %q, want planned", i, got)
		}
	}
}

func TestGapFillsValueBusyLockSkipsTheRest(t *testing.T) {
	plan, _ := fillGapsFixture()
	busy := []store.GapFillOutcome{{Cut: true, Reason: "busy"}}
	list := gapFillsValue(plan, busy, false, false, time.UTC)
	for i := 0; i < 2; i++ {
		if got := fieldOf(t, fillEntry(t, list, i), "outcome").Text; got != "busy" {
			t.Errorf("entry %d under a busy lock = %q, want busy", i, got)
		}
	}
}

func TestGapFillsValueErrorLeavesTheRestNotRun(t *testing.T) {
	plan, outs := fillGapsFixture()
	list := gapFillsValue(plan, outs[:1], false, true, time.UTC)
	if got := fieldOf(t, fillEntry(t, list, 0), "outcome").Text; got != "filled" {
		t.Errorf("fill before the error = %q, want filled", got)
	}
	if got := fieldOf(t, fillEntry(t, list, 1), "outcome").Text; got != gapNotRun {
		t.Errorf("fill after the error = %q, want %s", got, gapNotRun)
	}
}
