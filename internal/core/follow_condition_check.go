// Validation of a condition rule (visum#805): shape and limits, value types, combinations of facts that
// no message can satisfy, and self-contradictions. Every refusal names the fact and the reason. Pure:
// what is stored about a named conversation or person is handed in by the caller.

package core

import (
	"slices"
	"strconv"
	"strings"
)

// FollowConversationInfo is what is stored about a conversation a rule names.
type FollowConversationInfo struct {
	ChannelType   string
	SocialNetwork bool
	AccountID     *int64
	SpaceID       *int64
}

// FollowRuleContext is what is stored about the rows a rule names; a row absent from it constrains
// nothing.
type FollowRuleContext struct {
	Conversations map[int64]FollowConversationInfo
	PersonNatures map[int64]string
}

// ValidateFollowConditionRule refuses a rule that is malformed, that no message can match, or whose
// `unless` contradicts its `when`.
func ValidateFollowConditionRule(rule FollowConditionRule, ctx FollowRuleContext, tr *Translator) error {
	if err := ValidateFollowLevel(rule.Level, tr); err != nil {
		return err
	}
	if len(rule.Unless) > MaxFollowUnless {
		return followRuleError(tr, "too_many_unless", IntParam("max", MaxFollowUnless))
	}
	for _, clause := range append([]FollowCondition{rule.When}, rule.Unless...) {
		if err := validateFollowCondition(clause, ctx, tr); err != nil {
			return err
		}
	}
	for _, clause := range rule.Unless {
		if followImplies(rule.When, clause, ctx) {
			return followRuleError(tr, "unless_always", StringParam("facts", followFactNames(clause)))
		}
		if err := followClauseMeets(rule.When, clause, ctx, tr); err != nil {
			return err
		}
	}
	return nil
}

func validateFollowCondition(c FollowCondition, ctx FollowRuleContext, tr *Translator) error {
	if len(c) == 0 {
		return followRuleError(tr, "empty_condition")
	}
	if len(c) > MaxFollowFacts {
		return followRuleError(tr, "too_many_facts", IntParam("max", MaxFollowFacts))
	}
	for _, fact := range c.facts() {
		if err := validateFollowValues(fact, c[fact], tr); err != nil {
			return err
		}
	}
	if fact, ok := followNeverMatches(c, ctx); ok {
		return followRuleError(tr, "never_matches", StringParam("fact", string(fact)),
			StringParam("facts", followFactNames(c)))
	}
	return nil
}

func validateFollowValues(fact FollowFact, values []FollowValue, tr *Translator) error {
	spec, _, ok := followSpecOf(fact)
	named := StringParam("fact", string(fact))
	switch {
	case !ok:
		return followRuleError(tr, "unknown_fact", named)
	case len(values) == 0:
		return followRuleError(tr, "no_value", named)
	case len(values) > MaxFollowValues:
		return followRuleError(tr, "too_many_values", named, IntParam("max", MaxFollowValues))
	}
	for _, v := range values {
		if err := validateFollowValue(spec, v, tr); err != nil {
			return err
		}
	}
	return nil
}

func validateFollowValue(spec followFactSpec, v FollowValue, tr *Translator) error {
	named := StringParam("fact", string(spec.fact))
	valid, key := true, ""
	switch spec.kind {
	case FollowTypeID:
		valid, key = v.ID > 0 && v.Text == "", "bad_ref"
	case FollowTypeBool:
		valid, key = v.Text == "true" || v.Text == "false", "not_bool"
	case FollowTypeEnum:
		if !slices.Contains(spec.values, v.Text) {
			return followRuleError(tr, "bad_value", named,
				StringParam("values", strings.Join(followPublicValues(spec), ", ")))
		}
	case FollowTypeDomain:
		valid, key = v.Text != "" && v.Text == normalizeFollowDomain(v.Text) && !strings.ContainsAny(v.Text, "@*/ \t\n"), "bad_domain"
	case FollowTypeTeam:
		valid, key = v.Text != "" && !strings.ContainsAny(v.Text, "*"), "bad_team"
	case FollowTypeListID:
		valid, key = followListIDPattern.MatchString(v.Text) && v.Text == normalizeFollowListID(v.Text), "bad_list_id"
	}
	if !valid {
		return followRuleError(tr, key, named)
	}
	return nil
}

// followWorld is one kind of place a message can come from.
type followWorld struct {
	channelType string
	social      bool
}

// followWorlds are the places a message satisfying the condition can come from; with none, the fact
// that left none.
func followWorlds(c FollowCondition, ctx FollowRuleContext) ([]followWorld, FollowFact) {
	worlds := []followWorld{{channelType: ChannelAgenda}}
	for _, channelType := range []string{ChannelMail, "chat_1a1", "chat_groupe", ChannelTypeTeam} {
		worlds = append(worlds, followWorld{channelType, false}, followWorld{channelType, true})
	}
	for _, fact := range c.facts() {
		worlds = slices.DeleteFunc(worlds, func(w followWorld) bool { return !followWorldAllows(w, fact, c[fact], ctx) })
		if len(worlds) == 0 {
			return nil, fact
		}
	}
	return worlds, ""
}

// followNeverMatches names the fact that leaves no message able to satisfy the condition.
func followNeverMatches(c FollowCondition, ctx FollowRuleContext) (FollowFact, bool) {
	if worlds, fact := followWorlds(c, ctx); len(worlds) == 0 {
		return fact, true
	}
	if fact, ok := followUntrustedMismatch(c); ok {
		return fact, true
	}
	return followStoredMismatch(c, ctx)
}

// followWorldAllows says whether a message of this place can carry one of the values of the fact.
func followWorldAllows(w followWorld, fact FollowFact, values []FollowValue, ctx FollowRuleContext) bool {
	has := func(text string) bool { return slices.Contains(values, FollowText(text)) }
	switch fact { //nolint:exhaustive // any other fact is possible in every place
	case FactEventChange:
		return w.channelType == ChannelAgenda
	case FactTeam:
		return w.channelType == ChannelTypeTeam
	case FactOwnerRole, FactSourceClass, FactMailKind, FactAutoSubmitted, FactPrecedence, FactListID, FactUnsubscribe,
		FactImportance, FactReadReceiptRequested, FactDMARC, FactNotificationReason, FactFlagged:
		return w.channelType == ChannelMail
	case FactOwnerParticipates, FactMentionsOwner:
		return containsString(GroupChannelTypes, w.channelType)
	case FactChannelType:
		return has(w.channelType)
	case FactChannelKind:
		kind, ok := ChannelKind(w.channelType, w.social)
		return ok && has(kind)
	case FactConversation:
		return slices.ContainsFunc(values, func(v FollowValue) bool {
			info, known := ctx.Conversations[v.ID]
			return !known || (info.ChannelType == w.channelType && (w.channelType == ChannelAgenda || info.SocialNetwork == w.social))
		})
	default:
		return true
	}
}

// followStoredMismatch compares the account, space and nature facts with what is stored about the named
// conversations and people.
func followStoredMismatch(c FollowCondition, ctx FollowRuleContext) (FollowFact, bool) {
	conversationAllows := func(fact FollowFact, of func(FollowConversationInfo) *int64) bool {
		if len(c[fact]) == 0 || len(c[FactConversation]) == 0 {
			return true
		}
		return slices.ContainsFunc(c[FactConversation], func(v FollowValue) bool {
			info, known := ctx.Conversations[v.ID]
			return !known || of(info) == nil || slices.Contains(c[fact], FollowID(*of(info)))
		})
	}
	if !conversationAllows(FactAccount, func(i FollowConversationInfo) *int64 { return i.AccountID }) {
		return FactAccount, true
	}
	if !conversationAllows(FactSpace, func(i FollowConversationInfo) *int64 { return i.SpaceID }) {
		return FactSpace, true
	}
	if len(c[FactNature]) > 0 && len(c[FactPerson]) > 0 && !slices.ContainsFunc(c[FactPerson], func(v FollowValue) bool {
		nature, known := ctx.PersonNatures[v.ID]
		return !known || slices.Contains(c[FactNature], FollowText(nature))
	}) {
		return FactNature, true
	}
	return "", false
}

// followImplies says whether clause holds whenever when holds. A channel type or kind is implied when
// every place `when` leaves possible satisfies it, whatever fact narrowed them. Any other fact must be
// in when, with no value beyond the clause's: a group list in when means "in one of them", so the same
// test holds.
func followImplies(when, clause FollowCondition, ctx FollowRuleContext) bool {
	worlds, _ := followWorlds(when, ctx)
	for fact, values := range clause {
		if fact == FactChannelType || fact == FactChannelKind {
			if slices.ContainsFunc(worlds, func(w followWorld) bool { return !followWorldAllows(w, fact, values, ctx) }) {
				return false
			}
			continue
		}
		if len(when[fact]) == 0 ||
			slices.ContainsFunc(when[fact], func(v FollowValue) bool { return !slices.Contains(values, v) }) {
			return false
		}
	}
	return true
}

// followClauseMeets refuses an `unless` that no message satisfying `when` can satisfy.
func followClauseMeets(when, clause FollowCondition, ctx FollowRuleContext, tr *Translator) error {
	both := FollowCondition{}
	for fact, values := range when {
		both[fact] = values
	}
	for _, fact := range clause.facts() {
		values := clause[fact]
		// A person can be in several groups: two disjoint group lists can both hold.
		if both[fact] != nil && fact != FactGroup {
			values = slices.DeleteFunc(slices.Clone(values), func(v FollowValue) bool { return !slices.Contains(both[fact], v) })
		}
		if len(values) == 0 {
			return followRuleError(tr, "unless_never", StringParam("fact", string(fact)))
		}
		both[fact] = values
	}
	if fact, ok := followNeverMatches(both, ctx); ok {
		return followRuleError(tr, "unless_never", StringParam("fact", string(fact)))
	}
	return nil
}

func followFactNames(c FollowCondition) string {
	names := []string{}
	for _, fact := range c.facts() {
		names = append(names, string(fact))
	}
	return strings.Join(names, ", ")
}

// followPublicValue is a stored value as it is written on the public surface.
func followPublicValue(fact FollowFact, v FollowValue) string {
	for public, stored := range followPublicSpellings[fact] {
		if stored == v.Text {
			return public
		}
	}
	if v.ID != 0 {
		return "#" + strconv.FormatInt(v.ID, 10)
	}
	return v.Text
}

func followPublicValues(spec followFactSpec) []string {
	out := []string{}
	for _, value := range spec.values {
		out = append(out, followPublicValue(spec.fact, FollowText(value)))
	}
	return out
}
