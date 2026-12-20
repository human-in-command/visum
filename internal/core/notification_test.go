package core

import (
	"strings"
	"testing"
)

func notificationTranslator(t *testing.T) *Translator {
	t.Helper()
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestDecideNotification(t *testing.T) {
	tr := notificationTranslator(t)
	cases := []struct {
		name      string
		suspended bool
		sent, cap int
		send      bool
		contains  string
	}{
		{"free", false, 0, 20, true, ""},
		{"one below the cap", false, 19, 20, true, ""},
		{"at the cap", false, 20, 20, false, NotifyHeldPrefix},
		{"over the cap", false, 25, 20, false, NotifyHeldPrefix},
		{"kill switch wins over a free cap", true, 0, 20, false, "suspended"},
		{"kill switch wins over the cap", true, 99, 20, false, "suspended"},
	}
	for _, c := range cases {
		got := DecideNotification(c.suspended, c.sent, c.cap, tr)
		if got.Send != c.send {
			t.Errorf("%s: send = %v, want %v", c.name, got.Send, c.send)
		}
		if !c.send && !strings.Contains(got.Reason, c.contains) {
			t.Errorf("%s: reason %q lacks %q", c.name, got.Reason, c.contains)
		}
		if c.send && got.Reason != "" {
			t.Errorf("%s: a sent notification carries no reason, got %q", c.name, got.Reason)
		}
	}
}

func TestNotificationTextWithHeld(t *testing.T) {
	tr := notificationTranslator(t)
	if got := NotificationTextWithHeld("wake", 0, tr); got != "wake" {
		t.Errorf("no held notification must leave the text alone, got %q", got)
	}
	got := NotificationTextWithHeld("wake", 3, tr)
	if !strings.HasPrefix(got, "3 notification(s) held") || !strings.HasSuffix(got, "\nwake") {
		t.Errorf("held summary line = %q", got)
	}
}

func TestNotificationSettings(t *testing.T) {
	tr := notificationTranslator(t)
	capCases := []struct {
		raw     string
		present bool
		want    int
		fails   bool
	}{
		{"", false, 20, false}, {"5", true, 5, false}, {" 7 ", true, 7, false},
		{"0", true, 1, false}, {"-3", true, 1, false}, {"many", true, 0, true}, {"", true, 0, true},
	}
	for _, c := range capCases {
		got, err := NotificationHourlyCap(c.raw, c.present, tr)
		if (err != nil) != c.fails || got != c.want {
			t.Errorf("cap(%q,%v) = %d, %v", c.raw, c.present, got, err)
		}
		got, err = NotificationCommandDelay(c.raw, c.present, tr)
		want := c.want
		if !c.present {
			want = 30
		}
		if (err != nil) != c.fails || got != want {
			t.Errorf("delay(%q,%v) = %d, %v", c.raw, c.present, got, err)
		}
	}
}

func TestNotesChatRef(t *testing.T) {
	tr := notificationTranslator(t)
	for raw, want := range map[string]string{"48:notes": "48:notes", " a , b": "a", ",, b ,c": "b"} {
		got, err := NotesChatRef(raw, tr)
		if err != nil || got != want {
			t.Errorf("NotesChatRef(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", " , ,"} {
		if _, err := NotesChatRef(raw, tr); err == nil {
			t.Errorf("NotesChatRef(%q) must be a configuration error", raw)
		}
	}
}

func TestRequireBridgeModeRefusesOtherModes(t *testing.T) {
	tr := notificationTranslator(t)
	if err := RequireBridgeMode("bridge", "ask", tr); err != nil {
		t.Fatalf("bridge mode must pass: %v", err)
	}
	for _, mode := range []string{"notes", "command"} {
		err := RequireBridgeMode(mode, "ask", tr)
		if err == nil || !strings.Contains(err.Error(), mode) {
			t.Errorf("mode %s must be refused naming itself, got %v", mode, err)
		}
	}
}

func TestWakeLine(t *testing.T) {
	tr := notificationTranslator(t)
	if line, refused := WakeLine("  wake 7 \n", tr); line != "wake 7" || refused != "" {
		t.Errorf("WakeLine = %q, %q", line, refused)
	}
	if line, refused := WakeLine(" \t", tr); line != "" || refused == "" {
		t.Errorf("an empty line must be refused, got %q, %q", line, refused)
	}
}
