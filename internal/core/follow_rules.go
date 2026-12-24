// Follow-up rules as the triage reads them (ported from `assistant/noyau/suivi.py`, visum#26): the
// rule label, the channel kind, the code-default level when no rule applies, and whether a stored
// urgency is still carried by a rule in force. Pure: rules are values handed in by the caller.

package core

// FollowRule is one active follow-up rule as the urgency check reads it.
type FollowRule struct {
	ID             *int64
	Axis           string
	Target         string
	PersonID       *int64
	ConversationID *int64
	TopicID        *int64
	AccountID      *int64
	Level          string
	Implicit       string
	UrgencyRuleID  *int64
	ReplacedIDs    []int64
	// Conditions are the stored condition rows of the rule; nil for a rule read by its axis alone.
	Conditions *FollowConditions
	Priority   *int64
	// Origin is empty for a rule somebody set, FollowOriginDefault or FollowOriginConfirmed for a converted one.
	Origin string
}

// The stored origins of the rules the upgrade of visum#960 wrote.
const (
	FollowOriginDefault   = "defaut"          //nolint:misspell // stored value, French like the schema
	FollowOriginConfirmed = "defaut_confirme" //nolint:misspell // stored value, French like the schema
)

// IsDefault ranks a converted rule after every rule somebody set; a priority given to it claims it.
func (r FollowRule) IsDefault() bool { return r.Origin != "" && r.Priority == nil }

// Label is `suivi.libelle_regle` for this rule: the target is the last of person, conversation, topic
// and account that is set, else the rule's own target text.
func (r FollowRule) Label() TriageRuleLabel {
	target := NullValue()
	if r.Target != "" {
		target = StringValue(r.Target)
	}
	for _, id := range []*int64{r.PersonID, r.ConversationID, r.TopicID, r.AccountID} {
		if id != nil {
			target = IntValue(*id)
		}
	}
	return TriageRuleLabel{ID: r.ID, Axis: r.Axis, Target: target, Implicit: r.Implicit}
}

// ChannelKind is the kind of a channel (`suivi.genre`): "calendar", "mailbox", "instant_messaging" or
// "social_network"; the second answer is false for any other type.
func ChannelKind(channelType string, socialNetwork bool) (string, bool) {
	switch channelType {
	case "agenda":
		return "calendar", true
	case "chat_1a1", "chat_groupe", "canal_equipe", "conversation_mail":
		if socialNetwork {
			return "social_network", true
		}
		if channelType == "conversation_mail" {
			return "mailbox", true
		}
		return "instant_messaging", true
	default:
		return "", false
	}
}

// FollowFeatures is what the code-default follow level reads.
type FollowFeatures struct {
	Known             bool
	Automated         bool
	AuthorNature      string
	SourceClass       string
	OwnerRole         string
	ChannelType       string
	OwnerParticipates bool
	SocialNetwork     bool
	MeetingAnswer     bool // a refusal or a tentative answer without text
}

// DefaultFollowLevel is the level with no rule. It never mutes (visum#960): silence is a rule somebody can see.
func DefaultFollowLevel(f FollowFeatures) string {
	if f.MeetingAnswer {
		return "checkpoint"
	}
	if f.Automated || f.AuthorNature == "machine" || f.AuthorNature == "liste" {
		return "watch"
	}
	if !f.Known && f.SourceClass == "other" {
		return "checkpoint"
	}
	copie := f.OwnerRole == "cc"
	groupSilent := containsString(GroupChannelTypes, f.ChannelType) && !f.OwnerParticipates
	if !f.Known && (copie || groupSilent) {
		return "watch"
	}
	if !f.Known {
		if f.ChannelType == "chat_1a1" {
			if kind, ok := ChannelKind("chat_1a1", f.SocialNetwork); ok && kind == "instant_messaging" {
				return "follow"
			}
		}
		return "checkpoint"
	}
	if copie || groupSilent {
		return "watch"
	}
	return "follow"
}

// followLevelState maps a follow-up level to the state and cause it gives an open message.
var followLevelState = map[string][2]string{
	"mute":       {StateInformational, "mute"},
	"watch":      {StateToRead, "watch"},
	"checkpoint": {StateToHandle, "checkpoint"},
	"follow":     {StateToHandle, "follow"},
}

// followDefaultLevel maps a state to the level its code default stands for.
var followDefaultLevel = map[string]string{
	StateToHandle:      "follow",
	StateToRead:        "watch",
	StateInformational: "mute",
}

// FollowUrgency is the urgency a resolution writes at collection: immediate for an urgent rule, point
// for an explicit checkpoint rule, else none.
func FollowUrgency(level string, hasRule bool) string {
	if !hasRule {
		return "aucune" //nolint:misspell // stored urgency value, shared with Python
	}
	switch level {
	case "urgent":
		return "immediate"
	case "checkpoint":
		return "point"
	default:
		return "aucune" //nolint:misspell // stored urgency value, shared with Python
	}
}

// ruleCarriesUrgency reports whether an active rule still carries the urgency rule rid gave.
func ruleCarriesUrgency(rule FollowRule, rid int64, urgency string) bool {
	mine := rule.ID != nil && *rule.ID == rid
	for _, replaced := range rule.ReplacedIDs {
		if replaced == rid {
			mine = true
		}
	}
	if !mine {
		return false
	}
	return rule.Level == "urgent" || FollowUrgency(rule.Level, true) == urgency
}

// UrgencyActive is the stored urgency of a message if a rule still in force carries it, else none.
func UrgencyActive(m TriageMessage, level string, rules []FollowRule) string {
	urgency := m.Urgency
	if urgency != "immediate" && urgency != "point" {
		return urgency
	}
	if level == "urgent" || (level == "checkpoint" && urgency == "point") {
		return urgency
	}
	inForce := false
	switch {
	case m.FollowRuleID != nil && m.ChannelType == "agenda":
		for _, r := range rules {
			if ruleCarriesUrgency(r, *m.FollowRuleID, urgency) {
				inForce = true
			}
		}
	case m.UrgencyRuleID != nil:
		for _, r := range rules {
			if r.UrgencyRuleID != nil && *r.UrgencyRuleID == *m.UrgencyRuleID {
				inForce = true
			}
		}
	default:
		if m.ChannelType == "agenda" {
			for _, r := range rules {
				if r.Axis == "event_change" && FollowUrgency(r.Level, true) == urgency {
					inForce = true
				}
			}
		}
	}
	if inForce {
		return urgency
	}
	return "aucune" //nolint:misspell // stored urgency value, shared with Python
}
