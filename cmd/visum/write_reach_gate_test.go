// Pure tests of the gate of the writes of a key with a reach (#794): every opened write is a leaf of the catalogue,
// and the targets the gate checks are read from the real declarations of the commands. No database is opened.

//nolint:misspell // the internal command names are French, byte for byte
package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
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
		"agenda modify", "agenda reply", "auto suspend", "checkpoint close", "mail create", "mail forward", "mail reply", "message confirm",
		"preflight cancel",
		"preflight confirm", "preflight open", "proposal decide", "proposal drop", "propose", "react", "send",
	}
	if got := slices.DeleteFunc(reachWriteLeaves(), reachCutsMemory); !reflect.DeepEqual(got, want) {
		t.Errorf("opened writes:\n got %q\nwant %q", got, want)
	}
	memory := []string{ // the writes over the owner's memory (#799)
		"case link", "case open", "case state", "case unlink", "message qualify", "note add", "note remove", "person alias", "person fact",
		"person identity-add", "person identity-confirm", "person identity-unlink", "person nature", "person topic",
		"person trust", "register note",
	}
	if got := slices.DeleteFunc(reachWriteLeaves(), func(leaf string) bool { return !reachCutsMemory(leaf) }); !reflect.DeepEqual(got, memory) {
		t.Errorf("opened writes over the memory:\n got %q\nwant %q", got, memory)
	}
	for _, leaf := range []string{"auto resume", "client-key caps", "delivery resolve", "setting set", "mandate set", "approval verify",
		"agenda decision", "agenda block link", "agenda block propose-removal", "client-key create", "person merge",
		"person seal", "rule add", "style validate"} {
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
		{autoSuspendDecl(), nil, nil, false}, // the switch of every key: any agent may stop the automatic sends
		{autoSuspendDecl(), []string{"--key", "4"}, []writeTargetRef{{targetClientKey, "4"}}, false},
		{autoSuspendDecl(), []string{"--key", "0"}, []writeTargetRef{{targetClientKey, "0"}}, false},
		{proposeDecl(), []string{"8"}, []writeTargetRef{{targetMessage, "8"}}, false},
		{proposeDecl(), []string{"--person", "Alex Martin"}, nil, true},
		{proposalDecideDecl(), []string{"3", "--answer", "validated-as-is", "--approval", "yes"},
			[]writeTargetRef{{targetProposal, "3"}}, false},
		{messageQualifyLeaf(), []string{"8", "--status", "clos"}, []writeTargetRef{{targetMessage, "8"}}, false},
		{messageConfirmLeaf(), []string{"7", "--outcome", "conclu"}, []writeTargetRef{{targetChannel, "7"}}, false},
		{proposalDropDecl(), []string{"3", "4"}, []writeTargetRef{{targetProposal, "3"}, {targetProposal, "4"}}, false},
		{checkpointCloseLeaf(), []string{"--checkpoint", "current"}, nil, false}, // its cursor is the key's own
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
	for _, leaf := range slices.DeleteFunc(reachWriteLeaves(), reachCutsMemory) { // the memory verbs find their own target
		if !covered[leaf] {
			t.Errorf("the gate of %q has no case here", leaf)
		}
	}
}

func TestTrustNeedsAnApprovalFromAKeyWithAReachOnly(t *testing.T) {
	if trustNeedsApproval(nil) || !trustNeedsApproval(&core.Reach{}) {
		t.Error("a trust level needs the owner's approval from a key with a reach, and only from one")
	}
}
