// How many mails a source search asks its provider for.

package core

// sealedSearchMargin is what a search asks for beyond its cap when some mails may be left out, so that the answer
// still fills it and a short one says nothing about them.
const sealedSearchMargin = 50

// SourceSearchAsk is the number of mails to ask a provider for, for a search capped at limit. The hits are cut back
// to limit after the reads.
func SourceSearchAsk(limit int, mayLeaveOut bool) int {
	if mayLeaveOut && limit > 0 {
		return limit + sealedSearchMargin
	}
	return limit
}
