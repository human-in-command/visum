// The rights asked of Microsoft for the parts and levels an account chose (visum#908): which right belongs to which
// part, and from which level on it is needed. Pure: a list of rights and levels in, a list out.

package m365

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// need is the level of a part from which a right is asked.
type need struct {
	part  core.Part
	level core.PartLevel
}

// identityRights are asked whatever the parts: who the owner is, and staying connected.
var identityRights = []string{"openid", "profile", "offline_access", "email", "User.Read"}

// partRights are the rights of each part. A right in neither list is read by no code of this connector: it is asked
// only of a connection that chose no level at all, so that such a connection keeps the list it always had.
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
	"User.ReadBasic.All":      {core.PartChat, core.LevelRead}, // the people a new chat is opened with
	"Files.Read.All":          {core.PartChat, core.LevelRead}, // the files shared in a message
	"Sites.Read.All":          {core.PartChat, core.LevelRead},
	"Chat.ReadWrite":          {core.PartChat, core.LevelSend},
}

// scopesWithin keeps, in their order, the rights of list that the chosen levels allow. Without any level the list is
// given back as it is. With one, a right Visum does not know is left out: it could be wider than what was chosen.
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

// scopeWithin says whether one right is within the chosen levels. The service may name a right by its full address
// (`https://graph.microsoft.com/Mail.Send`) and in another case.
func scopeWithin(scope string, parts core.AccountParts) bool {
	name := scope[strings.LastIndex(scope, "/")+1:]
	if slices.ContainsFunc(identityRights, func(right string) bool { return strings.EqualFold(right, name) }) {
		return true
	}
	for right, wanted := range partRights {
		if strings.EqualFold(right, name) {
			// `off` is the narrowest level: it never reaches the level a right is needed from.
			return parts.Allows(wanted.part, wanted.level)
		}
	}
	return false
}
