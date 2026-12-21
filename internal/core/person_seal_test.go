package core

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

func TestSealRefusals(t *testing.T) {
	if SealOptionsValid(false, true) {
		t.Error("--apply without --purge must be refused")
	}
	for _, options := range [][2]bool{{false, false}, {true, false}, {true, true}} {
		if !SealOptionsValid(options[0], options[1]) {
			t.Errorf("purge=%v apply=%v must be accepted", options[0], options[1])
		}
	}
	if SealAllowed(true) || !SealAllowed(false) {
		t.Error("only the owner may not be sealed")
	}
}

func TestSealDecisionIsIdempotent(t *testing.T) {
	const first, later = "2026-01-02T03:04:05Z", "2026-02-03T04:05:06Z"
	if value, changed := SealDecision("", first); value != first || !changed {
		t.Errorf("first seal: %q %v", value, changed)
	}
	if value, changed := SealDecision(first, later); value != first || changed {
		t.Errorf("second seal: %q %v", value, changed)
	}
}

// The purge answer is built from numbers only, so no text of a message can be emitted through it.
func TestSealPurgeCountsCarryNoText(t *testing.T) {
	kind := reflect.TypeOf(SealPurgeCounts{})
	for i := range kind.NumField() {
		if field := kind.Field(i); field.Type.Kind() != reflect.Int64 {
			t.Errorf("%s is a %s, not a count", field.Name, field.Type)
		}
	}
}

func TestDecideAttachmentFileRemoval(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		mode fs.FileMode
		want AttachmentFileAction
	}{
		{"regular 0600", nil, 0o600, AttachmentFileDelete},
		{"regular 0644", nil, 0o644, AttachmentFileDelete},
		{"symlink", nil, fs.ModeSymlink | 0o777, AttachmentFileFailed},
		{"directory", nil, fs.ModeDir | 0o700, AttachmentFileFailed},
		{"named pipe", nil, fs.ModeNamedPipe | 0o600, AttachmentFileFailed},
		{"socket", nil, fs.ModeSocket | 0o660, AttachmentFileFailed},
		{"device", nil, fs.ModeDevice | 0o600, AttachmentFileFailed},
		{"char device", nil, fs.ModeCharDevice | 0o600, AttachmentFileFailed},
		{"irregular", nil, fs.ModeIrregular | 0o600, AttachmentFileFailed},
		{"missing", fs.ErrNotExist, 0, AttachmentFileMissing},
		{"permission denied", fs.ErrPermission, 0, AttachmentFileFailed},
		{"other lstat error", errors.New("io error"), 0, AttachmentFileFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := DecideAttachmentFileRemoval(c.err, c.mode); got != c.want {
				t.Errorf("DecideAttachmentFileRemoval(%v, %v) = %d, want %d", c.err, c.mode, got, c.want)
			}
			if c.err == nil {
				wantBool := c.want == AttachmentFileDelete
				if got := CanRemoveAttachmentFile(c.mode); got != wantBool {
					t.Errorf("CanRemoveAttachmentFile(%v) = %v, want %v", c.mode, got, wantBool)
				}
			}
		})
	}
}

func TestAttachmentFilesAndSealPurgeValue(t *testing.T) {
	dryJSON, err := PythonJSON(AttachmentFilesValue(3, 2, false, AttachmentFileOutcome{Deleted: 99}))
	if err != nil {
		t.Fatalf("dry run JSON: %v", err)
	}
	if want := `{"recorded": 3, "untracked": 2}`; dryJSON != want {
		t.Errorf("dry run attachment_files: got %s, want %s", dryJSON, want)
	}

	applyJSON, err := PythonJSON(AttachmentFilesValue(3, 2, true,
		AttachmentFileOutcome{Deleted: 2, Missing: 1, Failed: 0}))
	if err != nil {
		t.Fatalf("apply JSON: %v", err)
	}
	if want := `{"deleted": 2, "missing": 1, "failed": 0, "untracked": 2}`; applyJSON != want {
		t.Errorf("apply attachment_files: got %s, want %s", applyJSON, want)
	}

	counts := SealPurgeCounts{
		Messages: 4, Attachments: 2, DownloadedAttachments: 2,
		RecordedAttachmentFiles: 3, UntrackedAttachments: 1,
		Wakeups: 1, BlankedWakeups: 1, Notes: 2, Proposals: 1, ProposalAnswers: 1,
		Preflights: 1, DeferredQualifications: 1, LogEntries: 2, Styles: 1, Cases: 1,
	}
	purgeVal := SealPurgeValue(counts, AttachmentFileOutcome{Deleted: 2, Missing: 0, Failed: 1},
		true, "/backups/b.db", "purged")
	rendered, err := PythonJSON(purgeVal)
	if err != nil {
		t.Fatalf("purge JSON: %v", err)
	}
	for _, want := range []string{
		`"downloaded_attachments": 2`,
		`"wakeups": 1`, `"blanked_wakeups": 1`, `"notes": 2`,
		`"proposals": 1`, `"proposal_answers": 1`, `"preflights": 1`,
		`"deferred_qualifications": 1`, `"log_entries": 2`, `"styles": 1`, `"cases": 1`,
		`"attachment_files": {"deleted": 2, "missing": 0, "failed": 1, "untracked": 1}`,
		`"backup": "/backups/b.db"`,
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("purge JSON %s missing %s", rendered, want)
		}
	}
	for _, obsolete := range []string{`"closed_notes"`, `"detached_log_entries"`, `"detached_proposals"`, `"detached_preflights"`} {
		if strings.Contains(rendered, obsolete) {
			t.Errorf("purge JSON %s still contains obsolete key %s", rendered, obsolete)
		}
	}
}
