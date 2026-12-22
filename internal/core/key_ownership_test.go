// Who may use a pre-flight or a proposal (#796), and which ones an approval names. No test opens a database.

package core

import (
	"reflect"
	"testing"
)

func TestMayUseRow(t *testing.T) {
	cases := []struct {
		name    string
		creator int64
		by      KeyCaller
		want    bool
	}{
		{"same key", 3, KeyCaller{ID: 3, Role: RoleSender}, true},
		{"other key", 3, KeyCaller{ID: 4, Role: RoleSender}, false},
		{"other key, drafter", 3, KeyCaller{ID: 4, Role: RoleDrafter}, false},
		{"other key, owner", 3, KeyCaller{ID: 4, Role: RoleOwner}, true},
		{"other key, admin", 3, KeyCaller{ID: 4, Role: RoleAdmin}, true},
		{"no creator, sender", 0, KeyCaller{ID: 4, Role: RoleSender}, false},
		{"no creator, owner", 0, KeyCaller{ID: 4, Role: RoleOwner}, true},
		{"no creator, no key", 0, KeyCaller{}, true},
		{"created by a key, call without one", 3, KeyCaller{}, true},
		{"a key without a role", 3, KeyCaller{ID: 4}, false},
	}
	for _, c := range cases {
		if got := MayUseRow(c.creator, c.by); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMayRewriteEntry(t *testing.T) {
	other := KeyCaller{ID: 4, Role: RoleDrafter}
	if MayRewriteEntry(3, other) {
		t.Error("another key's entry was rewritten")
	}
	if !MayRewriteEntry(4, other) || !MayRewriteEntry(3, KeyCaller{ID: 9, Role: RoleOwner}) {
		t.Error("the creator or an owner was refused")
	}
	// a note entry nobody's key wrote is no one's proposal: it is rewritten as before
	if !MayRewriteEntry(0, other) {
		t.Error("an entry without a creating key was refused")
	}
}

// One case per form Visum itself writes a pre-flight or a proposal in, in English and in French.
func TestDesignatedRows(t *testing.T) {
	pf := []Designation{{Table: "preflight", ID: 12}}
	prop := []Designation{{Table: "proposition", ID: 7}}
	cases := []struct {
		text string
		want []Designation
	}{
		{"ok for PF-12", pf},
		{"pre-flight PF-12 not found", pf},
		{"`visum send --preflight PF-12`", pf},
		{"proposal #7 not found", prop},
		{"Proposal #7 — reply to Alex", prop},
		{"Proposal #7: hello", prop},
		{"proposal 7", prop},
		{"`visum send --proposal 7`", prop},
		{"proposition #7 introuvable", prop},
		{"Proposition #7 — réponse à Alex", prop},
		{"Proposition #7 : bonjour", prop},
		{"la proposition 7", prop},
		{"Proposition n° 7 corrigée, et rien de noté", prop},
		{"Proposition n°\u00a07", prop},
		{"yes, send it", nil},
		{"#7 is fine", nil},
		{"the second one", nil},
		{"PF-12a", nil},
		{"I propose 7 changes", nil},
	}
	for _, c := range cases {
		if got := DesignatedRows(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.text, got, c.want)
		}
	}
}

func TestDesignatedRowsReadsEveryTextOnce(t *testing.T) {
	want := []Designation{{Table: "preflight", ID: 12}, {Table: "proposition", ID: 7}}
	if got := DesignatedRows("ok PF-12", "proposal #7 (PF-12)"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
