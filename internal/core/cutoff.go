// Lists that cut themselves (ported from `assistant/coupure.py` and `info_troncature` of
// `assistant/noyau/regles.py`, visum#172): one place for the limit and the "cut" notice. A list command
// with a limit answers the true total and whether what the reader gets is only part of it; `--limit 0`
// lists everything. Pure: the store layer counts the rows, this file decides what the numbers mean.

package core

import "strconv"

// NoListLimit is the SQLite LIMIT value that lists everything (-1: SQLite reads "a negative LIMIT as no
// limit").
const NoListLimit = -1

// TruncationInfo is the truncation summary of a capped listing: the true total, and whether the reader
// got only part of it (`info_troncature`). Total is never negative.
type TruncationInfo struct {
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

// TruncationSummary summarizes a listing that showed shown rows out of total: the total clamped at zero,
// truncated when fewer rows were shown than exist.
func TruncationSummary(shown, total int) TruncationInfo {
	if shown < 0 {
		shown = 0
	}
	if total < 0 {
		total = 0
	}
	return TruncationInfo{Total: total, Truncated: shown < total}
}

// ListLimit is the value for `LIMIT ?` (limite_sql): the limit the command was given when it named one,
// else the default of the listing (defaultLimit); nil and a limit of 0 or less mean "list everything"
// (NoListLimit). Pure: the caller reads the arguments, this function reads the number.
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

// TruncationNotice is the warning line of a cut listing (`msg.coupure.list_truncated`): it names the
// numbers and the option that lists everything. The wording lives here so every listing says it the
// same way.
func TruncationNotice(shown int, info TruncationInfo) string {
	return "showing " + strconv.Itoa(shown) + " of " + strconv.Itoa(info.Total) +
		", use --limit N (--limit 0: all)"
}
