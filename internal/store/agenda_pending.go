// Pending agenda invitations (ported from the pending-invitations reads of
// `assistant/services_agenda.py`): what still waits for the owner's answer, conflicts
// and linked blocks included, and the morning point built on them. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// PendingConflictRef is one overlap of a pending invitation.
type PendingConflictRef struct {
	ID          int64   `json:"id"`
	Subject     *string `json:"subject"`
	OwnerAnswer *string `json:"owner_answer"`
	Minutes     int     `json:"minutes"`
}

// LinkedBlockRef is one block linked to a pending invitation.
type LinkedBlockRef struct {
	ID         int64   `json:"id"`
	Subject    *string `json:"subject"`
	StartLocal *string `json:"start_local"`
}

// PendingInvitationLine is one invitation without an answer, rendered (`rendre_invitations`).
type PendingInvitationLine struct {
	AgendaEventLine
	OrganizerLabels    []string             `json:"organizer_labels"`
	Attendees          int                  `json:"attendees"`
	ImportantAttendees []string             `json:"important_attendees"`
	ConflictsWith      []PendingConflictRef `json:"conflicts_with"`
	LinkedBlocks       []LinkedBlockRef     `json:"linked_blocks"`
}

// AgendaPendingResult is the answer of `agenda pending`.
type AgendaPendingResult struct {
	Total       int                     `json:"total"`
	Invitations []PendingInvitationLine `json:"invitations"`
}

// AgendaMorningConflicts is the conflicts half of the morning point.
type AgendaMorningConflicts struct {
	FromLocal            *string              `json:"from_local"`
	ToLocal              *string              `json:"to_local"`
	Total                int                  `json:"total"`
	WithoutOwnerDecision int                  `json:"without_owner_decision"`
	List                 []AgendaConflictLine `json:"list"`
}

// AgendaMorningPointResult is the morning point (`point_8h`): three days of conflicts and the
// invitations without an answer.
type AgendaMorningPointResult struct {
	Conflicts             AgendaMorningConflicts `json:"conflicts"`
	UnansweredInvitations AgendaPendingResult    `json:"unanswered_invitations"`
}

func agendaPendingEvents(events []core.AgendaEvent) []core.AgendaEvent {
	out := []core.AgendaEvent{}
	for _, ev := range events {
		if core.IsUnansweredInvitation(ev) {
			out = append(out, ev)
		}
	}
	return out
}

func renderPendingInvitations(ctx context.Context, c *sql.Conn, pending []core.AgendaEvent, nowISO string, loc *time.Location) ([]PendingInvitationLine, error) {
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	linked, err := agendaLinkedPairsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	startISO, endISO, err := core.DaysWindow(nowISO, 3650, 0, loc)
	if err != nil {
		return nil, err
	}
	all, err := agendaEventsQuery(ctx, c, startISO, endISO, nowISO, false, loc)
	if err != nil {
		return nil, err
	}
	infos, err := newAgendaPeopleInfo(ctx, c)
	if err != nil {
		return nil, err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	if err := seal.loadOnConn(ctx, c); err != nil {
		return nil, err
	}
	out := []PendingInvitationLine{}
	for _, ev := range pending {
		attendees, err := shownAgendaAttendees(ctx, c, ev, infos)
		if err != nil {
			return nil, err
		}
		overlaps, err := core.OverlapsWith(ev, all, linked, loc)
		if err != nil {
			return nil, err
		}
		blockRows, err := rowMap(ctx, c,
			"SELECT b.id, b.sujet, b.debut FROM agenda_lien l JOIN evenement b ON b.id=l.bloc_evenement_id "+
				"WHERE l.invitation_evenement_id=? AND l.retire_le IS NULL", ev.ID)
		if err != nil {
			return nil, err
		}
		organizerLabels := []string{}
		for _, attendee := range attendees {
			if attendee.Role == "organizer" {
				organizerLabels = attendee.Labels
				break
			}
		}
		line := PendingInvitationLine{
			AgendaEventLine:    eventLineOf(ev, decisions, loc),
			OrganizerLabels:    organizerLabels,
			Attendees:          len(attendees),
			ImportantAttendees: core.ImportantAttendeeLabels(attendees),
			ConflictsWith:      []PendingConflictRef{},
			LinkedBlocks:       []LinkedBlockRef{},
		}
		for _, overlap := range overlaps {
			line.ConflictsWith = append(line.ConflictsWith, PendingConflictRef{
				ID: overlap.Event.ID, Subject: overlap.Event.Subject,
				OwnerAnswer: overlap.Event.OwnerAnswer, Minutes: overlap.Minutes,
			})
		}
		for _, row := range blockRows {
			subject, err := seal.shownSubject(ctx, c, mustInt(row, "id"), textPtr(row, "sujet"))
			if err != nil {
				return nil, err
			}
			line.LinkedBlocks = append(line.LinkedBlocks, LinkedBlockRef{
				ID: mustInt(row, "id"), Subject: subject,
				StartLocal: localPtr(rowString(row, "debut"), loc),
			})
		}
		// The embedded event line carries its own conflicts_with key; the pending view replaces it
		// with the detailed refs above, so the JSON keeps a single detailed list.
		line.AgendaEventLine.ConflictsWith = nil
		out = append(out, line)
	}
	return out, nil
}

// AgendaPending is `agenda pending`: the invitations still without the owner's answer.
func (d *DB) AgendaPending(ctx context.Context, nowISO string, loc *time.Location) (AgendaPendingResult, error) {
	result := AgendaPendingResult{Invitations: []PendingInvitationLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		_, endISO, err := core.DaysWindow(nowISO, 3650, 0, loc)
		if err != nil {
			return err
		}
		events, err := agendaEventsQuery(ctx, c, nowISO, endISO, nowISO, false, loc)
		if err != nil {
			return err
		}
		lines, err := renderPendingInvitations(ctx, c, agendaPendingEvents(events), nowISO, loc)
		if err != nil {
			return err
		}
		result.Invitations = lines
		result.Total = len(lines)
		return nil
	})
	if err != nil {
		return AgendaPendingResult{}, err
	}
	return result, nil
}

// AgendaMorningPoint is `point_8h`: the conflicts of the coming three days and the unanswered
// invitations, read-only.
func (d *DB) AgendaMorningPoint(ctx context.Context, nowISO string, loc *time.Location) (AgendaMorningPointResult, error) {
	return d.agendaMorningPoint(ctx, nowISO, loc, nil)
}

// agendaMorningPoint is AgendaMorningPoint cut to a space.
func (d *DB) agendaMorningPoint(ctx context.Context, nowISO string, loc *time.Location,
	scope *core.SpaceScope) (AgendaMorningPointResult, error) {
	startISO, endISO, err := core.DaysWindow(nowISO, 3, 0, loc)
	if err != nil {
		return AgendaMorningPointResult{}, err
	}
	result := AgendaMorningPointResult{
		Conflicts:             AgendaMorningConflicts{List: []AgendaConflictLine{}},
		UnansweredInvitations: AgendaPendingResult{Invitations: []PendingInvitationLine{}},
	}
	result.Conflicts.FromLocal = localPtr(startISO, loc)
	result.Conflicts.ToLocal = localPtr(endISO, loc)
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if err := morningConflicts(ctx, c, &result.Conflicts, startISO, endISO, nowISO, loc, scope); err != nil {
			return err
		}
		_, farEnd, err := core.DaysWindow(nowISO, 3650, 0, loc)
		if err != nil {
			return err
		}
		farEvents, err := agendaEventsQuery(ctx, c, nowISO, farEnd, nowISO, false, loc)
		if err != nil {
			return err
		}
		lines, err := renderPendingInvitations(ctx, c, agendaPendingEvents(scopedEvents(farEvents, scope)), nowISO, loc)
		if err != nil {
			return err
		}
		result.UnansweredInvitations.Invitations = lines
		result.UnansweredInvitations.Total = len(lines)
		return nil
	})
	if err != nil {
		return AgendaMorningPointResult{}, err
	}
	return result, nil
}

// morningConflicts fills the conflicts of the window that are not over yet.
func morningConflicts(ctx context.Context, c *sql.Conn, out *AgendaMorningConflicts, startISO, endISO, nowISO string,
	loc *time.Location, scope *core.SpaceScope) error {
	events, err := agendaEventsQuery(ctx, c, startISO, endISO, nowISO, false, loc)
	if err != nil {
		return err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return err
	}
	linked, err := agendaLinkedPairsOnConn(ctx, c)
	if err != nil {
		return err
	}
	pairs, err := core.FindConflicts(scopedEvents(events, scope), linked, loc)
	if err != nil {
		return err
	}
	infos, err := newAgendaPeopleInfo(ctx, c)
	if err != nil {
		return err
	}
	for _, pair := range pairs {
		if pair.EndISO <= nowISO {
			continue
		}
		line, err := conflictLineOf(ctx, c, pair, decisions, infos, loc)
		if err != nil {
			return err
		}
		if !line.DecidedByOwner {
			out.WithoutOwnerDecision++
		}
		out.List = append(out.List, line)
	}
	out.Total = len(out.List)
	return nil
}
