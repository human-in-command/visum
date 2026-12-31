// A closed event keeps its slot and loses its title and organizer, and no sealed person is named as attendee.
// The reads that show events go through here; the guards of the writes read the whole event.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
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
	addressed     bool
}

// condition is written into the SQL: only the two literals below.
func partySetOnConn(ctx context.Context, c *sql.Conn, set core.PartySet, condition string) (core.PartySet, error) {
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
	sealed, err := partySetOnConn(ctx, c, core.NewSealedPartySet(), "scelle_le IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("read the sealed persons of the calendar: %w", err)
	}
	if len(sealed.IDs) == 0 {
		return nil, nil
	}
	owner, err := partySetOnConn(ctx, c, core.NewPartySet(), "est_titulaire=1")
	if err != nil {
		return nil, fmt.Errorf("read the owner of the calendar: %w", err)
	}
	return &agendaSeal{sealed: sealed, owner: owner}, nil
}

func (s *agendaSeal) closedRowOnConn(ctx context.Context, c *sql.Conn, row map[string]any,
	participants []core.EventParty) (bool, error) {
	var organizer *core.EventParty
	if mustInt(row, "est_organisateur") == 0 {
		organizer = &core.EventParty{PersonID: intPtr(row, "organisateur_id"), Name: rowString(row, "organisateur_nom"),
			Mail: rowString(row, "organisateur_mail")}
	}
	if core.EventClosed(organizer, participants, s.sealed, s.owner) {
		return true, nil
	}
	if s.addressed || !core.OwnerAddressMayClose(organizer, participants, s.sealed, s.owner) {
		return false, nil
	}
	addresses, err := ownerMailSetOnConn(ctx, c)
	if err != nil {
		return false, fmt.Errorf("read the addresses of the owner of the calendar: %w", err)
	}
	s.owner.AddAddressesOutside(addresses, s.sealed)
	s.addressed = true
	return core.EventClosed(organizer, participants, s.sealed, s.owner), nil
}

// where is written into the SQL: build it of literals and numbers only.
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

// Only an event a sealed person appears in can be closed; names are compared as core.SealedNameKey reads them.
func (s *agendaSeal) candidatesOnConn(ctx context.Context, c *sql.Conn) ([]int64, error) {
	names := []any{}
	err := eachRow(ctx, c, "SELECT nom FROM main.evenement_participant WHERE nom IS NOT NULL UNION "+
		"SELECT organisateur_nom FROM main.evenement WHERE organisateur_nom IS NOT NULL", func(scan scanFunc) error {
		var name string
		if err := scan(&name); err != nil {
			return err
		}
		if s.sealed.MayName(name) || s.sealed.Mails[strings.ToLower(strings.TrimSpace(name))] {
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
		" UNION SELECT id FROM main.evenement WHERE organisateur_id"+in(ids)+" OR organisateur_nom"+in(names)+
		" OR "+organizerMailSQL("evenement.id")+in(mails),
		slices.Concat(ids, mails, names, ids, names, mails)...)
	if err != nil {
		return nil, err
	}
	out := make([]int64, len(rows))
	for i, row := range rows {
		out[i] = mustInt(row, "id")
	}
	return out, nil
}

var closingEventsSQL = "SELECT id, organisateur_id, organisateur_nom, est_organisateur, " +
	organizerMailSQL("evenement.id") + " AS organisateur_mail FROM main.evenement"

const (
	closingParticipantsSQL = "SELECT evenement_id, personne_id, mail, nom FROM main.evenement_participant"
	closingLinksSQL        = "SELECT bloc_evenement_id, invitation_evenement_id FROM main.agenda_lien " +
		"WHERE retire_le IS NULL"
)

// A block is closed with an invitation it is linked to.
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
		shut, err := s.closedRowOnConn(ctx, c, row, participants[mustInt(row, "id")])
		if err != nil {
			return err
		}
		if shut {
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
		shut, err := s.closedRowOnConn(ctx, c, row, participants[mustInt(row, "id")])
		if err != nil || shut {
			return shut, err
		}
	}
	return false, nil
}

func (s *agendaSeal) maskOnConn(ctx context.Context, c *sql.Conn, ev *core.AgendaEvent) error {
	closed, err := s.closesOnConn(ctx, c, ev.ID)
	if err != nil || !closed {
		return err
	}
	subject := core.ClosedEventSubject
	ev.Subject, ev.OrganizerID, ev.OrganizerName, ev.Closed = &subject, nil, nil, true
	return nil
}

func maskAgendaEvent(ctx context.Context, c *sql.Conn, ev *core.AgendaEvent) error {
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return err
	}
	return seal.maskOnConn(ctx, c, ev)
}

func (s *agendaSeal) shownAttendees(ev core.AgendaEvent, attendees []core.AgendaAttendee) []core.AgendaAttendee {
	if s == nil {
		return attendees
	}
	if ev.Closed {
		return []core.AgendaAttendee{}
	}
	return slices.DeleteFunc(attendees, func(a core.AgendaAttendee) bool {
		return !a.IsOwner && s.sealed.Holds(core.EventParty{PersonID: a.PersonID, Name: a.Name, Mail: cmp.Or(a.Address, a.Name)})
	})
}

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

func (s *agendaSeal) shownSubject(ctx context.Context, c *sql.Conn, eventID int64, subject *string) (*string, error) {
	closed, err := s.closesOnConn(ctx, c, eventID)
	if err != nil || !closed {
		return subject, err
	}
	busy := core.ClosedEventSubject
	return &busy, nil
}

func shownEventSubject(ctx context.Context, c *sql.Conn, eventID int64, subject *string) (*string, error) {
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	return seal.shownSubject(ctx, c, eventID, subject)
}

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

// On a closed event the decision stands, its reason is not shown.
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
