// Pure tests of the writes of a key with a reach (#794): every guard query reads the whole database, and a new row
// under a reach needs its parents inside the reach. No database is opened.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// guardTable finds the table after each FROM or JOIN of a query.
var guardTable = regexp.MustCompile(`\b(?:FROM|JOIN)\s+([\w.]+)`)

func TestReachGuardQueriesReadTheWholeDatabase(t *testing.T) {
	shadowed := ReachShadowedTables()
	if len(reachGuardQueries) == 0 {
		t.Fatal("no guard query listed")
	}
	for name, query := range reachGuardQueries {
		for _, m := range guardTable.FindAllStringSubmatch(query, -1) {
			if slices.Contains(shadowed, m[1]) {
				t.Errorf("the guard %q reads %s through the cut: name main.%s", name, m[1], m[1])
			}
		}
	}
	for _, name := range []string{"auto send cap", "answered message: send", "reserved proposal",
		"approval used: send", "uncertain mail", "uncertain reaction", "uncertain calendar write",
		"uncertain first message", "member guard", "answered after", "address holder", "auto send cap of a key", "kill switch",
		"kill switch of a key", "mode lines", "mandate used",
		"messages of a wake-up", "woken messages", "groups of a person"} {
		if m := guardTable.FindAllStringSubmatch(reachGuardQueries[name], -1); len(m) == 0 {
			t.Errorf("the guard %q reads no table", name)
		}
		if _, ok := reachGuardQueries[name]; !ok {
			t.Errorf("the guard %q is not listed", name)
		}
	}
}

func TestSealedAddressesReadTheWholeDatabase(t *testing.T) {
	for _, m := range guardTable.FindAllStringSubmatch(sealedAddressesSQL(2), -1) {
		if !strings.HasPrefix(m[1], "main.") {
			t.Errorf("the sealed recipients read %s through the cut: name main.%s", m[1], m[1])
		}
	}
}

func TestScopedKeyNeverInsertsUnderAParentOutOfReach(t *testing.T) {
	cases := []struct {
		name, table string
		values      []Field
		want        int // parents to check in the reach, -1 when the insert is refused at once
	}{
		{"send", "envoi", []Field{{"canal_id", int64(3)}, {"message_id", int64(4)}, {"evenement_id", nil}}, 2},
		{"send, null conversation", "envoi", []Field{{"canal_id", nil}, {"message_id", int64(4)}}, -1},
		{"send, no conversation", "envoi", []Field{{"message_id", int64(4)}}, -1},
		{"pre-flight", "preflight", []Field{{"canal_id", int64(3)}}, 1},
		{"pre-flight, null conversation", "preflight", []Field{{"canal_id", nil}}, -1},
		{"pre-flight, no conversation", "preflight", []Field{{"action", "message"}}, -1},
		{"proposal", "proposition", []Field{{"message_id", nil}, {"canal_id", int64(3)}}, 1},
		{"proposal, null conversation", "proposition", []Field{{"message_id", int64(4)}, {"canal_id", nil}}, -1},
		{"proposal, no conversation", "proposition", []Field{{"texte", "x"}}, -1},
		{"new conversation", "canal", []Field{{"compte_id", int64(1)}}, 1},
		{"new conversation, no account", "canal", []Field{{"compte_id", nil}, {"espace_id", int64(10)}}, -1},
		{"a parent that is not an id", "preflight", []Field{{"canal_id", "3"}}, -1},
	}
	for _, c := range cases {
		parents, err := reachParentsOf(c.table, c.values)
		if (c.want < 0) != (err != nil) || (err == nil && len(parents) != c.want) {
			t.Errorf("%s: %v %v", c.name, parents, err)
		}
	}
}
