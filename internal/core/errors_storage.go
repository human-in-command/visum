// A full disk and a newer database reach the envelope as the words of the underlying error,
// so they are told by those words.

package core

import "strings"

const NewerSchemaReason = "database schema version is newer than this Visum knows"

var fullDiskReasons = []string{"database or disk is full", "no space left on device", "not enough space on the disk"}

// "" for any other reason.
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
