package core

import "testing"

func TestConnectionSignsIn(t *testing.T) {
	for _, tc := range []struct{ targetNamed, tokenValid, want bool }{
		{false, false, true},
		{false, true, false},
		{true, false, true},
		{true, true, true},
	} {
		if got := ConnectionSignsIn(tc.targetNamed, tc.tokenValid); got != tc.want {
			t.Errorf("ConnectionSignsIn(%v, %v) = %v, want %v", tc.targetNamed, tc.tokenValid, got, tc.want)
		}
	}
}
