package core

// Asked beyond the cap when some mails may be left out, so a short answer says nothing about them.
const sealedSearchMargin = 50

func SourceSearchAsk(limit int, mayLeaveOut bool) int {
	if mayLeaveOut && limit > 0 {
		return limit + sealedSearchMargin
	}
	return limit
}
