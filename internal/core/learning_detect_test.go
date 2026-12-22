// Pure unit tests of the learning detection and selection (ported from the apprentissage cases of
// the Python suite): technical topics and keys, people thresholds and families, free topics, cases,
// mandate candidates, masking, the cap, varying, and the proactive block.
package core

import "testing"

const learningTestNow = "2026-11-25T10:00:00Z"

func learningSignalKeys(signals []LearningSignal) []string {
	keys := make([]string, 0, len(signals))
	for _, signal := range signals {
		keys = append(keys, signal.Key)
	}
	return keys
}

func TestLearningTopicKeysAndFamilies(t *testing.T) {
	if !IsTechnicalTopic("agenda : repondre") || !IsTechnicalTopic("  Agenda: creer") || !IsTechnicalTopic("   ") {
		t.Fatal("technical topics are agenda notes and blanks")
	}
	if IsTechnicalTopic("durandal") {
		t.Fatal("a plain word is a topic")
	}
	if got := FreeTopicKey("  Acme Corp — Point IA "); got != "sujet:acme-corp-point-ia" { //nolint:misspell // fixture topic text
		t.Fatalf("free topic key: %s", got)
	}
	if family, ok := LearningFamilyFromKey("confiance:personne:12"); !ok || family != "confiance" {
		t.Fatalf("family of a trust key: %s %v", family, ok)
	}
	if family, ok := LearningFamilyFromKey("mandat:1:2:3"); !ok || family != "mandat" {
		t.Fatalf("family of a mandate key: %s %v", family, ok)
	}
	if _, ok := LearningFamilyFromKey("inconnu:1"); ok {
		t.Fatal("an unknown prefix names no family")
	}
	if _, ok := LearningFamilyFromKey("sansdeuxpoints"); ok {
		t.Fatal("a key without a colon names no family")
	}
	if got := LearningMandateKey(nil, ptr(int64(2)), nil); got != "mandat:0:2:0" {
		t.Fatalf("mandate key: %s", got)
	}
}

func TestDetectLearningPeopleThresholdsAndFamilies(t *testing.T) {
	tr := mustTranslator(t, "en")
	unqualified := "a_qualifier" //nolint:misspell // stored trust value, shared with Python
	medium := "moyenne"          //nolint:misspell // stored trust value, shared with Python
	high := "haute"              //nolint:misspell // stored trust value, shared with Python
	people := []LearningPerson{
		{ID: 1, Slug: "quiet-one", Name: "Quiet One", Messages: 4, Preflights: 2, Days: 2, Trust: &unqualified},
		{ID: 2, Slug: "active-two", Name: "Active Two", Messages: 5, Days: 3, Trust: &unqualified, StyleStatus: StyleValidationNone},
		{ID: 3, Slug: "active-three", Name: "Active Three", Messages: 1, Preflights: 3, Days: 2, Trust: &medium,
			FactCount: 2, AssumedFacts: []string{"style_ton"}, StyleStatus: StyleStatusProposed, StyleIDs: []int64{12}},
		{ID: 4, Slug: "settled-four", Name: "Settled Four", Messages: 20, Preflights: 5, Days: 8, Trust: &high,
			FactCount: 3, StyleStatus: StyleStatusValidated},
	}
	signals := DetectLearningPeople(people, LearningWindowDays, LearningPersonMessageThreshold, LearningPersonPreflightThreshold, tr)
	want := map[string]bool{
		"confiance:personne:2": true, "fiche:personne:2": true, "style:personne:2": true,
		"fiche:personne:3": true, "style:personne:3": true,
	}
	if len(signals) != len(want) {
		t.Fatalf("signals: %v", learningSignalKeys(signals))
	}
	byKey := map[string]LearningSignal{}
	for _, signal := range signals {
		if !want[signal.Key] {
			t.Fatalf("unexpected signal %s", signal.Key)
		}
		byKey[signal.Key] = signal
	}
	if byKey["fiche:personne:3"].Score != 1+9+10 {
		t.Fatalf("assumed facts raise the score: %+v", byKey["fiche:personne:3"])
	}
	if byKey["style:personne:3"].Score != 1+9+5 {
		t.Fatalf("a proposed style raises the score: %+v", byKey["style:personne:3"])
	}
	if byKey["confiance:personne:2"].Target.PersonID == nil || *byKey["confiance:personne:2"].Target.PersonID != 2 {
		t.Fatalf("the target names the person: %+v", byKey["confiance:personne:2"].Target)
	}
}

func TestDetectLearningTopics(t *testing.T) {
	tr := mustTranslator(t, "en")
	items := []LearningFreeTopic{
		{Text: "agenda : repondre", Day: "2026-11-20"},
		{Text: "agenda : repondre", Day: "2026-11-21"},
		{Text: "agenda : repondre", Day: "2026-11-22"},
		{Text: "ponctuel", Day: "2026-11-20"},
		{Text: "ponctuel", Day: "2026-11-20"},
		{Text: "ponctuel", Day: "2026-11-20"},
		{Text: "Projet Boreal", Day: "2026-11-20"},
		{Text: "projet boreal", Day: "2026-11-21"},
		{Text: "projet boreal", Day: "2026-11-22"},
		{Text: "Lacroix", Day: "2026-11-20"},
		{Text: "lacroix", Day: "2026-11-20"},
		{Text: "LACROIX", Day: "2026-11-24"},
	}
	signals := DetectLearningTopics(items, []string{"projet-boreal"}, LearningWindowDays,
		LearningTopicPreflightThreshold, LearningTopicDayThreshold, tr)
	if len(signals) != 1 || signals[0].Key != "sujet:lacroix" {
		t.Fatalf("only the recurring unknown topic signals: %v", learningSignalKeys(signals))
	}
	if signals[0].Metrics.Preflights == nil || *signals[0].Metrics.Preflights != 3 ||
		signals[0].Metrics.Days == nil || *signals[0].Metrics.Days != 2 {
		t.Fatalf("metrics: %+v", signals[0].Metrics)
	}
}

func learningDaysAgo(days int) string {
	text, err := LearningUntil(learningTestNow, -days)
	if err != nil {
		panic(err)
	}
	return text
}

func TestDetectLearningCases(t *testing.T) {
	tr := mustTranslator(t, "en")
	cases := []LearningCase{
		{ID: 1, Title: "Overdue one", State: "ouvert", Deadline: learningDaysAgo(5), LastActivity: learningDaysAgo(2)},
		{ID: 2, Title: "Dormant one", State: "attente_tiers", LastActivity: learningDaysAgo(35)}, //nolint:misspell // stored case state, shared with Python
		{ID: 3, Title: "Active one", State: "ouvert", Deadline: learningDaysAgo(-10), LastActivity: learningDaysAgo(3)},
		{ID: 4, Title: "Closed one", State: "clos", Deadline: learningDaysAgo(20), LastActivity: learningDaysAgo(50)},
		{ID: 5, Title: "Never touched", State: "ouvert"},
	}
	signals := DetectLearningCases(cases, learningTestNow, LearningCaseInactiveDays, tr)
	keys := learningSignalKeys(signals)
	if len(keys) != 3 || keys[0] != "dossier:1" || keys[1] != "dossier:2" || keys[2] != "dossier:5" {
		t.Fatalf("overdue, dormant and untouched cases signal: %v", keys)
	}
	if signals[0].Score <= signals[1].Score {
		t.Fatalf("an overdue case outscores a dormant one: %+v", signals)
	}
	if signals[2].Metrics.InactiveDays != nil {
		t.Fatalf("no activity recorded reads as a null metric: %+v", signals[2].Metrics)
	}
}

func TestDetectLearningMandates(t *testing.T) {
	tr := mustTranslator(t, "en")
	of := func(channel int64, nonCommitting, asIs, refused int, covered bool) LearningMandateCandidate {
		return LearningMandateCandidate{ChannelID: ptr(channel), Proposals: asIs + refused,
			NonCommitting: nonCommitting, ValidatedAsIs: asIs, Refused: refused, AlreadyCovered: covered}
	}
	candidates := []LearningMandateCandidate{
		of(10, 5, 5, 0, false), // five non-committing approvals suggest
		of(11, 4, 5, 0, false), // four plus one committing do not
		of(12, 7, 7, 1, false), // a refusal still blocks
		of(13, 9, 9, 0, true),  // already covered
		{Proposals: 10, NonCommitting: 9, ValidatedAsIs: 9},
	}
	signals := DetectLearningMandates(candidates, LearningMandateValidations, tr)
	if len(signals) != 1 || signals[0].Key != "mandat:10:0:0" {
		t.Fatalf("only the first candidate signals: %v", learningSignalKeys(signals))
	}
	if signals[0].Score != 20 {
		t.Fatalf("the score counts the non-committing approvals: %+v", signals[0])
	}
}

func TestSelectLearningSignalsMaskingCapAndBlock(t *testing.T) {
	signals := []LearningSignal{}
	for i := 1; i <= 8; i++ {
		signals = append(signals, LearningSignal{
			Key: "confiance:personne:" + itoa64(int64(i)), Family: "confiance", Score: i * 10,
			Title: "title", Reason: "reason", Action: "action",
		})
	}
	reason := "not relevant"
	tracking := map[string]LearningSignalTracking{
		"confiance:personne:8": {State: "ignore", Reason: &reason},
		"confiance:personne:7": {State: "emis", Until: ptr(learningDaysAgo(-5)), IssuedAt: ptr(learningDaysAgo(9))},
		"confiance:personne:6": {State: "reporte", Until: ptr(learningDaysAgo(1)), Reason: ptr("expired")}, //nolint:misspell // fixture text
	}
	selection := SelectLearningSignals(signals, tracking, learningTestNow, 5, "", false)
	if len(selection.Active) != 6 || len(selection.Masked) != 2 {
		t.Fatalf("masked: active %d masked %d", len(selection.Active), len(selection.Masked))
	}
	wantSelection := []string{
		"confiance:personne:6", "confiance:personne:5", "confiance:personne:4",
		"confiance:personne:3", "confiance:personne:2",
	}
	got := learningSignalKeys(selection.Selection)
	for i, key := range wantSelection {
		if got[i] != key {
			t.Fatalf("selection: %v want %v", got, wantSelection)
		}
	}
	if selection.ByFamily["confiance"] != 6 {
		t.Fatalf("by family counts the active: %v", selection.ByFamily)
	}
	// Family filter and include-masked.
	onlyMaskedIncluded := SelectLearningSignals(signals, tracking, learningTestNow, 0, "confiance", true)
	if len(onlyMaskedIncluded.Selection) != 8 {
		t.Fatalf("all and masked included: %v", learningSignalKeys(onlyMaskedIncluded.Selection))
	}
	none := SelectLearningSignals(signals, tracking, learningTestNow, 5, "fiche", false)
	if len(none.Active) != 0 {
		t.Fatalf("the family filter empties: %v", none.Active)
	}
	// The proactive block: due when never maintained, not due two days later.
	tr := mustTranslator(t, "en")
	block := LearningProactiveBlockFor(selection, "", nil, learningTestNow, 3, tr)
	if !block.Due || len(block.Signals) != 5 || block.Instruction == nil {
		t.Fatalf("never maintained is due: %+v", block)
	}
	notDue := LearningProactiveBlockFor(selection, learningDaysAgo(2), nil, learningTestNow, 3, tr)
	if notDue.Due || len(notDue.Signals) != 0 || notDue.Instruction != nil {
		t.Fatalf("maintained two days ago is not due: %+v", notDue)
	}
	dueAgain := LearningProactiveBlockFor(selection, learningDaysAgo(3), nil, learningTestNow, 3, tr)
	if !dueAgain.Due {
		t.Fatalf("maintained three days ago is due again: %+v", dueAgain)
	}
	empty := SelectLearningSignals(nil, nil, learningTestNow, 5, "", false)
	if LearningProactiveBlockFor(empty, "", nil, learningTestNow, 3, tr).Due {
		t.Fatal("no active signal is never due")
	}
}

func TestVaryLearningSignalsInterleavesKinds(t *testing.T) {
	signals := []LearningSignal{
		{Key: "confiance:personne:1", Family: "confiance", Score: 90},
		{Key: "confiance:personne:2", Family: "confiance", Score: 80},
		{Key: "rule:unused:3", Family: "rule", Score: 10},
	}
	varied := VaryLearningSignals(signals)
	if varied[0].Key != "confiance:personne:1" || varied[1].Key != "rule:unused:3" || varied[2].Key != "confiance:personne:2" {
		t.Fatalf("the best of each kind first: %v", learningSignalKeys(varied))
	}
	if got := LearningSignalKind("rule:unused:12"); got != "rule:unused" {
		t.Fatalf("rule kind: %s", got)
	}
	if got := LearningSignalKind("style:personne:4"); got != "style" {
		t.Fatalf("family kind: %s", got)
	}
}

func TestValidateLearningWritesGuardrails(t *testing.T) {
	if key, family, ok := ValidateLearningSignalKey("  confiance:personne:12  "); !ok || key != "confiance:personne:12" || family != "confiance" {
		t.Fatalf("valid key should trim and return family: %q %q %v", key, family, ok)
	}
	if key, family, ok := ValidateLearningSignalKey("RULE:unused:5"); !ok || key != "RULE:unused:5" || family != "rule" {
		t.Fatalf("uppercase prefix should resolve case-insensitively: %q %q %v", key, family, ok)
	}
	for _, bad := range []string{"", "   ", "sansdeuxpoints", "inconnu:1", ":123"} {
		if _, _, ok := ValidateLearningSignalKey(bad); ok {
			t.Fatalf("expected invalid signal key refusal for %q", bad)
		}
	}
	if !ValidateLearningPostponeDays(1) || !ValidateLearningPostponeDays(14) {
		t.Fatal("positive days must be accepted")
	}
	for _, bad := range []int64{0, -1, -14} {
		if ValidateLearningPostponeDays(bad) {
			t.Fatalf("expected non-positive postpone days refusal for %d", bad)
		}
	}
	if !ValidateLearningCooldownDays(0) || !ValidateLearningCooldownDays(14) {
		t.Fatal("non-negative cooldown days must be accepted")
	}
	for _, bad := range []int64{-1, -14} {
		if ValidateLearningCooldownDays(bad) {
			t.Fatalf("expected negative cooldown days refusal for %d", bad)
		}
	}
}
