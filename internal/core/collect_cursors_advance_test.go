package core

import "testing"

// A pass that failed at its source never moves the cursors it would have written: the next pass reads the same
// messages again, so none is lost.
func TestAFailedPassNeverAdvancesItsCursors(t *testing.T) {
	failed := PassFailureText(CodeExternal, 503)
	if CursorsMayAdvance(true, failed) {
		t.Fatal("a pass that failed keeps its cursors, even when a collection came back")
	}
	if CursorsMayAdvance(false, failed) {
		t.Fatal("a pass that failed without a collection keeps its cursors")
	}
}

func TestASuccessfulPassAdvancesItsCursors(t *testing.T) {
	if !CursorsMayAdvance(true, "") {
		t.Fatal("a pass that read its source moves its cursors")
	}
	if CursorsMayAdvance(false, "") {
		t.Fatal("no collection means nothing to write")
	}
}
