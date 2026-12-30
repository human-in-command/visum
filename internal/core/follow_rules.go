package core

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

func (r FollowRule) IsDefault() bool { return r.Origin != "" && r.Priority == nil }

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

// DefaultFollowLevel never mutes (visum#960): silence is a rule somebody can see.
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

var followLevelState = map[string][2]string{
	"mute":       {StateInformational, "mute"},
	"watch":      {StateToRead, "watch"},
	"checkpoint": {StateToHandle, "checkpoint"},
	"follow":     {StateToHandle, "follow"},
}

var followDefaultLevel = map[string]string{
	StateToHandle:      "follow",
	StateToRead:        "watch",
	StateInformational: "mute",
}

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

func UrgencyActive(m TriageMessage, level string, rules []FollowRule) string {
	urgency := m.Urgency
	if urgency != "immediate" && urgency != "point" {
		return urgency
	}
	if level == "urgent" || (level == "checkpoint" && urgency == "point") {
		return urgency
	}
	if urgencyInForce(m, urgency, rules) {
		return urgency
	}
	return "aucune" //nolint:misspell // stored urgency value, shared with Python
}

func urgencyInForce(m TriageMessage, urgency string, rules []FollowRule) bool {
	switch {
	case m.FollowRuleID != nil && m.ChannelType == "agenda":
		for _, r := range rules {
			if ruleCarriesUrgency(r, *m.FollowRuleID, urgency) {
				return true
			}
		}
	case m.UrgencyRuleID != nil:
		for _, r := range rules {
			if r.UrgencyRuleID != nil && *r.UrgencyRuleID == *m.UrgencyRuleID {
				return true
			}
		}
	default:
		if m.ChannelType == "agenda" {
			for _, r := range rules {
				if r.Axis == "event_change" && FollowUrgency(r.Level, true) == urgency {
					return true
				}
			}
		}
	}
	return false
}
