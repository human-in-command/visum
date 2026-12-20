// Unit tests of the pure rules of the memory writes: the write-resolution decision and the
// deadline reading. No database, no clock: the instants are injected.

package core

import (
	"errors"
	"strings"
	"testing"
)

func TestWriteResolutionRefusesOnlyAnApproximateFuzzyMatch(t *testing.T) {
	cases := []struct {
		fuzzy bool
		score float64
		ok    bool
	}{
		{false, 0, true},    // an exact reference always writes
		{false, 0.5, true},  // the score of an exact reference is never read
		{true, 1.0, true},   // a perfect fuzzy match writes
		{true, 0.99, false}, // an approximate match never writes
		{true, 0.8, false},  // the resolution threshold is not enough for a write
	}
	for _, c := range cases {
		if got := WriteResolutionOK(c.fuzzy, c.score); got != c.ok {
			t.Errorf("WriteResolutionOK(%v, %v) = %v, want %v", c.fuzzy, c.score, got, c.ok)
		}
	}
}

func TestDeadlineInstantReadsADayAsNineAndATextAsWritten(t *testing.T) {
	paris, err := LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	// A plain day is that local day at 9h (winter zone: 9h Paris is 8h UTC).
	day, err := DeadlineInstant("2026-10-20", paris)
	if err != nil {
		t.Fatalf("a plain day: %v", err)
	}
	if day != "2026-10-20T07:00:00Z" {
		t.Errorf("a plain day: got %q, want the 9h Paris instant", day)
	}
	// An instant with a wall time keeps its hour, in the configured zone.
	wall, err := DeadlineInstant("2026-10-20T14:30", paris)
	if err != nil {
		t.Fatalf("a wall time: %v", err)
	}
	if wall != "2026-10-20T12:30:00Z" {
		t.Errorf("a wall time: got %q, want 14:30 Paris in UTC", wall)
	}
	// A zone it carries stands as written.
	zoned, err := DeadlineInstant("2026-10-20T14:30+03:00", paris)
	if err != nil {
		t.Fatalf("a zoned instant: %v", err)
	}
	if zoned != "2026-10-20T11:30:00Z" {
		t.Errorf("a zoned instant: got %q, want it as written", zoned)
	}
	if _, err := DeadlineInstant("not a date", paris); err == nil {
		t.Error("an unreadable text must be an error")
	}
	if _, err := DeadlineInstant("", paris); err == nil {
		t.Error("an empty text must be an error")
	}
}

func TestStoredVocabulariesMatchTheSchemaChecks(t *testing.T) {
	if len(PersonNatures) != 3 || len(TrustLevels) != 3 || len(FactSources) != 5 || len(AliasOrigins) != 5 {
		t.Fatalf("vocabularies: %v %v %v %v", PersonNatures, TrustLevels, FactSources, AliasOrigins)
	}
	for _, list := range [][]string{PersonNatures, TrustLevels, FactSources, AliasOrigins} {
		for _, value := range list {
			if strings.TrimSpace(value) == "" {
				t.Error("a stored value is blank")
			}
		}
	}
}

func TestPhoneRefusalRendersTheCatalogueMessage(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		input  string
		code   string
		reason string
	}{
		{"", "usage", "empty phone number"},
		{"abc", "usage", "phone number 'abc' contains disallowed characters (letters or symbols)"},
		{"+123", "usage", "invalid international phone number '+123' (expected 8 to 15 digits after +, not starting with 0)"},
		{"0123456789", "usage", "national phone number '0123456789' requires [general] default_country_code (or pass E.164 with +)"},
	}
	for _, c := range cases {
		_, err := NormalizePhoneNumber(c.input, nil, "")
		if err == nil {
			t.Fatalf("%q must be refused", c.input)
		}
		var refusal *AppError
		if !errors.As(PhoneRefusalFailure(err, c.input, "", tr), &refusal) {
			t.Fatalf("%q: the refusal is an application error: %v", c.input, err)
		}
		if refusal.Code != c.code || refusal.Reason != c.reason {
			t.Errorf("%q: got %s %q, want %s %q", c.input, refusal.Code, refusal.Reason, c.code, c.reason)
		}
	}
	// A national number with a country code that reads as none carries it in the message.
	_, err = NormalizePhoneNumber("0123", nil, "33")
	if err == nil {
		t.Fatal("a short national number must be refused")
	}
	var refusal *AppError
	if !errors.As(PhoneRefusalFailure(err, "0123", "33", tr), &refusal) {
		t.Fatalf("the national refusal: %v", err)
	}
	if refusal.Reason != "unusable national phone number '0123' for country code +33 (short codes and ambiguous numbers are refused)" {
		t.Errorf("the national refusal: %q", refusal.Reason)
	}
}

// TestNoteApprovalRequired proves the approval gate of `note add` (`note_ajouter`): the owner's own
// note is never written without their verified word, the assistant's never needs one.
func TestNoteApprovalRequired(t *testing.T) {
	if !NoteApprovalRequired("titulaire") { //nolint:misspell // stored author value, shared with Python
		t.Error("a note the owner authored must require their approval")
	}
	if NoteApprovalRequired("assistant") {
		t.Error("a note the assistant authored must never require an approval")
	}
	if NoteApprovalRequired("") {
		t.Error("the default author (the assistant) must not require an approval")
	}
}

// TestNoteAuthorValues is the stored vocabulary of the note authors: the assistant's word and the
// owner's, nothing else.
func TestNoteAuthorValues(t *testing.T) {
	if len(NoteAuthorValues) != 2 || NoteAuthorValues[0] != "assistant" ||
		NoteAuthorValues[1] != "titulaire" { //nolint:misspell // stored author value, shared with Python
		t.Fatalf("the note authors are %v", NoteAuthorValues)
	}
	if OwnerNoteAuthor != "titulaire" { //nolint:misspell // stored author value, shared with Python
		t.Error("the owner note author must be the stored French value")
	}
}
