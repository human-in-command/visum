// The rotation of database backups (ported from the pure part of `assistant/sauvegarde.py`): the name of a copy
// and which copies a new one pushes out. Pure: the caller lists the folder, writes and deletes the files.

package core

import (
	"fmt"
	"sort"
	"time"
)

// Backup rotation defaults: the latest copies kept, and the days whose first copy is kept on top.
const (
	BackupKeep     = 5
	BackupKeepDays = 7
)

// backupDayPrefix is the length of `assistant-YYYYMMDD`, the day of a copy.
const backupDayPrefix = len("assistant-20060102")

// BackupName is the file name of a copy taken at t: `assistant-YYYYMMDD-HHMM.db` in UTC, so the order of the
// names is the order of time.
func BackupName(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("assistant-%04d%02d%02d-%02d%02d.db", u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute())
}

// IsBackupName reports a file name of the rotation: `assistant-` eight digits `-` four digits `.db`. Only ASCII
// digits count, so a stranger file is never deleted.
func IsBackupName(name string) bool {
	const shape = "assistant-00000000-0000.db"
	if len(name) != len(shape) {
		return false
	}
	for i := 0; i < len(shape); i++ {
		if shape[i] == '0' {
			if name[i] < '0' || name[i] > '9' {
				return false
			}
		} else if name[i] != shape[i] {
			return false
		}
	}
	return true
}

// BackupsToDelete are the copies a rotation removes (`a_supprimer`): all but the keep most recent ones and the
// first copy of each of the days latest days with a copy, so manual or update copies never push out the nightly
// ones. A keep or days of zero or less keeps none on that count; other files are ignored.
func BackupsToDelete(names []string, keep, days int) []string {
	valid := []string{}
	for _, name := range names {
		if IsBackupName(name) {
			valid = append(valid, name)
		}
	}
	sort.Strings(valid)
	kept := map[string]bool{}
	if keep > 0 {
		from := len(valid) - keep
		if from < 0 {
			from = 0
		}
		for _, name := range valid[from:] {
			kept[name] = true
		}
	}
	if days > 0 {
		firsts := []string{}
		seen := map[string]bool{}
		for _, name := range valid {
			if day := name[:backupDayPrefix]; !seen[day] {
				seen[day] = true
				firsts = append(firsts, name)
			}
		}
		from := len(firsts) - days
		if from < 0 {
			from = 0
		}
		for _, name := range firsts[from:] {
			kept[name] = true
		}
	}
	out := []string{}
	for _, name := range valid {
		if !kept[name] {
			out = append(out, name)
		}
	}
	return out
}

// BackupKeepCount is the `--keep` a backup applies: the default when it is zero (`int(garder or GARDER)`).
func BackupKeepCount(keep int) int {
	if keep == 0 {
		return BackupKeep
	}
	return keep
}
