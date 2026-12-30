package main

import (
	"context"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func accountsEnv(t *testing.T, conf string) (dbPath string) {
	t.Helper()
	dir, dbPath := settingEnv(t)
	writeConf(t, dir, conf)
	db, err := store.OpenDepot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func writtenRows(t *testing.T, dbPath string) int64 {
	t.Helper()
	db, err := store.OpenDepot(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	return countRows(t, db, "SELECT (SELECT COUNT(*) FROM espace) + (SELECT COUNT(*) FROM compte) + "+
		"(SELECT COUNT(*) FROM passe) + (SELECT COUNT(*) FROM canal) + (SELECT COUNT(*) FROM message) + "+
		"(SELECT COUNT(*) FROM curseur) + (SELECT COUNT(*) FROM reglage)")
}

const goodAccount = "[compte.good]\nprovider = demo\n"

const badAccount = "[compte.bad]\nprovider = missing-provider\n"

func TestDryRunOfCollectAndSeedWritesNothing(t *testing.T) {
	for name, argv := range map[string][]string{
		"collect": {"--json", "collect", "--dry-run"},
		"seed":    {"--json", "collection", "seed", "--dry-run"},
	} {
		t.Run(name, func(t *testing.T) {
			dbPath := accountsEnv(t, goodAccount)
			before := writtenRows(t, dbPath)
			mustCall(t, exitOK, argv...)
			if after := writtenRows(t, dbPath); after != before {
				t.Errorf("rows: %d before, %d after a dry run", before, after)
			}
		})
	}
}

func TestSeedFailsWhenNoAccountIsRead(t *testing.T) {
	for name, conf := range map[string]string{
		"one":     badAccount,
		"several": badAccount + "[compte.worse]\nprovider = missing-provider\n",
	} {
		t.Run(name, func(t *testing.T) {
			accountsEnv(t, conf)
			stdout, stderr, code := call(t, "--json", "collection", "seed")
			if code == exitOK {
				t.Fatalf("exit 0, stdout %s stderr %s", stdout, stderr)
			}
		})
	}
}

func TestSeedWarnsOfTheFailedAccountAndSucceeds(t *testing.T) {
	accountsEnv(t, goodAccount+badAccount)
	doc := mustCall(t, exitOK, "--json", "collection", "seed")
	warnings, _ := doc["warnings"].([]any)
	for _, w := range warnings {
		if text, _ := w.(string); strings.Contains(text, "collection bad failed") {
			return
		}
	}
	t.Errorf("no warning names the failed account: %v", warnings)
}

type movedMailSource struct{ core.ConnectorRead }

func (movedMailSource) ListAttachments(_ context.Context, ref string) ([]core.SourceFile, error) {
	if ref != "moved-ref" {
		return nil, &core.ConnectorError{Code: core.CodeExternal, StaleReference: true}
	}
	return []core.SourceFile{{Name: "note.txt", Size: 4}}, nil
}

func (movedMailSource) FindMail(context.Context, string) ([]string, error) {
	return []string{"moved-ref"}, nil
}

func (movedMailSource) ReadMail(_ context.Context, ref string) (core.SourceMessage, error) {
	return core.SourceMessage{Ref: ref}, nil
}

func TestForwardDryRunKeepsTheMovedReferenceInMemory(t *testing.T) {
	msg := &store.PreflightMessageRow{ID: 1, RefMessage: "old-ref", InternetMessageID: "<a@example.com>"}
	files, problem, _ := readForwardMailOriginal(context.Background(), pureCapabilityNative(t), movedMailSource{}, msg,
		"imap", true)
	if problem != "" || len(files) != 1 || msg.RefMessage != "moved-ref" {
		t.Errorf("files %v, problem %q, reference %q", files, problem, msg.RefMessage)
	}
}
