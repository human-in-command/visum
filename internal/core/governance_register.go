// The decision log as pure readings (ported from the register part of
// `assistant/noyau/regles.py` and the draft note of `assistant/services_brouillon.py`): the
// verdict of a judgment, the accuracy figure of a summary, and the note that says a draft was
// overtaken by a later answer. Rows in, values out; nothing is stored here.

package core

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Stored owner answers and verdicts, shared with the Python schema byte for byte.
const (
	AnswerValidatedAsIs = "valide_tel_quel"  //nolint:misspell // stored answer shared with Python
	AnswerCorrected     = "corrige"          //nolint:misspell // stored answer shared with Python
	AnswerRefused       = "refuse"           //nolint:misspell // stored answer shared with Python
	AnswerNoFollowUp    = "sans_suite"       //nolint:misspell // stored answer shared with Python
	VerdictRight        = "juste"            //nolint:misspell // stored verdict shared with Python
	VerdictTooCautious  = "a_tort_prudent"   //nolint:misspell // stored verdict shared with Python
	VerdictTooBold      = "a_tort_audacieux" //nolint:misspell // stored verdict shared with Python
	VerdictToObserve    = "a_constater"      //nolint:misspell // stored verdict shared with Python
)

// RegisterVerdict judges an automatic-send judgment ("yes" or "no", stored as its French
// twin words) by the owner's answer: right, wrong for being too cautious, wrong for being
// too bold, or only to observe when nothing can be judged.
func RegisterVerdict(autoJudgment, answer string) string {
	judged := ""
	switch {
	case strings.EqualFold(autoJudgment, "oui"):
		judged = "oui"
	case strings.EqualFold(autoJudgment, "non"):
		judged = "non"
	}
	if answer == AnswerNoFollowUp || judged == "" ||
		(answer != AnswerValidatedAsIs && answer != AnswerCorrected && answer != AnswerRefused) { //nolint:misspell // stored answers shared with Python
		return VerdictToObserve
	}
	if answer == AnswerValidatedAsIs {
		if judged == "oui" {
			return VerdictRight
		}
		return VerdictTooCautious
	}
	if judged == "oui" {
		return VerdictTooBold
	}
	return VerdictRight
}

// RegisterAccuracy is the accuracy of a summary line: right over judged, rounded to two
// decimals the way Python rounds, or nil when nothing was judged.
func RegisterAccuracy(right, tooCautious, tooBold int64) *float64 {
	total := right + tooCautious + tooBold
	if total <= 0 {
		return nil
	}
	v := math.RoundToEven(float64(right)/float64(total)*100) / 100
	return &v
}

// DraftReply is one later answer in a conversation: who wrote it, and when (UTC ISO).
type DraftReply struct {
	By string
	At string
}

// LatestDraftReply answers the latest reply written after a draft, or false when none was.
func LatestDraftReply(replies []DraftReply, draftCreatedAt string) (DraftReply, bool) {
	var best DraftReply
	found := false
	for _, r := range replies {
		if r.At <= draftCreatedAt {
			continue
		}
		if !found || r.At > best.At {
			best, found = r, true
		}
	}
	return best, found
}

// DraftAnnotationNote is the line that says a draft was overtaken by a later answer, in a
// group without concluding, elsewhere as a draft to put away. The instant renders locally.
func DraftAnnotationNote(proposalID int64, channelType string, reply DraftReply, loc *time.Location) string {
	by := reply.By
	if by == "titulaire" { //nolint:misspell // stored sender shared with Python
		by = "owner"
	}
	when := reply.At
	if parsed, err := ParseUTC(reply.At); err == nil {
		when = LocalISO(parsed, loc)
	}
	if channelType == "chat_groupe" || channelType == "canal_equipe" {
		return fmt.Sprintf("someone answered for the owner in this group after draft %d (%s, %s). If it is no longer wanted: `visum proposal drop %d`",
			proposalID, by, when, proposalID)
	}
	return fmt.Sprintf("draft %d is older than the last answer (%s, %s). To put it away: `visum proposal drop %d`",
		proposalID, by, when, proposalID)
}
