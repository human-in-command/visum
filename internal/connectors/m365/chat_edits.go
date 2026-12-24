// lastModifiedDateTime moves on reactions too, so it drives the cursors; lastEditedDateTime alone marks an edit (EditedAt).

package m365

func editedSince(message graphChatMessage) bool {
	return message.EditedAt != ""
}

// A reply also moves the message it answers, which is why team channels read it too.
func lastActivity(message graphChatMessage) string {
	return latest(message.CreatedAt, message.ModifiedAt)
}
