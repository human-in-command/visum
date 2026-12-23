package core

import (
	"slices"
	"testing"
)

func TestSplitShownWakeupMessages(t *testing.T) {
	open := []WakeupMessageStatus{{ID: 1}, {ID: 2}, {ID: 3}}
	shown, unshown := SplitShownWakeupMessages(open, map[int64]bool{1: true, 3: true, 9: true})
	ids := func(ms []WakeupMessageStatus) []int64 {
		out := []int64{}
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}
	if !slices.Equal(ids(shown), []int64{1, 3}) || !slices.Equal(ids(unshown), []int64{2}) {
		t.Errorf("shown = %v, unshown = %v", ids(shown), ids(unshown))
	}
}

func TestKeepWakeupOpen(t *testing.T) {
	for name, c := range map[string]struct {
		unshown, shown int
		status         string
		want           bool
	}{
		"all shown":                     {0, 2, "clos", false},
		"one arrived after show":        {1, 2, "clos", true},
		"never shown, closing messages": {2, 0, "clos", true},
		"arrived after show, no status": {1, 2, "", true},
		"never shown, wake-up alone":    {2, 0, "", false},
	} {
		if got := KeepWakeupOpen(c.unshown, c.shown, c.status); got != c.want {
			t.Errorf("%s: KeepWakeupOpen = %v", name, got)
		}
	}
}
