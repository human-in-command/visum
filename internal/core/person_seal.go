// The pure decisions of `person seal` and `person unseal` (#352, #668): which options and targets are refused,
// what a seal changes, and the answer of a purge, which carries counts only so that no message text, subject,
// address or file name can ever be printed.

package core

import (
	"errors"
	"io/fs"
)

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
	Messages                int64
	Attachments             int64
	DownloadedAttachments   int64
	RecordedAttachmentFiles int64
	UntrackedAttachments    int64
	FullTextEntries         int64
	SemanticEntries         int64
	Recipients              int64
	Reactions               int64
	StatusEntries           int64
	Links                   int64
	HistoryEntries          int64
	ConversationTitles      int64
	WakeupLinks             int64
	Wakeups                 int64
	BlankedWakeups          int64
	RuleTargets             int64
	WithdrawnRules          int64
	Notes                   int64
	Proposals               int64
	ProposalAnswers         int64
	Preflights              int64
	DeferredQualifications  int64
	LogEntries              int64
	Styles                  int64
	Cases                   int64
	DetachedReplies         int64
	DetachedSends           int64
}

// AttachmentFileAction is what `person seal --purge --apply` does with one recorded attachment path from its Lstat
// result: only a regular file may be removed.
type AttachmentFileAction int

const (
	AttachmentFileDelete AttachmentFileAction = iota
	AttachmentFileMissing
	AttachmentFileFailed
)

// AttachmentFileOutcome counts what `person seal --purge --apply` did with the recorded attachment files after the
// database commit.
type AttachmentFileOutcome struct {
	Deleted int64
	Missing int64
	Failed  int64
}

// CanRemoveAttachmentFile reports whether a recorded path may be unlinked given its Lstat file mode: only a
// regular file, never a symbolic link, directory, or special file. Pure.
func CanRemoveAttachmentFile(mode fs.FileMode) bool {
	return mode.IsRegular()
}

// DecideAttachmentFileRemoval decides the action for one recorded path from Lstat's error and mode: missing files
// count as missing, non-regular entries and any other Lstat errors count as failed, and only regular files are
// eligible for deletion. Pure.
func DecideAttachmentFileRemoval(lstatErr error, mode fs.FileMode) AttachmentFileAction {
	if lstatErr != nil {
		if errors.Is(lstatErr, fs.ErrNotExist) {
			return AttachmentFileMissing
		}
		return AttachmentFileFailed
	}
	if !CanRemoveAttachmentFile(mode) {
		return AttachmentFileFailed
	}
	return AttachmentFileDelete
}

// AttachmentFilesValue shapes the `attachment_files` block of a purge: recorded vs untracked in a dry run, and
// deleted / missing / failed / untracked once applied. Pure.
func AttachmentFilesValue(recorded, untracked int64, applied bool, outcome AttachmentFileOutcome) Value {
	number := func(key string, n int64) Field { return Field{Key: key, Value: IntValue(n)} }
	if !applied {
		return ObjectValue(NewOrderedObject(
			number("recorded", recorded),
			number("untracked", untracked),
		))
	}
	return ObjectValue(NewOrderedObject(
		number("deleted", outcome.Deleted),
		number("missing", outcome.Missing),
		number("failed", outcome.Failed),
		number("untracked", untracked),
	))
}

// SealPurgeValue is the answer block of a purge: a dry run unless applied, with the backup taken before the
// deletion (empty for a dry run). Pure.
func SealPurgeValue(counts SealPurgeCounts, outcome AttachmentFileOutcome, applied bool, backupPath, note string) Value {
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
		number("wakeups", counts.Wakeups),
		number("blanked_wakeups", counts.BlankedWakeups),
		number("rule_targets", counts.RuleTargets),
		number("withdrawn_rules", counts.WithdrawnRules),
		number("notes", counts.Notes),
		number("proposals", counts.Proposals),
		number("proposal_answers", counts.ProposalAnswers),
		number("preflights", counts.Preflights),
		number("deferred_qualifications", counts.DeferredQualifications),
		number("log_entries", counts.LogEntries),
		number("styles", counts.Styles),
		number("cases", counts.Cases),
		number("detached_replies", counts.DetachedReplies),
		number("detached_sends", counts.DetachedSends),
	))
	backup := NullValue()
	if backupPath != "" {
		backup = StringValue(backupPath)
	}
	return ObjectValue(NewOrderedObject(
		Field{Key: "a_sec", Value: BoolValue(!applied)}, //nolint:misspell // internal key, translated at the boundary
		Field{Key: "counts", Value: block},
		Field{Key: "attachment_files", Value: AttachmentFilesValue(
			counts.RecordedAttachmentFiles, counts.UntrackedAttachments, applied, outcome)},
		Field{Key: "backup", Value: backup},
		Field{Key: "note", Value: StringValue(note)},
	))
}
