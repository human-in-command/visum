// A notes line follows the account that declares its reference: following the first configured account
// once lost a Microsoft 365 account's notes chat.

package core

import (
	"cmp"
	"strings"
)

type NotesTargetCandidate struct {
	System   string
	Account  string // "" when the channel has no account, or the account is gone
	Active   bool
	Declared bool
}

// A line of a removed or deactivated account falls back to the first stored channel, without error.
// -1 when there is no candidate.
func PickNotesTarget(ref string, candidates []NotesTargetCandidate, tr *Translator) (int, error) {
	active := []int{}
	for i, candidate := range candidates {
		if candidate.Active {
			active = append(active, i)
		}
	}
	if len(active) == 0 {
		if len(candidates) == 0 {
			return -1, nil
		}
		return 0, nil
	}
	chosen, declared := -1, 0
	for _, i := range active {
		if candidates[i].Declared {
			chosen = i
			declared++
		}
	}
	if declared == 1 {
		return chosen, nil
	}
	if len(active) == 1 {
		return active[0], nil
	}
	names := make([]string, len(active))
	for j, i := range active {
		names[j] = cmp.Or(candidates[i].Account, "-") + " (" + candidates[i].System + ")"
	}
	return -1, &AppError{Code: codeConfigInvalid, Reason: tr.T("erreur.notes.cible_ambigue",
		StringParam("ref", ref), StringParam("comptes", strings.Join(names, ", ")))}
}

func NotesLineBody(plainText bool, text string) (string, bool) {
	if plainText {
		return ApplyMark(text, MarkMarquee, nil), false
	}
	return MessageHTML(text, MarkMarquee, ""), true
}
