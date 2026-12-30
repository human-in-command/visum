//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func briefMeetingEventOf(ctx context.Context, c *sql.Conn, ref string, loc *time.Location) (*core.AgendaEvent, BriefMeetingEventLine, error) {
	ev, err := agendaEventByRefOnConn(ctx, c, ref)
	if err != nil {
		return nil, BriefMeetingEventLine{}, err
	}
	if ev == nil {
		return nil, BriefMeetingEventLine{}, agendaEventNotFound(ref)
	}
	if err := maskAgendaEvent(ctx, c, ev); err != nil {
		return nil, BriefMeetingEventLine{}, err
	}
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, BriefMeetingEventLine{}, err
	}
	return ev, BriefMeetingEventLine{
		ID: ev.ID, Subject: ev.Subject, StartLocal: localPtr(ev.StartISO, loc),
		EndLocal: localPtr(ev.EndISO, loc), Cancelled: ev.Cancelled, Organizer: ev.OrganizerName,
		OwnerAnswer: ev.OwnerAnswer,
		Decision:    briefMeetingDecisionOf(core.CurrentAgendaDecision(*ev, decisions), loc),
	}, nil
}

func briefOtherAttendees(ctx context.Context, c *sql.Conn, ev core.AgendaEvent) ([]core.AgendaAttendee, error) {
	infos, err := newAgendaPeopleInfo(ctx, c)
	if err != nil {
		return nil, err
	}
	attendees, err := shownAgendaAttendees(ctx, c, ev, infos)
	if err != nil {
		return nil, err
	}
	others := []core.AgendaAttendee{}
	for _, attendee := range attendees {
		if !attendee.IsOwner {
			others = append(others, attendee)
		}
	}
	return others, nil
}

func briefAttendeeLines(others []core.AgendaAttendee, tr *core.Translator) ([]BriefAttendeeLine, *string) {
	shown, left := core.CutList(others, core.ViewAttendeesShown)
	lines := []BriefAttendeeLine{}
	for _, attendee := range shown {
		line := BriefAttendeeLine{Name: attendee.Name, Answer: attendee.Answer}
		role := attendee.Role
		if role == "organizer" {
			role = "organisateur" //nolint:misspell // stored participant role, shared with Python
		}
		if role != "" && role != "required" && role != "requis" { //nolint:misspell // stored participant role, shared with Python
			line.Role = &role
		}
		lines = append(lines, line)
	}
	var more *string
	if left > 0 {
		more = briefMore(tr, left)
	}
	return lines, more
}

func briefActiveSpaces(ctx context.Context, c *sql.Conn) (int, error) {
	row, err := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM espace WHERE actif=1")
	if err != nil {
		return 0, err
	}
	if row != nil {
		if n, ok := mapInt(row, "n"); ok {
			return int(n), nil
		}
	}
	return 0, nil
}

func briefMeetingExchanges(ctx context.Context, c *sql.Conn, result *BriefMeetingResult, ev core.AgendaEvent, others []core.AgendaAttendee, pairs []TriagePair, nowISO string, loc *time.Location, tr *core.Translator) error {
	activeSpaces, err := briefActiveSpaces(ctx, c)
	if err != nil {
		return err
	}
	if ev.SpaceID == nil && activeSpaces > 1 {
		text := briefNoSpaceText
		result.NoExchanges = &text
		return nil
	}
	ouverts, err := briefOpenWithThem(ctx, c, ev, others, pairs)
	if err != nil {
		return err
	}
	people, morePeople, err := briefMeetingPeople(ctx, c, ev, others, nowISO, loc, tr, ouverts)
	if err != nil {
		return err
	}
	result.People = people
	result.MorePeople = morePeople
	return nil
}

func briefMeetingTargets(ev core.AgendaEvent, others []core.AgendaAttendee) core.RuleTargetSet {
	targetSet := core.RuleTargetSet{}
	for _, attendee := range others {
		if attendee.PersonID != nil {
			targetSet.Person = append(targetSet.Person, *attendee.PersonID)
		}
	}
	if ev.SpaceID != nil {
		targetSet.Space = []int64{*ev.SpaceID}
	}
	return targetSet
}
