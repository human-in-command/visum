// Pure declaration tests of the owner-decided sender classification (#671): `person nature`
// cannot stand without the owner's approval reference, and `person inventory` exposes the nature
// filter that lets an agent list the candidates to review. No database, no server.

//nolint:misspell // the internal dest names shared with Python are French, byte for byte
package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// findOption answers the declared option behind a flag, if any.
func findOption(options []optDecl, flag string) (optDecl, bool) {
	for _, opt := range options {
		if opt.flag == flag {
			return opt, true
		}
	}
	return optDecl{}, false
}

// TestPersonNatureDeclRequiresTheOwnerApproval proves the locked contract: reclassifying a sender
// is the owner's decision, so `person nature` declares a required `--approval` (the parser refuses
// the command without it) next to its required `--nature`.
func TestPersonNatureDeclRequiresTheOwnerApproval(t *testing.T) {
	decl := personNatureDecl()
	nature, ok := findOption(decl.options, "--nature")
	if !ok || !nature.required || nature.kind != optChoice {
		t.Fatalf("--nature must stay a required choice option, got %+v (found %v)", nature, ok)
	}
	approval, ok := findOption(decl.options, "--approval")
	if !ok {
		t.Fatal("person nature must declare --approval")
	}
	if !approval.required {
		t.Error("--approval must be required: the owner, never the agent, decides a nature")
	}
	if approval.dest != "parole" { //nolint:misspell // internal dest name, shared with Python
		t.Errorf("--approval dest %q, want the approval dest", approval.dest)
	}
}

// TestPersonInventoryDeclFiltersByNature proves `person inventory` declares the `--nature` filter
// over the stored person natures, so an agent can list the human contacts to review.
func TestPersonInventoryDeclFiltersByNature(t *testing.T) {
	nature, ok := findOption(personInventoryDecl().options, "--nature")
	if !ok {
		t.Fatal("person inventory must declare --nature")
	}
	if nature.kind != optChoice || nature.dest != "nature" {
		t.Errorf("--nature must be a choice option on the nature dest, got %+v", nature)
	}
	if len(nature.choices) != len(core.PersonNatures) {
		t.Errorf("--nature choices %v, want the stored person natures %v", nature.choices, core.PersonNatures)
	}
	for _, internal := range core.PersonNatures {
		if !findString(nature.choices, internal) {
			t.Errorf("--nature must accept the stored nature %q", internal)
		}
	}
}

// findString answers whether the slice holds the text.
func findString(haystack []string, needle string) bool {
	for _, straw := range haystack {
		if straw == needle {
			return true
		}
	}
	return false
}
