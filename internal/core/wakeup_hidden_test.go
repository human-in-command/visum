package core

import "testing"

func TestSplitHiddenMessages(t *testing.T) {
	in := []WakeupMessage{{ID: 1}, {ID: 2}, {ID: 3}}
	shown, held := SplitHiddenMessages(in, map[int64]bool{2: true})
	if len(shown) != 2 || shown[0].ID != 1 || shown[1].ID != 3 || in[1].ID != 2 {
		t.Errorf("shown %+v from %+v", shown, in)
	}
	if len(held) != 1 || held[0].ID != 2 {
		t.Errorf("held %+v", held)
	}
}
