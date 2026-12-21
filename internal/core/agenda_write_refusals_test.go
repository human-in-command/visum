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

func TestCalendarCapabilityMissing(t *testing.T) {
	tr := mustTranslator(t, "en")
	err := CalendarCapabilityMissing("demo", "requete_agenda", tr) //nolint:misspell // catalogue key
	app, ok := err.(*AppError)                                     //nolint:errorlint // CalendarCapabilityMissing returns *AppError directly
	if !ok {
		t.Fatalf("expected *AppError, got %T", err)
	}
	if app.Code != CodeUnsupportedCapability || app.Exit() != ExitGuardrail {
		t.Fatalf("code=%q exit=%d, want %q exit %d", app.Code, app.Exit(), CodeUnsupportedCapability, ExitGuardrail)
	}
	block := app.Block()
	if block.Code != "unsupported_capability" || block.Family != "guardrail" || block.Fix == nil || *block.Fix == "" {
		t.Fatalf("unexpected block: %+v", block)
	}
	if want := "connector “demo” does not support calendar requests"; app.Reason != want {
		t.Fatalf("reason=%q, want %q", app.Reason, want)
	}
	fallback := CalendarCapabilityMissing("demo", "lire_evenement", tr) //nolint:misspell // catalogue key
	if want := "connector “demo” does not support this operation"; fallback.Error() != want {
		t.Fatalf("fallback reason=%q, want %q", fallback.Error(), want)
	}
}
