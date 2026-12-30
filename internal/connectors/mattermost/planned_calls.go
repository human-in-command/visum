// Planned API calls preview for Mattermost pre-flight.
package mattermost

import "github.com/human-in-command/visum/internal/core"

func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	channelID, _, ok := targetChannel(target)
	if !ok {
		return core.Value{}, false
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(
		core.Field{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		core.Field{Key: "chemin", Value: core.StringValue(apiBasePath + postsPath)},
		core.Field{Key: "role", Value: core.StringValue(c.tr.T("msg.mattermost.call_send", core.StringParam("target", channelID)))},
		core.Field{Key: "chat_id", Value: core.StringValue(channelID)},
	))}), true
}

func targetChannel(target core.ChatTarget) (string, string, bool) {
	for _, candidate := range []string{target.Ref, target.User} {
		if channelID, rootID, ok := parseSendTarget(candidate); ok {
			return channelID, rootID, true
		}
	}
	return "", "", false
}
