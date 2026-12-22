package core

import (
	"strings"
	"testing"
	"time"
)

// wakeAt is an instant some seconds after the start of the wake-up fixtures, a working Friday at 18:00 in Paris.
func wakeAt(seconds int) string {
	return ToUTCISO(time.Date(2026, 10, 16, 16, 0, 0, 0, time.UTC).Add(time.Duration(seconds) * time.Second))
}

func TestShouldPostpone(t *testing.T) {
	for _, c := range []struct {
		name            string
		last, postponed string
		now             string
		want            bool
	}{
		{"quiet for two minutes", wakeAt(0), "", wakeAt(120), false},
		{"quiet for long", wakeAt(0), "", wakeAt(600), false},
		{"one second short of quiet", wakeAt(0), "", wakeAt(119), true},
		{"just received", wakeAt(100), "", wakeAt(110), true},
		{"still moving, postponed for less than four minutes", wakeAt(230), wakeAt(100), wakeAt(239), true},
		{"still moving, postponed for four minutes", wakeAt(339), wakeAt(100), wakeAt(340), false},
		{"still moving, postponed for longer", wakeAt(399), wakeAt(100), wakeAt(400), false},
		{"received in the future", wakeAt(500), "", wakeAt(400), true},
	} {
		got, err := ShouldPostpone(c.last, c.postponed, c.now, CalmMinutes, MaxPostponeMinutes)
		if err != nil || got != c.want {
			t.Errorf("%s: %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	for _, c := range [][3]string{{"", "", wakeAt(0)}, {wakeAt(0), "", "now"}, {wakeAt(0), "before", wakeAt(1)}} {
		if _, err := ShouldPostpone(c[0], c[1], c[2], CalmMinutes, MaxPostponeMinutes); err == nil {
			t.Errorf("ShouldPostpone(%q) must be an error", c)
		}
	}
}

func TestReactiveWindow(t *testing.T) {
	tr := mustTranslator(t, "en")
	for until, want := range map[string]bool{"": false, wakeAt(1): true, wakeAt(0): false, wakeAt(-1): false} {
		if got, err := IsReactive(until, wakeAt(0)); err != nil || got != want {
			t.Errorf("IsReactive(%q) = %v, %v, want %v", until, got, err, want)
		}
	}
	if _, err := IsReactive("later", wakeAt(0)); err == nil {
		t.Error("an unreadable end must be an error")
	}
	for _, c := range []struct {
		current string
		now     int
		minutes int
		want    string
	}{
		{"", 0, ReactiveDefaultMinutes, wakeAt(1800)},
		{"", 600, 5, wakeAt(900)},
		{"", 0, 1, wakeAt(60)},
		{"", 0, ReactiveMaxMinutes, wakeAt(7200)},
		{wakeAt(1800), 600, 5, wakeAt(1800)},  // never shortened
		{wakeAt(1800), 600, 30, wakeAt(2400)}, // extended
		{wakeAt(1800), 600, 20, wakeAt(1800)}, // same end
		{wakeAt(-60), 0, 10, wakeAt(600)},     // over: replaced
	} {
		if got, err := ReactiveEnd(c.current, wakeAt(c.now), c.minutes, tr); err != nil || got != c.want {
			t.Errorf("ReactiveEnd(%q, +%d, %d) = %q, %v, want %q", c.current, c.now, c.minutes, got, err, c.want)
		}
	}
	for _, minutes := range []int{0, -5, 121, 600} {
		if got, err := ReactiveEnd("", wakeAt(0), minutes, tr); err == nil || got != "" || !strings.Contains(err.Error(), "120") {
			t.Errorf("ReactiveEnd for %d minutes = %q, %v, want an error with the bound", minutes, got, err)
		}
	}
	if _, err := ReactiveEnd("", "now", 5, tr); err == nil {
		t.Error("an unreadable instant must be an error")
	}
	if _, err := ReactiveEnd("later", wakeAt(0), 5, tr); err == nil {
		t.Error("an unreadable window must be an error")
	}
}

func TestConversationPace(t *testing.T) {
	for _, c := range []struct {
		last string
		want bool
	}{{"", false}, {wakeAt(-30 * 60), true}, {wakeAt(-120*60 + 1), true}, {wakeAt(-120 * 60), false}, {wakeAt(-121 * 60), false}} {
		if got, err := PaceHolds(ConversationPace{Minutes: 120, LastWakeupAt: c.last}, wakeAt(0)); err != nil || got != c.want {
			t.Errorf("PaceHolds after %q = %v, %v, want %v", c.last, got, err, c.want)
		}
	}
	if _, err := PaceHolds(ConversationPace{Minutes: 5, LastWakeupAt: "before"}, wakeAt(0)); err == nil {
		t.Error("an unreadable wake-up must be an error")
	}
	if _, err := PaceHolds(ConversationPace{Minutes: 5, LastWakeupAt: wakeAt(0)}, ""); err == nil {
		t.Error("no current instant must be an error")
	}
	for _, c := range []struct {
		name string
		m    WakeupMessage
		want bool
	}{
		{"group, owner not named", WakeupMessage{ChannelType: ChannelTypeGroupChat, MentionsOwner: ptr(false)}, false},
		{"team, owner not named", WakeupMessage{ChannelType: ChannelTypeTeam, MentionsOwner: ptr(false)}, false},
		{"group, owner named", WakeupMessage{ChannelType: ChannelTypeGroupChat, MentionsOwner: ptr(true)}, true},
		{"group, nobody knows", WakeupMessage{ChannelType: ChannelTypeGroupChat}, true},
		{"group, urgent", WakeupMessage{ChannelType: ChannelTypeGroupChat, MentionsOwner: ptr(false), Urgency: urgencyImmediate}, true},
		{"one to one", WakeupMessage{ChannelType: ChannelTypeChat1a1, MentionsOwner: ptr(false)}, true},
		{"mail", WakeupMessage{ChannelType: ChannelMail, MentionsOwner: ptr(false)}, true},
		{"unknown type", WakeupMessage{MentionsOwner: ptr(false)}, true},
	} {
		if got := EscapesPace(c.m); got != c.want {
			t.Errorf("EscapesPace, %s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWakeupReasonOf(t *testing.T) {
	for _, c := range []struct {
		m    WakeupMessage
		want string
	}{
		{WakeupMessage{}, ""},
		{WakeupMessage{Urgency: "aucune"}, ""}, //nolint:misspell // stored value shared with Python
		{WakeupMessage{ToScope: true}, WakeupTopicToScope},
		{WakeupMessage{ToScope: true, Incoming: true}, WakeupIncoming},
		{WakeupMessage{ToScope: true, Incoming: true, Urgency: urgencyImmediate}, WakeupUrgent},
		{WakeupMessage{ToScope: true, Incoming: true, Urgency: urgencyImmediate, AutoMandate: true}, WakeupAutoChannel},
	} {
		if got := WakeupReasonOf(c.m); got != c.want {
			t.Errorf("WakeupReasonOf(%+v) = %q, want %q", c.m, got, c.want)
		}
	}
}

func TestIncomingMessageWakes(t *testing.T) {
	const owner = "owner@example.com"
	chat := func(change func(*IncomingMessage)) IncomingMessage {
		m := IncomingMessage{Sender: senderOther, AuthorName: "Noor Essai", AuthorNature: "humain", ChannelType: ChannelTypeChat1a1, OwnerAddresses: []string{owner}}
		if change != nil {
			change(&m)
		}
		return m
	}
	mail := func(change func(*IncomingMessage)) IncomingMessage {
		return chat(func(m *IncomingMessage) {
			m.ChannelType, m.AuthorMail, m.Recipients = ChannelMail, "noor@example.com", []MessageRecipient{{Mail: owner, Role: "to"}}
			if change != nil {
				change(m)
			}
		})
	}
	group := func(followed bool, change func(*IncomingMessage)) IncomingMessage {
		return chat(func(m *IncomingMessage) {
			m.ChannelType, m.GroupFollowed = ChannelTypeGroupChat, followed
			if change != nil {
				change(m)
			}
		})
	}
	for _, c := range []struct {
		name string
		m    IncomingMessage
		want bool
	}{
		{"one to one", chat(nil), true},
		{"the owner", chat(func(m *IncomingMessage) { m.Sender = notesAuthorOwner }), false},
		{"the agent", chat(func(m *IncomingMessage) { m.Sender = notesAuthorAssistant }), false},
		{"no sender", chat(func(m *IncomingMessage) { m.Sender = "" }), false},
		{"a machine", chat(func(m *IncomingMessage) { m.AuthorNature = natureMachine }), false},
		{"a declared list", chat(func(m *IncomingMessage) { m.AuthorNature = "liste" }), false}, //nolint:misspell // stored nature, shared with Python
		// visum#687: declared nature, not the address
		{"a technical-looking address is a person", chat(func(m *IncomingMessage) { m.AuthorMail = "no-reply@example.com" }), true}, // visum#687
		{"mail to the owner", mail(nil), true},
		{"mail, focused", mail(func(m *IncomingMessage) { m.Classification = "focused" }), true},
		{"mail, other", mail(func(m *IncomingMessage) { m.Classification = "other" }), false},
		{"mail, in copy", mail(func(m *IncomingMessage) { m.Recipients[0].Role = "cc" }), false},
		{"mail to a list", mail(func(m *IncomingMessage) { m.Recipients[0].Mail = "list@example.com" }), false},
		{"mail of a declared list", mail(func(m *IncomingMessage) { m.AuthorNature = "liste" }), false}, //nolint:misspell // stored nature, shared with Python
		// visum#687: declared nature, not the address
		{"mail of a machine", mail(func(m *IncomingMessage) { m.AuthorNature = natureMachine }), false},
		{"silent group", group(false, nil), false},
		{"followed group", group(true, nil), true},
		{"followed team", group(true, func(m *IncomingMessage) { m.ChannelType = ChannelTypeTeam }), true},
		{"silent team", group(false, func(m *IncomingMessage) { m.ChannelType = ChannelTypeTeam }), false},
		{"followed group, a machine", group(true, func(m *IncomingMessage) { m.AuthorNature = natureMachine }), false},
		{"followed group, a declared list", group(true, func(m *IncomingMessage) { m.AuthorNature = "liste" }), false}, //nolint:misspell // stored nature, shared with Python
		// visum#687: declared nature, not the address
		{"notes", group(true, func(m *IncomingMessage) { m.ChannelType = ChannelNotes }), false},
		{"calendar", group(true, func(m *IncomingMessage) { m.ChannelType = ChannelAgenda }), false},
	} {
		if got := IncomingMessageWakes(c.m); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestWakeupSignalLine(t *testing.T) {
	tr := mustTranslator(t, "en")
	if line := WakeupSignalLine(12, WakeupUrgent, tr); !strings.Contains(line, "12") || !strings.Contains(line, WakeupUrgent) {
		t.Errorf("signal = %q", line)
	}
	// Stored reasons stay stored; the line shows them in English, unchanged in French. Whole lines are
	// compared: "checkpoint" itself contains "point", so a substring check proves nothing.
	for reason, want := range map[string][2]string{
		WakeupHealth:     {"wakeup 7: health", "réveil 7 : sante"},     //nolint:misspell // stored reasons shared with Python
		WakeupCheckpoint: {"wakeup 7: checkpoint", "réveil 7 : point"}, //nolint:misspell // stored reasons shared with Python
	} {
		if line := WakeupSignalLine(7, reason, tr); line != want[0] {
			t.Errorf("%q: signal = %q, want %q", reason, line, want[0])
		}
		if line := WakeupSignalLine(7, reason, mustTranslator(t, "fr")); line != want[1] {
			t.Errorf("%q: French signal = %q, want %q", reason, line, want[1])
		}
	}
	if n := len([]rune(WakeupSignalLine(1, strings.Repeat("é", 500), tr))); n != wakeupSignalChars {
		t.Errorf("signal of %d characters, want %d", n, wakeupSignalChars)
	}
}
