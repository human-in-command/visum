//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

func TestChangeFromPattern(t *testing.T) {
	for _, c := range []struct {
		pattern any
		want    string
	}{
		{"Agenda annulé", "cancelled"},
		{"annulation", "cancelled"},
		{"agenda_annule", "cancelled"},
		{"MODIFIÉ", "modified"},
		{"modification", "modified"},
		{"agenda_modifie", "modified"},
		{"annulé ou modifié", "any"},
		{"tout changement", "any"},
		{"", "any"},
		{nil, "any"},
		{"ańnulation", "cancelled"}, // a combining mark inside the term folds to nothing
		{"modiﬁcation", "modified"},  // the ligature fi folds to two letters
		{"ＡＮＮＵＬ", "cancelled"},       // fullwidth letters fold to ASCII
		{"ANNULÉ", "cancelled"},
		{"an-nul", "any"},
	} {
		if got := changeFromPattern(c.pattern); got != c.want {
			t.Errorf("changeFromPattern(%q): got %q, want %q", c.pattern, got, c.want)
		}
	}
}

func TestTermFoldsAreSortedAndDisjoint(t *testing.T) {
	for i, f := range termFolds {
		if f.lo > f.hi || f.lo < 0x80 {
			t.Errorf("run %d: %x..%x", i, f.lo, f.hi)
		}
		if i > 0 && termFolds[i-1].hi >= f.lo {
			t.Errorf("runs %d and %d overlap", i-1, i)
		}
	}
}

func TestPythonStripLower(t *testing.T) {
	for in, want := range map[string]string{
		" Erin@Example.com ":    "erin@example.com",
		"\x1cBOB@example.com\t": "bob@example.com",
		"İnfo@example.com":      "i̇nfo@example.com",
		"":                      "",
	} {
		if got := pythonStripLower(in); got != want {
			t.Errorf("pythonStripLower(%q): got %q, want %q", in, got, want)
		}
	}
}

func TestSupersededCursors(t *testing.T) {
	rows := []cursorRow{
		{1, "m365", "delta", int64(0)},
		{2, "m365", "delta", int64(1)},
		{3, "gmail", "sync", int64(0)},
		{4, "gmail", "sync", int64(3)}, // an inactive account supersedes nothing
		{5, "imap", "uid", int64(0)},
		{6, "m365", "other", int64(0)},
	}
	got := supersededCursors(rows, map[int64]bool{1: true, 2: true})
	if fmt.Sprint(got) != "[1]" {
		t.Errorf("superseded cursors: got %v, want [1]", got)
	}
}

func TestFollowRuleFromUrgency(t *testing.T) {
	f, err := followRuleFromUrgency(urgencyRow{id: 7, createdAt: "2025-01-01T00:00:00Z", kind: "personne",
		personID: int64(2), pattern: "x", effect: "ignorer", validFrom: ""})
	if err != nil {
		t.Fatal(err)
	}
	if f.axis != "sender" || f.personID != int64(2) || f.target != nil || f.level != "mute" ||
		f.validFrom != "2025-01-01T00:00:00Z" || f.urgencyID != 7 {
		t.Errorf("sender rule: got %+v", f)
	}
	f, err = followRuleFromUrgency(urgencyRow{id: 8, kind: "mot", personID: int64(2), pattern: "budget",
		effect: nil, validFrom: "2025-02-01T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	if f.axis != "keyword" || f.target != "budget" || f.personID != nil || f.level != "urgent" {
		t.Errorf("keyword rule: got %+v", f)
	}
	if _, err := followRuleFromUrgency(urgencyRow{id: 9, kind: "autre"}); err == nil {
		t.Error("an urgency rule of an unknown type was accepted")
	}
}

func TestLinkMigrationPlan(t *testing.T) {
	label := func(s string) *string { return &s }
	rows := []linkRow{
		{id: 1, objectTable: "personne", objectID: int64(2), system: "relay", kind: "fil", value: "42"},
		{id: 2, objectTable: "personne", objectID: int64(2), system: "bridge", kind: "fil", value: "42",
			label: label("thread 42")},
		{id: 3, objectTable: "personne", objectID: int64(3), system: "relay", kind: "msg", value: "43"},
		{id: 4, objectTable: "sujet", objectID: int64(1), system: "old-tracker", kind: "ticket", value: "B-1"},
		{id: 5, objectTable: "sujet", objectID: int64(1), system: "mixed", kind: "fil", value: "7"},
		{id: 6, objectTable: "sujet", objectID: int64(1), system: "mixed", kind: "ticket", value: "B-2"},
		{id: 8, objectTable: "sujet", objectID: int64(1), system: "old-tracker", kind: "ticket", value: "B-1",
			label: label(" ")},
		{id: 9, objectTable: "sujet", objectID: int64(1), system: "old-tracker", kind: "ticket", value: "B-1",
			label: label("Issue")},
		{id: 10, objectTable: "sujet", objectID: int64(1), system: "custom", kind: "fil", value: "8"},
	}
	known := map[string]bool{"bridge": true, "tracker": true, "custom": true}
	renames, duplicates := linkMigrationPlan(rows, known)
	if fmt.Sprint(renames) != "map[old-tracker:tracker relay:bridge]" {
		t.Errorf("renames: got %v", renames)
	}
	if fmt.Sprint(duplicates) != "[1 4 8]" {
		t.Errorf("duplicates: got %v, want [1 4 8]", duplicates)
	}
	if r, d := linkMigrationPlan(rows[4:6], known); len(r) != 0 || len(d) != 0 {
		t.Errorf("a tie renames nothing: got %v %v", r, d)
	}
}

func TestProjectColumnToRename(t *testing.T) {
	if got := projectColumnToRename([]string{"id", "projet_tracker", "projet_x"}); got != "" {
		t.Errorf("already named: got %q", got)
	}
	if got := projectColumnToRename([]string{"id", "projet_ancien", "projet_x"}); got != "projet_ancien" {
		t.Errorf("older name: got %q", got)
	}
	if got := projectColumnToRename([]string{"id"}); got != "" {
		t.Errorf("no project column: got %q", got)
	}
}

func TestAccountsOfIdentities(t *testing.T) {
	identities := []identityRow{
		{id: 1, personID: int64(2), kind: "mail", value: "Erin@Example.com"},
		{id: 2, personID: int64(3), kind: "mail", value: "bob@example.com"},
		{id: 3, personID: int64(4), kind: "compte_id", value: "acc-carol"},
		{id: 4, personID: int64(2), kind: "compte_id", value: "acc-erin"},
		{id: 5, personID: int64(5), kind: "phone", value: "000"},
	}
	sightings := []sighting{
		{mailKey(" erin@example.com "), "m365", int64(1)},
		{mailKey("bob@example.com"), "gmail", int64(2)},
		{mailKey("bob@example.com"), "m365", int64(1)},
		{chatPersonKey(int64(4)), "m365", int64(1)},
		{chatPersonKey(int64(2)), "m365", nil},
	}
	got := accountsOfIdentities(identities, sightings)
	ids := make([]int64, 0, len(got))
	for id := range got {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if fmt.Sprint(ids) != "[1 3]" {
		t.Errorf("identities given an account: got %v, want [1 3]", ids)
	}
	if got[1] != (identityOrigin{system: "m365", account: int64(1)}) {
		t.Errorf("origin of identity 1: got %+v", got[1])
	}
}

func TestReplacedLessons(t *testing.T) {
	got := replacedLessons([]historyAfter{
		{int64(2), "lecon:3"},
		{int64(4), "lecon:5"},
		{int64(4), "lecon:6"},
		{int64(7), "lecon:"},
		{int64(8), "lecon:x1"},
		{int64(9), nil},
		{int64(10), "autre:3"},
	})
	if fmt.Sprint(got) != "map[2:3 4:6]" {
		t.Errorf("replaced lessons: got %v", got)
	}
}

func TestCarryOverRules(t *testing.T) {
	decisions := []decisionRow{
		{id: 1, createdAt: "2025-01-05", text: "new", category: "conduite", scopeTable: "canal", scopeID: int64(1),
			replacesID: int64(2)},
		{id: 2, createdAt: "2025-01-02", text: "old", category: "conduite", scopeTable: "canal", scopeID: int64(1),
			validTo: "2025-01-05"},
		{id: 3, createdAt: "2025-01-05", text: "gone", category: "relation", scopeTable: "personne",
			scopeID: int64(77)},
	}
	lessons := []lessonRow{
		{id: 1, createdAt: "2025-01-05", text: "short", category: "ton", logID: int64(1), status: "active"},
		{id: 2, createdAt: "2025-01-03", text: "formal", category: "ton", approvalID: int64(1), status: "obsolete",
			obsoleteAt: "2025-02-01"},
		{id: 3, createdAt: "2025-02-01", text: "neutral", category: "ton", status: "active"},
	}
	logs := map[string][]axisTargets{valueKey(int64(1)): {{axis: "sujet", ids: []any{int64(1)}},
		{axis: "personne", ids: []any{int64(2), int64(3), int64(2)}}}}
	existing := map[string]map[string]bool{
		"discussion": {valueKey(int64(1)): true},
		"personne":   {valueKey(int64(2)): true, valueKey(int64(3)): true},
		"sujet":      {valueKey(int64(1)): true},
	}
	rules := carryOverRules(decisions, lessons, map[int64]int64{2: 3}, logs, existing)
	var got []string
	for _, r := range rules {
		replaced := "-"
		if r.replacedBy != nil {
			replaced = fmt.Sprint(*r.replacedBy)
		}
		var targets []string
		for _, tg := range r.targets {
			targets = append(targets, fmt.Sprintf("%s:%v", tg.axis, tg.id))
		}
		got = append(got, fmt.Sprintf("%d %s#%d %s sort=%d by=%s [%s]", r.number, r.originTable, r.originID,
			r.source, r.toSort, replaced, strings.Join(targets, " ")))
	}
	want := []string{
		"1 decision#2 dit_titulaire sort=0 by=3 [discussion:1]",
		"2 lecon#2 dit_titulaire sort=0 by=6 []",
		"3 decision#1 dit_titulaire sort=1 by=- [discussion:1]",
		"4 decision#3 dit_titulaire sort=1 by=- []",
		"5 lecon#1 deduit sort=1 by=- [sujet:1 personne:2 personne:3]",
		"6 lecon#3 deduit sort=1 by=- []",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("carried rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
