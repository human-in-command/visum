// Calendar events and the sealed persons. An event organized by a sealed person, or whose participants other than the
// owner are all sealed, is closed: a read keeps its slot and says nothing else, so that the slot is not booked twice.
// In a meeting of several the sealed person is not named. Pure: the rows arrive from the store.

package core

import "strings"

// ClosedEventSubject stands for the title of a closed event.
const ClosedEventSubject = "busy"

// EventParty is one person of an event, as far as the store knows them.
type EventParty struct {
	PersonID   *int64
	Mail, Name string
}

// PartySet are persons known by identifier, by address and by name.
type PartySet struct {
	IDs   map[int64]bool
	Mails map[string]bool // lower case
	Names map[string]bool // NormalizeName
}

// NewPartySet is an empty set.
func NewPartySet() PartySet {
	return PartySet{IDs: map[int64]bool{}, Mails: map[string]bool{}, Names: map[string]bool{}}
}

// Add records one way a person of the set is known; an empty value records nothing.
func (s PartySet) Add(id int64, mail, name string) {
	if id != 0 {
		s.IDs[id] = true
	}
	if key := strings.ToLower(strings.TrimSpace(mail)); key != "" {
		s.Mails[key] = true
	}
	if key := NormalizeName(name); key != "" {
		s.Names[key] = true
	}
}

// Holds says a party is one of the set: by identifier or address, and by name when nothing else identifies them.
func (s PartySet) Holds(p EventParty) bool {
	if p.PersonID != nil {
		return s.IDs[*p.PersonID]
	}
	if key := strings.ToLower(strings.TrimSpace(p.Mail)); key != "" && s.Mails[key] {
		return true
	}
	return s.Names[NormalizeName(p.Name)]
}

// EventClosed says an event is closed by the sealed persons. organizer is nil when the owner organizes it or nothing
// names one.
func EventClosed(organizer *EventParty, participants []EventParty, sealed, owner PartySet) bool {
	if organizer != nil && sealed.Holds(*organizer) {
		return true
	}
	others := 0
	for _, p := range participants {
		switch {
		case owner.Holds(p):
		case sealed.Holds(p):
			others++
		default:
			return false
		}
	}
	return others > 0
}
