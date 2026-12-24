// What the rights Microsoft returned say of the levels chosen for the account (visum#908): which of them go past the
// setting, and who holds each part back. Never claim more than the rights show. Pure.

package m365

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// Who holds a part to its level.
const (
	LockProvider = "provider" // the rights returned do not allow more: Microsoft itself refuses
	LockVisum    = "visum"    // the rights allow more, or nothing tells: Visum alone refuses
)

// unusedRights are asked of a connection without levels and read by no code: wider than any level, they open no write.
var unusedRights = []string{"Contacts.Read", "People.Read", "Tasks.Read", "Notes.Read"}

// topLevels are the levels that hold nothing back.
var topLevels = map[core.Part]core.PartLevel{core.PartMail: core.LevelSend, core.PartCalendar: core.LevelWrite,
	core.PartChat: core.LevelSend}

// Locks compares the rights granted with the chosen levels. locks holds each part whose level holds something back;
// wider are the rights beyond the setting. Without any right to read (never signed in, or Microsoft named none),
// every lock is Visum's. A right this connector does not know may allow anything: it takes every lock from Microsoft.
func Locks(parts core.AccountParts, granted []string) (locks map[core.Part]string, wider []string) {
	locks, wider = map[core.Part]string{}, []string{}
	held := []core.Part{}
	for _, part := range core.Parts {
		if level := parts.Level(part); level != "" && level != topLevels[part] {
			held = append(held, part)
			locks[part] = LockProvider
		}
	}
	if len(granted) == 0 {
		for _, part := range held {
			locks[part] = LockVisum
		}
		return locks, wider
	}
	for _, scope := range granted {
		if !parts.Chosen() || scopeWithin(scope, parts) {
			continue
		}
		wider = append(wider, scope)
		name := scope[strings.LastIndex(scope, "/")+1:]
		if slices.ContainsFunc(unusedRights, func(right string) bool { return strings.EqualFold(right, name) }) {
			continue
		}
		part, known := partOfRight(name)
		for _, one := range held {
			if !known || one == part {
				locks[one] = LockVisum
			}
		}
	}
	return locks, wider
}

// partOfRight is the part a right of the table belongs to.
func partOfRight(name string) (core.Part, bool) {
	for right, wanted := range partRights {
		if strings.EqualFold(right, name) {
			return wanted.part, true
		}
	}
	return "", false
}
