// chat_edits.go holds what edit detection of Microsoft 365 Teams messages shares between the chat and the team-channel
// sections: a message is edited when Graph reports a `lastModifiedDateTime` (the `ModifiedAt` field of a graphChatMessage)
// strictly after its `createdDateTime`, and that instant is what reaches `SourceMessage.EditedAt` and what the cursors
// and the "after" bounds of a read compare against, so a message created before a bound but edited after it still counts.
// It lives apart so that `team_collect.go` stays under its line ceiling while `chat_collect.go`, `chat_read.go` and
// `chat_backlog.go` use the same predicates.

package m365

// editedSince reports whether Graph includes an edit instant for this message: its lastModifiedDateTime is strictly
// after its createdDateTime.
func editedSince(message graphChatMessage) bool {
	return message.ModifiedAt != "" && instant(message.ModifiedAt).After(instant(message.CreatedAt))
}

// lastActivity is the last time a message moved: its edit when it was edited, otherwise its creation. A reply also moves
// the message it answers, which is why the team channels read it too.
func lastActivity(message graphChatMessage) string {
	return latest(message.CreatedAt, message.ModifiedAt)
}

// newestActivity is the latest lastActivity of these messages, "" when there are none or none moved.
func newestActivity(messages []graphChatMessage) string {
	activities := make([]string, 0, len(messages))
	for _, message := range messages {
		activities = append(activities, lastActivity(message))
	}
	return latest(activities...)
}
