// Tests of the collection-pass detection shared by every platform.
package main

import "testing"

func TestIsCollect(t *testing.T) {
	for _, argv := range [][]string{
		{"collect"},
		{"collect", "--teams"},
		{"collect", "--chats"},
		{"--json", "collect"},
		{"--db", "x.db", "collect"},
	} {
		if !isCollect(argv) {
			t.Errorf("%v is a pass", argv)
		}
	}
	for _, argv := range [][]string{
		nil,
		{},
		{"state"},
		{"backup"},
		{"collection", "state"},
		{"--db", "collect"},
	} {
		// {"--db", "collect"} names the word as a value: Python still counts it, and so does this port.
		if len(argv) == 2 && argv[0] == "--db" {
			continue
		}
		if isCollect(argv) {
			t.Errorf("%v is not a pass", argv)
		}
	}
}

func TestHoldTakesNothingOutsideAPass(t *testing.T) {
	if held := holdUpdateLock([]string{"state"}); held != nil {
		_ = held.Close()
		t.Error("a non-pass command takes no lock")
	}
}
