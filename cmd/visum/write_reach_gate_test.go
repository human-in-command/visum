// Pure tests of the gate of the writes of a key with a reach (#794): every opened write is a leaf of the catalogue,
// and the targets the gate checks are read from the real declarations of the commands. No database is opened.

//nolint:misspell // the internal command names are French, byte for byte
package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestEveryOpenedWriteIsACatalogueLeaf(t *testing.T) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	for _, leaf := range reachWriteLeaves() {
		entry, ok := cat.Commands[leaf]
		if !ok || entry.Kind != "leaf" {
			t.Errorf("%s is not a leaf of the catalogue", leaf)
			continue
		}
		internal := strings.TrimPrefix(entry.Description.Key, "cmd.")
		if got := catalogueLeafOf(internal); got != leaf {
			t.Errorf("the gate reads %q as %q, want %q", internal, got, leaf)
		}
	}
}

func TestScopedKeyRunsOnlyTheOpenedWrites(t *testing.T) {
	want := []string{
		"agenda block remove", "agenda confirm", "agenda create", "agenda delete", "agenda meeting",
		"agenda modify", "agenda reply", "mail create", "mail forward", "mail reply", "preflight cancel",
		"preflight confirm", "preflight open", "proposal drop", "propose", "react", "send",
	}
	if got := reachWriteLeaves(); !reflect.DeepEqual(got, want) {
		t.Errorf("opened writes:\n got %q\nwant %q", got, want)
	}
	for _, leaf := range []string{"proposal decide", "delivery resolve", "setting set", "mandate set", "approval verify",
		"agenda decision", "agenda block link", "agenda block propose-removal", "client-key create"} {
		if reachWriteLeaf(leaf) || reachAwareLeaf(leaf) {
			t.Errorf("%s must stay refused", leaf)
		}
	}
}

func TestWriteTargetsAreReadFromTheCommandLine(t *testing.T) {
	mail := func(internal string, decl commandDecl) verbDecl { return verbDecl{internal: internal, decl: decl} }
	cases := []struct {
		verb    verbDecl
		tokens  []string
		targets []writeTargetRef
		refused bool
	}{
		{preflightOpenDecl(), []string{"--channel", "7", "--message", "8", "--event", "9"},
			[]writeTargetRef{{targetChannel, "7"}, {targetMessage, "8"}, {targetEvent, "9"}}, false},
		{preflightOpenDecl(), []string{"--action", "message", "--recipient", "a@example.org"}, nil, true},
		{preflightConfirmDecl(), []string{"PV-1"}, []writeTargetRef{{targetPreflight, "PV-1"}}, false},
		{preflightCancelDecl(), []string{"PV-1"}, []writeTargetRef{{targetPreflight, "PV-1"}}, false},
		{agendaConfirmDecl(), []string{"PV-1"}, []writeTargetRef{{targetPreflight, "PV-1"}}, false},
		{sendDecl(), []string{"--proposal", "3", "--message", "8", "--preflight", "PV-1"},
			[]writeTargetRef{{targetProposal, "3"}, {targetMessage, "8"}, {targetPreflight, "PV-1"}}, false},
		{sendDecl(), []string{"--person", "Alex Martin"}, nil, true},
		{proposeDecl(), []string{"8"}, []writeTargetRef{{targetMessage, "8"}}, false},
		{proposeDecl(), []string{"--person", "Alex Martin"}, nil, true},
		{proposalDropDecl(), []string{"3", "4"}, []writeTargetRef{{targetProposal, "3"}, {targetProposal, "4"}}, false},
		{reactDecl(), []string{"--message", "8", "--preflight", "PV-1"},
			[]writeTargetRef{{targetMessage, "8"}, {targetPreflight, "PV-1"}}, false},
		{mail("mail creer", mailCreateDecl()), []string{"--preflight", "PV-1"},
			[]writeTargetRef{{targetPreflight, "PV-1"}}, false},
		{mail("mail repondre", mailReplyDecl()), []string{"--message", "8", "--proposal", "3"},
			[]writeTargetRef{{targetMessage, "8"}, {targetProposal, "3"}}, false},
		{mail("mail transferer", mailForwardDecl()), []string{"--message", "8"},
			[]writeTargetRef{{targetMessage, "8"}}, false},
		{agendaReplyDecl(), []string{"42"}, []writeTargetRef{{targetEvent, "42"}}, false},
		{agendaModifyDecl(), []string{"42"}, []writeTargetRef{{targetEvent, "42"}}, false},
		{agendaDeleteDecl(), []string{"42"}, []writeTargetRef{{targetEvent, "42"}}, false},
		{agendaBlockRemoveDecl(), []string{"42"}, []writeTargetRef{{targetEvent, "42"}}, false},
		{agendaCreateDecl(), []string{"--preflight", "PV-1"}, []writeTargetRef{{targetPreflight, "PV-1"}}, false},
		{agendaMeetingDecl(), []string{"--preflight", "PV-1"}, []writeTargetRef{{targetPreflight, "PV-1"}}, false},
	}
	covered := map[string]bool{}
	for _, c := range cases {
		parsed := parseCommandArgs(c.tokens, globalOpts{}, c.verb.decl)
		targets, refused := writeTargetsOf(c.verb.internal, &parsed)
		if refused != c.refused || (!refused && !reflect.DeepEqual(targets, c.targets)) {
			t.Errorf("%s %v: targets %v, refused %v", c.verb.internal, c.tokens, targets, refused)
		}
		covered[catalogueLeafOf(c.verb.internal)] = true
	}
	for _, leaf := range reachWriteLeaves() {
		if !covered[leaf] {
			t.Errorf("the gate of %q has no case here", leaf)
		}
	}
}
