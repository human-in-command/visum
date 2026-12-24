package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// The four converted rules are exactly the old silences, each mute and none holding for an ordinary message.
func TestFollowDefaultRules(t *testing.T) {
	rules := followDefaultRules()
	if len(rules) != 4 {
		t.Fatalf("got %d rules", len(rules))
	}
	ordinary := core.FollowFacts{
		core.FactNature: {core.FollowText(core.NatureHuman)}, core.FactKnown: {core.FollowBool(true)},
		core.FactOwnerRole: {core.FollowText("cc")}, core.FactSourceClass: {core.FollowText(core.SourceClassOther)},
		core.FactOwnerParticipates: {core.FollowBool(false)},
	}
	for _, rule := range rules {
		if rule.Level != "mute" || rule.When.Holds(ordinary) {
			t.Errorf("unexpected rule: %+v", rule)
		}
		if columns := core.FollowRuleColumns(rule); columns.Axis != "qualifier" {
			t.Errorf("axis %q", columns.Axis)
		}
	}
}

func TestMutedCounts(t *testing.T) {
	id := int64(3)
	at := func(created, cause string) TriagePair {
		return TriagePair{
			Message: TriageRow{CreatedAt: &created},
			State: core.ProcessingState{State: core.StateInformational, Cause: cause,
				Rule: &core.TriageRuleLabel{ID: &id}},
		}
	}
	got := mutedCounts([]TriagePair{
		at("2026-12-24T10:00:00Z", "mute"), at("2026-12-24T11:00:00Z", "mute"),
		at("2026-12-23T10:00:00Z", "mute"), at("2026-12-24T12:00:00Z", "notification_echo"),
	}, "2026-12-24T09:00:00Z")
	if len(got) != 1 || got[0].RuleID != 3 || got[0].Messages != 2 {
		t.Fatalf("got %+v", got)
	}
}
