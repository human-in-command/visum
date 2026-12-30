package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestRuleAttachRefusesARuleChangedSinceItWasRead(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]string{
		"unchanged": "",
		"removed":   "UPDATE rule SET retiree_le='2026-10-02T08:00:00Z' WHERE id=1",
		"confirmed": "UPDATE rule SET source='dit_titulaire' WHERE id=1",
		"ended":     "UPDATE rule SET fin_le='2027-01-01T00:00:00Z' WHERE id=1",
		"moved":     "UPDATE rule SET moments='[]' WHERE id=1",
		"targeted":  "INSERT INTO rule_target (rule_id, canal_type) VALUES (1,'one_on_one_chat')",
		"gone":      "DELETE FROM rule WHERE id=1",
	} {
		t.Run(name, func(t *testing.T) {
			db := openTestDB(t)
			ctx := context.Background()
			execState(t, db, `INSERT INTO rule (id, texte, moments, source) VALUES (1,'fixture','["draft"]','deduit')`)
			view, err := db.RuleAttachView(ctx, 1, time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			if change != "" {
				execState(t, db, change)
			}
			rank := int64(3)
			_, err = db.RuleAttach(ctx, RuleAttachInput{
				ID: 1, Plan: core.RuleAttachPlan{Moments: []string{"draft"}, Rank: &rank}, Before: view.Before,
				Seen: view.Rule, By: "titulaire", Now: "2026-10-03T08:00:00Z", Loc: time.UTC, Tr: tr,
			})
			var app *core.AppError
			switch name {
			case "unchanged":
				if err != nil {
					t.Fatal(err)
				}
				return
			case "gone":
				if !errors.Is(err, ErrRuleNotFound) {
					t.Fatalf("want rule not found, got %v", err)
				}
			default:
				if !errors.As(err, &app) || app.Exit() != core.ExitConflict || app.Block().Code != "state_conflict" {
					t.Fatalf("want a state conflict, got %v", err)
				}
			}
			if n := scalar(t, db, "SELECT COUNT(*) FROM rule WHERE rang=3"); n != 0 {
				t.Fatalf("the stale write went through: %d", n)
			}
		})
	}
}
