// Pure unit tests of the rule signals (ported from the rule-signals cases of the Python suite): a rule
// in order says nothing, the ones still to sort give their number only, never-shown, misfollowed,
// pointless, ended, too many, duplicates, corrections without follow-up, and the shown-once notice.
package core

import (
	"strings"
	"testing"
)

func ruleSignalKeysOfKind(signals []LearningSignal, kind string) []LearningSignal {
	out := []LearningSignal{}
	for _, signal := range signals {
		if LearningSignalKind(signal.Key) == kind {
			out = append(out, signal)
		}
	}
	return out
}

func statedRule(id int64, targets RuleTargetSet) StoredRule {
	rule := storedRuleFixture(id, []string{"writing"}, targets)
	rule.Source = RuleSourceOwnerStated
	rule.CreatedAt = "2026-11-01T10:00:00Z"
	return rule
}

func TestRuleSignalsInOrderSayNothing(t *testing.T) {
	tr := mustTranslator(t, "en")
	rule := statedRule(1, RuleTargetSet{Person: []int64{1}})
	signals := DetectRuleSignals([]StoredRule{rule}, learningTestNow, RuleSignalFacts{}, parisZone(t), tr)
	if len(signals) != 0 {
		t.Fatalf("a rule in order says nothing: %v", learningSignalKeys(signals))
	}
}

func TestRuleSignalsToSortGiveTheirNumberOnly(t *testing.T) {
	tr := mustTranslator(t, "en")
	pending := statedRule(1, RuleTargetSet{Person: []int64{1}})
	pending.ToSort = true
	pending.Source = RuleSourceInferred
	signals := DetectRuleSignals([]StoredRule{pending}, learningTestNow, RuleSignalFacts{}, parisZone(t), tr)
	if len(signals) != 1 || signals[0].Key != "rule:to_sort:all" {
		t.Fatalf("only the count is said: %v", learningSignalKeys(signals))
	}
	if signals[0].Score != RuleSignalScores["to_sort"] {
		t.Fatalf("score: %+v", signals[0])
	}
}

func TestRuleSignalsNeverShownNeedsOldTraceAndItsMoment(t *testing.T) {
	tr := mustTranslator(t, "en")
	rule := statedRule(1, RuleTargetSet{Person: []int64{1}})
	rule.CreatedAt = "2026-10-01T10:00:00Z"
	facts := RuleSignalFacts{Spans: []RuleShownSpan{
		{RuleID: 9, Moment: "writing", Start: "2026-10-01T10:00:00Z", End: "2026-11-20T10:00:00Z"},
	}}
	signals := DetectRuleSignals([]StoredRule{rule}, learningTestNow, facts, parisZone(t), tr)
	if len(ruleSignalKeysOfKind(signals, "rule:unused")) != 1 {
		t.Fatalf("never shown with an old trace at its moment: %v", learningSignalKeys(signals))
	}
	// A trace whose moment never came up says nothing.
	other := RuleSignalFacts{Spans: []RuleShownSpan{
		{RuleID: 9, Moment: "closing", Start: "2026-10-01T10:00:00Z", End: "2026-11-20T10:00:00Z"},
	}}
	signals = DetectRuleSignals([]StoredRule{rule}, learningTestNow, other, parisZone(t), tr)
	if len(ruleSignalKeysOfKind(signals, "rule:unused")) != 0 {
		t.Fatalf("no showing at its moment, no unused signal: %v", learningSignalKeys(signals))
	}
	// Attached recently: the clock restarts at the attachment.
	recent := RuleSignalFacts{
		Spans:      facts.Spans,
		AttachedAt: map[int64]string{1: "2026-11-24T10:00:00Z"},
	}
	signals = DetectRuleSignals([]StoredRule{rule}, learningTestNow, recent, parisZone(t), tr)
	if len(ruleSignalKeysOfKind(signals, "rule:unused")) != 0 {
		t.Fatalf("recently attached is not unused: %v", learningSignalKeys(signals))
	}
}

func TestRuleSignalsMisfollowedLeavesGeneralAlone(t *testing.T) {
	tr := mustTranslator(t, "en")
	targeted := statedRule(1, RuleTargetSet{Person: []int64{1}})
	general := statedRule(2, RuleTargetSet{})
	facts := RuleSignalFacts{Misfollowed: map[int64]int{1: 3, 2: 5}}
	signals := DetectRuleSignals([]StoredRule{targeted, general}, learningTestNow, facts, parisZone(t), tr)
	misfollowed := ruleSignalKeysOfKind(signals, "rule:misfollowed")
	if len(misfollowed) != 1 || misfollowed[0].Target.RuleID == nil || *misfollowed[0].Target.RuleID != 1 {
		t.Fatalf("only the targeted rule is misfollowed: %v", learningSignalKeys(signals))
	}
	if misfollowed[0].Score != 80+3 {
		t.Fatalf("the count adds to the score: %+v", misfollowed[0])
	}
	one := RuleSignalFacts{Misfollowed: map[int64]int{1: 1}}
	if got := ruleSignalKeysOfKind(DetectRuleSignals([]StoredRule{targeted}, learningTestNow, one, parisZone(t), tr), "rule:misfollowed"); len(got) != 0 {
		t.Fatalf("one correction is not yet misfollowed: %v", learningSignalKeys(got))
	}
}

func TestRuleSignalsPointlessEndedUnconfirmedTooMany(t *testing.T) {
	tr := mustTranslator(t, "en")
	pointlessRule := statedRule(1, RuleTargetSet{Person: []int64{7}})
	facts := RuleSignalFacts{ArchivedPeople: []int64{7}}
	signals := DetectRuleSignals([]StoredRule{pointlessRule}, learningTestNow, facts, parisZone(t), tr)
	if len(ruleSignalKeysOfKind(signals, "rule:pointless")) != 1 {
		t.Fatalf("every person target archived: %v", learningSignalKeys(signals))
	}
	partially := RuleSignalFacts{ArchivedPeople: []int64{8}}
	pointlessRule.Targets.Person = []int64{7, 8}
	if got := ruleSignalKeysOfKind(DetectRuleSignals([]StoredRule{pointlessRule}, learningTestNow, partially, parisZone(t), tr), "rule:pointless"); len(got) != 0 {
		t.Fatalf("one person still there keeps the purpose: %v", learningSignalKeys(got))
	}
	ended := statedRule(2, RuleTargetSet{})
	ended.EndsAt = "2026-11-01T10:00:00Z"
	unconfirmed := statedRule(3, RuleTargetSet{})
	unconfirmed.Source = RuleSourceInferred
	signals = DetectRuleSignals([]StoredRule{ended, unconfirmed}, learningTestNow, RuleSignalFacts{}, parisZone(t), tr)
	if len(ruleSignalKeysOfKind(signals, "rule:ended")) != 1 {
		t.Fatalf("an ended rule signals: %v", learningSignalKeys(signals))
	}
	if len(ruleSignalKeysOfKind(signals, "rule:unconfirmed")) != 1 {
		t.Fatalf("an unconfirmed rule signals: %v", learningSignalKeys(signals))
	}
	// Too many general rules at one moment: eight at writing.
	many := []StoredRule{ended}
	for i := 0; i < 8; i++ {
		general := statedRule(int64(10+i), RuleTargetSet{})
		// ended is not active, so it does not count toward the eight in force.
		many = append(many, general)
	}
	signals = DetectRuleSignals(many, learningTestNow, RuleSignalFacts{}, parisZone(t), tr)
	tooMany := ruleSignalKeysOfKind(signals, "rule:too_many")
	if len(tooMany) != 1 || tooMany[0].Key != "rule:too_many:writing" {
		t.Fatalf("too many general rules at writing: %v", learningSignalKeys(signals))
	}
}

func TestRuleSignalsDuplicateNeedsCommonMoment(t *testing.T) {
	tr := mustTranslator(t, "en")
	first := statedRule(1, RuleTargetSet{Person: []int64{1}})
	second := statedRule(2, RuleTargetSet{Person: []int64{2}})
	otherMoment := statedRule(3, RuleTargetSet{Person: []int64{3}})
	otherMoment.Moments = []string{"closing"}
	facts := RuleSignalFacts{DuplicatePairs: []RuleDuplicatePair{
		{A: 2, B: 1, Similarity: 0.95},
		{A: 1, B: 3, Similarity: 0.99},
		{A: 1, B: 2, Similarity: 0.5},
	}}
	signals := DetectRuleSignals([]StoredRule{first, second, otherMoment}, learningTestNow, facts, parisZone(t), tr)
	duplicates := ruleSignalKeysOfKind(signals, "rule:duplicate")
	if len(duplicates) != 1 || duplicates[0].Key != "rule:duplicate:1-2" {
		t.Fatalf("only the close pair with a common moment: %v", learningSignalKeys(signals))
	}
	if duplicates[0].Target.RuleID == nil || *duplicates[0].Target.RuleID != 2 ||
		duplicates[0].Target.OtherRuleID == nil || *duplicates[0].Target.OtherRuleID != 1 {
		t.Fatalf("the duplicate target names both rules: %+v", duplicates[0].Target)
	}
	if !strings.Contains(duplicates[0].Title, "uncertain") {
		t.Fatalf("the duplicate title says it is uncertain: %s", duplicates[0].Title)
	}
}

func TestCorrectionsWithoutFollowUp(t *testing.T) {
	correction := RuleCorrection{ID: 5, At: "2026-11-24T10:00:00Z", Context: RuleTargetSet{Person: []int64{1}}}
	followed := []RuleWritten{{At: "2026-11-24T12:00:00Z", Targets: RuleTargetSet{Person: []int64{1}}}}
	if got := CorrectionsWithoutFollowUp([]RuleCorrection{correction}, followed, learningTestNow); len(got) != 0 {
		t.Fatalf("a note about the same people within a day follows it up: %+v", got)
	}
	general := []RuleWritten{{At: "2026-11-24T12:00:00Z", Targets: RuleTargetSet{}}}
	if got := CorrectionsWithoutFollowUp([]RuleCorrection{correction}, general, learningTestNow); len(got) != 0 {
		t.Fatalf("a general writing follows it up: %+v", got)
	}
	other := []RuleWritten{{At: "2026-11-24T12:00:00Z", Targets: RuleTargetSet{Person: []int64{2}}}}
	if got := CorrectionsWithoutFollowUp([]RuleCorrection{correction}, other, learningTestNow); len(got) != 1 {
		t.Fatalf("a writing about others does not: %+v", got)
	}
	late := []RuleWritten{{At: "2026-11-26T12:00:00Z", Targets: RuleTargetSet{Person: []int64{1}}}}
	if got := CorrectionsWithoutFollowUp([]RuleCorrection{correction}, late, learningTestNow); len(got) != 1 {
		t.Fatalf("a writing after the day does not: %+v", got)
	}
	// The detection carries it as a correction signal with no rule target.
	tr := mustTranslator(t, "en")
	signals := DetectRuleSignals(nil, learningTestNow, RuleSignalFacts{Corrections: []RuleCorrection{correction}}, parisZone(t), tr)
	correctionSignals := ruleSignalKeysOfKind(signals, "rule:correction")
	if len(correctionSignals) != 1 || correctionSignals[0].Target.RuleID != nil {
		t.Fatalf("correction signal: %v", learningSignalKeys(signals))
	}
}

func TestLearningRuleSignalToShowRules(t *testing.T) {
	misfollowed := LearningSignal{Key: "rule:misfollowed:1", Family: "rule", Score: 83,
		Target: LearningSignalTarget{RuleID: ptr(int64(1))}}
	endedSignal := LearningSignal{Key: "rule:ended:1", Family: "rule", Score: 60,
		Target: LearningSignalTarget{RuleID: ptr(int64(1))}}
	signals := []LearningSignal{endedSignal, misfollowed}
	got, ok := LearningRuleSignalToShow(signals, []int64{1}, nil, learningTestNow)
	if !ok || got.Key != "rule:misfollowed:1" {
		t.Fatalf("the best showable signal about a shown rule: %+v ok=%v", got, ok)
	}
	if _, ok := LearningRuleSignalToShow(signals, []int64{2}, nil, learningTestNow); ok {
		t.Fatal("a signal about a rule not shown is not shown")
	}
	recent := map[string]LearningSignalTracking{
		"rule:misfollowed:1": {State: "emis", IssuedAt: ptr(learningDaysAgo(2))},
	}
	if _, ok := LearningRuleSignalToShow(signals, []int64{1}, recent, learningTestNow); ok {
		t.Fatal("not twice within seven days")
	}
	ignored := map[string]LearningSignalTracking{
		"rule:misfollowed:1": {State: "ignore"},
	}
	if _, ok := LearningRuleSignalToShow(signals, []int64{1}, ignored, learningTestNow); ok {
		t.Fatal("an ignored signal is put aside (and ended is not showable)")
	}
	old := map[string]LearningSignalTracking{
		"rule:misfollowed:1": {State: "emis", IssuedAt: ptr(learningDaysAgo(9))},
	}
	if got, ok := LearningRuleSignalToShow(signals, []int64{1}, old, learningTestNow); !ok || got.Key != "rule:misfollowed:1" {
		t.Fatalf("shown once, it may show again after the window: %+v ok=%v", got, ok)
	}
}
