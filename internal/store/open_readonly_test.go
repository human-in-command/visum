package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenOfAnUpToDateDatabaseTakesNoWriteLock(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "locked.db")
	writer, err := OpenDepot(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	held, err := writer.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if _, err := held.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = held.ExecContext(ctx, "ROLLBACK") }()

	reader, err := OpenDepotBusy(ctx, path, 100)
	if err != nil {
		t.Fatalf("open under a write lock: %v", err)
	}
	_ = reader.Close()
}

func TestOpenSeedsOnlyTheMissingDefaults(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "partial.db")
	db, err := OpenDepot(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	err = db.TxConn(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "DELETE FROM reglage WHERE cle='phase'"); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, "UPDATE reglage SET valeur='1' WHERE cle='auto_suspendu'")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if db, err = OpenDepot(ctx, path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for key, want := range map[string]string{"phase": "adoption", "auto_suspendu": "1"} {
		if got, _, err := db.Setting(ctx, key); err != nil || got != want {
			t.Errorf("setting %s: got %q (%v), want %q", key, got, err, want)
		}
	}
}

func TestFailedBackupLeavesNoPartialCopy(t *testing.T) {
	dir := t.TempDir()
	db, err := OpenDepot(context.Background(), filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	folder := filepath.Join(dir, "backups")
	if _, err := db.Backup(ctx, folder, time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC), 3); err == nil {
		t.Fatal("a cancelled backup must fail")
	}
	left, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("leftovers in the backup folder: %v", left)
	}
}
