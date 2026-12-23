package smsgateway

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestUnreadableMessagesAreSetAsideWithAGap(t *testing.T) {
	readable := map[string]any{"id": "sms-1", "sender": "+33639980203", "createdAt": "2026-12-10T09:30:00+01:00"}
	noID := map[string]any{"sender": "+33639980204", "createdAt": "2026-12-10T10:00:00+01:00"}
	noDate := map[string]any{"id": "sms-3", "sender": "+33639980205"}
	got := unreadableMessages([]map[string]any{readable, noID, noDate})
	if len(got) != 2 {
		t.Fatalf("unreadable messages: got %d, want 2 (the readable one is not set aside)", len(got))
	}

	byID := got[0]
	if byID.Field != "id" || !strings.HasPrefix(byID.Ref, RefPrefix+":?") {
		t.Errorf("no id: field %q, ref %q", byID.Field, byID.Ref)
	}
	if byID.Gap.Reason != core.GapUnreadableMessage || !byID.Gap.Once || byID.Gap.Channel != byID.Ref {
		t.Errorf("no id: gap %+v", byID.Gap)
	}
	if byID.Gap.From != "2026-12-10T09:00:00Z" || byID.Gap.To != byID.Gap.From {
		t.Errorf("no id: a readable date is the window of the gap, got %q → %q", byID.Gap.From, byID.Gap.To)
	}

	byDate := got[1]
	if byDate.Field != "createdAt" || byDate.Ref != RefPrefix+":sms-3" {
		t.Errorf("no date: field %q, ref %q", byDate.Field, byDate.Ref)
	}
	if byDate.Gap.From != "" || byDate.Gap.To != "" || !byDate.Gap.Once {
		t.Errorf("no date: the window stays open for the ledger to complete, got %+v", byDate.Gap)
	}
}

func TestUnreadableMessageKeyIsStableAcrossPasses(t *testing.T) {
	msg := map[string]any{"sender": "+33639980204", "contentPreview": "synthetic"}
	again := map[string]any{"contentPreview": "synthetic", "sender": "+33639980204"}
	first := unreadableMessages([]map[string]any{msg})[0].Ref
	if second := unreadableMessages([]map[string]any{again})[0].Ref; second != first {
		t.Errorf("the same message, read again, has another key: %q, %q", first, second)
	}
	other := map[string]any{"sender": "+33639980299", "contentPreview": "synthetic"}
	if unreadableMessages([]map[string]any{other})[0].Ref == first {
		t.Error("two different messages share a key")
	}
}
