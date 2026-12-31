// A closed event keeps its slot and says nothing else, so the slot is not booked twice.
// A sealed person is never named in a meeting of several.

package core

import (
	"slices"
	"strings"
	"unicode"
)

const ClosedEventSubject = "busy"

type EventParty struct {
	PersonID   *int64
	Mail, Name string
}

type PartySet struct {
	IDs    map[int64]bool
	Mails  map[string]bool // lower case
	Names  map[string]bool // as key reads them
	key    func(string) string
	byPart bool
}

func NewPartySet() PartySet {
	return PartySet{IDs: map[int64]bool{}, Mails: map[string]bool{}, Names: map[string]bool{}, key: NormalizeName}
}

func NewSealedPartySet() PartySet {
	s := NewPartySet()
	s.key, s.byPart = SealedNameKey, true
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

func OwnerAddressMayClose(organizer *EventParty, participants []EventParty, sealed, owner PartySet) bool {
	rest := slices.DeleteFunc(slices.Clone(participants), func(p EventParty) bool {
		key := strings.ToLower(strings.TrimSpace(p.Mail))
		return p.PersonID == nil && key != "" && !sealed.Holds(p)
	})
	return len(rest) < len(participants) && EventClosed(organizer, rest, sealed, owner)
}

func (s PartySet) AddAddressesOutside(addresses map[string]bool, sealed PartySet) {
	for address := range addresses {
		if !sealed.Mails[address] {
			s.Add(0, address, "")
		}
	}
}

func (s PartySet) Holds(p EventParty) bool {
	if p.PersonID != nil {
		return s.IDs[*p.PersonID]
	}
	if key := strings.ToLower(strings.TrimSpace(p.Mail)); key != "" && s.Mails[key] {
		return true
	}
	if s.byPart && s.Mails[strings.ToLower(strings.TrimSpace(p.Name))] {
		return true
	}
	return s.HoldsName(p.Name) || (OrganizerAddress(p.Mail) == "" && s.MayName(p.Name))
}

func (s PartySet) MayName(name string) bool {
	if !s.byPart {
		return s.HoldsName(name)
	}
	words, latin := NameWords(name), latinNameKey(name)
	for card := range s.Names {
		held := strings.Fields(card)
		if len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(held, w) }) {
			return true
		}
		if latin != "" && latin == latinNameKey(card) {
			return true
		}
	}
	return false
}

func latinNameKey(name string) string {
	words := strings.Fields(strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII {
			return ' '
		}
		return r
	}, NormalizeName(name)))
	slices.Sort(words)
	return strings.Join(words, " ")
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
