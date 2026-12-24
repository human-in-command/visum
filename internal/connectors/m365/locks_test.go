// Who holds each level, from the rights Microsoft returned. Pure.

package m365

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestLocks(t *testing.T) {
	parts := core.AccountParts{Mail: core.LevelDraft, Calendar: core.LevelRead, Chat: core.LevelSend}
	asked := scopesWithin(signInScopes, parts)
	for _, one := range []struct {
		name    string
		granted string
		mail    string
		cal     string
		wider   string
	}{
		{"as asked", asked, LockProvider, LockProvider, ""},
		{"a send left granted", asked + " Mail.Send", LockVisum, LockProvider, "Mail.Send"},
		{"a calendar write left granted", asked + " Calendars.ReadWrite", LockProvider, LockVisum, "Calendars.ReadWrite"},
		{"a right nothing reads", asked + " Contacts.Read", LockProvider, LockProvider, "Contacts.Read"},
		{"an unknown right", asked + " Mail.Send.Shared", LockVisum, LockVisum, "Mail.Send.Shared"},
		{"nothing told", "", LockVisum, LockVisum, ""},
	} {
		locks, wider := Locks(parts, strings.Fields(one.granted))
		want := map[core.Part]string{core.PartMail: one.mail, core.PartCalendar: one.cal}
		if !maps.Equal(locks, want) || !slices.Equal(wider, strings.Fields(one.wider)) {
			t.Errorf("%s: %v %v", one.name, locks, wider)
		}
	}
}

func TestNoLevelHasNoLockAndNothingWider(t *testing.T) {
	locks, wider := Locks(core.AccountParts{}, strings.Fields(signInScopes))
	if len(locks) != 0 || len(wider) != 0 {
		t.Fatal(locks, wider)
	}
}
