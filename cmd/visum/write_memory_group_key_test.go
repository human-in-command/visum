// The refusal of `group member` when the key sees no use of the group (#797). No database is opened.

package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestAGroupRefusalWithNothingToNameListsNothing(t *testing.T) {
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		t.Fatal(err)
	}
	title, mandate := "Alpha", int64(10)
	named := groupInUseMessage(tr, "team", []store.GroupUsageLine{{Mandate: &mandate, Title: &title, Send: "auto"}})
	if !strings.Contains(named, "#10 Alpha") {
		t.Errorf("got %q", named)
	}
	bare := groupInUseMessage(tr, "team", nil)
	if !strings.Contains(bare, "team") || !strings.Contains(bare, "--approval") || strings.Contains(bare, "{") ||
		strings.Contains(bare, ": .") {
		t.Errorf("got %q", bare)
	}
}
