// The standing decision shown by `brief --meeting`.
package store

import (
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// briefMeetingDecisionOf renders the standing decision of the meeting event (`_resume_decision`).
func briefMeetingDecisionOf(decision *core.AgendaDecision, loc *time.Location) *BriefMeetingDecisionLine {
	if decision == nil {
		return nil
	}
	return &BriefMeetingDecisionLine{ID: decision.ID, Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason, SinceLocal: localPtr(decision.ValidFrom, loc), Scope: decisionScopeOf(*decision)}
}
