// Agenda conflicts (read-only half of `assistant/noyau/agenda.py`): which events occupy the owner,
// overlaps between them, and the overlaps one candidate event would engage or lift. Pure: events and a
// zone in, conflict pairs out. Nothing here composes a write.

package core

import (
	"sort"
	"time"
)

// AgendaNoBlockShownAs are the `showAs` values that never block a slot.
// AgendaBlockingAllDayShownAs are the all-day `showAs` values that do block.
var (
	AgendaNoBlockShownAs        = []string{"free", "workingElsewhere"} //nolint:misspell // stored shown-as values, shared with Python
	AgendaBlockingAllDayShownAs = []string{"busy", "oof"}              //nolint:misspell // stored shown-as values, shared with Python
	agendaDeclinedAnswer        = "declined"                           //nolint:misspell // stored owner answer value, shared with Python
	agendaNotRespondedAnswer    = "notResponded"                       //nolint:misspell // stored owner answer value, shared with Python
	agendaOrganizerAnswer       = "organizer"                          //nolint:misspell // stored owner answer value, shared with Python
	agendaTentativeAnswer       = "tentativelyAccepted"                //nolint:misspell // stored owner answer value, shared with Python
	agendaAcceptedAnswer        = "accepted"                           //nolint:misspell // stored owner answer value, shared with Python
)

// CountsForConflict reports whether an event occupies the owner: not when it is
// cancelled, declined by the owner, shown as free, or an all-day event that does not block.
func CountsForConflict(ev AgendaEvent) bool {
	if ev.Cancelled {
		return false
	}
	if ev.OwnerAnswer != nil && *ev.OwnerAnswer == agendaDeclinedAnswer {
		return false
	}
	shown := ""
	if ev.ShownAs != nil {
		shown = *ev.ShownAs
	}
	if containsString(AgendaNoBlockShownAs, shown) {
		return false
	}
	if ev.AllDay && !containsString(AgendaBlockingAllDayShownAs, shown) {
		return false
	}
	return true
}

// OverlapMinutes is the overlap of two events in minutes, 0 when they only touch (`chevauchement_minutes`).
func OverlapMinutes(a, b AgendaEvent, loc *time.Location) (float64, error) {
	a0, a1, err := EventBounds(a, loc)
	if err != nil {
		return 0, err
	}
	b0, b1, err := EventBounds(b, loc)
	if err != nil {
		return 0, err
	}
	start := a0
	if b0.After(start) {
		start = b0
	}
	end := a1
	if b1.Before(end) {
		end = b1
	}
	if !end.After(start) {
		return 0, nil
	}
	return end.Sub(start).Minutes(), nil
}

// AgendaConflict is one overlapping pair, the earlier event first.
type AgendaConflict struct {
	A        AgendaEvent
	B        AgendaEvent
	StartISO string
	EndISO   string
	Minutes  int
}

// AgendaOverlap is one event overlapping a candidate, with the overlap in whole minutes.
type AgendaOverlap struct {
	Event   AgendaEvent
	Minutes int
}

type agendaBounds struct {
	event AgendaEvent
	start time.Time
	end   time.Time
}

func agendaSortedBounds(events []AgendaEvent, loc *time.Location) ([]agendaBounds, error) {
	out := make([]agendaBounds, 0, len(events))
	for _, ev := range events {
		if !CountsForConflict(ev) {
			continue
		}
		start, end, err := EventBounds(ev, loc)
		if err != nil {
			return nil, err
		}
		out = append(out, agendaBounds{event: ev, start: start, end: end})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].start.Equal(out[j].start) {
			return out[i].start.Before(out[j].start)
		}
		return out[i].event.ID < out[j].event.ID
	})
	return out, nil
}

func agendaLinkedPairs(linked [][2]int64) map[[2]int64]bool {
	pairs := map[[2]int64]bool{}
	for _, pair := range linked {
		pairs[pair] = true
		pairs[[2]int64{pair[1], pair[0]}] = true
	}
	return pairs
}

// FindConflicts is the overlapping pairs among the events that count (`conflits`), sorted by overlap
// start. `linked` holds the (block, invitation) id pairs not to count: a block normally covers the
// invitation that replaces it.
func FindConflicts(events []AgendaEvent, linked [][2]int64, loc *time.Location) ([]AgendaConflict, error) {
	counted, err := agendaSortedBounds(events, loc)
	if err != nil {
		return nil, err
	}
	ignored := agendaLinkedPairs(linked)
	out := []AgendaConflict{}
	for i := range counted {
		a := counted[i]
		for _, b := range counted[i+1:] {
			if !b.start.Before(a.end) {
				break
			}
			if ignored[[2]int64{a.event.ID, b.event.ID}] {
				continue
			}
			start := a.start
			if b.start.After(start) {
				start = b.start
			}
			end := a.end
			if b.end.Before(end) {
				end = b.end
			}
			if !end.After(start) {
				continue
			}
			out = append(out, AgendaConflict{
				A: a.event, B: b.event, StartISO: ToUTCISO(start), EndISO: ToUTCISO(end),
				Minutes: int(end.Sub(start).Minutes() + 0.5),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartISO != out[j].StartISO {
			return out[i].StartISO < out[j].StartISO
		}
		if out[i].A.ID != out[j].A.ID {
			return out[i].A.ID < out[j].A.ID
		}
		return out[i].B.ID < out[j].B.ID
	})
	return out, nil
}

// OverlapsWith is the events of `others` that count and overlap `candidate`
// (`chevauchements_avec`), earliest first. Linked pairs are excluded, as is the candidate itself.
func OverlapsWith(candidate AgendaEvent, others []AgendaEvent, linked [][2]int64, loc *time.Location) ([]AgendaOverlap, error) {
	ignored := agendaLinkedPairs(linked)
	type scored struct {
		overlap AgendaOverlap
		start   time.Time
	}
	found := []scored{}
	for _, ev := range others {
		if ev.ID == candidate.ID || !CountsForConflict(ev) {
			continue
		}
		if ignored[[2]int64{candidate.ID, ev.ID}] {
			continue
		}
		minutes, err := OverlapMinutes(candidate, ev, loc)
		if err != nil {
			return nil, err
		}
		if minutes <= 0 {
			continue
		}
		start, _, err := EventBounds(ev, loc)
		if err != nil {
			return nil, err
		}
		found = append(found, scored{AgendaOverlap{Event: ev, Minutes: int(minutes + 0.5)}, start})
	}
	sort.Slice(found, func(i, j int) bool {
		if !found[i].start.Equal(found[j].start) {
			return found[i].start.Before(found[j].start)
		}
		return found[i].overlap.Event.ID < found[j].overlap.Event.ID
	})
	out := make([]AgendaOverlap, 0, len(found))
	for _, item := range found {
		out = append(out, item.overlap)
	}
	return out, nil
}

// IsUnansweredInvitation reports whether an event is an invitation still waiting for the owner's answer:
// not organized by the owner, not a block, not answered.
func IsUnansweredInvitation(ev AgendaEvent) bool {
	if ev.IsOrganizer || ev.Block {
		return false
	}
	return ev.OwnerAnswer != nil && *ev.OwnerAnswer == agendaNotRespondedAnswer
}
