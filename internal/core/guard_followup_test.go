package core

import (
	"reflect"
	"testing"
)

func TestFollowUpDue(t *testing.T) {
	loc := parisZone(t)
	const friday = "2026-10-16T10:00:00Z"
	waiting := func(change func(*FollowUpMessage)) FollowUpMessage {
		m := FollowUpMessage{ID: 1, Status: "a_repondre", ReceivedAt: friday}
		if change != nil {
			change(&m)
		}
		return m
	}
	for _, c := range []struct {
		name string
		m    FollowUpMessage
		want string
	}{
		{"over the week-end", waiting(nil), "2026-10-20T10:00:00Z"},
		{"no reception: from now", waiting(func(m *FollowUpMessage) { m.ReceivedAt = "" }), "2026-10-20T09:00:00Z"},
		{"a date set by hand", waiting(func(m *FollowUpMessage) { m.DueAt = "2026-10-30T08:00:00Z" }), "2026-10-30T08:00:00Z"},
		{"never chase", waiting(func(m *FollowUpMessage) { m.NeverChase = true }), ""},
		{"never chase, date set by hand", waiting(func(m *FollowUpMessage) { m.NeverChase, m.DueAt = true, "2026-10-30T08:00:00Z" }), ""},
		{"closed case", waiting(func(m *FollowUpMessage) { m.CaseState = CaseStateClosed }), ""},
		{"abandoned case", waiting(func(m *FollowUpMessage) { m.CaseState = CaseStateAbandoned }), ""},
		{"answered message", waiting(func(m *FollowUpMessage) { m.Status = "envoye" }), ""},
		{"closed message", waiting(func(m *FollowUpMessage) { m.Status = "clos" }), ""},
		{"ignored message", waiting(func(m *FollowUpMessage) { m.Status = "ignore" }), ""},
	} {
		if got, err := FollowUpDue(c.m, guardNow, FollowUpWorkingDays, loc, nil); err != nil || got != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, got, err, c.want)
		}
	}
	if _, err := FollowUpDue(waiting(func(m *FollowUpMessage) { m.ReceivedAt = "soon" }), guardNow, FollowUpWorkingDays, loc, nil); err == nil {
		t.Error("an unreadable reception must be an error")
	}
}

func TestDueFollowUps(t *testing.T) {
	messages := []FollowUpMessage{
		{ID: 1, Status: "a_repondre", DueAt: "2026-10-15T00:00:00Z"}, {ID: 2, Status: "a_repondre", DueAt: "2026-10-20T00:00:00Z"},
		{ID: 3, Status: "clos", DueAt: "2026-10-10T00:00:00Z"}, {ID: 4, Status: "a_repondre", DueAt: "2026-10-09T00:00:00Z", NeverChase: true},
		{ID: 5, Status: "a_repondre", DueAt: "2026-10-14T00:00:00Z"}, {ID: 6, Status: "a_repondre"}, {ID: 7, Status: "a_repondre", DueAt: guardNow},
		{ID: 8, Status: "envoye", DueAt: "2026-10-10T00:00:00Z"}, {ID: 9, Status: "ignore", DueAt: "2026-10-10T00:00:00Z"},
	}
	due, err := DueFollowUps(messages, guardNow)
	ids := []int64{}
	for _, m := range due {
		ids = append(ids, m.ID)
	}
	if err != nil || !reflect.DeepEqual(ids, []int64{5, 1, 7}) {
		t.Errorf("due = %v, %v, want [5 1 7]", ids, err)
	}
	if _, err := DueFollowUps(messages, ""); err == nil {
		t.Error("no current instant must be an error")
	}
	messages[5].DueAt = "soon"
	if _, err := DueFollowUps(messages, guardNow); err == nil {
		t.Error("an unreadable date must be an error")
	}
}

func TestHotUntil(t *testing.T) {
	owner := func(at string) HotMessage { return HotMessage{ReceivedAt: at, FromOwner: true} }
	for _, c := range []struct {
		name        string
		channelType string
		mandate     bool
		recent      []HotMessage
		want        string
	}{
		{"the owner wrote", ChannelTypeChat1a1, false, []HotMessage{owner("2026-10-16T08:50:00Z")}, "2026-10-16T09:05:00Z"},
		{"the owner wrote, then someone", ChannelTypeChat1a1, false, []HotMessage{owner("2026-10-16T08:50:00Z"), {ReceivedAt: "2026-10-16T08:55:00Z"}}, "2026-10-16T09:10:00Z"},
		{"fifteen minutes ago", ChannelTypeChat1a1, false, []HotMessage{owner("2026-10-16T08:45:00Z")}, ""},
		{"later than now", ChannelTypeChat1a1, false, []HotMessage{owner("2026-10-16T09:00:01Z")}, ""},
		{"someone, no mandate", ChannelTypeGroupChat, false, []HotMessage{{ReceivedAt: "2026-10-16T08:58:00Z"}}, ""},
		{"someone, under a mandate", ChannelTypeGroupChat, true, []HotMessage{{ReceivedAt: "2026-10-16T08:58:00Z"}}, "2026-10-16T09:13:00Z"},
		{"mail", ChannelMail, true, []HotMessage{owner("2026-10-16T08:58:00Z")}, ""},
		{"team", ChannelTypeTeam, true, []HotMessage{owner("2026-10-16T08:58:00Z")}, ""},
		{"nothing", ChannelTypeChat1a1, true, nil, ""},
	} {
		if got, err := HotUntil(c.channelType, c.mandate, c.recent, guardNow); err != nil || got != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, got, err, c.want)
		}
	}
	if _, err := HotUntil(ChannelTypeChat1a1, false, nil, "now"); err == nil {
		t.Error("an unreadable current instant must be an error")
	}
	if _, err := HotUntil(ChannelTypeChat1a1, false, []HotMessage{{ReceivedAt: "soon"}}, guardNow); err == nil {
		t.Error("an unreadable reception must be an error")
	}
}

func TestHotAfterSend(t *testing.T) {
	for _, c := range []struct {
		channelType, current string
		minutes              int
		want                 string
	}{
		{ChannelTypeChat1a1, "", 15, "2026-10-16T09:15:00Z"},
		{ChannelTypeGroupChat, "", 20, "2026-10-16T09:20:00Z"},
		{ChannelTypeChat1a1, "2026-10-16T09:30:00Z", 15, "2026-10-16T09:30:00Z"},
		{ChannelTypeChat1a1, "2026-10-16T09:05:00Z", 15, "2026-10-16T09:15:00Z"},
		{ChannelTypeGroupChat, "2026-10-16T08:00:00Z", 15, "2026-10-16T09:15:00Z"},
		{ChannelMail, "", 15, ""},
		{ChannelTypeTeam, "", 15, ""},
		{ChannelNotes, "", 15, ""},
		{ChannelAgenda, "", 15, ""},
		{ChannelTypeChat1a1, "", 0, ""},
		{ChannelTypeChat1a1, "2026-10-16T09:05:00Z", -5, "2026-10-16T09:05:00Z"},
	} {
		if got, err := HotAfterSend(c.channelType, c.current, guardNow, c.minutes); err != nil || got != c.want {
			t.Errorf("HotAfterSend(%q, %q, %d) = %q, %v, want %q", c.channelType, c.current, c.minutes, got, err, c.want)
		}
	}
	if _, err := HotAfterSend(ChannelTypeChat1a1, "soon", guardNow, 15); err == nil {
		t.Error("an unreadable window must be an error")
	}
}
