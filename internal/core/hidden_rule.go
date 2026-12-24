// The lines of the matrix about a topic a client key may not name (#929): they decide as any other, and no answer to
// that key says their number, their topic or the title of their mandate.

package core

import "slices"

func HideTopicRules(rules []SendRule, hidden []int64) []SendRule {
	out := slices.Clone(rules)
	for i := range out {
		if out[i].TopicID != nil && slices.Contains(hidden, *out[i].TopicID) {
			out[i].Hidden, out[i].MandateTitle = true, nil
		}
	}
	return out
}

// nil for a hidden line; what is stored keeps RuleID.
func (m SendMode) ShownRuleID() *int64 {
	if m.HiddenRule {
		return nil
	}
	return m.RuleID
}
