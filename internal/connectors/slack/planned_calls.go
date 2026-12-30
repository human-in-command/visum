// Planned API calls preview for Slack pre-flight.
package slack

import "github.com/human-in-command/visum/internal/core"

func (c *Connector) PlannedCalls(target core.ChatTarget) (core.Value, bool) {
	channelID, threadTS, ok := targetChannel(target)
	if !ok {
		return core.Value{}, false
	}
	fields := []core.Field{
		{Key: "methode", Value: core.StringValue("POST")}, //nolint:misspell // internal key shared with Python
		{Key: "chemin", Value: core.StringValue("/api/" + chatPostMessageMethod)},
		{Key: "role", Value: core.StringValue(c.tr.T("msg.slack.call_send", core.StringParam("target", channelID)))},
		{Key: "chat_id", Value: core.StringValue(channelID)},
	}
	if threadTS != "" {
		fields = append(fields, core.Field{Key: "thread_ts", Value: core.StringValue(threadTS)})
	}
	return core.ListValue([]core.Value{core.ObjectValue(core.NewOrderedObject(fields...))}), true
}

func targetChannel(target core.ChatTarget) (channelID, threadTS string, ok bool) {
	for _, candidate := range []string{target.Ref, target.User} {
		if id, thread, valid := parseSendTarget(candidate); valid {
			return id, thread, true
		}
	}
	return "", "", false
}
