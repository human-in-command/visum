// What a pre-flight says of the mode of a message filed under a topic its key may not name (#929): the mode is read
// with that topic, as at the send, and the answer names neither the topic nor the lines of the matrix behind it.

package core

// WithoutHiddenTopic keeps the decision of a mode and drops what tells of the topic: the explanation gives way to one
// line, and the lines of the matrix are not named. The mandates stay, they are facts of the send; onTopic says that
// the winning line is the topic's own, so that its mandate is not shown either.
func WithoutHiddenTopic(mode SendMode, topicID int64, line string) (out SendMode, onTopic bool) {
	onTopic = mode.TopicID != nil && *mode.TopicID == topicID
	mode.Explanation = []string{line}
	mode.RuleID, mode.TopicID, mode.CommitmentRuleID = nil, nil, nil
	return mode, onTopic
}
