//nolint:misspell // the error codes shared with Python are French, byte for byte
package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ruleWriteCode(t *testing.T, err error) string {
	t.Helper()
	var app *AppError
	if !errors.As(err, &app) {
		t.Fatalf("want an AppError, got %v", err)
	}
	return app.Code
}

func TestCheckRuleInPlaceRefusesAWithdrawnRule(t *testing.T) {
	tr := mustTranslator(t, "en")
	err := CheckRuleInPlace(StoredRule{ID: 7, WithdrawnAt: "2026-01-01T00:00:00Z"}, tr)
	if got := ruleWriteCode(t, err); got != "etat_conflit" {
		t.Fatalf("code = %q", got)
	}
	if err := CheckRuleInPlace(StoredRule{ID: 7}, tr); err != nil {
		t.Fatalf("a standing rule is in place: %v", err)
	}
}

func TestCheckRuleConfirmableRefusesStatedAndWithdrawn(t *testing.T) {
	tr := mustTranslator(t, "en")
	stated := StoredRule{ID: 1, Source: RuleSourceOwnerStated}
	if got := ruleWriteCode(t, CheckRuleConfirmable(stated, tr)); got != "etat_conflit" {
		t.Fatalf("stated rule code = %q", got)
	}
	gone := StoredRule{ID: 2, Source: RuleSourceInferred, WithdrawnAt: "2026-01-01T00:00:00Z"}
	if got := ruleWriteCode(t, CheckRuleConfirmable(gone, tr)); got != "etat_conflit" {
		t.Fatalf("withdrawn rule code = %q", got)
	}
	if err := CheckRuleConfirmable(StoredRule{ID: 3, Source: RuleSourceInferred}, tr); err != nil {
		t.Fatalf("an inferred standing rule is confirmable: %v", err)
	}
}

func TestRuleNotFoundIsExitFiveCode(t *testing.T) {
	if got := ruleWriteCode(t, RuleNotFound(9, mustTranslator(t, "en"))); got != "introuvable" {
		t.Fatalf("code = %q", got)
	}
}

func TestRuleRemovalReasonDefaultsToDash(t *testing.T) {
	if RuleRemovalReason("") != "-" || RuleRemovalReason("why") != "why" {
		t.Fatal("the reason falls back to a dash only when empty")
	}
}

func TestPlanRuleAddRefusesEmptyTextAndPastEnd(t *testing.T) {
	tr := mustTranslator(t, "en")
	if got := ruleWriteCode(t, func() error {
		_, err := PlanRuleAdd(RuleAddInput{Text: " \u00a0\t ", Moments: []string{"writing"}, Now: "2026-01-01T00:00:00Z"}, tr)
		return err
	}()); got != "usage" {
		t.Fatalf("blank text code = %q", got)
	}
	past := "2020-01-01"
	if got := ruleWriteCode(t, func() error {
		_, err := PlanRuleAdd(RuleAddInput{
			Text: "One rule", Moments: []string{"writing"}, EndText: &past,
			Now: "2026-01-01T00:00:00Z", Loc: time.UTC,
		}, tr)
		return err
	}()); got != "usage" {
		t.Fatalf("past end code = %q", got)
	}
}

func TestPlanRuleAddReplacementGuardrails(t *testing.T) {
	tr := mustTranslator(t, "en")
	existing := []StoredRule{
		{ID: 1, Text: "Owner rule", Source: RuleSourceOwnerStated, Moments: []string{"writing"}},
		{ID: 2, Text: "Inferred rule", Source: RuleSourceInferred, Moments: []string{"writing"}},
		{ID: 3, Text: "Gone rule", Source: RuleSourceInferred, Moments: []string{"writing"}, WithdrawnAt: "2026-01-01T00:00:00Z"},
	}
	quote := "Exact owner quote"
	// Replacement existence is checked before approval, even when --quote is present.
	if _, err := PlanRuleAdd(RuleAddInput{
		Text: "New", Moments: []string{"writing"}, Quote: &quote, ReplaceIDs: []int64{2, 99},
		Existing: existing, Now: "2026-02-01T00:00:00Z",
	}, tr); ruleWriteCode(t, err) != "introuvable" {
		t.Fatalf("missing replacement code = %q", ruleWriteCode(t, err))
	}
	// Already withdrawn replacement is refused as state conflict (all-or-nothing).
	if _, err := PlanRuleAdd(RuleAddInput{
		Text: "New", Moments: []string{"writing"}, ReplaceIDs: []int64{2, 3},
		Existing: existing, Now: "2026-02-01T00:00:00Z",
	}, tr); ruleWriteCode(t, err) != "etat_conflit" {
		t.Fatalf("withdrawn replacement code = %q", ruleWriteCode(t, err))
	}
	// Replacing an owner-stated rule requires approval; replacing only an inferred rule does not.
	planStated, err := PlanRuleAdd(RuleAddInput{
		Text: "New", Moments: []string{"writing"}, ReplaceIDs: []int64{2, 1, 2},
		Existing: existing, Now: "2026-02-01T00:00:00Z",
	}, tr)
	if err != nil || !planStated.NeedsApproval || !reflect.DeepEqual(planStated.ReplaceIDs, []int64{2, 1}) {
		t.Fatalf("planStated = %+v, err = %v", planStated, err)
	}
	blankQuote := " \u00a0 "
	planInferred, err := PlanRuleAdd(RuleAddInput{
		Text: "New", Moments: []string{"writing", "writing"}, Quote: &blankQuote, ReplaceIDs: []int64{2},
		Existing: existing, Now: "2026-02-01T00:00:00Z",
	}, tr)
	if err != nil || planInferred.NeedsApproval || planInferred.Quote != nil || !reflect.DeepEqual(planInferred.Moments, []string{"writing"}) {
		t.Fatalf("planInferred = %+v, err = %v", planInferred, err)
	}
}

func TestPlanRuleAddSameTargetsExclusionsAndAdvice(t *testing.T) {
	tr := mustTranslator(t, "en")
	existing := []StoredRule{
		{ID: 1, Text: "Same target", Source: RuleSourceInferred, Moments: []string{"writing"}},
		{ID: 2, Text: "Replaced", Source: RuleSourceInferred, Moments: []string{"writing"}},
		{ID: 3, Text: "Expired", Source: RuleSourceInferred, Moments: []string{"writing"}, EndsAt: "2025-01-01T00:00:00Z"},
		{ID: 4, Text: "Other", Source: RuleSourceInferred, Moments: []string{"closing"}},
	}
	longText := strings.Repeat("word ", 26)
	quote := "  Owner words  "
	plan, err := PlanRuleAdd(RuleAddInput{
		Text: longText, Moments: []string{"writing"}, Quote: &quote, ReplaceIDs: []int64{2},
		Existing: existing, Now: "2026-02-01T00:00:00Z",
	}, tr)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if !plan.NeedsApproval || plan.Quote == nil || *plan.Quote != "Owner words" {
		t.Fatalf("quote/approval mismatch: %+v", plan)
	}
	if len(plan.SameTargets) != 1 || plan.SameTargets[0].ID != 1 {
		t.Fatalf("sameTargets = %+v", plan.SameTargets)
	}
	wantExcluded := map[int64]bool{1: true, 2: true, 3: true}
	if !reflect.DeepEqual(plan.SimilarExcluded, wantExcluded) {
		t.Fatalf("similarExcluded = %v, want %v", plan.SimilarExcluded, wantExcluded)
	}
	if plan.Advice == "" || !strings.Contains(RuleReplaceHint(9, tr), "--replaces 9") {
		t.Fatalf("advice=%q hint=%q", plan.Advice, RuleReplaceHint(9, tr))
	}
}
