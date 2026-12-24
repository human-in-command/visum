// The purge answer carries counts only, so no message text, subject, address or file name can be printed (#352, #668).

package core

import (
	"errors"
	"io/fs"
)

func SealOptionsValid(purge, apply bool) bool {
	return purge || !apply
}

// The owner can never be sealed.
func SealAllowed(isOwner bool) bool {
	return !isOwner
}

func SealDecision(sealedAt, now string) (string, bool) {
	if IsPersonSealed(sealedAt) {
		return sealedAt, false
	}
	return now, true
}

// Numbers only: nothing of the purged messages can travel in it.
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

// Only a regular file may be removed.
type AttachmentFileAction int

const (
	AttachmentFileDelete AttachmentFileAction = iota
	AttachmentFileMissing
	AttachmentFileFailed
)

type AttachmentFileOutcome struct {
	Deleted int64
	Missing int64
	Failed  int64
}

// Only a regular file: never a symbolic link, a directory or a special file.
func CanRemoveAttachmentFile(mode fs.FileMode) bool {
	return mode.IsRegular()
}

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

// The backup is taken before the deletion; empty for a dry run.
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
