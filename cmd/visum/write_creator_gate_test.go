// The rows whose creating key a write is checked against (#796), read from the real declarations of the commands. No
// database is opened.

//nolint:misspell // the internal command names are French, byte for byte
package main

import (
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestOwnedRowsAreReadFromTheCommandLine(t *testing.T) {
	pf := core.Designation{Table: core.OwnedPreflight, ID: 1}
	prop := func(id int64) core.Designation { return core.Designation{Table: core.OwnedProposal, ID: id} }
	cases := []struct {
		verb   verbDecl
		tokens []string
		want   []core.Designation
	}{
		{preflightOpenDecl(), []string{"--channel", "7", "--proposal", "3"}, []core.Designation{prop(3)}},
		{preflightConfirmDecl(), []string{"PF-1"}, []core.Designation{pf}},
		{preflightCancelDecl(), []string{"1"}, []core.Designation{pf}},
		{agendaConfirmDecl(), []string{"PF-1"}, []core.Designation{pf}},
		{sendDecl(), []string{"--proposal", "3", "--preflight", "PF-1"}, []core.Designation{prop(3), pf}},
		{proposalDropDecl(), []string{"3", "4"}, []core.Designation{prop(3), prop(4)}},
		{reactDecl(), []string{"--message", "8", "--preflight", "PF-1"}, []core.Designation{pf}},
		{verbDecl{internal: "mail repondre", decl: mailReplyDecl()}, []string{"--proposal", "3"},
			[]core.Designation{prop(3)}},
		{agendaCreateDecl(), []string{"--preflight", "PF-1"}, []core.Designation{pf}},
		// an unreadable reference names no row: the verb answers for it
		{preflightConfirmDecl(), []string{"nothing"}, nil},
	}
	for _, c := range cases {
		parsed := parseCommandArgs(c.tokens, globalOpts{}, c.verb.decl)
		if got := ownedRowsOf(c.verb.internal, &parsed); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v: got %v, want %v", c.verb.internal, c.tokens, got, c.want)
		}
	}
}
