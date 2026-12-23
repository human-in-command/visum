// The two failures of the storage that a right command meets: a full disk and a database a newer Visum upgraded.
// They reach the envelope from any call site as the words of the underlying error, so they are told by them. Pure.

package core

import "strings"

// NewerSchemaReason is what the store says of a database a newer Visum upgraded.
const NewerSchemaReason = "database schema version is newer than this Visum knows"

// fullDiskReasons are how SQLite, Unix and Windows word a full disk.
var fullDiskReasons = []string{"database or disk is full", "no space left on device", "not enough space on the disk"}

// storageCode is the code a reason tells, "" for any other reason.
func storageCode(reason string) string {
	if strings.Contains(reason, NewerSchemaReason) {
		return "database_newer"
	}
	for _, words := range fullDiskReasons {
		if strings.Contains(reason, words) {
			return "disk_full"
		}
	}
	return ""
}
