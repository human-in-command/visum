// Pure tests of the `message_claimed` refusal (#798): its exit code, and a fix naming the holder and the expiry.

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestClaimHeldErrorNamesTheHolderAndTheExpiry(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{rt: runtimeConfig{tr: tr, loc: time.UTC}}
	expires := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	for holder, claim := range map[string]core.MessageClaim{
		"agent-a":                       {KeyID: 1, Label: "agent-a", ExpiresAt: expires},
		"a caller without a client key": {ExpiresAt: expires},
	} {
		refusal := claimHeldError(native, 42, claim)
		block := refusal.Block()
		if block.Code != core.CodeMessageClaimed || refusal.Exit() != core.ExitConflict {
			t.Errorf("%s: code %s exit %d", holder, block.Code, refusal.Exit())
		}
		if block.Fix == nil {
			t.Fatalf("%s: no fix", holder)
		}
		for _, want := range []string{"#42", holder, "2026-12-14 09:30", "message claim 42 --release"} {
			if !strings.Contains(*block.Fix, want) {
				t.Errorf("%s: the fix lacks %q: %s", holder, want, *block.Fix)
			}
		}
	}
}
