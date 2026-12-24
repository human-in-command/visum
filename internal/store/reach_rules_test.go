// Pure tests of the cut of the rules and notes under a reach (#910): what a rule's target rows show, and the objects
// a note may be about. No database is opened.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestReachNoteConditionCoversEveryScope(t *testing.T) {
	condition := reachNoteCondition()
	for _, table := range core.ScopeTables {
		if !strings.Contains(condition, "t.objet_table='"+table+"' AND ") {
			t.Errorf("a note about a %s is never shown", table)
		}
	}
}

func TestReachShownTargets(t *testing.T) {
	seen := core.RuleTargetSet{Discussion: []int64{1}, Account: []int64{5}}
	row := func(id int64, column string, value any) map[string]any {
		return map[string]any{"id": id, "rule_id": int64(1), column: value}
	}
	for name, c := range map[string]struct {
		rows []map[string]any
		want []int64
		ok   bool
	}{
		"general":          {nil, []int64{}, true},
		"one of two":       {[]map[string]any{row(10, "canal_id", int64(1)), row(11, "canal_id", int64(2))}, []int64{10}, true},
		"with a type":      {[]map[string]any{row(10, "canal_type", "mail"), row(11, "compte_id", int64(5))}, []int64{10, 11}, true},
		"one kind outside": {[]map[string]any{row(10, "canal_id", int64(1)), row(11, "compte_id", int64(9))}, nil, false},
		"all outside":      {[]map[string]any{row(10, "canal_id", int64(2))}, nil, false},
		"a kind not known": {[]map[string]any{row(10, "later_id", int64(1))}, nil, false},
	} {
		got, ok := reachShownTargets(c.rows, seen)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
}
