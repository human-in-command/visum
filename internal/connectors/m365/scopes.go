// Rights by part and level: see visum#908.

package m365

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type need struct {
	part  core.Part
	level core.PartLevel
}

var identityRights = []string{"openid", "profile", "offline_access", "email", "User.Read"}

// A right in neither list is read by no code: it is asked only without any level, which keeps the list it always had.
var partRights = map[string]need{
	"Mail.Read":      {core.PartMail, core.LevelRead},
	"Mail.ReadWrite": {core.PartMail, core.LevelDraft},
	"Mail.Send":      {core.PartMail, core.LevelSend},

	"Calendars.Read":      {core.PartCalendar, core.LevelRead},
	"Calendars.ReadWrite": {core.PartCalendar, core.LevelWrite},

	"Chat.Read":               {core.PartChat, core.LevelRead},
	"ChannelMessage.Read.All": {core.PartChat, core.LevelRead},
	"Channel.ReadBasic.All":   {core.PartChat, core.LevelRead},
	"Team.ReadBasic.All":      {core.PartChat, core.LevelRead},
	"Presence.Read":           {core.PartChat, core.LevelRead},
	"User.ReadBasic.All":      {core.PartChat, core.LevelRead},
	"Files.Read.All":          {core.PartChat, core.LevelRead},
	"Sites.Read.All":          {core.PartChat, core.LevelRead},
	"Chat.ReadWrite":          {core.PartChat, core.LevelSend},
}

// With a level, an unknown right is left out: it could be wider than what was chosen.
func scopesWithin(list string, parts core.AccountParts) string {
	if !parts.Chosen() {
		return list
	}
	kept := []string{}
	for _, scope := range strings.Fields(list) {
		if scopeWithin(scope, parts) {
			kept = append(kept, scope)
		}
	}
	return strings.Join(kept, " ")
}

// The service may name a right by its full address, and in another case.
func scopeWithin(scope string, parts core.AccountParts) bool {
	name := scope[strings.LastIndex(scope, "/")+1:]
	if slices.ContainsFunc(identityRights, func(right string) bool { return strings.EqualFold(right, name) }) {
		return true
	}
	for right, wanted := range partRights {
		if strings.EqualFold(right, name) {
			return parts.Allows(wanted.part, wanted.level)
		}
	}
	return false
}
