package m365

import (
	"slices"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	LockToken = "token" // the current token does not allow more; the consent given at Microsoft may be wider
	LockVisum = "visum"
)

// Asked of a connection without levels, read by no code: they open no write.
var unusedRights = []string{"Contacts.Read", "People.Read", "Tasks.Read", "Notes.Read"}

var topLevels = map[core.Part]core.PartLevel{core.PartMail: core.LevelSend, core.PartCalendar: core.LevelWrite,
	core.PartChat: core.LevelSend}

// Without a known right to read, or with a right this connector does not know, every lock is Visum's: never announce more than the rights show.
func Locks(parts core.AccountParts, granted []string) (locks map[core.Part]string, wider []string) {
	locks, wider = map[core.Part]string{}, []string{}
	held := []core.Part{}
	for _, part := range core.Parts {
		if level := parts.Level(part); level != "" && level != topLevels[part] {
			held = append(held, part)
			locks[part] = LockToken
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

func partOfRight(name string) (core.Part, bool) {
	for right, wanted := range partRights {
		if strings.EqualFold(right, name) {
			return wanted.part, true
		}
	}
	return "", false
}
