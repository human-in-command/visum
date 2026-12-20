package store

import "testing"

func TestPythonJSONStringsMatchesPythonSeparators(t *testing.T) {
	got, err := pythonJSONStrings([]string{"writing", "meeting"})
	if err != nil || got != `["writing", "meeting"]` {
		t.Fatalf("got %q %v", got, err)
	}
	if got, _ := pythonJSONStrings(nil); got != "[]" {
		t.Fatalf("empty list: %q", got)
	}
}
