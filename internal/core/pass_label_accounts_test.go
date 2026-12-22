package core

import (
	"slices"
	"testing"
)

func TestAPassLabelRowFoldsOnlyIntoTheOneAccountOfItsConnectorAndSpace(t *testing.T) {
	stale := AccountRow{ID: 9, SpaceID: 1, Provider: "m365:teams", Active: true}
	real := AccountRow{ID: 2, SpaceID: 1, Provider: "m365", Active: true}
	for name, c := range map[string]struct {
		others []AccountRow
		into   int64
	}{
		"one match":            {[]AccountRow{real}, 2},
		"no account":           {nil, 0},
		"another space":        {[]AccountRow{{ID: 2, SpaceID: 3, Provider: "m365", Active: true}}, 0},
		"another connector":    {[]AccountRow{{ID: 2, SpaceID: 1, Provider: "gmail", Active: true}}, 0},
		"inactive account":     {[]AccountRow{{ID: 2, SpaceID: 1, Provider: "m365"}}, 0},
		"two accounts":         {[]AccountRow{real, {ID: 3, SpaceID: 1, Provider: "m365", Active: true}}, 0},
		"beside another space": {[]AccountRow{real, {ID: 3, SpaceID: 3, Provider: "m365", Active: true}}, 2},
	} {
		got := PassLabelAccountFolds(append([]AccountRow{stale}, c.others...))
		if !slices.Equal(got, []AccountFold{{From: 9, Into: c.into}}) {
			t.Errorf("%s: got %+v, want into %d", name, got, c.into)
		}
	}
	if got := PassLabelAccountFolds([]AccountRow{real, {ID: 9, SpaceID: 1, Provider: "m365:teams"}}); len(got) != 0 {
		t.Errorf("a row already deactivated is folded again: %+v", got)
	}
}
