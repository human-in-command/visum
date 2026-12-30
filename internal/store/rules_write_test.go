//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

const mandateFixtureNow = "2026-10-20T08:00:00Z"

func seedMandateFixture(t *testing.T, db *DB) int64 {
	t.Helper()
	id, _, err := db.MandateCreate(context.Background(), MandateCreateInput{
		Title: "Fixture mandate", Origin: "assistant", Supervision: core.SupervisionNone,
		By: "assistant", Now: mandateFixtureNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestMandateWritesCheckTheStoredState(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	id := seedMandateFixture(t, db)
	states := func() int64 {
		return scalar(t, db, "SELECT COUNT(*) FROM mandat_etat WHERE mandat_id=?", id)
	}
	before, history := states(), historyCount(t, db)
	var conflict *MandateStateConflictError
	_, err := db.MandateReview(ctx, id, "review", "assistant", MandateApproval{}, mandateFixtureNow)
	if !errors.As(err, &conflict) || conflict.Current != core.MandateStateProposed {
		t.Fatalf("review of a proposed mandate: %v", err)
	}
	_, err = db.MandateDecide(ctx, id, []string{core.MandateStateActive}, core.MandateStateRevoked,
		"revoke", "assistant", MandateApproval{}, mandateFixtureNow)
	if !errors.As(err, &conflict) || conflict.Current != core.MandateStateProposed {
		t.Fatalf("decision from another state: %v", err)
	}
	if states() != before || historyCount(t, db) != history {
		t.Fatal("a conflicting call wrote")
	}
	if _, err := db.MandateDecide(ctx, id, []string{core.MandateStateProposed}, core.MandateStateRefused,
		"refuse", "assistant", MandateApproval{}, mandateFixtureNow); err != nil {
		t.Fatal(err)
	}
	state, err := db.MandateState(ctx, id)
	if err != nil || state != core.MandateStateRefused {
		t.Fatalf("state: %q %v", state, err)
	}
	history = historyCount(t, db)
	_, err = db.MandateAddTopics(ctx, id, []int64{1}, "assistant", MandateApproval{})
	if !errors.As(err, &conflict) || conflict.Current != core.MandateStateRefused {
		t.Fatalf("topics on a refused mandate: %v", err)
	}
	if historyCount(t, db) != history {
		t.Fatal("a conflicting call wrote")
	}
}

func TestMandateWritesUnknownID(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := db.MandateDecide(ctx, 999, nil, core.MandateStateRevoked, "revoke", "assistant",
		MandateApproval{}, mandateFixtureNow); !errors.Is(err, ErrMandateNotFound) {
		t.Errorf("decision: %v", err)
	}
	if _, err := db.MandateReview(ctx, 999, "review", "assistant", MandateApproval{},
		mandateFixtureNow); !errors.Is(err, ErrMandateNotFound) {
		t.Errorf("review: %v", err)
	}
	if _, err := db.MandateAddTopics(ctx, 999, []int64{1}, "assistant",
		MandateApproval{}); !errors.Is(err, ErrMandateNotFound) {
		t.Errorf("topics: %v", err)
	}
}
