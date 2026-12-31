// A closed event keeps its slot and says nothing else, so the slot is not booked twice.
// A sealed person is never named in a meeting of several.

package core

import (
	"slices"
	"strings"
)

const ClosedEventSubject = "busy"

type EventParty struct {
	PersonID   *int64
	Mail, Name string
}

type PartySet struct {
	IDs   map[int64]bool
	Mails map[string]bool // lower case
	Names map[string]bool // as key reads them
	key   func(string) string
}

func NewPartySet() PartySet {
	return PartySet{IDs: map[int64]bool{}, Mails: map[string]bool{}, Names: map[string]bool{}, key: NormalizeName}
}

func NewSealedPartySet() PartySet {
	s := NewPartySet()
	s.key = SealedNameKey
	return s
}

func SealedNameKey(name string) string {
	words := strings.Fields(NormalizeName(name))
	slices.Sort(words)
	return strings.Join(words, " ")
}

// Add records one way a person of the set is known; an empty value records nothing.
func (s PartySet) Add(id int64, mail, name string) {
	if id != 0 {
		s.IDs[id] = true
	}
	if key := strings.ToLower(strings.TrimSpace(mail)); key != "" {
		s.Mails[key] = true
	}
	if key := s.key(name); key != "" {
		s.Names[key] = true
	}
}

func (s PartySet) Holds(p EventParty) bool {
	if p.PersonID != nil {
		return s.IDs[*p.PersonID]
	}
	if key := strings.ToLower(strings.TrimSpace(p.Mail)); key != "" && s.Mails[key] {
		return true
	}
	return s.HoldsName(p.Name)
}

func (s PartySet) HoldsName(name string) bool {
	return s.Names[s.key(name)]
}

// Organizer is nil when the owner organizes the event or nothing names one.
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
