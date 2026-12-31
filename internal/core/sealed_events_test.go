package core

import "testing"

func TestEventClosed(t *testing.T) {
	sealed, owner := NewSealedPartySet(), NewPartySet()
	sealed.Add(2, "closed@example.com", "Sam Closed")
	owner.Add(1, "me@example.com", "Robin Smith")
	id := func(n int64) *int64 { return &n }
	me := EventParty{PersonID: id(1)}
	closed := EventParty{Mail: "Closed@example.com"}
	open := EventParty{Name: "Alex Open"}
	cases := []struct {
		name         string
		organizer    *EventParty
		participants []EventParty
		want         bool
	}{
		{"nobody", nil, nil, false},
		{"owner alone", nil, []EventParty{me}, false},
		{"sealed organizer among others", &EventParty{PersonID: id(2)}, []EventParty{open, me}, true},
		{"sealed by name only", &EventParty{Name: "sam closed"}, nil, true},
		{"sealed by name in the other order", &EventParty{Name: "Closed, Sam"}, nil, true},
		{"sealed first name alone", &EventParty{Name: "Sam"}, nil, false},
		{"owner name in the other order", nil, []EventParty{closed, {Name: "Smith Robin"}}, false},
		{"owner and the sealed", nil, []EventParty{me, closed}, true},
		{"several with one open", nil, []EventParty{me, closed, open}, false},
		{"an open organizer", &open, []EventParty{me, open}, false},
	}
	for _, c := range cases {
		if got := EventClosed(c.organizer, c.participants, sealed, owner); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestSealedNameKey(t *testing.T) {
	for _, c := range []struct {
		written, card string
		same          bool
	}{
		{"Closed Sam", "Sam Closed", true},
		{"CLOSED, Sam", "Sam Closed", true},
		{"Петров，Иван", "Иван Петров", true},
		{"Sam", "Sam Closed", false},
		{"Sam Closed Junior", "Sam Closed", false},
		{"SamClosed", "Sam Closed", false},
	} {
		if got := SealedNameKey(c.written) == SealedNameKey(c.card); got != c.same {
			t.Errorf("%q and %q: %v", c.written, c.card, got)
		}
	}
}
