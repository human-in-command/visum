// Where an element of a person card comes from, and whether a key with a reach is shown it (#930). This cut says what
// is shown; it decides nothing: what allows or refuses a write reads the whole card.

package core

import (
	"strconv"
	"strings"
)

// ElementOrigin is one thing known of where an element comes from. An element may have several.
type ElementOrigin struct {
	Common      bool   // the owner declared it common to every agent
	PlacedSpace int64  // the space the owner, or the writing, put it in
	Account     *int64 // the account it was collected from
	Space       *int64 // the space it was collected in
	MessageSeen bool   // the message that proves it is in the reach of the reader
	WriterKey   int64  // the key with a reach that wrote it
	Writer      *Reach // the reach of that key, revoked or not; nil when it has none
}

// ElementShown says a key with this reach is shown an element of these origins: one of them is enough, and an element
// of no known origin is left out. Without a reach everything is shown.
func ElementShown(r *Reach, origins []ElementOrigin) bool {
	if r == nil {
		return true
	}
	for _, o := range origins {
		collected := (o.Account != nil || o.Space != nil) && r.holdsPlace(o.Account, o.Space)
		written := o.WriterKey != 0 && (o.WriterKey == r.KeyID || r.covers(o.Writer))
		if o.Common || o.MessageSeen || r.Spaces[o.PlacedSpace] || collected || written {
			return true
		}
	}
	return false
}

// covers says the whole reach of another key is within this one.
func (r *Reach) covers(other *Reach) bool {
	if other == nil || len(other.Accounts)+len(other.namedSpaces) == 0 {
		return false
	}
	for id := range other.namedSpaces {
		if !r.namedSpaces[id] {
			return false
		}
	}
	for id := range other.Accounts {
		if !r.Accounts[id] {
			return false
		}
	}
	return true
}

// ProofMessage is the message a proof names, written `message:N` and nothing else; 0 for any other text.
func ProofMessage(proof string) int64 {
	number, found := strings.CutPrefix(strings.TrimSpace(proof), "message:")
	if !found {
		return 0
	}
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id < 0 {
		return 0
	}
	return id
}
