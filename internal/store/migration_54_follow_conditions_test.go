// The axis mapping of migration 54, pure: no database.
package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestMigratedFollowRows(t *testing.T) {
	id := int64(3)
	cases := []struct {
		rule  core.FollowRule
		facts []core.FollowFact
	}{
		{core.FollowRule{Axis: "sender", PersonID: &id}, []core.FollowFact{core.FactPerson}},
		{core.FollowRule{Axis: "source_type", Target: "chat_1a1"}, []core.FollowFact{core.FactChannelType}},
		{core.FollowRule{Axis: "source_type", Target: "mailbox"}, []core.FollowFact{core.FactChannelKind}},
		{core.FollowRule{Axis: "source_type", Target: "other"}, []core.FollowFact{core.FactSourceClass}},
		{core.FollowRule{Axis: "event_change", Target: "any"}, []core.FollowFact{core.FactEventChange, core.FactEventChange}},
		{core.FollowRule{Axis: "keyword", Target: "fixture"}, []core.FollowFact{"keyword"}},
		{core.FollowRule{Axis: "sender"}, nil},
	}
	for _, tc := range cases {
		rows := migratedFollowRows(tc.rule)
		if len(rows) != len(tc.facts) {
			t.Fatalf("%+v: rows %+v", tc.rule, rows)
		}
		for i, row := range rows {
			if row.Fact != tc.facts[i] || row.Clause != 0 {
				t.Errorf("%+v: row %+v, want %s", tc.rule, row, tc.facts[i])
			}
		}
	}
}
