// Pure test of who names and who is shown a topic under a reach (#929).
package core

import "testing"

func TestTopicInReach(t *testing.T) {
	spaces := map[int64]bool{1: true}
	named, listed, own := TopicAccess{Named: true}, TopicAccess{Named: true, Listed: true},
		TopicAccess{Named: true, Listed: true, Own: true}
	for _, c := range []struct {
		name  string
		facts TopicFacts
		want  TopicAccess
	}{
		{"shared, used nowhere", TopicFacts{}, listed},
		{"shared, used in reach", TopicFacts{UsedHere: true, Used: true}, own},
		{"shared, used elsewhere", TopicFacts{Used: true}, named},
		{"attached here, used nowhere", TopicFacts{Attached: []int64{1}}, own},
		{"attached here, used elsewhere", TopicFacts{Attached: []int64{1}, Used: true}, own},
		{"attached here and elsewhere", TopicFacts{Attached: []int64{2, 1}, Used: true}, own},
		{"attached elsewhere, used nowhere", TopicFacts{Attached: []int64{2}}, TopicAccess{}},
		{"attached elsewhere, used in reach", TopicFacts{Attached: []int64{2}, UsedHere: true, Used: true}, TopicAccess{}},
	} {
		if got := TopicInReach(c.facts, spaces); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
