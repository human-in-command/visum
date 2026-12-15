// Pure unit tests of link systems (ported from tests/test_liens.py): the rename deduction,
// the migration plan keeper choice and idempotence, and the object scope parsing.
package core

import (
	"reflect"
	"testing"
)

var linkKnown = append([]string{"m365", "gmail", "imap", "demo"}, FixedLinkSystems...)

func linkRow(id int64, system, kind, value, label string) LinkRow {
	return LinkRow{ID: id, ObjectTable: "dossier", ObjectID: 9, System: system, Type: kind, Value: value, Label: label}
}

func TestLinkRenamesDeducedFromTypes(t *testing.T) {
	rows := []LinkRow{
		linkRow(1, "old-bus", "compte_rendu", "1/2", ""),
		linkRow(2, "old-bus", "fil", "42", ""),
		linkRow(3, "old-bus", "msg", "99", ""),
		linkRow(4, "old-bus", "question", "7", ""),
		linkRow(5, "old-issues", "ticket", "PROJ-1", ""),
		linkRow(6, "old-issues", "document", "DOC-1", ""),
	}
	want := map[string]string{"old-bus": "bridge", "old-issues": "tracker"}
	if got := LinkRenames(rows, linkKnown); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestLinkRenamesKnownAndTiedUntouched(t *testing.T) {
	rows := []LinkRow{
		linkRow(1, "bridge", "fil", "12", ""),
		linkRow(2, "tracker", "ticket", "T-1", ""),
		linkRow(3, "m365", "message_id", "abc", ""),
		linkRow(4, "custom-conn", "message_id", "xyz", ""),
		linkRow(5, "ambiguous", "fil", "1", ""),
		linkRow(6, "ambiguous", "ticket", "T-1", ""),
	}
	if got := LinkRenames(rows, linkKnown); len(got) != 0 {
		t.Fatalf("nothing renames: %v", got)
	}
	if renames, dupes := LinkMigrationPlan(rows, linkKnown); len(renames) != 0 || len(dupes) != 0 {
		t.Fatalf("an empty plan: %v %v", renames, dupes)
	}
}

func TestLinkMigrationPlanKeepers(t *testing.T) {
	rows := []LinkRow{
		linkRow(10, "old-issues", "ticket", "PROJ-1", "old"),
		linkRow(20, "tracker", "ticket", "PROJ-1", "new"), // keeper: already on the target system
		linkRow(30, "old-issues", "ticket", "PROJ-2", ""),
		linkRow(31, "old-issues", "ticket", "PROJ-2", "title"), // keeper among legacy rows: labeled
		linkRow(40, "old-bus", "fil", "100", ""),
		linkRow(41, "old-bus", "fil", "100", ""), // keeper: lowest id
		linkRow(50, "old-bus", "fil", "101", ""), // distinct value: untouched
	}
	renames, dupes := LinkMigrationPlan(rows, linkKnown)
	wantRenames := map[string]string{"old-bus": "bridge", "old-issues": "tracker"}
	if !reflect.DeepEqual(renames, wantRenames) {
		t.Fatalf("renames %v", renames)
	}
	wantDupes := []int64{10, 30, 41}
	if !reflect.DeepEqual(dupes, wantDupes) {
		t.Fatalf("dupes got %v want %v", dupes, wantDupes)
	}
	// idempotent: applying the plan leaves nothing to do
	keeper := map[int64]bool{20: true, 31: true, 40: true, 50: true}
	applied := []LinkRow{}
	for _, row := range rows {
		if keeper[row.ID] {
			if target, ok := renames[row.System]; ok {
				row.System = target
			}
			applied = append(applied, row)
		}
	}
	if renames2, dupes2 := LinkMigrationPlan(applied, linkKnown); len(renames2) != 0 || len(dupes2) != 0 {
		t.Fatalf("second pass: %v %v", renames2, dupes2)
	}
}

func TestLinkTypeDefaultAndKnownSystems(t *testing.T) {
	if got := LinkTypeDefault("tracker", "", nil); got != "ticket" {
		t.Fatalf("fixed default: %q", got)
	}
	if got := LinkTypeDefault("tracker", "custom", nil); got != "custom" {
		t.Fatalf("an explicit type wins: %q", got)
	}
	if got := LinkTypeDefault("demo", "", []string{"demo"}); got != "message" {
		t.Fatalf("a connector default: %q", got)
	}
	if got := LinkTypeDefault("other", "", []string{"demo"}); got != "ref" {
		t.Fatalf("anything else: %q", got)
	}
	known := KnownLinkSystems([]string{"demo"})
	if known[0] != "demo" || known[len(known)-1] != "fichier" {
		t.Fatalf("connectors then fixed: %v", known)
	}
	if !IsKnownLinkSystem("web", known) || IsKnownLinkSystem("nope", known) {
		t.Fatal("membership")
	}
}

func TestParseScopeRef(t *testing.T) {
	cases := map[string]struct {
		table string
		id    int64
	}{
		"person:3":      {"personne", 3},
		"personne:3":    {"personne", 3},
		"case #12":      {"dossier", 12},
		"topic/4":       {"sujet", 4},
		"channel:9":     {"canal", 9},
		"attachment:2":  {"piece", 2},
		"message:8":     {"message", 8},
		"  person : 5 ": {"personne", 5},
	}
	for input, want := range cases {
		table, id, err := ParseScopeRef(input)
		if err != nil || table != want.table || id != want.id {
			t.Errorf("ParseScopeRef(%q) = %q, %d, %v; want %q, %d", input, table, id, err, want.table, want.id)
		}
	}
	for _, bad := range []string{"", "person", "person:", "person:x", "unknown:1", "person:1:2", ":3"} {
		if _, _, err := ParseScopeRef(bad); err == nil {
			t.Errorf("ParseScopeRef(%q) must refuse", bad)
		}
	}
	// the separators of the stored form parse too, and the public rendering round-trips
	if got := ScopeRef("personne", 3); got != "person:3" {
		t.Fatalf("public scope: %q", got)
	}
	if got := ScopeRef("unknown_table", 2); got != "unknown_table:2" {
		t.Fatalf("an unknown table keeps its spelling: %q", got)
	}
}
