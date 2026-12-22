// The order of `follow list` (visum#808). Pure: no database.

package store

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestOrderFollowLines(t *testing.T) {
	closed := "2026-12-01T00:00:00Z"
	low, high := int64(1), int64(9)
	line := func(id int64, fact core.FollowFact, level string, priority *int64, validTo *string) FollowLine {
		rule := core.FollowConditionRule{ID: &id, Level: level, Priority: priority}
		if fact != "" {
			rule.When = core.FollowCondition{fact: {core.FollowText("x")}}
		}
		return FollowLine{ID: id, Level: level, ValidTo: validTo, Rule: rule}
	}
	lines := []FollowLine{
		line(1, core.FactChannelType, "watch", nil, nil),
		line(2, core.FactDomain, "watch", nil, &closed),
		line(3, "", "watch", nil, nil),
		line(4, core.FactDomain, "watch", nil, nil),
		line(5, core.FactChannelType, "watch", &low, nil),
		line(6, core.FactNature, "urgent", nil, nil),
		line(7, core.FactChannelType, "watch", &high, nil),
	}
	orderFollowLines(lines)
	got := []int64{}
	for _, l := range lines {
		got = append(got, l.ID)
	}
	if want := []int64{7, 5, 6, 4, 1, 3, 2}; !slices.Equal(got, want) {
		t.Errorf("order: got %v want %v", got, want)
	}
}
