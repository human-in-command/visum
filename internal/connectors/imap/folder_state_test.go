// A folder never read has not made its first pass: an outage on it moves no mark, and the pass says it failed. No
// network: the folder is given.

package imap

import (
	"errors"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestAFolderNeverReadHasNotMadeItsFirstPass(t *testing.T) {
	seen := []string{"INBOX;UIDVALIDITY=1:0", "Sent:12"}
	for folder, want := range map[string]bool{"INBOX": false, "Sent": false, "Archive": true} {
		if got := neverRead(seen, folder); got != want {
			t.Errorf("%s: got %v", folder, got)
		}
	}
	if !neverRead(nil, "INBOX") {
		t.Error("no mark at all")
	}
}

func TestAFailedFirstPassWritesNoMark(t *testing.T) {
	cursors := core.ConnectorCursors{}
	if err := writeSeenCursor(cursors, nil); err != nil || len(cursors) != 0 {
		t.Fatalf("got %v %v", cursors, err)
	}
	if err := writeSeenCursor(cursors, []string{"INBOX:4"}); err != nil || string(cursors["mails_vus"]) != `["INBOX:4"]` {
		t.Fatalf("got %s %v", cursors["mails_vus"], err)
	}
}

func TestARefusedMainFolderFailsThePass(t *testing.T) {
	a := &Adapter{tr: cutTranslator(t), cfg: config{imapFolder: "INBOX", imapSent: "Sent"}}
	seen := []string{"Sent:12", "INBOX:4"}
	var out core.Collection
	var refused *core.ConnectorError
	if _, err := a.folderRefused("INBOX", seen, &out); !errors.As(err, &refused) || refused.Code != core.CodeExternal {
		t.Fatalf("main folder: got %v", err)
	}
	kept, err := a.folderRefused("Sent", seen, &out)
	if err != nil || !slices.Equal(kept, []string{"Sent:12"}) || len(out.Warnings) != 1 {
		t.Fatalf("other folder: got %v %v %v", kept, err, out.Warnings)
	}
}
