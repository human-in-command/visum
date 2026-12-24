package core

import "slices"

import "strings"

var FollowLevels = []string{"urgent", "follow", "checkpoint", "watch", "mute"}

var FollowAxes = []string{"sender", "event_change", "conversation", "domain", "team", "topic", "account", "source_type"}

var FollowChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "agenda"}

var FollowSourceKinds = []string{"instant_messaging", "mailbox", "social_network", "calendar"}

var FollowSourceTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "agenda", "other", "primary",
	"instant_messaging", "mailbox", "social_network", "calendar",
}

var FollowWakingLevels = []string{"urgent", "follow"}

// In days: how far back the owner's writing in a group counts as taking part.
const DefaultFollowParticipationDays = 120

type FollowMessageFeatures struct {
	AuthorPersonID *int64
	EventType      string
	ChannelID      *int64
	AuthorMail     string
	ChannelType    string
	ExternalRef    string
	TopicID        *int64
	AccountID      *int64
	SourceClass    string
	SocialNetwork  bool

	GroupIDs          []int64
	SpaceID           *int64
	AuthorNature      string
	Known             *bool
	OwnerRole         string
	OwnerParticipates *bool
	RepliesToOwner    *bool
	HasAttachments    *bool
	MentionsOwner     *bool
	Mail              *SourceMailFacts // as read from the headers; the facts go through Trusted
}

func FollowTeamOf(channelType, externalRef string) (string, bool) {
	if channelType != "canal_equipe" || externalRef == "" {
		return "", false
	}
	team, _, found := strings.Cut(externalRef, "/")
	if !found || team == "" {
		return "", false
	}
	return team, true
}

func FollowDomainOf(address string) (string, bool) {
	trimmed := strings.TrimSpace(strings.ToLower(address))
	if !strings.Contains(trimmed, "@") {
		return "", false
	}
	domain := trimmed[strings.LastIndex(trimmed, "@")+1:]
	if domain == "" {
		return "", false
	}
	return domain, true
}

func FollowEventTypes(target string) []string {
	switch target {
	case "cancelled":
		return []string{"agenda_annule"} //nolint:misspell // stored message type, shared with Python
	case "modified":
		return []string{"agenda_modifie"} //nolint:misspell // stored message type, shared with Python
	case "any":
		return []string{"agenda_annule", "agenda_modifie"} //nolint:misspell // stored message types, shared with Python
	default:
		return []string{}
	}
}

// A rule on an unknown axis never touches: the words of a message are never read.
func FollowRuleTouches(rule FollowRule, m FollowMessageFeatures) bool {
	if rule.Conditions != nil {
		return rule.Conditions.hold(FollowFactsOf(m))
	}
	switch rule.Axis {
	case "sender":
		return rule.PersonID != nil && m.AuthorPersonID != nil && *rule.PersonID == *m.AuthorPersonID
	case "event_change":
		target := rule.Target
		if target == "" {
			target = "any"
		}
		return containsString(FollowEventTypes(target), m.EventType)
	case "conversation":
		return rule.ConversationID != nil && m.ChannelID != nil && *rule.ConversationID == *m.ChannelID
	case "domain":
		if rule.Target == "" {
			return false
		}
		domain, ok := FollowDomainOf(m.AuthorMail)
		target := strings.TrimSpace(strings.ToLower(rule.Target))
		target = strings.TrimSpace(strings.TrimLeft(target, "@"))
		return ok && domain == target
	case "team":
		if rule.Target == "" {
			return false
		}
		team, ok := FollowTeamOf(m.ChannelType, m.ExternalRef)
		return ok && team == rule.Target
	case "topic":
		return rule.TopicID != nil && m.TopicID != nil && *rule.TopicID == *m.TopicID
	case "account":
		return rule.AccountID != nil && m.AccountID != nil && *rule.AccountID == *m.AccountID
	case "source_type":
		if rule.Target == "" {
			return false
		}
		if rule.Target == m.ChannelType || rule.Target == m.SourceClass {
			return true
		}
		kind, ok := ChannelKind(m.ChannelType, m.SocialNetwork)
		return ok && rule.Target == kind
	default:
		return false
	}
}

func followLevelRank(level string) int {
	if idx := indexOfString(FollowLevels, level); idx >= 0 {
		return idx
	}
	return len(FollowLevels)
}

// Nil when no rule applies: the level is then the caller's default.
type FollowResolution struct {
	Level string
	Rule  *FollowRule
}

// The converted rules are left out: each stands for the old default of a message received or read back, and speaks
// of nothing else (visum#960). Only ResolveReceivedFollow reads them.
func ResolveFollowRule(rules []FollowRule, m FollowMessageFeatures, defaultLevel string) FollowResolution {
	return resolveFollow(rules, m, defaultLevel, false)
}

func ResolveReceivedFollow(rules []FollowRule, m FollowMessageFeatures, defaultLevel string) FollowResolution {
	return resolveFollow(rules, m, defaultLevel, true)
}

func resolveFollow(rules []FollowRule, m FollowMessageFeatures, defaultLevel string, converted bool) FollowResolution {
	var winner *FollowRule
	var best FollowConditionRule
	for i := range rules {
		if (!converted && rules[i].IsDefault()) || !FollowRuleTouches(rules[i], m) {
			continue
		}
		compiled := followCompiled(rules[i])
		if order, _ := followCompare(compiled, best); winner == nil || order < 0 {
			candidate := rules[i]
			winner, best = &candidate, compiled
		}
	}
	if winner == nil {
		return FollowResolution{Level: defaultLevel}
	}
	return FollowResolution{Level: winner.Level, Rule: winner}
}

// A converted rule reads participation as the triage does, later writings included (visum#960).
func ResolveFollowOfStored(rules []FollowRule, m FollowMessageFeatures,
	participates bool) (FollowResolution, FollowMessageFeatures) {
	res := ResolveReceivedFollow(rules, m, "")
	if res.Rule == nil || !res.Rule.IsDefault() || !participates || m.OwnerParticipates == nil || *m.OwnerParticipates {
		return res, m
	}
	m.OwnerParticipates = &participates
	return ResolveReceivedFollow(rules, m, ""), m
}

func RulesThatExplain(rules []FollowRule, m TriageMessage, channelType string) []FollowRule {
	if !ConvertedRulesSetAside(m, channelType) {
		return rules
	}
	return slices.DeleteFunc(slices.Clone(rules), FollowRule.IsDefault)
}

func FollowGroupDecided(rules []FollowRule, m FollowMessageFeatures) bool {
	return ResolveFollowRule(rules, m, "").Rule != nil
}

// Implicit rules have no row, hence no id.
func ImplicitFollowRules(topicIDs []int64) []FollowRule {
	rules := []FollowRule{}
	for _, id := range topicIDs {
		tid := id
		rules = append(rules, FollowRule{
			TopicID: &tid, Axis: "topic", Level: "mute", Implicit: "do_not_handle",
		})
	}
	return rules
}

func FollowLineage(id int64, parents map[int64]int64) []int64 {
	lineage := []int64{}
	seen := map[int64]bool{id: true}
	current, ok := parents[id]
	for ok && !seen[current] {
		lineage = append(lineage, current)
		seen[current] = true
		current, ok = parents[current]
	}
	return lineage
}

// A code default never sets an urgency: a rule is required.
func FollowResolutionUrgency(resolution FollowResolution) string {
	if resolution.Rule == nil {
		return "aucune" //nolint:misspell // stored urgency value, shared with Python
	}
	return FollowUrgency(resolution.Level, true)
}

func FollowRuleIDOfResolution(resolution FollowResolution) *int64 {
	if FollowResolutionUrgency(resolution) == "aucune" { //nolint:misspell // stored urgency value, shared with Python
		return nil
	}
	if resolution.Rule == nil {
		return nil
	}
	return resolution.Rule.ID
}

// A watch or mute level stays silent. Mentioned is the connector's word: false when it cannot tell.
func FollowWakeAllowed(resolution FollowResolution, channelType string, mentioned bool) bool {
	if containsString(FollowWakingLevels, resolution.Level) {
		return true
	}
	if !mentioned || !containsString(GroupChannelTypes, channelType) {
		return false
	}
	return resolution.Rule == nil || resolution.Level == "checkpoint"
}

// An unreadable instant never counts as participation.
func FollowOwnerParticipates(lastWrittenISO, receivedISO string, days int) bool {
	if lastWrittenISO == "" || receivedISO == "" {
		return false
	}
	lastWritten, err := ParseUTC(lastWrittenISO)
	if err != nil {
		return false
	}
	received, err := ParseUTC(receivedISO)
	if err != nil {
		return false
	}
	bound := received.AddDate(0, 0, -days)
	return !lastWritten.Before(bound)
}

func FollowOwnerParticipatesDefault(lastWrittenISO, receivedISO string) bool {
	return FollowOwnerParticipates(lastWrittenISO, receivedISO, DefaultFollowParticipationDays)
}
