// Pure unit tests of the rule readers (ported from the rule cases of the Python suite): activity,
// context matching, the precision order, the shown set, the ones still to sort, ancestry, and the
// approval requirement.
package core

import "testing"

const ruleTestNow = "2026-11-25T10:00:00Z"

func storedRuleFixture(id int64, moments []string, targets RuleTargetSet) StoredRule {
	return StoredRule{ID: id, Text: "fixture rule", Moments: moments, Targets: targets, Source: RuleSourceInferred}
}

func TestRuleIsActiveEndsAndWithdrawal(t *testing.T) {
	rule := storedRuleFixture(1, []string{"writing"}, RuleTargetSet{})
	if !RuleIsActive(rule, ruleTestNow) {
		t.Fatal("a standing rule is active")
	}
	rule.EndsAt = ruleTestNow
	if RuleIsActive(rule, ruleTestNow) {
		t.Fatal("a rule at its end instant no longer stands (fin_le <= now)")
	}
	rule.EndsAt = "2026-11-26T10:00:00Z"
	rule.WithdrawnAt = "2026-11-20T10:00:00Z"
	if RuleIsActive(rule, ruleTestNow) {
		t.Fatal("a withdrawn rule never stands")
	}
}

func TestRuleConcernsTouchesAndGeneral(t *testing.T) {
	context := RuleTargetSet{Person: []int64{2}, Topic: []int64{7}}
	general := storedRuleFixture(1, []string{"writing"}, RuleTargetSet{})
	if !RuleIsGeneral(general) || !RuleConcerns(general, context) || RuleTouches(general, context) {
		t.Fatal("a general rule concerns everything and touches nothing")
	}
	oneAxis := storedRuleFixture(2, []string{"writing"}, RuleTargetSet{Person: []int64{2}})
	if !RuleConcerns(oneAxis, context) || !RuleTouches(oneAxis, context) {
		t.Fatal("one filled axis met by the context concerns and touches")
	}
	twoAxes := storedRuleFixture(3, []string{"writing"}, RuleTargetSet{Person: []int64{2}, Topic: []int64{9}})
	if RuleConcerns(twoAxes, context) || !RuleTouches(twoAxes, context) {
		t.Fatal("every filled axis must meet for concerns; one meeting is enough to touch")
	}
	typed := storedRuleFixture(4, []string{"writing"}, RuleTargetSet{ConversationType: []string{"chat_1a1"}})
	if !RuleConcerns(typed, RuleTargetSet{ConversationType: []string{"chat_1a1", "notes"}}) {
		t.Fatal("the conversation-type axis compares texts")
	}
}

func TestSortRulesPrecisionOrder(t *testing.T) {
	generalRanked := storedRuleFixture(1, []string{"writing"}, RuleTargetSet{})
	generalRanked.Rank = ptr(int64(5))
	personRule := storedRuleFixture(2, []string{"writing"}, RuleTargetSet{Person: []int64{1}})
	twoAxes := storedRuleFixture(3, []string{"writing"}, RuleTargetSet{Person: []int64{1}, Topic: []int64{1}})
	channelRule := storedRuleFixture(4, []string{"writing"}, RuleTargetSet{Discussion: []int64{1}})
	newerPerson := storedRuleFixture(5, []string{"writing"}, RuleTargetSet{Person: []int64{1}})
	sorted := SortRulesPrecision([]StoredRule{generalRanked, personRule, twoAxes, channelRule, newerPerson})
	want := []int64{3, 4, 5, 2, 1}
	for i, id := range want {
		if sorted[i].ID != id {
			t.Fatalf("precision order: got %v want %v", idsOf(sorted), want)
		}
	}
	// A ranked general rule still loses to any targeted one, and ties inside one axis by rank then age.
	generalUnranked := storedRuleFixture(6, []string{"writing"}, RuleTargetSet{})
	generalFirst := storedRuleFixture(7, []string{"writing"}, RuleTargetSet{})
	generalFirst.Rank = ptr(int64(9))
	ordered := SortRulesPrecision([]StoredRule{generalUnranked, generalFirst})
	if ordered[0].ID != 7 {
		t.Fatalf("a ranked rule comes before an unranked one at equal shape: %v", idsOf(ordered))
	}
}

func idsOf(rules []StoredRule) []int64 {
	ids := make([]int64, 0, len(rules))
	for _, rule := range rules {
		ids = append(ids, rule.ID)
	}
	return ids
}

func TestFilterRulesForMomentAndSplitGeneral(t *testing.T) {
	now := ruleTestNow
	attached := storedRuleFixture(1, []string{"writing", "closing"}, RuleTargetSet{Person: []int64{1}})
	general := storedRuleFixture(2, []string{"writing"}, RuleTargetSet{})
	toSort := storedRuleFixture(3, []string{"writing"}, RuleTargetSet{})
	toSort.ToSort = true
	ended := storedRuleFixture(4, []string{"writing"}, RuleTargetSet{})
	ended.EndsAt = "2026-01-01T00:00:00Z"
	rules := []StoredRule{attached, general, toSort, ended}
	found := FilterRulesForMoment(rules, "writing", RuleTargetSet{Person: []int64{1}}, now)
	if len(found) != 2 {
		t.Fatalf("the moment filter keeps attached and general, drops to-sort and ended: %v", idsOf(found))
	}
	pairs := []RuleMoment{{Rule: attached, Moment: "writing"}, {Rule: general, Moment: "writing"}}
	contextual, generalIDs := SplitGeneralRules(pairs)
	if len(contextual) != 1 || len(generalIDs) != 1 || generalIDs[0] != 2 {
		t.Fatalf("the split keeps each side: %v %v", contextual, generalIDs)
	}
}

func TestRulesToShowCapsGeneralPerMomentAndShowsOnce(t *testing.T) {
	context := RuleTargetSet{Person: []int64{1}}
	attached := storedRuleFixture(1, []string{"writing", "closing"}, RuleTargetSet{Person: []int64{1}})
	generalBoth := storedRuleFixture(2, []string{"writing", "closing"}, RuleTargetSet{})
	generalWriting3 := storedRuleFixture(3, []string{"writing"}, RuleTargetSet{})
	generalWriting4 := storedRuleFixture(4, []string{"writing"}, RuleTargetSet{})
	rules := []StoredRule{attached, generalBoth, generalWriting3, generalWriting4}
	shown, leftOut := RulesToShow(rules, []string{"writing", "closing"}, context, ruleTestNow, 1)
	seen := map[int64]int{}
	for _, pair := range shown {
		seen[pair.Rule.ID]++
	}
	// The precision order puts the newest general rule first at equal shape, so rule 4 takes the
	// single writing place; rule 2 is taken at closing; rule 3 is left out at writing.
	if seen[1] != 1 || seen[4] != 1 || seen[2] != 1 || seen[3] != 0 {
		t.Fatalf("attached always, one general per moment, each once: %v", seen)
	}
	if leftOut["writing"] != 1 {
		t.Fatalf("the general rule left out is counted: %v", leftOut)
	}
	for _, pair := range shown {
		if pair.Rule.ID == 2 && pair.Moment != "closing" {
			t.Fatalf("a general rule shows for the first moment that chose it: %+v", pair)
		}
	}
}

func TestRulesToSortForWritingDecisionsAndLessonsCap(t *testing.T) {
	context := RuleTargetSet{Person: []int64{1}}
	decision := storedRuleFixture(1, nil, RuleTargetSet{Person: []int64{1}})
	decision.ToSort = true
	decision.OriginTable = "decision"
	toneLesson := storedRuleFixture(2, nil, RuleTargetSet{Topic: []int64{9}})
	toneLesson.ToSort = true
	toneLesson.OriginTable = "lecon"
	toneLesson.Category = "ton"
	otherLesson := storedRuleFixture(3, nil, RuleTargetSet{Topic: []int64{9}})
	otherLesson.ToSort = true
	otherLesson.OriginTable = "lecon"
	otherLesson.Category = "procedure"
	lessons := []StoredRule{}
	for i := 0; i < 12; i++ {
		lesson := storedRuleFixture(int64(10+i), nil, RuleTargetSet{Person: []int64{1}})
		lesson.ToSort = true
		lesson.OriginTable = "lecon"
		lessons = append(lessons, lesson)
	}
	rules := append([]StoredRule{decision, toneLesson, otherLesson}, lessons...)
	got, leftOut := RulesToSortForWriting(rules, context, ruleTestNow)
	// Python: decisions (in pending order) + lessons[:10]; pending is newest-first overall, so the
	// twelve touching lessons and the tone lesson make thirteen, three past the cap.
	if len(got) == 0 || got[0].ID != 1 {
		t.Fatalf("decisions stand first: %v", idsOf(got))
	}
	if leftOut != 3 {
		t.Fatalf("lessons past the cap are counted: got %d (%v)", leftOut, idsOf(got))
	}
	for _, rule := range got {
		if rule.ID == 3 {
			t.Fatal("an untouched non-tone lesson is not carried into a pre-flight")
		}
	}
}

func TestWelcomeRulesAndRulesForContext(t *testing.T) {
	resuming := storedRuleFixture(1, []string{"resuming"}, RuleTargetSet{Person: []int64{9}})
	relationDecision := storedRuleFixture(2, nil, RuleTargetSet{Person: []int64{1}})
	relationDecision.ToSort = true
	relationDecision.OriginTable = "decision"
	relationDecision.Category = "relation"
	plainToSort := storedRuleFixture(3, nil, RuleTargetSet{})
	plainToSort.ToSort = true
	plainLesson := storedRuleFixture(4, nil, RuleTargetSet{Person: []int64{1}})
	plainLesson.ToSort = true
	plainLesson.OriginTable = "lecon"
	rules := []StoredRule{resuming, relationDecision, plainToSort, plainLesson}
	welcome := WelcomeRules(rules, ruleTestNow)
	if len(welcome) != 3 || welcome[0].ID != 1 || welcome[1].ID != 3 {
		t.Fatalf("welcome: resuming first, then to-sort except relation decisions: %v", idsOf(welcome))
	}
	forContext := RulesForContext(rules, RuleTargetSet{Person: []int64{1}}, ruleTestNow)
	for _, rule := range forContext {
		if rule.ID == 4 {
			t.Fatal("lessons still to sort stay out of the context read")
		}
	}
}

func TestSameTargetRulesApprovalWordsAndAncestry(t *testing.T) {
	stated := storedRuleFixture(1, []string{"writing"}, RuleTargetSet{Person: []int64{1}})
	stated.Source = RuleSourceOwnerStated
	if !RuleRequiresApproval(stated) {
		t.Fatal("a rule the owner stated takes approval to reword")
	}
	if RuleRequiresApproval(storedRuleFixture(2, nil, RuleTargetSet{})) {
		t.Fatal("an inferred rule is free to attach")
	}
	same := storedRuleFixture(3, []string{"closing", "writing"}, RuleTargetSet{Person: []int64{1, 1}})
	noise := storedRuleFixture(4, []string{"writing"}, RuleTargetSet{Person: []int64{2}})
	got := SameTargetRules([]StoredRule{stated, same, noise}, RuleTargetSet{Person: []int64{1}}, []string{"writing"}, ruleTestNow)
	if len(got) != 2 {
		t.Fatalf("exactly the same targets with a common moment: %v", idsOf(got))
	}
	if RuleWords("one  two\nthree") != 3 || RuleWords("") != 0 {
		t.Fatal("word counting splits on whitespace runs")
	}
	// Ancestry: 3 replaced by 2 replaced by 1; a loop link stops the walk.
	oldest := storedRuleFixture(10, nil, RuleTargetSet{})
	middle := storedRuleFixture(11, nil, RuleTargetSet{})
	middle.ReplacedByID = ptr(int64(12))
	newest := storedRuleFixture(12, nil, RuleTargetSet{})
	oldest.ReplacedByID = ptr(int64(11))
	loop := storedRuleFixture(13, nil, RuleTargetSet{})
	loop.ReplacedByID = ptr(int64(13))
	nodes := RuleAncestry(12, []StoredRule{oldest, middle, newest, loop})
	if len(nodes) != 1 || nodes[0].Rule.ID != 11 || len(nodes[0].Replaced) != 1 || nodes[0].Replaced[0].Rule.ID != 10 {
		t.Fatalf("ancestry nests to the first words: %+v", nodes)
	}
	if loopNodes := RuleAncestry(13, []StoredRule{loop}); len(loopNodes) != 0 {
		t.Fatalf("a self loop stops: %+v", loopNodes)
	}
}
