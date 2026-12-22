// Pure test of the checkpoint schedules a key with a reach sees (#799).
package core

import (
	"strings"
	"testing"
)

func TestScopesInReach(t *testing.T) {
	scopes := []ScheduleScope{
		{Kind: ScheduleScopeDefault}, {Kind: ScheduleScopeSpace, Slug: "home"}, {Kind: ScheduleScopeSpace, Slug: "work"},
		{Kind: ScheduleScopeAccount, Slug: "home-mail"}, {Kind: ScheduleScopeAccount, Slug: "work-mail"},
	}
	var got []string
	for _, scope := range ScopesInReach(scopes, map[string]bool{"home": true}, map[string]bool{"home-mail": true}) {
		got = append(got, scope.Kind+":"+scope.Slug)
	}
	if joined := strings.Join(got, " "); joined != "default: space:home account:home-mail" {
		t.Errorf("schedules in reach: %s", joined)
	}
}
