// Pure test of the events the sealed persons close.
package core

import "testing"

func TestEventClosed(t *testing.T) {
	sealed, owner := NewPartySet(), NewPartySet()
	sealed.Add(2, "closed@example.com", "Sam Closed")
	owner.Add(1, "me@example.com", "Owner")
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
