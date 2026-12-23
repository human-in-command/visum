package main

import (
	"encoding/json"
	"testing"
)

func TestConversationCountLeavesTheFloorOut(t *testing.T) {
	raw := json.RawMessage(`{"sms:+33639980001":"2026-01-15T09:00:00Z","@plancher":"2026-01-15T08:00:00Z"}`)
	if got := conversationCount(raw); got != 1 {
		t.Errorf("conversationCount = %d, want 1", got)
	}
	if got := conversationCount(nil); got != 0 {
		t.Errorf("no section: %d", got)
	}
}
