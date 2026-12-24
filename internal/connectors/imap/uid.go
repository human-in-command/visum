package imap

import (
	"slices"
	"strconv"
	"strings"
)

const uidValidityMarker = ";UIDVALIDITY="

func SplitRef(messageRef, defaultFolder string) (folder, uid string) {
	trimmed := strings.TrimSpace(messageRef)
	if idx := strings.LastIndexByte(trimmed, ':'); idx >= 0 {
		folder = trimmed[:idx]
		uid = trimmed[idx+1:]
		if folder == "" {
			folder = defaultFolder
		}
		return folder, uid
	}
	return defaultFolder, trimmed
}

func VersionedFolder(folder, version string) string {
	if version == "" {
		return folder
	}
	return folder + uidValidityMarker + version
}

func SplitFolderVersion(text string) (folder, version string) {
	if idx := strings.LastIndex(text, uidValidityMarker); idx >= 0 {
		return text[:idx], text[idx+len(uidValidityMarker):]
	}
	return text, ""
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isSafeFolder(folder string) bool {
	if folder == "" {
		return false
	}
	for i := 0; i < len(folder); i++ {
		if folder[i] < 0x20 || folder[i] == 0x7f {
			return false
		}
	}
	return true
}

func KnownUIDs(seen []string, folder, currentVersion string) (known map[int]bool, renumbered bool) {
	known = map[int]bool{}
	for _, ref := range seen {
		prefix, uidStr := SplitRef(ref, "")
		if prefix == "" && !strings.Contains(ref, ":") {
			continue
		}
		d, v := SplitFolderVersion(prefix)
		if d != folder || !isDigits(uidStr) {
			continue
		}
		if v != "" && currentVersion != "" && v != currentVersion {
			return map[int]bool{}, true
		}
		uid, err := strconv.Atoi(uidStr)
		if err != nil {
			continue
		}
		known[uid] = true
	}
	return known, false
}

func UIDsToRead(uids []int, known map[int]bool, initial bool, top int) (toRead []int, floor int) {
	sorted := slices.Clone(uids)
	slices.Sort(sorted)
	if len(known) > 0 {
		floor = -1
		for u := range known {
			if floor < 0 || u < floor {
				floor = u
			}
		}
		for _, u := range sorted {
			if u > floor && !known[u] {
				toRead = append(toRead, u)
				if len(toRead) >= top {
					break
				}
			}
		}
		return toRead, floor
	}
	if initial {
		if len(sorted) > top {
			return slices.Clone(sorted[len(sorted)-top:]), sorted[len(sorted)-top-1]
		}
		return sorted, 0
	}
	if len(sorted) > 0 {
		return nil, sorted[len(sorted)-1]
	}
	return nil, 0
}

func NextSeenUIDs(known map[int]bool, read []int, floor, maxCount int) []int {
	merged := make(map[int]bool, len(known)+len(read)+1)
	for u := range known {
		merged[u] = true
	}
	for _, u := range read {
		merged[u] = true
	}
	merged[floor] = true
	out := make([]int, 0, len(merged))
	for u := range merged {
		out = append(out, u)
	}
	slices.Sort(out)
	slices.Reverse(out)
	if maxCount > 0 && len(out) > maxCount {
		out = out[:maxCount]
	}
	return out
}
