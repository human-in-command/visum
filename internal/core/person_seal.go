// The pure decisions of `person seal` and `person unseal` (#352, #668): which options and targets are refused,
// what a seal changes, and the answer of a purge, which carries counts only so that no message text, subject,
// address or file name can ever be printed.

package core

// SealOptionsValid reports whether the purge options of `person seal` make sense: `--apply` confirms a purge, so it
// is refused without `--purge`. Pure.
func SealOptionsValid(purge, apply bool) bool {
	return purge || !apply
}

// SealAllowed reports whether a person may be sealed: never the owner. Pure.
func SealAllowed(isOwner bool) bool {
	return !isOwner
}

// SealDecision answers the `scelle_le` value a seal at now leaves, from the stored one: a person already sealed
// keeps the instant of the first seal and nothing changes. Pure.
func SealDecision(sealedAt, now string) (string, bool) {
	if IsPersonSealed(sealedAt) {
		return sealedAt, false
	}
	return now, true
}

// SealPurgeCounts is what a purge removes or detaches, and what its dry run announces. Every field is a number:
// nothing of the purged messages can travel in it.
type SealPurgeCounts struct {
	Messages              int64
	Attachments           int64
	DownloadedAttachments int64
	FullTextEntries       int64
	SemanticEntries       int64
	Recipients            int64
	Reactions             int64
	StatusEntries         int64
	Links                 int64
	HistoryEntries        int64
	ConversationTitles    int64
	WakeupLinks           int64
	RuleTargets           int64
	WithdrawnRules        int64
	ClosedNotes           int64
	DetachedReplies       int64
	DetachedLogEntries    int64
	DetachedProposals     int64
	DetachedPreflights    int64
	DetachedSends         int64
}

// attachmentFilesNotTracked says the downloaded files are not linked to their message, so a purge leaves them (#700).
const attachmentFilesNotTracked = "not_tracked"

// SealPurgeValue is the answer block of a purge: a dry run unless applied, with the backup taken before the
// deletion (empty for a dry run). Pure.
func SealPurgeValue(counts SealPurgeCounts, applied bool, backupPath, note string) Value {
	number := func(key string, n int64) Field { return Field{Key: key, Value: IntValue(n)} }
	block := ObjectValue(NewOrderedObject(
		number("messages", counts.Messages),
		number("attachments", counts.Attachments),
		number("downloaded_attachments", counts.DownloadedAttachments),
		number("full_text_entries", counts.FullTextEntries),
		number("semantic_entries", counts.SemanticEntries),
		number("recipients", counts.Recipients),
		number("reactions", counts.Reactions),
		number("status_entries", counts.StatusEntries),
		number("links", counts.Links),
		number("history_entries", counts.HistoryEntries),
		number("conversation_titles", counts.ConversationTitles),
		number("wakeup_links", counts.WakeupLinks),
		number("rule_targets", counts.RuleTargets),
		number("withdrawn_rules", counts.WithdrawnRules),
		number("closed_notes", counts.ClosedNotes),
		number("detached_replies", counts.DetachedReplies),
		number("detached_log_entries", counts.DetachedLogEntries),
		number("detached_proposals", counts.DetachedProposals),
		number("detached_preflights", counts.DetachedPreflights),
		number("detached_sends", counts.DetachedSends),
	))
	backup := NullValue()
	if backupPath != "" {
		backup = StringValue(backupPath)
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "a_sec", Value: BoolValue(!applied)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "counts", Value: block},
		Field{Key: "attachment_files", Value: StringValue(attachmentFilesNotTracked)},
		Field{Key: "backup", Value: backup},
		Field{Key: "note", Value: StringValue(note)},
	))
}
