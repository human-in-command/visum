// The applicable-mandate filter of the message context (ported from the
// applicable-mandates helper of `assistant/services_etat.py`), pure: the matrix rules that aim at this channel, this type, these
// people (or their groups) or this topic — plus the pure system defaults, which aim everywhere. It
// lists what applies; it resolves nothing and decides no send.

package core

// ApplicableMandateQuery is the axes an applicable-mandate question may name. A nil axis is unnamed.
type ApplicableMandateQuery struct {
	ChannelID   *int64
	ChannelType *string
	PersonIDs   []int64
	GroupIDs    []int64
	TopicID     *int64
}

// ApplicableMandateRules is the rules of the matrix that aim at the query, in matrix order.
func ApplicableMandateRules(rules []SendRule, query ApplicableMandateQuery) []SendRule {
	people := idSet(query.PersonIDs)
	groups := idSet(query.GroupIDs)
	out := []SendRule{}
	for _, rule := range rules {
		aims := (query.ChannelID != nil && rule.ChannelID != nil && *rule.ChannelID == *query.ChannelID) ||
			(query.ChannelType != nil && rule.ChannelType != nil && *rule.ChannelType == *query.ChannelType) ||
			(rule.PersonID != nil && people[*rule.PersonID]) ||
			(rule.GroupID != nil && groups[*rule.GroupID]) ||
			(query.TopicID != nil && rule.TopicID != nil && *rule.TopicID == *query.TopicID)
		pureDefault := rule.SystemDefault && rule.ChannelID == nil && rule.ChannelType == nil &&
			rule.PersonID == nil && rule.GroupID == nil && rule.TopicID == nil
		if aims || pureDefault {
			out = append(out, rule)
		}
	}
	return out
}
