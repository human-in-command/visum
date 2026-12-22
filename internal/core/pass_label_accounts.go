// Which real account an old account row named after a chat pass ("m365:teams") folds into (#846). The first
// multi-account migration could create such a row next to the real account; nothing collects it. Pure: the migration
// reads the rows and applies the folds.

package core

import "strings"

// AccountRow is one account row, as the fold of the pass-label rows reads it.
type AccountRow struct {
	ID       int64
	SpaceID  int64
	Provider string
	Active   bool
}

// AccountFold is one active pass-label row to deactivate. Into is the account that takes what points to it, 0 when
// none or several could: the row is then only deactivated.
type AccountFold struct {
	From int64
	Into int64
}

// PassLabelAccountFolds pairs every active row named "X:teams" with the one active account of connector X in the same
// space, in the order of the rows.
func PassLabelAccountFolds(accounts []AccountRow) []AccountFold {
	folds := []AccountFold{}
	for _, row := range accounts {
		if !row.Active || !IsPassLabel(row.Provider) {
			continue
		}
		connector := strings.TrimSuffix(row.Provider, teamsLabelSuffix)
		matches := []int64{}
		for _, other := range accounts {
			if other.Active && other.SpaceID == row.SpaceID && other.Provider == connector {
				matches = append(matches, other.ID)
			}
		}
		fold := AccountFold{From: row.ID}
		if len(matches) == 1 {
			fold.Into = matches[0]
		}
		folds = append(folds, fold)
	}
	return folds
}
