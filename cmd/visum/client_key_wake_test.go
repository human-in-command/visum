// Pure tests of `client-key wake` (visum#433): which options go together. No SQLite database is opened.

package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestKeyWakeAsked(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args    []string
		want    core.KeyWakeCommand
		refused bool
	}{
		{[]string{"3", "--command", "lab-agent -p", "--detach"}, core.KeyWakeCommand{KeyID: 3, Command: "lab-agent -p", Detach: true}, false},
		{[]string{"3", "--command", "lab-agent"}, core.KeyWakeCommand{KeyID: 3, Command: "lab-agent"}, false},
		{[]string{"3", "--clear"}, core.KeyWakeCommand{KeyID: 3}, false},
		{[]string{"3"}, core.KeyWakeCommand{}, true},
		{[]string{"3", "--command", " "}, core.KeyWakeCommand{}, true},
		{[]string{"3", "--clear", "--command", ""}, core.KeyWakeCommand{}, true},
		{[]string{"3", "--clear", "--command", "lab-agent"}, core.KeyWakeCommand{}, true},
		{[]string{"3", "--clear", "--detach"}, core.KeyWakeCommand{}, true},
		{[]string{"3", "--command", `lab-agent "open`}, core.KeyWakeCommand{}, true},
	} {
		parsed := parseClientKeyLeaf(t, "wake", c.args...)
		got, refusal := keyWakeAsked(&parsed, tr)
		if (refusal != "") != c.refused || (!c.refused && got != c.want) {
			t.Errorf("%q: got %+v, refusal %q", c.args, got, refusal)
		}
	}
}
