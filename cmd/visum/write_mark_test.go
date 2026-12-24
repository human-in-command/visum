package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMailMarkApprovalFollowsWhatMayHaveLeft(t *testing.T) {
	for name, c := range map[string]struct {
		failure error
		spent   bool
	}{
		"written":           {nil, true},
		"uncertain outcome": {errors.New("connection lost"), true},
		"nothing left":      {core.NewRefusals(core.Refusal{Code: core.CodeApprovalUnverified}), false},
	} {
		t.Run(name, func(t *testing.T) {
			approvalTestEnv(t)
			dateApprovalAfterTheQuestions(t)
			ctx := context.Background()
			tr, err := core.NewTranslator("en")
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.OpenDepot(ctx, os.Getenv("ASSISTANT_DB"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			id, err := db.CheckNotesApproval(ctx, "108", core.ToUTCISO(time.Now()), tr)
			if err != nil {
				t.Fatal(err)
			}
			native := nativeRead{db: db}
			markWriter{native: native}.keepApproval(id, c.failure)
			releaseApprovalClaims(native)
			spent, err := db.ApprovalClaimed(ctx, id)
			if err != nil || spent != c.spent {
				t.Fatalf("spent = %v, want %v (%v)", spent, c.spent, err)
			}
		})
	}
}
