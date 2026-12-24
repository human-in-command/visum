package core

// A nil axis is unnamed.
type ApplicableMandateQuery struct {
	ChannelID   *int64
	ChannelType *string
	PersonIDs   []int64
	GroupIDs    []int64
	TopicID     *int64
}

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
