// An old "X:teams" account row (#846) can sit next to the real account, and nothing collects it: it is folded.

package core

import "strings"

type AccountRow struct {
	ID       int64
	SpaceID  int64
	Provider string
	Active   bool
}

// Into is 0 when none or several accounts could take it: the row is then only deactivated.
type AccountFold struct {
	From int64
	Into int64
}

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
