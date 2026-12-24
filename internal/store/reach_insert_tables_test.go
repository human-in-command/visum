package store

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// helperInsertRe is a row added to a table named in the call, by one of the helpers of the depot.
var helperInsertRe = regexp.MustCompile(`(?:\binsertOnConn|\binsertTracedOnConn|\bversionOnConn|\.Version|\.Insert)` +
	`\(\s*ctx,\s*(?:c,\s*)?"([a-z_]+)"`)

// A table a reach shadows is a view under a reach: a row added to it must either name the parents it is checked
// against (reachInsertParents), or be written by no command open to a key with a reach, and be listed here (#956).
func TestInsertsIntoShadowedTablesAreDeclared(t *testing.T) {
	neverUnderReach := []string{
		"agenda_lien",      // `agenda block link`
		"personne",         // a person is created by the collection and the holder's commands
		"reunion_decision", // `agenda decision`
		"rule",             // `rule add`
		"style_titulaire",  // `style add` and `style validate`
	}
	shadowed := map[string]bool{}
	for _, v := range installedReachViews(true) {
		shadowed[v.table] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range helperInsertRe.FindAllStringSubmatch(string(source), -1) {
			table := m[1]
			if !shadowed[table] {
				continue
			}
			seen++
			if _, ok := reachInsertParents[table]; !ok && !slices.Contains(neverUnderReach, table) {
				t.Errorf("%s adds a row to %q, which a client key's reach shadows: name its parents in "+
					"reachInsertParents, or list it here if no command open to such a key writes it", file, table)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no insert found: the pattern no longer reads the sources")
	}
}
