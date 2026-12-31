package core

import (
	"reflect"
	"strings"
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
	if !MayRewriteEntry(0, other) {
		t.Error("an entry without a creating key was refused")
	}
}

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
		{"ok for proposal number 7", prop},
		{"ok for proposal no 7", prop},
		{"ok for proposal no. 7", prop},
		{"Proposal No 7 is fine", prop},
		{"proposal: 7", prop},
		{"Proposition : 7", prop},
		{"d'accord pour la proposition numéro 7", prop},
		{"d'accord pour la Proposition NUMÉRO 7", prop},
		{"proposition numero 7", prop},
		{"proposal number #7", prop},
		{"ok PF 12", pf},
		{"ok pf\u00a012", pf},
		{"ok PF12", pf},
		{"ok pre-flight 12", pf},
		{"ok preflight #12", pf},
		{"ok pour le pré-vol n° 12", pf},
		{"ok PF #12", pf},
		{"ok PF: 12", pf},
		{"ok PF–12", pf},
		{"ok PF n° 12", pf},
		{"ok PF number 12", pf},
		{"ok PF **12**", pf},
		{"Proposal Number: 7", prop},
		{"proposal nr 7", prop},
		{"proposal-7", prop},
		{"proposal (7)", prop},
		{"proposal **7**", prop},
		{"proposal [#7]", prop},
		{"I read the proposal. 7 people agree", nil},
		{"ok for the proposal, 7 is the right day", nil},
		{"the preflight of 12", nil},
		{"no 7", nil},
		{"proposal not 7", nil},
		{"the PDF 12", nil},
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

func TestOutdatedDraftLine(t *testing.T) {
	tr := mustTranslator(t, "en")
	sender := KeyCaller{ID: 3, Role: RoleSender}
	for _, c := range []struct {
		name        string
		creator     int64
		by          KeyCaller
		command     bool
		creatorSaid bool
	}{
		{"no key", 0, KeyCaller{}, true, false},
		{"owner key", 7, KeyCaller{ID: 1, Role: RoleOwner}, true, false},
		{"its own draft", 3, sender, true, false},
		{"draft without a creator", 0, sender, false, false},
		{"another key's draft", 7, sender, false, true},
		{"reader", 0, KeyCaller{ID: 4, Role: RoleReader}, false, false},
	} {
		for _, group := range []bool{false, true} {
			got := OutdatedDraftLine(OutdatedDraft{ID: 1, Creator: c.creator, Group: group, By: "owner", At: "now"}, c.by, tr)
			if strings.Contains(got, "proposal drop 1") != c.command ||
				strings.Contains(got, "the key that created it") != c.creatorSaid {
				t.Errorf("%s, group %v: %q", c.name, group, got)
			}
		}
	}
}
