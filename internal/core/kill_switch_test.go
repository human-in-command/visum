package core

import "testing"

func TestKillSwitchOn(t *testing.T) {
	cases := map[string]bool{"1": true, "0": false, "": false, " 1": false, "1 ": false, "true": false, "01": false}
	for value, want := range cases {
		if got := KillSwitchOn(value); got != want {
			t.Errorf("KillSwitchOn(%q) = %v, want %v", value, got, want)
		}
	}
}
