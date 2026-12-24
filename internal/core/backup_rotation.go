package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	BackupKeep     = 5
	BackupKeepDays = 7
)

// Length in bytes of `assistant-YYYYMMDD`.
const backupDayPrefix = len("assistant-20060102")

// Named in UTC, so sorting the names sorts by time.
func BackupName(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("assistant-%04d%02d%02d-%02d%02d.db", u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute())
}

const backupsPerMinute = 99

// A copy never replaces another one. Empty when the minute is full.
func FreeBackupName(t time.Time, taken func(name string) bool) string {
	name := BackupName(t)
	for n := 2; taken(name); n++ {
		if n > backupsPerMinute {
			return ""
		}
		name = fmt.Sprintf("%s_%02d.db", strings.TrimSuffix(BackupName(t), ".db"), n)
	}
	return name
}

// Only ASCII digits count, so a stranger file is never deleted.
func IsBackupName(name string) bool {
	return hasDigitShape(name, "assistant-00000000-0000.db") || hasDigitShape(name, "assistant-00000000-0000_00.db")
}

func hasDigitShape(name, shape string) bool {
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

// Manual or update copies never push out the nightly ones. Zero or less keeps none on that count; other files are ignored.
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

// Zero means the default.
func BackupKeepCount(keep int) int {
	if keep == 0 {
		return BackupKeep
	}
	return keep
}
