package core

import "testing"

func TestSourceSearchAsk(t *testing.T) {
	for _, c := range []struct {
		limit       int
		mayLeaveOut bool
		want        int
	}{{20, false, 20}, {20, true, 70}, {0, true, 0}, {-1, true, -1}} {
		if got := SourceSearchAsk(c.limit, c.mayLeaveOut); got != c.want {
			t.Errorf("SourceSearchAsk(%d, %t) = %d, want %d", c.limit, c.mayLeaveOut, got, c.want)
		}
	}
}
