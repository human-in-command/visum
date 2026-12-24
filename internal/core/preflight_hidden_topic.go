// Privacy (#929): the answer names neither the hidden topic nor the matrix lines behind it.

package core

// Names no matrix line and shows no mandate of the hidden topic (#929).
func WithoutHiddenTopic(mode SendMode, topicID int64, line string) (out SendMode, onTopic bool) {
	onTopic = mode.TopicID != nil && *mode.TopicID == topicID
	mode.Explanation = []string{line}
	mode.RuleID, mode.TopicID, mode.CommitmentRuleID = nil, nil, nil
	return mode, onTopic
}
