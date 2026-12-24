// Rows in, values out: nothing is stored here.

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
	VerdictTooBold      = "a_tort_audacieux" //nolint:misspell // stored verdict shared with Python
	VerdictToObserve    = "a_constater"      //nolint:misspell // stored verdict shared with Python
)

// A draft validated unchanged is right whatever the judgment: asking was not an error (#833).
func RegisterVerdict(autoJudgment, answer string) string {
	bold := strings.EqualFold(autoJudgment, "oui")
	if !bold && !strings.EqualFold(autoJudgment, "non") {
		return VerdictToObserve
	}
	switch answer {
	case AnswerValidatedAsIs:
		return VerdictRight
	case AnswerCorrected, AnswerRefused: //nolint:misspell // stored answers shared with Python
		if bold {
			return VerdictTooBold
		}
		return VerdictRight
	}
	return VerdictToObserve
}

// nil when nothing was judged. Rounded to two decimals as Python rounds.
func RegisterAccuracy(right, tooBold int64) *float64 {
	total := right + tooBold
	if total <= 0 {
		return nil
	}
	v := math.RoundToEven(float64(right)/float64(total)*100) / 100
	return &v
}

type DraftReply struct {
	By string
	At string
}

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
