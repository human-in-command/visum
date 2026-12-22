// Which stored notes chat a notes line goes to when one reference answers on several accounts, and how the body of that
// line is rendered for the connector that carries it: the chat's HTML for an HTML connector (Microsoft 365, unchanged),
// the marked plain text for a plain-text one, which takes no HTML. It exists because the line used to follow the first
// configured account's connector, so a Microsoft 365 account configured after another lost its notes chat. Pure: the
// caller hands the stored candidates and the connector's declaration; nothing here reads a database or a connector.

package core

import (
	"cmp"
	"strings"
)

// NotesTargetCandidate is one stored notes chat that answers to the reference.
type NotesTargetCandidate struct {
	System   string // the connector of the channel
	Account  string // the account slug of the channel, "" when it has none or the account is gone
	Active   bool   // the account is configured and active
	Declared bool   // the account's own chats_notes lists the reference
}

// PickNotesTarget chooses the candidate a notes line goes to. The channels of configured, active accounts come first:
// among them the one whose account declares the reference decides, and two undecided active accounts are a configuration
// error naming them. Without any such account (a line of an account removed or deactivated, or of no account at all), the
// first stored channel is used, without error. It answers -1 when there is no candidate.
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

// NotesLineBody renders the body of one notes line for its connector: the marked HTML of the chat for an HTML connector,
// the marked plain text for a plain-text one. It answers whether the body is HTML.
func NotesLineBody(plainText bool, text string) (string, bool) {
	if plainText {
		return ApplyMark(text, MarkMarquee, nil), false
	}
	return MessageHTML(text, MarkMarquee, ""), true
}
