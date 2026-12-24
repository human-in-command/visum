package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestReachTargetConditionsHoldWithoutAReachAndNarrowWithOne(t *testing.T) {
	open := &DB{}
	if got := open.reachTopicCondition("s") + open.reachTopicListed("s"); got != "1=11=1" {
		t.Errorf("topic without a reach: %q", got)
	}
	if got := open.reachPersonCondition("p"); got != "1=1" {
		t.Errorf("person without a reach: %q", got)
	}
	cut := &DB{reach: &core.Reach{}}
	for got, want := range map[string]string{
		cut.reachTopicCondition("s"): "s.id IN (SELECT id FROM temp.visum_reach_sujet)",
		cut.reachTopicListed("s"):    "s.id IN (SELECT id FROM temp.visum_reach_sujet WHERE montre=1)",
	} {
		if got != want {
			t.Errorf("topic under a reach: got %q, want %q", got, want)
		}
	}
	if got := cut.reachPersonCondition("p"); !strings.HasPrefix(got, "p.id NOT IN (") || !strings.Contains(got, "scelle_le") {
		t.Errorf("a sealed person is left out: %q", got)
	}
}
