// The rest of the follow-up resolution (ported from the remaining read-only pieces of
// `assistant/noyau/suivi.py`): whether a rule touches a message, which rule wins, the implicit rules,
// the lineage of a replaced rule, and whether a message may wake the agent. Pure: rules and message
// features are values handed in by the caller. The label, the channel kind, the code default and the
// urgency carried by a rule already live in `follow_rules.go` and are reused, not redeclared.

package core

import "slices"

import "strings"

// FollowLevels are the follow-up levels, most attentive first (`NIVEAUX`).
var FollowLevels = []string{"urgent", "follow", "checkpoint", "watch", "mute"}

// FollowAxes are the follow-up axes, most specific first (`AXES`).
var FollowAxes = []string{"sender", "event_change", "conversation", "domain", "team", "topic", "account", "source_type"}

// FollowChannelTypes are the stored channel types a source-type rule can name (`TYPES_SOURCE` without
// the source classes and the kinds).
var FollowChannelTypes = []string{"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "agenda"}

// FollowSourceKinds are the kinds a source-type rule can name instead of a channel type (`GENRES`).
var FollowSourceKinds = []string{"instant_messaging", "mailbox", "social_network", "calendar"}

// FollowSourceTypes is every value a source-type rule can carry: a channel type, a source class
// (`other`, `primary`), or a kind (`TYPES_SOURCE`).
var FollowSourceTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "agenda", "other", "primary",
	"instant_messaging", "mailbox", "social_network", "calendar",
}

// FollowWakingLevels are the levels that keep the agent's wake-ups (`REVEILLENT`).
var FollowWakingLevels = []string{"urgent", "follow"}

// DefaultFollowParticipationDays is how far back the owner's own writing in a group goes to say they
// take part in it (`regles.JOURS_PARTICIPATION`, the default of the `group_active_days` setting).
const DefaultFollowParticipationDays = 120

// FollowMessageFeatures is what a follow-up rule reads on a message (`touche` reads the same fields):
// who wrote, where, on what topic and account, and under which source class.
type FollowMessageFeatures struct {
	AuthorPersonID *int64
	EventType      string // the calendar message type: a cancellation or a modification, stored spelled
	ChannelID      *int64
	AuthorMail     string
	ChannelType    string
	ExternalRef    string
	TopicID        *int64
	AccountID      *int64
	SourceClass    string
	SocialNetwork  bool

	// Set by WithStoredFacts.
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

// FollowTeamOf is the team of a team channel, from its reference `<team id>/<channel id>` (`equipe_de`);
// the second answer is false elsewhere, and for an empty team part.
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

// FollowDomainOf is the domain of a sender address (`domaine_de`): the part after the last `@`,
// lower-cased; the second answer is false without an `@` or with nothing after it.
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

// FollowEventTypes is the message types an event-change target covers (`CHANGEMENTS`): cancelled,
// modified, or any (both). An unknown target covers none, exactly as an unknown target touches nothing.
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

// FollowRuleTouches says whether a follow-up rule applies to message features `m` (`touche`). A rule on
// an unknown axis — the word axis of before, kept closed in the table — never touches: the words of a
// message are never read.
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

// followLevelRank ranks a level by attentiveness (`_rang_niveau`): an unknown level ranks last.
func followLevelRank(level string) int {
	if idx := indexOfString(FollowLevels, level); idx >= 0 {
		return idx
	}
	return len(FollowLevels)
}

// FollowResolution is the answer of a follow-up resolution (`resoudre`): the level, and the rule that
// gave it — nil when no rule applies and the level is the caller's default.
type FollowResolution struct {
	Level string
	Rule  *FollowRule
}

// ResolveFollowRule answers the level for message features `m` among rules: the first of the rules
// that touch the message in their effective order (explicit priority, `urgent`, best anchor, more
// facts, most attentive level, lowest id; see SortFollowConditionRules). No rule touches: the given
// default level, with no rule.
//
// The converted rules are left out: each stands for the old default of a message received or read back, and speaks
// of nothing else (visum#960). Only ResolveReceivedFollow reads them.
func ResolveFollowRule(rules []FollowRule, m FollowMessageFeatures, defaultLevel string) FollowResolution {
	return resolveFollow(rules, m, defaultLevel, false)
}

// ResolveReceivedFollow is the rule of a message somebody sent, converted rules included.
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

// ResolveFollowOfStored is the rule of a message read back from the base, and the facts it was resolved on. A
// converted rule reads participation as the triage does, later writings included (visum#960).
func ResolveFollowOfStored(rules []FollowRule, m FollowMessageFeatures,
	participates bool) (FollowResolution, FollowMessageFeatures) {
	res := ResolveReceivedFollow(rules, m, "")
	if res.Rule == nil || !res.Rule.IsDefault() || !participates || m.OwnerParticipates == nil || *m.OwnerParticipates {
		return res, m
	}
	m.OwnerParticipates = &participates
	return ResolveReceivedFollow(rules, m, ""), m
}

// RulesThatExplain are the rules an explanation of this message may name.
func RulesThatExplain(rules []FollowRule, m TriageMessage, channelType string) []FollowRule {
	if !ConvertedRulesSetAside(m, channelType) {
		return rules
	}
	return slices.DeleteFunc(slices.Clone(rules), FollowRule.IsDefault)
}

// FollowGroupDecided says whether a group is decided (`groupe_decide`): a follow-up rule applies to all
// that is written in it, whoever writes — a rule on the conversation, its team, its topic, its account
// or its type. `m` carries the channel's own features.
func FollowGroupDecided(rules []FollowRule, m FollowMessageFeatures) bool {
	return ResolveFollowRule(rules, m, "").Rule != nil
}

// ImplicitFollowRules reads the `do_not_handle` topic perimeter as implicit mute rules on those topics
// (`regles_implicites`): no row, no id.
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

// FollowLineage is the rules rule id replaced, directly or not (`lignee`): parents maps a rule to the
// rule it replaced. A loop in the links stops the walk.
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

// FollowResolutionUrgency is the stored urgency a resolution writes at collection (`urgence_de`): a rule
// is required — a code default never sets an urgency.
func FollowResolutionUrgency(resolution FollowResolution) string {
	if resolution.Rule == nil {
		return "aucune" //nolint:misspell // stored urgency value, shared with Python
	}
	return FollowUrgency(resolution.Level, true)
}

// FollowRuleIDOfResolution is the id of the follow-up rule to record on a message (`regle_d_urgence`):
// the one that gives it its urgency, nil when it gives none.
func FollowRuleIDOfResolution(resolution FollowResolution) *int64 {
	if FollowResolutionUrgency(resolution) == "aucune" { //nolint:misspell // stored urgency value, shared with Python
		return nil
	}
	if resolution.Rule == nil {
		return nil
	}
	return resolution.Rule.ID
}

// FollowWakeAllowed says whether a message may wake the agent (`reveille`): its level decides — one
// exception, in a group a message that names the owner wakes with no rule, even under a checkpoint
// rule. `watch` and `mute` stay silent. mentioned is the connector's word: false when it cannot tell.
func FollowWakeAllowed(resolution FollowResolution, channelType string, mentioned bool) bool {
	if containsString(FollowWakingLevels, resolution.Level) {
		return true
	}
	if !mentioned || !containsString(GroupChannelTypes, channelType) {
		return false
	}
	return resolution.Rule == nil || resolution.Level == "checkpoint"
}

// FollowOwnerParticipates says whether the owner takes part in the group: they or their
// agent wrote in it (lastWrittenISO) within days before the message (receivedISO), or since. This only
// stands in for a decision: a follow-up rule wins over it. An unreadable instant never participates.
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

// FollowOwnerParticipatesDefault is FollowOwnerParticipates at the default participation window, for
// callers that read no setting.
func FollowOwnerParticipatesDefault(lastWrittenISO, receivedISO string) bool {
	return FollowOwnerParticipates(lastWrittenISO, receivedISO, DefaultFollowParticipationDays)
}
