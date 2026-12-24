// The limit and the cut notice live in one place (visum#172). `--limit 0` lists everything.

package core

import "strconv"

// -1: SQLite reads a negative LIMIT as no limit.
const NoListLimit = -1

// Total is never negative.
type TruncationInfo struct {
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

func TruncationSummary(shown, total int) TruncationInfo {
	if shown < 0 {
		shown = 0
	}
	if total < 0 {
		total = 0
	}
	return TruncationInfo{Total: total, Truncated: shown < total}
}

// nil, or a limit of 0 or less, lists everything.
func ListLimit(requested, defaultLimit *int) int {
	v := defaultLimit
	if requested != nil {
		v = requested
	}
	if v == nil || *v <= 0 {
		return NoListLimit
	}
	return *v
}

func TruncationNotice(shown int, info TruncationInfo) string {
	return "showing " + strconv.Itoa(shown) + " of " + strconv.Itoa(info.Total) +
		", use --limit N (--limit 0: all)"
}
