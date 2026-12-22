// Pure test of the configuration warnings under the client-key gate (#799): they name accounts of the whole
// installation, so a refused call and a key with a reach are told none.
package main

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestConfWarningsStopAtTheGateAndAtAReach(t *testing.T) {
	said := []string{"[compte.home] names no provider"}
	for name, c := range map[string]struct {
		err  error
		want int
	}{
		"gate passed":          {nil, 1},
		"database unreadable":  {errors.New("locked"), 1},
		"no key":               {core.VerifyClientKey("", "", ""), 0},
		"command out of reach": {core.OutsideReachError("why"), 0},
	} {
		if got := confWarningsAfterGate(said, c.err); len(got) != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if got := confWarningsInReach(said, nil); len(got) != 1 {
		t.Errorf("without a reach: %v", got)
	}
	if got := confWarningsInReach(said, &core.Reach{}); len(got) != 0 {
		t.Errorf("under a reach: %v", got)
	}
}
