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
		{"sealed first name alone, no address", &EventParty{Name: "Sam"}, nil, true},
		{"first name alone, a URI for address", &EventParty{Name: "Sam", Mail: "urn:x-name:sam"}, nil, true},
		{"first name alone, another address", &EventParty{Name: "Sam", Mail: "sam@example.org"}, nil, false},
		{"first name alone as participant, no address", nil, []EventParty{me, {Name: "Sam"}}, true},
		{"first name alone, linked to another person", &EventParty{PersonID: id(3), Name: "Sam"}, nil, false},
		{"a word the card does not hold", &EventParty{Name: "Sam Junior"}, nil, false},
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

func TestEventClosedByOwnerAddresses(t *testing.T) {
	sealed, owner := NewSealedPartySet(), NewPartySet()
	sealed.Add(2, "closed@example.com", "Sam Closed")
	owner.AddAddressesOutside(map[string]bool{"me@example.com": true, "closed@example.com": true}, sealed)
	me, closed := EventParty{Mail: "Me@example.com"}, EventParty{Mail: "closed@example.com"}
	open := EventParty{Mail: "alex@example.com"}
	other := int64(3)
	cases := []struct {
		name         string
		participants []EventParty
		want         bool
	}{
		{"owner and the sealed", []EventParty{me, closed}, true},
		{"a sealed address declared as the owner's", []EventParty{closed}, true},
		{"owner alone", []EventParty{me}, false},
		{"one open", []EventParty{me, closed, open}, false},
		{"owner address on another card", []EventParty{{PersonID: &other, Mail: "me@example.com"}, closed}, false},
	}
	for _, c := range cases {
		if got := EventClosed(nil, c.participants, sealed, owner); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestOwnerAddressMayClose(t *testing.T) {
	sealed, owner := NewSealedPartySet(), NewPartySet()
	sealed.Add(2, "closed@example.com", "Sam Closed")
	owner.Add(1, "", "")
	id := func(n int64) *int64 { return &n }
	unknown, closed := EventParty{Mail: "me@example.com"}, EventParty{Mail: "closed@example.com"}
	cases := []struct {
		name         string
		participants []EventParty
		want         bool
	}{
		{"an unknown address beside the sealed", []EventParty{unknown, closed}, true},
		{"the owner by the card", []EventParty{{PersonID: id(1)}, closed}, false},
		{"one linked to another card", []EventParty{unknown, {PersonID: id(3)}, closed}, false},
		{"nobody sealed", []EventParty{unknown}, false},
		{"the sealed by name at another address", []EventParty{unknown, {Name: "Sam Closed", Mail: "s@example.org"}}, true},
	}
	for _, c := range cases {
		if got := OwnerAddressMayClose(nil, c.participants, sealed, owner); got != c.want {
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

func TestSealedNameWithoutAddressAcrossScripts(t *testing.T) {
	sealed := NewSealedPartySet()
	sealed.Add(2, "wei@example.com", "王 Wei")
	sealed.Add(3, "", "Jean de la Tour")
	for _, c := range []struct {
		party EventParty
		want  bool
	}{
		{EventParty{Name: "Wei"}, true},
		{EventParty{Name: "王"}, true},
		{EventParty{Name: "李 Wei"}, true},
		{EventParty{Name: "Wei", Mail: "other@example.com"}, false},
		{EventParty{Name: "李"}, false},
		{EventParty{Name: "de"}, false},
		{EventParty{Name: ""}, false},
		{EventParty{Name: "wei@example.com"}, true},
		{EventParty{Name: " Wei@Example.com ", Mail: "urn:x-name:w"}, true},
		{EventParty{Name: "wei@example.com", Mail: "/aMT/principal/"}, true},
		{EventParty{Name: "wei@example.com", Mail: "other@example.com"}, true},
		{EventParty{Name: "other@example.com", Mail: "urn:x-name:o"}, false},
	} {
		if got := sealed.Holds(c.party); got != c.want {
			t.Errorf("%+v: %v", c.party, got)
		}
	}
}
