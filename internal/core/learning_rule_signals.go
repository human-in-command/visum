// The signals that keep the rules in good order (ported from `assistant/noyau/rule_signals.py`, the
// `rule` family of `learning signals`). Pure: everything is counted on certain facts — dates, links,
// the shown trace — never guessed from the words; the one exception, `duplicate`, says it is uncertain.
// A rule still to sort gives none of its own signals: only their number is said.

package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// RuleSignalScores are the base scores of the kinds, most useful first (`SCORES`).
var RuleSignalScores = map[string]int{
	"misfollowed": 80, "correction": 70, "ended": 60, "too_many": 55, "pointless": 50, "unconfirmed": 35,
	"duplicate": 30, "unused": 25, "to_sort": 20,
}

// RuleSignalShowableKinds are the kinds a short notice may show about one shown rule
// (`SUR_UNE_REGLE_MONTREE`).
var RuleSignalShowableKinds = []string{"misfollowed", "pointless", "unconfirmed", "duplicate"}

// The windows of the rule signals, in days and hours (`rule_signals.py`).
const (
	RuleSignalNeverShownDays          = 30
	RuleSignalMisfollowedDays         = 30
	RuleSignalMisfollowedMinimum      = 2
	RuleSignalDormantDays             = 60
	RuleSignalCorrectionFollowUpHours = 24
	RuleSignalCorrectionDays          = 30
	RuleSignalBetweenShowingsDays     = 7
	RuleSignalDuplicateThreshold      = 0.92
)

// RuleShownSpan is the shown trace of one rule at one moment: between its first and last showing.
type RuleShownSpan struct {
	RuleID int64
	Moment string
	Start  string
	End    string
}

// RuleCorrection is one owner correction or refusal, with the context it was made in.
type RuleCorrection struct {
	ID      int64
	At      string
	Context RuleTargetSet
}

// RuleWritten is one thing written down (a rule, a fact, a style): when, and what it targets — an
// empty target set is a general one.
type RuleWritten struct {
	At      string
	Targets RuleTargetSet
}

// RuleDuplicatePair is two rules and how close their words are.
type RuleDuplicatePair struct {
	A, B       int64
	Similarity float64
}

// RuleSignalFacts is everything the rule signals read besides the rules themselves
// (`detecter` parameters).
type RuleSignalFacts struct {
	Spans          []RuleShownSpan
	AttachedAt     map[int64]string // last time a rule was attached, by rule id
	ArchivedPeople []int64
	DormantTopics  []int64
	Misfollowed    map[int64]int // proposals a rule was shown for that the owner corrected or refused
	Corrections    []RuleCorrection
	Written        []RuleWritten
	DuplicatePairs []RuleDuplicatePair
}

// ruleSignalOf builds one signal of the family (`_signal`).
func ruleSignalOf(kind, suffix string, ruleID *int64, extraScore int, target LearningSignalTarget, params ...Param) LearningSignal {
	return LearningSignal{
		Key: "rule:" + kind + ":" + suffix, Family: "rule", Score: RuleSignalScores[kind] + extraScore,
		Target: target,
	}
}

// ruleSignalTexts fills a signal's title, reason and action from its kind and parameters.
func ruleSignalTexts(signal *LearningSignal, kind string, tr *Translator, params ...Param) {
	signal.Title = tr.T("msg.rule_signals."+kind+"_title", params...)
	signal.Reason = tr.T("msg.rule_signals."+kind+"_reason", params...)
	signal.Action = tr.M("msg.rule_signals."+kind+"_action", params...)
}

func learningLocalOrRaw(iso string, loc *time.Location) string {
	parsed, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return LocalISO(parsed, loc)
}

func learningLocalDayOrRange(iso string, loc *time.Location) string {
	parsed, err := ParseUTC(iso)
	if err != nil {
		return iso
	}
	return LocalDay(parsed, loc)
}

// DetectRuleSignals is every signal about the rules (`detecter`).
func DetectRuleSignals(rules []StoredRule, nowISO string, facts RuleSignalFacts, loc *time.Location, tr *Translator) []LearningSignal {
	tr = translatorOrEnglish(tr)
	sorted := []StoredRule{}
	for _, rule := range rules {
		if !rule.ToSort {
			sorted = append(sorted, rule)
		}
	}
	active := []StoredRule{}
	for _, rule := range sorted {
		if RuleIsActive(rule, nowISO) {
			active = append(active, rule)
		}
	}
	signals := []LearningSignal{}
	for _, rule := range active {
		signals = append(signals, ruleSignalsOfOne(rule, nowISO, facts, tr)...)
	}
	for _, rule := range sorted {
		if rule.WithdrawnAt == "" && !RuleIsActive(rule, nowISO) {
			rid := rule.ID
			signal := ruleSignalOf("ended", fmt.Sprintf("%d", rule.ID), &rid, 0,
				LearningSignalTarget{RuleID: &rid})
			ruleSignalTexts(&signal, "ended", tr,
				IntParam("id", rule.ID), StringParam("fin", learningLocalOrRaw(rule.EndsAt, loc)))
			signals = append(signals, signal)
		}
	}
	for _, moment := range RuleMoments {
		count := 0
		for _, rule := range active {
			if containsString(rule.Moments, moment) && RuleIsGeneral(rule) {
				count++
			}
		}
		if count > ToKnowMaxGeneral {
			signal := ruleSignalOf("too_many", moment, nil, 0, LearningSignalTarget{})
			ruleSignalTexts(&signal, "too_many", tr,
				IntParam("n", int64(count)), StringParam("moment", moment), IntParam("maximum", int64(ToKnowMaxGeneral)))
			signals = append(signals, signal)
		}
	}
	for _, correction := range CorrectionsWithoutFollowUp(facts.Corrections, facts.Written, nowISO) {
		// The Python signal carries no rule target for a correction; the id is in the key and the texts.
		signal := ruleSignalOf("correction", fmt.Sprintf("%d", correction.ID), nil, 0, LearningSignalTarget{})
		ruleSignalTexts(&signal, "correction", tr,
			IntParam("id", correction.ID), StringParam("jour", learningLocalDayOrRange(correction.At, loc)))
		signals = append(signals, signal)
	}
	activeByID := map[int64]StoredRule{}
	for _, rule := range active {
		activeByID[rule.ID] = rule
	}
	for _, pair := range facts.DuplicatePairs {
		ruleA, okA := activeByID[pair.A]
		ruleB, okB := activeByID[pair.B]
		if !okA || !okB || pair.Similarity < RuleSignalDuplicateThreshold {
			continue
		}
		common := false
		for _, moment := range ruleA.Moments {
			if containsString(ruleB.Moments, moment) {
				common = true
			}
		}
		if !common {
			continue
		}
		low, high := pair.A, pair.B
		if high < low {
			low, high = high, low
		}
		signal := ruleSignalOf("duplicate", fmt.Sprintf("%d-%d", low, high), &high, 0,
			LearningSignalTarget{RuleID: &high, OtherRuleID: &low})
		ruleSignalTexts(&signal, "duplicate", tr, IntParam("id", low), IntParam("autre", high))
		signals = append(signals, signal)
	}
	toSortCount := 0
	for _, rule := range rules {
		if rule.ToSort && RuleIsActive(rule, nowISO) {
			toSortCount++
		}
	}
	if toSortCount > 0 {
		signal := ruleSignalOf("to_sort", "all", nil, 0, LearningSignalTarget{})
		ruleSignalTexts(&signal, "to_sort", tr, IntParam("n", int64(toSortCount)))
		signals = append(signals, signal)
	}
	return signals
}

// ruleSignalsOfOne is the signals about one active rule (`_d_une_regle`).
func ruleSignalsOfOne(rule StoredRule, nowISO string, facts RuleSignalFacts, tr *Translator) []LearningSignal {
	signals := []LearningSignal{}
	rid := rule.ID
	target := LearningSignalTarget{RuleID: &rid}
	if !RuleIsGeneral(rule) {
		if count := facts.Misfollowed[rid]; count >= RuleSignalMisfollowedMinimum {
			signal := ruleSignalOf("misfollowed", fmt.Sprintf("%d", rid), &rid, count, target)
			ruleSignalTexts(&signal, "misfollowed", tr,
				IntParam("id", rid), IntParam("n", int64(count)), IntParam("jours", int64(RuleSignalMisfollowedDays)))
			signals = append(signals, signal)
		}
	}
	archived := map[int64]bool{}
	for _, id := range facts.ArchivedPeople {
		archived[id] = true
	}
	dormant := map[int64]bool{}
	for _, id := range facts.DormantTopics {
		dormant[id] = true
	}
	pointless := false
	if len(rule.Targets.Person) > 0 {
		allArchived := true
		for _, id := range rule.Targets.Person {
			if !archived[id] {
				allArchived = false
			}
		}
		if allArchived {
			pointless = true
		}
	}
	if len(rule.Targets.Topic) > 0 {
		allDormant := true
		for _, id := range rule.Targets.Topic {
			if !dormant[id] {
				allDormant = false
			}
		}
		if allDormant {
			pointless = true
		}
	}
	if pointless {
		signal := ruleSignalOf("pointless", fmt.Sprintf("%d", rid), &rid, 0, target)
		ruleSignalTexts(&signal, "pointless", tr,
			IntParam("id", rid), IntParam("jours", int64(RuleSignalDormantDays)))
		signals = append(signals, signal)
	}
	if !RuleRequiresApproval(rule) {
		signal := ruleSignalOf("unconfirmed", fmt.Sprintf("%d", rid), &rid, 0, target)
		ruleSignalTexts(&signal, "unconfirmed", tr, IntParam("id", rid))
		signals = append(signals, signal)
	}
	since := rule.CreatedAt
	if attached := facts.AttachedAt[rid]; attached > since {
		since = attached
	}
	limit, err := learningBefore(nowISO, time.Duration(RuleSignalNeverShownDays)*24*time.Hour)
	if err == nil && since <= limit {
		oldSpan := false
		shown := false
		momentCameUp := false
		for _, span := range facts.Spans {
			if span.Start <= limit {
				oldSpan = true
			}
			if span.RuleID == rid {
				shown = true
			}
			if containsString(rule.Moments, span.Moment) && span.End >= since {
				momentCameUp = true
			}
		}
		if oldSpan && !shown && momentCameUp {
			signal := ruleSignalOf("unused", fmt.Sprintf("%d", rid), &rid, 0, target)
			ruleSignalTexts(&signal, "unused", tr,
				IntParam("id", rid), IntParam("jours", int64(RuleSignalNeverShownDays)))
			signals = append(signals, signal)
		}
	}
	return signals
}

// CorrectionsWithoutFollowUp is the corrections nothing was written down after within a day
// (`sans_suite`): no rule, fact or style about the same people or conversation, nor a general one.
func CorrectionsWithoutFollowUp(corrections []RuleCorrection, written []RuleWritten, nowISO string) []RuleCorrection {
	start, err := learningBefore(nowISO, time.Duration(RuleSignalCorrectionDays)*24*time.Hour)
	if err != nil {
		return []RuleCorrection{}
	}
	end, err := learningBefore(nowISO, time.Duration(RuleSignalCorrectionFollowUpHours)*time.Hour)
	if err != nil {
		return []RuleCorrection{}
	}
	out := []RuleCorrection{}
	for _, correction := range corrections {
		if correction.At < start || correction.At > end {
			continue
		}
		at, perr := ParseUTC(correction.At)
		if perr != nil {
			continue
		}
		limit := ToUTCISO(at.Add(time.Duration(RuleSignalCorrectionFollowUpHours) * time.Hour))
		followed := false
		for _, item := range written {
			if item.At >= correction.At && item.At <= limit && ruleTargetsConcern(item.Targets, correction.Context) {
				followed = true
				break
			}
		}
		if !followed {
			out = append(out, correction)
		}
	}
	return out
}

// LearningRuleSignalToShow is the one rule signal a short notice shows (`a_montrer`): about a shown
// rule, not put aside, nor already shown within the between-showings window. The second answer is
// false when none qualifies.
func LearningRuleSignalToShow(signals []LearningSignal, shownRuleIDs []int64, trackingByKey map[string]LearningSignalTracking, nowISO string) (LearningSignal, bool) {
	shown := map[int64]bool{}
	for _, id := range shownRuleIDs {
		shown[id] = true
	}
	recent, err := learningBefore(nowISO, time.Duration(RuleSignalBetweenShowingsDays)*24*time.Hour)
	if err != nil {
		recent = ""
	}
	ordered := append([]LearningSignal{}, signals...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Score != ordered[j].Score {
			return ordered[i].Score > ordered[j].Score
		}
		return ordered[i].Key < ordered[j].Key
	})
	for _, signal := range ordered {
		kindParts := strings.Split(LearningSignalKind(signal.Key), ":")
		kind := kindParts[len(kindParts)-1]
		if !containsString(RuleSignalShowableKinds, kind) {
			continue
		}
		if signal.Target.RuleID == nil || !shown[*signal.Target.RuleID] {
			continue
		}
		tracking := trackingByKey[signal.Key]
		if tracking.State == "ignore" {
			continue
		}
		if tracking.Until != nil && *tracking.Until > nowISO {
			continue
		}
		if tracking.IssuedAt != nil && *tracking.IssuedAt > recent {
			continue
		}
		return signal, true
	}
	return LearningSignal{}, false
}
