package store

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestReachTargetConditionsHoldWithoutAReachAndNarrowWithOne(t *testing.T) {
	open := &DB{}
	if got := open.reachTopicCondition("s"); got != "1=1" {
		t.Errorf("topic without a reach: %q", got)
	}
	if got := open.reachPersonCondition("p"); got != "1=1" {
		t.Errorf("person without a reach: %q", got)
	}
	cut := &DB{reach: &core.Reach{}}
	topic := cut.reachTopicCondition("s")
	if !strings.Contains(topic, "rt.sujet_id=s.id") || !strings.Contains(topic, "scelle_le") || !strings.Contains(topic, "NOT EXISTS (SELECT 1 FROM main.message") {
		t.Errorf("a topic in reach is carried by an unsealed message: %q", topic)
	}
	if got := cut.reachPersonCondition("p"); !strings.HasPrefix(got, "p.id NOT IN (") || !strings.Contains(got, "scelle_le") {
		t.Errorf("a sealed person is left out: %q", got)
	}
}
