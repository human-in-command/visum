//nolint:misspell // the error codes shared with Python are French, byte for byte
package core

import (
	"errors"
	"testing"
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
