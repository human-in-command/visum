// Pure tests of the refusals of a calendar command.

package core

import "testing"

func TestCalendarPreflightReference(t *testing.T) {
	for _, c := range []struct {
		text, want string
		ok         bool
	}{
		{" pf-12 ", "PF-12", true}, {"PF7", "PF-7", true}, {"\u0661\u0662", "PF-12", true},
		{"pf-\U0001d7d9\U0001d7da", "PF-12", true}, {"PF-é", "", false}, {"", "", false},
		{"PF-99999999999999999999", "", false},
	} {
		if got, ok := CalendarPreflightReference(c.text); got != c.want || ok != c.ok {
			t.Errorf("%q: got %q, %t", c.text, got, ok)
		}
	}
}

func TestUnsealableCalendarRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	got := UnsealableCalendarRefusal(CalendarWrite{}, tr).Error()
	if want := `unknown operation "None"`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
