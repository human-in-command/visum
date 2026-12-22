// The claim on a message is weighed again when a pre-flight is used (#796), whatever command uses it. Pure: the ids
// and the claim arrive with the call.

package core

import (
	"slices"
	"time"
)

// ConsumedMessageIDs are the messages named by what a use of a pre-flight writes, each once: the message of the
// pre-flight, of the send and of its proposal.
func ConsumedMessageIDs(ids ...*int64) []int64 {
	var out []int64
	for _, id := range ids {
		if id != nil && !slices.Contains(out, *id) {
			out = append(out, *id)
		}
	}
	return out
}

// ClaimKeyID is the key a call is for a claim: the authenticated one, else the one presented (found: its id, 0 when
// it names no active key, then nobody's claim is this call's), else 0, a call without a key.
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

// ClaimHeldRefusal is the `message_claimed` refusal: its reason and its fix name the holder and the expiry, in loc.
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
