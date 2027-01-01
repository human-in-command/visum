package wire

import "github.com/human-in-command/visum/internal/core"

func NotAfter(messages []core.SourceMessage, until string) []core.SourceMessage {
	end, err := core.ParseUTC(until)
	if err != nil {
		return messages
	}
	kept := make([]core.SourceMessage, 0, len(messages))
	for _, message := range messages {
		if at, err := core.ParseUTC(message.ReceivedAt); err != nil || !at.After(end) {
			kept = append(kept, message)
		}
	}
	return kept
}
