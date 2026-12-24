package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMarkApprovalFollowsWhatMayHaveLeft(t *testing.T) {
	for name, c := range map[string]struct {
		cause error
		spent bool
	}{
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
			var out bytes.Buffer
			run := &sendRun{native: nativeRead{rt: runtimeConfig{tr: tr, loc: time.UTC}, db: db,
				conf: core.DefaultINI(core.SystemLinux), now: time.Now()}, stdout: &out, stderr: &out}
			run.writeFailed(ctx, &sendCheck{markApproval: &id}, &sendDelivery{}, c.cause)
			releaseApprovalClaims(run.native)
			spent, err := db.ApprovalClaimed(ctx, id)
			if err != nil || spent != c.spent {
				t.Fatalf("spent = %v, want %v (%v)\n%s", spent, c.spent, err, out.String())
			}
		})
	}
}
