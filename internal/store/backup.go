// The consistent backup of the database (ported from `assistant/sauvegarde.py`): an online copy through the
// SQLite backup API under a `.tmp` name created owner-only (0600; on Windows the folder ACL protects it, as in
// Python), switched to the rollback journal, checked with `PRAGMA integrity_check`, then put in place by an atomic
// rename and rotated. The rotation rule is the pure core's (`core.BackupsToDelete`).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"modernc.org/sqlite"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/platform"
)

// ErrBackupNoFile refuses the backup of a database that lives in memory.
var ErrBackupNoFile = errors.New("database without a file")

// BackupFolderError is a backup folder that cannot be created: a usage error, never a crash.
type BackupFolderError struct {
	Folder string
	Detail string
}

func (e *BackupFolderError) Error() string {
	return "cannot create the backup folder " + e.Folder + ": " + e.Detail
}

// BackupCorruptError is a copy that failed its integrity check: it is not kept.
type BackupCorruptError struct {
	Detail string
}

func (e *BackupCorruptError) Error() string { return "corrupt copy: " + e.Detail }

// BackupResult is what one backup answers: the copy, its size, the copies kept and those removed.
type BackupResult struct {
	Path    string
	Size    int64
	Kept    []string
	Deleted []string
}

// backuper is the online backup of the pure-Go driver connection.
type backuper interface {
	NewBackup(dstURI string) (*sqlite.Backup, error)
}

// DefaultBackupFolder is `sauvegardes/` next to the open database file (`dossier_par_defaut`), read from
// `PRAGMA database_list` as Python does; ErrBackupNoFile for a database in memory.
func (d *DB) DefaultBackupFolder(ctx context.Context) (string, error) {
	folder := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, "PRAGMA database_list")
		if err != nil {
			return err
		}
		for _, row := range rows {
			if rowString(row, "name") == "main" && rowString(row, "file") != "" {
				folder = pythonJoin(filepath.Dir(rowString(row, "file")), "sauvegardes")
				return nil
			}
		}
		return ErrBackupNoFile
	})
	return folder, err
}

// folderDetail is the short reason of a folder failure, as Python prints `strerror`.
func folderDetail(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

// Backup copies the database into folder (the default folder when empty) under the name of now, then rotates
// the folder keeping the keep latest copies and the first copy of each of the latest days.
func (d *DB) Backup(ctx context.Context, folder string, now time.Time, keep int) (BackupResult, error) {
	if folder == "" {
		var err error
		if folder, err = d.DefaultBackupFolder(ctx); err != nil {
			return BackupResult{}, err
		}
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return BackupResult{}, &BackupFolderError{Folder: folder, Detail: folderDetail(err)}
	}
	name := core.FreeBackupName(now, func(name string) bool {
		_, err := os.Lstat(pythonJoin(folder, name))
		return !errors.Is(err, os.ErrNotExist)
	})
	if name == "" {
		return BackupResult{}, errors.New("this minute already holds its limit of backups")
	}
	final := pythonJoin(folder, name)
	tmp := final + ".tmp"
	for _, leftover := range []string{tmp, tmp + "-wal", tmp + "-shm", tmp + "-journal"} {
		if err := os.Remove(leftover); err != nil && !errors.Is(err, os.ErrNotExist) {
			return BackupResult{}, fmt.Errorf("remove the leftover %s: %w", leftover, err)
		}
	}
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return BackupResult{}, fmt.Errorf("create the backup copy: %w", err)
	}
	if err := file.Close(); err != nil {
		return BackupResult{}, fmt.Errorf("create the backup copy: %w", err)
	}
	if err := d.copyOnline(ctx, tmp); err != nil {
		return BackupResult{}, err
	}
	if _, err := platform.Protect(tmp); err != nil {
		return BackupResult{}, fmt.Errorf("protect the backup copy: %w", err)
	}
	if err := checkCopy(ctx, tmp); err != nil {
		return BackupResult{}, err
	}
	if err := os.Rename(tmp, final); err != nil {
		return BackupResult{}, fmt.Errorf("put the backup copy in place: %w", err)
	}
	names, err := folderNames(folder)
	if err != nil {
		return BackupResult{}, err
	}
	deleted := core.BackupsToDelete(names, keep, core.BackupKeepDays)
	for _, old := range deleted {
		if err := os.Remove(pythonJoin(folder, old)); err != nil {
			return BackupResult{}, fmt.Errorf("remove the old backup %s: %w", old, err)
		}
	}
	info, err := os.Stat(final)
	if err != nil {
		return BackupResult{}, fmt.Errorf("read the backup copy: %w", err)
	}
	if names, err = folderNames(folder); err != nil {
		return BackupResult{}, err
	}
	kept := []string{}
	for _, n := range names {
		if core.IsBackupName(n) {
			kept = append(kept, n)
		}
	}
	return BackupResult{Path: final, Size: info.Size(), Kept: kept, Deleted: deleted}, nil
}

// copyOnline runs the SQLite online backup of the open database into path.
func (d *DB) copyOnline(ctx context.Context, path string) error {
	return d.readConn(ctx, func(c *sql.Conn) error {
		return c.Raw(func(driverConn any) error {
			source, ok := driverConn.(backuper)
			if !ok {
				return errors.New("the SQLite driver offers no online backup")
			}
			backup, err := source.NewBackup(path)
			if err != nil {
				return fmt.Errorf("start the online backup: %w", err)
			}
			for more := true; more; {
				if more, err = backup.Step(-1); err != nil {
					_ = backup.Finish()
					return fmt.Errorf("copy the database: %w", err)
				}
			}
			if err := backup.Finish(); err != nil {
				return fmt.Errorf("finish the online backup: %w", err)
			}
			return nil
		})
	})
}

// checkCopy switches the copy to the rollback journal and runs its integrity check; a copy that fails it is
// removed and refused.
func checkCopy(ctx context.Context, path string) (err error) {
	db, err := Open(path)
	if err != nil {
		return err
	}
	result := ""
	func() {
		defer func() {
			if cerr := db.Close(); cerr != nil && err == nil {
				err = fmt.Errorf("close the backup copy: %w", cerr)
			}
		}()
		var mode string
		if err = db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
			err = fmt.Errorf("switch the backup copy to the rollback journal: %w", err)
			return
		}
		if err = db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&result); err != nil {
			err = fmt.Errorf("check the backup copy: %w", err)
		}
	}()
	if err != nil {
		return err
	}
	if result != "ok" {
		if rerr := os.Remove(path); rerr != nil {
			return errors.Join(&BackupCorruptError{Detail: firstRunes(result, 100)}, rerr)
		}
		return &BackupCorruptError{Detail: firstRunes(result, 100)}
	}
	return nil
}

// pythonJoin is os.path.join of a folder and a name: the folder kept as written (`./copies` stays so), one
// separator added unless it already ends with one.
func pythonJoin(folder, name string) string {
	if folder == "" || os.IsPathSeparator(folder[len(folder)-1]) {
		return folder + name
	}
	return folder + string(os.PathSeparator) + name
}

// firstRunes is the first n characters of a text.
func firstRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) > n {
		return string(runes[:n])
	}
	return text
}

// folderNames lists the names in a folder, sorted.
func folderNames(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, fmt.Errorf("list the backup folder: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names, nil
}
