// Pure test of the account options under a reach.
package core

import "testing"

func TestReachFilterMatches(t *testing.T) {
	accounts := []Compte{{Slug: "in", Space: "work", Provider: "demo"}, {Slug: "out", Space: "home", Provider: "demo"}}
	held := map[string]bool{"in": true}
	for _, c := range []struct {
		filter AccountFilter
		want   bool
	}{
		{AccountFilter{}, true},
		{AccountFilter{Space: "work"}, true},
		{AccountFilter{Account: "in"}, true},
		{AccountFilter{Space: "home"}, false},
		{AccountFilter{Space: "invented"}, false},
		{AccountFilter{Account: "out"}, false},
		{AccountFilter{Account: "invented"}, false},
		{AccountFilter{Space: "home", Account: "in"}, false},
	} {
		if got := ReachFilterMatches(accounts, nil, c.filter, held); got != c.want {
			t.Errorf("%+v: %v", c.filter, got)
		}
	}
}
