// Pure unit tests of the applicable-mandate filter: each axis aims, unrelated rules stay out, and a
// pure system default always applies.
package core

import "testing"

func TestApplicableMandateRulesAxes(t *testing.T) {
	channel := int64(10)
	otherChannel := int64(20)
	person := int64(7)
	group := int64(3)
	topic := int64(42)
	mailType := "conversation_mail" //nolint:misspell // stored channel type, shared with Python
	rules := []SendRule{
		{ID: 1, ChannelID: &channel},
		{ID: 2, ChannelID: &otherChannel},
		{ID: 3, ChannelType: &mailType},
		{ID: 4, PersonID: &person},
		{ID: 5, GroupID: &group},
		{ID: 6, TopicID: &topic},
		{ID: 7, SystemDefault: true},
		{ID: 8, SystemDefault: true, ChannelID: &otherChannel},
	}
	channelType := "chat_1a1" //nolint:misspell // stored channel type, shared with Python
	got := ApplicableMandateRules(rules, ApplicableMandateQuery{
		ChannelID: &channel, ChannelType: &channelType,
		PersonIDs: []int64{7}, GroupIDs: []int64{3}, TopicID: &topic,
	})
	ids := []int64{}
	for _, rule := range got {
		ids = append(ids, rule.ID)
	}
	want := []int64{1, 4, 5, 6, 7}
	if len(ids) != len(want) {
		t.Fatalf("aiming rules: %v want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("aiming rules: %v want %v", ids, want)
		}
	}
	byType := ApplicableMandateRules(rules, ApplicableMandateQuery{ChannelType: &mailType})
	if len(byType) != 2 || byType[0].ID != 3 || byType[1].ID != 7 {
		t.Fatalf("by type plus the pure default: %+v", byType)
	}
}
