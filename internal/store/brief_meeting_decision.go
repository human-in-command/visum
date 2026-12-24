package store

import (
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func briefMeetingDecisionOf(decision *core.AgendaDecision, loc *time.Location) *BriefMeetingDecisionLine {
	if decision == nil {
		return nil
	}
	return &BriefMeetingDecisionLine{ID: decision.ID, Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason, SinceLocal: localPtr(decision.ValidFrom, loc), Scope: decisionScopeOf(*decision)}
}
