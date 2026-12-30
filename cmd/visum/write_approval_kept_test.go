package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func execDemo(t *testing.T, statement string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.OpenDepot(ctx, os.Getenv("ASSISTANT_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Tx(ctx, func(ops core.StoreOps) error {
		_, err := ops.Exec(ctx, statement)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalStaysSpentOnceTheWriteCommits(t *testing.T) {
	for name, c := range map[string]struct {
		argv    []string
		written string
	}{
		"notes channel": {[]string{"channel", "set", "--ref", "sample-notes", "--type", "notes"},
			"SELECT COUNT(*) FROM canal WHERE ref_externe='sample-notes' AND type='" + core.ChannelNotes + "'"},
		"setting":     {[]string{"phase", "set", "cruise"}, "SELECT COUNT(*) FROM reglage WHERE cle='phase' AND valeur='" + core.PhaseCruise + "'"},
		"kill switch": {[]string{"auto", "resume"}, "SELECT COUNT(*) FROM reglage WHERE cle='auto_suspendu' AND valeur='0'"},
		"seal":        {[]string{"person", "seal", "sample-person"}, "SELECT COUNT(*) FROM personne WHERE slug='sample-person' AND scelle_le IS NOT NULL"},
	} {
		t.Run(name, func(t *testing.T) {
			approvalTestEnv(t)
			dateApprovalAfterTheQuestions(t)
			setupCall(t, "--json", "person", "add", "Sample Person")
			argv := append(append([]string{"--json"}, c.argv...), "--approval", "notes 108")
			var errs bytes.Buffer
			if code := run(argv, closedWriter{}, &errs); code == 0 {
				t.Fatalf("a lost answer exits 0: %s", errs.String())
			}
			if n := writeCount(t, os.Getenv("ASSISTANT_DB"), c.written); n != 1 {
				t.Fatalf("written rows = %d, want 1: %s", n, errs.String())
			}
			stdout, stderr, code := call(t, argv...)
			if code != 3 {
				t.Fatalf("second use: exit %d, want 3: %s%s", code, stderr, stdout)
			}
		})
	}
}

func TestApprovalIsFreedWhenTheWriteDoesNotCommit(t *testing.T) {
	approvalTestEnv(t)
	dateApprovalAfterTheQuestions(t)
	argv := []string{"--json", "phase", "set", "cruise", "--approval", "notes 108"}
	execDemo(t, "CREATE TRIGGER refuse_setting BEFORE UPDATE ON reglage WHEN NEW.cle='phase' BEGIN SELECT RAISE(ABORT, 'refused'); END")
	stdout, stderr, code := call(t, argv...)
	if code == 0 || !strings.Contains(stdout+stderr, "write the setting phase") {
		t.Fatalf("the write was not refused: exit %d, %s%s", code, stderr, stdout)
	}
	execDemo(t, "DROP TRIGGER refuse_setting")
	setupCall(t, argv...)
}
