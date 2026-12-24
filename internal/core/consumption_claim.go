// The claim on a message is weighed again when a pre-flight is used, whatever command uses it (#796).

package core

import (
	"slices"
	"time"
)

func ConsumedMessageIDs(ids ...*int64) []int64 {
	var out []int64
	for _, id := range ids {
		if id != nil && !slices.Contains(out, *id) {
			out = append(out, *id)
		}
	}
	return out
}

// found 0: the presented key names no active key, so the call holds nobody's claim.
func ClaimKeyID(authenticated int64, presented bool, found int64) int64 {
	switch {
	case authenticated != 0:
		return authenticated
	case !presented:
		return 0
	case found == 0:
		return -1
	default:
		return found
	}
}

func ClaimHeldRefusal(messageID int64, claim MessageClaim, loc *time.Location, tr *Translator) *RefusalsError {
	holder := claim.Label
	if holder == "" {
		holder = tr.T("msg.message_claim.keyless")
	}
	params := []Param{IntParam("id", messageID), StringParam("holder", holder),
		StringParam("until", claim.ExpiresAt.In(loc).Format("2006-01-02 15:04"))}
	fix := tr.T("msg.message_claim.held_fix", params...)
	return &RefusalsError{Refusals: []Refusal{{
		Code: CodeMessageClaimed, Reason: tr.T("msg.message_claim.held", params...), Fix: &fix,
	}}}
}
