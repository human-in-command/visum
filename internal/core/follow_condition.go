// The fact table is closed: no fact is read from the words of a message (visum#805).

package core

import (
	"slices"
	"strconv"
	"strings"
)

type FollowFact string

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

const (
	MaxFollowFacts  = 5
	MaxFollowValues = 100
	MaxFollowUnless = 3
)

type FollowFactType int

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

type followFactSpec struct {
	fact   FollowFact
	kind   FollowFactType
	rank   int
	values []string
}

// source_class ranks with channel_type, not as a kind: existing one-axis rules keep their behaviour (visum#434, Q1).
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

func FollowFactList() []FollowFact {
	list := make([]FollowFact, len(followFactSpecs))
	for i, spec := range followFactSpecs {
		list[i] = spec.fact
	}
	return list
}

func followSpecOf(fact FollowFact) (followFactSpec, int, bool) {
	for i, spec := range followFactSpecs {
		if spec.fact == fact {
			return spec, i, true
		}
	}
	return followFactSpec{}, len(followFactSpecs), false
}

type FollowValue struct {
	ID   int64
	Text string
}

func FollowID(id int64) FollowValue { return FollowValue{ID: id} }

func FollowText(text string) FollowValue { return FollowValue{Text: text} }

func FollowBool(b bool) FollowValue { return FollowValue{Text: strconv.FormatBool(b)} }

type FollowCondition map[FollowFact][]FollowValue

// A fact the message does not carry is absent and satisfies no condition.
type FollowFacts map[FollowFact][]FollowValue

// An empty condition never holds.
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

// Values are quoted so that no value can forge a separator.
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

type FollowConditionRule struct {
	ID       *int64
	When     FollowCondition
	Unless   []FollowCondition
	Level    string
	Priority *int64
	Implicit string
	Default  bool // a converted rule nobody claimed: it ranks after the others
}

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

// Identifies the rule a store replaces: its when and unless, not its level or priority.
func (r FollowConditionRule) TargetKey() string {
	canonical := r.Canonical()
	parts := []string{canonical.When.key()}
	for _, clause := range canonical.Unless {
		parts = append(parts, clause.key())
	}
	return strings.Join(parts, "|")
}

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

func normalizeFollowDomain(domain string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(strings.ToLower(domain)), "@"))
}
