// What the calendar reads say of the sealed persons (core.EventClosed): a closed event keeps its slot and loses its
// title and organizer, and a sealed person is not named among the attendees of a meeting. The reads that show events
// go through here; the guards of the writes read the whole event.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// agendaSeal is the sealed persons and the owner as events may name them; nil when nobody is sealed, and every method
// of a nil seal changes nothing.
type agendaSeal struct {
	sealed, owner core.PartySet
	closed        map[int64]bool // every closed event once loadOnConn has run, nil before
}

// partySetOnConn reads how the persons matching condition are known. condition is one of the two literals below.
func partySetOnConn(ctx context.Context, c *sql.Conn, condition string) (core.PartySet, error) {
	set := core.NewPartySet()
	ids := "SELECT id FROM main.personne WHERE " + condition
	err := eachRow(ctx, c, "SELECT id, '', nom FROM main.personne WHERE "+condition+
		" UNION ALL SELECT personne_id, valeur, '' FROM main.identite WHERE type='mail' AND personne_id IN ("+ids+")"+
		" UNION ALL SELECT personne_id, '', alias FROM main.personne_alias WHERE personne_id IN ("+ids+")",
		func(scan scanFunc) error {
			var id int64
			var mail, name sql.NullString
			if err := scan(&id, &mail, &name); err != nil {
				return err
			}
			set.Add(id, mail.String, name.String)
			return nil
		})
	return set, err
}

func agendaSealOnConn(ctx context.Context, c *sql.Conn) (*agendaSeal, error) {
	sealed, err := partySetOnConn(ctx, c, "scelle_le IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("read the sealed persons of the calendar: %w", err)
	}
	if len(sealed.IDs) == 0 {
		return nil, nil
	}
	owner, err := partySetOnConn(ctx, c, "est_titulaire=1")
	if err != nil {
		return nil, fmt.Errorf("read the owner of the calendar: %w", err)
	}
	return &agendaSeal{sealed: sealed, owner: owner}, nil
}

// closedRow says one event is closed by its own organizer and participants. row is an `evenement` row.
func (s *agendaSeal) closedRow(row map[string]any, participants []core.EventParty) bool {
	var organizer *core.EventParty
	if mustInt(row, "est_organisateur") == 0 {
		organizer = &core.EventParty{PersonID: intPtr(row, "organisateur_id"), Name: rowString(row, "organisateur_nom")}
	}
	return core.EventClosed(organizer, participants, s.sealed, s.owner)
}

// partiesOnConn reads the participants by event, of the events where selects. where is built of literals and numbers.
func partiesOnConn(ctx context.Context, c *sql.Conn, where string) (map[int64][]core.EventParty, error) {
	out := map[int64][]core.EventParty{}
	err := eachRow(ctx, c, closingParticipantsSQL+where, func(scan scanFunc) error {
		var event int64
		var person sql.NullInt64
		var mail, name sql.NullString
		if err := scan(&event, &person, &mail, &name); err != nil {
			return err
		}
		party := core.EventParty{Mail: mail.String, Name: name.String}
		if person.Valid {
			party.PersonID = &person.Int64
		}
		out[event] = append(out[event], party)
		return nil
	})
	return out, err
}

// candidatesOnConn are the ids of the events a sealed person appears in at all, the only ones that may be closed. The
// names are compared as core.NormalizeName reads them, once for each spelling stored.
func (s *agendaSeal) candidatesOnConn(ctx context.Context, c *sql.Conn) ([]int64, error) {
	names := []any{}
	err := eachRow(ctx, c, "SELECT nom FROM main.evenement_participant WHERE nom IS NOT NULL UNION "+
		"SELECT organisateur_nom FROM main.evenement WHERE organisateur_nom IS NOT NULL", func(scan scanFunc) error {
		var name string
		if err := scan(&name); err != nil {
			return err
		}
		if s.sealed.Names[core.NormalizeName(name)] {
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	ids := []any{}
	for id := range s.sealed.IDs {
		ids = append(ids, id)
	}
	mails := []any{}
	for mail := range s.sealed.Mails {
		mails = append(mails, mail)
	}
	in := func(values []any) string { return " IN (" + placeHolders(len(values)) + ")" }
	rows, err := rowMap(ctx, c, "SELECT evenement_id AS id FROM main.evenement_participant WHERE personne_id"+in(ids)+
		" OR lower(mail)"+in(mails)+" OR nom"+in(names)+
		" UNION SELECT id FROM main.evenement WHERE organisateur_id"+in(ids)+" OR organisateur_nom"+in(names),
		slices.Concat(ids, mails, names, ids, names)...)
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(rows))
	for i, row := range rows {
		out[i] = mustInt(row, "id")
	}
	return out, nil
}

const (
	closingEventsSQL       = "SELECT id, organisateur_id, organisateur_nom, est_organisateur FROM main.evenement"
	closingParticipantsSQL = "SELECT evenement_id, personne_id, mail, nom FROM main.evenement_participant"
	closingLinksSQL        = "SELECT bloc_evenement_id, invitation_evenement_id FROM main.agenda_lien " +
		"WHERE retire_le IS NULL"
)

// loadOnConn reads every closed event at once, for a read that goes through many events. A block is closed with an
// invitation it is linked to.
func (s *agendaSeal) loadOnConn(ctx context.Context, c *sql.Conn) error {
	if s == nil || s.closed != nil {
		return nil
	}
	candidates, err := s.candidatesOnConn(ctx, c)
	if err != nil {
		return err
	}
	list := make([]string, len(candidates))
	for i, id := range candidates {
		list[i] = strconv.FormatInt(id, 10)
	}
	among := " IN (" + strings.Join(list, ",") + ")"
	events, err := rowMap(ctx, c, closingEventsSQL+" WHERE id"+among)
	if err != nil {
		return err
	}
	participants, err := partiesOnConn(ctx, c, " WHERE evenement_id"+among)
	if err != nil {
		return err
	}
	links, err := rowMap(ctx, c, closingLinksSQL)
	if err != nil {
		return err
	}
	closed := map[int64]bool{}
	for _, row := range events {
		if s.closedRow(row, participants[mustInt(row, "id")]) {
			closed[mustInt(row, "id")] = true
		}
	}
	for _, link := range links {
		if closed[mustInt(link, "invitation_evenement_id")] {
			closed[mustInt(link, "bloc_evenement_id")] = true
		}
	}
	s.closed = closed
	return nil
}

// closesOnConn says the event of this id is closed: from what loadOnConn read, else by reading this one alone.
func (s *agendaSeal) closesOnConn(ctx context.Context, c *sql.Conn, eventID int64) (bool, error) {
	if s == nil {
		return false, nil
	}
	if s.closed != nil {
		return s.closed[eventID], nil
	}
	events, err := rowMap(ctx, c, closingEventsSQL+" WHERE id=? OR id IN (SELECT invitation_evenement_id FROM "+
		"main.agenda_lien WHERE bloc_evenement_id=? AND retire_le IS NULL)", eventID, eventID)
	if err != nil {
		return false, err
	}
	for _, row := range events {
		participants, err := partiesOnConn(ctx, c, " WHERE evenement_id="+strconv.FormatInt(mustInt(row, "id"), 10))
		if err != nil {
			return false, err
		}
		if s.closedRow(row, participants[mustInt(row, "id")]) {
			return true, nil
		}
	}
	return false, nil
}

// maskOnConn takes the title and the organizer off a closed event.
func (s *agendaSeal) maskOnConn(ctx context.Context, c *sql.Conn, ev *core.AgendaEvent) error {
	closed, err := s.closesOnConn(ctx, c, ev.ID)
	if err != nil || !closed {
		return err
	}
	subject := core.ClosedEventSubject
	ev.Subject, ev.OrganizerID, ev.OrganizerName, ev.Closed = &subject, nil, nil, true
	return nil
}

// maskAgendaEvent is maskOnConn for a caller that reads one event.
func maskAgendaEvent(ctx context.Context, c *sql.Conn, ev *core.AgendaEvent) error {
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return err
	}
	return seal.maskOnConn(ctx, c, ev)
}

// shownAttendees are the attendees a read names: none of a closed event, and no sealed person of another.
func (s *agendaSeal) shownAttendees(ev core.AgendaEvent, attendees []core.AgendaAttendee) []core.AgendaAttendee {
	if s == nil {
		return attendees
	}
	if ev.Closed {
		return []core.AgendaAttendee{}
	}
	return slices.DeleteFunc(attendees, func(a core.AgendaAttendee) bool {
		return s.sealed.Holds(core.EventParty{PersonID: a.PersonID, Name: a.Name, Mail: a.Name})
	})
}

// shownAgendaAttendees is agendaAttendees as a read names them. The sealed persons are read once for infos.
func shownAgendaAttendees(ctx context.Context, c *sql.Conn, ev core.AgendaEvent,
	infos *agendaPeopleInfo) ([]core.AgendaAttendee, error) {
	if !infos.sealRead {
		seal, err := agendaSealOnConn(ctx, c)
		if err != nil {
			return nil, err
		}
		infos.seal, infos.sealRead = seal, true
	}
	attendees, err := agendaAttendees(ctx, c, ev, infos)
	if err != nil {
		return nil, err
	}
	return infos.seal.shownAttendees(ev, attendees), nil
}

// shownSubject is the title a read gives of the event of this id, read apart from the event itself.
func (s *agendaSeal) shownSubject(ctx context.Context, c *sql.Conn, eventID int64, subject *string) (*string, error) {
	closed, err := s.closesOnConn(ctx, c, eventID)
	if err != nil || !closed {
		return subject, err
	}
	busy := core.ClosedEventSubject
	return &busy, nil
}

// shownEventSubject is shownSubject for a caller that reads one title.
func shownEventSubject(ctx context.Context, c *sql.Conn, eventID int64, subject *string) (*string, error) {
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	return seal.shownSubject(ctx, c, eventID, subject)
}

// shownTodayAgenda is todayAgenda as a read gives it.
func shownTodayAgenda(ctx context.Context, c *sql.Conn, now time.Time, loc *time.Location,
	scope *core.SpaceScope) ([]TodayAgendaEntry, error) {
	entries, err := todayAgenda(ctx, c, now, loc, scope)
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
	busy := core.ClosedEventSubject
	for i := range entries {
		closed, err := seal.closesOnConn(ctx, c, entries[i].ID)
		if err != nil {
			return nil, err
		}
		if closed {
			entries[i].Subject, entries[i].Organizer = &busy, nil
		}
	}
	return entries, nil
}

// EventClosedToReads says the event of this id is closed by the sealed persons.
func (d *DB) EventClosedToReads(ctx context.Context, eventID int64) (bool, error) {
	var closed bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		seal, err := agendaSealOnConn(ctx, c)
		if err != nil {
			return err
		}
		closed, err = seal.closesOnConn(ctx, c, eventID)
		return err
	})
	return closed, err
}

// shownDecision is a meeting decision as a read says it: on a closed event the decision stands, its reason is not
// shown.
func shownDecision(ctx context.Context, c *sql.Conn, seal *agendaSeal, decision core.AgendaDecision) (
	core.AgendaDecision, error) {
	if seal == nil || decision.Reason == nil {
		return decision, nil
	}
	ids := []int64{}
	if decision.EventID != nil {
		ids = append(ids, *decision.EventID)
	} else if decision.ICalUID != nil {
		rows, err := rowMap(ctx, c, "SELECT id FROM main.evenement WHERE ical_uid=?", *decision.ICalUID)
		if err != nil {
			return decision, err
		}
		for _, row := range rows {
			ids = append(ids, mustInt(row, "id"))
		}
	}
	for _, id := range ids {
		closed, err := seal.closesOnConn(ctx, c, id)
		if err != nil {
			return decision, err
		}
		if closed {
			decision.Reason = nil
		}
	}
	return decision, nil
}
