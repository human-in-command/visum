// chat_edits.go holds what edit detection of Microsoft 365 Teams messages shares between the chat and the team-channel
// sections. Graph gives two instants: `lastModifiedDateTime` (the `ModifiedAt` field of a graphChatMessage) moves on any
// modification, a reaction added or removed included, and is what the cursors and the "after" bounds of a read compare
// against so a message whose reactions changed is read again; `lastEditedDateTime` (the `EditedAt` field) is the edit
// signal alone — null until the message is edited — and is what reaches `SourceMessage.EditedAt`. It lives apart so that
// `team_collect.go` stays under its line ceiling while `chat_collect.go`, `chat_read.go` and `chat_backlog.go` share the
// same predicates.

package m365

// editedSince reports whether Graph marks this message edited: it carries a `lastEditedDateTime`, null until edited.
func editedSince(message graphChatMessage) bool {
	return message.EditedAt != ""
}

// lastActivity is the last time a message moved: any modification, a reaction included, otherwise its creation. A reply
// also moves the message it answers, which is why the team channels read it too.
func lastActivity(message graphChatMessage) string {
	return latest(message.CreatedAt, message.ModifiedAt)
}
