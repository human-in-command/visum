package core

import (
	"slices"
	"strings"
	"testing"
)

// A topic A on the message and a topic B declared, with "never" on A, on B, on both or on neither: the pre-flight keeps
// the strictest, and a hidden line is never described.
func TestNeverOnEitherTopicOfAnAnswer(t *testing.T) {
	a, b, mandate, title, active := int64(1), int64(2), int64(9), "Secret title", MandateStateActive
	for _, c := range []struct {
		never []int64
		want  string
	}{
		{[]int64{a}, SendNever}, {[]int64{b}, SendNever}, {[]int64{a, b}, SendNever}, {nil, SendProposal},
	} {
		rules := []SendRule{}
		for _, id := range c.never {
			topic := id
			rules = append(rules, SendRule{ID: 40 + id, TopicID: &topic, Send: SendNever, Mark: MarkNinja,
				MandateID: &mandate, MandateTitle: &title, MandateState: &active})
		}
		rules = HideTopicRules(rules, []int64{a})
		read := func(topic int64) SendMode {
			return ResolveSendMode(rules, SendContext{TopicID: &topic}, "")
		}
		got, _ := AnnouncedMode(read(a), read(b))
		if got.Send != c.want {
			t.Errorf("never on %v: %s, want %s", c.never, got.Send, c.want)
		}
		onA := read(a)
		said := strings.Join(onA.Explanation, " ")
		if strings.Contains(said, title) || strings.Contains(said, "rule 41") {
			t.Errorf("a hidden line is described: %s", said)
		}
		if onA.ShownRuleID() != nil {
			t.Errorf("the number of a hidden line is said")
		}
		if decides := slices.Contains(c.never, a); decides != onA.HiddenRule || decides != (onA.RuleID != nil) {
			t.Errorf("never on %v: the hidden line decides %v, got %+v", c.never, decides, onA)
		}
		if onB := read(b); onB.RuleID != nil && onB.ShownRuleID() == nil {
			t.Errorf("a line the key may name keeps its number")
		}
	}
}
