// The condition model of follow-up rules (visum#805, design of visum#434): a rule combines typed facts
// with AND (keys of a condition), OR (values of one fact) and "only if not" (`unless` clauses), plus an
// optional priority. The fact table lives here, closed: no fact is read from the words of a message.
// Pure: rules and message facts are values handed in by the caller.

package core

import (
	"slices"
	"strconv"
	"strings"
)

// FollowFact names one typed fact a condition can test.
type FollowFact string

// The anchor facts, most specific first, then the qualifier facts.
const (
	FactPerson       FollowFact = "person"
	FactGroup        FollowFact = "group"
	FactEventChange  FollowFact = "event_change"
	FactConversation FollowFact = "conversation"
	FactDomain       FollowFact = "domain"
	FactTeam         FollowFact = "team"
	FactTopic        FollowFact = "topic"
	FactAccount      FollowFact = "account"
	FactSpace        FollowFact = "space"
	FactChannelType  FollowFact = "channel_type"
	FactChannelKind  FollowFact = "channel_kind"

	FactNature            FollowFact = "nature"
	FactKnown             FollowFact = "known"
	FactSourceClass       FollowFact = "source_class"
	FactOwnerRole         FollowFact = "owner_role"
	FactOwnerParticipates FollowFact = "owner_participates"
	FactRepliesToOwner    FollowFact = "replies_to_owner"
	FactHasAttachments    FollowFact = "has_attachments"
	FactMentionsOwner     FollowFact = "mentions_owner"
)

// The limits of a rule.
const (
	MaxFollowFacts  = 5
	MaxFollowValues = 10
	MaxFollowUnless = 3
)

// FollowFactType is the type of the values of a fact.
type FollowFactType int

// The fact types: a row id, a closed enum, a bool, a normalized domain, team or mailing list string.
const (
	FollowTypeID FollowFactType = iota
	FollowTypeEnum
	FollowTypeBool
	FollowTypeDomain
	FollowTypeTeam
	FollowTypeListID
)

// followRankQualifier is the anchor rank of a condition made of qualifiers only: last.
const followRankQualifier = 11

// followFactSpec describes one fact: its type, its anchor rank (lower is more specific) and, for an
// enum, the stored values.
type followFactSpec struct {
	fact   FollowFact
	kind   FollowFactType
	rank   int
	values []string
}

// followFactSpecs is the closed list of facts, in canonical order. `source_class` is a qualifier that
// ranks with `channel_type`: a one-axis `source_type` rule on a class ties with a channel type and beats
// a kind today, and existing rules keep their behaviour (visum#434, Q1).
var followFactSpecs = []followFactSpec{
	{fact: FactPerson, kind: FollowTypeID, rank: 0},
	{fact: FactGroup, kind: FollowTypeID, rank: 1},
	{fact: FactEventChange, kind: FollowTypeEnum, rank: 2, values: []string{"cancelled", "modified"}},
	{fact: FactConversation, kind: FollowTypeID, rank: 3},
	{fact: FactDomain, kind: FollowTypeDomain, rank: 4},
	{fact: FactTeam, kind: FollowTypeTeam, rank: 5},
	{fact: FactTopic, kind: FollowTypeID, rank: 6},
	{fact: FactAccount, kind: FollowTypeID, rank: 7},
	{fact: FactSpace, kind: FollowTypeID, rank: 8},
	{fact: FactChannelType, kind: FollowTypeEnum, rank: 9, values: FollowChannelTypes},
	{fact: FactChannelKind, kind: FollowTypeEnum, rank: 10, values: FollowSourceKinds},
	{fact: FactNature, kind: FollowTypeEnum, rank: followRankQualifier, values: PersonNatures},
	{fact: FactKnown, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactSourceClass, kind: FollowTypeEnum, rank: 9, values: []string{SourceClassPrimary, SourceClassOther}},
	{fact: FactOwnerRole, kind: FollowTypeEnum, rank: followRankQualifier, values: []string{"to", "cc"}},
	{fact: FactOwnerParticipates, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactRepliesToOwner, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactHasAttachments, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactMentionsOwner, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactMailKind, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailKinds)},
	{fact: FactAutoSubmitted, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailAutoSubmittedValues)},
	{fact: FactPrecedence, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailPrecedenceValues)},
	{fact: FactListID, kind: FollowTypeListID, rank: followRankQualifier},
	{fact: FactUnsubscribe, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailUnsubscribeValues)},
	{fact: FactImportance, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailImportanceValues)},
	{fact: FactReadReceiptRequested, kind: FollowTypeBool, rank: followRankQualifier},
	{fact: FactDMARC, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailDMARCValues)},
	{fact: FactNotificationReason, kind: FollowTypeEnum, rank: followRankQualifier, values: followMailValues(MailNotificationReasons)},
	{fact: FactFlagged, kind: FollowTypeBool, rank: followRankQualifier},
}

// FollowFactList is every fact a rule can test, in canonical order.
func FollowFactList() []FollowFact {
	list := make([]FollowFact, len(followFactSpecs))
	for i, spec := range followFactSpecs {
		list[i] = spec.fact
	}
	return list
}

// followSpecOf finds a fact in the table, with its canonical position.
func followSpecOf(fact FollowFact) (followFactSpec, int, bool) {
	for i, spec := range followFactSpecs {
		if spec.fact == fact {
			return spec, i, true
		}
	}
	return followFactSpec{}, len(followFactSpecs), false
}

// FollowValue is one value of a fact: a row id, or a text (enum value, domain, team, "true"/"false").
type FollowValue struct {
	ID   int64
	Text string
}

// FollowID is the value of a row-id fact.
func FollowID(id int64) FollowValue { return FollowValue{ID: id} }

// FollowText is the value of an enum, domain or team fact.
func FollowText(text string) FollowValue { return FollowValue{Text: text} }

// FollowBool is the value of a bool fact.
func FollowBool(b bool) FollowValue { return FollowValue{Text: strconv.FormatBool(b)} }

// FollowCondition is a conjunction: every fact must hold, and one fact holds when the message carries
// one of its values.
type FollowCondition map[FollowFact][]FollowValue

// FollowFacts are the facts a message carries. A fact it does not carry is absent and never satisfies a
// condition. Only `group` usually has several values.
type FollowFacts map[FollowFact][]FollowValue

// Holds says whether every fact of the condition holds on the message. An empty condition never holds.
func (c FollowCondition) Holds(facts FollowFacts) bool {
	if len(c) == 0 {
		return false
	}
	for fact, wanted := range c {
		if !slices.ContainsFunc(facts[fact], func(v FollowValue) bool { return slices.Contains(wanted, v) }) {
			return false
		}
	}
	return true
}

// facts are the facts of the condition, in canonical order.
func (c FollowCondition) facts() []FollowFact {
	list := make([]FollowFact, 0, len(c))
	for fact := range c {
		list = append(list, fact)
	}
	slices.SortFunc(list, func(a, b FollowFact) int {
		_, i, _ := followSpecOf(a)
		_, j, _ := followSpecOf(b)
		if i != j {
			return i - j
		}
		return strings.Compare(string(a), string(b))
	})
	return list
}

// canonical is the condition with its values sorted and deduplicated.
func (c FollowCondition) canonical() FollowCondition {
	out := FollowCondition{}
	for fact, values := range c {
		sorted := slices.Clone(values)
		slices.SortFunc(sorted, compareFollowValues)
		out[fact] = slices.Compact(sorted)
	}
	return out
}

func compareFollowValues(a, b FollowValue) int {
	if a.ID != b.ID {
		if a.ID < b.ID {
			return -1
		}
		return 1
	}
	return strings.Compare(a.Text, b.Text)
}

// key is the canonical text of a condition; values are quoted so that no value can forge a separator.
func (c FollowCondition) key() string {
	canonical := c.canonical()
	var b strings.Builder
	for _, fact := range canonical.facts() {
		b.WriteString(string(fact) + "=")
		for _, v := range canonical[fact] {
			b.WriteString(strconv.FormatInt(v.ID, 10) + ":" + strconv.Quote(v.Text) + ",")
		}
		b.WriteString(";")
	}
	return b.String()
}

// FollowConditionRule is one rule: when holds and no unless holds, the level applies. A priority, set
// by the agent, outranks the computed specificity.
type FollowConditionRule struct {
	ID       *int64
	When     FollowCondition
	Unless   []FollowCondition
	Level    string
	Priority *int64
	Implicit string
	Default  bool // a converted rule nobody claimed: it ranks after the others
}

// Canonical is the rule with sorted values and sorted, distinct unless clauses.
func (r FollowConditionRule) Canonical() FollowConditionRule {
	out := r
	out.When = r.When.canonical()
	out.Unless = nil
	for _, clause := range r.Unless {
		out.Unless = append(out.Unless, clause.canonical())
	}
	slices.SortFunc(out.Unless, func(a, b FollowCondition) int { return strings.Compare(a.key(), b.key()) })
	out.Unless = slices.CompactFunc(out.Unless, func(a, b FollowCondition) bool { return a.key() == b.key() })
	return out
}

// TargetKey identifies "the same rule", what the store replaces: its `when` and `unless`, whatever the
// order they were written in. The level and the priority are what a replacement changes.
func (r FollowConditionRule) TargetKey() string {
	canonical := r.Canonical()
	parts := []string{canonical.When.key()}
	for _, clause := range canonical.Unless {
		parts = append(parts, clause.key())
	}
	return strings.Join(parts, "|")
}

// FollowFactsOf reads the facts today's message features carry.
func FollowFactsOf(m FollowMessageFeatures) FollowFacts {
	facts := FollowFacts{}
	setID := func(fact FollowFact, id *int64) {
		if id != nil {
			facts[fact] = []FollowValue{FollowID(*id)}
		}
	}
	setText := func(fact FollowFact, text string, ok bool) {
		if ok && text != "" {
			facts[fact] = []FollowValue{FollowText(text)}
		}
	}
	setID(FactPerson, m.AuthorPersonID)
	setID(FactConversation, m.ChannelID)
	setID(FactTopic, m.TopicID)
	setID(FactAccount, m.AccountID)
	for _, change := range []string{"cancelled", "modified"} {
		if containsString(FollowEventTypes(change), m.EventType) {
			setText(FactEventChange, change, true)
		}
	}
	domain, ok := FollowDomainOf(m.AuthorMail)
	setText(FactDomain, domain, ok)
	team, ok := FollowTeamOf(m.ChannelType, m.ExternalRef)
	setText(FactTeam, team, ok)
	setText(FactChannelType, m.ChannelType, containsString(FollowChannelTypes, m.ChannelType))
	kind, ok := ChannelKind(m.ChannelType, m.SocialNetwork)
	setText(FactChannelKind, kind, ok)
	setText(FactSourceClass, m.SourceClass, true)
	setID(FactSpace, m.SpaceID)
	for _, group := range m.GroupIDs {
		facts[FactGroup] = append(facts[FactGroup], FollowID(group))
	}
	setText(FactNature, m.AuthorNature, true)
	setText(FactOwnerRole, m.OwnerRole, true)
	setBool := func(fact FollowFact, value *bool) {
		if value != nil {
			facts[fact] = []FollowValue{FollowBool(*value)}
		}
	}
	setBool(FactKnown, m.Known)
	setBool(FactOwnerParticipates, m.OwnerParticipates)
	setBool(FactRepliesToOwner, m.RepliesToOwner)
	setBool(FactHasAttachments, m.HasAttachments)
	setBool(FactMentionsOwner, m.MentionsOwner)
	addFollowMailFacts(facts, m.Mail)
	return facts
}

// FollowConditionRuleOf reads a one-axis rule as a condition rule; false for a rule that touches nothing
// (unknown axis or target, missing id).
func FollowConditionRuleOf(rule FollowRule) (FollowConditionRule, bool) {
	fact, values := followAxisCondition(rule)
	if len(values) == 0 {
		return FollowConditionRule{}, false
	}
	return FollowConditionRule{
		ID: rule.ID, When: FollowCondition{fact: values}, Level: rule.Level, Implicit: rule.Implicit,
		Default: rule.IsDefault(),
	}, true
}

// followAxisCondition is the one fact of a one-axis rule, with no value when the rule touches nothing.
func followAxisCondition(rule FollowRule) (FollowFact, []FollowValue) {
	ids := func(id *int64) []FollowValue {
		if id == nil {
			return nil
		}
		return []FollowValue{FollowID(*id)}
	}
	text := func(value string) []FollowValue {
		if value == "" {
			return nil
		}
		return []FollowValue{FollowText(value)}
	}
	switch rule.Axis {
	case "sender":
		return FactPerson, ids(rule.PersonID)
	case "conversation":
		return FactConversation, ids(rule.ConversationID)
	case "topic":
		return FactTopic, ids(rule.TopicID)
	case "account":
		return FactAccount, ids(rule.AccountID)
	case "domain":
		return FactDomain, text(normalizeFollowDomain(rule.Target))
	case "team":
		return FactTeam, text(rule.Target)
	case "event_change":
		return FactEventChange, followEventChangeValues(rule.Target)
	case "source_type":
		return followSourceTypeFact(rule.Target), followSourceTypeValues(rule.Target)
	default:
		return "", nil
	}
}

func followEventChangeValues(target string) []FollowValue {
	switch target {
	case "cancelled", "modified":
		return []FollowValue{FollowText(target)}
	case "any", "":
		return []FollowValue{FollowText("cancelled"), FollowText("modified")}
	default:
		return nil
	}
}

// followSourceTypeFact is the fact a `source_type` value belongs to.
func followSourceTypeFact(target string) FollowFact {
	if containsString(FollowSourceKinds, target) {
		return FactChannelKind
	}
	if containsString(FollowChannelTypes, target) {
		return FactChannelType
	}
	return FactSourceClass
}

func followSourceTypeValues(target string) []FollowValue {
	if !containsString(FollowSourceTypes, target) {
		return nil
	}
	return []FollowValue{FollowText(target)}
}

// normalizeFollowDomain is a domain as a condition holds it: trimmed, lower case, no leading `@`.
func normalizeFollowDomain(domain string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(strings.ToLower(domain)), "@"))
}
