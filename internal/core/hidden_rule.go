// The lines of the matrix about a topic a client key may not name (#929): they decide as any other, and no answer to
// that key says their number, their topic or the title of their mandate.

package core

import "slices"

// HideTopicRules marks the lines of the topics hidden to the caller. The decision they give does not change.
func HideTopicRules(rules []SendRule, hidden []int64) []SendRule {
	out := slices.Clone(rules)
	for i := range out {
		if out[i].TopicID != nil && slices.Contains(hidden, *out[i].TopicID) {
			out[i].Hidden, out[i].MandateTitle = true, nil
		}
	}
	return out
}

// ShownRuleID is the number of the deciding line as an answer says it, nil for a hidden one. What is stored keeps
// RuleID.
func (m SendMode) ShownRuleID() *int64 {
	if m.HiddenRule {
		return nil
	}
	return m.RuleID
}
