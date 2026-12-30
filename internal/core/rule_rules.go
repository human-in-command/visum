// A rule never allows or blocks anything: it is only read.

package core

import (
	"sort"
	"strings"
)

var RuleMoments = []string{
	"message_received", "writing", "owner_card", "closing", "meeting", "resuming", "delegating", "owner_word",
}

// The last two are inherited scopes: kept on rules that came with them, never offered for a new one.
var RuleTargetAxes = []string{
	"discussion", "personne", "groupe", "sujet", "type_discussion", "compte", "espace", "dossier", "message", //nolint:misspell // stored axis names, shared with Python
}

var RuleTargetColumns = []string{
	"canal_id", "personne_id", "groupe_id", "sujet_id", "canal_type", "compte_id", "espace_id", "dossier_id", "message_id", //nolint:misspell // stored column names, shared with Python
}

var RuleTargetTables = map[string]string{
	"discussion": "canal", "personne": "personne", "groupe": "groupe", "sujet": "sujet", //nolint:misspell // stored table names, shared with Python
	"compte": "compte", "espace": "espace", "dossier": "dossier", "message": "message", //nolint:misspell // stored table names, shared with Python
}

// In words: the length a rule is advised to stay under.
const RuleAdvisedWords = 25

// Former lessons one pre-flight can carry, at most.
const RuleLessonsMax = 10

const (
	RuleSourceOwnerStated = "dit_titulaire" //nolint:misspell // stored source value, shared with Python
	RuleSourceInferred    = "deduit"        //nolint:misspell // stored source value, shared with Python
)

type RuleTargetSet struct {
	Discussion       []int64
	Person           []int64
	Group            []int64
	Topic            []int64
	ConversationType []string
	Account          []int64
	Space            []int64
	Case             []int64
	Message          []int64
}

type StoredRule struct {
	ID           int64
	Text         string
	Moments      []string
	Targets      RuleTargetSet
	Names        map[string][]string
	Source       string
	ToSort       bool
	WithdrawnAt  string // "" when the rule stands
	EndsAt       string // "" when the rule has no end date
	Rank         *int64
	ReplacedByID *int64
	OriginTable  string
	OriginID     *int64
	Category     string
	CreatedAt    string
	CreatedBy    string
}

func RuleIsActive(rule StoredRule, nowISO string) bool {
	if rule.WithdrawnAt != "" {
		return false
	}
	return rule.EndsAt == "" || rule.EndsAt > nowISO
}

func ruleTargetAxesOf(targets RuleTargetSet) []string {
	axes := []string{}
	if len(targets.Discussion) > 0 {
		axes = append(axes, "discussion")
	}
	if len(targets.Person) > 0 {
		axes = append(axes, "personne") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.Group) > 0 {
		axes = append(axes, "groupe") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.Topic) > 0 {
		axes = append(axes, "sujet") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.ConversationType) > 0 {
		axes = append(axes, "type_discussion")
	}
	if len(targets.Account) > 0 {
		axes = append(axes, "compte") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.Space) > 0 {
		axes = append(axes, "espace") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.Case) > 0 {
		axes = append(axes, "dossier") //nolint:misspell // stored axis name, shared with Python
	}
	if len(targets.Message) > 0 {
		axes = append(axes, "message")
	}
	return axes
}

// An empty target set always concerns.
func ruleTargetsConcern(targets, context RuleTargetSet) bool {
	for _, axis := range ruleTargetAxesOf(targets) {
		if !ruleAxisIntersects(targets, context, axis) {
			return false
		}
	}
	return true
}

func ruleAxisIntersects(targets, context RuleTargetSet, axis string) bool {
	switch axis {
	case "discussion":
		return int64SlicesIntersect(targets.Discussion, context.Discussion)
	case "personne": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Person, context.Person)
	case "groupe": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Group, context.Group)
	case "sujet": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Topic, context.Topic)
	case "type_discussion":
		return stringSlicesIntersect(targets.ConversationType, context.ConversationType)
	case "compte": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Account, context.Account)
	case "espace": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Space, context.Space)
	case "dossier": //nolint:misspell // stored axis name, shared with Python
		return int64SlicesIntersect(targets.Case, context.Case)
	case "message":
		return int64SlicesIntersect(targets.Message, context.Message)
	default:
		return false
	}
}

func int64SlicesIntersect(a, b []int64) bool {
	inB := make(map[int64]bool, len(b))
	for _, id := range b {
		inB[id] = true
	}
	for _, id := range a {
		if inB[id] {
			return true
		}
	}
	return false
}

func stringSlicesIntersect(a, b []string) bool {
	inB := make(map[string]bool, len(b))
	for _, value := range b {
		inB[value] = true
	}
	for _, value := range a {
		if inB[value] {
			return true
		}
	}
	return false
}

func RuleTargetAxisIntersects(targets, context RuleTargetSet, axis string) bool {
	return ruleAxisIntersects(targets, context, axis)
}

func RuleFilledAxes(targets RuleTargetSet) []string {
	return ruleTargetAxesOf(targets)
}

// A rule with no target concerns every context.
func RuleConcerns(rule StoredRule, context RuleTargetSet) bool {
	return ruleTargetsConcern(rule.Targets, context)
}

func RuleTouches(rule StoredRule, context RuleTargetSet) bool {
	for _, axis := range ruleTargetAxesOf(rule.Targets) {
		if ruleAxisIntersects(rule.Targets, context, axis) {
			return true
		}
	}
	return false
}

func RuleIsGeneral(rule StoredRule) bool {
	return len(ruleTargetAxesOf(rule.Targets)) == 0
}

func ruleRankLess(a, b StoredRule) bool {
	axesA := ruleTargetAxesOf(a.Targets)
	axesB := ruleTargetAxesOf(b.Targets)
	if len(axesA) != len(axesB) {
		return len(axesA) > len(axesB)
	}
	bestA := len(RuleTargetAxes)
	for _, axis := range axesA {
		if idx := indexOfString(RuleTargetAxes, axis); idx >= 0 && idx < bestA {
			bestA = idx
		}
	}
	bestB := len(RuleTargetAxes)
	for _, axis := range axesB {
		if idx := indexOfString(RuleTargetAxes, axis); idx >= 0 && idx < bestB {
			bestB = idx
		}
	}
	if bestA != bestB {
		return bestA < bestB
	}
	aUnranked := a.Rank == nil
	bUnranked := b.Rank == nil
	if aUnranked != bUnranked {
		return bUnranked
	}
	rankA, rankB := int64(0), int64(0)
	if a.Rank != nil {
		rankA = *a.Rank
	}
	if b.Rank != nil {
		rankB = *b.Rank
	}
	if rankA != rankB {
		return rankA < rankB
	}
	return a.ID > b.ID
}

func indexOfString(list []string, value string) int {
	for i, item := range list {
		if item == value {
			return i
		}
	}
	return -1
}

func SortRulesPrecision(rules []StoredRule) []StoredRule {
	sorted := append([]StoredRule{}, rules...)
	sort.SliceStable(sorted, func(i, j int) bool { return ruleRankLess(sorted[i], sorted[j]) })
	return sorted
}

func FilterRulesForMoment(rules []StoredRule, moment string, context RuleTargetSet, nowISO string) []StoredRule {
	kept := []StoredRule{}
	for _, rule := range rules {
		if RuleIsActive(rule, nowISO) && !rule.ToSort && containsString(rule.Moments, moment) && RuleConcerns(rule, context) {
			kept = append(kept, rule)
		}
	}
	return SortRulesPrecision(kept)
}

type RuleMoment struct {
	Rule   StoredRule
	Moment string
}

func SplitGeneralRules(pairs []RuleMoment) (contextual []RuleMoment, generalIDs []int64) {
	contextual = []RuleMoment{}
	generalIDs = []int64{}
	for _, pair := range pairs {
		if RuleIsGeneral(pair.Rule) {
			generalIDs = append(generalIDs, pair.Rule.ID)
		} else {
			contextual = append(contextual, pair)
		}
	}
	return contextual, generalIDs
}

func RulesToShow(rules []StoredRule, moments []string, context RuleTargetSet, nowISO string, maxGeneral int) ([]RuleMoment, map[string]int) {
	if maxGeneral < 0 {
		maxGeneral = 0
	}
	chosenMoment := map[int64]string{}
	generalByMoment := map[string][]StoredRule{}
	for _, moment := range moments {
		attached, general := partitionGeneralRules(FilterRulesForMoment(rules, moment, context, nowISO))
		generalByMoment[moment] = general
		limit := maxGeneral
		if len(general) < limit {
			limit = len(general)
		}
		picked := append(append([]StoredRule{}, attached...), general[:limit]...)
		for _, rule := range picked {
			if _, seen := chosenMoment[rule.ID]; !seen {
				chosenMoment[rule.ID] = moment
			}
		}
	}
	return pairChosenRules(rules, chosenMoment), countLeftOutRules(moments, generalByMoment, chosenMoment)
}

func partitionGeneralRules(rules []StoredRule) (attached, general []StoredRule) {
	attached = []StoredRule{}
	general = []StoredRule{}
	for _, rule := range rules {
		if RuleIsGeneral(rule) {
			general = append(general, rule)
		} else {
			attached = append(attached, rule)
		}
	}
	return attached, general
}

func pairChosenRules(rules []StoredRule, chosenMoment map[int64]string) []RuleMoment {
	chosen := []StoredRule{}
	for _, rule := range rules {
		if _, ok := chosenMoment[rule.ID]; ok {
			chosen = append(chosen, rule)
		}
	}
	ordered := SortRulesPrecision(chosen)
	pairs := make([]RuleMoment, 0, len(ordered))
	for _, rule := range ordered {
		pairs = append(pairs, RuleMoment{Rule: rule, Moment: chosenMoment[rule.ID]})
	}
	return pairs
}

func countLeftOutRules(moments []string, generalByMoment map[string][]StoredRule, chosenMoment map[int64]string) map[string]int {
	leftOut := map[string]int{}
	for _, moment := range moments {
		count := 0
		for _, rule := range generalByMoment[moment] {
			if _, ok := chosenMoment[rule.ID]; !ok {
				count++
			}
		}
		if count > 0 {
			leftOut[moment] = count
		}
	}
	return leftOut
}

func RulesToSortForWriting(rules []StoredRule, context RuleTargetSet, nowISO string) ([]StoredRule, int) {
	pending := []StoredRule{}
	for i := len(rules) - 1; i >= 0; i-- {
		rule := rules[i]
		if rule.ToSort && RuleIsActive(rule, nowISO) {
			pending = append(pending, rule)
		}
	}
	decisions := []StoredRule{}
	lessons := []StoredRule{}
	for _, rule := range pending {
		if rule.OriginTable != "lecon" { //nolint:misspell // stored origin table, shared with Python
			if RuleTouches(rule, context) {
				decisions = append(decisions, rule)
			}
		} else if RuleTouches(rule, context) || rule.Category == "ton" {
			lessons = append(lessons, rule)
		}
	}
	keptLessons := lessons
	leftOut := 0
	if len(lessons) > RuleLessonsMax {
		keptLessons = lessons[:RuleLessonsMax]
		leftOut = len(lessons) - RuleLessonsMax
	}
	out := append(append([]StoredRule{}, decisions...), keptLessons...)
	return out, leftOut
}

func WelcomeRules(rules []StoredRule, nowISO string) []StoredRule {
	active := []StoredRule{}
	for _, rule := range rules {
		if RuleIsActive(rule, nowISO) {
			active = append(active, rule)
		}
	}
	resuming := []StoredRule{}
	for _, rule := range active {
		if !rule.ToSort && containsString(rule.Moments, "resuming") {
			resuming = append(resuming, rule)
		}
	}
	out := SortRulesPrecision(resuming)
	for _, rule := range active {
		if rule.ToSort && (rule.OriginTable != "decision" || rule.Category != "relation") {
			out = append(out, rule)
		}
	}
	return out
}

func RulesForContext(rules []StoredRule, context RuleTargetSet, nowISO string) []StoredRule {
	kept := []StoredRule{}
	for _, rule := range rules {
		if !RuleIsActive(rule, nowISO) {
			continue
		}
		if rule.ToSort && rule.OriginTable == "lecon" { //nolint:misspell // stored origin table, shared with Python
			continue
		}
		if RuleIsGeneral(rule) || RuleTouches(rule, context) {
			kept = append(kept, rule)
		}
	}
	return SortRulesPrecision(kept)
}

// Rewording, ending or removing a rule the owner stated takes the owner's approval; attaching does not.
func RuleRequiresApproval(rule StoredRule) bool {
	return rule.Source == RuleSourceOwnerStated
}

func ruleTargetKeys(targets RuleTargetSet) map[string]bool {
	keys := map[string]bool{}
	addInt := func(axis string, ids []int64) {
		for _, id := range ids {
			keys[axis+":"+itoa64(id)] = true
		}
	}
	addInt("discussion", targets.Discussion)
	addInt("personne", targets.Person) //nolint:misspell // stored axis name, shared with Python
	addInt("groupe", targets.Group)    //nolint:misspell // stored axis name, shared with Python
	addInt("sujet", targets.Topic)     //nolint:misspell // stored axis name, shared with Python
	addInt("compte", targets.Account)  //nolint:misspell // stored axis name, shared with Python
	addInt("espace", targets.Space)    //nolint:misspell // stored axis name, shared with Python
	addInt("dossier", targets.Case)    //nolint:misspell // stored axis name, shared with Python
	addInt("message", targets.Message) //nolint:misspell // stored axis name, shared with Python
	for _, value := range targets.ConversationType {
		keys["type_discussion:"+value] = true
	}
	return keys
}

func itoa64(id int64) string {
	if id == 0 {
		return "0"
	}
	negative := id < 0
	if negative {
		id = -id
	}
	digits := []byte{}
	for id > 0 {
		digits = append([]byte{byte('0' + id%10)}, digits...)
		id /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}

func sameTargetKeys(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for key := range a {
		if !b[key] {
			return false
		}
	}
	return true
}

func SameTargetRules(rules []StoredRule, targets RuleTargetSet, moments []string, nowISO string) []StoredRule {
	wanted := ruleTargetKeys(targets)
	kept := []StoredRule{}
	for _, rule := range rules {
		if !RuleIsActive(rule, nowISO) {
			continue
		}
		if !sameTargetKeys(ruleTargetKeys(rule.Targets), wanted) {
			continue
		}
		common := false
		for _, moment := range rule.Moments {
			if containsString(moments, moment) {
				common = true
			}
		}
		if common {
			kept = append(kept, rule)
		}
	}
	return SortRulesPrecision(kept)
}

func RuleWords(text string) int {
	return len(strings.Fields(text))
}

type RuleAncestryNode struct {
	Rule     StoredRule
	Replaced []RuleAncestryNode
}

func RuleAncestry(id int64, rules []StoredRule) []RuleAncestryNode {
	return ruleAncestryBelow(id, rules, map[int64]bool{id: true})
}

func ruleAncestryBelow(id int64, rules []StoredRule, seen map[int64]bool) []RuleAncestryNode {
	ancestors := []StoredRule{}
	for _, rule := range rules {
		if rule.ReplacedByID != nil && *rule.ReplacedByID == id && !seen[rule.ID] {
			ancestors = append(ancestors, rule)
		}
	}
	sort.Slice(ancestors, func(i, j int) bool { return ancestors[i].ID < ancestors[j].ID })
	nodes := []RuleAncestryNode{}
	for _, ancestor := range ancestors {
		nextSeen := map[int64]bool{}
		for key := range seen {
			nextSeen[key] = true
		}
		nextSeen[ancestor.ID] = true
		nodes = append(nodes, RuleAncestryNode{
			Rule:     ancestor,
			Replaced: ruleAncestryBelow(ancestor.ID, rules, nextSeen),
		})
	}
	return nodes
}

// English when none is given: a nil translator must not crash the reader.
func translatorOrEnglish(tr *Translator) *Translator {
	if tr != nil {
		return tr
	}
	fallback, err := NewTranslator(LangEnglish)
	if err != nil {
		return &Translator{Lang: LangEnglish, english: map[string]string{}, french: map[string]string{}}
	}
	return fallback
}
