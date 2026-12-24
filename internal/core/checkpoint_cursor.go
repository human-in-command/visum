// Which checkpoint cursor a call reads and moves (visum#912), pure. A client key with a wake-up subscription holds a
// cursor of its own; every other call shares the installation's.

package core

import "slices"

// CursorHolders are the keys with a checkpoint cursor of their own, each with its reach, nil for unrestricted.
type CursorHolders map[int64]*Reach

// CheckpointCursorKey is the key whose cursor a call of callerID reads and moves, 0 for the shared one.
func CheckpointCursorKey(callerID int64, holders CursorHolders) int64 {
	if _, holds := holders[callerID]; holds {
		return callerID
	}
	return MainWakeupKey
}

// ReportCursor is the cursor an unreported automatic send belongs to, decided at each read: the one of the key that
// made it, as long as that key has a cursor and still sees the conversation; the shared one for every other send.
// Each send so belongs to one cursor, and none is left to nobody.
func ReportCursor(creator, channel int64, holders CursorHolders) int64 {
	if reach, holds := holders[creator]; holds && creator != MainWakeupKey && reach.HoldsChannel(channel) {
		return creator
	}
	return MainWakeupKey
}

// OnCheckpointPath says whether a send is callerID's to list and mark as reported: one of its own cursor. A call
// without a key, which open mode alone allows and where no key is told apart, takes every send.
func OnCheckpointPath(creator, channel, callerID int64, holders CursorHolders) bool {
	return callerID == MainWakeupKey || ReportCursor(creator, channel, holders) == CheckpointCursorKey(callerID, holders)
}

// InWakeupReports says whether a send counts in the checkpoint wake-up of a path, the zero caller being the main one:
// only what the agent woken there can then list.
func InWakeupReports(path KeyCaller, creator, channel int64, holders CursorHolders) bool {
	if path.ID == MainWakeupKey {
		return ReportCursor(creator, channel, holders) == MainWakeupKey
	}
	return MayUseRow(creator, path) && OnCheckpointPath(creator, channel, path.ID, holders)
}

// ReleasedCheckpointCursor is the previous checkpoint of the shared cursor once a key gives up its own (revoked, or
// no longer subscribed): the earlier of the two, so nothing the key had not reported is passed over. nil is "none
// yet", the earliest. rewound says the shared cursor moved back.
func ReleasedCheckpointCursor(shared, own *string) (*string, bool) {
	switch {
	case shared == nil:
		return nil, false
	case own == nil:
		return nil, true
	case *own < *shared: // stored UTC ISO texts of one shape, ordered as instants
		return own, true
	default:
		return shared, false
	}
}

// OwnCheckpoint is the checkpoint of a key with a reach (visum#912): the point due at the hours of its accounts, what
// was already sent or looked at today, and what waits in its reach. Point is "" when none is due.
type OwnCheckpoint struct {
	Point   string
	Done    []string
	Backlog CheckpointBacklog
}

// RingsAtLabel says whether a schedule rings at the checkpoint named label (`8h`, `12h30`) on a weekday, Monday 0.
func RingsAtLabel(s Schedule, weekday int, label string) bool {
	return containsInt(s.Days, weekday) && slices.ContainsFunc(s.Times, func(t TimeOfDay) bool { return t.Label() == label })
}

// InReach is the table cut to the spaces and accounts a reach holds, by slug: the times and the refusals it words name
// nothing of another one. An account keeps what it inherits from its space.
func (t *ScheduleTable) InReach(spaces, accounts map[string]bool) *ScheduleTable {
	cut := &ScheduleTable{Default: t.Default, Spaces: map[string]ScheduleOverride{},
		Accounts: map[string]AccountSchedule{}}
	for slug, o := range t.Spaces {
		if spaces[slug] {
			cut.Spaces[slug] = o
		}
	}
	for slug := range t.Accounts {
		if !accounts[slug] {
			continue
		}
		s := t.ResolveSchedule(slug, "")
		cut.Accounts[slug] = AccountSchedule{Override: ScheduleOverride{Times: s.Times, Days: s.Days,
			WeeklyReport: &s.WeeklyReport, WeeklyReview: &s.WeeklyReview}}
	}
	return cut
}
