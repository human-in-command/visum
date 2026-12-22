package store

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestGapResumeCursorKeepsOnlyAPositionToResume(t *testing.T) {
	oldest := "2026-03-02T10:00:00Z"
	cut := &core.HistoryCursor{State: "en_cours", Oldest: &oldest, Suite: "page-2"}
	if got := gapResumeCursor(cut); got != cut {
		t.Errorf("a cut fill must keep its position, got %+v", got)
	}
	for _, state := range []string{"fait", "illisible"} {
		if got := gapResumeCursor(&core.HistoryCursor{State: state, Oldest: &oldest}); got != nil {
			t.Errorf("state %q must start again, got %+v", state, got)
		}
	}
	if got := gapResumeCursor(nil); got != nil {
		t.Errorf("no cursor must stay nil, got %+v", got)
	}
}
