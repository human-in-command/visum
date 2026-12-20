package main

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestRereadFailureText(t *testing.T) {
	if got := rereadFailureText(&core.ConnectorError{Reason: "the source is down"}); got != "the source is down" {
		t.Errorf("an external failure says its reason, got %q", got)
	}
	if got := rereadFailureText(errors.New("secret detail")); got != "Exception" {
		t.Errorf("any other failure says its kind only, got %q", got)
	}
}
