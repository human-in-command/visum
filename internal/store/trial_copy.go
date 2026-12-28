//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

const trialCopyFolder = "essais"

type UnclassifiedTablesError struct {
	Tables []string
}

func (e *UnclassifiedTablesError) Error() string {
	return "tables without a rule for a trial copy: " + strings.Join(e.Tables, ", ")
}

type TrialCopyResult struct {
	Path         string
	Size         int64
	Secrets      int64
	ClientKeys   int64
	WakeCommands int64
	Cursors      int64
}

type heldConn struct{ conn driver.Conn }

func (h heldConn) Connect(context.Context) (driver.Conn, error) { return h.conn, nil }

func (h heldConn) Driver() driver.Driver { return &sqlite.Driver{} }

func (d *DB) TrialCopy(ctx context.Context, folder string, now time.Time) (result TrialCopyResult, err error) {
	if folder == "" {
		backups, ferr := d.DefaultBackupFolder(ctx)
		if ferr != nil {
			return result, ferr
		}
		folder = pythonJoin(filepath.Dir(backups), trialCopyFolder)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return result, &BackupFolderError{Folder: folder, Detail: folderDetail(err)}
	}
	name := core.FreeTrialCopyName(now, func(name string) bool {
		_, err := os.Lstat(pythonJoin(folder, name))
		return !errors.Is(err, os.ErrNotExist)
	})
	if name == "" {
		return result, errors.New("this minute already holds its limit of trial copies")
	}
	memory, err := d.copyInMemory(ctx)
	if err != nil {
		return result, err
	}
	defer func() {
		if cerr := memory.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("close the copy in memory: %w", cerr)
		}
	}()
	if result, err = scrubTrialCopy(ctx, memory, d.nowISO()); err != nil {
		return result, err
	}
	result.Path = pythonJoin(folder, name)
	if result.Size, err = writeTrialCopy(ctx, memory, result.Path); err != nil {
		return result, err
	}
	return result, nil
}

func (d *DB) copyInMemory(ctx context.Context) (*sql.DB, error) {
	var held driver.Conn
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return c.Raw(func(driverConn any) error {
			source, ok := driverConn.(backuper)
			if !ok {
				return errors.New("the SQLite driver offers no online backup")
			}
			backup, err := source.NewBackup(":memory:")
			if err != nil {
				return fmt.Errorf("start the online backup: %w", err)
			}
			for more := true; more; {
				if more, err = backup.Step(-1); err != nil {
					_ = backup.Finish()
					return fmt.Errorf("copy the database: %w", err)
				}
			}
			if held, err = backup.Commit(); err != nil {
				return fmt.Errorf("finish the online backup: %w", err)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	memory := sql.OpenDB(heldConn{held})
	memory.SetMaxOpenConns(1)
	return memory, nil
}

func scrubTrialCopy(ctx context.Context, memory *sql.DB, nowISO string) (TrialCopyResult, error) {
	var result TrialCopyResult
	tables, err := tableNamesOf(ctx, memory)
	if err != nil {
		return result, err
	}
	if unknown := core.UnclassifiedTrialTables(tables); len(unknown) > 0 {
		return result, &UnclassifiedTablesError{Tables: unknown}
	}
	for query, target := range map[string]*int64{
		"SELECT count(*) FROM secret":          &result.Secrets,
		"SELECT count(*) FROM client_key":      &result.ClientKeys,
		"SELECT count(*) FROM client_key_wake": &result.WakeCommands,
	} {
		if err := memory.QueryRowContext(ctx, query).Scan(target); err != nil {
			return result, fmt.Errorf("count what the trial copy leaves out: %w", err)
		}
	}

	systems := make([]any, len(core.TrialCursorSystems))
	for i, system := range core.TrialCursorSystems {
		systems[i] = system
	}
	outside := "DELETE FROM curseur WHERE systeme NOT IN (?" + strings.Repeat(",?", len(systems)-1) + ")"
	removed, err := memory.ExecContext(ctx, outside, systems...)
	if err != nil {
		return result, fmt.Errorf("remove the connector cursors: %w", err)
	}
	if result.Cursors, err = removed.RowsAffected(); err != nil {
		return result, fmt.Errorf("remove the connector cursors: %w", err)
	}

	for _, step := range []struct {
		query string
		args  []any
	}{
		{"DELETE FROM curseur WHERE systeme=? AND NOT json_valid(valeur)", []any{core.HistorySystem}},
		{"UPDATE curseur SET valeur=json_remove(valeur, '$.suite') WHERE systeme=?", []any{core.HistorySystem}},
		{"UPDATE client_key SET key_hash='removed-' || id, prefix='', revoked_at=COALESCE(revoked_at, ?)",
			[]any{nowISO}},
		{"DELETE FROM historique WHERE table_nom='client_key' OR (table_nom='reveil' AND champ='avertissement')", nil},
		{"UPDATE reveil SET notify_detail=NULL, detail=CASE WHEN detail='ombre' THEN detail END", nil},
		{"UPDATE mail_mark SET detail=NULL", nil},
		{"UPDATE passe SET erreurs=CASE WHEN erreurs LIKE 'ECHEC%' THEN 'ECHEC' END WHERE erreurs IS NOT NULL", nil},
		{"INSERT INTO reglage (cle, valeur, maj_le) VALUES (?, '1', ?) " +
			"ON CONFLICT(cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le",
			[]any{core.DemoSettingKey, nowISO}},
	} {
		if _, err := memory.ExecContext(ctx, step.query, step.args...); err != nil {
			return result, fmt.Errorf("scrub the trial copy: %w", err)
		}
	}
	for _, table := range core.TrialTables(core.TrialTableEmptied) {
		if _, err := memory.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return result, fmt.Errorf("empty %s in the trial copy: %w", table, err)
		}
	}
	return result, nil
}

func tableNamesOf(ctx context.Context, db *sql.DB) (names []string, err error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		return nil, fmt.Errorf("list the tables: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("list the tables: %w", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list the tables: %w", err)
	}
	return names, nil
}

func writeTrialCopy(ctx context.Context, memory *sql.DB, final string) (size int64, err error) {
	tmp := final + ".tmp"
	if err := removeCopyFiles(tmp); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, removeCopyFiles(tmp))
		}
	}()
	if err := createOwnerOnly(tmp); err != nil {
		return 0, err
	}
	if _, err := memory.ExecContext(ctx, "VACUUM INTO ?", tmp); err != nil {
		return 0, fmt.Errorf("write the trial copy: %w", err)
	}
	if _, err := platform.Protect(tmp); err != nil {
		return 0, fmt.Errorf("protect the trial copy: %w", err)
	}
	if err := checkCopy(ctx, tmp); err != nil {
		return 0, err
	}
	info, err := os.Stat(tmp)
	if err != nil {
		return 0, fmt.Errorf("read the trial copy: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return 0, fmt.Errorf("put the trial copy in place: %w", err)
	}
	return info.Size(), nil
}
