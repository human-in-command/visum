package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestWakeupFamilyAndDeliveredFilters(t *testing.T) {
	if got := wakeupFamilyFilter("reel"); got != "COALESCE(detail,'')<>'ombre'" { //nolint:misspell // stored family value
		t.Errorf("real family filter: got %q", got)
	}
	if got := wakeupFamilyFilter("ombre"); got != "COALESCE(detail,'')='ombre'" { //nolint:misspell // stored family value
		t.Errorf("shadow family filter: got %q", got)
	}
	if got := wakeupDeliveredFilter("reel"); got != "(r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL)" { //nolint:misspell // stored family value
		t.Errorf("real delivered filter: got %q", got)
	}
	if got := wakeupDeliveredFilter("ombre"); got != "((r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL) OR COALESCE(r.detail,'')='ombre')" { //nolint:misspell // stored family value
		t.Errorf("shadow delivered filter: got %q", got)
	}
}

func TestFilterHistoryTodayAndResignLinkCounting(t *testing.T) {
	rows := []map[string]any{
		{"le": "2026-10-16T08:00:00Z", "apres": "08:00"},
		{"le": "2026-10-15T18:00:00Z", "apres": "18:00"},
		{"le": "invalid-date", "apres": "bad"},
	}
	got := filterHistoryToday(rows, "2026-10-16", time.UTC)
	if !reflect.DeepEqual(got, []string{"08:00"}) {
		t.Errorf("filterHistoryToday: got %+v, want [08:00]", got)
	}

	links := []map[string]any{
		{"reveil_id": int64(5), "message_id": int64(10), "urgence": "immediate", "canal_id": int64(2)},
		{"reveil_id": int64(5), "message_id": int64(11), "urgence": "normale", "canal_id": int64(3)}, //nolint:misspell // stored urgency
		{"reveil_id": int64(5), "message_id": int64(12), "urgence": "immediate", "canal_id": int64(4)},
	}
	answered := map[int64]bool{10: true}
	openChans := map[int64]bool{2: true, 4: false}
	n, urgentOpen := countResignLinks(5, links, answered, openChans)
	if n != 2 || urgentOpen {
		t.Errorf("countResignLinks: got (n=%d, urgentOpen=%v), want (2, false)", n, urgentOpen)
	}
	openChans[4] = true
	n, urgentOpen = countResignLinks(5, links, answered, openChans)
	if n != 2 || !urgentOpen {
		t.Errorf("countResignLinks with open urgent: got (n=%d, urgentOpen=%v), want (2, true)", n, urgentOpen)
	}
}

func TestGroupAndUrgentChannelIDs(t *testing.T) {
	msgs := []core.WakeupMessage{
		{ID: 1, ChannelID: 9, ChannelType: core.ChannelTypeGroupChat, Urgency: "normale"}, //nolint:misspell // stored urgency
		{ID: 2, ChannelID: 3, ChannelType: core.ChannelTypeTeam, Urgency: "immediate"},
		{ID: 3, ChannelID: 5, ChannelType: core.ChannelTypeChat1a1, Urgency: "immediate"},
		{ID: 4, ChannelID: 9, ChannelType: core.ChannelTypeGroupChat, Urgency: "normale"}, //nolint:misspell // stored urgency
	}
	if got := groupChannelIDsOf(msgs); !reflect.DeepEqual(got, []int64{3, 9}) {
		t.Errorf("groupChannelIDsOf: got %+v, want [3 9]", got)
	}
	if got := urgentChannelIDs(msgs); !reflect.DeepEqual(got, []int64{3, 5}) {
		t.Errorf("urgentChannelIDs: got %+v, want [3 5]", got)
	}
}

func TestParseQuietMinutes(t *testing.T) {
	if got := parseQuietMinutes("0"); got != 0 {
		t.Errorf("zero quiet minutes must stay 0: got %d", got)
	}
	if got := parseQuietMinutes(" 5 "); got != 5 {
		t.Errorf("explicit quiet minutes: got %d, want 5", got)
	}
	if got := parseQuietMinutes("bad"); got != core.CalmMinutes {
		t.Errorf("corrupt quiet minutes must fall back to default: got %d", got)
	}
	if got := parseQuietMinutes("-1"); got != core.CalmMinutes {
		t.Errorf("negative quiet minutes must fall back to default: got %d", got)
	}
}
