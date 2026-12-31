// A key with a wake-up subscription holds a checkpoint cursor of its own (visum#912); other calls share the installation's.

package core

// Each key with a cursor of its own, with its reach; nil for unrestricted.
type CursorHolders map[int64]*Reach

// 0 for the shared cursor.
func CheckpointCursorKey(callerID int64, holders CursorHolders) int64 {
	if _, holds := holders[callerID]; holds {
		return callerID
	}
	return MainWakeupKey
}

// Each send belongs to exactly one cursor, so none is left to nobody.
func ReportCursor(creator, channel int64, holders CursorHolders) int64 {
	if reach, holds := holders[creator]; holds && creator != MainWakeupKey && reach.HoldsChannel(channel) {
		return creator
	}
	return MainWakeupKey
}

// A call without a key (open mode only) takes every send.
func OnCheckpointPath(creator, channel, callerID int64, holders CursorHolders) bool {
	return callerID == MainWakeupKey || ReportCursor(creator, channel, holders) == CheckpointCursorKey(callerID, holders)
}

// The zero caller is the main path: it counts only what the agent woken there can list.
func InWakeupReports(path KeyCaller, creator, channel int64, holders CursorHolders) bool {
	if path.ID == MainWakeupKey {
		return ReportCursor(creator, channel, holders) == MainWakeupKey
	}
	return MayUseRow(creator, path) && OnCheckpointPath(creator, channel, path.ID, holders)
}

// The earlier of the two, so nothing the key had not reported is passed over; nil is "none yet", the earliest.
func ReleasedCheckpointCursor(shared, own *string) (*string, bool) {
	switch {
	case shared == nil:
		return nil, false
	case own == nil:
		return nil, true
	case *own < *shared: // ISO UTC texts of one shape: string order is time order
		return own, true
	default:
		return shared, false
	}
}

func ReleasedNotedReadAt(shared, own, previous *string) *string {
	valid := func(v *string) (string, bool) {
		if v == nil {
			return "", false
		}
		at, err := ParseUTC(*v)
		if err != nil {
			return "", false
		}
		if previous != nil {
			before, err := ParseUTC(*previous)
			if err != nil || at.Before(before) {
				return "", false
			}
		}
		return ToUTCISO(at), true
	}
	s, okS := valid(shared)
	o, okO := valid(own)
	switch {
	case okS && okO:
		if o < s {
			return &o
		}
		return &s
	case okS:
		return &s
	case okO:
		return &o
	default:
		return nil
	}
}

type CheckpointNote int

const (
	CheckpointNoteDone CheckpointNote = iota
	CheckpointNoteFailed
	CheckpointNoteNotAllowed
)

func (n CheckpointNote) Sentence() string {
	switch n {
	case CheckpointNoteFailed:
		return "msg.services_etat.read_only_checkpoint_not_noted"
	case CheckpointNoteNotAllowed:
		return "msg.services_etat.read_only_checkpoint_not_allowed"
	case CheckpointNoteDone:
	}
	return "msg.services_etat.read_only_checkpoint"
}

// Point is "" when none is due.
type OwnCheckpoint struct {
	Point   string
	Done    []string
	Backlog CheckpointBacklog
}

// Cut to the spaces and accounts of a reach, by slug, so the times and refusals name nothing of another one.
// An account keeps what it inherits from its space.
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
