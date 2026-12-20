//nolint:misspell // the axis names and error codes shared with Python are French, byte for byte
package core

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMergeRuleAxesReplacesClearsAndAppends(t *testing.T) {
	current := []RuleAxis{{Axis: "personne", IDs: []int64{1}}, {Axis: "sujet", IDs: []int64{2}}}
	given := []RuleAxis{{Axis: "sujet", IDs: []int64{9}}, {Axis: "espace", IDs: []int64{3}}}
	got := MergeRuleAxes(current, map[string]bool{"personne": true}, given)
	want := []RuleAxis{{Axis: "sujet", IDs: []int64{9}}, {Axis: "espace", IDs: []int64{3}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestPlanRuleAttachRefusesARuleWithoutMoment(t *testing.T) {
	tr := mustTranslator(t, "en")
	_, err := PlanRuleAttach(RuleAttachInput{Rule: StoredRule{ID: 4}}, tr)
	if err == nil || !strings.Contains(err.Error(), "#4") {
		t.Fatalf("want a refusal naming rule 4, got %v", err)
	}
}

func TestPlanRuleAttachEndChangeIsWhatNeedsApproval(t *testing.T) {
	tr := mustTranslator(t, "en")
	rule := StoredRule{ID: 1, Moments: []string{"writing"}, EndsAt: "2099-01-01T23:00:00Z"}
	same, err := PlanRuleAttach(RuleAttachInput{Rule: rule, Now: "2026-01-01T00:00:00Z", Loc: time.UTC}, tr)
	if err != nil || same.EndChanged {
		t.Fatalf("an untouched end is no change: %+v %v", same, err)
	}
	cleared, err := PlanRuleAttach(RuleAttachInput{Rule: rule, ClearEnd: true, Now: "2026-01-01T00:00:00Z"}, tr)
	if err != nil || !cleared.EndChanged || cleared.EndsAt != "" {
		t.Fatalf("clearing the end is a change: %+v %v", cleared, err)
	}
}

func TestRuleEndInstantRefusesThePastAndGarbage(t *testing.T) {
	tr := mustTranslator(t, "en")
	if _, err := RuleEndInstant("2000-01-01", "2026-01-01T00:00:00Z", time.UTC, tr); err == nil {
		t.Fatal("a past day must be refused")
	}
	if _, err := RuleEndInstant("not a date", "2026-01-01T00:00:00Z", time.UTC, tr); err == nil {
		t.Fatal("garbage must be refused")
	}
	got, err := RuleEndInstant("2026-02-01", "2026-01-01T00:00:00Z", time.UTC, tr)
	if err != nil || got != "2026-02-02T00:00:00Z" {
		t.Fatalf("a day runs to the end of that day: %q %v", got, err)
	}
}

func TestRuleAttachmentLine(t *testing.T) {
	rank := int64(2)
	got := RuleAttachmentLine([]string{"writing", "meeting"},
		[]RuleAxisNames{{Axis: "person", Names: []string{"Ann (#1)"}}}, "2099-01-01T00:00:00+01:00", &rank, true)
	want := "moments: writing, meeting; person: Ann (#1); until: 2099-01-01T00:00:00+01:00; rank: 2; to sort"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if RuleAttachmentLine(nil, nil, "", nil, false) != "moments: -" {
		t.Fatal("no moment reads as a dash")
	}
}
