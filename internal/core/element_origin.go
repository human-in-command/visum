// Decides what is shown, never what is allowed: a write reads the whole card (#930).

package core

import (
	"strconv"
	"strings"
)

type ElementOrigin struct {
	Common      bool
	PlacedSpace int64
	Account     *int64
	Space       *int64
	MessageSeen bool
	WriterKey   int64
	Writer      *Reach // the reach of that key, revoked or not; nil when it has none
}

// An element of no known origin is left out; without a reach, everything is shown.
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

// Written "message:N" and nothing else; 0 for any other text.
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
