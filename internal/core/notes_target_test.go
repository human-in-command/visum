package core

import (
	"errors"
	"strings"
	"testing"
)

func TestPickNotesTargetFollowsTheChannelNotTheFirstAccount(t *testing.T) {
	tr := approvalTestTranslator(t)
	// Gmail comes first in the configuration and holds no notes chat: the only stored channel is Microsoft 365's.
	index, err := PickNotesTarget("48:notes", []NotesTargetCandidate{{System: "m365", Account: "work", Active: true, Declared: true}}, tr)
	if err != nil || index != 0 {
		t.Fatalf("the single stored channel is the target: %d %v", index, err)
	}
	if index, err := PickNotesTarget("48:notes", nil, tr); err != nil || index != -1 {
		t.Errorf("no stored channel answers -1 without error: %d %v", index, err)
	}
}

func TestPickNotesTargetUsesTheDeclaringAccount(t *testing.T) {
	tr := approvalTestTranslator(t)
	candidates := []NotesTargetCandidate{
		{System: "m365", Account: "first", Active: true, Declared: false},
		{System: "m365", Account: "second", Active: true, Declared: true},
	}
	index, err := PickNotesTarget("48:notes", candidates, tr)
	if err != nil || index != 1 {
		t.Errorf("the account declaring the reference decides: %d %v", index, err)
	}
}

func TestPickNotesTargetRefusesAnAmbiguityNamingBothAccounts(t *testing.T) {
	tr := approvalTestTranslator(t)
	neither := []NotesTargetCandidate{{System: "m365", Account: "first", Active: true},
		{System: "m365", Account: "second", Active: true}}
	_, err := PickNotesTarget("48:notes", neither, tr)
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Code != codeConfigInvalid {
		t.Fatalf("no declaring account is a configuration error: %v", err)
	}
	if !strings.Contains(appErr.Reason, "first") || !strings.Contains(appErr.Reason, "second") {
		t.Errorf("the error names both accounts: %q", appErr.Reason)
	}
	both := []NotesTargetCandidate{{System: "m365", Account: "first", Active: true, Declared: true},
		{System: "m365", Account: "second", Active: true, Declared: true}}
	if _, err := PickNotesTarget("48:notes", both, tr); err == nil {
		t.Error("two declaring accounts are ambiguous too")
	}
}

func TestPickNotesTargetPrefersConfiguredActiveAccounts(t *testing.T) {
	tr := approvalTestTranslator(t)
	// A line of no account, or of a removed or deactivated account, never blocks the line of the active one.
	mixed := []NotesTargetCandidate{
		{System: "m365", Account: "", Active: false},
		{System: "m365", Account: "old", Active: false, Declared: true},
		{System: "m365", Account: "work", Active: true},
	}
	if index, err := PickNotesTarget("48:notes", mixed, tr); err != nil || index != 2 {
		t.Errorf("the active account's channel wins: %d %v", index, err)
	}
}

func TestPickNotesTargetFallsBackWithoutAnActiveAccount(t *testing.T) {
	tr := approvalTestTranslator(t)
	onlyOrphans := []NotesTargetCandidate{{System: "m365", Account: ""}, {System: "m365", Account: "gone"}}
	if index, err := PickNotesTarget("48:notes", onlyOrphans, tr); err != nil || index != 0 {
		t.Errorf("without an active account the first channel is used, without error: %d %v", index, err)
	}
	two := []NotesTargetCandidate{{System: "m365", Active: true}, {System: "m365", Active: true}}
	if _, err := PickNotesTarget("48:notes", two, tr); err == nil {
		t.Error("two undecided active accounts stay an error")
	}
}

func TestNotesLineBodyKeepsTheMicrosoft365Rendering(t *testing.T) {
	const text = "[wakeup] 12"
	body, html := NotesLineBody(false, text)
	if !html || body != MessageHTML(text, MarkMarquee, "") {
		t.Errorf("an HTML connector keeps the chat HTML byte for byte: %v %q", html, body)
	}
	plain, isHTML := NotesLineBody(true, text)
	if isHTML || plain != ApplyMark(text, MarkMarquee, nil) || !strings.Contains(plain, text) {
		t.Errorf("a plain-text connector gets the marked text, no HTML: %v %q", isHTML, plain)
	}
}
