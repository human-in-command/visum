// Pure tests of the `proposal drop` CLI declaration, argument parsing, ID deduplication, and
// translated JSON output shape. No database, no network, no server.

//nolint:misspell // the internal command, dest, and JSON field names shared with Python are French
package main

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestProposalDropDeclParsesValidArguments(t *testing.T) {
	decl := proposalDropDecl().decl
	parsed := parseCommandArgs([]string{"4", "1", "4", "--messages", "closed", "--reason", "obsolete"},
		globalOpts{actor: "assistant"}, decl)
	if parsed.errReason != "" || parsed.missingOpt != "" || len(parsed.unknown) > 0 {
		t.Fatalf("unexpected parse failure: err=%q missing=%q unknown=%v",
			parsed.errReason, parsed.missingOpt, parsed.unknown)
	}
	gotIDs := core.DedupeProposalIDs(parseProposalIDs(parsed.positionals))
	if !slices.Equal(gotIDs, []int64{4, 1}) {
		t.Fatalf("deduplicated IDs = %v, want [4 1]", gotIDs)
	}
	if got := parsed.choice("messages"); got != core.MessageStatusClosed {
		t.Fatalf("--messages internal choice = %q, want %q", got, core.MessageStatusClosed)
	}
	if got := parsed.text("raison"); got != "obsolete" {
		t.Fatalf("--reason = %q, want %q", got, "obsolete")
	}
}

func TestProposalDropDeclDefaultsAndRejections(t *testing.T) {
	decl := proposalDropDecl().decl

	defaults := parseCommandArgs([]string{"12"}, globalOpts{actor: "assistant"}, decl)
	if defaults.errReason != "" {
		t.Fatalf("unexpected parse failure: %q", defaults.errReason)
	}
	if got := core.ResolveDropMessageStatus(defaults.choice("messages")); got != core.MessageStatusToReply {
		t.Fatalf("default message status = %q, want %q", got, core.MessageStatusToReply)
	}

	missingID := parseCommandArgs([]string{}, globalOpts{actor: "assistant"}, decl)
	if missingID.errReason != "the following arguments are required: id" {
		t.Fatalf("missing id reason = %q", missingID.errReason)
	}

	badID := parseCommandArgs([]string{"1", "abc"}, globalOpts{actor: "assistant"}, decl)
	if badID.errReason != "argument id: invalid int value: 'abc'" {
		t.Fatalf("bad id reason = %q", badID.errReason)
	}

	badMessages := parseCommandArgs([]string{"1", "--messages", "bogus"}, globalOpts{actor: "assistant"}, decl)
	if badMessages.errReason != "argument --messages: invalid value 'bogus' (choose from: closed, to_reply)" {
		t.Fatalf("bad --messages reason = %q", badMessages.errReason)
	}
}

func TestProposalDropResultValueTranslation(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}

	singleBare, err := core.EncodeJSON(core.Translate(proposalDropResultValue([]store.ProposalDropItem{
		{ID: 1, State: core.ProposalStateDropped, MessageStatus: core.MessageStatusToReply},
	}), tr), false)
	if err != nil {
		t.Fatalf("encode singleBare: %v", err)
	}
	if singleBare != `{"id":1,"state":"abandoned"}` {
		t.Fatalf("singleBare = %s", singleBare)
	}

	singleSettled, err := core.EncodeJSON(core.Translate(proposalDropResultValue([]store.ProposalDropItem{
		{ID: 4, State: core.ProposalStateDropped, MessageStatus: core.MessageStatusClosed, SettledIDs: []int64{1, 2}},
	}), tr), false)
	if err != nil {
		t.Fatalf("encode singleSettled: %v", err)
	}
	if singleSettled != `{"id":4,"state":"abandoned","message_status":"closed","ids":[1,2]}` {
		t.Fatalf("singleSettled = %s", singleSettled)
	}

	multiple, err := core.EncodeJSON(core.Translate(proposalDropResultValue([]store.ProposalDropItem{
		{ID: 4, State: core.ProposalStateDropped, MessageStatus: core.MessageStatusToReply, SettledIDs: []int64{1}},
		{ID: 1, State: core.ProposalStateDropped, MessageStatus: core.MessageStatusToReply},
	}), tr), false)
	if err != nil {
		t.Fatalf("encode multiple: %v", err)
	}
	wantMultiple := `{"proposals":[{"id":4,"state":"abandoned","message_status":"to_reply","ids":[1]},{"id":1,"state":"abandoned"}]}`
	if multiple != wantMultiple {
		t.Fatalf("multiple = %s, want %s", multiple, wantMultiple)
	}
}
