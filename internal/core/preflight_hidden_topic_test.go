package core

import "testing"

func TestWithoutHiddenTopic(t *testing.T) {
	rule, topic, other, mandate := int64(3), int64(7), int64(8), int64(5)
	mode := SendMode{Send: SendNever, RuleID: &rule, TopicID: &topic, MandateID: &mandate,
		Explanation: []string{"rule 3 (topic 7)"}}
	got, onTopic := WithoutHiddenTopic(mode, topic, "hidden")
	if got.Send != SendNever || got.RuleID != nil || got.TopicID != nil || got.MandateID == nil {
		t.Errorf("the decision stays, the line goes: %+v", got)
	}
	if !onTopic || len(got.Explanation) != 1 || got.Explanation[0] != "hidden" {
		t.Errorf("explanation %v, on topic %v", got.Explanation, onTopic)
	}
	if _, onTopic = WithoutHiddenTopic(mode, other, "hidden"); onTopic {
		t.Error("a line of another topic is not the hidden topic's own")
	}
}
