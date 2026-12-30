package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestEveryLeafGivesItsPublicPathAsCommandName(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	for public, entry := range catalogueLeaves(t) {
		internal, ok := strings.CutPrefix(entry.Description.Key, "cmd.")
		if !ok {
			t.Errorf("%s: description key %q names no command", public, entry.Description.Key)
			continue
		}
		if got := core.CommandName(internal, tr); got != public {
			t.Errorf("%s: command name of %q is %q", public, internal, got)
		}
	}
}
