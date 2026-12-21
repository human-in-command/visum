// Pure tests of what a real calendar write journals, answers, and keeps after a failure.

//nolint:misspell // the stored values are French, byte for byte
package core

import (
	"errors"
	"slices"
	"testing"
)

func TestCalendarJournalLine(t *testing.T) {
	event := int64(7)
	for _, c := range []struct {
		operation string
		event     *int64
		want      string
	}{{CalendarReply, &event, "evt-7"}, {CalendarMeeting, nil, "reunion"}, {CalendarCreate, nil, "creation"}} {
		if got := CalendarJournalTarget(c.operation, c.event); got != c.want {
			t.Errorf("target of %s: got %q, want %q", c.operation, got, c.want)
		}
	}
	if got := CalendarJournalKind(CalendarDelete) + SendJournalUncertainSuffix; got != "agenda-supprimer-incertain" {
		t.Errorf("uncertain kind: got %q", got)
	}
}

func TestCalendarFailureClasses(t *testing.T) {
	tr := mustTranslator(t, "en")
	if CalendarHTTPFailure("m365", 204, tr) != nil {
		t.Error("a success is no failure")
	}
	for _, c := range []struct {
		err  error
		left bool
	}{{CalendarHTTPFailure("m365", 400, tr), false}, {CalendarHTTPFailure("m365", 503, tr), true},
		{errors.New("broken pipe"), true}} {
		if got := WriteMayHaveLeft(c.err); got != c.left {
			t.Errorf("may have left for %v: got %t, want %t", c.err, got, c.left)
		}
	}
}

func TestCalendarDoneKeys(t *testing.T) {
	base := []string{"envoye", "envoi_id", "http", "parole", "journal", "ref_evenement"}
	for _, c := range []struct {
		operation string
		more      []string
	}{{CalendarReply, nil}, {CalendarCreate, []string{"suite"}}, {CalendarMeeting, []string{"lien_teams", "suite"}}} {
		out := NewOrderedObject()
		AddCalendarDone(&out, CalendarDone{Operation: c.operation, SendID: 1})
		keys := []string{}
		for _, field := range out.Fields() {
			keys = append(keys, field.Key)
		}
		if want := append(slices.Clone(base), c.more...); !slices.Equal(keys, want) {
			t.Errorf("keys of %s: got %v, want %v", c.operation, keys, want)
		}
	}
}
