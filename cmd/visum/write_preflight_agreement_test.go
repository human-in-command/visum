package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestCommittingMailIsConfirmedWhileTheAgreementIsAwaited(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	refused := func(operation, send string) bool {
		facts := store.PreflightFacts{ID: 1, State: core.PreflightStateOpen, ExpiresAt: "2026-01-01T01:00:00Z",
			Action: core.PreflightActionMail, Commitment: core.CommitmentYes, MailOperation: operation}
		confirmation := confirmationOf(facts, core.PreflightModeFacts{Send: send}, false, nil, "2026-01-01T00:00:00Z")
		return len(core.EvaluatePreflightConfirmation(confirmation, tr)) > 0
	}
	for _, operation := range core.MailOperations {
		if refused(operation, "validation") {
			t.Errorf("%s: a committing mail is confirmed, its agreement is checked at the send", operation)
		}
		if !refused(operation, core.SendNever) {
			t.Errorf("%s: in the mode never, nothing is confirmed", operation)
		}
	}
}
