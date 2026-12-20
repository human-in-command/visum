package main

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestHasStoredImages(t *testing.T) {
	for stored, want := range map[string]bool{"": false, " ": false, "[]": false, "null": false, `[{"nom":"a.png"}]`: true} {
		if got := hasStoredImages(stored); got != want {
			t.Errorf("hasStoredImages(%q) = %v, want %v", stored, got, want)
		}
	}
}

func TestRereadFailureText(t *testing.T) {
	if got := rereadFailureText(&core.ConnectorError{Reason: "the source is down"}); got != "the source is down" {
		t.Errorf("an external failure says its reason, got %q", got)
	}
	if got := rereadFailureText(errors.New("secret detail")); got != "Exception" {
		t.Errorf("any other failure says its kind only, got %q", got)
	}
}
